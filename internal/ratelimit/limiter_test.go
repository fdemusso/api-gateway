package ratelimit

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/redis/go-redis/v9"
)

func newTestLimiter(t *testing.T, mr *miniredis.Miniredis, cfg Config) *Limiter {
	t.Helper()
	rClient := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	t.Cleanup(func() {
		rClient.Close()
	})
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return New(rClient, cfg, logger)
}

func TestLimiter_Allow(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	defer mr.Close()

	ctx := context.Background()
	limiter := newTestLimiter(t, mr, Config{
		Capacity:         2.0,
		RefillRatePerSec: 1.0,
		Timeout:          200 * time.Millisecond,
	})

	// First request: consume 1 of 2 tokens
	allowed, retryAfter, err := limiter.Allow(ctx, "key1")
	if err != nil {
		t.Fatalf("first request err: %v", err)
	}
	if !allowed || retryAfter != 0 {
		t.Fatalf("first request: got allowed=%v retryAfter=%v, want true, 0", allowed, retryAfter)
	}

	// Second request: consume remaining 1 token
	allowed, retryAfter, err = limiter.Allow(ctx, "key1")
	if err != nil {
		t.Fatalf("second request err: %v", err)
	}
	if !allowed || retryAfter != 0 {
		t.Fatalf("second request: got allowed=%v retryAfter=%v, want true, 0", allowed, retryAfter)
	}

	// Third request: depleted, retry after 1s needed for 1 token
	allowed, retryAfter, err = limiter.Allow(ctx, "key1")
	if err != nil {
		t.Fatalf("third request err: %v", err)
	}
	if allowed || retryAfter != 1*time.Second {
		t.Fatalf("third request: got allowed=%v retryAfter=%v, want false, 1s", allowed, retryAfter)
	}

	// Wait 1.1s for real system time (redis.call('TIME')) to advance
	time.Sleep(1100 * time.Millisecond)

	allowed, retryAfter, err = limiter.Allow(ctx, "key1")
	if err != nil {
		t.Fatalf("after refill err: %v", err)
	}
	if !allowed || retryAfter != 0 {
		t.Fatalf("after refill: got allowed=%v retryAfter=%v, want true, 0", allowed, retryAfter)
	}
}

func TestLimiter_MultipleKeys(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	defer mr.Close()

	ctx := context.Background()
	limiter := newTestLimiter(t, mr, Config{
		Capacity:         1.0,
		RefillRatePerSec: 1.0,
		Timeout:          200 * time.Millisecond,
	})

	allowed1, _, err := limiter.Allow(ctx, "key1")
	if err != nil || !allowed1 {
		t.Errorf("key1 first request allowed = %v, err = %v, want true, nil", allowed1, err)
	}

	allowed2, _, err := limiter.Allow(ctx, "key2")
	if err != nil || !allowed2 {
		t.Errorf("key2 first request allowed = %v, err = %v, want true, nil", allowed2, err)
	}

	allowed1Again, _, err := limiter.Allow(ctx, "key1")
	if err != nil || allowed1Again {
		t.Errorf("key1 second request allowed = %v, err = %v, want false, nil", allowed1Again, err)
	}
}

func TestLimiter_Concurrency(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	defer mr.Close()

	ctx := context.Background()
	limiter := newTestLimiter(t, mr, Config{
		Capacity:         100.0,
		RefillRatePerSec: 10.0,
		Timeout:          500 * time.Millisecond,
	})

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = limiter.Allow(ctx, "key-concurrent")
		}()
	}
	wg.Wait()
}

func TestLimiter_FailOpen(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	addr := mr.Addr()
	// Close immediately to simulate Redis outage
	mr.Close()

	ctx := context.Background()
	rClient := redis.NewClient(&redis.Options{
		Addr:        addr,
		DialTimeout: 50 * time.Millisecond,
	})
	defer rClient.Close()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	limiter := New(rClient, Config{
		Capacity:         1.0,
		RefillRatePerSec: 1.0,
		Timeout:          50 * time.Millisecond,
	}, logger)

	allowed, retryAfter, err := limiter.Allow(ctx, "key-fail-open")
	if err == nil {
		t.Fatalf("expected error on closed Redis, got nil")
	}
	if !allowed {
		t.Errorf("allowed = false on Redis outage, want true (fail open)")
	}
	if retryAfter != 0 {
		t.Errorf("retryAfter = %v on fail open, want 0", retryAfter)
	}
}

func TestMiddleware(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	defer mr.Close()

	limiter := newTestLimiter(t, mr, Config{
		Capacity:         1.0,
		RefillRatePerSec: 0.5,
		Timeout:          200 * time.Millisecond,
	})

	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})

	mw := Middleware(limiter)(nextHandler)

	// 1. Unauthenticated request should bypass rate limit
	reqNoKey := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	rrNoKey := httptest.NewRecorder()
	mw.ServeHTTP(rrNoKey, reqNoKey)
	if rrNoKey.Code != http.StatusOK {
		t.Errorf("unauthenticated request status = %d, want 200", rrNoKey.Code)
	}

	// 2. First request with key consumes token
	req1 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req1.Header.Set("X-API-Key", "test-key")
	req1 = req1.WithContext(ctxkeys.WithRequestID(req1.Context(), "req-123"))
	rr1 := httptest.NewRecorder()
	mw.ServeHTTP(rr1, req1)
	if rr1.Code != http.StatusOK {
		t.Errorf("first key request status = %d, want 200", rr1.Code)
	}

	// 3. Second request with key exceeds limit
	req2 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req2.Header.Set("X-API-Key", "test-key")
	req2 = req2.WithContext(ctxkeys.WithRequestID(req2.Context(), "req-456"))
	rr2 := httptest.NewRecorder()
	mw.ServeHTTP(rr2, req2)

	if rr2.Code != http.StatusTooManyRequests {
		t.Fatalf("second key request status = %d, want 429", rr2.Code)
	}

	retryAfterHeader := rr2.Header().Get("Retry-After")
	if retryAfterHeader != "2" { // refillRate 0.5/s -> 1 token needs 2s
		t.Errorf("Retry-After header = %q, want %q", retryAfterHeader, "2")
	}

	var errResp struct {
		Error     string `json:"error"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if errResp.Error != "rate_limited" {
		t.Errorf("error code = %q, want %q", errResp.Error, "rate_limited")
	}
	if errResp.RequestID != "req-456" {
		t.Errorf("request_id = %q, want %q", errResp.RequestID, "req-456")
	}
}

type fakeRecorder struct {
	http.ResponseWriter
	recordedContext context.Context
}

func (f *fakeRecorder) RecordContext(ctx context.Context) {
	f.recordedContext = ctx
}

func TestMiddleware_FailOpen_RecordsContextOutcome(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	addr := mr.Addr()
	mr.Close() // Simulate Redis outage

	rClient := redis.NewClient(&redis.Options{
		Addr:        addr,
		DialTimeout: 50 * time.Millisecond,
	})
	defer rClient.Close()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	limiter := New(rClient, Config{
		Capacity:         1.0,
		RefillRatePerSec: 1.0,
		Timeout:          50 * time.Millisecond,
	}, logger)

	var downstreamCtx context.Context
	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downstreamCtx = r.Context()
		w.WriteHeader(http.StatusOK)
	})

	mw := Middleware(limiter)(nextHandler)

	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req.Header.Set("X-API-Key", "test-key")
	rec := &fakeRecorder{ResponseWriter: httptest.NewRecorder()}

	mw.ServeHTTP(rec, req)

	if outcome := ctxkeys.Outcome(downstreamCtx); outcome != "rate_limit_backend_unavailable" {
		t.Errorf("downstream context outcome = %q, want rate_limit_backend_unavailable", outcome)
	}
	if outcome := ctxkeys.Outcome(rec.recordedContext); outcome != "rate_limit_backend_unavailable" {
		t.Errorf("recorded context outcome = %q, want rate_limit_backend_unavailable", outcome)
	}
	if rec.Header().Get("Retry-After") != "" {
		t.Errorf("Retry-After header should NOT be set on fail-open response")
	}
}

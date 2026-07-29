package ratelimit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
)

func TestLimiter_Allow(t *testing.T) {
	fakeTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	limiter := New(Config{
		Capacity:         2.0,
		RefillRatePerSec: 1.0,
	})
	limiter.nowFn = func() time.Time {
		return fakeTime
	}

	// First request: consume 1 of 2 tokens
	allowed, retryAfter := limiter.Allow("key1")
	if !allowed || retryAfter != 0 {
		t.Fatalf("first request: got allowed=%v retryAfter=%v, want true, 0", allowed, retryAfter)
	}

	// Second request: consume remaining 1 token
	allowed, retryAfter = limiter.Allow("key1")
	if !allowed || retryAfter != 0 {
		t.Fatalf("second request: got allowed=%v retryAfter=%v, want true, 0", allowed, retryAfter)
	}

	// Third request: depleted, retry after 1s needed for 1 token
	allowed, retryAfter = limiter.Allow("key1")
	if allowed || retryAfter != 1*time.Second {
		t.Fatalf("third request: got allowed=%v retryAfter=%v, want false, 1s", allowed, retryAfter)
	}

	// Advance time by 0.5s (0.5 tokens refilled, total 0.5 < 1)
	fakeTime = fakeTime.Add(500 * time.Millisecond)
	allowed, retryAfter = limiter.Allow("key1")
	if allowed || retryAfter != 1*time.Second {
		t.Fatalf("after 0.5s: got allowed=%v retryAfter=%v, want false, 1s", allowed, retryAfter)
	}

	// Advance time by another 0.6s (total 1.1s elapsed since depletion, refilled 1.1 tokens -> capped at 2.0? No, last refill was 0.5s ago, so total tokens = 0.5 + 0.6 = 1.1 tokens)
	fakeTime = fakeTime.Add(600 * time.Millisecond)
	allowed, retryAfter = limiter.Allow("key1")
	if !allowed || retryAfter != 0 {
		t.Fatalf("after refill: got allowed=%v retryAfter=%v, want true, 0", allowed, retryAfter)
	}
}

func TestLimiter_MultipleKeys(t *testing.T) {
	limiter := New(Config{
		Capacity:         1.0,
		RefillRatePerSec: 1.0,
	})

	allowed1, _ := limiter.Allow("key1")
	if !allowed1 {
		t.Errorf("key1 first request allowed = false, want true")
	}

	allowed2, _ := limiter.Allow("key2")
	if !allowed2 {
		t.Errorf("key2 first request allowed = false, want true")
	}

	allowed1Again, _ := limiter.Allow("key1")
	if allowed1Again {
		t.Errorf("key1 second request allowed = true, want false")
	}
}

func TestLimiter_Concurrency(t *testing.T) {
	limiter := New(Config{
		Capacity:         100.0,
		RefillRatePerSec: 10.0,
	})

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := "key-concurrent"
			limiter.Allow(key)
		}(i)
	}
	wg.Wait()
}

func TestMiddleware(t *testing.T) {
	fakeTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	limiter := New(Config{
		Capacity:         1.0,
		RefillRatePerSec: 0.5,
	})
	limiter.nowFn = func() time.Time {
		return fakeTime
	}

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

//go:build integration

package integration

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/platform/config"
	"github.com/flaviodemusso/api-gateway/internal/platform/httpserver"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
	"github.com/flaviodemusso/api-gateway/internal/ratelimit"
	"github.com/flaviodemusso/api-gateway/internal/resilience"
	"github.com/flaviodemusso/api-gateway/internal/routing"
	"github.com/redis/go-redis/v9"
)

func TestIntegration_HotReload(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run failed: %v", err)
	}
	defer mr.Close()

	redisClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer redisClient.Close()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	reg := observability.NewRegistry()
	cbMetrics := observability.NewCircuitBreakerMetrics(reg)
	resManager := resilience.NewManager(cbMetrics, resilience.Config{
		Enabled:          true,
		FailureThreshold: 5,
		OpenTimeout:      5 * time.Second,
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("upstream response: " + r.URL.Path))
	}))
	defer upstream.Close()

	// Initial configuration with only /v1 route
	cfg1 := config.Config{
		MaxRequestBodyBytes:    1024 * 1024,
		UpstreamRequestTimeout: 2 * time.Second,
		RateLimit: config.RateLimitConfig{
			Capacity:         100,
			RefillRatePerSec: 100,
			RedisAddr:        mr.Addr(),
			RedisTimeout:     1 * time.Second,
		},
		Routes: []config.Route{
			{
				Name:       "v1-service",
				Method:     "GET",
				PathPrefix: "/v1",
				Upstream:   upstream.URL,
			},
		},
	}

	h1 := buildTestHandlerTree(t, &cfg1, logger, redisClient, reg, resManager)
	snapshot := httpserver.NewHandlerSnapshot(h1)

	gwServer := httptest.NewServer(snapshot)
	defer gwServer.Close()

	// Step 1: Verify /v1 works and /v2 returns 404
	resp1, err := http.Get(gwServer.URL + "/v1/test")
	if err != nil {
		t.Fatalf("GET /v1 failed: %v", err)
	}
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1 status = %d, want 200", resp1.StatusCode)
	}
	resp1.Body.Close()

	resp404, err := http.Get(gwServer.URL + "/v2/test")
	if err != nil {
		t.Fatalf("GET /v2 failed: %v", err)
	}
	if resp404.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /v2 status = %d, want 404", resp404.StatusCode)
	}
	resp404.Body.Close()

	// Step 2: Hot-reload configuration with /v1 and /v2 routes
	cfg2 := config.Config{
		MaxRequestBodyBytes:    1024 * 1024,
		UpstreamRequestTimeout: 2 * time.Second,
		RateLimit: config.RateLimitConfig{
			Capacity:         100,
			RefillRatePerSec: 100,
			RedisAddr:        mr.Addr(),
			RedisTimeout:     1 * time.Second,
		},
		Routes: []config.Route{
			{
				Name:       "v1-service",
				Method:     "GET",
				PathPrefix: "/v1",
				Upstream:   upstream.URL,
			},
			{
				Name:       "v2-service",
				Method:     "GET",
				PathPrefix: "/v2",
				Upstream:   upstream.URL,
			},
		},
	}

	h2 := buildTestHandlerTree(t, &cfg2, logger, redisClient, reg, resManager)
	snapshot.Swap(h2)

	// Step 3: Verify /v2 now works after hot-reload without server restart
	resp2, err := http.Get(gwServer.URL + "/v2/test")
	if err != nil {
		t.Fatalf("GET /v2 after reload failed: %v", err)
	}
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("GET /v2 status after reload = %d, want 200", resp2.StatusCode)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if string(body2) != "upstream response: /v2/test" {
		t.Fatalf("GET /v2 body = %q, want %q", string(body2), "upstream response: /v2/test")
	}

	// Step 4: Verify /v1 still works
	resp1Again, err := http.Get(gwServer.URL + "/v1/test")
	if err != nil {
		t.Fatalf("GET /v1 after reload failed: %v", err)
	}
	if resp1Again.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1 status after reload = %d, want 200", resp1Again.StatusCode)
	}
	resp1Again.Body.Close()
}

func buildTestHandlerTree(
	t *testing.T,
	cfg *config.Config,
	logger *slog.Logger,
	redisClient *redis.Client,
	reg *observability.Registry,
	resManager *resilience.Manager,
) http.Handler {
	t.Helper()
	rateLimiter := ratelimit.New(redisClient, ratelimit.Config{
		Capacity:         cfg.RateLimit.Capacity,
		RefillRatePerSec: cfg.RateLimit.RefillRatePerSec,
		Timeout:          cfg.RateLimit.RedisTimeout,
	}, logger)
	rateLimitMiddleware := ratelimit.Middleware(rateLimiter)

	var routes []routing.Route
	for _, r := range cfg.Routes {
		u := mustParseURL(t, r.Upstream)
		h := proxy.New(u, proxy.Config{
			MaxRequestBodyBytes: cfg.MaxRequestBodyBytes,
			UpstreamTimeout:     cfg.UpstreamRequestTimeout,
		})
		handler := rateLimitMiddleware(h)
		routes = append(routes, routing.Route{
			Method:     r.Method,
			PathPrefix: r.PathPrefix,
			Handler:    handler,
		})
	}
	router := routing.New(routes)
	return observability.Middleware(logger, reg)(router)
}

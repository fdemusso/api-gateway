//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
	"github.com/flaviodemusso/api-gateway/internal/resilience"
	"github.com/flaviodemusso/api-gateway/internal/routing"
)

func TestIntegration_CircuitBreaker(t *testing.T) {
	var statusCode int32 = http.StatusInternalServerError

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := atomic.LoadInt32(&statusCode)
		if code == 0 {
			// Simulate connection dropped/closed
			hj, ok := w.(http.Hijacker)
			if ok {
				conn, _, _ := hj.Hijack()
				_ = conn.Close()
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(int(code))
		_, _ = w.Write([]byte("upstream response"))
	}))
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse upstream URL: %v", err)
	}

	reg := observability.NewRegistry()
	cbMetrics := observability.NewCircuitBreakerMetrics(reg)

	cbCfg := resilience.Config{
		Enabled:                  true,
		FailureThreshold:         2,
		OpenTimeout:              100 * time.Millisecond,
		HalfOpenMaxProbes:        1,
		HalfOpenSuccessThreshold: 1,
		CountHTTP500:             true,
	}

	mgr := resilience.NewManager(cbMetrics, cbCfg)
	mgr.Register("test-upstream", cbCfg)

	resilienceTransport := resilience.NewTransport(http.DefaultTransport)

	proxyHandler := proxy.New(u, proxy.Config{
		MaxRequestBodyBytes: 1048576,
		UpstreamTimeout:     2 * time.Second,
		Transport:           resilienceTransport,
	})

	cbMiddleware := resilience.Middleware(mgr, "test-upstream")

	routes := []routing.Route{
		{
			Method:     http.MethodGet,
			PathPrefix: "/api",
			Handler:    cbMiddleware(proxyHandler),
		},
	}

	router := routing.New(routes)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := observability.Middleware(logger, reg)(router)

	gatewayServer := httptest.NewServer(handler)
	defer gatewayServer.Close()

	client := gatewayServer.Client()

	// 1. Initial 2 requests fail with 500 -> Circuit breaker trips open
	for i := 0; i < 2; i++ {
		req, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+"/api/resource", nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request %d failed: %v", i, err)
		}
		_ = resp.Body.Close()
	}

	// 2. Next request should fail fast with 503 and X-Circuit-Breaker: open header
	req, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+"/api/resource", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("short-circuit request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("short-circuited status = %d, want 503", resp.StatusCode)
	}
	if resp.Header.Get("X-Circuit-Breaker") != "open" {
		t.Errorf("X-Circuit-Breaker header = %q, want 'open'", resp.Header.Get("X-Circuit-Breaker"))
	}
	if resp.Header.Get("X-Upstream") != "test-upstream" {
		t.Errorf("X-Upstream header = %q, want 'test-upstream'", resp.Header.Get("X-Upstream"))
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Errorf("expected Retry-After header to be present")
	}

	var errBody map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&errBody); err != nil {
		t.Fatalf("decode JSON body: %v", err)
	}
	if errBody["error"] != "circuit_breaker_open" {
		t.Errorf("error = %v, want circuit_breaker_open", errBody["error"])
	}

	// 3. Wait for OpenTimeout to transition to Half-Open and restore upstream to healthy (200 OK)
	time.Sleep(150 * time.Millisecond)
	atomic.StoreInt32(&statusCode, http.StatusOK)

	// Probe request succeeds -> Circuit breaker transitions back to Closed
	probeReq, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+"/api/resource", nil)
	probeResp, err := client.Do(probeReq)
	if err != nil {
		t.Fatalf("probe request failed: %v", err)
	}
	defer probeResp.Body.Close()

	if probeResp.StatusCode != http.StatusOK {
		t.Errorf("probe status = %d, want 200 OK", probeResp.StatusCode)
	}

	// 4. Verify Prometheus telemetry exporter output
	rec := httptest.NewRecorder()
	metricsReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reg.Handler().ServeHTTP(rec, metricsReq)

	metricsOutput := rec.Body.String()
	if !strings.Contains(metricsOutput, `circuit_breaker_state{upstream="test-upstream"}`) {
		t.Errorf("metrics missing circuit_breaker_state:\n%s", metricsOutput)
	}
	if !strings.Contains(metricsOutput, `circuit_breaker_trip_total{upstream="test-upstream"} 1`) {
		t.Errorf("metrics missing circuit_breaker_trip_total = 1:\n%s", metricsOutput)
	}
	if !strings.Contains(metricsOutput, `circuit_breaker_requests_short_circuited_total{upstream="test-upstream"} 1`) {
		t.Errorf("metrics missing short_circuited_total = 1:\n%s", metricsOutput)
	}
}

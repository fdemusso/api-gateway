//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/flaviodemusso/api-gateway/internal/apikeys"
	"github.com/flaviodemusso/api-gateway/internal/healthcheck"
	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/platform/config"
	"github.com/flaviodemusso/api-gateway/internal/platform/httpserver"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
	"github.com/flaviodemusso/api-gateway/internal/ratelimit"
	"github.com/flaviodemusso/api-gateway/internal/routing"
	"github.com/redis/go-redis/v9"
)

const (
	maxBodyBytes    = 1024
	upstreamTimeout = 100 * time.Millisecond
)

// buildGateway mirrors cmd/gateway/main.go's composition: one route per
// (method, prefix, upstream) tuple, wrapped in the observability middleware.
func buildGateway(t *testing.T, routes []routing.Route) http.Handler {
	t.Helper()
	return buildGatewayWithRegistry(t, routes, observability.NewRegistry())
}

func buildGatewayWithRegistry(t *testing.T, routes []routing.Route, reg *observability.Registry) http.Handler {
	t.Helper()
	router := routing.New(routes)
	mux := http.NewServeMux()
	mux.Handle("/healthz", healthcheck.Handler())
	mux.Handle("/", router)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return observability.Middleware(logger, reg)(mux)
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse URL %q: %v", raw, err)
	}
	return u
}

type errorBody struct {
	Error     string `json:"error"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func decodeError(t *testing.T, r io.Reader) errorBody {
	t.Helper()
	var body errorBody
	if err := json.NewDecoder(r).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	return body
}

func TestGateway_SuccessPassthrough(t *testing.T) {
	var upstreamGotID string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamGotID = r.Header.Get("X-Request-Id")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("hello"))
	}))
	defer upstream.Close()

	target := mustParseURL(t, upstream.URL)
	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/", Handler: proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: 2 * time.Second})},
	}
	gw := httptest.NewServer(buildGateway(t, routes))
	defer gw.Close()

	resp, err := http.Get(gw.URL + "/anything")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if resp.Header.Get("X-Request-Id") == "" {
		t.Error("expected X-Request-Id response header to be generated")
	}
	if upstreamGotID != resp.Header.Get("X-Request-Id") {
		t.Errorf("upstream saw request id %q, gateway response header had %q", upstreamGotID, resp.Header.Get("X-Request-Id"))
	}
}

func TestGateway_RequestIDPropagatedWhenPresent(t *testing.T) {
	var upstreamGotID string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamGotID = r.Header.Get("X-Request-Id")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	target := mustParseURL(t, upstream.URL)
	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/", Handler: proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: 2 * time.Second})},
	}
	gw := httptest.NewServer(buildGateway(t, routes))
	defer gw.Close()

	req, _ := http.NewRequest(http.MethodGet, gw.URL+"/", nil)
	req.Header.Set("X-Request-Id", "client-supplied-id")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.Header.Get("X-Request-Id") != "client-supplied-id" {
		t.Errorf("response X-Request-Id = %q, want client-supplied-id", resp.Header.Get("X-Request-Id"))
	}
	if upstreamGotID != "client-supplied-id" {
		t.Errorf("upstream saw request id %q, want client-supplied-id", upstreamGotID)
	}
}

func TestGateway_UnknownPathReturns404(t *testing.T) {
	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/api", Handler: http.NotFoundHandler()},
	}
	gw := httptest.NewServer(buildGateway(t, routes))
	defer gw.Close()

	resp, err := http.Get(gw.URL + "/nope")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	body := decodeError(t, resp.Body)
	if body.Error != "not_found" {
		t.Errorf("error = %q, want not_found", body.Error)
	}
	if body.RequestID == "" {
		t.Error("expected non-empty request_id in 404 body")
	}
}

func TestGateway_MethodMismatchReturns404(t *testing.T) {
	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/api", Handler: http.NotFoundHandler()},
	}
	gw := httptest.NewServer(buildGateway(t, routes))
	defer gw.Close()

	resp, err := http.Post(gw.URL+"/api/things", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (not 405)", resp.StatusCode)
	}
}

func TestGateway_OversizedBodyReturns413(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream should not be dialed for oversized body")
	}))
	defer upstream.Close()

	target := mustParseURL(t, upstream.URL)
	routes := []routing.Route{
		{Method: http.MethodPost, PathPrefix: "/", Handler: proxy.New(target, proxy.Config{MaxRequestBodyBytes: 10, UpstreamTimeout: 2 * time.Second})},
	}
	gw := httptest.NewServer(buildGateway(t, routes))
	defer gw.Close()

	resp, err := http.Post(gw.URL+"/", "application/octet-stream", bytes.NewReader(make([]byte, 1000)))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", resp.StatusCode)
	}
	body := decodeError(t, resp.Body)
	if body.Error != "request_entity_too_large" {
		t.Errorf("error = %q, want request_entity_too_large", body.Error)
	}
}

func TestGateway_UnreachableUpstreamReturns502(t *testing.T) {
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	target := mustParseURL(t, closed.URL)
	closed.Close()

	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/", Handler: proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: 2 * time.Second})},
	}
	gw := httptest.NewServer(buildGateway(t, routes))
	defer gw.Close()

	resp, err := http.Get(gw.URL + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	body := decodeError(t, resp.Body)
	if body.Error != "bad_gateway" {
		t.Errorf("error = %q, want bad_gateway", body.Error)
	}
}

func TestGateway_SlowUpstreamReturns504(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	target := mustParseURL(t, upstream.URL)
	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/", Handler: proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: upstreamTimeout})},
	}
	gw := httptest.NewServer(buildGateway(t, routes))
	defer gw.Close()

	resp, err := http.Get(gw.URL + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504", resp.StatusCode)
	}
	body := decodeError(t, resp.Body)
	if body.Error != "gateway_timeout" {
		t.Errorf("error = %q, want gateway_timeout", body.Error)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

func waitForListening(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			conn.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server never started listening on %s", addr)
}

func TestGateway_ShutdownDrainsInFlightRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	target := mustParseURL(t, upstream.URL)
	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/", Handler: proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: 5 * time.Second})},
	}
	handler := buildGateway(t, routes)

	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- httpserver.Run(ctx, addr, handler, 2*time.Second) }()
	waitForListening(t, addr)

	respErr := make(chan error, 1)
	go func() {
		resp, err := http.Get(fmt.Sprintf("http://%s/", addr))
		if err == nil {
			resp.Body.Close()
		}
		respErr <- err
	}()

	<-started
	cancel()
	time.Sleep(50 * time.Millisecond)
	close(release)

	if err := <-respErr; err != nil {
		t.Errorf("in-flight request failed across shutdown: %v", err)
	}
	if err := <-runErr; err != nil {
		t.Errorf("Run returned error: %v", err)
	}
}

func TestGateway_Healthz(t *testing.T) {
	gw := httptest.NewServer(buildGateway(t, nil))
	defer gw.Close()

	resp, err := http.Get(gw.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	buf, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(buf), `"status":"ok"`) {
		t.Errorf("body = %q, want status ok", buf)
	}
}

// TestGateway_ConfigRoutesComposeWithRoutingPrecedence locks the contract
// between config.Load's route-table guarantees (canonical prefixes, no
// duplicate (method, prefix) pairs) and routing.New's longest-prefix
// precedence: a config-loaded table must resolve unambiguously.
func TestGateway_ConfigRoutesComposeWithRoutingPrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.yaml")
	body := `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/api"
    upstream: "http://localhost:9000"
  - name: "users"
    method: "GET"
    path_prefix: "/api/users"
    upstream: "http://localhost:9001"
  - name: "admin"
    method: "GET"
    path_prefix: "/api/admin"
    upstream: "http://localhost:9002"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	routes := make([]routing.Route, len(cfg.Routes))
	for i, r := range cfg.Routes {
		name := r.Name
		routes[i] = routing.Route{
			Method:     r.Method,
			PathPrefix: r.PathPrefix,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Matched-Route", name)
				w.WriteHeader(http.StatusOK)
			}),
		}
	}

	gw := httptest.NewServer(routing.New(routes))
	defer gw.Close()

	cases := []struct {
		path string
		want string
	}{
		{"/api/users/42", "users"},
		{"/api/admin/settings", "admin"},
		{"/api/health", "root"},
		{"/api/users", "users"},
	}
	for _, tc := range cases {
		resp, err := http.Get(gw.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("X-Matched-Route"); got != tc.want {
			t.Errorf("GET %s matched route %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestGateway_MetricsEndpointExposesTelemetry(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	reg := observability.NewRegistry()
	target := mustParseURL(t, upstream.URL)
	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/api/users", Handler: proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: 2 * time.Second})},
	}

	gw := httptest.NewServer(buildGatewayWithRegistry(t, routes, reg))
	defer gw.Close()

	metricsGw := httptest.NewServer(reg.Handler())
	defer metricsGw.Close()

	// 1. Success request
	resp1, err := http.Get(gw.URL + "/api/users/123")
	if err != nil {
		t.Fatalf("GET /api/users/123: %v", err)
	}
	resp1.Body.Close()

	// 2. Unmatched request
	resp2, err := http.Get(gw.URL + "/unmatched-path")
	if err != nil {
		t.Fatalf("GET /unmatched-path: %v", err)
	}
	resp2.Body.Close()

	// Scrape metrics
	mResp, err := http.Get(metricsGw.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer mResp.Body.Close()

	bodyBytes, _ := io.ReadAll(mResp.Body)
	body := string(bodyBytes)

	if !strings.Contains(body, `requests_total{outcome="no_route_match",route="unmatched",upstream="none"} 1`) {
		t.Errorf("metrics output missing no_route_match sample:\n%s", body)
	}
	if !strings.Contains(body, `requests_total{outcome="success",route="/api/users",upstream="`+target.Host+`"} 1`) {
		t.Errorf("metrics output missing success sample:\n%s", body)
	}
}

func TestGateway_RateLimitingEnforced(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	defer mr.Close()

	redisClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer redisClient.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	reg := observability.NewRegistry()
	target := mustParseURL(t, upstream.URL)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	rateLimiter := ratelimit.New(redisClient, ratelimit.Config{
		Capacity:         1.0,
		RefillRatePerSec: 1.0,
		Timeout:          200 * time.Millisecond,
	}, logger)
	rateLimitMiddleware := ratelimit.Middleware(rateLimiter)
	validKeyHash := func(k string) string {
		sum := sha256.Sum256([]byte(k))
		return hex.EncodeToString(sum[:])
	}("valid-key")
	apiKeyMiddleware := apikeys.Middleware([]apikeys.Client{
		{ID: "client-test", KeyHashSHA256: validKeyHash, Enabled: true, Tier: "standard"},
	})

	proxyHandler := proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: 2 * time.Second})

	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/api", Handler: apiKeyMiddleware(rateLimitMiddleware(proxyHandler))},
	}

	gw := httptest.NewServer(buildGatewayWithRegistry(t, routes, reg))
	defer gw.Close()

	// Request 1: Valid key, 1st request -> 200 OK
	req1, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/data", nil)
	req1.Header.Set("X-API-Key", "valid-key")
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatalf("req1: %v", err)
	}
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Errorf("req1 status = %d, want 200", resp1.StatusCode)
	}

	// Request 2: Valid key, 2nd request immediately -> 429 Too Many Requests
	req2, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/data", nil)
	req2.Header.Set("X-API-Key", "valid-key")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("req2: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusTooManyRequests {
		t.Errorf("req2 status = %d, want 429", resp2.StatusCode)
	}
	if resp2.Header.Get("Retry-After") == "" {
		t.Errorf("expected Retry-After header on 429 response")
	}

	// Verify metrics recorded outcome="rate_limited"
	metricsGw := httptest.NewServer(reg.Handler())
	defer metricsGw.Close()
	mResp, err := http.Get(metricsGw.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer mResp.Body.Close()
	mBody, _ := io.ReadAll(mResp.Body)
	if !strings.Contains(string(mBody), `outcome="rate_limited"`) {
		t.Errorf("metrics missing outcome=\"rate_limited\":\n%s", mBody)
	}
}

func TestGateway_RateLimiting_FailOpenOnRedisOutage(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	addr := mr.Addr()
	mr.Close() // Simulate Redis outage

	redisClient := redis.NewClient(&redis.Options{
		Addr:        addr,
		DialTimeout: 50 * time.Millisecond,
	})
	defer redisClient.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("upstream response"))
	}))
	defer upstream.Close()

	reg := observability.NewRegistry()
	target := mustParseURL(t, upstream.URL)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	rateLimiter := ratelimit.New(redisClient, ratelimit.Config{
		Capacity:         1.0,
		RefillRatePerSec: 1.0,
		Timeout:          50 * time.Millisecond,
	}, logger)
	rateLimitMiddleware := ratelimit.Middleware(rateLimiter)
	sum := sha256.Sum256([]byte("valid-key"))
	validKeyHash := hex.EncodeToString(sum[:])
	apiKeyMiddleware := apikeys.Middleware([]apikeys.Client{
		{ID: "client-test", KeyHashSHA256: validKeyHash, Enabled: true, Tier: "standard"},
	})

	proxyHandler := proxy.New(target, proxy.Config{MaxRequestBodyBytes: maxBodyBytes, UpstreamTimeout: 2 * time.Second})

	routes := []routing.Route{
		{Method: http.MethodGet, PathPrefix: "/api", Handler: apiKeyMiddleware(rateLimitMiddleware(proxyHandler))},
	}

	gw := httptest.NewServer(buildGatewayWithRegistry(t, routes, reg))
	defer gw.Close()

	req, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/data", nil)
	req.Header.Set("X-API-Key", "valid-key")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("req: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200 (fail open)", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") != "" {
		t.Errorf("Retry-After header should NOT be present on fail open")
	}

	body, _ := io.ReadAll(resp.Body)
	if string(body) != "upstream response" {
		t.Errorf("body = %q, want upstream response", string(body))
	}

	// Verify metrics recorded outcome="rate_limit_backend_unavailable"
	metricsGw := httptest.NewServer(reg.Handler())
	defer metricsGw.Close()
	mResp, err := http.Get(metricsGw.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer mResp.Body.Close()
	mBody, _ := io.ReadAll(mResp.Body)
	if !strings.Contains(string(mBody), `outcome="rate_limit_backend_unavailable"`) {
		t.Errorf("metrics missing outcome=\"rate_limit_backend_unavailable\":\n%s", mBody)
	}
}


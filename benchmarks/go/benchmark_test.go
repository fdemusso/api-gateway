package benchmarks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/apikeys"
	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
	"github.com/flaviodemusso/api-gateway/internal/ratelimit"
	"github.com/flaviodemusso/api-gateway/internal/routing"
	"github.com/redis/go-redis/v9"
)

type noopRedis struct{}

func (n *noopRedis) Eval(ctx context.Context, script string, keys []string, args ...interface{}) *redis.Cmd {
	cmd := redis.NewCmd(ctx)
	cmd.SetVal([]interface{}{int64(1), int64(0)})
	return cmd
}

func (n *noopRedis) EvalSha(ctx context.Context, sha string, keys []string, args ...interface{}) *redis.Cmd {
	cmd := redis.NewCmd(ctx)
	cmd.SetVal([]interface{}{int64(1), int64(0)})
	return cmd
}

func (n *noopRedis) EvalRO(ctx context.Context, script string, keys []string, args ...interface{}) *redis.Cmd {
	cmd := redis.NewCmd(ctx)
	cmd.SetVal([]interface{}{int64(1), int64(0)})
	return cmd
}

func (n *noopRedis) EvalShaRO(ctx context.Context, sha string, keys []string, args ...interface{}) *redis.Cmd {
	cmd := redis.NewCmd(ctx)
	cmd.SetVal([]interface{}{int64(1), int64(0)})
	return cmd
}

func (n *noopRedis) ScriptExists(ctx context.Context, hashes ...string) *redis.BoolSliceCmd {
	cmd := redis.NewBoolSliceCmd(ctx)
	cmd.SetVal([]bool{true})
	return cmd
}

func (n *noopRedis) ScriptLoad(ctx context.Context, script string) *redis.StringCmd {
	cmd := redis.NewStringCmd(ctx)
	cmd.SetVal("dummy-sha")
	return cmd
}

func setupBenchmarkGateway(b *testing.B) http.Handler {
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	b.Cleanup(upstreamServer.Close)

	targetURL, err := url.Parse(upstreamServer.URL)
	if err != nil {
		b.Fatalf("failed to parse upstream url: %v", err)
	}

	proxyHandler := proxy.New(targetURL, proxy.Config{
		MaxRequestBodyBytes: 1048576,
		UpstreamTimeout:     5 * time.Second,
	})

	limiter := ratelimit.New(&noopRedis{}, ratelimit.Config{
		Capacity:         1000000,
		RefillRatePerSec: 100000,
		Timeout:          100 * time.Millisecond,
	}, nil)

	rateLimitMiddleware := ratelimit.Middleware(limiter)
	sum1 := sha256.Sum256([]byte("dev-key-12345"))
	sum2 := sha256.Sum256([]byte("dev-key-67890"))
	clients := []apikeys.Client{
		{ID: "client-1", KeyHashSHA256: hex.EncodeToString(sum1[:]), Enabled: true, Tier: "standard"},
		{ID: "client-2", KeyHashSHA256: hex.EncodeToString(sum2[:]), Enabled: true, Tier: "standard"},
	}
	apiKeyMiddleware := apikeys.Middleware(clients)

	routes := []routing.Route{
		{
			Method:     "GET",
			PathPrefix: "/api",
			Handler:    apiKeyMiddleware(rateLimitMiddleware(proxyHandler)),
		},
		{
			Method:     "GET",
			PathPrefix: "/api/users",
			Handler:    apiKeyMiddleware(rateLimitMiddleware(proxyHandler)),
		},
	}
	router := routing.New(routes)

	reg := observability.NewRegistry()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return observability.Middleware(logger, reg)(router)
}

// BenchmarkGatewayThroughput measures end-to-end proxying throughput through the complete pipeline.
func BenchmarkGatewayThroughput(b *testing.B) {
	handler := setupBenchmarkGateway(b)
	server := httptest.NewServer(handler)
	b.Cleanup(server.Close)

	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        1000,
			MaxIdleConnsPerHost: 500,
		},
	}

	b.ResetTimer()
	b.ReportAllocs()

	b.RunParallel(func(pb *testing.PB) {
		req, _ := http.NewRequest("GET", server.URL+"/api/users/42", nil)
		req.Header.Set("X-API-Key", "dev-key-12345")
		for pb.Next() {
			resp, err := client.Do(req)
			if err != nil {
				b.Errorf("request failed: %v", err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	})
}

// BenchmarkRoutingMatch measures routing table resolution speed.
func BenchmarkRoutingMatch(b *testing.B) {
	dummyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	routes := []routing.Route{
		{Method: "GET", PathPrefix: "/api", Handler: dummyHandler},
		{Method: "GET", PathPrefix: "/api/users", Handler: dummyHandler},
		{Method: "GET", PathPrefix: "/api/admin", Handler: dummyHandler},
	}
	router := routing.New(routes)

	rec := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/users/123", nil)

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		router.ServeHTTP(rec, req)
	}
}

// BenchmarkAPIKeyAuth measures constant-time API key validation overhead.
func BenchmarkAPIKeyAuth(b *testing.B) {
	dummyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	sum1 := sha256.Sum256([]byte("dev-key-12345"))
	sum2 := sha256.Sum256([]byte("dev-key-67890"))
	clients := []apikeys.Client{
		{ID: "client-1", KeyHashSHA256: hex.EncodeToString(sum1[:]), Enabled: true, Tier: "standard"},
		{ID: "client-2", KeyHashSHA256: hex.EncodeToString(sum2[:]), Enabled: true, Tier: "standard"},
	}
	mw := apikeys.Middleware(clients)
	handler := mw(dummyHandler)

	rec := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api", nil)
	req.Header.Set("X-API-Key", "dev-key-12345")

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		handler.ServeHTTP(rec, req)
	}
}

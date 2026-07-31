//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/apikeys"
	"github.com/flaviodemusso/api-gateway/internal/healthcheck"
	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
	"github.com/flaviodemusso/api-gateway/internal/routing"
)

func hashKey(k string) string {
	sum := sha256.Sum256([]byte(k))
	return hex.EncodeToString(sum[:])
}

func TestIntegration_APIKeys(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("upstream response"))
	}))
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse upstream URL: %v", err)
	}

	proxyHandler := proxy.New(u, proxy.Config{
		MaxRequestBodyBytes: 1048576,
		UpstreamTimeout:     5 * time.Second,
	})

	clients := []apikeys.Client{
		{ID: "client-1", KeyHashSHA256: hashKey("valid-secret-key-1"), Enabled: true, Tier: "premium"},
		{ID: "client-2", KeyHashSHA256: hashKey("valid-secret-key-2"), Enabled: false, Tier: "basic"},
	}
	apiKeyMW := apikeys.Middleware(clients)

	routes := []routing.Route{
		{
			Method:     http.MethodGet,
			PathPrefix: "/api",
			Handler:    apiKeyMW(proxyHandler),
		},
		{
			Method:     http.MethodGet,
			PathPrefix: "/public",
			Handler:    proxyHandler,
		},
	}

	router := routing.New(routes)
	mux := http.NewServeMux()
	mux.Handle("/healthz", healthcheck.Handler())
	mux.Handle("/", router)

	reg := observability.NewRegistry()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := observability.Middleware(logger, reg)(mux)

	gatewayServer := httptest.NewServer(handler)
	defer gatewayServer.Close()

	client := gatewayServer.Client()

	t.Run("valid key proxies request", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/api/hello", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("X-API-Key", "valid-secret-key-1")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
		}

		body, _ := io.ReadAll(resp.Body)
		if string(body) != "upstream response" {
			t.Errorf("body = %q, want 'upstream response'", string(body))
		}
	})

	t.Run("missing key returns 401 and unauthorized outcome metric", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/api/hello", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
		}
		if resp.Header.Get("X-Request-Id") == "" {
			t.Errorf("expected X-Request-Id header to be set")
		}

		var errEnvelope map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&errEnvelope); err != nil {
			t.Fatalf("decode JSON error envelope: %v", err)
		}
		if errEnvelope["error"] != "unauthorized" {
			t.Errorf("error = %v, want unauthorized", errEnvelope["error"])
		}
	})

	t.Run("invalid key returns 401", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/api/hello", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("X-API-Key", "invalid-key")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
		}
	})

	t.Run("disabled client returns 401", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/api/hello", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("X-API-Key", "valid-secret-key-2")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
		}
	})

	t.Run("public route bypasses auth", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/public/hello", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
		}
	})

	t.Run("verify metrics recording", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		reg.Handler().ServeHTTP(rec, req)

		metricsOutput := rec.Body.String()
		if !strings.Contains(metricsOutput, `outcome="success"`) {
			t.Errorf("metrics output missing outcome=success:\n%s", metricsOutput)
		}
		if !strings.Contains(metricsOutput, `outcome="unauthorized"`) {
			t.Errorf("metrics output missing outcome=unauthorized:\n%s", metricsOutput)
		}
	})
}


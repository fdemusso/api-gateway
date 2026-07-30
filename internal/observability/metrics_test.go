package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestMetrics_ObserveAndExpose(t *testing.T) {
	reg := NewRegistry()
	reg.Observe("/api/v1/users", "backend:8080", "success", 0.05)
	reg.Observe("/api/v1/users", "backend:8080", "success", 0.15)
	reg.Observe("unmatched", "none", "no_route_match", 0.001)

	handler := reg.Handler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q, want text/plain...", ct)
	}

	body := rec.Body.String()
	expectedLines := []string{
		"# HELP requests_total Total number of HTTP requests processed.",
		"# TYPE requests_total counter",
		`requests_total{outcome="no_route_match",route="unmatched",upstream="none"} 1`,
		`requests_total{outcome="success",route="/api/v1/users",upstream="backend:8080"} 2`,
		"# HELP request_duration_seconds_total Total duration of HTTP requests in seconds.",
		"# TYPE request_duration_seconds_total counter",
		`request_duration_seconds_total{outcome="no_route_match",route="unmatched",upstream="none"} 0.001`,
		`request_duration_seconds_total{outcome="success",route="/api/v1/users",upstream="backend:8080"} 0.2`,
		"# HELP request_duration_seconds Request duration histogram in seconds.",
		"# TYPE request_duration_seconds histogram",
		`request_duration_seconds_bucket{outcome="no_route_match",route="unmatched",upstream="none",le="0.001"} 1`,
		`request_duration_seconds_bucket{outcome="no_route_match",route="unmatched",upstream="none",le="+Inf"} 1`,
		`request_duration_seconds_count{outcome="no_route_match",route="unmatched",upstream="none"} 1`,
		`request_duration_seconds_bucket{outcome="success",route="/api/v1/users",upstream="backend:8080",le="0.05"} 1`,
		`request_duration_seconds_bucket{outcome="success",route="/api/v1/users",upstream="backend:8080",le="0.25"} 2`,
		`request_duration_seconds_bucket{outcome="success",route="/api/v1/users",upstream="backend:8080",le="+Inf"} 2`,
		`request_duration_seconds_count{outcome="success",route="/api/v1/users",upstream="backend:8080"} 2`,
	}

	for _, line := range expectedLines {
		if !strings.Contains(body, line) {
			t.Errorf("body missing expected line %q. Full body:\n%s", line, body)
		}
	}
}

func TestMetrics_ConcurrentObserves(t *testing.T) {
	reg := NewRegistry()
	var wg sync.WaitGroup

	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg.Observe("/api", "host:8080", "success", 0.01)
		}()
	}
	wg.Wait()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reg.Handler().ServeHTTP(rec, req)

	if !strings.Contains(rec.Body.String(), `requests_total{outcome="success",route="/api",upstream="host:8080"} 100`) {
		t.Errorf("unexpected body content:\n%s", rec.Body.String())
	}
}

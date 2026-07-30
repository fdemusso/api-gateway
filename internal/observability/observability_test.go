package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
)

func newTestLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, nil))
}

func TestMiddleware_GeneratesIDWhenAbsent(t *testing.T) {
	var buf bytes.Buffer
	logger := newTestLogger(&buf)
	reg := NewRegistry()

	var seenID string
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		seenID = w.Header().Get("X-Request-Id")
	})
	h := Middleware(logger, reg)(next)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if seenID == "" {
		t.Fatal("expected a generated request id, got empty")
	}
	if rec.Header().Get("X-Request-Id") != seenID {
		t.Errorf("response header X-Request-Id = %q, want %q", rec.Header().Get("X-Request-Id"), seenID)
	}
}

func TestMiddleware_PropagatesIncomingID(t *testing.T) {
	var buf bytes.Buffer
	logger := newTestLogger(&buf)
	reg := NewRegistry()

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	h := Middleware(logger, reg)(next)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-Id", "incoming-id")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("X-Request-Id"); got != "incoming-id" {
		t.Errorf("X-Request-Id = %q, want incoming-id", got)
	}
}

func TestMiddleware_LogLineContainsAllFieldsAndRecordsMetrics(t *testing.T) {
	var buf bytes.Buffer
	logger := newTestLogger(&buf)
	reg := NewRegistry()

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if rec, ok := w.(interface{ RecordUpstream(string) }); ok {
			rec.RecordUpstream("localhost:9000")
		}
		if rec, ok := w.(interface{ RecordRoute(string) }); ok {
			rec.RecordRoute("/api/v1")
		}
		w.WriteHeader(http.StatusOK)
	})
	h := Middleware(logger, reg)(next)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	req.Header.Set("X-Request-Id", "req-log")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var line map[string]any
	dec := json.NewDecoder(strings.NewReader(buf.String()))
	if err := dec.Decode(&line); err != nil {
		t.Fatalf("decode log line: %v", err)
	}

	for _, field := range []string{"method", "path", "route", "status", "latency", "upstream", "request_id", "outcome"} {
		if _, ok := line[field]; !ok {
			t.Errorf("log line missing field %q: %v", field, line)
		}
	}
	if line["upstream"] != "localhost:9000" {
		t.Errorf("upstream = %v, want localhost:9000", line["upstream"])
	}
	if line["route"] != "/api/v1" {
		t.Errorf("route = %v, want /api/v1", line["route"])
	}
	if line["request_id"] != "req-log" {
		t.Errorf("request_id = %v, want req-log", line["request_id"])
	}
	if line["outcome"] != "success" {
		t.Errorf("outcome = %v, want success", line["outcome"])
	}

	recM := httptest.NewRecorder()
	reqM := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reg.Handler().ServeHTTP(recM, reqM)
	if !strings.Contains(recM.Body.String(), `requests_total{outcome="success",route="/api/v1",upstream="localhost:9000"} 1`) {
		t.Errorf("metrics body missing recorded metric:\n%s", recM.Body.String())
	}
}

func TestClassifyOutcome(t *testing.T) {
	tests := []struct {
		ctx           context.Context
		name          string
		status        int
		routeRecorded string
		upRecorded    string
		wantOutcome   string
		wantRoute     string
		wantUpstream  string
	}{
		{
			ctx:           context.Background(),
			name:          "unauthorized",
			status:        http.StatusUnauthorized,
			routeRecorded: "/api",
			upRecorded:    "",
			wantOutcome:   "unauthorized",
			wantRoute:     "/api",
			wantUpstream:  "none",
		},
		{
			ctx:           context.Background(),
			name:          "rate_limited",
			status:        http.StatusTooManyRequests,
			routeRecorded: "/api",
			upRecorded:    "",
			wantOutcome:   "rate_limited",
			wantRoute:     "/api",
			wantUpstream:  "none",
		},
		{
			ctx:           context.Background(),
			name:          "no_route_match",
			status:        http.StatusNotFound,
			routeRecorded: "",
			upRecorded:    "",
			wantOutcome:   "no_route_match",
			wantRoute:     "unmatched",
			wantUpstream:  "none",
		},
		{
			ctx:           context.Background(),
			name:          "404 with matched route treated as success",
			status:        http.StatusNotFound,
			routeRecorded: "/api",
			upRecorded:    "backend:8080",
			wantOutcome:   "success",
			wantRoute:     "/api",
			wantUpstream:  "backend:8080",
		},
		{
			ctx:           context.Background(),
			name:          "request_body_too_large",
			status:        http.StatusRequestEntityTooLarge,
			routeRecorded: "",
			upRecorded:    "",
			wantOutcome:   "request_body_too_large",
			wantRoute:     "unmatched",
			wantUpstream:  "none",
		},
		{
			ctx:           context.Background(),
			name:          "upstream_unreachable",
			status:        http.StatusBadGateway,
			routeRecorded: "/api",
			upRecorded:    "backend:8080",
			wantOutcome:   "upstream_unreachable",
			wantRoute:     "/api",
			wantUpstream:  "backend:8080",
		},
		{
			ctx:           context.Background(),
			name:          "upstream_timeout",
			status:        http.StatusGatewayTimeout,
			routeRecorded: "/api",
			upRecorded:    "backend:8080",
			wantOutcome:   "upstream_timeout",
			wantRoute:     "/api",
			wantUpstream:  "backend:8080",
		},
		{
			ctx:           context.Background(),
			name:          "success default",
			status:        http.StatusOK,
			routeRecorded: "/api/users",
			upRecorded:    "user-svc:8080",
			wantOutcome:   "success",
			wantRoute:     "/api/users",
			wantUpstream:  "user-svc:8080",
		},
		{
			ctx:           ctxkeys.WithOutcome(context.Background(), "rate_limit_backend_unavailable"),
			name:          "context outcome override",
			status:        http.StatusOK,
			routeRecorded: "/api",
			upRecorded:    "backend:8080",
			wantOutcome:   "rate_limit_backend_unavailable",
			wantRoute:     "/api",
			wantUpstream:  "backend:8080",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome, rLabel, uLabel := classifyOutcome(tt.ctx, tt.status, tt.routeRecorded, tt.upRecorded)
			if outcome != tt.wantOutcome {
				t.Errorf("outcome = %q, want %q", outcome, tt.wantOutcome)
			}
			if rLabel != tt.wantRoute {
				t.Errorf("route = %q, want %q", rLabel, tt.wantRoute)
			}
			if uLabel != tt.wantUpstream {
				t.Errorf("upstream = %q, want %q", uLabel, tt.wantUpstream)
			}
		})
	}
}

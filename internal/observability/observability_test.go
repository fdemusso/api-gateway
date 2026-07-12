package observability

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, nil))
}

func TestMiddleware_GeneratesIDWhenAbsent(t *testing.T) {
	var buf bytes.Buffer
	logger := newTestLogger(&buf)

	var seenID string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenID = w.Header().Get("X-Request-Id")
	})
	h := Middleware(logger)(next)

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

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	h := Middleware(logger)(next)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-Id", "incoming-id")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("X-Request-Id"); got != "incoming-id" {
		t.Errorf("X-Request-Id = %q, want incoming-id", got)
	}
}

func TestMiddleware_LogLineContainsAllFields(t *testing.T) {
	var buf bytes.Buffer
	logger := newTestLogger(&buf)

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec, ok := w.(interface{ RecordUpstream(string) }); ok {
			rec.RecordUpstream("localhost:9000")
		}
		w.WriteHeader(http.StatusTeapot)
	})
	h := Middleware(logger)(next)

	req := httptest.NewRequest(http.MethodGet, "/foo", nil)
	req.Header.Set("X-Request-Id", "req-log")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var line map[string]any
	dec := json.NewDecoder(strings.NewReader(buf.String()))
	if err := dec.Decode(&line); err != nil {
		t.Fatalf("decode log line: %v", err)
	}

	for _, field := range []string{"method", "path", "status", "latency", "upstream", "request_id"} {
		if _, ok := line[field]; !ok {
			t.Errorf("log line missing field %q: %v", field, line)
		}
	}
	if line["upstream"] != "localhost:9000" {
		t.Errorf("upstream = %v, want localhost:9000", line["upstream"])
	}
	if line["request_id"] != "req-log" {
		t.Errorf("request_id = %v, want req-log", line["request_id"])
	}
	if line["status"].(float64) != float64(http.StatusTeapot) {
		t.Errorf("status = %v, want %d", line["status"], http.StatusTeapot)
	}
}

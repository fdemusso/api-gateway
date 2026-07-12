package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
)

type fakeRecorder struct {
	http.ResponseWriter
	upstream string
}

func (f *fakeRecorder) RecordUpstream(host string) { f.upstream = host }

func withRequestID(r *http.Request, id string) *http.Request {
	return r.WithContext(ctxkeys.WithRequestID(r.Context(), id))
}

func TestNew_SuccessPassthrough(t *testing.T) {
	var gotRequestID string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRequestID = r.Header.Get("X-Request-Id")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	target, _ := url.Parse(upstream.URL)
	h := New(target, Config{MaxRequestBodyBytes: 1024, UpstreamTimeout: time.Second})

	req := httptest.NewRequest(http.MethodGet, "/anything", nil)
	req = withRequestID(req, "req-abc")
	rec := httptest.NewRecorder()
	fr := &fakeRecorder{ResponseWriter: rec}

	h.ServeHTTP(fr, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if gotRequestID != "req-abc" {
		t.Errorf("upstream received X-Request-Id = %q, want req-abc", gotRequestID)
	}
	if fr.upstream != target.Host {
		t.Errorf("RecordUpstream got %q, want %q", fr.upstream, target.Host)
	}
}

func TestNew_TimeoutReturns504(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	target, _ := url.Parse(upstream.URL)
	h := New(target, Config{MaxRequestBodyBytes: 1024, UpstreamTimeout: 10 * time.Millisecond})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = withRequestID(req, "req-timeout")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504", rec.Code)
	}
	assertErrorBody(t, rec, "gateway_timeout", "req-timeout")
}

func TestNew_UnreachableReturns502(t *testing.T) {
	// Bind then immediately close to get a target nobody listens on.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	target, _ := url.Parse(closed.URL)
	closed.Close()

	h := New(target, Config{MaxRequestBodyBytes: 1024, UpstreamTimeout: time.Second})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = withRequestID(req, "req-unreachable")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	assertErrorBody(t, rec, "bad_gateway", "req-unreachable")
}

func TestNew_OversizedContentLengthReturns413(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream should not be dialed for oversized body")
	}))
	defer upstream.Close()

	target, _ := url.Parse(upstream.URL)
	h := New(target, Config{MaxRequestBodyBytes: 10, UpstreamTimeout: time.Second})

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.ContentLength = 1000
	req = withRequestID(req, "req-big")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	assertErrorBody(t, rec, "request_entity_too_large", "req-big")
}

func assertErrorBody(t *testing.T, rec *httptest.ResponseRecorder, wantCode, wantRequestID string) {
	t.Helper()
	var body struct {
		Error     string `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	if body.Error != wantCode {
		t.Errorf("error code = %q, want %q", body.Error, wantCode)
	}
	if body.RequestID != wantRequestID {
		t.Errorf("request_id = %q, want %q", body.RequestID, wantRequestID)
	}
}

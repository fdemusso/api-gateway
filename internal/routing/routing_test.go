package routing

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
)

func TestNew_MatchDelegates(t *testing.T) {
	called := false
	routes := []Route{
		{Method: http.MethodGet, PathPrefix: "/api/", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})},
	}
	h := New(routes)

	req := httptest.NewRequest(http.MethodGet, "/api/things", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if !called {
		t.Fatal("matched handler was not called")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestNew_MethodMismatchReturns404NotFound(t *testing.T) {
	routes := []Route{
		{Method: http.MethodGet, PathPrefix: "/api/", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("handler should not be called on method mismatch")
		})},
	}
	h := New(routes)

	req := httptest.NewRequest(http.MethodPost, "/api/things", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (not 405)", rec.Code)
	}
}

func TestNew_UnknownPathReturns404(t *testing.T) {
	h := New([]Route{{Method: http.MethodGet, PathPrefix: "/api/", Handler: http.NotFoundHandler()}})

	req := httptest.NewRequest(http.MethodGet, "/nope", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestNew_404BodyCarriesRequestID(t *testing.T) {
	h := New(nil)

	req := httptest.NewRequest(http.MethodGet, "/nope", nil)
	req = req.WithContext(ctxkeys.WithRequestID(req.Context(), "req-404"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var body struct {
		Error     string `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	if body.Error != "not_found" {
		t.Errorf("error = %q, want not_found", body.Error)
	}
	if body.RequestID != "req-404" {
		t.Errorf("request_id = %q, want req-404", body.RequestID)
	}
}

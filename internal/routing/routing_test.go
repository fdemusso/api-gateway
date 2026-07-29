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
		{Method: http.MethodGet, PathPrefix: "/api", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		{Method: http.MethodGet, PathPrefix: "/api", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	h := New([]Route{{Method: http.MethodGet, PathPrefix: "/api", Handler: http.NotFoundHandler()}})

	req := httptest.NewRequest(http.MethodGet, "/nope", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestNew_SegmentBoundary_StringGrazingRejected(t *testing.T) {
	h := New([]Route{{Method: http.MethodGet, PathPrefix: "/api", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not be called: /apikey does not share a segment boundary with /api")
	})}})

	req := httptest.NewRequest(http.MethodGet, "/apikey", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestNew_LongestPrefixPrecedence_OrderIndependent(t *testing.T) {
	named := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Route", name)
			w.WriteHeader(http.StatusOK)
		})
	}

	cases := []struct {
		path      string
		wantRoute string
	}{
		{"/api/users/42", "api-users"},
		{"/api/admin/settings", "api-admin"},
		{"/api/health", "api"},
	}

	orderings := [][]Route{
		{
			{Method: http.MethodGet, PathPrefix: "/api", Handler: named("api")},
			{Method: http.MethodGet, PathPrefix: "/api/users", Handler: named("api-users")},
			{Method: http.MethodGet, PathPrefix: "/api/admin", Handler: named("api-admin")},
		},
		{
			{Method: http.MethodGet, PathPrefix: "/api/admin", Handler: named("api-admin")},
			{Method: http.MethodGet, PathPrefix: "/api/users", Handler: named("api-users")},
			{Method: http.MethodGet, PathPrefix: "/api", Handler: named("api")},
		},
	}

	for oi, routes := range orderings {
		h := New(routes)
		for _, tc := range cases {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if got := rec.Header().Get("X-Route"); got != tc.wantRoute {
				t.Errorf("ordering %d, path %s: route = %q, want %q", oi, tc.path, got, tc.wantRoute)
			}
		}
	}
}

func TestNew_MethodSpecificRoute_OtherMethodsNotMatched(t *testing.T) {
	h := New([]Route{{Method: http.MethodGet, PathPrefix: "/api/users", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not be called: route is GET-only")
	})}})

	req := httptest.NewRequest(http.MethodPost, "/api/users", nil)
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

type testRouteRecorder struct {
	httptest.ResponseRecorder
	recorded string
}

func (r *testRouteRecorder) RecordRoute(prefix string) {
	r.recorded = prefix
}

func TestNew_CallsRouteRecorder(t *testing.T) {
	routes := []Route{
		{Method: http.MethodGet, PathPrefix: "/api/v1", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})},
	}
	h := New(routes)

	rec := &testRouteRecorder{ResponseRecorder: *httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	h.ServeHTTP(rec, req)

	if rec.recorded != "/api/v1" {
		t.Errorf("recorded route = %q, want /api/v1", rec.recorded)
	}
}

package apikeys

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMiddleware_ValidKey(t *testing.T) {
	validKeys := []string{"secret-key-1", "secret-key-2"}
	mw := Middleware(validKeys)

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
	})

	h := mw(next)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-API-Key", "secret-key-2")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if !nextCalled {
		t.Errorf("expected next handler to be called for valid API key")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("got status %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestMiddleware_MissingHeader(t *testing.T) {
	validKeys := []string{"secret-key-1"}
	mw := Middleware(validKeys)

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
	})

	h := mw(next)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if nextCalled {
		t.Errorf("expected next handler NOT to be called when API key is missing")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("got status %d, want %d", rec.Code, http.StatusUnauthorized)
	}

	var errResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("failed to decode JSON response: %v", err)
	}
	if errResp["error"] != "unauthorized" {
		t.Errorf("got error %v, want unauthorized", errResp["error"])
	}
	if errResp["message"] != "unauthorized" {
		t.Errorf("got message %v, want unauthorized", errResp["message"])
	}
}

func TestMiddleware_InvalidKey(t *testing.T) {
	validKeys := []string{"secret-key-1"}
	mw := Middleware(validKeys)

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
	})

	h := mw(next)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-API-Key", "wrong-key")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if nextCalled {
		t.Errorf("expected next handler NOT to be called when API key is invalid")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("got status %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestMiddleware_EmptyWhitelist(t *testing.T) {
	var validKeys []string
	mw := Middleware(validKeys)

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
	})

	h := mw(next)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-API-Key", "any-key")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if nextCalled {
		t.Errorf("expected next handler NOT to be called with empty whitelist")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("got status %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

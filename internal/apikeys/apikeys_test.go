package apikeys

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
)

func hashKey(k string) string {
	sum := sha256.Sum256([]byte(k))
	return hex.EncodeToString(sum[:])
}

func TestMiddleware_ValidKey(t *testing.T) {
	clients := []Client{
		{ID: "client-1", KeyHashSHA256: hashKey("secret-key-1"), Enabled: true, Tier: "premium"},
		{ID: "client-2", KeyHashSHA256: hashKey("secret-key-2"), Enabled: true, Tier: "basic"},
	}
	mw := Middleware(clients)

	var gotClientID, gotTier, gotAuthSubject string
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		gotClientID = ctxkeys.ClientID(r.Context())
		gotTier = ctxkeys.Tier(r.Context())
		gotAuthSubject = ctxkeys.AuthSubject(r.Context())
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
	if gotClientID != "client-2" {
		t.Errorf("got client_id %q, want client-2", gotClientID)
	}
	if gotTier != "basic" {
		t.Errorf("got tier %q, want basic", gotTier)
	}
	if gotAuthSubject != "api_key" {
		t.Errorf("got auth_subject %q, want api_key", gotAuthSubject)
	}
}

func TestMiddleware_MissingHeader(t *testing.T) {
	clients := []Client{
		{ID: "client-1", KeyHashSHA256: hashKey("secret-key-1"), Enabled: true, Tier: "premium"},
	}
	mw := Middleware(clients)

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
	clients := []Client{
		{ID: "client-1", KeyHashSHA256: hashKey("secret-key-1"), Enabled: true, Tier: "premium"},
	}
	mw := Middleware(clients)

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

func TestMiddleware_DisabledClient(t *testing.T) {
	clients := []Client{
		{ID: "client-1", KeyHashSHA256: hashKey("secret-key-1"), Enabled: false, Tier: "premium"},
	}
	mw := Middleware(clients)

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
	})

	h := mw(next)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-API-Key", "secret-key-1")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if nextCalled {
		t.Errorf("expected next handler NOT to be called when client is disabled")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("got status %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestMiddleware_EmptyClients(t *testing.T) {
	var clients []Client
	mw := Middleware(clients)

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
		t.Errorf("expected next handler NOT to be called with empty clients list")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("got status %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}


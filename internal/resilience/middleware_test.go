package resilience

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMiddleware_FailFastWhenOpen(t *testing.T) {
	metrics := newMockMetrics()
	config := Config{
		Enabled:          true,
		FailureThreshold: 1,
		OpenTimeout:      10 * time.Second,
	}

	manager := NewManager(metrics, config)
	breaker := manager.Register("auth-service", config)

	// Trip circuit breaker to Open state
	breaker.OnResult(StateClosed, errors.New("upstream dead"), 0)

	isNextHandlerCalled := false
	nextHandler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		isNextHandlerCalled = true
		writer.WriteHeader(http.StatusOK)
	})

	middlewareHandler := Middleware(manager, "auth-service")(nextHandler)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/api/users", nil)

	middlewareHandler.ServeHTTP(recorder, request)

	// Verify next handler was short-circuited
	if isNextHandlerCalled {
		t.Fatalf("expected next handler NOT to be called when circuit breaker is open")
	}

	// Verify status code is 503 Service Unavailable
	if recorder.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 Service Unavailable", recorder.Code)
	}

	// Verify response header fields
	if recorder.Header().Get("X-Circuit-Breaker") != "open" {
		t.Errorf("X-Circuit-Breaker header = %q, want 'open'", recorder.Header().Get("X-Circuit-Breaker"))
	}

	if recorder.Header().Get("X-Upstream") != "auth-service" {
		t.Errorf("X-Upstream header = %q, want 'auth-service'", recorder.Header().Get("X-Upstream"))
	}

	if recorder.Header().Get("Retry-After") != "10" {
		t.Errorf("Retry-After header = %q, want '10'", recorder.Header().Get("Retry-After"))
	}

	// Verify JSON error body
	var jsonResponseBody map[string]string
	if unmarshalError := json.Unmarshal(recorder.Body.Bytes(), &jsonResponseBody); unmarshalError != nil {
		t.Fatalf("unmarshal error JSON: %v", unmarshalError)
	}


	if jsonResponseBody["error"] != "circuit_breaker_open" {
		t.Errorf("error code = %q, want 'circuit_breaker_open'", jsonResponseBody["error"])
	}
	if jsonResponseBody["message"] != "upstream temporarily unavailable" {
		t.Errorf("message = %q, want 'upstream temporarily unavailable'", jsonResponseBody["message"])
	}
}


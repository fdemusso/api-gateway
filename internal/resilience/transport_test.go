package resilience

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (fn roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestTransport_CapturesErrorAndStatus(t *testing.T) {
	metrics := newMockMetrics()
	config := Config{
		Enabled:          true,
		FailureThreshold: 1,
		OpenTimeout:      10 * time.Second,
	}

	breaker := NewCircuitBreaker("upstream-1", config, metrics)

	expectedTransportError := errors.New("connection refused")
	baseTransport := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/error":
			return nil, expectedTransportError
		case "/503":
			recorder := httptest.NewRecorder()
			recorder.WriteHeader(http.StatusServiceUnavailable)
			return recorder.Result(), nil
		default:
			recorder := httptest.NewRecorder()
			recorder.WriteHeader(http.StatusOK)
			return recorder.Result(), nil
		}
	})

	resilienceTransport := NewTransport(baseTransport)

	// Scenario 1: Transport layer error trips circuit breaker to Open state
	errorRequest := httptest.NewRequest("GET", "http://example.com/error", nil)
	contextWithError := WithCircuitBreakerInfo(errorRequest.Context(), breaker, StateClosed)
	errorRequest = errorRequest.WithContext(contextWithError)

	_, transportError := resilienceTransport.RoundTrip(errorRequest)
	if !errors.Is(transportError, expectedTransportError) {
		t.Fatalf("expected transport error, got: %v", transportError)
	}
	if currentState := breaker.State(); currentState != StateOpen {
		t.Fatalf("expected breaker to be StateOpen after transport error, got: %v", currentState)
	}

	// Reset breaker instance for scenario 2
	breaker = NewCircuitBreaker("upstream-1", config, metrics)

	// Scenario 2: HTTP 503 Service Unavailable response trips circuit breaker to Open state
	unavailableRequest := httptest.NewRequest("GET", "http://example.com/503", nil)
	contextWithUnavailable := WithCircuitBreakerInfo(unavailableRequest.Context(), breaker, StateClosed)
	unavailableRequest = unavailableRequest.WithContext(contextWithUnavailable)

	response, requestExecutionError := resilienceTransport.RoundTrip(unavailableRequest)
	if requestExecutionError != nil {
		t.Fatalf("unexpected error: %v", requestExecutionError)
	}
	_ = response.Body.Close()
	if currentState := breaker.State(); currentState != StateOpen {
		t.Fatalf("expected breaker to be StateOpen after 503 response, got: %v", currentState)
	}

}


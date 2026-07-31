package resilience

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

// mockMetrics implements MetricsRecorder for unit test assertions.
type mockMetrics struct {
	state          map[string]int
	trips          map[string]int
	shortCircuited map[string]int
	probes         map[string]int
}

func newMockMetrics() *mockMetrics {
	return &mockMetrics{
		state:          make(map[string]int),
		trips:          make(map[string]int),
		shortCircuited: make(map[string]int),
		probes:         make(map[string]int),
	}
}

func (metrics *mockMetrics) SetState(upstream string, state int) {
	metrics.state[upstream] = state
}

func (metrics *mockMetrics) IncTrip(upstream string) {
	metrics.trips[upstream]++
}

func (metrics *mockMetrics) IncShortCircuited(upstream string) {
	metrics.shortCircuited[upstream]++
}

func (metrics *mockMetrics) IncProbe(upstream string, result string) {
	metrics.probes[upstream+":"+result]++
}


func TestCircuitBreaker_StateTransitions(t *testing.T) {
	metrics := newMockMetrics()
	config := Config{
		Enabled:                  true,
		FailureThreshold:         3,
		OpenTimeout:              50 * time.Millisecond,
		HalfOpenMaxProbes:        2,
		HalfOpenSuccessThreshold: 2,
		CountHTTP500:             false,
	}

	breaker := NewCircuitBreaker("test-service", config, metrics)

	// Verify initial state is Closed
	if initialState := breaker.State(); initialState != StateClosed {
		t.Fatalf("initial state = %v, want StateClosed", initialState)
	}

	// 2 failures (below failure threshold of 3)
	breaker.OnResult(StateClosed, errors.New("connection error"), 0)
	breaker.OnResult(StateClosed, nil, http.StatusBadGateway)
	if currentState := breaker.State(); currentState != StateClosed {
		t.Fatalf("state = %v, want StateClosed", currentState)
	}

	// 3rd failure trips breaker to Open state
	breaker.OnResult(StateClosed, nil, http.StatusServiceUnavailable)
	if currentState := breaker.State(); currentState != StateOpen {
		t.Fatalf("state after threshold failures = %v, want StateOpen", currentState)
	}
	if metrics.trips["test-service"] != 1 {
		t.Errorf("trips = %d, want 1", metrics.trips["test-service"])
	}

	// Requests while Open (before timeout) should be rejected
	isAllowed, stateAtAllow := breaker.Allow()
	if isAllowed || stateAtAllow != StateOpen {
		t.Fatalf("Allow() while open returned allowed=%v, state=%v; want false, StateOpen", isAllowed, stateAtAllow)
	}

	// Wait for OpenTimeout duration to expire
	time.Sleep(60 * time.Millisecond)

	// Next Allow() should transition to HalfOpen and admit probe 1
	isAllowed, stateAtAllow = breaker.Allow()
	if !isAllowed || stateAtAllow != StateHalfOpen {
		t.Fatalf("Allow() after timeout returned allowed=%v, state=%v; want true, StateHalfOpen", isAllowed, stateAtAllow)
	}

	// Probe 2 allowed
	isAllowed, stateAtAllow = breaker.Allow()
	if !isAllowed || stateAtAllow != StateHalfOpen {
		t.Fatalf("Allow() probe 2 returned allowed=%v, state=%v; want true, StateHalfOpen", isAllowed, stateAtAllow)
	}

	// Probe 3 rejected because HalfOpenMaxProbes is 2
	isAllowed, stateAtAllow = breaker.Allow()
	if isAllowed || stateAtAllow != StateHalfOpen {
		t.Fatalf("Allow() probe 3 returned allowed=%v, state=%v; want false, StateHalfOpen", isAllowed, stateAtAllow)
	}

	// First probe succeeds
	breaker.OnResult(StateHalfOpen, nil, http.StatusOK)
	if currentState := breaker.State(); currentState != StateHalfOpen {
		t.Fatalf("state after 1 probe success = %v, want StateHalfOpen", currentState)
	}

	// Second probe succeeds -> transitions back to Closed
	breaker.OnResult(StateHalfOpen, nil, http.StatusOK)
	if currentState := breaker.State(); currentState != StateClosed {
		t.Fatalf("state after 2 probe successes = %v, want StateClosed", currentState)
	}
	if metrics.probes["test-service:success"] != 2 {
		t.Errorf("success probes = %d, want 2", metrics.probes["test-service:success"])
	}
}

func TestCircuitBreaker_HalfOpenFailure(t *testing.T) {
	metrics := newMockMetrics()
	config := Config{
		Enabled:                  true,
		FailureThreshold:         2,
		OpenTimeout:              20 * time.Millisecond,
		HalfOpenMaxProbes:        2,
		HalfOpenSuccessThreshold: 2,
	}

	breaker := NewCircuitBreaker("test-service", config, metrics)
	breaker.OnResult(StateClosed, errors.New("err"), 0)
	breaker.OnResult(StateClosed, errors.New("err"), 0)
	if breaker.State() != StateOpen {
		t.Fatalf("expected state Open")
	}

	time.Sleep(30 * time.Millisecond)

	isAllowed, stateAtAllow := breaker.Allow()
	if !isAllowed || stateAtAllow != StateHalfOpen {
		t.Fatalf("expected allowed in HalfOpen")
	}

	// Probe fails -> return to Open
	breaker.OnResult(StateHalfOpen, errors.New("probe failed"), 0)
	if currentState := breaker.State(); currentState != StateOpen {
		t.Fatalf("state after probe failure = %v, want StateOpen", currentState)
	}
	if metrics.probes["test-service:failure"] != 1 {
		t.Errorf("failure probes = %d, want 1", metrics.probes["test-service:failure"])
	}
}

func TestCircuitBreaker_ClientErrorsNeverTrip(t *testing.T) {
	metrics := newMockMetrics()
	config := Config{
		Enabled:          true,
		FailureThreshold: 2,
		OpenTimeout:      10 * time.Second,
	}

	breaker := NewCircuitBreaker("test-service", config, metrics)

	// 401, 403, 404, 429 client errors should not count as circuit breaker failures
	breaker.OnResult(StateClosed, nil, http.StatusUnauthorized)
	breaker.OnResult(StateClosed, nil, http.StatusForbidden)
	breaker.OnResult(StateClosed, nil, http.StatusNotFound)
	breaker.OnResult(StateClosed, nil, http.StatusTooManyRequests)

	if currentState := breaker.State(); currentState != StateClosed {
		t.Fatalf("state after 4xx client errors = %v, want StateClosed", currentState)
	}
}

func TestCircuitBreaker_CountHTTP500(t *testing.T) {
	metrics := newMockMetrics()
	configIgnore500 := Config{
		Enabled:          true,
		FailureThreshold: 2,
		OpenTimeout:      10 * time.Second,
		CountHTTP500:     false,
	}

	breakerIgnoring500 := NewCircuitBreaker("service-1", configIgnore500, metrics)
	breakerIgnoring500.OnResult(StateClosed, nil, http.StatusInternalServerError)
	breakerIgnoring500.OnResult(StateClosed, nil, http.StatusInternalServerError)
	if breakerIgnoring500.State() != StateClosed {
		t.Errorf("expected StateClosed when CountHTTP500=false")
	}

	configCount500 := Config{
		Enabled:          true,
		FailureThreshold: 2,
		OpenTimeout:      10 * time.Second,
		CountHTTP500:     true,
	}

	breakerCounting500 := NewCircuitBreaker("service-2", configCount500, metrics)
	breakerCounting500.OnResult(StateClosed, nil, http.StatusInternalServerError)
	breakerCounting500.OnResult(StateClosed, nil, http.StatusInternalServerError)
	if breakerCounting500.State() != StateOpen {
		t.Errorf("expected StateOpen when CountHTTP500=true, got %v", breakerCounting500.State())
	}
}

func BenchmarkCircuitBreaker_Allow(b *testing.B) {
	breaker := NewCircuitBreaker("bench", Config{Enabled: true}, NopMetrics{})
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		_, _ = breaker.Allow()
	}
}

func BenchmarkCircuitBreaker_OnResult(b *testing.B) {
	breaker := NewCircuitBreaker("bench", Config{Enabled: true, FailureThreshold: 1000000}, NopMetrics{})
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		breaker.OnResult(StateClosed, nil, http.StatusOK)
	}
}


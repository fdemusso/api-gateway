package resilience

import (
	"net/http"
	"sync"
	"time"
)

// CircuitBreaker manages an in-memory state machine (Closed, Open, Half-Open) for a single upstream service.
type CircuitBreaker struct {
	mutex                sync.Mutex
	name                 string
	config               Config
	state                State
	consecutiveFailures  int
	consecutiveSuccesses int
	activeProbes         int
	openedAt             time.Time
	metrics              MetricsRecorder
}

// NewCircuitBreaker initializes a CircuitBreaker instance for the named upstream service.
func NewCircuitBreaker(name string, config Config, metrics MetricsRecorder) *CircuitBreaker {
	if metrics == nil {
		metrics = NopMetrics{}
	}
	return &CircuitBreaker{
		name:    name,
		config:  config,
		state:   StateClosed,
		metrics: metrics,
	}
}

// Name returns the logical name or upstream reference for this circuit breaker.
func (breaker *CircuitBreaker) Name() string {
	return breaker.name
}

// Config returns a copy of the circuit breaker configuration.
func (breaker *CircuitBreaker) Config() Config {
	return breaker.config
}

// State returns the current operational state of the circuit breaker, accounting for timeout expiration.
func (breaker *CircuitBreaker) State() State {
	breaker.mutex.Lock()
	defer breaker.mutex.Unlock()

	if breaker.state == StateOpen && breaker.hasOpenTimeoutExpired() {
		return StateHalfOpen
	}
	return breaker.state
}

// Allow determines whether an incoming request is allowed to proceed based on breaker state.
func (breaker *CircuitBreaker) Allow() (bool, State) {
	breaker.mutex.Lock()
	defer breaker.mutex.Unlock()

	switch breaker.state {
	case StateClosed:
		return true, StateClosed

	case StateOpen:
		if breaker.hasOpenTimeoutExpired() {
			breaker.transitionToHalfOpen()
			return breaker.tryAcquireProbeSlot()
		}
		return false, StateOpen

	case StateHalfOpen:
		return breaker.tryAcquireProbeSlot()

	default:
		return true, StateClosed
	}
}

// OnResult updates counters and evaluates state transitions after a request completes or fails.
func (breaker *CircuitBreaker) OnResult(stateAtAllow State, requestError error, statusCode int) {
	breaker.mutex.Lock()
	defer breaker.mutex.Unlock()

	hasFailed := isRequestFailure(requestError, statusCode, breaker.config.CountHTTP500)

	if stateAtAllow == StateHalfOpen {
		breaker.handleHalfOpenResult(hasFailed)
		return
	}

	switch breaker.state {
	case StateClosed:
		breaker.handleClosedResult(hasFailed)
	case StateHalfOpen:
		breaker.handleHalfOpenResult(hasFailed)
	}
}

// handleClosedResult processes request outcomes while in the Closed state.
func (breaker *CircuitBreaker) handleClosedResult(hasFailed bool) {
	if !hasFailed {
		breaker.consecutiveFailures = 0
		return
	}

	breaker.consecutiveFailures++
	if breaker.consecutiveFailures >= breaker.config.FailureThreshold {
		breaker.transitionToOpen()
	}
}

// handleHalfOpenResult processes trial probe request outcomes while in the Half-Open state.
func (breaker *CircuitBreaker) handleHalfOpenResult(hasFailed bool) {
	if breaker.activeProbes > 0 {
		breaker.activeProbes--
	}

	if hasFailed {
		breaker.metrics.IncProbe(breaker.name, "failure")
		breaker.transitionToOpen()
		return
	}

	breaker.consecutiveSuccesses++
	breaker.metrics.IncProbe(breaker.name, "success")
	if breaker.consecutiveSuccesses >= breaker.config.HalfOpenSuccessThreshold {
		breaker.transitionToClosed()
	}
}

// transitionToOpen transitions breaker state to Open and updates metrics.
func (breaker *CircuitBreaker) transitionToOpen() {
	breaker.state = StateOpen
	breaker.openedAt = time.Now()
	breaker.consecutiveFailures = breaker.config.FailureThreshold
	breaker.consecutiveSuccesses = 0
	breaker.metrics.IncTrip(breaker.name)
	breaker.metrics.SetState(breaker.name, int(StateOpen))
}

// transitionToHalfOpen transitions breaker state to Half-Open and resets trial counters.
func (breaker *CircuitBreaker) transitionToHalfOpen() {
	breaker.state = StateHalfOpen
	breaker.activeProbes = 0
	breaker.consecutiveSuccesses = 0
	breaker.consecutiveFailures = 0
	breaker.metrics.SetState(breaker.name, int(StateHalfOpen))
}

// transitionToClosed transitions breaker state back to Closed and resets all counters.
func (breaker *CircuitBreaker) transitionToClosed() {
	breaker.state = StateClosed
	breaker.consecutiveFailures = 0
	breaker.consecutiveSuccesses = 0
	breaker.activeProbes = 0
	breaker.metrics.SetState(breaker.name, int(StateClosed))
}

// tryAcquireProbeSlot checks if a new probe request can be admitted in Half-Open state.
func (breaker *CircuitBreaker) tryAcquireProbeSlot() (bool, State) {
	if breaker.activeProbes < breaker.config.HalfOpenMaxProbes {
		breaker.activeProbes++
		return true, StateHalfOpen
	}
	return false, StateHalfOpen
}

// hasOpenTimeoutExpired returns true if the Open state timeout duration has elapsed.
func (breaker *CircuitBreaker) hasOpenTimeoutExpired() bool {
	return time.Since(breaker.openedAt) >= breaker.config.OpenTimeout
}

// isRequestFailure determines whether an HTTP response or transport error constitutes a circuit breaker failure.
func isRequestFailure(requestError error, statusCode int, countHTTP500 bool) bool {
	if requestError != nil {
		return true
	}

	switch statusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	case http.StatusInternalServerError:
		return countHTTP500
	default:
		return false
	}
}



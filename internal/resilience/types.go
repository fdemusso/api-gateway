package resilience

import "time"

// State represents the operational state of a circuit breaker state machine.
type State int

const (
	// StateClosed indicates normal operation where all requests are allowed through.
	StateClosed State = iota
	// StateOpen indicates that the upstream service is failing and requests are short-circuited.
	StateOpen
	// StateHalfOpen indicates a trial state testing if the upstream service has recovered.
	StateHalfOpen
)

// String returns the human-readable text representation of the circuit breaker state.
func (state State) String() string {
	switch state {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// Config defines the configuration options for a CircuitBreaker instance.
type Config struct {
	// Enabled indicates whether circuit breaking policy is active for an upstream.
	Enabled bool
	// FailureThreshold is the consecutive failure count required to trip the breaker from Closed to Open.
	FailureThreshold int
	// OpenTimeout is the duration the breaker remains in the Open state before allowing trial probes.
	OpenTimeout time.Duration
	// HalfOpenMaxProbes is the maximum number of concurrent probe requests allowed in Half-Open state.
	HalfOpenMaxProbes int
	// HalfOpenSuccessThreshold is the consecutive success count required to transition from Half-Open back to Closed.
	HalfOpenSuccessThreshold int
	// CountHTTP500 determines whether HTTP 500 Internal Server Error responses are treated as failures.
	CountHTTP500 bool
}


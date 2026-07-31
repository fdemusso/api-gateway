package resilience

// MetricsRecorder defines the telemetry recording interface for circuit breaker events.
type MetricsRecorder interface {
	// SetState records the current operational state of a named upstream circuit breaker.
	SetState(upstream string, state int)

	// IncTrip increments the counter tracking how many times a circuit breaker has tripped to Open.
	IncTrip(upstream string)

	// IncShortCircuited increments the counter for requests blocked while the breaker is Open.
	IncShortCircuited(upstream string)

	// IncProbe increments the probe attempt counter in Half-Open state with a outcome result ("success" or "failure").
	IncProbe(upstream string, result string)
}

// NopMetrics provides a no-op (no-operation) implementation of MetricsRecorder for testing or default setups.
type NopMetrics struct{}

// SetState performs a no-op state recording.
func (NopMetrics) SetState(upstream string, state int) {}

// IncTrip performs a no-op trip count increment.
func (NopMetrics) IncTrip(upstream string) {}

// IncShortCircuited performs a no-op short-circuited request increment.
func (NopMetrics) IncShortCircuited(upstream string) {}

// IncProbe performs a no-op probe result increment.
func (NopMetrics) IncProbe(upstream string, result string) {}


package observability

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// MetricKey identifies a unique combination of labels for request metrics.
type MetricKey struct {
	Route    string
	Upstream string
	Outcome  string
}

type probeKey struct {
	Upstream string
	Result   string
}

var defaultBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Registry tracks in-memory request count, latency totals, latency distribution histograms, and circuit breaker metrics.
type Registry struct {
	mu               sync.RWMutex
	requests         map[MetricKey]uint64
	durations        map[MetricKey]float64
	buckets          map[MetricKey][]uint64
	cbState          map[string]int
	cbTrips          map[string]uint64
	cbShortCircuited map[string]uint64
	cbProbes         map[probeKey]uint64
}

// NewRegistry creates a new, initialized thread-safe metrics registry.
func NewRegistry() *Registry {
	return &Registry{
		requests:         make(map[MetricKey]uint64),
		durations:        make(map[MetricKey]float64),
		buckets:          make(map[MetricKey][]uint64),
		cbState:          make(map[string]int),
		cbTrips:          make(map[string]uint64),
		cbShortCircuited: make(map[string]uint64),
		cbProbes:         make(map[probeKey]uint64),
	}
}

// Observe records a single request completion with latency in seconds.
func (r *Registry) Observe(route, upstream, outcome string, durationSec float64) {
	key := MetricKey{
		Route:    route,
		Upstream: upstream,
		Outcome:  outcome,
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.requests[key]++
	r.durations[key] += durationSec

	b, ok := r.buckets[key]
	if !ok {
		b = make([]uint64, len(defaultBuckets))
		r.buckets[key] = b
	}
	for i, le := range defaultBuckets {
		if durationSec <= le {
			b[i]++
			break
		}
	}
}

func (r *Registry) SetCircuitBreakerState(upstream string, state int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cbState == nil {
		r.cbState = make(map[string]int)
	}
	r.cbState[upstream] = state
}

func (r *Registry) IncCircuitBreakerTrip(upstream string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cbTrips == nil {
		r.cbTrips = make(map[string]uint64)
	}
	r.cbTrips[upstream]++
}

func (r *Registry) IncCircuitBreakerShortCircuited(upstream string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cbShortCircuited == nil {
		r.cbShortCircuited = make(map[string]uint64)
	}
	r.cbShortCircuited[upstream]++
}

func (r *Registry) IncCircuitBreakerProbe(upstream, result string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cbProbes == nil {
		r.cbProbes = make(map[probeKey]uint64)
	}
	r.cbProbes[probeKey{Upstream: upstream, Result: result}]++
}

// CircuitBreakerMetrics satisfies resilience.MetricsRecorder.
type CircuitBreakerMetrics struct {
	reg *Registry
}

// NewCircuitBreakerMetrics creates a new adapter for CircuitBreaker metrics.
func NewCircuitBreakerMetrics(reg *Registry) *CircuitBreakerMetrics {
	return &CircuitBreakerMetrics{reg: reg}
}

func (m *CircuitBreakerMetrics) SetState(upstream string, state int) {
	m.reg.SetCircuitBreakerState(upstream, state)
}

func (m *CircuitBreakerMetrics) IncTrip(upstream string) {
	m.reg.IncCircuitBreakerTrip(upstream)
}

func (m *CircuitBreakerMetrics) IncShortCircuited(upstream string) {
	m.reg.IncCircuitBreakerShortCircuited(upstream)
}

func (m *CircuitBreakerMetrics) IncProbe(upstream, result string) {
	m.reg.IncCircuitBreakerProbe(upstream, result)
}

// Handler returns an http.Handler that serves Prometheus text-formatted metrics.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r.mu.RLock()
		keys := make([]MetricKey, 0, len(r.requests))
		reqMap := make(map[MetricKey]uint64, len(r.requests))
		durMap := make(map[MetricKey]float64, len(r.requests))
		bucketMap := make(map[MetricKey][]uint64, len(r.requests))
		for k, v := range r.requests {
			keys = append(keys, k)
			reqMap[k] = v
			durMap[k] = r.durations[k]
			bCopy := make([]uint64, len(r.buckets[k]))
			copy(bCopy, r.buckets[k])
			bucketMap[k] = bCopy
		}

		cbStateMap := make(map[string]int, len(r.cbState))
		for k, v := range r.cbState {
			cbStateMap[k] = v
		}
		cbTripMap := make(map[string]uint64, len(r.cbTrips))
		for k, v := range r.cbTrips {
			cbTripMap[k] = v
		}
		cbShortMap := make(map[string]uint64, len(r.cbShortCircuited))
		for k, v := range r.cbShortCircuited {
			cbShortMap[k] = v
		}
		cbProbeMap := make(map[probeKey]uint64, len(r.cbProbes))
		for k, v := range r.cbProbes {
			cbProbeMap[k] = v
		}
		r.mu.RUnlock()

		sort.Slice(keys, func(i, j int) bool {
			if keys[i].Outcome != keys[j].Outcome {
				return keys[i].Outcome < keys[j].Outcome
			}
			if keys[i].Route != keys[j].Route {
				return keys[i].Route < keys[j].Route
			}
			return keys[i].Upstream < keys[j].Upstream
		})

		var sb strings.Builder
		sb.WriteString("# HELP requests_total Total number of HTTP requests processed.\n")
		sb.WriteString("# TYPE requests_total counter\n")
		for _, k := range keys {
			fmt.Fprintf(&sb, "requests_total{outcome=%q,route=%q,upstream=%q} %d\n", k.Outcome, k.Route, k.Upstream, reqMap[k])
		}
		sb.WriteString("\n")

		sb.WriteString("# HELP request_duration_seconds_total Total duration of HTTP requests in seconds.\n")
		sb.WriteString("# TYPE request_duration_seconds_total counter\n")
		for _, k := range keys {
			fmt.Fprintf(&sb, "request_duration_seconds_total{outcome=%q,route=%q,upstream=%q} %g\n", k.Outcome, k.Route, k.Upstream, durMap[k])
		}
		sb.WriteString("\n")

		sb.WriteString("# HELP request_duration_seconds Request duration histogram in seconds.\n")
		sb.WriteString("# TYPE request_duration_seconds histogram\n")
		for _, k := range keys {
			b := bucketMap[k]
			var cum uint64
			for i, le := range defaultBuckets {
				cum += b[i]
				leStr := strconv.FormatFloat(le, 'g', -1, 64)
				fmt.Fprintf(&sb, "request_duration_seconds_bucket{outcome=%q,route=%q,upstream=%q,le=%q} %d\n", k.Outcome, k.Route, k.Upstream, leStr, cum)
			}
			totalCount := reqMap[k]
			fmt.Fprintf(&sb, "request_duration_seconds_bucket{outcome=%q,route=%q,upstream=%q,le=\"+Inf\"} %d\n", k.Outcome, k.Route, k.Upstream, totalCount)
			fmt.Fprintf(&sb, "request_duration_seconds_sum{outcome=%q,route=%q,upstream=%q} %g\n", k.Outcome, k.Route, k.Upstream, durMap[k])
			fmt.Fprintf(&sb, "request_duration_seconds_count{outcome=%q,route=%q,upstream=%q} %d\n", k.Outcome, k.Route, k.Upstream, totalCount)
		}

		if len(cbStateMap) > 0 {
			sb.WriteString("\n# HELP circuit_breaker_state Current state of circuit breaker.\n")
			sb.WriteString("# TYPE circuit_breaker_state gauge\n")
			cbStateKeys := make([]string, 0, len(cbStateMap))
			for k := range cbStateMap {
				cbStateKeys = append(cbStateKeys, k)
			}
			sort.Strings(cbStateKeys)
			for _, k := range cbStateKeys {
				fmt.Fprintf(&sb, "circuit_breaker_state{upstream=%q} %d\n", k, cbStateMap[k])
			}
		}

		if len(cbTripMap) > 0 {
			sb.WriteString("\n# HELP circuit_breaker_trip_total Total number of times circuit breaker tripped.\n")
			sb.WriteString("# TYPE circuit_breaker_trip_total counter\n")
			cbTripKeys := make([]string, 0, len(cbTripMap))
			for k := range cbTripMap {
				cbTripKeys = append(cbTripKeys, k)
			}
			sort.Strings(cbTripKeys)
			for _, k := range cbTripKeys {
				fmt.Fprintf(&sb, "circuit_breaker_trip_total{upstream=%q} %d\n", k, cbTripMap[k])
			}
		}

		if len(cbShortMap) > 0 {
			sb.WriteString("\n# HELP circuit_breaker_requests_short_circuited_total Total number of requests short-circuited by circuit breaker.\n")
			sb.WriteString("# TYPE circuit_breaker_requests_short_circuited_total counter\n")
			cbShortKeys := make([]string, 0, len(cbShortMap))
			for k := range cbShortMap {
				cbShortKeys = append(cbShortKeys, k)
			}
			sort.Strings(cbShortKeys)
			for _, k := range cbShortKeys {
				fmt.Fprintf(&sb, "circuit_breaker_requests_short_circuited_total{upstream=%q} %d\n", k, cbShortMap[k])
			}
		}

		if len(cbProbeMap) > 0 {
			sb.WriteString("\n# HELP circuit_breaker_half_open_probes_total Total number of probe requests in half-open state.\n")
			sb.WriteString("# TYPE circuit_breaker_half_open_probes_total counter\n")
			cbProbeKeys := make([]probeKey, 0, len(cbProbeMap))
			for k := range cbProbeMap {
				cbProbeKeys = append(cbProbeKeys, k)
			}
			sort.Slice(cbProbeKeys, func(i, j int) bool {
				if cbProbeKeys[i].Upstream != cbProbeKeys[j].Upstream {
					return cbProbeKeys[i].Upstream < cbProbeKeys[j].Upstream
				}
				return cbProbeKeys[i].Result < cbProbeKeys[j].Result
			})
			for _, k := range cbProbeKeys {
				fmt.Fprintf(&sb, "circuit_breaker_half_open_probes_total{result=%q,upstream=%q} %d\n", k.Result, k.Upstream, cbProbeMap[k])
			}
		}

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sb.String()))
	})
}

package observability

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// MetricKey identifies a unique combination of labels for request metrics.
type MetricKey struct {
	Route    string
	Upstream string
	Outcome  string
}

// Registry tracks in-memory request count and latency totals labeled by route, upstream, and outcome.
type Registry struct {
	mu        sync.RWMutex
	requests  map[MetricKey]uint64
	durations map[MetricKey]float64
}

// NewRegistry creates a new, initialized thread-safe metrics registry.
func NewRegistry() *Registry {
	return &Registry{
		requests:  make(map[MetricKey]uint64),
		durations: make(map[MetricKey]float64),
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
}

// Handler returns an http.Handler that serves Prometheus text-formatted metrics.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r.mu.RLock()
		keys := make([]MetricKey, 0, len(r.requests))
		reqMap := make(map[MetricKey]uint64, len(r.requests))
		durMap := make(map[MetricKey]float64, len(r.requests))
		for k, v := range r.requests {
			keys = append(keys, k)
			reqMap[k] = v
			durMap[k] = r.durations[k]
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

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sb.String()))
	})
}

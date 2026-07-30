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

var defaultBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Registry tracks in-memory request count, latency totals, and latency distribution histograms labeled by route, upstream, and outcome.
type Registry struct {
	mu        sync.RWMutex
	requests  map[MetricKey]uint64
	durations map[MetricKey]float64
	buckets   map[MetricKey][]uint64
}

// NewRegistry creates a new, initialized thread-safe metrics registry.
func NewRegistry() *Registry {
	return &Registry{
		requests:  make(map[MetricKey]uint64),
		durations: make(map[MetricKey]float64),
		buckets:   make(map[MetricKey][]uint64),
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

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sb.String()))
	})
}


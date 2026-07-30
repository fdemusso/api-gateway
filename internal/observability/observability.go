// Package observability assigns/propagates the request-id and logs one
// structured line per completed request.
package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
)

// recorder wraps a ResponseWriter to capture the response status, the
// upstream host reported by proxy via RecordUpstream, and the matched route
// prefix reported by routing via RecordRoute.
type recorder struct {
	http.ResponseWriter
	status   int
	upstream string
	route    string
	ctx      context.Context
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) RecordUpstream(host string) {
	r.upstream = host
}

func (r *recorder) RecordRoute(prefix string) {
	r.route = prefix
}

func (r *recorder) RecordContext(ctx context.Context) {
	r.ctx = ctx
}

func (r *recorder) Context(fallback context.Context) context.Context {
	if r.ctx != nil {
		return r.ctx
	}
	return fallback
}

// Middleware assigns/propagates X-Request-Id, classifies outcomes, emits structured JSON logs,
// and records metrics in the provided Registry.
func Middleware(logger *slog.Logger, reg *Registry) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Request-Id")
			if id == "" {
				id = newID()
			}
			r = r.WithContext(ctxkeys.WithRequestID(r.Context(), id))
			w.Header().Set("X-Request-Id", id)

			rec := &recorder{ResponseWriter: w, status: http.StatusOK}

			start := time.Now()
			next.ServeHTTP(rec, r)
			latency := time.Since(start)

			outcome, routeLabel, upstreamLabel := classifyOutcome(rec.Context(r.Context()), rec.status, rec.route, rec.upstream)

			logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"route", routeLabel,
				"status", rec.status,
				"latency", latency,
				"upstream", upstreamLabel,
				"request_id", id,
				"outcome", outcome,
			)

			if reg != nil {
				reg.Observe(routeLabel, upstreamLabel, outcome, latency.Seconds())
			}
		})
	}
}

func classifyOutcome(ctx context.Context, status int, routeRecorded, upstreamRecorded string) (outcome, routeLabel, upstreamLabel string) {
	if override := ctxkeys.Outcome(ctx); override != "" {
		routeLabel = routeRecorded
		if routeLabel == "" {
			routeLabel = "unmatched"
		}
		upstreamLabel = upstreamRecorded
		if upstreamLabel == "" {
			upstreamLabel = "none"
		}
		return override, routeLabel, upstreamLabel
	}

	routeLabel = routeRecorded
	if routeLabel == "" {
		routeLabel = "unmatched"
	}
	upstreamLabel = upstreamRecorded
	if upstreamLabel == "" {
		upstreamLabel = "none"
	}

	switch {
	case status == http.StatusUnauthorized:
		outcome = "unauthorized"
		upstreamLabel = "none"
	case status == http.StatusTooManyRequests:
		outcome = "rate_limited"
		upstreamLabel = "none"
	case status == http.StatusNotFound && routeRecorded == "":
		outcome = "no_route_match"
		routeLabel = "unmatched"
		upstreamLabel = "none"
	case status == http.StatusRequestEntityTooLarge:
		outcome = "request_body_too_large"
		routeLabel = "unmatched"
		upstreamLabel = "none"
	case status == http.StatusBadGateway:
		outcome = "upstream_unreachable"
	case status == http.StatusGatewayTimeout:
		outcome = "upstream_timeout"
	default:
		outcome = "success"
	}
	return outcome, routeLabel, upstreamLabel
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

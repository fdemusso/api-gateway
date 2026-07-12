// Package observability assigns/propagates the request-id and logs one
// structured line per completed request.
package observability

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
)

// recorder wraps a ResponseWriter to capture the response status and the
// upstream host reported by the proxy slice via RecordUpstream.
type recorder struct {
	http.ResponseWriter
	status   int
	upstream string
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) RecordUpstream(host string) {
	r.upstream = host
}

// Middleware assigns/propagates X-Request-Id and logs one structured line
// per request.
func Middleware(logger *slog.Logger) func(http.Handler) http.Handler {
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

			logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"latency", time.Since(start),
				"upstream", rec.upstream,
				"request_id", id,
			)
		})
	}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Package routing matches inbound requests against a static route table by
// exact method and path-prefix, without leaking a 405 on method mismatch.
package routing

import (
	"net/http"
	"strings"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
)

// Route pairs a method+path-prefix match with the handler to delegate to.
type Route struct {
	// Method is the HTTP method to match (e.g., "GET", "POST").
	Method     string
	// PathPrefix is the URL path prefix that must be matched.
	PathPrefix string
	// Handler is the http.Handler that will handle the request if matched.
	Handler    http.Handler
}

// New returns an http.Handler that linearly matches (exact Method +
// strings.HasPrefix(path, PathPrefix)); the first match delegates to
// Handler. No match writes a 404 envelope.
func New(routes []Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, route := range routes {
			if r.Method == route.Method && strings.HasPrefix(r.URL.Path, route.PathPrefix) {
				route.Handler.ServeHTTP(w, r)
				return
			}
		}
		httpx.WriteError(w, http.StatusNotFound, "not_found", "no route matches request", ctxkeys.RequestID(r.Context()))
	})
}

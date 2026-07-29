// Package routing matches inbound requests against a static route table by
// exact method and segment-boundary-aware path-prefix, with deterministic
// longest-prefix precedence independent of table order.
package routing

import (
	"net/http"
	"sort"
	"strings"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
)

// Route pairs a method+path-prefix match with the handler to delegate to.
type Route struct {
	// Method is the HTTP method to match (e.g., "GET", "POST").
	Method string
	// PathPrefix is the URL path prefix that must be matched.
	PathPrefix string
	// Handler is the http.Handler that will handle the request if matched.
	Handler http.Handler
}

type routeRecorder interface {
	RecordRoute(prefix string)
}

// New returns an http.Handler that matches (exact Method + segment-aware
// PathPrefix), with longest-PathPrefix precedence; the first match after
// sorting delegates to Handler. No match writes a 404 envelope.
func New(routes []Route) http.Handler {
	type compiledRoute struct {
		Route
		prefixSlash string
	}

	sorted := make([]compiledRoute, len(routes))
	for i, r := range routes {
		sorted[i] = compiledRoute{Route: r, prefixSlash: r.PathPrefix + "/"}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return len(sorted[i].PathPrefix) > len(sorted[j].PathPrefix)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, route := range sorted {
			if r.Method == route.Method && prefixMatches(route.PathPrefix, route.prefixSlash, r.URL.Path) {
				if rec, ok := w.(routeRecorder); ok {
					rec.RecordRoute(route.PathPrefix)
				}
				route.Handler.ServeHTTP(w, r)
				return
			}
		}
		httpx.WriteError(w, http.StatusNotFound, "not_found", "no route matches request", ctxkeys.RequestID(r.Context()))
	})
}

// prefixMatches reports whether path falls under prefix at a segment
// boundary: exact match, "/"-separated descendant, or the root prefix "/".
// prefixSlash is prefix+"/", precomputed once at table-build time.
func prefixMatches(prefix, prefixSlash, path string) bool {
	if prefix == "/" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, prefixSlash)
}

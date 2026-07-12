// Package healthcheck exposes the process-liveness endpoint.
package healthcheck

import "net/http"

// Handler returns 200 with {"status":"ok"} for liveness.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	})
}

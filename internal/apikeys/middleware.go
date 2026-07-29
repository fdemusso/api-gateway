package apikeys

import (
	"crypto/subtle"
	"net/http"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
)

// Middleware returns an http.Handler wrapper enforcing X-API-Key validation against validKeys.
func Middleware(validKeys []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("X-API-Key")
			if key == "" {
				httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "unauthorized", ctxkeys.RequestID(r.Context()))
				return
			}

			var matched int
			gotBytes := []byte(key)
			for _, vk := range validKeys {
				vkBytes := []byte(vk)
				if len(gotBytes) == len(vkBytes) {
					matched |= subtle.ConstantTimeCompare(gotBytes, vkBytes)
				} else {
					_ = subtle.ConstantTimeCompare(vkBytes, vkBytes)
				}
			}

			if matched != 1 {
				httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "unauthorized", ctxkeys.RequestID(r.Context()))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

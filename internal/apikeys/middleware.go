package apikeys

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
)

type Client struct {
	ID            string
	KeyHashSHA256 string
	Enabled       bool
	Tier          string
}

// Middleware returns an http.Handler wrapper enforcing SHA-256 API key validation against configured clients.
func Middleware(clients []Client) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawKey := r.Header.Get("X-API-Key")
			if rawKey == "" {
				httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "unauthorized", ctxkeys.RequestID(r.Context()))
				return
			}

			sum := sha256.Sum256([]byte(rawKey))
			gotHex := hex.EncodeToString(sum[:])
			gotBytes := []byte(gotHex)

			var matchedClient *Client
			for i := range clients {
				c := &clients[i]
				wantBytes := []byte(c.KeyHashSHA256)
				if len(gotBytes) == len(wantBytes) {
					if subtle.ConstantTimeCompare(gotBytes, wantBytes) == 1 {
						matchedClient = c
					}
				}
			}

			if matchedClient == nil || !matchedClient.Enabled {
				httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "unauthorized", ctxkeys.RequestID(r.Context()))
				return
			}

			ctx := r.Context()
			ctx = ctxkeys.WithClientID(ctx, matchedClient.ID)
			ctx = ctxkeys.WithTier(ctx, matchedClient.Tier)
			ctx = ctxkeys.WithAuthSubject(ctx, "api_key")

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}


# Sprint Plan: SHA-256 API Key Authentication & Client Identity Context

## Objective
Refactor the API key authentication mechanism (`internal/apikeys`) and configuration loader (`internal/platform/config`) to store API keys exclusively as SHA-256 hexadecimal digests, bind keys to structured client identities (`client_id`, `tier`, `enabled`), inject caller context into authenticated requests, and enforce authentication on a per-route basis via `auth_required`.

## User / Problem Statement
Storing plain-text API keys in YAML configuration files or environment variables exposes sensitive credentials to accidental leaks in source control, log output, or process inspection. Furthermore, simple string matching lacks caller identity context (`client_id`, `tier`), making it impossible to perform structured audit logging, tier-based observability, client revocation (`enabled: false`), or selective per-route authentication (e.g. bypassing auth for `/healthz` while protecting upstream APIs).

## Scope
- **Configuration Schema & Validation (`internal/platform/config`):**
  - Replace `APIKeys []string` with `Clients []ClientConfig` in `Config` struct.
  - Define `ClientConfig` with fields: `ClientID` (`string`), `KeyHashSHA256` (`string`), `Enabled` (`bool`), `Tier` (`string`).
  - Extend `Route` struct with `AuthRequired` (`bool`).
  - Add startup validation enforcing that `KeyHashSHA256` is a valid 64-character hexadecimal string, `ClientID` and `Tier` are non-empty, and `Route` configuration parsed accurately.
  - Support environment variable override `GATEWAY_CLIENTS_JSON` for client configuration while maintaining YAML as primary.
- **Shared Context Keys (`internal/shared/ctxkeys`):**
  - Add type-safe context getters and setters: `WithClientID`, `ClientID`, `WithTier`, `Tier`, `WithAuthSubject`, `AuthSubject`.
- **API Keys Middleware & Domain (`internal/apikeys`):**
  - Define `Client` domain struct: `ID`, `KeyHashSHA256`, `Enabled`, `Tier`.
  - Refactor `Middleware(clients []Client) func(http.Handler) http.Handler`.
  - Compute SHA-256 digest of incoming `X-API-Key` header and perform constant-time comparison against configured client `KeyHashSHA256` digests using `crypto/subtle.ConstantTimeCompare`.
  - Reject missing/invalid keys or disabled clients (`Enabled == false`) immediately with HTTP 401 Unauthorized (`httpx.WriteError`).
  - On successful authentication, inject `client_id`, `tier`, and `auth_subject="api_key"` into the request context.
- **Composition Root (`cmd/gateway/main.go`):**
  - Pass structured clients from `cfg.Clients` into `apikeys.Middleware`.
  - Wrap route handlers with `apiKeyMiddleware` conditionally based on `route.AuthRequired`.
- **Integration & Unit Tests:**
  - Update `internal/platform/config/config_test.go`, `internal/apikeys/apikeys_test.go`, and `test/integration/api_keys_test.go`.
  - Update sample configuration `configs/gateway.example.yaml`.

## Non-Goals
- Hot-reloading configuration without process restart.
- Integration with external Secret Managers, Vault, KMS, or databases (PostgreSQL/Redis) for key storage.
- Dynamic REST API or admin endpoints for key rotation or revocation.
- Multi-key support per client identity or automated expiration dates (`expires_at`).
- Salting/peppering hashes with KMS-managed secrets.
- Support for JWT, OAuth2, or JWKS in this slice (handled in `internal/authjwt`).

## Impacted Slices
- `internal/apikeys` (modified): Refactored middleware and types for SHA-256 hex digest verification, client status checking, and context injection.
- `internal/platform/config` (modified): Config structures and startup validation updated for `clients` list, 64-char hex hash validation, and route `auth_required` flag.
- `internal/shared/ctxkeys` (modified): Added `ClientID`, `Tier`, and `AuthSubject` context helper functions. (Clears `architecture.md` §4 shared rule: `ctxkeys` provides shared domain context keys across `apikeys`, `observability`, and downstream proxy handlers without introducing direct cross-slice imports).
- `cmd/gateway/main.go` (modified): Wires typed `Client` list from config to `apikeys.Middleware` and applies authentication conditionally per route.
- `test/integration` (modified): Updated `api_keys_test.go` to test hex hash authentication, disabled client rejection, context propagation, and route-level auth bypass.

## Design Notes

### Pre-Computation Analysis
a) **Relevant Slices/Packages:**
   - `internal/apikeys`: Primary owner of API key verification middleware.
   - `internal/platform/config`: Infrastructure config parser and validator.
   - `internal/shared/ctxkeys`: Shared request context key storage.
   - `cmd/gateway`: Composition root for wiring middleware chain to routes.
b) **Affected Boundaries:**
   - `internal/platform/config`: Mechanical infra, updated to parse `clients` and `auth_required` route settings.
   - `internal/shared/ctxkeys`: Domain context keys shared across slices without introducing package couplings.
   - `internal/apikeys`: Slice boundary maintained; exports only `Client` type and `Middleware` constructor.
c) **Downstream Impact:**
   - `internal/observability` and downstream proxies consume `client_id` and `tier` from context via `ctxkeys` functions. Zero direct imports between `observability` and `apikeys`.

### VETO Audit
- **VSA Isolation:** Zero cross-imports between `internal/<slice>` packages. `apikeys` imports only `internal/shared/httpx` and `internal/shared/ctxkeys`.
- **Shared Minimalisic Bar:** `ctxkeys` updates add domain context keys (`ClientID`, `Tier`, `AuthSubject`) consumed by both `apikeys` (writer) and `observability`/logging (readers). This clears the second-duplication / cross-cutting bar per `architecture.md` §2 & §4.
- **Stdlib-First:** Uses stdlib `crypto/sha256`, `encoding/hex`, `crypto/subtle`, `context`, and `net/http`. No external cryptographic libraries added.
- **Storage Escalation:** In-memory configuration list of client hashes. No Redis or database required.

### Key Verification & Constant-Time Hashing Strategy
When a request arrives:
1. Extract `X-API-Key` header. If empty/missing, return HTTP 401 Unauthorized via `httpx.WriteError`.
2. Compute binary SHA-256 hash: `hash := sha256.Sum256([]byte(rawKey))`.
3. Format as 64-byte lower-case hex string: `gotHex := hex.EncodeToString(hash[:])`.
4. Iterate over configured clients:
   - For each client, compare `gotHex` with `client.KeyHashSHA256` using `subtle.ConstantTimeCompare([]byte(gotHex), []byte(client.KeyHashSHA256))`.
   - If a match is found and `client.Enabled` is `true`, store matching client reference.
5. If no enabled client matched, return HTTP 401 Unauthorized via `httpx.WriteError`.
6. Inject `client_id`, `tier`, and `auth_subject="api_key"` into `r.Context()` and call `next.ServeHTTP`.

## Implementation Steps

### Step 1: Update `internal/shared/ctxkeys/ctxkeys.go`
Add type-safe context functions for client identity:
```go
const (
	requestIDKey ctxKey = iota
	outcomeKey
	clientIDKey
	tierKey
	authSubjectKey
)

// WithClientID returns a copy of ctx carrying clientID.
func WithClientID(ctx context.Context, clientID string) context.Context {
	return context.WithValue(ctx, clientIDKey, clientID)
}

// ClientID returns the client id stored in ctx, or "" if absent.
func ClientID(ctx context.Context) string {
	id, _ := ctx.Value(clientIDKey).(string)
	return id
}

// WithTier returns a copy of ctx carrying tier.
func WithTier(ctx context.Context, tier string) context.Context {
	return context.WithValue(ctx, tierKey, tier)
}

// Tier returns the tier stored in ctx, or "" if absent.
func Tier(ctx context.Context) string {
	tier, _ := ctx.Value(tierKey).(string)
	return tier
}

// WithAuthSubject returns a copy of ctx carrying authSubject.
func WithAuthSubject(ctx context.Context, authSubject string) context.Context {
	return context.WithValue(ctx, authSubjectKey, authSubject)
}

// AuthSubject returns the auth subject stored in ctx, or "" if absent.
func AuthSubject(ctx context.Context) string {
	sub, _ := ctx.Value(authSubjectKey).(string)
	return sub
}
```

### Step 2: Update `internal/platform/config/config.go`
1. Define `ClientConfig`:
```go
type ClientConfig struct {
	ClientID      string `yaml:"client_id"`
	KeyHashSHA256 string `yaml:"key_hash_sha256"`
	Enabled       bool   `yaml:"enabled"`
	Tier          string `yaml:"tier"`
}
```
2. Update `Route`:
```go
type Route struct {
	Name         string `yaml:"name"`
	Method       string `yaml:"method"`
	PathPrefix   string `yaml:"path_prefix"`
	Upstream     string `yaml:"upstream"`
	AuthRequired bool   `yaml:"auth_required"`
}
```
3. Replace `APIKeys []string` in `Config` and `rawConfig` with `Clients []ClientConfig` (`yaml:"clients"`).
4. Update `validate(cfg Config)`:
   - Loop over `cfg.Clients`:
     - Ensure `client_id` is non-empty.
     - Ensure `tier` is non-empty.
     - Enforce `len(key_hash_sha256) == 64` and verify with `hex.DecodeString(key_hash_sha256)` that it is valid hexadecimal. Return explicit error if invalid: `fmt.Errorf("config: client %q: key_hash_sha256 must be a 64-character hex string", c.ClientID)`.

### Step 3: Update `internal/apikeys/middleware.go`
Define domain types and refactor middleware:
```go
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
```

### Step 4: Update `cmd/gateway/main.go`
1. Map `cfg.Clients` to `apikeys.Client`:
```go
apiClients := make([]apikeys.Client, 0, len(cfg.Clients))
for _, c := range cfg.Clients {
	apiClients = append(apiClients, apikeys.Client{
		ID:            c.ClientID,
		KeyHashSHA256: c.KeyHashSHA256,
		Enabled:       c.Enabled,
		Tier:          c.Tier,
	})
}
apiKeyMiddleware := apikeys.Middleware(apiClients)
```
2. Apply `apiKeyMiddleware` conditionally in route construction:
```go
var routes []routing.Route
for _, r := range cfg.Routes {
	target, err := url.Parse(r.Upstream)
	if err != nil {
		logger.Error("invalid upstream URL", "upstream", r.Upstream, "error", err)
		os.Exit(1)
	}
	h := proxy.New(target, proxy.Config{
		MaxRequestBodyBytes: cfg.MaxRequestBodyBytes,
		UpstreamTimeout:     cfg.UpstreamRequestTimeout,
	})
	
	handler := rateLimitMiddleware(h)
	if r.AuthRequired {
		handler = apiKeyMiddleware(handler)
	}

	routes = append(routes, routing.Route{
		Method:     r.Method,
		PathPrefix: r.PathPrefix,
		Handler:    handler,
	})
}
```

### Step 5: Update `configs/gateway.example.yaml`
Replace `api_keys` with `clients` array and add `auth_required` to routes:
```yaml
clients:
  - client_id: "client-alpha"
    key_hash_sha256: "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8" # SHA-256 hex of "password"
    enabled: true
    tier: "premium"
  - client_id: "client-beta"
    key_hash_sha256: "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b" # SHA-256 hex of "secret123"
    enabled: false
    tier: "basic"
routes:
  - name: "api-root"
    method: "GET"
    path_prefix: "/api"
    upstream: "http://localhost:9000"
    auth_required: true
```

### Step 6: Update Unit and Integration Tests
- `internal/platform/config/config_test.go`: Test invalid hex length, invalid hex characters, valid client configs, and `auth_required` route flag.
- `internal/apikeys/apikeys_test.go`: Test valid key matching against SHA-256 hash, missing key, invalid key, disabled client (`enabled: false`), and context injection of `client_id`, `tier`, and `auth_subject`.
- `test/integration/api_keys_test.go`: Test end-to-end proxy behavior with valid SHA-256 keys, missing keys, disabled keys, and public route authentication bypass when `auth_required: false`.

## Files / Areas Touched
- `internal/platform/config/config.go`
- `internal/platform/config/config_test.go`
- `internal/shared/ctxkeys/ctxkeys.go`
- `internal/apikeys/middleware.go`
- `internal/apikeys/apikeys_test.go`
- `cmd/gateway/main.go`
- `configs/gateway.example.yaml`
- `test/integration/api_keys_test.go`

## Validation
Execute the following verification suite:
- `go test ./internal/platform/config/...`
- `go test ./internal/shared/ctxkeys/...`
- `go test ./internal/apikeys/...`
- `go test -race ./...`
- `go test -tags=integration ./test/integration/...`
- `golangci-lint run ./...`

## Risks
- **Config Migration Disruption:** Replacing `api_keys: []string` with `clients: []ClientConfig` breaks existing configuration files if not updated. Error messages during startup must clearly indicate invalid configuration fields.
- **Timing Leak on Key Length:** Ensure constant-time comparison is executed against 64-character SHA-256 hex string outputs rather than variable-length raw header strings.
- **Context Loss:** Verify context modification (`r.WithContext(ctx)`) properly passes downstream to enable structured logging and metrics collection.

## Rollback / Rework Notes
This change is delivered as a single cohesive git commit. In the event of a rollback, reverting the commit cleanly restores the legacy string-slice API key verification. If downstream execution fails or rejections occur, feedback will be logged in `output/rejections.md` for re-planning.

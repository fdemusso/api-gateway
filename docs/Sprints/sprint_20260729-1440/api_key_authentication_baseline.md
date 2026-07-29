# Sprint Plan: API Key Authentication Baseline

## Objective
Introduce global API key authentication for the API Gateway data port (`:8080`) to protect downstream services from unauthorized external traffic. This slice enforces static `X-API-Key` validation on matched requests before proxying while maintaining full observability and port isolation.

## User / Problem Statement
Without access control on the data port, any client can send HTTP requests through the gateway to upstream services. Gateway operators need a lightweight, low-overhead baseline authentication mechanism to block unauthorized traffic at the perimeter and emit structured audit logs and metrics for unauthorized attempts.

## Scope
- New slice `internal/apikeys` providing a static in-memory API key validation middleware using constant-time string comparison (`crypto/subtle.ConstantTimeCompare`).
- Support for `X-API-Key` HTTP header inspection on incoming requests.
- Immediate rejection with HTTP `401 Unauthorized` and standard JSON error envelope (`httpx.WriteError`) when the key is missing or invalid, avoiding any distinction between missing vs. invalid keys in client responses.
- Update `internal/platform/config` to parse `api_keys` from YAML and `GATEWAY_API_KEYS` from environment variables, including configuration validation.
- Update `internal/observability`'s `classifyOutcome` to map `401 Unauthorized` responses to `outcome = "unauthorized"`, recording the matched route prefix and `upstream = "none"`.
- Wire `apikeys.Middleware` into `cmd/gateway/main.go` after route matching and before upstream proxying.
- Update `configs/gateway.example.yaml` with sample API key configuration.
- Comprehensive unit and integration test coverage.

## Non-Goals
- Per-route or per-consumer API key configurations or bypass lists.
- Dynamic key reloading, external key databases, or runtime configuration updates.
- Distinguishing missing keys vs invalid keys in metrics or client responses.
- Advanced authentication schemes (JWT, OAuth2, Bearer tokens, HMAC signatures).
- Extraction of API keys from query parameters, cookies, or request bodies.
- Authentication on the management/observability port (`:9090`).

## Impacted Slices
- `internal/apikeys`: New slice created for API key middleware policy enforcement.
- `internal/platform/config`: Modified to parse, default, and validate `api_keys` config setting and `GATEWAY_API_KEYS` env override.
- `internal/observability`: Modified `classifyOutcome` to classify HTTP 401 as `outcome = "unauthorized"` with `upstream = "none"`.
- `cmd/gateway`: Modified composition root to construct `apikeys.Middleware` and wrap per-route proxy handlers.
- `configs`: Updated `gateway.example.yaml` with sample configuration.

## Design Notes

### Pre-Computation Analysis
- **Existing Slices/Packages Analyzed:**
  - `internal/routing`: Route matching returns a matched route prefix before delegating to the target handler.
  - `internal/proxy`: Upstream reverse proxy handler wrapped by route matching.
  - `internal/observability`: Wraps `http.ResponseWriter` with `recorder` capturing status, route prefix, and upstream host.
  - `internal/shared/httpx`: Provides `httpx.WriteError` for standard JSON error formatting.
  - `internal/shared/ctxkeys`: Provides `ctxkeys.RequestID` for retrieving the request ID from context.
- **Boundaries Affected:**
  - `internal/apikeys`: New VSA slice. Strictly depends only on `net/http`, `crypto/subtle`, `internal/shared/httpx`, and `internal/shared/ctxkeys`.
  - `internal/platform/config`: Platform package updated to hold `APIKeys []string`.
  - `internal/observability`: Slice updated to handle 401 classification.
- **Downstream Impact:** Zero breaking changes to existing slice contracts. Unmatched routes continue returning 404 before reaching authentication. Management port `:9090` remains isolated and unauthenticated.

### VETO Audit
- **VSA Isolation:** `internal/apikeys` does NOT import any other `internal/<slice>` package (`routing`, `proxy`, `observability`). Inter-slice dependencies are zero. Passed VETO audit.
- **Shared Minimization:** No new types or functions added to `internal/shared`. Uses existing `httpx.WriteError` and `ctxkeys.RequestID`. Passed VETO audit.
- **Platform Purity:** `internal/platform/config` stores mechanical configuration values (`APIKeys []string`) loaded from YAML/env without embedding domain rules or policy logic. Passed VETO audit.
- **Stdlib-First:** Uses standard library `crypto/subtle.ConstantTimeCompare` and `net/http`. No external authentication frameworks or third-party crypto packages added. Passed VETO audit.
- **Storage Escalation:** In-memory static key slice (`[]string`) loaded at gateway startup. No database or Redis required. Passed VETO audit.

## Implementation Steps

1. **Create `internal/apikeys` Slice:**
   - Create `internal/apikeys/middleware.go`:
     ```go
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
     ```

2. **Update `internal/platform/config`:**
   - Modify `internal/platform/config/config.go`:
     - Add `APIKeys []string` to `Config` struct.
     - Add `APIKeys []string` `yaml:"api_keys"` to `rawConfig` struct.
     - In `applyEnvOverrides`: Add check for `GATEWAY_API_KEYS` env variable (comma-separated list of keys).
     - In `validate`: Add validation that no string in `APIKeys` is empty.

3. **Update `internal/observability`:**
   - Modify `classifyOutcome` in `internal/observability/observability.go`:
     ```go
     case status == http.StatusUnauthorized:
         outcome = "unauthorized"
         upstreamLabel = "none"
     ```

4. **Wire in Composition Root (`cmd/gateway/main.go`):**
   - Import `github.com/flaviodemusso/api-gateway/internal/apikeys`.
   - Construct `apiKeyMiddleware := apikeys.Middleware(cfg.APIKeys)`.
   - Wrap each route's proxy handler before appending to route table:
     ```go
     routes = append(routes, routing.Route{
         Method:     r.Method,
         PathPrefix: r.PathPrefix,
         Handler:    apiKeyMiddleware(h),
     })
     ```

5. **Update Example Config (`configs/gateway.example.yaml`):**
   - Add `api_keys` block with sample keys:
     ```yaml
     api_keys:
       - "dev-key-12345"
       - "dev-key-67890"
     ```

6. **Unit & Integration Tests:**
   - `internal/apikeys/apikeys_test.go`: Test valid key, missing header, invalid key, multiple keys, empty whitelist.
   - `internal/platform/config/config_test.go`: Test parsing `api_keys`, `GATEWAY_API_KEYS` env override, validation rules.
   - `internal/observability/observability_test.go`: Test 401 classification yields `outcome = "unauthorized"`.
   - `test/integration/api_keys_test.go`: Test end-to-end proxy behavior with valid/invalid/missing API key headers and metrics outcome reporting.

## Files / Areas Touched
- `internal/apikeys/middleware.go` (created)
- `internal/apikeys/apikeys_test.go` (created)
- `internal/platform/config/config.go` (modified)
- `internal/platform/config/config_test.go` (modified)
- `internal/observability/observability.go` (modified)
- `internal/observability/observability_test.go` (modified)
- `cmd/gateway/main.go` (modified)
- `configs/gateway.example.yaml` (modified)
- `test/integration/api_keys_test.go` (created)

## Validation
- `go test ./internal/apikeys/...`
- `go test ./internal/platform/config/...`
- `go test ./internal/observability/...`
- `go test -race ./...`
- `golangci-lint run ./...`

## Risks
- **Timing Side-Channels:** Addressed by enforcing constant-time comparisons (`subtle.ConstantTimeCompare`) across all keys in the whitelist.
- **Config Misconfiguration:** If an operator provides empty strings in `api_keys`, startup config validation halts execution with a clear error.
- **Metric Labeling Leak:** Standardized to opaque `outcome = "unauthorized"`, `route = <matched_prefix>`, and `upstream = "none"` to prevent leaking key existence details.

## Rollback / Rework Notes
- The changes are additive and self-contained. If API key authentication needs to be disabled or reverted, setting `api_keys` to an empty list or removing the middleware wrapping in `cmd/gateway/main.go` safely restores unauthenticated behavior.

### Pre-Computation Analysis
a) Existing slices/packages relevant: `internal/apikeys`, `cmd/gateway`.
b) Boundaries affected: The change is confined to `internal/apikeys` logic and its dependency injection in `cmd/gateway/main.go`.
c) Downstream impact: None on other slices. The `config` package already handles hex validation.

### VETO Audit
- No cross-imports introduced.
- No `internal/shared` modifications.
- Strict adherence to `stdlib-first`: using `sync/atomic` and `crypto/subtle`.
- In-memory constraint respected: dynamic configuration is achieved via `atomic.Pointer` without external stores.
- Result: APPROVED.

# Sprint Plan Template

## Objective
Implement zero-allocation, constant-time API key authentication in the request hot path. This eliminates string-to-byte conversion overhead and prepares the gateway for lock-free dynamic credential rotation.

## User / Problem Statement
The current proxy loop suffers from micro-allocations converting hexadecimal configuration strings to bytes during every API request. This GC pressure scales with load, reducing concurrency headroom. By pre-decoding keys at initialization, the hot path becomes completely allocation-free.

## Scope
- Refactoring `apikeys.Client` to store a `[32]byte` binary array instead of a hex string.
- Introducing `apikeys.Authenticator` wrapper to hold an `atomic.Pointer[[]Client]` to enable safe, lock-free hot path reads.
- Updating `cmd/gateway/main.go` to perform hex decoding at startup and wire the new `Authenticator`.
- Updating `internal/apikeys/apikeys_test.go` to match new signatures.

## Non-Goals
- Real-time reloading of `gateway.yaml` (dynamic updates will just swap the atomic pointer when implemented later).
- Consolidating request metadata (planned for Sprint 3).

## Impacted Slices
- `internal/apikeys`: Modified types and middleware.
- `cmd/gateway`: Initialization and wiring.

## Design Notes
- Utilizing `sync/atomic.Pointer` allows the middleware to load the active client list concurrently without `sync.RWMutex` contention.
- `crypto/subtle.ConstantTimeCompare` operates directly on binary arrays (`[32]byte` slices), fulfilling the security requirement while eliminating hot-path allocations.
- Graphify confirmed that `internal/apikeys` only affects `cmd/gateway/main.go` and internal tests, safely isolating this change.

## Implementation Steps
1. Modify `internal/apikeys/middleware.go`:
   - Change `Client.KeyHashSHA256` type from `string` to `[32]byte`.
   - Create `Authenticator` struct containing `clients atomic.Pointer[[]Client]`.
   - Create `NewAuthenticator() *Authenticator` and `(a *Authenticator) UpdateClients(clients []Client)` to initialize and safely swap the client slice.
   - Refactor `Middleware` as a method on `Authenticator`: `func (a *Authenticator) Middleware() func(http.Handler) http.Handler`.
   - Inside `Middleware()`, load clients via `a.clients.Load()`. Hash incoming key via `sha256.Sum256([]byte(rawKey))` and compare directly against `c.KeyHashSHA256[:]` using `subtle.ConstantTimeCompare`. Remove all `hex.EncodeToString` calls.
2. Modify `cmd/gateway/main.go`:
   - During `apiClients` construction, decode `c.KeyHashSHA256` string using `encoding/hex.DecodeString`.
   - Instantiate `authenticator := apikeys.NewAuthenticator()` and call `authenticator.UpdateClients(apiClients)`.
   - Replace `apiKeyMiddleware := apikeys.Middleware(apiClients)` with `apiKeyMiddleware := authenticator.Middleware()`.
3. Modify `internal/apikeys/apikeys_test.go`:
   - Update test mock clients to pass `[32]byte` arrays instead of strings.
   - Use `Authenticator.Middleware()` in the test server setup.

## Files / Areas Touched
- `internal/apikeys/middleware.go`
- `internal/apikeys/apikeys_test.go`
- `cmd/gateway/main.go`

## Validation
- `go test -race ./internal/apikeys/...`
- `go test -race ./cmd/gateway/...`
- `golangci-lint run ./...`
- `go test -bench=. ./internal/apikeys/...` to verify allocation reduction.

## Risks
- Misconfigured hex decoding in `main.go` leading to startup panics, mitigated by strict validation in `platform/config/config.go`.
- Memory leaks if references to old slices are retained, prevented by standard GC semantics and `atomic.Pointer`.

## Rollback / Rework Notes
- Safe to revert: simply restore the previous string comparison logic in `internal/apikeys/middleware.go` and `cmd/gateway/main.go`. No persistent data migrations or schema changes are involved.

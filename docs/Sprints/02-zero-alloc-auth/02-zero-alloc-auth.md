### Pre-Computation Analysis
a) **Relevant Slices/Packages**: 
   - `internal/apikeys`: Contains the authentication middleware which requires optimization.
   - `cmd/gateway/main.go`: Wires the `cfg.Clients` into `apikeys.Client`, requiring an update to decode hex string configurations into binary arrays at startup.
   - `internal/shared/ctxkeys`: Contains the `RequestState` carrier which `apikeys` mutates. No changes needed to `ctxkeys` itself, but usage in `apikeys` must be updated to zero-allocation mutating.

b) **Exact Boundaries**:
   - `internal/apikeys` imports `internal/shared/ctxkeys` and `internal/shared/httpx`. No cross-slice imports are added.
   - The contract between `cmd/gateway/main.go` and `internal/apikeys` changes slightly, as `apikeys.Client` struct fields change.

c) **Downstream Impact**:
   - All downstream middlewares and handlers will continue to read from `RequestState` transparently. No other slices need modification.

### VETO Audit
- **Zero Cross-Imports**: Confirmed. `internal/apikeys` does not import any other slice, only `internal/shared`.
- **Platform Purity**: Confirmed. No changes are being made to `internal/platform`. The parsing of hex strings into binary arrays happens in `cmd/gateway/main.go` during wiring.
- **Shared Minimalism**: Confirmed. No new concepts are being added to `internal/shared`. We are leveraging the existing `RequestState` carrier.
- **Stdlib-First**: Confirmed. We use `crypto/sha256` and `crypto/subtle` to replace string allocations with constant-time binary compares.
- **In-Memory-First**: Confirmed. Authentication remains fully in-memory and stateless.

---

# Sprint Plan Template (Strictly Enforced)

## Objective
Implement zero-allocation API key authentication by pre-decoding API keys into binary arrays at startup, performing constant-time binary matching in the hot path, and eliminating HTTP request copy allocations by mutating the context carrier in place.

## User / Problem Statement
The API Gateway Data Plane currently suffers from inefficiencies in the auth hot path due to string encodings (`hex.EncodeToString`), linear iteration with slice matching, and nested `r.WithContext(ctx)` calls. High-throughput service consumers require zero-allocation API key auth and single-carrier propagation to achieve minimal latency and low GC overhead under heavy traffic.

## Scope
- Refactor `apikeys.Client` struct to use `[32]byte` for `KeyHashSHA256` instead of `string`.
- Update `cmd/gateway/main.go` to hex-decode API keys during bootstrap and populate the new `[32]byte` arrays.
- Update `internal/apikeys/middleware.go` to directly hash `X-API-Key` into a `[32]byte` array and use `subtle.ConstantTimeCompare` without allocating strings.
- Update `internal/apikeys/middleware.go` to retrieve `ctxkeys.GetState(r.Context())` and mutate the fields in place, avoiding `r.WithContext(ctx)` allocations.

## Non-Goals
- Updating route matching to Radix tree (this was handled in Sprint 1).
- Adding new authentication mechanisms like JWT (out of scope for this sprint).
- Implementing hot-reload of API keys (this is Sprint 5: 05-hot-reload-control-plane).

## Impacted Slices
- `internal/apikeys`: Modifying auth logic for zero allocations.
- `cmd/gateway`: Modifying the wiring logic for configuration loading.

## Design Notes
The strategy eliminates all allocations in the authentication hot path. `sha256.Sum256` natively returns a `[32]byte` array. By pre-decoding the expected hex strings from the configuration into `[32]byte` arrays at initialization (in `main.go`), we can match the incoming hash byte-for-byte using `subtle.ConstantTimeCompare(sum[:], wantBytes[:])`. We avoid the overhead of `context.WithValue` and `r.WithContext` by retrieving the `*RequestState` initialized by the root `CarrierMiddleware` and directly mutating its fields.

## Implementation Steps
1. **Update `internal/apikeys/middleware.go` Client struct**:
   - Change `KeyHashSHA256 string` to `KeyHashSHA256 [32]byte`.
2. **Update `cmd/gateway/main.go`**:
   - Inside the loop mapping `cfg.Clients`, use `hex.DecodeString(c.KeyHashSHA256)` to decode the string into bytes.
   - Copy the decoded bytes into a `[32]byte` array.
   - Assign the array to `KeyHashSHA256` when appending to `apiClients`.
3. **Refactor `internal/apikeys/middleware.go` Middleware**:
   - Keep `rawKey := r.Header.Get("X-API-Key")`.
   - Keep `sum := sha256.Sum256([]byte(rawKey))`.
   - Remove `hex.EncodeToString(sum[:])` and string byte slice conversions.
   - Iterate over `clients`, directly comparing `sum[:]` and `c.KeyHashSHA256[:]` using `subtle.ConstantTimeCompare`.
   - If matched, retrieve the state carrier: `state := ctxkeys.GetState(r.Context())`.
   - If `state != nil`, mutate directly: `state.ClientID = matchedClient.ID`, `state.Tier = matchedClient.Tier`, `state.AuthSubject = "api_key"`.
   - Call `next.ServeHTTP(w, r)` directly. *Do not use `r.WithContext(ctx)`*.

## Files / Areas Touched
- `internal/apikeys/middleware.go`
- `cmd/gateway/main.go`
- `internal/apikeys/apikeys_test.go` (to fix test compilation due to struct changes)
- `test/integration/api_keys_test.go` (to fix integration test compilation)
- `test/integration/gateway_test.go` (to fix integration test compilation)
- `benchmarks/go/benchmark_test.go` (to fix benchmark compilation)

## Validation
- `go test ./internal/apikeys/...`
- `go test -race ./...`
- `golangci-lint run ./...`
- `go test -bench=. ./benchmarks/go/...` (Verify zero allocations in auth hot-path benchmarks)

## Risks
- **Panics on missing Carrier**: If a route is configured to use API keys but the `CarrierMiddleware` was bypassed (which shouldn't happen based on architecture), `GetState()` might return nil. The implementation should safely handle `state == nil` by skipping mutation or logging, though it won't crash since `nil` checks are standard.
- **Config Parsing Failures**: If the configuration contains invalid hex strings for `KeyHashSHA256`, `hex.DecodeString` will return an error. `main.go` must handle this gracefully and crash at startup.

## Rollback / Rework Notes
Safe to revert using standard Git revert, since these changes do not alter external APIs or persistency schemas. Backward compatibility of config is maintained (still reads hex strings from YAML).

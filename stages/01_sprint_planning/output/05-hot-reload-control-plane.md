### Pre-Computation Analysis
a) Relevant slices/packages: `cmd/gateway/main.go`, `internal/platform/httpserver`, `internal/platform/config`.
b) Boundaries affected: The original sprint brief requested `internal/shared/snapshot`. This crosses a boundary by placing pure mechanics (atomic pointer) in the domain-specific `shared` package.
c) Downstream impact: Hot-reloading replaces the entire routing tree and all per-route middlewares (including API keys, rate limit configs). In-flight requests will finish using the old snapshot tree. The Redis client and Observability registry will remain long-lived and be passed into the new tree builder.

### VETO Audit
- **VETO**: The ROADMAP proposed `internal/shared/snapshot`. However, a `RuntimeSnapshot` (an atomic wrapper around `http.Handler`) carries zero gateway-domain knowledge. According to `architecture.md` (PLATFORM PURITY), it must be placed in `internal/platform` (specifically `internal/platform/httpserver`), not `shared`.
- **ADJUSTMENT**: The plan will place `HandlerSnapshot` in `internal/platform/httpserver/snapshot.go`.

## Objective
Implement a zero-lock hot-reload mechanism that atomically swaps the entire API gateway routing tree and configuration when a `SIGHUP` signal is received, without dropping in-flight requests.

## User / Problem Statement
Administrators need to update routes, rate limits, and API keys without restarting the gateway process, as restarts drop active connections and disrupt upstream traffic.

## Scope
- Create a thread-safe `HandlerSnapshot` wrapper in `internal/platform/httpserver`.
- Extract the HTTP handler wiring logic in `cmd/gateway/main.go` into a reusable builder function.
- Add a background goroutine in `main.go` listening for `SIGHUP` to reload the config and swap the handler.

## Non-Goals
- Dynamic config discovery from a database (etcd, Consul). We are strictly hot-reloading from the existing YAML file.
- Hot-reloading the base HTTP server port/address or Redis address. Those still require a full process restart.

## Impacted Slices
- `internal/platform/httpserver`: adding `snapshot.go`. (Purely mechanical `http.Handler` pointer swap, satisfies PLATFORM PURITY).
- `cmd/gateway/main.go`: refactoring the wiring and adding the signal listener.

## Design Notes
The `HandlerSnapshot` will hold an `atomic.Pointer[http.Handler]`. Its `ServeHTTP` method will simply load the pointer and delegate to it. This allows `main.go` to inject the snapshot into the `http.Server` once, and atomically swap the underlying tree later. By preserving the existing `redis.Client`, `observability.Registry`, and `resilience.Manager` across reloads, we avoid connection leaking, metrics resetting, and circuit-breaker state loss.

## Implementation Steps
1. **Create Snapshot Primitive**:
   Create `internal/platform/httpserver/snapshot.go`:
   ```go
   package httpserver
   import (
       "net/http"
       "sync/atomic"
   )
   type HandlerSnapshot struct {
       ptr atomic.Pointer[http.Handler]
   }
   func NewHandlerSnapshot(initial http.Handler) *HandlerSnapshot {
       s := &HandlerSnapshot{}
       s.Swap(initial)
       return s
   }
   func (s *HandlerSnapshot) Swap(h http.Handler) {
       s.ptr.Store(&h)
   }
   func (s *HandlerSnapshot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
       h := *s.ptr.Load()
       h.ServeHTTP(w, r)
   }
   ```

2. **Refactor `main.go` Wiring**:
   Extract the routing and middleware composition from `main()` into a new function:
   ```go
   func buildHandlerTree(
       cfg *config.Config, 
       logger *logging.Logger, 
       redisClient *redis.Client, 
       reg *observability.Registry, 
       resManager *resilience.Manager, 
       resTransport http.RoundTripper,
   ) http.Handler
   ```
   This function returns the root `http.Handler` (including the `observability.Middleware` wrapper).

3. **Wire Snapshot in `main()`**:
   - Call `buildHandlerTree` to get the initial handler.
   - Wrap it: `snapshot := httpserver.NewHandlerSnapshot(initialHandler)`.
   - Pass `snapshot` to `httpserver.Run` for the main server.

4. **Implement Hot-Reload Signal Loop**:
   - In `main()`, create a channel for `SIGHUP`:
     ```go
     reloadCh := make(chan os.Signal, 1)
     signal.Notify(reloadCh, syscall.SIGHUP)
     ```
   - Launch a goroutine that loops over `reloadCh`.
   - On signal, call `config.Load(*configPath)`. If it fails, log the error and continue (do not crash).
   - If successful, call `buildHandlerTree` with the new config.
   - Swap the snapshot: `snapshot.Swap(newHandler)`.
   - Log successful reload.

## Files / Areas Touched
- `internal/platform/httpserver/snapshot.go` (new)
- `internal/platform/httpserver/snapshot_test.go` (new)
- `cmd/gateway/main.go` (modified)

## Validation
- `go test -race ./internal/platform/httpserver/...`
- `golangci-lint run ./...`
- Manual validation: start server, curl an endpoint, modify `configs/gateway.yaml` to add a new route, run `kill -HUP <pid>`, verify the new route works without dropping traffic.

## Risks
- Concurrency issues during the atomic swap (handled by `atomic.Pointer`).
- Resource leaks if old route components (like unused upstreams) hold open connections (handled by Go's GC and transport idle timeouts).

## Rollback / Rework Notes
Additive changes in `main.go`. If hot-reloading proves unstable, we can revert `main.go` to pass the handler directly to `httpserver.Run` and drop the signal listener.

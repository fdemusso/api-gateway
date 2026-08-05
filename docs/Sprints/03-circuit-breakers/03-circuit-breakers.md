# Sprint Plan: 03-circuit-breakers

## Objective
Implement Zero-Alloc Context Carrier integration for the Upstream Circuit Breaker and provide a Redis Circuit Breaker Wrapper. This ensures fail-fast resilience for both upstream HTTP services and internal Redis datastores without allocating memory in the hot path.

## User / Problem Statement
High-throughput gateway operations demand zero-allocation context propagation on the hot path. The current Upstream Circuit Breaker implementation allocates a new context per request, violating the strict Zero-Alloc Carrier constraint. Additionally, a local Redis Circuit Breaker wrapper is needed to protect the Data Plane from Redis latencies or outages by failing fast, instead of waiting for timeouts on every incoming request.

## Scope
- Update `internal/shared/ctxkeys.RequestState` to track CB state natively, eliminating context allocations.
- Refactor `internal/resilience` middleware and transport to use the pooled `RequestState` carrier.
- Provide `resilience.RedisBreaker` implementing `redis.Scripter` (via embedding) to intercept `Eval` and `EvalSha` for Redis fail-fast behavior.
- Update `cmd/gateway/main.go` to inject the `Manager` into the Upstream transport.

## Non-Goals
- Implementing the In-Memory Token Bucket Fallback in `ratelimit` (This is deferred to Sprint 4: `04-resilient-ratelimit`).
- Synchronization of Circuit Breaker states across gateway instances (strictly local-only, explicitly rejected during ideation).
- Adding unrelated domain properties to `ctxkeys.RequestState`.

## Impacted Slices
- `internal/shared/ctxkeys`: Adding `CBState` and `CBName` to the `RequestState` struct. This touches `shared` but clears the duplication bar because `resilience` writes it and `observability` (and future `ratelimit` telemetry) reads it.
- `internal/resilience`: Refactoring middleware/transport and adding the Redis wrapper.
- `cmd/gateway`: Wiring updates for the new `Transport` constructor.

## Design Notes
### Pre-Computation Analysis
- `internal/resilience` already correctly manages Open/Closed/HalfOpen states and tripping predicates for upstream calls (500, 502, 503, 504 are counted; 4xx/429 are ignored via `isRequestFailure`).
- The carrier context injection in `resilience/middleware.go` violates the Zero-Alloc constraint, so we must remove `context.WithValue` and use the existing `RequestState` carrier injected at the server root.
- `internal/proxy` uses `resilience.Transport`, which will need a `Manager` reference to look up the breaker by name dynamically.

### VETO Audit
- **Zero-Alloc Carrier**: By writing primitive fields directly to the `RequestState` pointer pulled from the sync pool, we respect the single-injection rule.
- **Redis Wrapper**: We embed `redis.Scripter` in `resilience.RedisBreaker` to wrap Redis calls. Adding this to `resilience` is valid as it encapsulates all circuit-breaking logic, relying only on the external `go-redis` library without cross-importing `ratelimit`. No distributed state is stored.

## Implementation Steps
1. **Update `internal/shared/ctxkeys/ctxkeys.go`**:
   - Add `CBState int` to `RequestState`.
   - Add `CBName string` to `RequestState`.

2. **Update `internal/resilience/middleware.go`**:
   - Remove `circuitBreakerContextKey`, `CircuitBreakerInfo`, and the `WithCircuitBreakerInfo` functions.
   - In `Middleware`, remove `request.WithContext(...)`.
   - Fetch the pooled state via `s := ctxkeys.GetState(request.Context())`. If `s != nil`, mutate it directly: `s.CBState = int(stateAtAllow)` and `s.CBName = upstreamReference`.
   - Forward the request unmodified: `nextHandler.ServeHTTP(writer, request)`.
   - *Note: Update `middleware_test.go` to mock the context with `ctxkeys.WithState`.*

3. **Update `internal/resilience/transport.go`**:
   - Change `NewTransport` to accept the manager: `func NewTransport(nextRoundTripper http.RoundTripper, manager *Manager) *Transport`.
   - In `RoundTrip(request *http.Request)`, fetch state via `s := ctxkeys.GetState(request.Context())`.
   - If `s == nil` or `s.CBName == ""`, fall back to `transport.nextRoundTripper.RoundTrip(request)`.
   - Get the breaker: `breaker := transport.manager.Get(s.CBName)`. If nil, proceed normally.
   - Execute the round trip, and finally call `breaker.OnResult(State(s.CBState), roundTripError, extractStatusCode(response))`.
   - *Note: Update `transport_test.go` accordingly.*

4. **Create `internal/resilience/redis_breaker.go`**:
   - Define `var ErrCircuitBreakerOpen = errors.New("circuit breaker is open")`.
   - Define `type RedisBreaker struct { redis.Scripter; breaker *CircuitBreaker }`. (Embedding `redis.Scripter` satisfies unimplemented methods).
   - Create constructor `NewRedisBreaker(client redis.Scripter, breaker *CircuitBreaker) *RedisBreaker`.
   - Override `Eval(ctx context.Context, script string, keys []string, args ...interface{}) *redis.Cmd`:
     - Call `isAllowed, stateAtAllow := rb.breaker.Allow()`.
     - If not allowed, create an error command: `cmd := redis.NewCmd(ctx, "eval"); cmd.SetErr(ErrCircuitBreakerOpen); return cmd`.
     - Else, execute `cmd := rb.Scripter.Eval(ctx, script, keys, args...)`.
     - Call `rb.breaker.OnResult(stateAtAllow, cmd.Err(), 0)`.
     - Return `cmd`.
   - Override `EvalSha(ctx context.Context, sha1 string, keys []string, args ...interface{}) *redis.Cmd` identically (using `"evalsha"` for the dummy cmd).

5. **Update `cmd/gateway/main.go`**:
   - Update `resilienceTransport := resilience.NewTransport(baseTransport, resilienceManager)`.

## Files / Areas Touched
- `internal/shared/ctxkeys/ctxkeys.go`
- `internal/resilience/middleware.go`
- `internal/resilience/middleware_test.go`
- `internal/resilience/transport.go`
- `internal/resilience/transport_test.go`
- `internal/resilience/redis_breaker.go` (new)
- `cmd/gateway/main.go`

## Validation
- `go test ./internal/resilience/...`
- `go test -race ./...`
- `golangci-lint run ./...`

## Risks
- Modifying the middleware breaks existing unit tests that assume context injection. Ensure `middleware_test.go` and `transport_test.go` construct a dummy `RequestState` using `ctxkeys.WithState`.
- `redis.NewCmd` takes a variable number of interface arguments; providing the base command name (e.g. `"eval"`) ensures it initializes cleanly without panicking before `.SetErr()` is applied.

## Rollback / Rework Notes
- Revert the `ctxkeys.RequestState` additions and restore `context.WithValue` allocation in `middleware.go` if the pointer mutation introduces race conditions. Delete `redis_breaker.go` and remove the manager from the `Transport` struct.

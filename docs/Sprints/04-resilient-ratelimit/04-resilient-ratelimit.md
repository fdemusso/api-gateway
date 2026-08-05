### Pre-Computation Analysis
a) **Relevant slices**: `internal/ratelimit` (requires updates for the fallback logic and outcome tracking) and `internal/resilience` (already maintains the Redis Circuit Breaker state). `cmd/gateway/main.go` will handle the dependency wiring.
b) **Boundaries affected**: `ratelimit` must monitor `resilience`'s CB state, but cross-importing `resilience` into `ratelimit` would violate VSA. We will define an interface inside `ratelimit` and adapt it in `main.go`.
c) **Downstream impact**: The `internal/observability` slice will seamlessly record the new contextual outcomes via `ctxkeys.WithOutcome`.

### VETO Audit
- **VSA cross-imports**: Addressed by using a local `CircuitBreaker` interface inside `ratelimit`. No cross-import will occur. Pass.
- **Platform purity**: `platform` is untouched. Pass.
- **Shared minimalism**: Relies only on existing `ctxkeys.WithOutcome`. Pass.
- **Storage escalation**: The fallback is an in-memory mechanism, strictly adhering to the in-memory-first principle. Pass.
HANDOFF -> caveman_coder

## Objective
Implement a local in-memory token bucket fallback for the rate limiter to guarantee gateway availability and track granular fallback outcomes when the Redis backend is unavailable or its circuit breaker is open.

## User / Problem Statement
When the Redis backend goes down or experiences high latency (triggering an open circuit breaker), the gateway currently fails to rate limit effectively or drops requests. We need the API Gateway to route traffic using a degraded, local in-memory rate limiter to maximize uptime, while ensuring we can distinguish fallback metrics from normal operations.

## Scope
- Define a `CircuitBreaker` interface within `internal/ratelimit`.
- Implement a thread-safe, in-memory token bucket fallback per API key in `ratelimit.Limiter`.
- Update `Limiter.Allow` to utilize the local fallback when the circuit breaker is open or a Redis execution fails.
- Update `ratelimit.Middleware` to track granular outcomes (`rate_limit_local_fallback`, `rate_limit_local_fallback_limited`).

## Non-Goals
- We will not synchronize local buckets across gateway instances; the fallback is intentionally degraded and independent.
- We will not implement a general caching layer for the fallback mechanism.

## Impacted Slices
- `internal/ratelimit`: Add in-memory token bucket logic, outcome tracking, and a `CircuitBreaker` interface.
- `cmd/gateway`: Wire the `resilience` circuit breaker to the `ratelimit` package using an adapter.

## Design Notes
To respect VSA isolation and prevent `ratelimit` from directly importing `resilience`, `ratelimit` specifies a minimal `CircuitBreaker` interface. `cmd/gateway/main.go` implements an adapter to bridge `resilience.CircuitBreaker` to `ratelimit.CircuitBreaker`. The in-memory fallback will utilize a `sync.Map` to store per-API-key `localBucket` structs, each protected by a `sync.Mutex`, allowing token bucket logic to execute without relying on external storage.

## Implementation Steps
1. Define the `CircuitBreaker` interface in `internal/ratelimit/limiter.go` requiring `Allow() (bool, any)` and `OnResult(any, error)`.
2. Add a `localBucket` struct in `internal/ratelimit/limiter.go` containing `mutex sync.Mutex`, `tokens float64`, and `lastRefill time.Time`.
3. Add a `localBuckets sync.Map` field to `Limiter`.
4. Implement `localAllow(apiKey string, now time.Time) (bool, time.Duration)` in `Limiter` that executes the token bucket algorithm in-memory.
5. Update `Limiter.Allow()`: Check if `cb` (CircuitBreaker) is present. If `cb.Allow()` returns false, bypass Redis entirely, invoke `localAllow`, and return `ErrCircuitOpen`. If Redis executes but fails, invoke `localAllow`.
6. Update `ratelimit.Middleware`: Differentiate between fallback success and limit exceeded. Instead of a single `rate_limit_backend_unavailable`, set `ctxkeys.WithOutcome` to `rate_limit_local_fallback` if allowed, or `rate_limit_local_fallback_limited` if rate limited during the fallback.
7. In `cmd/gateway/main.go`, create a `redisCBAdapter` to satisfy `ratelimit.CircuitBreaker` by delegating to `resilience.CircuitBreaker`.
8. Wire the adapter to `ratelimit.New` using a new `ratelimit.WithCircuitBreaker` configuration option.

## Files / Areas Touched
- `internal/ratelimit/limiter.go`
- `internal/ratelimit/limiter_test.go`
- `cmd/gateway/main.go`

## Validation
- `go test ./internal/ratelimit/...`
- `go test -race ./internal/ratelimit/...`
- `golangci-lint run ./...`

## Risks
- Concurrency hazards in `localAllow` implementation; proper locking on the API key bucket is mandatory.
- Overall throughput may temporarily increase globally during a fallback since local buckets aren't shared, but it favors availability over strict limits.

## Rollback / Rework Notes
Reverting this feature is safely achievable by removing the `WithCircuitBreaker` option during initialization in `main.go` and removing the local fallback pathways in `ratelimit.Middleware`.

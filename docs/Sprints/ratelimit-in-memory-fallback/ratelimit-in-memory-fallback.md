### Pre-Computation Analysis
a) Relevant slices: `internal/ratelimit`
b) Boundaries: Modifications are strictly contained within `internal/ratelimit` (`limiter.go` and `middleware.go`). No cross-slice boundaries are crossed.
c) Downstream impact: The middleware will now respect the boolean `allowed` result even when the Redis backend returns an error. This prevents the "Thundering Herd" on upstreams.

### VETO Audit
- VSA Enforcement: No cross-imports. The fallback is implemented locally within `internal/ratelimit`.
- Platform Purity: Maintained.
- Shared Minimalism: Maintained.
- Stdlib-first: The token bucket will be implemented natively using `sync.Map`, `sync.Mutex`, and `time.Now()` rather than importing an external rate limiter library.
- Storage Escalation: Actually moving from Redis back to in-memory for the fallback, strictly aligning with the in-memory-first philosophy.

# Sprint Plan

## Objective
Implement an in-memory token bucket fallback in the `ratelimit` slice to provide graceful degradation when Redis is unavailable, preventing the gateway from failing open unconditionally and overwhelming upstreams.

## User / Problem Statement
Currently, if the Redis rate-limiting backend experiences an outage or latency spike, the rate limiter fails open, allowing 100% of traffic through. Without a local fallback, this causes a "Thundering Herd" effect that can easily crash the upstream services the gateway is meant to protect.

## Scope
- Implement a thread-safe, local token bucket in Go inside `internal/ratelimit/limiter.go`.
- Update `Limiter.Allow()` to catch Redis errors and transparently delegate to the local token bucket instead of simply failing open.
- Store local buckets in a `sync.Map` keyed by the API Key.
- Update `internal/ratelimit/middleware.go` to respect the `allowed` decision even if the Redis backend returned an error (which indicates the fallback made the decision).

## Non-Goals
- Adding a Circuit Breaker for Redis. This is a separate concern (preventing the wait for Redis timeouts on every request when it's down) and will be handled in the next sprint to keep this sprint small and focused.
- Synchronizing the local token buckets across multiple gateway instances. The fallback is strictly per-instance.
- Periodic cleanup/eviction of the `sync.Map`. Since API keys are authenticated *before* reaching the rate limiter, the map size is bounded by the number of configured valid clients, eliminating unbounded memory leak risks.

## Impacted Slices
- `internal/ratelimit`: Implementation of the local fallback token bucket.

## Design Notes
- To respect YAGNI and Stdlib-first, we implement the token bucket natively. It requires a `localBucket` struct with a `sync.Mutex`, `tokens float64`, and `lastRefill time.Time`.
- We reuse the existing `Config` (`Capacity` and `RefillRatePerSec`) for the local buckets to ensure the fallback enforces the exact same limits as the distributed bucket.

## Implementation Steps
1. **Define Local State in `limiter.go`:**
   - Define a `localBucket` struct:
     ```go
     type localBucket struct {
         mutex      sync.Mutex
         tokens     float64
         lastRefill time.Time
     }
     ```
   - Add a `localBuckets sync.Map` field to the `Limiter` struct.
   - Initialize it in `New()`.

2. **Implement `localAllow` Logic:**
   - Add `func (l *Limiter) localAllow(apiKey string, now time.Time) (bool, time.Duration)` to `Limiter`.
   - Retrieve or create a `localBucket` for the given `apiKey` using `localBuckets.LoadOrStore`.
   - Lock the bucket's mutex.
   - Calculate elapsed time since `lastRefill`.
   - Add tokens based on `elapsed.Seconds() * l.cfg.RefillRatePerSec`, capped at `l.cfg.Capacity`.
   - Update `lastRefill = now`.
   - If `tokens >= 1.0`, decrement by 1.0 and return `true, 0`.
   - If `tokens < 1.0`, calculate `needed = 1.0 - tokens` and `retryAfter = needed / l.cfg.RefillRatePerSec`. Return `false, retryAfter` (as `time.Duration`).

3. **Update `Limiter.Allow()`:**
   - When the Redis script returns an error, log it as an error (already done).
   - Instead of returning `true, 0, err`, invoke `l.localAllow(apiKey, time.Now())` and return its results `(allowed, retryAfter, err)`. The error is still returned so the middleware knows we are in a degraded state.

4. **Update `middleware.go`:**
   - Modify the error handling block:
     ```go
     allowed, retryAfter, err := l.Allow(r.Context(), apiKey)
     if err != nil {
         // Record the degraded state in context
         ctx := ctxkeys.WithOutcome(r.Context(), "rate_limit_backend_unavailable")
         r = r.WithContext(ctx)
         // DO NOT return early here. The fallback provided the `allowed` decision.
     }

     if !allowed {
         // Handle rate limiting (429 response)
         // ...
         return
     }
     next.ServeHTTP(w, r)
     ```

## Files / Areas Touched
- `internal/ratelimit/limiter.go`
- `internal/ratelimit/limiter_test.go`
- `internal/ratelimit/middleware.go`
- `internal/ratelimit/middleware_test.go`

## Validation
- `go test -race ./internal/ratelimit/...`
- `golangci-lint run ./internal/ratelimit/...`

## Risks
- Concurrency bugs inside `localBucket`. Ensure the mutex is properly locked and unlocked, using `defer` or explicit unlocks.
- Ensure the `retryAfter` duration is correctly rounded up to at least 1 second before sending the header, mirroring the Redis implementation.

## Rollback / Rework Notes
- If the local fallback introduces lock contention overhead, revert to the pure fail-open behavior by restoring the `middleware.go` early return logic on error.

### Pre-Computation Analysis
a) Relevant Slices/Packages:
   - `internal/ratelimit`: Add `CircuitBreaker` interface, `Option` / `WithCircuitBreaker`, update `Limiter` to check circuit state before executing Redis script, fast-fail to `localAllow` when circuit is OPEN.
   - `internal/platform/config`: Add optional `CircuitBreaker *CircuitBreakerConfig` field to `RateLimitConfig` in `config.go` for YAML configuration.
   - `cmd/gateway/main.go`: Composition root wiring `resilienceManager.GetOrRegister("redis_ratelimit", ...)` with `ratelimit.New(...)` via `redisCBAdapter`.
   - `internal/ratelimit/limiter_test.go`: Unit tests with mock circuit breaker in Closed, Open, and Half-Open states.

b) Exact Boundaries Affected:
   - `internal/ratelimit` defines its own local `CircuitBreaker` interface to maintain strict Vertical Slice Architecture isolation. Zero cross-imports between `internal/ratelimit` and `internal/resilience`.
   - Wiring adapter `redisCBAdapter` lives in `cmd/gateway/main.go`.
   - `internal/platform/config` stores mechanical YAML fields.

c) Downstream Impact:
   - Eliminates cascading timeouts when Redis suffers an outage. Instead of every request waiting up to `redis_timeout_ms` (e.g., 200ms) before hitting the local fallback, requests fail fast (<1ms) to the local token bucket fallback when the circuit breaker is OPEN.
   - Circuit breaker metrics for `"redis_ratelimit"` will automatically be registered and exported via Prometheus telemetry (`/metrics`).

### VETO Audit
- **VSA Enforcement:** Confirmed. No cross-imports between `internal/ratelimit` and `internal/resilience`. Communication happens via a local interface in `ratelimit` and an adapter in `cmd/gateway/main.go`.
- **Platform Purity:** Confirmed. `internal/platform/config` only holds raw YAML configuration data structures.
- **Shared Minimalism:** Confirmed. No new types added to `internal/shared`.
- **Stdlib-First:** Confirmed. No external dependencies added.
- **Storage Escalation:** Confirmed. Circuit breaker state machine is held purely in-memory.

# Sprint Plan: ratelimit-redis-circuit-breaker

## Objective
Integrate a Circuit Breaker around Redis calls in the `ratelimit` slice to enable immediate fail-fast degradation to the in-memory token bucket fallback during Redis outages, eliminating latency spikes and thundering-herd risks.

## User / Problem Statement
When Redis experiences network partitions, slow queries, or complete failure, every incoming request waits for `redis_timeout_ms` before calling the local token bucket fallback. Under high traffic, this causes goroutine accumulation, latency spikes, and potential connection pool exhaustion. A circuit breaker detects consecutive Redis failures and immediately short-circuits subsequent Redis calls, delegating directly to the in-memory fallback without waiting for timeouts.

## Scope
- Define a decoupled `CircuitBreaker` interface inside `internal/ratelimit`.
- Support optional functional options (`Option`, `WithCircuitBreaker`) in `ratelimit.New`.
- Update `Limiter.Allow()`: check circuit breaker state before executing the Redis Lua script. If OPEN, bypass Redis and immediately invoke `localAllow(apiKey, time.Now())`.
- Report Redis execution success/failure back to the circuit breaker via `OnResult()`.
- Add optional `CircuitBreaker *CircuitBreakerConfig` to `RateLimitConfig` in `internal/platform/config`.
- Wire `resilienceManager` with `ratelimit.New` in `cmd/gateway/main.go` using a lightweight adapter `redisCBAdapter`.
- Write unit tests in `internal/ratelimit/limiter_test.go` verifying behavior in Closed, Open, and Half-Open circuit breaker states.

## Non-Goals
- Modifying the upstream HTTP circuit breaker implementation in `internal/resilience`.
- Distributed synchronization of circuit breaker state across multiple gateway instances (circuit state is per-node in-memory).
- Modifying `apikeys` or `proxy` slices.

## Impacted Slices
- `internal/ratelimit`: Added `CircuitBreaker` interface, `Option`, `WithCircuitBreaker`, updated `Allow()` to fail fast on open circuit.
- `internal/platform/config`: Added `CircuitBreaker *CircuitBreakerConfig` field to `RateLimitConfig`.
- `cmd/gateway`: Updated composition root `main.go` to wire `redis_ratelimit` circuit breaker.

## Design Notes
- To satisfy VSA isolation rules in `ponytail_arch.md`, `internal/ratelimit` MUST NOT import `internal/resilience`.
- `internal/ratelimit` defines:
  ```go
  type CircuitBreaker interface {
      Allow() (allowed bool, state any)
      OnResult(state any, err error)
  }
  ```
- In `cmd/gateway/main.go`, we construct `redisCBAdapter` which satisfies `ratelimit.CircuitBreaker` and delegates to `*resilience.CircuitBreaker`.
- Functional options (`opts ...Option`) preserve backwards compatibility with all existing calls to `ratelimit.New(...)`.

## Implementation Steps

1. **Define `CircuitBreaker` Interface and Options in `internal/ratelimit/limiter.go`:**
   - Define `var ErrCircuitOpen = errors.New("redis rate limit circuit breaker open")`.
   - Define `CircuitBreaker` interface:
     ```go
     type CircuitBreaker interface {
         Allow() (allowed bool, state any)
         OnResult(state any, err error)
     }
     ```
   - Define `Option` type and helper:
     ```go
     type Option func(*Limiter)

     func WithCircuitBreaker(cb CircuitBreaker) Option {
         return func(l *Limiter) {
             l.cb = cb
         }
     }
     ```
   - Add `cb CircuitBreaker` field to `Limiter` struct.
   - Update `New(client RedisCmdable, cfg Config, logger *slog.Logger, opts ...Option) *Limiter` to apply options.

2. **Update `Limiter.Allow()` in `internal/ratelimit/limiter.go`:**
   - Extract Redis Lua script execution logic into helper method `execRedisAllow(ctx context.Context, apiKey string) (bool, time.Duration, error)`.
   - Update `Allow(ctx context.Context, apiKey string)`:
     ```go
     func (l *Limiter) Allow(ctx context.Context, apiKey string) (bool, time.Duration, error) {
         if l.cb != nil {
             cbAllowed, cbState := l.cb.Allow()
             if !cbAllowed {
                 l.logger.Warn("redis rate limit circuit breaker is open, bypassing redis call")
                 allowed, retryAfter := l.localAllow(apiKey, time.Now())
                 return allowed, retryAfter, ErrCircuitOpen
             }
             allowed, retryAfter, err := l.execRedisAllow(ctx, apiKey)
             l.cb.OnResult(cbState, err)
             return allowed, retryAfter, err
         }
         return l.execRedisAllow(ctx, apiKey)
     }
     ```

3. **Update Config in `internal/platform/config/config.go`:**
   - Add `CircuitBreaker *CircuitBreakerConfig` to `RateLimitConfig` struct with tag `yaml:"circuit_breaker"`.
   - Update `rawRateLimitConfig` to parse `CircuitBreaker *CircuitBreakerConfig` from YAML.

4. **Wire Composition Root in `cmd/gateway/main.go`:**
   - Define `redisCBAdapter`:
     ```go
     type redisCBAdapter struct {
         cb *resilience.CircuitBreaker
     }

     func (a *redisCBAdapter) Allow() (bool, any) {
         if a.cb == nil {
             return true, nil
         }
         return a.cb.Allow()
     }

     func (a *redisCBAdapter) OnResult(state any, err error) {
         if a.cb == nil {
             return
         }
         if s, ok := state.(resilience.State); ok {
             a.cb.OnResult(s, err, 0)
         }
     }
     ```
   - In `main()`, instantiate Redis circuit breaker:
     ```go
     redisCBCfg := resilience.Config{
         Enabled:                  true,
         FailureThreshold:         5,
         OpenTimeout:              10 * time.Second,
         HalfOpenMaxProbes:        2,
         HalfOpenSuccessThreshold: 2,
     }
     if cfg.RateLimit.CircuitBreaker != nil {
         redisCBCfg = resilience.Config{
             Enabled:                  cfg.RateLimit.CircuitBreaker.Enabled,
             FailureThreshold:         cfg.RateLimit.CircuitBreaker.FailureThreshold,
             OpenTimeout:              cfg.RateLimit.CircuitBreaker.OpenTimeout,
             HalfOpenMaxProbes:        cfg.RateLimit.CircuitBreaker.HalfOpenMaxProbes,
             HalfOpenSuccessThreshold: cfg.RateLimit.CircuitBreaker.HalfOpenSuccessThreshold,
         }
     }
     redisCB := resilienceManager.GetOrRegister("redis_ratelimit", redisCBCfg)

     rateLimiter := ratelimit.New(redisClient, ratelimit.Config{
         Capacity:         cfg.RateLimit.Capacity,
         RefillRatePerSec: cfg.RateLimit.RefillRatePerSec,
         Timeout:          cfg.RateLimit.RedisTimeout,
     }, logger, ratelimit.WithCircuitBreaker(&redisCBAdapter{cb: redisCB}))
     ```

5. **Add Comprehensive Unit Tests in `internal/ratelimit/limiter_test.go`:**
   - Test `TestLimiter_CircuitBreaker_Open`: mock CB returning `cbAllowed = false`. Verify Redis script is never called and local bucket decisions are returned with `ErrCircuitOpen`.
   - Test `TestLimiter_CircuitBreaker_Closed_Success`: mock CB returning `cbAllowed = true`. Verify Redis script runs and `OnResult` receives `err = nil`.
   - Test `TestLimiter_CircuitBreaker_Closed_Failure`: mock CB returning `cbAllowed = true`, Redis fails. Verify `OnResult` receives the error and local fallback is executed.

## Files / Areas Touched
- `internal/ratelimit/limiter.go`
- `internal/ratelimit/limiter_test.go`
- `internal/platform/config/config.go`
- `internal/platform/config/config_test.go`
- `cmd/gateway/main.go`
- `configs/gateway.example.yaml`

## Validation
- `go test -race ./internal/ratelimit/...`
- `go test -race ./internal/platform/config/...`
- `go test -race ./...`
- `golangci-lint run ./...`

## Risks
- Misconfigured `FailureThreshold` could trip the breaker on transient network glitches. Mitigated by sensible default threshold (5 consecutive failures) and config override support.
- Backwards compatibility: functional options in `ratelimit.New` ensure existing tests and benchmark callers remain unbroken.

## Rollback / Rework Notes
- If circuit breaker integration causes unexpected fast-failing during partial degradation, setting `RateLimit.CircuitBreaker.Enabled = false` (or omitting `WithCircuitBreaker`) restores the pure fail-open/fallback behavior.

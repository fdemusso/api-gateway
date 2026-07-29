# Sprint Plan: In-Memory Rate Limiting

## Objective
Implement an in-memory per-API-key Token Bucket rate limiter to protect upstream services and gateway infrastructure from overload and abusive traffic patterns. This slice introduces dynamic token bucket calculation, HTTP 429 responses with `Retry-After` headers, and structured observability with outcome `rate_limited`.

## User / Problem Statement
Without rate limiting, a single high-volume or misconfigured client holding a valid API key can saturate upstream service capacity and gateway resources, causing service degradation or outages for all other consumers on data port `:8080`.

## Scope
- **New Vertical Slice**: `internal/ratelimit` containing token bucket logic (`Limiter`), lazy bucket allocation per API key, and `Middleware`.
- **Global Configuration**: Add `rate_limit` configuration (`capacity`, `refill_rate_per_sec`) to `internal/platform/config` with environment variable overrides (`GATEWAY_RATE_LIMIT_CAPACITY`, `GATEWAY_RATE_LIMIT_REFILL_RATE_PER_SEC`).
- **HTTP 429 Enforcement**: Return `429 Too Many Requests` JSON error response via `httpx.WriteError` when tokens are depleted.
- **Header `Retry-After`**: Calculate integer ceiling seconds required to regenerate at least 1 token (minimum 1 second) and include in `429` responses.
- **Concurrency & Safety**: Safe concurrent access to in-memory bucket state via `sync.Mutex`.
- **Observability Classification**: Update `internal/observability` to classify HTTP status 429 as `outcome="rate_limited"` and `upstream="none"`.
- **Composition Root Wiring**: Wire `ratelimit.Middleware` in `cmd/gateway/main.go` after `apikeys.Middleware` and before `proxy.Handler`.

## Non-Goals
- Per-route or per-path rate limiting rules.
- Per-IP rate limiting or unauthenticated request rate limiting.
- Distributed / persistent rate limiting (e.g. Redis, memcached).
- Per-tier / per-client differentiated capacity and refill rate limits.
- Hot-reload of rate limit configuration at runtime without gateway restart.
- Standard headers `X-RateLimit-Limit`, `X-RateLimit-Remaining`, or `X-RateLimit-Reset`.

## Impacted Slices
- `internal/ratelimit`: Created (new slice for token bucket implementation and middleware).
- `internal/platform/config`: Modified (adds `RateLimitConfig` struct, default values, env overrides, validation).
- `internal/observability`: Modified (adds `http.StatusTooManyRequests` -> `outcome="rate_limited"` to `classifyOutcome`).
- `cmd/gateway/main.go`: Modified (composition root wiring).
- `configs/gateway.example.yaml`: Modified (example configuration update).
- `internal/shared`: Unchanged (zero additions; existing `httpx` and `ctxkeys` consumed).

## Design Notes

### Pre-Computation Analysis
a) **Relevant existing slices/packages**:
   - `internal/apikeys`: Validates API key headers. Execution flows to `ratelimit` after validation.
   - `internal/observability`: Observes response status and records metrics/logs.
   - `internal/platform/config`: Manages system configuration.
   - `internal/shared/httpx` & `internal/shared/ctxkeys`: Common error rendering and request ID propagation.
   - `cmd/gateway/main.go`: Composition root for handler chaining.

b) **Exact boundaries affected**:
   - `internal/ratelimit` (new slice): Encapsulates token bucket state, lazy allocation, refill math, and HTTP handler wrapper.
   - `internal/platform/config`: Adds `RateLimitConfig` fields, parsing from YAML/env, and validation.
   - `internal/observability`: Maps status 429 to outcome `"rate_limited"`.
   - `cmd/gateway/main.go`: Chains `apiKeyMiddleware(rateLimitMiddleware(proxyHandler))`.

c) **Downstream impact**:
   - Zero impact on other slices. All cross-slice boundaries remain completely decoupled. If a request is rate-limited, downstream proxying is bypassed cleanly.

### VETO Audit
- **Cross-Slice Imports**: PASSED. `internal/ratelimit` does NOT import `internal/apikeys` or `internal/proxy`. It reads the standard `X-API-Key` HTTP header from `*http.Request`.
- **Shared Additions**: PASSED. No new code or types added to `internal/shared`.
- **Stdlib-First Rule**: PASSED. Uses Go standard library primitives (`sync.Mutex`, `math`, `time`, `strconv`, `net/http`). No external rate-limiting packages added.
- **Storage Escalation Order**: PASSED. State is kept in-memory (`map[string]*bucket`). No Redis or external storage required.

## Implementation Steps

### Step 1: Update Platform Config (`internal/platform/config`)
1. Extend `Config` and `rawConfig` in [config.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/platform/config/config.go):
```go
type RateLimitConfig struct {
	Capacity         float64 `yaml:"capacity"`
	RefillRatePerSec float64 `yaml:"refill_rate_per_sec"`
}

type Config struct {
	// ... existing fields ...
	RateLimit RateLimitConfig
}

type rawConfig struct {
	// ... existing fields ...
	RateLimit RateLimitConfig `yaml:"rate_limit"`
}
```
2. Set default values in `applyDefaults(cfg *Config)`:
```go
if cfg.RateLimit.Capacity == 0 {
	cfg.RateLimit.Capacity = 100
}
if cfg.RateLimit.RefillRatePerSec == 0 {
	cfg.RateLimit.RefillRatePerSec = 10
}
```
3. Add environment variable overrides in `applyEnvOverrides(cfg *Config)`:
   - `GATEWAY_RATE_LIMIT_CAPACITY` -> `cfg.RateLimit.Capacity` (float64)
   - `GATEWAY_RATE_LIMIT_REFILL_RATE_PER_SEC` -> `cfg.RateLimit.RefillRatePerSec` (float64)
4. Add validation in `validate(cfg Config)`:
   - `cfg.RateLimit.Capacity <= 0` returns error `"config: rate_limit capacity must be > 0"`.
   - `cfg.RateLimit.RefillRatePerSec <= 0` returns error `"config: rate_limit refill_rate_per_sec must be > 0"`.
5. Update [gateway.example.yaml](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/configs/gateway.example.yaml) with default `rate_limit` block.
6. Add unit tests in [config_test.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/platform/config/config_test.go).

### Step 2: Implement Rate Limit Slice (`internal/ratelimit`)
1. Create `internal/ratelimit/limiter.go`:
```go
package ratelimit

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
)

type Config struct {
	Capacity         float64
	RefillRatePerSec float64
}

type bucket struct {
	tokens     float64
	lastRefill time.Time
}

type Limiter struct {
	mu               sync.Mutex
	capacity         float64
	refillRatePerSec float64
	nowFn            func() time.Time
	buckets          map[string]*bucket
}

func New(cfg Config) *Limiter {
	return &Limiter{
		capacity:         cfg.Capacity,
		refillRatePerSec: cfg.RefillRatePerSec,
		nowFn:            time.Now,
		buckets:          make(map[string]*bucket),
	}
}

func (l *Limiter) Allow(apiKey string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFn()
	b, exists := l.buckets[apiKey]
	if !exists {
		b = &bucket{
			tokens:     l.capacity,
			lastRefill: now,
		}
		l.buckets[apiKey] = b
	} else {
		elapsed := now.Sub(b.lastRefill).Seconds()
		if elapsed > 0 {
			b.tokens = math.Min(l.capacity, b.tokens+elapsed*l.refillRatePerSec)
			b.lastRefill = now
		}
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	needed := 1.0 - b.tokens
	retrySecs := math.Ceil(needed / l.refillRatePerSec)
	if retrySecs < 1.0 {
		retrySecs = 1.0
	}
	return false, time.Duration(retrySecs) * time.Second
}

func Middleware(l *Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiKey := r.Header.Get("X-API-Key")
			if apiKey == "" {
				next.ServeHTTP(w, r)
				return
			}

			allowed, retryAfter := l.Allow(apiKey)
			if !allowed {
				retryAfterSecs := int(retryAfter.Seconds())
				if retryAfterSecs < 1 {
					retryAfterSecs = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(retryAfterSecs))
				httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded", ctxkeys.RequestID(r.Context()))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
```
2. Create `internal/ratelimit/limiter_test.go`:
   - Unit tests covering token consumption, token refill over time, burst capacity, `Retry-After` calculation, lazy bucket allocation, and concurrent execution tested with `go test -race`.

### Step 3: Update Observability Classification (`internal/observability`)
1. In [observability.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/observability/observability.go), update `classifyOutcome`:
```go
	case status == http.StatusTooManyRequests:
		outcome = "rate_limited"
		upstreamLabel = "none"
```
2. Add test cases in [observability_test.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/observability/observability_test.go) verifying status `429` yields `outcome="rate_limited"`.

### Step 4: Wire Rate Limiting in Composition Root (`cmd/gateway/main.go`)
1. In [main.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/cmd/gateway/main.go):
   - Instantiate limiter: `rateLimiter := ratelimit.New(ratelimit.Config{Capacity: cfg.RateLimit.Capacity, RefillRatePerSec: cfg.RateLimit.RefillRatePerSec})`
   - Create middleware: `rateLimitMiddleware := ratelimit.Middleware(rateLimiter)`
   - Wrap route handlers: `apiKeyMiddleware(rateLimitMiddleware(h))`
2. Verify integration via `test/integration/gateway_test.go`.

## Files / Areas Touched
- [config.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/platform/config/config.go)
- [config_test.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/platform/config/config_test.go)
- [gateway.example.yaml](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/configs/gateway.example.yaml)
- `internal/ratelimit/limiter.go`
- `internal/ratelimit/limiter_test.go`
- [observability.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/observability/observability.go)
- [observability_test.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/internal/observability/observability_test.go)
- [main.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/cmd/gateway/main.go)
- [gateway_test.go](file:///Users/flaviodemusso/Documents/Progetti/API%20Gateway/test/integration/gateway_test.go)

## Validation
- `go test ./internal/platform/config/...`
- `go test ./internal/ratelimit/...`
- `go test ./internal/observability/...`
- `go test -race ./...`
- `go test ./test/integration/...`
- `golangci-lint run ./...`

## Risks
- **Mutex contention under high load**: High concurrent request volume for the same or different API keys contends on `Limiter.mu`. Mitigated by minimal critical section time (map lookup + float arithmetic).
- **Memory footprint**: Buckets persist in memory per unique API key. Since keys are validated by `apikeys` middleware prior to `ratelimit` execution, only valid configured keys allocate buckets.

## Rollback / Rework Notes
- The changes are additive. Setting capacity to a very high number (e.g. 1000000) effectively disables rate limiting if needed without code changes.
- To revert, remove `ratelimit.Middleware` from `cmd/gateway/main.go` and remove `internal/ratelimit` package.

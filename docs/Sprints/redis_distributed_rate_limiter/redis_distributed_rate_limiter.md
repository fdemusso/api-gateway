# Sprint Plan: Redis Distributed Rate Limiter

## Objective
Replace the single-instance in-memory token bucket rate limiter in `internal/ratelimit` with an atomic, distributed Redis backend using embedded Lua scripts and a fail-open policy. This enables multi-replica gateway deployments to enforce global per-API-key rate limits accurately without clock skew or race conditions, while ensuring Redis outages never cause downstream service disruptions.

## User / Problem Statement
When running multiple gateway replicas behind a load balancer, local in-memory token buckets track state independently per instance. A client with a quota of 100 req/min can consume up to 100 req/min *per replica*, bypassing rate limit enforcement. Furthermore, concurrent requests hitting different gateway instances cause race conditions. Storing rate limit state in Redis with atomic Lua evaluation guarantees consistent global enforcement across all replicas. If Redis becomes unavailable, failing open ensures API traffic to upstream services is preserved.

## Scope
- Extend `internal/platform/config` to support Redis connection configuration (`redis_addr`, `redis_timeout_ms`, env overrides `GATEWAY_REDIS_ADDR`, `GATEWAY_REDIS_TIMEOUT_MS`).
- Create `internal/platform/redis` to manage mechanical Redis connection pooling and client lifecycle using `github.com/redis/go-redis/v9`.
- Extend `internal/shared/ctxkeys` with `WithOutcome` and `Outcome` context accessors.
- Update `internal/observability` to honor context outcome overrides (`rate_limit_backend_unavailable`).
- Refactor `internal/ratelimit` to execute token bucket evaluation via an atomic Redis Lua script (`redis.call('TIME')`, dynamic TTL calculation, fail-open error handling).
- Update composition root `cmd/gateway/main.go` to construct and manage the Redis client lifecycle and inject it into `ratelimit`.
- Add Redis service and configuration to `deployments/docker-compose.yml`.
- Add unit tests with mock Redis client (miniredis / interface mocks) and integration tests for Redis rate limiting and fail-open handling.

## Non-Goals
- Fail-closed behavior on Redis outage (rejected: gateway availability takes precedence over rate limit enforcement).
- HTTP 429 or 503 error responses when Redis is down (rejected: fail-open requires transparent upstream forwarding).
- Gateway local clock usage `time.Now()` for token refill (rejected: relies strictly on Redis `redis.call('TIME')` to prevent clock skew).
- Rate limiting for unauthenticated or IP-based requests (deferred to future security/rate-limiting sprints).
- Redis Cluster, Sentinel, or Redis HA configurations (YAGNI: single Redis container via Docker Compose suffices for baseline distributed rate limiting).
- Per-route or tier-based rate limit quotas (deferred to advanced policy management sprint).

## Impacted Slices
- `internal/platform/config`: Modified to parse Redis parameters.
- `internal/platform/redis`: Created for Redis client infrastructure (zero domain knowledge).
- `internal/shared/ctxkeys`: Modified to support request outcome context values.
- `internal/observability`: Modified to respect context outcome overrides for metrics/logging.
- `internal/ratelimit`: Modified to replace in-memory map with Redis Lua token bucket state.
- `cmd/gateway/main.go`: Modified to wire Redis client lifecycle and inject dependencies.
- `deployments/docker-compose.yml`: Modified to include Redis container service.

## Design Notes

### Pre-Computation Analysis
a) **Relevant existing slices/packages**:
   - `internal/ratelimit`: Currently contains in-memory `Limiter` (`limiter.go`) and unit tests (`limiter_test.go`).
   - `internal/platform/config`: Contains `RateLimitConfig` and env override logic.
   - `internal/shared/ctxkeys`: Context key carrier for `requestID`.
   - `internal/observability`: `Middleware` and `classifyOutcome` in `observability.go` emitting metrics (`Registry`) and JSON logs.
   - `cmd/gateway/main.go`: Gateway composition root wiring middlewares and server lifecycle.

b) **Exact boundaries affected**:
   - `internal/platform/redis`: Pure mechanical transport infrastructure for Redis TCP connections. Zero gateway domain concepts.
   - `internal/platform/config`: Platform config parsing for Redis host/port and timeouts.
   - `internal/shared/ctxkeys`: Context key definitions (`WithOutcome`, `Outcome`). Consumed by `ratelimit` (setter on fail-open) and `observability` (getter during outcome classification).
   - `internal/ratelimit`: Slice owning rate limiting logic, Lua script execution, fail-open fallback, and HTTP middleware.
   - `internal/observability`: Observability middleware observing `ctxkeys.Outcome(ctx)`.

c) **Downstream impact on other slices**:
   - `routing`, `proxy`, `apikeys`: Zero code impact. Middleware pipeline ordering (`apikeys` -> `ratelimit` -> `proxy`) remains unchanged.
   - `cmd/gateway/main.go`: Composition root manages `redis.Client` initialization and graceful `Close()`.

### VETO Audit
1. **Zero Cross-Imports between `internal/<slice>` packages**:
   - `internal/ratelimit` imports `internal/shared/ctxkeys`, `internal/shared/httpx`, `internal/platform/redis`, stdlib, and `github.com/redis/go-redis/v9`.
   - `internal/ratelimit` does NOT import `internal/apikeys`, `internal/authjwt`, `internal/proxy`, or `internal/observability`.
   - **Verdict: PASSED.**

2. **Shared Additions Second-Duplication Bar**:
   - `ctxkeys.WithOutcome` / `ctxkeys.Outcome` is set by `internal/ratelimit` (on fail-open) and read by `internal/observability` (for outcome classification in request logs and Prometheus metrics).
   - 2 real consuming slices today (`ratelimit` and `observability`).
   - **Verdict: PASSED.**

3. **Stdlib-First Rule Justification for New Dependency**:
   - Dependency added: `github.com/redis/go-redis/v9`.
   - Named stdlib gap: Go standard library does not provide a RESP (Redis Serialization Protocol) driver, connection pool, or Lua script execution engine over TCP.
   - **Verdict: PASSED.**

4. **Storage Escalation Order (In-Memory vs Redis)**:
   - Storage shifted from local `map[string]*bucket` to Redis hash key `ratelimit:{api_key}`.
   - Justification: In-memory token buckets cannot maintain quota consistency across multiple horizontally scaled gateway container instances. Multi-instance distributed state sharing requires centralized Redis storage.
   - **Verdict: PASSED.**

## Implementation Steps

### Step 1: Add Redis Configuration to `internal/platform/config`
1. Update `RateLimitConfig` struct in `internal/platform/config/config.go`:
   ```go
   type RateLimitConfig struct {
       Capacity         float64       `yaml:"capacity"`
       RefillRatePerSec float64       `yaml:"refill_rate_per_sec"`
       RedisAddr        string        `yaml:"redis_addr"`
       RedisTimeout     time.Duration `yaml:"redis_timeout_ms"`
   }
   ```
2. Update `rawConfig` struct:
   ```go
   type rawRateLimitConfig struct {
       Capacity         float64 `yaml:"capacity"`
       RefillRatePerSec float64 `yaml:"refill_rate_per_sec"`
       RedisAddr        string  `yaml:"redis_addr"`
       RedisTimeoutMS   int     `yaml:"redis_timeout_ms"`
   }
   ```
3. Set defaults and duration conversion in `Load()` / `applyDefaults()`:
   ```go
   if raw.RateLimit.RedisTimeoutMS > 0 {
       cfg.RateLimit.RedisTimeout = time.Duration(raw.RateLimit.RedisTimeoutMS) * time.Millisecond
   }
   if cfg.RateLimit.RedisAddr == "" {
       cfg.RateLimit.RedisAddr = "localhost:6379"
   }
   if cfg.RateLimit.RedisTimeout == 0 {
       cfg.RateLimit.RedisTimeout = 200 * time.Millisecond
   }
   ```
4. Support environment variable overrides in `applyEnvOverrides()`:
   - `GATEWAY_REDIS_ADDR`: Sets `cfg.RateLimit.RedisAddr`.
   - `GATEWAY_REDIS_TIMEOUT_MS`: Parses integer milliseconds (`fmt.Sscanf` or `strconv.Atoi`) into `time.Duration(ms) * time.Millisecond` and sets `cfg.RateLimit.RedisTimeout`.
5. Validate configuration in `validate()`:
   - Ensure `RedisAddr` is non-empty.
   - Ensure `RedisTimeout > 0`.

### Step 2: Create Platform Redis Package (`internal/platform/redis`)
Create `internal/platform/redis/redis.go`:
```go
package redis

import (
    "context"
    "time"

    "github.com/redis/go-redis/v9"
)

type Config struct {
    Addr    string
    Timeout time.Duration
}

// NewClient initializes a connection-pooled Redis client.
func NewClient(cfg Config) *redis.Client {
    return redis.NewClient(&redis.Options{
        Addr:         cfg.Addr,
        DialTimeout:  cfg.Timeout,
        ReadTimeout:  cfg.Timeout,
        WriteTimeout: cfg.Timeout,
    })
}
```

### Step 3: Extend `internal/shared/ctxkeys` and `internal/observability`
1. Update `internal/shared/ctxkeys/ctxkeys.go`:
   ```go
   const (
       requestIDKey ctxKey = iota
       outcomeKey
   )

   // WithOutcome returns a copy of ctx carrying the outcome override.
   func WithOutcome(ctx context.Context, outcome string) context.Context {
       return context.WithValue(ctx, outcomeKey, outcome)
   }

   // Outcome returns the outcome stored in ctx, or "" if absent.
   func Outcome(ctx context.Context) string {
       outcome, _ := ctx.Value(outcomeKey).(string)
       return outcome
   }
   ```
2. Update `classifyOutcome` in `internal/observability/observability.go`:
   ```go
   func classifyOutcome(ctx context.Context, status int, routeRecorded, upstreamRecorded string) (outcome, routeLabel, upstreamLabel string) {
       if override := ctxkeys.Outcome(ctx); override != "" {
           routeLabel = routeRecorded
           if routeLabel == "" {
               routeLabel = "unmatched"
           }
           upstreamLabel = upstreamRecorded
           if upstreamLabel == "" {
               upstreamLabel = "none"
           }
           return override, routeLabel, upstreamLabel
       }

       // ... existing switch statement for status codes ...
   }
   ```
3. Pass `r.Context()` into `classifyOutcome(r.Context(), rec.status, rec.route, rec.upstream)` in `observability.Middleware`.

### Step 4: Refactor `internal/ratelimit` Slice
1. Update `internal/ratelimit/limiter.go`:
   Define the Redis Lua script for Token Bucket algorithm:
   ```lua
   local key = KEYS[1]
   local capacity = tonumber(ARGV[1])
   local refill_rate = tonumber(ARGV[2])
   local buffer_seconds = tonumber(ARGV[3])

   local time = redis.call('TIME')
   local now = tonumber(time[1]) + (tonumber(time[2]) / 1000000)

   local data = redis.call('HMGET', key, 'tokens', 'last_refill')
   local tokens = tonumber(data[1])
   local last_refill = tonumber(data[2])

   if not tokens or not last_refill then
       tokens = capacity
       last_refill = now
   else
       local elapsed = now - last_refill
       if elapsed > 0 then
           tokens = math.min(capacity, tokens + (elapsed * refill_rate))
           last_refill = now
       end
   end

   local allowed = 0
   local retry_after = 0

   if tokens >= 1.0 then
       tokens = tokens - 1.0
       allowed = 1
   else
       allowed = 0
       local needed = 1.0 - tokens
       retry_after = math.ceil(needed / refill_rate)
       if retry_after < 1 then
           retry_after = 1
       end
   end

   redis.call('HMSET', key, 'tokens', tokens, 'last_refill', last_refill)
   local ttl = math.ceil(capacity / refill_rate) + buffer_seconds
   redis.call('EXPIRE', key, ttl)

   return {allowed, retry_after}
   ```
2. Struct and Interfaces:
   ```go
   type RedisCmdable interface {
       EvalSha(ctx context.Context, sha string, keys []string, args ...interface{}) *redis.Cmd
       Eval(ctx context.Context, script string, keys []string, args ...interface{}) *redis.Cmd
       ScriptLoad(ctx context.Context, script string) *redis.StringCmd
   }

   type Config struct {
       Capacity         float64
       RefillRatePerSec float64
       Timeout          time.Duration
   }

   type Limiter struct {
       client  RedisCmdable
       script  *redis.Script
       cfg     Config
       logger  *slog.Logger
   }

   func New(client RedisCmdable, cfg Config, logger *slog.Logger) *Limiter {
       return &Limiter{
           client: client,
           script: redis.NewScript(tokenBucketLua),
           cfg:    cfg,
           logger: logger,
       }
   }
   ```
3. Implement `Allow` with fail-open logic (never log raw API key to avoid secret leakage):
   ```go
   func (l *Limiter) Allow(ctx context.Context, apiKey string) (bool, time.Duration, error) {
       evalCtx, cancel := context.WithTimeout(ctx, l.cfg.Timeout)
       defer cancel()

       redisKey := "ratelimit:" + apiKey
       bufferSeconds := 60

       res, err := l.script.Run(evalCtx, l.client, []string{redisKey}, l.cfg.Capacity, l.cfg.RefillRatePerSec, bufferSeconds).Result()
       if err != nil {
           // Do NOT log raw API key to prevent secret leakage in logs.
           l.logger.Error("redis rate limit backend error, failing open", "error", err)
           return true, 0, err
       }

       arr, ok := res.([]interface{})
       if !ok || len(arr) < 2 {
           l.logger.Error("unexpected lua result from redis, failing open", "result", res)
           return true, 0, fmt.Errorf("invalid lua response: %v", res)
       }

       allowed := arr[0].(int64) == 1
       retryAfterSecs := arr[1].(int64)

       return allowed, time.Duration(retryAfterSecs) * time.Second, nil
   }
   ```
4. Update `Middleware` in `internal/ratelimit/limiter.go` (ensure `Retry-After` is set ONLY on 429 responses, NEVER on fail-open):
   ```go
   func Middleware(l *Limiter) func(http.Handler) http.Handler {
       return func(next http.Handler) http.Handler {
           return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
               apiKey := r.Header.Get("X-API-Key")
               if apiKey == "" {
                   next.ServeHTTP(w, r)
                   return
               }

               allowed, retryAfter, err := l.Allow(r.Context(), apiKey)
               if err != nil {
                   // Fail-open: pass request upstream; do NOT set Retry-After header.
                   // Mark outcome in context so observability logs and metrics record "rate_limit_backend_unavailable".
                   ctx := ctxkeys.WithOutcome(r.Context(), "rate_limit_backend_unavailable")
                   next.ServeHTTP(w, r.WithContext(ctx))
                   return
               }

               if !allowed {
                   // Set Retry-After header ONLY on rate limited (429) requests.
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

### Step 5: Wire Composition Root (`cmd/gateway/main.go`)
1. Create Redis platform client in `main.go`:
   ```go
   redisClient := redis.NewClient(redis.Config{
       Addr:    cfg.RateLimit.RedisAddr,
       Timeout: cfg.RateLimit.RedisTimeout,
   })
   defer redisClient.Close()
   ```
2. Pass `redisClient` and `logger` to `ratelimit.New`:
   ```go
   rateLimiter := ratelimit.New(redisClient, ratelimit.Config{
       Capacity:         cfg.RateLimit.Capacity,
       RefillRatePerSec: cfg.RateLimit.RefillRatePerSec,
       Timeout:          cfg.RateLimit.RedisTimeout,
   }, logger)
   ```

### Step 6: Docker Compose & Development Deployment
Update `deployments/docker-compose.yml`:
```yaml
version: '3.8'

services:
  redis:
    image: redis:7-alpine
    container_name: gateway-redis
    ports:
      - "6379:6379"
    healthcheck:
      test: ["CMD", "redis-cli", "ping"]
      interval: 5s
      timeout: 3s
      retries: 5

  gateway:
    build:
      context: ..
      dockerfile: deployments/Dockerfile
    container_name: api-gateway
    ports:
      - "8080:8080"
      - "9090:9090"
    environment:
      - GATEWAY_REDIS_ADDR=redis:6379
      - GATEWAY_REDIS_TIMEOUT_MS=200
    depends_on:
      redis:
        condition: service_healthy
```

## Files / Areas Touched
- `internal/platform/config/config.go`
- `internal/platform/redis/redis.go` (new)
- `internal/shared/ctxkeys/ctxkeys.go`
- `internal/observability/observability.go`
- `internal/ratelimit/limiter.go`
- `internal/ratelimit/limiter_test.go`
- `cmd/gateway/main.go`
- `configs/gateway.example.yaml`
- `deployments/docker-compose.yml`
- `test/integration/gateway_test.go`

## Validation
Execute all standard unit, race, and lint checks:
- `go test ./internal/platform/config/... ./internal/platform/redis/...`
- `go test ./internal/ratelimit/...`
- `go test -race ./internal/ratelimit/...`
- `go test ./internal/observability/...`
- `golangci-lint run ./...`
- `go test -v ./test/integration/...`

## Risks
- **Redis Network Latency / Timeout Overhead**: Every HTTP request with an `X-API-Key` introduces a network roundtrip to Redis. Mitigated by setting a low `redis_timeout_ms` (default 200ms) and connection pooling.
- **Fail-Open Spikes during Redis Outage**: If Redis experiences an outage under high load, all traffic fails open directly to upstream services. Upstreams must be prepared for potential traffic spikes.
- **Lua Script Parsing**: Redis Lua scripts must be syntax-valid and return expected data structures (`{allowed, retry_after}`). Mitigated by unit test execution against `alicebob/miniredis/v2` or real Redis integration tests.

## Rollback / Rework Notes
- The changes are additive to config and slice wiring.
- If Redis rate limiting needs to be rolled back to in-memory execution post-merge, set up an interface-backed fallback driver or revert the `limiter.go` implementation back to `sync.Mutex` in-memory map storage.

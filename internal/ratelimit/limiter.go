package ratelimit

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
	"github.com/redis/go-redis/v9"
)

const tokenBucketLua = `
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
`

// RedisCmdable abstracts the minimal Redis client methods required for Lua script execution.
type RedisCmdable interface {
	redis.Scripter
}

// Config holds capacity, refill rate, and Redis operation timeout for the rate limiter.
type Config struct {
	Capacity         float64
	RefillRatePerSec float64
	Timeout          time.Duration
}

// Limiter manages per-API-key distributed token buckets in Redis using atomic Lua scripts.
type Limiter struct {
	client RedisCmdable
	script *redis.Script
	cfg    Config
	logger *slog.Logger
}

// New constructs a Redis-backed Limiter with the provided Config and logger.
func New(client RedisCmdable, cfg Config, logger *slog.Logger) *Limiter {
	if logger == nil {
		logger = slog.Default()
	}
	return &Limiter{
		client: client,
		script: redis.NewScript(tokenBucketLua),
		cfg:    cfg,
		logger: logger,
	}
}

// Allow checks if apiKey is permitted to make a request and consumes 1 token if allowed.
// Returns (true, 0, nil) if allowed, (false, retryAfter, nil) if rate-limited,
// or (true, 0, err) on Redis failure to fail open.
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

// Middleware returns an HTTP middleware enforcing rate limits per X-API-Key.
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
				if cr, ok := w.(interface{ RecordContext(context.Context) }); ok {
					cr.RecordContext(ctx)
				}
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

package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
	"github.com/redis/go-redis/v9"
)

var ErrCircuitOpen = errors.New("redis rate limit circuit breaker open")

// CircuitBreaker defines the minimal interface required by Limiter to interact with a circuit breaker.
type CircuitBreaker interface {
	Allow() (allowed bool, state any)
	OnResult(state any, err error)
}

// Option defines a functional option for configuring a Limiter.
type Option func(*Limiter)

// WithCircuitBreaker sets the circuit breaker for the Limiter.
func WithCircuitBreaker(cb CircuitBreaker) Option {
	return func(l *Limiter) {
		l.cb = cb
	}
}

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

type localBucket struct {
	mutex      sync.Mutex
	tokens     float64
	lastRefill time.Time
}

// Limiter manages per-API-key distributed token buckets in Redis using atomic Lua scripts,
// with an in-memory token bucket fallback when Redis is unavailable.
type Limiter struct {
	client       RedisCmdable
	script       *redis.Script
	cfg          Config
	logger       *slog.Logger
	localBuckets sync.Map
	cb           CircuitBreaker
}

// New constructs a Redis-backed Limiter with the provided Config and logger.
func New(client RedisCmdable, cfg Config, logger *slog.Logger, opts ...Option) *Limiter {
	if logger == nil {
		logger = slog.Default()
	}
	l := &Limiter{
		client: client,
		script: redis.NewScript(tokenBucketLua),
		cfg:    cfg,
		logger: logger,
	}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

func (l *Limiter) localAllow(apiKey string, now time.Time) (bool, time.Duration) {
	val, _ := l.localBuckets.LoadOrStore(apiKey, &localBucket{
		tokens:     l.cfg.Capacity,
		lastRefill: now,
	})
	b := val.(*localBucket)

	b.mutex.Lock()
	defer b.mutex.Unlock()

	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(l.cfg.Capacity, b.tokens+(elapsed*l.cfg.RefillRatePerSec))
		b.lastRefill = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	needed := 1.0 - b.tokens
	retrySecs := math.Ceil(needed / l.cfg.RefillRatePerSec)
	if retrySecs < 1 {
		retrySecs = 1
	}
	return false, time.Duration(retrySecs) * time.Second
}

func (l *Limiter) execRedisAllow(ctx context.Context, apiKey string) (bool, time.Duration, error) {
	evalCtx, cancel := context.WithTimeout(ctx, l.cfg.Timeout)
	defer cancel()

	redisKey := "ratelimit:" + apiKey
	bufferSeconds := 60

	res, err := l.script.Run(evalCtx, l.client, []string{redisKey}, l.cfg.Capacity, l.cfg.RefillRatePerSec, bufferSeconds).Result()
	if err != nil {
		// Do NOT log raw API key to prevent secret leakage in logs.
		l.logger.Error("redis rate limit backend error, falling back to local token bucket", "error", err)
		allowed, retryAfter := l.localAllow(apiKey, time.Now())
		return allowed, retryAfter, err
	}

	arr, ok := res.([]interface{})
	if !ok || len(arr) < 2 {
		l.logger.Error("unexpected lua result from redis, falling back to local token bucket", "result", res)
		allowed, retryAfter := l.localAllow(apiKey, time.Now())
		return allowed, retryAfter, fmt.Errorf("invalid lua response: %v", res)
	}

	allowed := arr[0].(int64) == 1
	retryAfterSecs := arr[1].(int64)

	return allowed, time.Duration(retryAfterSecs) * time.Second, nil
}

// Allow checks if apiKey is permitted to make a request and consumes 1 token if allowed.
// Returns (true, 0, nil) if allowed, (false, retryAfter, nil) if rate-limited.
// If Redis fails, delegates to in-memory fallback token bucket and returns (allowed, retryAfter, err).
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
				// Mark outcome in context so observability logs and metrics record "rate_limit_backend_unavailable".
				ctx := ctxkeys.WithOutcome(r.Context(), "rate_limit_backend_unavailable")
				if cr, ok := w.(interface{ RecordContext(context.Context) }); ok {
					cr.RecordContext(ctx)
				}
				r = r.WithContext(ctx)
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

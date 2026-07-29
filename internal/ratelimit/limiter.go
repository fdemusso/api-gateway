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

// Config holds capacity and refill rate for the token bucket rate limiter.
type Config struct {
	Capacity         float64
	RefillRatePerSec float64
}

type bucket struct {
	tokens     float64
	lastRefill time.Time
}

// Limiter manages per-API-key token buckets concurrently.
type Limiter struct {
	mu               sync.Mutex
	capacity         float64
	refillRatePerSec float64
	nowFn            func() time.Time
	buckets          map[string]*bucket
}

// New constructs a Limiter with the provided Config.
func New(cfg Config) *Limiter {
	return &Limiter{
		capacity:         cfg.Capacity,
		refillRatePerSec: cfg.RefillRatePerSec,
		nowFn:            time.Now,
		buckets:          make(map[string]*bucket),
	}
}

// Allow checks if apiKey is permitted to make a request and consumes 1 token if allowed.
// Returns (true, 0) if allowed, or (false, retryAfterDuration) if rate-limited.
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

// Middleware returns an HTTP middleware enforcing rate limits per X-API-Key.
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

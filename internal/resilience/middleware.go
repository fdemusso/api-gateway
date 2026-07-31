package resilience

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
)

type circuitBreakerContextKey struct{}

// CircuitBreakerInfo stores circuit breaker state and reference attached to http.Request context.
type CircuitBreakerInfo struct {
	CircuitBreaker *CircuitBreaker
	CB             *CircuitBreaker
	StateAtAllow   State
}

// CBInfo is an alias for CircuitBreakerInfo for backward compatibility.
type CBInfo = CircuitBreakerInfo

// WithCircuitBreakerInfo attaches CircuitBreakerInfo to the request context.
func WithCircuitBreakerInfo(requestContext context.Context, breaker *CircuitBreaker, stateAtAllow State) context.Context {
	breakerInfo := &CircuitBreakerInfo{
		CircuitBreaker: breaker,
		CB:             breaker,
		StateAtAllow:   stateAtAllow,
	}
	return context.WithValue(requestContext, circuitBreakerContextKey{}, breakerInfo)
}

// WithCBInfo is a convenience wrapper for WithCircuitBreakerInfo.
func WithCBInfo(requestContext context.Context, breaker *CircuitBreaker, stateAtAllow State) context.Context {
	return WithCircuitBreakerInfo(requestContext, breaker, stateAtAllow)
}

// CircuitBreakerInfoFromContext extracts CircuitBreakerInfo from the request context.
func CircuitBreakerInfoFromContext(requestContext context.Context) (*CircuitBreakerInfo, bool) {
	breakerInfo, exists := requestContext.Value(circuitBreakerContextKey{}).(*CircuitBreakerInfo)
	return breakerInfo, exists
}

// CBInfoFromContext is a convenience wrapper for CircuitBreakerInfoFromContext.
func CBInfoFromContext(requestContext context.Context) (*CBInfo, bool) {
	return CircuitBreakerInfoFromContext(requestContext)
}

// Manager maintains in-memory circuit breakers mapped to logical upstream service references.
type Manager struct {
	mutex         sync.RWMutex
	breakers      map[string]*CircuitBreaker
	metrics       MetricsRecorder
	defaultConfig Config
}

// NewManager creates and initializes a circuit breaker Manager instance.
func NewManager(metrics MetricsRecorder, defaultConfig Config) *Manager {
	if metrics == nil {
		metrics = NopMetrics{}
	}
	return &Manager{
		breakers:      make(map[string]*CircuitBreaker),
		metrics:       metrics,
		defaultConfig: defaultConfig,
	}
}

// Register explicitly registers a new circuit breaker for an upstream reference.
func (manager *Manager) Register(upstreamReference string, config Config) *CircuitBreaker {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()

	breaker := NewCircuitBreaker(upstreamReference, config, manager.metrics)
	manager.breakers[upstreamReference] = breaker
	return breaker
}

// Get returns the registered circuit breaker for the specified upstream reference, or nil if none exists.
func (manager *Manager) Get(upstreamReference string) *CircuitBreaker {
	manager.mutex.RLock()
	defer manager.mutex.RUnlock()

	return manager.breakers[upstreamReference]
}

// GetOrRegister returns an existing circuit breaker or registers a new one thread-safely.
func (manager *Manager) GetOrRegister(upstreamReference string, config Config) *CircuitBreaker {
	manager.mutex.RLock()
	breaker, exists := manager.breakers[upstreamReference]
	manager.mutex.RUnlock()
	if exists {
		return breaker
	}

	manager.mutex.Lock()
	defer manager.mutex.Unlock()

	if breaker, exists := manager.breakers[upstreamReference]; exists {
		return breaker
	}

	breaker = NewCircuitBreaker(upstreamReference, config, manager.metrics)
	manager.breakers[upstreamReference] = breaker
	return breaker
}

// Middleware creates HTTP middleware to enforce circuit breaker policies per upstream reference.
func Middleware(manager *Manager, upstreamReference string) func(http.Handler) http.Handler {
	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if manager == nil {
				nextHandler.ServeHTTP(writer, request)
				return
			}

			breaker := manager.Get(upstreamReference)
			if breaker == nil || !breaker.Config().Enabled {
				nextHandler.ServeHTTP(writer, request)
				return
			}

			isAllowed, stateAtAllow := breaker.Allow()
			if !isAllowed {
				manager.metrics.IncShortCircuited(upstreamReference)
				writeShortCircuitedResponse(writer, request, upstreamReference, breaker.Config().OpenTimeout)
				return
			}

			contextWithBreaker := WithCircuitBreakerInfo(request.Context(), breaker, stateAtAllow)
			nextHandler.ServeHTTP(writer, request.WithContext(contextWithBreaker))
		})
	}
}

// writeShortCircuitedResponse writes HTTP 503 response headers and JSON error payload when a breaker is open.
func writeShortCircuitedResponse(writer http.ResponseWriter, request *http.Request, upstreamReference string, openTimeout time.Duration) {
	retryAfterSeconds := int(openTimeout.Seconds())
	if retryAfterSeconds < 1 {
		retryAfterSeconds = 1
	}

	writer.Header().Set("X-Circuit-Breaker", "open")
	writer.Header().Set("X-Upstream", upstreamReference)
	writer.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))

	requestID := ctxkeys.RequestID(request.Context())
	httpx.WriteError(writer, http.StatusServiceUnavailable, "circuit_breaker_open", "upstream temporarily unavailable", requestID)
}



package resilience

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRedisBreaker_EvalAndEvalSha(t *testing.T) {
	metrics := newMockMetrics()
	config := Config{
		Enabled:          true,
		FailureThreshold: 1,
		OpenTimeout:      10 * time.Second,
	}

	breaker := NewCircuitBreaker("redis-test", config, metrics)
	redisBreaker := NewRedisBreaker(nil, breaker)

	ctx := context.Background()

	// Initially StateClosed: calls are allowed, but Scripter is nil so it proceeds and returns cmd without panic
	cmd := redisBreaker.Eval(ctx, "return 1", []string{"key"})
	if cmd == nil {
		t.Fatalf("expected non-nil cmd")
	}

	// Trip breaker to open by reporting a failure
	breaker.OnResult(StateClosed, errors.New("redis connection refused"), 0)

	if breaker.State() != StateOpen {
		t.Fatalf("expected breaker to be StateOpen, got %v", breaker.State())
	}

	// Eval should fail-fast with ErrCircuitBreakerOpen
	cmdEval := redisBreaker.Eval(ctx, "return 1", []string{"key"})
	if !errors.Is(cmdEval.Err(), ErrCircuitBreakerOpen) {
		t.Errorf("Eval error = %v, want ErrCircuitBreakerOpen", cmdEval.Err())
	}

	// EvalSha should fail-fast with ErrCircuitBreakerOpen
	cmdEvalSha := redisBreaker.EvalSha(ctx, "sha1hash", []string{"key"})
	if !errors.Is(cmdEvalSha.Err(), ErrCircuitBreakerOpen) {
		t.Errorf("EvalSha error = %v, want ErrCircuitBreakerOpen", cmdEvalSha.Err())
	}
}

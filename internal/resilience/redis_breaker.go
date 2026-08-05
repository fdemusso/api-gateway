package resilience

import (
	"context"
	"errors"

	"github.com/redis/go-redis/v9"
)

// ErrCircuitBreakerOpen is returned when a Redis command is short-circuited by an open circuit breaker.
var ErrCircuitBreakerOpen = errors.New("circuit breaker is open")

// RedisBreaker wraps a redis.Scripter interface and enforces circuit breaker checks on Eval and EvalSha calls.
type RedisBreaker struct {
	redis.Scripter
	breaker *CircuitBreaker
}

// NewRedisBreaker constructs a new RedisBreaker instance wrapping client and breaker.
func NewRedisBreaker(client redis.Scripter, breaker *CircuitBreaker) *RedisBreaker {
	return &RedisBreaker{
		Scripter: client,
		breaker:  breaker,
	}
}

// Eval intercepts Eval calls to execute circuit breaker logic.
func (rb *RedisBreaker) Eval(ctx context.Context, script string, keys []string, args ...interface{}) *redis.Cmd {
	if rb.breaker == nil {
		if rb.Scripter != nil {
			return rb.Scripter.Eval(ctx, script, keys, args...)
		}
		cmd := redis.NewCmd(ctx, "eval")
		cmd.SetErr(ErrCircuitBreakerOpen)
		return cmd
	}

	isAllowed, stateAtAllow := rb.breaker.Allow()
	if !isAllowed {
		cmd := redis.NewCmd(ctx, "eval")
		cmd.SetErr(ErrCircuitBreakerOpen)
		return cmd
	}

	var cmd *redis.Cmd
	if rb.Scripter != nil {
		cmd = rb.Scripter.Eval(ctx, script, keys, args...)
	} else {
		cmd = redis.NewCmd(ctx, "eval")
	}

	rb.breaker.OnResult(stateAtAllow, cmd.Err(), 0)
	return cmd
}

// EvalSha intercepts EvalSha calls to execute circuit breaker logic.
func (rb *RedisBreaker) EvalSha(ctx context.Context, sha1 string, keys []string, args ...interface{}) *redis.Cmd {
	if rb.breaker == nil {
		if rb.Scripter != nil {
			return rb.Scripter.EvalSha(ctx, sha1, keys, args...)
		}
		cmd := redis.NewCmd(ctx, "evalsha")
		cmd.SetErr(ErrCircuitBreakerOpen)
		return cmd
	}

	isAllowed, stateAtAllow := rb.breaker.Allow()
	if !isAllowed {
		cmd := redis.NewCmd(ctx, "evalsha")
		cmd.SetErr(ErrCircuitBreakerOpen)
		return cmd
	}

	var cmd *redis.Cmd
	if rb.Scripter != nil {
		cmd = rb.Scripter.EvalSha(ctx, sha1, keys, args...)
	} else {
		cmd = redis.NewCmd(ctx, "evalsha")
	}

	rb.breaker.OnResult(stateAtAllow, cmd.Err(), 0)
	return cmd
}

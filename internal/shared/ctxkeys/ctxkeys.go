// Package ctxkeys holds the request-scoped context keys shared across
// slices. Request-id is set once by observability and read downstream by
// routing and proxy.
package ctxkeys

import "context"

type ctxKey int

const (
	requestIDKey ctxKey = iota
	outcomeKey
)

// WithRequestID returns a copy of ctx carrying id.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestID returns the request id stored in ctx, or "" if absent.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// WithOutcome returns a copy of ctx carrying the outcome override.
func WithOutcome(ctx context.Context, outcome string) context.Context {
	return context.WithValue(ctx, outcomeKey, outcome)
}

// Outcome returns the outcome stored in ctx, or "" if absent.
func Outcome(ctx context.Context) string {
	outcome, _ := ctx.Value(outcomeKey).(string)
	return outcome
}

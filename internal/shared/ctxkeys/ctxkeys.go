// Package ctxkeys holds the request-scoped context keys shared across
// slices. Request-id is set once by observability and read downstream by
// routing and proxy.
package ctxkeys

import "context"

type ctxKey int

const (
	requestIDKey ctxKey = iota
	outcomeKey
	clientIDKey
	tierKey
	authSubjectKey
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

// WithClientID returns a copy of ctx carrying clientID.
func WithClientID(ctx context.Context, clientID string) context.Context {
	return context.WithValue(ctx, clientIDKey, clientID)
}

// ClientID returns the client id stored in ctx, or "" if absent.
func ClientID(ctx context.Context) string {
	id, _ := ctx.Value(clientIDKey).(string)
	return id
}

// WithTier returns a copy of ctx carrying tier.
func WithTier(ctx context.Context, tier string) context.Context {
	return context.WithValue(ctx, tierKey, tier)
}

// Tier returns the tier stored in ctx, or "" if absent.
func Tier(ctx context.Context) string {
	tier, _ := ctx.Value(tierKey).(string)
	return tier
}

// WithAuthSubject returns a copy of ctx carrying authSubject.
func WithAuthSubject(ctx context.Context, authSubject string) context.Context {
	return context.WithValue(ctx, authSubjectKey, authSubject)
}

// AuthSubject returns the auth subject stored in ctx, or "" if absent.
func AuthSubject(ctx context.Context) string {
	sub, _ := ctx.Value(authSubjectKey).(string)
	return sub
}


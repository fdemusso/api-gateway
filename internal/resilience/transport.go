package resilience

import "net/http"

// Transport is an http.RoundTripper wrapper that intercepts HTTP round-trips to capture status codes
// and transport-level errors, notifying the CircuitBreaker attached to the request context.
type Transport struct {
	nextRoundTripper http.RoundTripper
}

// NewTransport constructs a new Transport instance wrapping the provided http.RoundTripper.
// If nextRoundTripper is nil, http.DefaultTransport is used as the default underlying transport.
func NewTransport(nextRoundTripper http.RoundTripper) *Transport {
	if nextRoundTripper == nil {
		nextRoundTripper = http.DefaultTransport
	}
	return &Transport{nextRoundTripper: nextRoundTripper}
}

// RoundTrip executes the HTTP request and reports execution outcome to the attached CircuitBreaker context.
func (transport *Transport) RoundTrip(request *http.Request) (*http.Response, error) {
	breakerInfo, exists := CircuitBreakerInfoFromContext(request.Context())
	if !exists || breakerInfo == nil || breakerInfo.CircuitBreaker == nil {
		return transport.nextRoundTripper.RoundTrip(request)
	}

	response, roundTripError := transport.nextRoundTripper.RoundTrip(request)
	statusCode := extractStatusCode(response)

	breakerInfo.CircuitBreaker.OnResult(breakerInfo.StateAtAllow, roundTripError, statusCode)
	return response, roundTripError
}


// extractStatusCode returns the HTTP status code from the response or 0 if the response is nil.
func extractStatusCode(response *http.Response) int {
	if response != nil {
		return response.StatusCode
	}
	return 0
}


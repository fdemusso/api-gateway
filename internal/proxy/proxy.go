// Package proxy reverse-proxies matched requests to a single upstream
// target under a body cap and an end-to-end deadline, classifying failures
// into the gateway's 413/502/504 contract.
package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/shared/ctxkeys"
	"github.com/flaviodemusso/api-gateway/internal/shared/httpx"
)

// Config holds the per-route proxy limits.
type Config struct {
	// MaxRequestBodyBytes is the maximum allowed size (in bytes) for incoming request bodies.
	MaxRequestBodyBytes int64
	// UpstreamTimeout is the maximum duration to wait for a response from the upstream server.
	UpstreamTimeout time.Duration
	// Transport is an optional http.RoundTripper transport wrapper (e.g. circuit breaker transport).
	Transport http.RoundTripper
}

type upstreamRecorder interface {
	RecordUpstream(string)
}

// New returns an http.Handler that reverse-proxies to target under cfg.
func New(target *url.URL, cfg Config) http.Handler {
	transport := cfg.Transport
	if transport == nil {
		transport = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          1000,
			MaxIdleConnsPerHost:   500,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}

	rp := &httputil.ReverseProxy{
		Transport:  transport,
		BufferPool: sharedBufferPool,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Header.Set("X-Request-Id", ctxkeys.RequestID(pr.In.Context()))
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			id := ctxkeys.RequestID(r.Context())
			if errors.Is(err, context.DeadlineExceeded) {
				httpx.WriteError(w, http.StatusGatewayTimeout, "gateway_timeout", "upstream did not respond in time", id)
				return
			}
			httpx.WriteError(w, http.StatusBadGateway, "bad_gateway", "upstream unreachable", id)
		},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := ctxkeys.RequestID(r.Context())

		if rec, ok := w.(upstreamRecorder); ok {
			rec.RecordUpstream(target.Host)
		}

		if r.ContentLength > cfg.MaxRequestBodyBytes {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request_entity_too_large", "request body exceeds limit", reqID)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, cfg.MaxRequestBodyBytes)

		ctx, cancel := context.WithTimeout(r.Context(), cfg.UpstreamTimeout)
		defer cancel()
		r = r.WithContext(ctx)

		rp.ServeHTTP(w, r)
	})
}

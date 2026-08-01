// Command gateway is the composition root: it wires config, logging,
// routing, proxying, observability, and the HTTP server lifecycle together.
package main

import (
	"context"
	"flag"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/flaviodemusso/api-gateway/internal/apikeys"
	"github.com/flaviodemusso/api-gateway/internal/healthcheck"
	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/platform/config"
	"github.com/flaviodemusso/api-gateway/internal/platform/httpserver"
	"github.com/flaviodemusso/api-gateway/internal/platform/logging"
	"github.com/flaviodemusso/api-gateway/internal/platform/redis"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
	"github.com/flaviodemusso/api-gateway/internal/ratelimit"
	"github.com/flaviodemusso/api-gateway/internal/resilience"
	"github.com/flaviodemusso/api-gateway/internal/routing"
)

func main() {
	configPath := flag.String("config", envOrDefault("GATEWAY_CONFIG_PATH", "configs/gateway.yaml"), "path to gateway YAML config")
	flag.Parse()

	logger := logging.New()

	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("config load failed", "error", err)
		os.Exit(1)
	}

	redisClient := redis.NewClient(redis.Config{
		Addr:    cfg.RateLimit.RedisAddr,
		Timeout: cfg.RateLimit.RedisTimeout,
	})
	defer redisClient.Close()

	reg := observability.NewRegistry()
	cbMetrics := observability.NewCircuitBreakerMetrics(reg)
	resilienceManager := resilience.NewManager(cbMetrics, resilience.Config{
		Enabled:                  cfg.CircuitBreaker.Enabled,
		FailureThreshold:         cfg.CircuitBreaker.FailureThreshold,
		OpenTimeout:              cfg.CircuitBreaker.OpenTimeout,
		HalfOpenMaxProbes:        cfg.CircuitBreaker.HalfOpenMaxProbes,
		HalfOpenSuccessThreshold: cfg.CircuitBreaker.HalfOpenSuccessThreshold,
		CountHTTP500:             cfg.CircuitBreaker.CountHTTP500,
	})

	baseTransport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          1000,
		MaxIdleConnsPerHost:   500,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	resilienceTransport := resilience.NewTransport(baseTransport)

	redisCBCfg := resilience.Config{
		Enabled:                  true,
		FailureThreshold:         5,
		OpenTimeout:              10 * time.Second,
		HalfOpenMaxProbes:        2,
		HalfOpenSuccessThreshold: 2,
	}
	if cfg.RateLimit.CircuitBreaker != nil {
		redisCBCfg = resilience.Config{
			Enabled:                  cfg.RateLimit.CircuitBreaker.Enabled,
			FailureThreshold:         cfg.RateLimit.CircuitBreaker.FailureThreshold,
			OpenTimeout:              cfg.RateLimit.CircuitBreaker.OpenTimeout,
			HalfOpenMaxProbes:        cfg.RateLimit.CircuitBreaker.HalfOpenMaxProbes,
			HalfOpenSuccessThreshold: cfg.RateLimit.CircuitBreaker.HalfOpenSuccessThreshold,
		}
	}
	redisCB := resilienceManager.GetOrRegister("redis_ratelimit", redisCBCfg)

	rateLimiter := ratelimit.New(redisClient, ratelimit.Config{
		Capacity:         cfg.RateLimit.Capacity,
		RefillRatePerSec: cfg.RateLimit.RefillRatePerSec,
		Timeout:          cfg.RateLimit.RedisTimeout,
	}, logger, ratelimit.WithCircuitBreaker(&redisCBAdapter{cb: redisCB}))
	rateLimitMiddleware := ratelimit.Middleware(rateLimiter)
	apiClients := make([]apikeys.Client, 0, len(cfg.Clients))
	for _, c := range cfg.Clients {
		apiClients = append(apiClients, apikeys.Client{
			ID:            c.ClientID,
			KeyHashSHA256: c.KeyHashSHA256,
			Enabled:       c.Enabled,
			Tier:          c.Tier,
		})
	}
	apiKeyMiddleware := apikeys.Middleware(apiClients)

	var routes []routing.Route
	for _, r := range cfg.Routes {
		target, err := url.Parse(r.Upstream)
		if err != nil {
			logger.Error("invalid upstream URL", "upstream", r.Upstream, "error", err)
			os.Exit(1)
		}
		h := proxy.New(target, proxy.Config{
			MaxRequestBodyBytes: cfg.MaxRequestBodyBytes,
			UpstreamTimeout:     cfg.UpstreamRequestTimeout,
			Transport:           resilienceTransport,
		})

		cbCfg := resilience.Config{
			Enabled:                  cfg.CircuitBreaker.Enabled,
			FailureThreshold:         cfg.CircuitBreaker.FailureThreshold,
			OpenTimeout:              cfg.CircuitBreaker.OpenTimeout,
			HalfOpenMaxProbes:        cfg.CircuitBreaker.HalfOpenMaxProbes,
			HalfOpenSuccessThreshold: cfg.CircuitBreaker.HalfOpenSuccessThreshold,
			CountHTTP500:             cfg.CircuitBreaker.CountHTTP500,
		}
		if r.CircuitBreaker != nil {
			cbCfg.Enabled = r.CircuitBreaker.Enabled
			if r.CircuitBreaker.FailureThreshold > 0 {
				cbCfg.FailureThreshold = r.CircuitBreaker.FailureThreshold
			}
			if r.CircuitBreaker.OpenTimeout > 0 {
				cbCfg.OpenTimeout = r.CircuitBreaker.OpenTimeout
			}
			if r.CircuitBreaker.HalfOpenMaxProbes > 0 {
				cbCfg.HalfOpenMaxProbes = r.CircuitBreaker.HalfOpenMaxProbes
			}
			if r.CircuitBreaker.HalfOpenSuccessThreshold > 0 {
				cbCfg.HalfOpenSuccessThreshold = r.CircuitBreaker.HalfOpenSuccessThreshold
			}
			cbCfg.CountHTTP500 = r.CircuitBreaker.CountHTTP500
		}
		upstreamRef := r.UpstreamRef
		if upstreamRef == "" {
			upstreamRef = r.Name
		}
		resilienceManager.GetOrRegister(upstreamRef, cbCfg)

		handler := resilience.Middleware(resilienceManager, upstreamRef)(h)
		handler = rateLimitMiddleware(handler)
		if r.AuthRequired {
			handler = apiKeyMiddleware(handler)
		}
		routes = append(routes, routing.Route{
			Method:     r.Method,
			PathPrefix: r.PathPrefix,
			Handler:    handler,
		})
	}
	router := routing.New(routes)

	mux := http.NewServeMux()
	mux.Handle("/healthz", healthcheck.Handler())
	mux.Handle("/", router)

	handler := observability.Middleware(logger, reg)(mux)

	metricsMux := http.NewServeMux()
	metricsMux.Handle("/metrics", reg.Handler())

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	errCh := make(chan error, 2)
	go func() {
		if err := httpserver.Run(ctx, cfg.MetricsAddr, metricsMux, cfg.ShutdownDrainTimeout); err != nil {
			cancel()
			errCh <- err
		} else {
			errCh <- nil
		}
	}()
	go func() {
		if err := httpserver.Run(ctx, cfg.ListenAddr, handler, cfg.ShutdownDrainTimeout); err != nil {
			cancel()
			errCh <- err
		} else {
			errCh <- nil
		}
	}()

	err1 := <-errCh
	err2 := <-errCh

	if err1 != nil {
		logger.Error("server exited with error", "error", err1)
		os.Exit(1)
	}
	if err2 != nil {
		logger.Error("server exited with error", "error", err2)
		os.Exit(1)
	}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

type redisCBAdapter struct {
	cb *resilience.CircuitBreaker
}

func (a *redisCBAdapter) Allow() (bool, any) {
	if a.cb == nil {
		return true, nil
	}
	return a.cb.Allow()
}

func (a *redisCBAdapter) OnResult(state any, err error) {
	if a.cb == nil {
		return
	}
	if s, ok := state.(resilience.State); ok {
		a.cb.OnResult(s, err, 0)
	}
}

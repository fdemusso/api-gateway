// Command gateway is the composition root: it wires config, logging,
// routing, proxying, observability, and the HTTP server lifecycle together.
package main

import (
	"context"
	"flag"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"github.com/flaviodemusso/api-gateway/internal/apikeys"
	"github.com/flaviodemusso/api-gateway/internal/healthcheck"
	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/platform/config"
	"github.com/flaviodemusso/api-gateway/internal/platform/httpserver"
	"github.com/flaviodemusso/api-gateway/internal/platform/logging"
	"github.com/flaviodemusso/api-gateway/internal/platform/redis"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
	"github.com/flaviodemusso/api-gateway/internal/ratelimit"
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
	rateLimiter := ratelimit.New(redisClient, ratelimit.Config{
		Capacity:         cfg.RateLimit.Capacity,
		RefillRatePerSec: cfg.RateLimit.RefillRatePerSec,
	}, logger)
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
		})
		handler := rateLimitMiddleware(h)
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

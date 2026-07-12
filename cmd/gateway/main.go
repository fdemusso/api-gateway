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

	"github.com/flaviodemusso/api-gateway/internal/healthcheck"
	"github.com/flaviodemusso/api-gateway/internal/observability"
	"github.com/flaviodemusso/api-gateway/internal/platform/config"
	"github.com/flaviodemusso/api-gateway/internal/platform/httpserver"
	"github.com/flaviodemusso/api-gateway/internal/platform/logging"
	"github.com/flaviodemusso/api-gateway/internal/proxy"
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
		routes = append(routes, routing.Route{Method: r.Method, PathPrefix: r.PathPrefix, Handler: h})
	}
	router := routing.New(routes)

	mux := http.NewServeMux()
	mux.Handle("/healthz", healthcheck.Handler())
	mux.Handle("/", router)

	handler := observability.Middleware(logger)(mux)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := httpserver.Run(ctx, cfg.ListenAddr, handler, cfg.ShutdownDrainTimeout); err != nil {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

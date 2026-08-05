## Validation Results

### 1. `go test -race ./internal/platform/httpserver/...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	1.690s
```

### 2. `go test -count=1 -race ./...`
```
ok  	github.com/flaviodemusso/api-gateway/benchmarks/go	1.348s [no tests to run]
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	2.035s
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	1.707s
ok  	github.com/flaviodemusso/api-gateway/internal/observability	2.377s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	2.676s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	3.003s
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	3.434s
ok  	github.com/flaviodemusso/api-gateway/internal/ratelimit	6.135s
ok  	github.com/flaviodemusso/api-gateway/internal/resilience	2.506s
ok  	github.com/flaviodemusso/api-gateway/internal/routing	2.384s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	2.463s
```

### 3. `go test -v -race -tags=integration ./test/integration/...`
```
=== RUN   TestIntegration_APIKeys
=== RUN   TestIntegration_APIKeys/valid_key_proxies_request
=== RUN   TestIntegration_APIKeys/missing_key_returns_401_and_unauthorized_outcome_metric
=== RUN   TestIntegration_APIKeys/invalid_key_returns_401
=== RUN   TestIntegration_APIKeys/disabled_client_returns_401
=== RUN   TestIntegration_APIKeys/public_route_bypasses_auth
=== RUN   TestIntegration_APIKeys/verify_metrics_recording
--- PASS: TestIntegration_APIKeys (0.01s)
=== RUN   TestIntegration_CircuitBreaker
--- PASS: TestIntegration_CircuitBreaker (0.16s)
=== RUN   TestGateway_SuccessPassthrough
--- PASS: TestGateway_SuccessPassthrough (0.00s)
=== RUN   TestGateway_RequestIDPropagatedWhenPresent
--- PASS: TestGateway_RequestIDPropagatedWhenPresent (0.00s)
=== RUN   TestGateway_UnknownPathReturns404
--- PASS: TestGateway_UnknownPathReturns404 (0.00s)
=== RUN   TestGateway_MethodMismatchReturns404
--- PASS: TestGateway_MethodMismatchReturns404 (0.00s)
=== RUN   TestGateway_OversizedBodyReturns413
--- PASS: TestGateway_OversizedBodyReturns413 (0.00s)
=== RUN   TestGateway_UnreachableUpstreamReturns502
--- PASS: TestGateway_UnreachableUpstreamReturns502 (0.00s)
=== RUN   TestGateway_SlowUpstreamReturns504
--- PASS: TestGateway_SlowUpstreamReturns504 (0.50s)
=== RUN   TestGateway_ShutdownDrainsInFlightRequest
--- PASS: TestGateway_ShutdownDrainsInFlightRequest (0.07s)
=== RUN   TestGateway_Healthz
--- PASS: TestGateway_Healthz (0.00s)
=== RUN   TestGateway_ConfigRoutesComposeWithRoutingPrecedence
--- PASS: TestGateway_ConfigRoutesComposeWithRoutingPrecedence (0.00s)
=== RUN   TestGateway_MetricsEndpointExposesTelemetry
--- PASS: TestGateway_MetricsEndpointExposesTelemetry (0.00s)
=== RUN   TestGateway_RateLimitingEnforced
--- PASS: TestGateway_RateLimitingEnforced (0.01s)
=== RUN   TestGateway_RateLimiting_FailOpenOnRedisOutage
--- PASS: TestGateway_RateLimiting_FailOpenOnRedisOutage (0.05s)
=== RUN   TestIntegration_HotReload
--- PASS: TestIntegration_HotReload (0.00s)
PASS
ok  	github.com/flaviodemusso/api-gateway/test/integration	2.268s
```

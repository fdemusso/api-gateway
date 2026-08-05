# Execution Log: 03-circuit-breakers

## Validation

- `go test ./internal/resilience/...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/resilience	0.604s
```

- `go test -race ./...`
```
ok  	github.com/flaviodemusso/api-gateway/benchmarks/go	2.461s [no tests to run]
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	2.103s
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/observability	1.379s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	2.092s
ok  	github.com/flaviodemusso/api-gateway/internal/ratelimit	5.464s
ok  	github.com/flaviodemusso/api-gateway/internal/resilience	3.215s
ok  	github.com/flaviodemusso/api-gateway/internal/routing	3.462s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	(cached)
```

- `go test -tags=integration ./test/integration/...`
```
ok  	github.com/flaviodemusso/api-gateway/test/integration	1.229s
```

- `go vet ./...`
```
Success (Exit code 0)
```

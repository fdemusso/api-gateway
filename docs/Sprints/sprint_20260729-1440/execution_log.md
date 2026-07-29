# Validation Results

## Commands Executed

```bash
$ go test ./internal/apikeys/...
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	0.521s

$ go test ./internal/platform/config/...
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	0.397s

$ go test ./internal/observability/...
ok  	github.com/flaviodemusso/api-gateway/internal/observability	0.352s

$ go test -race ./...
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	1.754s
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/observability	1.387s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	2.113s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/routing	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	(cached)

$ go test -race -tags=integration ./...
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	1.395s
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/observability	1.730s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	2.102s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/routing	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	(cached)
ok  	github.com/flaviodemusso/api-gateway/test/integration	2.917s

$ gofmt -l . && go vet ./...
(exit 0, no output — clean formatting and zero vet errors)
```

## Graphify Update
```bash
$ graphify update .
Code graph updated successfully (435 nodes, 563 edges, 46 communities).
```

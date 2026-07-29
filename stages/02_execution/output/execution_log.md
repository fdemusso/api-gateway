# Validation Results

## Commands Executed

```bash
$ go test ./internal/platform/config/...
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	0.519s

$ go test ./internal/routing/...
ok  	github.com/flaviodemusso/api-gateway/internal/routing	0.363s

$ go test ./internal/observability/...
ok  	github.com/flaviodemusso/api-gateway/internal/observability	0.377s

$ go test -race ./...
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/observability	1.387s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	2.106s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/routing	1.744s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	(cached)

$ go test -race -tags=integration ./...
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	1.810s
ok  	github.com/flaviodemusso/api-gateway/internal/observability	2.170s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	1.398s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	2.585s
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	2.949s
ok  	github.com/flaviodemusso/api-gateway/internal/routing	3.181s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	3.535s
ok  	github.com/flaviodemusso/api-gateway/test/integration	4.395s

$ gofmt -l . && go vet ./...
(exit 0, no output — clean formatting and zero vet errors)
```

## Graphify Update
```bash
$ graphify update .
Code graph updated successfully (358 nodes, 484 edges, 39 communities).
```

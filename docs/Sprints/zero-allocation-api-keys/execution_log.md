# Execution Log: zero-allocation-api-keys

## Validation Results

### 1. `go test -race ./internal/apikeys/...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	1.921s
```

### 2. `go test -race ./cmd/gateway/...`
```
?   	github.com/flaviodemusso/api-gateway/cmd/gateway	[no test files]
```

### 3. `go test ./...`
```
ok  	github.com/flaviodemusso/api-gateway/benchmarks/go	0.671s [no tests to run]
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	0.381s
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/observability	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/ratelimit	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/resilience	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/routing	(cached)
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	(cached)
```

### 4. `go vet ./...`
```
PASS
```

### 5. `go test -bench=. ./internal/apikeys/...`
```
goos: darwin
goarch: arm64
pkg: github.com/flaviodemusso/api-gateway/internal/apikeys
cpu: Apple M3
BenchmarkMiddleware-8   	 3822292	       292.2 ns/op	     736 B/op	      12 allocs/op
PASS
ok  	github.com/flaviodemusso/api-gateway/internal/apikeys	1.951s
```

### 6. `graphify update .`
```
Code graph updated successfully in graphify-out.
```

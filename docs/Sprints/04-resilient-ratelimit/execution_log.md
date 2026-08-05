# Validation Results

## Commands Executed

### 1. `go test ./internal/ratelimit/...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/ratelimit	3.020s
```

### 2. `go test -race ./internal/ratelimit/...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/ratelimit	4.083s
```

### 3. `go test -tags=integration ./test/integration`
```
ok  	github.com/flaviodemusso/api-gateway/test/integration	1.221s
```

### 4. `go vet ./...`
```
(exit code 0, clean pass)
```

### 5. `graphify update .`
```
Code graph updated. graph.json, graph.html and GRAPH_REPORT.md updated in graphify-out.
```

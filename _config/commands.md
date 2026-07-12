# API Gateway Development Commands

Assumes Go 1.22+, Docker + Docker Compose. Single Go module — no workspace tooling needed.

## Run
- `go run ./cmd/gateway` — run locally. Copy `configs/gateway.example.yaml` to `configs/gateway.yaml` first.
- `air` — PLACEHOLDER, hot reload via github.com/air-verse/air (`.air.toml` not set up yet). Not required: gateway restart is cheap, `go run` is fine to start.

## Tests
- `go test ./...` — unit tests, all slices.
- `go test -race ./...` — race detector. Mandatory before merging anything touching shared/concurrent state.
- `go test -tags=integration ./test/integration/...` — integration tests (real server + `httptest` fake upstream).
- `go test ./... -coverprofile=coverage.out && go tool cover -html=coverage.out -o coverage.html` — coverage report.

## Lint / format
- `gofmt -l -w .` — format; CI should fail if `-l` lists any file.
- `goimports -w .` — PLACEHOLDER, install via `go install golang.org/x/tools/cmd/goimports@latest` if import grouping matters.
- `golangci-lint run ./...` — PLACEHOLDER, needs `.golangci.yml` enabling at least `govet`, `staticcheck`, `errcheck`, `unused`, `gosec`.

## Benchmarks
- `go test -bench=. -benchmem ./...` — Go-level micro-benchmarks (proxy forwarding, rate limit check, cache lookup).
- `k6 run benchmarks/k6/proxy_load.js` — PLACEHOLDER, script not written yet.
- `wrk -t4 -c100 -d30s http://localhost:8080/<route>` — PLACEHOLDER, ad-hoc throughput smoke test.

## Docker / local environment
- `docker compose -f deployments/docker-compose.yml up -d --build`
- `docker compose -f deployments/docker-compose.yml down`
- `docker compose -f deployments/docker-compose.yml logs -f gateway`

## Build
- `go build -o bin/gateway ./cmd/gateway`
- `docker build -f deployments/Dockerfile -t api-gateway:local .`

## Git / PR flow
- `git checkout main && git pull`
- `git checkout -b feature/<slug>`
- `gh pr create --base main --title "..." --body "..."` — always pass flags explicitly, never bare (avoids interactive hang).

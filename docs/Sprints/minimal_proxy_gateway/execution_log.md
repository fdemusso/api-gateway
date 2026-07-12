# Execution Log — Minimal Proxy Gateway Foundation

## Validation

**`gofmt -l cmd internal test`** — zero files listed.

**`go build ./cmd/... ./internal/...`** — success, no output.

**`go vet ./cmd/... ./internal/...`** — success, no output.

**`go test ./cmd/... ./internal/...`**
```
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	1.526s
ok  	github.com/flaviodemusso/api-gateway/internal/observability	0.472s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	1.142s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	0.844s
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	2.308s
ok  	github.com/flaviodemusso/api-gateway/internal/routing	1.794s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	2.564s
```

**`go test -race ./cmd/... ./internal/...`**
```
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck	1.639s
ok  	github.com/flaviodemusso/api-gateway/internal/observability	1.347s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	1.828s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver	2.665s
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	2.309s
ok  	github.com/flaviodemusso/api-gateway/internal/routing	2.866s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx	3.236s
```

**`go test -tags=integration ./test/integration/... -race`**
```
ok  	github.com/flaviodemusso/api-gateway/test/integration	1.960s
```
Covers: 200 success passthrough, 404 unknown path, 404 method mismatch, 413 oversized body, 502 unreachable upstream, 504 slow upstream, request-id generation + propagation, `/healthz`, shutdown drains an in-flight request.

**Manual two-process smoke (`cmd/mockupstream` + `cmd/gateway`, real sockets, `SIGTERM`)**
- `GET /healthz` → 200 `{"status":"ok"}`
- `GET /` success passthrough → 200, `X-Request-Id` generated and forwarded to upstream
- `DELETE /` (method mismatch) → 404 `not_found`
- `GET /upload` with 2 MB body vs 1 MiB cap → 413 `request_entity_too_large`
- upstream killed → 502 `bad_gateway`
- `GET /?delay=5s` vs `upstream_request_timeout: 2s` → 504 `gateway_timeout` at ~2s
- `SIGTERM` sent 0.5s into a `?delay=3s` request (`upstream_request_timeout: 10s`, `shutdown_drain_timeout: 5s`): in-flight request completed with 200 after 3s, process exited immediately after — no new connections accepted post-signal, drain independent of upstream timeout.

**`golangci-lint run ./...`** — not run; placeholder per plan (no `.golangci.yml` yet), not gating this sprint.

## Notes

- `go` toolchain was not present on the machine; installed via `brew install go` (go1.26.5) before execution, per user confirmation.
- Base branch: no `main` branch existed in the repo (only `master`/`devs`); branched `feature/minimal-proxy-gateway` off `devs` per user confirmation.
- `go build ./...` / `go test ./...` (unqualified) fail on a pre-existing, out-of-scope compile error in `scripts/pipeline.go` (`sprintName` declared and not used). Not part of this sprint's Impacted Slices or Files Touched — left untouched per Out-of-Scope Veto. All commands above are scoped to `./cmd/... ./internal/... ./test/integration/...` to exclude it.

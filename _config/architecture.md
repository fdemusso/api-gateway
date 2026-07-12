<architecture_rules>
# API Gateway — Architecture

You are assisting with the API Gateway codebase. You MUST strictly adhere to the following architectural rules and constraints.

## 1. System Vision
A production-minded HTTP API Gateway written in Go: dynamic route registration, reverse proxy to upstream services, JWT + API key auth, rate limiting, resilience (retry/timeout/circuit breaker), health checks, structured observability (logs/metrics/traces), admin/config management, response caching. This is a portfolio-grade infrastructure project — every slice must justify itself against real gateway behavior (Kong/Envoy/Traefik-lite), not academic CRUD. If a feature doesn't map to something a real gateway does under load, it doesn't belong here.

## 2. Repository Layout
Single Go module. No monorepo, no workspaces, no `apps/*`.

```
api-gateway/
├── cmd/gateway/main.go        # composition root: wires platform + slices, starts server
├── internal/
│   ├── platform/              # mechanical infra, zero gateway-domain knowledge
│   │   ├── httpserver/        # net/http server bootstrap, graceful shutdown
│   │   ├── config/            # config file + env loader
│   │   ├── logging/           # structured logger factory
│   │   └── telemetry/         # otel SDK wiring
│   ├── shared/                 # gateway-domain primitives reused by 2+ slices
│   │   ├── httpx/               # common error envelope, response writer
│   │   ├── middleware/          # middleware chaining type (not policies)
│   │   └── ctxkeys/              # typed context keys shared across slices
│   ├── routing/                # slice: route registration
│   ├── upstream/               # slice: upstream registry
│   ├── proxy/                  # slice: reverse proxy forwarding
│   ├── authjwt/                # slice: JWT validation
│   ├── apikeys/                # slice: API key auth
│   ├── ratelimit/              # slice: rate limiting
│   ├── resilience/             # slice: retries / timeout / circuit breaker
│   ├── healthcheck/            # slice: upstream health checks
│   ├── observability/          # slice: request logging/metrics middleware
│   ├── admin/                  # slice: admin/config management API
│   └── cache/                  # slice: response caching
├── configs/gateway.example.yaml
├── deployments/{Dockerfile,docker-compose.yml}
├── benchmarks/{k6/,go/}
├── test/integration/
├── go.mod
└── README.md
```

## 3. VSA Rules
- A slice = one gateway capability. It owns its transport (handlers), logic, types, and tests in one directory.
- **CONSTRAINT**: slices MUST NEVER import each other directly (`internal/ratelimit` importing `internal/authjwt` is a VETO). Cross-slice needs are exposed via an interface defined at the consumer, wired concretely in `cmd/gateway/main.go`.
- Each slice exports a minimal surface: `Register(mux, deps)` for HTTP wiring, and/or `Middleware(...) func(http.Handler) http.Handler` if it enforces a policy. Everything else stays unexported.

## 4. platform vs shared vs slice
Decide in this order:
1. Zero gateway-domain knowledge (pure transport/infra mechanics) → `internal/platform`.
2. Gateway-domain knowledge AND duplicated across 2+ real slices *today* → `internal/shared`.
3. Otherwise → stays inside the one slice that uses it, even if it "feels general". Promote to `shared` only on the second real duplication, never preemptively.

`shared` is a liability, not a convenience. Default to NOT adding to it.

## 5. Middleware, transport, config, resilience, observability
- **Middleware/policy** (auth, rate limit, retry, cache): owned by its slice, exported as an `http.Handler` wrapper. Chain *order* is assembled in `cmd/gateway/main.go` — that's wiring, not logic.
- **Transport**: stdlib first. `net/http` + `net/http/httputil.ReverseProxy` for proxying, stdlib `http.ServeMux` (Go 1.22+ pattern routing) for route registration. No web framework unless a concrete stdlib gap is named in a sprint's design notes.
- **Config**: file (YAML) + env override, loaded once in `internal/platform/config`, passed down as typed structs via constructor injection. No slice reads env/files directly.
- **Resilience**: `internal/resilience` wraps the outbound `http.Client` used by the proxy — it's a policy on outbound calls, not infrastructure.
- **Observability**: SDK setup (tracer/meter provider, exporter) is `platform/telemetry` — mechanical. The middleware that tags spans/metrics with gateway-specific labels (route, upstream, status) is `internal/observability` — it encodes domain knowledge, so it's a slice, not platform.

## 6. Naming conventions
- Package name = slice name, singular, no stutter: `ratelimit.Limiter`, not `ratelimit.RateLimiter`.
- Per-slice files: `handler.go`, `service.go`, `types.go`, `middleware.go` (if policy slice), `*_test.go` colocated.
- **CONSTRAINT**: no `models/`, `utils/`, `helpers/`, `common/` catch-all packages anywhere.

## 7. Testing strategy
- Unit: colocated, table-driven, `go test ./...`.
- Integration: `test/integration/`, `//go:build integration`, real HTTP server against `httptest.Server` fake upstreams.
- **CONSTRAINT**: `go test -race ./...` mandatory for anything touching shared mutable state (rate limiter counters, circuit breaker state, cache).
- Benchmarks: `go test -bench` for Go-level hot-path cost, k6/wrk for end-to-end throughput/latency — both in `benchmarks/`.

## 8. Performance / observability baseline
Every request emits: structured JSON log (request id, route, upstream, status, latency), RED metrics per route+upstream, trace span propagating `traceparent`. Document measured proxy overhead (p50/p95/p99 vs direct upstream call) in the README once benchmarked — never claim unmeasured numbers.

## 9. Anti-patterns to avoid
- Repository-pattern interfaces for a single implementation — delete until a second implementation exists.
- A generic "service layer" wrapping trivial pass-through calls.
- Redis/Postgres before in-memory is proven insufficient.
- DI containers/frameworks (wire, fx) — plain constructor injection in `main.go` suffices at this scale.
- `shared`/`common` growing into a second `platform` — audit every sprint.
- Enterprise clean-architecture layering (domain/usecase/infra/adapter folders per slice) inside a slice — VSA collapses this on purpose.
</architecture_rules>

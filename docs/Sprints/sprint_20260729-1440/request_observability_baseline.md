### Pre-Computation Analysis

a) **Relevant Existing Slices & Packages:**
   - `internal/observability`: Owns request correlation (`X-Request-Id`), structured JSON logging, explicit outcome classification, in-memory metrics registry, and Prometheus text HTTP handler.
   - `internal/routing`: Matches inbound HTTP requests by method and path prefix; updated to record matched canonical route prefix on the response recorder via local interface.
   - `internal/proxy`: Reverse-proxies requests and records targeted upstream host on the response recorder via local interface `upstreamRecorder`.
   - `internal/platform/config`: Loads YAML configuration and environment variables; updated to support `metrics_addr` / `GATEWAY_METRICS_ADDR` (defaulting to `:9090`).
   - `cmd/gateway/main.go`: Composition root; instantiates the metrics registry, wires the management HTTP server on port `:9090`, and passes the registry to `observability.Middleware`.

b) **Exact Architectural Boundaries Affected:**
   - `internal/platform/config`: Extends `Config` struct and raw YAML/env parsing for management port configuration. Zero domain knowledge added.
   - `internal/routing`: Defines local `routeRecorder` interface (`RecordRoute(string)`). Zero cross-slice import introduced.
   - `internal/observability`: Expands `recorder` type, adds `metrics.go` for thread-safe counter storage and Prometheus text exposition (`/metrics`), updates `Middleware` to perform label normalization, outcome classification, structured JSON logging, and metric recording.
   - `cmd/gateway/main.go`: Wires management HTTP server alongside primary gateway server with coordinated graceful shutdown.

c) **Downstream Impact on Other Slices:**
   - Zero breaking API changes or contract modifications for `proxy`, `routing`, `healthcheck`, or `shared`.
   - All response headers continue to receive `X-Request-Id`.
   - `observability.Middleware` signature changes from `Middleware(logger)` to `Middleware(logger, reg)` requiring unit test updates in `internal/observability`.

---

### VETO Audit

1. **VSA Cross-Import Rules:**
   - **Status:** PASSED.
   - **Audit:** `internal/observability`, `internal/routing`, and `internal/proxy` do NOT import each other. `routing` defines local interface `type routeRecorder interface { RecordRoute(string) }` and `proxy` defines local interface `type upstreamRecorder interface { RecordUpstream(string) }`. Duck typing via `http.ResponseWriter` type assertion guarantees absolute slice isolation.

2. **Shared Minimalism Bar:**
   - **Status:** PASSED.
   - **Audit:** No types, interfaces, or functions are added to `internal/shared`. `routeRecorder` remains unexported inside `internal/routing`.

3. **Stdlib-First Rule:**
   - **Status:** PASSED.
   - **Audit:** Zero third-party dependencies introduced. Prometheus metrics rendering is implemented using standard library string formatting (`fmt`, `strings`, `strconv`) adhering to Prometheus text exposition format version 0.0.4. Dedicated HTTP management server uses standard `net/http`.

4. **Storage Escalation Order:**
   - **Status:** PASSED.
   - **Audit:** Telemetry metrics are stored strictly in-memory using thread-safe Go maps protected by `sync.RWMutex`. Redis/external storage escalation is unnecessary.

---

# Sprint Plan: Request Observability Baseline

## Objective
Equip the API Gateway with end-to-end request correlation, structured JSON logging with explicit outcome classification, and an isolated Prometheus-compatible `/metrics` endpoint listening on a dedicated management port (`:9090`) backed by a zero-dependency in-memory metrics registry.

## User / Problem Statement
Without baseline request observability and structured outcome telemetry, gateway operators cannot trace request flow across services, rapidly diagnose route matching failures, upstream timeouts, or payload rejections under load, or safely scrape operational metrics without exposing internal telemetry on the public gateway listener (`:8080`).

## Scope
- **Request ID Correlation:** Check for incoming `X-Request-Id` header; generate a 16-byte hex ID if absent. Inject into request context, propagate to upstream headers, include in client response headers, and record in log lines.
- **Outcome Classification:** Classify every completed request into exactly one of five explicit outcome categories: `success`, `no_route_match`, `request_body_too_large`, `upstream_unreachable`, or `upstream_timeout`.
- **Label Normalization:**
  - `no_route_match` (404) & `request_body_too_large` (413): `route` = `"unmatched"`, `upstream` = `"none"`.
  - `upstream_unreachable` (502), `upstream_timeout` (504), & `success`: `route` = canonical matched path prefix (e.g. `"/api/v1/users"`), `upstream` = target host string (e.g. `"backend:8080"`).
- **Structured JSON Logging:** Emit exactly one `slog.Info` JSON line per completed request containing: `method`, `path`, `route`, `status`, `latency`, `upstream`, `request_id`, and `outcome`.
- **In-Memory Metrics Registry:** Thread-safe counter registry tracking `requests_total` and `request_duration_seconds_total` labeled by `{route, upstream, outcome}`.
- **Prometheus Telemetry Exporter:** Expose standard Prometheus text format (`# HELP`, `# TYPE`, metric samples) via `/metrics` endpoint.
- **Management Port Isolation:** Serve `/metrics` exclusively on a dedicated HTTP listener (`MetricsAddr`, default `:9090`).
- **Configuration Integration:** Add `metrics_addr` to YAML config and `GATEWAY_METRICS_ADDR` environment variable override.

## Non-Goals
- Prometheus client library (`prometheus/client_golang`) or OpenTelemetry SDK dependencies.
- Percentile latency histogram buckets (`request_duration_seconds_bucket`).
- Exposing `/metrics` on the public HTTP gateway port (`:8080`).
- Modifying core routing configuration schemas (no `route_name` fields).
- External trace exporters (Jaeger/Zipkin) or Grafana dashboard provisioning.

## Impacted Slices
- `internal/platform/config`: Added `MetricsAddr` field, YAML `metrics_addr`, env `GATEWAY_METRICS_ADDR`, defaulting to `:9090`.
- `internal/routing`: Added local `routeRecorder` interface call in `New()` upon route match.
- `internal/observability`: Updated `recorder` struct, created `metrics.go` (`Registry`, `Observe`, `MetricsHandler`), and updated `Middleware` signature/logic.
- `cmd/gateway/main.go`: Updated composition root to instantiate `Registry`, pass to `Middleware`, and run management HTTP server on `:9090`.

## Design Notes
- **Interface Decoupling:** `internal/routing` defines `type routeRecorder interface { RecordRoute(string) }` locally, mirroring `internal/proxy`'s `upstreamRecorder`. `observability.recorder` implements both methods without cross-slice imports.
- **Zero-Dependency Exposition:** Standard library string formatting generates clean, spec-compliant Prometheus text format output, satisfying the stdlib-first veto rule in `ponytail_arch.md`.
- **Thread Safety:** Metrics registry uses `sync.RWMutex` to ensure safe concurrent reads (`/metrics` scrape) and writes (request completion) under high proxy throughput.
- **Port Separation:** Management server running on `:9090` ensures operational telemetry is completely inaccessible from the public gateway endpoint (`:8080`).

## Implementation Steps

### Step 1: Platform Config Update
Update `internal/platform/config/config.go` and `configs/gateway.example.yaml`:
1. Add `MetricsAddr string` to `Config` struct.
2. Add `MetricsAddr string` (yaml: `"metrics_addr"`) to `rawConfig`.
3. In `applyDefaults()`, set default `cfg.MetricsAddr = ":9090"` if empty.
4. In `applyEnvOverrides()`, check `GATEWAY_METRICS_ADDR`.
5. Update `configs/gateway.example.yaml` to include `metrics_addr: ":9090"`.

### Step 2: Route Prefix Recording in Routing Slice
Update `internal/routing/routing.go`:
1. Declare local unexported interface:
   ```go
   type routeRecorder interface {
       RecordRoute(prefix string)
   }
   ```
2. Inside `New(routes)` handler loop, upon successful route match:
   ```go
   if rec, ok := w.(routeRecorder); ok {
       rec.RecordRoute(route.PathPrefix)
   }
   ```

### Step 3: In-Memory Metrics Registry & Exporter
Create `internal/observability/metrics.go`:
1. Define metric label key:
   ```go
   type MetricKey struct {
       Route    string
       Upstream string
       Outcome  string
   }
   ```
2. Define `Registry`:
   ```go
   type Registry struct {
       mu        sync.RWMutex
       requests  map[MetricKey]uint64
       durations map[MetricKey]float64
   }
   ```
3. Constructor & Methods:
   - `NewRegistry() *Registry`
   - `(r *Registry) Observe(route, upstream, outcome string, durationSec float64)`
   - `(r *Registry) Handler() http.Handler`: writes Prometheus text format output:
     ```prometheus
     # HELP requests_total Total number of HTTP requests processed.
     # TYPE requests_total counter
     requests_total{outcome="...",route="...",upstream="..."} <count>

     # HELP request_duration_seconds_total Total duration of HTTP requests in seconds.
     # TYPE request_duration_seconds_total counter
     request_duration_seconds_total{outcome="...",route="...",upstream="..."} <duration>
     ```

### Step 4: Observability Middleware & Outcome Classification
Update `internal/observability/observability.go`:
1. Extend `recorder` struct:
   ```go
   type recorder struct {
       http.ResponseWriter
       status   int
       upstream string
       route    string
   }
   func (r *recorder) RecordRoute(prefix string) {
       r.route = prefix
   }
   ```
2. Implement explicit outcome classification helper:
   ```go
   func classifyOutcome(status int, routeRecorded string) (outcome, routeLabel, upstreamLabel string)
   ```
   - Rules:
     - `status == 404 && routeRecorded == ""`: outcome = `"no_route_match"`, route = `"unmatched"`, upstream = `"none"`.
     - `status == 413`: outcome = `"request_body_too_large"`, route = `"unmatched"`, upstream = `"none"`.
     - `status == 502`: outcome = `"upstream_unreachable"`. Route & upstream fallback to `"unmatched"` / `"none"` if empty.
     - `status == 504`: outcome = `"upstream_timeout"`. Route & upstream fallback to `"unmatched"` / `"none"` if empty.
     - Default: outcome = `"success"`. Route & upstream fallback to `"unmatched"` / `"none"` if empty.
3. Update `Middleware` signature and behavior:
   ```go
   func Middleware(logger *slog.Logger, reg *Registry) func(http.Handler) http.Handler
   ```
   - Emits structured JSON log line with all 8 keys: `method`, `path`, `route`, `status`, `latency`, `upstream`, `request_id`, `outcome`.
   - Invokes `reg.Observe(routeLabel, upstreamLabel, outcome, latency.Seconds())`.

### Step 5: Composition Root Wiring
Update `cmd/gateway/main.go`:
1. Instantiate `reg := observability.NewRegistry()`.
2. Update middleware call: `handler := observability.Middleware(logger, reg)(mux)`.
3. Bootstrap management HTTP server on `cfg.MetricsAddr`:
   ```go
   metricsMux := http.NewServeMux()
   metricsMux.Handle("/metrics", reg.Handler())
   ```
4. Run management server in background goroutine using `httpserver.Run` and handle shutdown cleanly.

## Files / Areas Touched
- `internal/platform/config/config.go`
- `internal/platform/config/config_test.go`
- `internal/routing/routing.go`
- `internal/routing/routing_test.go`
- `internal/observability/metrics.go` (New)
- `internal/observability/metrics_test.go` (New)
- `internal/observability/observability.go`
- `internal/observability/observability_test.go`
- `configs/gateway.example.yaml`
- `cmd/gateway/main.go`

## Validation
- `go test ./internal/platform/config/...`
- `go test ./internal/routing/...`
- `go test ./internal/observability/...`
- `go test -race ./...`
- `golangci-lint run ./...`

## Risks
- **High Concurrency Contention on Metrics Registry:** Mitigated by read/write mutex (`sync.RWMutex`) around fast map updates.
- **Label Cardinality Explosion:** Bounded because `route` uses canonical route path prefixes from config (or `"unmatched"`), NOT raw request URIs containing dynamic IDs.

## Rollback / Rework Notes
- The changes are strictly additive and backwards-compatible. Rolling back requires reverting the commit.

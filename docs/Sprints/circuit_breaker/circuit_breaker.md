# Sprint Plan: Upstream HTTP Circuit Breaker

## Objective
Implement an in-memory HTTP Circuit Breaker in a new `internal/resilience` slice to provide fast-failing protection (`503 Service Unavailable` with diagnostic headers and JSON body) when upstream services suffer degradation or outages, preventing thread/goroutine exhaustion across the API Gateway.

## User / Problem Statement
Currently, when upstream HTTP services experience network transport failures, connection timeouts, or total outages, incoming requests hang until client/proxy timeouts expire. This causes an uncontrolled pileup of goroutines and open TCP connections (Thundering Herd), risking cascading gateway failure. Gateway administrators require automatic upstream failure detection and fast isolation; client applications require immediate 503 responses with explicit `Retry-After` diagnostics; upstream developers require traffic shielding during recovery. (Note: simple high latency below the configured timeout threshold does not trip the breaker in this sprint).

## Scope
- New slice `internal/resilience` owning in-memory Circuit Breaker logic, state machine (`Closed`, `Open`, `Half-Open`), HTTP middleware for ingress fail-fast check, and HTTP `RoundTripper` transport decorator for accurate upstream error accounting.
- Per-logical-upstream circuit tracking keyed exclusively by the configured logical upstream reference (`upstream_ref`). Routes sharing the same `upstream_ref` share the same circuit breaker.
- Thread-safe state transition handling using Go `sync.Mutex` and atomic state checks.
- Accurate failure classification via `RoundTripper` wrapper: network transport errors (`connection refused`, `dial timeout`, `unexpected EOF`, `TLS handshake failure`), gateway timeouts (`504`), bad gateway (`502`), service unavailable (`503`), and optional HTTP 500 status counting (`count_http_500`).
- Business rule enforcement: Authentication (401/403) and Rate Limiting (429) execute before the Circuit Breaker. 4xx client errors never trip or influence the breaker.
- Fail-fast HTTP responses in `Open` / saturated `Half-Open` state: `503 Service Unavailable`, headers (`X-Circuit-Breaker: open`, `X-Upstream: <upstream_ref>`, `Retry-After: <open_timeout_secs>` fixed integer seconds), and standard JSON error envelope (`circuit_breaker_open`).
- Prometheus metrics with strictly low cardinality: `circuit_breaker_state{upstream}`, `circuit_breaker_trip_total{upstream}`, `circuit_breaker_requests_short_circuited_total{upstream}`, `circuit_breaker_half_open_probes_total{upstream, result}` (labeled exclusively by static `upstream_ref`, never by full route, client IP, or runtime host).
- Gateway YAML configuration additions under `circuit_breaker` section and route-level overrides in `internal/platform/config`.
- Comprehensive unit, race condition (`go test -race ./...`), and integration tests.

## Non-Goals
- Distributed or cluster-wide circuit state synchronization (Redis / gRPC coordination is out of scope; circuit state is strictly in-memory per gateway instance).
- Latency or sliding-window statistical calculation triggers (failure counts are strictly consecutive count thresholds to avoid false positives from transient spikes).
- Per-route URL path, per-client IP, or raw runtime host granularity (circuit breakers track logical `upstream_ref` backends, not client identities or specific endpoints).
- Rate limiter fallback handling on Redis outage (Rate limiter remains fail-open).
- Response latency-based circuit tripping (requests that complete before deadline timeout count as successes regardless of latency).

## Impacted Slices
- `internal/resilience` (NEW): Created to own the Circuit Breaker state machine, manager, HTTP middleware (ingress check), and Transport decorator (`http.RoundTripper` wrapper for upstream error accounting).
- `internal/platform/config` (TOUCHED): Mechanical addition of `CircuitBreakerConfig` fields, YAML tag parsing, duration decoding, environment overrides, and validation.
- `internal/observability` (TOUCHED): Addition of Prometheus metrics counters/gauges for circuit breaker states and events.
- `cmd/gateway/main.go` (TOUCHED): Composition root wiring to instantiate the resilience manager, attach metrics adapter, instrument the proxy `http.Transport`, and insert CircuitBreaker middleware into the proxy chain.

## Design Notes

### Pre-Computation Analysis
a) **Relevant existing slices/packages:**
   - `internal/proxy` (`proxy.go`): Executes outbound proxying using `httputil.ReverseProxy` over an `http.RoundTripper`.
   - `internal/observability` (`metrics.go`): Manages Prometheus metrics collection and HTTP `/metrics` exporter.
   - `internal/platform/config` (`config.go`): Loads gateway YAML and populates route/global configurations.
   - `internal/shared/httpx` (`response.go`): Provides standardized JSON error envelope response writing.
b) **Exact package boundaries affected:**
   - `internal/resilience`: Self-contained policy slice. Imports standard library (`net/http`, `sync`, `time`) and `internal/shared/httpx`. Defines `MetricsRecorder` interface to remain decoupled from `internal/observability`.
   - `internal/platform/config`: Extends configuration structs (`CircuitBreakerConfig`, `Route`) with zero domain logic.
   - `internal/observability`: Adds metric registration methods for circuit breaker telemetry.
   - `cmd/gateway/main.go`: Connects `resilience.NewManager` and `observability` metrics adapter to proxy transport and route handlers.
c) **Downstream impact on other slices:**
   - Zero direct compile-time impact on existing slices due to strict interface-driven decoupling.
   - Runtime impact: Requests targeted at failing upstreams are intercepted in the middleware before hitting `proxy.New` handler, reducing proxy socket allocations and goroutine holds. Transport errors during proxy execution are captured by the `RoundTripper` wrapper.

### VETO Audit
- **VSA Isolation:** `internal/resilience` does NOT import `internal/proxy`, `internal/ratelimit`, `internal/authjwt`, or `internal/observability`. All cross-slice interactions are mediated via consumer interfaces (`MetricsRecorder`) wired in `cmd/gateway/main.go`. Compliance: **APPROVED**.
- **Platform Purity:** Changes in `internal/platform/config` only parse YAML bytes and environment variables into typed Go structs (`CircuitBreakerConfig`). No domain execution or route decision logic is placed in `platform`. Compliance: **APPROVED**.
- **Shared Minimalism:** Uses pre-existing `internal/shared/httpx` error envelope helper for JSON responses. No new packages or abstractions are added to `internal/shared`. Compliance: **APPROVED**.
- **Stdlib-First Rule:** Built 100% using Go standard library (`net/http`, `sync`, `sync/atomic`, `time`). No external dependencies (e.g. `gobreaker`) introduced. Compliance: **APPROVED**.
- **Storage Escalation Order:** State is maintained strictly in-memory using `sync.Mutex` and `time.Time` per gateway instance. No Redis or database usage. Compliance: **APPROVED**.

## Implementation Steps

1. **Define Circuit Breaker Configuration in `internal/platform/config`:**
   - Add `CircuitBreakerConfig` struct to `config.go`:
     ```go
     type CircuitBreakerConfig struct {
         Enabled                  bool          `yaml:"enabled"`
         FailureThreshold         int           `yaml:"failure_threshold"`
         OpenTimeout              time.Duration `yaml:"open_timeout"`
         HalfOpenMaxProbes        int           `yaml:"half_open_max_probes"`
         HalfOpenSuccessThreshold int           `yaml:"half_open_success_threshold"`
         CountHTTP500             bool          `yaml:"count_http_500"`
     }
     ```
   - Update `Route` struct to include `UpstreamRef string` (logical upstream name, e.g. `"auth-service"`) and optional per-route `CircuitBreaker *CircuitBreakerConfig` override.
   - Update `rawConfig`, `applyDefaults`, `applyEnvOverrides`, and `validate` functions to support `circuit_breaker` defaults (`failure_threshold: 5`, `open_timeout: 10s`, `half_open_max_probes: 3`, `half_open_success_threshold: 3`, `count_http_500: false`).

2. **Implement Core State Machine in `internal/resilience/circuit_breaker.go`:**
   - Define state constants:
     ```go
     type State int
     const (
         StateClosed State = iota
         StateOpen
         StateHalfOpen
     )
     ```
   - Define `CircuitBreaker` struct:
     ```go
     type CircuitBreaker struct {
         mu                       sync.Mutex
         name                     string // logical upstream_ref
         cfg                      Config
         state                    State
         consecutiveFailures      int
         consecutiveSuccesses     int
         activeProbes             int
         openedAt                 time.Time
         metrics                  MetricsRecorder
     }
     ```
   - Implement `Allow() (bool, State)`:
     - In `StateClosed`: returns `(true, StateClosed)`.
     - In `StateOpen`: checks if `time.Since(openedAt) >= cfg.OpenTimeout`. If expired, transitions state to `StateHalfOpen`, resets `activeProbes`, `consecutiveSuccesses`, and evaluates probe allowance. If not expired, returns `(false, StateOpen)`.
     - In `StateHalfOpen`: if `activeProbes < cfg.HalfOpenMaxProbes`, increments `activeProbes` and returns `(true, StateHalfOpen)`. Otherwise returns `(false, StateHalfOpen)`.
   - Implement `OnResult(stateAtAllow State, err error, statusCode int)`:
     - Determines success/failure based on classification (`err != nil` (transport errors/dial timeouts/EOF), HTTP status `502`, `503`, `504`, or `500` if `cfg.CountHTTP500` enabled). Note: 4xx client errors (401, 403, 404, 429) always count as successes for the circuit breaker.
     - In `StateClosed`: on failure, increments `consecutiveFailures`. If `consecutiveFailures >= cfg.FailureThreshold`, transitions to `StateOpen`, updates `openedAt`, triggers `metrics.IncTrip(name)`. On success, resets `consecutiveFailures = 0`.
     - In `StateHalfOpen`: decrements `activeProbes`. On failure, transitions back to `StateOpen`, updates `openedAt`, triggers `metrics.IncTrip(name)` and `metrics.IncProbe(name, "failure")`. On success, increments `consecutiveSuccesses` and triggers `metrics.IncProbe(name, "success")`. If `consecutiveSuccesses >= cfg.HalfOpenSuccessThreshold`, transitions to `StateClosed` and resets all state counters.
     - Emits `metrics.SetState(name, int(state))` on any state transition.

3. **Implement Decoupled Metrics Interface in `internal/resilience/metrics.go`:**
   - Define `MetricsRecorder` interface:
     ```go
     type MetricsRecorder interface {
         SetState(upstream string, state int)
         IncTrip(upstream string)
         IncShortCircuited(upstream string)
         IncProbe(upstream string, result string)
     }
     ```
   - Provide a `NopMetrics` no-op implementation for testing.
   - Enforce cardinality constraint: `upstream` label is exclusively the static `upstream_ref`.

4. **Implement Resilience Ingress Middleware & Transport Wrapper in `internal/resilience/`:**
   - Define `Manager` struct maintaining a registry of `*CircuitBreaker` instances keyed by `upstream_ref`:
     ```go
     type Manager struct {
         mu       sync.RWMutex
         breakers map[string]*CircuitBreaker
         metrics  MetricsRecorder
     }
     ```
   - Implement Ingress `Middleware(manager *Manager, upstreamRef string) func(http.Handler) http.Handler`:
     - Intercepts requests after Auth & Rate Limit checks.
     - Calls `cb.Allow()`.
     - If rejected (returns `allowed = false`), increments `short_circuited_total` metric, sets response headers:
       - `X-Circuit-Breaker: open`
       - `X-Upstream: <upstreamRef>`
       - `Retry-After: <open_timeout_seconds>` (fixed integer seconds string, e.g. `"10"`)
       - Writes 503 response using `httpx.WriteError(w, http.StatusServiceUnavailable, "circuit_breaker_open", "upstream temporarily unavailable", reqID)`.
     - If allowed, attaches `cb` and `stateAtAllow` to the request context via typed key and invokes `next.ServeHTTP(w, r)`.
   - Implement `Transport` (`http.RoundTripper` decorator):
     ```go
     type Transport struct {
         next http.RoundTripper
     }
     ```
     - In `RoundTrip(req *http.Request) (*http.Response, error)`:
       - Extracts `cb` and `stateAtAllow` from `req.Context()`.
       - Calls `resp, err := t.next.RoundTrip(req)`.
       - Captures raw network transport `err` (connection refused, timeout, EOF) and `resp.StatusCode` (if `resp != nil`).
       - Invokes `cb.OnResult(stateAtAllow, err, statusCode)` upon return.
       - Returns `resp, err`.

5. **Expose Circuit Breaker Telemetry in `internal/observability`:**
   - Update `internal/observability/metrics.go` to add circuit breaker metrics:
     - `circuit_breaker_state{upstream}` (Gauge)
     - `circuit_breaker_trip_total{upstream}` (Counter)
     - `circuit_breaker_requests_short_circuited_total{upstream}` (Counter)
     - `circuit_breaker_half_open_probes_total{upstream, result}` (Counter)
   - Implement an adapter struct in `internal/observability` or `cmd/gateway/main.go` satisfying `resilience.MetricsRecorder`.

6. **Wire Composition Root in `cmd/gateway/main.go`:**
   - Initialize `resilience.NewManager(observabilityAdapter)`.
   - Create an instrumented `http.Transport` wrapped by `resilience.NewTransport(baseTransport)`.
   - Pass the instrumented transport to `proxy.New(target, proxy.Config{Transport: instrumentedTransport, ...})`.
   - In the route construction loop:
     - Wrap proxy handler `h` with `resilience.Middleware(manager, route.UpstreamRef)` after `apiKeyMiddleware` and `rateLimitMiddleware`.
     - Middleware chain order: `Observability -> APIKey -> RateLimit -> CircuitBreaker -> Proxy`.

7. **Add Unit, Race, and Integration Tests:**
   - `internal/resilience/circuit_breaker_test.go`: Test state transitions (`Closed` -> `Open` -> `HalfOpen` -> `Closed`, and `HalfOpen` probe failure -> `Open`).
   - `internal/resilience/transport_test.go`: Test that `RoundTripper` wrapper correctly captures raw `net.OpError` / connection refused errors and status codes.
   - `internal/resilience/middleware_test.go`: Test 503 HTTP status code, `X-Circuit-Breaker`, fixed integer `Retry-After` headers, and JSON body structure.
   - Race condition test: Execute concurrent requests against `CircuitBreaker` using `go test -race ./internal/resilience/...`.
   - `test/integration/circuit_breaker_integration_test.go`: Integration test using `httptest.Server` simulating backend network dropouts, circuit tripping, fail-fast short-circuiting, and probe recovery.

## Files / Areas Touched
- `internal/resilience/types.go` (CREATED)
- `internal/resilience/circuit_breaker.go` (CREATED)
- `internal/resilience/transport.go` (CREATED)
- `internal/resilience/metrics.go` (CREATED)
- `internal/resilience/middleware.go` (CREATED)
- `internal/resilience/circuit_breaker_test.go` (CREATED)
- `internal/resilience/transport_test.go` (CREATED)
- `internal/resilience/middleware_test.go` (CREATED)
- `internal/platform/config/config.go` (MODIFIED)
- `internal/platform/config/config_test.go` (MODIFIED)
- `internal/observability/metrics.go` (MODIFIED)
- `cmd/gateway/main.go` (MODIFIED)
- `test/integration/circuit_breaker_integration_test.go` (CREATED)

## Validation
- `go test ./internal/resilience/...`
- `go test -race ./...`
- `gofmt -l -w .`
- `go test -tags=integration ./test/integration/...`
- `go test -bench=. ./internal/resilience/...`

## Risks
- **Concurrency Bottleneck under High Load:** Mutex contention during state checks. Mitigation: Keep critical sections minimal (only state/counter mutation under lock; HTTP network I/O executes strictly outside lock).
- **False-Positive Trips on Application Errors:** Standard HTTP 500 errors could trip circuits if misconfigured. Mitigation: `count_http_500` defaults to `false` so only gateway/transport infrastructure failures (502, 503, 504, connection resets, timeouts) trigger state changes. 4xx client errors never trip the breaker.
- **Probe Flood in Half-Open State:** Concurrent probe requests exceeding `half_open_max_probes`. Mitigation: Atomic tracking of active probe slots ensures strictly at most `half_open_max_probes` pass through, while excess concurrent requests fail fast.

## Rollback / Rework Notes
- The Circuit Breaker feature is additive and controllable via the `enabled` boolean flag in configuration (`circuit_breaker.enabled`).
- Setting `enabled: false` bypasses the circuit breaker middleware completely without needing code deployment rollbacks.
- If post-merge issues arise, a single commit reverting changes to `cmd/gateway/main.go` disables the feature cleanly.

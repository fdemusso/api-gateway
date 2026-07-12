# Sprint Plan — Minimal Proxy Gateway Foundation

### Pre-Computation Analysis

**Repository state.** Greenfield. No `go.mod`, no `cmd/`, no `internal/`, no `graphify-out/`. Nothing to map with graphify — this sprint *creates* the first slices rather than modifying existing ones. No `rejections.md` and no `backlog/ROADMAP.md`, so this is a first-pass plan, not a re-plan or a follow-up sprint.

a) **Relevant existing slices/packages:** none exist yet. The plan stands up the minimum subset of the `architecture.md` §2 layout required for the end-to-end path `client -> gateway (match + limiti + timeout) -> upstream -> response (o errore classificato)`.

b) **`platform` / `shared` / `<slice>` boundaries created this sprint:**
   - `internal/platform/config` — YAML + env config loader (mechanical infra, zero domain knowledge).
   - `internal/platform/logging` — `slog` JSON logger factory (mechanical).
   - `internal/platform/httpserver` — `net/http` server bootstrap + graceful shutdown/drain (mechanical).
   - `internal/shared/httpx` — the single error-envelope writer. Domain contract (`{"error","message","request_id"}`) consumed by **2** slices this sprint (`routing`, `proxy`).
   - `internal/shared/ctxkeys` — request-id context key + accessors. Set by **1** slice (`observability`), read by **2** (`routing`, `proxy`).
   - `internal/routing` — route table + method/path-prefix matching, 404 on no-match.
   - `internal/proxy` — reverse proxy forwarding, body-cap (413), timeout (504), unreachable (502) classification.
   - `internal/observability` — request-id middleware + structured per-request logging.
   - `internal/healthcheck` — `GET /healthz` liveness.
   - `cmd/gateway/main.go` — composition root.
   - `cmd/mockupstream/main.go` — dev-only controllable upstream (latency knob to exercise the 504 path). Not a slice; a runnable dev tool per brief §4.

c) **Downstream impact on other slices:** none — there are no other slices. Forward-looking: future policy slices (`authjwt`, `apikeys`, `ratelimit`, `resilience`, `cache`) will insert as `func(http.Handler) http.Handler` middlewares in the `cmd/gateway/main.go` chain around `routing`/`proxy`. This sprint deliberately does **not** introduce a middleware-chaining helper or any interface seams for them (YAGNI).

---

### VETO Audit

Proposed boundaries evaluated against `ponytail_arch.md`:

1. **Zero cross-imports between `internal/<slice>` packages.** ✅
   - `routing` receives per-route `http.Handler` values (stdlib type) from the composition root; it does **not** import `proxy`.
   - `proxy` receives a `*url.URL` and its own config struct; it does **not** import `routing`.
   - `proxy` records the matched upstream for logging via **structural** interface assertion (`w.(interface{ RecordUpstream(string) })`) — the interface is declared at the consumer (`proxy`) per architecture.md §3; `observability`'s response recorder satisfies it without either slice importing the other.
   - `observability`, `healthcheck` import no sibling slice.

2. **`shared` additions clear the second-duplication bar (architecture.md §4).** ✅
   - `shared/httpx.WriteError` — the four-class failure contract (404/413/502/504) plus the routing 404 must emit a byte-identical JSON envelope. Duplicated across **`routing` + `proxy` today** (≥2 real consumers, not a forecast). A single source of truth for the wire contract is the correct call; inlining it twice invites the two error bodies to drift.
   - `shared/ctxkeys` — request-id is written by `observability` and read by both `routing` (404 body) and `proxy` (413/502/504 body + outbound `X-Request-Id`). ≥2 real consumers today. This is the sanctioned purpose of `shared/ctxkeys` in architecture.md §2. Context values flow **down**, so this is the correct carrier for request-id (unlike `upstream`, see below).
   - Everything else stays inside its one slice.

3. **`upstream` in the log line does NOT justify a shared carrier.** Context values only propagate downward, so the outer logging middleware cannot read a value written by the inner `proxy`. Rather than a shared mutable request-scoped struct, `proxy` reports the matched upstream host through the response-writer recorder via a consumer-defined structural interface (point 1). No shared type, no upward-context hack.

4. **No separate `upstream` slice.** VETO'd by YAGNI: brief mandates exactly one target per route, no load balancing, no service discovery, no persisted health. The upstream target is a `string` field on the route config, resolved to `*url.URL` in the composition root. A registry slice for a single static target is over-engineering. (architecture.md §2 lists `internal/upstream`; it earns creation in a later sprint when multi-target/health state exists.)

5. **Platform purity (architecture.md §3).** `config`, `logging`, `httpserver` carry zero gateway-domain knowledge — they move bytes, load structs, and manage a socket lifecycle. Route/upstream/error semantics live only in slices. ✅

6. **STDLIB-FIRST.** ✅ Routing = manual method+prefix match over a tiny slice (not even `ServeMux` — see Design Notes, ServeMux's 405-on-method-mismatch would violate the 404-only contract). Proxying = `net/http/httputil.ReverseProxy`. Server = `net/http`. Logging = `log/slog`. **One** third-party dependency: `gopkg.in/yaml.v3`. Named stdlib gap: the stdlib has no YAML parser, and architecture.md §2/§5 mandates a YAML config file (`configs/gateway.example.yaml`). Justified. (JSON-config alternative rejected to honor the documented YAML contract.)

7. **Storage escalation order.** ✅ Route table, timeouts, and limits are in-memory, loaded once at startup. No Redis, no DB.

8. **No premature interfaces / repository pattern.** ✅ No interface seam has more than the single concrete it needs today; the only interface (`RecordUpstream`) exists to *avoid* a cross-slice import, not to abstract a swappable implementation.

No violation found. Proceeding to the linear plan.

---

## Objective

Ship a real, observable, single-target HTTP reverse-proxy gateway: it matches a request against a configured route table by `method` + `path prefix`, forwards it to the route's upstream under a single end-to-end deadline and a request body cap, and returns either the upstream response or one of four explicitly classified errors (404/413/502/504) carrying a correlation id. This is the right first slice because every future capability (auth, rate limiting, resilience, caching) is a middleware or policy layered onto this proxy path — building any of them first means building on an unproven, un-observable base.

## User / Problem Statement

There is no executable baseline. Without this slice the project inherits a toy gateway that cannot tell a routing miss (404) from a network failure (502) from a timeout (504) from an oversized request (413), has no defined process lifecycle, and emits no correlatable signal — forcing the foundational work to be redone later under feature pressure. Concrete failure modes prevented:
- A request to an unconfigured route silently 500s or hangs instead of returning a clean 404.
- An unreachable upstream is indistinguishable from a slow one in logs and status codes.
- A deploy/SIGTERM drops in-flight requests or leaves the process hung.
- An oversized body reaches the upstream and turns the gateway into a resource-exhaustion vector.

## Scope

- YAML + env config loader with typed struct and defaults.
- Route table (config-list model) with linear `method` + `path prefix` matching; ≥1 populated route.
- Reverse-proxy forwarding to the matched route's single upstream target.
- Four-class failure contract with distinct status codes and a uniform JSON body `{"error","message","request_id"}`:
  - `404` no route matches `method`+`path`.
  - `413` request body exceeds `max_request_body_bytes`, enforced before proxying.
  - `502` route exists but upstream unreachable (DNS / connection refused / connection error).
  - `504` route exists, request forwarded, `upstream_request_timeout` elapsed first.
- Mandatory request correlation: propagate incoming `X-Request-Id` or generate one; log it, forward it upstream in the same header, include it in error bodies.
- Single end-to-end `upstream_request_timeout` deadline (dial + upstream processing + response receipt).
- Graceful shutdown draining in-flight requests up to `shutdown_drain_timeout` (default 5s), independent of the upstream timeout knob.
- Structured JSON log per completed request: `method`, `path`, `status`, `latency`, `upstream`, `request_id`.
- `GET /healthz` process-liveness endpoint.
- `cmd/mockupstream` dev tool with a controllable latency knob to exercise the 504 path.
- Unit tests per slice + one integration test covering all four failure classes, the success path, request-id propagation, and shutdown drain.

## Non-Goals

- **Separate `internal/upstream` registry slice** — deferred; single static target lives on route config (see VETO Audit §4).
- **Middleware-chaining helper (`shared/middleware`)** — deferred; `cmd/gateway/main.go` nests the two middlewares directly.
- Auth (JWT / API key), rate limiting, retry, circuit breaker, response caching — reserved for later sprints.
- Readiness endpoint distinct from `/healthz`; Docker Compose local env; matching on host/header/query/regex; load balancing / service discovery; granular separate timeouts (dial / header / body); dynamic config reload / admin API; distributed tracing (`traceparent`/OTel); request/response transformation; performance benchmarks. (All per brief §5.)
- Route-priority/precedence rules for overlapping prefixes — a single populated route means no conflict exists yet.

## Impacted Slices

Created (all new):
- `internal/platform/config`, `internal/platform/logging`, `internal/platform/httpserver` — mechanical infra, zero domain knowledge.
- `internal/shared/httpx` — error envelope. Clears the second-duplication bar: consumed by `routing` + `proxy` this sprint (architecture.md §4).
- `internal/shared/ctxkeys` — request-id key. Set by `observability`, read by `routing` + `proxy` (≥2 consumers today).
- `internal/routing`, `internal/proxy`, `internal/observability`, `internal/healthcheck` — capability slices.
- `cmd/gateway` (composition root), `cmd/mockupstream` (dev tool).

No existing slice contracts are touched (there are none).

## Design Notes

**Module path.** `github.com/flaviodemusso/api-gateway` (adjust in `go.mod` if the repo is hosted elsewhere; the execution agent should confirm before `go mod init`).

**Why manual matching instead of `http.ServeMux`.** Go 1.22 `ServeMux` returns **405 Method Not Allowed** when a path pattern exists but the method differs. Brief rule §2 + failure-contract §3 demand **404** for any unmatched `method+path`. Relying on `ServeMux` method semantics would leak 405s and violate the contract. `routing` therefore does an explicit linear scan (exact method + `strings.HasPrefix`) over a tiny in-memory table and writes the 404 envelope itself on no match. `ServeMux` is still used at the top level only to split `/healthz` from the proxied path.

**Why `ReverseProxy` + `ErrorHandler` for 502/504.** `httputil.ReverseProxy` honors the request context deadline. `proxy` wraps each inbound request context with `context.WithTimeout(r.Context(), upstream_request_timeout)`. On failure the proxy invokes `ErrorHandler(w, r, err)`, which classifies: `errors.Is(err, context.DeadlineExceeded)` → **504**, otherwise (dial error, connection refused, DNS) → **502**. This preserves the brief §4 insistence that timeout and unreachability are distinct signals — no generic "proxy failed".

**Why body cap before proxying.** Primary enforcement: if `r.ContentLength >= 0 && r.ContentLength > max_request_body_bytes` → emit **413** immediately, before any upstream dial (brief §4 ordering). Secondary safety net for chunked/unknown-length bodies: wrap `r.Body` with `http.MaxBytesReader(w, r.Body, max)` so an oversize streamed body is still capped during proxy copy. The ContentLength check is the contract-critical pre-proxy gate; `MaxBytesReader` is defense-in-depth.

**Request-id: context vs header.** Request-id is stored in the request context via `shared/ctxkeys` (flows downward to `routing` and `proxy`). `proxy` explicitly sets the outbound `X-Request-Id` header from context in the `ReverseProxy` `Rewrite` hook — this keeps context the single source of truth and avoids forwarding an unset/attacker-controlled header verbatim without the gateway's generated value.

**Upstream in the log line.** The logging middleware is outermost and cannot see a downward-only context value written by `proxy`. Instead the `observability` response recorder (which already wraps `ResponseWriter` to capture status) exposes `RecordUpstream(string)`; `proxy` type-asserts the writer to the consumer-defined structural interface `interface{ RecordUpstream(string) }` and reports the matched host. Same object the outer middleware holds → visible after `ServeHTTP`. No shared type, no cross-slice import.

**Rejected alternatives.** Web framework (chi/gin/echo) — VETO, stdlib covers routing+proxy. Separate upstream slice — VETO, single static target. `shared/middleware` chaining type — deferred to first real multi-middleware need. JSON config to avoid the yaml dep — rejected, architecture mandates YAML.

## Implementation Steps

Ordered so each step compiles/tests before the next.

**1. Module + config (`internal/platform/config/config.go`).**
Add dependency `gopkg.in/yaml.v3`. Durations are parsed from strings (yaml.v3 does not decode `time.Duration` from `"5s"` natively): decode into a raw struct with string duration fields, then `time.ParseDuration` into the typed `Config`.
```go
package config

type Route struct {
    Method     string `yaml:"method"`
    PathPrefix string `yaml:"path_prefix"`
    Upstream   string `yaml:"upstream"`
}

type Config struct {
    ListenAddr             string        // yaml: listen_addr,             default ":8080"
    ShutdownDrainTimeout   time.Duration // yaml: shutdown_drain_timeout,  default 5s
    MaxRequestBodyBytes    int64         // yaml: max_request_body_bytes,   default 1048576 (1 MiB)
    UpstreamRequestTimeout time.Duration // yaml: upstream_request_timeout, default 15s
    Routes                 []Route       // yaml: routes
}

// Load reads path (YAML), applies defaults for zero values, then applies
// env overrides, then validates. Returns error if any route has empty
// Method/PathPrefix/Upstream or an unparseable Upstream URL.
func Load(path string) (Config, error)
```
Env overrides (string → typed, applied after YAML): `GATEWAY_LISTEN_ADDR`, `GATEWAY_SHUTDOWN_DRAIN_TIMEOUT`, `GATEWAY_MAX_REQUEST_BODY_BYTES`, `GATEWAY_UPSTREAM_REQUEST_TIMEOUT`. (Routes are file-only.)
Validation: reject empty route fields and `url.Parse` failure on `Upstream`. Test: defaults applied, env overrides win over file, duration parsing, validation rejects bad route.

**2. Logger factory (`internal/platform/logging/logging.go`).**
```go
package logging
// New returns a JSON slog.Logger writing to os.Stdout at LevelInfo.
func New() *slog.Logger
```

**3. Shared error envelope (`internal/shared/httpx/httpx.go`).**
```go
package httpx
// WriteError writes status and the JSON body {"error":code,"message":msg,"request_id":requestID}
// with Content-Type application/json.
func WriteError(w http.ResponseWriter, status int, code, msg, requestID string)
```
Test: body shape + status + content-type for each code.

**4. Shared context key (`internal/shared/ctxkeys/ctxkeys.go`).**
```go
package ctxkeys
type ctxKey int
const requestIDKey ctxKey = iota
func WithRequestID(ctx context.Context, id string) context.Context
func RequestID(ctx context.Context) string // "" if absent
```

**5. Proxy slice (`internal/proxy/proxy.go`).**
```go
package proxy

type Config struct {
    MaxRequestBodyBytes int64
    UpstreamTimeout     time.Duration
}

// New returns an http.Handler that reverse-proxies to target under cfg.
func New(target *url.URL, cfg Config) http.Handler
```
Handler behavior, in order:
  a. `reqID := ctxkeys.RequestID(r.Context())`.
  b. If `w` satisfies `interface{ RecordUpstream(string) }`, call `RecordUpstream(target.Host)`.
  c. Body cap: `if r.ContentLength > cfg.MaxRequestBodyBytes { httpx.WriteError(w, 413, "request_entity_too_large", ..., reqID); return }`. Then `r.Body = http.MaxBytesReader(w, r.Body, cfg.MaxRequestBodyBytes)`.
  d. Deadline: `ctx, cancel := context.WithTimeout(r.Context(), cfg.UpstreamTimeout); defer cancel(); r = r.WithContext(ctx)`.
  e. Build/reuse a package-level `*httputil.ReverseProxy` (constructed per-`New` bound to `target`): set `Rewrite` to set scheme/host/path to target and `pr.Out.Header.Set("X-Request-Id", reqID)`; set `ErrorHandler`:
```go
func(w http.ResponseWriter, r *http.Request, err error) {
    id := ctxkeys.RequestID(r.Context())
    if errors.Is(err, context.DeadlineExceeded) {
        httpx.WriteError(w, http.StatusGatewayTimeout, "gateway_timeout", "upstream did not respond in time", id)
        return
    }
    httpx.WriteError(w, http.StatusBadGateway, "bad_gateway", "upstream unreachable", id)
}
```
Test (table-driven, `httptest.Server` upstreams): success passthrough; slow upstream + short timeout → 504; target pointing at a closed port → 502; oversized ContentLength → 413; `X-Request-Id` present on the upstream-received request.

**6. Routing slice (`internal/routing/routing.go`).**
```go
package routing

type Route struct {
    Method     string
    PathPrefix string
    Handler    http.Handler
}

// New returns an http.Handler that linearly matches (exact Method +
// strings.HasPrefix(path, PathPrefix)); first match delegates to Handler;
// no match writes a 404 envelope.
func New(routes []Route) http.Handler
```
ServeHTTP no-match branch: `httpx.WriteError(w, 404, "not_found", "no route matches request", ctxkeys.RequestID(r.Context()))`.
Test: match delegates; method mismatch on an existing prefix → 404 (not 405); unknown path → 404; 404 body carries the request id from context.

**7. Observability slice (`internal/observability/observability.go`).**
```go
package observability

// Middleware assigns/propagates X-Request-Id and logs one structured line per request.
func Middleware(logger *slog.Logger) func(http.Handler) http.Handler
```
Inner handler:
  a. `id := r.Header.Get("X-Request-Id"); if id == "" { id = newID() }` (`newID` = `crypto/rand` hex, unexported).
  b. `r = r.WithContext(ctxkeys.WithRequestID(r.Context(), id))`.
  c. `w.Header().Set("X-Request-Id", id)`.
  d. `rec := &recorder{ResponseWriter: w, status: http.StatusOK}` where `recorder` captures status via `WriteHeader` and implements `RecordUpstream(string)`.
  e. `start := time.Now(); next.ServeHTTP(rec, r)`.
  f. `logger.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "latency", time.Since(start), "upstream", rec.upstream, "request_id", id)`.
Test: generates an id when header absent; propagates the incoming id when present; log line contains all six fields; upstream field populated when downstream calls `RecordUpstream`.

**8. Healthcheck slice (`internal/healthcheck/healthcheck.go`).**
```go
package healthcheck
// Handler returns 200 with {"status":"ok"} for liveness.
func Handler() http.Handler
```

**9. HTTP server platform (`internal/platform/httpserver/httpserver.go`).**
```go
package httpserver
// Run starts an http.Server on addr with handler and blocks until ctx is
// cancelled, then calls Shutdown with a drainTimeout deadline.
func Run(ctx context.Context, addr string, handler http.Handler, drainTimeout time.Duration) error
```
Behavior: build `&http.Server{Addr: addr, Handler: handler}`; run `ListenAndServe` in a goroutine (surface a non-`ErrServerClosed` bind error); on `<-ctx.Done()`, `shutdownCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)`, `srv.Shutdown(shutdownCtx)`. Test: in-flight request completes across shutdown; new connections rejected after signal.

**10. Composition root (`cmd/gateway/main.go`).**
```go
cfg, err := config.Load(configPath)          // configPath from flag/env, default configs/gateway.yaml
logger := logging.New()
var routes []routing.Route
for _, r := range cfg.Routes {
    u, _ := url.Parse(r.Upstream)             // already validated in Load
    h := proxy.New(u, proxy.Config{cfg.MaxRequestBodyBytes, cfg.UpstreamRequestTimeout})
    routes = append(routes, routing.Route{Method: r.Method, PathPrefix: r.PathPrefix, Handler: h})
}
router := routing.New(routes)
mux := http.NewServeMux()
mux.Handle("/healthz", healthcheck.Handler())
mux.Handle("/", router)
handler := observability.Middleware(logger)(mux)
ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
defer stop()
if err := httpserver.Run(ctx, cfg.ListenAddr, handler, cfg.ShutdownDrainTimeout); err != nil { logger.Error(...); os.Exit(1) }
```

**11. Mock upstream dev tool (`cmd/mockupstream/main.go`).**
Runnable server (default `:9000`, `-addr` flag). Echoes the received `X-Request-Id` back in a response header and body. Supports a latency knob: `GET|POST /` with optional `?delay=<duration>` → sleeps `delay` before responding, so a `delay` greater than `upstream_request_timeout` exercises the 504 path. No route on an unreachable target is needed for 502 (point at a closed port per brief §4).

**12. Example config (`configs/gateway.example.yaml`).**
```yaml
listen_addr: ":8080"
shutdown_drain_timeout: "5s"
max_request_body_bytes: 1048576
upstream_request_timeout: "15s"
routes:
  - method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
```

**13. Integration test (`test/integration/gateway_test.go`, `//go:build integration`).**
Real gateway server (`httptest.Server` or bound port) with `httptest.Server` fake upstreams. Cases: 200 success passthrough; 404 unknown path; 404 method mismatch; 413 oversized body; 502 upstream at closed port; 504 slow upstream vs short timeout; `X-Request-Id` generated when absent and propagated when present (assert on upstream-received header + error body); shutdown drains an in-flight request.

**14. README.md.** Two-process local run (brief §4): terminal 1 `go run ./cmd/mockupstream`, terminal 2 `cp configs/gateway.example.yaml configs/gateway.yaml && go run ./cmd/gateway`, plus example `curl`s for each of the five outcomes.

## Files / Areas Touched

Created:
- `go.mod`, `go.sum`
- `cmd/gateway/main.go`
- `cmd/mockupstream/main.go`
- `internal/platform/config/config.go`, `config_test.go`
- `internal/platform/logging/logging.go`
- `internal/platform/httpserver/httpserver.go`, `httpserver_test.go`
- `internal/shared/httpx/httpx.go`, `httpx_test.go`
- `internal/shared/ctxkeys/ctxkeys.go`
- `internal/routing/routing.go`, `routing_test.go`
- `internal/proxy/proxy.go`, `proxy_test.go`
- `internal/observability/observability.go`, `observability_test.go`
- `internal/healthcheck/healthcheck.go`, `healthcheck_test.go`
- `configs/gateway.example.yaml`
- `test/integration/gateway_test.go`
- `README.md`

## Validation

- `gofmt -l .` — must list zero files.
- `go build ./...`
- `go test ./...` — all unit tests.
- `go test -race ./...` — mandatory; `observability` recorder + `httpserver` shutdown touch concurrent state.
- `go test -tags=integration ./test/integration/...` — four failure classes + success + request-id + drain.
- Manual two-process smoke (README): success `curl`, unknown route (404), oversized body via `--data-binary @bigfile` (413), upstream pointed at a closed port (502), `?delay=` beyond `upstream_request_timeout` (504), `SIGTERM` mid-request drains cleanly.

`golangci-lint run ./...` is a placeholder in `commands.md` (no `.golangci.yml` yet); not gating this sprint.

## Risks

- **Concurrency:** the `observability` `recorder` is written (status/upstream) by the handler goroutine and read after `ServeHTTP` on the same goroutine — no sharing, but `-race` must confirm. `httpserver` shutdown coordinates the serve goroutine and the signal path; verify no leaked goroutine / premature close.
- **Body-cap semantics:** `ContentLength == -1` (chunked) bypasses the fast 413 gate; the `MaxBytesReader` safety net then surfaces mid-proxy. Confirm that path returns a sane error (not a partial 200) — acceptable for this slice, but tested.
- **502/504 disambiguation:** relies on `errors.Is(err, context.DeadlineExceeded)` surfacing through `ReverseProxy.ErrorHandler`. A transport that wraps the deadline error differently would misclassify; integration test guards this exact boundary.
- **Config backward-compatibility:** none — first config schema. Duration-as-string parsing is the main footgun; unit-tested.
- **`X-Request-Id` trust:** the incoming header is echoed/forwarded; acceptable now (no auth surface yet). Revisit when auth lands.

## Rollback / Rework Notes

Entirely additive to an empty repo — reverting is deleting the sprint's commit(s); nothing pre-existing is mutated, so revert is safe and total. No feature flag needed (there is no prior behavior to guard). If a specific slice misbehaves post-merge, it can be neutralized in isolation at the composition root: drop the `observability` wrapper (logging/correlation off), or replace `routing.New(routes)` with a stub — no other slice depends on their internals. A rejected/reworked version of this plan is logged to `output/rejections.md` for the next planning pass.

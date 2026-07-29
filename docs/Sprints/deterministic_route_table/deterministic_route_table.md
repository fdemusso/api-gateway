### Pre-Computation Analysis

Codebase is small and `graphify-out/` does not exist, so slices were read directly from `internal/`.

a) **Relevant existing slices/packages:**
- `internal/routing` (`routing.go`, `routing_test.go`) — current matcher: linear scan, `r.Method == route.Method && strings.HasPrefix(r.URL.Path, route.PathPrefix)`, first-match-wins in slice order, 404 envelope on no match. This is exactly the "raw `HasPrefix`, order-dependent" model the brief forbids (rules §1 matching, §2 precedence).
- `internal/platform/config` (`config.go`, `config_test.go`) — owns the YAML-bound `config.Route{Method, PathPrefix, Upstream}` DTO and the fail-fast `validate()` at load. Current route validation is shallow: non-empty `method`/`path_prefix`/`upstream` + a `url.Parse` that almost never errors. No `name`, no method whitelist, no canonicity, no duplicate detection.
- `cmd/gateway/main.go` — composition root. Maps `config.Route` → `routing.Route` (parsing `upstream` into `*url.URL`, wrapping each in `proxy.New`), builds `routing.New(routes)`, mounts `/healthz` and `/` on a `ServeMux`, wraps in observability middleware.
- `configs/gateway.example.yaml` — single route `GET /` → `http://localhost:9000`.

Untouched (confirmed no impact): `internal/proxy`, `internal/observability`, `internal/healthcheck` (mounted on `/healthz`, outside the route table), `internal/platform/httpserver`, `internal/platform/logging`, `internal/shared/httpx`, `internal/shared/ctxkeys`.

b) **Boundaries affected:**
- `internal/platform/config` — extend `config.Route` (+`Name`) and `validate()` (whitelist, canonicity, duplicates, stronger upstream URL). Fail-fast at startup.
- `internal/routing` — replace the match algorithm with segment-boundary-aware matching + longest-`path_prefix` precedence.
- `internal/shared` — **no change.** `internal/platform` (other than config) — no change.

c) **Downstream impact:**
- `cmd/gateway/main.go`: `routing.New(routes)` signature is unchanged (still `[]routing.Route → http.Handler`), so wiring is unchanged. `config.Route` gains `Name`, which `main` maps through but the proxy path does not require — no functional change to main.
- `configs/gateway.example.yaml` + `config_test.go`'s inline `validYAML` fixtures now fail the stricter validation (missing `name`) and must add a `name` field. This is the only contract ripple; `/` remains a canonical prefix so the existing single-route topology stays valid once `name` is added.
- `routing_test.go` fixtures use the non-canonical prefix `"/api/"` (trailing slash). Under segment-aware matching `"/api/"` no longer matches `"/api/things"`. Tests must be updated to canonical prefixes (`"/api"`).

### VETO Audit

Evaluated against `ponytail_arch.md`:

- **Cross-slice imports (VSA §2):** ZERO introduced. `routing` imports only `shared/httpx` + `shared/ctxkeys` (as today). `config` imports only stdlib + `yaml`. No `internal/<slice>` imports another. PASS.
- **No new slice:** The brief's `internal/upstream` registry is explicitly out of scope (no multi-upstream, no discovery). Upstream stays a field on the route, not a slice. No slice created. PASS (YAGNI).
- **`shared` second-duplication bar (§4):** No `shared` addition. PASS.
- **Platform purity (§3) — the one real tension:** the enriched route-table validation (method whitelist, canonicity, duplicate semantics) is routing-domain-ish, and `config` lives under `internal/platform`. Ruling: **keep validation in `config`, not a new `routing.Validate`.** Justification: (1) `config` already owns the `Route` DTO and its fail-fast validation from the `minimal_proxy_gateway` sprint — this consolidates one startup validation site rather than scattering it; (2) the genuinely routing-*domain* logic — the selection algorithm (segment-aware match + longest-prefix precedence) — lives in `internal/routing`, where it belongs. `config` validates config *integrity* (its job); `routing` owns *behavior*. Splitting validation across two packages to satisfy a literal reading of purity would add a second validation site + an exported `routing.Validate` + main rewiring for negative architectural value. Conscious, documented bend, not a violation.
- **Stdlib-first (§5):** no new dependency. `strings`, `sort`, `net/url` (all already imported). PASS.
- **Storage escalation (§6):** route table is in-memory, resolved once at startup, no runtime mutation. No Redis/DB. PASS.

No violation requiring plan adjustment. Fits ONE sprint / ONE PR (no sequential interface landing, single boundary pair `config`+`routing`). No `ROADMAP.md` needed.

---

## Objective
Turn the gateway from a single-happy-route demo into a real, multi-route gateway whose route selection is **deterministic**: given a non-trivial route table, the same request always resolves to the same route (longest matching `path_prefix` wins, segment-boundary-aware), and an ambiguous or malformed table makes the process **refuse to start**. This is the right next slice because every later policy (auth, rate limiting) assumes upstream selection is already correct and order-independent.

## User / Problem Statement
The gateway operator configures several routes toward several upstreams with one gateway. Today, with the raw-`HasPrefix` first-match matcher, `/api/users/42` could resolve to `/api` instead of `/api/users` purely by YAML ordering, `/apikey` could wrongly match prefix `/api`, and a duplicate/ambiguous table would start silently and route non-deterministically. Failure mode prevented: **order-dependent, ambiguous, or string-grazing routing**, and **silent startup on a broken route table**.

## Scope
- Add `name` to the route config entity.
- Fail-fast startup validation of the route table as an atomic unit, with error messages naming the offending route and field:
  - `name` required + unique across routes.
  - `method` required + member of a **closed** HTTP-method whitelist (`GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS`).
  - `path_prefix` required + **canonical**: starts with `/`, does not end with `/` except the root `/`, contains no `//`.
  - `upstream` required + valid absolute URL (scheme `http`/`https`, non-empty host).
  - No two routes share the same `(method, path_prefix)` pair (exact duplicate).
- Replace the routing matcher with:
  - **Segment-boundary-aware** matching: `path == prefix` OR `path` starts with `prefix + "/"` (root prefix `/` matches any path). Never raw `HasPrefix`.
  - **Longest-`path_prefix` precedence** among all routes matching the same request, independent of YAML order.
- Preserve the established failure contract unchanged: `404` on no match, and `413`/`502`/`504`, request ID, JSON error body, timeout, graceful shutdown as-is.
- Update `configs/gateway.example.yaml` and test fixtures to the new (canonical, named, multi-route) shape.

## Non-Goals
Everything the brief discarded stays out (each already excluded, not deferred to a future roadmap sprint):
- Host / header / query / regex / weighted routing; exact-vs-prefix as distinct types.
- Multi-upstream per route, load balancing, service discovery, an `internal/upstream` registry slice.
- Auth, API keys, rate limiting, retries/circuit breaker, caching, readiness endpoint.
- Dynamic config reload / admin API / plugin system.
- Explicit configurable `priority` field (precedence is derived solely from `path_prefix` length).
- Equal-length tie-break logic (mathematically impossible with real prefixes — equal length + real overlap ⇒ identical strings ⇒ already caught by the exact `(method, path_prefix)` duplicate check).
- Advanced router data structures (trie/radix) — linear scan over a validated, sorted list is sufficient at this route volume.

## Impacted Slices
- `internal/platform/config` — modified (`Route` gains `Name`; `validate` enriched). No `shared` touch.
- `internal/routing` — modified (matcher rewritten: segment-aware + longest-prefix precedence).
- `cmd/gateway/main.go` — unchanged behavior; maps the new `Name` field through (no code change strictly required — `main` already iterates `cfg.Routes`).
- `configs/gateway.example.yaml`, `internal/platform/config/config_test.go`, `internal/routing/routing_test.go` — fixtures/tests updated.
- **No** `internal/shared` or other `internal/platform` change.

## Design Notes
- **Why precedence via sort, not a trie:** the brief and `ponytail_arch.md` §5 both reject advanced structures at this volume. Sort the route slice once at `routing.New` construction by `len(PathPrefix)` descending (stable sort), then linear first-match yields the longest matching prefix. YAML order becomes irrelevant. Because `config` guarantees no duplicate `(method, path_prefix)`, first-match-after-sort is unambiguous.
- **Why canonicity is validated (not normalized):** normalizing silently would hide operator mistakes and reintroduce multiple equivalent representations. The brief mandates rejection, and canonical prefixes make both duplicate detection and the `prefix + "/"` match rule reliable. Root `/` is the sole legal trailing-slash form.
- **Why validation stays in `config`:** see VETO Audit. One fail-fast startup gate; routing behavior stays in the routing slice.
- **Why no new dependency:** stdlib `strings` (`HasPrefix`, `HasSuffix`, `Contains`), `sort.SliceStable`, and `net/url` cover everything. Stdlib-first veto respected.
- **Method matching is exact and case-sensitive** against canonical uppercase methods; the whitelist stores uppercase, and `http.Request.Method` is already canonical uppercase for these verbs.

## Implementation Steps

1. **`internal/platform/config/config.go` — extend the DTO.** Add to `config.Route`:
   ```go
   Name string `yaml:"name"`
   ```
   (Keep `Method`/`PathPrefix`/`Upstream` and their existing yaml keys — do **not** rename `upstream`; the brief's `upstream_base_url` maps to the existing `upstream` key, and a gratuitous rename is churn with no functional gain.)

2. **`internal/platform/config/config.go` — method whitelist.** Add a package-level closed set:
   ```go
   var allowedMethods = map[string]struct{}{
       http.MethodGet: {}, http.MethodPost: {}, http.MethodPut: {},
       http.MethodPatch: {}, http.MethodDelete: {}, http.MethodHead: {},
       http.MethodOptions: {},
   }
   ```
   (adds `net/http` import to config.)

3. **`internal/platform/config/config.go` — rewrite `validate`.** Keep the existing non-route checks; replace the route loop. Per route, in order, error with a message naming the route (prefer `name`, fall back to index if `name` is empty) and the field:
   - `name` empty → `config: route %d: name is required`.
   - `name` seen before → `config: duplicate route name %q`.
   - `method` empty → `config: route %q: method is required`.
   - `method` not in `allowedMethods` → `config: route %q: unsupported method %q`.
   - `path_prefix` empty → `config: route %q: path_prefix is required`.
   - `path_prefix` not canonical → one of: `must start with "/"`, `must not end with "/"` (when `!= "/"`), `must not contain "//"`. Implement a helper:
     ```go
     func validatePrefix(p string) error {
         if !strings.HasPrefix(p, "/") { return errors.New(`must start with "/"`) }
         if p != "/" && strings.HasSuffix(p, "/") { return errors.New(`must not end with "/"`) }
         if strings.Contains(p, "//") { return errors.New(`must not contain "//"`) }
         return nil
     }
     ```
   - `upstream` empty → `config: route %q: upstream is required`.
   - `upstream` invalid → parse and require scheme + host:
     ```go
     u, err := url.Parse(r.Upstream)
     if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
         return fmt.Errorf("config: route %q: invalid upstream URL %q", key, r.Upstream)
     }
     ```
   - `(method, path_prefix)` pair seen before → `config: duplicate route: method %s prefix %q`.
   Use two maps for dedup: `seenNames map[string]struct{}` and `seenPairs map[string]struct{}` keyed `r.Method + " " + r.PathPrefix`. Keep the existing "at least one route" check.

4. **`internal/routing/routing.go` — rewrite the matcher.** Keep the `Route{Method, PathPrefix, Handler}` type and the `New(routes []Route) http.Handler` signature. Inside `New`, sort a copy by descending prefix length once, then match segment-aware:
   ```go
   func New(routes []Route) http.Handler {
       sorted := make([]Route, len(routes))
       copy(sorted, routes)
       sort.SliceStable(sorted, func(i, j int) bool {
           return len(sorted[i].PathPrefix) > len(sorted[j].PathPrefix)
       })
       return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
           for _, route := range sorted {
               if r.Method == route.Method && prefixMatches(route.PathPrefix, r.URL.Path) {
                   route.Handler.ServeHTTP(w, r)
                   return
               }
           }
           httpx.WriteError(w, http.StatusNotFound, "not_found", "no route matches request", ctxkeys.RequestID(r.Context()))
       })
   }

   func prefixMatches(prefix, path string) bool {
       if prefix == "/" { return true }
       return path == prefix || strings.HasPrefix(path, prefix+"/")
   }
   ```
   Add `sort` to imports; keep `strings`. Sorting a copy avoids mutating the caller's slice.

5. **`cmd/gateway/main.go`** — no code change required (already loops `cfg.Routes`; `Name` is carried in config only). Confirm it still compiles; do not add fields to the `routing.Route` construction.

6. **`configs/gateway.example.yaml`** — replace with a multi-route, named, canonical example that demonstrates precedence, e.g. routes `api-root GET /api`, `api-users GET /api/users`, `api-admin GET /api/admin` toward distinct upstreams (or the same, for the example). Ensure every route has `name`, and prefixes are canonical (no trailing slash except a deliberate root example if kept).

7. **`internal/platform/config/config_test.go`** — add `name` to the inline `validYAML` / other fixtures so existing tests pass, and add table cases for each new rejection: missing/duplicate `name`, non-whitelist `method`, each canonicity violation (`api` no leading slash, `/api/` trailing slash, `/api//x` double slash), empty/invalid `upstream` (`ftp://x`, `http://` no host), duplicate `(method, path_prefix)`.

8. **`internal/routing/routing_test.go`** — change fixtures from `"/api/"` to canonical `"/api"`; add tests for the brief's minimal validation scenario: with routes `/api`, `/api/users`, `/api/admin` (all `GET`) — `GET /api/users/42` → `/api/users` handler; `GET /api/admin/settings` → `/api/admin`; `GET /api/health` → `/api`; segment boundary: `GET /apikey` with only `/api` present → 404; `POST /api/users` with only `GET /api/users` present → 404; assert precedence holds regardless of input slice order.

## Files / Areas Touched
- `internal/platform/config/config.go` (modify)
- `internal/platform/config/config_test.go` (modify)
- `internal/routing/routing.go` (modify)
- `internal/routing/routing_test.go` (modify)
- `configs/gateway.example.yaml` (modify)
- `cmd/gateway/main.go` (verify only; no change expected)

## Validation
- `go test ./internal/routing/... ./internal/platform/config/...` — targeted unit tests for the two changed packages.
- `go test ./...` — full unit suite (catches main/wiring regressions).
- `go test -race ./...` — mandatory; sort mutates only a local copy but run the race detector per `architecture.md` §7.
- `gofmt -l -w .` — must list no files after formatting.
- `go build ./cmd/gateway` — confirm the composition root still compiles.
- `go test -tags=integration ./test/integration/...` — if integration fixtures reference the route table, update and re-run.

## Risks
- **Config backward-compatibility (breaking):** stricter validation rejects previously-accepted configs that lack `name` or use non-canonical prefixes. The shipped `gateway.example.yaml` and all test fixtures must be updated in the same PR or startup fails. Mitigated by updating them in steps 6–8.
- **Existing routing tests break** on the `"/api/"` → `"/api"` semantic change — expected and handled in step 8; not a regression.
- **Precedence correctness:** longest-prefix-wins relies on the `(method, path_prefix)` duplicate check in `config`; if validation is bypassed (routes built directly in tests), ambiguous equal-length prefixes are undefined — acceptable because production always flows through `config.Load`.
- **No concurrency hazard:** route table is immutable after startup; `sort` operates on a construction-time copy. No shared mutable state introduced.
- **Performance:** linear scan over a sorted slice per request — O(n) in route count, negligible at this volume; no hot-path structure needed (brief + arch agree).

## Rollback / Rework Notes
Additive-and-modify within two packages, no schema migration, no persistent state — safe to revert by reverting the PR commit. The change is not feature-flagged (the brief mandates fail-fast, so a "lenient mode" flag would contradict the spec and is intentionally omitted). If reverted, the prior raw-`HasPrefix` matcher and shallow validation return, and configs written for the strict validator (with `name`) remain loadable by the old code (extra `name` key is ignored). If this plan is rejected downstream, the reason is logged to `output/rejections.md` for the next planning pass.

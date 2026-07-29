# Execution Log — deterministic_route_table

Branch: `feature/deterministic-route-table` (from `feature/minimal-proxy-gateway`; no `main` branch exists in this repo).

## Validation

`go test ./internal/routing/... ./internal/platform/config/...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/routing	0.260s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	0.595s
```

`go test ./...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck
ok  	github.com/flaviodemusso/api-gateway/internal/observability
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver
ok  	github.com/flaviodemusso/api-gateway/internal/proxy
ok  	github.com/flaviodemusso/api-gateway/internal/routing
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx
```

`go test -race ./...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck
ok  	github.com/flaviodemusso/api-gateway/internal/observability
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config	1.430s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver
ok  	github.com/flaviodemusso/api-gateway/internal/proxy	2.013s
ok  	github.com/flaviodemusso/api-gateway/internal/routing	2.417s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx
```

`gofmt -l -w .` — no files listed (clean).

`go build ./cmd/gateway` — success, no output.

`go test -tags=integration ./test/integration/...`
```
ok  	github.com/flaviodemusso/api-gateway/test/integration	1.084s
```
(9/9 tests pass; fixtures using `/api/` only exercise negative-match paths, unaffected by segment-boundary matching — no fixture changes required.)

`graphify update . --force` — 312 nodes, 417 edges, 34 communities. Synced.

## Rework (against review_report.md, verdict REWORK_CODE)

Fixed:
- Finding 1 (blocking): `internal/platform/config/config.go:196` — `u.Host == ""` → `u.Hostname() == ""`. Added regression case `upstream host-less with port` (`http://:9000`) to `TestLoad_ValidationRejectsBadRoute`.
- Finding 2: `test/integration/gateway_test.go` — stale `"/api/"` fixtures → canonical `"/api"` in `TestGateway_UnknownPathReturns404` and `TestGateway_MethodMismatchReturns404`; the latter now genuinely exercises method-mismatch-on-a-matching-path.
- Finding 3: `internal/platform/config/config.go` — collapsed 3 redundant empty-field guards (`method`/`path_prefix`/`upstream`), rejection behavior unchanged (subsumed by whitelist/`validatePrefix`/URL checks).
- Finding 4: `internal/routing/routing.go` — `prefix+"/"` precomputed once per route in `New()` (compiled into a local `compiledRoute`), no longer reallocated per request in `prefixMatches`.
- Finding 5: `test/integration/gateway_test.go` — added `TestGateway_ConfigRoutesComposeWithRoutingPrecedence`, composing `config.Load` output into `routing.New` and asserting longest-prefix precedence across a 3-route table.

`go build ./... && gofmt -l . && go vet ./...`
```
(no output — clean)
```

`go test -count=1 ./...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck        0.735s
ok  	github.com/flaviodemusso/api-gateway/internal/observability      1.173s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config    1.711s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver 2.150s
ok  	github.com/flaviodemusso/api-gateway/internal/proxy              2.573s
ok  	github.com/flaviodemusso/api-gateway/internal/routing            3.077s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx       3.602s
```

`go test -race -count=1 ./...`
```
ok  	github.com/flaviodemusso/api-gateway/internal/healthcheck        1.913s
ok  	github.com/flaviodemusso/api-gateway/internal/observability      1.423s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/config    2.444s
ok  	github.com/flaviodemusso/api-gateway/internal/platform/httpserver 3.078s
ok  	github.com/flaviodemusso/api-gateway/internal/proxy              3.594s
ok  	github.com/flaviodemusso/api-gateway/internal/routing            4.064s
ok  	github.com/flaviodemusso/api-gateway/internal/shared/httpx       4.521s
```

`go test -tags=integration -count=1 ./test/integration/...`
```
--- PASS: TestGateway_SuccessPassthrough (0.00s)
--- PASS: TestGateway_RequestIDPropagatedWhenPresent (0.00s)
--- PASS: TestGateway_UnknownPathReturns404 (0.00s)
--- PASS: TestGateway_MethodMismatchReturns404 (0.00s)
--- PASS: TestGateway_OversizedBodyReturns413 (0.00s)
--- PASS: TestGateway_UnreachableUpstreamReturns502 (0.00s)
--- PASS: TestGateway_SlowUpstreamReturns504 (0.50s)
--- PASS: TestGateway_ShutdownDrainsInFlightRequest (0.07s)
--- PASS: TestGateway_Healthz (0.00s)
--- PASS: TestGateway_ConfigRoutesComposeWithRoutingPrecedence (0.00s)
PASS
ok  	github.com/flaviodemusso/api-gateway/test/integration	0.987s
```

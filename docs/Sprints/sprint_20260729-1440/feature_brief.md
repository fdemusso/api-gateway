# 1. Feature Definition and Core Value
Without baseline request observability, diagnosing matching failures, upstream timeouts, network dropouts, or request payload rejections in the API gateway is opaque and slow.
The **Request Observability Baseline** slice equips the gateway with end-to-end request correlation, structured JSON logging, explicit outcome classification, and an isolated Prometheus-compatible `/metrics` telemetry endpoint powered by a zero-dependency in-memory registry. This provides indispensable visibility into request lifecycle and failure modes without introducing heavy external SDKs or modifying the core routing configuration schema.

# 2. Domain Boundaries and Business Rules
- **Observability Domain Boundaries:**
  - Operates purely as a telemetry collector and correlation layer around proxy requests and responses.
  - MUST NOT alter routing rules, modify gateway config schemas (e.g. no `route_name` fields), or manipulate downstream proxy execution.
  - Exposes operational metrics exclusively on a separate management HTTP server (`:9090`), avoiding any coupling or routing conflicts with the public gateway listener (`:8080`).
- **Business Rules:**
  - **Correlation:** An `X-Request-Id` MUST exist by the time a request enters the proxy pipeline. If absent in the inbound client request, the gateway MUST generate a 16-byte hex ID upon ingestion. This ID MUST be injected into the request context, propagated downstream, logged, and returned in HTTP response headers.
  - **Structured Logging:** Exactly one JSON log line MUST be emitted per request completion, containing method, path, matched route prefix, status, latency, upstream target host, correlation request ID, and explicit outcome category.
  - **Outcome Classification:** Requests MUST be classified into one of five explicit outcome categories: `success`, `no_route_match`, `request_body_too_large`, `upstream_unreachable`, or `upstream_timeout`.
  - **Metrics Telemetry:** The gateway MUST maintain in-memory counters for total requests (`requests_total`) and total latency seconds (`request_duration_seconds_total`), labeled by `route`, `upstream`, and `outcome`.

# 3. Primary Requirements (User Stories)
* AS AN API Gateway Operator I WANT every HTTP request to carry and propagate a correlation `X-Request-Id` SO THAT I can trace requests across system logs end-to-end.
* AS AN API Gateway Operator I WANT structured JSON logs generated for every completed request with latency, status, matched route prefix, upstream host, and explicit failure outcome SO THAT I can rapidly diagnose runtime issues and errors.
* AS AN API Gateway Operator I WANT a Prometheus-compatible `/metrics` endpoint exposed on a dedicated management port (`:9090`) SO THAT operational metrics can be safely scraped without exposing telemetry to public traffic or interfering with gateway route matching.

# 4. Secondary Requirements and Logical Constraints
- **Unmatched Route & Upstream Fallbacks:**
  - For `404 Not Found` (no route match) and `413 Payload Too Large` (body limit exceeded before routing/proxying), the `route` label/log field MUST be set to `"unmatched"`, and the `upstream` label/log field MUST be set to `"none"`.
  - For upstream failures (`502 Bad Gateway` and `504 Gateway Timeout`), the route is already matched and the targeted upstream host is known; therefore, the actual matched `route` prefix and targeted `upstream` host MUST be recorded.
- **Matched Route Prefix Integrity:** For any successfully matched request (including `502` and `504` failures where routing succeeded), the `route` label and log field MUST record the exact canonical matched path prefix as defined in configuration, without alteration or secondary normalization.
- **Metric Label Granularity:**
  - Metrics MUST be partitioned by `route` (canonical matched path prefix or `"unmatched"`), `upstream` (target host string or `"none"`), and `outcome` (`success` | `no_route_match` | `request_body_too_large` | `upstream_unreachable` | `upstream_timeout`).
  - Metric counters MUST be thread-safe for concurrent read and write access under high gateway traffic.
- **Port Isolation:** The `/metrics` endpoint MUST listen on port `:9090` (configurable via environment/config) and MUST NOT accept traffic from or proxy traffic to the public gateway port (`:8080`).
- **Zero Dependency Telemetry Format:** The `/metrics` endpoint MUST render standard Prometheus text format (`# HELP`, `# TYPE`, counter key-value pairs) using Go standard library formatting without third-party dependencies.

# 5. Out of Scope (Discarded during sparring)
- **Route Schema Changes (`route_name`):** Named routes or route identifiers were explicitly excluded to preserve YAGNI and prevent modification of the core routing configuration. Matched path prefixes are used instead.
- **Third-Party Telemetry SDKs:** Prometheus client libraries, OpenTelemetry SDKs, and Go `expvar` were discarded in favor of a lightweight, zero-dependency in-memory registry.
- **Latency Histogram Buckets:** Percentiles and histogram latency buckets were excluded. Only cumulative latency seconds sum (`request_duration_seconds_total`) is collected in this baseline slice.
- **Public Port Telemetry:** Serving `/metrics` on the main HTTP gateway listener (`:8080`) was discarded to avoid public telemetry exposure and routing wildcard collisions.
- **Distributed Tracing & Dashboards:** OpenTelemetry trace propagation, Jaeger/Zipkin exporters, Grafana dashboards, and external metrics storage are explicitly out of scope.
- **Non-Observability Features:** Authentication, rate limiting, retries, circuit breaking, caching, admin APIs, and dynamic configuration updates remain strictly excluded.

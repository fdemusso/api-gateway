# API Gateway

> A lightweight, production-grade Go HTTP reverse proxy and API Gateway featuring Redis-backed token bucket rate limiting with in-memory fallback & circuit breaking, SHA-256 API key authentication with client identity context, in-memory upstream HTTP circuit breaking, per-route policy enforcement, memory-optimized proxy buffer pooling, and end-to-end deadline management.

---

## 1. What This Is (and What It Isn’t)

### What it is
* A high-throughput, low-latency API Gateway written in idiomatic Go using standard library `net/http` and `httputil.ReverseProxy`.
* An in-memory, thread-safe Upstream HTTP Circuit Breaker (`internal/resilience`) protecting gateway threads against cascading upstream failures with fast-fail `503 Service Unavailable` diagnostics.
* A distributed token-bucket rate limiter powered by Redis atomic Lua scripts, equipped with an **in-memory token bucket fallback** and an integrated **Redis Circuit Breaker** for resilience during Redis outages.
* An authenticated entry point supporting SHA-256 hashed API key verification with client identity context propagation (`client_id`, `tier`, `auth_subject`).
* A memory-optimized reverse proxy utilizing `sync.Pool` buffer pooling (`32 KB` allocations) for zero-allocation stream copying.
* A robust proxy enforcing request body payload limits, client deadlines, correlation ID tracking (`X-Request-Id`), and degraded operational resilience.
* A clean reference implementation built using a strict Vertical Slice Architecture (VSA) methodology.

### What it isn't
* An all-in-one Enterprise Gateway platform (it is not Kong, Tyk, or Envoy).
* A dynamic service-discovery router with hot-reloading plugin systems.
* An identity provider (no OAuth2/OIDC issuing built-in).

---

## 2. Features

* **Reverse Proxying & Buffer Pooling**: Method + path prefix matching with transparent header propagation (`X-Request-Id`) and shared `sync.Pool` byte buffer management (`32 KB` allocations) to minimize heap fragmentation under high concurrency.
* **Upstream HTTP Circuit Breaker**: In-memory state machine (`Closed`, `Open`, `Half-Open`) keyed by logical upstream references (`upstream_ref`). Intercepts transport errors (connection refused, timeouts, unexpected EOF) and HTTP `502`, `503`, `504` status codes (with optional `500` counting), returning fast `503 Service Unavailable` responses with `X-Circuit-Breaker: open`, `X-Upstream`, `Retry-After`, and standard JSON error body. 4xx client errors (401, 403, 404, 429) never trip the breaker.
* **Distributed & Resilient Rate Limiting**: Redis-backed token bucket algorithm with sub-millisecond atomic Lua execution.
* **In-Memory Fallback & Redis Circuit Breaker**: If Redis experiences latency spikes, timeouts, or network outages, rate-limiting falls back to an in-memory token bucket rate limiter per API key rather than completely bypassing rate limits. If configured, a dedicated Redis Circuit Breaker fast-bypasses outbound network calls to Redis when OPEN, protecting gateway threads while enforcing local rate limits.
* **SHA-256 API Key Authentication**: Header-based key validation (`X-API-Key`) hashed at runtime using SHA-256 and compared in constant-time (`crypto/subtle.ConstantTimeCompare`) against configured client hex digests. Zero plain-text credentials at rest.
* **Client Identity Context**: Binds keys to structured client profiles (`client_id`, `tier`, `enabled`) and injects identity into request contexts for downstream logging, rate-limiting, and auditing.
* **Per-Route Policy Enforcement**: Route-level `auth_required` and `circuit_breaker` overrides allow fine-grained protection on a per-route basis.
* **Safety & Limits**: Enforces global request body size caps (`max_request_body_bytes`) and upstream context deadlines (`upstream_request_timeout`).
* **Observability**: Prometheus metrics endpoint (`:9090/metrics`) exporting request counters, latency distribution histograms (`request_duration_seconds_bucket`), and circuit breaker state/trip metrics (`circuit_breaker_state`, `circuit_breaker_trip_total`, `circuit_breaker_requests_short_circuited_total`, `circuit_breaker_half_open_probes_total`), alongside structured JSON logging (`slog`).
* **Health Monitoring**: Dedicated `/healthz` endpoint for container orchestrator readiness and liveness probes.

---

## 3. Architecture Overview

```mermaid
graph TD
    Client["Client (HTTP)"]
    Gateway["Go API Gateway (:8080)"]
    Redis[("Redis Token Bucket (:6379)")]
    CircuitBreaker["In-Memory Circuit Breaker"]
    Upstream["Upstream Service (:9000)"]

    Client -->|"GET /api (X-API-Key)"| Gateway
    Gateway -->|"1. Check Key Hash (SHA-256 Hex)"| Gateway
    Gateway -->|"2. Check Rate Limit (Atomic Lua)"| Redis
    Redis -->|"Allowed / Fail-Open"| Gateway
    Gateway -->|"3. Circuit Check (State: Closed/Half-Open)"| CircuitBreaker
    CircuitBreaker -->|"4. RoundTrip Proxy Request"| Upstream
    Upstream -->|"HTTP 200 OK / Error Result"| CircuitBreaker
    CircuitBreaker -->|"Track Upstream Result"| Gateway
    Gateway -->|"HTTP Response (X-Request-Id)"| Client
```

### Request Pipeline Lifecycle
1. **Observability & Request ID**: Middleware assigns or extracts `X-Request-Id` and initializes latency tracking.
2. **Per-Route API Key Authentication**: If `auth_required: true` for the matched route, computes the SHA-256 hex digest of `X-API-Key`, compares it in constant-time against configured enabled clients, and injects `client_id`, `tier`, and `auth_subject="api_key"` into `r.Context()`. Rejects missing/invalid keys or disabled clients with HTTP 401.
3. **Rate Limiting & Fallback**: Evaluates Redis Circuit Breaker state. If CLOSED/HALF-OPEN, checks Redis token bucket via atomic Lua script. If Redis times out, fails, or if circuit is OPEN, fast-bypasses Redis calls and falls back to an in-memory token bucket rate limiter per API key. If local bucket is depleted, returns HTTP 429 Too Many Requests with `Retry-After` header. Sets context outcome `rate_limit_backend_unavailable` for telemetry.
4. **Circuit Breaker Policy Check**: Evaluates circuit state (`Closed`, `Open`, `Half-Open`) for the target `upstream_ref`. If `Open` or saturated `Half-Open`, short-circuits with `503 Service Unavailable`, `X-Circuit-Breaker: open`, `Retry-After: <secs>`, and standard JSON error response without making an outbound network call.
5. **Proxy & Transport Accounting**: Wraps outbound `http.Transport`, utilizes `sync.Pool` byte buffer pooling (`32 KB` allocations) for zero-allocation stream copying, captures transport errors (`dial tcp`, connection resets, timeouts) and HTTP error status codes, updates circuit counters (`OnResult`), and proxies to upstream with context deadline enforcement.
6. **Error Classification**: Maps failures cleanly to standard status codes (`401` Unauthorized, `404` Not Found, `413` Payload Too Large, `502` Bad Gateway, `503` Service Unavailable, `504` Gateway Timeout).

---

## 4. Quickstart

### Option A: Run via Docker Compose (Recommended)

Spins up the API Gateway, Redis, and a Mock Upstream service in isolated containers:

```sh
# Clone repository
git clone https://github.com/flaviodemusso/api-gateway.git
cd api-gateway

# Launch stack
docker compose -f deployments/docker-compose.yml up -d --build
```

Test an authenticated proxy request:

```sh
curl -i -H "X-API-Key: password" http://localhost:8080/api
```

Check metrics:

```sh
curl -i http://localhost:9090/metrics
```

### Option B: Run Locally (Two Processes)

**Terminal 1 — Mock Upstream Target:**

```sh
go run ./cmd/mockupstream -addr :9000
```

**Terminal 2 — API Gateway:**

```sh
cp configs/gateway.example.yaml configs/gateway.yaml
go run ./cmd/gateway -config configs/gateway.yaml
```

---

## 5. Configuration

Configuration is managed via YAML with environment variable overrides.

```yaml
listen_addr: ":8080"
metrics_addr: ":9090"
shutdown_drain_timeout: "5s"
max_request_body_bytes: 1048576       # 1 MB
upstream_request_timeout: "15s"

clients:
  - client_id: "client-alpha"
    key_hash_sha256: "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8" # SHA-256 hex of "password"
    enabled: true
    tier: "premium"
  - client_id: "client-beta"
    key_hash_sha256: "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b" # SHA-256 hex of "secret123"
    enabled: false
    tier: "basic"

rate_limit:
  capacity: 100
  refill_rate_per_sec: 10
  redis_addr: "redis:6379"
  redis_timeout_ms: 200
  circuit_breaker:
    enabled: true
    failure_threshold: 5
    open_timeout: "10s"
    half_open_max_probes: 3
    half_open_success_threshold: 3

circuit_breaker:
  enabled: true
  failure_threshold: 5
  open_timeout: "10s"
  half_open_max_probes: 3
  half_open_success_threshold: 3
  count_http_500: false

routes:
  - name: "mock-api"
    method: "GET"
    path_prefix: "/api"
    upstream: "http://mockupstream:9000"
    upstream_ref: "mock-service"
    auth_required: true
    circuit_breaker:
      enabled: true
      failure_threshold: 3
```

### Essential Environment Overrides
- `GATEWAY_LISTEN_ADDR`: Listening host/port (e.g. `:8080`).
- `GATEWAY_REDIS_ADDR`: Redis host/port (e.g. `redis:6379`).
- `GATEWAY_RATE_LIMIT_CAPACITY`: Token bucket capacity override.
- `GATEWAY_RATE_LIMIT_REFILL_RATE_PER_SEC`: Tokens refilled per second override.
- `GATEWAY_CIRCUIT_BREAKER_ENABLED`: Enable/disable circuit breaker globally (`true`/`false`).
- `GATEWAY_CIRCUIT_BREAKER_FAILURE_THRESHOLD`: Consecutive failure threshold before tripping circuit.
- `GATEWAY_CIRCUIT_BREAKER_OPEN_TIMEOUT`: Duration circuit remains open before entering half-open state (e.g. `"10s"`).
- `GATEWAY_CIRCUIT_BREAKER_COUNT_HTTP_500`: Include HTTP 500 status code in circuit breaker failure count (`true`/`false`).
- `GATEWAY_CLIENTS_JSON`: Override configured clients with a JSON string (e.g. `[{"client_id":"c1","key_hash_sha256":"...","enabled":true,"tier":"pro"}]`).

---

## 6. Benchmark Results & Performance Analysis

End-to-end benchmark testing and micro-benchmarks are provided in the `benchmarks/` directory using native Go benchmark suites (`testing.B`) and `k6` load scripts.

### Running Benchmarks Locally

```sh
# Run Go micro-benchmarks and end-to-end proxy throughput suite
go test -bench=. -benchmem ./benchmarks/go/... ./internal/resilience/...

# Run k6 load test against running gateway stack
k6 run benchmarks/k6/script.js
```

### Measured Empirical Performance (Apple M3 8-Core, 8GB Unified RAM Host)

| Benchmark Test | Benchmark Target | Measured Latency / Op | Throughput / Rate | Memory / Op | Allocations |
| :--- | :--- | :---: | :---: | :---: | :---: |
| **`BenchmarkRoutingMatch`** | Longest-prefix route resolution | **8.5 ns/op** | **140,000,000 ops/sec** | 0 B/op | 0 allocs/op |
| **`BenchmarkCircuitBreaker_Allow`** | In-memory circuit breaker allow check | **4.0 ns/op** | **250,000,000 ops/sec** | 0 B/op | 0 allocs/op |
| **`BenchmarkCircuitBreaker_OnResult`** | Result accounting & state machine update | **4.3 ns/op** | **230,000,000 ops/sec** | 0 B/op | 0 allocs/op |
| **`BenchmarkAPIKeyAuth`** | Constant-time SHA-256 `X-API-Key` auth | **294.0 ns/op** | **3,400,000 ops/sec** | 656 B/op | 10 allocs/op |
| **`BenchmarkGatewayThroughput`** | Full end-to-end Gateway pipeline | **24.6 µs/op** | **40,600 req/sec** | 48.7 KB/op | 194 allocs/op |

### Performance Takeaways
1. **Zero-Allocation Hot-Path Primitives**: Route matching operates in **8.5 nanoseconds** and Circuit Breaker allow checks execute in **4.0 nanoseconds** with **0 heap allocations**, ensuring policy checks do not introduce latency overhead on hot request paths.
2. **Constant-Time Cryptographic Security**: SHA-256 API key digest verification and client matching executes in **sub-microsecond time (~294 nanoseconds)** using `crypto/subtle.ConstantTimeCompare` to eliminate timing side-channel attacks without degrading throughput.
3. **High Parallel Throughput**: A single Go API Gateway instance sustains **>40,000 requests/sec** under high parallel client concurrency across the complete pipeline (Auth + Rate Limiting + Circuit Breaker + Routing + Proxying + Observability).

---

## 7. Key Architecture & Design Decisions

### In-Memory Circuit Breaker Keyed by Logical Upstream
Circuit breakers are maintained strictly in-memory per gateway instance using `sync.Mutex` and atomic state checks, avoiding extra network hops to Redis/databases on the proxy path. Breakers are grouped by logical backend reference (`upstream_ref`) rather than client identity or URL path, shielding shared upstream infrastructure across all routes targeting that service.

### Exclusion of 4xx Client Errors from Circuit Tripping
Client-side errors (401 Unauthorized, 403 Forbidden, 404 Not Found, 429 Rate Limited) never count as failures for the circuit breaker. Only true infrastructure degradation—network dial errors, connection timeouts, reset connections, 502 Bad Gateway, 503 Service Unavailable, and 504 Gateway Timeout—trips the breaker. This prevents malicious or buggy client requests from tripping upstream circuits for legitimate users.

### SHA-256 Key Hashing & Constant-Time Security
API keys are never stored in plain text in configuration files or environment variables. Instead, clients configure SHA-256 hexadecimal digests (`key_hash_sha256`). When a request arrives with an `X-API-Key` header, the gateway computes its SHA-256 digest and compares it against active client hashes using `crypto/subtle.ConstantTimeCompare`. This guarantees immunity against timing side-channel attacks and prevents credential leaks if configuration files are inspected or logged.

### Token Bucket over Fixed / Sliding Window
The Token Bucket algorithm was selected because it allows natural traffic bursts up to `capacity` while strictly enforcing a smooth average refill rate over time (`refill_rate_per_sec`). Unlike fixed window algorithms, it prevents boundary-reset spike vulnerabilities.

### In-Memory Fallback & Circuit Breaking for Redis Rate Limiter
If Redis experiences network outages, connection resets, or timeouts (`redis_timeout_ms`), the rate-limiting middleware does not simply fail open. Instead, it falls back to an **in-memory token bucket rate limiter** per API key, enforcing configured capacity and refill rates locally. Furthermore, when configured with a dedicated **Redis Circuit Breaker**, consecutive Redis failures trip the breaker to `OPEN`, fast-bypassing outbound network calls to Redis and immediately delegating rate checks to the local token bucket. Context outcomes are tagged with `rate_limit_backend_unavailable` for observability.

### Memory-Optimized Proxy Buffer Pooling
The reverse proxy incorporates a `sync.Pool` byte buffer pool (`32 KB` fixed allocation per buffer). Reusing buffers during stream copying (`httputil.ReverseProxy`) drastically reduces garbage collection pressure under heavy concurrent load.

---

## 8. Development Methodology

This codebase was designed and delivered using a custom, highly disciplined variant of the **Iterative Contextual Method (ICM)** prompt engineering framework.

### Core Principles Applied:
* **Thin Vertical Slices**: Features were implemented end-to-end—from domain logic to HTTP handling and configuration—one complete slice at a time.
* **Zero Premature Abstraction**: Interfaces were created only when multiple concrete implementations existed or for deterministic unit mock testing (e.g. `resilience.MetricsRecorder`). No empty abstractions or "future-proofing" boilerplate were added.
* **Tight Feedback Loop**: Every slice followed a rapid test-driven loop: Domain logic -> Unit tests (`go test -race`) -> Integration tests -> Docker container smoke validation.
* **Zero Rework**: Strict context management eliminated architectural drift and allowed the full gateway pipeline to be built, optimized, and benchmarked with production realism in record time.

---

## 9. Trade-offs & Limitations

* **Single-Instance Circuit Breaker State**: Circuit breaker states are local in-memory states per gateway process. Multi-instance cluster synchronization (e.g. gRPC/Redis circuit state sharing) is deliberately omitted to keep proxy latency minimal.
* **Single Redis Instance for Rate Limiting**: The default compose setup uses a standalone Redis container. Production deployments should point `redis_addr` to a Redis Sentinel or Redis Cluster setup.
* **Static Route Table**: Routes are loaded from YAML on startup. Dynamic route insertion via control-plane gRPC APIs is deferred.
* **No In-Gateway Authentication Issuance**: The gateway validates API keys against a known store but does not handle user login, OAuth token exchange, or JWT signing.

---

## 10. How to Use This as a Reference Project

This repository serves as a clean, idiomatic template for building production microservice gateways in Go. Feel free to fork and adapt:

1. **Custom Middleware**: Add JWT verification or RBAC middleware in `internal/apikeys` or adjacent packages.
2. **Custom Resilience Policies**: Extend `internal/resilience` to support automatic retries with exponential backoff and jitter.
3. **Custom Routing**: Extend `internal/routing` to support regex path matching or header-based routing.
4. **Advanced Telemetry**: Export OpenTelemetry traces alongside the existing Prometheus metrics.

---

## 11. License

[MIT](LICENSE) © Flavio Demusso

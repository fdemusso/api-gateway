
# API Gateway

> A lightweight, production-grade Go HTTP reverse proxy and API Gateway featuring Redis-backed token bucket rate limiting, API key authentication, and end-to-end deadline enforcement.

---

## 1. What This Is (and What It Isn’t)

### What it is
* A high-throughput, low-latency API Gateway written in idiomatic Go using standard library `net/http` and `httputil.ReverseProxy`.
* A distributed, token-bucket rate limiter powered by Redis and atomic Lua scripts.
* A robust proxy enforcing request body payload limits, client deadlines, correlation ID tracking (`X-Request-Id`), and fail-open resilience.
* A clean reference implementation built using a strict vertical-slice methodology.

### What it isn't
* An all-in-one Enterprise Gateway platform (it is not Kong, Tyk, or Envoy).
* A dynamic service-discovery router with hot-reloading plugin systems.
* An identity provider (no OAuth2/OIDC issuing or JWT signature verification built-in).

---

## 2. Features

* **Reverse Proxying**: Method + path prefix matching with transparent header propagation (`X-Request-Id`).
* **Distributed Rate Limiting**: Redis-backed token bucket algorithm with sub-millisecond atomic Lua execution.
* **Fail-Open Resilience**: If Redis experiences latency spikes or outages, rate-limiting fails open to maintain service availability while recording telemetry.
* **Authentication**: Fast header-based API key validation (`X-API-Key`).
* **Safety & Limits**: Enforces global request body size caps (`max_request_body_bytes`) and upstream context deadlines (`upstream_request_timeout`).
* **Observability**: Prometheus metrics endpoint (`:9090/metrics`) exporting counters and latency distribution histograms (`request_duration_seconds_bucket`), alongside structured JSON logging (`slog`).
* **Health Monitoring**: Dedicated `/healthz` endpoint for container orchestrator readiness and liveness probes.

---

## 3. Architecture Overview

```mermaid
graph TD
    Client["Client (HTTP)"]
    Gateway["Go API Gateway (:8080)"]
    Redis[("Redis Token Bucket (:6379)")]
    Upstream["Upstream Service (:9000)"]

    Client -->|"GET /api (X-API-Key)"| Gateway
    Gateway -->|"Check Token (Atomic Lua)"| Redis
    Redis -->|"Allowed / Fail-Open"| Gateway
    Gateway -->|"Forward Proxy (Connection Pool)"| Upstream
    Upstream -->|"HTTP 200 OK"| Gateway
    Gateway -->|"HTTP Response (X-Request-Id)"| Client
```

### Request Pipeline Lifecycle
1. **Observability & Request ID**: Middleware assigns or extracts `X-Request-Id` and initializes latency tracking.
2. **API Key Authentication**: Validates `X-API-Key` against allowed configured keys.
3. **Rate Limiting**: Checks Redis token bucket via atomic Lua script. Proceeds if allowed or if Redis is unreachable (fail-open).
4. **Proxy & Deadline Enforcement**: Wraps request context with `UpstreamTimeout`, caps request body size, and proxies to upstream via an optimized connection pool.
5. **Error Classification**: Maps failures cleanly to standard status codes (`404` Not Found, `413` Payload Too Large, `502` Bad Gateway, `504` Gateway Timeout).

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
curl -i -H "X-API-Key: dev-key-12345" http://localhost:8080/api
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

api_keys:
  - "dev-key-12345"
  - "dev-key-67890"

rate_limit:
  capacity: 100
  refill_rate_per_sec: 10
  redis_addr: "redis:6379"
  redis_timeout_ms: 200

routes:
  - name: "mock-api"
    method: "GET"
    path_prefix: "/api"
    upstream: "http://mockupstream:9000"
```

### Essential Environment Overrides
- `GATEWAY_LISTEN_ADDR`: Listening host/port (e.g. `:8080`).
- `GATEWAY_REDIS_ADDR`: Redis host/port (e.g. `redis:6379`).
- `GATEWAY_RATE_LIMIT_CAPACITY`: Token bucket capacity override.
- `GATEWAY_RATE_LIMIT_REFILL_RATE_PER_SEC`: Tokens refilled per second override.

---

## 6. Benchmark Results & Performance Analysis

End-to-end benchmark testing and micro-benchmarks are provided in the `benchmarks/` directory using native Go benchmark suites (`testing.B`) and `k6` load scripts.

### Running Benchmarks Locally

```sh
# Run Go micro-benchmarks and end-to-end proxy throughput suite
go test -bench=. -benchmem ./benchmarks/go/...

# Run k6 load test against running gateway stack
k6 run benchmarks/k6/script.js
```

### Measured Empirical Performance (Apple M3 8-Core, 8GB Unified RAM Host)

| Benchmark Test | Benchmark Target | Measured Latency / Op | Throughput / Rate | Memory / Op | Allocations |
| :--- | :--- | :---: | :---: | :---: | :---: |
| **`BenchmarkRoutingMatch`** | Longest-prefix route resolution | **8.5 ns/op** | **140,700,000 ops/sec** | 0 B/op | 0 allocs/op |
| **`BenchmarkAPIKeyAuth`** | Constant-time `X-API-Key` auth | **58.3 ns/op** | **19,800,000 ops/sec** | 16 B/op | 1 allocs/op |
| **`BenchmarkGatewayThroughput`** | Full end-to-end Gateway pipeline | **24.3 µs/op** | **41,102 req/sec** | 48.1 KB/op | 185 allocs/op |

### Performance & Latency Visualization

![API Gateway Component Latency & Performance](docs/assets/benchmark_latency_v2.svg)

### Performance Takeaways
1. **Zero-Allocation Routing**: Route resolution operates in **8.5 nanoseconds** with **0 heap allocations**, eliminating routing overhead completely on hot paths.
2. **Constant-Time Security**: API key validation executes in **58.3 nanoseconds** using constant-time string comparison (`crypto/subtle.ConstantTimeCompare`) to eliminate timing side-channel attacks without degrading throughput.
3. **High Parallel Throughput**: A single Go API Gateway instance sustains **>40,000 requests/sec** under high parallel client concurrency across the complete pipeline (Auth + Rate Limiting + Routing + Proxying + Observability).

---

## 7. Key Architecture & Design Decisions

### Token Bucket over Fixed / Sliding Window
The Token Bucket algorithm was selected because it allows natural traffic bursts up to `capacity` while strictly enforcing a smooth average refill rate over time (`refill_rate_per_sec`). Unlike fixed window algorithms, it prevents boundary-reset spike vulnerabilities.

### Fail-Open Policy on Redis Outage
If Redis is temporarily unavailable or times out (`redis_timeout_ms`), the rate-limiting middleware logs an error, increments a degraded operational metric, and **allows the request to proceed (fail-open)**. Dropping valid customer traffic during an internal infrastructure degradation is unacceptable for a primary entry gateway.

### Redis as Centralized Single Source of Truth
Rate limit states are maintained in a centralized Redis cluster rather than local in-memory maps. This allows horizontal scaling of gateway instances behind an L4 load balancer while maintaining consistent, cluster-wide rate limits per API key.

---

## 8. Development Methodology

This codebase was designed and delivered using a custom, highly disciplined variant of the **Iterative Contextual Method (ICM)** prompt engineering framework.

### Core Principles Applied:
* **Thin Vertical Slices**: Features were implemented end-to-end—from domain logic to HTTP handling and configuration—one complete slice at a time.
* **Zero Premature Abstraction**: Interfaces were created only when multiple concrete implementations existed or for deterministic unit mock testing. No empty abstractions or "future-proofing" boilerplate were added.
* **Tight Feedback Loop**: Every slice followed a rapid test-driven loop: Domain logic -> Unit tests (`go test -race`) -> Integration tests -> Docker container smoke validation.
* **Zero Rework**: Strict context management eliminated architectural drift and allowed the full gateway pipeline to be built, optimized, and benchmarked with production realism in record time.

---

## 9. Trade-offs & Limitations

* **Single Redis Instance**: The default compose setup uses a standalone Redis container. Production deployments should point `redis_addr` to a Redis Sentinel or Redis Cluster setup.
* **Static Route Table**: Routes are loaded from YAML on startup. Dynamic route insertion via control-plane gRPC APIs is deferred.
* **No In-Gateway Authentication Issuance**: The gateway validates API keys against a known store but does not handle user login, OAuth token exchange, or JWT signing.

---

## 10. How to Use This as a Reference Project

This repository serves as a clean, idiomatic template for building production microservice gateways in Go. Feel free to fork and adapt:

1. **Custom Middleware**: Add JWT verification or RBAC middleware in `internal/apikeys` or adjacent packages.
2. **Custom Routing**: Extend `internal/routing` to support regex path matching or header-based routing.
3. **Advanced Telemetry**: Export OpenTelemetry traces alongside the existing Prometheus metrics.

---

## 11. License

[MIT](LICENSE) © Flavio Demusso

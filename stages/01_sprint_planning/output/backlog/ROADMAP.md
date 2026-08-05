# Roadmap: Data Plane & Control Plane Optimization

This roadmap outlines the sequence of sprints required to implement the Zero-Alloc Auth, Context Carrier, Circuit Breakers, and Hot-Reload Control Plane described in the feature brief.

## Sprint 1: 01-core-carrier-and-routing
* **Goal**: Implement the `RequestState` pool carrier and Radix Tree routing.
* **Deliverables**: 
  - `internal/shared/carrier` (or `ctxkeys`) containing the `RequestState` struct and `sync.Pool`.
  - Root middleware in `main.go` to inject/recycle `RequestState`.
  - Rewrite `internal/routing` to use a Radix Tree for $O(K)$ matching instead of linear slice matching.
* **Dependency**: None.

## Sprint 2: 02-zero-alloc-auth
* **Goal**: Implement zero-allocation API key authentication.
* **Deliverables**: 
  - Update `internal/apikeys` to pre-decode API keys into `[32]byte`.
  - Use `subtle.ConstantTimeCompare` for matching.
  - Update middleware to populate `RequestState` directly.
* **Dependency**: Sprint 1 (01-core-carrier-and-routing).

## Sprint 3: 03-circuit-breakers
* **Goal**: Implement Local Circuit Breakers for Redis and Upstreams.
* **Deliverables**: 
  - Update `internal/resilience` to manage `Closed`/`Open`/`HalfOpen` states natively for Upstreams.
  - Integrate Tripping Failure Predicates (excluding 4xx/429).
  - Wrapper for Redis Circuit Breaker.
* **Dependency**: Sprint 2 (02-zero-alloc-auth).

## Sprint 4: 04-resilient-ratelimit
* **Goal**: Implement Token Bucket fallback for Rate Limiting.
* **Deliverables**: 
  - Update `internal/ratelimit` to monitor Redis CB state.
  - Implement local in-memory token bucket fallback when Redis CB is Open.
  - Track granular outcomes (`rate_limit_local_fallback`, etc.).
* **Dependency**: Sprint 3 (03-circuit-breakers).

## Sprint 5: 05-hot-reload-control-plane
* **Goal**: Implement zero-lock `RuntimeSnapshot` atomic hot-reload.
* **Deliverables**: 
  - `internal/shared/snapshot` defining the `RuntimeSnapshot`.
  - Atomic pointer swap mechanism triggered by config reloads/SIGHUP.
  - Wiring in `main.go` to read from the snapshot pointer without locks.
* **Dependency**: Sprint 4 (04-resilient-ratelimit).

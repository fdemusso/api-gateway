# Sprint Roadmap

2. **ratelimit-redis-circuit-breaker**
   - **Goal:** Add a Circuit Breaker around the Redis calls in the `ratelimit` slice to fast-fail when Redis is down, preventing cascading timeouts.
   - **Deliverables:** A lightweight `CircuitBreaker` interface inside `internal/ratelimit`, instantiated in `main.go` using the existing `internal/resilience` logic, and used inside `Limiter.Allow()`.
   - **Dependencies:** Requires `ratelimit-in-memory-fallback` to be complete, so that when the Circuit Breaker is OPEN, the fallback safely handles the traffic.

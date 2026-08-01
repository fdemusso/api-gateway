# Memory Optimization Roadmap

This multi-sprint feature eliminates avoidable gateway-owned memory allocations in the request hot path.

1. **memory-optimized-proxy-bufferpool**
   - **Goal:** Reuse 32 KB response streaming buffers for `httputil.ReverseProxy`.
   - **Deliverables:** Implement `BufferPool` in `internal/proxy` using `sync.Pool`, enforcing 32KB capacity constraints, and attach it to the `ReverseProxy`.
   - **Dependency:** None (Standalone).

2. **zero-allocation-api-keys**
   - **Goal:** Pre-decode API key hashes at initialization to enable constant-time, lock-free auth checks.
   - **Deliverables:** Update `internal/apikeys` to decode hex strings to 32-byte arrays on config load and swap auth state atomically.
   - **Dependency:** None (Standalone).

3. **requestmeta-context-scratchpad**
   - **Goal:** Consolidate request-scoped metadata into a single synchronous context scratchpad to eliminate multiple wrapping allocations.
   - **Deliverables:** Introduce `RequestMeta` in `internal/shared/ctxkeys`, and update routing, auth, ratelimit, and observability to attach/read from this single struct instead of multiple context values.
   - **Dependency:** Foundation change; ideally done after standalone memory optimizations to isolate regression risks.

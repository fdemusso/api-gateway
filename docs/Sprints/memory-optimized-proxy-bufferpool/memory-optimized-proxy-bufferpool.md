### Pre-Computation Analysis
a) Relevant existing slices/packages: `internal/proxy` is the only package directly concerned with ReverseProxy initialization and buffer management.
b) Affected boundaries: No boundaries are affected. The changes are entirely encapsulated within `internal/proxy`.
c) Downstream impact: None. The pool is completely hidden behind the standard `httputil.ReverseProxy` behavior, reducing memory allocations seamlessly.

### VETO Audit
- **VSA ENFORCEMENT:** The buffer pool is local to `internal/proxy`. It doesn't cross into any other slice, adhering to isolation rules.
- **PLATFORM PURITY:** N/A, not touching `internal/platform`.
- **SHARED MINIMALISM:** No shared code is introduced, preventing unnecessary pollution of `internal/shared`.
- **STDLIB-FIRST:** The plan leverages `sync.Pool` and `httputil.BufferPool` directly from the standard library without new dependencies.
- **STORAGE ESCALATION:** Uses in-memory `sync.Pool` exclusively.
- **Conclusion:** Proposal respects YAGNI and architecture constraints. Proceeding.

---

# Sprint Plan Template (Strictly Enforced)

## Objective
Implement a shared memory pool for 32 KB response streaming buffers used by the reverse proxy. This significantly reduces per-request memory allocation churn and GC pressure under heavy load.

## User / Problem Statement
The Go API Gateway currently incurs unnecessary per-request memory allocation churn when proxying responses because `httputil.ReverseProxy` allocates 32 KB temporary streaming buffers per request when unpooled. This creates elevated Garbage Collector CPU pressure, increases tail latency variance, and reduces concurrency headroom under load.

## Scope
- Implement a `httputil.BufferPool` interface compliant pool in `internal/proxy`.
- Use a globally shared `sync.Pool` across all `ReverseProxy` instances.
- Enforce strict 32 KB capacity limits on `Get` and `Put` operations.
- Wire the pool into the `httputil.ReverseProxy` instance created in `proxy.New`.

## Non-Goals
- Zero-allocation API Key Auth (deferred to `zero-allocation-api-keys` sprint via roadmap).
- RequestMeta context scratchpad consolidation (deferred to `requestmeta-context-scratchpad` sprint via roadmap).
- Dynamic variable-size buffer pooling (buffers are strictly 32 KB).
- Extending `sync.Pool` usage beyond the reverse proxy.

## Impacted Slices
- `internal/proxy`: The buffer pool implementation is entirely encapsulated within the proxy slice. No other slices or shared packages are touched, as it represents a local capability mapping directly to standard library mechanisms.

## Design Notes
The standard library `httputil.ReverseProxy` allows providing a `BufferPool` to reuse memory for copying response bodies. We will implement `bufferPool` (unexported) that wraps `sync.Pool`.
To prevent memory leaks or slice capacity drift, we must explicitly reset the buffer length to 32 KB (`b = b[:32*1024]`) before returning it to the pool. We will also drop buffers with capacities less than 32 KB, and similarly, if `Get` returns a buffer under 32 KB, it is discarded and a fresh one allocated. This adheres to the strict business rules defined in the feature brief.
The pool instance will be instantiated once globally in `internal/proxy` and attached to all `ReverseProxy` instances returned by `proxy.New`.

## Implementation Steps
1. Create `internal/proxy/pool.go`.
2. Define `const bufferSize = 32 * 1024` (32 KB).
3. Implement `bufferPool` type that implements `httputil.BufferPool`:
   ```go
   type bufferPool struct {
       pool *sync.Pool
   }

   func (p *bufferPool) Get() []byte {
       b := p.pool.Get().([]byte)
       if cap(b) < bufferSize {
           return make([]byte, bufferSize)
       }
       return b[:bufferSize]
   }

   func (p *bufferPool) Put(b []byte) {
       if cap(b) < bufferSize {
           return
       }
       p.pool.Put(b[:bufferSize])
   }
   ```
4. Define a package-level variable `sharedBufferPool` in `pool.go`:
   ```go
   var sharedBufferPool = &bufferPool{
       pool: &sync.Pool{
           New: func() interface{} {
               return make([]byte, bufferSize)
           },
       },
   }
   ```
5. Update `proxy.New` in `internal/proxy/proxy.go` to assign `BufferPool: sharedBufferPool` when initializing `httputil.ReverseProxy`.
6. Write unit tests in `internal/proxy/pool_test.go` asserting capacity checks and proper `sync.Pool` utilization (e.g. `Put`ting a smaller capacity slice and verifying `Get` doesn't return it).

## Files / Areas Touched
- `internal/proxy/pool.go` (new)
- `internal/proxy/pool_test.go` (new)
- `internal/proxy/proxy.go` (modified)

## Validation
- `go test ./internal/proxy/...`
- `go test -race ./...`
- `golangci-lint run ./...`
- `go test -bench=. ./internal/proxy/...`

## Risks
- **Slice Capacity Drift**: If a handler somehow modifies the capacity or appends to the buffer incorrectly, it could corrupt the pool. The strict `cap(b) < bufferSize` checks mitigate this risk.
- **Concurrency Hazards**: `sync.Pool` handles concurrent access safely, but sharing buffers assumes no reference is kept after `ServeHTTP` completes (which `httputil.ReverseProxy` guarantees).

## Rollback / Rework Notes
The change is additive and modifies only the `ReverseProxy` initialization. Reverting involves removing `BufferPool: sharedBufferPool` from `proxy.go` and deleting `pool.go` and `pool_test.go`.

HANDOFF -> caveman_coder

# Tooling: Graphify CLI (Reference Layer 3)

**Conditional tool.** Only relevant once `graphify-out/` exists in this repo. On an early-stage or small codebase, skip this file entirely and use `grep`/`Read` directly — bootstrapping a graph for a handful of files is wasted overhead (YAGNI). Re-check this condition each time before loading this file as a reference.

Once adopted, the API Gateway uses a knowledge graph (`graphify-out/`) for architectural discovery (AST-extracted nodes/edges, size grows with the codebase). Your sole purpose with this tool is structural and relational mapping across the Vertical Slice Architecture (`internal/<slice>`, `internal/platform`, `internal/shared`).

## Environment
The `graphify` CLI is installed globally and available on PATH (macOS). No virtual environment activation required.

## Maintenance & Regeneration
- **Update Graph**: `graphify update . --force` (AST-only). Use `--force` when files are deleted/ignored.

## When to use Graphify vs Direct Tools
- **USE GRAPHIFY FOR:** Architectural connections, identifying "God Nodes", cross-slice dependency checks, and conceptual domain logic discovery.
- **USE DIRECT TOOLS:** (grep, Read, etc.) ONLY for reading specific implementation code, exact file lookups, or line-by-line debugging AFTER the architecture is understood.

### Decision Heuristic (READ FIRST — avoids wasted queries)
- **If you already know the exact symbol name** (function, type, const, config key) → use `grep`/`Read` DIRECTLY. Do NOT open with `graphify query`. Graphify earns its cost only when you need *relations you don't yet know* (who imports X, what breaks if X changes, the chain A→B).
- **`query` is a last resort, not a first probe.** Reach for it only after `explain`/`path`/`affected` cannot answer. A `query` you run to "discover storage/wiring" when you already know the symbol name is almost always wasted budget and context noise.
- **Prefer `path "A" "B"` over manual grep** when the question is "does A reach/depend-on B" (e.g. verifying a VSA boundary — does `internal/ratelimit` reach into `internal/authjwt`). It is cleaner and cheaper than reconstructing the chain by hand.
- **Nodes are per-SYMBOL, not per-FILENAME.** `explain "handler.go"` returns `No node matching`. Pass a symbol (`explain "RateLimitMiddleware"`), never a `*.go` path.

## ABSOLUTE RULES & AUTHORIZED COMMANDS
- **NEVER** read `GRAPH_REPORT.md` directly (it will saturate your context).
- **NEVER** execute `graphify --help` or invent flags.
- Execute ONLY the following commands, strictly in this order of preference:

### 1. `graphify explain "<NodeName>"` (1st Choice)
- **Purpose:** Get a plain-language explanation of a specific entity (e.g. a specific slice's middleware or service type) and its immediate neighbors.
- **Usage:** `graphify explain "RateLimitMiddleware"`

### 2. `graphify path "<NodeA>" "<NodeB>"` (2nd Choice)
- **Purpose:** Find the exact dependency chain between two specific nodes to ensure Vertical Slice architectural boundaries aren't violated.
- **Usage:** `graphify path "ProxyHandler" "AuthJWTValidator"`

### 3. `graphify affected "<NodeName>"`
- **Purpose:** Reverse traversal to find which files/nodes will break if `<NodeName>` is modified.
- **Usage:** `graphify affected "UpstreamRegistry" --depth 2` (Keep depth <= 3).

### 4. `graphify query "<Specific_Technical_Question>"` (LAST RESORT)
- **Purpose:** Semantic traversal for scoped questions.
- **WARNING:** This command is highly dangerous for the context window.
- **MANDATORY Flags:** You MUST append `--dfs --budget 1500` to prevent breadth-first explosion and context saturation.
- **Usage:** `graphify query "How does the proxy slice select an upstream from the registry?" --dfs --budget 1500`

### 5. `graphify save-result`
- **Purpose:** Run this after a highly useful query to feed the outcome back into the project's memory loop.
- **Usage:** `graphify save-result --question "..." --answer "..." --outcome useful`

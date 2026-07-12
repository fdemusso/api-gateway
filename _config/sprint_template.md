# Sprint Plan Template (Strictly Enforced)

Every generated sprint plan must strictly follow this structure. Do not omit, reorder, or rename sections.

## Objective
[One or two sentences: what capability ships by the end of this sprint, and why it's the right next slice to build now.]

## User / Problem Statement
[Who needs this and what breaks/is missing without it. If purely infra with no external "user", state the concrete failure mode it prevents instead.]

## Scope
[Explicit list of what IS being built this sprint. Small enough to land in one PR.]

## Non-Goals
[Explicit list of what looks related but is NOT being built now — prevents scope creep during execution.]

## Impacted Slices
[List of `internal/<slice>` directories touched or created, plus `platform`/`shared` if touched. Any `shared` touch must state why it clears the second-duplication bar per `architecture.md` §4.]

## Design Notes
[Rationale: why this approach, what alternatives were rejected and why, any new dependency and its justification against `ponytail_arch.md`'s stdlib-first veto. If graphify was used to explore the codebase, note findings here.]

## Implementation Steps
[Ordered, concrete steps. Exact types/interfaces/signatures where they matter, exact config keys, exact HTTP routes/verbs. Zero ambiguity for the execution agent.]

## Files / Areas Touched
[Concrete file paths expected to be created or modified.]

## Validation
[Exact commands from `commands.md`, e.g.:
- `go test ./internal/<slice>/...`
- `go test -race ./...`
- `golangci-lint run ./...`
- `go test -bench=. ./internal/<slice>/...` (if perf-sensitive)]

## Risks
[Concurrency hazards, breaking an existing slice's contract, performance regression, config backward-compatibility.]

## Rollback / Rework Notes
[How to revert if this sprint needs undoing post-merge — e.g. feature-flagged behind a config key defaulting off, or additive-only/safe-to-revert commit. Note: rejected/reworked plans get logged to `output/rejections.md` for the next planning pass.]

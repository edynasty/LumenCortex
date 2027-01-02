# LumenCortex Architecture — v0.6 SQLite cognitive runtime

> **Current production policy (Owner decision, 2026-11-11):** Go is the sole production Runtime. This architecture document retains v0.6 design history; Node.js implementation descriptions are historical reference only, not current production authority or a parity target. Use Go source and tests for current behavior.

LumenCortex is a versioned cognitive runtime and coding-agent loop.

The architecture has three separate state domains:

```text
Workflow State
Facts / Action / Route / Outcome / Gate
        │
        │ constrains legal progress
        ▼
Execution State
Agent / LLM / Tools / Shell / LSP / MCP / Sessions
        ▲
        │ receives selected evidence
        │
Cognitive State
Evidence / Belief / Attention Light / Context Graph
```

The graph is the durable cognitive subject. Workflow is the deterministic task-control plane. An LLM invocation is a temporary computation over a finite working set.

For v0.6 history see [Architecture diagrams](architecture-diagrams.md) and [Agent execution flow](execution-flow.md). For Go request construction see the [runtime evidence map](../operations/go-runtime-evidence.md).

## Status legend

- **Implemented** — code + automated tests exist.
- **Partial** — useful implementation exists, but the discussed architecture is not complete.
- **Planned** — architecture target only; not represented as a finished feature.

## System architecture

The canonical system-level diagram is maintained in [Architecture diagrams — System architecture](architecture-diagrams.md#system-architecture).

The important subsystem boundaries are:

| Plane | Owns | Must not own |
|---|---|---|
| Workflow | task stage, deterministic Facts, legal tools, completion evidence, Gates | semantic repository memory |
| Cognitive | Evidence, Beliefs, relations, retrieval, Attention, Promotion | authorization or task legality |
| Execution | LLM requests, tools, shell/LSP/MCP, Sessions, cancellation | durable truth by model assertion alone |
| Persistence | SQLite WAL, Sessions, graph, search, Cognitive Git, journal | reasoning policy |

This separation lets Workflow constrain autonomous execution without turning the Context Graph into a state machine, and lets cognition preserve rich evidence without being trusted as an authorization engine.

## Working principle

The following v0.6 sketch is historical. Steps 4–6 do not specify mandatory per-turn Go graph injection.

```text
1. Load / resume Session and Workflow state
2. Stop immediately if a Human Gate is waiting
3. Derive current focus
4. Retrieve indexed cognitive candidates
5. Move Attention Light
6. Build finite Active Subgraph
7. Build bounded model working set
8. Compute current Workflow/Agent tool working set
9. LLM reasons
10. For every tool call:
      execution-time permission + Workflow check
      -> execute
      -> record observation
      -> evaluate Workflow Outcomes
      -> write Facts
      -> evaluate Routes / Gates
11. Re-ingest workspace reality after mutation
12. Persist Session step and Workflow snapshot
13. If model returns final:
      accept only if terminal Workflow completion is proven
14. Iterate, pause, complete, interrupt, or hit max steps
```

The full Session and Context Graph can keep growing on disk, but neither is replayed wholesale into every model request.

When no Workflow Contract is active, the same cognitive/execution loop runs without deterministic Action/Route/Gate constraints.

The detailed state machine is maintained in [Agent execution flow](execution-flow.md).

### Plugin and extension platform (ADR-0012)

`pluginapi` is the public contract for in-process extensions (versioned manifest, typed
capabilities, `Host`); `runtime.PluginRegistry` owns registration, lifecycle, persisted enablement
(`<GlobalDir>/plugins.json`), panic and failure isolation and diagnostics (`Engine.Plugins`). A
plugin reaches Core only through `Host`: listeners observe the bounded event stream, and the
`BeforeSessionImport` hook may refuse an import under an explicit order, timeout and failure policy.
Session import is the first capability: a source plugin (built-in: OMP) reads and converts; Core
validates the bundle, derives ids, deduplicates, writes provenance and the trailing imported row,
and persists the tree in one transaction. Plugins are trusted in-process code, not a sandbox.

## Historical cognitive control plane

The retired design separated adaptive cognition into five roles:

> **Removed from Go in M2.3 (`09d83f8b`, [ADR-0004](../adr/0004-m23-model-runtime-decisions.md)):** the Decision Layer with its Jev/Laya adapters, Category model chains, the Router and the `cognition.json` provider and health settings are not part of the Go Runtime, and ADR-0004 rules out reintroducing them. The "Implemented baseline" statuses below record the historical design. Current Go model selection, failover and effort are described in [Go providers](../reference/go-provider.md).

| Role | Responsibility | Historical status |
|---|---|---|
| Cognitive Kernel | deterministic constraints, routing, budgets, and validation | Implemented baseline |
| Decision Layer | advisory typed judgments via algorithm/Jev/Laya-compatible providers | Implemented baseline |
| Think | framework-selected deliberate reasoning with dynamic effort | Implemented baseline |
| Category model chains | ordered generative-model preferences by work category | Implemented baseline |
| Graph Governor | analyzer + semantic Curator + validated tier/archive/branch/promotion/canonicalization + Cortex Epochs | Implemented baseline |

These roles remain separate from deterministic Attention Light and the Agent Loop. The Node.js implementation described in the historical control-plane sections is retained only as read-only design history; it is not the production authority or a Go parity target. Current Go production behavior is defined by Go source and tests. The earlier Decision Layer and Category-chain design history is documented in [Cognitive control plane](../archive/cognitive-control-plane.md).

The core boundary is:

```text
models propose judgment / strategy / graph plans
        |
        v
Cognitive Kernel / validators
        |
        v
Attention / Provider bindings / Graph engines
        |
        v
verified execution + durable state
```

In the retired design Jev/Laya advised the Decision Layer; the framework chose the Category, Think mode and effort. None of these Category routes governs Go Work Units. See [ADR-0004](../adr/0004-m23-model-runtime-decisions.md).

## Attention Light

Implemented attention currently combines:

- lexical relevance,
- graph propagation,
- relation weights,
- trust/evidence quality,
- staleness,
- hop decay,
- token cost.

Policies:

- Exploit
- Explore
- Contrarian
- Anomaly

Important: truth strength and attention strength are separate values. A low-confidence hypothesis can still deserve attention.

The exact implemented formulas, default parameters, relation weights, traversal policy, token-cost utility, and Exploit / Explore / Contrarian / Anomaly behavior are specified in [Attention Light algorithm](../reference/attention-light-algorithm.md). This architecture document intentionally keeps only the subsystem-level summary.

### Retrieval pipeline

Seed generation now uses SQLite FTS5 + an exact symbol index. Full-graph lexical seed scanning remains only as a fallback when an index is unavailable. The current pipeline is:

```text
Goal
 |
 +-> Symbol index       [implemented]
 +-> FTS5 / lexical     [implemented]
 +-> Embedding retrieval [planned/optional]
 +-> Graph neighborhood [implemented]
 +-> History / recent evidence
         |
         v
     Candidate Set
         |
         v
   Attention Light
```

This removes the dominant lexical per-query O(N) seed scan. Embeddings remain optional for semantic recall rather than a prerequisite for indexed navigation. The current embedding baseline uses persistent exact cosine scoring; ANN indexing remains planned.

## Active Promotion

Promotion is non-destructive.

```text
Before

Detail A   Detail B   Detail C
  20K        18K        25K

After

        Parent Abstraction
           2-3K view
          /    |    \
         A     B     C
       full  full  full
```

The controller can trigger from:

- context pressure,
- selected-node density,
- unresolved-question density,
- repeated activation / reuse frequency,
- cooldown / duplicate prevention.

Promotion changes cognitive granularity; it is not merely an emergency action at 95% context usage.

## Cognitive Git

Implemented cognition history:

- `commit`
- `branch`
- `checkout`
- `merge`
- explicit merge conflicts
- `revert`
- `blame`
- `cherry-pick`
- `rebase`

The analogy is intentional:

| Git | LumenCortex |
|---|---|
| repository | Cognitive Graph |
| commit | cognitive mutation |
| branch | hypothesis / task path |
| merge | combine findings |
| conflict | incompatible cognition |
| revert | undo bad cognition |
| blame | provenance of a node/edge |
| cherry-pick | graft a useful finding |
| rebase | reinterpret a task branch on a newer cognitive base |

Current Cognitive Git versions the cognitive graph. Binding those branches transactionally to real Git worktrees is still planned.

## Reality / Evidence / Belief

A model statement does not become evidence.

Evidence grades:

```text
hypothesis < static < tested < runtime < reproduced
```

Trust zones include:

```text
system_verified
repo_trusted
runtime_verified
user_provided
external_untrusted
model_inferred
```

Repository re-ingestion uses content hashes. When source evidence changes, dependent beliefs/abstractions are marked stale.

## Agent providers

Historical provider layer (not a list of Go CLI presets; see [Go providers](../reference/go-provider.md)):

- OpenRouter
- Groq
- DeepSeek official
- generic OpenAI-compatible endpoints
- local Ollama/vLLM through generic mode

All providers use the same tool-calling Agent Loop.

## Implementation status

> **v0.6 status snapshot:** this table mixes historical Node.js rows with Go rows. The Decision Layer, Jev/Laya adapter, Category chain and Category resolver rows, and the Decision/Category circuit breaker, were removed from Go in M2.3 (`09d83f8b`, [ADR-0004](../adr/0004-m23-model-runtime-decisions.md)). For Go mechanisms and tests see the [Go runtime evidence map](../operations/go-runtime-evidence.md).

| Capability | Historical status unless explicitly marked Go |
|---|---|
| Persistent Context Graph | Implemented |
| Evidence / Belief separation | Implemented |
| Trust zones / evidence grades | Implemented |
| Source-change invalidation | Implemented (transitive over explicit dependency relations) |
| Attention propagation + budget | Implemented |
| Multi-light policies | Implemented |
| Light recomputed every agent step | Implemented |
| Bounded model working-set pager | Implemented |
| Full durable session history | Implemented |
| Manual Promotion | Implemented |
| Drill-down through abstraction edges + reseeding | Partial (works through Light; no dedicated API) |
| Active Promotion Controller | Implemented (pressure, density, unresolved, repeated activation, dedupe/cooldown) |
| Commit / Branch / Merge / Conflict / Revert | Implemented |
| Blame / Cherry-pick / Rebase | Implemented |
| Agent Loop / CLI / tools / resume | Implemented |
| Validated multi-file patch batches | Implemented (`apply_patch`; pre-validates exact update/create/delete batches) |
| Agent / shell cancellation | Implemented (AbortSignal propagation, resumable interrupted Session, process-tree termination) |
| Per-run Tool Working Set / schema allowlist | Implemented |
| Per-step tool-call fanout bound | Implemented |
| Provider retry / timeout / empty-turn recovery | Implemented |
| Real local OpenAI-compatible model integration | Historical Node VM tool-call smoke |
| Real-model long-task validation | Historical Node/Qwen3 4B graph-memory example, not a Go execution receipt |
| DeepSeek official/OpenRouter adapters | Historical Node CLI routes; not a Go preset list |
| Real DeepSeek V4 execution | The historical check did not establish a working route; not a current service availability claim |
| Persistent SQLite FTS5 + symbol retrieval | Implemented |
| Hybrid lexical + embedding fusion | Implemented / optional: weighted RRF before Attention |
| Embedding retrieval | Implemented / optional: SQLite vector cache + exact cosine; ANN not implemented |
| SQLite WAL persistence | Implemented |
| Sparse Cognitive Git checkpoints | Implemented (~50 first-parent commits) |
| Explicit storage connection lifecycle | Implemented |
| Persistent retrieval index | Implemented (FTS5 + symbols) |
| Incremental dirty-node FTS/symbol updates | Implemented |
| Optimistic graph revision conflict detection | Implemented |
| Shared harness SessionStore lifecycle | Implemented |
| Cached adjacency | Implemented (Runtime caches AttentionEngine/adjacency by graph revision) |
| Associative Personalized PageRank Light | Implemented opt-in; bounded neighborhood, restart diffusion, same token budget; weighted Light remains default |
| Deterministic retrieval profiles | Historical: lexical, dependency, causal, historical, associative and optional hybrid retrieval; applying the Router choice on the next turn was not retained in Go |
| Optional context diversity | Implemented: bounded lexical MMR selector; default lambda=1 preserves greedy behavior |
| LSP semantic tooling | Implemented (stdio JSON-RPC; Java/TS/Python defaults + custom config) |
| Graph canonicalization / GC / hot-warm-cold storage | Partial: canonicalization + indexed storage tiers + safe derived-cache compaction implemented; physical tier separation/cognitive deletion not implemented |
| Temporal valid_from/valid_to graph | Partial |
| Negative-evidence lifecycle | Partial |
| Go session <-> real Git worktree isolation | Implemented baseline: explicit attach, Agent/shell/LSP workspace routing, conflict detection, handoff/apply, removal |
| Cognitive branch <-> real Git worktree binding | Planned: session worktrees are not yet a one-to-one Cognitive Git branch transaction |
| Transactional rollback of workspace file edits | Partial: worktree sessions can be discarded; arbitrary mutations in local sessions are not whole-run transactional |
| MCP client/tools | Implemented (2026 modern + legacy; stdio + HTTP) |
| Focused Subagents | Implemented |
| Multi-session parallel runner | Implemented (safe read parallel; write parallel explicit opt-in) |
| TUI | Implemented (direct launch, Session switching, live events, Ctrl+C active-run cancellation) |
| Skills | Implemented in Go: global/project scopes over LumenCortex, `.agents` and `.claude` roots read in place (links followed, conflicts reported), enable state, a catalog in the system prompt with on-demand `read_skill` (ADR-0015), CLI management |
| Vision / browser | Planned |
| Attention propagation | Implemented |
| Ephemeral attention cut under token budget | Implemented |
| Structural cut / restore | Implemented: edge remains durable but is excluded from propagation |
| Structural graft edge | Implemented |
| Cross-branch graft | Implemented through merge/cherry-pick |
| Automatic split/merge/canonicalization controller | Historical Node design, not an autonomous Go scheduler |
| Decision Layer / DecisionProvider | Historical; removed from Go in M2.3 |
| Jev/Laya decision adapters | Historical only; retired in Go, not a pending Go integration |
| Progress Monitor + framework routing | Historical design |
| Go Work Unit structure/runtime | Persistent dependencies, required evidence and evaluator checks |
| Category model chains | Historical; removed from Go in M2.3 |
| Category resolver | Historical; not Go catalog selection |
| Automatic model-speed telemetry | Historical EWMA total latency |
| Dynamic Think reasoning effort | Historical Think policy |
| Provider-specific Think-effort mapping | Historical mapping; current Go effort planning is separate |
| Decision/Category provider circuit breaker | Historical; not the per-model cooldown registry |
| Graph Governor | Historical Node analyzer, optional model Curator, validator and executor |
| Governor scheduler | Historical Node scheduler with opt-in application |
| Cortex Epochs | Historical marker and Cognitive Git commit/revert, not a Go application claim |
| Go cognitive control plane | Removed in M2.3 (`09d83f8b`, ADR-0004): Router, Jev/Laya-compatible Decision Layer, Category chains, the shared `cognition.json` profile and its Decision/Category circuit breaker. Work Units remain (row above). Model selection, failover, per-model availability health with Retry-After cooldowns, and effort follow [Go providers](../reference/go-provider.md) |
| Go evaluator | M4.1 (`4f3f3c0e`): configured checks decide completion. Reusing a stored result requires an unchanged non-empty fingerprint and valid approval/provenance; a fresh approved runtime verdict can count without a fingerprint. See [Go runtime evidence](../operations/go-runtime-evidence.md) |
| Go Graph Governor | [Analysis, deterministic planning and validation](../../runtime/governor.go) are read-only; the model Curator is disabled. A host may separately apply eligible tier, archive and canonicalization changes through [GovernorApply](../../runtime/cognitive_lifecycle.go), not branch, promotion or epoch proposals. |

## SQLite consistency model

The workspace database is opened in WAL mode. Graph writes use an optimistic revision check:

```text
read graph revision N
        |
mutate cached graph
        |
BEGIN IMMEDIATE
        |
expected revision == current revision?
   | yes                    | no
   v                        v
upsert changed rows      reject stale writer
mark changed nodes dirty
increment revision
        |
incrementally refresh FTS5/symbol rows
```

The Repository caches the current graph snapshot behind the SQLite revision, so repeated reads do not reconstruct the whole graph unless another writer advances the revision. Agent/TUI/Subagent execution inside one harness shares a single SessionStore connection; independent processes can still use WAL with the optimistic graph revision guard.

## Long-task design

The long-task invariant is:

> Durable history may be unbounded; active model attention must remain bounded.

The historical Node test `tests/long-agent.test.js` executed 20 tool rounds followed by one final turn. Its assertions were:

- Attention is recomputed every reasoning step.
- Full tool history remains stored in the session.
- Only recent complete assistant/tool rounds are sent to the model.
- Tool messages are never kept without their matching assistant tool call.

The Qwen3 VM graph-memory demonstration also used the historical Node path. Its four observations resurfaced in the write step; this does not certify current Go request construction or real-world coding quality.

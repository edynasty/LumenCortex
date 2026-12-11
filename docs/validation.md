# Validation status

> **Go-only production policy (Owner decision, 2026-11-11):** Go is the sole production Runtime. Node.js test results and Node-only feature evidence below are historical reference only; they are not current Go production acceptance evidence or a Node/Go parity target.

This document separates architecture claims from evidence.

## Current Go Core 2.0 validation standard (`lc-testing` & Toolchain)

- **Go toolchain alignment (E8-09):** `go.mod` specifies minimum module version `go 1.23.0`; governed Hosted CI (`.github/workflows/go-runtime.yml`, `.github/workflows/release.yml`) validates with Go `1.27.x` and `CGO_ENABLED=1` for SQLite.
- **Standard validation entrypoints (E8-14):**
  - Layered verification protocol: `.agents/skills/lc-testing/` (`L0` Preflight, `L1` Focused, `L2` Package/Integration, `L3` Race/Reliability/Fault-Injection, `L4` Full Candidate WIDE + Clean Archive Gate + Governed Hosted CI).
  - Pre-release static + full test script: `scripts/release-check.sh` (`--mode local` or `--mode release`).
  - Cross-platform static checks: `GOOS=linux go build ./...`, `GOOS=windows go build ./...`, and `GOOS=windows go vet ./...`.
  - Governed GitHub Actions workflows (4 active): `go-runtime.yml` (push to `main` / PR / `workflow_dispatch` with exact `candidate_sha`), `ci.yml`, `release.yml`, and `search-benchmark.yml`.
- **Accepted Core baselines (evidence-backed):**
  - Core `main` RC3 (`d0e631d4830ee82b2f1e91bc1367e8b1915928da`): `CORE_PASS_MAIN_INTEGRATED`.
  - Host API 1.2 consumer baseline (`9ccc20075de0f07d472e2d250348a4cb66df616c`, `feat/core-host-contract-v1`): independently accepted by Opus 5.5 High + Gemini 4 Neon XHigh.
  - HP-P2 Local Go Daemon candidate (`7802fa87095d4a5937e59c9b55f6e97211b7ae7a`, `feat/core-host-daemon-p2`): author self-verified (`HP_P2_READY_FOR_INDEPENDENT_ACCEPTANCE`, WIDE 48/48 packages / 4,505 PASS, 10/10 real-process FI-P2-01..10, 7/7 mutations KILLED, Hosted CI Run `46869844424` success); pending non-author Opus 5.5 High technical acceptance (`BLK-P2-TECH-GATE`).

## Historical Node.js reference-suite evidence

The Node.js 22/24 results and Node-specific scenarios in this section document the retained historical implementation. They must not be used to accept Go production behavior.

Latest validated core suite:

- 136 core tests / 136 passed / 0 failed on Node.js 22; the Node.js 24 matrix job also passes
- Node.js 22 and 24 core matrix
- dedicated isolated Search / LSP / MCP / Subagent / TUI harness jobs
- MCP HTTP modern + legacy fallback + stdio transport coverage
- real overlapping Subagent concurrency assertion
- SQLite WAL / normalized Session / JSON migration coverage
- cross-process WAL Session concurrency with simultaneous reader coverage
- atomic multi-file `apply_patch` validation, ambiguity rejection and workspace-bound path coverage
- bounded multi-file `read_files` batching with traversal and duplicate-path rejection
- asynchronous shell execution, process-tree timeout termination and explicit abort coverage
- Agent cancellation propagation without retry, with interrupted Session persistence for resume
- live shell stdout/stderr streaming into Agent `tool.output` events before process completion
- standalone `doctor` provider diagnostics outside an initialized LumenCortex workspace
- SQLite status / integrity-check / checkpoint / journal maintenance coverage
- sparse Cognitive Git checkpoint/reopen coverage across 120+ commits
- explicit Repository/Runtime/SessionStore connection cleanup
- 100k-node SQLite FTS5/symbol search benchmark
- Workflow Contract validation for deterministic Facts/Action/Route/Outcome/Gate transitions
- Workflow Agent enforcement: per-Action tool visibility, execution-time recheck after mid-turn transitions, final-answer evidence gate, durable human-gate pause/approval/resume
- Workflow CLI validate/status/approve integration
- Cognitive control validation: algorithmic DecisionProvider, Jev/Laya-compatible `/v1/systemone` adapter shape, bounded generative DecisionProvider fallback, strict/fenced JSON parsing, confidence discount, malformed-output circuit fallback, framework Think/effort routing, confidence/relation-constrained retrieval arbitration, OpenRouter/Groq/DeepSeek effort mapping, ordered Category model chains, shared circuit breakers, provider-chain failover, failure signatures, and session model-latency telemetry
- Work Unit validation: dependency-cycle rejection, model/provider/category field rejection, required-evidence/verification completion gates, ordered activation, and Agent premature-final blocking
- Graph Governor validation: global analyzer candidates, model Curator JSON plans, reproduced-evidence archive protection, semantic plan validation, provenance-preserving canonicalization, branch preservation, global promotion, and reversible Cortex Epoch commits
- Storage-tier validation: historical SQLite schema-v3 additive backfill, indexed hot/warm/cold metadata, Attention access telemetry without graph-revision changes, protected evidence GC filtering, and derived-cache-only cold archive compaction

## Go runtime validation evidence

The following entries describe Go implementation tests, not Node/Go parity:

- Go cognitive-control contract validation before M2.3 (M2.3, `09d83f8b`, [ADR-0004](adr/0004-m23-model-runtime-decisions.md), removed the shared cognition profile, Algorithm Router, Jev/Laya System One signals, DecisionProvider, Category failover and Think token-budget scaling together with their tests): shared cognition-profile parsing, Algorithm Router, Jev/Laya-compatible System One HTTP signals, bounded generative DecisionProvider over the shared generative-provider contract, explicit-zero probability handling, retrieval confidence/relation gates, ordered Category provider failover, shared circuit breakers, provider-specific reasoning effort, Think token-budget scaling, and persistent Work Unit tools/evidence gates
- Go Work Unit and evaluator validation (current): persistent Work Unit tools/evidence gates, M4.1 (`4f3f3c0e`) evaluator checks (only `runtime` or `human:*` results at the current workspace fingerprint pass the completion gate or complete a unit; `work_unit_update` cannot write a result), and per-step provider/model traces
- Go Graph Governor validation: historically derived Analyzer thresholds/formulas exercised by Go tests, deterministic safe plan, deterministic validator, read-only shared SQLite graph snapshot, no-mutation assertions, and Curator refusal before provider invocation while request-envelope admission is unavailable. This does not claim semantic Curator planning, Apply, or Cortex Epoch execution in Go main.

Covered behaviors include:

- cognitive graph integrity and reversible diffs,
- repository ingestion and source-change invalidation,
- Attention Light propagation and multi-light policies,
- manual Promotion and Active Promotion Controller,
- Cognitive Git commit/branch/merge/conflict/revert,
- Cognitive Git blame/cherry-pick/rebase,
- provider tool-call normalization,
- Agent Loop tool-call round trips,
- max-step protection,
- bounded Working-Set paging,
- a 20-tool-round / 21-reasoning-step long-loop runtime test,
- atomic cognitive worker commit/rollback,
- workspace path traversal protection.


## Current Go Core code-baseline evidence (208ad6b)

The Go production code baseline merged into Core `main` is `208ad6b`. Post-merge checks on that exact code candidate recorded:

- `go build ./...`: exit 0.
- `go vet ./...`: exit 0.
- `go test ./internal/migrate/...`: exit 0.
- Sol final Harness review: macOS full-package coverage 2504 PASS / 34 SKIP (package-composed, not one all-repository invocation); Hub/Handoff/Lease targeted Race 45 PASS.

See `bench/evidence/agent-harness-final-independent-review-20261111/TEST_RESULTS.md` and `bench/evidence/agent-harness-main-merge-20261111/MERGE_PUSH_CLEANUP_REPORT.md` for the exact scope. Desktop `main` is still pinned to Core `v0.1.4`; Wails interactive acceptance and Linux real DAP / host cgroup / UID Broker remain separate release gates. Cognitive Core P0 is not included in this mainline evidence.

## Long-task runtime test

The deterministic long-loop test intentionally separates runtime mechanics from model intelligence.

It performs:

```text
20 tool-call rounds
        +
21st LLM turn final answer
```

Assertions:

- Attention is recomputed on every reasoning turn.
- Full session history remains durable.
- Model working history contains only recent complete assistant/tool rounds.
- Tool results are not retained without the assistant tool-call message they answer.
- Working message count stays bounded while durable history grows.

This proves bounded-context loop mechanics. It does not prove that a weak model can solve a difficult coding task.

## Real local-model VM observations

Environment:

- GitHub-hosted Ubuntu VM
- local Ollama OpenAI-compatible endpoint
- Qwen tool-calling model

Observed with the earlier 1.7B ExpertTools model:

- endpoint health succeeded,
- LumenCortex provider compatibility succeeded,
- real `tool_calls` were received,
- `read_file` executed successfully,
- by step 3 the model received the correct hidden file content,
- the weak 1.7B model nevertheless repeated `read_file` and reached `max_steps`.

Interpretation:

The tool protocol and result feedback path worked. The observed failure was model policy/termination quality, not absence of the tool result.

A stronger Qwen3 4B VM validation is maintained in `.github/workflows/vm-real-agent-smoke.yml`.

A separate strict graph-memory proof in `.github/workflows/vm-long-memory-real-agent.yml` now passes on a GitHub-hosted Ubuntu VM with local Ollama and `qwen3:4b-instruct`:

- 7 real reasoning steps,
- step 1-4 each read exactly one distinct file,
- `recentRounds=1`, so the oldest tool result was no longer retained as ordinary recent chat history,
- the write step's Active Subgraph contained all 4 durable read Observation nodes,
- Active Promotion triggered after the fourth read,
- step 5 wrote the report from those values,
- step 6 ran an independent verifier,
- verifier printed `GRAPH_MEMORY_LONG_TASK_OK`,
- step 7 returned the final answer.

This is direct real-model evidence for the central design claim: paged-out tool evidence can remain durable in the Context Graph and be reactivated by the moving Attention Light when needed.


The standalone real coding workflow also completed successfully in run `35549612505` using local `qwen3:4b-instruct`:

- initial implementation tests failed 0/2 pass,
- the real model used `shell`, batch `read_files`, and `replace_in_file`,
- it repaired two independent implementation bugs,
- its own verification reached 2/2 passing tests,
- an independent second `npm test` also passed 2/2,
- test-file SHA256 hashes were unchanged,
- durable Session `session_e01a914ce26344bc` finished as `completed` with seven reasoning steps and persisted shell/edit evidence.

This closes the historical Node.js reference-runner local-model coding gate. It does not establish Go production acceptance or equivalent results for every repository/model.

## DeepSeek validation

Integration support exists for:

- official DeepSeek OpenAI-compatible API through the `deepseek` provider; its current default model is `deepseek-flash`, which DeepSeek currently serves as DeepSeek-V4.1-Flash,
- OpenRouter preset `openrouter-deepseek-free`, pinned to `deepseek/deepseek-v4-flash-0731:free` for the free V4 Flash 0731 route.

A public no-key community DeepSeek V4 Flash endpoint was tested from an Ubuntu VM and re-tested on 2026-09-20. Four consecutive health requests returned:

```text
HTTP 400
Bad Request: The endpoint is paused, ask a maintainer to restart it
```

Therefore there is currently **no claim of a successful real DeepSeek inference run without credentials**.

A credentialed real-model validation must use one of:

- `DEEPSEEK_API_KEY` with the official API, or
- `OPENROUTER_API_KEY` with a currently free DeepSeek V4 route.

The credentialed `.github/workflows/deepseek-v4-free-real-agent.yml` proof is manual-only and fail-closed: if `OPENROUTER_API_KEY` is missing, the workflow fails before the fixture is created. Therefore a green run from that workflow now means the real DeepSeek tool-call smoke and autonomous coding task both executed successfully; a missing credential can no longer produce a misleading green run.

## Benchmark snapshot

The current synthetic benchmark in CI uses 1,205 graph nodes:

```text
fullEstimatedTokens   = 393879
activeEstimatedTokens = 1989
selectedNodes         = 5
contextRatio          = 0.005
```

This is a routing/attention benchmark, not a model-quality benchmark.

## Coding-harness validation

Dedicated `harness-ci` runs isolated tests for:

- persistent SQLite FTS5/symbol retrieval and Attention Light seeding,
- Content-Length LSP JSON-RPC against a fake language server,
- MCP 2026 modern discovery and 2025 legacy fallback,
- dynamic MCP tool registration/calling,
- focused Subagents and parallel durable sessions,
- TUI frame/session/event rendering, including active-run cancellation controls and live stdout/stderr event formatting.

A separate 100k-node search benchmark is enforced by `search-benchmark`.

Latest successful synthetic run:

```text
nodes             = 100000
queries           = 50
index build       = 3317.38 ms
query p50         = 0.101 ms
query p95         = 0.189 ms
database size     = 79.61 MB
indexed terms     = 300010
indexed symbols   = 400000
single mutation   = 129.11 ms
```

The benchmark specifically stresses exact/symbol-heavy code lookup. It proves that this path no longer performs a full 100k-node scan per query; it does not substitute for semantic-retrieval quality evaluation.

A separate mutation performance gate fails if a single-node update on a 100k-node graph exceeds 500ms. The pre-optimization path measured about 2020ms. Recent successful CI runs observed 129.11ms, 207.87ms, and 212.90ms; the latest run measured 212.90ms. Treat these as runner-dependent measurements, not a fixed latency guarantee.

Index consistency is separately tested: graph mutations use optimistic SQLite revisions, stale graph writers are rejected, changed nodes enter a dirty queue, and Runtime incrementally synchronizes only stale FTS5/symbol rows before searching. SQLite WAL mode, normalized incremental Session persistence, shared Subagent SessionStore reuse, Cognitive Git reopen/reconstruction and one-time JSON migration are covered by dedicated storage tests.

## Still not validated / still planned

The following are not represented as complete features:

- approximate-nearest-neighbor embedding acceleration and scale validation beyond the implemented persistent exact-cosine/RRF Hybrid baseline,
- cognitive branch <-> actual Git worktree transaction binding,
- whole-run rollback of arbitrary local-session shell mutations; atomic patch/LSP edit rollback and discardable Go worktree sessions are implemented,
- separate physical hot/warm/cold node stores or destructive graph GC beyond current indexed storage metadata/derived-cache compaction,
- full temporal validity querying,
- automatic Curator/semantic Governor application and production-calibrated governance policy beyond the implemented scheduler and deterministic safe auto-apply path,
- live Jev/Laya provider validation and broader multi-model routing calibration; one captured local DeepSeek V4.1 Flash routing calibration is implemented,
- vision/browser tools,
- richer verifier plugins beyond the deterministic Workflow Contract condition/gate DSL.


- Associative Light validation: bounded Personalized PageRank neighborhood, structural-cut enforcement, hop/node/token limits, explicit Runtime mode, default weighted-mode preservation, and next-turn cognitive retrieval policy persistence across Agent resume.


- Retrieval-profile validation: default weighted/lexical equivalence, dependency and causal relation weighting, historical archived-seed access, unknown-mode fallback, and next-turn profile persistence.
- Context-diversity validation: default greedy preservation, optional bounded MMR replacement of redundant nodes, shared weighted/PPR selector behavior, token-budget enforcement, and invalid-parameter fallback.


- Historical Node.js Embedding/Hybrid validation: OpenAI-compatible `/embeddings` wire shape, response-order normalization, persistent SQLite schema v3, content-hash incremental reuse, single-node re-embedding, model dimension protection, exact cosine ranking, deterministic RRF fusion, pure semantic candidate seeding into Attention, unconfigured-provider fallback, shared cognition-profile configuration, Agent next-turn async Hybrid routing, and CLI Hybrid search.


- Go LSP rename validation: `textDocument/rename`, guarded text-only WorkspaceEdit application, workspace/symlink containment, whole-edit prevalidation, atomic multi-file write/rollback, and Agent write-tool integration. Go does not currently expose `textDocument/codeAction`, `codeAction/resolve`, `workspace/executeCommand`, or LSP file-resource operations.
- Historical Node.js LSP refactoring validation (not Go production acceptance): `textDocument/codeAction`, optional `codeAction/resolve`, `workspace/executeCommand` + `workspace/applyEdit`, file-resource operations, UTF-16 WorkspaceEdit handling, and command-backed action tests. These tests exercise retained Node.js reference code only.


- Go session-worktree validation: managed path confinement, per-session branch creation, Agent/shell workspace isolation, main-workspace cleanliness, session git status/diff, overlap conflict detection, dirty-target and overlapping-file handoff blocks, safe commit apply, forced removal/discard, and CLI attach/apply-confirmation/remove lifecycle.
- Go Skills validation: global/project layered registry, project override semantics, enable/disable state, bounded SKILL.md parsing, prompt injection into Go Agent execution, and CLI save/list/show/enable/disable/delete lifecycle.


- Governor-scheduler validation: opt-in disable gate, revision-delta and cooldown debounce, pressure triggers, deterministic no-Curator path, explicit Curator opt-in, persistent pending plan across scheduler instances, deterministic `autoApplySafe` tier/archive application, Curator auto-apply suppression, no-safe-change pending preservation, journal entries, dry-run preservation, graph-revision stale-plan rejection, Agent-completion invocation, scheduler-error isolation, and CLI run/status/apply/clear lifecycle.
- Historical Node.js Skills validation: global/project override semantics, persisted enable state, bounded prompt generation, main Agent prompt injection, delegated Subagent propagation, and isolated CLI save/list/show/enable/disable/delete lifecycle.


- Cognitive-routing benchmark validation: 12 labeled workloads spanning quick edits, visual engineering, writing, comparative research, deep debugging, production migration risk, dependency lookup, historical regression analysis, repeated-failure ultrabrain escalation, and distributed-performance investigation. The benchmark checks Category, Think decision, minimum/exact effort, and retrieval direction through the production deterministic router, and is available as `lcx cognition benchmark --strict` without any model/API cost.
- External routing calibration validation: `lcx cognition benchmark --prompt` emits the same unlabeled canonical routing rubric used by runtime Decision questions. A captured local OMP run with `local/deepseek-v4.1-flash` on 2026-09-26 scored 12/12 against the current fixture; the JSONL artifact lives at `benchmarks/predictions/deepseek-v4.1-flash-2026-09-26.jsonl` and is re-scored in CI. This validates one generative-model calibration sample, not live Jev/Laya and not the full DeepSeek coding workflow.

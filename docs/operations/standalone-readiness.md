# Standalone coding-agent readiness

> **Go-only production policy (Owner decision, 2026-11-11):** Go is the sole production Runtime. This matrix contains historical Node.js evidence from earlier development stages. Node-only results are historical reference, not current Go acceptance evidence or a Node/Go parity target. Use Go source, Go tests, and the current Core release gates for production decisions. Cognitive Core v1.0 (`0014`–`0017`+) and ADR-0030 Slices A–E (`0051`–`0056`, `Host API 1.25`) are merged in `main`; rows below retain dated historical evidence boundaries.

This is a mixed-era inventory. [Go runtime evidence](go-runtime-evidence.md) maps current mechanisms to source. A historical “Ready” row is not a certificate for a new build.

A feature being present in source code is not enough. Readiness claims require an automated or real-model proof that exercises the same execution path.

## Native candidate readiness (Slice A)

Schema 0051 and Host 1.21 support one manually approved native order. Checks require an available OS sandbox and pinned dependencies. On macOS, Seatbelt denies access by default. Linux requires a working `bwrap`, user namespaces and private checkout/scratch mounts visible after the `/tmp` tmpfs mount; verify these on Linux CI before merge. No unsandboxed fallback. A verified candidate is a local Git ref, not a delivery or main-checkout update.

Schema 0052 and Host 1.22 add manual publication to a non-checked-out ref. Three-way synthesis requires Git ≥ 2.38 with `merge-tree --write-tree`; external drivers are refused. A dirty main checkout does not block publication. Applying needs a separate confirmation, clean checkout and no ignored-name collisions. `refs/lcx/*` are local, not confidential: Core pushes only an explicit branch; an external `git push --mirror` can export them. Retain refs by default. `runtime.Engine.CollectDeliveryRefs` requires an explicit retention interval, completed Goal, recorded application and no unresolved obligation. It does not run Git GC or erase history.

Schema 0053 / Host 1.23 supports a single delegated slot. An OMP worker requires exclusive workspace admission. After a crash, inspect Target holds even if the Home is gone. A cancelled ticket is not exit evidence. A stopped native worker can leave its own checkout quarantined; unresolved OMP effects still exclude new work. Cleanup does not prove usage. Downgrade refuses unresolved holds or new accounting, command or authorization data that would be lost.

Schema 0054 / Host 1.24 admits up to eight members per batch, with up to four concurrent workers per Home. A cold managed Target is shared until the last reference drains; it is never exposed as a foreground attachment. Replay the same command ID after a lost response. Preserve batch history and delivery cursors: DOWN refuses to erase them.

Schema 0055 / Host 1.25 adds roster seats, blind review and trusted per-image fallback. Leave temporary disk space for the artifact copy. Downgrade refuses to discard new evidence. An image-free model requires an explicitly trusted `@vision` chain for fallback; missing capacity fails before the first image.

## Readiness matrix by evidence scope

| Area | Implementation | Validation | Readiness note |
|---|---|---|---|
| Durable Sessions / resume | Complete | Core CI + WAL cross-process tests | Ready |
| Bounded long-task context | Go: budgeted input window | `internal/agent/send.go` and `TestLoopWorkflowAndWindowedTranscript` | The 20-tool-round and Qwen3 graph-memory VM proofs were Node-only; neither qualifies Go |
| SQLite WAL / restart persistence | Complete | Core CI, integrity/checkpoint/concurrency tests | Ready |
| Large-repository lexical/symbol retrieval | Complete | 100k-node FTS5/symbol benchmark | Ready for exact/symbol-heavy lookup |
| Semantic/vector retrieval | Historical Node.js reference only | Historical Node tests and benchmarks | Not a Go production capability claim; Go semantic retrieval requires separate implementation and validation. |
| Workspace read/search/write tools | Complete | Core CI, including bounded batch `read_files` | Ready |
| Atomic multi-file patching | Complete | Batch validation/ambiguity/traversal tests | Ready |
| Shell execution | Complete | async/timeout/process-tree/cancel tests | Ready |
| Live shell stdout/stderr | Complete | pre-completion streaming + Agent/TUI event tests | Ready |
| Agent cancellation / resume | Historical Node evidence | AbortSignal, TUI, SIGINT/SIGTERM tests | Require separate target Go cancellation and resume receipts |
| Permission policy tiers | Complete | dedicated policy tests; unknown policy fails closed | Ready: read-only/workspace/full have distinct scope semantics |
| LSP definition/references/symbols/hover/diagnostics | Complete | isolated LSP harness | Ready for navigation/diagnostics |
| LSP rename | Complete (Go) | Go `internal/lsp` harness + guarded atomic text WorkspaceEdit + Agent-tool tests | Ready for guarded symbol rename; Go applies text edits only and refuses LSP resource operations |
| LSP Code Actions (`textDocument/codeAction`) | Not implemented (Go) | No Go request handler, Agent tool, or CLI command; implementation and tests exist only in retained Node.js reference source | Not a Go production capability; preserve as a possible Go backlog item, not as completed functionality |
| MCP stdio/HTTP | Complete | modern + legacy fallback harness | Ready |
| Focused Subagents | Complete | durable isolated Session tests | Ready |
| Parallel Sessions | Complete | overlap assertion + mutation safety gate | Ready |
| Full-screen TUI | Complete baseline | frame/session/events/cancel/live-output tests | Usable; richer navigation/scrolling remains UX work |
| Provider abstraction | Complete | provider tests + real local endpoint health | Ready |
| Workflow Contract / deterministic gates | Complete baseline | condition/runtime + Agent completion/tool-boundary + CLI human-gate tests | Ready baseline: Facts/Action/Route/Outcome/Gate with durable resume |
| Real local-model coding task | Historical Node run | Qwen3 4B VM run `35549612505`: edits, 2/2 tests and independent rerun | Not a live Go coding gate |
| Real DeepSeek V4 coding | Adapter complete | Not yet verified with working credentialed route | Evidence gap |
| Cognitive Git | Complete for cognitive graph | Core CI | Ready for cognition history |
| Session ↔ real Git worktree isolation | Complete Go baseline | Go runtime lifecycle, Agent workspace routing, shell isolation, status/diff, overlap-conflict and safe handoff/apply tests; Go CLI lifecycle tests | Ready optional baseline for isolated Go sessions; not the same as Cognitive-Git branch ↔ worktree transactional binding |
| Workspace rollback after arbitrary shell mutation | Partial | Worktree-session isolation/removal tests | Worktree sessions can be discarded safely; local-session arbitrary shell mutation still has no whole-run rollback |
| Skills layer | Go baseline | Go layered registry, Agent prompt, and CLI lifecycle tests | Current Go implementation; Node-era evidence is excluded from Go acceptance. |
| Vision/browser tools | Not implemented | None | Gap |
| Adaptive cognitive routing / Think mode | Historical Decision/Category Router; retired from Go in M2.3 | The 12-case benchmark and 12/12 calibration were historical Node-path evidence | No current Go Router or pending Jev/Laya validation. Catalog failover and per-model health remain separate |
| Decision Layer + Category model chains | Historical Node.js reference; Go capabilities listed separately below | Historical Node test evidence | Do not count Node implementation or tests as current Go production capability. |
| Persistent Work Units | Implemented baseline | dependency/evidence/verification/final-answer gate tests | Ready experimental baseline |
| Hot/warm/cold storage metadata | Implemented baseline | SQLite schema-v3/backfill/access/compaction tests | Logical graph remains intact; physical tier separation is not claimed |
| Graph Governor | Read-only analysis, planning and validation; separate host-selected lifecycle writes | [Governor planning](../../runtime/governor.go) and [host lifecycle](../../runtime/cognitive_lifecycle.go) | The Curator is refused before a model call. One owner, a reason and matching revisions are required for lifecycle changes; branch, promotion and epoch proposals are not applied. |
| Go cognitive-control baseline | Removed in M2.3 (`09d83f8b`, [ADR-0004](../adr/0004-m23-model-runtime-decisions.md)) | Historical Go CI before M2.3: shared profile, System One HTTP, bounded generative Decision fallback, retrieval confidence/relation gates, Category failover/circuit, dynamic Think effort, Work Unit gates | The shared profile, System One (Jev/Laya) HTTP, Decision fallback, Router and Category chains are not current Go capabilities. Work Unit gates remain (Persistent Work Units row). |

## Primary-agent evidence gates

LumenCortex may be described as a primary standalone coding agent only when all mandatory gates below remain green.

1. **Core correctness** — supported Go toolchain CI, Go unit/integration tests, build, and vet pass.
2. **Storage durability** — SQLite WAL, restart/reopen, cross-process Session writes and integrity checks pass.
3. **Long-horizon memory** — require evidence from the applicable Go build. The retired Node graph-memory workflow is historical only.
4. **Coding mutation** — a real model runs failing tests, edits implementation files, reruns tests and passes an independent verifier without changing the tests.
5. **Observability** — long-running shell commands stream stdout/stderr while still executing.
6. **Interruption safety** — provider and shell work can be cancelled; the Session is persisted as interrupted and remains resumable.
7. **Repository intelligence** — indexed search and LSP harnesses pass.
8. **Extensibility** — MCP and Subagent harnesses pass.

The real coding workflow is intentionally stricter than a model-generated final answer. It requires:

```text
initial tests fail
        ↓
real model uses coding tools
        ↓
implementation files change
        ↓
independent Go test suite passes
        ↓
test-file SHA256 hashes are unchanged
        ↓
persisted Session contains shell + edit tool evidence
```

## Important non-claims

Passing the readiness gates does not mean LumenCortex has every feature of a mature IDE or terminal coding product.

In particular, the current architecture does not yet claim:

- mandatory Git worktree isolation for every Agent run; the Go runtime supports explicit per-session worktrees, but local sessions remain valid,
- whole-run rollback of arbitrary local-session workspace changes produced by shell commands,
- Go LSP Code Actions (`textDocument/codeAction` / `codeAction/resolve` / `workspace/executeCommand`) and LSP file-resource operations are not implemented or claimed; Go main supports guarded rename text edits only,
- semantic/vector retrieval in Go; exact-cosine/RRF evidence belongs to the historical Node.js reference and is not a Go production capability,
- vision/browser automation,
- polished terminal navigation equivalent to mature editor-grade TUIs,
- broad multi-model calibration of current Go behavior; the historical 12/12 routing sample is not such a calibration,
- model Curator execution or autonomous application of Governor plans,
- separate physical hot/warm/cold data stores or destructive cognitive GC (not currently claimed),
- broader provider-specific reasoning controls or automatic Cortex Epoch execution.

These are tracked as explicit product gaps rather than being inferred from the existence of generic shell or MCP tools.

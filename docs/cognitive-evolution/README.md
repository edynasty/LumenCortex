# LumenCortex Cognitive Evolution

A living design tree for LC's cognitive architecture: theory, audit, designs, prototypes and experiments, revised by evidence.

- **Phase 4 ECA Candidate Branch:** `research/cognitive-eca`, worktree `wt/cognitive-eca` (inherited from `research/cognitive-evolution@ae33f58`, base Core `main@d0e631d`, zero edits outside `internal/cogevo/` and `docs/cognitive-evolution/` relative to `ae33f58`).
- **Audit Freeze Handoff:** Start at **[16 — Phase 4 ECA Freeze & Audit Handoff](16-phase4-eca-handoff.md)** and **[11 — Dual-Review Unified Response Ledger](11-dual-review-response-ledger.md)** (for **Opus 5.5 xhigh** & **Astra 6.1** independent review). Nothing here is wired into a production path, merged, pushed, or released; production changes go through [14](14-core-2.0-integration.md) and explicit Owner decisions.

## Read in this order

| Doc | Content | Status |
|---|---|---|
| [16](16-phase4-eca-handoff.md) | **Phase 4 ECA Freeze & Independent Audit Handoff** (commit separation, checksums, repro commands, honest non-claims) | **FROZEN FOR AUDIT** |
| [11](11-dual-review-response-ledger.md) | **Unified Dual-Review Response Ledger** (Astra `CE-01..CE-18`, §10 source checks, Carbon self-corrections `S-1..S-5`, conflict adjudications) | `PROPOSED_PHASE4_CANDIDATE` |
| [00](00-vision-and-principles.md) | Vision, what the Framework can and cannot do, principles, status vocabulary | PROPOSED |
| [01](01-theoretical-foundations.md) | Cognitive theories + Phase 4 §7 ECA normative layer with strict `ANALOGY / HYPOTHESIS / OFFLINE_PROTOTYPED / UNPROVEN` grading (`CE-18`) | `PROPOSED_PHASE4_CANDIDATE` |
| [02](02-current-architecture-audit.md) | Audit of the seven-domain Cognitive Core at `d0e631d`: claims, implementation, use in real runs, over-design, gaps | Snapshot |
| [03](03-reference-research.md) | Horon, OMP, Claude Code, Codex, OpenCode, Letta, A-Mem, Mem0, graph memory, raw-session tools, benchmarks | Done for round 1 |
| [04](04-target-architecture.md) | **ECA Unified Target Architecture**: L1–L4 four-layer closed loop, 7-Domain ↔ ECA capability map, Keep/Simplify/Replace/Defer disposition | `PROPOSED_PHASE4_CANDIDATE` |
| [05](05-memory-architecture.md) | **L1 Episodic Evidence & 3-Tier Cognitive Navigation**: centered 4 KiB bounded read (`CE-03`), atomic fence swap (`CE-13`), pure-Go `GitBlobSHA1` (`ID-08`) | `PROPOSED_PHASE4_CANDIDATE` |
| [06](06-attention-architecture.md) | **L3 Attention & NEVI**: 6-arm control matrix, 3-class etiology, `CE-17` refusal stratification; counterfactual utility explicitly `UNPROVEN` | `PROPOSED_PHASE4_CANDIDATE` |
| [07](07-learning-architecture.md) | **L4 Adaptive Learning & `DiagnosticRepairSchema`**: contrastive episodes, mandatory read-only probes, zero-second-store `ExperienceProposal` parity, Simpson's Paradox confounding proof | `PROPOSED_PHASE4_CANDIDATE` |
| [08](08-typed-cognitive-hint-channel.md) | **Typed Cognitive Hint Channel**: `OriginCognitiveHint`, 6 hard invariants, `ID-10` production block, KV-cache cost paradox (`uncached_tail_typed_hint` vs self-rejected mid-prefix TTL) | `PROPOSED_PHASE4_CANDIDATE` |
| [09](09-belief-revision.md) | **L2 Epistemic State & Bounded `RecheckDNF`**: 4-algorithm comparison, `ObsExists` (`CE-09`), strict orthogonal conjunctive privacy propagation | `PROPOSED_PHASE4_CANDIDATE` |
| [10](10-metacognition.md) | **L3 Metacognition & Soft Completion Grounding**: 4-axis orthogonal states, `BlocksCompletion=false`, normal-iteration counterexample (`6.25` vs `6.15`) | `PROPOSED_PHASE4_CANDIDATE` |
| [12](12-governance-and-safety.md) | Governance & safety rules `G1–G13` (incl. Phase 4 Privacy-vs-Logic supremacy, `ID-10` gate, no auto-prune / no auto-high-risk / no unauthorized hard completion gate) | `PROPOSED_PHASE4_CANDIDATE` |
| [13](13-experiment-methodology.md) | Claim levels, pre-registration, data, statistics, copied events, Phase 4 §8 guards (`CE-01` `UNVERIFIABLE` DB rule, `CE-02` retrospective vs prospective, `CE-05/06/08/10/12/14/15`) | `PROPOSED_PHASE4_CANDIDATE` |
| [14](14-core-2.0-integration.md) | Core 2.0 overlap, Host Contract v1 boundary, Integration Dependencies `ID-01..ID-14`, conflict-free `merge-tree` vs `feat/core-host-contract-v1@9ccc2007` | `PROPOSED_PHASE4_CANDIDATE` |
| [15](15-implementation-roadmap.md) | Research questions, experiment registry (incl. `EXP-010`, `EXP-002-R`), module disposition, Phase 4→5 milestones | `PROPOSED_PHASE4_CANDIDATE` |
| [decisions/](decisions/README.md) | Owner decision register (`D-01..D-07` aligned verbatim + `D-08..D-10`) and local research decisions (`LD-01..LD-20`) | Awaiting Audit & Owner |
| [experiments/](experiments/) | Offline: `EXP-001`, `EXP-003`, `EXP-005`, `EXP-006`, `EXP-008`, `HOOK-PROBE`, **[`EXP-010`](experiments/EXP-010-eca-l1-l4-offline-validation.md)** (`exp010-results.json`). Online (**explicitly `NOT_READY`**): [`EXP-002-R`](experiments/EXP-002-R-cognitive-control-and-learning.md) (superseding [`EXP-002`](experiments/EXP-002-memory-in-the-loop.md)) | Per report |

## Main findings of round 1

1. **The seven domains share a well-guarded evidence substrate but do not form a loop.** Every path from stored experience back to a decision, except the Task State block, is a tool the model must decide to call. In TB2 (fresh single-thread workspaces, so memory had little to offer) `recall` was called in 17 / 254 sessions, all returning nothing, and the Experience and `assess_cognition` tools were never called; the one multi-thread run (ADR-0010 B3) needed a tool-description change before the model used `recall` ([02](02-current-architecture-audit.md) §4–5).
2. **The episodic record is unreachable by retrieval.** `recall` ranks goal, brief, notes, resolution and final answer only; tool calls and results are never ranked. Curated fields contained 6 of 2,698 error lines and 0 of 1,767 commands verbatim on TB2 ([EXP-001](experiments/EXP-001-session-log-retrieval.md) H1, R4).
3. **A raw evidence lane fixes reachability offline** (TB2 error queries: right session first for 85–90% vs 13–28% with `recall`, five query draws), **does not replace curated recall** for topic queries, **must not be fused** with it, and **must abstain**, for which lexical coverage is a weak signal: it may gate a pulled result, never an unrequested push. The first TB2 numbers were inflated by runtime deadline text in every error query; EXP-001 R4 corrected them and keeps the superseded record.
4. **The missing cognitive mechanisms are triggers and an evidence lane**, not new memory types. Core already has a cache-stable seam for pushing retrieved evidence: `AfterToolCall` lifecycle hook feedback ([04](04-target-architecture.md) §4.1). The behaviour monitor proposed in round 1 was tested and **rejected** in its identical-repeat form: LC's TB2 agents almost never re-run an identical failing call (no failed trial reaches three, 0/90 over both splits), and after a failure the next call of the same tool usually differs and succeeds ([EXP-003](experiments/EXP-003-repeated-failure-monitor.md)). Its failure signature (precision 0.957 on blinded labels) is kept as an identity for de-duplication and learning ([10](10-metacognition.md)).
5. **Nothing measured here is a task-level result.** EXP-002 (model in the loop) needs Owner approval ([decisions](decisions/README.md) D-05).

## Findings of round 2 (offline)

6. **Storage of the evidence index is a resource choice, not a correctness one.** A hashed postings table in the workspace database and an in-process index rank identically and purge exactly; the in-process index needs no migration and queries 3–4× faster, the table costs 3× the text on disk and misses the write bar at 400 MB. Recommended: the in-process index (D-02, [EXP-006](experiments/EXP-006-evidence-index-storage-and-abstention.md)).
7. **Lexical coverage cannot tell a missing memory from a common-word match.** The abstention rule chosen on dev left 19% (tb2) and 31% (omp) of held-out no-answer queries with a false hit. Coverage stays a cost gate; the result names query terms that occur in no record (LD-10).
8. **Belief revision works when support is recorded, not inferred.** A read-time recheck over cites, checks and provenance matches an independent oracle on 270,173 of 270,173 items; inferring support lexically (precision 0.717) and treating a later call on a note's basis as a revision signal (1 of 60) fail. The bottleneck is the input: about half of the `note_write` calls that passed cites in real runs were refused for a cite (83 of 170 dev, 39 of 72 test), mostly because computing it needed `git` ([09](09-belief-revision.md), [EXP-005](experiments/EXP-005-evidence-binding-and-propagation.md)).
9. **The push seam has side effects on `main`.** Hook feedback appended to a JSON result reached the Workflow observer: a result condition could no longer find its field, and a content condition could match the feedback's own words, completing a workflow for a command that exited 1. Both are fixed on this branch and offered as ID-09, with an independent review PASS ([HOOK-PROBE](experiments/HOOK-PROBE.md), [14](14-core-2.0-integration.md)).
10. **Copied transcripts are not new events.** A resumed OMP session repeats its source's tool calls; counting them as new turned EXP-008's first omp test into a measurement of the agent's own past. The rule is now in [13](13-experiment-methodology.md) §3, and EXP-008 and EXP-003 were re-run under it on a frozen corpus ([CORPUS-F1](experiments/CORPUS-F1.md)). EXP-003's decisions did not change.
11. **An error-triggered push is cheap, and its gates carry its precision.** On the frozen corpus, pushes take 0.009 of the bytes a session reads on tb2 and 0.0002 on omp (bar 0.02, H-ATT-1). The best-ranked unit for the failure line is useful for at most 1 push in 10. With the identity and resolution gates, two labellers judge 0.48–0.93 of pushes useful. On omp the share is 0.550, above the 0.5 bar but with a lower bound below it (weak). On tb2 it depends on the labeller, and most pushes answer LumenCortex's own `note_write` errors ([EXP-008](experiments/EXP-008-error-triggered-push.md)). The push arms go to EXP-002. Whether the model follows a push is not known.

## Code

| Path | Content |
|---|---|
| `internal/cogevo/sessionlog` | Exchange/message/session units from `session_messages`, LC and code-aware tokenizers, BM25 index with coverage (append-only growth, term statistics), RRF, supersession reorder; tests pin tokenizer parity with `internal/threadctx` |
| `internal/cogevo/evindex` | Evidence index as hashed postings tables in SQLite: build, incremental write, purge, BM25 search with parity to `sessionlog` (EXP-006) |
| `internal/cogevo/cmd/retrieval-exp` | EXP-001 and EXP-006 harness: synthetic world generator, real-corpus loaders, methods incl. `threadctx.Recall` baseline, metrics, bootstrap, abstention on a dev/test split, storage arms, agent-exploration simulator; `embed.py` embedding baseline; `split_lists.py` post-hoc A1 |
| `internal/cogevo/corpus` | Shared loaders: LC trial databases (call outcomes, trial task and reward) and OMP transcripts (with subagent children); salted SHA-256 split; tool-call lineage (copied calls belong to the earliest session) |
| `internal/cogevo/monitor` | Failure signature (argument normalization, error class), 2/3 ladder, replay over runtime outcomes; counterexample tests |
| `internal/cogevo/cmd/monitor-exp` | EXP-003 harness: task-keyed dev/test split, copied-call drop, arms, base rates, what-followed classes, loop cost, blinded pair draws and scoring |
| `internal/cogevo/belief` | Support graphs and the read-time recheck, generated graphs with an independent oracle, lexical binder, basis trigger (EXP-005) |
| `internal/cogevo/cmd/belief-exp` | EXP-005 harness: Part A against the oracle, Parts B/C over stored notes, label views and scoring |
| `internal/cogevo/attention` | Error-triggered precedent push: cue and class, gates (identity, resolution, de-duplication), rendering ≤ 1,024 B, chronological replay (EXP-008) |
| `internal/cogevo/cmd/attention-exp` | EXP-008 harness: arms, cost and self-resolution measures, label draw and scoring |
| `internal/cogevo/cmd/lineage-exp` | Census of copied tool calls and lineages across the corpora and the experiments' splits |
| `internal/cogevo/eca` | **Phase 4 ECA L1–L4 prototypes**: `l1_navigator.go` (3-tier nav, centered 4 KiB read, atomic fence swap, pure-Go `GitBlobSHA1`), `l2_epistemic.go` (`EvalBoundedDNFWithPrivacy` + 3 baselines), `l3_metacog.go` (6-arm control matrix, `CE-17` refusal stratification, 4-axis soft completion grounding), `hint_channel.go` (`OriginCognitiveHint`, 6 invariants, KV-cache cost simulator), `l4_learning.go` (`DiagnosticRepairSchema`, `ExperienceProposal` adapter, Simpson's Paradox confounding benchmark) |
| `internal/cogevo/cmd/eca-exp` | **EXP-010 harness**: runs all 5 controlled offline, ablation & counterexample suites (`exp010-results.json`, ~6.7 s, 0 paid calls) |

The only change outside `internal/cogevo` and `docs/cognitive-evolution` is the ID-09 fix (`internal/agent/loop.go`, `internal/agent/callback.go`) with its probe and regression in `runtime/hook_feedback_probe_test.go`.

## Reproduce

Each report's Results section gives its commands and frozen commit: EXP-001 [§9](experiments/EXP-001-session-log-retrieval.md), EXP-003 [§7](experiments/EXP-003-repeated-failure-monitor.md), EXP-005 [§7](experiments/EXP-005-evidence-binding-and-propagation.md), EXP-006 [§7](experiments/EXP-006-evidence-index-storage-and-abstention.md), EXP-008 [§8](experiments/EXP-008-error-triggered-push.md). Synthetic runs need no data; tb2 and omp runs read local databases and session files read-only and write transcript-derived rows to a private directory outside the repository.

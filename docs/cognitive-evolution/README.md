# LumenCortex Cognitive Evolution

A living design tree for LC's cognitive architecture: theory, audit, designs, prototypes and experiments, revised by evidence. Branch `research/cognitive-evolution`, worktree `wt/cognitive-evolution`, base Core `main` `d0e631d`. Nothing here is wired into a production path; production changes go through [14](14-core-2.0-integration.md) and an Owner decision.

## Read in this order

| Doc | Content | Status |
|---|---|---|
| [00](00-vision-and-principles.md) | Vision, what the Framework can and cannot do, principles, status vocabulary | PROPOSED |
| [01](01-theoretical-foundations.md) | Cognitive theories graded for evidence and for transfer to frozen-weight LLM agents; adopt / adapt / reject; hypotheses | RESEARCHING |
| [02](02-current-architecture-audit.md) | Audit of the seven-domain Cognitive Core at `d0e631d`: claims, implementation, use in real runs, over-design, gaps | Snapshot |
| [03](03-reference-research.md) | Horon, OMP, Claude Code, Codex, OpenCode, Letta, A-Mem, Mem0, graph memory, raw-session tools, LongMemEval / LoCoMo / BEAM; per-source details in [references/](references/) | Done for round 1 |
| [04](04-target-architecture.md) | Target architecture v0: one loop over the existing substrate; attention controller, authority tiers; the repeated-failure monitor is rejected (EXP-003) | HYPOTHESIS |
| [05](05-memory-architecture.md) | Memory architecture: raw evidence lane next to curated recall, abstention, supersession, storage and privacy, memory formation | Evidence lane PROTOTYPED, supported offline |
| [10](10-metacognition.md) | Metacognition: external grounding (kept), identical-repeat notice (rejected by EXP-003), failure signature as a primitive, false completion as the next question (EXP-009) | Mixed, per part |
| [13](13-experiment-methodology.md) | Claim levels, pre-registration, data, statistics, model-run rules | PROPOSED |
| [14](14-core-2.0-integration.md) | Overlap with Core 2.0, Host Contract v1, Integration Dependencies ID-01..08 | PROPOSED |
| [15](15-implementation-roadmap.md) | Research questions, experiment registry, next batch, EXP-002 protocol draft, milestones | PROPOSED |
| [decisions/](decisions/README.md) | Owner decision package 1 (D-01..D-07) and local research decisions | Awaiting Owner |
| [experiments/](experiments/) | [EXP-001](experiments/EXP-001-session-log-retrieval.md) raw session-log retrieval vs `recall`; [EXP-003](experiments/EXP-003-repeated-failure-monitor.md) repeated-failure monitor; both offline, with committed aggregates | Done |

Documents 06–09 and 11–12 (attention, reasoning, learning, belief revision, executable memory, governance) are written when their first experiment has a result; their current design content lives in [04](04-target-architecture.md) §4 and [15](15-implementation-roadmap.md) §3.

## Main findings of round 1

1. **The seven domains share a well-guarded evidence substrate but do not form a loop.** Every path from stored experience back to a decision, except the Task State block, is a tool the model must decide to call. In TB2 (fresh single-thread workspaces, so memory had little to offer) `recall` was called in 17 / 254 sessions, all returning nothing, and the Experience and `assess_cognition` tools were never called; the one multi-thread run (ADR-0010 B3) needed a tool-description change before the model used `recall` ([02](02-current-architecture-audit.md) §4–5).
2. **The episodic record is unreachable by retrieval.** `recall` ranks goal, brief, notes, resolution and final answer only; tool calls and results are never ranked. Curated fields contained 6 of 2,698 error lines and 0 of 1,767 commands verbatim on TB2 ([EXP-001](experiments/EXP-001-session-log-retrieval.md) H1, R4).
3. **A raw evidence lane fixes reachability offline** (TB2 error queries: right session first for 85–90% vs 13–28% with `recall`, five query draws), **does not replace curated recall** for topic queries, **must not be fused** with it, and **must abstain**, for which lexical coverage is a weak signal: it may gate a pulled result, never an unrequested push. The first TB2 numbers were inflated by runtime deadline text in every error query; EXP-001 R4 corrected them and keeps the superseded record.
4. **The missing cognitive mechanisms are triggers and an evidence lane**, not new memory types. Core already has a cache-stable seam for pushing retrieved evidence: `AfterToolCall` lifecycle hook feedback ([04](04-target-architecture.md) §4.1). The behaviour monitor proposed in round 1 was tested and **rejected** in its identical-repeat form: LC's TB2 agents almost never re-run an identical failing call (no failed trial reaches three, 0/90 over both splits), and after a failure the next call of the same tool usually differs and succeeds ([EXP-003](experiments/EXP-003-repeated-failure-monitor.md)). Its failure signature (precision 0.957 on blinded labels) is kept as an identity for de-duplication and learning ([10](10-metacognition.md)).
5. **Nothing measured here is a task-level result.** EXP-002 (model in the loop) needs Owner approval ([decisions](decisions/README.md) D-05).

## Code

| Path | Content |
|---|---|
| `internal/cogevo/sessionlog` | Exchange/message/session units from `session_messages`, LC and code-aware tokenizers, BM25 index with coverage, RRF, supersession reorder; tests pin tokenizer parity with `internal/threadctx` |
| `internal/cogevo/cmd/retrieval-exp` | EXP-001 harness: synthetic world generator, real-corpus loaders (LC SQLite read-only, OMP JSONL), methods incl. `threadctx.Recall` baseline, metrics, bootstrap, abstention sweep, agent-exploration simulator; `embed.py` embedding baseline; `split_lists.py` post-hoc A1 |
| `internal/cogevo/corpus` | Shared loaders: LC trial databases (call outcomes, trial task and reward) and OMP transcripts (with subagent children) |
| `internal/cogevo/monitor` | Failure signature (argument normalization, error class), 2/3 ladder, replay over runtime outcomes; counterexample tests |
| `internal/cogevo/cmd/monitor-exp` | EXP-003 harness: task-keyed dev/test split, inherited-call drop for forked subagents, arms, base rates, what-followed classes, loop cost, blinded pair draws and scoring |

## Reproduce

EXP-001: [§9](experiments/EXP-001-session-log-retrieval.md). EXP-003: [§7](experiments/EXP-003-repeated-failure-monitor.md). Synthetic runs need no data; tb2 and omp runs read local databases and session files read-only and write per-query or per-pair rows to a private directory outside the repository.

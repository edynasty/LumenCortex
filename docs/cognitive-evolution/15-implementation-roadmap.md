# 15 — Research and implementation roadmap

- **Status:** PROPOSED. Date 2026-12-01. Revised after every experiment.
- **Method:** Problem → Theory → Design → Prototype → Experiment → Revision for each module ([13](13-experiment-methodology.md)). Offline mechanism work proceeds without asking; model-in-loop work waits for an approved protocol and budget; production integration waits for a FROZEN decision and the dependencies in [14](14-core-2.0-integration.md).

## 1. Core research questions

| ID | Question | Why it matters | Where answered |
|---|---|---|---|
| RQ1 | Is raw visible history a better evidence base than curated summaries? | Decides what memory *is* in LC | EXP-001 (offline: yes for evidence queries, no for topic queries); EXP-002 (task level) |
| RQ2 | Does a reachable memory change task outcomes, or only retrieval metrics? | Separates mechanism from benefit | EXP-002 |
| RQ3 | Why does the agent not use the memory it has, and does event-triggered retrieval fix that without noise? | TB2 (single-thread): 6.7% `recall` use, 0 Experience calls; B3 needed a prompt change | EXP-002, EXP-003 |
| RQ4 | How should retrieval abstain on large histories? | Raw retrieval without θ is as noisy as today | EXP-006 |
| RQ5 | How often does the agent repeat a failing action, and can a deterministic monitor detect it with a low false-alarm rate? | Perseveration is a costly failure class; nothing observes it today | EXP-003 |
| RQ6 | Can a failed check or contradicting result revise dependent notes and claims automatically and exactly? | Stale beliefs persist today | EXP-005 |
| RQ7 | Is LC learning, or replaying verified macros? Can abstracted procedures transfer without over-generalizing? | Experience transfer is unmeasured | EXP-004 |
| RQ8 | How do two problems that look different get recognized as the same? (failure signature vs error class vs task family) | Basis for transfer and for the monitor | EXP-003, EXP-004 |
| RQ9 | How much working state helps, and where should it sit in the prompt? | Task State cost is paid on every request | EXP-007 |
| RQ10 | What is the cheapest storage for the evidence index that fits the Engine budget? | Production feasibility | EXP-006 |
| RQ11 | Do validated lessons survive a model change? | Substrate drift (P10) | Later, needs approval |
| RQ12 | Which time base (wall clock, task count, commits) predicts staleness? | Ranking decay and freshness | EXP-006 (offline), later model runs |

## 2. Experiment registry

| ID | Hypotheses | Level | Data | Model calls | Status | Order |
|---|---|---|---|---|---|---|
| EXP-001 | H-EP-1, H-SEG-1, H-CUE-1, H-SEM-1 | L2 | synth, tb2 (260 DBs), omp (285 sessions) | 0 | **Done**, revised R4 after challenge review ([report](experiments/EXP-001-session-log-retrieval.md)) | — |
| EXP-003 | H-EF-1, H-META-1 | L2 | tb2, omp transcripts | 0 | Next | 1 |
| EXP-006 | Storage, θ on a dev split, intent supersession, large-history abstention, command units, time base | L2 | tb2, omp, new synth seed | 0 | Next | 2 |
| EXP-005 | H-BR-1 | L1/L2 | Task State + claims fixtures; tb2 notes that cite failed checks | 0 | Next | 3 |
| EXP-002 | H-GW-1, RQ2, RQ3 | L3 | Purpose-built continuation tasks (§4), not TB2 | Yes | **Needs Owner approval** (decision D-05) | 4 |
| EXP-004 | H-PROC-1, H-SOAR-1, H-CLS-1 | L2 then L3 | Archive mining of repeated task families; then model runs | Later | Planned | 5 |
| EXP-007 | H-WM-1 | L3 | Same task set as EXP-002 | Yes | Planned, needs approval | 6 |

### 2.1 EXP-003 — Repeated-failure monitor, offline (next)

- **Question.** RQ5, RQ8.
- **Design under test.** [04](04-target-architecture.md) §4.2: signature $\sigma = (\text{tool}, \mathrm{norm}(\text{args}), \mathrm{class}(r))$ and the 2/3 ladder.
- **Data.** Every tb2 and omp session, replayed in order; subagents per child session.
- **Measures.** Base rate of runs with $n_\sigma \ge 2$ and $\ge 3$; for each repeat, whether a later identical action succeeded (flaky — monitor false alarm) or the agent changed strategy (natural recovery) or the run ended failed (monitor opportunity); turns and bytes spent inside repeat loops; outcome of runs with and without loops (TB2 reward where available, as correlation only).
- **Ablations.** $\mathrm{norm}$ off (exact args); $\mathrm{class}$ = tool exit status only; near-duplicate args by token Jaccard ≥ 0.8 instead of normalized equality.
- **Falsifier.** If fewer than ~5% of failed runs contain a repeat loop, or more than half of second repeats succeed unchanged, the monitor does not earn a push and stays a metric.
- **Code.** `internal/cogevo/monitor` + a replay command; unit tests for $\mathrm{norm}$ with counterexamples (temp paths, PIDs, timestamps).

### 2.2 EXP-006 — Retrieval follow-up, offline

Dev/test split of the EXP-001 query sets fixed before any run (half the tb2 tasks and omp sessions for dev). θ and the second abstention signal (distinct matched terms, rarest-term coverage) chosen on dev, confirmed once on test. Current-value intent rule tested on UPDATE and on every other type. Command-only units vs exchange units. Storage: in-process lazy index vs hashed postings table — footprint of one index, cold build, per-message write cost, BM25 parity with the prototype on tb2 and omp. Time base: per-unit time via `journal`/`agent_steps` join.

### 2.3 EXP-005 — Belief propagation, offline

Support sets as locator lists on notes and claims; a failed check or contradicting result marks every dependent item. Measure precision/recall of marking against hand-labelled dependency fixtures and a tb2 sample where a note claims success and a later check failed. Falsifier: if dependency labels cannot be derived from existing citations without a model, the mechanism needs agent-written support sets and its cost changes.

## 3. Tracks and documents

| Track | Document | Current status | Next step |
|---|---|---|---|
| Theory | [01](01-theoretical-foundations.md) | RESEARCHING (graded) | Revise grades after EXP-003/002 |
| Audit | [02](02-current-architecture-audit.md) | Snapshot of `d0e631d` | Re-audit only changed modules |
| External | [03](03-reference-research.md) | Done for this round | Verify `[UNVERIFIED]` items when cited by a decision |
| Architecture | [04](04-target-architecture.md) | HYPOTHESIS | Update after each experiment |
| Memory | [05](05-memory-architecture.md) | Evidence lane PROTOTYPED / supported offline | EXP-006 |
| Attention | 06 (to write) | Design in 04 §4.1 | Write after EXP-003 base rates; offline replay simulator |
| Reasoning | 07 (to write) | — | Fact / observation / hypothesis / decision taxonomy over existing claims |
| Learning | 08 (to write) | Audit only | EXP-004 design; answer RQ7/RQ8 |
| Belief revision | 09 (to write) | — | With EXP-005 |
| Metacognition | 10 (to write) | Monitor in 04 §4.2 | With EXP-003 |
| Executable memory | 11 (to write) | Tiers in 04 §4.3 | After EXP-003; Horon comparison in 03 §2 |
| Governance | 12 (to write) | Principles in 00 | Consolidate authority rules |
| Method | [13](13-experiment-methodology.md) | PROPOSED | — |
| Integration | [14](14-core-2.0-integration.md) | PROPOSED | Update when HP-P1 merges |

Documents 06–12 are written when their first experiment has a result, not before; this keeps them from being speculative designs.

## 4. EXP-002 protocol draft (for approval; not started)

- **Question.** Does a two-lane `recall` and an error-triggered push change task outcomes on continuation work, compared with today's `recall` and with no recall?
- **Tasks.** 12 purpose-built continuation tasks in scratch workspaces, each with 3–6 prior threads imported as history (`internal/ompsession` import path or replayed LC sessions). The fact the task needs (an error's fix, a command, a value that changed) exists only in a prior thread's tool results, or only in its notes (control tasks). Each task has a deterministic verifier. Not TB2; no TB2 data, runner or job IDs.
- **Arms.** A0 no `recall`; A1 today's `recall`; A2 two-lane `recall`; A3 A2 + error-triggered push through an `AfterToolCall` research hook.
- **Model and route.** DeepSeek V4.1 Flash 1017 through the existing Sub2API key and route (workspace rule); exact model ID, no fallback; checkpoint provenance labelled as the gateway reports it.
- **Size.** Pilot: 6 tasks × 3 arms (A1, A2, A3) × 1 repetition = 18 trials. Full, only after the pilot: 12 × 4 × 3 = 144 trials. Concurrency ≤ 2; per-trial timeout 900 s; no automatic reruns except the workspace's provider-recovery rule.
- **Metrics.** Verifier success; turns; requests; input/output/cache tokens; wall time; `recall` calls; per pushed item, whether the model cited its locator, opened it with `read_thread`, or changed its next action.
- **Estimated usage** `[INFERENCE]`: tb2 sessions average ~31 stored messages (6,569 / 212), i.e. ~15–20 model requests per trial; assume ≤ 40k input tokens and ≤ 1.5k output tokens per request. Pilot ≈ 360 requests; full ≈ 2,900 requests. At the models.dev catalog rate for DeepSeek Flash ($0.15 / $0.60 per 1M input/output) the pilot is ≤ ~$2.5 and the full run ≤ ~$20 before cache discounts; at DeepSeek's peak direct rate ($0.30 / $1.20) roughly double. Catalog estimates only; the actual charge comes from the Sub2API record.
- **Stop conditions.** Owner stop; any trial exceeding its timeout is recorded, not retried; wrong model or route stops the run.

## 5. Milestones

| M | Content | Exit evidence | Gate |
|---|---|---|---|
| M1 (this delivery) | Theory and audit, reference research, target architecture v0, memory architecture v0, EXP-001 prototype and offline results, methodology, integration analysis | Documents + `internal/cogevo` tests green + EXP-001 reproducible | Owner review of the decision package |
| M2 | EXP-003, EXP-006, EXP-005 offline; documents 06, 09, 10 | Reports with raw aggregates | None (offline) |
| M3 | EXP-002 pilot, then full | Approved protocol; usage ledger | **Owner approval and budget** |
| M4 | Production proposals: ID-01, ID-02, ID-05 | FROZEN decisions; Core 2.0 coordination | Owner + Core 2.0 owner |
| M5 | Learning track: EXP-004, documents 08, 11 | Transfer results | Approval for model runs |

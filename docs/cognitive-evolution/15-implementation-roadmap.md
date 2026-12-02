# 15 — Research and implementation roadmap

- **Status:** PROPOSED. Date 2026-12-01, revised 2026-12-02 (EXP-003, EXP-005, EXP-006, EXP-008 done; EXP-002 protocol written). Revised after every experiment.
- **Method:** Problem → Theory → Design → Prototype → Experiment → Revision for each module ([13](13-experiment-methodology.md)). Offline mechanism work proceeds without asking; model-in-loop work waits for an approved protocol and budget; production integration waits for a FROZEN decision and the dependencies in [14](14-core-2.0-integration.md).

## 1. Core research questions

| ID | Question | Why it matters | Where answered |
|---|---|---|---|
| RQ1 | Is raw visible history a better evidence base than curated summaries? | Decides what memory *is* in LC | EXP-001 (offline: yes for evidence queries, no for topic queries); EXP-002 (task level) |
| RQ2 | Does a reachable memory change task outcomes, or only retrieval metrics? | Separates mechanism from benefit | EXP-002 |
| RQ3 | Why does the agent not use the memory it has, and does event-triggered retrieval fix that without noise? | TB2 (single-thread): 6.7% `recall` use, 0 Experience calls; B3 needed a prompt change | EXP-002; EXP-003 measured the repeat trigger (too rare to matter); **EXP-008: the error trigger is cheap, and the gates bring precision to the bar on omp** (labeller-dependent on tb2). Use by the model is EXP-002 |
| RQ4 | How should retrieval abstain on large histories? | Raw retrieval without θ is as noisy as today | **EXP-006: not by lexical coverage alone.** The dev-chosen rule left held-out FalseHit 0.193 (tb2) and 0.306 (omp) vs 0.10; coverage is kept as a cost gate, and the result names terms that occur nowhere (LD-10). Open: a signal that separates same-event hits from common-word hits |
| RQ5 | How often does the agent repeat a failing action, and can a deterministic monitor detect it with a low false-alarm rate? | Perseveration is a costly failure class; nothing observes it today | **EXP-003: rarely.** No failed LC TB2 trial reaches three identical failures (0/90); the monitor is not built ([10](10-metacognition.md)) |
| RQ6 | Can a failed check or contradicting result revise dependent notes and claims automatically and exactly? | Stale beliefs persist today | EXP-005 |
| RQ7 | Is LC learning, or replaying verified macros? Can abstracted procedures transfer without over-generalizing? | Experience transfer is unmeasured | EXP-004 |
| RQ8 | How do two problems that look different get recognized as the same? (failure signature vs error class vs task family) | Basis for transfer and for the monitor | EXP-003 for one call: the normalized signature, precision 0.957; error class alone merges different actions. Across tasks: EXP-004 |
| RQ9 | How much working state helps, and where should it sit in the prompt? | Task State cost is paid on every request | EXP-007 |
| RQ10 | What is the cheapest storage for the evidence index that fits the Engine budget? | Production feasibility | **EXP-006:** both arms exact; in-process index recommended (27 MB / 0.8 s at tb2 size, 507 MB / 31 s at 400 MB), table 3× text on disk and above the write bar at 400 MB (D-02) |
| RQ11 | Do validated lessons survive a model change? | Substrate drift (P10) | Later, needs approval |
| RQ12 | Which time base (wall clock, task count, commits) predicts staleness? | Ranking decay and freshness | Not tested in EXP-006 (its protocol narrowed to storage and abstention); the current-value cue rule was nearly idle on real queries, so ID-03 is not triggered. Later model runs |
| RQ13 | Does the agent's own completion claim predict success, compared with the run's external evidence? | False completion is observable end to end and may matter more than perseveration | EXP-009 |

## 2. Experiment registry

| ID | Hypotheses | Level | Data | Model calls | Status | Order |
|---|---|---|---|---|---|---|
| EXP-001 | H-EP-1, H-SEG-1, H-CUE-1, H-SEM-1 | L2 | synth, tb2 (260 DBs), omp (285 sessions) | 0 | **Done**, revised R4 after challenge review ([report](experiments/EXP-001-session-log-retrieval.md)) | — |
| EXP-003 | H-EF-1, H-META-1, H-META-2, H-CLASS, H-NORM | L2 | tb2 (260 DBs), omp sessions | 0 in the replay; blinded labeller (DeepSeek Flash, 161 pairs) | **Done**: H-EF-1 rejected, signature supported ([report](experiments/EXP-003-repeated-failure-monitor.md)) | — |
| EXP-006 | H-ST-1..3 (storage), H-ABS-1 (abstention on a dev/test split), current-value rule, common errors | L1/L2 | tb2, omp, synth seeds | 0 | **Done**: H-ST-2 falsified at 400 MB, H-ABS-1 falsified on both corpora ([report](experiments/EXP-006-evidence-index-storage-and-abstention.md)) | — |
| EXP-005 | H-BR-1a, H-BIND-1/2, H-BR-3 | L1/L2 | Generated support graphs; tb2 and omp notes | 0 in the mechanism; labeller (DeepSeek V4.1 Flash, fresh OMP `task` session per split) for binder and trigger labels | **Done**: recheck supported, binder and `touch` trigger rejected ([report](experiments/EXP-005-evidence-binding-and-propagation.md)) | — |
| EXP-008 | H-ATT-1, H-ATT-2: cost and precision of an error-triggered push (H-GW-1 offline precondition) | L2 | tb2, omp replay on the frozen corpus F1 | 0 in the replay; two labellers (DeepSeek V4.1 Flash, GPT-6.2 Sol; fresh OMP `task` sessions) | **Done**: H-ATT-1 holds on both; H-ATT-2 holds on omp (weak), labeller-dependent on tb2; push arms go to EXP-002 ([report](experiments/EXP-008-error-triggered-push.md)) | — |
| EXP-009 | H-META-SR (RQ13) | L2 | tb2 trials with verifier reward | 0 in the run; labeller sample for the claim rule | To pre-register | 4 |
| EXP-002 | H-E2-1..4 (H-GW-1, RQ2, RQ3) | L3 | Purpose-built continuation tasks, not TB2 ([protocol](experiments/EXP-002-memory-in-the-loop.md)) | Yes | **Needs Owner approval** (decision D-05): pilot 24 trials | 5 |
| EXP-004 | H-PROC-1, H-SOAR-1, H-CLS-1 | L2 then L3 | Archive mining of repeated task families; then model runs | Later | Planned | 6 |
| EXP-007 | H-WM-1 | L3 | Same task set as EXP-002 | Yes | Planned, needs approval | 7 |

### 2.1 EXP-003 — Repeated-failure monitor, offline (done)

Result in [EXP-003](experiments/EXP-003-repeated-failure-monitor.md) §7 and [10](10-metacognition.md). The falsifier pre-registered here fired: fewer than 5% of failed runs contain a repeat loop (0%). The ladder is not built; the signature is kept for counting and locating failures, as negative evidence in learning (EXP-004) and as failure identity in belief revision (EXP-005). Error pushes are de-duplicated by class, not signature (EXP-008). Re-run with copied calls left out corpus-wide (T6), no decision changed.

### 2.2 EXP-006 — Retrieval follow-up, offline (done)

Result in [EXP-006](experiments/EXP-006-evidence-index-storage-and-abstention.md) §7 and [05](05-memory-architecture.md) §5.4, §7. Storage arms rank identically; the choice is resource-based and favours the in-process index (D-02). No coverage rule reached 0.10 false hits on held-out no-answer queries; coverage is a cost gate and never licenses a push. Narrowed from the plan here: command units were answered by EXP-001 R4 (message units win on commands); the time base (RQ12) was not tested.

### 2.3 EXP-005 — Belief propagation, offline (done)

Result in [EXP-005](experiments/EXP-005-evidence-binding-and-propagation.md) §7 and [09](09-belief-revision.md). Read-time recheck matches an independent oracle; support cannot be inferred lexically with the required precision, and a later call on a note's basis is not a revision signal (LD-11, ID-08).

### 2.4 EXP-008 — Error-triggered push, offline (done)

Result in [EXP-008](experiments/EXP-008-error-triggered-push.md) §8.2 and [06](06-attention-architecture.md) §8. The first test run was superseded: copied omp sessions (T1) and a labeller that answered by the note's format (T2). The deciding run used the frozen corpus F1 and two labellers. Push arms A3l and A3t enter EXP-002. Not decided here: whether to wait for a second failure, and a cross-session limit per precedent (D7). Both need new data.

## 3. Tracks and documents

| Track | Document | Current status | Next step |
|---|---|---|---|
| Theory | [01](01-theoretical-foundations.md) | RESEARCHING (graded) | H-EF-1 result recorded; H-META-SR moved to EXP-009; revise grades after EXP-002 |
| Audit | [02](02-current-architecture-audit.md) | Snapshot of `d0e631d` | Re-audit only changed modules |
| External | [03](03-reference-research.md) | Done for this round | Verify `[UNVERIFIED]` items when cited by a decision |
| Architecture | [04](04-target-architecture.md) | HYPOTHESIS | Update after each experiment |
| Memory | [05](05-memory-architecture.md) | Evidence lane PROTOTYPED / supported offline; abstention gate rejected as reliability signal; storage measured (D-02) | EXP-002 (task level); a same-event signal for abstention |
| Attention | [06](06-attention-architecture.md) | Error-triggered push PROTOTYPED; cost holds, precision weak (omp) and labeller-dependent (tb2) (EXP-008) | EXP-002 push arms (task effect, uptake) |
| Reasoning | 07 (to write) | — | Fact / observation / hypothesis / decision taxonomy over existing claims |
| Learning | 08 (to write) | Audit only | EXP-004 design; answer RQ7/RQ8 |
| Belief revision | [09](09-belief-revision.md) | Recheck EXPERIMENTALLY_SUPPORTED as an algorithm; inferred support and `touch` trigger REJECTED (EXP-005) | Cheap, Git-free citing (ID-08); H-BR-1b needs a model in the loop |
| Metacognition | [10](10-metacognition.md) | Grounding kept; repeat notice REJECTED; signature PROTOTYPED | EXP-009 (false completion) |
| Executable memory | 11 (to write) | Tiers in 04 §4.3 | Rewrite its trigger set without the repeat ladder; Horon comparison in 03 §2 |
| Governance | 12 (to write) | Principles in 00 | Consolidate authority rules |
| Method | [13](13-experiment-methodology.md) | PROPOSED | — |
| Integration | [14](14-core-2.0-integration.md) | PROPOSED | Update when HP-P1 merges |

Documents 06–12 are written when their first experiment has a result, not before; this keeps them from being speculative designs.

## 4. EXP-002 protocol

The protocol for Owner approval is [EXP-002](experiments/EXP-002-memory-in-the-loop.md). It replaces the draft that stood here, which had 18 pilot and 144 full trials and a single push arm. Pilot: 24 trials (A1, A2, A3l, A3t on 6 tasks), ≤ 720 requests, estimated ≤ $6.3 at the peak direct rate. Full run (180 trials) only after a pilot report and a separate go-ahead.

## 5. Milestones

| M | Content | Exit evidence | Gate |
|---|---|---|---|
| M1 (this delivery) | Theory and audit, reference research, target architecture v0, memory architecture v0, EXP-001 prototype and offline results, methodology, integration analysis | Documents + `internal/cogevo` tests green + EXP-001 reproducible | Owner review of the decision package |
| M2 | EXP-003, EXP-005, EXP-006, EXP-008 offline (done); EXP-009 offline (to pre-register); documents 06, 09, 10 (written) | Reports with raw aggregates | None (offline) |
| M3 | EXP-002 pilot, then full | Approved protocol; usage ledger | **Owner approval and budget** |
| M4 | Production proposals: ID-01, ID-02, ID-05 | FROZEN decisions; Core 2.0 coordination | Owner + Core 2.0 owner |
| M5 | Learning track: EXP-004, documents 08, 11 | Transfer results | Approval for model runs |

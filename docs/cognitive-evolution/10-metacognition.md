# 10 — Metacognition

- **Status by part:**
  - External grounding of monitoring (checks, receipts, runtime facts; no authority for self-report): **EXPERIMENTALLY_SUPPORTED** by the literature (01 §3.9, grade C) and already enforced in Core (§3).
  - Identical-repeat notice (04 §4.2 ladder): **REJECTED** (EXP-003).
  - Failure signature as an identity: **PROTOTYPED**, precision supported (EXP-003).
  - Self-report vs external signals as predictors of outcome (H-META-SR): **HYPOTHESIS**, EXP-009 to be pre-registered.
  - Strategy-level persistence, stall: **RESEARCHING**, no observable definition yet.
- **Date:** 2026-12-01. Baseline Core `d0e631d`; research code at `research/cognitive-evolution`.
- **Inputs:** [01](01-theoretical-foundations.md) §3.8–3.9, [02](02-current-architecture-audit.md) §2, [03](03-reference-research.md) rows P2 and 6, [04](04-target-architecture.md) §4.2, [EXP-003](experiments/EXP-003-repeated-failure-monitor.md).

## 1. Problem

Metacognition here means two framework abilities, nothing more: **monitoring** (an observable signal that the run is going wrong: an action keeps failing, a claim of completion is not backed by evidence, time is running out) and **control** (a bounded response: retrieve, re-verify, ask, stop). The failures it is meant to catch in a coding agent:

| Failure | Example | Observable? |
|---|---|---|
| False completion | Final answer says "all tests pass"; the verifier fails | Yes: final text vs check results and verifier reward |
| Perseveration on an action | Re-running the identical failing command | Yes: tool, arguments, result (EXP-003) |
| Perseveration on a strategy | Different edits to the same wrong hypothesis while the same test keeps failing | Partly: the failing check is observable, "same hypothesis" is not |
| Under-investigation | Acting without the evidence the task needs | Weakly: no record of what was needed |
| Own text as evidence | Citing its own earlier note as proof | Yes: source kind of a claim (§3) |

Today Core enforces the last row and observes none of the others: there is no repeat, stall or completion-mismatch detection in the agent loop (02 §2).

## 2. Theory and its limits for an LLM agent

- **Monitoring and control** (Nelson & Narens; Flavell): a meta-level reads signals from the object level and sends decisions down (01 §3.9, grade A). The structure transfers; the human signals do not.
- **LLM self-monitoring is unreliable without external feedback**: verbalized confidence is overconfident, intrinsic self-correction without feedback does not help and can hurt, successful self-correction needs reliable feedback (01 §3.9, L5–L8, grade C). Same-model self-verification is not independent monitoring.
- **Executive control as an external supervisor** (Norman & Shallice; Miyake's shifting): in an agent the supervisor can be a different process with different information, the runtime, which sees every call and result (01 §3.8).

What follows for LC: monitoring signals must be **framework-observable** (tool outcomes, check results, delivery verification, call identities, time), never the model's hidden reasoning or its confidence words. The model may report its state; the report has no authority and is itself a measurable signal (H-META-SR).

What does not follow: that any particular human failure mode (perseveration) is frequent in LLM agents. EXP-003 shows the narrowest form is not.

## 3. Existing LC implementation

| Mechanism | Code | Role | Use in TB2 |
|---|---|---|---|
| `assess_cognition` | `internal/toolset/cognitive.go:23` | Model asks Core to assess exact records and chooses `continue` / `gather_evidence` / `ask` / `defer` / `stop`; grants no authority | 0 calls in 254 sessions (02 §2) |
| Model claims cannot settle | `internal/verify/claims.go:156` | A `model` source may only *propose*; it cannot record evidence, settle a claim or make its claim a completion requirement | Enforced |
| `ModelConfidence` | `internal/knowledge/graph.go:42` | Optional, range-checked, confers no authority (ADR-0023) | — |
| Deadline report | `internal/agent/deadline.go` (`remainingSec` on every tool result of a run with a deadline) | Time monitoring signal given to the model | Every TB2 call |
| Required checks, delivery verification | Workflow, `verify` | External grounding of "done" | Every TB2 trial |
| Repeat / stall detection | none | — | — |

The grounding half of metacognition exists and is sound; the monitoring half that would *notice* a run going wrong does not.

## 4. Candidate designs

| ID | Design | Status | Evidence |
|---|---|---|---|
| D1 | Identical-repeat ladder: notice at $n_\sigma = 2$, strategy suggestion at 3 (04 §4.2) | **REJECTED** | EXP-003: never reaches 3 in a failed LC TB2 trial; ≤ 0.08 firings per 100 calls |
| D2 | Wider repeat equivalence: Jaccard ≥ 0.8 arguments, or same tool + same error class | **REJECTED** as a trigger | EXP-003: precision 0.50 (Jaccard); FA about 0.65 (error class; tb2 0.647 after MON-F1, EXP-003 T5) |
| D3 | Completion-claim check: compare the final claim with the run's own external evidence (last check results, delivery status) | HYPOTHESIS | EXP-009 (§6) |
| D4 | Strategy-persistence detector: the same failing check or test target across varied actions | RESEARCHING | No definition with measurable precision yet |
| D5 | Model self-assessment (`assess_cognition`) | Kept, not extended | 0 calls; self-report has no authority |
| D6 | Stall detector (no progress over N steps) | Not designed | No observable progress measure |

## 5. Formal model and core algorithm

**Signature.** For a failed call $a$ with result $r$:

$$\sigma(a, r) = \big(\text{tool}(a),\ \mathrm{norm}(\text{args}(a)),\ \mathrm{class}(r)\big)$$

- $\mathrm{norm}$: render arguments as sorted `key: value` lines without the harness's narration field; mask timestamps, UUIDs, hex ids of ≥ 7 characters, process ids, per-user temp directories and generated `/tmp` names; keep other numbers and chosen names (`monitor/signature.go` `NormArgs`; narration field dropped in `monitor/monitor.go` `actionArgs`).
- $\mathrm{class}$: the first error-pattern line of the result (for a JSON result its `error`, `stderr` and `stdout` members; the echoed command and deadline report excluded), normalized as above, digit runs masked, lower-cased, cut at 200 bytes; else the first non-empty line; else `exit=N`; `denied` for a denied call (`monitor/signature.go` `Class`).
- Counting: $n_\sigma$ per session over calls whose runtime outcome is `failed` or `denied`; a call without a recorded outcome is ignored; a call copied from another session is dropped. A copy repeats an earlier session's tool-call id and its recorded call and result, and the session's own source does not record running it: a forked subagent repeats its parent's calls (EXP-003 R3), an OMP session resumed into a new file repeats every call of its source (EXP-003 T6), while independent calls can share an id (EXP-008 §9 T3; `corpus.Lineage`).

**Complexity.** Per failed call $O(|\text{args}| + |r|)$ for normalization and the first-error-line scan, $O(1)$ expected for the count (hash map). Memory $O(F)$ for $F$ distinct failing signatures in the session. The Jaccard variant adds $O(k \cdot t)$ per failure for $k$ earlier signatures of the tool with $t$ tokens each. No model call. Replay of the full test split (93.8k calls) took 54 s including corpus loading and all five arms.

**Precision** of an equivalence $E$: the share of pairs it merges that a blinded labeller judges "same action, same failure reason" (EXP-003 §6).

**Failure modes found** (EXP-003 R1–R3, T1–T4): narration fields in arguments (R2, T2); forked subagents duplicating calls (R3); a whole-value git SHA masked as a generated id (T1); a tool rejection that cures its own precondition, so the identical retry succeeds (T3); `Traceback (most recent call last):` as a class that names no exception; parallel calls issued in one message before any result was seen (same-batch, 1 of 21 omp design events on test).

## 6. Hypotheses

| ID | Hypothesis | Experiment | Status |
|---|---|---|---|
| H-EF-1 (EXP-003 form) | Identical failing repeats reach $n_\sigma \ge 3$ in ≥ 5% of failed TB2 trials | EXP-003 | **Rejected**: 0/33 test, 0/57 dev |
| H-META-1 (EXP-003) | A repeat at $n_\sigma = 2$ is usually not followed by unchanged success (FA ≤ 0.5) | EXP-003 | Undecided (6 recurrences on test) |
| H-META-2 | The signature merges the right calls, precision ≥ 0.8 | EXP-003 | Supported, 0.957 |
| H-CLASS | The error line is needed | EXP-003 | Supported, 0.733 without it |
| H-NORM | Normalization is needed | EXP-003 | Weak: +2 of 18 events, one false merge |
| **H-META-SR** | Model self-report (claims of completion, verbalized confidence) does not predict the run's outcome better than chance, while external signals do (01 §3.9, formerly labelled H-META-1 there) | **EXP-009**, offline on TB2 trials with verifier reward | HYPOTHESIS. Falsifier from 01: self-report AUROC ≥ external-signal AUROC, or ≥ 0.7 |
| H-STRAT-1 | Agents persist with a failing strategy through varied calls often enough to matter | None until D4 has a definition | RESEARCHING |

**EXP-009 outline** (to be pre-registered in its own file before any run): unit = TB2 trial with a verifier reward; outcome = reward 1 vs 0; self-report predictors = the final answer's completion claim (classified by a rule fixed before the run, checked against a blinded labeller on a sample); external predictors = the runtime's delivery verification status, the outcome of the last test-like command, failures among the last $k$ calls; metric = AUROC with a bootstrap interval over tasks; dev/test split by task as in EXP-003. Zero model calls in the run itself.

## 7. Code

| Path | Content | Status |
|---|---|---|
| `internal/cogevo/monitor` | `NormArgs`, `Class`, `ExitClass`, `Sig`, the ladder (`Monitor.Observe`), `Replay`, `Calls` (outcomes from the runtime), tests | PROTOTYPED, not on any run path |
| `internal/cogevo/cmd/monitor-exp` | EXP-003 harness: arms, split, measures, pair draws, scoring | PROTOTYPED |
| `internal/cogevo/corpus` | LC database and OMP transcript loaders (shared with EXP-001) | PROTOTYPED |

## 8. Results

EXP-003 (offline, pre-registered, dev/test split, 0 model calls in the replay, blinded model labeller `deepseek-v4.1-flash`): see [EXP-003](experiments/EXP-003-repeated-failure-monitor.md) §7.

- LC's TB2 agents essentially never re-run an identical failing call: no tb2 session in either split reaches $n_\sigma = 3$; 1 level-2 event in 1,290 test calls. OMP sessions: 18 level-2 events in 92,483 calls.
- After a failure the next call of the same tool usually differs and usually succeeds: same tool + same error class with any arguments is followed by success with nothing mutating in between in 75% (tb2) and 65% (omp) of cases.
- The signature identifies true repeats with precision 0.957; exit status alone 0.733.

## 9. Conclusions

1. **Keep grounding, drop the repeat notice.** Core's rule that model text cannot settle anything is the part of metacognition that is both evidence-backed and implemented. The identical-repeat ladder is not built.
2. **The signature is a primitive, not a feature.** It counts recurring failures as negative evidence for learning (08, EXP-004) and gives belief revision a stable failure identity (EXP-005). It was also to de-duplicate error-triggered pushes; [06](06-attention-architecture.md) §5.4 gate 3 uses the class instead (EXP-008 dev run 1).
3. **The next metacognition question is false completion, not perseveration.** It is observable end to end on existing data (final claim, external evidence, verifier reward) and decides whether a completion-claim check (D3) is worth a push. EXP-009 tests it offline before any design is proposed.
4. **No new authority.** Any monitor output is Soft Guidance; stopping or blocking stays with host or user policy ([04](04-target-architecture.md) §4.3).

## 10. Open questions

1. Is strategy-level persistence observable with useful precision? Candidate definition: the same failing check, test name or error class on the same target file across $\ge 3$ different actions with no passing run in between. Needs labelled data before a detector.
2. Cross-session recurrence (Horon's "the same mistake repeats despite a stored lesson", 03 row P2) was not measured: EXP-003 counts within a session. The signature makes it measurable across the archive; that belongs to the learning track (EXP-004).
3. Which tools' rejections are self-curing (T3), and should a monitor learn that from the record (a rejection followed by an unchanged success) instead of a hand list?
4. Does the deadline report change behaviour near the end of a run? It is already on every TB2 result; its effect is unmeasured.

## Revision history

| Date | Change | Evidence |
|---|---|---|
| 2026-12-01 | First version, written with EXP-003's result. Repeat ladder REJECTED; signature PROTOTYPED; H-META-SR separated from EXP-003's H-META-1 | EXP-003 §7 |

# 06 — Attention architecture

- **Status by part:**
  - Push on the existing lifecycle-hook seam: seam **PROTOTYPED and probed** ([HOOK-PROBE](experiments/HOOK-PROBE.md)): prompt-cache stability supported; two Workflow side effects found and fixed on this branch (ID-09); pushed text is indexed as tool output unless excluded (§5.6).
  - Error-triggered precedent push (§5): **PROTOTYPED**. The offline precondition was decided in [EXP-008](experiments/EXP-008-error-triggered-push.md) §8.2 on the frozen corpus F1. Cost (H-ATT-1) holds on both corpora. Precision (H-ATT-2) holds on omp, weakly, and is labeller-dependent on tb2 (§8). It goes forward as the push arms of EXP-002; its task benefit is untested (model in the loop, needs approval).
  - Repeated-failure notice: **REJECTED** (EXP-003: no failed TB2 trial reaches three identical failures; 0.08 firings per 100 calls). Its signature is kept for counting and locating failures; pushes are de-duplicated by class (§5.4 gate 3).
  - Start-of-run push, failed-check trigger, user-correction trigger: **HYPOTHESIS**, not tested offline (§4).
  - Write-time importance score and weighted sums of signals: **REJECTED** (no evidence that either predicts need; P5).
- **Date:** 2026-12-02. Baseline Core `d0e631d`; research code at `research/cognitive-evolution`.
- **Inputs:** [01](01-theoretical-foundations.md) §3.5, §3.7, P4–P7; [02](02-current-architecture-audit.md) §3; [04](04-target-architecture.md) §4.1; [05](05-memory-architecture.md) §5.4; [10](10-metacognition.md); [EXP-001](experiments/EXP-001-session-log-retrieval.md), [EXP-003](experiments/EXP-003-repeated-failure-monitor.md), [EXP-006](experiments/EXP-006-evidence-index-storage-and-abstention.md), [HOOK-PROBE](experiments/HOOK-PROBE.md).

## 1. Problem

Attention, for an LLM agent, is the decision of **what enters the context, when, and at what cost**. Everything the model attends to has to be in the request; nothing outside it is attended at all.

Whether LC's agents fail to use memory they have is **less established than it looks**. In the recorded TB2 runs `recall` was called in 17 of 254 sessions (6.7%), and all 17 calls returned nothing, because each trial runs in a fresh workspace (02 §4): there was nothing to find, so the low rate says nothing about neglect. The one run with real history, ADR-0010 B3, found the model called `recall` in 12/12 history runs and ranked the relevant thread first in 11/12 — after the tool description gained one sentence telling it when to call — and in the `cache` task the retrieved fact was not applied (2 of 3 failed; 02 §4). So with a good description the model *does* ask at the start of a task. What no LC data shows is whether it asks **mid-run, at the moment its own attempt fails**, when its plan dominates — the prospective-memory situation (§2) — and whether a retrieved precedent is then applied. Meanwhile the attention ladder (`runtime/context_graph.go` `contextAttention`, ≤ 8 items, ≤ 4 KiB) is computed only inside `read_thread` and `GetContextGraph`: **it never reaches a request** (02 §3). The question is therefore narrow: does anything the runtime knows deserve to reach the model *without being asked*, at an error, beyond what a well-described pull already gives — and at what cost in tokens and distraction.

The failure modes an attention mechanism can cause or must avoid:

| Failure | Mechanism | Evidence |
|---|---|---|
| Missed precedent | The answer is in history and the model does not ask at the moment it matters | Not measured mid-run. Start-of-task pull works when described (B3: 12/12 calls); TB2's 6.7% is uninformative (empty workspaces); EXP-001: raw history ranks the right session first for 85–90% of error-line queries when asked |
| Retrieved, not applied | The precedent is in context and the model does not act on it | B3 `cache` task (2 of 3 runs); a push does not solve this and may not help it |
| Distraction | An irrelevant item in context lowers accuracy | L1–L4 (01 §3.1), grade C |
| Alarm fatigue | Frequent low-value notices teach the reader to ignore them | Human monitoring: desensitization tracks a high false-alarm rate and poor positive predictive value (S41); unmeasured for LLMs |
| Cost | Every pushed byte is paid on every later request of the run | Structural |
| Cache invalidation | A per-request injection changes the prefix | Structural; avoided by the seam (HOOK-PROBE H-HOOK-2) |
| Self-reinforcement | A pushed memory becomes "evidence" for later retrieval | Structural; HOOK-PROBE H-HOOK-1 shows the push is stored inside the tool row |
| Side effects | The push changes what other runtime components observe | HOOK-PROBE HOOK-WF-1/2 (fixed on this branch, ID-09) |

## 2. Theory and its limits for an LLM agent

- **Global workspace** (S24–S26, grade A− for the human theory, D as an LLM mechanism; 01 §3.5): specialized processes compete for a limited-capacity workspace whose content is broadcast; in the neuronal model the workspace is mobilized in effortful tasks and after errors. *Transfers:* capacity is limited (here by tokens and distraction, not slots) and recruitment after errors. *Does not:* the context window already reaches every layer, so "broadcast" adds nothing; LC has no competing specialists and building bidding machinery has no evidence of benefit (01 §3.5, P8).
- **Supervisory attention** (S30): routine action runs by contention scheduling; a supervisory system intervenes under novelty, planning, **error correction**, danger and strong habits. *Transfers:* the trigger set — errors are the observable moments where routine is failing.
- **Prospective memory, multiprocess view** (S40, META): an intention is retrieved either by strategic monitoring (costly, continuous) or spontaneously when a cue is met. *Mapping:* pull (`recall`) is strategic monitoring by the model: B3 shows it happens at task start when the description asks for it, and nothing shows whether it happens mid-run; a runtime trigger on a focal cue (the error text) is the spontaneous route. *Does not transfer:* human spontaneous retrieval rests on associative encoding; here the cue match is a deterministic lexical rule, and its precision is a measured property, not a given. Horon's `sensor` hooks are the same idea (regex on events, optional model yes/no filter; `references/horon.md` §2.3). *Consequence for the experiment:* the control for a push is not "no memory" but **pull with an error-time description** ("after a failure you cannot explain, call recall with the error line"), which costs nothing when unused; EXP-002 must include that arm.
- **Alarm fatigue** (S41): false alarms desensitize. *Transfers as a hypothesis:* a push that is usually useless may teach the model, in context, to skip `[hook]` text. Hence a precision bar on pushes (H-ATT-2) before any model run, and k = 1.
- **Distraction in LLM context** (L1–L4): irrelevant context hurts, and position matters. *Transfers:* abstain rather than fill (P6); place pushed text next to the event it concerns, at the newest tool row, not in the stable prefix.
- **Cue compatibility** (01 §3.13, `[UNVERIFIED]` as theory, C as a proxy): lexical retrieval is reliable when the cue is the evidence's own words. An error line is such a cue; a task goal is not (EXP-001: GOAL queries are where raw retrieval is weakest).

What none of these supplies: weights for combining relevance, recency, importance and credibility. LC's Governor value function is the counterexample (02 §2: weights with no source). This design uses gates and orderings, not a weighted sum.

## 3. Existing LC implementation and the seam

| Mechanism | Code | Reaches the model? |
|---|---|---|
| `contextAttention` ladder (failure > verification > reference, priority 1–5) | `runtime/context_graph.go:358-410` | No: only inside `read_thread` / `GetContextGraph` |
| `recall` (pull) | `internal/toolset/threads.go`, `runtime/threads.go` | Only when the model calls it (6.7% of TB2 runs) |
| Thread notes in Task State | `internal/taskstate` | Yes, always (bounded block) |
| Lifecycle hooks with feedback | `runtime/verification.go` `LifecycleHook`; `internal/agent/loop.go` `appendHookFeedback` | Yes, appended to the tool result |

**The seam, as measured** ([HOOK-PROBE](experiments/HOOK-PROBE.md), real Engine, scripted provider):

1. A trusted `AfterToolCall` hook's feedback is appended to the tool result as `\n\n[hook] …` (≤ 1,024 bytes after joining all hooks' feedback) **before** the row is persisted. The row is immutable, and every later request carries it byte-identically: the cached prefix is never invalidated (H-HOOK-2).
2. The pushed text is part of the stored tool row (H-HOOK-1). An index over stored messages indexes it as if the tool had printed it.
3. Until the fix on this branch, the Workflow runtime observed the result *with* the feedback: appending text broke JSON result conditions (HOOK-WF-1, a workflow never completed) and let feedback words satisfy content conditions (HOOK-WF-2, a workflow completed for a failing command). Fixed by observing the result as the tool returned it; raised as ID-09.
4. Other existing interactions: a feedback on a `note_write` result disables the receipt-notes saving of the Task State block (`receipt_notes_fable_guard_test.go`, safe direction); lineage extraction already reads the original result (`loop.go:623`).

## 4. Candidate designs

| ID | Design | Status | Reason |
|---|---|---|---|
| T0 | Pull only (today) | Baseline | 6.7% use |
| T1 | **Error trigger, precedent push**: on a failed call, retrieve an earlier failure of the same class and push it with what resolved it (§5) | PROTOTYPED. EXP-008: cost holds; precision weak (omp) and labeller-dependent (tb2). EXP-002 online | Errors are the cue-compatible, supervisory moments |
| T2 | Repeated-failure notice | **REJECTED** | EXP-003: too rare to matter |
| T3 | Start-of-run push by goal | HYPOTHESIS | GOAL cues are lexically weak (EXP-001); the comparison arm of H-GW-1 in EXP-002 |
| T4 | Failed-check trigger (check id + failing line) | HYPOTHESIS | External grounding; failed checks are rare in recorded runs (claims and verification records are never filled, 09 §1), so there is no offline population |
| T5 | User-correction trigger (user turn after an agent claim of completion) | HYPOTHESIS | TB2 has no user turns; omp has them, but "correction" needs a labelled definition first |
| T6 | Model filter per event (Horon's Jev question) | Not adopted | A model call in the trigger path; Horon fails open to "fire" when the call fails; adopt only if T1's deterministic gates cannot reach the precision bar |
| T7 | Importance score at write time | **REJECTED** | No evidence it predicts need (05 §8) |

## 5. Formal model and core algorithm (T1)

### 5.1 Events and the trigger

A session is a sequence of calls $c_1, \dots, c_n$ (EXP-003 `monitor.Calls`: tool, rendered arguments, result, outcome). The trigger fires on $c_i$ when its outcome is **failed** (not denied: a denial is a policy decision, and a memory must not argue with it; not unknown). Its class $\kappa_i = \mathrm{class}(c_i)$ is the EXP-003 normalized first error line, whose labelled precision as an identity is 0.957.

### 5.2 Query

$$q_i = \text{cue}(c_i)$$

The cue is the raw failure line (`attention.Cue`): `monitor.FailureLine` (the first line matching the error pattern, else the first non-empty line of the tool output), except that a Python traceback header is replaced by its exception line (the first non-indented error line after the frames). It is the raw line, not the normalized class: normalization replaces volatile parts with placeholders that would match nothing. A failure without a line (only an exit code, or a traceback whose exception was cut away) has no cue and is not a trigger. Adding the base names of the paths in the call's arguments is an ablation in EXP-008: paths are task-specific and pull the ranking toward the same task, away from transfer.

*Revised 2026-12-02, before EXP-008 ran (two defects found by unit tests and a count over tb2, no push computed):* (1) **MON-F1** — `monitor` read a JSON result's `stdout`/`stderr` only when they were strings, but LumenCortex's shell tool stores each stream as a `{head, tail, total, truncated}` snapshot, so 243 of 258 failed tb2 `bash` calls had no line and were classed by exit code alone (fixed in `monitor.resultText`; bearing on EXP-003 and EXP-005 recorded there). (2) The traceback header is the same line for every uncaught Python exception, so as a query it retrieves any Python failure and as a class it merges all of them (EXP-003 §8 had stated this as a limit of its class). `monitor.Class` is unchanged; the attention class $\kappa_i$ is the normalized cue.

### 5.3 History and retrieval

$H_t$ is the evidence index ([05](05-memory-architecture.md) §5, message units, code tokenizer, BM25) over every session that ended before the current session started, minus fenced or purged sessions and minus pushed text (§5.6). Retrieve the top $K = 8$ units. The current session is never in $H_t$: repetition inside a session is the monitor's question, and its notice was rejected (EXP-003).

### 5.4 Gates, in order (no weights)

1. **Identity**: a candidate unit is admissible only if it is the stored result of a failed call whose class equals $\kappa_i$. A large history contains most words of any short query (EXP-001 §7.6), so word overlap alone does not identify the situation. EXP-003 measured the class only inside one session and together with equal arguments (precision 0.957); across sessions and without arguments its precision is unmeasured, and EXP-008's labelled sample is its first test.
2. **Resolution**: the candidate's source session must show the problem resolved. Scan the calls after the precedent $p$ for **similar** calls (same tool, code-token Jaccard of normalized arguments ≥ 0.5, the EXP-003 near-miss threshold; equal arguments have Jaccard 1). The first similar call that succeeds resolves it; a similar call that fails with the same class continues the scan; one that fails with another class, is denied or has no outcome ends it unresolved, as does the end of the session. The resolution is that successful call and, if mutating calls lie between, the last of them (the likely change). A precedent without a resolution tells the agent only that the error happened before; it is left to `recall`.
3. **De-duplication**: within one session, a class $\kappa$ is pushed at most once, and a precedent unit at most once.

The first admissible candidate in rank order is pushed ($k = 1$). Ranking is BM25 order; nothing is re-weighted.

*Revised 2026-12-02, before EXP-008 ran:* the first draft put a coverage gate (the EXP-006 abstention rule) before identity. For a query that *is* the failure line, a unit of the same class contains that line up to masked digits and ids, so its coverage should be high whenever identity passes; and the EXP-006 rule is not yet chosen. EXP-008 reports the coverage of every pushed unit to check this reasoning instead of making it a gate.

*Revised 2026-12-02, after EXP-008 dev run 1 (gate 3):* the draft de-duplicated on the failure signature $\sigma$ (tool, normalized arguments, `monitor.Class`). An agent retries with new arguments (EXP-003), so $\sigma$ almost never repeats; the same $\kappa$ queries the same history, and with the used unit excluded the next unit of that class carried the same lesson again (on tb2 dev, up to four pushes of `note text must be 1-512 bytes` in one session). And two different Python exceptions of one command share $\sigma$ (the traceback header is their `monitor.Class`), so $\sigma$ suppressed a push for a new failure. Effect on tb2 dev: `design` 110 → 90 pushes. Test `TestDeduplicationByClassAndPrecedent`, red under $\sigma$.

### 5.5 Rendering (≤ 1,024 bytes, deterministic)

```
[memory] The same error occurred in an earlier session (<id>, <date>, seq <p>): <its first error line, ≤ 200 B>
Next there: <tool> <changing call, ≤ 300 B> → ok            (only if a mutating call preceded the success)
Then: <tool> <successful call, ≤ 250 B> → ok: <first result line, ≤ 120 B>
Open it with read_thread("<id>", before=<seq>) if needed.
```

Every line is copied from stored rows; no model writes it. It names its locator so the model can verify it (P5: a push orders attention, it does not assert truth).

### 5.6 Push log and self-reinforcement

The push component records each push: session, tool call id, the exact feedback string and its precedent locators. The evidence index drops exactly that suffix from that row when it indexes the session. Without this, a pushed precedent becomes a new "failure of the same class" in a later session and the next push can cite the push (09 §1, own text as evidence). This needs no Core change; a structured feedback field (ID-06) would make it unnecessary.

### 5.7 Complexity and cost

Per failed call: one retrieval ($O(\sum_{t \in q} df(t))$ postings; measured in EXP-006: tb2 table p50 4 ms, in-memory 2 ms), $K$ class lookups and one forward scan of the precedent session for its resolution ($O(\text{calls})$). No model call. Memory: the index of 05 §7. Token cost: at most 1,024 bytes per push, on every later request of the run (the row is in the prefix).

### 5.8 Known failure modes before results

- **Self-recovery.** In EXP-003, after the same tool failed twice with the same error class, its next call succeeded with changed arguments and nothing mutating in between in about 65% of cases (`error-persists` FA: tb2 0.647 after MON-F1, 0.750 before; omp 0.649): the agent usually corrects its own call at once. A push there costs tokens and changes nothing. EXP-008 measures how many pushes land on failures the agent resolved within three calls.
- **Environment-specific errors.** A precedent from another task with the same class (`ModuleNotFoundError: No module named 'numpy'`) may carry the wrong fix (a different package manager or path).
- **Shared-history assumption.** TB2 trials run in separate containers; treating their archive as one workspace history (as EXP-001 did) is an assumption about future use, not how TB2 runs.

### 5.9 Relation to other modules

- **Memory** ([05](05-memory-architecture.md)): the push is a read of the evidence lane with a stricter gate; the abstention rule is the same object.
- **Metacognition** ([10](10-metacognition.md)): the failure class and signature are the monitor's primitives; the notice ladder itself was rejected.
- **Belief revision** ([09](09-belief-revision.md)): a push is a statement derived from earlier observations; its support set is the precedent's locators. A purged or fenced source removes the push from future runs; a pushed item is never a source.
- **Learning** (08, EXP-004): (failure class, resolution) pairs across sessions are the raw material for abstracted procedures; a class with many consistent resolutions is a candidate, one with conflicting resolutions is a counterexample.
- **Executable memory** (04 §4.3): a push is Soft Guidance. It never blocks, never asks, never changes a tool decision.

## 6. Hypotheses

| ID | Hypothesis | Experiment | Status |
|---|---|---|---|
| H-HOOK-1/2/3 | Hook feedback is stored with the row; later requests carry it byte-identically; the Workflow observes the tool's result | HOOK-PROBE | 1, 2 supported; 3 false before the fix (HOOK-WF-1/2), true after |
| H-ATT-1 | The T1 push costs ≤ 2% of the tool-result bytes of the sessions it runs in | EXP-008 test, per corpus | **Holds** on both: tb2 0.009 [0.007, 0.012], omp 0.0002 [0.0001, 0.0003] |
| H-ATT-2 | ≥ 0.5 of T1 pushes are judged useful for the error they follow | EXP-008 test, two blinded labellers (EXP-008 §9 T2) | **omp: holds, weak**, 0.550 [0.398, 0.693] (second labeller 0.725). **tb2: undecided (labeller-dependent)**, 0.925 against 0.475 |
| H-GW-1 | At equal token budget, error-triggered pushes yield higher repair success than a start-of-run push | EXP-002 | Needs approval and budget |

The 2% bar is a design budget, not an empirical constant: it keeps pushes small next to what the run already reads. The 0.5 bar is the point below which most pushes are noise (S41's positive-predictive-value argument), chosen before any push was labelled.

## 7. Code paths

| Path | Content | Status |
|---|---|---|
| `runtime/hook_feedback_probe_test.go` | HOOK-PROBE and the HOOK-WF-1/2 regressions | Test |
| `internal/agent/loop.go`, `callback.go` | HOOK-WF fix (`observed` result) | Research branch only, ID-09 |
| `internal/cogevo/attention` | Cue, class, query, gates (`History.Choose`), resolution scan (`Resolve`), rendering (`Render`), chronological replay (`Replay`). The push log is modelled as the replay leaving the design arm's pushed text out of the history (`History.Add`); there is no push-log component and no `runtime.LifecycleHook` implementation yet | PROTOTYPED (EXP-008) |
| `internal/cogevo/sessionlog` `Index.Add` | Append-only index growth for chronological replay | PROTOTYPED (EXP-008) |
| `internal/cogevo/corpus` `Lineage`, `Refs` | A call belongs to the earliest session that ran it; copies (a resumed or forked session repeating its source's id **and** content, not run by the session itself) are left out corpus-wide, and a trigger never takes a precedent from its own lineage | PROTOTYPED (EXP-008 T1, T3) |
| `internal/cogevo/cmd/attention-exp`, `cmd/lineage-exp` | EXP-008 harness, label draw and scoring, labeller agreement; corpus lineage census | Research harness |

## 8. Results

HOOK-PROBE (§3). **EXP-008** (§8.2 of the report; test split of the frozen corpus F1, code `1ebae25`):

| | tb2 | omp |
|---|---|---|
| `design` pushes per 100 calls; per 100 failed calls | 3.33; 26.3 | 0.15; 4.5 |
| Byte share of tool results (H-ATT-1, bar 0.02) | 0.009 | 0.0002 |
| Judged useful, labeller 1 / labeller 2 (H-ATT-2, bar 0.5) | 0.925 / 0.475 | 0.550 / 0.725 |
| `top1` (first BM25 unit for the failure line, no gates) judged useful | 4 and 3 of 40 | 1 and 3 of 40 |
| Pushes on failures the agent resolved by itself within 3 calls | 0.548 | 0.429 |
| Trigger latency p95 (in-memory prototype) | 8.7 ms | 133 ms |

What they show: (1) the gates (§5.4), not the retrieval, make a push relevant. (2) On tb2, 53 of the 62 pushes follow LumenCortex's own `note_write` errors, and the 40 labelled pushes rest on 12 precedents. The labellers disagree on one of them, `note text must be 1-512 bytes` followed by another task's shorter note: 15 items in the sample, 28 of the 62 pushes. (3) The useful omp pushes show the correct form of a call the agent got wrong, such as a query parameter, an argument name or a container name.

## 9. Current conclusions

1. The hook seam is the right place for a push only together with ID-09; with it, the push is cache-stable and side-effect free for the Workflow.
2. A push must not be indexed as evidence; the push log is the minimum mechanism.
3. A push is cheap (H-ATT-1). Its precision is at the bar on omp, and on tb2 it depends on whether a precedent from another task counts as useful (EXP-008). Whether any push changes what the model does is open until EXP-002.
4. **The gates carry the design.** Without identity and resolution gates, the best-ranked unit for the failure line is useful for at most 1 push in 10. With them, the share is 0.48–0.93. A start-of-run push by goal (§4 T3) has no identity gate, so this predicts it will do worse at equal budget. That is H-GW-1's prediction, which EXP-002 tests; it is not a result yet.
5. **Not gated yet: repetition across sessions.** One precedent can be pushed in many sessions (EXP-008 D7), and nothing learns that a pushed resolution was not followed. EXP-002 counts whether pushed resolutions are followed. A rule that stops pushing such a precedent is a hypothesis for after it.

## 10. Open questions

1. Does the model read `[hook]` text as evidence, as noise, or as an instruction? Only EXP-002 can tell.
2. Self-recovery: 43–55% of the test pushes land on failures the agent resolved within three calls (EXP-008). Waiting for the second failure of the same class would remove some of them. It was not decided on dev data, and deciding it on the test labels would tune the gate to the deciding sample. It needs new data: EXP-002's logs, or a later corpus.
3. User corrections and failed checks need labelled definitions and populations before they can be triggers.
4. How should a push be retracted if its precedent is later fenced or found wrong? Rows are immutable; a later notice is an Agent Loop change (ID-06).

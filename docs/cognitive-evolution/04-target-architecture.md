# 04 — Target Cognitive Architecture (v0)

- **Status:** HYPOTHESIS. The memory lane (§3.1) is PROTOTYPED and EXPERIMENTALLY_SUPPORTED offline ([05](05-memory-architecture.md), EXP-001). The repeated-failure notice (§4.2) is **REJECTED** offline (EXP-003: identical failing repeats are too rare to matter); its signature survives as an identity primitive. The error-triggered push (§4.1) is PROTOTYPED. Its offline precondition was decided in EXP-008 on the frozen corpus F1: it is cheap, and its precision is at the bar on omp (weak) and labeller-dependent on tb2. It goes to EXP-002. Belief state (§3.1): read-time recheck is EXPERIMENTALLY_SUPPORTED as an algorithm (EXP-005 Part A); inferring support lexically and the `touch` revision trigger are **REJECTED** (EXP-005 test). Every other edge of the loop is PROPOSED with a named experiment. Date 2026-12-01, revised 2026-12-02; baseline Core `d0e631d`.
- **Inputs:** [01](01-theoretical-foundations.md), [02](02-current-architecture-audit.md), [03](03-reference-research.md), [05](05-memory-architecture.md).
- **Constraint:** runs on the existing Engine, Agent Loop, Session Store and Harness. No second agent loop, permission system or memory database; no change to the Stable Host Contract v1 ([14](14-core-2.0-integration.md)).

## 1. Problem

The audit ([02](02-current-architecture-audit.md) §5) found a well-guarded evidence substrate, a working-memory block and four tool-gated feature groups — not a loop. Three structural gaps:

1. **The loop closes only through the model's initiative.** Every path from stored experience back to a decision, except the Task State block, is a tool the model must decide to call. TB2 (fresh single-thread workspaces): `recall` in 6.7% of sessions, all returning nothing; Experience tools and `assess_cognition` 0%. ADR-0010 B3, the one multi-thread run, needed a tool-description change before the model called `recall`.
2. **The episodic base is unreachable.** Tool calls and results never enter retrieval ([05](05-memory-architecture.md) §1).
3. **Nothing observes the agent's own behaviour.** No repeated-failure or stall detection; failed checks do not revise stored notes or candidates; attention is computed only inside `read_thread` and never shapes a request.

## 2. Theoretical basis

What transfers from cognitive theory to a frozen-weight LLM agent, and how ([01](01-theoretical-foundations.md) §3–§5):

- **Executive control as external monitoring** (Norman & Shallice's supervisory system, Miyake's shifting/updating/inhibition): the agent may not notice its own perseveration, and a deterministic monitor over observable actions could. EXP-003 tested the narrowest form, re-running an identical failing call, and found it rare (H-EF-1 rejected): agents change the call after a failure. Perseveration at the level of a strategy is still untested.
- **Metacognition grounded outside the model** (P1): verbalized confidence is miscalibrated; check outcomes and tool errors are the monitoring signal.
- **Complementary stores** (CLS): verbatim episodes plus slowly derived, cited abstractions (P2).
- **Justification-based belief maintenance** (JTMS/ATMS): a derived item is valid while its support set holds; LC already does this lazily for pinned sources.
- **Global Workspace is rejected as a control architecture** (01 §3.5): the prompt is the only broadcast medium, and competition among "specialists" changes nothing measurable. What survives is narrow: *recruitment on error or novelty* (H-GW-1), i.e. event-triggered retrieval.
- **ACT-R's lesson is rational analysis, not its equations**: rank by estimated need, and abstain below a threshold (P5, P6).

## 3. The loop

```mermaid
flowchart LR
  ACT[Action: model tool call] --> EP[Episodic record\nsession_messages + evidence index]
  EP --> MON[Monitor\nrepeated failure, stall, contradiction]
  EP --> ATT[Attention controller\ntriggers, abstention, budget]
  MON --> ATT
  KN[Derived knowledge\nnotes, claims, candidates] --> ATT
  PR[Procedures\nverified, abstracted] --> ATT
  ATT -->|bounded feedback on the triggering tool result| WM[Working state\nTask State + window]
  WM --> DEC[Decision: model]
  DEC --> ACT
  VER[Verification\nchecks, receipts] --> BEL[Belief state\nsupport sets, applicability]
  EP --> BEL
  BEL --> KN
  BEL --> PR
  EP -->|repeated episodes + checked outcomes| PR
  GOV[Authority tiers\nsoft / verified / host policy] -.governs.-> ATT
  GOV -.governs.-> PR
```

### 3.1 Responsibilities

| Component | Cognitive responsibility | Built on (existing code) | New work | Status |
|---|---|---|---|---|
| Episodic record | Keep what happened, addressable by locator | `session_messages`, `read_thread` | Evidence lane in `recall` ([05](05-memory-architecture.md) §5) | PROTOTYPED |
| Working state | What the model holds now | Task State block, window | None; measure its marginal value (H-WM-1, EXP-007) | Implemented |
| Derived knowledge | Cited statements: decisions, facts, hypotheses | Notes, resolution, maintainer candidates, claims | Support recorded by the writer (cites, observation locators), not inferred ([09](09-belief-revision.md) §8); contradiction marking RESEARCHING | PROPOSED |
| Procedures | Reusable checked ways of doing recurring work | Experience pipeline | Abstracted procedures with framework-observed conditions (08, to be written) | RESEARCHING |
| Monitor | Notice perseveration, stall, contradiction | — | Identical-repeat notice: **REJECTED** (EXP-003). Failure signature: PROTOTYPED as an identity for counting and evidence locators (§4.2); pushes are de-duplicated by class, not signature ([06](06-attention-architecture.md) §5.4). Strategy-level persistence, stall: HYPOTHESIS, no detector | Mixed |
| Attention controller | Bring the right record at the right time, within budget | `recall`, Start index row, `contextAttention` ladder | Event triggers, abstention, per-turn budget, cache-stable placement (§4.1) | Error trigger PROTOTYPED (EXP-008: cost holds, precision weak/labeller-dependent); other triggers HYPOTHESIS |
| Belief state | Which statements hold, on what support | Applicability, `ClaimsConflict`, fences, freshness | One read-time recheck semantics over recorded support (changed → `stale`, unverifiable → `unknown`, stale dominates); no event-driven marking, no inferred support, no `touch` trigger ([09](09-belief-revision.md)) | Algorithm EXPERIMENTALLY_SUPPORTED; inputs PROPOSED |
| Verification | External grounding | Required checks, claims, delivery | None | Implemented |
| Authority tiers | What a lesson may change | Workflow, approvals, sandbox, tool policy | Three-tier mapping (§4.3) | PROPOSED |

### 3.2 The edges, one by one

| Edge | Mechanism | Today | Target | Evidence / experiment |
|---|---|---|---|---|
| Memory → attention | Retrieval results become candidates for the prompt | Only on the model's `recall` call | Triggered retrieval on runtime events, abstaining below θ | EXP-001 (retrieval), EXP-002 (task effect) |
| Attention → decision | Selected items enter the request | Task State only | Bounded `[hook]` feedback appended to the triggering tool result through the existing `AfterToolCall` lifecycle hook (§4.1) | EXP-002 |
| Execution → experience | Every action and result is recorded | Yes (`session_messages`) | Plus an evidence index (derived, rebuildable) | EXP-001, EXP-006 |
| Experience → knowledge | Notes and candidates cite episodes | Notes by the agent; candidates off; 17 of 55 test note versions carry an accepted cite, most refusals from missing `git` | The writer records support: Git-free content-hash cites and observation locators (`session#seq`); a lexical binder may *suggest* candidates (H-BIND-S) but creates no support | EXP-005 (inference rejected); H-BIND-S needs a model run |
| Evidence → verified knowledge | Checks settle claims | Claims, required checks | Unchanged; model text never settles anything | ADR-0023 |
| Counterexample → revision | New evidence withdraws or conflicts derived items | Source changes, Experience feedback | Read-time recheck of recorded support marks dependent notes and claims `stale` or `unknown`; no revision trigger on later calls | EXP-005 (recheck exact; `touch` 1/60) |
| Learning → future behaviour | Procedures and lessons are offered or enforced | Experience tools, never called | Triggered offer (k = 1) of a verified procedure; host-authorized policy only by host | EXP-003, EXP-004 |

## 4. Core mechanisms

### 4.1 Attention controller (error trigger PROTOTYPED, EXP-008; other triggers HYPOTHESIS)

**Formal model.** A run is a sequence of steps; after each tool result the runtime observes an event set $E_t$. A trigger is a deterministic rule $\tau: e \mapsto q$ that turns an event into a retrieval query:

| Event $e$ | Query $q(e)$ | Rationale |
|---|---|---|
| Tool result classified as error | Normalized first error line + tool name + paths in the call | Cue compatibility: errors recur in their own words (EXP-001 ERR) |
| Repeated failure signature (§4.2) | The signature | **Dropped as a trigger** (EXP-003: ≤ 0.08 firings per 100 calls). The signature was to de-duplicate error-triggered pushes; withdrawn after EXP-008 dev run 1: agents retry with new arguments, so $\sigma$ rarely repeats, and pushes are de-duplicated by class ([06](06-attention-architecture.md) §5.4 gate 3) |
| Failed required check | Check ID + failing output line | External grounding |
| User correction (user turn after an agent claim of completion) | User text | User corrections are the highest-trust feedback |
| Run start in a workspace with prior threads | Goal | Today's Start index row covers part of this |

Each query goes through the two-lane retrieval with abstention ([05](05-memory-architecture.md) §5.3–5.4). Candidates $c$ carry relevance (BM25), coverage, source class and age; **they are ordered, never validated** (P5). Selection:

$$S_t = \operatorname{top}_k\{\, c \in C_t : \mathrm{cov}(c) \ge \theta,\ c \notin \mathrm{Shown}_{t-W..t},\ c \text{ not fenced or withdrawn} \,\}, \qquad \sum_{c \in S_t} \mathrm{bytes}(c) \le B$$

with $k$ small (P7; external evidence peaks at k = 1 for guidance), a per-turn byte budget $B$, and a de-duplication window $W$ so an item is not pushed again while it is still in the window. **No value of θ, k, B or W is fixed here**: θ comes from a dev split (EXP-006), k and B from EXP-002 arms, W defaults to "while the original push is still inside the window" because that is observable.

**Coverage is necessary, not sufficient, for a push** (EXP-001 R4 §7.6, EXP-006 §7.3): even with every query term the history holds in one unit, a quarter to a third of tb2 and half or more of omp no-answer queries still get a hit, and the rule chosen on a dev split left 0.193 (tb2) and 0.306 (omp) false hits on held-out queries, mostly queries made of words that are common in the workspace. A pushed candidate must therefore also match the trigger's own identity, not just its words: the same normalized error class or failure signature (§4.2) as the event that fired. Candidates that pass only the coverage gate are left for a pulled `recall`, where the model asked and a low-coverage result can be shown as such.

**What EXP-008 measured for the error trigger** (offline, test split of the frozen corpus F1; [06](06-attention-architecture.md) §8). The identity and resolution gates are what make a push relevant. Without them, the first-ranked unit for the failure line is judged useful for at most 4 of 40 pushes. With them, the push costs 0.9% (tb2) and 0.02% (omp) of tool-result bytes, and 0.55 (omp) and 0.93 or 0.48 (tb2, two labellers) of the pushes are judged useful. On tb2 the labellers split over a precedent from another task. About half of the pushes land on failures the agent fixed by itself within three calls (0.55 tb2, 0.43 omp), so even a fully relevant push could change at most the other half. Whether it changes anything is EXP-002's H-E2-3. One precedent can be pushed across many sessions (EXP-008 D7). Rate limits across sessions are not part of the design yet.

**Relevance vs importance vs credibility vs applicability** are kept separate rather than summed: relevance and coverage order and gate; credibility is the source class shown to the model (observation, agent note, verified procedure); applicability is the existing freshness/fence check, which removes or labels an item; importance is not estimated at all (no evidence that a write-time importance score predicts need; [05](05-memory-architecture.md) §8). Competition between items is resolved only by the budget and order, not by an arbitrary weighted sum (the Governor's unsupported weights, [02](02-current-architecture-audit.md) §2, are the counterexample).

**Placement and prompt cache.** Core already has the seam. A trusted Go lifecycle hook registered with `Engine.RegisterLifecycleHook` receives every `AfterToolCall` event with the tool name, arguments and result (`runtime.LifecycleRequest`, no reasoning), and may return `Feedback`. The loop appends that feedback to the tool result as `"\n\n[hook] …"`, truncated to 1,024 bytes, **before** the result row is persisted (`internal/agent/loop.go:813-852`, `callback.go:487 appendHookFeedback`; a commit receipt is never displaced). Consequences: (1) the push is part of an immutable row, so every later request reproduces it byte-identically and the cached prefix is never invalidated; (2) the `[hook]` marker separates it from tool output; (3) 1,024 bytes is a hard ceiling on $B$ per trigger; (4) no Agent Loop, Session Store or migration change is needed. Rejected alternatives: an unpersisted per-request injection (changes the request at that position on the next step and breaks the cache from there on); a new `runtime_notice` row after the result (`protocol.OriginRuntimeNotice` exists, but appending it from a trigger is an Agent Loop and recovery change for no measured benefit). Open: hook feedback today carries no locator structure and is not distinguishable from other hooks' feedback in the stored row; EXP-002 must check whether the model treats it as evidence or noise.

**Which memories are pushed, which must be pulled.** Pushed: evidence about the *current* error or repeated action, and a verified procedure whose conditions match observed facts. Pulled (model calls `recall`): everything topic-level, historical or exploratory. Rationale: push only where the trigger supplies a precise, compatible cue (EXP-001: lexical cue-compatible queries are where retrieval is reliable), and keep the push rate low enough that the model does not learn to ignore it (unmeasured; EXP-002 records the model's use of pushed items).

Cost bound: no model call in the trigger path; one retrieval per trigger (tb2-size workspace: ~1–3 ms mean; 400 MB history: ~50–260 ms mean, p95 up to ~0.8 s in the in-memory prototype, EXP-001 R4 §7.9), inside the hook's 5 s default deadline. The full error trigger, with retrieval, gates and resolution scan, measured p95 8.7 ms on tb2 and 133 ms on omp (max 705 ms over a 320k-unit history; EXP-008).

### 4.2 Monitor: repeated failure (REJECTED as a notice; signature PROTOTYPED, EXP-003)

A failure signature is a deterministic function of observable fields:

$$\sigma(a, r) = \big(\text{tool},\ \mathrm{norm}(\text{args}),\ \mathrm{class}(r)\big)$$

where $\mathrm{norm}$ removes volatile parts (temporary paths, timestamps, PIDs, generated ids) and $\mathrm{class}(r)$ is the normalized first error line of the result. The proposed escalation ladder was:

| $n_\sigma$ | Action | Authority |
|---|---|---|
| 2 | Soft guidance: "this exact action failed the same way N times" + retrieved evidence of earlier resolutions of $\mathrm{class}(r)$ | Notice only |
| 3 | Suggest a strategy change or re-verification of the assumption the action relies on | Notice only |
| any | Stop, ask the user, or block the action | **Only** if a host or user-authorized policy says so (Hard Policy, §4.3) |

**Result** ([EXP-003](experiments/EXP-003-repeated-failure-monitor.md) §7, offline, pre-registered, dev/test split, blinded model labeller):

- **The premise fails.** No failed LC TB2 trial reaches $n_\sigma = 3$ (0/33 test, 0/57 dev); the notice would fire 0.08 times per 100 tool calls on tb2 and 0.02 on OMP. H-EF-1 rejected. Whether a notice helps when it fires is unknown (13 recurrences in all data, H-META-1 undecided), but at this rate it cannot be a material source of improvement.
- **The signature is right.** Labelled precision 0.957 (22/23, test); the error class is needed (exit status alone 0.733); normalization adds little over exact arguments (16 of 18 events found without it). Its one false merge (T1) is masking a whole-value git SHA as a generated id; the next version masks hex only inside longer values. Leaving out copied calls corpus-wide (EXP-003 T6) changes no decision: on non-copied pairs, precision is 18/19 and exit status alone 15/22, and exact arguments find 12 of 14 events.
- **Widening does not help.** Same tool + same error class with any arguments fires 2 times per 100 tb2 calls, and the next same-tool call succeeds in about 65% of cases with nothing mutating in between (tb2 0.647, omp 0.649; tb2 corrected for MON-F1, EXP-003 T5): agents already correct the call. A notice on "same error again" would mostly be wrong.
- **A tool's own rejection can cure its precondition** (T3: OMP's edit rejection displays the lines it complained about). Any future monitor needs per-tool knowledge of self-curing failures.

**Decision.** The ladder is not built. The signature stays as a primitive for counting and locating repeated failures as negative evidence for learning (08, EXP-004) and belief revision (EXP-005). Persisting with a failing *strategy* through varied calls is the open form of the question; it needs an observable definition (e.g. the same failing check or test across different actions) and its own labelled data before any detector is designed.

### 4.3 Executable memory: three authority tiers (PROPOSED)

| Tier | What it can do | Who can create it | How it is retired |
|---|---|---|---|
| Soft Guidance | Appear as hook feedback on a tool result (attention push) or in recall results | Runtime from records; agent via notes | Withdrawn when its support set empties; never enforces |
| Verified Procedure | Be offered (k = 1) when its framework-observed conditions hold; can be adopted and applied through the existing Experience path | Experience pipeline after checked validation | Counterexample or failed application revises or retires it (existing feedback) |
| Hard Policy | Require re-verification, ask, or block | **Host or user only**, through existing Workflow / Approval / Sandbox / Tool Policy | By its author |

The agent can propose a policy as text; it cannot create, upgrade or enforce one. A memory never bypasses an existing approval, sandbox or tool-policy decision. Details in 11 (to be written) and the Horon comparison in [03](03-reference-research.md) §2.

## 5. What changes in existing modules

| Module | Decision | Reason |
|---|---|---|
| Provenance, fences, applicability, settled-outcome rules | **Keep, extend to the evidence index** | They are the valuable part (02 §5) |
| `recall` | **Extend** with the evidence lane; threads lane unchanged | EXP-001 |
| `contextAttention` ladder in `read_thread` | **Keep until replaced**; do not extend | Never reaches a request; its job moves to the attention controller |
| Governor value function and LLM curator | **Freeze** (no further investment) | Unsupported weights, host-only, unused (02 §6) |
| Native graph node kinds created only by host | **Freeze** | No run writer, no consumer |
| Maintainer pass | **Keep off by default** | Write-time distillation loses facts; no validation-rate evidence |
| Experience (exact macro) | **Keep as the safe floor**; abstraction is a learning-track experiment | 0 calls; transfer unmeasured |
| `assess_cognition` | **Keep, do not extend** until the monitor shows which assessments matter | 0 calls |

Nothing is deleted on this branch; deletion of shared authoritative modules needs Core 2.0 coordination ([14](14-core-2.0-integration.md)).

## 6. Hypotheses and experiments

| ID | Hypothesis | Experiment | Kind |
|---|---|---|---|
| H-EP-1, H-SEG-1, H-CUE-1 | Raw evidence lane (supported); exchange as ranking unit (rejected on real data, R4: index messages, display exchanges); cue classes | EXP-001 | Done, offline, revised R4 |
| — | Storage, θ on dev split, intent supersession, large-history abstention | EXP-006 | Offline |
| H-EF-1, H-META-1 | Repeated-failure monitor base rates and false-alarm rate | EXP-003 | **Done** offline: H-EF-1 rejected, H-META-1 undecided; signature supported (H-META-2, H-CLASS) |
| H-ATT-1, H-ATT-2 | The error-triggered push is cheap (≤ 2% of tool-result bytes) and precise (≥ 0.5 judged useful) | EXP-008 | **Done** offline on F1: H-ATT-1 holds on both corpora; H-ATT-2 holds on omp (weak), labeller-dependent on tb2; push arms go to EXP-002 |
| H-GW-1 | Error-triggered push beats start-of-run push at equal budget; two-lane recall changes task outcomes | EXP-002 | Model-in-loop, **needs Owner approval and budget** |
| H-BR-1a; H-BIND-1/2; H-BR-3 | Recheck matches the oracle; lexical binding supplies support; a touch of a note's basis signals revision | EXP-005 | **Done** offline: H-BR-1a not falsified; H-BIND-1, H-BIND-2 (not robustly) and H-BR-3 falsified |
| H-BR-1b, H-BIND-S | A stale mark changes downstream action; agents record support when citing is cheap | — | Model-in-loop, not designed |
| H-PROC-1, H-SOAR-1, H-CLS-1 | Abstracted procedures transfer; impasse-derived candidates validate more | EXP-004 | Offline archive mining, then model-in-loop |
| H-WM-1 | Placement and size of the working state | EXP-007 | Model-in-loop, needs approval |

The registry with protocols and order is [15](15-implementation-roadmap.md) §2.

## 7. Code paths

| Path | Content | Status |
|---|---|---|
| `internal/cogevo/sessionlog` | Units, code tokenizer, BM25 index, coverage, RRF, supersession reorder | PROTOTYPED |
| `internal/cogevo/cmd/retrieval-exp` | EXP-001 harness, corpora, metrics, exploration simulator | PROTOTYPED |
| `internal/cogevo/monitor` | Failure signatures, the escalation ladder and replay over stored transcripts; `cmd/monitor-exp` harness and pair scoring | PROTOTYPED (EXP-003) |
| `internal/cogevo/belief`, `cmd/belief-exp` | Support sets, read-time recheck (Tarjan), event marker, Warshall oracle, note binder, triggers; EXP-005 harness | PROTOTYPED (EXP-005) |
| `internal/cogevo/attention`, `cmd/attention-exp` | Cue, class, query, gates, resolution scan, rendering, chronological replay; EXP-008 harness. No `runtime.LifecycleHook` implementation yet (EXP-002 step 1) | PROTOTYPED (EXP-008) |
| `internal/cogevo/corpus` `Lineage`, `cmd/lineage-exp` | Corpus-wide attribution of copied tool calls (resumed and forked sessions); lineage census | PROTOTYPED (EXP-008 T1/T3, EXP-003 T6) |

## 8. Results so far

The memory lane has evidence (EXP-001, offline, mechanism level). The repeated-failure monitor was tested and its notice rejected (EXP-003, offline); its signature is supported as an identity. Belief revision (EXP-005, offline): the recheck algorithm is exact, but the recorded runs give it little to check, and support cannot be inferred from transcripts with the required precision. The error-triggered push (EXP-008, offline) is cheap. Its precision is at the bar on omp and depends on the labeller on tb2, and that depends on its gates, not on retrieval. Every other edge is a hypothesis.

## 9. Current conclusions

1. The target is one loop over the existing substrate whose missing parts are **triggers and an episodic evidence lane**, not new memory types. A behaviour monitor for identical repeats is not one of them (EXP-003); behaviour monitoring at the strategy level remains open.
2. Attention is deterministic selection under a budget, gated by abstention, placed so the prompt cache is unaffected; it never validates.
3. Lessons change behaviour through three authority tiers, and only the host or user creates enforcement.
4. Belief state is a read-time check of support **the writer recorded**; the framework does not guess what a statement rests on, and it does not watch later calls for revision signals (EXP-005). Its bottleneck is the input: cheap, Git-free citing.

## 10. Open questions

1. Does the model use pushed items, or learn to ignore them? (EXP-002 must log use: citation of the locator, change of next action.)
2. Is the push rate on a real workspace low enough? For the repeat trigger, yes and too low to matter (EXP-003). For the error trigger, the push rate follows the failure rate. 13% of tb2 test calls and 3.4% of omp test calls fail (F1), so error pushes need gating (identity, resolution) and class de-duplication ([06](06-attention-architecture.md) §5.4). EXP-008 test: tb2 `design` pushes after 26% of failed calls (3.3 per 100 calls), omp after 4.5% (0.15 per 100 calls). Per session the rate is bounded by class de-duplication; across sessions it is not (D7).
3. Which error classification is good enough for $\mathrm{class}(r)$ without a model call? The normalized first error line separates failures well (precision 0.957 vs 0.733 for exit status, EXP-003); it is weak for Python (`Traceback` names no exception) and when a tool's rejection sentence has no error keyword (T3).
4. How does the monitor treat subagents and resumed sessions? A forked subagent, and a session resumed into a new file, repeat their source's calls with the same ids. These copies must be left out corpus-wide, not only within one trial (EXP-003 R3, T6; EXP-008 T1, T3), and a precedent must never come from the trigger's own lineage. Otherwise counting is per session.
5. When a pushed item is later contradicted, should the runtime append a retraction notice?

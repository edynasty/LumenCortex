# 02 — Current Cognitive Architecture: theory and implementation audit

- **Status:** audit snapshot of Core `main` at `d0e631d4830ee82b2f1e91bc1367e8b1915928da` (2026-12-01). Findings are evidence-backed; recommendations are HYPOTHESIS until the experiment named with each one runs.
- **Method:** source reading of `internal/{agent,threadctx,session,knowledge,cognition,window,taskstate,verify,workflow,toolset}` and `runtime/`; ADR-0007/0010/0023/0024; `docs/cognitive-core/*`; read-only queries over the 260 TB2 evidence databases under `bench/evidence/` (no writes, `mode=ro&immutable=1`). A read-only scout produced the first inventory (`file:line` evidence); every claim used below was re-checked in source or marked `[INFERENCE]`.
- **Inputs from other notes:** theory in [01](01-theoretical-foundations.md) and [references/cognitive-theory.md](references/cognitive-theory.md); external systems in [03](03-reference-research.md).

## 1. Problem

The Cognitive Core names seven domains (Memory, Attention, Reasoning, Learning, Belief Revision, Governance, Verification; `docs/cognitive-core/architecture.md`). This audit asks:

1. Which theories and assumptions does the current design rest on, and which are supported by research?
2. Which mechanisms take part in an ordinary task, and which exist but never run there?
3. Do the domains form one cognitive loop, or seven feature groups?
4. What is over-designed, what can be merged or removed, and what is missing?

## 2. What the current design claims, and on what basis

The Core documents do not cite cognitive-science theory. They use its vocabulary (working/episodic/semantic/procedural memory, consolidation, metacognition) as labels for engineering records. The table separates the implicit claims by the kind of support they have.

| Implicit claim | Where | Support | Classification |
|---|---|---|---|
| A bounded, always-present working state (Task State) keeps the model on task better than the raw window alone | ADR-0007/0010, `taskstate/render.go` | LLM context-degradation studies (lost-in-the-middle and successors, [references/cognitive-theory.md](references/cognitive-theory.md) §2.1); no LC ablation of Task State | Research-supported direction, LC effect unmeasured |
| Cross-thread retrieval is needed for continuation | ADR-0010 B3 | **LC experiment:** 10/12 vs 0/12 history tasks, 1.07× prompt tokens, one model, 3 repeats (`docs/reports/context-continuity-2026-10-21.md` §B3) | Experimentally supported (against *no* cross-thread path only) |
| Curated fields (goal, brief, notes, resolution, final) are the right retrieval keys and values | ADR-0010 D3, `threadctx.go` | None. B3 did not compare designs; its history was written so the key facts reached notes | Engineering hypothesis — **tested here in EXP-001 and rejected for tool-result evidence** ([05](05-memory-architecture.md)) |
| Model output is never evidence; checks, host facts and settled executions are | ADR-0023, `verify/claims.go` (`SourceKindModel` untrusted) | Self-correction without external feedback fails (Huang et al., ICLR 2024); verbalized confidence is miscalibrated (references §2.8) | Research-supported |
| Freshness by pinned blob comparison at read time | ADR-0010 D4, `threadctx.Apply` | Lazy JTMS-style justification checking (Doyle 1979) — computational, not cognitive | Sound engineering; correctness tested; benefit unmeasured |
| Experience = verified procedural macro (exact actions, approved checks, ≤ 8 uses) | `EXPERIENCE_LEARNING_DESIGN.md`, ADR-0023 | Soar chunking's utility problem and over-generalization (references §2.5) argue for narrow, checked procedures; experience-reuse papers (AWM, ReasoningBank, SWE-Exp) gain from **abstracted** strategies, not exact replay | Safe by construction; transfer value **unmeasured** (`causal_benefit_unmeasured` is the stated contract) |
| Retention value = weighted sum of grade, trust, lifecycle, centrality, activation, access | `cognition/governor.go:467-499` | No source for the weights (0.25/0.18/0.22/0.16/0.09/0.06/0.04); doc and code disagree on lifecycle weights | Unsupported weights |
| Attention = priority ladder of 1–5 over failure/verification/reference items | `runtime/context_graph.go:358-410` | None cited; ladder encodes a reasonable "errors first" heuristic | Engineering heuristic, unmeasured |

## 3. Implementation inventory and participation in ordinary runs

Participation classes: **ALWAYS** (every run), **TOOL** (only if the model calls a tool), **HOST** (Host API only), **COND** (automatic but gated off by default).

| Domain | Mechanism | Code | Participation |
|---|---|---|---|
| Memory — working | Task State block (objective, brief, delivery, workflow, open units, notes ≤ 2 KiB, tasks), placed after the system prompt in every request; block ≤ 10 KiB | `taskstate/render.go:18,62-160`, `agent/loop.go:349-381`, `window/window.go:28-42` | ALWAYS |
| Memory — working | Window = newest contiguous whole tool-call groups; older groups drop | `window/window.go:64-158` | ALWAYS |
| Memory — episodic | `recall` over goal/brief/notes/resolution/final of ≤ 500 newest sessions (older ones only via an ASCII `instr` prefilter) | `runtime/threads.go:201-300`, `session/context.go:36-105`, `threadctx/threadctx.go:131-235` | TOOL |
| Memory — episodic | `read_thread`, optionally one transcript page (≤ 40 messages, ≤ 32 KiB) | `runtime/threads.go:121-198`, `runtime/transcript.go` | TOOL |
| Memory — semantic | Maintainer pass → `cognition_candidates` → Start index row (≤ 6 locators, ≤ 2 KiB) → `read_knowledge` | `runtime/cognition.go`, `runtime/knowledge.go:384-448` | COND (`EnableCognition`; `CognitionOptions.Auto` default off) |
| Memory — semantic | Native graph nodes (entity, belief, abstraction, negative, evidence) | `knowledge/graph.go`, `runtime/cognitive_graph.go:74-77` | HOST (`PutCognitiveNode`); never created by a run |
| Memory — procedural | Experience: propose → extract → validate → recall → adopt → apply → feedback | `runtime/experience*.go`, `toolset/cognitive.go:19-23` | TOOL (propose/recall/adopt/apply) + COND (extract, validate, feedback at run end) |
| Memory — procedural | Experience revision | `runtime/experience.go:355-383` | HOST only |
| Attention | `contextAttention` priority ladder, ≤ 8 items, ≤ 4 KiB | `runtime/context_graph.go:358-410` | TOOL/HOST (inside `read_thread` and `GetContextGraph`); **never injected into a request** |
| Reasoning | No reasoning state machine; workflow contract and per-step tool allowlist | `workflow/`, `agent/loop.go:320-381` | ALWAYS when a workflow exists |
| Reasoning / metacognition | `assess_cognition` (continue / gather_evidence / ask / defer / stop over exact records) | `toolset/cognitive.go:23` | TOOL |
| Belief revision | Applicability (`Decide`), `ClaimsConflict`, dependency recheck, source fences | `knowledge/knowledge.go:509-590`, `knowledge/semantics.go:320-374` | At read time, inside the TOOL/HOST reads above |
| Governance | Hooks at declared events; Governor retention analysis; LLM curator | `verify/hooks.go`, `runtime/governor.go:79-129`, `cognition/governor_curator.go` | Hooks ALWAYS (host-registered); Governor HOST; curator disabled by design |
| Verification | Required checks at completion; claims; work-unit checks; delivery | `agent/loop.go:465-546`, `agent/verifygate.go:43` | ALWAYS (required checks); claims/semantic levels opt-in |

Verified absences:

- **No raw-content retrieval.** Nothing in `contextSelect` or `ContextRowsMatching` reads `session_messages`; tool calls and tool results of earlier threads are reachable only by paging `read_thread(transcript=true)` (`session/context.go:36-105`). The preliminary finding is confirmed.
- **No perseveration or repeated-failure detection** in the agent loop (no match for repeat/identical-call/stuck detection in non-test `internal/agent/*.go`).
- **No automatic memory push** besides the Task State block and the Start index row (ADR-0010 decision 3, "no push", pending evidence).
- **`docs/attention-light-algorithm.md` describes the retired Node runtime.** Its formulas (truth reliability, hop decay 0.72, utility per token) have no Go counterpart; the document is not authoritative for the Go Core.

Checked and **not** a defect: `read_thread(transcript=true)` does not consult `Store.Projection`, while the host pager marks withheld rows. `Projection` withholds rows only when a `source_fences` row of scope `session` names the session (`session/projection.go:84-94`), and in exactly that case `ContextRow.Fenced` is true (`session/context.go:42`) and `readThread` returns `Withdrawn` with no transcript (`runtime/threads.go:142-145`). The agent path is stricter than the host path. A raw-content index must keep the same rule (§7 of [05](05-memory-architecture.md)).

## 4. What real runs actually use

Read-only analysis of the 260 TB2 evidence databases (254 non-maintenance sessions; every database but one holds a single session, because each trial starts in a fresh workspace):

| Mechanism | Sessions using it | Calls | Outcome |
|---|---:|---:|---|
| `note_write` | 117 / 254 (46%) | 397 | Notes are the one memory mechanism agents use without prompting beyond the tool description |
| `recall` | 17 / 254 (6.7%) | 17 | **All 17 returned zero hits**: the workspace had no other thread |
| `read_knowledge` | — | 4 | Returned the empty-index framing |
| `propose_experience`, `recall_experiences`, `adopt_experience`, `apply_experience`, `assess_cognition` | 0 | 0 | Not called |
| Maintenance sessions | 0 | — | Cognition maintenance never ran |
| All tool calls | — | 4,604 | 75% `bash`, 5% `write_file`, 2% `apply_patch` |

ADR-0010 B3 is the only run with multi-thread history: `recall` was called in 12/12 history runs and ranked the relevant thread first in 11/12 — after the tool description gained a sentence telling the model when to call it. In the `cache` task the fact was retrieved and not applied (2 of 3 failures).

Reading: in single-workspace benchmark trials the episodic and semantic layers have nothing to work with, the procedural layer is never invoked, and attention never reaches the model. **Notes plus Task State are the only cognitive mechanisms that shape ordinary runs.** That does not show the other layers are useless — TB2 cannot exercise cross-session memory — but it means no real-run evidence exists for them, and the benchmark LC uses most cannot produce it.

## 5. Is it one cognitive system?

Mapping the expected loop (experience → memory → attention → decision → action → new experience → knowledge → evidence → revision → behaviour) onto the code:

```mermaid
flowchart LR
  A[Action: tools] -->|session_messages, derived_origins, eval_results| E[Episode record]
  E -->|agent writes| N[Notes / Task State]
  N -->|ALWAYS in window| D[Decision: model]
  E -.->|TOOL recall: curated fields only| D
  E -.->|COND maintainer pass| K[Candidates]
  K -.->|Start locators + TOOL read_knowledge| D
  E -.->|TOOL propose + run-end extract| X[Experience]
  X -.->|TOOL recall/adopt/apply| A
  X -->|feedback at run end| X
  G[Attention ladder] -.->|only inside read_thread| D
  V[Checks / verification] -->|ALWAYS at completion| D
```

Solid edges run in an ordinary task; dotted edges need a tool call, a host call or a non-default option.

1. **The loop closes only through the model's initiative.** Every path from stored experience back to a decision except Task State is a tool the model must decide to call. There is no runtime trigger (error, repeated failure, user correction, task start in a used workspace) that brings memory to the model. Horon's thesis — memory is not consulted at the moment it matters (references/horon.md §2.1 P1) — describes LC's structure.
2. **Attention is detached.** The only attention computation runs inside `read_thread`; its result never shapes the request. Context selection (`window`) is recency-only and independent of attention.
3. **Learning does not change attention or retrieval.** Experience feedback revises the Experience itself; it does not change what `recall` ranks or what the window keeps.
4. **Belief revision is applied at read time but fed only by source changes and Experience feedback.** Failed checks or contradicted claims inside an ordinary run do not revise any stored note or candidate.
5. **Verification is the strongest, always-on part** and is the external grounding the other modules rely on.

Conclusion: the current Core is **a well-guarded evidence and storage substrate with a working-memory mechanism and four tool-gated feature groups**, not yet a cognitive loop. The guards (provenance, fences, applicability, settled-outcome rules) are the valuable part and should be kept; the missing parts are triggers and the episodic evidence base.

## 6. Over-design and simplification candidates

Each item is a candidate, not a decision; the falsifier says what evidence would keep it.

| Candidate | Evidence | Proposal | Keep if |
|---|---|---|---|
| Governor value function and LLM curator | Host-only; curator unreachable by design; weights unsupported; no run uses it | Freeze; no further investment; document as host retention tool, not cognition | A measured retention or capacity problem appears |
| Native graph node kinds entity/belief/abstraction/negative created only by host SDK | No run path creates them; no consumer reads them in ordinary runs | Do not extend; revisit when a run-time writer with evidence exists | A host integration uses them in real workflows |
| Two semantic record families (maintenance candidates vs native nodes) | Separate lifecycles (roadmap v1.1 "two-record-family view") | Do not add a third; any new derived knowledge goes into one of them | — |
| `attention-light-algorithm.md` | Describes retired Node runtime | Mark historical in its own tree (Integration Dependency: docs only) | — |
| Maintainer pass (model-written candidates) | 0 runs in TB2; external evidence that write-time LLM distillation loses facts (references/memory-systems.md §4.1, session-retrieval Part C) | Keep off by default; do not expand until EXP on candidate validation rate exists | Candidates validate at a measured rate and are read |

Nothing should be deleted on this branch: these are shared authoritative modules (ADR-0023), and deletion needs the Core 2.0 coordination in [14](14-core-2.0-integration.md).

## 7. Missing mechanisms

| Missing | Why it matters | Evidence | Where designed |
|---|---|---|---|
| Raw episodic evidence retrieval (tool calls, results, messages) | Errors, commands and measured values never reach curated fields | EXP-001 (R4): 6 of 2,698 error lines and 0 of 1,767 commands (tb2), 38 of 292,780 and 1 of 12,779 (omp) appear verbatim in their session's summary fields | [05](05-memory-architecture.md) §5 |
| Abstention in recall | `recall` returns hits for any token overlap; no score threshold | EXP-001: `recall` returned hits for every no-answer query on tb2 and omp (FalseHit 1.000, N = 40 each); 0.183 on synth, whose held-out text shares few words with the corpus | [05](05-memory-architecture.md) §5.4 |
| Runtime-triggered recall (error, repeat, start-in-used-workspace) | Memory not consulted when it matters | B3 needed a prompt change to make the model call recall; TB2 calls are untargeted | [04](04-target-architecture.md) §4, [15](15-implementation-roadmap.md) EXP-002 |
| Repeated-failure detection | No metacognitive monitor of the agent's own actions | No code path | [04](04-target-architecture.md) §4.2, EXP-003 |
| Supersession of facts across threads | Recency boost alone; newest-only retrieval fails update questions in all benchmarks | references/benchmarks-and-papers.md §5.1 | [05](05-memory-architecture.md) §6 |
| Abstracted (parameterized) procedural transfer | Exact-action macros transfer only to identical actions | Experience design; AWM/ReasoningBank/SWE-Exp gain from abstraction | [15](15-implementation-roadmap.md) Learning track |

## 8. Answers

| Question | Answer |
|---|---|
| Theories LC rests on | Implicitly: bounded working memory, episodic/semantic/procedural separation, justification-based truth maintenance, external grounding of metacognition. None is cited; the vocabulary is used as labels. |
| Research-supported | External grounding (model output is not evidence); bounded working state; lazy justification checking; narrow checked procedures as a safe floor. |
| Engineering assumptions | Curated-field recall keys; field weights 4/3/2/1.5/1; 30-day recency; Governor weights; attention ladder; 8 hits; 300-byte snippets. |
| Implemented but absent from ordinary tasks | Attention, Governor, native graph nodes, maintainer pass, Experience pipeline, `assess_cognition` (0 calls in 254 TB2 sessions). |
| Over-design | Governor weights and curator; host-only node kinds; second semantic record family. Not harmful while dormant, but they should not grow. |
| Missing | Raw episodic retrieval, abstention, runtime triggers, repeated-failure monitoring, supersession, abstracted procedures. |

## 9. Open questions

1. Does the B3 result hold when history facts are *not* written into notes? EXP-001 shows retrieval cannot reach them; the task effect needs an approved model run (EXP-002 in [15](15-implementation-roadmap.md)).
2. How often do real users run multiple threads in one workspace? The OMP session corpus (one project, many sessions, subagents) is the closest local proxy; LC Desktop usage data does not yet exist at volume.
3. Whether `recall`'s ≤ 500-row window hurts at scale was not measured (no LC workspace exceeds 500 sessions today).

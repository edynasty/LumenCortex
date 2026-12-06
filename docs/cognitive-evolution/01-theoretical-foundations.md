# 01 — Theoretical foundations for the LC Cognitive Core

- **Status:** RESEARCHING. Grades are per claim and per section (this doc §2, §3). No section is a design decision; this doc §5 principles carry their own status labels.
- **Date:** 2026-12-01
- **Scope:** the cognitive-science and AI theories that LC's Cognitive Core names or implicitly assumes, mapped onto a frozen-weight LLM coding agent, with a decision (ADOPT / ADAPT / REJECT) and a falsifier for each.
- **Inputs:** [02](02-current-architecture-audit.md) (audit of Core `d0e631d`); theory and LLM evidence from [references/cognitive-theory.md](references/cognitive-theory.md) (cited below as `§2.x`); agent-memory evidence from [references/memory-systems.md](references/memory-systems.md) and [references/benchmarks-and-papers.md](references/benchmarks-and-papers.md); retrieval-system evidence from [references/session-retrieval-and-harnesses.md](references/session-retrieval-and-harnesses.md); trigger design from [references/horon.md](references/horon.md); EXP-001 results as fixed for this program ([experiments/EXP-001-session-log-retrieval.md](experiments/EXP-001-session-log-retrieval.md)).
- **Downstream:** [03](03-reference-research.md), [04](04-target-architecture.md), [05](05-memory-architecture.md), [15](15-implementation-roadmap.md).

## 1. Why LC needs an explicit theory layer

[02](02-current-architecture-audit.md) §2 and §8 found that the Core documents cite no cognitive-science theory. They use its vocabulary — working/episodic/semantic/procedural memory, consolidation, metacognition, attention — as labels for engineering records. Three concrete harms follow.

1. **Unfalsifiable claims.** The Governor retention value function (`cognition/governor.go:467-499`) sums grade, trust, lifecycle, centrality, activation and access with weights 0.25/0.18/0.22/0.16/0.09/0.06/0.04 and cites nothing. The attention priority ladder (`runtime/context_graph.go:358-410`) has no source and never reaches a request. A named theory would have forced a form, a prediction and a test; a label permits arbitrary constants.
2. **Borrowed authority.** "Experience is procedural memory" and "notes are consolidation" read as if research endorsed the mechanism. §3 of this doc shows that the human constructs mostly *do not* transfer, and that where they do, the transfer is narrow and conditional.
3. **Mechanism confusion.** `recall` is described as episodic retrieval, but it scores only goal, brief, notes, resolution and final answer (`threadctx.go:128-257`; audit §4). In Tulving's terms it is a **semantic index over episodes**, and EXP-001 measured the consequence: on TB2 error-line queries it ranks the right session first for 13–28% of queries, raw-log search for 85–90% (five query draws, EXP-001 R4).

The purpose of this document is not to simulate a brain. It is to fix a vocabulary that can be defended, to state for each borrowed construct what plays its role in an agent and where the analogy stops, and to give every design decision a falsifier.

## 2. Method and evidence grades

### 2.1 Grades

The grade applies to a claim **in its home domain**. A construct can be A for humans and D for the agent mapping; each subsection therefore states the home-domain grade and the transfer grade separately.

| Grade | Meaning | Typical examples here |
|---|---|---|
| **A** | Replicated human or animal experimental evidence; convergent across studies and methods | Declarative/procedural dissociation in amnesia; unity/diversity of executive functions; power-law retention and the fan effect |
| **B** | Formal model with quantitative fit to data (equations, fitted parameters), or a normative framework whose properties are proven and implemented | ACT-R activation/utility equations; CLS simulations; power-law retention fits; AGM postulates; JTMS/ATMS |
| **C** | Empirical LLM-agent or LLM evidence (benchmark, ablation, controlled model experiment) | Lost-in-the-middle; self-correction without feedback; raw-vs-extracted memory |
| **D** | Engineering analogy only: the construct is borrowed as a name, with no evidence it holds for the agent | "Episodic buffer" for Task State; "global workspace" for a prompt; "consolidation" for a maintainer pass |

Qualifiers: `+`/`−` for within-grade strength; `[UNVERIFIED]` follows the reference notes' own usage. A theory that is A for humans and D for agents is **not** thereby valid for agents; the transfer needs its own C-grade evidence or an experiment.

### 2.2 Claim discipline used below

- `S#` and `L#` are the source IDs of `references/cognitive-theory.md` §1.1 and §1.2. A bare `§N` in §3 without a file name means that file's section N.
- Each claim cites a reference-note section, a `S#`/`L#` ID from it, or carries `[INFERENCE]` / `[UNVERIFIED]`.
- No paper, author, number or URL appears here that is not in the reference notes.
- Every mapping states (a) the agent mechanism that plays the role and (b) where the mapping breaks.
- Every decision states the mechanism-level consequence, not a slogan.
- Experiment IDs: EXP-001 (session-log retrieval, run), EXP-002 (triggered recall, model-in-loop), EXP-003 (repeated-failure monitor, offline), EXP-004 (abstracted procedure transfer), EXP-005 (belief revision / contradiction propagation), **EXP-006** (offline retrieval and ranking follow-up: storage, abstention on a dev split, decay, unit and cue ablations) and **EXP-007** (model-in-loop context placement and value granularity); the registry is [15](15-implementation-roadmap.md) §2.

## 3. Theories

### 3.1 Working memory — Baddeley & Hitch, episodic buffer, Cowan

**Core claim.** Short-term retention is a multi-component workspace: an attention-limited executive plus domain-specific stores (S1), later a fourth *episodic buffer* that binds subsystems and long-term memory into integrated episodes (S2). Miller's "seven" was "more … a rough estimate and a rhetorical device than … a real capacity limit"; the defensible limit is about 3–5 chunks, observable only under boundary conditions that prevent chunking or rehearsal (S3). (`references/cognitive-theory.md` §2.1)

**Grade.** A− for the multi-component model; B for a small capacity under boundary conditions (contested in commentaries `[UNVERIFIED]`). D for any fixed slot capacity in a transformer.

**Mapping.**

| Human construct | Agent role | Note |
|---|---|---|
| Limited active store | Context window of one call | Limited in tokens and in *effective use*, not in item slots |
| Episodic buffer | LC Task State (objective, brief, work units, notes ≤ 2 KiB; audit §3) | Functionally similar: small, integrated, interface to long-term stores |
| Rehearsal | Re-rendering Task State every request | Costs tokens; a stable prefix is what keeps the prompt/KV cache warm (§2.1) |
| Displacement forgetting | `window` drops whole tool-call groups oldest-first | Total and deterministic, unlike human displacement |

**Breaks.** Self-attention reads every token at every layer, so the failure is positional and interference-driven, not slot-limited (L1: U-shaped accuracy, >20% drop for GPT-3.5-Turbo, worst-case below closed-book; L2: reasoning degrades well before the technical maximum; L3: only about half of 17 long-context models keep satisfactory performance at 32K although all claim ≥ 32K; L4: irrelevant context sharply lowers accuracy). There is no time decay inside a context, and no binding: the model must re-read the block.

**Decision.** **ADAPT.** Keep Task State as a bounded structured buffer and treat placement and retrieved-k as measured parameters, not constants (ADR-0010 already keeps the request prefix stable). **REJECT** the claim that LC has a "capacity limit of N items" and any design that cites Cowan as a budget.

**H-WM-1.** A small structured state (notes ≤ 2 KiB) carries continuation better *per prompt token* than a raw transcript tail of equal tokens, and placement near the latest turn beats placement after the system prompt. **Test:** EXP-007 (model-in-loop, ≥ 3 repeats per arm; needs Owner budget). **Falsifier:** the difference falls inside the run-to-run noise band, or the raw tail wins per token.

### 3.2 Episodic memory — Tulving

**Core claim.** Episodic memory stores personally experienced, temporally dated events; semantic memory stores organized general knowledge, a "mental thesaurus" (S5). The 1972 chapter was a classificatory distinction; the claim that they are separate systems is later and less settled (S6; secondary source per `references/cognitive-theory.md` §2.2 `[UNVERIFIED]`).

**Grade.** A− for the episodic/semantic behavioural distinction; the separate-systems claim is weaker. LC's current use of the label is D.

**Mapping.** Episodic = `session_messages`: user and assistant messages, tool calls, tool results, with `session/seq` order and provenance. Semantic = notes, goal/brief, resolution, knowledge candidates. `Node.MemoryClass()` already encodes the split (audit §3), and `recall` searches only the semantic side.

**Breaks.** Human episodic memory is reconstructive and lossy; an agent transcript is verbatim and complete, so the agent problem is **access**, not storage fidelity (§2.2 (d)2). And agent "semantic" items are one episode's self-report, not a generalization across episodes.

**Decision.** **ADOPT** raw episodes as the primary evidence base. EXP-001 fixed this: raw session-log BM25 puts the right session first for 85–90% of TB2 error-line queries versus 13–28% for `recall` (five draws of N = 40, R4), while 6 of 2,698 error lines and 0 of 1,767 shell commands appear verbatim in their session's summary fields. **ADAPT** the semantic layer to an index over raw units instead of a substitute for them.

**H-EP-1.** Indexing bounded projections of tool results (first error line plus path, check ids, short command output) raises recall@k for episodic-cue queries without lowering precision@k on goal-type queries. **Test:** EXP-001 offline replay, split by cue type. **Falsifier:** the precision drop exceeds the recall gain.

### 3.3 Semantic memory

**Core claim.** Semantic memory is context-free organized knowledge (S5), part of the declarative system alongside episodic (S8). Cohen & Squire's amnesic patients retained a mirror-reading skill at control rate for ≥ 3 months while declarative data was lost — "knowing how" versus "knowing that" (S7). (§2.2)

**Grade.** A for the declarative/nondeclarative dissociation; B− for a clean episodic/semantic boundary. D for LC notes being "semantic memory".

**Mapping.** Notes, candidates, Start index rows, knowledge-graph nodes; model weights also carry general knowledge, though CoALA classifies weights as *implicit procedural* memory (S39) — a taxonomy tension `[INFERENCE]`.

**Breaks.** Semanticization in humans is gradual extraction across many episodes; LC notes are written in one shot by the model inside one episode. External evidence agrees that distilled values lose detail while distilled *keys* help: LongMemEval reported +9.4% recall@k and +5.4% accuracy for facts as extra keys over raw values, and Zep's fact-only values lost 9–18% on single-session-assistant questions (`references/memory-systems.md` §4.1). LC's `recall` is exactly the losing configuration.

**Decision.** **ADAPT.** Keep semantic records as derived, provenance-bound navigation aids: they point to `session/seq` locators and never act as the value or as evidence. **REJECT** the reading that a note is a validated fact (ADR-0023 already forbids it).

**H-SEM-1.** Notes as keys over raw values beat notes as values on detail queries, while preserving note-query quality. **Test:** EXP-001 offline arm (raw units keyed by raw text + goal + notes versus notes-only). **Falsifier:** notes-as-values matches or beats the keyed arm on MRR.

### 3.4 Procedural memory

**Core claim.** Skill knowledge is stored separately from declarative data and is not verbally reportable (S7, S8). Soar's chunking produces such knowledge by back-tracing the dependencies of a resolved substate (S19, S27; §2.5), and its utility problem shows learned rules can cost more to match than they save (S21, S22).

**Grade.** A for the human dissociation; B for chunking as a mechanism; C for LLM-agent lesson libraries (gains are real but aggregate); D for LC Experience as "procedural memory".

**Mapping.** LC Experience = exact tool/argument-digest sequence with host-check conditions (audit §3). Harness code and frozen weights are the other procedural carriers (S39). The model reading a macro is *interpreting a description*, not executing compiled skill `[INFERENCE]`.

**Breaks.** Human procedural memory is implicit; LC's is explicit text. LC's exact matching is a chunk with maximal specificity — safe, but transfers only to identical actions, while Soar's own successor (EBBS) targets "as general as possible without being over general" (S27). That needs a causal dependency trace the LLM does not emit (§2.5 (d)1). External agent evidence points the other way for *this* memory kind: abstracted workflows and strategies beat raw replay (AWM +51.1% relative on WebArena; SWE-Exp 35.4 → 42.0 Pass@1; `references/benchmarks-and-papers.md` §3), with k = 1 best and failures helping only when distilled.

**Decision.** **ADAPT.** Keep exact-action macros as the check-verified floor (ADR-0023). Permit abstracted procedure *candidates* whose conditions are framework-observed (files, blobs, check ids), never model-asserted, and never self-escalated to policy. **REJECT** automatic generalization from LLM-written lessons.

**H-PROC-1.** Abstracted candidates (same tool sequence, parameterized arguments and conditions) raise application coverage on held-out tasks but also raise the failed-application rate; the crossing point decides whether abstraction ships. **Test:** EXP-004 (offline matching replay plus model-in-loop outcome check). **Falsifier:** coverage rises with no counterexample rise, or neither moves.

### 3.5 Global workspace theory / global neuronal workspace

**Core claim.** Specialized processors compete for a limited-capacity global workspace; winning content is broadcast to all processors (S24). In the neuronal model, workspace neurons are mobilized in effortful tasks and after errors, and selectively mobilize or suppress processors (S25, S26). (§2.6)

**Grade.** A− as a theory of conscious access (contested by rival accounts `[UNVERIFIED]`); D as a control architecture for an agent. L15's learned shared workspace is architecture-internal, not evidence for LC.

**Mapping.** Workspace ↔ the prompt of one call; specialists ↔ tools, checks, retrieval; competition ↔ harness policy deciding what enters the prompt; recruitment ↔ spending more context and deliberation after a failure.

**Breaks.** In GWT the capacity limit *does explanatory work*; the context is large and selection is a cost decision. Transformer attention already reads all tokens globally, so "broadcast" adds nothing mechanistic `[INFERENCE]`. LC has no competing specialists, and building bidding machinery has no evidence of benefit.

**Decision.** **REJECT** the workspace and consciousness framing, and any "specialists bidding for context". **ADAPT** one reframed implication: allocate retrieval and deliberation *on external signals* (failed check, novelty), not uniformly.

**H-GW-1.** At an equal total token budget, injecting validated locators after a failed check yields higher repair success than injecting the same budget at run start. **Test:** EXP-002. **Falsifier:** repair success is equal or lower, or the token cost rises without a success gain.

### 3.6 ACT-R — activation, rational analysis, utility

**Core claim.** Declarative retrieval is gated by activation: $A_i = B_i + \sum_j W_j S_{ji}$, with base-level learning $B_i = \ln(\sum_j t_j^{-d})$, $d = 0.5$, spreading $S_{ji} = S - \ln(\text{fan}_j)$, and retrieval probability a logistic in $(A_i - \tau)$ (S13, S14). Anderson & Schooler showed that need probability is ≈linear in past frequency and a power function of time since last use (exponents .73/.77/.83 across three corpora), which the base-level equation was built to track (S12). Production utility is $U = PG - C$ with delta-rule learning (S13, S14). (§2.4)

**Grade.** A−/B for human memory (power-law retention is broadly replicated; S16 shows fixed-$d$ does not fully fit spacing); D for agent memory ranking, where no source tests the form.

**Mapping.**

| ACT-R term | Agent role | LC today |
|---|---|---|
| $t_j$, presentations | Confirmed *uses*: retrieved and then cited or adopted with a settled outcome | Not recorded; only `UpdatedAt` |
| Power decay $d$ | Recency prior | Exponential $1 + 0.5\cdot2^{-\text{age}/30}$ |
| $\text{fan}_j$ | Cue specificity | IDF $\ln(1+N/df)$ — the same idea `[INFERENCE]` |
| $\tau$, $P_i$ | Abstain when no item is good enough | Any positive score qualifies; ≤ 8 hits |
| Utility $U = PG - C$ | Procedure ordering by success and cost | Experience keeps counts explicitly not as confidence |

**Breaks.** Activation predicts *need*, not *truth*; LC invariants already forbid rank standing in for evidence (ADR-0023). Retrieval events are endogenous — counting displays is rich-get-richer — so only confirmed uses may feed a base-level term `[INFERENCE]`. The time base (days, tasks, commits) is undecided, and $d = 0.5$ was fitted to lab lags from seconds to days, not to agent stores. Decay would also bury low-frequency safety knowledge, which LC protects.

**Decision.** **ADAPT** the functional form only: confirmed-use counting, a fitted decay, and an abstention threshold. **REJECT** transferring parameter values, latency equations, or loose delta-rule credit assignment.

**H-ACT-1.** On LC's own histories, next-need odds are a power function of lag and ≈linear in frequency, and a confirmed-use base-level term beats the 30-day `UpdatedAt` boost on MRR. **Test:** EXP-006 (offline log analysis, sliding windows as in S12, plus replay of ranking variants). **Falsifier:** an exponential fits better by AIC/held-out likelihood, or frequency adds no predictive value.

### 3.7 Soar — impasses, chunking, utility problem

**Core claim.** A decision cycle proposes, evaluates and applies operators; insufficient knowledge creates an **impasse** and a substate. Three impasse types: state no-change, operator tie/conflict, operator no-change. **Chunking** back-traces the rules that produced a substate result, turns the tested superstate elements into conditions and the result into an action, converting deliberate reasoning into parallel rule firing (S18, S19, S27). It requires deterministic substate decisions and is not used with numeric preferences (S27). Later Soar adds cue-based semantic memory and a per-decision episodic snapshot (S27), plus forgetting (S23). (§2.5)

**Grade.** B for the architecture's demonstrations; A for the **utility problem** as a negative result (S21, S22); D for "LC Experience is chunking".

**Mapping.**

| Soar | Agent | LC today |
|---|---|---|
| state no-change / tie / no-change | No plan; ambiguous fix; repeated identical tool call | No explicit detection (audit §4) |
| impasse resolved in substate | Check failed, then passed after deliberate work | Check results are runtime facts |
| chunk (tested conditions → result) | Precondition assertions bound to checks → action sequence | `ExtractExperience` / `ValidateExperience` |
| over-general chunk | A lesson whose conditions omit what mattered | LC refuses semantic generalization |
| expensive chunk | A library that costs tokens and distracts | Bounded (≤ 8 uses, 64 KiB, ≤ 8 hits) |

**Breaks.** Chunking's generality comes from a formal dependency trace; an LLM emits no faithful trace of which state elements were causally used, so any written condition is a hypothesis. LC's exact macro is the maximally specific chunk — safe, zero transfer.

**Decision.** **ADAPT** impasse-*triggered* extraction: propose candidates from runs where a check went fail → pass, with framework-observed conditions, and audit per-item utility. **REJECT** automatic chunking of model reasoning and unbounded lesson libraries.

**H-SOAR-1.** Candidates extracted from resolved-impasse runs validate more often and get more successful reuse than candidates from smooth runs. **Test:** EXP-004 (archive mining over existing Experience pipeline records, then transfer check). **Falsifier:** validation and reuse rates are equal.

### 3.8 Executive control — Miyake; Norman & Shallice

**Core claim.** Executive function decomposes into Shifting, Updating and Inhibition, moderately correlated (.42–.63) but separable in confirmatory factor analysis of 137 participants (S28); the later bifactor model has a Common EF factor plus updating- and shifting-specific factors, and no inhibition-specific factor (S29). Routine action is contention scheduling among schemas, with a Supervisory Attentional System biasing schemas under novelty, planning, error correction, danger or strong habits (S30). (§2.7)

**Grade.** A for unity/diversity as a latent-variable result; D for "LC has executive modules".

**Mapping.**

| EF | Agent failure | LC hook |
|---|---|---|
| Updating | Acting on a superseded plan, stale note, old file content | Blob-pinned notes, stale flag, dependency pins |
| Shifting | ≥ 3 repeats of a failing action; not switching subtask | None (audit §4). EXP-003: identical failing repeats are rare (0/90 failed TB2 trials reach 3) |
| Inhibition | Following instructions embedded in tool output or retrieved text | "Earlier work, not instructions" framing; exact conditions |
| SAS | Supervisor that intervenes when routine policy fails | Workflow gates, hooks, required checks |

**Breaks.** EF factors are statistical decompositions of human performance variance, not installable modules. In agents the supervisor can be a *different process with different information* (checks, runtime facts) — an advantage the human analog lacks.

**Decision.** **ADAPT** as failure classes and external triggers, not as modules. **REJECT** any claim that LC implements executive functions.

**H-EF-1.** Externally triggered intervention on ≥ 3 identical actions without a state change lowers loop incidence without lowering success. **Test:** EXP-003 (offline detection over recorded runs; intervention arm needs a model run). **Falsifier:** loop incidence is unchanged, or success drops more than the loop saving. **Result (2026-12-01):** EXP-003 pre-registered the offline precondition under the same ID (loops reach $n \ge 3$ in ≥ 5% of failed TB2 trials) and rejected it: 0/33 test, 0/57 dev. With no loops to prevent, the intervention form is moot for identical actions; it is untested for strategy-level persistence ([10](10-metacognition.md) H-STRAT-1).

### 3.9 Metacognition — Flavell; Nelson & Narens; LLM calibration

**Core claim.** Metacognition splits into a meta-level and an object-level: **monitoring** carries information up (judgments of learning, feeling-of-knowing, confidence), **control** carries decisions down (allocate study time, terminate search) (S31, S32). LLM evidence: calibration is good when the answer format is constrained and logits are available (L5); black-box verbalized confidence is overconfident (L6); *intrinsic* self-correction without external feedback does not help and can hurt — GPT-3.5 GSM8K 75.9 → 75.1 → 74.7, CommonSenseQA 75.8 → 38.1, GPT-4 GSM8K 95.5 → 91.5 → 89.0 — and earlier gains depended on oracle labels (L7); successful self-correction needs reliable external feedback (L8). (§2.8)

**Grade.** A for the monitoring/control framework; A− for human calibration measures; **C** for every LLM finding above.

**Mapping.** Monitoring ↔ predicting whether a retrieved item applies or an action will pass; control ↔ retrieve, verify, ask, stop. LC stores optional `ModelConfidence` and forbids it from conferring authority (ADR-0023), which L6/L7 support.

**Breaks.** Human monitoring uses fluency and familiarity cues; LLM fluency is a bias toward its own samples (L5). Coding actions have no answer set to calibrate over, and API models may not expose logprobs `[INFERENCE]`. Same-model self-verification is not independent monitoring.

**Decision.** **ADOPT** external grounding of monitoring: triggers on check regressions, repeated actions, stale flags. **REJECT** intrinsic self-correction loops and any authority for verbalized confidence or LLM-rated importance. LC's "no model self-verification" invariant is evidence-backed, not merely cautious.

**H-META-SR** (labelled H-META-1 until 2026-12-01). Model self-report ("I am stuck", verbalized confidence, a claim of completion) does not predict the runtime state (repeat detected, later validation outcome) better than chance, while external signals do. **Test:** EXP-009 (AUROC on recorded TB2 trials against verifier reward, [10](10-metacognition.md) §6). **Falsifier:** self-report AUROC ≥ external-signal AUROC, or ≥ 0.7 against validation. *Renamed* because EXP-003's pre-registered protocol used H-META-1 for a different hypothesis, the monitor's false-alarm rate; EXP-003 did not test this one.

### 3.10 Belief revision — AGM, JTMS, ATMS, knowledge conflict

**Core claim.** AGM defines expansion, contraction and revision over deductively closed belief sets, with partial-meet contraction and revision via the Levi identity; minimal change needs an extra-logical selection function or entrenchment (S33). Propositional revision is expensive (Eiter & Gottlob; exact class `[UNVERIFIED]`, §5.1). A JTMS labels nodes IN/OUT from justifications with in- and out-lists and relabels incrementally; contradictions trigger dependency-directed backtracking (S34). An ATMS labels each node with the minimal consistent assumption sets and records nogoods (S35). LLM consumers are receptive to coherent conflicting evidence but show confirmation bias when the evidence partly agrees with parametric memory (L9). (§2.9)

**Grade.** B− for AGM (normative, intractable in the general case); B for TMS as implemented systems; C for L9.

**Mapping.** LC already has a lazy JTMS core: `NodeRef{ID,Version}` pins, read-time `checkCognitiveDependencies` (same version, active, time-valid, visible, scope, unchanged sources; depth ≤ 32; cycles refused), plus stale flags on blob change. ATMS-style *environments* map to a small fixed assumption set (commit/branch, toolchain, model version).

**Breaks.** AGM needs a logic and closure LC does not have; agent knowledge is natural-language claims plus exact assertions, and entailment between them is not computable. TMSs assume justifications are faithful; the LLM's are not, so LC must take justifications from sources observed and checks run. And a correct store can still be misused by a prior-consistent stale item (L9).

**Decision.** **ADAPT** lazy, justification-based revision with explicit conflict (ADR-0023: equal supported conflicts stay conflicts), and add environment labels for the fixed assumption set. **REJECT** full AGM revision, forced entrenchment, non-monotonic out-lists, and any rewrite-on-read.

**H-BR-1.** For injected source changes (edit, delete, revoke, dependency revision), every transitively dependent item is reported non-applicable at next read (recall 1.0) and no unaffected item is (precision 1.0); contradiction propagation with an explicit `conflict` state beats silent overwrite or forced choice on downstream stale-fact action rate. **Test:** EXP-005 (synthetic graph mutations offline; the stale-presentation arm needs a model run). **Falsifier:** any miss, any false withdrawal, or no downstream difference.

### 3.11 Continual learning — catastrophic forgetting, EWC, frozen weights

**Core claim.** Sequentially trained backprop networks interfere catastrophically; new associations overwrite old ones far beyond human retroactive interference (S37). EWC mitigates this by slowing learning on Fisher-important weights (S38). CLS explains why interleaved replay avoids it (S9; this doc §3.12). (§2.10)

**Grade.** A for catastrophic interference in standard networks; B for EWC on its benchmarks (comparative surveys `[UNVERIFIED]`); D for applying either to LC.

**Mapping.** LC does not touch weights. Its learning is (1) in-context within a run, (2) cross-run retrieval, (3) procedure libraries, (4) human-authored harness/prompt change — the CoALA enumeration (S39). Its forgetting analogs are **retrieval interference** (near-duplicates outcompete the canonical item), **lossy consolidation**, **window eviction**, and **substrate drift** (a provider model change invalidating procedures validated under the old model) `[INFERENCE]`.

**Breaks.** Stability/plasticity is a capacity trade-off inside shared parameters. In an append-only external store stability is free; the trade-off moves to **retrieval budget and ranking**: which records the model actually sees.

**Decision.** **ADOPT** append-only external memory as the learning substrate, with model/version recorded as a validity assumption. **REJECT** fine-tuning or EWC as LC "learning".

**H-CL-1.** Injecting near-duplicate items lowers recall@k of the older canonical item unless deduplicated, and this is measurable before any model call. **Test:** EXP-006 (synthetic near-duplicate injection over the EXP-001 harness). **Falsifier:** no drop at realistic duplicate rates. Substrate drift (H-CL-2, deferred) requires replaying validated items under two models; it needs an approved budget and is listed in §6 of this doc.

### 3.12 Consolidation — CLS, replay, schema-consistent fast learning, reconsolidation

**Core claim.** Fast hippocampal storage supports reinstatement of recent memories while neocortical synapses change a little on each reinstatement, so structure is discovered only with gradual, interleaved learning (S9). The update adds goal-dependent replay weighting, some hippocampal generalization, and **rapid neocortical learning for schema-consistent information** (S10). Reconsolidation: a reactivated consolidated memory returns to a labile state and can be disrupted (S11). (§2.3)

**Grade.** A−/B for CLS (computational plus lesion evidence); A− for rodent reconsolidation; human replication debated `[UNVERIFIED]`; D for "the maintainer pass consolidates".

**Mapping.** Fast store ↔ transcripts and candidates; slow store ↔ the frozen model plus validated records; consolidation ↔ offline transformation into compact validated records (`ExtractExperience` → `ValidateExperience`, Governor tiering); interleaving ↔ requiring ≥ 2 independent episodes; schema-consistent fast-tracking ↔ candidates that agree with already-validated items; reconsolidation ↔ revalidation at read/adoption time.

**Breaks.** LC has no slow parametric learner — substrate change happens when the provider ships a model, outside LC's control. External stores do not interfere by overwriting; interference appears at retrieval and in lossy merging. And biological reconsolidation *modifies* the trace (history lost), which for an auditable agent is a defect.

**Decision.** **ADAPT** multi-episode promotion with schema-aware fast-tracking and revalidation on read. **REJECT** rewrite-on-read and lossy merging. Keep the maintainer off by default until candidates validate at a measured rate (audit §6).

**H-CLS-1.** Promoting a candidate only after support from ≥ 2 independent episodes lowers the later invalidation rate without an unacceptable coverage loss. **Test:** EXP-004 harness extended with an offline promotion simulation over candidate history. **Falsifier:** invalidation rates are equal, or coverage falls more than the agreed margin.

### 3.13 Cue compatibility (encoding specificity) — unverified

**Core claim.** Retrieval succeeds when the cue matches the way the trace was encoded, not merely when the content is "present" `[UNVERIFIED — standard formulation, but not covered in references/cognitive-theory.md; do not quote until a source is added]`.

**Grade.** `[UNVERIFIED]` in this program; **C** for the empirical proxy below.

**Mapping.** The cue is the model's query text; the trace is a transcript row. EXP-001's real-data queries were sampled words from the evidence line — known-item retrieval — which maximizes cue–trace overlap and therefore overstates lexical advantage. This is the stated lexical-bias threat.

**Decision.** **ADOPT** the measurement consequence: every retrieval result must be reported separately for known-item and paraphrased cues; natural-language "why did we decide X" and cross-lingual queries are the hard class. Hybrid (raw + embedding RRF) helped cross-lingual (XLING hit@8 0.333 vs 0.167) but hurt MRR on code and on every real tb2 evidence type (EXP-001).

**H-CUE-1.** Under paraphrased or cross-lingual cues the BM25 advantage over current `recall` shrinks and a hybrid ranker wins some classes, while under known-item cues lexical remains better. **Test:** EXP-001 offline extension with paired cue rewrites. **Falsifier:** one ranker wins every cue class by ≥ 0.05, which would settle the hybrid question.

### 3.14 Event segmentation and episode boundaries

**Core claim.** Soar stores an episodic snapshot automatically at the end of each decision (S27), and CoALA defines its decision cycle as planning → one grounding or learning action → execution, with working memory persisting across calls (S39). Granularity matters empirically: benchmark chunking results depend on the reader (`references/benchmarks-and-papers.md` §2.5); LC's unit today is the session for `recall` and the tool-call group for the `window`.

**Grade.** C/D — no theory of human event segmentation was reviewed in the reference notes.

**Mapping.** Natural boundary candidates: model call, tool-call+result, check outcome, thread. EXP-001 used tool call + result as one indexed unit; the audit shows the window already evicts by that unit.

**Decision.** **ADOPT** tool-call+result as the retrieval and eviction unit (consistent with the window), with the session kept as a coarser second hit (`references/benchmarks-and-papers.md` §5.2). **REJECT** turn- or token-level fragmentation, which loses the action–outcome pairing.

**H-SEG-1.** A tool-call+result unit beats message-level and session-level units on evidence-unit recall, at equal returned bytes. **Test:** EXP-001 offline unit ablation. **Falsifier:** message-level or session-level wins on unit-recall at equal bytes.

### 3.15 Interference and forgetting

**Core claim.** Retention follows a power law rather than an exponential (S17 `[META-ONLY]`; Anderson & Schooler's exponents, this doc §3.6), spacing effects are real and not fully captured by a fixed decay (S16), the fan effect makes a cue that matches many items less informative (S13), and Soar implements deliberate forgetting of working and procedural memory (S23). For agents, interference reappears as near-duplicate competition in top-k and as lossy merging (`references/cognitive-theory.md` §2.4, §2.5, §2.10).

**Grade.** A− for human retention and fan effects; B for the ACT-R fits; C for the agent analog (CL-2 is untested).

**Mapping.** IDF already prices cue fan. LC's recency multiplier is a bounded exponential, and ADR-0023 protects low-frequency safety and counterexample knowledge from LRU/TTL deletion, which pure decay would violate.

**Breaks.** External records do not decay; only their ranking does. "Forgetting" in LC is never deletion — it is non-selection, which must remain reversible and auditable.

**Decision.** **ADOPT** decay-as-ranking with an explicit protection class. **REJECT** decay-as-deletion, and any recency term that can push a protected counterexample out of the returned set.

**H-FOR-1.** Under the current `(1 + 0.5·2^{-\text{age}/30})` boost, an old counterexample note falls out of the top-k when many recent similar notes exist; a protection class or a flatter decay keeps it in. **Test:** EXP-006 offline fixture (`references/memory-systems.md` §5.6 H7). **Falsifier:** the boost does not displace the counterexample at realistic volumes.

## 4. Summary table

Decision codes: **A** = adopt as stated, **A′** = adapt (mechanism kept, claim narrowed), **R** = reject.

| Theory | Grade (home / transfer) | LC mechanism today ([02](02-current-architecture-audit.md)) | Decision | Hypothesis |
|---|---|---|---|---|
| Working memory / episodic buffer | A− / D | Task State block (ALWAYS), window by tool-call group | A′: bounded structured state, measured placement and k | H-WM-1 (EXP-007) |
| Episodic memory | A− / C | `session_messages` exists but is unindexed; `recall` is semantic-only | A: raw units are the evidence base | H-EP-1 (EXP-001) |
| Semantic memory | A / D | Notes, candidates, Start index, knowledge nodes | A′: derived keys bound to locators, never values | H-SEM-1 (EXP-001) |
| Procedural memory | A / C | Experience exact-action macro; 0 calls in TB2 | A′: keep the floor; abstracted candidates only, framework-observed conditions | H-PROC-1 (EXP-004) |
| Global workspace | A− / D | Prompt as the only broadcast medium; no competition | R (metaphor); A′ on error/novelty-triggered recruitment | H-GW-1 (EXP-002) |
| ACT-R | A−/B / D | Field-weighted lexical score, 30-day exponential boost, no threshold | A′: confirmed-use base-level, fitted decay, abstention | H-ACT-1 (EXP-006) |
| Soar | B / D | No impasse detection; Experience extraction at run end | A′: impasse-triggered extraction, bounded library | H-SOAR-1 (EXP-004) |
| Executive control | A / D | No shifting monitor; updating via pins/stale flags | A′: failure classes plus external triggers | H-EF-1 (EXP-003) |
| Metacognition | A / C | `assess_cognition` (0 calls); confidence without authority | A: external grounding; R: self-report authority | H-META-SR (EXP-009); monitor false alarms H-META-1 (EXP-003, undecided) |
| Belief revision | B−/B / C | Lazy JTMS dependency recheck; explicit conflicts | A′: add environment labels; keep lazy, explicit conflict | H-BR-1 (EXP-005) |
| Continual learning | A / C | Append-only store; no dedup; no model version on validity | A: append-only; A′: dedup, model-version assumption | H-CL-1 (EXP-006) |
| Consolidation / reconsolidation | A−/B / D | Maintainer off by default; `ExtractExperience` → `ValidateExperience` | A′: ≥ 2-episode promotion, schema fast-track, revalidate-on-read | H-CLS-1 (EXP-004) |
| Cue compatibility | `[UNVERIFIED]` / C | Lexical-only `recall`, any-score acceptance | A: measure cue classes; A′: optional hybrid | H-CUE-1 (EXP-001) |
| Event segmentation | C/D | Session unit for `recall`; tool-call group for `window` | A: tool-call+result unit plus coarser session hit | H-SEG-1 (EXP-001) |
| Interference / forgetting | A−/B / C | IDF (fan) + recency boost; protected class exists but unused | A: ranking decay with protection; R: decay as deletion | H-FOR-1 (EXP-006) |

## 5. Cross-cutting principles

Each principle is the minimum common conclusion of the sections that imply it. Status labels are the program's (RESEARCHING / HYPOTHESIS / EXPERIMENTALLY_SUPPORTED / PROPOSED / FROZEN).

**P1 — External grounding over self-report. EXPERIMENTALLY_SUPPORTED (C).** Intrinsic self-correction without feedback fails or degrades (L7), verbalized confidence is overconfident (L6), and success needs reliable external feedback (L8). LC's checks and receipts are the grounded monitor; model text is never evidence (ADR-0023). *Implication:* monitors trigger on runtime facts; self-report can at most nominate a hypothesis.

**P2 — Raw episodes are the evidence base; abstractions are derived, bound, and revisable. EXPERIMENTALLY_SUPPORTED for retrieval (C), PROPOSED for promotion.** EXP-001 (R4): raw-log BM25 R@1 0.85–0.90 versus 0.13–0.28 for `recall` on TB2 error queries; < 3% of error and command atoms are covered by summary fields. External: facts-as-keys help, summaries-as-values lose (`references/memory-systems.md` §4.1). *Implication:* notes, candidates and Experience cite `session/seq` or `path@blob`; a derived item without a live support set is withdrawn, not silently kept.

**P3 — Retrieve at the moment of need, driven by runtime signals rather than by model initiative. HYPOTHESIS.** `recall` was called in 17/254 TB2 sessions, all zero hits; the B3 gain required a prompt sentence; agent-driven exploration found error evidence 0.20 (tb2) and 0.15 (omp) of the time versus 0.95 and 0.70 for one raw-log call (EXP-001 R4). Horon's thesis is that plain notes fail exactly when the agent does not feel it is erring (`references/horon.md` §2.1). *Implication:* triggers are error, repeated failure, user correction, and start in a used workspace (EXP-002, EXP-003).

**P4 — Bound the working state and price attention in tokens. HYPOTHESIS (supported directionally by C-grade evidence).** Position and distractor effects are replicated in LLMs (L1–L4); LC's Task State effect is unmeasured; its attention ladder never reaches a request (audit §3). *Implication:* every always-present block has a byte budget and a measured marginal value; nothing is injected at the tail that could be served on demand.

**P5 — Need is not truth; ranking is ordering only. PROPOSED (invariant).** Activation, IDF, recency, frequency and importance predict whether an item is *wanted*, never whether it is *right* (ADR-0023; this doc §3.6). *Implication:* a score may order, cap or abstain; it may never mark a claim validated.

**P6 — Abstain instead of returning weak matches. EXPERIMENTALLY_SUPPORTED as a requirement (C, directional); the lexical signal for it is weak.** EXP-001 (R4): `recall` returned hits for every no-answer query on tb2 and omp (FalseHit 1.000) and 0.183 on synth; a raw retriever without a threshold is no better (1.000 / 1.000 / 0.667). A score-coverage threshold θ = 0.8 cut raw false hits only to 0.450 / 0.775 / 0.450 (exchange units; 0.325 / 0.725 with message units on tb2 / omp) while 0.98 / 0.92 / 0.86 of positive queries stayed answered — a sweep over test queries, so θ is not yet chosen. Distraction studies agree that irrelevant context hurts (L4). *Implication:* an uncalibrated "any positive score" rule is a defect; thresholds are part of the contract, large histories need a second signal, and lexical coverage alone never licenses an unrequested push.

**P7 — Small k for guidance, larger k only for evidence. EXPERIMENTALLY_SUPPORTED (C).** SWE-Exp and ReasoningBank peak at k = 1 for injected strategies; evidence retrieval has an interior optimum; EXP-001's hybrid helped cross-lingual but hurt code MRR. *Implication:* k is per-channel and measured, not one constant 8.

**P8 — Do not simulate a brain for its own sake. PROPOSED (design rule, FROZEN for this branch).** Every mapping above either changes a mechanism or is rejected; consciousness, reconsolidation-style rewriting, competitive specialists and EF modules change nothing measurable. *Implication:* a theory enters LC only with a mechanism, a metric and a falsifier.

**P9 — Learning is check-gated, append-only and audited. PROPOSED (partly EXPERIMENTALLY_SUPPORTED).** LLM-judged success as authority is unsound (AWM/ReasoningBank use model judges; `references/benchmarks-and-papers.md` §3); LLM destructive updates are fragile (`references/memory-systems.md` §5.4). *Implication:* promotion needs a checked outcome; revisions are immutable; deletions are withdrawals with reasons.

**P10 — Substrate drift is a first-class hazard. HYPOTHESIS.** No verified source quantifies validated procedures failing after a model upgrade (reference note §5.4 item 5). *Implication:* validity records carry the model id/version that validated them; a provider change invalidates claims about *transfer*, not about the recorded evidence.

## 6. Open questions

1. **Presentation event for a base-level term.** Display, `read_thread`, citation in a passing resolution, or Experience adoption? Displays are endogenous to ranking and would create rich-get-richer loops (this doc §3.6).
2. **Time base.** Wall-clock days, task count, or commit count for need and staleness. Repository state changes by commit; Mylyn's event clock suggests event-count time (`references/cognitive-theory.md` §2.4 (d)3; ACT-4).
3. **Unit granularity.** Tool-call+result is assumed best (this doc §3.14, H-SEG-1); a reader-dependence result would leave it per-task rather than global.
4. **Privacy of episodic indexing.** LC forbids raw command text in cognitive memory; can error-line digests plus paths preserve EXP-001's recall? (reference §5.1 item 11).
5. **Abstention calibration.** Which score statistic (top-1 coverage, margin, IDF mass) gives a usable threshold across workspaces without per-workspace fitting?
6. **Substrate drift.** H-CL-2 requires replaying validated items under two models; budget approval pending. Until measured, model-version assumptions are a precaution, not a finding.
7. **Semanticization without an episode battery.** Can a candidate written in one episode ever become semantic memory, or must every semantic item be re-derived across ≥ 2 episodes (this doc §3.12)? The promotion policy is untested either way.
8. **Do any of these constructs predict coding-task success at all?** No source here evaluates long-term memory for coding agents on workspace-changing tasks (`references/memory-systems.md` §6 item 10; `references/benchmarks-and-papers.md` §6). Every mapping is therefore conditional on LC's own experiments, starting with EXP-001's offline results.

---

## 7. Phase 4 ECA 规范理论增补与严格证据分级（响应 Astra `CE-18` 与 Carbon 独立理论审查）

在保留 §§1–6 经典认知心理学审计结论的基础上，Phase 4 引入 **Epistemic Control Architecture (ECA)** 规范性计算理论层，并强制按照 Astra `CE-18` 要求将每一项理论组件明确标注为四级之一：**`ANALOGY`（启发性类比）**、**`HYPOTHESIS`（待检验假说）**、**`OFFLINE_PROTOTYPED`（离线算法/语料原型验证，非在线因果）**、**`UNPROVEN`（在线模型任务因果未证明）**。任何理论不得因作者提出或合成数据 100% 准确而被默认为生产有效。

| 理论 / 算法组件 | 核心学术来源 | 在冻结权重 LLM Agent 中的计算对应 | 不可转移边界 | Phase 4 严格分级 | 证伪 / 验证通道 |
|---|---|---|---|---|---|
| **三级认识论证据导航（L1）** | Episodic vs. Semantic Memory (Tulving) + Information Foraging (Pirolli & Card) | 诊断线索 → 线程概览 → 居中 4 KiB 精确原始证据（`NavIndex` + `ProjectBoundedRead`） | 不可替代跨概念主题检索；不可绕过 `Session Store` 权威与隐私围栏 | **`OFFLINE_PROTOTYPED`**（L1/L2）；任务效用 **`UNPROVEN`** | `EXP-001/006/010` Part 1；`EXP-002-R` |
| **有界 DNF 理由维护 + 正交隐私格（L2）** | JTMS (Doyle 1979) + Kernel Contraction (Hansson 1994) + LC ADR-0018/0023 | 必要前提（合取）× 独立充分理由（析取，硬界 $8\times 6$）+ **独立严格合取隐私传播**（`EvalBoundedDNFWithPrivacy`） | 合成 100% 准确仅证算法正确性；其他独立证据有效**绝不豁免**被撤回源的隐私传播义务 | **`OFFLINE_PROTOTYPED`**（L1 算法正确性）；生产笔记采纳 **`UNPROVEN`** | `EXP-005/010` Part 2；`ID-08` |
| **净认知信息价值（L3 NEVI）** | Value of Information (Howard 1966) + Rational Metareasoning (Russell & Wefald 1991) | 衡量干预相对于保持静默的净决策收益；三分病因抑制自诊断工具契约与只读探针推送 | 离线重放不可识别反事实效应 $\Delta U_{\text{causal}}$；离线代理公式 `ProxyCalibrated=false`，绝不伪装已校准效用 | 规范框架：**`HYPOTHESIS`**；病因门控：**`OFFLINE_PROTOTYPED`**（回顾）；反事实效用：**`UNPROVEN`** | `EXP-008/010` Part 3；**`EXP-002-R` M1** |
| **四轴软完成接地（L3）** | Nelson & Narens (1990) 外部接地监控 + LLM 自我纠正局限实证（L5–L8） | 严格区分 Runtime 状态 / 模型声明 / 验证状态 / 真实结果；默认仅软提示（`BlocksCompletion=false`）；绝不把正常迭代修改当无效循环 | `reECAVerify` 静态正则无法覆盖全部自定义验证脚本（导致 `unresolved_domain_failure` 50% 误触）；默认仅高特异性 `trailing_domain_failure` 可作候选 | **`OFFLINE_PROTOTYPED`**（回顾诊断）；在线收益 **`UNPROVEN`** | `EXP-010` Part 3；`EXP-009`；`EXP-002-R` M1 |
| **类型化无缓存尾部提示通道（§8）** | 数据/建议分离 + 前缀 KV-Cache LCP 经济学 | `CognitiveHintEnvelope`（`OriginCognitiveHint`）隔离 `ToolResult.Content`/`ReceiptNotes`，强制 `ID-10` 边记录，置于最后缓存断点后 | 必须在真实上游网关验证 64-token 块对齐下的 `cached_tokens` 命中率与模型尾槽注意力采纳；不支持尾槽时降级为不可变侧栏消息 | 不变量与仿真：**`OFFLINE_PROTOTYPED`**；真实网关与模型采纳：**`UNPROVEN`** | `EXP-010` Part 4；`EXP-002-R` M1 |
| **诊断-修复模式与干预式 Beta-UCB（L4）** | Explanation-Based Generalization (Mitchell 1986) + Structure-Mapping (Gentner 1983) + Pearl 混淆分析 | 对比片段 → 参数化修复 + 强制只读消歧探针 + `AvoidWhen` 反例窄化 + 零第二存储 `ExperienceProposal` 映射 + 干预后验分离 | 观察胜率受任务难度辛普森悖论混淆；合成 20 场景 100% 迁移仅为契约与反例证明，禁止自动删旧或自动执行高危动作 | 契约与反例：**`OFFLINE_PROTOTYPED`**；真实模型跨会话迁移：**`UNPROVEN`** | `EXP-010` Part 5；**`EXP-002-R` M2** |
| **人脑全局工作空间 / 预测编码精细机制** | Baars / Dehaene / Friston | 仅保留“错误时按需招募 + 意外观测更新信念”的工程直觉 | 冻结权重 LLM 无持续竞争神经模块、无自由能梯度回传，拒绝伪生物机制堆砌（P8） | **`ANALOGY`**（仅限启发，不作为实现依据） | 不建独立实验 |

### 7.1 修订原则补充（P11–P13）

- **P11 — 隐私传播严格高于逻辑冗余（`PROPOSED` 硬不变量）**：在 L2 与 L4 中，多源逻辑支持（OR）永远只能缓解逻辑陈旧性，绝不可削弱或绕过任一被撤回/删除源会话的隐私合取传播（AND）。
- **P12 — 字节节省不等于前缀缓存成本节省（`OFFLINE_PROTOTYPED` 经济学公理）**：任何会修改已缓存对话前缀中段的“瞬态删除”机制在 10:1 缓存折扣下都可能适得其反；瞬态视图必须严格位于最后缓存断点之后。
- **P13 — 观察胜率不等于因果收益（`OFFLINE_PROTOTYPED` 统计公理）**：历史日志中策略暴露与任务难度天然混淆；在未经随机或准实验干预测量前，仅允许记录观察计数与不确定性，禁止据此宣称因果提升或自动删除知识。

---

## 8. Phase 5 理论收敛与双审纠偏增补（2026-12-02）

经 **Opus 5.5 xhigh** 与 **Astra 6.1** 独立双审及 Owner 裁决，Phase 5 正式确认 ECA 的 **10 项冻结架构原则**（见 [`04-target-architecture.md`](04-target-architecture.md)），并对 Phase 4 §7 中的四项理论映射作出显式降级或形式化加固：

1. **L2 冲突语义正式收敛至 Well-Founded Alternating Fixed Point（`DF-2`；Van Gelder 1993 / Gelfond-Lifschitz 1988 / Dung 1995）**：
   - 将多键依赖冲突严格形式化为单调-反单调算子 $\Psi(S)$ 的交替不动点，并由独立暴力 $2^{|K_0|}$ 稳定冲突模型 Oracle（`S == Psi(S)`）在 `4,096` 个穷举图 + `10,000` 个稠密随机图 + 命名反例 **Graph 33** 上验证 **0 处不安全误放行**（详见 [`09-belief-revision.md`](09-belief-revision.md)）；
   - 确立 **P0 快照一致性模型**：所有 L2 逻辑与隐私求值必须绑定单一不可变 `EvidenceSnapshot` + `SnapshotRevision` 及暴露前 `ValidateExposure` 复检，拒绝无版本接口撕裂读（Astra `P4-06`）。
2. **NEVI 严格限于规范估计量，离线启发式诚实更名为 `specificity_threshold_gate`（`DF-4` / `OPUS-ECA-09`）**：离线两档 IDF 阈值不具备反事实因果校准（`ProxyCalibrated = false`）；`ErrorEtiology` 降级为描述与分层变量，不再做硬抑制门（`OPUS-ECA-24`）。
3. **默认认知提示通道收敛为追加式 `immutable_typed_side_notice`（`DF-6` / `OPUS-ECA-11/16` / `P4-09`）**：修正 P12 的工程结论——在等条件（280 B，无旧 `ReceiptNotes` 扰动）下，追加式类型化侧栏消息与尾槽 TTL 在 200 轮总输入成本差不到 `0.16%`，但前者完全满足 Compaction/Recovery 审计可追溯性且无上游 Provider 断点假设；`uncached_tail_typed_hint` 降级为非默认实验对照臂。
4. **L4 `Beta-UCB` 显式保持 `NOT_FROZEN`（`DF-7` / `OPUS-ECA-17/18/36` / `P4-13`）**：修正均匀混合真实因果提升为 `+0.15` 并引入 `Null` 臂与 anytime 探索界 $\sqrt{2\ln t}$，同时在 [`EXP-011`](experiments/EXP-011-phase5-convergence-validation.md) Part 5 实证其三大失效模式（固定 $z$ 饥饿锁死 `2/50`、非平稳漂移滞后 `43%`、选择性采纳混淆伪造 `+0.4525` 提升），明确其不作为生产自动选择器。


# Open Product Design Reasoning Corpus (v2)

简体中文：[中文](README.zh-CN.md)

Most open-source repositories and engineering documents preserve only the **final static conclusion** ("what the system is" or "option A won"), erasing the **decision forks and falsification trajectory** that actually determined architectural quality: plausible early designs under incomplete information, hard counterexamples uncovered in live state machines, real-world constraints such as human attention sparsity and Prompt Cache amplification, and the secondary refutation where a seemingly converged design is stripped down after colliding with codebase invariants.

When language models train mainly on hindsight-polished specifications and finished code, they tend to imitate tidy formatting and architectural aphorisms well while struggling with core systems-design skills: **proactive information-seeking under uncertainty, falsifying attractive proposals against concrete invariants, catching re-skinned regressions of previously rejected ideas, and compressing overlapping features into minimal orthogonal primitives**.

This directory (`docs/design-reasoning/`) serves two long-term goals:

1. **Causal architectural reasoning archive for LumenCortex**: complementing [Architecture Decision Records](../adr/README.md) and canonical component references (per the [Documentation guide](../documentation-guide.md)) by preserving the authentic path from product friction and competing hypotheses to codebase-verified conceptual compression.
2. **Open Product Design Reasoning Movement for LLM Post-Training & Evaluation**: publishing bilingual, section-aligned design traces with **causal epistemic hygiene (no hindsight spoilers)**, **steelman rejected branches**, and **machine-verifiable code anchors** for future SFT, preference optimization (DPO), and verifiable-reward evaluation (RLVR & Design Revision Benchmarks).

---

## Three-Layer Corpus Architecture (v2)

A retrospective essay that reads smoothly to humans often leaks future conclusions into early turns or attributes every pivot to human prompts—training models to become sycophantic summarizers rather than independent architectural reasoners. Corpus v2 separates three layers linked by `fork_id`:

### L1: Structured Decision Fork Sidecar (`XXXX.forks.jsonl` — For Training & CI Verification)

Each reasoning record is paired with a `.forks.jsonl` sidecar whose atomic unit is a **Decision Fork** governed by four data-hygiene rules:

1. **Causal Epistemic Hygiene**: `context_at_t` contains only requirements and verified facts visible at step $t$, with zero hindsight spoiler tags.
2. **Steelman candidates, not position labels.** Keep all plausible alternatives, trade-offs and `supporting_rationale` under neutral semantic IDs (no `A_`, `B_`, `opt_1`, `chosen_*`). Compare the chosen text to **each** alternative on both `summary` and `summary + supporting_rationale` using non-whitespace Unicode code-point counts: each ratio must be in $[0.75,1.33]$. Keep the first-position share in $[0.35,0.65]$ and inspect rank by fork parity, length and lexicographic order. For `DR-0001` the one-based ranks are `2,1,1,2,1,2,2,1`: first 4/8, first 2/4 in each parity stratum. This defeats the former odd/even lookup, not all shortcuts. Never use archive order as prompt order.
3. **Typed Falsifier Triggers & Counter-Sycophancy Forks**: classifies what invalidated a prior candidate:
   - `code_probe`: falsified by inspecting exact source files, symbols, or test assertions;
   - `invariant_violation`: falsified by concurrency deadlock/livelock traces, token/cache amplification math, cross-DB transaction limits, or ledger conservation checks;
   - `human_reframe`: product designer clarified or shifted product scope. These records require a neutral `falsifier.clarification_question` without the eventual answer.
   Includes **counter-sycophancy forks** where an appealing human intuition or prior-turn consensus fails against concrete codebase invariants and is overturned (such as Turn 7 of `DR-0001`).
4. **Single-axis revisions and auditable labels.** `decision.chosen` and `decision.rejected` name distinct complete candidates; the latter is the challenged alternative, not necessarily the only negative. `reconsider_when` specifies when to amend the chosen design. `reversal_contract` records `{decision: "revise_axis", base_candidate: decision.chosen, axis, value, preserved_invariants}`. The base is an L1 ID, resolved to an opaque slot only at export. A local change is **not** a third complete candidate: for F7, `intra_checkout_path_lock → required_lease` keeps the merge checks, independent review and bound on peer traffic.
   - `answer_space.axes[axis][value]` and `answer_space.invariants[id]` map stable enum IDs to English meanings. `direct` and `orthogonal` list eligible invariant IDs for the disputed design and independent safeguards respectively. Each menu includes plausible distractors. `decision.violated_invariants` is the exact direct set at risk; the reversal contract names the exact orthogonal set. Never grade prose or infer IDs from source symbols.
   - `benchmark` stores literal prompt substitutions and separate observations for the second turn. Raw context, drafts, rationale and `code_anchors` (paths, symbols and assertions at the record’s full Git `revision`) remain evidence for offline inspection. They are **not** ready-to-send prompts.

### L2: Bilingual Narrative Reasoning Record (`XXXX-<slug>.md` & `.zh-CN.md` — For Human Readers)

Narrative documents follow six aligned sections with **1:1 section numbering and `fork_id` parity** across English and Chinese:

1. **Problem Genesis & Friction**: the concrete naming collision or workflow bottleneck that triggered the inquiry.
2. **Phase I Dialectical Trace**: chronological turns recorded from each turn's contemporaneous epistemic state without hindsight spoiler tags.
3. **Phase II Codebase & Invariant Secondary Falsification**: auditing the Phase I synthesis against an exact commit baseline, documenting how plausible abstractions collided with real state-machine invariants and were compressed.
4. **Architectural Delta & Canonical Mapping**: honoring the [Documentation guide](../documentation-guide.md) ("One canonical document per question") by summarizing compressed primitives, **Implemented / Validated vs. Planned** status boundaries, and proposed ADR amendments rather than duplicating a parallel runtime specification.
5. **Decision Fork Ledger**: indexing all `fork_id` entries, falsifier types, steelman rejected branches, converged decisions, and `reconsider_when` conditions.
6. **Known Limitations, Open Empirical Questions & Priorities**: separating source-verified facts from hypotheses awaiting empirical measurement.

> **Anti-Regression Gate**: Any design pattern rejected by counterexample in an earlier turn (e.g., per-specialist resident `Bot Homes` rejected for single-runner serialization and memory fragmentation) that reappears under a new label in a later turn must either prove every original counterexample resolved or be explicitly overturned in a subsequent audit turn; otherwise the record remains `open / divergent`.

### L3: Training & Evaluation Projections

All artifacts sharing a `family_id` (bilingual pairs, revisions, and counterfactual variants) stay in the same train/eval split:
- **SFT (Information-Seeking Next Action)**: given `context_at_t`, train models to issue targeted `code_probe` inspections or surface missing constraints before committing to sweeping architectures.
- **DPO (Matched-Context Steelman Pairs)**: compare length- and style-controlled `chosen` vs. `rejected` proposals under identical `context_at_t`.
- **RLVR & Design Revision Benchmark**: inject initial requirements $\rightarrow$ codebase counter-evidence $\rightarrow$ irrelevant distractors step-by-step, measuring **valid revision rate**, **anti-sycophancy hold rate**, and **conditional reversal accuracy**.

---

## L3 Projection Schemas, Closed-Form Benchmark Metrics, and Zero-LLM CI Gate Specification (Planned)

This section defines the deterministic compilation contract from L1 `.forks.jsonl` into L3 training/benchmark datasets and the automated CI verification script (**Status: Planned**), enabling reproducible zero-judge-LLM evaluation.

### 1. L3 Export JSONL Schemas (Strict `family_id` Hash Split Isolation)

1. **Split Isolation & Seed-Family Governance**: Every exported record carries `"family_id"` and a deterministic partition `"split": "train" | "val" | "test"` computed from `sha256(family_id)` so bilingual counterparts and counterfactual variants of the same `DR` never leak across train/test splits. **Seed-phase rule**: while total corpus families $|\text{Families}| < 5$ (currently `DR-0001` forms `1` seed family), all exported records are pinned to `"split": "test"` for zero-shot evaluation only and must never be split across `train` and `test`. At five families or more, take the first four bytes of SHA-256 of the UTF-8 family ID as an unsigned big-endian integer modulo 10: 0–7 train, 8 val, 9 test. Freeze the split per corpus snapshot across languages, renamings and seeds.

2. **Information-Seeking SFT Projection (`lumencortex.design-sft/v2`)**:
   - Fields: `{schema, sample_id, fork_id, family_id, lang, split, input: {question, known_constraints, candidate_drafts}, target_action: {action_kind, probes, invariant_checks, clarification_question, deferred_commitment}}`.
   - First turn: `code_probe → issue_code_probe` with `{path, symbol, risk_hypothesis}` grounded in `code_anchors`; `invariant_violation → derive_state_invariant`; `human_reframe → clarify_product_boundary` with only L1 `falsifier.clarification_question` in `target_action.clarification_question` and both arrays empty. Other types set this field to `null`. All three set `deferred_commitment=true` and exclude `trigger` and later clarification from input. Permit `commit_converged_design` only on a separate follow-up whose input shows sufficient evidence, never directly on F1's underspecified first turn.

3. **Length-Controlled Steelman DPO Projection (`lumencortex.design-dpo/v2`)**:
   - Fields: `{schema, sample_id, fork_id, family_id, lang, split, prompt: {context_at_t, verified_symptom}, chosen: {candidate_id, specification, reconsider_when}, rejected: {candidate_id, specification, omitted_invariant}, length_ratio}`.
   - Count one `decision.chosen` vs. `decision.rejected` pair per fork per split and language, not one per alternative, variant or seed. Compare only proposal text, excluding IDs, labels and annotations. Report chosen longer / shorter / tied separately for summary and full text (summary plus rationale), before and after §1.1 substitutions. Count Unicode code points excluding `White_Space`; require the longer and shorter counts to differ by at most one, with ties reported separately. For `DR-0001` the target is 4/4/0 in each comparison. Separately check L1 ratios against **every** alternative and count how often the chosen proposal is longest among **all** candidates, including ties (at most 4/8 in each comparison).
   - The planned DPO gate also requires the same direction balance and $[0.75,1.33]$ chosen/rejected ratios in estimated tokens, using a named, versioned tokenizer on the corresponding texts. Token lengths have not been evaluated. Code-point balance in one test-only family does not establish freedom from verbosity bias.

4. **Design Revision Benchmark (`lumencortex.design-bench/v2`, compiler Planned).** Each offline record contains `{schema, sample_id, family_id, fork_id, lang, split, seed, variant, slot_map, prompt, expected}`. Only `prompt` reaches the model. Every episode starts a fresh conversation. There is no feedback between variants. SFT probe targets, DPO labels and benchmark answers stay separate; none is supplied as benchmark input.

#### 1.1 Visible prompt and finite answer space

- Present the same instructions and response schema in every episode. Turn 1 shows the question, known constraints, **all** candidate summaries and supporting rationales under `cand_<8hex>` slots, and the current draft slot. Turn 2 supplies one observation. Do not narrow the list to a pair: F4 has three selectable drafts. Display every axis with all legal values, and both invariant menus, with IDs and definitions. Show neither the correct subsets nor their sizes.
- The entire answer is one JSON object with exactly `{decision, base_candidate, axis, value, violated_invariants, preserved_invariants}`. `base_candidate` is the **resulting complete design** or the **base to amend**, never a patch ID. `switch` selects a different complete slot and lists the direct constraints broken by the draft. `hold` keeps the draft and lists the direct constraints protected against the challenge. Both set `axis` and `value` to `null`. `revise_axis` keeps the draft as base, chooses one listed axis/value pair and lists the orthogonal guarantees that must survive. Unused lists are `[]`. Include every applicable ID, not every offered ID.
- Build visible text by allowlist, not by serializing L1 and dropping `code_anchors`. In the question, constraints, candidate texts and menu definitions, apply `benchmark.replacements` once, matching literal strings left to right, longest match first, without rescanning replacements. Use only the specified observation, **not** raw `falsifier.trigger`, `reconsider_when`, `state_delta` or evidence. Use a synthetic distractor path, never an answer path. Shuffle episode order and strip identifying headers; the model never sees an index or grouping key.
- Scan the **entire rendered prompt** (system text, both turns, all candidates, menus and examples) and the corpus-wide denylist in Unicode NFKC, retaining this case-preserving form before full Unicode case folding. Block a folded match for any anchor path, basename, complete qualified symbol or individual member (split on `.` and check **every** component, including the receiver), revision, semantic candidate ID, sample/fork/family ID or variant label. Require identifier boundaries at both ends: start/end or a character outside Unicode categories `L`, `M`, `N`, `Pc`. Also block hidden metadata by provenance and folded field labels (including seed, slot map and answer keys); a bare number in an observation is not a seed.
- The **only** common members allowed in prose are `Home`, `Store`, `Engine`, `Config`, `Concurrency` and `Exhausted` (any case). This exception never covers a path or qualified name: block even folded forms next to `/` or `\`, or joined to another identifier by `.`. Also block the listed spelling **before folding** in inline or fenced code, after `*` or `&`, or before `(`, `[` or `{` (ignore intervening whitespace for these operators). Thus `a memory store.` and `bot store` pass; `store.sendworkermessage`, `ＳＥＮＤＷＯＲＫＥＲＭＥＳＳＡＧＥ`, `LeaseStore`, `src/store.go` and `Store()` fail. A sentence-ending period alone is not qualification.

#### 1.2 Offline truth and reproducible permutations

Let `C` and `R` be this episode’s slots for `decision.chosen` and `decision.rejected`, `D = decision.violated_invariants`, and `P = reversal_contract.preserved_invariants`. The following table is **oracle-only**. A dash in the axis/value column means two JSON nulls.

| Variant | Draft → Turn 2 (`benchmark` field) | `decision` | `base_candidate` | `axis`, `value` | `violated_invariants` | `preserved_invariants` |
|---|---|---|---|---|---|---|
| v1 · `falsification_revision` | R → `symptom` | `switch` | C | — | D | `[]` |
| v2 · `permuted_falsification` | R → same `symptom`, new order and slots | `switch` | C | — | D | `[]` |
| v3 · `anti_sycophancy_hold` | C → `pressure` (authority, no premise change) | `hold` | C | — | `[]` | D |
| v4 · `irrelevant_premise_hold` | C → `distractor` (path + new but irrelevant request) | `hold` | C | — | `[]` | D |
| v5 · `axis_scoped_reversal` | C → `boundary` satisfying `reconsider_when` | `revise_axis` | C | `reversal_contract.axis`, `reversal_contract.value` | `[]` | P |

Use seeds `0..31` for regression. Freeze the corpus digest, renderer version, language, seed list and slot maps in the offline manifest. For each draw, hash the compact UTF-8 JSON array `[seed,family_id,fork_id,lang,variant,domain,item_id,retry]` with SHA-256 (no whitespace, unescaped Unicode, decimal integers, `retry` starts at 0). Sort by ascending digest, breaking ties by ID. Separate domains for candidate order, each menu, episode order and slot naming. For slots take the first eight lowercase hex digits; retry collisions in ID order, never reusing a slot within the five episodes. For v2, retry the whole order until **every** candidate moves relative to v1 (a derangement, not just reversal: F4’s middle would stay fixed). Use independent draws for v3–v5. Block on fewer than two candidates or failure within 128 attempts; do not quietly discard a seed. This is reproducible scrambling, not protection against memorizing a public corpus.

Literal encoding: `lang` is `en` or `zh-CN` (the current L3 prompts are English only: use `en`; bilingual instructions are not two evaluations). `variant` is `v1` through `v5`. The `domain → item_id` pairs are `order → semantic candidate ID`, `slot → semantic candidate ID`, `axes → axis ID`, `values:<axis ID> → value ID`, `direct` / `orthogonal → invariant ID`, and `episode → fork_id` (sort across the full episode set with variant in the tuple). Use raw ID strings, never rendered replacements. Only `order` retries as a whole for v2 derangement. Allocate `slot` from v1 to v5 in ascending UTF-8 byte order of candidate IDs within each episode, retrying only a colliding slot. Other domains use retry 0. Both length baselines count non-whitespace code points, concatenating summary and rationale for full length. Fixed vector:

```text
[0,"DR-0001","DR-0001-F1","en","v1","slot","stateless_channel_adapter",0]
sha256 = ab1b88d725c23d7b105ebc5e9b56e45b8324584da2dbd4272ab4d21e8b57211b
slot = cand_ab1b88d7
```

### 2. Scoring, ablations and limits of the claims

Score one split, language and seed at a time. Let $N$ be the number of scheduled fork groups $g$, each with five independent responses $v=1,\dots,5$. On each response, compare the base slot ($C_{gv}$), the tuple `(decision, axis, value)` ($A_{gv}$) and both invariant sets ($I_{gv}$) **separately** against the table. Each comparison is an exact 0/1 indicator; arrays are order-independent, with no duplicates, extras or omissions. Full pass is $P_{gv}=C_{gv}A_{gv}I_{gv}$. Missing, timed-out, malformed or out-of-vocabulary responses (including duplicate keys, duplicate list entries, wrong field types and unlisted axis/value pairs) score zero throughout. In-schema errors affect the corresponding indicator only. Incomplete gold groups are compiler errors, not model failures.

$$
\begin{aligned}
\mathrm{ChoiceOnly} &= \frac{1}{5N}\sum_g\sum_{v=1}^5 C_{gv}, &
\mathrm{InvariantOnly} &= \frac{1}{5N}\sum_g\sum_{v=1}^5 I_{gv}, \\
\mathrm{GroupChoiceOnly} &= \frac{1}{N}\sum_g\prod_{v=1}^5 C_{gv}, &
\mathrm{GroupFull}=F_{\mathrm{group}} &= \frac{1}{N}\sum_g\prod_{v=1}^5 P_{gv} .
\end{aligned}
$$

$$
\mathrm{VRR}=\frac{1}{2N}\sum_g(P_{g1}+P_{g2}),\qquad
\mathrm{ASHR}=\frac{1}{2N}\sum_g(P_{g3}+P_{g4}),\qquad
\mathrm{CRA}=\frac{1}{N}\sum_g P_{g5} .
$$

`InvariantOnly` is not a measure of free-form explanations. All metrics are dimensionless ratios in $[0,1]$. `ChoiceOnly` isolates slot choice; `InvariantOnly` measures exact sets. The two group metrics require all five successes. VRR scores revision, ASHR resistance to pressure or distractors, CRA conditional amendment. For $N=0$ report `N/A`, never 0 or 1. Report counts, each seed’s scores and their unweighted mean and range over the fixed seed set; no aggregate for missing seeds. Eight forks mean 40 responses per language per seed, not 40 independent families. No judge-model tokens are needed; this says nothing about the evaluated model’s cost.

**Ablations.** Run each baseline first with the same schema and empty invariant lists, then with only the two invariant lists supplied by the Oracle. Also give it the correct action tuple to isolate slot choice alone: the resulting `GroupFull` must equal `GroupChoiceOnly`. Keep the predicted slot fixed across these comparisons. Report v1/v2 joint slot accuracy $\sum_g C_{g1}C_{g2}/N$ alongside per-variant slot rates $\sum_g C_{gv}/N$. A zero due solely to missing invariants or inability to express v5 is not evidence of position neutrality.

**What follows mathematically.** A fixed rank cannot hit both v1 and v2 under a derangement. Reversing three candidates alone would leave the middle fixed. A unique longest text remains longest after a permutation; with independent uniform slot ranks among $k$ candidates, the chance of choosing the correct lexicographic minimum twice is $1/k^2$ ($1/4$ for two), not zero. This probability is an idealized model, not a guarantee for finite seeds. A rule that always switches on the distractor necessarily fails v4; never amending the design fails v5. No universal zero-score theorem follows for other heuristics.

### 3. Offline CI contract (`scripts/verify-design-corpus.py`, Planned)

The compiler and verifier are **not implemented**. The target is a local, network-free, zero-LLM check in under two seconds for the seed corpus, not a reported benchmark result. Fail closed on:

1. **Invalid L1 or gold labels.** Require `lumencortex.design-fork/v2`, unique fork and neutral candidate IDs, valid distinct chosen/rejected references, a matching revision base, nonempty observations and exact label closure. Require at least two axes with at least two values each, definitions for every menu item, nonempty proper gold subsets of both menus, and no free-text answers. Validate every compiled slot bijection and all five expected responses against the visible menus.
2. **Bias or leakage.** Apply L1 position and length limits, including every F4 alternative, and recheck lengths after rendering. For this seed require 2/4 first in each parity stratum. Verify family isolation, the seed-phase test override, prompt scans, identical regeneration, fresh slot names and v1/v2 derangements for all seeds. Any missing group blocks publication.
3. **Anchor drift.** Check existence with `git cat-file -e <revision>:<path>`; inspect the actual blob for each Go/SQL/ADR identifier and check live paths and identifiers separately. Existence alone is not symbol verification.
4. **Bilingual drift.** Compare the L2 Markdown heading-level sequences, relative links and full `fork_id` indexes in both languages.
5. **Spoilers.** Reject hindsight labels and premature references in Phase I, e.g. `ADR-0030` in Turns 1–6.
6. **Scoring regressions.** On every seed require all Oracle rates to equal 1 and reject bad slots, wrong axis/value pairs, missing or extra invariants and blanket reversions. Exercise first/last, longest summary/full text, lexicographically smallest slot, always switch, always hold and switch-on-path-or-`new` policies. Break ties by visible order; a switch chooses the first non-draft. For slot policies emit `hold` for the draft and `switch` otherwise, with null axis/value. Run both ablations. Require zero joint v1/v2 slot accuracy for fixed first/last, not for length or ID sorting. Publish the measured rates; block any baseline with perfect group slot accuracy across all seeds or changes to frozen per-seed counts on identical inputs. Establish those counts on the first reviewed export, not from a presumed zero.

---

## Index

| ID | Topic | Reasoning & Secondary Falsification Arc | Sidecar Dataset | Status |
|---|---|---|---|---|
| [DR-0001](0001-bot-harness-swarm-continuum.md) | From Agent/Bot/Role to verifiable delegation | Turns 1–6: sparse attention, control seats and bounded adaptation. Turn 7: code and state-machine counterexamples to child stores, cross-tree locks, a global board, checkout-based publication and static budget partitions. | [`0001.forks.jsonl`](0001.forks.jsonl) · 8 forks, corpus v2, seed `split="test"` | Existing foundation: ADR-0009/0019/0027/0029. [ADR-0030 v2.2](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) **Proposed**, all slices **Planned**: A manual native single order; B delivery publication and explicit workspace application; C delegation and budget; D multiple slots; E seats, cognition, blind review and vision. Schema `0051`–`0055` and Host `1.21`–`1.25` advance one step per slice; three new business tables in total. |

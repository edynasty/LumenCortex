# 05 — Memory Architecture

- **Status:** HYPOTHESIS overall. §5.1–5.4 (raw evidence lane, unit, tokenizer, result shape, abstention) are **PROTOTYPED** and **EXPERIMENTALLY_SUPPORTED at mechanism level** by [EXP-001](experiments/EXP-001-session-log-retrieval.md); §5.5 (semantic lane), §6 (supersession), §7 (storage) and §8 (formation) are **PROPOSED**. Nothing here is wired into a run path, and no task-success claim is made (that is EXP-002, not yet approved).
- **Date:** 2026-12-01. Baseline: Core `main` `d0e631d`.
- **Inputs:** [01](01-theoretical-foundations.md) theory; [02](02-current-architecture-audit.md) audit; [03](03-reference-research.md) external systems; [EXP-001](experiments/EXP-001-session-log-retrieval.md) results.
- **Code:** `internal/cogevo/sessionlog` (prototype), `internal/cogevo/cmd/retrieval-exp` (experiment harness).

## 1. Problem

An agent working in a workspace for weeks needs to answer questions about its own past: *which command produced this error before, what fixed it, what did we decide about X, what is the current value of Y, did we already try Z*. LC stores every visible message of every thread (`session_messages`), but the only cross-thread read an agent has is `recall`, which ranks five curated fields per thread (goal, brief, notes, resolution, final answer; ADR-0010 D3), and `read_thread`, which pages one transcript newest-first.

Three verified defects follow ([02](02-current-architecture-audit.md) §3, §7; EXP-001 §7):

1. **Coverage.** Tool errors and commands are almost never restated in curated fields: 0 of 125 TB2 error lines and 0 of 1,767 commands appear verbatim in their own session's summary fields; on the OMP corpus 38 of 292,776 error atoms do. `recall` cannot find what was never written into its keys; R@1 on TB2 error queries is 0.000 against 1.000 for a raw-log retriever.
2. **No abstention.** `recall` returns a hit for any shared token and exposes no score: FalseHit 1.000 on TB2 and OMP no-answer queries.
3. **Cost of the existing fallback.** Paging `read_thread` after `recall` found TB2 error evidence 20% of the time; even an oracle agent spends 7–150× the bytes of one raw-log call (EXP-001 §7.8).

The question is not "summaries or raw logs" but **which memory record is evidence, which is an index, and how an agent gets from a question to the original record in one bounded step**.

## 2. Theoretical basis and its limits

Detailed grades are in [01](01-theoretical-foundations.md) §3–§4. What this design uses:

| Construct | Home-domain evidence | Agent mapping used here | Where the analogy stops |
|---|---|---|---|
| Episodic vs semantic memory (Tulving) | A− (01 §4) | **Episodic = the immutable visible transcript** (`session_messages`); **semantic = derived, cited statements** (notes, resolution, candidates). `recall` today is a semantic index over episodes (01 §1, §3.2) | Human episodic recall is reconstructive; LC's record is verbatim and can be re-read exactly. "Re-experiencing" has no agent counterpart |
| Complementary learning systems (McClelland et al.) | A−/B (01 §4, consolidation) | Fast verbatim store + slow derived abstraction; abstraction is built *from* the store and does not replace it | No weight change: an LLM agent's "slow system" is text the model rereads, not a trained network (01 §3.11–3.12) |
| Encoding specificity / cue compatibility | `[UNVERIFIED]` in 01 §3.13 | A retrieval key must share terms with how the need will be phrased later; errors and commands are later phrased in their own words, so they must be keys | Used as motivation only; EXP-001 is the evidence |
| Event segmentation | not sourced in our notes; agent mapping C/D (01 §3.14) | A tool call with its result is the smallest event; a thread is an episode | Agent boundaries are given by the protocol, not inferred from prediction error |
| Interference and fan effect | A−/B (01 §3.15) | More stored units sharing a cue lower its discriminability: large histories need abstention, not more recall | The agent's interference is ranking noise, not memory decay |
| Raw vs distilled memory in LLM agents | C ([03](03-reference-research.md) §5, §6) | Raw verbatim retrieval wins for "what happened / which value"; distilled rules win when a rule must apply to a query that never names it | No controlled coding-agent study exists; EXP-001 is offline only |

Hypothesis this document rests on, stated falsifiably: **for an LLM coding agent, the original visible record is the only memory that is evidence; every derived memory is a key, a pointer or a candidate, and is worth keeping only if it improves finding or applying the original.** It is falsified if a derived representation, used *without* access to the original, yields equal or better task outcomes at equal cost (testable in EXP-002 with a summary-only arm).

## 3. Current LC implementation

| Type | Record | Written by | Read by | Participation (02 §3) |
|---|---|---|---|---|
| Working | Task State block (objective, brief, delivery, workflow, open units, notes ≤ 2 KiB), window of newest whole tool groups | Runtime + agent (`note_write`) | Every request | ALWAYS |
| Episodic | `session_messages` (role, visible JSON per seq) | Runtime, every message | `read_thread(transcript=true)` pages only | TOOL |
| Semantic | Notes, resolution, final answer (per thread); maintainer candidates; native graph nodes | Agent; maintainer (off by default); host | `recall` (curated fields), `read_knowledge` | TOOL / COND / HOST |
| Procedural | Experience (verified procedural macro) | Agent proposal + run-end extraction | `recall_experiences` / `adopt` / `apply` | TOOL (0 calls in 254 TB2 sessions) |

Guards that already exist and that any new memory path must keep: provenance (`derived_origins`), source fences (a fenced session reads as withdrawn), freshness by pinned blobs (ADR-0010 D4), privacy deletion that purges derived copies (`session/purge.go`, `purgeDerivedText`), and the reasoning boundary (provider-private reasoning is not a visible field).

## 4. Candidate designs

| # | Design | Evidence | Verdict |
|---|---|---|---|
| A | Keep `recall` as is; rely on the agent writing notes | Notes are used (46% of TB2 sessions) but do not hold errors/commands (H1) | Insufficient for evidence queries |
| B | Replace `recall` with raw-log retrieval | Raw loses on OMP topic queries (GOAL MRR 0.478 vs 1.000) | **Rejected** (H2b) |
| C | One fused ranking of curated and raw (RRF) | Fusion demotes each side's best hit: omp ERR MRR 0.342 vs raw 0.604, GOAL 0.823 vs 1.000 | **Rejected** (H6) |
| D | Write-time LLM extraction of facts into a memory store (Mem0-style) | External: extraction loses facts vs full history (Mem0 66.88 vs full-context 72.90 on LoCoMo; DMR summaries 78.6 vs raw 94.4); one model call per write | **Rejected as default**; candidate-only extractor deferred to the learning track |
| E | Dense embeddings as primary retriever | tb2: embed-exch R@1 0.175 on ERR, NOTE MRR −0.297 vs recall; synth PARA/XLING hit@8 0.25/0.20 vs lexical 0.13/0.17 | **Rejected as primary**; optional lane for paraphrase and cross-lingual (§5.5) |
| F | Agent-driven exploration (recall, then page transcripts) | 0.025–0.325 found; oracle 2–41 calls | Kept as the fallback that already exists, not as the design |
| **G** | **Two-lane recall: curated thread list + raw evidence list, raw lane lexical with abstention, each item carrying an exact locator** | EXP-001 §7.2–7.10 | **Recommended**, PROTOTYPED |

## 5. Design G: the raw evidence lane

### 5.1 Units

The visible history of session *s* is a sequence of rows *r₁…rₙ* (`session_messages`, ordered by seq). A deterministic function *g* maps it to units:

- **exchange unit** = one assistant tool call (name + arguments) with the tool result(s) answering it; locator `{session, seq_call, seq_result}`;
- **text unit** = one user message or one assistant text without tool calls; locator `{session, seq}`;
- every unit carries a time. `session_messages` rows have no timestamp column (`migrate/sql/0001_v1.sql`), so the prototype uses the session's `updated_at`; per-unit time needs a new column or a join to `journal`/`agent_steps` times, which is part of the storage Integration Dependency (§7).

Only visible protocol fields are tokenized (content, tool name, arguments, result content). The row is decoded into `protocol.Message` first, so a provider-private reasoning field never reaches the index (`sessionlog/doc.go`).

Evidence (EXP-001 §7.5, H3 mixed): exchange units beat message units on tool-result evidence (omp ERR MRR 0.604 vs 0.537) and lose on commands in very long sessions (omp CMD 0.933 vs 0.979). Session-level units find the session but not the evidence (Ev snippet 0.075 on omp CMD). **Decision: exchange units**, with the CMD loss recorded as an open question (§11 Q2).

### 5.2 Ranking

Tokenizer *T* (`sessionlog/tokens.go`, `TokensCode`): LC's tokenizer (`TokensLC`, pinned to `threadctx.Tokens` by `TestStreamLCMatchesThreadctx`: lower-cased words of ≥ 2 letters or digits, camelCase parts, a plural's singular, CJK character bigrams, stop words dropped) plus whole code spans: paths and their base names, `snake_case` and dotted identifiers, IDs such as `OPUS-RC2-N02`, and the 7-character prefix of a hex object name. H4 supported: code tokenizer vs LC tokenizer MRR 0.841 vs 0.585 (synth CODE), 0.767 vs 0.689 (tb2 CMD).

For query *q* with distinct terms *Q = T(q)* and unit *u* with term frequencies *tf(t,u)* and length |*u*|:

$$\mathrm{idf}(t) = \ln\!\Big(1 + \frac{N - df(t) + 0.5}{df(t) + 0.5}\Big)$$

$$\mathrm{bm25}(q,u) = \sum_{t \in Q} \mathrm{idf}(t)\,\frac{tf(t,u)\,(k_1+1)}{tf(t,u) + k_1\,(1 - b + b\,|u|/\overline{|u|})}, \quad k_1 = 1.2,\ b = 0.75$$

$$\mathrm{cov}(q,u) = \frac{\sum_{t \in Q \cap u} \mathrm{idf}(t)}{\sum_{t \in Q} \mathrm{idf}(t)} \in [0,1]$$

Session score = max over its units (sum of the best 3 helped only on omp ERR and lost elsewhere, §7.5); each session shows at most 2 supporting units; ties break by locator, so ranking is deterministic. Parameters are the published defaults; the k₁ = 0.9 / b = 0.4 ablation had no consistent winner. **No parameter was fitted to the test queries.**

Complexity: build O(total tokens) time and O(postings) space; query O(Σ_{t∈Q} |postings(t)| + n log k) for *n* matched units. Measured (in-memory prototype, Apple Silicon, shared machine): tb2 11.9 MB → 5,160 units, build 0.92 s, query 0.8–6 ms; omp 400.8 MB → 114,667 units, build 29–35 s, query 50–190 ms, p95 ≤ 381 ms. The prototype rebuilds per process; §7 is about not doing that in production.

### 5.3 Result shape: two lists, one call

One `recall` call returns:

```text
threads:  ≤ Kt items, today's ranking over curated fields, unchanged (goal, status, snippet, notes)
evidence: ≤ Ke items, raw lane, only when cov(q, top unit) ≥ θ
          each: session, locator {seq_from, seq_to}, tool, time, coverage, ≤ 300 B snippet
          (the 300-byte window holding the most distinct matched terms)
Kt + Ke ≤ 8 (today's MaxRecallHits); default Kt = Ke = 4
```

Evidence for the shape (A1, post-hoc, EXP-001 §7.10): at the same 8-item budget, two 4-item lists reach the same coverage as fusion (within 0.03) and keep each lane's best hit first — gold at the top of either list: tb2 ERR 1.000 vs fused 0.200, omp CMD 0.900 vs 0.625, omp GOAL 1.000 vs 0.700. This is a post-hoc analysis of the same queries and is labelled exploratory.

**Opening the evidence needs no new tool.** `read_thread(id, transcript=true, before=seq_to + 1)` already returns the page of whole tool groups ending at the located exchange (`runtime/transcript.go` `transcriptPage`, `session.Store.MessagesBefore`). The snippet is never the evidence; the locator is.

### 5.4 Abstention

An evidence list is shown only if the top unit's coverage reaches θ; otherwise the result says explicitly that no raw record matched. `recall` today has no such signal (FalseHit 1.000 on tb2/omp).

| Corpus | FalseHit at θ = 0 | θ = 0.6 | θ = 0.8 | Positives still answered at θ = 0.8 |
|---|---:|---:|---:|---:|
| synth | 0.667 | 0.567 | 0.450 | 0.855 |
| tb2 | 1.000 | 0.650 | 0.275 | 0.993 |
| omp | 1.000 | 0.950 | 0.650 | 0.873 |

H7a partially supported: coverage separates no-answer queries on a workspace of TB2 size and only weakly on a 400 MB history, where most words of any query occur somewhere. These are sweeps over the **test** queries; θ must be chosen on a separate dev split before any confirmatory run ([13](13-experiment-methodology.md)). A raw lane without abstention is worse than today on false hits (synth 0.667 vs 0.183), so **θ is part of the design, not a tuning detail**. Large histories need a second signal; candidates for EXP-006: a minimum number of distinct matched terms, coverage of the query's rarest term, and restricting the lane to the current task's recent threads when the query is not explicitly historical.

### 5.5 Semantic lane (optional, PROPOSED)

`paraphrase-multilingual-MiniLM-L12-v2` (384-d, local) helped only where lexical retrieval cannot match: synth PARA hit@8 0.250 vs 0.133, XLING 0.200 vs 0.167; RRF of raw + embedding reached 0.317 / 0.333. It lost on every real evidence type (tb2 ERR R@1 0.175 vs 1.000) and its cosine score is a poor abstention signal (FalseHit 0.017 only at 17.6% of positives answered). Embedding 21,489 tb2 chunks took 476 s on CPU.

Proposal: no embedding lane by default. If added, it is a third list used only when the lexical lane abstains or the query is mainly CJK while the corpus is mainly English, never fused into the evidence ranking. Requires a model-in-loop result (EXP-002) showing that paraphrase queries occur in real use before its cost is accepted.

## 6. Conflicts and superseded information

A unit is never edited; a newer unit can make an older one stale. Three cases, three different mechanisms:

| Case | Example | Mechanism | Status |
|---|---|---|---|
| Workspace drift | A note cites `config.go` lines that later changed | Existing freshness check: pinned blob vs current blob, shown as `stale` (ADR-0010 D4) | Implemented; one hop only |
| Changed value | `listen_port = 8080` in March, `9090` in May | Supersession at read time | PROPOSED |
| Contradicted claim | A note says "fixed"; a later check fails | Belief revision over claims and evidence ([09](09-belief-revision.md), not yet written) | RESEARCHING |

Supersession evidence (R1, exploratory): reordering the top sessions that matched exactly the same query terms newest-first raised UPDATE latest@1 from 0.44 / 0.48 to 1.00 (seeds 1 / 2) and lowered every other type (synth CODE MRR 0.874 → 0.817; tb2 CMD 0.778 → 0.647; tb2 NOTE 0.979 → 0.915). Recency is the right rule for *current-value* questions and the wrong one for *what happened* questions.

Proposal: (1) every evidence item carries its time (§5.1), and when two evidence items match the same terms the newer is marked `newer` / the older `superseded?` — shown, not removed; (2) newest-first reordering only when the query has an explicit current-value intent (a deterministic cue list such as *current*, *now*, *latest*, *现在*, *当前*, or a host-supplied flag), tested in EXP-006 against both UPDATE and non-UPDATE queries; (3) no global recency boost on the evidence lane. A model never decides supersession by writing text; it can only read both items.

## 7. Storage, privacy and lifecycle (PROPOSED; Integration Dependency)

Constraints: no second memory database (task brief §11), the index is **derived and rebuildable** from `session_messages`, and every existing guard applies to it.

| Concern | Rule |
|---|---|
| Location | A derived table set in the workspace's existing `lumencortex.db` (production migration ⇒ Integration Dependency in [14](14-core-2.0-integration.md)), or an in-process index built lazily per workspace. Never a separate store |
| Write path | Index a unit when its result row is committed (exchange complete), in the writer's transaction or a bounded follow-up batch; no model call |
| Truth and ADR-0023 | ADR-0023 forbids introducing raw command text as durable cognitive memory ("commands remain in the existing observable transcript"). Proposed reading (needs Owner/ADR confirmation, decision D-03 in [decisions](decisions/README.md)): the index is a lookup structure over that transcript, not a memory record. It stores **hashed terms** (64-bit hash of each token, query terms hashed the same way; BM25 is unchanged up to hash collisions), unit locators, lengths and counts — no text. Hashing is not secrecy: common tokens are recoverable by dictionary, so protection still rests on the transcript's own handling and on purge. Displayed snippets are re-read from `session_messages` at query time, exactly the text `read_thread(transcript=true)` already shows, which has no redaction today. An in-process index built lazily holds no durable copy at all |
| Fences | A session-scope source fence excludes the session's units, exactly as `recall` already reads a fenced thread as withdrawn (02 §3) |
| Privacy deletion | `PurgeStep` deletes the units and postings of purged sessions; the index tables join the purge's derived-table list |
| Retention | Raw rows follow the session's retention; the index never outlives them. "Forgetting" in ranking is not used except for current-value intent (§6) |
| Rebuild | Dropping the derived tables loses nothing; a rebuild from `session_messages` reproduces them byte-for-byte (determinism invariant of the prototype) |

Open choice (EXP-006): a hashed postings table read by Go code vs an in-process index rebuilt lazily per workspace. SQLite FTS5 is the less suitable option: it needs the `sqlite_fts5` build tag on every host build (ADR-0010 deferred it) and stores plaintext tokens, which conflicts with the ADR-0023 rule above. Measure index size, write overhead per message, cold-build time and BM25 parity with the prototype on tb2 and omp. The in-memory prototype peaked at 6.7 GB resident with ten indexes over omp at once; the footprint of a single index has not been measured and must be before any choice.

## 8. Memory formation

| Question | Answer | Basis |
|---|---|---|
| What enters long-term memory? | Every visible message already does (`session_messages`). Formation is **indexing**, not selection | Write-time selection loses facts (D in §4); the raw record costs nothing extra to keep |
| When is it written? | Raw: as now, per message. Index: at exchange completion | §7 |
| Who writes it? | Raw and index: the runtime, deterministically. Notes: the agent (existing). Candidates: the maintainer, off by default | 02 §4: notes are the one agent-written memory used in practice |
| Importance | Not judged at write time. Importance is a read-time property: what the current query, failures and checks make relevant ([04](04-target-architecture.md) §4.1; a separate 06 attention document follows EXP-002/003) | Importance at write time requires predicting future queries; extraction systems that do so lose facts |
| Event boundaries | Exchange = event; thread = episode; user turn, failed check and error result are deterministic segment markers for snippets and triggers | Protocol gives boundaries; event-segmentation analogy only (§2) |
| Consolidation | Derived knowledge (notes, candidates, experiences) must cite locators into raw units; a derived item whose support set becomes empty is withdrawn, not silently kept | CLS: slow system built from, not instead of, the fast store; Graphiti `episodes` support sets (03 #15) |
| Abstraction | Belongs to the learning track ([08](08-learning-architecture.md), not yet written): from repeated episodes to a parameterized procedure, validated before reuse | 03 #11 |
| Conflict, staleness | §6 | — |
| Forgetting, archive | Raw is retained or purged by policy; ranking does not forget; archive = excluded from default recall scope but still readable | Interference is handled by abstention (§5.4), not decay |

Notes keep their role as **key expansion and decision record**: LongMemEval's best key was value + extracted fact (03 §6), and in EXP-001 the raw lane did not lose on note queries (tb2 NOTE MRR +0.067 [+0.013, +0.125] over recall), so notes and raw units are complementary keys over the same episodes.

## 9. Relation to other modules

- **Attention (06):** the evidence lane is the retrieval primitive that runtime triggers would call (error result, repeated failure, task start in a used workspace). A trigger may push only above θ and within a per-turn byte budget. EXP-002/EXP-003.
- **Learning (08):** exchange units with failure markers are the input from which repeated-failure signatures and procedures are mined; a learned procedure cites the units it came from.
- **Belief revision (09):** evidence items are observations with provenance; notes and claims are hypotheses that cite them.
- **Executable memory (11):** a lesson can change behaviour only through Soft Guidance, a verified procedure, or a host-authorized policy; retrieval never escalates its own output.

## 10. Experiments

| ID | Question | Status |
|---|---|---|
| EXP-001 | Raw-log retrieval vs `recall` offline; unit, tokenizer, aggregation, embedding, fusion, abstention, supersession, exploration cost | **Done** ([report](experiments/EXP-001-session-log-retrieval.md)) |
| EXP-006 | Retrieval-lane follow-up, offline, no model calls: storage (hashed postings vs lazy in-process index), single-index footprint, write overhead; θ chosen on a dev split and confirmed on a fresh split; current-value intent rule; large-history abstention signals; separate command units (§11 Q2) | Planned |
| EXP-002 | Does the two-lane `recall` change task outcomes? Model in the loop on multi-thread workspaces; arms: today's recall, two-lane, summary-only, no recall | Protocol and budget must be approved by the Owner first; must not touch formal TB2 |

## 11. Current conclusions and open questions

Conclusions, each at the strength EXP-001 supports:

1. Raw visible history is the episodic evidence base; curated fields are keys over it, not a replacement. (Supported offline.)
2. A lexical, code-aware raw lane over exchange units with exact locators finds error and command evidence that `recall` cannot. (Supported offline, known-item queries.)
3. Curated and raw results are shown as two lists in one call, not fused. (Exploratory.)
4. The raw lane must abstain; θ is part of the design. (Supported on tb2 size, weak on 400 MB.)
5. Supersession needs intent. (Exploratory.)
6. Embeddings are not a primary retriever for this domain. (Supported for this one model.)

Open questions:

1. Does any of this change task success, tokens or turns with a model in the loop? (EXP-002, needs approval.)
2. Should commands be indexed as their own units in addition to exchanges (omp CMD 0.979 message vs 0.933 exchange)?
3. What abstention signal works on a 400 MB history?
4. Do real non-known-item queries (approximate memory of an error) behave like PARA (where lexical fails)? Only real usage logs or a model-written query set can tell.
5. Is a 4 + 4 split right, or should the evidence lane get the budget only when the threads lane is weak?
6. Should the raw lane search subagent transcripts of the same parent by default? (omp contains them; LC child runs are separate sessions linked by `session_relations`.)

## 12. Revision history

| Date | Change | Evidence |
|---|---|---|
| 2026-12-01 | First version. Rejected B (replace recall), C (fused ranking), D (write-time extraction as default), E (embedding primary); recommended G | EXP-001 runs synth seeds 1/2, tb2, omp; A1 post-hoc |

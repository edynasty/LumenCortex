# 05 — Memory Architecture

- **Status:** HYPOTHESIS overall. §5.2–5.3 (raw evidence lane ranking, tokenizer, result shape) are **PROTOTYPED** and **EXPERIMENTALLY_SUPPORTED at mechanism level** by [EXP-001](experiments/EXP-001-session-log-retrieval.md) as revised (R4); §5.4 abstention by lexical coverage is **falsified as a reliability gate** on held-out queries ([EXP-006](experiments/EXP-006-evidence-index-storage-and-abstention.md) H-ABS-1) and kept as a cost gate with exact match facts (PROPOSED); §5.1 (message index, exchange display) is **PROPOSED** after R4 rejected exchange units as the ranking unit; §7 storage is **measured** (EXP-006 Part S: both arms exact) with a PROPOSED choice; §5.5 (semantic lane), §6 (supersession) and §8 (formation) are **PROPOSED**. Nothing here is wired into a run path, and no task-success claim is made (that is EXP-002, not yet approved).
- **Date:** 2026-12-01, revised 2026-12-02 (EXP-006). Baseline: Core `main` `d0e631d`.
- **Inputs:** [01](01-theoretical-foundations.md) theory; [02](02-current-architecture-audit.md) audit; [03](03-reference-research.md) external systems; [EXP-001](experiments/EXP-001-session-log-retrieval.md) results.
- **Code:** `internal/cogevo/sessionlog` (prototype), `internal/cogevo/cmd/retrieval-exp` (experiment harness).

## 1. Problem

An agent working in a workspace for weeks needs to answer questions about its own past: *which command produced this error before, what fixed it, what did we decide about X, what is the current value of Y, did we already try Z*. LC stores every visible message of every thread (`session_messages`), but the only cross-thread read an agent has is `recall`, which ranks five curated fields per thread (goal, brief, notes, resolution, final answer; ADR-0010 D3), and `read_thread`, which pages one transcript newest-first.

Three verified defects follow ([02](02-current-architecture-audit.md) §3, §7; EXP-001 §7):

1. **Coverage.** Tool errors and commands are almost never restated in curated fields: on TB2, 6 of 2,698 error lines and 0 of 1,767 commands appear verbatim in their own session's summary fields (≤ 2.4% are ≥ 80% covered token-wise); on the OMP corpus 38 of 292,980 error lines do. `recall` cannot find what was never written into its keys; over five TB2 query draws it puts the error's session first for 13–28% of error queries, a raw-log retriever for 85–90% (EXP-001 §7.2, R4).
2. **No abstention.** `recall` returns a hit for any shared token and exposes no score: FalseHit 1.000 on TB2 and OMP no-answer queries.
3. **Cost of the existing fallback.** Paging `read_thread` after `recall` reached TB2 error evidence for 20% of queries; even an oracle agent spends 6.3–203× the bytes of one raw-log call for error and command evidence (EXP-001 §7.8).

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
| B | Replace `recall` with raw-log retrieval | Raw loses on OMP topic queries (GOAL MRR 0.418 vs 0.983, CI excludes 0) | **Rejected** (H2b) |
| C | One fused ranking of curated and raw (RRF) | Fusion demotes each side's best hit: omp ERR MRR 0.405 vs raw 0.621, GOAL 0.801 vs 0.983 | **Rejected** (H6) |
| D | Write-time LLM extraction of facts into a memory store (Mem0-style) | External: extraction loses facts vs full history (Mem0 66.88 vs full-context 72.90 on LoCoMo; DMR summaries 78.6 vs raw 94.4); one model call per write | **Rejected as default**; candidate-only extractor deferred to the learning track |
| E | Dense embeddings as primary retriever | tb2: embed-exch MRR 0.657 / 0.339 / 0.549 on ERR / CMD / NOTE vs lexical 0.931 / 0.564 / 0.937; synth PARA/XLING hit@8 0.25/0.20 vs lexical 0.13/0.17 | **Rejected as primary**; optional lane for paraphrase and cross-lingual (§5.5) |
| F | Agent-driven exploration (recall, then page transcripts) | 0.125–0.250 of error/command evidence reached; oracle 2.7–53 calls | Kept as the fallback that already exists, not as the design |
| **G** | **Two-lane recall: curated thread list + raw evidence list, raw lane lexical with abstention, each item carrying an exact locator** | EXP-001 §7.2–7.10 (R4) | **Recommended**, PROTOTYPED |

## 5. Design G: the raw evidence lane

### 5.1 Units

The visible history of session *s* is a sequence of rows *r₁…rₙ* (`session_messages`, ordered by seq). Two deterministic functions map it to what is ranked and what is shown:

- **index unit** = one visible message: a tool call (name + arguments), a tool result, a user message, or an assistant text; locator `{session, seq}`;
- **display unit** = the index unit together with its partner: a call is shown with the result(s) answering it and a result with its call; locator `{session, seq_call, seq_result}`. Text units are shown alone;
- every unit carries a time. `session_messages` rows have no timestamp column (`migrate/sql/0001_v1.sql`), so the prototype uses the session's `updated_at`; per-unit time needs a new column or a join to `journal`/`agent_steps` times, which is part of the storage Integration Dependency (§7).

Only visible protocol fields are tokenized (content, tool name, arguments, result content). The row is decoded into `protocol.Message` first, so a provider-private reasoning field never reaches the index (`sessionlog/doc.go`). A tool result is tokenized as rendered text (`sessionlog.ResultText`): a JSON object becomes `key: value` lines and the runtime's per-call `deadline` report is dropped, because it is bookkeeping no query names (EXP-001 C1).

Evidence (EXP-001 §7.5, R4; H3 rejected on real data): ranking exchanges ties ranking messages on errors (tb2 MRR difference −0.015..+0.017 over five draws; omp 0.621 vs 0.613) and loses on commands (tb2 −0.132..+0.006, message better in 4 of 5 draws, evidence located less often in every draw; omp 0.866 vs 0.958), because a long result dilutes the call's terms. Exchanges win only on note queries (+0.002..+0.029) and synthetic identifiers. Session-level units find the session but not the evidence once sessions are long (Ev snippet 0.125 on omp CMD). **Decision (revised by R4): rank messages, show exchanges.** Ranking is then exactly `raw-msg-code` as measured; the display pairing can only add the partner's text, so it changes result bytes, not ranking. Cost: 1.9× the index units and 1.6–1.9× the mean query time of exchange units on omp (EXP-001 §7.9). The pairing is PROPOSED and not yet prototyped (EXP-006).

### 5.2 Ranking

Tokenizer *T* (`sessionlog/tokens.go`, `TokensCode`): LC's tokenizer (`TokensLC`, pinned to `threadctx.Tokens` by `TestStreamLCMatchesThreadctx`: lower-cased words of ≥ 2 letters or digits, camelCase parts, a plural's singular, CJK character bigrams, stop words dropped) plus whole code spans: paths and their base names, `snake_case` and dotted identifiers, IDs such as `OPUS-RC2-N02`, and the 7-character prefix of a hex object name. H4 supported but weak on real data: MRR 0.841 vs 0.585 on synthetic identifiers (synth CODE), while on real queries the gain is at most 0.06 (tb2 ERR +0.008..+0.020 in 5/5 draws, tb2 CMD −0.044..+0.059 in 4/5; omp ERR 0.613 vs 0.559). Kept, because it never loses by more than draw noise and it is what makes identifiers matchable as wholes.

For query *q* with distinct terms *Q = T(q)* and unit *u* with term frequencies *tf(t,u)* and length |*u*|:

$$\mathrm{idf}(t) = \ln\!\Big(1 + \frac{N - df(t) + 0.5}{df(t) + 0.5}\Big)$$

$$\mathrm{bm25}(q,u) = \sum_{t \in Q} \mathrm{idf}(t)\,\frac{tf(t,u)\,(k_1+1)}{tf(t,u) + k_1\,(1 - b + b\,|u|/\overline{|u|})}, \quad k_1 = 1.2,\ b = 0.75$$

$$\mathrm{cov}(q,u) = \frac{\sum_{t \in Q \cap u} \mathrm{idf}(t)}{\sum_{t \in Q} \mathrm{idf}(t)} \in [0,1]$$

Session score = max over its units (sum of the best 3 lost in every tb2 draw and helped only omp ERR, §7.5); each session shows at most 2 supporting units; ties break by locator, so ranking is deterministic. Parameters are the published defaults; the k₁ = 0.9 / b = 0.4 ablation had no consistent winner. **No parameter was fitted to the test queries.**

Complexity: build O(total tokens) time and O(postings) space; query O(Σ_{t∈Q} |postings(t)| + n log k) for *n* matched units. Measured (in-memory prototype, Apple Silicon, shared machine; message units, exchange units in parentheses): tb2 10.9 MB → 8,548 units (5,160), build 0.88 s (0.92 s), query mean 0.9–2.7 ms (0.8–1.8 ms); omp 400.4 MB → 218,238 units (114,667), build 39 s (31 s), query mean 72–263 ms (46–148 ms), p95 ≤ 781 ms (381 ms). The prototype rebuilds per process; §7 is about not doing that in production.

### 5.3 Result shape: two lists, one call

One `recall` call returns:

```text
threads:  ≤ Kt items, today's ranking over curated fields, unchanged (goal, status, snippet, notes)
evidence: ≤ Ke items, raw lane, only when cov(q, top unit) ≥ θ
          each: session, locator {seq_from, seq_to}, tool, time, coverage, ≤ 300 B snippet
          (the 300-byte window holding the most distinct matched terms)
Kt + Ke ≤ 8 (today's MaxRecallHits); default Kt = Ke = 4
```

Evidence for the shape (A1, post-hoc, EXP-001 §7.10, R4): at the same 8-item budget, two 4-item lists reach the coverage of fusion within 0.05 and keep each lane's best hit first — gold at the top of either list: tb2 ERR 0.900 vs fused 0.325 (draws 2–5: 0.850–0.925 vs 0.400–0.475), omp CMD 0.800 vs 0.550, omp GOAL 0.967 vs 0.667. This is a post-hoc analysis of the same queries and is labelled exploratory.

**Opening the evidence needs no new tool.** `read_thread(id, transcript=true, before=seq_to + 1)` already returns the page of whole tool groups ending at the located exchange (`runtime/transcript.go` `transcriptPage`, `session.Store.MessagesBefore`). The snippet is never the evidence; the locator is.

### 5.4 Abstention

An evidence list is shown only if the top unit's coverage reaches θ; otherwise the result says explicitly that no raw record matched. `recall` today has no such signal (FalseHit 1.000 on tb2/omp).

| Corpus | Ranking unit | FalseHit at θ = 0 | θ = 0.6 | θ = 0.8 | θ = 1.0 | Positives still answered at θ = 0.8 |
|---|---|---:|---:|---:|---:|---:|
| synth | exchange | 0.667 | 0.567 | 0.450 | – | 0.855 |
| tb2 | exchange | 1.000 | 0.725 | 0.450 | 0.325 | 0.978 |
| tb2 | message | 1.000 | 0.575 | 0.325 | 0.225 | 0.971 |
| omp | exchange | 1.000 | 0.875 | 0.775 | 0.600 | 0.918 |
| omp | message | 1.000 | 0.800 | 0.725 | 0.525 | 0.909 |

H7a weak (EXP-001 §7.6, R4): FalseHit falls with θ while positives stay answered, but even θ = 1.0 (every query term the history holds in one unit; a term that occurs nowhere is left out of that coverage, EXP-006 R3) leaves a quarter to a third of tb2 and half or more of omp no-answer queries with a false hit. A raw lane without abstention is worse than today on false hits (synth 0.667 vs 0.183), so **the gate is part of the design, not a tuning detail**.

**Held-out test (EXP-006 §7.3): H-ABS-1 falsified.** Of 33 rules (coverage over the query terms the history holds, over all query terms, all-terms coverage plus the rarest term; θ 0–1), the dev split chose `cov-all ≥ 1.0` on both corpora. On held-out queries it answers 0.906 (tb2) and 0.878 (omp) of known-item positives with a gold session in the top 8, and leaves FalseHit **0.193** [0.153, 0.242] and **0.306** [0.243, 0.376] against the 0.10 bar (tb2's no-answer lines come from one held-out task). The false hits are queries made of words that are common in the workspace (generic shell exploration on tb2; source lines read in several versions on omp): full coverage is cheap for them, and a hit is not evidence of the same event. `cov-all` answers no query that holds one word the history does not (0 of 1,229 perturbed positives).

**Design (revised 2026-12-02, PROPOSED).**

1. Coverage is a **cost gate, not a truth signal.** A pulled `recall` shows the evidence list when the top unit holds every query term (`cov-all ≥ 1.0`, the dev-chosen rule); otherwise it says that no record holds all of them.
2. The result **names the query terms that occur in no record** of the workspace. That is exact and deterministic; 28–62% of no-answer queries carry such a term, and so does every query with a misremembered word, which `cov-all` would otherwise answer with silence. The model can drop or replace the word and ask again instead of reading an empty answer as "this never happened".
3. Each evidence item shows the query terms it matched; nothing in the result claims the hit is the event the model meant.
4. **Lexical coverage never licenses an unrequested push**: a push needs a trigger that already ties it to the current state (the same error class just observed; [04](04-target-architecture.md) §4.1–4.2).

(2) and (3) are exact by construction offline; whether a model uses them is EXP-002's question. Untested gates that remain: a minimum number of distinct matched terms, a document-frequency ceiling on the query's terms (the common-word queries above), and restricting the lane to the current task when the query is not explicitly historical.

### 5.5 Semantic lane (optional, PROPOSED)

`paraphrase-multilingual-MiniLM-L12-v2` (384-d, local) helped only where lexical retrieval cannot match: synth PARA hit@8 0.250 vs 0.133, XLING 0.200 vs 0.167; RRF of raw + embedding reached 0.317 / 0.333. It lost on every real evidence type (tb2 ERR R@1 0.550 vs 0.900 for `raw-exch-code`, NOTE MRR 0.549 vs recall's 0.904) and its cosine score is a poor abstention signal (FalseHit 0.017 only at 17.6% of positives answered). Embedding 21,489 tb2 chunks took 476 s on CPU.

Proposal: no embedding lane by default. If added, it is a third list used only when the lexical lane abstains or the query is mainly CJK while the corpus is mainly English, never fused into the evidence ranking. Requires a model-in-loop result (EXP-002) showing that paraphrase queries occur in real use before its cost is accepted.

## 6. Conflicts and superseded information

A unit is never edited; a newer unit can make an older one stale. Three cases, three different mechanisms:

| Case | Example | Mechanism | Status |
|---|---|---|---|
| Workspace drift | A note cites `config.go` lines that later changed | Existing freshness check: pinned blob vs current blob, shown as `stale` (ADR-0010 D4) | Implemented; one hop only |
| Changed value | `listen_port = 8080` in March, `9090` in May | Supersession at read time | PROPOSED |
| Contradicted claim | A note says "fixed"; a later check fails | Belief revision over claims and evidence ([09](09-belief-revision.md), not yet written) | RESEARCHING |

Supersession evidence (R1, exploratory): reordering the top sessions that matched exactly the same query terms newest-first raised UPDATE latest@1 from 0.44 / 0.48 to 1.00 (seeds 1 / 2) and lowered every other type (synth CODE MRR 0.874 → 0.817; tb2 ERR 0.931 → 0.898, CMD 0.564 → 0.557, NOTE 0.937 → 0.837; lower in 5 of 5 tb2 draws on each type). Recency is the right rule for *current-value* questions and the wrong one for *what happened* questions.

Proposal: (1) every evidence item carries its time (§5.1), and when two evidence items match the same terms the newer is marked `newer` / the older `superseded?` — shown, not removed; (2) newest-first reordering only when the query has an explicit current-value intent (a deterministic cue list such as *current*, *now*, *latest*, *现在*, *当前*, or a host-supplied flag), tested in EXP-006 against both UPDATE and non-UPDATE queries; (3) no global recency boost on the evidence lane. A model never decides supersession by writing text; it can only read both items.

EXP-006 §7.4: on synthetic UPDATE queries the cue rule raises Latest@1 from 0–6 of 10 to 10 of 10 in all five worlds and changes no other query's top hit. On real queries the cue words are incidental (a `current` in code or a command, ≤ 5% of any query type), and the rule moved MRR in both directions on 7–9 cue-bearing positives per split. It stays PROPOSED: harmless, nearly idle, benefit shown only on synthetic data.

## 7. Storage, privacy and lifecycle (PROPOSED; Integration Dependency)

Constraints: no second memory database (task brief §11), the index is **derived and rebuildable** from `session_messages`, and every existing guard applies to it.

| Concern | Rule |
|---|---|
| Location | An in-process index built lazily per workspace (recommended, see below), or a derived table set in the workspace's existing `lumencortex.db` (production migration ⇒ Integration Dependency in [14](14-core-2.0-integration.md)). Never a separate store |
| Write path | In-process (recommended): none; the index catches up at query time from rows with a higher per-session sequence number than it holds. Table arm: index a message when its row is committed, in the writer's transaction or a bounded follow-up batch (p95 72 ms at 400 MB, above the bar, so batched). No model call either way. The display pairing is resolved at query time from `tool_call_id`, so a call is indexed before its result exists |
| Truth and ADR-0023 | ADR-0023 forbids introducing raw command text as durable cognitive memory ("commands remain in the existing observable transcript"). Proposed reading (needs Owner/ADR confirmation, decision D-03 in [decisions](decisions/README.md)): the index is a lookup structure over that transcript, not a memory record. It stores **hashed terms** (64-bit hash of each token, query terms hashed the same way; BM25 is unchanged up to hash collisions), unit locators, lengths and counts — no text. Hashing is not secrecy: common tokens are recoverable by dictionary, so protection still rests on the transcript's own handling and on purge. Displayed snippets are re-read from `session_messages` at query time, exactly the text `read_thread(transcript=true)` already shows, which has no redaction today. An in-process index built lazily holds no durable copy at all |
| Fences | A session-scope source fence excludes the session's units, exactly as `recall` already reads a fenced thread as withdrawn (02 §3) |
| Privacy deletion | Purge deletes the purged sessions' rows **and rewrites rows of other sessions that copy the deleted content** (`internal/session/purge.go` `removeCopies`). In-process: purge drops the workspace's index, rebuilt on the next evidence query, which covers both. Table arm: `PurgeStep` must delete the purged sessions' units and postings (EXP-006: no residue, rebuild equal) **and** re-index every rewritten row; EXP-006 did not model the rewrite, so hashed terms of deleted content would survive in a table arm that only deletes |
| Retention | Raw rows follow the session's retention; the index never outlives them. "Forgetting" in ranking is not used except for current-value intent (§6) |
| Rebuild | Dropping the index loses nothing; a rebuild from `session_messages` reproduces it exactly (determinism invariant of the prototype; EXP-006 parity and rebuild equality) |

**Measured (EXP-006 §7.2).** Both arms rank identically (0 differing top-8 lists over 7,080 queries, no hash collision); the table holds none of 4,000 sampled tokens, and purge leaves no unit or posting (a rebuild without the purged sessions equals the purged table). Costs on this machine:

| | tb2-size history (10.9 MB indexed text) | 400 MB history (omp) |
|---|---|---|
| In-process index: heap, cold build, warm query p50 / p95 | 27 MB, 0.8 s, 1.2 / 2.7 ms | 507 MB, 31 s, 59 / 262 ms |
| Table: file, write p95 per message, warm query p50 / p95 | 26.6 MB, 14.8 ms, 3.8 / 9.4 ms | 1.22 GB, 72 ms (bar 29 ms: H-ST-2 falsified), 185 / 965 ms |

**Recommendation for D-02 (PROPOSED).** The in-process index: built in the background on the first evidence query of a workspace, brought up to date at query time from the rows newer than those it holds (per-session sequence numbers), and dropped on purge or fence change. It is sized against the Engine's resource budget (Core 2.0 HP-P3); a workspace whose history exceeds the budget gets no evidence lane, and the result says so instead of searching a partial index. This needs no migration, no Session Store or write-path change, no new `PurgeStep` entry and no 3× disk copy, and it queries three to four times faster. The table arm stays the measured alternative and becomes a request only if real workspace histories routinely exceed the budget. Not measured: catch-up cost at query time and the rebuild after purge (expected at most the cold build above). SQLite FTS5 remains the less suitable option: it needs the `sqlite_fts5` build tag on every host build (ADR-0010 deferred it) and stores plaintext tokens, which conflicts with the ADR-0023 rule above.

## 8. Memory formation

| Question | Answer | Basis |
|---|---|---|
| What enters long-term memory? | Every visible message already does (`session_messages`). Formation is **indexing**, not selection | Write-time selection loses facts (D in §4); the raw record costs nothing extra to keep |
| When is it written? | Raw: as now, per message. Index: per message, at commit | §7 |
| Who writes it? | Raw and index: the runtime, deterministically. Notes: the agent (existing). Candidates: the maintainer, off by default | 02 §4: notes are the one agent-written memory used in practice |
| Importance | Not judged at write time. Importance is a read-time property: what the current query, failures and checks make relevant ([04](04-target-architecture.md) §4.1; a separate 06 attention document follows EXP-002/003) | Importance at write time requires predicting future queries; extraction systems that do so lose facts |
| Event boundaries | Exchange = event; thread = episode; user turn, failed check and error result are deterministic segment markers for snippets and triggers | Protocol gives boundaries; event-segmentation analogy only (§2) |
| Consolidation | Derived knowledge (notes, candidates, experiences) must cite locators into raw units; a derived item whose support set becomes empty is withdrawn, not silently kept | CLS: slow system built from, not instead of, the fast store; Graphiti `episodes` support sets (03 #15) |
| Abstraction | Belongs to the learning track ([08](08-learning-architecture.md), not yet written): from repeated episodes to a parameterized procedure, validated before reuse | 03 #11 |
| Conflict, staleness | §6 | — |
| Forgetting, archive | Raw is retained or purged by policy; ranking does not forget; archive = excluded from default recall scope but still readable | Interference is handled by abstention (§5.4), not decay |

Notes keep their role as **key expansion and decision record**: LongMemEval's best key was value + extracted fact (03 §6), and in EXP-001 the raw lane neither won nor lost on note queries (tb2 NOTE MRR +0.033 [−0.033, +0.106] over recall; raw finds the note through its `note_write` call, C5), so notes and raw units are complementary keys over the same episodes.

## 9. Relation to other modules

- **Attention (06):** the evidence lane is the retrieval primitive that runtime triggers would call (error result, task start in a used workspace; the identical-repeat trigger was rejected by EXP-003). A trigger may push only above θ and within a per-turn byte budget. EXP-008 offline, EXP-002 with a model.
- **Learning (08):** failing calls and their results, paired for display, are the input from which failure signatures ([10](10-metacognition.md) §5) and procedures are mined (EXP-003 uses the same pairing); a learned procedure cites the units it came from.
- **Belief revision (09):** evidence items are observations with provenance; notes and claims are hypotheses that cite them.
- **Executable memory (11):** a lesson can change behaviour only through Soft Guidance, a verified procedure, or a host-authorized policy; retrieval never escalates its own output.

## 10. Experiments

| ID | Question | Status |
|---|---|---|
| EXP-001 | Raw-log retrieval vs `recall` offline; unit, tokenizer, aggregation, embedding, fusion, abstention, supersession, exploration cost | **Done**, revised R4 after a challenge review ([report](experiments/EXP-001-session-log-retrieval.md) §2.1) |
| EXP-006 | Retrieval-lane follow-up, offline: storage arms (parity, write cost, footprint, purge, privacy), abstention chosen on dev and tested on held-out queries, current-value rule, common errors | **Done** ([report](experiments/EXP-006-evidence-index-storage-and-abstention.md) §7): H-ST-1, H-ST-3 not falsified; H-ST-2 falsified at 400 MB; H-ABS-1 falsified on both corpora |
| EXP-002 | Does the two-lane `recall` change task outcomes? Model in the loop on multi-thread workspaces; arms: today's recall, two-lane, summary-only, no recall | Protocol and budget must be approved by the Owner first; must not touch formal TB2 |

## 11. Current conclusions and open questions

Conclusions, each at the strength EXP-001 (R4) supports:

1. Raw visible history is the episodic evidence base; curated fields are keys over it, not a replacement. (Supported offline.)
2. A lexical, code-aware raw lane with exact locators finds error and command evidence that `recall` cannot. (Supported offline, known-item queries, five tb2 draws and one omp draw.)
3. The raw lane ranks messages and shows exchanges. (Ranking measured; display pairing proposed.)
4. Curated and raw results are shown as two lists in one call, not fused. (Exploratory.)
5. The raw lane must gate its output, but lexical coverage is a cost gate, not a reliability signal: no rule reached 0.10 false hits on held-out queries (EXP-006). The result names terms that occur nowhere and the terms each hit matched; coverage never licenses a push.
6. Supersession needs intent; the cue rule is harmless and nearly idle on real queries. (Exploratory.)
7. Embeddings are not a primary retriever for this domain. (Supported for this one model.)

Open questions:

1. Does any of this change task success, tokens or turns with a model in the loop? (EXP-002, needs approval.)
2. ~~How does the lane rank common errors?~~ Answered (EXP-006 §7.4): errors with 6–50 gold sessions get a gold session at rank 1 for 0.86–0.89 of queries, precision in the top 8 0.75–0.81.
3. What signal separates a hit on the same event from a hit on common words? Coverage does not (EXP-006). Candidates: a document-frequency ceiling on query terms, minimum distinct matched terms, task scope; each needs no-answer sources from many tasks.
4. Do real non-known-item queries (approximate memory of an error) behave like PARA (where lexical fails)? Only real usage logs or a model-written query set can tell.
5. Is a 4 + 4 split right, or should the evidence lane get the budget only when the threads lane is weak?
6. Should the raw lane search subagent transcripts of the same parent by default? (omp contains them; LC child runs are separate sessions linked by `session_relations`.)

## 12. Revision history

| Date | Change | Evidence |
|---|---|---|
| 2026-12-01 | First version. Rejected B (replace recall), C (fused ranking), D (write-time extraction as default), E (embedding primary); recommended G | EXP-001 runs synth seeds 1/2, tb2, omp; A1 post-hoc |
| 2026-12-01 | R4: §5.1 exchange units → message index with exchange display (H3 rejected on real data); tokenizer gain restated as weak on real data; abstention restated as weak and barred from licensing pushes; all real-corpus numbers replaced; old open question 2 (command units) answered | EXP-001 §2.1 challenge review, R4 runs (tb2 five draws, omp) |
| 2026-12-02 | §5.4 abstention restated as a cost gate after H-ABS-1 was falsified on held-out queries; result names unseen terms and matched terms; §7 storage measured, D-02 recommendation (in-process index); §6 cue rule result; open question 2 answered | EXP-006 §7 (test split at `18c878a`, Part S on synth, tb2, omp) |

# 03 — External reference research: synthesis

- **Status:** RESEARCHING (synthesis of verified external mechanisms). Individual claims carry their own
  status label: `[SRC]` verified in source at a pinned commit, `[DOC]` verified in vendor documentation,
  `[PAPER]` verified in paper text, `[CLAIM]` vendor/author assertion not independently checked,
  `[EXP-001]` measured by our own offline experiment. 2026-12-01.
- **Method:** read-only synthesis of the five reference notes and the audit ([02](02-current-architecture-audit.md)).
  No model or API calls were made for this document; no external system was run.
  Claims about theory validity in cognitive science are out of scope here (see
  [references/cognitive-theory.md](references/cognitive-theory.md) §2 and [01](01-theoretical-foundations.md)).
- **Inputs:** [references/horon.md](references/horon.md),
  [references/memory-systems.md](references/memory-systems.md),
  [references/session-retrieval-and-harnesses.md](references/session-retrieval-and-harnesses.md),
  [references/benchmarks-and-papers.md](references/benchmarks-and-papers.md),
  [02](02-current-architecture-audit.md), [experiments/EXP-001](experiments/EXP-001-session-log-retrieval.md).
- **LC baseline:** Core `main` at `d0e631d` (audit §1). Fixed audit findings are used as given (02 §3–§5), not re-derived.

## 1. Problem and method

The program needs three things from the outside world, and this note asks one question per thing.

| Question | Why it is open in LC | Where answered |
|---|---|---|
| Q1 Is retrieval over the raw episodic record better than retrieval over derived summaries? | `recall` indexes only goal/brief/notes/resolution/final; no raw rows (02 §3) | §4, §5, §6, §7 |
| Q2 How does memory reach a decision at the moment it matters, if the model does not ask? | No runtime trigger; 17/254 TB2 sessions called `recall`, all zero hits (02 §4) | §2, §3, §7 |
| Q3 How does experience become behaviour without the model authorizing its own constraint? | Experience pipeline unused (0 calls); no self-escalation rule yet stated | §2, §4, §7 |

**Source types and what each can establish.** This is the single most important reading rule for this note.

| Source class | Systems | Establishes | Cannot establish |
|---|---|---|---|
| Source code at pinned SHA `[SRC]` | Horon `da0d51f`; Letta V1 `56ba9c2` and Letta Code `95bdb08`; A-Mem `ceffb86`; Mem0 `cae3d8c` and `394203d1`; Graphiti `700953e`; HippoRAG `d5c8329`; cass `aa81b5b`; episodic-memory `a432bcb`; sessions `81120bb`; OMP `95575be`; Codex `494c43b`; OpenCode `e2ffc9e` | what the mechanism actually does, its failure modes, its cost model | whether it helps task outcomes; no control arm exists |
| Vendor documentation `[DOC]` | Claude Code (docs fetched 2026-12-01) | documented behaviour and stored layout | internals, write triggers, ranking `[UNVERIFIED]` |
| Paper text `[PAPER]` | MemGPT, A-Mem, Mem0, Zep, HippoRAG 1/2, LongMemEval, LoCoMo, BEAM/LIGHT, MemoryAgentBench, MemoryCode, ExpeL, AWM, ReasoningBank, SWE-Exp, Generative Agents, MemoryBank, Reflexion, Voyager | reported results including ablations, with stated caveats | transfer to coding-agent logs; none has tool output as evidence |
| Issues, blogs, HN/X posts `[CLAIM]` | Horon issues #7/#9; Zep and Letta blogs; Mem0 README; theahura; Ramazaev; jazzyalex | that a practitioner observed something, sometimes with a small measured set | generality; most carry no protocol or numbers |

**What the corpus cannot settle.** No source in any note evaluates memory for a coding agent on
workspace-changing tasks (`references/memory-systems.md` §6 item 10;
`references/session-retrieval-and-harnesses.md` Part C §C2.2; `references/benchmarks-and-papers.md` §6).
Every benchmark here is conversational QA, web navigation, Minecraft, math or synthetic instruction-following.
Transfer to LC is `[INFERENCE]` throughout, and that is why §6 ends with a corpus LC must build itself.

## 2. Horon in depth

Horon is the only system studied here that implements event-triggered memory inside a coding harness,
and the only one with an executable offline probe of its own semantics (`references/horon.md` §2.9).
Its evidence for outcome benefit is nil: no tests at HEAD (deleted in `835fbae`), no benchmark, LongMemEval
deliberately not run (`references/horon.md` §2.8). So separate the *problem* from the *architecture*.

### 2.1 Claimed problems, and whether they are real for LC

| Claim | Author's framing (`references/horon.md` §2.1) | Is it real? | Evidence |
|---|---|---|---|
| P1 Memory is not consulted at the decisive moment | "ordinary memory just records the sentence; the AI still forgets to look" | **Yes.** It is LC's structure: every memory path except Task State is a tool the model must choose to call. | audit 02 §5 item 1; 17/254 `recall` calls, all zero hits (02 §4) |
| P2 The same mistake repeats despite a stored lesson | "repeated errors must be upgraded to a sensor or guard on the spot" | **Plausible, unmeasured.** LC has no repeated-failure detector at all. No source shows escalation prevents repeat. | 02 §7 row "Repeated-failure detection"; `references/benchmarks-and-papers.md` §3 (failure reuse helps only when distilled) |
| P3 "Noted" without a write | Stop-hook catches the agent saying it will remember | **Unmeasured anywhere.** Detectable from runtime facts at turn end `[INFERENCE]`; Horon detects it by regex on prose, which is the fragile part. | `references/horon.md` §2.6 |
| P4 Preconditions spanning steps/sessions | AND/OR/CHAIN graph; deny with missing input | **Real in LC** (Experience adoption preconditions exist but are never exercised). Horon's deny *reason* is the useful part. | `references/horon.md` §2.3, probe A/B; 02 §4 (0 experience calls) |
| P5 Associative next-read | co-read transition weights | **Unmeasured.** Horon itself has no evaluation of the suggestion list. | `references/horon.md` §2.5 |

### 2.2 Mechanisms: what each buys, what breaks, and the LC action inside our authority tiers

| Mechanism | How Horon does it (`references/horon.md` §) | What it buys | Failure mode found | LC action |
|---|---|---|---|---|
| Executable memory graph (roles `plain`/`sensor`/`logic`/`guard`, §2.2–2.3) | SQLite `concepts` + `compose_members` + `inhibitions`; Kahn evaluation; `on_fire.notify` | a lesson can change delivery mode, not just text | compiled boolean circuit over unverified pattern hits; only `notify` executes of three declared actions | **Reject the circuit.** Keep the idea of a typed *delivery mode* on a lesson. |
| Event-triggered surfacing (§2.4) | host hooks (`user_message`, `tool_call`, `tool_result`, `model_message`) → regex match → graph → ≤ 900 B notify injected at next boundary | trigger belongs to the runtime, not the model | self-echo and quotes fire (probe E, issue #7); silent no-match from JSON key names (issue #7 §3); no dry-run exists | **Adapt.** Push bounded *locators* (Soft Guidance) on structured runtime facts, not text regex. |
| `when_to_read` pull index (§2.4) | embedded situation sentence is the only vectorised field; `search_keyword` is SQL `LIKE` | separates "what this is" from "when it should return" | term queries miss when the term lives in content (issue #7); nothing in the hook path reads it | **Adopt the descriptor split**; evaluate recall on situation-phrased queries *and* term queries. |
| Adaptive association (§2.5) | co-read decay per source access, top-8 suggestions with `when_to_read` | cheap local relevance signal | no outcome feedback; decay is per-access not per-time; stale docstring describes a different scheme | **Test as a ranking feature only**; ADR-0023: rank never replaces evidence. |
| Introspection loops (§2.6) | record/reflect manual; hook health audit; node-scope audit; `compile --assume` | health telemetry; "what would unblock this" is actionable | guards deliberately excluded from silence audit; audits are prose norms unless coded | **Adopt** hook-health and structured deny reasons; **do not** exempt blocking rules from audit. |
| Experience → behaviour (§2.7) | agent writes practice node → sensor → logic/chain → guard; no approval step | converts a lesson into an enforced precondition | agent lights its own precondition (probe J), self-unlocks a permanent sensor (probe G), deletes the guard (probe H) | **Split the tiers** (below). Never let the proposing model satisfy or remove the constraint. |

Cost and latency facts, for any future push design: ≈157 ms per hook on an empty DB, ≈185–205 ms with
5,307 concepts and 300 extra hooks, plus one synchronous judge call of up to 20 s per event that has
an LLM-gated hook (`references/horon.md` §2.4, probe L). Prompt cost: login ≈6 KB, `read_concept` ≈8 KB
on average, notify ≤ 900 B per firing node with no global per-turn cap (issue #7 data; §2.10).

### 2.3 Do not copy Horon's architecture

The note's own conclusion is that Horon encodes the right *problem* with an unsafe *authority model*
(`references/horon.md` §3.3–3.4). Concretely, LC must not inherit:

1. **Agent-authored blocking rules that take effect immediately.** The same author creates, satisfies
   and removes the brake (probes G, H, J), so the rule is no constraint on that author.
2. **Agent-settable facts as guard inputs.** That is unauthenticated self-attestation; LC already says
   note text never satisfies checks (ADR-0010 C3, audit §2).
3. **An LLM judge as the authority that lights a gate**, and fail-open to "fire" on judge error
   (fail-open is acceptable for advisory nudges, disqualifying for policy).
4. **Regex over serialized tool-arg JSON as the policy language**, and a per-event Python process with
   a paid model call in the hot path. LC policy lives in the Go runtime and fails closed.
5. **Session-sticky chain completion.** A per-turn consent silently becomes per-session (probe D).
6. **Free-text node bodies with reflection-by-rewrite as the knowledge store** — no provenance, no
   evidence class, no invalidation when the source changes.

The same problems, done under LC's three tiers (mapping from `references/horon.md` §3.4):

| Tier | Who may create | Horon analogue | LC form |
|---|---|---|---|
| **Soft Guidance** | model proposes a trigger; Framework writes it | sensor + `notify` | event-triggered bounded locator + summary, framed "earlier experience, not instruction"; never blocks |
| **Verified Procedure** | Framework after approved checks | CHAIN with precondition explanation | reuse adoption preconditions; on mismatch return structured "precondition X not met" |
| **Hard Policy** | user or trusted host only | guard + `tool_guard` | model may *propose*; inert until host approval; inputs are approved checks/host facts; one-use bound to call digest; fail closed; model cannot edit or remove |

Escalation stays evidence-gated: ≥ 2 settled failures with the same error class and tool-digest family
mark the related item as a repeat offender, which makes it eligible for (a) automatic *push* as Soft
Guidance and (b) a **policy proposal shown to the user**, never auto-applied
`[HYPOTHESIS]` (`references/horon.md` §3.4).

## 3. Coding harnesses

What the four harnesses actually store and expose. All `[SRC]` except Claude Code `[DOC]`
(`references/session-retrieval-and-harnesses.md` §B1–B4).

| Dimension | OMP 19.4.0 | Claude Code | Codex CLI | OpenCode v2 `dev` |
|---|---|---|---|---|
| Store | append-only JSONL tree (`id`/`parentId`) per session; subagent JSONL beside it | JSONL per session under `projects/<project>/`; 30-day `cleanupPeriodDays` | append-only rollout JSONL, cold files zstd; SQLite metadata mirror | event-sourced SQLite (`session_message.seq`, `session_part`) |
| Tool output in the searchable index | no in `archive.search` (top-level user+assistant text only); raw scanner `archive.grep` does reach args/results/thinking | no documented agent search at all | no: `thread/search` is experimental ripgrep over JSONL, user/API-facing only | no: FTS covers user/assistant text + compaction summaries, not tool output or reasoning |
| Agent-facing search | `archive.search` (FTS5, recency-ordered, not BM25) + `archive.grep/calls` raw scan | none | none (memory `search` is substring over memory files) | `session.search`/`session.read` behind flag `sqlite_fts`, **off in release builds** |
| Recall locator | session + message text; `session://`, `history://` unsearchable | resume picker (human UI) | rollout path + line | `{file_path, msg_index}`, read reaches pre-compaction |
| Compaction | threshold window − max(15%,16,384); LLM summary + `keepRecentTokens` 20k; **`pruneToolOutputs` rewrites journal entries** | auto near limit; re-injects CLAUDE.md, auto memory, plan, ≤5 recent files; **summarised messages are not reloaded on resume** | `min(config, 90% window)`; local summary + newest user msgs ≤20k tokens; or encrypted remote item, 64k retained | ceiling window − max(15%,16k); summary with fixed headings + `keepID` tail; originals stay |
| Memory feature, default | 5 backends, **`off`**; `mnemopi` recall auto on first turn, frozen as a `memory_recall` entry | **auto memory on by default**: `MEMORY.md` index (first 200 lines / 25 KB) + topic files, model-written | `memories` **default off**: phase 1 per-rollout extraction, phase 2 sandboxed consolidation → `memory_summary.md` ≤ 2,500 tokens | `home_memory` experimental: shared files, **not loaded**; daily LLM "maintenance" that may delete |
| Effectiveness evidence | SQuAD compression harness only | none published | none | latency bench only |

Lessons (`references/session-retrieval-and-harnesses.md` §I2):

- **Turn a search hit into a bounded page.** Two-level addressability (session rank + message rank) plus
  a ladder search → digest (~2k tokens) → targeted page (≤ 40 messages, ≤ 32 KiB in LC terms) is the
  common shape; LC's `recall` currently stops at thread level.
- **Compaction must not destroy the evidence base.** Every harness drops old tool output; OMP additionally
  rewrites the journal, while Codex/OpenCode keep originals and replay from a checkpoint. LC's window
  drops whole tool-call groups, so originals must stay addressable under the same fence rule the audit
  fixes for any raw index ([02](02-current-architecture-audit.md) §3, checked-not-a-defect paragraph).
- **Index tool *results* selectively, not wholesale.** Tool I/O is ~97% of transcript bytes; visible
  conversation text is 3.0% (Claude Code) / 2.6% (Codex) of bytes, and reasoning is increasingly sealed
  (`references/session-retrieval-and-harnesses.md` Part C, jazzyalex). Candidates: error lines of failed
  calls, check results, short command outputs, under a size cap.
- **Freeze what was retrieved into the transcript** (OMP `mnemopi` `memory_recall` entry): auditability and
  a stable prompt cache. Any LC push variant should do the same.
- **Taint and citation counters carry over cheaply.** Codex marks a thread `memory_mode="polluted"` when
  web/tool search entered it and excludes it from extraction; it asks the model for citations and counts
  usage per extracted row.
- **No vendor harness is a validated baseline.** Memory is off by default or unevaluated everywhere;
  Claude Code auto memory is on with no published eval and practitioner reports of obsolete content
  (HN 48777419, `references/session-retrieval-and-harnesses.md` Part C).

## 4. Memory systems

All rows `[SRC]`+`[PAPER]` unless noted. "LLM calls per write" excludes embeddings.

| System | Write path | LLM calls / write | Stored unit | Retrieval | Update / conflict | Link to raw source | Evidence quality |
|---|---|---|---|---|---|---|---|
| MemGPT paper / Letta V1 | the agent itself via tools; eviction automatic | 0 extra per edit (an edit is an agent step); 1 summary call per eviction | core blocks (labelled text, char limit), archival passages, raw messages | archival vector; recall hybrid RRF k=60, 0.5/0.5 | agent rewrites block; checkpoints / git keep history | recall **is** the raw log; blocks and archival have no pointer | DMR 32.1→92.5% GPT-4 `[PAPER]`, but the baseline was recursive summaries; full conversation scores 94.4 (`references/benchmarks-and-papers.md` §2.4) |
| Letta Code (current) | git markdown memory files; reflection subagent | 1 full agent run per compaction event | markdown blocks + `system/` | same | prompt rule "latest evidence wins" | commit-level: lists transcript files reviewed; no per-claim pointer | no published eval; its reflection prompt tells the agent to **drop exact errors, line numbers, temporary paths** — exactly the evidence EXP-001 needs `[SRC]` (`references/memory-systems.md` §3.1) |
| A-Mem | every input becomes a note; LLM decides "evolution" | 2 (analyze + evolve) | note + keywords/tags/context/links | top-k Chroma (`[PAPER]`); repro code BM25+cosine α=0.5 | LLM `strengthen` / `update_neighbor` **overwrites** neighbours; no history | none on derived fields | gains over full history only on Temporal/Multi-Hop; full history wins Single-Hop and Adversarial with GPT-4o; **adversarial column was scored against the wrong reference** (authors' commit `b31a1dd`); targeting bug wrote to the wrong notes |
| Mem0 (paper/≤v2 → v3) | LLM extraction, then LLM ADD/UPDATE/DELETE/NOOP → **v3: single ADD-only call** | 2 vector (+3 graph) → v3: 1 (`[SRC]`) | short NL "facts"; graph triples | vector top-k; graph entity sim + BM25 rerank → v3 semantic+BM25+entity boost, floor 0.1 | v2 overwrote/deleted (history table keeps text); v3 accumulates, change lives in fact text | **none**: no source-message id | LoCoMo J: full context 72.90 > Mem0g 68.44 > Mem0 66.88; own conclusion is cost/latency win, not accuracy; vendor 2026 numbers (LoCoMo 92.5) are platform-only `[CLAIM]` |
| Zep / Graphiti | LLM extraction per episode, LLM dedup + contradiction, timestamps, summaries | ≥ 3 per episode (+1 small call per non-exact edge) | raw episodes + entity nodes + bi-temporal fact edges (`episodes` support list) | BM25+cosine RRF (k=1), MMR, node distance, cross-encoder | contradiction sets `invalid_at`/`expired_at` (soft), nothing deleted; default search does **not** filter expired | **best in class**: each fact lists supporting episode IDs; `remove_episode` rebuilds support and deletes unsupported edges | LongMemEval_S gpt-4o 60.2→71.2 (+18.5% rel.) at 115k→1.6k tokens; loses single-session-assistant (94.6→80.4); +38.4% temporal; silent no-op when dates missing `[SRC]` |
| HippoRAG 1/2 | offline LLM OpenIE per passage | 1 per passage | KG (phrase/passage/synonymy) + passage nodes | query→triple match, LLM fact filter, Personalized PageRank (damping 0.5) | none (static corpus) | passage nodes are raw text | HippoRAG 1 *below* dense retriever on simple QA (NQ 55.3 vs 61.9); authors state structure-augmented RAG degrades basic factual recall; passage nodes staying first-class is why it still works |
| Generative Agents / MemoryBank (ranking-only) | every perception stored; importance rating 1 call | 1 importance call per observation (+reflection) | NL observation + recency; turns + summaries | min-max recency+importance+relevance → cosine; MemoryBank FAISS | none; decay affects ranking (0.995/hour) or retention `R=e^{−t/S}` | MemoryBank turns are raw; reflections cite indices | believability TrueSkill only; MemoryBank forgetting curve has no ablation; "exploratory and highly simplified" |

Procedural memory is a different value granularity. ExpeL, AWM, ReasoningBank and SWE-Exp all gain from
**abstracted** strategies, and both SWE-Exp and ReasoningBank peak at k = 1 (`references/benchmarks-and-papers.md`
§3). LC's exact-action Experience is the "raw replay" end, whose transfer is unmeasured (audit §2).

**Lessons for LC** (`references/memory-systems.md` §5.3):

- L1 derived text is an **index key**, raw evidence is the **value**. LongMemEval: fact-augmented keys
  +9.4% recall@k / +5.4% accuracy; fact-only keys are *worse* than raw.
- L2 every derived claim records a **support set**; revoke a source, recompute support, withdraw only
  claims that lost all support (Graphiti `episodes`).
- L3 append-only with valid-time + transaction-time; never an LLM-chosen in-place UPDATE/DELETE. Mem0
  itself removed them and reports a gain (`[CLAIM]`); Mem0g's paper described soft invalidation while
  the code hard-deleted.
- L4 contradiction *nomination* may be model-assisted; *application* must be deterministic, dated and
  reviewable. Undated conflicts must surface as `conflict/unknown`, not silently pass (Graphiti gap).
- L5 show the model only identifiers it was given and validate every returned id; count failures
  (A-Mem `invalid_link`, Graphiti range checks, Mem0 integer index mapping).
- L6 if a semantic lane is added, fuse with RRF (no calibration needed): Letta k=60, Graphiti k=1, plus
  a deterministic entity channel (spaCy in Mem0 v3, MinHash/exact dedup in Graphiti).
- L7 background consolidation pays only when queries are predictable (sleep-time compute: SWE-Features
  case reverses at high test-time budget); the maintainer pass stays off by default.

**Anti-lessons** (do not adopt): LLM-chosen destructive update; LLM rewriting neighbours; recursive
summaries as stored truth; agent-edited free-text core memory as authority; importance/retrieval counts
as authority; per-turn automatic injection; self-verification as the promotion gate (Reflexion MBPP
16.3% false-positive tests); vendor headline numbers; a KG as the first step (index cost > 600k tokens
vs 26k raw as Mem0 measured Zep).

## 5. Raw session history retrieval tools

`[SRC]` (`references/session-retrieval-and-harnesses.md` §A1–A3).

| Dimension | cass | episodic-memory | sessions |
|---|---|---|---|
| Index unit | one **message**; tool calls flattened, tool results separate `role=tool` (comment: 30–40% of Claude entries) | one **exchange** (user msg + assistant msgs); **tool results dropped** (parser TODO) | `message_fts` per message + `session_fts` (headline, commands, paths, context, thinking); tool results **not** per message |
| Lexical engine | BM25 (Quill/Tantivy-derived) with prefix n-grams; CJK opt-in multilingual MiniLM | SQL `LIKE` AND per token; no BM25 | FTS5 `bm25()` porter+unicode61; separate CJK 2-char lane |
| Dense | optional local MiniLM (384d), FSVI scan, RRF k=60 default hybrid | default bge-small-en-v1.5 q8; vector-first then text, **no fusion** | optional nomic/e5; one vector per session, cosine floor 0.45, RRF k=60 |
| Locator | `source_path`+`line_number`+`conversation_id`; `cass view -C 3` | `archive_path`+`line_start`/`line_end`; MCP `read` page | `file_path`+`msg_index`; digest and paged read |
| Triggering | on demand (AGENTS.md blurb + SKILL.md) | SessionStart sync + skill that says you MUST call it | on demand MCP + skills; opt-in SessionStart primer |
| Distillation | none in core (`cass pack` deterministic) | per-conversation summaries, **display-only, never searched**; synthesis at read time by Haiku subagent | none; deterministic correction mining, human-approved, always-on capped 20 entries / 2,000 chars |
| Eval discipline | 5 single-token qrels (regression/privacy gate, not relevance) | CHANGELOG 47→53% R@1 on a 17k-exchange set, data not public `[CLAIM]` | frozen ~14-session fixture; recall@5 ≥ 0.9, MRR ≥ 0.7, negatives abstain 100%; grows only from logged misses |
| Evidence of task benefit | none | none | none |

**Part C verdict** — the claim "searching raw logs beats distilled memory" (`references/session-retrieval-and-harnesses.md` §C):
supported for evidence-grounded chat QA by controlled ablations (verbatim chunks +15.9 / +22.0 over extracted
artifacts, 2601.00821; raw-RAG first in 6/7 settings, 2610.30755; memory beat two-round RAG in 9/99 settings,
2610.34073 `[CLAIM]` for the per-table numbers); **not shown** for coding-agent task success (no controlled
study; the only coding-domain report, theahura, is negative and unpublished); **contradicted for action-level
use** — atomic distilled rules win when the agent must apply a rule the query never mentions (2611.22179).
Likely split `[INFERENCE]`: raw retrieval for "what happened / which number / which session"; distilled rules
for "what should I always do".

Our own measurement [EXP-001] (`[EXP-001]`, `experiments/EXP-001-session-log-retrieval.md`, as revised in R4) settles part of the LC-side
half offline. On TB2, raw-log BM25 (code-aware tokenizer) puts the right session first for 85–90% of
error-line queries vs 13–28% for current `recall` (five draws of N = 40) and does not differ on agent-note
queries (MRR +0.033 [−0.033, +0.106]). On the large OMP corpus it **loses** on topic (goal) queries (MRR 0.418
vs 0.983), so raw retrieval complements curated fields and does not replace them. Stated threats: real-data
queries are words sampled from the evidence line (known-item retrieval), so the lexical advantage is partly
an artefact of construction; and the first TB2 run was inflated by runtime deadline numbers in every error
query (EXP-001 §2.1 C1, superseded).

## 6. Benchmarks

`[PAPER]` (`references/benchmarks-and-papers.md` §2). Numbers are as reported.

| Benchmark | What it measures | Findings that bear on LC | Data-quality caveats |
|---|---|---|---|
| **LongMemEval** (ICLR 2025) | 5 abilities (IE, MR, KU, TR, ABS), 500 questions, S ≈115k / M ≈1.5M tokens | Best-controlled design study available. **Value**: round > session; summary or fact *values* lower QA by information loss; fact values help multi-session. **Key**: K=V+fact (document expansion) beats K=V and beats K=fact alone (recall@5 0.582→0.644; session 0.706→0.732); summary-as-key is worse. **KU**: retrieving only the updated fact counts as a strict-metric failure. **Time**: expansion +6.8–11.3% recall **only with a strong extractor**; weak extractor invents ranges and prunes evidence. **Reading** moves accuracy up to ~10 points at perfect recall | synthetic self-chat with indirect disclosure; filler topically unrelated (BEAM criticism); ABS only 30 items; cleaned release post-dates paper numbers; judge is GPT-4o with type-specific leniency; Fig. 5 exact values unresolved |
| **LoCoMo** (ACL 2024) | 5 QA categories over long human–human chat | Summaries reach high evidence recall but do **not** raise QA; observations beat raw dialog at small k, gain falls with k; long context collapses on adversarial (F1 2.1). Full context 72.90 J beats Mem0g 68.44 / Mem0 66.88 | only 10 of 50 conversations released (CC BY-NC); ~26k tokens fits in context; integer category IDs ≠ paper order (1 multi-hop, 2 temporal, 3 open-domain, 4 single-hop, 5 adversarial); cat-5 is 2-way multiple choice with no ground truth in 444/446 items; claimed speaker/caption errors `[CLAIM]` |
| **BEAM / LIGHT** (ICLR 2026) | 10 abilities at 128K–10M tokens, 100 conversations, human-validated nugget probes | Pattern "condensed key, raw value + small scratchpad" works; **K=15 optimum, K=20 degrades**; sparse beats dense ≤1M, dense wins at 10M; **contradiction resolution ≈0 for every method/model/length**; temporal ≤0.28; abstraction gains sit on low absolute scores; **rich memory lowers abstention** (100K: RAG .650 vs LIGHT .475 Qwen) | 100% synthetic, plan-driven probes; 10 conversations at 10M; Gemini at 10M is a counterexample (LIGHT < RAG); relative-gain headlines inflated by low baselines |
| **MemoryAgentBench** (ICLR 2026) | incremental chunk ingestion, 4 competencies incl. selective forgetting | **BM25 RAG is a strong baseline** (AR 60.5, ahead of Mem0 32.6 / Zep 37.5 / MemGPT 34.3; HippoRAG-v2 65.1); every method fails multi-hop selective forgetting (≤28%); smaller chunks help AR, hurt LRU | products run at 4096-token chunks vs RAG 512 on AR (confound); single runs `[UNVERIFIED]` |
| **MemoryCode** (ACL 2025) | accumulate coding conventions over up to 100 sessions, then apply all current ones | Full history falls to 0.30 (GPT-4o); even an oracle "instructions only" chain declines → **the bottleneck is composing many rules, not finding them**; RAG did not help | synthetic mentor–mentee templates; single-fact conventions |
| **DMR** (via MemGPT/Zep) | 500 short conversations, 1 QA each | full conversation 94.4–98.0% ≈ Zep 94.8/98.2 > MemGPT 93.4; recursive summaries 78.6/88.0. The MemGPT gain was over summaries, not over raw | ~60 messages per conversation, single-turn fact lookups; Zep itself calls it inadequate |

**Why none of these measures coding-agent tool-output memory.** Four reasons, each from the notes:

1. **No tool output is in any history.** Histories are chat turns, personas, plans or template instructions;
   no diffs, build logs or command output (`references/benchmarks-and-papers.md` §5.5 pitfall 2;
   `references/memory-systems.md` §6 item 10).
2. **The evidence unit and the question differ.** These benchmarks ask "which fact did the user state";
   LC needs "which command produced this error, in which thread, and what fixed it" — a locator question
   over a different record type (EXP-001).
3. **No workspace state.** No benchmark has a file tree that changes under the agent, so staleness,
   supersession by commit and "does the cited line still exist" are unmeasured (LongMemEval KU is
   conversational update, not code drift).
4. **Lexical advantage is domain-dependent.** Dense beats BM25 on LongMemEval; BM25 beats dense RAG on
   MemoryAgentBench; [EXP-001] finds embedding worse than BM25 on code/error/note queries and better only on
   paraphrase and cross-lingual queries. A chat benchmark cannot decide this for LC.

**Therefore LC builds its own corpus.** EXP-001 is the first cut; the design it must grow into
(combining `references/benchmarks-and-papers.md` §5.5 with [EXP-001]):

| Stratum | Query construction | Label | Metric |
|---|---|---|---|
| Tool-result detail | words sampled from an error line / command / measured value | evidence line's `{thread, seq}` | R@1, R@5, MRR |
| Agent-note query | words sampled from a note | note's `{thread, seq}` | MRR (EXP-001 R4: raw vs `recall` +0.033 [−0.033, +0.106], no difference) |
| Aggregate / multi-thread | "what have we tried about X" | all supporting threads | recall-all@k, session-hit vs unit-hit separately |
| Knowledge update | decision later reversed | both newest and superseded unit | update-pair coverage; newest-at-rank-1 |
| Unanswerable | false premise, no matching row | none | **false-recall rate**, AUROC of top score |
| Paraphrase / CJK→EN | rewording of a known evidence line | `{thread, seq}` | hit@8 (hybrid RRF: 0.333 vs 0.167 in EXP-001) |
| Stale citation | cited file changed after the note | stale flag correctness | precision/recall of stale marking |

Controls fixed by EXP-001 and to be kept: known-item construction must be declared as a threat; runtime
bookkeeping (deadline reports) must be stripped before mining queries, or it fingerprints them (EXP-001 R4);
one query draw is not enough to order methods (MRR moved by up to 0.18 between draws); the
score-coverage threshold must be calibrated on a dev split, never on the test queries, and reported per
corpus (raw FalseHit at τ = 0.8: synth 0.667 → 0.450, tb2 1.000 → 0.450, omp 1.000 → 0.775; positives
answered 0.86–0.98); a global newest-first reorder fixes current-value questions (latest@1 0.44 → 1.00) and
damages every other type (CODE MRR 0.874 → 0.817, tb2 NOTE 0.937 → 0.837, lower in 5 of 5 tb2 draws), so
supersession needs query intent; the agent-driven ladder (recall → `read_thread` pages) must be an arm, since
it found error evidence only 0.20 (tb2) and 0.15 (omp) of the time vs 0.95 and 0.70 for one raw-log call.

## 7. Cross-system synthesis

Decision vocabulary: **adopt** (mechanism is supported and fits LC), **adapt** (idea supported, form must
change for LC's evidence/authority model), **reject** (evidence or safety forbids), **test** (plausible,
evidence insufficient, run offline first).

| # | Problem | Best external evidence | LC decision | Where designed |
|---|---|---|---|---|
| 1 | Curated fields cannot reach tool-result evidence | [EXP-001] tb2 error queries R@1 0.85–0.90 vs 0.13–0.28 (five draws, R4); LongMemEval K=V+fact; Zep single-session-assistant −9/−18% | **Adopt**: raw message as indexed value, shown with its tool call and result; notes as key expansion | [05](05-memory-architecture.md) §5 |
| 2 | False hits when nothing is relevant | [EXP-001] `recall` FalseHit 1.000 on tb2/omp, 0.183 on synth; raw without threshold 1.000/1.000/0.667; τ = 0.8 → 0.450/0.775/0.450; BEAM LIGHT abstention drop; LoCoMo adversarial 2.1 F1 | **Adopt** a calibrated threshold plus a second signal; measure false-recall as a first-class metric; lexical coverage never licenses a push | [05](05-memory-architecture.md) §5.4 |
| 3 | Superseded facts and decisions | LongMemEval KU; MemoryAgentBench FC-MH ≤28%; BEAM contradiction ≈0; [EXP-001] newest-first latest@1 0.44→1.00 but MRR loss on every other type | **Adapt**: supersession only for current-value intent; otherwise show timestamps and keep superseded units visible and labelled | [05](05-memory-architecture.md) §6 |
| 4 | Temporal queries | LongMemEval +6.8–11.3% only with a strong extractor; weak extractor prunes wrongly | **Test**: deterministic relative-date parser that may abstain; measure false-positive range rate | 05, roadmap |
| 5 | Memory never consulted at the moment of need | audit: 0 runtime triggers, 17/254 untargeted recall calls; Horon P1; theahura negative report `[CLAIM]` | **Test**: event-triggered bounded Soft Guidance push. Gating by repetition would almost never fire (EXP-003), so the trigger is the error event, de-duplicated by failure class ([06](06-attention-architecture.md) §5.4) | [04](04-target-architecture.md) §4, EXP-008, EXP-002 |
| 6 | Repeated failure undetected | audit: no detector; ReasoningBank failures help only distilled; ExpeL reflections hurt | **Tested** offline (EXP-003): within a session, identical failing repeats are rare in LC TB2 runs (0/90 failed trials reach three); the monitor is not built. Cross-session recurrence (P2) remains unmeasured | [10](10-metacognition.md), [EXP-003](experiments/EXP-003-repeated-failure-monitor.md) |
| 7 | Lesson should change behaviour, not just text | Horon probes G/H/J (self-authorization); audit: Experience unused | **Reject** agent-authored blocking guards; **adopt** the three tiers with host-only policy | 08 (executable memory), 04 |
| 8 | Derived memory as truth | DMR summaries 78.6 vs raw 94.4; Mem0 66.88 vs full 72.90; A-Mem overwrite bug | **Adopt**: derived text indexes and navigates, never replaces raw | [05](05-memory-architecture.md) |
| 9 | One LLM extractor call per write | Mem0 v3 1 call, ≥3 Graphiti; vendor gain after removing UPDATE/DELETE `[CLAIM]`; unsupported-claim rate untested | **Reject** as default; **test** a candidate-only extractor with validation | 05, [15](15-implementation-roadmap.md) |
| 10 | Graph / KG memory | HippoRAG1 below dense on simple QA; GraphRAG 49.6 AR; Mem0g ≈ Mem0; 600k-token index cost | **Reject** as a first step; deterministic path/symbol/commit channel instead | [05](05-memory-architecture.md) |
| 11 | Experience transfer granularity | SWE-Exp 35.4→42.0, ReasoningBank k=1 best, AWM +51.1%; ExpeL ALFWorld raw 55 vs insights 50 | **Adapt**: abstracted strategy candidate + verified procedure; inject k=1 | 08, 15 learning track |
| 12 | Lexical vs dense | LongMemEval dense>BM25; MemoryAgentBench BM25 best; [EXP-001] BM25>embedding on code, hybrid helps XLING only | **Adopt** lexical first, embedding optional and lane-scoped; never fuse as truth | [05](05-memory-architecture.md) §5 |
| 13 | Compaction destroys evidence | OMP `pruneToolOutputs` rewrites journal; Codex/OpenCode keep originals | **Adopt**: originals stay addressable after compaction; no journal rewrite | [05](05-memory-architecture.md) |
| 14 | Push bloat and cost | Horon 900 B/node, no per-turn cap, 150–200 ms/event + up to 20 s judge; BEAM K=15 optimum | **Adapt**: global per-turn byte budget, dedup, no model call in the hot path | [04](04-target-architecture.md) §4 |
| 15 | Derived claim freshness and multi-source support | Graphiti `episodes` + `remove_episode`; LC blob-based stale is one-hop only | **Adapt**: support sets over locators; withdraw only when support is empty | [05](05-memory-architecture.md) §6, ADR-0023 |
| 16 | Accumulated conventions vs fragments | MemoryCode: composition is the bottleneck, RAG does not help | **Adapt**: consolidate into one current compact rule set, not many recalled fragments | 05, 08 |

Global constraints that follow from the synthesis, not from any single source:

- **No second agent loop, permission system or memory DB.** Every external system that adds one
  (Horon's hook process, Letta's sleep agent, Mem0's store, Zep's graph) pays for it in latency, cost,
  index size or authority ambiguity, and none has outcome evidence.
- **The model proposes; the Framework or host decides.** This is the only structural answer to probes
  G/H/J and to A-Mem's overwrite and Mem0's self-deletion failures.
- **Cost is the only consistently demonstrated win** of memory systems over raw history (Mem0: −91% p95
  latency, >90% tokens). LC should claim the same and not claim accuracy it has not measured.

## 8. Open questions, unverified items, and contradictions

**Unverified, carried over (do not cite as fact).** Horon: any outcome benefit, Jev accuracy/price,
Codex/Antigravity deny paths, AISoulKeeper rule sync, Claude-Code fail-open `[INFERENCE]`
(`references/horon.md` §4). Memory systems: Mem0 v3 platform numbers, Zep's 75.14/80, Letta's 74.0 harness,
whether A-Mem's NeurIPS numbers postdate the fixes, whether `remove_episode` restores invalidated edges,
paper-only systems (Generative Agents, Voyager, Reflexion, ExpeL, AWM)
(`references/memory-systems.md` §6). Harnesses: cass CJK tokenizer, episodic-memory's 17k-exchange set,
`sessions` identity, OMP runtime vs npm tree, Claude Code internals, OpenCode release flags
(`references/session-retrieval-and-harnesses.md`). Benchmarks: AWM venue, SWE-Exp leakage rule,
SWE-Bench-CL results, LongMemEval Fig. 5/14, LongMemEval-V2, MemoryAgentBench repetitions
(`references/benchmarks-and-papers.md` §6).

**Contradictions and discrepancies found between sources.**

| # | Discrepancy | Resolution |
|---|---|---|
| C1 | Audit 02 §7 first stated EXP-001 "false-hit rate 1.00" for `recall`; synthetic no-answer queries give 0.183 | Both are measured, on different corpora: 1.000 on tb2 and omp, 0.183 on synth. Audit 02 §7 now states all three; quote per corpus |
| C2 | Mem0 README's "old" LoCoMo 71.4 vs its paper's 66.88 (vector) and 68.44 (graph) | Vendor harness change; paper value is the citable one (`references/memory-systems.md` §3.3) |
| C3 | Zep blog subtitle claims 24% over Mem0 while the corrected body says ~10%; an earlier version mis-computed its own score | Blog-internal; the accepted correction is 75.14 ± 0.17 (`references/memory-systems.md` §1.3, `references/benchmarks-and-papers.md` §2.4) |
| C4 | SWE-Exp ablation reports 37.8 at experiences=0; §6.2 says 37.2 | Paper-internal inconsistency, noted by the note itself (`references/benchmarks-and-papers.md` §3) |
| C5 | Horon README says opening A "hands over" B automatically; code returns a *suggestion list*, and `when_to_read` is a pull index that no hook reads | Doc-vs-code; the note's reading is authoritative (`references/horon.md` §2.4–2.5) |
| C6 | Horon `seed_transitions.py` documents surprise-based weights (`−log2 P'`, 4.3–6.2); current code applies a 0.8-step, decayed co-read weight | Stale docstring; mechanism is the co-read weight (`references/horon.md` §2.5) |
| C7 | LoCoMo venue listed `[UNVERIFIED]` (ACL 2024) in one note, confirmed from the PDF header in another | Resolved: ACL 2024 (`references/benchmarks-and-papers.md` §1) |
| C8 | Reflexion venue (NeurIPS 2023) unconfirmed in both notes | Leave `[UNVERIFIED]` (`references/memory-systems.md` §6 item 8) |
| C9 | "Structure hurts simple QA" (HippoRAG 1 below NV-Embed-v2) vs MemoryAgentBench showing HippoRAG-v2 AR 65.1 > BM25 60.5 | Not a contradiction: different systems, datasets and chunk sizes. Treat as contingent; do not generalize |
| C10 | Lexical vs dense is decided oppositely by LongMemEval (dense) and MemoryAgentBench (BM25), and [EXP-001] splits by query class on LC data | Evidence is domain- and query-dependent, so LC must measure its own; this is the reason for decision 12 above |

**Questions this note leaves to the owning documents.**

1. Does the raw-unit lane replace `recall`, or widen its candidate set (LongMemEval's "session as a second,
   coarser hit")? [05](05-memory-architecture.md).
2. What is the trigger proposal format a model may write, and which runtime facts may it name
   (tool name, error class, path pattern, failed check ID)? [04](04-target-architecture.md) §4.
3. Does a Hard Policy proposal need one-use consumption bound to the call digest, and who revokes it?
   08, 11 (governance).
4. Is the semantic lane ever built, and if so is it lane-scoped (CJK/paraphrase) or a second ranker on
   all queries? [05](05-memory-architecture.md) §5.
5. Resolved: EXP-001 §7.6 reports abstention per corpus, and §7.2–7.4 report each query class per corpus
   ([experiments/EXP-001](experiments/EXP-001-session-log-retrieval.md)).

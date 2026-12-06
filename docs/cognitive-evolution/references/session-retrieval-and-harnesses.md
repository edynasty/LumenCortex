# Session retrieval tools and harness memory mechanisms

Reference note for the Cognitive Evolution program. Research input, not a design decision.
Author: SessionHarnessResearch (subagent). Research date: 2026-12-01.
Clones live under `/tmp/lc-cogevo-research/SessionHarnessResearch/`. File references are `repo:path:line` at the SHA in §0.
Markers: `[INFERENCE]` = my reasoning, not seen in source/docs. `[UNVERIFIED]` = claimed somewhere, not checked against source or data.
No model or API call was made. No agent product was run.

## 0. Scope and sources

| # | Name | URL | Version / SHA | License | How verified |
|---|---|---|---|---|---|
| A1 | cass (coding_agent_session_search) | https://github.com/Dicklesworthstone/coding_agent_session_search | `aa81b5ba335f8b3732b28a6897cec1964f9cba4a` (2026-12-01), crate 0.11.0 | MIT + "OpenAI/Anthropic Rider" (custom; read before reuse) | Source + README + tests read |
| A1' | franken_agent_detection (cass connectors) | https://github.com/Dicklesworthstone/franken_agent_detection | `a0dd013a8c1e374d6a80949637e5e51cbb45550b` (rev pinned in cass `Cargo.toml:179`) | see repo | Claude/Codex parsers read |
| A1'' | frankensearch (cass index engine) | https://github.com/Dicklesworthstone/frankensearch | rev `d3d58a9f…` pinned in cass `Cargo.toml:167` | — | **Not cloned**; tokenizer claims come from the cass README only |
| A1''' | cass_memory_system (`cm`, the distilled layer on top of cass) | https://github.com/Dicklesworthstone/cass_memory_system | `2f1a4ff6de3fe0f154a9b0a9f2d47b8adbe0e6b7` | MIT + Rider | README only |
| A2 | episodic-memory | https://github.com/obra/episodic-memory | `a432bcbfa6ee38023d71e8f9bd5d23fa14454f19` (2026-11-22), v1.6.0 | MIT | Source + README + CHANGELOG |
| A3 | sessions | https://github.com/nicknisi/sessions | `81120bb2347b383c03df5eb64fd10bdf4a33c066` (2026-11-30), v1.34.1 | MIT | Source + README + docs/EVAL.md |
| B1 | Oh My Pi (omp) | https://github.com/can1357/oh-my-pi | `95575be8240a3903de1eb0e710924faf4b01d908` + local install (see §B1) | MIT | Source + local install layout (no contents read) |
| B2 | Claude Code | https://code.claude.com/docs/en/ (memory, context-window, sessions, sub-agents, hooks) | docs fetched 2026-12-01 | proprietary | Official docs only; internals `[UNVERIFIED]` |
| B3 | OpenAI Codex CLI | https://github.com/openai/codex | `494c43b0c53d946a7e9ea7226116413fa5b74af5` | Apache-2.0 | Source |
| B4 | OpenCode | https://github.com/sst/opencode | `e2ffc9ea76f246f289aa5ace73da99d6e28d86bf` | MIT | Source |
| C* | Papers, blogs, HN, X posts | listed in §C | — | — | arXiv API metadata + abstract; blog/HN/X pages read |

Candidates for "sessions" (A3). The search turned up many tools named like it. `nicknisi/sessions` is the only one whose repo is literally named `sessions` and that is about agent session search and recall. Other tools in the same space, **not evaluated**: `ahundt/ai-session-search` (aise), `benvenker/agent-session-search`, `AndySze/session-seek`, `skaji/llm-session-search`, `materkey/ccfullsearch`, `laurynas-pliuskys/agent-recall` (Tantivy/BM25), Memex (HN 49754772), `sessiongrep` (brain.co), `vladar107/claudescope`, `ctxrs/ctx` (HN 48763462). Confidence that A3 is the intended project: medium.

---

## Part A — Retrieval tools over raw session history

### A-summary: comparison

| Dimension | cass (A1) | episodic-memory (A2) | sessions (A3) |
|---|---|---|---|
| Language / store | Rust; frankensqlite (pure-Rust SQLite) as the source of truth, frankensearch "Quill" BM25 index derived from it | TS/Node; better-sqlite3 + `sqlite-vec` | TS/Bun; SQLite + FTS5 at `~/.cache/sessions/index.db` |
| Harnesses | 34 connectors (Claude Code, Codex, Cursor, Gemini, OpenCode, OMP, Pi, Aider, …) | Claude Code, Codex, Cursor, opencode, OMP | Claude Code, Codex, Pi, OpenCode |
| Index unit | **One message** per lexical document; tool calls and tool results are their own messages | **One exchange** = a user message plus every assistant message up to the next user message | **One message** (`message_fts`) plus **one session row** (`session_fts`: headline, commands, paths, context, thinking) |
| User / assistant text | yes / yes | yes / yes | yes / yes |
| Tool calls | yes, flattened as `[Tool: name - desc]`. Codex adds the full arguments | tool names only, in a `tool_calls` table and appended to the embedded text; input is stored | per session only (`commands`, `paths` columns); not per message |
| Tool results | yes, as `role=tool` messages | **no**: the parser has a TODO and drops them (`src/parser.ts:306-313`) | **no** (user lines without text are skipped, `src/parser.ts:704`) |
| Thinking | Claude: no (`flatten_content` keeps text and tool_use only); per connector elsewhere | no (thinking *metadata* columns only) | yes, as a session-level column weighted 0.5 (`src/extract-thinking.ts`, `MAX_THINKING_LEN=20_000`) |
| Lexical engine | BM25 (Quill/Tantivy-derived) with edge n-gram prefixes (2–20 chars) over titles and the first 4 KiB of each message | SQL `LIKE '%term%'`, one AND clause per whitespace token; no BM25 | FTS5 `bm25()` with `porter unicode61`; query terms OR-ed |
| Dense engine | optional: MiniLM-L6-v2 (384d) or multilingual MiniLM-L12, local; FSVI exact scan; optional HNSW | default: `Xenova/bge-small-en-v1.5` q8 (384d), mean pooling; sqlite-vec | optional: Ollama `nomic-embed-text` or opt-in remote; **one vector per session**, ≤2000 chars |
| Fusion | RRF, K=60 (hybrid is the default) | vector results first, then text results not already present (no score fusion) | RRF, K=60; cosine floor 0.45 |
| CJK | `paraphrase-multilingual-MiniLM-L12-v2` opt-in; lexical CJK segmentation `[UNVERIFIED]` (tokenizer is in frankensearch) | substring `LIKE` works on CJK; the embedder is English-only | separate bigram FTS lane (`src/cjk.ts`, `message_cjk_fts`) |
| Pointer back | `source_path` + `line_number` + `conversation_id`; `cass view <path> -n N`, `cass expand -C N` | `archive_path` + `line_start`/`line_end`; MCP `read` with `startLine`/`endLine` | `file_path` + `msg_index`; MCP `get_session_messages(offset)` |
| Agent surface | CLI "robot mode" (`--robot/--json`), a `SKILL.md`, and a paste-in AGENTS.md blurb. On demand | Plugin: SessionStart hook runs `sync --background`; skill `remembering-conversations`; Haiku subagent `search-conversations`; MCP `search`/`read`. On demand, pushed hard by the skill | MCP server (13 tools) + 7 skills. On demand; opt-in SessionStart primer hook |
| LLM summarization | none in core; `cass pack` is deterministic | yes: per-conversation summary (default Haiku); **display-only, never searched or embedded** | none (memory mining is deterministic; triage is done by a human or a skill) |
| Privacy | index-time secret redaction (13 pattern families), `cass forget`, opt-in consent for external embeddings | exclusion marker for summarizer runs, excluded projects, oversize-message skip (256 KB) | memory: secret/injection/invisible-Unicode scanning; no index-time redaction seen in `cache.ts` |
| Retrieval-quality eval | qrels regression gate: 5 single-token queries on a synthetic corpus (`tests/e2e_search_quality_gate.rs`) | CHANGELOG: R@1 47%→53% and R@10 68%→75% for the MiniLM→BGE swap on a "17,000-exchange retrieval test built from real production data"; data not public `[UNVERIFIED]` | `docs/EVAL.md`: frozen ~14-session corpus with gates recall@5 ≥ 0.9, MRR ≥ 0.7 and negatives abstaining 100%. Lexical only. Memory-mining gate: recall ≥ 0.9 on a labelled corrections set |

### A1. cass (coding_agent_session_search)

**Problem.** Sessions from many agents are scattered over formats; cass gives humans (TUI) and agents (robot CLI) one local search over all of them (`README.md:198-224`).

**Write path.**
- Discovery and parsing are done by `franken_agent_detection` connectors. Each conversation is normalized to `NormalizedConversation{agent_slug, workspace, source_path, messages[]}`.
- Claude Code: `flatten_content` keeps `text`/`input_text`/`output_text` blocks and turns `tool_use` into `[Tool: name - description|file_path]` (`fad:src/connectors/utils.rs:526-590`). `tool_result` blocks become separate `role="tool"` messages carrying `tool_use_id` and `is_error`. The code comment says these are "~30-40% of real entries per transcript" (`fad:src/connectors/claude_code.rs:803-850`). `thinking` blocks are not extracted for Claude.
- Codex: `function_call` and `custom_tool_call` → assistant `[Tool: name]\n<arguments>`. `function_call_output` → `role="tool"` (`cass:src/connectors/codex/implementation.rs:551-615`).
- The canonical store is frankensqlite with `UNIQUE(conversation_id, idx)` for messages and `UNIQUE(source_id, agent_id, external_id)` for conversations. Messages are insert-only, except for documented cases (`README.md:2955-2963`).
- Lexical document = one message: `{agent, workspace, source_path, msg_idx, created_at, title, content, conversation_id, source_id, origin_*}` (`cass:src/search/tantivy.rs:278-300`). Empty messages and short tool acknowledgements are dropped at index time (`src/search/canonicalize.rs:271-360`).
- Embeddings: a message of ≤2000 chars is one passage. Longer messages split into 510-char passages up to a cap (`canonicalize.rs:23-48`).
- Redaction runs at index time, before SQLite and the index see the text: a `RegexSet` prefilter, then targeted `replace_all` (`README.md:3698-3760`). Source files keep the raw text.

**Read path.**
- Modes are `lexical` (BM25 + prefix), `semantic`, and `hybrid` (the default). Hybrid is RRF `Σ 1/(60+rank)`, and it fails open to lexical when the model is missing (`README.md:377-395`).
- Auto-fuzzy fallback: on indexes of ≤10k docs, sparse results are retried as `*term*` (`README.md:409`).
- TUI ranking blends normalized relevance with a 14-day half-life recency score (`0.5^(age_days/14)`), weights 0.3–0.8 (`README.md:2307-2333`). **Robot (agent) search returns engine order**, with no recency blend.
- Search-time dedup key: `(source, path, conversation, line, ts, whitespace-invariant hash)`.
- Hits carry `source_path`, `line_number`, `conversation_id`, and `source_id`. The agent follows up with `cass view <path> -n 42 -C 3` (`SKILL.md:31-46`).
- `cass pack` builds a deterministic token-budgeted evidence pack with citations, freshness, and privacy metadata. Its per-hit `trust` block (`trust_tier: trusted|likely|unverified|stale|failed`) is advisory (`README.md:1182-1243`).

**Triggering.**
- Fully on demand. The agent learns of cass from a paste-in AGENTS.md blurb ("Before solving a problem from scratch, check if any agent already solved something similar", `README.md:1900-1950`) or from `SKILL.md`.
- `SKILL.md` constrains use: one scoped lexical query (`--workspace --days 7 --mode lexical --no-maintenance --limit 5 --max-tokens 2000`), then expand only a useful hit.
- Index freshness comes from read-triggered background catch-up (stale >30 min), an OS scheduler (every 15 min plus a nightly job), or watch mode (`README.md:2815-2829`).

**Lifecycle / forgetting / conflicts.**
- `cass forget` (source/workspace globs, `--older-than`) records a durable exclusion and rebuilds the derived indexes (`src/lib.rs:1715-1745`).
- The index never resolves conflicts: two contradictory sessions are both returned. The trust tier marks age-based staleness only (`stale_reason: aged_out`).

**Evidence quality.**
- The search-quality gate uses 5 qrels, each "a single distinctive token from the corpus". It asserts observed == expected and that no private text leaks (`tests/fixtures/search_quality/qrels.json`, `tests/e2e_search_quality_gate.rs:1-30`). This is a regression and privacy gate, not a relevance benchmark.
- `bakeoff.rs` sets embedder criteria: quality ≥ 0.80× MiniLM, p99 < 250 ms. No published results were found.
- Performance claims: "sub-60ms" engine query, but about 1 s one-shot CLI overhead on a ~10 GB archive (`README.md:229-234`).
- Overall: **no measured evidence that cass improves agent task outcomes.**

**Limitations seen in source.**
- Claude thinking is not indexed. Tool output is indexed, so huge logs dominate the BM25 term statistics `[INFERENCE]`.
- Robot search has no recency prior.
- The surface is very broad (≈170 search modules, doctor/fleet/swarm subsystems), so operational complexity is high.
- The lexical CJK behaviour depends on the unverified frankensearch tokenizer.

**Distilled sibling (cm, README only).** `cass_memory_system` adds an LLM-curated "diary" (working memory) and "playbook" (procedural rules). Rules carry confidence with a 90-day half-life and a 4× harmful multiplier, invert to anti-patterns after repeated harmful marks, and pass an "evidence gate" that searches cass history before acceptance (`cm:README.md:97-200`). Not verified in source.

### A2. episodic-memory (obra)

**Problem.** Semantic recall of past Claude Code / Codex / Cursor / opencode / OMP conversations: "decisions, patterns, gotchas" (`README.md:1-4`, skill).

**Write path.**
- The SessionStart hook (matcher `startup|resume|clear`) runs `episodic-memory sync --background` (`hooks/hooks.json`).
- Sync copies transcripts into a private archive (`src/sync.ts:150-165`; config dir via `getSuperpowersDir`, `src/paths.ts:176`). It then parses them into **exchanges**. A user message with text opens an exchange. Assistant text blocks accumulate, `tool_use` blocks become `tool_calls` rows, and `tool_result` content is **not** captured (`src/parser.ts:280-380`).
- Schema `exchanges(id, project, timestamp, user_message, assistant_message, archive_path, line_start, line_end, embedding, parent_uuid, is_sidechain, harness, session_id, cwd, git_branch, model, thinking_*…)` + `tool_calls(…, tool_input, tool_result, is_error)` + `vec_exchanges USING vec0(embedding FLOAT[384])` (`src/db.ts:120-180`).
- Embedded text: `"User: …\n\nAssistant: …\n\nTools: a, b"`, truncated to 2000 chars (`src/embeddings.ts:120-160`). Model `Xenova/bge-small-en-v1.5`, q8. Queries get the BGE query prefix (`embeddings.ts:1-20`).
- Summaries: per conversation, through the Claude Agent SDK (default `haiku`, fallback `sonnet`). Long conversations use hierarchical chunk-then-synthesize summaries (`src/summarizer.ts:449-450, 832-891`). The summary is written to `<archive>-summary.txt` and is **display-only**: "summary text is never embedded and never searched" (`src/sync.ts:125-131`). At most 10 summaries per sync run (`sync.ts:375`).
- Exclusion: conversations containing the summarizer's marker string are skipped (`src/constants.ts`). Excluded projects are skipped, and messages over 256 KB are dropped (README config).

**Read path.**
- MCP `search{query|[queries], mode: vector|text|both, limit ≤50, after, before, project, session_id, git_branch, include_sidechains}` (`src/mcp-server.ts:29-160`).
- Vector: `ORDER BY vec.distance + is_sidechain*0.05`, with a sidechain penalty so that main-thread exchanges win near-ties (`src/search.ts:20-30, 197-215`).
- Text: an AND of per-token `LIKE '%tok%'` over user and assistant text, ordered `is_sidechain ASC, timestamp DESC`. `both` = vector hits, then text hits not already seen (`search.ts:84-100, 229-260`). There is no BM25 and no rank fusion.
- An array of queries runs vector search per concept and ranks by average similarity (`search.ts:375-430`).
- Results show project, date, the summary sidecar, a 200-char snippet, similarity %, and the archive path with lines. MCP `read{path, startLine, endLine}` pages the raw conversation (`mcp-server.ts:179-186`).

**Triggering / prompting.**
- Skill `remembering-conversations`: "You MUST invoke this skill before saying 'I don't know,' guessing, or treating any topic as new". In Claude Code it dispatches the `search-conversations` subagent, which has `model: haiku` and the tools `search` and `read`. The subagent reads the top 2–5 results and returns a synthesis of ≤1000 words plus source pointers (`skills/remembering-conversations/SKILL.md`, `agents/search-conversations.md`).
- The skill claims "Saves 50-100x context vs. loading raw conversations" `[UNVERIFIED]`.
- So retrieval is over raw exchanges, but **what reaches the main agent is an LLM synthesis.** The distillation happens at read time, not at write time.

**Evidence.**
- CHANGELOG 1.2.0: on a "17,000-exchange retrieval test built from real production data", rank-1 accuracy rose 47%→53% and top-10 68%→75% when moving from all-MiniLM-L6-v2 to bge-small-en-v1.5. The data and harness are not in the repo `[UNVERIFIED]`.
- Opt-in live E2E scripts (`scripts/claude-e2e.js`, `codex-e2e.js`) check that the plumbing works.
- The README "Testimonial" is model-written prose ("— Claude Sonnet 4.5"). It is an anecdote, not evidence.

**Limitations seen in source.**
- Tool results are not indexed, so error strings and command output can only be found if the assistant restated them.
- The English-only embedder gives weak CJK recall `[INFERENCE]`.
- `LIKE` scans are O(N), and there is no BM25 IDF, so common tokens rank by recency only.
- Summaries cost the user's Claude quota and can stall; the README documents permission prompts and billing warnings.

### A3. sessions (nicknisi)

**Problem.** Search, resume, and "agent memory" across Claude Code, Codex, Pi, and OpenCode, plus usage reports (`README.md:13-21`).

**Write path.**
- Session rows: `cwd`, tool, first prompt, title, `files_touched`/`files_read`, `commands`, `errored`, branch, Pi fork lineage, `repo` (the main checkout behind a worktree) (`src/cache.ts:200-237`).
- `session_fts(headline, commands, paths, context_text, thinking)` and `message_fts(file_path, msg_index, role, text)`, both `tokenize='porter unicode61'` (`cache.ts:241-266`).
- CJK lane: `session_cjk_fts`/`message_cjk_fts` hold overlapping two-character sequences for text that contains Han, Kana, or Hangul. NFKC is applied first. The motivation is quoted in the source: unicode61 makes an unspaced CJK run one token, and the trigram tokenizer cannot match 2-char words (`src/cjk.ts:1-15`, `cache.ts:268-292`).
- Subagent text is folded into the parent session as non-addressable sentinel rows (`msg_index -1`) (`cache.ts:465-650`).
- Vault: on every refresh, raw transcript bytes are archived to `~/.local/share/sessions/archive/`, because Claude Code deletes transcripts after 30 days by default. The index is a disposable cache (`README.md:508-529`).
- Optional per-session embedding over title, first prompt, files, and the first few user messages, ≤2000 chars (`README.md:52-59`).

**Read path (`searchSessions`, `cache.ts:1040-1260`).**
- Terms are quoted and OR-ed.
- Session rank = `bm25(session_fts, 0,10,6,5,2,0.5)`: headline 10, commands 6, paths 5, context 2, thinking 0.5 (`cache.ts:998`).
- Message rank = `bm25(message_fts)` × `USER_HIT_BOOST=1.5` for user turns. `finalRank = sessionRank + bestMessageRank`, with ties broken by date.
- Optional semantic lane: brute-force cosine, then RRF with K=60. It abstains below cosine 0.45. The README itself shows this floor is model-specific and fails with multilingual-e5-small (`src/semantic/fuse.ts`).
- Results carry up to 3 `messageHits{index, role, snippet}`, files (≤10), commands (≤5), and a resume command.
- `grep_sessions` gives an exhaustive literal or regex match. `get_session_digest` is a bounded (~2k tokens) arc of the session: each genuine user turn plus its final reply, with middle exchanges elided. `get_session_messages(offset, limit, include_tools)` pages messages (`README.md:258-280`).
- The calling agent's own live session is excluded from search.

**Memory layer (distinct from search).**
- `mine()` deterministically selects "corrective-shaped" user turns: vocabulary list, length band, clustering by repo, scope derivation. "No LLM call enters `sessions`" (`src/memory/mine.ts:1-30`).
- Candidates must be approved by a human or the `/memory` skill (approve/reject/snooze). Scopes are repo, group, and workflow.
- `--always-on` memories are capped at 20 entries and 2,000 chars total and are served first (`README.md:323-335`).
- `get_memory_recurrence` reports VIOLATIONS: approved memories that were re-corrected after their `lastSeen` date.
- Content scanning withholds secret, injection, and invisible-Unicode text (`README.md:337-341`).
- `sessions continue` builds a ~3k-token brief: digest, whether the work landed (git commits within the window), what changed since (git), and standing memory. It also tells the agent to re-read files that moved (`README.md:207-223`).

**Triggering.** On demand through MCP plus skills (`/recall`, `/context`, …). The SessionStart primer hook (3 recent sessions for the repo) is opt-in, because "it costs a small number of tokens on every session" (`README.md:361-373`).

**Evidence.**
- `docs/EVAL.md`: a golden fixture of ~14 sessions with "deliberately isolated vocabulary". Classes are lexical, natural-language, ranking, filter, and negative. Gates: recall@5 ≥ 0.9, MRR ≥ 0.7, negatives abstain 100%. Embeddings are explicitly not evaluated.
- Process discipline: the fixture is frozen and grows only from logged real misses; weights move only against the fixture.
- Memory-mining gate: ≥90% recall on ≥40 labelled corrections and 0 candidates from ≥40 negatives (`src/memory/recall.test.ts`).
- No end-to-end agent-outcome evaluation.

**Limitations.**
- Tool results are not indexed per message.
- There is one vector per session, built from early content, so late-session topics are invisible to the semantic lane `[INFERENCE]`.
- OR-ed terms raise recall but rank long sessions higher `[INFERENCE]`.
- The two lanes' bm25 values are uncalibrated against each other (acknowledged in `cache.ts:1131-1137`).

---

## Part B — Memory and session mechanisms in coding harnesses

### B-summary: comparison

| Dimension | Oh My Pi 19.4.0 (B1) | Claude Code (B2, docs) | Codex CLI (B3) | OpenCode v2 `dev` (B4) |
|---|---|---|---|---|
| Transcript store | Append-only JSONL tree (`id`/`parentId`) per session: `~/.omp/agent/sessions/<enc-cwd>/<ts>_<id>.jsonl`; subagent JSONL beside it | JSONL `~/.claude/projects/<project>/<session-id>.jsonl`; format "internal … changes between versions"; 30-day `cleanupPeriodDays` | Append-only JSONL "rollout" `~/.codex/sessions/YYYY/MM/DD/rollout-…jsonl`; cold files zstd-compressed | One SQLite DB, event-sourced (`session_v2`, `session_message`, `session_part`, `event`) |
| Reasoning persisted | yes (`thinking`/`redactedThinking`, signatures) | `[UNVERIFIED]` (jazzyalex measured mostly empty, signature-only text) | yes, `Reasoning{summary, encrypted_content}` | dropped from compaction tails; storage `[UNVERIFIED]` |
| Agent-facing past-session search | **yes**: `archive.search` (FTS5, user+assistant text, newest-first) plus `archive.grep/calls/messages` (native raw-JSONL scan incl. thinking, args, results). Eval-only prelude, on by default | **none documented**; the `/resume` picker filters sessions for the user | **none for the agent**. `thread/search` RPC (experimental, ripgrep fixed-string over JSONL) is user/API-facing. Memories `search` tool is substring over memory files only | **yes**: `opencode.session.search`/`read` (FTS5 bm25, porter unicode61), behind flag `sqlite_fts`, off in release builds |
| Compaction trigger | window − max(15%, 16,384), ceiling 690k; manual `/compact`; overflow; mid-turn; idle (off) | auto near the limit; `/compact [focus]`; `/autocompact N`; idle compaction; partial via `/rewind` | `min(config, 90% window)`; post-turn %; manual `/compact`; model switch | window − max(15%, 16k); overflow shrink 0.85→0.35; manual `/compact`; background precompute |
| Compaction output | structured LLM summary (Goal/Constraints/Progress/Decisions/Next/Critical) + `<files>`; or snapcompact (PNG frames), native/remote | "structured summary"; re-injects root CLAUDE.md, auto memory, plan, ≤5 recent files, skills | local LLM summary + newest user msgs ≤20k tokens; or remote-v2 encrypted item (64k retained); or token-budget reset with no summary | LLM summary with fixed headings + `keepID` tail (tool output clipped 1250 chars); or provider-native |
| Originals after compaction | kept, **except** `pruneToolOutputs` / `/shake` rewrite entry bodies | resumed session loads only the last summary plus later messages; file retention `[UNVERIFIED]` | kept (append-only; replay starts at the latest `compacted`) | kept (`seq ≥ latest compaction` read); `opencode.session.read` can read pre-compaction |
| Always-in-prompt files | `AGENTS.md`/`CLAUDE.md`/`.omp/AGENTS.md`/`RULES.md`, provider-priority shadowing, one `<repo-rules>` block; no size cap found | managed → user → project → local CLAUDE.md (+ AGENTS.md when no CLAUDE.md); `.claude/rules/` with `paths:`; target <200 lines; 4 MiB skip | `AGENTS.override.md` > `AGENTS.md`, global then root→cwd; 32 KiB budget; delivered as a user message | `AGENTS.md` (CLAUDE.md fallback per dir), global + ancestor walk + config globs/URLs; 512 KiB per file |
| Memory feature | 5 backends (`off` default, `local`, `hindsight`, `mnemopi`, `sharpshooter`) | **auto memory on by default**: `MEMORY.md` index (first 200 lines/25 KB) + topic files, written by the model | `memories` (Stable, default off): Phase 1 per-rollout LLM extraction → Phase 2 sandboxed consolidation agent → `memory_summary.md` (≤2,500 tokens injected) | `home_memory` (experimental): shared `files/memory` workspace as a reference, not loaded; daily LLM maintenance session |
| Effectiveness evidence | snapcompact SQuAD EM/F1 harness only; none for memory or archive | none published | none (unit/integration only) | none (latency bench only) |

### B1. Oh My Pi (omp)

Local install, read-only check. `~/.bun/bin/omp` is a 250 MB Bun-compiled arm64 binary. `~/.omp/agent/last-changelog-version` = 19.4.0, while the global npm tree is 18.13.3, which lacks `transcript-index.ts` `[INFERENCE: self-updated binary, stale npm tree]`. Local config: `memory.backend: "off"`. Index sizes (counts only, contents not read): `transcripts.db` 465 files / 32,390 messages; `history.db` 3,515 prompts / 1,343 recaps. Source claims below are from repo 19.4.0 at `95575be`.

**What persists.**
- Session format: a 256-byte title slot, a header (`version:3`, UUIDv7 id, cwd, `parentSession`), then typed entries: `message`, `compaction`, `branch_summary`, `reset_boundary`, `custom`, `ttsr_injection`, `session_init`, … (`docs/session.md:37-135`).
- Message roles: `user`, `developer`, `assistant`, `toolResult`, `bashExecution`, `pythonExecution`, … Tool calls are `toolCall` blocks inside assistant messages.
- Content: thinking and redacted thinking are persisted. Images are content-addressed blobs. Strings over 500k chars are truncated (`docs/session.md:150-186, 667-680`).
- Resume rebuilds the leaf from the last physical entry. `/fork` copies the file; `/branch` copies the root→leaf path; `/tree` moves the leaf inside the file (`session-manager.ts:2829-2875, 4460-4560`).

**Past-session search (an agent-facing, raw-log facility).**
- The `archive` object exists only in the eval (JS/Python) prelude and is enabled by default. Its model-facing contract says to use it "when the user refers to earlier work" (`src/prompts/tools/archive.md:1-8`).
- `archive.search`:
  - It requires every term to match a session's title, journaled recap, or message text.
  - Message text is searched through FTS5 `messages_fts(text, content='messages')` in `transcripts.db`.
  - The index covers top-level user and assistant text only: "Thinking, tool calls, tool output, and subagent transcripts are not indexed" (`src/session/transcript-index.ts:1-15, 37-57`).
  - Ranking is **not BM25**: FTS acts as a filter, and results are ordered `m.at DESC` per session (`transcript-index.ts:504-519`).
  - The index is incremental: each sync tails files by byte offset. A query waits ≤1 s for sync, then answers partially with a lag notice (`archive.ts:114-119, 222-233`).
- `archive.grep/calls/stats/messages/transcript` use a native parallel scanner over raw JSONL. Selectable `sources` are user, assistant, thinking, args, and result, with optional subagent transcripts (`src/archive/activity.ts:121-330`). This exhaustive path covers what FTS skips.
- `history.db` holds an FTS5 table of prompts (`history-storage.ts:142,199`) plus session titles and recaps.
- Internal URLs: `session://` (list and render) and `history://` (agent transcripts) have no text search.

**Compaction** (`docs/compaction.md`).
- Six triggers: manual, overflow, length-stop, post-turn threshold, mid-turn, and idle (off by default).
- Threshold = window − max(15%, 16,384), capped at 690k. Method order: `remote, snapcompact, handoff, shake, soft`.
- `keepRecentTokens` = 20,000, capped so the result lands at ≤80% of the trigger. Cut points never fall on a `toolResult`.
- **Destructive pre-pass:** `pruneToolOutputs` protects the newest 40k tool-output tokens and replaces older outputs with `[Output truncated - N tokens]`, rewriting session storage. Superseded or useless results are blanked (`compaction.md:246-272`).
- The LLM summary uses a fixed template (`packages/agent/src/compaction/prompts/compaction-summary.md`) and is stored as a `compaction` entry with `firstKeptEntryId`. Original entries are not moved ("preparation does not move, duplicate, or rewrite journal entries", `compaction.md:290-296`).
- Branch summaries (on `/tree` navigation) are off by default.

**Instruction files.**
- Providers have priorities (native `.omp` 100 … `agents-md` 10). Discovery keeps one file per directory depth and dedupes by containment. Everything is rendered as one trailing `<repo-rules>` block so the cached prefix stays shared. No size cap was found.
- `RULES.md` is sticky. Task subagents drop `AGENTS.md` but keep `RULES.md` (`docs/context-files.md`).

**Memory backends** (all off by default; `docs/memory.md`, `docs/mnemosyne-memory-backend.md`).
- `local`: a startup pipeline in two phases. Phase 1 has a model summarise changed sessions; Phase 2 consolidates into `MEMORY.md`, `memory_summary.md`, and `skills/`. Output is injected into the system-prompt append as "Memory Guidance", ≤5,000 tokens.
  - A `learn` tool appends to `learned.md`: newest first, capped at 100 entries, secret-redacted, injection-neutralised.
  - Defaults: `maxRolloutAgeDays` 30, `minRolloutIdleHours` 12.
  - `autolearn` (experimental, off) mints managed skills.
- `mnemopi`: per-bank SQLite with FTS5 (`fts_episodes`, `fts_working`, `fts_facts`) and local fastembed embeddings.
  - Recall runs automatically on the first turn into a `<memories>` block (≤5,000 tokens). It is **frozen as a `memory_recall` session entry** so resume, fork, and prompt cache stay stable. Later changes arrive as a hidden delta message.
  - Auto-retain every 4 turns. Veracity weights: stated 1.0 … tool 0.5, false 0.
  - Tools: `recall`, `retain`, `reflect`, `memory_edit` (update, forget, invalidate).
- `hindsight`: a remote memory bank.
- `sharpshooter`: three decision files (architecture, product, style), consolidated every 5 minutes, injected up to 15k tokens.
- Conflict rule (prompt text, all backends): memory is heuristic, and repo state and the user win.

**Evidence.** `packages/snapcompact/research/run.py` scores compression strategies on SQuAD v1.1 dev (EM/F1). Memory and archive have unit and regression tests only (e.g. `mnemopi/test/recall-precision-regressions.test.ts`). No outcome evaluation.

**Limitations.**
- The FTS index excludes tool output, thinking, and subagent work, and its ranking is recency only.
- Pruning and `/shake` destroy raw tool output in the journal.
- `archive` needs the eval tool.
- Memory is off by default, so it is not a baseline behaviour.

### B2. Claude Code (official docs only; internals `[UNVERIFIED]`)

**What persists.**
- Transcripts: JSONL at `~/.claude/projects/<project>/<session-id>.jsonl`. Each line is a message, a tool use or result, a model request record, or metadata. The format is "internal to Claude Code and changes between versions". Retention is 30 days via `cleanupPeriodDays` (sessions.md "Where transcripts are stored").
- Memory files are excluded from the retention sweep (memory.md "Storage location").

**Resume.**
- Entry points: `--continue`, `--resume <name|id|path>`, `/resume`, `--fork-session`.
- A resumed compacted session opens at the "Conversation compacted" row. It loads the last summary, the unsummarised messages, and everything after them; "The messages that the last compaction summarized aren't loaded again" (sessions.md "What a resumed session restores").
- The `/resume` picker has a search mode that filters sessions and accepts a PR URL (sessions.md:184-196). This is a human UI. **No agent-facing transcript search is documented.**

**Compaction** (context-window.md "What survives compaction").
- Auto-compaction runs near the limit. Users can `/compact [focus instructions]`, `/autocompact <N>`, enable idle compaction, or summarise from/up to a message via `/rewind`.
- After compaction, Claude Code re-injects: project-root CLAUDE.md and unscoped rules, auto memory, skill descriptions, the plan, a fresh git status, invoked skill bodies (≤5k tokens each, ≤25k total), and up to 5 recently read/edited files (a file over 5k tokens comes back as a path only).
- **Lost:** instructions given only in conversation, path-scoped rules and nested CLAUDE.md (until re-triggered), and hook-added context (summarised).
- `PreCompact` hook stdout becomes summary instructions, and a `SessionStart` hook with source `compact` can re-inject context (hooks.md:297-302, 842).

**Always-in-prompt files** (memory.md).
- Load order: managed policy → `~/.claude/CLAUDE.md` → project `CLAUDE.md` / `.claude/CLAUDE.md` → `CLAUDE.local.md`. Files are concatenated root→cwd, and "closer" content is read last.
- Subdirectory files load on demand. `@path` imports follow up to 4 hops. `.claude/rules/*.md` support `paths:` globs.
- AGENTS.md is read only when no CLAUDE.md exists (v2.1.277+).
- Content is delivered "as a user message after the system prompt". Guidance: <200 lines per file; files over 4 MiB are skipped; on-demand files are capped at 40k chars (200K window).

**Auto memory** (memory.md "Auto memory").
- On by default. Notes are typed `user | feedback | project | reference`, live in `~/.claude/projects/<project>/memory/`, and are shared across worktrees.
- `MEMORY.md` is an index. Its first 200 lines or 25 KB load at session start; topic files are read on demand with normal file tools. Writes over the limit return an error telling Claude to rewrite the index.
- The model decides what to save; it skips what is derivable from code or already in CLAUDE.md. A `modified` timestamp is stamped into the frontmatter.
- Subagents can have their own memory (`memory: user|project|local`), with the same 200-line injection (sub-agents.md "Enable persistent memory").
- Not loaded into subagents, except forks.

**Evidence.** None published.
- The docs state that CLAUDE.md is "context, not enforced configuration".
- Practitioner reports of harm: HN 48777419, "pulling in obsolete info that muddies the waters"; theahura (§C).

### B3. OpenAI Codex CLI (`codex-rs`)

**What persists.**
- One rollout JSONL per thread (`rollout/src/lib.rs:88-90`, `list.rs:420`). Record kinds: `session_meta`, `response_item`, `compacted`, `turn_context`, `world_state`, `event_msg`, … (`history/src/lib.rs:424-450`).
- Reasoning is persisted as `Reasoning{summary, content?, encrypted_content}` (`protocol/src/models.rs:1187-1199`).
- SQLite `threads` mirrors metadata, including `memory_mode`. Cold rollouts are zstd-compressed.

**Resume and fork** rebuild from the rollout. The newest `compacted` record's `replacement_history` becomes the model-visible history, and newer records replay (`core/src/session/rollout_reconstruction.rs:558-640`). Fork copies items, supports `before_turn_id`, and sets `forked_from_id`.

**Past-session search.**
- `thread/search` and `/stream` are `#[experimental]` app-server RPCs. They run ripgrep `--fixed-strings --ignore-case` over rollout JSONL and fall back to a line scan without rg (`rollout/src/search.rs:72-104,143`).
- Metadata filtering uses SQL `instr()` over name, title, and preview.
- No FTS and no embeddings were found. **There is no agent-facing session-search tool.** The memory read path instead points the model at `rollout_summaries/` and rollout paths, to be grepped with the shell.

**Compaction.**
- Auto limit = `min(model_auto_compact_token_limit, 90% window)`, plus a post-turn threshold percentage and a model-switch compaction. Manual `/compact`.
- Local compaction: summarisation prompt plus a "handoff" summary prefix. It retains pinned items and the newest user messages up to `COMPACT_USER_MESSAGE_MAX_TOKENS = 20_000` (`core/src/compact.rs:69, 733-830`).
- Remote v2: an encrypted server-side `Compaction` item, with a `RETAINED_MESSAGE_TOKEN_BUDGET = 64_000` (`compact_remote_v2.rs:98`).
- Token-budget reset with no summary (under development).
- Lost: unpinned tool outputs, media beyond budget, and old user turns. Pre-compaction lines stay on disk.

**AGENTS.md** (`core/src/agents_md.rs`).
- Global `~/.codex/AGENTS.override.md` or `AGENTS.md`, then project root→cwd with override files first. `project_doc_max_bytes` = 32 KiB.
- Delivered as a user message `# AGENTS.md instructions for <dir>`. A world-state diff emits "replace" or "no longer apply" notices when the files change.

**Memories** (`codex-rs/memories/*`, `ext/memories/*`). Feature `memories`: `Stage::Stable`, `default_enabled: false` (`features/src/lib.rs:1587-1592`).
- Write path. Phase 1 runs at app-server turn start for root agents only.
  - It claims ≤2 stale threads per startup (age ≤10 d, idle ≥6 h, rate-limit headroom ≥25%).
  - It reads recent rollout evidence: secrets redacted, tiers Human > Final > OtherAgent > Commentary > Context > Tool, tool rows ≤2,000 tokens.
  - The LLM extracts `{raw_memory, rollout_summary, slug}` into `stage1_outputs`.
- Write path. Phase 2 is one global job (6 h cooldown, lease). A **sandboxed consolidation agent** edits a git-baselined workspace (`MEMORY.md`, `memory_summary.md`, `skills/`, `rollout_summaries/`). It reads `phase2_workspace_diff.md` first, and treats user hand-edits and ad-hoc notes as authoritative.
- Validation is schema-only: the summary starts `v1` (v2 needs four headings and <10,000 bytes).
- Read path: `memory_summary.md` as a developer fragment (≤2,500 tokens, `ext/memories/src/lib.rs:16`). Optional `memories` tools (`search` substring, `read`, `list`, `add_ad_hoc_note`; off by default). The model is asked to cite in an `<oai-mem-citation>` block (paths + line ranges), and citations increment `usage_count`.
- Lifecycle: rows unused for >30 d are pruned. A thread whose context came from external tools (web/tool search) can be marked `memory_mode="polluted"` and excluded. `codex debug clear-memories` wipes everything.

**Evidence.** Unit and integration tests only; no effectiveness evals.

**Limitations.**
- Consolidation validity is checked structurally, not factually.
- Memory search is substring O(n).
- The remote-v2 summary is opaque.
- Only the app-server path triggers extraction `[INFERENCE]`.

### B4. OpenCode (`sst/opencode`, branch `dev`, v2 layout `packages/core`)

Note: at this commit `packages/opencode/src` and `PRUNE_MINIMUM`/`PRUNE_PROTECT` do not exist. `compaction.prune` is rejected as an unsupported legacy key (`packages/core/src/config/normalize.ts:395-396`). Older OpenCode releases differ.

**What persists.**
- Event-sourced SQLite (`$XDG_DATA_HOME/opencode/opencode.db`, chmod 0600): `session_v2`, `session_message` (`seq`), `session_part`, `event`, instruction value-delta tables, and blobs (`packages/core/src/session/sql.ts:29-235`).
- Large tool output (>2000 lines / 50 KiB) is cut at write time; the full text goes to `<data>/tool-output/` and is kept 7 days (`tool-output.ts:13-16, 49-58`).

**Resume and fork.**
- `--continue`, `--session`, `--fork`. History is reloaded on every step from the DB, so there is no in-memory conversation across processes.
- Fork copies settled rows up to a boundary and remaps `keepID`.
- Crash resume: a durable claim plus a synthetic "server restarted" message, max 10 attempts (`execution/restart.ts`).

**Past-session search (agent-facing).**
- FTS5 `session_search(title, summary, user_text, assistant_text)` with `porter unicode61 remove_diacritics 2` (`search-index.ts:196-211`). Indexed message types: user, assistant, and **compaction summaries**; tool output and reasoning are not indexed. 64 KiB per column.
- Ranking: `bm25(session_search, 3.0, 2.0, 1.5, 1.0)`, title highest (`search.ts:223`). At most 3 matches per session, ±120-char snippets.
- Tools `opencode.session.search` and `opencode.session.read`. `read` can return pre-compaction history. Both are registered only with flag `sqlite_fts`, which is on in local/dev builds and off in releases (`flag/resolve.ts`: "Any other channel … keeps flags off").

**Compaction** (`packages/core/src/session/compaction.ts`).
- Before each step: ceiling = window − max(15%, 16,000). Overflow recovery shrinks to 0.85, 0.7, 0.5, then 0.35. `/compact` is an inbox control item.
- The summary template has required headings: Objective, Requirements, Decisions, Work State, Next Move, Relevant Files ≤15, Important Context. A reply missing them gets one nudge, then fails.
- Kept tail (`keep` 15k tokens) is referenced by `metadata.keepID`. Tool output in the tail is clipped to 1,250 chars, reasoning is omitted, and media become markers.
- Background precompute runs within 60k tokens of the ceiling, only while the prompt cache is warm.
- Originals stay in `session_message`; only a committed revert deletes rows.

**Instructions.**
- `AGENTS.md`, falling back to `CLAUDE.md` per directory. Global `~/.config/opencode/AGENTS.md`, falling back to `~/.claude/CLAUDE.md`.
- Ancestor walk plus config globs/URLs. 512 KiB per-file cap.
- Mid-session discovery when a `read` or `cd` approaches an un-injected AGENTS.md. Changes are emitted as value deltas.

**Memory.** Only experimental `home_memory`.
- A shared global `files/{memory,docs,scripts}` workspace is registered as a *reference*: "nothing in it is loaded automatically" (`plugin/home-memory.ts:34-42`).
- A daily "Memory maintenance" LLM session reads up to 100 recently updated sessions. It sees user/assistant text only, cut at 4,000 chars per message and 200k total. It is instructed to add, update, and "delete what's stale or wrong".
- Conflict handling and dedup are delegated entirely to that prompt.

**Evidence.** About 50 compaction tests and search tests; a latency bench only. No quality evaluation.

---

## Part C — The claim "searching raw session logs beats distilled RAG memory"

### C1. Who makes the claim, and on what evidence

| Source | Claim (paraphrased; short quotes only) | Evidence type | What it actually shows |
|---|---|---|---|
| Jeffrey Emanuel (cass author), X, 2026-03-06, https://x.com/doodlestein/status/2029965973004947544 | Session search is "sort of like having an eidetic memory"; unsure a synthesis layer (his own `cm`) "really helps or is worth the extra complexity and inherent lossiness. I just use cass." Reply: "It's less lossy, but then you need to spend more time later synthesizing it as you use it." | **Anecdote** by the tool author | Personal preference; no measurement. He concedes the read-time synthesis cost. |
| cass Show HN, 2025-12-03, https://news.ycombinator.com/item?id=46130481 | Agents "reach into their own working notes and those of all their peer agents" | Anecdote / product launch | No measurement. |
| episodic-memory README "Testimonial" | Semantic search "preserves why" | **Model-generated testimonial** | None. Its CHANGELOG retrieval numbers compare embedders, not raw vs distilled. |
| V. Ramazaev, "Claude Is Bad at Searching Its Own Memory", 2026-07-08, https://vramazaev.substack.com/p/claude-is-bad-at-searching-its-own | Raw file search over JSONL was worst; an indexed MCP interface (claudescope) was ~2.8× faster and ~2.3× cheaper at the median, and more accurate | **Measured, small**: 41 questions from 3 weeks of one user's history, 3 runs per arm, 492 runs, blind LLM judge | Compares **raw grep vs an indexed interface over the same raw logs**, not raw vs distilled. Aggregate questions: raw 63% vs MCP 90%. Multi-session: 65% vs 75%. MCP 88% vs Skill+CLI 87%. Hybrid arm used MCP alone in 72% of runs. Single user, author-built tool. |
| theahura, "Agentics: Memorizing Session Transcripts Isn't Useful", 2026-07-02, https://12gramsofcarbon.com/p/agentics-memorizing-session-transcripts; HN 48776232 (180 points) | **Counter-claim**: "zero performance benefit on SWE tasks when agents have search access to their previous transcript sessions, provided they have access to other forms of context". Automated memory updates: "We accept less than 20%" | **Anecdote / internal, unpublished** ("many months of testing") | No numbers, no protocol. Key conditional: the team already distils into commits, PR text, and docs. HN commenters report Claude Code auto-memory "pulling in obsolete info" (HN 48777419). |
| Jack Klimov, "When Not to Use RAG: Log Your Misses First", 2026-10-19, https://jack.direct/blog/when-not-to-use-rag-log-your-misses-first | Keep FTS5 (trigram) over notes and transcripts; add embeddings only after logging misses | **Measured, tiny**: 57 searches over 1 week, 11 empty | Only 2 of the 11 empties were meaning misses. 5 were "not indexed yet", 2 looked in the wrong store, 1 was tool output not indexed, 1 a DB error. Supports "plumbing before semantics", not raw-vs-distilled. |
| jazzyalex, "Six agent session-history formats, measured", 2026-07-14, https://jazzyalex.github.io/agent-sessions/blog/how-coding-agents-remember/ | Characterises what raw logs contain | **Measured corpus statistics**: 3,096 sessions, 3.8 GB, one machine | Visible conversation text is 3.0% (Claude Code) and 2.6% (Codex) of bytes; the rest is tool I/O, reasoning, and metadata. Codex reasoning items are `encrypted_content`. In the 30 most recent Claude Code sessions, 2,567 of 2,628 thinking blocks were signature-only with empty text. **Implication: "raw logs" no longer contain the model's reasoning.** |
| Li et al., arXiv:2608.12888 (2026-08-13), "When Your Agent Opens the Chat App: Agent-Controlled Search over Raw Chat Logs Rivals Structured Memory" | Agent-controlled lexical search over the unmodified archive matches or beats structured memory | **Benchmark**, abstract verified | ReFind: turn-level lexical index, iterative keyword loop, session-aware rank fusion, local context expansion, temporal narrowing, skipping inspected sessions. On ~2,800 MemoryAgentBench questions with GPT-4o-mini: mean 58.2 vs HippoRAG 2 53.2. LongMemEval-S/M with GPT-5-mini: 93.2±3.3 / 89.3±6.0. Ablations vs single-shot BM25, generic agentic BM25, and dense/hybrid. Chat QA, **not coding agents**. |
| Tao An, arXiv:2601.00821 (v5 title: "Fidelity Before Structure: Verbatim Chunks Beat Lossy Artifact Extraction in Long-Conversation LLM Memory"; v3 title differs; comment says EACL 2027 main) | Verbatim chunks beat LLM-extracted typed artifacts | **Controlled ablation**, abstract verified | Same retrieval, rerank, and reasoning pipeline; only the stored representation is swapped. LoCoMo 43.9% vs 28.0% (+15.9); LongMemEval-S 67.4% vs 45.4% (+22.0). A semantic graph does not recover the gap; 6 confound controls. The author attributes the gap to lossy distillation, not structure. Code: github.com/tao-hpu/cog-canvas. |
| Bao et al., arXiv:2610.30755 (2026-10-22), "Is Complex Agentic Memory Always Needed? Naive RAG Is Stronger Than We Thought" | Raw-RAG (dense + rerank over raw history) is first in 6/7 benchmark-model settings | **Benchmark**, abstract verified | LoCoMo, LongMemEval, MEME, MemoryAgentBench; beats the strongest agentic memory by 0.13–5.53 pts. Mechanism: higher evidence coverage offsets lower utilisation; "even complete access to transformed memory stores leaves an accuracy gap". |
| He et al. (incl. J. Han, C. Zhai), arXiv:2610.34073 (2026-10-25), "Memory Tax: Dissecting the Net Value of Agent Memory"; secondary reading by TRAIL Labs, https://www.traillabs.ai/en/blog/agent-memory-tax-raw-rag | Many memory systems have negative net value relative to naive RAG | **Benchmark**; abstract verified, numbers below via the blog `[UNVERIFIED against the paper tables]` | Blog's count: memory beat two-round RAG in 9 of 99 settings (11 systems × 3 benchmarks × 3 models). LongMemEval-s: 2-round RAG 90.0% vs best memory (A-Mem) 84.0%. Build cost 117 h and ~98k LLM calls (A-Mem) vs 0.11 h indexing. Fact-survival analysis: 39.4% of sampled facts intact in OpenViking vs 98.4% in MemoryOS. Deletion requests were mishandled by summary-based memories. |
| Liu et al. (incl. D. Song, C. Zhang), arXiv:2611.22179 (2026-11-17), "RAG in a Trenchcoat…", NeurIPS 2026 per arXiv comment | **Nuance / counter-evidence**: minimal RAG (BRIDGE) reaches parity on recall benchmarks, but in action-level probes "no architecture wins universally" | **Benchmark + adversarial probes**, abstract verified | Atomic-fact extractors (LangMem) win rule application. Block-summary memory (BRIDGE) wins pattern induction. With block summaries the reader retrieves the rule but does not act on it; presenting the rule more prominently "largely closes" that gap. |

### C2. What the evidence supports, and what it does not

1. **Supported (chat QA benchmarks, several groups, controlled).** For *precise, evidence-grounded recall questions* over long conversations, retrieval over the raw record (lexical, dense, or agentic) matches or beats LLM-distilled memory. The named mechanism is **lossy distillation**: numbers, conditions, and deletions get lost (2601.00821, 2610.30755, 2610.34073, 2608.12888).
2. **Not shown by any source.** That raw-log search improves *coding-agent task success*. No controlled coding-task experiment was found. The only coding-domain report on outcomes (theahura) is negative and unmeasured. Ramazaev's benchmark is QA about one's own history, and it pits raw grep against an index over raw logs; neither arm is distilled memory.
3. **Contradicted for action-level use.** 2611.22179 finds that distilled atomic rules win when the agent must *apply* a remembered rule the query never mentions. The likely split `[INFERENCE]`: raw retrieval for "what happened / what number / which session"; distilled rules for "what should I always do".
4. **Practitioner failure modes are not about semantics.** Most misses come from stale indexes, the wrong store, or unindexed tool output (Klimov). Memory harm comes from obsolete content being treated as current intent (theahura; HN 48777419).
5. **Raw logs are thinner than assumed.** Visible text is ~3% of bytes, and reasoning is increasingly sealed (jazzyalex). The "raw log" an index sees is mostly tool I/O plus user/assistant prose.

---

## Implications for LC

LC baseline (read-only check of LC Core `d0e631d4830ee82b2f1e91bc1367e8b1915928da`, `docs/adr/0010-thread-notes-and-recall.md`):
- `recall {query, limit?}` ranks sessions lexically over goal, brief, notes, resolution, and final answer. Tokens are ASCII words plus CJK bigrams, with field weights, a recency boost, and a `done` boost. It returns ≤8 hits over ≤500 candidates.
- `read_thread` returns the structured thread summary. Raw messages, tool calls, and tool results are **not** in the recall corpus.
- B3 gate: 10/12 history tasks with the tools vs 0/12 without, at 1.07× tokens. B3 did not compare recall against any other cross-thread design (stated in the ADR).
- FTS5 and per-turn injection were rejected.

### I1. Real problems these systems address

| Problem | Seen in | Relevance to LC |
|---|---|---|
| Exact-evidence refinding (error string, path, command, number, decision rationale) | all three A tools; papers 2601.00821 / 2610.30755 / 2608.12888 | LC recall cannot reach anything that never reached Notes, Resolution, or Final, such as a root-cause number in a tool result. ADR-0010's own context section names "a root cause, a rejected approach, a measured number" as what gets lost. |
| Transcript retention outliving vendor GC | sessions vault; Claude Code 30-day `cleanupPeriodDays` | LC owns its store; check that retention matches recall needs. |
| Cross-harness continuity | cass, sessions, episodic-memory | Low priority for LC (single runtime) `[INFERENCE]`. |
| Resume against changed code | sessions `continue` (git drift: landed? changed since?) | Overlaps LC note freshness (blob compare). sessions also checks *whether the work landed*. |
| Memory rot and intent drift | theahura; HN; sessions recurrence VIOLATIONS; cm decay | Supports LC's "item text never enters the system prompt" and "notes never satisfy checks" (ADR-0010 C3, C5). |
| Compaction loses evidence inside a live thread | B1–B4: every harness drops old tool output at compaction; OMP's `pruneToolOutputs` even rewrites the journal. Codex and OpenCode keep the originals and replay from the checkpoint | LC's window drops whole tool-call groups (ADR-0010 context). The originals should stay addressable after compaction; OpenCode's `session.read` returns pre-compaction history. |
| Harness memory is off by default or unmeasured | OMP (5 backends, `off`), Codex `memories` (default off), OpenCode `home_memory` (experimental), Claude Code auto memory (on, no published eval) | No vendor publishes evidence that cross-session memory improves outcomes. LC should not treat any of these as a validated baseline. |

### I2. What LC should learn (mechanism level)

1. **Two-level addressability.** Session-level ranking plus message-level localisation (sessions `finalRank = session + best message`; cass per-message docs with `line_number`). LC's `recall` returns thread-level hits only. A message-level `{thread, seq}` pointer that `read_thread` (or a paged read) can open would let the agent fetch only the evidence turn.
2. **Bounded read ladder.** search → digest (~2k tokens) → targeted page (sessions; cass `view -C 3`; episodic `read startLine/endLine`). Each step is token-bounded, so the agent never loads a whole transcript.
3. **Index tool *results* selectively, not wholesale.** cass indexes them and notes they are 30–40% of Claude entries. episodic-memory and sessions do not, and Klimov's miss log contains exactly that miss. Tool I/O is ~97% of transcript bytes (jazzyalex). Candidates: the error lines of failed tool calls, check results, and short command outputs, under a size cap.
4. **CJK as a separate lane** with per-lane IDF (sessions `cjk.ts`) matches LC's bigram choice. sessions documents the calibration caveat: lanes' bm25 values are not comparable.
5. **Eval discipline.** sessions keeps a frozen golden fixture (recall@5, MRR, negatives must abstain) that grows only from logged real misses. Klimov logs misses before adding embeddings. LC recall should get the same fixture, including **negative queries that must return nothing**.
6. **Distillation at read time, not write time.** episodic-memory keeps raw exchanges and lets a cheap subagent synthesise per query, while the summaries are display-only. This keeps the raw record authoritative and matches LC's "no summary replaces transcript rows".
7. **Human-gated promotion for durable rules.** sessions mines candidates deterministically and serves them only after approval; always-on rules are capped at 20 entries / 2,000 chars. theahura reports <20% acceptance of automated updates. This is evidence for LC Experience Learning to keep a review gate.
8. **Freeze recall into the transcript.** OMP's `mnemopi` stores the first-turn recall as a `memory_recall` session entry, reuses it verbatim on resume and fork, and sends later changes as a delta message. This keeps the prompt cache stable and makes the recall the run saw auditable. LC's tool-output-only recall already gets this for free; any future push variant should do the same.
9. **Index compaction summaries next to raw text, with the raw rows still readable.** OpenCode's FTS covers title, compaction summary, user text, and assistant text (bm25 weights 3/2/1.5/1), and `read` reaches past the checkpoint. A distilled entry then acts as a finding aid, not a replacement.
10. **Provenance and taint on memory inputs.** Codex marks a thread `memory_mode="polluted"` when web or tool-search content entered it, so extraction skips it. Its read path asks for `<oai-mem-citation>` (paths + line ranges) and counts usage per extracted row. Both are cheap mechanisms to carry into Experience Learning: exclude tainted threads from distillation, and count which distilled items were actually cited.
11. **Instruction-file change notices.** Codex emits "replace" or "no longer apply" world-state notices when AGENTS.md changes. OpenCode stores instructions as hashed value deltas with an epoch that advances at compaction. Both avoid stale instructions lingering in context after edits.

### I3. What LC should NOT adopt

- **Write-time LLM summarisation as the stored truth** (cm diary/playbook, summary-based memory). Lossy for numbers, conditions, and deletions (2601.00821; Memory Tax fact-survival). It conflicts with ADR-0007/0010.
- **Mandatory-recall prompting** ("You MUST invoke this skill before saying 'I don't know'", episodic-memory). It is unmeasured, it costs tokens on every uncertain turn, and theahura reports zero or negative SWE benefit when other context exists.
- **Per-session single embedding** (sessions) or an English-only embedder (episodic-memory) as the semantic lane. Both miss late-session topics and CJK `[INFERENCE]`.
- **Default SessionStart auto-injection.** sessions keeps it opt-in for token cost, and ADR-0010 already rejects push without a measurement.
- **Indexing thinking.** The text is mostly sealed now, and ADR-0010 C1 forbids hidden reasoning in recall output.
- **cass-scale operational surface** (fleet, doctor, daemon, 34 connectors). Disproportionate for a single-runtime store.
- **Destructive journal rewriting at compaction** (OMP `pruneToolOutputs` / `/shake`). It destroys exactly the tool-result evidence that I1 identifies as missing from LC recall.
- **Opaque provider-side compaction as the only record** (Codex remote-v2 `encrypted_content`, provider-native windows in OMP and OpenCode). These cannot be indexed, audited, or replayed on another model.
- **An unsupervised LLM "maintenance" pass that deletes memory** (OpenCode `home_memory`: "delete what's stale or wrong"). Deletion has no code-level conflict rule or audit trail; Memory Tax reports deletion requests being mishandled by summary memories.

### I4. Falsifiable hypotheses (offline, no paid calls beyond an approved local model run)

| ID | Hypothesis | Falsified if |
|---|---|---|
| H1 | Adding a message-level lane (user/assistant text + capped failed-tool output) to `recall` raises recall@5 on "exact evidence" queries (error strings, numbers, paths) by ≥15 pts over the current Goal/Brief/Notes/Resolution/Final corpus | gain < 5 pts, or negative-query abstention drops below 95% |
| H2 | On "what was decided / why" queries, the current structured corpus is at least as good as the message lane (distillation by the agent is adequate for decisions) | message lane beats structured by ≥10 pts on decision queries |
| H3 | A bounded ladder (recall → message page ≤2 KiB) reaches the same task success as dumping `read_thread` + full transcript, at ≤50% of the tokens | success drops > 1 task in 12, or tokens > 70% |
| H4 | BM25 (or IDF-weighted) scoring over the message lane beats LC's current field-weighted token match by ≥0.1 MRR on mixed CJK/ASCII queries | MRR gain < 0.03 |
| H5 | Distilled rules (Experience Learning) beat raw recall on "apply an unmentioned rule" probes (2611.22179 style), and raw recall beats distilled on exact-evidence probes | either inequality reverses with CI excluding zero |
| H6 | Recency boosting hurts on queries whose answer is in an older thread superseded by a newer contradictory one, unless stale/superseded marking is shown | no measurable difference across ≥20 contradiction pairs |
| H7 | Indexing LC compaction or thread summaries *alongside* raw message text (OpenCode style) improves recall@5 on decision queries without hurting exact-evidence queries, compared with either corpus alone | the combined corpus is worse than the better single corpus on either query class |
| H8 | Excluding threads whose context included external content (web or tool search) from Experience Learning distillation, as Codex `polluted` does, reduces wrong distilled items on a contradiction/injection probe set without losing >10% of correct items | no reduction in wrong items, or loss >10% |

**What the offline experiment must control.**
- **Query taxonomy, stratified.** Exact-string, numeric, path/symbol, decision rationale, aggregate/multi-thread, temporal ("before X"), negative (no answer exists), and CJK/mixed. Report per class; Ramazaev's gaps were class-specific (aggregate 63% vs 90%).
- **Distractors.** Near-duplicate threads, contradicted or superseded decisions, stale notes (blob changed), long tool-output threads that dominate term statistics, and sessions still running (not yet indexed; Klimov's largest miss class).
- **Token cost.** Prompt tokens per answered query, including read-ladder follow-ups, against a budget fixed in advance (ADR-0010 used 1.5×). Report the median and p90; Ramazaev found the worst cases mattered.
- **Latency.** Index build and refresh time, query p50/p99 at 500 / 5k / 50k threads. ADR-0010 assumes ≤500 sessions.
- **Freshness.** Measure index lag; a miss caused by an unindexed session is a separate category from a ranking miss.
- **Judge and leakage.** Fixed reference answers with evidence `{thread, seq}`. Blind grading. Report retrieval metrics (recall@k, MRR, abstention) separately from end-task success, because the A tools only gate retrieval.
- **Baselines.** (a) current LC recall; (b) + message lane, lexical; (c) + dense lane (local model only); (d) raw grep over the store, an agentic shell baseline; (e) no recall (ADR-0010 arm 1).
- **Repeat and seed.** ≥3 repeats per arm (as B3 did), with CIs. Same model for all arms.

## Open questions and unverified items

- frankensearch tokenizer behaviour for CJK and code identifiers (snake_case, `foo.bar`): README claims only. Not cloned.
- episodic-memory "17,000-exchange" retrieval test: data and harness not public.
- cass_memory_system mechanisms (decay, evidence gate, anti-pattern inversion): README only.
- Memory Tax (2610.34073) per-table numbers: taken from the TRAIL Labs secondary reading, not checked against the paper PDF. For 2608.12888 and 2610.30755, abstracts only; full experimental sections were not reviewed. The BenchmarksPapersResearch note may cover them in depth.
- No controlled study of raw-session retrieval vs distilled memory on **coding-agent task success** was found. theahura's negative result is unpublished.
- Claude Code internals (compaction prompt, auto-memory write trigger, picker search fields): docs only. Claude Code exposes no documented agent-facing tool for searching past transcripts.
- Codex memory pipeline effects: none were measured. Defaults and the `polluted` marking are from source; whether extraction runs outside the app-server path is `[INFERENCE]`.
- OpenCode: whether reasoning parts are persisted in `session_part` was not confirmed. The `PRUNE_*` constants and `packages/opencode` from older releases are absent at the evaluated `dev` commit, so behaviour of released OpenCode versions may differ.
- OMP: the local binary reports 19.4.0, but the installed npm tree is 18.13.3. Source claims are from the repo at `95575be`; runtime behaviour was not exercised.
- Whether "sessions" (A3) is the project the requester meant: medium confidence. See §0 for alternatives.

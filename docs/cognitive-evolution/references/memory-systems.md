# Reference: agent memory systems (Letta/MemGPT, A-Mem, Mem0, Zep/Graphiti, HippoRAG, and related work)

- **Status:** research input for the Cognitive Evolution program. This note is not a design decision.
- **Author:** `MemorySystemsResearch` sub-agent, 2026-12-01.
- **Method:** shallow clones in `/tmp/lc-cogevo-research/MemorySystemsResearch/`, plus a blob-less history clone of mem0 to read older versions. Papers were downloaded from arXiv and their text extracted locally. arXiv metadata comes from the arXiv API. No model or agent product was run.
- **Markers:** `[INFERENCE]` marks my reasoning, not something I read. `[UNVERIFIED]` marks a claim I could not check against source code or a primary document.
- **LC baseline used for comparison:** LumenCortex-Core `d0e631d`. Main inputs: `internal/threadctx/threadctx.go:128-257`, ADR-0010, ADR-0023 and `EXPERIENCE_LEARNING_DESIGN.md`.

---

## 1. Scope and sources

### 1.1 Code

| System | Repo URL | Commit (date) | License | How verified |
|---|---|---|---|---|
| Letta V1 server (MemGPT lineage, retired) | https://github.com/letta-ai/letta, branch `archive` | `56ba9c25552605eec89de8ed3dc6394b625c1993` (2026-08-13) | Apache-2.0 | Source read. `main` is now only a README pointing to letta-code (`main` HEAD `8816d3a`). |
| Letta Code (current Letta harness) | https://github.com/letta-ai/letta-code | `95bdb08d06fb6a6134394a71a2aeb25d1457014f` (2026-12-01) | Apache-2.0 | Source read for the memory filesystem and the reflection subagent. |
| A-Mem library ("official implementation") | https://github.com/agiresearch/A-mem | `ceffb860f0712bbae97b184d440df62bc910ca8d` (2025-12-12) | MIT | Source read. |
| A-Mem paper reproduction repo | https://github.com/WujiangXu/AgenticMemory | `f9a173dec325d84fcc97e7828775c7b241c33466` (2026-10-28); fix commit `b31a1dd` (2026-10-21) | MIT | Source and commit messages read. |
| Mem0 OSS (current, "v3") | https://github.com/mem0ai/mem0 | `cae3d8cda89437863e047a311688d7f44cceef60` (2026-11-27) | Apache-2.0 | Source and README read. Migration doc `docs/migration/oss-v2-to-v3.mdx` read. |
| Mem0 OSS 1.0.0 (paper-era algorithm) | same repo | `394203d1` (2025-10-16, "Mem0 1.0.0"); v3 port `a488e190` (2026-04-14) | Apache-2.0 | Older files extracted with `git show <sha>:path`. |
| Graphiti (Zep's open-source engine) | https://github.com/getzep/graphiti | `700953e0850d582763017d51e2ed674ff10fbc8a` (2026-12-01) | Apache-2.0 | Source read. |
| HippoRAG (v1 and v2) | https://github.com/OSU-NLP-Group/HippoRAG | `d5c8329422e0a0b834a15874545cb6a74b4f9b26` (2026-10-06) | MIT | Source read (retrieval path only). |

### 1.2 Papers (all confirmed against the arXiv API)

| Paper | Authors | Venue | arXiv | How verified |
|---|---|---|---|---|
| MemGPT: Towards LLMs as Operating Systems | Packer, Wooders, Lin, Fang, Patil, Stoica, Gonzalez | arXiv 2023 (v2). No venue in the arXiv metadata. | 2310.08560 | PDF text read |
| Sleep-time Compute: Beyond Inference Scaling at Test-time | K. Lin, Snell, Y. Wang, Packer, Wooders, Stoica, Gonzalez | arXiv 2025 | 2504.13171 | PDF text read |
| A-MEM: Agentic Memory for LLM Agents | W. Xu, Liang, Mei, Gao, Tan, Y. Zhang | NeurIPS 2025 (per the arXiv comment) | 2502.12110 (v11) | PDF text read |
| Mem0: Building Production-Ready AI Agents with Scalable Long-Term Memory | Chhikara, Khant, Aryan, T. Singh, Yadav | arXiv 2025 | 2504.19413 | PDF text read |
| Zep: A Temporal Knowledge Graph Architecture for Agent Memory | Rasmussen, Paliychuk, Beauvais, Ryan, Chalef | arXiv 2025 | 2501.13956 | PDF text read |
| HippoRAG: Neurobiologically Inspired Long-Term Memory for LLMs | Gutiérrez, Shu, Gu, Yasunaga, Su | NeurIPS 2024 | 2405.14831 | PDF text read |
| From RAG to Memory: Non-Parametric Continual Learning for LLMs (HippoRAG 2) | Gutiérrez, Shu, Qi, Zhou, Su | ICML 2025 | 2502.14802 | PDF text read |
| Generative Agents: Interactive Simulacra of Human Behavior | Park, O'Brien, Cai, Morris, Liang, Bernstein | UIST '23 (in the PDF header) | 2304.03442 | PDF text read; no code read |
| MemoryBank: Enhancing LLMs with Long-Term Memory | Zhong, Guo, Gao, Ye, Y. Wang | AAAI-24 (ACM DL DOI 10.1609/aaai.v38i17.29946) | 2305.10250 | PDF text read; venue from web search |
| Reflexion: Language Agents with Verbal Reinforcement Learning | Shinn, Cassano, Berman, Gopinath, Narasimhan, Yao | NeurIPS 2023 `[UNVERIFIED: not stated in the PDF or arXiv metadata]` | 2303.11366 | PDF text read |
| ExpeL: LLM Agents Are Experiential Learners | Zhao, Huang, Xu, Lin, Liu, Huang | AAAI-24 (arXiv comment) | 2308.10144 | PDF text read |
| Agent Workflow Memory | Z. Z. Wang, Mao, Fried, Neubig | ICML 2025 (PMLR v267, `wang25bx`, found by web search) | 2409.07429 | PDF text read |
| Voyager: An Open-Ended Embodied Agent with LLMs | G. Wang, Xie, Jiang, Mandlekar, Xiao, Zhu, Fan, Anandkumar | TMLR 2024 (found by web search: UT RPL page, ML Anthology) | 2305.16291 | PDF text read |
| LongMemEval: Benchmarking Chat Assistants on Long-Term Interactive Memory | D. Wu, H. Wang, W. Yu, Y. Zhang, Chang, D. Yu | ICLR 2025 | 2410.10813 | PDF text read |
| Evaluating Very Long-Term Conversational Memory of LLM Agents (LoCoMo) | Maharana, Lee, Tulyakov, Bansal, Barbieri, Fang | arXiv 2024 (ACL 2024 `[UNVERIFIED]`) | 2402.17753 | Metadata only |

### 1.3 Critiques and disputes (primary sources)

| Source | URL | Date |
|---|---|---|
| Zep: "Lies, Damn Lies, & Statistics: Is Mem0 Really SOTA in Agent Memory?" | https://www.getzep.com/blog/lies-damn-lies-statistics-is-mem0-really-sota-in-agent-memory | 2025-05-06, with a later correction |
| Letta: "Benchmarking AI Agent Memory: Is a Filesystem All You Need?" | https://www.letta.com/blog/benchmarking-ai-agent-memory | 2025-08-12 |
| Letta (Sarah Wooders) asks Mem0 how its MemGPT numbers were produced | https://github.com/mem0ai/mem0/issues/3004 | closed as "completed"; I saw no answer in the issue body |
| A-Mem authors' own LoCoMo scoring and code fixes | WujiangXu/AgenticMemory commit `b31a1dd` | 2026-10-21 |
| Mem0's own removal of UPDATE/DELETE and of OSS graph memory | mem0 `README.md:46-60`; `docs/migration/oss-v2-to-v3.mdx:16-41` | April 2026 |

---

## 2. One-page comparison

| | Write decided by | LLM calls per write | Stored unit | Retrieval score | Update / conflict | Forgetting | Link to raw source |
|---|---|---|---|---|---|---|---|
| MemGPT / Letta V1 | The agent itself through tools; eviction is automatic | 0 extra calls, but each memory edit is an agent step. Eviction costs 1 summary call. | Core blocks (labelled text, char limit); archival passages; raw messages (recall) | Archival: vector. Recall: hybrid RRF (k=60, 0.5/0.5) with a Turbopuffer backend, otherwise SQL `ILIKE`. | The agent rewrites block text. Block checkpoints (undo stack); optional git history. | None automatic. Old messages are evicted from context but kept in recall storage. | Recall *is* the raw log. Archival and core text carry no source pointer. |
| Letta sleep-time / reflection | A background agent every N turns or on compaction | One full agent run per trigger | Same blocks, or git-backed markdown memory files | Same | "Resolve contradictions in favor of the latest evidence" (a prompt rule) | Prompt: "skip ephemeral" | The reflection commit lists the transcript files it reviewed |
| A-Mem | Every input becomes a note; the LLM decides "evolution" | 2 (analyze + evolve) | Note with keywords, tags, context and links | Top-k vector (Chroma); the reproduction repo uses BM25+cosine with α=0.5 | The LLM may overwrite neighbours' tags and context. No version history. | None | The note content is the raw input text; derived fields have no provenance. |
| Mem0 paper / OSS ≤ v2 | LLM extraction, then an LLM chooses ADD/UPDATE/DELETE/NOOP | 2 for vector; about 3 more for graph | Short NL "facts"; graph triples | Vector top-k; graph: entity similarity, then BM25 rerank | UPDATE overwrites, DELETE removes. A history table keeps old/new text. | DELETE is the only forgetting | Fact text has no message pointer |
| Mem0 OSS v3 (2026) | One LLM extraction call, ADD only | 1, plus spaCy entity extraction (no LLM) | Facts and an entity store | (semantic + BM25 + entity boost) / max_possible, gated by semantic ≥ threshold | No UPDATE/DELETE: "memories accumulate". Old/new relation lives only in fact text. | Optional `expiration_date` filter | Still none. Messages are saved per session only for context. |
| Zep / Graphiti | LLM extraction per episode; LLM dedup and contradiction decisions | Several per episode (combined extract, node dedupe, resolve per edge, timestamps, summaries) | Episodes (raw), entity nodes with summaries, fact edges with bi-temporal fields | BM25 + cosine (+ BFS) with RRF (k=1), MMR, node-distance, episode-mentions or cross-encoder | Contradiction sets `invalid_at` and `expired_at` (soft); dedup appends the episode to `edge.episodes` | Removing an episode deletes edges left with no supporting episode | Yes: `EntityEdge.episodes` lists the supporting episode UUIDs, and the episode keeps the raw content |
| HippoRAG 1/2 | Offline LLM OpenIE over a corpus | 1 per passage (indexing) | Entity/fact KG plus passage nodes | Personalized PageRank from query-linked seeds (damping 0.5; passage weight 0.05) | None (static corpus); there is a `delete(docs)` API | Not addressed | Passage nodes are raw text, and PPR ranks passages |
| Generative Agents | Every observation is stored; reflections fire on an importance sum | 1 importance call per memory; reflection calls | Memory stream (NL observation, timestamps) | min-max normalized recency + importance + relevance, all α = 1 | Not addressed | Recency decay 0.995 per game hour since last retrieval (ranking only) | Reflections cite memory indices ("because of 1, 5, 3") |
| MemoryBank | Every turn is stored, with daily and global summaries | Summary calls | Turns, summaries, user portrait | Vector (FAISS) | Not addressed | Ebbinghaus R = e^{-t/S}; S += 1 and t reset on recall | Turns are raw |
| Reflexion | Self-reflection after a failed trial | 1 per trial | NL reflection | Last Ω (1-3) reflections, a sliding window | Not addressed | Window drops the oldest | None |
| ExpeL | An LLM over success/failure pairs | Per comparison | Insight list plus successful trajectories | Insights: all. Trajectories: Faiss top-k by task similarity. | ADD / EDIT / UPVOTE / DOWNVOTE with an importance count; removed at 0 | Count reaches zero | Trajectories raw; insights unlinked |
| AWM | LM induction from trajectories judged successful | Induction call(s) | Workflows (abstract sub-routines) | All workflows in context (offline: per website) | Not addressed | None | None |
| Voyager | Verified-success code skills | Several (code, critic) | JS programs indexed by an embedding of their description | Top-5 by description embedding | New version replaces the old one `[INFERENCE from paper; code not read]` | None | Code is the artifact |

---

## 3. Systems and papers

### 3.1 MemGPT (paper) and Letta V1 server (`archive` branch)

**Problem.** A fixed context window cannot hold long conversations or large documents. MemGPT treats the window like OS main memory and pages data to and from external stores.

**Mechanism (paper, 2310.08560 §2).**
- *Main context* has three parts: system instructions, writeable "working context" (core memory) and a FIFO message queue.
- *External context* has two stores: recall storage (all messages) and archival storage (a vector DB).
- *Queue manager.* At a "warning token count" (e.g. 70% of the window) it inserts a "memory pressure" system message, so the LLM can save facts first. At the "flush token count" (e.g. 100%) it evicts messages (e.g. 50% of the window) and writes a new recursive summary from the old summary plus the evicted messages. Evicted messages "are stored indefinitely in recall storage".
- *Who writes.* The LLM itself, through function calls. MemGPT has no separate extractor.

**Mechanism (Letta V1 code, `56ba9c2`).**
- Memory tools, `letta/functions/function_sets/base.py`:
  - `conversation_search(query, roles∈{assistant,user,tool}, start_date, end_date)` at :87
  - `archival_memory_insert(content, tags)` at :164; `archival_memory_search(query, tags, tag_match_mode, top_k, start/end_datetime)` at :194
  - `core_memory_append` / `core_memory_replace` at :246/:263; `memory_replace` / `memory_insert` / `memory_rethink` / `memory_finish_edits` at :311/:391/:488/:520
- **Recall searches raw messages, tool messages included.** `MessageManager.search_messages_async` (`letta/services/message_manager.py`, about :1147) defaults to `search_mode="hybrid"` when Turbopuffer is enabled. On error it falls back to SQL `ILIKE` (about :980-986 and :1216).
- Hybrid fusion is `_reciprocal_rank_fusion` (`letta/helpers/tpuf_client.py:1489-1560`): `score = w_v/(60+rank_v) + w_f/(60+rank_f)`, with `k = 60` and defaults `vector_weight = fts_weight = 0.5` (:800-801).
- Core blocks are `BaseBlock` (`letta/schemas/block.py:20,36`), with a `limit` in characters (default `CORE_MEMORY_BLOCK_CHAR_LIMIT = 100000`, `letta/constants.py:435`) and a `read_only` flag.
- Block history:
  - `checkpoint_block_async` (`letta/services/block_manager.py:842-901`) keeps a linear undo/redo stack. A new checkpoint truncates "future" checkpoints.
  - `GitEnabledBlockManager` (`letta/services/block_manager_git.py:1-30`) writes to git (GCS) first and uses Postgres as a cache when the agent carries the tag `git-memory-enabled`.
- Summarization triggers when step usage exceeds `context_window * 0.9` (`letta/constants.py:83`). Message buffer bounds are 15/30 (:89-90).
- **Sleep-time agents** (`letta/groups/sleeptime_multi_agent_v4.py:132-260`):
  - Every `sleeptime_agent_frequency` turns, the server starts a background run for each sleep-time agent.
  - The run receives the transcript slice since `last_processed_message_id`, wrapped in a system reminder. In substance the reminder says the agent is not the primary agent and its "primary role is memory management".
  - The agent then edits shared memory blocks with its own tools. The result is not checked by any verifier.

**Letta Code (current, `95bdb08`).**
- Memory is a git repository of markdown files under `~/.letta/agents/<id>/memory`, with a `system/` directory rendered into the prompt (`src/agent/memory-filesystem.ts:25-60`).
- A reflection subagent fires on `ReflectionTrigger = "off" | "step-count" | "compaction-event"` (`src/reflection-settings.ts:1`). The default is `compaction-event`, with merge `auto` (`src/cli/helpers/memory-reminder.ts:48-53`).
- Its prompt (`src/agent/subagents/builtin/reflection-v2.md:21-37`) ranks what to keep:
  1. mistakes and corrections
  2. preferences
  3. new facts
  4. contradictions
  5. reusable procedures (as skills)
- The same prompt says, in substance: when transcripts disagree, trust the latest evidence, and leave out one-off task state such as line numbers, exact errors and temporary paths. It also asks the agent to convert relative dates to absolute ones.
- The agent then commits with `git add -A; git commit` under a "Reflection Subagent" author and lists the transcript paths it reviewed (:45-60).
- Provenance therefore exists at the commit level (which transcript files were reviewed), not per claim.

**Evidence quality.**
- Paper, Deep Memory Retrieval (DMR, built on MSC):

  | Model | Without MemGPT | With MemGPT |
  |---|---|---|
  | GPT-4 | 32.1% | 92.5% |
  | GPT-4 Turbo | 35.3% | 93.4% |
  | GPT-3.5 Turbo | 38.7% | 66.9% |

- **Caveat:** the baselines were fixed-context *recursive-summary* baselines, not full raw history. Zep (2501.13956 §4.2) re-ran DMR with full conversation in context: 94.4% (gpt-4-turbo) and 98.0% (gpt-4o-mini). That beats MemGPT's reported 93.4%. Session summaries scored 78.6% and 88.0%.
- So the DMR gain is mostly "raw history beats lossy summaries". Each DMR conversation has only about 60 messages (Zep §4.2).
- Nested KV task: MemGPT+GPT-4 stays flat up to 4 nesting levels. GPT-4 and GPT-4 Turbo alone drop to 0% by 3 levels.
- **Sleep-time compute** (2504.13171):
  - About 5× less test-time compute for the same accuracy on Stateful GSM-Symbolic and Stateful AIME.
  - Up to +13% and +18% accuracy when sleep-time compute is scaled up.
  - 2.5× lower average cost per query when amortized over 10 queries per context (Multi-Query GSM-Symbolic).
  - The gain correlates with how predictable the query is from the context.
  - SWE-Features case study (F1 of edited files): sleep-time compute wins at low test-time budgets. "At higher budgets, standard test-time scaling" wins (Fig. 11).
  - The paper does not evaluate memory blocks or the sleep-time memory agent itself.

**Limitations and failure modes I observed.**
- (a) Core and archival writes are agent free text with no source pointer, so a wrong inference becomes durable context.
- (b) Sleep-time and reflection agents rewrite memory with no independent check. Contradiction handling is a prompt instruction ("latest evidence wins"), not a mechanism.
- (c) Recall over raw messages is retrieval only. Nothing links a core-memory claim back to the message it came from.
- (d) Recursive summaries replace evicted messages *in context*, but the raw messages stay searchable. This is the design point that survives the DMR re-analysis.

### 3.2 A-Mem (A-MEM: Agentic Memory for LLM Agents)

**Problem.** Flat memory stores have a fixed structure. A-Mem proposes Zettelkasten-style notes that link to each other and "evolve".

**Mechanism (agiresearch/A-mem `ceffb86`, `agentic_memory/memory_system.py`).**
- `MemoryNote` (:24-82) fields: `content, id, keywords, links, context, category, tags, timestamp, last_accessed, retrieval_count, evolution_history`.
- `add_note` (:233-264):
  - `process_memory` (:590-727) retrieves the 5 nearest notes through Chroma.
  - One structured LLM call returns `should_evolve`, `actions ∈ {strengthen, update_neighbor}`, `suggested_connections`, `tags_to_update`, `new_context_neighborhood` and `new_tags_neighborhood`.
  - `strengthen` appends LLM-chosen links and replaces the new note's tags.
  - `update_neighbor` overwrites neighbours' `tags` and `context` in place.
- Every `evo_threshold = 100` evolutions, `consolidate_memories` rebuilds the Chroma index (:97, :266).
- Content analysis (keywords, context, tags) is a further LLM call (`analyze_content`, :159).
- Read: `search_agentic` / `find_related_memories_raw` return the top-k by Chroma distance, plus linked neighbours (:315-345).
- The paper reproduction repo (`AgenticMemory/memory_layer.py:580-603`) uses hybrid `α·minmax(BM25) + (1−α)·cosine` with α = 0.5. Experiments use k = 10 (paper §5).

**Bugs observed in source.** Any reuse of this code must account for them.
1. agiresearch/A-mem `memory_system.py:288-313` returns `indices` as *positions in the Chroma result list* (0..4). `update_neighbor` then indexes `noteslist = list(self.memories.values())` with those positions (:687, :711). So evolution overwrites the tags and context of the *first five notes ever inserted*, not of the retrieved neighbours.
2. The authors' fix commit `b31a1dd` in the reproduction repo describes the same class of problem: "a position in the neighbour list that names an unrelated early memory". It also lists these fixes in the reproduction layer:
   - LLM link ids that pointed out of range or at the wrong memory
   - an empty `tags_to_update` that wiped tags
   - a missing `import re` (introduced 2025-12-28) that made every note analysis fall back to empty metadata ("context 'General' and no tags")
   - neighbour embeddings that were never refreshed after evolution rewrote their text, until a rebuild every 100 evolutions that also used a different document format
3. `retrieval_count` and `last_accessed` are declared but never incremented in agiresearch/A-mem (no `+=` and no reassignment found).

**Evidence (paper Table 1, LoCoMo, F1 / BLEU-1).**
- GPT-4o-mini:
  - A-Mem: Multi-Hop 27.02, Temporal 45.85, Open 12.14, Single 44.65, Adversarial 50.03. About 2,520 tokens per answer.
  - Full-history "LoCoMo" baseline: 25.02, 18.41, 12.04, 40.36, 69.23. About 16,910 tokens.
- GPT-4o:
  - A-Mem: Single-Hop 48.43, Adversarial 36.35.
  - Full history: 61.56 and 52.61.
  - **So full history beats A-Mem on two of five categories with the stronger model.**
- Ablation on GPT-4o-mini, Multi-Hop F1:

  | Variant | F1 |
  |---|---|
  | without link generation and evolution | 9.65 |
  | without evolution | 21.35 |
  | full A-Mem | 27.02 |

  The "without both" variant falls far below the full-history baseline (25.02). This suggests the ablation measures a weak retrieval-only configuration, not "memory vs raw".
- Cost claim: about 1,200 tokens per memory operation, "85–93%" fewer than LoCoMo and MemGPT (16,900 tokens).

**Disputes and corrections.**
- The authors' commit `b31a1dd` states that the paper's LoCoMo category-5 (adversarial) scoring used the adversarial *wrong* option as the reference. 444 of 446 category-5 questions have no `answer` field, "so picking the trap scored high". The commit adds `--legacy_c5_reference` and documents it as "what the paper's numbers used".
- Conclusion: the paper's Adversarial column for every method in Table 1 was scored against the wrong reference.
- The Mem0 paper re-ran A-Mem with LLM-as-judge and got J = 48.38 on LoCoMo (2504.19413 Table 2). Mem0 scored 66.88 and full context 72.90 in the same table.

### 3.3 Mem0

**Problem.** Production chat assistants need persistent user and agent facts at low latency and low token cost.

**Mechanism as published (2504.19413 §2; OSS 1.0.0 `394203d1`).**
- **Extraction.**
  - The prompt is P = (conversation summary S, last m messages, new pair (m_{t−1}, m_t)).
  - An LLM φ extracts candidate facts Ω.
  - S is refreshed by an asynchronous summary module.
- **Update.** For each fact, the top-s similar memories are retrieved and an LLM tool call chooses one of:
  - **ADD**: no equivalent memory exists
  - **UPDATE**: augment an existing memory
  - **DELETE**: the memory is contradicted
  - **NOOP**: no change
- Code: `mem0/configs/prompts.py:175-325` (`DEFAULT_UPDATE_MEMORY_PROMPT`) and `mem0/memory/main.py:491-567`.
- Memory UUIDs are replaced with integer indexes in the prompt "to reduce hallucinations" (commit `a6ac4a66`, 2024-11).
- `_delete_memory` (1.0.0 `main.py:1188-1202`) removes the vector and writes a `DELETE` history row that keeps the old text.
- **Mem0g (graph).**
  - Pipeline: LLM entity extraction, then LLM relation extraction, then an LLM "delete" decision over conflicting relations (`graph_memory.py:75-93, 321-355`).
  - The paper says obsolete relations are marked "as invalid rather than physically removing them" (§2.2).
  - **The 1.0.0 code ran Cypher `DELETE r`** (`graph_memory.py:357-400`). Soft delete arrived only in `884e740b` (2026-03-21, "soft-delete graph relationships instead of hard DELETE").
  - So at that time the paper's description did not match the OSS code.
- Graph read: an LLM call extracts query entities, a similarity search finds nodes at threshold 0.9, neighbours are expanded, and BM25 reranks to the top 5 (`graph_memory.py:95-130, 616-690`).

**Mechanism now (OSS v3, `cae3d8c`; port `a488e190`, 2026-04-14).**
- `_add_to_vector_store` (`main.py:881-1100`):
  1. Fetch the last 10 session messages.
  2. Vector-search the top 10 existing memories.
  3. Make **one** LLM call with `ADDITIVE_EXTRACTION_PROMPT` (`prompts.py:468`), which says the extractor's "sole operation is ADD".
  4. Batch-embed the results.
  5. Dedup by MD5 of the text.
  6. Insert, write `ADD` history and link entities.
- The README states: "Single-pass ADD-only extraction -- one LLM call, no UPDATE/DELETE. Memories accumulate; nothing is overwritten." (`README.md:58`).
- The migration doc says graph memory was removed from OSS and is now a Platform-only feature (`oss-v2-to-v3.mdx:19,41`).
- Changes of state are encoded in the text of the *new* fact (prompt lines about 612-620: capture "what the new state is AND what it replaces").
- The prompt also asks for `linked_memory_ids`. **The OSS code never reads them:** `uuid_mapping` is built at :937-939 and then unused. Only entity-store `linked_memory_ids` are used (:605-650, :1171).
- Retrieval, `score_and_rank` (`mem0/utils/scoring.py:57-130`):

  ```
  combined = min((semantic + bm25_norm + entity_boost) / max_possible, 1.0)
  max_possible = 1 + [BM25 present] + 0.5·[entity boost present]
  candidates with semantic < threshold (default 0.1) are dropped before fusion
  ```

  - BM25 is normalized with a sigmoid whose midpoint and steepness depend on the query.
  - `entity_boost = max over matched entities of (sim ≥ 0.5) · 0.5 · 1/(1 + 0.001·(n_linked − 1)²)` (`main.py:1747-1827`).
  - Query entities come from **spaCy** (`mem0/utils/entity_extraction.py:751`), not from an LLM.
- I found no time or recency term in the OSS scoring. The README's "time-aware retrieval" claim refers to the managed Platform `[UNVERIFIED]`.
- **Provenance:** memory payloads hold `data, hash, created_at, updated_at, attributed_to, actor/role` plus user metadata. I found no source-message id. `save_messages` stores session messages only so the next extraction has context (`storage.py:257-310`).

**Evidence (paper, LoCoMo, GPT-4o-mini, LLM-as-judge J; category 5 excluded).**

| Method | J | p95 total latency | Tokens per answer |
|---|---|---|---|
| **Full context** | **72.90** | 17.117 s | ~26,031 |
| Mem0g | 68.44 | 2.590 s | ~3,616 |
| Mem0 | 66.88 | 1.440 s | ~1,764 |
| Zep (as run by Mem0) | 65.99 | 2.926 s | ~3,911 |
| Best RAG (k=2, 256-token chunks) | ~60.97 | 1.907 s | — |
| LangMem | 58.10 | 60.40 s | — |
| OpenAI memory | 52.90 | 0.889 s | — |
| A-Mem (re-run) | 48.38 | 4.374 s | — |

- The authors' own conclusion: full context "can provide a slight accuracy edge", while memory cuts p95 latency by about 91% and token cost by more than 90%.
- They report that Mem0g "substantially outperforms" Mem0 on temporal questions.
- Memory footprint: Mem0 about 7k tokens per conversation, Mem0g about 14k, Zep's graph "in excess of 600k".
- **New claims (README, April 2026):**

  | Benchmark | "Old" algorithm | v3 |
  |---|---|---|
  | LoCoMo | 71.4 | 92.5 |
  | LongMemEval | 67.8 | 94.4 |
  | BEAM 1M | — | 64.1 |
  | BEAM 10M | — | 48.6 |

  These numbers come with caveats:
  - They were measured on the managed platform "which includes proprietary optimizations not available in the open-source SDK".
  - They use a top-200 retrieval budget.
  - The "old" LoCoMo 71.4 does not match the paper's 66.88 or 68.44.
  - The evaluation framework is at https://github.com/mem0ai/memory-benchmarks, which I did not clone `[UNVERIFIED]`.
  - Key finding for LC: **the vendor itself replaced LLM-decided UPDATE/DELETE with append-only and reports a large gain.** This is a vendor claim, not an independent replication.

**Disputes.**
- Zep (2025-05-06) says Mem0 ran Zep wrongly:
  - Both speakers were given the "user" role.
  - Timestamps were appended to message text instead of being set in `created_at`.
  - Searches ran one after another, not in parallel.
- With a corrected harness (`getzep/zep-papers/kg_architecture_agent_memory/locomo_eval`), Zep reports J = 75.14 ± 0.17 and p95 search latency 0.632 s.
- The blog carries a correction note: an earlier version "erred in how we calculated Zep's LoCoMo score". Its subtitle still says "outperforms it by 24%" while the corrected body says about 10%. I recorded this as I saw it.
- Zep also argues LoCoMo is a weak benchmark:
  - 16k–26k tokens fit in context.
  - It has no knowledge-update questions.
  - Category 5 has no ground truth.
  - It has speaker-attribution and BLIP-caption errors.
- Letta (2025-08-12) reports 74.0% on LoCoMo with GPT-4o-mini from an agent that only `grep`s and semantic-searches the raw conversation placed in a file. It also says Mem0 did not explain its MemGPT numbers (issue #3004, which I confirmed exists).
- Net: on LoCoMo, raw history (full context 72.9, raw file plus agentic search 74.0) matches or beats every extracted-memory system in the *original* papers. The later higher vendor numbers (Zep 75.14/80, Mem0 92.5) are self-reported and use different harnesses.

### 3.4 Zep paper and Graphiti

**Problem.** Enterprise agents need memory that holds changing facts over time and can integrate business data. Static RAG has no notion of facts changing.

**Mechanism (2501.13956 §2; Graphiti `700953e`).**
- **Three subgraphs:**
  - *episodes*: raw messages, text or JSON, non-lossy
  - *semantic entities and facts*
  - *communities*
- `EpisodicNode.content` is "raw episode data" (`graphiti_core/nodes.py:245-260`). `store_raw_episode_content` defaults to true (`graphiti.py:248`).
- **Bi-temporal fact edges.** `EntityEdge` (`graphiti_core/edges.py:228-257`) has:
  - `fact` and `fact_embedding`
  - **`episodes: list[str]`**: the IDs of the episodes that support this fact
  - `valid_at` / `invalid_at`: event time, when the fact became true and stopped being true
  - `expired_at`: transaction time, when Graphiti marked it invalid
  - `reference_time`, and `created_at` inherited from the base edge
- **Write path for each episode** (`edge_operations.py`, `graphiti.py:1630+`):
  1. Combined LLM extraction of nodes and edges (`use_combined_extraction=True`, `graphiti.py:1259`).
  2. Node dedup. Deterministic first (exact names, entropy gate 1.5, MinHash with 32 permutations and band 4, Jaccard ≥ 0.9; `dedup_helpers.py:31-36`), then an LLM.
  3. Per edge, `decide_edge_against_candidates` (:928-1033). An exact match on normalized fact text plus the same endpoints skips the LLM. Otherwise one small-model LLM call returns `duplicate_facts` and `contradicted_facts` as indexes, which are range-checked.
  4. LLM timestamp extraction relative to the episode reference time (:833-879).
  5. Entity summaries via LLM.
- **Invalidation** (`_apply_temporal_invalidation` :762-792, `resolve_edge_contradictions` :795-830):
  - If the new edge arrives with `invalid_at`, it is expired at once.
  - If a contradicted candidate starts *later*, the new edge gets `invalid_at = candidate.valid_at`.
  - Contradicted edges that started earlier get `invalid_at = new.valid_at` and `expired_at = now`.
  - **Nothing is deleted.**
  - Edges whose time ranges do not overlap are left alone.
  - **Gap I observed:** if either `valid_at` is `None`, no rule fires. An LLM-flagged contradiction is then silently not applied. This is a direct consequence of the comparisons.
- **Source revocation** (`remove_episode`, `graphiti.py:2662-2760`):
  - Removes the episode id from each edge's `episodes`.
  - Edges with no remaining episodes are deleted. Others are re-saved.
  - Nodes mentioned only by this episode are deleted.
  - Node summaries are **rebuilt from the remaining episodes** with an LLM.
  - I did **not** see code that restores edges this episode's facts had invalidated `[INFERENCE: not present in remove_episode]`.
- **Read path:**
  - `Graphiti.search` defaults to `EDGE_HYBRID_SEARCH_RRF`: BM25 + cosine over edges, fused by RRF. With `center_node_uuid` it uses node distance instead (`graphiti.py:2316-2392`).
  - `rrf` uses `1/(i + rank_const)` with `rank_const = 1` and 0-based i (`search_utils.py:1551-1565`). That is RRF with k = 1, not 60.
  - Other rerankers: MMR, node distance (graph hops), episode mentions, cross-encoder. `search_()` defaults to `COMBINED_HYBRID_SEARCH_CROSS_ENCODER`.
  - **Default search applies no `expired_at` / `invalid_at` filter** (`SearchFilters()` is empty). Invalidated facts are returned together with their dates, and the caller or LLM must interpret them.

**Evidence (paper).**
- DMR: Zep 94.8% (gpt-4-turbo) vs MemGPT 93.4% and full conversation 94.4%. With gpt-4o-mini: Zep 98.2% vs full conversation 98.0%.
- The authors themselves call DMR inadequate.
- LongMemEval_s (about 115k tokens of context):

  | Model | Full context | Zep | Latency (full → Zep) | Context tokens (full → Zep) |
  |---|---|---|---|---|
  | gpt-4o-mini | 55.4% | 63.8% | 31.3 s → 3.20 s | 115k → 1.6k |
  | gpt-4o | 60.2% | 71.2% (+18.5% relative) | 28.9 s → 2.58 s | 115k → 1.6k |

- **Per question type, extraction loses some categories:**

  | Question type | Model | Full context | Zep | Change |
  |---|---|---|---|---|
  | single-session-assistant | gpt-4o | 94.6 | 80.4 | −17.7% |
  | single-session-assistant | gpt-4o-mini | 81.8 | 75.0 | −9.06% |
  | knowledge-update | gpt-4o-mini | 76.9 | 74.4 | −3.36% |
  | knowledge-update | gpt-4o | 78.2 | 83.3 | +6.52% |
  | temporal-reasoning | gpt-4o | 45.1 | 62.4 | +38.4% |
  | single-session-preference | gpt-4o | 20.0 | 56.7 | +184% |

- Reading: facts stated *by the assistant* are lost by user-centric extraction. Gains come from long, multi-session and temporal questions, where full context degrades.

**Failure modes.**
- Index cost: the Mem0 paper measured more than 600k tokens for Zep's graph on LoCoMo, against about 26k raw tokens. This was Zep as configured by Mem0, and Zep disputes the setup.
- Freshness: the Mem0 paper reports Zep retrieval failing right after ingestion and improving "after a delay of several hours". That points to asynchronous graph construction; Zep disputes the setup.
- Contradiction detection depends on the LLM and on dated edges.

### 3.5 HippoRAG and HippoRAG 2 (brief)

**Problem.** Multi-hop association across passages ("pattern completion") with single-step retrieval.

**Mechanism (code `d5c8329`).**
- Offline: LLM OpenIE turns passages into triples. Phrase nodes, passage nodes and synonymy edges are built, with synonymy at cosine ≥ `synonymy_edge_sim_threshold = 0.8` (`utils/config_utils.py:172`).
- Online (v2):
  1. Query-to-triple embedding match.
  2. LLM "recognition memory" fact filter (`rerank.py`, DSPy prompt).
  3. Seed weights on phrase nodes, plus passage nodes weighted by dense score × `passage_node_weight = 0.05` (:91; `HippoRAG.py:2008-2113`).
  4. Personalized PageRank with `damping = 0.5` (:192; `run_ppr` :2177-2206).
  5. Passages are ranked by PPR score; `linking_top_k = 5`, `retrieval_top_k = 200`.

**Evidence.**
- HippoRAG 1 (NeurIPS 2024): up to 20% better on MuSiQue and 2WikiMultiHopQA. Single-step retrieval is "10–30× cheaper and 6–13× faster" than iterative IRCoT.
- HippoRAG 2 (ICML 2025): the authors' own Table 2 shows HippoRAG 1 *below* the plain NV-Embed-v2 retriever on simple QA:

  | System | NQ | PopQA | Average F1 |
  |---|---|---|---|
  | NV-Embed-v2 | 61.9 | 55.7 | 57.0 |
  | HippoRAG 1 | 55.3 | 55.9 | — |
  | HippoRAG 2 | 63.3 | 56.2 | 59.8 |

- The HippoRAG 2 abstract says structure-augmented RAG's "performance on more basic factual memory tasks drops considerably below standard RAG". Other structure-augmented systems in the same table: RAPTOR 48.8, GraphRAG 49.6, LightRAG 6.6 average F1.
- Lesson: graph structure helps association and multi-hop questions but can hurt plain factual recall unless raw passages stay first-class in ranking.

**Limits.** Built for a static corpus. Re-indexing after corpus edits needs re-running OpenIE (`delete(docs)` exists at `HippoRAG.py:595`). There is no notion of facts changing over time.

### 3.6 Generative Agents (Park et al., UIST '23). Paper only; code not read.

- **Memory stream:** every perception is stored as an NL record with creation and last-access timestamps.
- **Retrieval** (§4.1, verbatim formula):

  ```
  score = α_recency·recency + α_importance·importance + α_relevance·relevance
  ```

  - Each term is min-max scaled to [0, 1], and all α = 1.
  - recency is an exponential decay with factor **0.995 per sandbox game hour since last retrieval**.
  - importance is an LLM-rated integer from 1 to 10, computed once at creation.
  - relevance is the cosine between the memory embedding and the query embedding.
- **Reflection:** triggered when the summed importance of recent events exceeds **150**, which happened about 2–3 times per game day.
  - The LLM proposes questions, retrieves evidence, then writes insights *citing memory indices* (example: "(because of 1, 5, 3)").
  - Reflections are stored as memories with pointers to the cited records.
- **Evidence:** human-rated believability with TrueSkill.
  - The full architecture scored μ = 29.89.
  - Each ablation lowered the score: no reflection μ = 26.88; no reflection or planning μ = 25.64; human crowdworkers μ = 22.95; no memory, planning or reflection μ = 21.21.
  - The authors report agents "embellish" their knowledge, i.e. hallucinated additions.
- **Limits:**
  - Importance is set once at creation and never revised.
  - Recency decay ranks memories down; nothing is deleted.
  - There are no task-success metrics.

### 3.7 MemoryBank (Zhong et al., AAAI-24)

- Stores every conversation turn, plus daily event summaries and a global user portrait. Retrieval uses FAISS.
- **Forgetting:** retention `R = e^{−t/S}`.
  - S starts at 1.
  - On recall, **S += 1 and t is reset to 0**.
  - The authors call it "exploratory and highly simplified".
- **Evidence:**
  - 194 hand-written probing questions (97 English, 97 Chinese), labelled by humans for retrieval accuracy, correctness and coherence.
  - English retrieval accuracy (Table 2): SiliconFriend ChatGLM 0.809, BELLE 0.814, ChatGPT 0.763. Correctness for the same three: 0.438, 0.479, 0.716.
  - I found **no ablation that isolates the forgetting curve** and no comparison with keeping everything.

### 3.8 Reflexion (Shinn et al.)

- After a failed trial, an LLM writes a verbal self-reflection into a long-term memory window of the last **Ω = 1–3** reflections (§3). The scope is retries of *the same task*, not transfer across tasks.
- **Evidence:**
  - HumanEval pass@1 91% vs GPT-4's 80%.
  - +22% absolute on AlfWorld (12 steps).
  - +20% on HotpotQA and up to +11% on HumanEval over baselines.
- **Failure mode the authors report:** reflection is only as good as the evaluator. For MBPP the self-generated tests had a 16.3% false-positive rate, against 1.4% for HumanEval.

### 3.9 ExpeL (Zhao et al., AAAI-24)

- **Two-part memory:**
  - an experience pool of successful trajectories, retrieved by Faiss top-k task similarity
  - an insight list maintained by LLM operations **ADD / EDIT / UPVOTE / DOWNVOTE**
- Each insight starts with importance count 2. UPVOTE and EDIT raise it, DOWNVOTE lowers it, and at **0 the insight is removed** (§4.2). This is an explicit voting lifecycle for learned rules.
- **Evidence (success rates at the final round):**

  | Domain | Insights only | Retrieve only |
  |---|---|---|
  | HotpotQA | 36% | 31% |
  | ALFWorld | 50% | **55%** |
  | WebShop | 37% | 38% |

  - **On ALFWorld, raw trajectory retrieval beats abstracted insights.** The full ExpeL beats both.
  - Transfer from HotpotQA to FEVER: ExpeL Transfer 70%.
- **Limits:** insights carry no source pointers, and votes are LLM judgments, not verified outcomes.

### 3.10 Agent Workflow Memory (Wang et al., ICML 2025)

- An LM induces reusable "workflows" (abstract sub-routines with example-specific values removed) from trajectories.
  - Offline: from training examples.
  - Online: from the agent's own test trajectories that an **LM evaluator judges successful** (§2.3; Pan et al. 2024 evaluator).
- **Evidence:**
  - Relative success +24.6% on Mind2Web and +51.1% on WebArena.
  - WebArena success rate 35.5 vs BrowserGym 23.5 and WebArena baseline 14.9.
- **Rule-based induction vs LM induction:**
  - WebArena: comparable ("0.1 gap in success rate"; the LM version uses 0.4 fewer steps).
  - Mind2Web cross-task: rule-based step success rate 43.4 / SR 2.0, LM-based 45.1 / 4.8.
  - Lesson: **deterministic induction gets most of the WebArena gain.**
- **Limits:** a wrong evaluator verdict produces a wrong workflow. The authors note that bad training examples "can lead to incorrect workflows that degrade model performance".

### 3.11 Voyager (Wang et al., TMLR 2024)

- The skill library stores **executable JavaScript programs**. A skill is added only after GPT-4 self-verification confirms the task succeeded. Skills are indexed by an embedding of their LLM-written description, and the top 5 are retrieved by task and environment feedback.
- **Evidence:**
  - 3.3× more unique items, 2.3× longer distances, tech-tree milestones up to 15.3× faster than prior SOTA.
  - Ablation without the skill library: reaches iron, but diamond 0/3, against 1/3 for full Voyager.
- **Limits:** success is decided by the same LLM family (self-verification), and the environment is Minecraft only.

### 3.12 LongMemEval (benchmark design findings that bear on "raw vs extracted")

- 500 curated questions covering five abilities: information extraction, multi-session reasoning, temporal reasoning, knowledge updates and abstention. Commercial assistants and long-context LLMs show about a **30% accuracy drop** across sustained interactions.
- **Design findings (§5, authors' controlled experiments):**
  - *Value granularity:* storing **rounds** beats storing sessions. "Further compression into individual user facts harms overall performance due to information loss", although it helps multi-session reasoning.
  - *Keys:* summaries, keyphrases or facts used *alone* as keys do not beat the raw value. **Fact-augmented key expansion** (facts appended to the raw value as the index key, with the raw value still returned) improves recall@k by **9.4%** and final accuracy by **5.4%** on average.
  - *Time-aware query expansion* narrows the search to a time range and helps temporal questions.
- Of all the evidence here, this is the cleanest. It isolates "derived text as an index" from "derived text as the stored truth".

---

## 4. Cross-cutting findings

### 4.1 Extracted or summarized memory vs raw history

| Evidence | Raw wins | Extracted wins | Note |
|---|---|---|---|
| DMR (Zep re-run) | Full context 94.4–98.0% vs MemGPT 93.4% | — | MemGPT's large gain was over *recursive summaries* (35.3%) |
| LoCoMo (Mem0 paper) | Full context 72.90 vs Mem0g 68.44 / Mem0 66.88 | Cost: ~91% lower p95 latency, >90% fewer tokens | Conversations of 16–26k tokens fit in context |
| LoCoMo (Letta blog) | Raw file + grep/semantic search: 74.0 | — | Agentic, iterative search over raw text |
| A-Mem paper (GPT-4o) | Full history wins Single-Hop and Adversarial | A-Mem wins Temporal and Multi-Hop | Adversarial scoring was wrong (authors' commit `b31a1dd`) |
| LongMemEval (Zep paper) | single-session-assistant −9% / −18% with Zep | +18.5% overall with gpt-4o; big gains on temporal and multi-session | Context is 115k tokens, where full context degrades |
| LongMemEval (benchmark paper) | Fact-only values hurt overall | Facts as *extra keys* over raw values: +9.4% recall@k, +5.4% accuracy | Best of both: derived index, raw value |
| ExpeL | Raw trajectories beat insights on ALFWorld (55 vs 50) | Insights beat raw on HotpotQA (36 vs 31) | Depends on the task; the combination is best |
| HippoRAG 2 | Dense raw-passage retrieval beats HippoRAG 1 / GraphRAG / RAPTOR on simple QA | Graph helps multi-hop and associative questions | Keep raw passages first-class |
| Mem0 v3 | — | Vendor claims a large gain after *removing* UPDATE/DELETE | `[UNVERIFIED]` platform numbers; but it shows the vendor's own direction |

**Synthesis `[INFERENCE]`.** No primary source shows that extracted memory *replacing* raw history improves correctness when the raw history can be searched. Extraction wins on (a) cost and latency, and (b) long horizons where the raw history no longer fits or full-context reading degrades. Extraction loses facts that are not about the user, such as assistant and tool statements. The best-supported design keeps raw evidence as the stored value and uses derived text (facts, summaries, entities, timestamps) as *index keys and navigation aids*.

### 4.2 Updates, invalidation and time

| System | Operation | Destroys information? | Valid-time model | Read-time handling |
|---|---|---|---|---|
| Mem0 ≤ v2 | LLM UPDATE / DELETE | Yes in the store (the history table keeps text) | No | Only the current text |
| Mem0g 1.0.0 | LLM delete-relation, then Cypher `DELETE r` | Yes (soft delete since 2026-03) | No | — |
| Mem0 v3 | ADD only | No | Only text ("changed from X to Y") | Hybrid score with no time term in OSS |
| Graphiti | LLM `contradicted_facts`, then set `invalid_at` / `expired_at` | No | Bi-temporal (event time + transaction time) | Not filtered by default; caller decides |
| Letta | Agent rewrites the block | Yes in the block (checkpoints and git keep history) | No | Only the current block |
| A-Mem | LLM overwrites neighbour tags and context | Yes (no history; `evolution_history` never written) | No | — |
| ExpeL | Votes; removal at 0 | Yes | No | — |
| Generative Agents / MemoryBank | Decay only affects ranking or retention | MemoryBank: forgetting by retention | No | Recency term |

Failure modes seen in source or papers:
- **Over-merging and wrong targets.** A-Mem evolution writes to the wrong notes (index bug). Mem0 UPDATE merges "complementary" text with no record of which source contributed which part.
- **Hallucinated memory.**
  - Generative Agents "embellish".
  - Mem0 swaps UUIDs for integers "to reduce hallucinations", i.e. LLMs invented IDs.
  - Graphiti range-checks LLM indexes and logs invalid ones.
  - A-Mem's authors added an `invalid_link` failure counter.
- **Lost provenance.**
  - Mem0: no message id on facts.
  - A-Mem: no source on derived fields.
  - Letta: free-text blocks; reflection keeps only commit-level transcript lists.
  - **Only Graphiti binds each derived fact to supporting raw episodes and garbage-collects on source removal.**
- **Silent failure absorption.**
  - The A-Mem reproduction layer turned LLM errors into empty metadata. The authors later counted these in `FAILURES`.
  - Mem0's old `return []` on LLM failure hid outages. The current code raises `LLMError`, as its comment at `main.py:964-970` explains.

### 4.3 Cost per operation (LLM calls; embeddings not counted)

| System | Write | Read |
|---|---|---|
| Letta V1 core / archival | 1 agent step per tool call | 1 agent step per search |
| Letta sleep-time / reflection | 1 full agent run per N turns or per compaction | 0 (memory is in the prompt) |
| A-Mem | 2 (analyze + evolve) per note | 0 in the library (`[INFERENCE]` the paper's QA loop also asks an LLM for keywords) |
| Mem0 ≤ v2 vector | 2 (extract + update decision) | 0 |
| Mem0 ≤ v2 graph | +3 (entities, relations, deletes) | +1 (query entities) |
| Mem0 v3 | 1 | 0 (spaCy + embedding + BM25) |
| Graphiti | ≥ 3 per episode, plus 1 small call per non-exact edge, plus timestamps and summaries | 0 (a cross-encoder reranker is optional) |
| HippoRAG 2 | 1 OpenIE call per passage | 1 (recognition-memory filter) |
| Generative Agents | 1 (importance) per observation, plus reflection | 0 |
| LC `recall` today | 0 | 0 (lexical; ≤ 500 candidates) |

---

## 5. Implications for LC

### 5.1 LC today (for reference; read at `d0e631d`)

- **Fields.** `recall` scores sessions over five field groups (`internal/threadctx/threadctx.go:128-165`). Each note's text is indexed together with its cite paths.

  | Field | Weight |
  |---|---|
  | user note | 4.0 |
  | goal + brief | 3.0 |
  | agent note | 2.0 |
  | resolution | 1.5 |
  | final answer | 1.0 |

- **Score:** `Σ_terms max_field_weight · ln(1 + N/df)`, multiplied by `(1 + 0.5·2^(−age_days/30))`, multiplied by 1.15 if the resolution is `done` (:170-257).
- **Raw messages, tool calls and tool results are not indexed**, which confirms the preliminary finding.
- Notes are agent- or user-written. They cite `path@blob` and are flagged `stale` when the blob changes (ADR-0010 D4). Note text never satisfies checks (C3).
- Experience (ADR-0023) is a verified procedural macro bound to exact tool and argument digests and to approved checks. It is not general semantic memory.

### 5.2 Real problems these systems address that LC also has

1. **Losing learned facts when the context window drops tool-call groups** (ADR-0010 Context). This is MemGPT's eviction problem. MemGPT's answer that survives scrutiny is a *searchable raw store*, not the summary.
2. **Cross-thread retrieval of facts that live only in tool output or assistant text.** Zep's −9% to −18% on single-session-assistant shows what happens when only "user facts" are kept. LC's current recall has the same blind spot for tool results and intermediate assistant reasoning text.
3. **Facts that go stale as the workspace changes.** Graphiti's bi-temporal edges and `remove_episode` are the closest external analogue to LC's blob-based `stale` flag and to ADR-0023's "source change triggers invalidation".
4. **Rising cost of long histories.** Every vendor's real win is cost and latency, not accuracy.

### 5.3 What LC should learn (mechanisms, not code)

- **L1. Derived text is an index key, raw evidence is the value.**
  - LongMemEval: fact-augmented keys give +9.4% recall@k and +5.4% accuracy.
  - HippoRAG 2: passage nodes stay first-class.
  - For LC: index tool results, assistant messages and notes as keys that point to `session/seq` rows. Return locators plus snippets, never a paraphrase as truth. This matches ADR-0010's "no summary replaces transcript rows".
- **L2. Every derived claim records a supporting-evidence set** (Graphiti `EntityEdge.episodes`).
  - When a supporting source is removed or revised, recompute support. A claim with an empty support set is withdrawn; a claim with remaining support stays.
  - This is stronger than "stale when the cited path changed": it handles several sources and partial revocation.
  - LC's note cites (≤ 4 `path@blob`) are a one-hop version. Transcript sequence locators would extend them to non-file evidence.
- **L3. Append-only with valid-time and transaction-time, never an in-place UPDATE/DELETE chosen by an LLM.**
  - Evidence that LLM-decided destructive updates are fragile:
    - Mem0 abandoned UPDATE/DELETE.
    - Mem0g's paper described soft invalidation while the code hard-deleted.
    - A-Mem overwrote the wrong notes.
  - Keep two times: when the fact held, and when LC learned or retracted it. Let readers ask "as of" questions.
  - ADR-0023 already forbids lossy merging and destructive LRU/TTL eviction. External evidence supports that stance.
- **L4. Contradiction detection may be model-assisted, but applying it must be deterministic and reviewable.**
  - In Graphiti the LLM only nominates `contradicted_facts`, the indexes are range-checked, and invalidation follows fixed date rules.
  - LC should keep "nominate" separate from "apply" and record why each invalidation happened. Note Graphiti's silent no-op when dates are missing: LC should surface that state as `conflict/unknown`, which matches ADR-0023's "equal supported conflicting claims remain conflict".
- **L5. Show the model only identifiers it was given, and validate every identifier it returns** (Mem0 index mapping, Graphiti range checks, A-Mem's `invalid_link`). Count absorbed failures instead of hiding them.
- **L6. Fuse lexical and semantic ranks with RRF, if semantic retrieval is ever added.**
  - RRF needs no score calibration: Letta uses k = 60 with weights 0.5/0.5, Graphiti uses k = 1.
  - Mem0 v3 shows a deterministic entity channel (spaCy, no LLM) as a third signal.
  - LC's lexical scorer could add an entity/path channel deterministically, since file paths and symbols are LC's natural entities.
- **L7. Background consolidation pays off only when future queries are predictable** (sleep-time compute: gains correlate with query predictability; on SWE-Features, test-time scaling wins at high budgets). Any LC "maintainer" pass should be justified by measured reuse, not run by default.
- **L8. Abstract and raw memory complement each other** (ExpeL: insights win on reasoning-heavy HotpotQA, raw trajectories win on action-heavy ALFWorld). LC's exact-action Experience is the "raw trajectory" end. Abstract procedural hints are a separate, testable hypothesis, not a replacement.
- **L9. Make lifecycle counters explicit and evidence-based** (ExpeL votes, MemoryBank strength). LC should derive counts from verified adoption and outcome receipts, as Experience already does, never from LLM votes or retrieval frequency.

### 5.4 What LC should NOT adopt, and why

| Do not adopt | Why |
|---|---|
| LLM-chosen UPDATE/DELETE over stored facts (Mem0 ≤ v2, Mem0g) | Destroys evidence. The vendor removed it. The paper and code disagreed on soft vs hard delete. Conflicts with ADR-0023 (no lossy merging; old cannot overwrite new). |
| LLM rewriting of neighbouring memories ("memory evolution", A-Mem) | No provenance or history. The reference code had targeting bugs. Ablation gains are measured against a weak baseline, and the adversarial scoring was wrong. |
| Recursive summaries as the stored record (MemGPT queue summary as truth) | The DMR re-run shows summaries lose to raw (78.6% vs 94.4%). ADR-0010 already says no summary replaces rows. |
| Agent-edited free-text core memory as authority (Letta blocks, sleep-time agent) | The agent marks its own homework. Nothing binds claims to sources. Contradictions are resolved by prompt ("latest wins"). Conflicts with ADR-0023 "no model self-verification". |
| Importance scores, retrieval counts or recency as authority (Generative Agents, MemoryBank) | ADR-0023: rank, frequency, importance and confidence do not replace evidence. Recency decay can bury low-frequency safety and counterexample knowledge. |
| Per-turn automatic injection of retrieved memory | Not measured in any source here for coding agents. ADR-0010 already rejected it on cost. |
| Self-verification as the gate for learned skills or workflows (Voyager, AWM online, Reflexion tests) | Evaluator errors become memory (Reflexion MBPP: 16.3% false-positive tests). LC requires host-approved checks. |
| Taking vendor LoCoMo or LongMemEval numbers as design evidence | Disputed harnesses. Category-5 scoring bug. Platform-only optimizations. Full context or raw grep matches or beats them on LoCoMo. |
| A knowledge-graph store as the first step | Index cost (Zep's graph over 600k tokens vs 26k raw, as Mem0 measured it). Several LLM calls per write. Freshness lag. HippoRAG 1 / GraphRAG lose to dense raw retrieval on simple QA. LC's natural entities (paths, symbols, commits) can be indexed deterministically. |

### 5.5 Is LLM-based extraction needed?

- **Retrieval coverage: no.** Raw store plus lexical/semantic search plus agentic querying is competitive (Letta 74.0 on LoCoMo; full context 72.9). Deterministic entity extraction (Mem0 v3 spaCy; Graphiti MinHash and exact dedup before any LLM) already covers much of the indexing.
- **Long-horizon multi-session and temporal synthesis: maybe.** Zep +38% on temporal; LongMemEval fact keys help multi-session. Even there, the evidence favors facts as *additional keys* over raw values.
- **Cost if added:** at least one model call per write, and an unverified derived claim that needs a validation path (ADR-0023). LC's current recall costs 0 calls.

### 5.6 Falsifiable hypotheses LC could test offline

Each test uses recorded LC transcripts and deterministic providers unless noted otherwise.

| ID | Hypothesis | Setup | Metric and pass/fail |
|---|---|---|---|
| H1 | Adding raw tool-result and assistant-text rows (as locators) to `recall` candidates raises recall of facts that live only in tool output, without hurting current queries | Build ≥ 50 "where did we learn X" queries from existing threads, each labelled with gold `session/seq`. Compare current field-only recall with field+raw lexical recall. | recall@5 of the gold locator must improve by ≥ an agreed margin; regression on current goal/notes queries ≤ 1 hit; p95 latency ≤ budget over ≤ 500 sessions |
| H2 | Using notes as *keys* over raw values beats returning notes as values (a LongMemEval replication) | Same query set: (a) notes only, (b) raw rows only, (c) raw rows indexed with their linked notes' text | Answer locator recall@k; (c) > max(a, b) or the hypothesis is rejected |
| H3 | Append-only with valid-time supersession answers "current state" questions as well as in-place update, with zero lost history | Synthetic workspace change log (edits, reverts, deletions) with facts derived per commit; both strategies replayed deterministically | Current-state accuracy (equal or better) and as-of-past accuracy (append-only must be 100%; in-place is expected to fail) |
| H4 | Multi-source support sets (L2) withdraw exactly the claims that lost all support when a source is revoked | Fixtures with claims supported by 1, 2 or 3 sources; revoke subsets | Precision and recall of withdrawal = 1.0; no claim with remaining support withdrawn; no orphan claim survives |
| H5 | Deterministic entity/path indexing reaches ≥ X% of an LLM extractor's recall at 0 model calls | Path, symbol and commit extraction vs LLM-extracted facts. The LLM arm needs a one-off approved model budget, or reuse of previously recorded outputs. | Recall ratio and calls per write; the decision threshold is fixed before the run |
| H6 | An LLM extractor applied to LC transcripts produces unsupported claims at a measurable rate | Recorded extractor outputs; a deterministic entailment proxy (cited span must contain the key tokens) plus a manual audit sample | Unsupported-claim rate. Any non-trivial rate means extraction output must remain candidate-only. |
| H7 | A recency boost buries low-frequency counterexample or safety notes | Fixture: old counterexample note vs many recent similar notes | Rank of the counterexample under the current `(1 + 0.5·2^(−age/30))` boost vs no boost. Must stay in the top k when relevant. |
| H8 | Precomputed thread digests (sleep-time style) reduce continuation tokens only for predictable follow-ups | Split continuation tasks into "predictable" (same objective) and "novel" | Token delta and success delta per split; benefit expected only in the predictable split |
| H9 | Contradictions flagged without dates are reported as `conflict`, not silently ignored | Fixture with undated contradictory claims | 100% surfaced as conflict/unknown (fixes the Graphiti gap) |

---

## 6. Open questions and unverified items

1. **Mem0 v3 numbers** (LoCoMo 92.5, LongMemEval 94.4, BEAM) are self-reported on the managed platform with top-200 retrieval. `mem0ai/memory-benchmarks` was not cloned or inspected `[UNVERIFIED]`. I also did not check whether category 5 is excluded there.
2. **Zep's corrected LoCoMo 75.14** and the later "80% at <200 ms" (linked from the blog) were not re-run. The harness at `getzep/zep-papers` was not inspected `[UNVERIFIED]`. The blog subtitle (24%) and corrected body (10%) disagree.
3. **Mem0's MemGPT/Letta numbers** (blog): Letta's issue #3004 asked how they were produced, and the issue body shows no answer. The issue is closed; I did not read its comment thread.
4. **Letta's 74.0% LoCoMo** comes from a blog post with a linked harness (`letta-leaderboard/.../locomo_benchmark.py`), not inspected `[UNVERIFIED]`. It used tool rules that constrain the agent.
5. Whether the A-Mem NeurIPS camera-ready numbers were produced before or after the bugs fixed in `b31a1dd`:
   - The category-5 reference bug affected the paper's numbers, per the commit.
   - The `import re` bug was introduced on 2025-12-28, after the paper.
   - Whether the agiresearch/A-mem `update_neighbor` index bug existed in the paper's reproduction code at submission time is `[UNVERIFIED]`. The fix commit implies the reproduction layer had a related problem.
6. Graphiti: I did not confirm whether removing an episode restores edges its facts had invalidated. I saw no such code in `remove_episode` `[INFERENCE]`.
7. Generative Agents, Voyager, Reflexion, ExpeL and AWM: evaluated from papers only. Their code was not read.
8. Reflexion's venue (NeurIPS 2023) and LoCoMo's venue (ACL 2024) are not confirmed from primary sources here.
9. Mem0 v3 "temporal reasoning" retrieval: the OSS `score_and_rank` has no time term. Platform behaviour is `[UNVERIFIED]`.
10. No source evaluated memory for **coding agents** on workspace-changing tasks. All benchmarks here are conversational QA, web navigation, Minecraft or math. Transfer to LC's setting is `[INFERENCE]`, and that is why section 5.6 asks for LC's own offline tests.

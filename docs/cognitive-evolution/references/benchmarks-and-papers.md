# Long-term memory benchmarks and experience-reuse papers: verified reference note

Research input for the Cognitive Evolution program. This is not a design decision.
Author: `BenchmarksPapersResearch` agent, 2026-12-01. Working dir: `/tmp/lc-cogevo-research/BenchmarksPapersResearch/` (PDFs as `<arxiv-id>.pdf/.txt`, clones under `repos/`).

Conventions: numbers come from the paper PDF text (pymupdf extraction) or repo files, unless marked otherwise. `[INFERENCE]` means my own reasoning, not something the source states. `[UNVERIFIED]` means I could not check it. Table cells came from PDF text extraction. Column order was rebuilt from the table headers. Where the order was ambiguous, I say so.

---

## 1. Scope and sources

| # | Item | Primary URL | Version / commit | License | How verified |
|---|---|---|---|---|---|
| 1 | **LongMemEval**: Wu, Wang, Yu, Zhang, Chang, Yu. *LongMemEval: Benchmarking Chat Assistants on Long-Term Interactive Memory*. ICLR 2025 | arXiv:2410.10813 (v2, 2025-03-04); github.com/xiaowu0162/LongMemEval | repo `9e0b455f4ef0e2ab8f2e582289761153549043fc` (2026-05-11) | MIT (repo `LICENSE`); history uses ShareGPT (Apache-2.0) and UltraChat (MIT) | Full PDF read (main text plus App. A.3, A.4, B, E.1–E.5); repo README and tree listed |
| 2 | **LoCoMo**: Maharana, Lee, Tulyakov, Bansal, Barbieri, Fang. *Evaluating Very Long-Term Conversational Memory of LLM Agents*. ACL 2024 | arXiv:2402.17753; github.com/snap-research/locomo | repo `3eb6f2c585f5e1699204e3c3bdf7adc5c28cb376` (2024-08-12) | CC BY-NC 4.0 (`LICENSE.txt`) | PDF §3–6 read; `data/locomo10.json` parsed; `task_eval/evaluation.py`, `task_eval/gpt_utils.py` read |
| 3 | **BEAM / LIGHT**: Tavakoli, Salemi, Ye, Abdalla, Zamani, Mitchell. *Beyond a Million Tokens: Benchmarking and Enhancing Long-Term Memory in LLMs*. ICLR 2026 | arXiv:2510.27246 (v2, 2026-02-21); github.com/mohammadtavakoli78/BEAM; HF `Mohammadta/BEAM`, `Mohammadta/BEAM-10M` | repo `b2da22eac88bb0874c64665f13457eb99835774a` (2026-08-30) | MIT (repo `LICENSE`, read via `git show`; the working-tree checkout failed) | PDF §2–4 and App. B, C.2–C.5 read; Table 1 parsed in full; README read |
| 4 | **MemoryAgentBench**: Hu, Wang, McAuley. *Evaluating Memory in LLM Agents via Incremental Multi-Turn Interactions*. ICLR 2026 | arXiv:2507.05257 (v4, 2026-06-28); github.com/HUST-AI-HYZ/MemoryAgentBench | repo `538026089d1a8a8eff05121d0db89b388f360eba` (2026-09-25) | MIT | PDF §1–4 read; Table 3 parsed; repo tree listed (code not inspected) |
| 5 | **Mem0** paper: Chhikara, Khant, Aryan, Singh, Yadav. *Mem0: Building Production-Ready AI Agents with Scalable Long-Term Memory* | arXiv:2504.19413 (v1, 2025-04-28); github.com/mem0ai/mem0 | repo `cae3d8cda89437863e047a311688d7f44cceef60` (2026-11-27) | Apache-2.0 | PDF §3–4, Table 2 read. Venue: arXiv only (no venue on the abs page). `evaluation/` code not inspected |
| 6 | **Zep** paper: Rasmussen, Paliychuk, Beauvais, Ryan, Chalef. *Zep: A Temporal Knowledge Graph Architecture for Agent Memory* | arXiv:2501.13956; github.com/getzep/zep-papers | repo `4b7f26cc76cca20743314ba9acb8c2cb6adc42f6` (2025-07-11) | CC BY-NC-SA 4.0 | PDF §4 (DMR and LongMemEval tables) read |
| 7 | **LoCoMo evaluation dispute** (Zep blog; Mem0 issue; Letta blog) | blog.getzep.com/lies-damn-lies-statistics-is-mem0-really-sota-in-agent-memory (2025-05-06, corrected later); github.com/getzep/zep-papers/issues/5; letta.com/blog/benchmarking-ai-agent-memory (2025-08-12) | as fetched 2026-12-01 | n/a (vendor posts) | All three pages read in full. Vendor claims are reported as claims |
| 8 | **Agent Workflow Memory (AWM)**: Wang, Mao, Fried, Neubig | arXiv:2409.07429 (v1, 2024-09-11); github.com/zorazrw/agent-workflow-memory | repo `8c0ff8cd11d648c8fceb99e4e42f37e3b75381b1` (2025-12-22) | Apache-2.0 | PDF §2–3 read. Venue `[UNVERIFIED]` (abs page has no comment; ReasoningBank cites it as 2025) |
| 9 | **ExpeL**: Zhao, Huang, Xu, Lin, Liu, Huang. *ExpeL: LLM Agents Are Experiential Learners*. AAAI-24 | arXiv:2308.10144 (v3); github.com/LeapLabTHU/ExpeL | repo `e41ec9a24823e7b560c561ab191441b56d9bcefc` (2024-12-20) | Apache-2.0 | PDF §4–5, Tables 1–3 read |
| 10 | **SWE-Exp**: Chen, Lin, Shi, Lian, Gu, Yun, Chen, Cao, Liu, Xia, Wang. *SWE-Exp: Experience-Driven Software Issue Resolution* | arXiv:2507.23361 (v2, 2026-02-02) | code at an anonymous link `[UNVERIFIED]`, not cloned | arXiv CC BY 4.0 (paper) | PDF §4–6 read (Tables 1–3, §6.1 leakage, §6.2) |
| 11 | **ReasoningBank**: Ouyang, Yan, Hsu, … Lee, Pfister. *ReasoningBank: Scaling Agent Self-Evolving with Reasoning Memory*. ICLR 2026 | arXiv:2509.25140 (v2, 2026-03-16); github.com/google-research/reasoning-bank | not cloned | `[UNVERIFIED]` | PDF §3–4, App. B.2, C, limitations read |
| 12 | **MemoryCode**: Rakotonirina, Hamdy, Campos, Weber, Testoni, Fadaee, Pezzelle, Del Tredici. *From Tools to Teammates: Evaluating LLMs in Multi-Session Coding Interactions*. ACL 2025 | arXiv:2502.13791 (v2); github.com/Cohere-Labs-Community/MemoryCode | not cloned | `[UNVERIFIED]` | PDF §4–6 read |
| 13 | **Survey**: Hu, Liu, Yue, Zhang, … Yan. *Memory in the Age of AI Agents* (HTML title adds "A Survey: Forms, Functions and Dynamics") | arXiv:2512.13564 (v2, 2026-01-13) | – | CC BY 4.0 | Abstract, TOC and benchmark section headings only. Used for taxonomy only |
| 14 | **SWE-Bench-CL**: Joshi, Chowdhury, Uysal. *SWE-Bench-CL: Continual Learning for Coding Agents* | arXiv:2507.00014 | – | arXiv CC BY 4.0 | Abstract only. It proposes a protocol and metrics. Whether it reports memory-on vs memory-off results is `[UNVERIFIED]` |
| – | MemGPT (Packer et al., arXiv:2310.08560) | – | – | – | Cited only for the origin of DMR, through Zep's paper; not read further |
| – | LC context: ADR-0010, `EXPERIENCE_LEARNING_DESIGN.md`, ADR-0023 | LumenCortex-Core main checkout | read 2026-12-01 | – | Read in full (read-only) |

No paid model or API calls were made. Nothing was executed against any model.

---

## 2. Long-term conversational memory benchmarks

### 2.1 LongMemEval (ICLR 2025)

**Problem.** Earlier benchmarks are short, or human–human, or do not test assistant-side recall, knowledge updates, or temporal metadata. LongMemEval targets user–assistant task-oriented chat. Histories are long and of configurable length.

**Construction** (§3.2, Fig. 2, App. A).
- An ontology of 164 user attributes in 5 categories. Llama 3 70B Instruct writes attribute-focused background paragraphs and proposes seed QA pairs. **Human experts filter and rewrite every question** and split each answer into evidence statements, with optional timestamps.
- Each evidence statement goes into its own *evidence session*, generated by self-chat. The simulated user is told to reveal the fact **indirectly**, e.g. while asking about car insurance. Sessions are screened and edited by hand. Evidence positions are annotated per round (App. Fig. 9c: most evidence sits in early rounds).
- At test time, evidence sessions are inserted at random into filler. The filler comes from non-conflicting simulated sessions plus ShareGPT and UltraChat. Every session gets a plausible timestamp.
- **LongMemEval_S**: about 115k tokens per question (about 50 sessions). **LongMemEval_M**: 500 sessions, about 1.5M tokens. 500 questions; up to 6 evidence sessions per question.
- **7 question types → 5 abilities.** single-session-user / single-session-assistant / single-session-preference (IE), multi-session (MR), knowledge-update (KU), temporal-reasoning (TR). Separately, **30 questions** were rewritten as false-premise **abstention** (ABS) items. Type mix (Fig. 9a, PDF-extracted, mapping by legend order): ssu 14%, ssa 11%, ssp 6%, MR 27%, KU 16%, TR 27%.
- Repo news says a **cleaned** release (2025-09, `longmemeval-cleaned` on HF) removed history sessions that interfered with answer correctness. Paper numbers predate the cleanup. A `LongMemEval-V2` ("long-term memory in agentic context", 2026-05) is announced in the README. Its content is `[UNVERIFIED]`.

**Metrics** (§3.3, App. A.4).
- QA uses a GPT-4o judge with **type-specific prompts**. Examples: off-by-one days are not penalised for TR. For KU, an answer that also mentions old information is correct if the updated answer is present.
- Judge-vs-expert agreement is 0.97–0.98 overall (Table 6). It is lowest on preference (0.90) and abstention (0.90–0.97).
- Retrieval uses **Recall@k and NDCG@k** against human-annotated evidence locations. App. E.5 calls this "strict": every evidence item must be retrieved.

**Pilot results** (Fig. 3).

| Setting | Number |
|---|---|
| ChatGPT (GPT-4o) online memory, 97 questions, 3–6 sessions | 0.577 vs offline reading of the same history with GPT-4o 0.918 (−37%); Coze (GPT-4o) 0.330 (−64%) |
| Long-context GPT-4o, oracle sessions → full S (no CoN) | 0.870 → 0.606 (−30.3%) |
| … with Chain-of-Note | 0.924 → 0.640 |
| Llama 3.1 70B, oracle → S (no CoN / CoN) | 0.744 → 0.334 / 0.848 → 0.286 |
| Llama 3.2 3B, oracle → S long context (App. Table 8) | 0.522 → 0.008. With round-level RAG on M: 0.466 |

Failure modes seen in the human study (App. B): ChatGPT records facts but **overwrites or modifies them when it compresses history**; Coze **fails to record indirectly stated facts**.

**Design-space study** (§4–5). The memory is modelled as a key-value store with three stages: indexing, retrieval, reading. There are four control points: value, key, query, reading strategy. Setup:
- Retriever: Stella V5 1.5B (dense).
- Index-time extraction: Llama 3.1 8B.
- Keys built from sessions or rounds use **user-side utterances only**.
- Retrieved items are **sorted by timestamp** before reading.
- CoN plus JSON is on by default.

| Control point | Finding (numbers on LongMemEval_M unless noted) |
|---|---|
| **Value granularity** (Fig. 5, budget-aware) | **Round > session** for a GPT-4o reader; about equal for Llama 8B. Replacing values with **session summaries or extracted facts lowers overall QA** through information loss. **Exception: multi-session questions**, where fact values help. Reader capacity sets the budget: Llama 8B falls sharply beyond about 3k retrieved tokens, while GPT-4o keeps improving past 20k. The figure's exact values are not in the text extraction. |
| **Key design** (Table 3) | Value = round, Recall@5/@10: K=V 0.582/0.692; **K=V+fact 0.644/0.784**; K=fact alone 0.530/0.654; K=keyphrase 0.282/0.392. GPT-4o top-10 QA: 0.670 (K=V) → 0.720 (K=V+fact). Value = session: K=V 0.706/0.783; **K=V+fact 0.732/0.862**; K=summary 0.572/0.648. Paper's average over models: **+9.4% recall@k, +5.4% QA accuracy**. **A condensed key alone is worse than the raw value as key.** The gain comes from *document expansion*: condensed text concatenated with the original. |
| Key merging vs rank merging (App. E.3, Table 10) | A separate index per key type, merged by rank, **underperforms** concatenated keys. The authors' explanation: the index grows m+1 times. |
| Retriever (App. E.2, Table 9) | Session, K=V, R@5: BM25 0.634, Contriever 0.723, Stella 0.720. Round, K=V, R@5: BM25 0.472, Contriever 0.589, Stella 0.660. Dense beats BM25 here, and V+fact expansion helps BM25 too (session R@5 0.683). |
| **Time-aware query expansion** (Table 4, TR subset) | Values are indexed with event dates; an LLM extracts a time range from the query and filters candidates. Round, K=V+fact, Recall@10: 0.550 → **0.722** with a GPT-4o extractor; 0.570 with a Llama 8B extractor. The paper reports +11.3% (round) and +6.8% (session) average recall gain. **A weak extractor invents time ranges** for questions without temporal cues and prunes away the evidence (App. E.4, Table 11: 3 of 4 examples are false positives for Llama 8B; GPT-4o correctly abstains). |
| **Reading strategy** (Fig. 6, oracle retrieval) | NL+direct / JSON+direct / NL+CoN / **JSON+CoN**. GPT-4o 0.862/0.822/0.910/**0.924**; Llama 70B 0.762/0.744/0.800/**0.848**; Llama 8B 0.710/0.746/0.710/**0.756**. Even with perfect recall, reading strategy moves accuracy by up to about 10 points. JSON helps only together with CoN. |
| Error split (App. E.5, Fig. 14; best config, top-10) | Correct-retrieval-but-wrong-answer is 15–19% of all instances and 40–50% of errors, per the text. Correct answers need correct retrieval about 90% of the time. Most of the remaining ~10% are **KU** questions where only the updated fact was retrieved, not the superseded one; the strict metric counts these as retrieval failures. |

**Evidence quality.** Strong for a memory benchmark: human-written questions, human-edited evidence, a judge validated against humans, ablations across 3 or more readers and 3 retrievers. Caveats:
- Synthetic personal-life content.
- Filler is topically unrelated, so evidence may be easy to separate. BEAM makes this criticism (§2.3).
- Abstention has only 30 items.
- The M setting uses one question per history. MemoryAgentBench's LME(S*) re-packs 300 questions into 5 histories.
- The judge is GPT-4o, so evaluation depends on a model.

**What it implies for a coding agent.** [INFERENCE throughout.]
- (a) Granularity: storing only compressed artifacts, such as LC's notes and final answer, should lose detail questions ("what error string", "which flag"). Compressed artifacts help aggregation questions ("what have we tried across threads").
- (b) The best-tested design keeps the **raw unit as value** and uses extracted facts **only to expand the key**.
- (c) Temporal filtering helps only with a reliable range extractor. Otherwise it silently removes recall.
- (d) Answering from retrieved items is a second failure point. A structured note-then-answer read helps.

**What it does not imply.**
- Chat-assistant personal facts are not code-state facts.
- Results are for single-query retrieval with a fixed top-k, not agentic iterative search.
- There is no tool output in the history.

### 2.2 LoCoMo (ACL 2024)

**Construction** (§3).
- Two LLM agents with personas from MSC, plus a **temporal event graph** per agent: causally linked life events over months.
- Sessions are generated with a "reflect and respond" memory loop: session summaries plus observations extracted per turn. Image sharing goes through web-searched images with BLIP captions.
- Human annotators then fix long-range inconsistencies and check grounding to the events.
- Paper: **50 conversations**, about 300 turns and **about 9K tokens** average, up to 35 sessions.
- **Released data (`data/locomo10.json`): only 10 conversations.** The README says it keeps "the longest conversations with high-quality annotations". My parse: 19–32 sessions and 369–689 turns per conversation, **1,986 QA items**. Mem0 reports about 26K tokens per conversation for this subset.
- Each QA item has evidence dialog IDs (e.g. `D2:8`). 4 items lack evidence.

**QA categories, paper vs code.** The paper lists single-hop, multi-hop, temporal, open-domain/commonsense, adversarial. **The integer `category` in the released JSON does not follow the paper's order.**
- `task_eval/gpt_utils.py:243` appends "Use DATE of CONVERSATION" for **category 2**, so 2 = temporal.
- `evaluation.py:209–217` comments: categories 2, 3, 4 are "single-hop, temporal, open-domain"; category 1 is "multi-hop" with sub-answer F1; category 5 is adversarial.
- Data examples: cat 4 "What did the charity race raise awareness for?" (single-hop); cat 3 "What fields would Caroline be likely to pursue…" (commonsense inference).
- Resulting mapping [INFERENCE from code plus samples]: **1 = multi-hop, 2 = temporal, 3 = open-domain/commonsense, 4 = single-hop, 5 = adversarial**.
- Counts: 1:282, 2:321, 3:96, 4:841, 5:446.
- Downstream papers that report "single-hop" etc. may map these differently. Treat their per-category numbers with care.

**Adversarial (cat 5) is not free-form abstention in the official code.**
- In the data, 444 of 446 cat-5 items have only an `adversarial_answer`, a plausible wrong answer, and no `answer`.
- `gpt_utils.py:245–250` turns each one into a **two-option multiple choice**: "Not mentioned in the conversation" vs the adversarial answer, in random order.
- `evaluation.py:217–220` scores 1 if the output contains "no information available" or "not mentioned".
- So chance level is about 50%. Mem0 and Zep both **dropped category 5** from their evaluations (§2.4).

**Metrics.** Token-level F1 against answers copied as close to verbatim as possible. The RAG baselines also report recall@k of evidence.

**Results** (Tables 2–3; reader gpt-3.5-turbo-16k, retriever DRAGON; F1 overall).

| Setting | Overall F1 | Temporal | Adversarial | Evidence recall@k |
|---|---|---|---|---|
| Human | 87.9 | 92.6 | 89.4 | – |
| gpt-3.5-turbo, 4K, truncated | 22.4 | 17.5 | 12.8 | – |
| gpt-4-turbo, 4K | 32.1 | 10.4 | 70.2 | – |
| gpt-3.5-turbo-16k, full 16K | 37.8 | 20.3 | **2.1** | – |
| RAG raw **dialog** top-5 / top-25 / top-50 | 31.7 / 35.8 / 34.8 | 21.3 / 26.2 / 24.6 | 31.9 / 23.4 / 17.0 | 58.8 / 79.9 / 84.8 |
| RAG **observations** top-5 / top-50 | **41.4** / 37.8 | 41.9 / 41.1 | 44.7 / 27.7 | 49.6 / 71.1 |
| RAG **session summaries** top-2 / top-10 | 29.9 / 31.5 | 26.9 / 29.3 | 36.2 / 40.4 | 61.5 / 90.7 |

What the authors conclude:
- Long context helps recall but **collapses on adversarial questions** (hallucination).
- Observations (extracted per-turn assertions) beat raw dialog at small k, and the gain **falls as k grows**. The authors frame this as signal-to-noise.
- Summaries reach high recall but **do not raise QA**. The authors attribute this to information loss.

Two caveats from me:
- The observation advantage is mostly temporal (41.9 vs 21.3). [INFERENCE] Observations carry session dates, while raw turns may not.
- Summary "recall" counts a hit when the summary of the right session is retrieved, which is a much easier target (footnote 7).

**Evidence quality.** One reader, one retriever, F1 metric, 10 conversations released. Third parties report data-quality problems: multimodal answers missing from captions, wrong speaker attribution, underspecified questions (Zep blog, §2.4). I did not re-verify those item by item `[UNVERIFIED]`. The conversations are short enough to fit in context.

**Implications.** For a coding agent [INFERENCE]:
- Extracted, timestamped assertions can beat raw turns at small k for temporal and single-fact questions.
- Summaries are a poor *value* even when they are a good *locator*.
- Abstention must be measured. Long context and memory systems both tend to answer anyway.

The benchmark itself is a poor fit for LC. It is human–human small talk, it is short, the category IDs are confusing, and adversarial is 2-way multiple choice.

### 2.3 BEAM and LIGHT (ICLR 2026)

**Problem.** Existing benchmarks concatenate unrelated short sessions, which makes the segments trivially separable. They are also narrow in domain and mostly test recall.

**Construction** (§2.2, App. B).
- Fully **LLM-generated** user–assistant conversations driven by a **conversation plan**: domain, title, subtopics, narratives, user profile with MBTI traits, relationship graph, and an explicit timeline.
- Question-detection and follow-up modules make the turns bidirectional.
- 10M-token chats use multiple sub-plans plus compressed summaries of earlier content.
- Probing questions are LLM-proposed per ability, with provenance (source turn IDs), then **human-validated**. Annotators write atomic "nuggets".
- **100 conversations**: 20 at 128K, 35 at 500K, 35 at 1M, 10 at 10M (README). 20 questions each (2 per ability), **2,000 questions** in total.
- Domains include general, **coding** and math topics (README).
- Human ratings of conversation quality: coherence 4.53, realism 4.57, depth 4.64 out of 5.

**Ten abilities.** Abstention, Contradiction Resolution, Event Ordering, Information Extraction, Instruction Following, Knowledge Update, Multi-hop/Multi-session reasoning, Preference Following, Summarization, Temporal Reasoning.

**Metric.**
- An LLM judge scores each nugget 0, 0.5 or 1; scores are averaged.
- Event ordering uses **Kendall tau-b** after LLM-based event alignment.

**LIGHT** (§3) has three memories:
1. **Episodic index.** After each turn, Qwen2.5-32B-AWQ extracts entity key-value pairs plus a summary. These are embedded with bge-small as **keys**. The **original dialogue segment** is the **value**. This is the same "condensed key, raw value" pattern LongMemEval found best.
2. **Working memory.** The last z turn pairs.
3. **Scratchpad.** Salient notes extracted per turn and merged. Above 30K tokens it is compressed to 15K by GPT-4.1-nano. At query time it is split into semantic chunks, and an LLM filters each chunk with a binary yes/no relevance call.

Baselines: full long context, truncated to the window at 10M; and RAG with one turn pair per document, top-5.

**Results** (Table 1, average score; columns Vanilla / RAG / LIGHT).

| Length | Qwen2.5-32B | Llama-4-Maverick | Gemini-2.0-Flash | GPT-4.1-nano |
|---|---|---|---|---|
| 100K | .280 / .269 / .311 | .240 / .323 / .358 | .242 / .280 / .294 | .239 / .309 / .345 |
| 500K | .200 / .291 / .316 | .283 / .330 / .359 | .257 / .267 / .292 | .194 / .314 / .335 |
| 1M | .193 / .285 / .309 | .259 / .307 / .336 | .199 / .271 / .284 | .191 / .302 / .336 |
| 10M | .133 / .211 / .238 | .104 / .249 / .266 | .122 / **.216 / .192** | .109 / .218 / .226 |

Per-ability observations from my parse of Table 1:
- **Contradiction resolution is about 0 everywhere**: ≤ 0.05 for every method, model and length.
- **Abstention is often worse with LIGHT than with plain RAG.** At 100K: Qwen RAG .650 vs LIGHT .475; Maverick .800 vs .600; GPT-4.1-nano .800 vs .575. At 10M: GPT-4.1-nano .650 vs .400. In App. C.5 Table 13, ReadAgent's 100K abstention is .850 vs LIGHT .475. The paper says "all methods perform strongest in abstention" but does not discuss this drop. [INFERENCE] More recalled material, especially an always-present scratchpad, makes the model more willing to answer.
- Temporal reasoning stays at ≤ 0.28 everywhere; at 10M it is ≤ 0.075.

**Ablations** (§4.2, Fig. 3, App. C).
- At 100K, removing retrieval changes nothing because the scratchpad alone is enough. At 10M every component matters: retrieval −8.5%, scratchpad −3.7%, working memory −5.7%, noise filter −8.3%.
- Retrieval budget: **K = 15 is best**; K = 20 degrades.
- **Sparse SPLADE beats dense at ≤ 1M; dense wins at 10M** (App. C.2).
- bge-large gives LIGHT larger gains than bge-small (App. C.3).

**Evidence quality.**
- Large, multi-model, with ablations.
- Questions are human-validated, but conversations are 100% synthetic and planned. Probes come from the plan, which is a possible bias toward planned facts.
- The relative-gain headlines (+155.7%) sit on low absolute scores, e.g. .104 → .266.
- Gemini at 10M is a counterexample: LIGHT < RAG.
- 10 conversations at 10M.

**Implications** [INFERENCE].
- Supports the pattern "condensed key, raw value, plus a small curated scratchpad".
- Shows that **budget K has an interior optimum**.
- Gives evidence that richer memory **can lower abstention**, so LC must measure false recall alongside recall.
- Contradiction detection is unsolved at every scale. LC's ADR-0023 invariant "equal supported conflicting claims remain conflict" should not count on LLM reading to resolve conflicts.

### 2.4 Vendor results on LoCoMo / LongMemEval and the evaluation dispute

**Mem0 paper** (arXiv:2504.19413).
- LoCoMo categories 1–4 only. Category 5 was excluded "because ground truth answers were unavailable".
- Metric: LLM-as-Judge J, 10 runs, ± SD. Tokens counted with tiktoken cl100k.

Table 2:

| Method | Context tokens | p95 total latency (s) | J |
|---|---|---|---|
| Full context | 26,031 | 17.117 | **72.90 ± 0.19** |
| Mem0g (graph) | 3,616 | 2.590 | 68.44 |
| Mem0 | 1,764 | 1.440 | 66.88 |
| Zep, as run by Mem0 | 3,911 | 2.926 | 65.99 |
| Best RAG (k=2, 256-token chunks) | – | 1.907 | 60.97 |
| LangMem | 127 | 60.40 | 58.10 |
| OpenAI memory | 4,437 | 0.889 | 52.90 |
| A-Mem | 2,520 | 4.374 | 48.38 |

**Full context beats every memory system on accuracy.** The memory systems win on tokens and latency.

**Zep paper** (arXiv:2501.13956).
- **DMR** (MemGPT's benchmark: 500 conversations × 5 sessions, ≤ 12 messages per session, 1 QA each). Full conversation gpt-4-turbo 94.4% vs MemGPT 93.4%, Zep 94.8%. gpt-4o-mini: full 98.0, Zep 98.2. Session summaries: 78.6 (gpt-4-turbo) and 88.0 (gpt-4o-mini).
- **The Zep authors themselves call DMR inadequate**: about 60 messages per conversation fits in context, and questions are single-turn fact lookups.
- **LongMemEval_S** (Dec 2024 – Jan 2025): full context gpt-4o-mini 55.4% vs Zep 63.8%; gpt-4o 60.2% vs **71.2%**. Context 115k → 1.6k tokens; latency 28.9 s → 2.58 s.
- Per type (gpt-4o), Zep **loses on single-session-assistant** (94.6 → 80.4). With gpt-4o-mini it also loses on KU (76.9 → 74.4). It gains most on preference, temporal reasoning and multi-session.
- Only 6 types are reported; **abstention is not reported**.
- Zep's full-context gpt-4o number (60.2%) matches LongMemEval's own (0.606 / 0.640).

**Dispute timeline** (vendor claims, read 2026-12-01).
- Zep blog (2025-05-06) first claimed **84%** for Zep on LoCoMo.
- Mem0's CTO (zep-papers issue #5, 2025-05-08) showed the 84% **counted category-5 correct answers in the numerator but not in the denominator**. Mem0 re-ran with Mem0's prompt and got 58.44 ± 0.20.
- Zep **accepted the arithmetic error**, corrected to **75.14 ± 0.17** (10 runs), and stood by its custom prompt. That prompt explains Zep's event-time semantics for timestamps.
- Remaining disagreements:
  - Prompt per system vs a shared prompt.
  - User-role mapping. LoCoMo has two humans, and Zep's graph assumes one user plus an assistant.
  - Timestamp injection: `created_at` field vs text prefix. Each side cites different SDK history.
  - Sequential vs parallel search latency.
- Zep's blog later reports "80% at < 200 ms" (a separate post, not read `[UNVERIFIED]`).
- **Letta blog** (2025-08-12): a gpt-4o-mini Letta agent with only file tools (`grep`, `search_files`, `open`, `close`) over the raw conversation file, with tool rules forcing it to search before answering, reached **74.0%** on LoCoMo. That exceeds Mem0's reported 68.5%.
  - Letta argues that iterative, agent-generated queries over raw history matter more than the memory structure.
  - Letta also said it could not backfill LoCoMo into MemGPT, which disputes Mem0's MemGPT numbers.
  - Its judge, category handling and run count were not checked in code (`letta-leaderboard/leaderboard/locomo/locomo_benchmark.py`) `[UNVERIFIED]`.

**What this shows** [INFERENCE].
1. On LoCoMo, **raw history (full context, or grep/semantic search over the raw file) is as good as or better than extracted-memory products**.
2. Headline differences of 5–15 points come from evaluation choices: category handling, per-system prompts, ingestion mapping, judge prompts. These are as large as the claimed system differences.
3. The only consistent memory-system wins are **token cost and latency**, plus temporal and multi-session gains on LongMemEval_S, which was 115k tokens and therefore close to the context limits of the time.

### 2.5 MemoryAgentBench (ICLR 2026)

**Design.**
- Long-context datasets are re-chunked and **fed incrementally**. Each chunk is wrapped in a "please memorize" user turn. Questions come only after all chunks.
- Many questions per context (e.g. LME(S*): 5 histories of about 355K tokens, 300 questions).
- Four competencies:
  - **Accurate Retrieval (AR)**: SH-/MH-Doc QA, LME(S*), EventQA (new).
  - **Test-Time Learning (TTL)**: 5 in-context classification sets, movie recommendation.
  - **Long-Range Understanding (LRU)**: ∞Bench-Sum, DetectiveQA.
  - **Selective Forgetting (SF)**: FactConsolidation-SH/MH (new). These are counterfactual edit pairs from MQuAKE with the new fact after the old one. Agents are told "newer facts have larger serial numbers".

**Results** (Table 3; GPT-4o-mini backbone for RAG and memory agents).

| Agent | AR avg | LME(S*) | TTL avg | LRU avg | FC-SH | FC-MH | Overall |
|---|---|---|---|---|---|---|---|
| GPT-4o-mini long context (128K, FIFO) | 49.2 | 30.7 | 48.6 | 46.2 | 45.0 | 5.0 | 42.2 |
| GPT-5-mini long context (400K) | 74.4 | 63.3 | 48.6 | 66.2 | 78.0 | 28.0 | 60.6 |
| **BM25** RAG | 60.5 | 45.3 | 44.5 | 35.6 | 48.0 | 3.0 | 41.5 |
| Contriever RAG | 33.9 | 15.7 | 42.9 | 29.8 | 18.0 | 7.0 | 29.8 |
| text-embedding-3-large RAG | 54.6 | 50.3 | 44.3 | 37.3 | 28.0 | 4.0 | 38.0 |
| HippoRAG-v2 | 65.1 | 50.7 | 35.8 | 36.2 | 54.0 | 5.0 | 41.6 |
| Mem0 | 32.6 | 36.0 | 21.2 | 20.7 | 18.0 | 2.0 | 21.1 |
| Zep | 37.5 | 38.3 | 37.5 | 16.2 | 7.0 | 3.0 | 24.0 |
| MemGPT | 34.3 | 32.0 | 40.8 | 22.4 | 28.0 | 3.0 | 28.3 |

Authors' findings:
- RAG wins on AR. Long context wins on TTL and LRU.
- **Every method fails multi-hop selective forgetting**, at most 28%. Reasoning models do better but do not change the conclusion (§4.3.4).

Ablations:
- **Smaller chunks help AR but hurt LRU.**
- More top-k generally helps, up to 10 chunks of 4096 tokens, i.e. about 40k tokens.
- A stronger backbone helps the agentic MIRIX a lot (+9.7 avg) but plain RAG only marginally.

**Caveats.**
- Mem0, Cognee, Zep and MIRIX were run with 4096-token chunks "for cost", while RAG used 512 on AR. That confounds the comparison against products.
- Instruction-guarded SF prompts.
- Single runs [UNVERIFIED whether repeated].

**Implications** [INFERENCE].
- A **plain BM25 index over raw chunks is a strong baseline**, ahead of all three dense retrievers on AR averages and ahead of the memory products. This supports LC's lexical-first choice as a baseline, but it must be measured, not assumed.
- Superseded-fact handling is the weakest competency across the field. LC's approach (flag stale, never hide or delete; ADR-0010 §4) needs its own test.

### 2.6 MemoryCode (ACL 2025): coding-specific, multi-session instructions

**Design.**
- Synthetic mentor–mentee sessions (up to 100) contain simple coding conventions, e.g. "start function names with `g_`". These are **updated** over sessions and mixed with irrelevant talk.
- The model must later write code that applies **all current** conventions.
- Score is 1 only if every relevant object complies.

**Results.**
- Isolated instructions: about 0.9 or higher for large models.
- Full history: GPT-4o falls to **0.30** on long histories (16–100 sessions), a 67% relative drop. All models converge near 0.1 at about 100 sessions.
- **INSTRUCTIONS-CHAIN**, which gives only the relevant instructions with no distractors, shows a similar decline. So the bottleneck is **composing many accumulated rules**, not finding them.
- **RAG gave no improvement** (App. D, not read in detail `[UNVERIFIED]` details).
- Update rank (how many times an instruction was updated) did not affect scores.

**Implication** [INFERENCE]: for coding conventions accumulated across threads, retrieval quality is not the whole story. Rules should be consolidated into one current, compact rule set, as in project rules or `AGENTS.md`, rather than recalled as many historical fragments. This is the one case where compression into current state is *favoured* by the evidence.

---

## 3. Experience reuse / learning-from-trajectories papers

| Paper | Memory unit | Write path | Read path | Benchmark (metric) | Headline | Key ablation |
|---|---|---|---|---|---|---|
| **ExpeL** (AAAI-24) | (a) natural-language **insights** list; (b) **successful trajectories** | Reflexion-style retries collect success/failure pairs on a training half. gpt-4 edits the insight list with ADD / EDIT / UPVOTE / DOWNVOTE; each insight has an importance count and is **deleted at 0** | All insights in the prompt; top-k successful trajectories by **task similarity** | HotpotQA, ALFWorld, WebShop (SR); four-fold train/eval split; acting LLM gpt-3.5-turbo | HotpotQA 28.0 → 39.0; ALFWorld 40.0 → 59.0 (ReAct → ExpeL) | Insights-only vs retrieve-only: HotpotQA 36/31, ALFWorld 50/55. Hand-crafted insights 32.0 < learned 39.0. **Adding reflections to insight extraction hurt** (29.0, attributed to hallucinated reflections). Retrieval by reasoning similarity 48.5 and random 42.5 < task similarity 59.0 |
| **AWM** | Induced **workflows**: NL description plus abstracted step sequence (state, reasoning, action), with example values replaced by `{placeholders}` | Offline: from training examples. Online: from test-stream trajectories **judged successful by an LM evaluator** (AutoEval) | All workflows added to agent memory | WebArena (SR), GPT-4; Mind2Web (element accuracy, action F1, step SR, SR) | WebArena 23.5 → **35.5** SR (+51.1% rel.) and 7.9 → 5.9 steps; ahead of human-written SteP 33.0. Mind2Web cross-task step SR 36.2 → 45.1 (gpt-4) | **Abstract workflows beat retrieved concrete examples** (Synapse) by +4.0 step SR (gpt-3.5). Cross-template subset 20.5 → 33.2. **Action F1 dropped slightly**: agents over-follow workflows when the state differs |
| **ReasoningBank** (ICLR 2026) | Memory item = {title, one-line description, distilled strategy content} | After each streamed task, an **LLM-as-judge labels success/failure without ground truth**. Items are extracted from both kinds and **appended** (no merging) | Embedding top-k, default **k = 1**, injected into the system instruction | WebArena, Mind2Web, **SWE-Bench-Verified** (mini-SWE-agent, bash only) | SWE-Bench-Verified resolve rate: Gemini-2.5-flash 34.2 → 38.8 (Synapse 35.4); Gemini-2.5-pro 54.0 → 57.4 (Synapse 53.4); fewer steps | WebArena-Shopping: **with failures 49.7 vs success-only 46.5**; AWM 44.4 → 42.2 and Synapse 40.6 → 41.7 when failures were added. k = 1: 49.7, k = 2: 46.0, k = 4: 44.4 (no memory 39.0). Simulated judge accuracy of 70–90% barely changes the result |
| **SWE-Exp** (arXiv 2025/26) | "Experience bank": comprehension-level and modification-level experiences extracted from MCTS (SWE-Search) trajectories, successes and failures | Run SWE-Search **on SWE-Bench Verified itself**, extract structured experiences | Cosine top-10 by error type (multilingual-e5-large), then an **LLM reranker picks k = 1** | SWE-Bench Verified (Pass@1) | DeepSeek-V3: 35.4 (SWE-Search) → **42.0**; Claude-4-Sonnet 70.8 → 73.0 | **No abstraction** (raw problem statement plus golden patch as demonstration) 36.0. No reranker 38.2. Experiences 0/1/2/4: 37.8/**42.0**/39.8/39.0 (§6.2 says 37.2 at 0, an internal inconsistency). Bank size saturates around 300 experiences (75-instance subset) |

**Leakage controls and contamination.**
- SWE-Exp §4 excludes experiences "from the same code repository and generated after the target instance". §6.1 says it excludes "trajectories from the same repository that are temporally posterior". The exact rule is ambiguous, and the code was not checked `[UNVERIFIED]`.
- The bank is built from SWE-Bench Verified trajectories, i.e. the evaluation set.
- The "w/o extraction" ablation uses other instances' **golden patches**, so ground-truth patches were available in the experience source. [INFERENCE] Experiences from different repos still share upstream bug patterns, and test-set-derived experience is a contamination risk the paper only partly addresses.
- SWE-Exp itself flags pretraining leakage of SWE-bench as a threat.
- ReasoningBank streams the test set without labels. That is cleaner, but there is still no cross-run holdout.

**Common empirical pattern across these papers** (each verified in its own paper).
1. **Abstraction beats raw replay** for *experience* (procedural) memory: AWM vs Synapse, SWE-Exp vs golden-patch demos, ReasoningBank vs Synapse. This is the opposite of the finding for *episodic/factual* memory (§2), where raw values beat summaries. [INFERENCE] The two memory kinds need different value granularity.
2. **One relevant item beats many.** SWE-Exp and ReasoningBank both peak at k = 1 and decline after. BEAM peaks at K = 15 retrieved turns. LoCoMo observations peak at top-5. Precision matters more than recall for injected guidance.
3. **Failures help only when distilled.** ReasoningBank gains from failures, while success-only designs degrade when failures are added. ExpeL found raw self-reflections *hurt* insight quality.
4. **Experience can mislead.**
   - SWE-Exp §6.2: an instructor told to cite experience kept relying on it after exploration had made it inappropriate. Passing experience as optional context worked best.
   - AWM: lower action F1.
   - ExpeL §5.3: a learned insight ("the answer might be in the observations already made") made the agent stop answering "Unknown". [INFERENCE] Learned guidance erodes abstention.
5. **Success labels are model-judged** in AWM online and ReasoningBank. Neither supplies an approved, checked outcome as LC's ADR-0023 requires. None of these papers measures causal benefit per reused item. All report aggregate success-rate deltas.

---

## 4. Survey pointer (taxonomy only)

*Memory in the Age of AI Agents* (arXiv:2512.13564) classifies agent memory three ways:
- **forms**: token-level, parametric, latent;
- **functions**: factual (user / environment), **experiential**, working;
- **dynamics**: formation, evolution, retrieval.

Its Table 8 lists memory and lifelong benchmarks, including LoCoMo, LongMemEval, SWE-bench Verified and StreamBench. I used it only to check that no coding-specific long-term-memory benchmark beyond MemoryCode and SWE-Bench-CL is prominent. That is `[UNVERIFIED]` exhaustively: I did not read the full 107 pages. The factual/experiential split maps onto LC's thread recall (factual or episodic) vs Experience (procedural).

---

## 5. Implications for LC

### 5.1 Where LC stands, against this evidence

From ADR-0010, `EXPERIENCE_LEARNING_DESIGN.md` and ADR-0023 (read 2026-12-01):
- `recall` ranks **sessions** by lexical match over goal, brief, notes, resolution and final answer. Field weights: user note > goal/brief > agent note > resolution > final. Recency and a `done` resolution raise the score.
- It returns ≤ 8 hits with ≤ 300 B snippets.
- **Raw messages, tool calls and tool results are not indexed.**
- In benchmark terms: **value = session**, **key = condensed fields only (K = summary/fact, without the value)**, plus a lexical retriever with field weights and a recency prior.
- The B3 gate (10/12 vs 0/12) compared recall against having no cross-thread path at all. ADR-0010 itself says it "does not compare `recall` with any other cross-thread design".
- Experience is an exact-action, check-verified procedural macro. Its own doc says: "Retrieval Quality: exact-pattern hits/misses … no semantic-relevance benchmark. Real-world Task Improvement: unmeasured."

| Real LC problem | What the evidence addresses | Strength |
|---|---|---|
| Recall cannot find details that never reached notes or the final answer (an error string, a measured number, a command) | LongMemEval: summary- or fact-only keys and values lose detail. K=fact alone < K=V; summary values < round values. LoCoMo: summaries reach high recall but low QA | Strong, consistent across 2 benchmarks; chat domain, not code |
| Choosing a unit: session vs message/tool-group vs note | LongMemEval: round > session for a strong reader. MemoryAgentBench: smaller chunks help AR, hurt LRU. BEAM and LIGHT: turn-level raw values | Moderate; depends on the reader |
| Lexical vs dense | Mixed: dense > BM25 on LongMemEval; BM25 > dense RAG on MemoryAgentBench AR; SPLADE > dense ≤ 1M on BEAM | Contested, so LC must measure on its own data |
| Superseded decisions and stale notes | LongMemEval KU: retrieving only the new fact fails the strict metric; many systems drop KU. MemoryAgentBench FC-MH ≤ 28%. BEAM contradiction ≈ 0 | Strong evidence the problem is unsolved; little evidence for any fix |
| Temporal queries ("what did we decide last week") | LongMemEval time-aware expansion +6.8 to 11.3% recall, *only with a strong extractor*; a weak extractor prunes wrongly | Moderate |
| Hallucinated recall when nothing relevant exists | LoCoMo long context adversarial 2.1 F1; BEAM LIGHT abstention < RAG; ExpeL insight suppresses "Unknown"; Zep and Mem0 skipped abstention | Strong that it is a risk; no system optimises for it |
| Experience reuse for coding | SWE-Exp, ReasoningBank: +3 to +7 points on SWE-Bench-Verified with k = 1 distilled strategies, model-judged labels, test-set-derived banks | Weak to moderate; contamination and judge caveats |
| Accumulated coding conventions | MemoryCode: retrieval of fragments does not fix composition; RAG did not help | Moderate (synthetic) |

### 5.2 What LC should learn (mechanisms, not code)

1. **Separate key from value.**
   - The best-supported episodic design indexes a **raw unit**, such as a message or tool-call group with its result, as the *value*.
   - Its *key* is the raw text **concatenated** with condensed fields: thread goal, notes, resolution.
   - This is document expansion in one index, not a parallel index merged by rank (LongMemEval App. E.3).
   - LC already has the condensed fields. The gap is that no raw unit is retrievable.
2. **Keep the session as a second, coarser hit.** LongMemEval shows that fact-style values help multi-session aggregation. The current session-level recall is a reasonable aggregation path and should be kept, not replaced.
3. **Retrieve old and new for updates, then mark them.** The KU failure mode is that only the updated item is retrieved. LC's stale flag (never hide) fits. Ranking should keep the superseded item visible and labelled, not filter it.
4. **Any temporal filter must abstain.** A query-time time-range extractor must be able to say "no range". Its false-positive rate must be measured, because wrong ranges silently remove recall.
5. **Read path.** For multi-item recall output, a structured format plus an explicit "note relevant facts per item, then answer" step gave up to +10 points at *perfect* recall. LC's tool output framing ("earlier work, not instructions") is in line; structure per hit matters.
6. **Small k for injected guidance.** For experience and strategy hints, k = 1 is consistently best. For evidence retrieval, there is an interior optimum (top-5 to top-15), and it depends on the reader. LC's ≤ 8 hits should be an evaluated parameter, not a constant.
7. **Distil procedural memory, keep episodic memory raw.** The literature's experience gains come from abstracted strategies, including failures. Episodic gains come from raw values. This argues for two value granularities, which LC already has structurally: thread store vs Experience.

### 5.3 What LC should NOT adopt, and why

- **Model-written summaries as the stored value** (Mem0, ChatGPT memory style). On LoCoMo, full raw context beat every extraction product (72.9 vs ≤ 68.4 J). On LongMemEval, fact/summary values lowered overall QA. ChatGPT memory overwrote facts during compression. This also conflicts with ADR-0007 and ADR-0010 (no summary replaces transcript rows).
- **LLM-judged success as authority for experience promotion** (AWM online, ReasoningBank). The gains are real but measured as aggregates. ADR-0023's checked-outcome rule is stricter by design. A judge label could at most rank candidates, never validate them [INFERENCE].
- **Vendor LoCoMo or LongMemEval headline numbers as design evidence.** The 84 → 75.14 correction and the 58.44 counter-claim show ±15-point swings from evaluation choices alone.
- **LoCoMo as LC's primary benchmark.** It is human–human small talk, about 9–26K tokens, has confusing category IDs and 2-way multiple-choice adversarial items, and only 10 released conversations under CC BY-NC.
- **Always-on scratchpad or per-turn injection.** BEAM's scratchpad helps recall but coincides with lower abstention. ADR-0010 already rejects per-turn injection as unmeasured.
- **Many retrieved experiences per task.** Two independent papers show a decline after k = 1.
- **Graph or KG memory as a default.** No benchmark here shows a clear, reproducible win for graph structure. Mem0g ≈ Mem0; GraphRAG scores lowest on MemoryAgentBench; Zep's wins are disputed or confined to specific categories.

### 5.4 Falsifiable hypotheses LC can test offline (no model calls needed for retrieval metrics)

Each hypothesis is run on an LC-derived retrieval set (§5.5) with fixed queries and frozen labels, comparing variants of the `recall` ranker. "Better" means a paired bootstrap over queries with 95% CI excluding 0.

- **H1 (raw-unit index).** Add raw transcript units (user message, assistant message, tool-call+result group; secrets redacted) as values, keyed by raw text + thread goal + notes. Prediction: Recall@5 on *detail* queries (answer only in a tool result or message) rises by ≥ 0.15 absolute, and session-level Recall@5 on *aggregate* queries drops by ≤ 0.02. Falsified if detail Recall@5 rises by < 0.05, or aggregate Recall@5 drops by > 0.05.
- **H2 (expansion vs separate index).** Concatenating condensed fields into the raw-unit key beats a separate notes index merged by rank (LongMemEval E.3). Falsified if rank merging ≥ key merging on MRR.
- **H3 (key alone is worse).** For detail queries, today's condensed-only keys score lower Recall@10 than raw-unit keys without expansion. Falsified if condensed-only ≥ raw.
- **H4 (lexical vs dense on code).** On queries containing identifiers, paths or error strings, lexical scoring (current tokenizer, or BM25) beats a local dense embedder on Recall@5. On natural-language "why did we decide X" queries, dense wins. Falsified if one method wins both query classes by ≥ 0.05. This would decide whether hybrid is needed.
- **H5 (update handling).** For queries whose answer changed across threads, a ranker that returns both the newest and the superseded unit (superseded flagged stale) has higher *update-pair coverage* (both retrieved) than recency-boosted top-k, with no loss in newest-at-rank-1 rate. Falsified if pair coverage does not improve, or newest-at-1 drops by > 0.05.
- **H6 (abstention).** On queries with no relevant thread, the current ranker returns ≥ 1 hit in most cases (false-recall rate > 50%) [prediction, not yet measured]. A score threshold calibrated on a development split cuts false recall by half and costs ≤ 0.03 Recall@5 on answerable queries. Falsified if no threshold achieves both.
- **H7 (temporal filter).** A deterministic relative-date parser (no model) applied to time-referenced queries raises Recall@5 on that subset by ≥ 0.05. On queries without temporal cues, its false-positive range rate is ≤ 2%. Falsified otherwise. The LongMemEval E.4 failure mode is exactly the false-positive rate.
- **H8 (k for experience).** When Experience recall is evaluated downstream, k = 1 ≥ k = 3 on task success. This repeats SWE-Exp and ReasoningBank. It needs model runs, so it is outside the offline retrieval stage.
- **H9 (token cost).** H1 adds ≤ 1.3× the returned bytes per call at equal k, because raw snippets are capped like today's 300 B snippets. Falsified if the cost exceeds 1.5× (ADR-0010's B3 budget).

### 5.5 Evaluation dimensions and metrics LC should adopt

**Dataset** (LC-native; avoids chat-benchmark domain mismatch).
- Build queries from LC's own workspace session stores. Positives are later threads that cite an earlier thread (`thread` references), or reuse a decision, error or command.
- Label each query with evidence **units**: thread ID + transcript row or tool-call ID. Do not label only thread IDs.
- Categories (mirroring LongMemEval / BEAM):
  - single-thread fact from the user, from the agent, and **from a tool result**;
  - multi-thread aggregation;
  - knowledge update / superseded decision;
  - temporal;
  - **unanswerable** (≥ 10% of queries; constructed as false premise, as in LongMemEval ABS);
  - stale-citation (cited file changed).
- **Time-ordered split.** Index only threads created before the query thread. Hold out by workspace or repository, following SWE-Exp's leakage rule, to measure transfer.
- Human or owner validation of labels. An LLM may propose queries; it must not decide labels.

**Metrics.**

| Dimension | Metric | Notes |
|---|---|---|
| Ranking | Recall@k (k = 1, 3, 5, 8), **Recall-all@k** (every evidence unit retrieved; LongMemEval strict), MRR, NDCG@k | Report per category, never only the average |
| Evidence coverage | Fraction of required evidence units in the returned set; session-hit vs unit-hit separately | A session hit with an unrelated snippet is not unit coverage |
| Abstention | **False-recall rate** (≥ 1 hit returned on unanswerable queries); top-1 score distribution on answerable vs unanswerable; AUROC of the score as a relevance detector | The literature mostly skips this (Mem0, Zep). LC should not |
| Updates | Update-pair coverage; newest-at-rank-1 rate; stale flag correctness (precision/recall against blob changes) | – |
| Temporal | Recall on the time-referenced subset; false-positive range rate on non-temporal queries | – |
| Cost | Returned bytes or tokens per call; retrieval latency p50/p95; index size | Mem0/Zep show cost is the main thing memory systems actually win |
| Downstream (stage 2, model runs) | Continuation success (as B3), with ≥ 3 repeats and CIs; correct-retrieval-but-wrong-use rate (LongMemEval E.5 split); tokens | Separate retrieval failure from reading failure |
| Experience | Hit@1 of the correct applicable experience; harmful-adoption rate (adopted but conditions false); downstream success delta at k = 1 | Matches the SWE-Exp / ReasoningBank k findings |
| Robustness | Variance across ≥ 3 seeds or runs; judge-human agreement if a judge is used (LongMemEval reached ≥ 0.9 per type) | – |

**Pitfalls to design against.**
1. **Contamination.**
   - SWE-bench and public chat benchmarks are likely in pretraining (SWE-Exp, §threats).
   - Experience banks built from the evaluation set (SWE-Exp) inflate gains.
   - LC's own repository history may be seen by frontier models.
   - Use time-ordered and workspace-held-out splits.
2. **Synthetic-data bias.**
   - LongMemEval: LLM self-chat with indirect fact disclosure and topically unrelated filler. BEAM argues this makes evidence segments easy to separate.
   - BEAM: fully planned synthetic conversations whose probes come from the plan.
   - LoCoMo: persona/event-graph human–human chat.
   - MemoryCode: template instructions.
   - None contains tool outputs, diffs or build logs. Results transfer to LC only as hypotheses.
3. **Category and metric artefacts.**
   - LoCoMo's category IDs differ from the paper's order.
   - Adversarial items are 2-way multiple choice.
   - F1 rewards lexical overlap.
   - LLM judges have type-specific leniency (LongMemEval accepts off-by-one days).
   - Always publish category mapping, denominators and judge prompts.
4. **Implementation fidelity.** Per-system prompts, role mapping and timestamp ingestion swung LoCoMo scores by more than 15 points (Zep/Mem0). Compare LC ranker variants under one harness with one prompt.
5. **Context-fits-in-window benchmarks.** When the whole history fits, full context often wins (Mem0 Table 2, DMR). Include histories larger than the reader window, or report cost alongside accuracy.
6. **Relative-gain inflation.** BEAM's +155.7% is .104 → .266. Report absolute deltas with CIs.
7. **Strict vs lenient retrieval labels.** For KU, a strict "all evidence" metric counts a correct newest-only retrieval as a failure (LongMemEval E.5). Report both.

---

## 6. Open questions and unverified items

- `[UNVERIFIED]` AWM's publication venue. The arXiv abs page has no venue comment.
- `[UNVERIFIED]` SWE-Exp's exact leakage rule (same-repo exclusion vs only posterior same-repo) and its code. The anonymous link was not cloned.
- `[UNVERIFIED]` ReasoningBank, MemoryCode and Letta-leaderboard repo licenses and code paths. Not cloned.
- `[UNVERIFIED]` SWE-Bench-CL: whether it reports memory-enabled vs memory-disabled *results* or only a protocol. I read the abstract only.
- `[UNVERIFIED]` LongMemEval Fig. 5's exact per-granularity numbers. They are not in the text extraction; only the paper's prose claims are used.
- `[UNVERIFIED]` LongMemEval Fig. 14's per-model error shares. Extracted figure labels give GPT-4o 64.0 / 13.2 / 14.8 / 8.0%, but the order of segments is ambiguous. The text states 15–19% correct-retrieval-wrong-generation.
- `[UNVERIFIED]` LongMemEval-V2 (agentic context). It is announced in the README; I did not read it. It is potentially the most relevant benchmark for LC and should be checked next.
- `[UNVERIFIED]` MemoryAgentBench run repetitions. Whether the "Conflict Resolution" competency name in earlier versions changed to "Selective Forgetting" in v4 is also unchecked; only v4 was read.
- `[UNVERIFIED]` Zep's later "80% at < 200 ms" LoCoMo post, and Mem0's 2026 marketing figures (91.6 LoCoMo, 93.4 LongMemEval), seen only in search snippets. These are not evidence.
- `[UNVERIFIED]` LoCoMo data-quality issues claimed by Zep (wrong speakers, missing image info). I did not re-check them item by item.
- Open: no verified benchmark measures retrieval over **coding-agent session logs with tool outputs**. LC would have to build its own (§5.5). This is the main gap between the literature and LC's question.
- Open: does LC's current `recall` return hits when no field matches? That decides the H6 baseline. Check `internal/threadctx` before the experiment; not checked here.

# EXP-001 — Raw session-log retrieval vs thread recall (offline)

- **Status:** run complete 2026-12-01. Mechanism-level result: **EXPERIMENTALLY_SUPPORTED** for H1, H2a, H4, H7a, H8; **REJECTED** for H2b, H6; mixed for H3, H5. No model was called; nothing here measures task success (that is EXP-002).
- **Code:** `internal/cogevo/sessionlog` (retrieval prototype, PROTOTYPED, not wired into any run path), `internal/cogevo/cmd/retrieval-exp` (harness), `internal/cogevo/cmd/retrieval-exp/embed.py` (embedding baseline).
- **Code revision:** worktree `wt/cognitive-evolution`, branch `research/cognitive-evolution`, base `d0e631d4830ee82b2f1e91bc1367e8b1915928da`; the run binary was built from the uncommitted tree that the research commit records (§9).
- **Results (aggregates, committed):** [`EXP-001/results/`](EXP-001/results/). Per-query rows and real-data query texts are **not** committed (§9).
- **Design it informs:** [05 Memory Architecture](../05-memory-architecture.md).

## 1. Question

ADR-0010 made `recall` rank five curated fields of a thread (goal, brief, notes, resolution, final answer) and left the raw transcript reachable only by paging `read_thread(transcript=true)`. The audit ([02](../02-current-architecture-audit.md) §3) confirmed that tool calls and tool results never enter recall's ranking. A recent claim in agent-memory practice is that searching raw session history beats searching distilled memory ([references/session-retrieval-and-harnesses.md](../references/session-retrieval-and-harnesses.md) Part C, [references/benchmarks-and-papers.md](../references/benchmarks-and-papers.md) §2). EXP-001 tests that claim on LC's own data instead of accepting it.

## 2. Protocol and its history (read before the numbers)

Integrity statement. The hypotheses H1–H8 below and the synthetic query set were fixed before any method was run against a corpus: H1/H3/H4 are named in the code that implements them (`queries.go:49`, `unit.go:25`, `tokens.go:8`), and the synthetic families were written before the first run (`synth.go:17-18`). **This document was written after runs 1–3.** Three changes were made after seeing results; each is labelled, its effect reported, and none changed a query or a gold label:

| Rev | Change | Trigger | Effect on reported numbers |
|---|---|---|---|
| R1 | Added method `raw-exch-code-newest` (`sessionlog.Supersede`: among sessions whose best unit matched exactly the same query terms as the top hit, newest first) | Run 2: UPDATE latest@1 0.44 for every raw method | New method only; existing methods unchanged. **Exploratory, not confirmatory.** |
| R2 | Snippet window = the 300-byte window with the most distinct matched terms, instead of the window at the first match (`index.go:212-215`) | Run 1: 2/40 TB2 error lines visible in the snippet, 40/40 in the unit | Changes only the `Ev snippet` column |
| R3 | Bootstrap resamples seeded per query type (`eval.go:269-273`) | Adding R1's method changed other methods' CIs at the 3rd decimal | CI bounds only; point estimates identical (verified by diff of runs before and after) |

No parameter (BM25 k1/b, RRF k, snippet size, K = 8) was tuned on the test queries. BM25 uses the conventional k1 = 1.2, b = 0.75; one ablation uses k1 = 0.9, b = 0.4 (the Anserini toolkit default [UNVERIFIED as citation]); RRF uses k = 60 as published and is not ablated. The abstention thresholds in §6.6 are a **sweep over the test queries**, i.e. descriptive, not a selected operating point.

## 3. Hypotheses

| ID | Hypothesis | Falsified if |
|---|---|---|
| H1 | Evidence an agent needs later (tool error lines, shell commands) is mostly absent from the fields `recall` ranks | ≥ 20% of sampled error/command atoms appear verbatim or ≥ 80% token-wise in their own session's summary fields |
| H2a | Raw-log retrieval finds error/command evidence that `recall` cannot | Raw R@1 on ERR/CMD not above `lc-recall` with a 95% bootstrap CI excluding 0 |
| H2b | Raw-log retrieval does not lose on queries `recall` was built for (NOTE, GOAL) | Raw MRR below `lc-recall` with CI excluding 0 on NOTE or GOAL in any corpus |
| H3 | A tool call and its result as one unit (exchange) beats message-level and session-level units | Exchange not best on both evidence location and MRR |
| H4 | A code-aware tokenizer (paths, snake_case, dotted names, IDs, hex prefixes) beats LC's tokenizer on identifiers | No MRR gain on CODE/CMD |
| H5 | A small local multilingual embedding model helps paraphrase and cross-lingual queries and is weaker on code and errors | Opposite sign on either side |
| H6 | RRF fusion of raw BM25 and embedding is at least as good as its best component on every query type | Any type where fusion's R@1 or MRR is clearly below its best component |
| H7a | A lexical coverage score lets raw retrieval abstain on no-answer queries; `recall` has no such signal | FalseHit does not fall with the threshold while most positives stay answered |
| H8 | One raw-log call locates evidence more often, and in fewer bytes, than today's agent path (`recall`, then `read_thread` pages) | Exploration finds evidence at least as often at comparable bytes |

## 4. Corpora

| Corpus | Source | Size | What it can test | Limits |
|---|---|---|---|---|
| **synth** | `synth.go`: 5 worlds × 120 sessions, 16 failure families (4 held out for abstention), 30 code atoms, update pairs, Chinese restatements; seeds 1 and 2 | ~2,600 messages / world | Phenomena real logs cannot label: paraphrase (PARA), identifier written differently (CODE), changed values (UPDATE), Chinese (CJK), Chinese query on English evidence (XLING) | Mechanism test only; template text; no claim about real effectiveness |
| **tb2** | All 260 LC databases under `bench/evidence` larger than 50 KB, excluding Linux unit-test fixtures (`find . -name lumencortex.db -size +50k \| grep -v lcx-runtime-test-`; 260 distinct SHA-256); opened read-only (`mode=ro&immutable=1`); maintenance sessions excluded; tasks hashed 1-in-7 into a held-out set | 212 evaluation sessions, 6,569 messages, 11.9 MB raw; 88 notes, 141 finals, 138 resolutions | Real LC tool output, notes, and goals | Each trial ran alone in its workspace; pooling them into one "workspace" is artificial. Many sessions are repeats of one task |
| **omp** | Newest 40 top-level OMP sessions of this project before 2026-12-01 plus their subagent transcripts, converted by Core's own importer `internal/ompsession` | 285 sessions, 179,105 messages, 400.8 MB raw; no notes; 280 final answers | Long, multi-session, multi-agent coding history at realistic scale | Different harness; no Task State, so recall sees only goal + final; the corpus includes the transcripts of the agents that designed this experiment |

Real-data queries (§5) are drawn per run with seed 1; held-out tasks are removed from the evaluation corpus and become abstention sources.

## 5. Queries and gold labels

| Type | Corpus | How built | Gold |
|---|---|---|---|
| ERR | real | An error-pattern line (24–160 bytes) from a tool result; the query is ≤ 6 of its content words in original form (`sampleWords`) | Sessions whose raw text contains the normalized line; queries with > 5 gold sessions dropped |
| CMD | real | First line of a `shell`/`bash` command argument (16–160 bytes), same sampling | Same |
| NOTE | tb2 | First line of an agent note, same sampling | Sessions whose summary fields contain it |
| GOAL | real | ≤ 5 words of a task's goal | All sessions of the task |
| ABSTAIN | all | Evidence line from a held-out task absent from every evaluation session | None: any hit is a false hit |
| PARA, CODE, UPDATE, CJK, XLING | synth | Hand-written per family before any run | Sessions where the fact was placed; UPDATE also names the newest |

**Main validity threat: real ERR/CMD/NOTE queries are known-item queries.** Their words come from the evidence line, which favours lexical methods and disadvantages embeddings. An agent that remembers an error approximately would write a different query. The synthetic PARA/XLING types exist to measure the opposite case.

## 6. Methods compared

`K = 8` results per call (recall's own maximum, `threadctx.MaxRecallHits`); at most 2 supporting units per session for raw methods.

| Method | What it is |
|---|---|
| `lc-recall` | **Baseline:** `threadctx.Recall` exactly as Core ships it, over goal, brief, notes, resolution, final |
| `summary-bm25` | BM25 + code tokenizer over the same summary fields (separates *source* from *ranking*) |
| `raw-msg-lc` / `raw-msg-code` | Every user/assistant text, tool call and tool result is a unit; LC vs code tokenizer |
| `raw-exch-code` | **Candidate:** a tool call and its result form one unit; code tokenizer; session score = best unit (max) |
| `raw-session-code` | Whole transcript is one unit |
| `raw-exch-code-sum3` | Session score = sum of the 3 best units |
| `raw-exch-code-k0.9b0.4` | BM25 ablation |
| `raw+summary-exch-code` | Exchange units plus one summary unit per session |
| `raw-exch-code-newest` | R1: supersession reorder |
| `hybrid-lc+raw` | RRF of `lc-recall` and `raw-exch-code` |
| `embed-exch` | `paraphrase-multilingual-MiniLM-L12-v2` (384-d, fastembed 0.9.1, local ONNX); exchange units chunked 400 chars, stride 320, first 8 chunks; cosine, session = best chunk |
| `hybrid-raw+embed`, `hybrid-lc+raw+embed` | RRF fusions |

Metrics: R@1/3/8, MRR over gold sessions; **Ev snippet** = the evidence atom appears in what the result *shows*; **Ev located** = it appears in a unit the result *points to* by locator; **Latest@1** = top hit is the newest gold (UPDATE); **FalseHit** = an ABSTAIN query returned anything; **Bytes** = JSON size the model would receive; latency per query in-process. 95% CIs: paired bootstrap over queries, 2,000 resamples.

## 7. Results

### 7.1 H1 — summary fields do not hold tool evidence

| Corpus | ERR atoms | verbatim in own summary | ≥ 80% tokens | CMD atoms | verbatim | ≥ 80% tokens |
|---|---:|---:|---:|---:|---:|---:|
| tb2 | 125 | 0 | 0 | 1,767 | 0 | 43 (2.4%) |
| omp | 292,776 | 38 (0.01%) | 463 (0.2%) | 12,779 | 1 | 84 (0.7%) |

**H1 supported.** Notes, resolution and final answers almost never restate the error text or the command. This is why every row below where `lc-recall` scores ~0 on ERR/CMD is a *coverage* failure, not a ranking failure: `summary-bm25` (a better ranker on the same fields) is equally blind.

### 7.2 Real LC corpus (tb2)

| Type (N) | Method | R@1 | MRR | Ev located | Bytes | µs mean |
|---|---|---:|---:|---:|---:|---:|
| ERR (40) | lc-recall | 0.000 | 0.056 | 0.000 | 7,629 | 17,407 |
| | raw-msg-code | 1.000 | 1.000 | 1.000 | 5,970 | 5,173 |
| | **raw-exch-code** | **1.000** | **1.000** | **1.000** | 7,041 | 6,005 |
| | raw-session-code | 0.475 | 0.557 | 0.700 | 4,931 | 10,334 |
| | embed-exch | 0.175 | 0.222 | 0.200 | 6,708 | 11,868 |
| | hybrid-raw+embed | 0.275 | 0.585 | 1.000 | 6,877 | 17,176 |
| CMD (40) | lc-recall | 0.075 | 0.147 | 0.000 | 7,884 | 15,695 |
| | raw-msg-lc | 0.525 | 0.689 | 0.925 | 7,259 | 2,205 |
| | raw-msg-code | 0.650 | 0.767 | 0.925 | 7,267 | 2,348 |
| | **raw-exch-code** | **0.650** | **0.778** | 0.900 | 8,366 | 1,731 |
| | embed-exch | 0.475 | 0.574 | 0.750 | 8,373 | 11,805 |
| | hybrid-raw+embed | 0.600 | 0.734 | 1.000 | 8,428 | 14,484 |
| NOTE (40) | lc-recall | 0.850 | 0.911 | 1.000 | 8,500 | 15,925 |
| | **raw-exch-code** | **0.975** | **0.979** | 1.000 | 7,945 | 1,256 |
| | embed-exch | 0.475 | 0.614 | 0.675 | 7,887 | 12,173 |
| GOAL (16) | every lexical method | 1.000 | 1.000 | – | 4,192–7,225 | – |

Paired deltas vs `lc-recall` (MRR, 95% CI): ERR raw-exch-code +0.944 [+0.900, +0.981]; CMD +0.631 [+0.501, +0.754]; NOTE +0.067 [+0.013, +0.125]; embed-exch on NOTE −0.297 [−0.430, −0.168].

### 7.3 Large multi-agent corpus (omp)

| Type (N) | Method | R@1 | MRR | Ev located | µs mean (run 1 / final) |
|---|---|---:|---:|---:|---:|
| ERR (40) | lc-recall | 0.000 | 0.004 | 0.000 | 67,757 / 56,628 |
| | raw-msg-code | 0.400 | 0.537 | 0.575 | 89,762 / 148,454 |
| | raw-exch-code | 0.475 | 0.604 | 0.700 | 68,833 / 54,457 |
| | raw-exch-code-sum3 | 0.575 | 0.667 | 0.625 | 74,801 / 88,797 |
| | hybrid-lc+raw | 0.125 | 0.342 | 0.600 | 116,422 / 89,955 |
| CMD (40) | lc-recall | 0.025 | 0.032 | 0.000 | 44,505 / 61,398 |
| | raw-msg-code | 0.975 | 0.979 | 0.925 | 275,007 / 264,449 |
| | raw-exch-code | 0.900 | 0.933 | 0.775 | 190,367 / 135,445 |
| GOAL (30) | **lc-recall** | **1.000** | **1.000** | – | 51,222 / 63,416 |
| | summary-bm25 | 0.833 | 0.865 | – | 393 / 242 |
| | raw-exch-code | 0.333 | 0.478 | – | 78,721 / 49,561 |
| | raw+summary-exch-code | 0.500 | 0.636 | – | 48,497 / 39,082 |
| | hybrid-lc+raw | 0.700 | 0.823 | – | 86,798 / 74,087 |

Two omp runs (an earlier `omp-run1` and the final run) gave identical retrieval metrics; latencies differ by up to 1.7× because the machine was shared with other jobs. Treat latency as an order of magnitude.

The embedding baseline was not run on omp: tb2 took 476 s for 21,489 chunks (~45 chunks/s on CPU), and omp's 114,667 exchange units would take hours; the tb2 result already rejects the model as a primary retriever.

**H2b rejected on omp GOAL:** in long sessions, the many units that mention a topic word in passing outrank the session whose *goal* it was. Raw retrieval cannot replace curated fields for topic queries; and naive RRF of both (`hybrid-lc+raw`) loses on both sides (GOAL 0.823 < 1.000; ERR 0.342 < 0.604).

### 7.4 Synthetic phenomena (5 worlds, seed 1; seed 2 reproduces every ordering)

| Type (N) | lc-recall | raw-msg-lc | raw-exch-code | embed-exch | hybrid-raw+embed |
|---|---:|---:|---:|---:|---:|
| ERR (60) R@1 | 0.000 | 1.000 | 1.000 | 0.883 | 0.983 |
| CODE (150) MRR | 0.001 | 0.585 | 0.874 | 0.120 | 0.538 |
| CJK (30) R@1 | 0.000 | 1.000 | 1.000 | 0.500 | 0.767 |
| PARA (60) hit@8 | 0.000 | 0.133 | 0.133 | 0.250 | **0.317** |
| XLING (30) hit@8 | 0.000 | 0.167 | 0.167 | 0.200 | **0.333** |
| UPDATE (50) R@1 / Latest@1 | 0.000 / 0.000 | 1.000 / 0.420 | 1.000 / 0.440 | 0.860 / 0.480 | 0.920 / 0.460 |

`lc-recall` is ~0 everywhere in synth because synthetic finals do not restate facts (`-cover 0`), the designed worst case for curated fields; tb2 and omp are the realistic cases.

### 7.5 Granularity, tokenizer and ablations (H3, H4)

| Comparison | synth | tb2 | omp | Reading |
|---|---|---|---|---|
| code vs LC tokenizer (msg units), MRR | CODE 0.841 vs 0.585 | CMD 0.767 vs 0.689 | – | **H4 supported** |
| exchange vs message units, MRR | CODE 0.874 vs 0.841 | ERR 1.000 vs 1.000; CMD 0.778 vs 0.767 | ERR 0.604 vs 0.537; **CMD 0.933 vs 0.979** | H3 mixed: exchange better for results, message better for commands |
| session-level units, Ev snippet | – | ERR 0.500, NOTE 0.250 | CMD 0.075 | Session units find the session but not the evidence: rejected |
| sum3 vs max aggregation, MRR | CODE 0.636 vs 0.874 | ERR 0.864 vs 1.000 | ERR 0.667 vs 0.604 | Max kept; sum3 helps only in very long sessions |
| BM25 k1 0.9 / b 0.4 vs 1.2 / 0.75 | CODE 0.882 vs 0.874 | CMD 0.735 vs 0.778 | ERR 0.654 vs 0.604 | No consistent winner; defaults kept |
| + summary unit | = | = | GOAL 0.636 vs 0.478 | Helps topic queries a little, not enough |

### 7.6 Abstention (H7a)

`lc-recall` returns hits for any shared token and exposes no score: FalseHit 1.000 on tb2 and omp, 0.183 on synth (synthetic held-out evidence shares few words with the corpus). Raw methods return a coverage score (idf-weighted share of query terms the top unit contains). Sweep of a threshold τ on that score:

| Corpus | Method | τ | FalseHit | Positives answered | Answered with gold at rank 1 (share of all positives) |
|---|---|---:|---:|---:|---:|
| synth | raw-exch-code | 0 | 0.667 | 0.908 | 0.737 |
| | | 0.8 | 0.450 | 0.855 | 0.718 |
| tb2 | raw-exch-code | 0 | 1.000 | 1.000 | 0.890 |
| | | 0.6 | 0.650 | 0.993 | 0.890 |
| | | 0.8 | **0.275** | **0.993** | 0.890 |
| omp | raw-exch-code | 0 | 1.000 | 1.000 | 0.591 |
| | | 0.8 | 0.650 | 0.873 | 0.545 |
| synth | embed-exch | 0.6 | 0.017 | 0.176 | 0.132 |

**H7a partially supported.** Coverage gives a usable no-answer signal on tb2 and a weak one on omp, where large histories contain most words of any plausible query. A raw retriever without abstention has **more** false hits than recall on synth (0.667 vs 0.183): adding raw evidence without a no-answer policy makes recall noisier. Cosine similarity of the small embedding model separates poorly (to reach FalseHit 0.017 it answers only 17.6% of positives).

### 7.7 Supersession (R1, exploratory)

| Metric | raw-exch-code | raw-exch-code-newest |
|---|---:|---:|
| synth UPDATE Latest@1 (seed 1 / seed 2) | 0.440 / 0.480 | **1.000 / 1.000** |
| synth CODE MRR | 0.874 | 0.817 |
| tb2 CMD MRR | 0.778 | 0.647 |
| tb2 NOTE MRR | 0.979 | 0.915 |

Unconditional newest-first fixes "current value" questions and damages every other type. Supersession must be conditional on query intent or left to the reader with timestamps shown (design in [05](../05-memory-architecture.md) §6).

### 7.8 Agent-driven exploration (H8; simulation, not a model run)

`explore.go` replays today's path: `recall` names threads; the agent pages each with `read_thread(transcript=true)` under `runtime/transcript.go` bounds (40 messages, 32 KiB per page, newest first). *Oracle* skips non-gold threads free and stops on the page with the evidence (lower bound); *exhaustive* pages every thread ranked above gold (upper bound).

| Corpus / type | Found via recall + pages | Oracle calls / bytes | Exhaustive calls / bytes | One raw call: located / bytes |
|---|---:|---:|---:|---:|
| tb2 ERR | 0.200 | 2.38 / 48,244 | 14.38 / 367,314 | 1.000 / 7,041 |
| tb2 CMD | 0.325 | 2.85 / 59,164 | 8.54 / 199,963 | 0.900 / 8,366 |
| tb2 NOTE | 1.000 | 2.25 / 46,938 | 2.98 / 63,855 | 1.000 / 7,945 |
| omp ERR | 0.025 | 5.00 / 129,684 | 64.00 / 1,890,546 | 0.700 / 8,223 |
| omp CMD | 0.075 | 41.00 / 1,253,928 | 199.67 / 6,134,044 | 0.775 / 8,167 |

**H8 supported** as a cost bound: even an oracle agent spends 7–150× the bytes of one raw call, and mostly never reaches the evidence because `recall` did not name the right thread.

### 7.9 Cost

| Corpus | Raw text | Exchange units | In-memory build | Query mean (raw-exch-code) | Result size |
|---|---:|---:|---:|---:|---:|
| synth (1 world) | 0.22 MB | 2,680 | 16 ms | 0.05–0.2 ms | 0.6–3.6 KB |
| tb2 | 11.9 MB | 5,160 | 0.92 s | 0.8–6.0 ms | 7–8.4 KB |
| omp | 400.8 MB | 114,667 | 28.7–35.2 s | 50–190 ms (p95 ≤ 381 ms) | ~8.2 KB |

The prototype rebuilds an in-memory index per run; a production version would index incrementally at write time (05 §7). The final omp run took 3,693 s wall and peaked at **6.7 GB resident** with ten retrievers' indexes over the same corpus held at once; the footprint of one index was not measured. Embedding cost on CPU: 476 s for 21,489 tb2 chunks.

### 7.10 A1 (post-hoc): two lists instead of one fused ranking

Added after §7.3 showed fusion losing on both sides; exploratory, computed from the same `perquery.jsonl` by `split_lists.py`, no new retrieval run. At the same 8-item budget: *fused* = `hybrid-lc+raw` top 8; *split* = top 4 of `lc-recall` plus top 4 of `raw-exch-code`, shown as two lists; *either@1* = gold is the first item of either list.

| Corpus / type (N) | lc@8 | raw@8 | fused@8 | split 4+4 | fused@1 | either@1 |
|---|---:|---:|---:|---:|---:|---:|
| tb2 ERR (40) | 0.200 | 1.000 | 1.000 | 1.000 | 0.200 | **1.000** |
| tb2 CMD (40) | 0.325 | 0.975 | 0.950 | 0.950 | 0.250 | **0.675** |
| tb2 NOTE (40) | 1.000 | 1.000 | 1.000 | 0.975 | 0.925 | **0.975** |
| omp ERR (40) | 0.025 | 0.900 | 0.750 | 0.725 | 0.125 | **0.475** |
| omp CMD (40) | 0.075 | 1.000 | 0.975 | 0.975 | 0.625 | **0.900** |
| omp GOAL (30) | 1.000 | 0.767 | 1.000 | 1.000 | 0.700 | **1.000** |
| synth CODE (150, seed 1 / 2) | 0.007 / 0.000 | 0.920 / 0.987 | 0.920 / 0.973 | 0.907 / 0.927 | 0.773 / 0.813 | **0.847 / 0.873** |
| synth UPDATE (50, seed 1 / 2) | 0.060 / 0.000 | 1.000 / 1.000 | 1.000 / 1.000 | 1.000 / 1.000 | 0.860 / 0.800 | **1.000 / 1.000** |

Two lists keep each retriever's first hit in first position, where fusion demotes it; coverage within the budget is equal to fusion within 0.03. The design consequence (one `recall` result with a *threads* section and an *evidence* section) is in [05](../05-memory-architecture.md) §5.3. Whether a model reads the second list is a model-in-loop question (EXP-002).

## 8. Conclusions and limits

1. **Raw episodes must be retrievable evidence** (H1, H2a, H8). Curated fields do not contain tool errors or commands; no ranker over them can find those.
2. **Raw retrieval does not replace curated fields** (H2b rejected on omp GOAL). Topic and decision queries need goal/notes/resolution; evidence queries need raw units. Equal-weight fusion is worse than either on its own type (H6 rejected; `hybrid-lc+raw` on omp).
3. **Lexical first.** BM25 with a code-aware tokenizer over call+result units is the best single method on every real query type tested; a small multilingual embedding is useful only for paraphrase and cross-lingual queries (H5).
4. **Abstention is required before any raw evidence is pushed to the model**, and is weak in very large histories (H7a).
5. **Supersession needs intent**, not a global recency rule (R1).
6. **Show curated threads and raw evidence as two lists, not one fused ranking** (A1, post-hoc): it keeps each retriever's top hit first at the same coverage.

Limits: known-item real queries (§5); one embedding model, truncated to 8 chunks per unit; artificial pooling of TB2 trials; OMP corpus from another harness and partly about this very research; thresholds swept on test queries; no model in the loop, so no claim about task success, token savings in a real run, or whether the model uses what it receives.

## 9. Reproduction

```sh
cd wt/cognitive-evolution
go test -count=1 ./internal/cogevo/...
go build -o /tmp/lc-cogevo-bin/retrieval-exp ./internal/cogevo/cmd/retrieval-exp
B=/tmp/lc-cogevo-bin/retrieval-exp
EV="$(cd ../../bench/evidence && pwd)"   # workspace bench/evidence
(cd "$EV" && find . -name lumencortex.db -size +50k | grep -v lcx-runtime-test- | sort) > /tmp/lc-dbs-real.txt   # 260 paths

# embedding inputs, then vectors (python3 venv with fastembed 0.9.1, numpy; model cached locally)
$B -corpus synth -worlds 5 -export-embed /tmp/exp001/emb-synth
$B -corpus tb2 -dbs /tmp/lc-dbs-real.txt -dbroot "$EV" -per-type 40 -export-embed /tmp/exp001/emb-tb2
for d in /tmp/exp001/emb-synth/w* /tmp/exp001/emb-tb2/w0; do python internal/cogevo/cmd/retrieval-exp/embed.py "$d"; done

$B -corpus synth -worlds 5 -embed /tmp/exp001/emb-synth -out /tmp/exp001/final/synth-seed1
$B -corpus synth -worlds 5 -seed 2 -out /tmp/exp001/final/synth-seed2
$B -corpus tb2 -dbs /tmp/lc-dbs-real.txt -dbroot "$EV" -per-type 40 -embed /tmp/exp001/emb-tb2 \
   -out /tmp/exp001/final/tb2 -private /tmp/exp001-private/tb2
$B -corpus omp -omp-root ~/.omp/agent/sessions -omp-limit 40 -per-type 40 \
   -out /tmp/exp001/final/omp -private /tmp/exp001-private/omp
```

Every output directory has `meta.json` (arguments, Go version, platform, seed, source SHA-256 list, corpus statistics), `tables.md`, `metrics.json`, `deltas.json`, `abstention.json`, `exploration.json` and `perquery.jsonl`. Reproducibility checks actually run: synth seed 1 and tb2 re-run → identical point estimates (diff of `tables.md`); omp run 1 vs final → identical retrieval metrics, only bootstrap bounds (R3) and latencies (shared machine) differ. Re-check at commit time (2026-12-01, binary rebuilt from the committed tree): synth seeds 1 and 2 re-run → `perquery.jsonl` identical to the committed copy once `latencyUs` is removed (6,160 and 4,840 rows), `abstention.json`, `deltas.json` and `exploration.json` byte-identical; `tables.md` differs only in latency and build-time columns, so it is never byte-identical. `split_lists.py RESULTS_DIR...` reproduces §7.10 from a directory holding `perquery.jsonl` or `perquery.jsonl.gz`: the committed synth directories, or the uncommitted tb2 and omp output directories. `-private` holds real query texts and must stay outside the repository; the committed copies omit `perquery.jsonl` for real corpora (it names sessions) and keep it for synth.

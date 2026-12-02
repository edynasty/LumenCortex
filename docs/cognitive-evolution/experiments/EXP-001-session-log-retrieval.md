# EXP-001 — Raw session-log retrieval vs thread recall (offline)

- **Status:** run complete 2026-12-01; **revised the same day (R4, §2.1)** after a challenge review found that the TB2 error queries were fingerprinted by runtime bookkeeping. Numbers in §7 are R4 unless marked pre-R4; the superseded tables are kept in §10. Mechanism-level result after R4: **EXPERIMENTALLY_SUPPORTED** for H1, H2a, H8; **weak** for H4 (real commands) and H7a; **REJECTED** for H2b, H3, H6; mixed for H5. No model was called; nothing here measures task success (that is EXP-002).
- **Code:** `internal/cogevo/sessionlog` (retrieval prototype, PROTOTYPED, not wired into any run path), `internal/cogevo/corpus` (corpus loaders, shared with EXP-003), `internal/cogevo/cmd/retrieval-exp` (harness), `internal/cogevo/cmd/retrieval-exp/embed.py` (embedding baseline).
- **Code revision:** worktree `wt/cognitive-evolution`, branch `research/cognitive-evolution`, base `d0e631d4830ee82b2f1e91bc1367e8b1915928da`. Pre-R4 runs: the tree of research commit `6717dda`. R4 runs: the tree of the commit that adds `results-r4/` (§9).
- **Results (aggregates, committed):** R4 in [`EXP-001/results-r4/`](EXP-001/results-r4/) (tb2 query seeds 1–5, omp); pre-R4 in [`EXP-001/results/`](EXP-001/results/), kept unchanged as evidence. Per-query rows and real-data query texts are **not** committed (§9).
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
| **R4** | Tool results are indexed and mined for queries as rendered text (`sessionlog.ResultText`): a JSON object result becomes `key: value` lines, and the runtime's per-call `deadline` report is dropped in both its forms | Phase-2 challenge review, §2.1 | **Every real-corpus number.** tb2 and omp query sets were redrawn (same seed, different candidate pools, so all types changed); synth retrieval is unchanged (only the `bytes` of rows showing a JSON health-check result) |

### 2.1 Challenge review (R4)

A review of the finished experiment, done before any design was built on it, looked for ways the numbers could be wrong in LC's favour. Findings, each with the evidence that decided it:

| ID | Finding | Evidence | Consequence |
|---|---|---|---|
| C1 | **Fingerprinted error queries.** Every tool result of a run with a deadline carries `"deadline":{"remainingSec":867,…}` (`internal/agent/deadline.go` `annotate`). All 40 pre-R4 tb2 ERR queries and 3 of 40 ABSTAIN queries contained those numbers; no person or agent searches by them, and they identify one call | Private pre-R4 query file: 40/40 ERR texts match `remainingSec` | Pre-R4 tb2 ERR R@1 1.000 was inflated; fixed by R4 |
| C2 | **Selection bias in ERR.** A JSON result is one line, so only short results (≤ 160 bytes including the deadline report) qualified as error lines | Pre-R4 tb2 ERR queries: 40/40 are a tool `"error"` member (contract errors such as path escapes, note size), 0/40 carry `exitCode`/`stderr`/`stdout`; 125 tb2 ERR atoms pre-R4 vs 2,698 after rendering | ERR now samples shell and tool errors; H1 tb2 row recomputed |
| C3 | **Sampling variance.** One seed draws 40 queries per type; a different draw moves MRR by up to 0.18 (tb2 CMD `raw-exch-code` 0.564–0.743 over five seeds) | `results-r4/tb2-seed2..5` | Orderings with gaps below ~0.1 are not read from one draw; §7.2 reports the five-seed range |
| C4 | **One random stream for all types.** Changing one candidate pool changes every type's draw | R4 redrew all tb2 types though only ERR candidates changed | Rule added to [13](../13-experiment-methodology.md) §2: one random stream per query type |
| C5 | **NOTE is not independent of raw.** A note's text is also in its `note_write` call arguments, so raw retrieval finds a NOTE query through the call, not through other evidence | Code reading: `note_write` arguments carry the text | NOTE measures "the copy in the transcript is as findable as the curated field", nothing more |
| C6 | **Rare-atom bias.** Queries with > 5 gold sessions are dropped; 31 of 40 R4 tb2 ERR queries have exactly one gold session | Private R4 query file | Favours exact lexical matching; common errors (the ones an attention push would see most) are under-represented. Kept, stated as a limit |
| C7 | **Forked subagent duplicates its parent (found in EXP-003 R3).** An OMP subagent started with its parent's context repeats the parent's transcript prefix, so a query atom from the shared prefix has two gold sessions holding the same text, and the prefix is indexed twice as a distractor for other queries | Of the 31 omp subagent sessions that are gold for some query, 1 is forked (`…f1c853/P0OwnerContract`, 3,917 of its 9,524 tool-call ids are the parent's); it is gold for 9 of 160 omp queries (8 ERR, 1 CMD, 0 GOAL/ABSTAIN). Recomputed from `results-r4/omp/perquery.jsonl` without those 9: ERR R@1 changes by −0.006 to +0.044 per method, CMD R@1 by −0.006 to +0.014 | The 9 queries score below average for every method, so the duplicate did not make them easy. Gaps ≥ 0.1 (the only orderings §7 reads, C3) are unchanged; gaps among raw variants below 0.1 shift (ERR `raw-exch-code-newest` 0.600 vs `-sum3` 0.575 becomes 0.594 vs 0.594). §7 omp numbers stand as computed. tb2 is unaffected: across all 260 databases, 0 of 4,518 tool-call ids recur in a second session |

The known-item threat (§5), the artificial pooling of TB2 trials (§4) and the self-reference of the omp corpus (§4) were already stated and are unchanged.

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
| **tb2** | All 260 LC databases under `bench/evidence` larger than 50 KB, excluding Linux unit-test fixtures (`find . -name lumencortex.db -size +50k \| grep -v lcx-runtime-test-`; 260 distinct SHA-256); opened read-only (`mode=ro&immutable=1`); maintenance sessions excluded; tasks hashed 1-in-7 into a held-out set | 212 evaluation sessions, 6,569 messages, 10.9 MB rendered raw text (11.9 MB pre-R4, as JSON); 88 notes, 141 finals, 138 resolutions | Real LC tool output, notes, and goals | Each trial ran alone in its workspace; pooling them into one "workspace" is artificial. Many sessions are repeats of one task |
| **omp** | Newest 40 top-level OMP sessions of this project before 2026-12-01 plus their subagent transcripts, converted by Core's own importer `internal/ompsession` | 285 sessions, 179,105 messages, 400.4 MB rendered raw text (400.8 MB pre-R4); no notes; 280 final answers | Long, multi-session, multi-agent coding history at realistic scale | Different harness; no Task State, so recall sees only goal + final; the corpus includes the transcripts of the agents that designed this experiment |

Real-data queries (§5) are drawn per run with seed 1; held-out tasks are removed from the evaluation corpus and become abstention sources.

## 5. Queries and gold labels

| Type | Corpus | How built | Gold |
|---|---|---|---|
| ERR | real | An error-pattern line (24–160 bytes) of a tool result as rendered text (R4); the query is ≤ 6 of its content words in original form (`sampleWords`) | Sessions whose raw text contains the normalized line; queries with > 5 gold sessions dropped |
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
| tb2 | 2,698 | 6 (0.2%) | 54 (2.0%) | 1,767 | 0 | 43 (2.4%) |
| omp | 292,980 | 38 (0.01%) | 463 (0.2%) | 12,779 | 1 | 84 (0.7%) |

**H1 supported** (pre-R4 tb2: 125 ERR atoms, none covered; C2). Notes, resolution and final answers almost never restate the error text or the command. This is why every row below where `lc-recall` scores low on ERR/CMD is a *coverage* failure, not a ranking failure: `summary-bm25` (a better ranker on the same fields) is equally blind.

### 7.2 Real LC corpus (tb2)

Query seed 1, all methods including the embedding baseline:

| Type (N) | Method | R@1 | MRR | Ev located | Bytes | µs mean |
|---|---|---:|---:|---:|---:|---:|
| ERR (40) | lc-recall | 0.125 | 0.194 | 0.000 | 7,278 | 17,571 |
| | raw-msg-code | 0.925 | 0.946 | 0.975 | 7,235 | 1,693 |
| | **raw-exch-code** | **0.900** | **0.931** | 0.950 | 8,032 | 1,819 |
| | raw-session-code | 0.850 | 0.888 | 0.975 | 4,775 | 6,954 |
| | embed-exch | 0.550 | 0.657 | 0.750 | 7,939 | 14,952 |
| | hybrid-raw+embed | 0.800 | 0.865 | 0.950 | 8,014 | 14,244 |
| CMD (40) | lc-recall | 0.075 | 0.115 | 0.000 | 8,230 | 18,038 |
| | raw-msg-lc | 0.625 | 0.702 | 0.850 | 7,449 | 2,815 |
| | raw-msg-code | 0.550 | 0.658 | 0.850 | 7,465 | 2,712 |
| | raw-exch-code | 0.475 | 0.564 | 0.725 | 8,368 | 1,662 |
| | embed-exch | 0.225 | 0.339 | 0.550 | 8,267 | 11,870 |
| | hybrid-raw+embed | 0.425 | 0.533 | 0.775 | 8,379 | 13,413 |
| NOTE (40) | lc-recall | 0.850 | 0.904 | 1.000 | 9,149 | 26,575 |
| | **raw-exch-code** | **0.900** | **0.937** | 1.000 | 8,014 | 1,217 |
| | embed-exch | 0.350 | 0.549 | 0.725 | 7,982 | 12,141 |
| GOAL (16) | every lexical method except sum3 (0.948) | 1.000 | 1.000 | – | 4,187–7,064 | – |

Paired deltas vs `lc-recall` (MRR, 95% CI): ERR raw-exch-code +0.738 [+0.608, +0.850], raw-msg-code +0.752 [+0.628, +0.871]; CMD raw-exch-code +0.449 [+0.286, +0.597], raw-msg-code +0.542 [+0.396, +0.675]; NOTE raw-exch-code +0.033 [−0.033, +0.106] (no difference); embed-exch on NOTE −0.355 [−0.494, −0.219].

Five query draws (seeds 1–5, lexical methods; C3). MRR range, and how many of the five draws favour the first method of a pair:

| Type | lc-recall | raw-msg-lc | raw-msg-code | raw-exch-code | hybrid-lc+raw | Orderings |
|---|---|---|---|---|---|---|
| ERR | 0.194–0.336 | 0.863–0.933 | 0.883–0.946 | 0.883–0.933 | 0.582–0.643 | raw-exch > lc-recall 5/5; exch > msg-code 3/5; msg-code > msg-lc 5/5 |
| CMD | 0.115–0.256 | 0.613–0.786 | 0.653–0.788 | 0.564–0.743 | 0.279–0.528 | raw-exch > lc-recall 5/5; msg-code > exch 4/5; msg-code > msg-lc 4/5 |
| NOTE | 0.888–0.923 | 0.888–0.948 | 0.929–0.941 | 0.937–0.963 | 0.917–0.946 | raw-exch > lc-recall 5/5, by 0.02–0.07; exch > msg-code 5/5 |
| GOAL | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – |

The pre-R4 headline (ERR R@1 1.000 vs 0.000) is superseded: over the five draws `raw-exch-code` puts an error's session first for 85–90% of queries, `recall` for 13–28% (R@1 per draw: 0.900/0.850/0.875/0.900/0.850 vs 0.125/0.250/0.250/0.275/0.275).

### 7.3 Large multi-agent corpus (omp)

One query draw (seed 1); the 637 s run makes five draws affordable but they were not run, so gaps below ~0.1 are not read (C3).

| Type (N) | Method | R@1 | MRR | Ev located | µs mean / p95 |
|---|---|---:|---:|---:|---:|
| ERR (40) | lc-recall | 0.050 | 0.071 | 0.000 | 67,753 / 104,214 |
| | summary-bm25 | 0.075 | 0.099 | 0.000 | 617 / 1,531 |
| | raw-msg-code | 0.525 | 0.613 | 0.625 | 100,871 / 265,084 |
| | raw-exch-code | 0.525 | 0.621 | 0.700 | 54,549 / 120,400 |
| | raw-exch-code-sum3 | 0.575 | 0.678 | 0.750 | 49,902 / 98,678 |
| | hybrid-lc+raw | 0.225 | 0.405 | 0.550 | 86,721 / 142,578 |
| CMD (40) | lc-recall | 0.050 | 0.070 | 0.000 | 50,702 / 69,183 |
| | raw-msg-code | **0.925** | **0.958** | **0.925** | 263,251 / 780,603 |
| | raw-exch-code | 0.800 | 0.866 | 0.725 | 148,057 / 380,634 |
| | hybrid-lc+raw | 0.550 | 0.695 | 0.700 | 162,778 / 234,964 |
| GOAL (30) | **lc-recall** | **0.967** | **0.983** | – | 41,984 / 51,443 |
| | summary-bm25 | 0.800 | 0.860 | – | 262 / 414 |
| | raw-exch-code | 0.233 | 0.418 | – | 45,733 / 99,141 |
| | raw+summary-exch-code | 0.333 | 0.519 | – | 46,245 / 94,273 |
| | hybrid-lc+raw | 0.667 | 0.801 | – | 88,100 / 160,329 |

Paired deltas vs `lc-recall` (MRR, 95% CI): ERR raw-exch-code +0.549 [+0.416, +0.687]; CMD raw-msg-code +0.888 [+0.796, +0.959], raw-exch-code +0.796 [+0.687, +0.894]; GOAL raw-exch-code −0.566 [−0.702, −0.425], hybrid-lc+raw −0.182 [−0.288, −0.089].

The query sets share 1 ERR, 1 CMD and 15 GOAL texts with pre-R4 (C4), so pre-R4 and R4 omp rows are different samples, not a before/after of one sample. The embedding baseline was not run on omp: tb2 took 476 s for 21,489 chunks (~45 chunks/s on CPU), and omp's 114,667 exchange units would take hours; tb2 already rejects the model as a primary retriever.

**H2b rejected on omp GOAL:** in long sessions, the many units that mention a topic word in passing outrank the session whose *goal* it was. Raw retrieval cannot replace curated fields for topic queries; and naive RRF of both (`hybrid-lc+raw`) loses on both sides (GOAL 0.801 < 0.983; ERR 0.405 < 0.621).

### 7.4 Synthetic phenomena (5 worlds, seed 1; seed 2 reproduces every ordering)

Unchanged by R4: re-running seeds 1 and 2 with the R4 binary gives `perquery.jsonl` identical to the pre-R4 committed copy once `latencyUs` and `bytes` are removed (synth seed 1 re-used the pre-R4 synth vectors).

| Type (N) | lc-recall | raw-msg-lc | raw-exch-code | embed-exch | hybrid-raw+embed |
|---|---:|---:|---:|---:|---:|
| ERR (60) R@1 | 0.000 | 1.000 | 1.000 | 0.883 | 0.983 |
| CODE (150) MRR | 0.001 | 0.585 | 0.874 | 0.120 | 0.538 |
| CJK (30) R@1 | 0.000 | 1.000 | 1.000 | 0.500 | 0.767 |
| PARA (60) hit@8 | 0.000 | 0.133 | 0.133 | 0.250 | **0.317** |
| XLING (30) hit@8 | 0.000 | 0.167 | 0.167 | 0.200 | **0.333** |
| UPDATE (50) R@1 / Latest@1 | 0.000 / 0.000 | 1.000 / 0.420 | 1.000 / 0.440 | 0.860 / 0.480 | 0.920 / 0.460 |

`lc-recall` is ~0 everywhere in synth because synthetic finals do not restate facts (`-cover 0`), the designed worst case for curated fields; tb2 and omp are the realistic cases. Embedding on real tb2 (seed 1): ERR MRR 0.657, CMD 0.339, NOTE 0.549, each below `raw-exch-code` (0.931, 0.564, 0.937).

### 7.5 Granularity, tokenizer and ablations (H3, H4)

tb2 column: difference in MRR (first minus second), min..max over the five draws, and in how many draws the first is higher.

| Comparison | synth | tb2, five draws | omp | Reading |
|---|---|---|---|---|
| code vs LC tokenizer (msg units) | CODE 0.841 vs 0.585 | ERR +0.008..+0.020 (5/5); CMD −0.044..+0.059 (4/5) | ERR 0.613 vs 0.559; CMD 0.958 vs 0.951 | **H4 supported, weak on real data**: large on synthetic identifiers, ≤ 0.06 on real commands and errors |
| exchange vs message units | CODE 0.874 vs 0.841 | ERR −0.015..+0.017 (2/5); **CMD −0.132..+0.006 (1/5)**, Ev located −0.050..−0.175 in every draw; NOTE +0.002..+0.029 (5/5) | ERR 0.621 vs 0.613 (located 0.700 vs 0.625); **CMD 0.866 vs 0.958** | **H3 rejected on real data**: exchange units tie on errors and lose on commands, where the result text dilutes the call. Revision in [05](../05-memory-architecture.md) §5.1: index messages, show the exchange |
| session-level units, Ev snippet | – | seed 1: ERR 0.600, CMD 0.475, NOTE 0.300 (exchange 0.625, 0.725, 0.900) | ERR 0.225, CMD 0.125 | Session units find the session but not the evidence once sessions are long: rejected |
| sum3 vs max aggregation | CODE 0.636 vs 0.874 | ERR −0.084..−0.028 (0/5); CMD −0.120..−0.052 (0/5) | ERR 0.678 vs 0.621; CMD 0.863 vs 0.866 | Max kept; sum3 helped only omp ERR in one draw |
| BM25 k1 0.9 / b 0.4 vs 1.2 / 0.75 | CODE 0.882 vs 0.874 | ERR −0.046..+0.025 (2/5); CMD −0.075..+0.058 (2/5) | ERR 0.652 vs 0.621; CMD 0.862 vs 0.866 | No consistent winner; defaults kept |
| + summary unit | = | ERR −0.012..0 ; CMD −0.005..+0.009 | GOAL 0.519 vs 0.418 | Helps topic queries a little, not enough |

### 7.6 Abstention (H7a)

`lc-recall` returns hits for any shared token and exposes no score: FalseHit 1.000 on tb2 and omp, 0.183 on synth (synthetic held-out evidence shares few words with the corpus). Raw methods return a coverage score (idf-weighted share of query terms the top unit contains). Sweep of a threshold τ on that score:

| Corpus | Method | τ | FalseHit | Positives answered | Answered with gold at rank 1 (share of all positives) |
|---|---|---:|---:|---:|---:|
| synth | raw-exch-code | 0 | 0.667 | 0.908 | 0.737 |
| | | 0.8 | 0.450 | 0.855 | 0.718 |
| tb2 | raw-exch-code | 0 | 1.000 | 1.000 | 0.787 |
| | | 0.8 | 0.450 | 0.978 | 0.772 |
| | | 1.0 | 0.325 | 0.963 | 0.772 |
| tb2 | raw-msg-code | 0.8 | 0.325 | 0.971 | 0.801 |
| omp | raw-exch-code | 0 | 1.000 | 1.000 | 0.545 |
| | | 0.8 | 0.775 | 0.918 | 0.518 |
| | | 1.0 | 0.600 | 0.800 | 0.464 |
| synth | embed-exch | 0.6 | 0.017 | 0.176 | 0.132 |

**H7a weak.** FalseHit falls with τ while most positives stay answered, so the hypothesis is not falsified, but the signal is poor: even requiring every query term **the index holds** in one unit (τ = 1.0; a query term that occurs nowhere is left out of the coverage, [EXP-006](EXP-006-evidence-index-storage-and-abstention.md) §0 and R3) leaves a false hit for a third of tb2 no-answer queries and for 60% on omp, where large histories contain most words of any short query. Pre-R4 tb2 looked better (0.275 at τ 0.8) on a different no-answer sample, 3 of whose 40 queries carried deadline numbers (C1); the two samples share no query. A raw retriever without abstention has **more** false hits than recall on synth (0.667 vs 0.183). Consequence for design: lexical coverage alone cannot license an unrequested push ([04](../04-target-architecture.md) §4.1); a pulled `recall` may show low-coverage evidence marked as such. Cosine similarity of the small embedding model separates poorly (to reach FalseHit 0.017 it answers only 17.6% of positives). A rule chosen on a dev split and tested on held-out queries (EXP-006 §7.3) did not reach 0.10 either: tb2 0.193, omp 0.306.

### 7.7 Supersession (R1, exploratory)

| Metric | raw-exch-code | raw-exch-code-newest |
|---|---:|---:|
| synth UPDATE Latest@1 (seed 1 / seed 2) | 0.440 / 0.480 | **1.000 / 1.000** |
| synth CODE MRR | 0.874 | 0.817 |
| tb2 ERR / CMD / NOTE MRR (seed 1) | 0.931 / 0.564 / 0.937 | 0.898 / 0.557 / 0.837 |
| tb2, five draws | – | lower on ERR, CMD and NOTE in 5/5 draws (by 0.008–0.137) |

Unconditional newest-first fixes "current value" questions and damages every other type. Supersession must be conditional on query intent or left to the reader with timestamps shown (design in [05](../05-memory-architecture.md) §6).

### 7.8 Agent-driven exploration (H8; simulation, not a model run)

`explore.go` replays today's path: `recall` names threads; the agent pages each with `read_thread(transcript=true)` under `runtime/transcript.go` bounds (40 messages, 32 KiB per page, newest first). *Oracle* skips non-gold threads free and stops on the page with the evidence (lower bound); *exhaustive* pages every thread ranked above gold (upper bound).

| Corpus / type | Found via recall + pages | Oracle calls / bytes | Exhaustive calls / bytes | One raw call: located / bytes |
|---|---:|---:|---:|---:|
| tb2 ERR | 0.200 | 3.12 / 72,398 | 6.88 / 167,654 | 0.950 / 8,032 |
| tb2 CMD | 0.250 | 2.70 / 52,798 | 12.10 / 310,025 | 0.725 / 8,368 |
| tb2 NOTE | 1.000 | 2.17 / 44,791 | 3.02 / 65,601 | 1.000 / 8,014 |
| omp ERR | 0.150 | 39.50 / 1,204,646 | 68.67 / 2,068,177 | 0.700 / 8,234 |
| omp CMD | 0.125 | 53.40 / 1,644,674 | 89.40 / 2,732,927 | 0.725 / 8,098 |

**H8 supported** as a cost bound: for errors and commands even an oracle agent spends 6.3–203× the bytes of one raw call, and for 75–88% of those queries never reaches the evidence because `recall` did not name the right thread.

### 7.9 Cost

| Corpus | Raw text | Units | In-memory build | Query mean | Result size |
|---|---:|---:|---:|---:|---:|
| synth (1 world) | 0.22 MB | 2,680 exchange | 16 ms | 0.05–0.2 ms | 0.6–3.6 KB |
| tb2 | 10.9 MB | 5,160 exchange / 8,548 message | 0.92 s / 0.88 s | 0.8–1.8 ms / 0.9–2.7 ms | 6.4–8.4 KB |
| omp | 400.4 MB | 114,667 exchange / 218,238 message | 31.2 s / 39.3 s | 46–148 ms / 72–263 ms (p95 ≤ 381 / 781 ms) | 7.4–8.2 KB |

Message units, which §7.5 favours, cost 1.9× the units and 1.6–1.9× the mean query time of exchange units on omp. The prototype rebuilds an in-memory index per run; a production version would index incrementally at write time (05 §7). The R4 omp run took 637 s wall and peaked at **8.2 GB resident** (`/usr/bin/time -l`) with every retriever's index over the same corpus held at once; the footprint of one index was not measured (EXP-006). The pre-R4 omp run took 3,693 s on a machine shared with other jobs; the two wall times are not comparable. Embedding cost on CPU: 476 s for 21,489 tb2 chunks.

### 7.10 A1 (post-hoc): two lists instead of one fused ranking

Added after §7.3 showed fusion losing on both sides; exploratory, computed from `perquery.jsonl` by `split_lists.py`, no new retrieval run. At the same 8-item budget: *fused* = `hybrid-lc+raw` top 8; *split* = top 4 of `lc-recall` plus top 4 of `raw-exch-code`, shown as two lists; *either@1* = gold is the first item of either list.

| Corpus / type (N) | lc@8 | raw@8 | fused@8 | split 4+4 | fused@1 | either@1 |
|---|---:|---:|---:|---:|---:|---:|
| tb2 ERR (40) | 0.325 | 0.975 | 1.000 | 1.000 | 0.325 | **0.900** |
| tb2 CMD (40) | 0.250 | 0.825 | 0.700 | 0.650 | 0.075 | **0.525** |
| tb2 NOTE (40) | 1.000 | 1.000 | 1.000 | 0.975 | 0.925 | **0.950** |
| omp ERR (40) | 0.150 | 0.850 | 0.725 | 0.700 | 0.225 | **0.525** |
| omp CMD (40) | 0.125 | 0.975 | 0.950 | 0.950 | 0.550 | **0.800** |
| omp GOAL (30) | 1.000 | 0.700 | 1.000 | 1.000 | 0.667 | **0.967** |
| synth CODE (150, seed 1 / 2) | 0.007 / 0.000 | 0.920 / 0.987 | 0.920 / 0.973 | 0.907 / 0.927 | 0.773 / 0.813 | **0.847 / 0.873** |
| synth UPDATE (50, seed 1 / 2) | 0.060 / 0.000 | 1.000 / 1.000 | 1.000 / 1.000 | 1.000 / 1.000 | 0.860 / 0.800 | **1.000 / 1.000** |

tb2 draws 2–5: either@1 0.850–0.925 vs fused@1 0.400–0.475 on ERR, 0.450–0.675 vs 0.225–0.375 on CMD; split@8 within 0.025 of fused@8 (`results-r4/split-lists.md`). Two lists keep each retriever's first hit in first position, where fusion demotes it; coverage within the budget equals fusion's within 0.05. The design consequence (one `recall` result with a *threads* section and an *evidence* section) is in [05](../05-memory-architecture.md) §5.3. Whether a model reads the second list is a model-in-loop question (EXP-002).

## 8. Conclusions and limits

1. **Raw episodes must be retrievable evidence** (H1, H2a, H8). Curated fields do not contain tool errors or commands; no ranker over them can find those. On tb2 a raw lane puts the error's session first for 85–90% of queries (`recall` 13–28%), the command's for 45–65% (`recall` 8–15%).
2. **Raw retrieval does not replace curated fields** (H2b rejected on omp GOAL). Topic and decision queries need goal/notes/resolution; evidence queries need raw units. Equal-weight fusion is worse than either on its own type (H6 rejected).
3. **Lexical first.** BM25 with a code-aware tokenizer is the best single method on every real query type tested; its gain over LC's tokenizer on real data is small (H4 weak). A small multilingual embedding helps only paraphrase and cross-lingual queries (H5).
4. **Index messages, show exchanges** (H3 rejected on real data). Exchange units lose on commands; a call and its result should be indexed separately and the located unit shown with its partner.
5. **Abstention is required and lexical coverage is a weak signal** (H7a weak): no unrequested push may rely on it alone.
6. **Supersession needs intent**, not a global recency rule (R1).
7. **Show curated threads and raw evidence as two lists, not one fused ranking** (A1, post-hoc).
8. **Method:** a single query draw of 40 cannot order methods closer than ~0.1 MRR (C3); runtime bookkeeping in tool results must be stripped before mining queries (C1).

Limits: known-item real queries (§5) and rare-atom bias (C6); NOTE queries are findable through the `note_write` call (C5); one embedding model, truncated to 8 chunks per unit; artificial pooling of TB2 trials; OMP corpus from another harness and partly about this very research, one query draw; thresholds swept on test queries; no model in the loop, so no claim about task success, token savings in a real run, or whether the model uses what it receives.

## 9. Reproduction

R4 (the numbers in §7). Pre-R4 used the same commands with `/tmp/exp001` paths and the tree of `6717dda`.

```sh
cd wt/cognitive-evolution
go test -count=1 ./internal/cogevo/...
go build -o /tmp/lc-cogevo-bin/retrieval-exp ./internal/cogevo/cmd/retrieval-exp
B=/tmp/lc-cogevo-bin/retrieval-exp
EV="$(cd ../../bench/evidence && pwd)"   # workspace bench/evidence
(cd "$EV" && find . -name lumencortex.db -size +50k | grep -v lcx-runtime-test- | sort) > /tmp/lc-dbs-real.txt   # 260 paths

# embedding inputs, then vectors (python3 venv with fastembed 0.9.1, numpy; model cached locally).
# tb2 units changed under R4, so tb2 is re-exported; synth units did not change for retrieval (§7.4).
$B -corpus synth -worlds 5 -export-embed /tmp/exp001/emb-synth
$B -corpus tb2 -dbs /tmp/lc-dbs-real.txt -dbroot "$EV" -per-type 40 -export-embed /tmp/exp001r/emb-tb2
for d in /tmp/exp001/emb-synth/w* /tmp/exp001r/emb-tb2/w0; do python internal/cogevo/cmd/retrieval-exp/embed.py "$d"; done

$B -corpus synth -worlds 5 -embed /tmp/exp001/emb-synth -out /tmp/exp001r/synth-seed1
$B -corpus synth -worlds 5 -seed 2 -out /tmp/exp001r/synth-seed2
$B -corpus tb2 -dbs /tmp/lc-dbs-real.txt -dbroot "$EV" -per-type 40 -embed /tmp/exp001r/emb-tb2 \
   -out /tmp/exp001r/tb2 -private /tmp/exp001r-private/tb2
for s in 2 3 4 5; do
  $B -corpus tb2 -dbs /tmp/lc-dbs-real.txt -dbroot "$EV" -per-type 40 -seed $s \
     -out /tmp/exp001r/tb2-seed$s -private /tmp/exp001r-private/tb2-seed$s
done
/usr/bin/time -l $B -corpus omp -omp-root ~/.omp/agent/sessions -omp-limit 40 -per-type 40 \
   -out /tmp/exp001r/omp -private /tmp/exp001r-private/omp
python3 internal/cogevo/cmd/retrieval-exp/split_lists.py /tmp/exp001r/tb2 /tmp/exp001r/tb2-seed{2,3,4,5} /tmp/exp001r/omp
```

Every output directory has `meta.json` (arguments, Go version, platform, seed, source SHA-256 list, corpus statistics), `tables.md`, `metrics.json`, `deltas.json`, `abstention.json`, `exploration.json` and `perquery.jsonl`. `-private` holds real query texts and must stay outside the repository; the committed copies omit `perquery.jsonl` (and the per-query rows it implies) for real corpora because it names sessions, and keep it for synth. `tables.md` is never byte-identical across runs: it carries latency and build-time columns.

Reproducibility checks actually run for R4 (2026-12-01): (1) the run binary was rebuilt from the tree before commit and its SHA-256 matched the binary that produced every R4 directory (`b3d7b00ab92ed3c0…`); (2) tb2 seed 1 re-run with embeddings → `perquery.jsonl` identical once `latencyUs` is removed (2,464 rows), `abstention.json`, `deltas.json`, `exploration.json` and the private query file byte-identical; (3) synth seeds 1 and 2 → `perquery.jsonl` identical to the pre-R4 committed copy once `latencyUs` and `bytes` are removed. Pre-R4 checks (synth seeds, tb2 re-run, two omp runs) are recorded in the `6717dda` version of this section.

## 10. Pre-R4 record

The pre-R4 text of this report is the version in commit `6717dda`; its aggregates stay in [`EXP-001/results/`](EXP-001/results/), unchanged. The pre-R4 statements that R4 reverses or weakens:

| Pre-R4 statement | Pre-R4 evidence | After R4 | Why |
|---|---|---|---|
| tb2 error evidence R@1 1.000 (raw) vs 0.000 (`recall`) | `results/tb2` | 0.85–0.90 vs 0.13–0.28 over five draws | C1, C2: fingerprinted, tool-error-only queries |
| H3 mixed: exchange better for results, message better for commands | omp ERR 0.604 vs 0.537; omp CMD 0.933 vs 0.979 | Rejected on real data: tie on errors, message better on commands in tb2 4/5 draws and omp | New query sample; five draws |
| H4 supported: tb2 CMD 0.767 vs 0.689 | `results/tb2` | Weak on real data: −0.044..+0.059 on tb2 CMD | C3: one draw |
| tb2 abstention at τ 0.8: FalseHit 0.275, 99.3% answered | `results/tb2` | 0.450, 97.8% answered | Different no-answer sample; C1 |
| Oracle exploration 7–150× the bytes of one raw call | `results/*/exploration.json` | 6.3–203× | New query sample |
| omp peak 6.7 GB resident, 3,693 s | pre-R4 omp log | 8.2 GB, 637 s | Not comparable: shared machine, different units |

Statements that R4 left unchanged: H1 (summary fields hold < 3% of error and command atoms on both corpora), H2a, H2b rejected on omp GOAL, H6 rejected, H8 direction, every synth retrieval number, supersession and the two-list shape (A1).

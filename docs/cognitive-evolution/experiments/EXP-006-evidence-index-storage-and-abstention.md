# EXP-006 — Evidence index: storage, privacy and abstention (offline)

- **Status:** pre-registered 2026-12-02; **done** 2026-12-02 (§7: H-ST-1 and H-ST-3 not falsified; H-ST-2 falsified on the omp-sized table; H-ABS-1 falsified on both corpora). §0 records what was seen before this protocol; §1–6 are the protocol and stay unchanged after the first run; results go in §7 and revisions in §8.
- **Code:** `internal/cogevo/evindex` (hashed postings table over SQLite: build, incremental write, purge, BM25 search; research code, not on any run path), `internal/cogevo/sessionlog` (the EXP-001 in-memory index; `TermIDF` and `EachTerm` added, ranking unchanged), `internal/cogevo/cmd/retrieval-exp` with `-exp006 storage | abstain` (harness, `exp006.go`; it shares EXP-001's corpus loaders and query construction).
- **Design under test:** [05](../05-memory-architecture.md) §5.4 (abstention) and §7 (storage, privacy, lifecycle). **Questions:** RQ4 and RQ10 ([15](../15-implementation-roadmap.md) §1).
- **Level:** Part S is L1 (an implementation against a reference implementation, plus resource measurements on this machine); Part R is L2 (mechanism over stored transcripts, [13](../13-experiment-methodology.md) §1). No model is called; there is no labeller: gold is defined by exact containment as in EXP-001.

## 0. What was seen before this protocol

- EXP-001 (R4) swept the abstention threshold τ over its **test** queries: FalseHit at τ = 1.0 was 0.325 (tb2) and 0.600 (omp) with 96% and 80% of positives answered (EXP-001 §7.6). Those queries are not reused here.
- Reading `sessionlog/index.go` `Search` while writing this protocol: the coverage score sums the idf of matched terms over the idf of the query terms **the index holds**; a query term that occurs nowhere (df = 0) is left out of both. So EXP-001's "τ = 1.0 requires every query term in one unit" is true only of the terms the corpus contains. How many EXP-001 no-answer queries held an unseen term was not counted. This is the reason a coverage over all query terms is an arm below; the EXP-001 text is corrected when this experiment reports (§8).
- EXP-001 measured the in-memory prototype with every retriever's index resident at once (8.2 GB on omp); one index was not measured. No hashed postings table existed before this protocol.
- Core's SQLite settings (`internal/migrate/migrate.go` `dsn`, `openDB`): one connection, `synchronous=NORMAL`, WAL after migration, `busy_timeout`. The table arm uses the same.

## 1. Questions

- **S (storage).** Can the evidence index live as derived tables in the workspace database, holding hashed terms and no text, with BM25 rankings identical to the in-memory prototype, a per-message write cost small next to the agent's own pace, a footprint that is known, and purge and rebuild that leave nothing behind?
- **R (abstention).** Which abstention rule, chosen on a dev split, keeps false hits low on held-out no-answer queries while answering most known-item queries, on a 10 MB and a 400 MB history? What does that rule cost on approximate queries?

## 2. Hypotheses and falsifiers

| ID | Hypothesis | Measured by | Falsified if |
|---|---|---|---|
| H-ST-1 | The table arm returns the same top-8 units in the same order as the in-memory index for every query, scores equal within 1e-9 relative | Part S, every Part R query of both splits and both corpora, and synth | Any difference not explained by a recorded hash collision |
| H-ST-2 | The table arm's write of one message (units, postings, document frequencies, in one transaction) costs at p95 ≤ 1% of the median time per message of a TB2 session | Part S, incremental writes on tb2 and omp-sized tables | p95 above the bar on either corpus |
| H-ST-3 | The table holds no token text; purging a session leaves no unit or posting of it, and a rebuild without the session equals the purged table | Part S | Any sampled token found in the database file; any residue; any difference |
| H-ABS-1 | The abstention rule chosen on dev keeps FalseHit ≤ 0.10 while ≥ 0.80 of known-item positives are answered with a gold session in the top 8 | Part R, test split, decided per corpus (tb2, omp) | Either bound missed on that corpus |

Exploratory, no falsifier: resident heap of one in-memory index; table size per raw byte; cold and warm query latency; bulk build time; the share of no-answer queries with an unseen term; the chosen rule's answered share on perturbed positives (§3.2); the current-value intent rule (§3.3); common-error queries (§3.4).

**Bars.** H-ST-1 is exact by construction of the scoring formula; the only admitted source of difference is a 64-bit hash collision, and the harness counts collisions directly (distinct tokens vs distinct hashes). H-ST-2: an index write that costs at most 1% of the time a TB2 run spends per committed message cannot change the run's pace noticeably; the time per message is measured in measure 0, not assumed. H-ABS-1: 0.10 false hits for a **pulled** `recall` result (the model asked) and 0.80 answered positives; EXP-001's best tb2 point was 0.325 / 0.963, so the bar asks for a threefold reduction of false hits at a small loss of answers. A push is not licensed by this experiment whatever the result ([05](../05-memory-architecture.md) §5.4).

## 3. Mechanisms and arms

### 3.1 Part S — storage

Both arms index the same units: EXP-001's message units (`sessionlog.Extract`, `GranularityMessage`) with the code tokenizer (`sessionlog.TokensCode`), BM25 k1 = 1.2, b = 0.75, Lucene idf.

| Arm | What it is |
|---|---|
| `mem` | `sessionlog.Build` over all units: postings map in process memory, rebuilt on each start (lazy per workspace) |
| `table` | Tables in a scratch SQLite file: `ev_units(unit INTEGER PRIMARY KEY, session TEXT, seq INTEGER, kind INTEGER, len INTEGER)`, `ev_postings(term INTEGER, unit INTEGER, tf INTEGER, PRIMARY KEY(term, unit)) WITHOUT ROWID`, `ev_df(term INTEGER PRIMARY KEY, df INTEGER) WITHOUT ROWID`, `ev_stats(n, total)`. `term` is the 64-bit FNV-1a hash of the token as a signed integer. Query: hash the query tokens, read their postings and df, score in Go with the same formula. No token text, no snippet text: a hit is a locator (session, seq) and the display text is re-read from `session_messages` |

Operations of `table`: **build** (all units in one transaction), **write** (one message's units in one transaction, as the runtime would at commit: insert units, insert postings, upsert df, update stats), **purge** (delete one session's units and postings and decrement df, one transaction), **search**.

### 3.2 Part R — abstention

Ranking: `mem` (equal to `table` by H-ST-1), sessions by their best unit, at most 2 units per session, K = 8 (EXP-001's `raw-msg-code`). For the top unit and a query with distinct terms $Q$, $Q_+ = \{q \in Q : df(q) > 0\}$, $M$ the terms the top unit holds:

| Signal | Definition |
|---|---|
| `cov-known` | $\sum_{q \in M} idf(q) / \sum_{q \in Q_+} idf(q)$ (EXP-001) |
| `cov-all` | $\sum_{q \in M} idf(q) / \sum_{q \in Q} idf(q)$ with $idf(q)$ for $df = 0$ from the same formula ($\ln(1 + (N + 0.5)/0.5)$, the largest value) |
| `rare+cov` | `cov-all` ≥ θ **and** the top unit holds the query term of largest idf |

A rule is a signal and a threshold θ ∈ {0, 0.1, …, 1.0}; a query is answered if its top unit passes the rule. **Choice on dev:** among the 33 rules, the one with the most positives answered with a gold session in the top 8 among rules with FalseHit ≤ 0.10, per corpus; ties → the earlier signal in the table, then the lower θ. If no rule reaches 0.10, the rule with the lowest FalseHit among those answering ≥ 0.5 of positives is chosen and recorded as such. The chosen rule is the only one evaluated on test.

**Perturbed positives (robustness, exploratory).** Each positive query with ≥ 3 terms gets one copy in which one term, chosen by the query seed, is replaced by a token that occurs nowhere in the corpus (drawn from the held-out tasks' vocabulary). This approximates a query whose author remembers one word wrongly; known-item queries never contain an unseen term, which flatters `cov-all` and `rare+cov`. Reported: answered share of perturbed positives under the chosen rule, gold in top 8.

**Positives (clarified 2026-12-02, before the first run).** The known-item positives of H-ABS-1 and of the rule choice are the queries whose gold is the 1–5 sessions that hold one atom: ERR, CMD and NOTE (omp has no notes, so ERR and CMD there). GOAL queries (gold = every session of a task, often more than 5) and ERR-COMMON are reported by type and do not enter the choice or H-ABS-1.

### 3.3 Current-value intent (exploratory)

[05](../05-memory-architecture.md) §6 rule: if the query contains a cue (`current`, `now`, `latest`, `currently`, `现在`, `当前`, `最新`, as whole tokens), sessions whose top units matched exactly the same query terms are reordered newest first; otherwise the ranking is unchanged. Measured: synth UPDATE Latest@1 with and without the rule (synth UPDATE queries start with "current"), the share of real queries of every other type that carry a cue (false triggers), and their MRR with and without the rule.

### 3.4 Common errors (exploratory)

EXP-001 dropped error queries with more than 5 gold sessions (C6), the errors an attention trigger meets most. Here ERR queries with 6–50 gold sessions are drawn as a separate type `ERR-COMMON`; reported: gold@1, precision in the top 8 (share of returned sessions that are gold), and FalseHit is not applicable.

## 4. Data and split

- **tb2:** the 260 LC trial databases of EXP-001 (`/tmp/lc-dbs-real.txt` under `bench/evidence`, read-only), deduplicated; tasks hashed 1-in-7 into a held-out set as in EXP-001 (no-answer sources). **omp:** the EXP-001 omp corpus definition (newest 40 top-level OMP sessions of this project before 2026-12-01 plus subagent transcripts, Core's importer). **synth:** `retrieval-exp` generator, seed 3 (new; seeds 1 and 2 were used by EXP-001).
- **Query split:** a query is dev or test by FNV-1a of `"exp006:" + task key` of its source session (even → dev, odd → test), so dev and test queries come from disjoint tasks; no-answer queries by the same rule over the held-out tasks. The index always holds the whole evaluation corpus.
- **Draws:** fresh seeds 61–65 (tb2) and 61–63 (omp), up to 60 queries per type and split per draw (ERR, CMD, NOTE for tb2; ERR, CMD, GOAL for omp; ERR-COMMON; ABSTAIN), EXP-001's construction otherwise (`queries.go`). Rule choice uses all dev draws pooled; H-ABS-1 uses all test draws pooled, with a bootstrap over tasks for the intervals.
- **Use of the splits:** defects and the rule choice on dev; then code frozen and committed; test run once.

## 5. Measures

0. **Inputs.** Corpus sizes (sessions, messages, units, raw text bytes, distinct tokens, distinct hashes); per TB2 session the time per committed message, $(\text{updated\_at} - \text{created\_at}) / \text{messages}$, and its median over sessions (the H-ST-2 bar); per split and type the query counts; the share of no-answer queries with at least one unseen term.
1. **Part S.** `mem`: Go heap in use after a forced GC, before and after building one index (`runtime.ReadMemStats`), build time. `table`: database file size after build and checkpoint, bytes per raw text byte, bulk build time; incremental write: the last 2,000 messages of the corpus (session order, then seq) are held out of the bulk build and written one per transaction, p50/p95/max per message; purge: 20 sessions drawn by seed, time and residue counts; rebuild without them vs the purged table (row-by-row equality of all four tables, unit ids remapped by (session, seq, kind)); query latency p50/p95 cold (first query after open) and warm; parity: per query, top-8 equality and max relative score difference. Privacy: 2,000 distinct tokens of ≥ 6 bytes drawn by seed from the corpus, searched as bytes in the database file and its WAL.
2. **Part R.** Per corpus, split and rule: FalseHit on no-answer queries, answered share and answered-with-gold@8 share on positives, 95% Wilson intervals; the dev choice; the test values of the chosen rule; perturbed positives; §3.3 and §3.4 measures.

All timings are on this machine (Apple silicon, local SSD), single process, no other harness job running; they are exploratory outside H-ST-2.

## 6. Privacy of outputs

Query texts, atoms and per-query rows of real corpora stay in a private directory outside the repository (`/tmp/exp006-private`); the scratch databases are written there too and deleted after the run. Committed output holds counts, rates, timings, hashes of source files and parameters only.

## 7. Results

### 7.1 Runs

Code frozen at `18c878a` (R1, R2, dev choice committed), binary `/tmp/retrieval-exp-18c878a`, script [`results/run-r3.sh`](EXP-006/results/run-r3.sh), log [`run-r3.log`](EXP-006/results/run-r3.log): Part R test on both corpora 10:46–11:00, then synth intent, then Part S on synth, tb2 (11:00–11:01) and omp (11:01–11:36), 2026-12-02 local time, sequentially. Each output directory holds `tables.md`, `meta.json` (arguments, time, Go version) and the harness log; per-query rows and scratch databases stayed in `/tmp/exp006-private` (§6). **Timing conditions:** no other harness job ran, but the machine was not idle. The EXP-005 test labeller (an OMP subagent: remote model calls plus small local `jq`/Python commands) ran until about 11:27, and the main session ran reads; Part S timings are on that machine state. The earlier Part S runs (`storage-*-r0`, superseded only for their parity queries, R1) are kept for comparison.

### 7.2 Part S — storage

| | tb2 | omp | synth (5 worlds) |
|---|---|---|---|
| Sessions / messages / units | 216 / 6,631 / 8,623 | 285 / 179,105 / 218,238 | 120 / ≈2,670 / ≈3,890 each |
| Unit text | 10.9 MB | 400.2 MB | ≈0.21 MB each |
| Distinct tokens = distinct hashes | 78,174 | 934,456 | yes, all worlds |
| **H-ST-1** parity: queries / differing top-8 / max relative score difference | 4,390 / 0 / 0 | 2,250 / 0 / 0 | 88 / 0 / 0 each |
| `mem`: heap (units + index), build | 27.0 MB, 0.79 s | 507.4 MB, 31.0 s | ≈1.2 MB, 15 ms |
| `table`: file with all units (bulk + 2,000 incremental messages), checkpointed (bytes per text byte) | 26.6 MB (2.44) | 1,219 MB (3.05) | — |
| `table`: purge index (`unit` → postings) at bulk build | 7.9 of 18.2 MB (6,002 units) | 527 of 1,201 MB (215,314 units) | — |
| `table`: bulk build | 0.79 s + 0.15 s purge index | 56.9 s + 13.9 s purge index | — |
| Warm query p50 / p95: `table` vs `mem` | 3.8 / 9.4 vs 1.2 / 2.7 ms | 185 / 965 vs 59 / 262 ms | 0.1 / 0.9 vs 0.01 / 0.3 ms |
| First query after open, p50 / max | 1.6 / 9.9 ms | 153 / 784 ms | — |
| **H-ST-2** incremental write, one message per transaction: p50 / p95 / max | 2.5 / **14.8** / 147 ms | 4.8 / **72.3** / 542 ms | — |
| Purge of 20 sessions: p50 / max; residue; rebuild equal | 9.9 / 82 ms; 0 units, 0 postings; yes | 598 / 15,782 ms; 0, 0; yes | — |
| **H-ST-3** privacy: tokens sampled / found in `ev.db*` | 2,000 / 0 | 2,000 / 0 | — |

Measure 0 bar for H-ST-2: the median time per committed message over 209 tb2 sessions is **2.90 s** (p95 12.25 s), so the bar is 29.0 ms. omp's own sessions take 11.21 s per message; the bar is the tb2 one by §2.

| ID | Result | Decision |
|---|---|---|
| H-ST-1 | 0 differing rankings over 6,640 real and 440 synthetic queries; no hash collision (distinct tokens = distinct hashes in every world) | **Not falsified** |
| H-ST-2 | tb2 p95 14.8 ms ≤ 29.0; omp p95 72.3 ms > 29.0 (r0: 15.3 and 62.7, the same verdicts) | **Falsified on the omp-sized table**; holds on tb2 size |
| H-ST-3 | 0 of 4,000 sampled tokens found in the database files; purge leaves no unit or posting; rebuild without the purged sessions equals the purged table row by row | **Not falsified** |

What the numbers say. The table is an exact, text-free, purgeable copy of the in-memory index, but it is large and slow at 400 MB: three bytes on disk per byte of indexed text (almost half of it the index that makes purge fast), a write p95 of 72 ms that would sit in the writer's commit path unless batched, and a warm query p95 near one second. The in-memory index is three to four times faster to query and costs 1.3–2.5 bytes of heap per text byte, but it must be built: 0.8 s on a tb2-size history, 31 s at 400 MB.

### 7.3 Part R — abstention

Dev choice (committed before the test run, §8 D3): `cov-all ≥ 1.0` on both corpora, by the main criterion on tb2 (dev FalseHit 0.097, answered with gold 0.871) and by the fallback on omp (0.506, 0.903). Test, the chosen rule only:

| Corpus | FalseHit | Answered with gold (ERR, CMD, NOTE) | Task-cluster bootstrap | Per draw FalseHit | Perturbed answered with gold | Decision |
|---|---|---|---|---|---|---|
| tb2 | **0.193** [0.153, 0.242] (58/300) | 0.906 [0.885, 0.923] (788/870) | FalseHit [0.193, 0.193], gold [0.832, 0.943] | 0.167–0.250 over 5 draws | 0/869 | **H-ABS-1 falsified** (FalseHit) |
| omp | **0.306** [0.243, 0.376] (55/180) | 0.878 [0.840, 0.908] (316/360) | FalseHit [0.203, 0.406], gold [0.838, 0.919] | 0.233–0.417 over 3 draws | 0/360 | **H-ABS-1 falsified** (FalseHit) |

By type, answered with gold: tb2 ERR 0.947, CMD 0.917, NOTE 0.848, GOAL 1.000; omp ERR 0.800, CMD 0.956, GOAL 0.455. FalseHit by source (R2): tb2 file content 0/5, other 58/295; omp file content 19/75, other 36/105.

**One held-out task behind the tb2 no-answer queries.** All 300 tb2 test no-answer queries come from a single held-out task (R2(b): "ABSTAIN 1"), so the degenerate bootstrap interval [0.193, 0.193] says nothing about other tasks, and the dev value (0.097, two tasks) and the test value differ by which task supplied the lines. The tb2 verdict is a verdict on that task's lines; every draw of it misses the bar.

**Designer read of the false hits** (after the decision, exploratory; private rows, no text committed). tb2: the 58 false hits are 48 distinct query texts, nearly all built from the held-out task's shell exploration: `cat /tmp/lcx/delivery.json`, `ls -la /app`, `find -maxdepth … -name`, `bash: line N: xxd: command not found`, `except Exception … print(t, e)`. Every indexed session ran commands with the same words, so "every query word in one unit" finds a session that ran a near-identical command. omp: of 12 false hits drawn at random (seed 5), all are Go or TypeScript source lines or test-failure lines that other sessions read or printed in another version, the D1 pattern on fresh data. In both corpora the no-answer construction (a line whose whole normalized text occurs nowhere) does not make a query unanswerable when its words are common in the workspace; FalseHit is therefore an upper bound on misleading hits, but a hit on such a query is also not evidence of the same event.

**What `cov-all` bought** (dev, all rules): at θ = 1.0 FalseHit 0.097 vs 0.170 for `cov-known` on tb2, 0.506 vs 0.539 on omp, at the price of every perturbed positive (tb2 0 vs 0.879 answered with gold under `cov-known ≥ 1.0`; omp 0 vs 0.863). One misremembered word blocks the answer, as §3.2 anticipated. `rare+cov` equals `cov-all` at θ ≥ 0.9 on both corpora: at that coverage the top unit already holds the rarest term.

### 7.4 Exploratory measures

| Measure | tb2 dev / test | omp dev / test |
|---|---|---|
| No-answer queries with a term the history does not hold | 0.623 / 0.530 | 0.283 / 0.350 |
| ERR-COMMON (6–50 gold sessions): gold@1 | 0.869 / 0.889 | 0.844 / 0.861 |
| ERR-COMMON: precision in the top 8 | 0.811 / 0.755 | 0.729 / 0.748 |
| Current-value cue: share of real queries carrying one, per type | ≤ 0.027 / ≤ 0.050 | ≤ 0.022 / ≤ 0.033 |
| Cue-bearing positives: MRR without / with the rule | 1.000 / 1.000 (9); 1.000 / 0.929 (7) | 0.750 / 0.708 (4); 0.938 / 1.000 (8) |

Synth (seed 3, five worlds): UPDATE Latest@1 without the rule 0, 6, 2, 4, 4 of 10; with it 10 of 10 in every world; no non-UPDATE query's top changed and no non-UPDATE query carries a cue. On real queries the cue words are incidental (a `current` in code or a command): the rule fires on at most 5% of any type and moves MRR in both directions on a handful of queries.

### 7.5 Conclusions

1. **Storage.** Both arms are correct and text-free in the sense measured (parity exact, purge exact, no sampled token in the files). Neither dominates: the table costs about 3× the indexed text on disk, a write p95 above the bar at 400 MB and a near-second query p95 there; the in-memory index costs 1.3–2.5× in heap and a cold build of 31 s at 400 MB. On a tb2-size history both are small (27 MB, sub-second build, single-digit-ms queries). The choice is a resource-budget decision (D-02, [05](../05-memory-architecture.md) §7), not a correctness one. **Not modelled:** Core's purge also rewrites other sessions' rows that copy the deleted content (`internal/session/purge.go` `removeCopies`); the table arm's purge here deleted only the purged sessions' units, so H-ST-3's "no residue" covers the purged sessions' own rows, not those copies (found when writing 05 §7 after the run).
2. **Abstention by lexical coverage does not reach 0.10 false hits out of sample** on either corpus. Most false hits are queries made of words that are common in the workspace (generic shell exploration, source code read in several versions), where full coverage is cheap. Coverage gates cost (how many evidence items a pulled `recall` shows), not truth, and it cannot license a push. The rule that minimizes false hits (`cov-all`) blocks any query with one wrong word; the result must then say which term occurs nowhere, a deterministic fact the agent can act on.
3. **Common errors retrieve well** (gold@1 0.86–0.89), which answers [05](../05-memory-architecture.md) open question 2.
4. **The current-value rule is harmless and nearly idle on real queries**; its benefit is shown only on synthetic UPDATE queries.
5. **Method.** A no-answer population from a 1-in-7 task hold-out gives one or two tasks per split on tb2; a future abstention test needs no-answer sources from many tasks, and query construction that excludes lines whose words are common in the workspace if FalseHit is meant to measure misleading answers.

## 8. Revisions

| ID | When | Change | Why | Effect |
|---|---|---|---|---|
| R1 | Before any Part R run (2026-12-02) | The query split is the low bit of SHA-256(`"exp006:"` + task key) (`corpus.Split`), not of FNV-1a. **§4's split rule is superseded** | Found in EXP-008 (§9 P5): FNV-1a's low bit is the parity of the input's odd bytes, so a salt only flips assignments. `'6'` is even like `'8'`, so `exp006:` gave EXP-003's split with dev and test swapped, the same split EXP-008 had. Regression `corpus.TestSplitSaltsAreIndependentAndBalanced` | No Part R output existed. Two Part S runs (tb2, 2026-12-01 23:33Z, committed in `9fe84bc`; omp, 2026-12-02 00:53Z) used the old split to draw their parity queries; storage, incremental write, purge and privacy do not depend on the split. Their outputs are kept as [`storage-tb2-r0/`](EXP-006/results/storage-tb2-r0/) and [`storage-omp-r0/`](EXP-006/results/storage-omp-r0/); Part S is re-run with this split and those runs are the result |
| R2 | After the Part R dev runs, before any test query was run (2026-12-02) | Pre-registered exploratory breakdowns, reported on dev and test: (a) the chosen rule's FalseHit by the source of the no-answer line, `file` (a file-content or search tool: `read_file`, `list_dir`, `find_files`, `read`, `grep`, `glob`, `find`, `ast_grep`, `lsp*`, `*file_contents*`) or `other`; (b) the number of distinct tasks behind each query type. Code: `q6.Source`, `sourceGroup`, `candidate.tool`; the draw is unchanged (no extra random numbers) | Dev observations D1 and D2 below. H-ABS-1 is still decided on the whole no-answer set | Reporting only; the dev choice is unchanged |
| R3 | When reporting (2026-12-02) | The EXP-001 statement "θ = 1.0 requires every query term in one unit" (§0) is corrected in EXP-001 §7.6, [04](../04-target-architecture.md) §4.1 and [05](../05-memory-architecture.md) §5.4: it holds only for the query terms the index holds (`cov-known`); in EXP-006's draws 28–62% of no-answer queries held a term the history does not | §0 | Wording only; no EXP-001 number changes |

**Dev observations, not changed** (the rule choice is the pre-registered one; changing the query construction after reading dev false hits would tune it to the sample):

| ID | Observation | Why not changed |
|---|---|---|
| D1 | **omp no-answer queries are mostly near-duplicates, not unanswerable.** A no-answer query is six words sampled from an error line of a held-out session whose whole normalized line occurs in no indexed session. On omp, `candidates` takes error-looking lines from any tool result, including file reads of this repository's own source. Of 12 false hits drawn at random (seed 5) from the 91 at the chosen rule, all 12 are source-code lines (`t.Fatalf("second kernel running…`, `raise ValueError('cohort plan differs…`, `errors.New("debug operation unavailable…`): other sessions read the same files in other versions or line cuts, so the line differs while all six words sit in one unit. Such a hit finds the same code. omp FalseHit is therefore an upper bound on false hits for this construction; R2(a) reports how much of it comes from file content | The construction is EXP-001's; a cleaner no-answer set for a one-repository history needs a definition of "unanswerable" that is not circular (a query whose words occur nowhere abstains under any coverage rule), recorded as an open question for [05](../05-memory-architecture.md) §5.4 |
| D2 | **Few tasks behind each type.** tb2 dev no-answer queries come from 2 held-out tasks (162 and 138 of 300 queries); omp dev from 15 tasks, two of them 75 and 55 of 180. tb2 dev ERR positives come from 5 tasks, one of them 152 of 300. Wilson intervals over queries understate the uncertainty; tb2 per-draw FalseHit ranges 0.050–0.150 around the pooled 0.097. The test verdict on tb2 depends on very few tasks | The task-cluster bootstrap on test was pre-registered (§4); R2(b) prints the task counts next to it |
| D3 | **omp reaches no rule with FalseHit ≤ 0.10.** The fallback (§3.2) chose `cov-all ≥ 1.0` (FalseHit 0.506 [0.433, 0.578], answered with gold 0.903), the same rule tb2 chose by the main criterion (0.097 [0.068, 0.135], 0.871). Under this rule every perturbed positive is unanswered on both corpora (0/900, 0/357): one unseen word blocks an answer, the cost §3.2 anticipated | The rule is what the protocol picks; H-ABS-1 on omp is expected to fail on test and will be reported as it comes out |

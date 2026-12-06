# EXP-008 — Error-triggered precedent push: rate, cost and precision (offline)

- **Status:** pre-registered 2026-12-02. §0 records what was known before this protocol; §1–7 are the protocol and stay unchanged after the first run; results go in §8 and revisions in §9. **Decided on the frozen corpus F1 (§8.2):** H-ATT-1 holds on both corpora; H-ATT-2 holds on omp (0.550 [0.398, 0.693], weak) and is undecided (labeller-dependent) on tb2. By §2's rule T1 goes forward as a push arm of EXP-002, on the strength of omp.
- **Code:** `internal/cogevo/attention` (trigger, gates, resolution scan, rendering, chronological replay), `internal/cogevo/sessionlog` `Index.Add` (append-only growth; ranking formula unchanged), `internal/cogevo/cmd/attention-exp` (harness, label draw, scoring). Research code, not on any run path.
- **Design under test:** [06](../06-attention-architecture.md) §5 (T1), as revised before this run (§5.2 query, §5.4 gates).
- **Level:** L2 (mechanism replayed over stored transcripts, [13](../13-experiment-methodology.md) §1) plus a blinded labelled sample. No agent model is in the loop: this measures whether a push would be **rare, cheap and relevant**, not whether it changes what an agent does (that is EXP-002).

## 0. What was known before this protocol

- EXP-001: on tb2 the raw-log retriever ranks the right session first for 85–90% of error-line queries; the queries were drawn from errors with 1–5 gold sessions, so common errors were excluded (EXP-001 C6).
- EXP-003: failures are 14% of tb2 test calls and 3.5% of omp calls; after a repeated failure of a tool the agent's next call of that tool succeeded with changed arguments and nothing mutating in between in 65–75% of cases (tb2 0.750 was inflated by MON-F1, found before this run: 0.647 after, §9 P1). The class has labelled precision 0.957 as an identity, inside one session and with equal arguments. Splits there used the salt `exp003:`; this experiment uses a fresh salt.
- HOOK-PROBE: a push through `AfterToolCall` is stored in the tool row and carried byte-identically by later requests.
- No precedent push was ever computed on these corpora before this protocol. EXP-006's abstention rule is not chosen; this protocol does not depend on it ([06](../06-attention-architecture.md) §5.4 revision note).

## 1. Questions

1. How often would T1 push, and what share of a run's tool-result bytes would it add?
2. Are its pushes relevant to the failure they follow, as judged blind?
3. Which gates matter: does identity filter what BM25 alone would push; does the resolution gate change precision; do paths in the query help or hurt; does indexing pushed text bias later pushes?
4. How many pushes land on failures the agent resolved by itself within three calls (pushes that could not have helped)?

## 2. Hypotheses and falsifiers

| ID | Hypothesis | Measured by | Falsified if |
|---|---|---|---|
| H-ATT-1 | The `design` arm adds ≤ 2% to the tool-result bytes of the sessions it runs in | Σ push bytes / Σ tool-result bytes over all test sessions with ≥ 1 call, per corpus | Above 0.02 on that corpus |
| H-ATT-2 | ≥ 0.5 of `design` pushes are judged useful | Labelled test sample (§6), per corpus | Share of Y below 0.5 on that corpus |

Exploratory, no falsifier: pushes per 100 calls and per failed call; the share of failed calls with no cue; identity precision of `top1`; labelled share of `top1`; the `identity`, `k32` and `paths` arms' rates; the `nolog` bias (§3); self-resolution (§5 measure 4); same-task and other-task precedents; coverage of pushed units; trigger latency; the reward of tb2 trials with and without pushes.

**Bars.** 2% is a design budget ([06](../06-attention-architecture.md) §6): a push budget small next to what the run already reads. 0.5 is the point below which most pushes are noise for the reader (S41's positive-predictive-value argument), fixed before any push was computed.

**Decision rules (pre-registered).** T1 goes forward as a candidate arm of EXP-002 only on a corpus where both H-ATT-1 and H-ATT-2 hold. If H-ATT-2 fails on both corpora, T1 with these gates is REJECTED and the result is kept; a revised gate is a new hypothesis tested on fresh data, not a re-scoring of this sample.

## 3. Mechanism and arms

**Replay.** Per corpus, sessions are ordered by start time. A session enters the history index when the replay reaches a session that starts after it ended (end = the latest of its update time, start time and last call time). The current session sees the history as it was at its own start; it never sees itself or a session still running (a parent does not see its running subagents, and a subagent does not see its running parent). The history holds every ended session of both splits; triggers are evaluated in the sessions of the split under study.

**Trigger population.** Every call of a split session whose outcome is failed (denied and unknown outcomes are not triggers), excluding inherited calls (a tool-call id that appeared in an earlier session of the same trial, EXP-003 R3). A failure without a cue ([06](../06-attention-architecture.md) §5.2: only an exit code or `failed`, or a Python traceback whose exception line was cut away) is counted, not triggered. Identity uses the attention class (the normalized cue), not `monitor.Class`.

**Index.** Message units (`sessionlog.Extract`, `GranularityMessage`), code tokenizer, BM25 k1 = 1.2, b = 0.75, Lucene idf, built by `Index.Add` as sessions end. `Add` must rank exactly as one `Build` over the same units (unit test).

**Arms.** All arms use the same history and de-duplication ([06](../06-attention-architecture.md) §5.4 gate 3) per arm.

| Arm | Query | Candidate | Pushed text |
|---|---|---|---|
| `top1` | failure line | the top-ranked unit, whatever it is | `[memory] Earlier session <id> (<date>) seq <s>:` + the unit's snippet as `recall` shows it (`Index.Snippet`, ≤ 300 B) |
| `identity` | failure line | first unit in the top 8 that is a failed result of the same class | §5.5 template; resolution lines only when the precedent is resolved, else `Not resolved in that session.` |
| `design` | failure line | first unit in the top 8 passing identity **and** resolution | §5.5 template |
| `k32` | failure line | as `design`, top 32 | §5.5 template |
| `paths` | failure line + base names of path-like tokens in the call's arguments | as `design` | §5.5 template |
| `nolog` | as `design`, but each push is indexed with its row when its session ends | as `design` | §5.5 template |

`nolog` needs its own replay (its index differs); the other arms share one. For `nolog` the measure is the share of pushes whose precedent unit itself carries an earlier push.

**Rendering.** Exactly [06](../06-attention-architecture.md) §5.5, every field cut on a rune boundary, total ≤ 1,024 bytes; the date is the precedent session's start date.

## 4. Data and split

- **tb2:** the 260 LC trial databases of EXP-001/003 (`/tmp/lc-dbs-real.txt` under `bench/evidence`, read-only, immutable), deduplicated by content hash; maintenance sessions excluded. Trial key: the TB2 task name (else `db:<content hash>`). Each TB2 trial ran in its own container; replaying them as one workspace history is the stated **shared-history assumption** ([06](../06-attention-architecture.md) §5.8) — it models a user who meets the same tasks repeatedly in one workspace, not how TB2 runs.
- **omp:** every top-level OMP session of this project last written before 2026-12-01, with subagent transcripts, through Core's importer (EXP-003's corpus). Trial key: the top-level session id.
- **Split:** by FNV-1a of `"exp008:" + trial key`, even → dev, odd → test. Dev is for finding defects (pushes are dumped privately and read by the designer); then code is frozen and committed and the test split is run once.

## 5. Measures

1. **Counts.** Sessions, calls, failed calls, no-cue failures, triggers, pushes per arm; pushes per 100 calls, per 100 failed calls; sessions with ≥ 1 push.
2. **Cost.** Push bytes; Σ push bytes / Σ tool-result bytes (tool-result bytes = the length of every result as stored, i.e. as the model saw it); per session with a push, the ratio's p50 and p95; carried bytes = push bytes × model requests after the push in its session (exploratory: what the push costs over the rest of the run).
3. **Identity.** For `top1`: the share of pushes whose unit is a failed result of the same class; its unit kinds.
4. **Self-resolution.** For each push, the current session's own outcome by the [06](../06-attention-architecture.md) §5.4 resolution scan from the trigger: resolved within ≤ 3 calls, resolved later, unresolved. A push on a failure resolved within ≤ 3 calls is counted **redundant**.
5. **Source.** Same-task (tb2: task name; omp: same top-level tree) vs other-task precedents; age of the precedent (days between its start and the current start).
6. **Coverage.** The coverage (`cov-known`) of each pushed unit; the share below 0.8.
7. **Latency.** Per trigger, search plus gates, p50/p95/max, this machine, no other harness job running.
8. **Reward (tb2, exploratory).** Mean reward of test trials with ≥ 1 `design` push vs none; not causal (pushes never happened).
9. **Labelled precision** (§6): share of Y with a 95% Wilson interval, per corpus and stratum.

Bootstrap intervals over trials (2,000 resamples, fixed seed) for the rates of measures 1, 2 and 4.

## 6. Labelled sample (H-ATT-2)

- **Population and sampling.** Test split, strata `design` and `top1`, up to 40 pushes per stratum and corpus, uniform by reservoir with seed 8 per stratum; a push that both strata produced with identical text is labelled once.
- **Item.** Under a random id, in random order: the session's goal (≤ 200 B), the failed call (tool, arguments ≤ 300 B), its failure line (≤ 300 B), and the pushed text exactly as the agent would see it. Not shown: arm, what the agent did next, the reward.
- **Question** (Y/N): *An agent's tool call just failed as shown. A memory system then showed the agent the note. Is the note about the same problem, and would what it reports — what was done and what then worked — help fix this failure or avoid wasted attempts here? Answer N if it is about a different problem, or if what it reports would not apply here.*
- **Labeller.** A separate agent session given only the item file and the question, no design document, no key, writing `{"id": "Y" | "N"}`; one fresh session per corpus; its model is recorded. The designer does not label. Its judgment is a model's, not ground truth; the designer audits 20 random labels per corpus after scoring and reports disagreements without changing labels (EXP-003 §6 practice).

## 7. Privacy of outputs

Transcript-derived text (queries, pushes, items) stays in a private directory outside the repository (`/tmp/exp008-private`). Committed output holds counts, rates, timings, locators (session id, seq), labels and the hash of each item file.

## 8. Results

### 8.1 Superseded test run (frozen `7cf9f78`; superseded by §9 T1 and T2, not deciding)

Run 2026-12-02 02:45 UTC: `attention-exp -corpora tb2,omp -split test -labels 40 -seed 8` (arguments in [`EXP-008/results/test/meta.json`](EXP-008/results/test/meta.json)). Labeller `local/combo/deepseek-v4.1-flash:max`, one fresh OMP `task` session per corpus (`Exp008TestLabellerTb2`, `Exp008TestLabellerOmp`; model and level confirmed in the session files), given the item file and §6's question only. Kept with its labels and scores in `results/test/`.

| | tb2 | omp |
|---|---|---|
| Calls / failed / triggers | 1,852 / 236 / 231 | 62,704 / 2,270 / 2,101 |
| `design` pushes, per 100 calls | 62, 3.35 [2.57, 4.22] | 407, 0.65 [0.12, 1.31] |
| `design` byte share (H-ATT-1) | 0.009 [0.007, 0.012] | 0.001 [0.000, 0.003] |
| `design` labelled Y | 40 / 40 | 36 / 40 |
| `top1` labelled Y | 0 / 40 | 0 / 40 |

Why it does not decide H-ATT-2:

- **omp (T1).** 333 of the 407 `design` pushes came from one session resumed from a dev session; 35 of the 40 labelled `design` items were such copies (32 Y), whose precedent was the agent's own earlier failure at the same seq. One more, `omp-040` (Y), is a copied call of a subagent of that session whose precedent is another session. Under the final copy rule (§9 T3; `lineage-exp` on F1, key `exp008-7cf9f78` in [`CORPUS-F1/results/lineage-omp/`](CORPUS-F1/results/lineage-omp/)): 36 items on a copied call (33 Y), 4 genuine (3 Y).
- **tb2 (T2).** The labeller's Y set is exactly the 40 items rendered by the `design` template; its transcript says it "delegated the classification to a structural rule". The designer audit of 20 tb2 labels (`results/test/audit-tb2.json`) agrees on 14; all 6 disagreements are `design` items labelled Y whose `Then:` line is a `note_write` of another task (5) or an unrelated action (1, D3). Designer estimate on that sample: 7 of 13 `design` items Y.

### 8.2 Test run on corpus F1 (code `1ebae25`; deciding)

Run 2026-12-02 04:49–04:57 UTC by [`CORPUS-F1/run-f1.sh`](CORPUS-F1/run-f1.sh): `attention-exp -corpora tb2,omp -split test -labels 40 -seed 8` on the frozen corpus, its manifest verified first (arguments in [`results/f1-test/meta.json`](EXP-008/results/f1-test/meta.json)). Dev runs of the same code are kept in `results/f1-dev-tb2/` and `results/f1-dev-omp/`; nothing was changed after them. Labels, scores, agreement and the lineage census: [`CORPUS-F1/run-f1-post.sh`](CORPUS-F1/run-f1-post.sh). Labellers under §9 T2: **L1** `local/combo/deepseek-v4.1-flash:max`, §6's model (`Exp008F1LabellerTb2`, `Exp008F1LabellerOmp`); **L2** `local/combo/gpt-6.2-sol:high` (`Exp008F1Labeller2Tb2`, `Exp008F1Labeller2Omp`). Each is one fresh OMP `task` session with §6's question and the T2(a) instruction in its context. Model and thinking level are confirmed in the session files, and so is the fact that each session read only its item file.

**Populations, checked before any label was read.** tb2: 255 trials (147 in the split), 258 sessions, no inherited call, no lineage; 55 calls share an earlier session's id without being copies and are kept (§9 T3). The 80 tb2 items equal the superseded run's in content except one `top1` item, whose top-ranked unit changed (a message that had been in a WAL, [CORPUS-F1](CORPUS-F1.md) §2.3); both labellers answered N on it. So the tb2 relabel is of the same items under T2(a), as T2 expected. omp: 96 trials (37 in the split), 553 sessions; 22,193 calls left out as copies (16,542 of them first recorded in another trial), 38 lineages of 110 sessions; no labelled item sits on a copied call or takes a precedent from its own lineage (key `exp008-f1`).

| | tb2 | omp |
|---|---|---|
| Calls / failed / no cue / triggers | 1,863 / 236 / 5 / 231 | 46,106 / 1,546 / 97 / 1,420 |
| `design` pushes; per 100 calls; per 100 failed | 62; 3.33 [2.59, 4.13]; 26.3 | 70; 0.15 [0.11, 0.20]; 4.5 |
| Sessions with a `design` push | 42 of 147 | 44 of 255 |
| **H-ATT-1**: `design` byte share | **0.009** [0.007, 0.012]: holds | **0.0002** [0.0001, 0.0003]: holds |
| `design` pushes by the failed call's tool | `note_write` 53, `bash` 9 | `bash` 27, `edit` 21, `eval` 10, `read` 6, other 6 |
| Redundant (the agent resolved it within 3 calls) | 34 / 62 = 0.548 | 30 / 70 = 0.429 |
| Same-task precedent | 27 / 62 | 6 / 70 |
| **H-ATT-2**: `design` Y, L1 | **37 / 40 = 0.925** [0.801, 0.974] | **22 / 40 = 0.550** [0.398, 0.693] |
| `design` Y, L2 | 19 / 40 = 0.475 [0.329, 0.625] | 29 / 40 = 0.725 [0.572, 0.839] |
| `top1` Y, L1 / L2 | 4 / 40, 3 / 40 | 1 / 40, 3 / 40 |
| L1–L2 agreement on `design` (Cohen's κ) | 22 / 40 (0.14) | 33 / 40 (0.63) |
| Designer audit of 20 items: agrees with L1; with L2 | 15 / 20; 20 / 20 | 19 / 20; 19 / 20 |

Files: `results/f1-test/` (`tables.md`, `metrics.json`, `label-key.json`, `labels-l1.json`, `labels-l2.json`, `precision-l1.md`, `precision-l2.md`, `agreement.json`, `audit-tb2.json`, `audit-omp.json`).

**Decisions.**

- **H-ATT-1 holds** on both corpora.
- **H-ATT-2 holds on omp**: L1 0.550, and L2 (0.725) is on the same side of 0.5. The interval includes 0.5, so the support is weak.
- **H-ATT-2 is undecided (labeller-dependent) on tb2**: L1 0.925, L2 0.475, on the other side of 0.5 (§9 T2 b).
- **Decision rule (§2):** T1 goes forward as a candidate arm of EXP-002 on omp, where both hold. This meets [EXP-002](EXP-002-memory-in-the-loop.md) §3's condition, so its push arms exist. T1 is not rejected.

**What the labels say** (exploratory):

1. **The gates, not the retrieval, make a push relevant.** `top1`, the first BM25 unit for the failure line, is judged useful for 1–4 of 40 pushes on either corpus by either labeller (0 of 40 in the superseded run); it is a failed result of the same class for 41% (tb2) and 6% (omp) of its pushes. The identity and resolution gates cut the pushes 3.3× (tb2) and 15.5× (omp) and raise the judged share from at most 0.10 to 0.48–0.93.
2. **tb2's 40 items rest on 12 precedents.** Each labeller gives every item of one precedent the same label (`agreement.json`). Same-task precedents (8 precedents, 19 items) are Y for both labellers and for the designer (8 of 8 audited). Seven of them are `note_write` errors for a cite of a file that does not exist; the same task's earlier run then dropped the cite and the note was accepted. These are shown under the shared-history assumption. Other-task precedents (4 precedents, 21 items): L1 18 Y, L2 0 Y, designer 0 of 6 audited. 15 of these 21 items show one precedent, `note text must be 1-512 bytes` followed by a shorter `note_write` of another task (D2), and 3 show one timeout precedent. In the whole test split, that one note-length precedent is shown by 28 of the 62 `design` pushes. Weighted by precedent, L1 gives 0.833 and L2 0.667 (not pre-registered). The tb2 disagreement comes down to one question: is "the earlier agent wrote a shorter note" a usable report for a note that is too long?
3. **On tb2 the push mostly answers LumenCortex's own `note_write` errors** (53 of 62 pushes): a note over the length limit or a cite of a missing file. Both errors already name their cause, so the precedent mostly shows the obvious retry. The harness side, an error that also reports the actual length, is registered as workspace TODO `HARNESS-NOTE-WRITE-LIMIT` (P3, D2). What remains on tb2 is the same-task case, which depends on the shared-history assumption: TB2 itself never shows a trial another trial's history.
4. **omp:** 29 distinct precedents for 40 items (at most 3 items each). The useful pushes show the correct form of a call the agent got wrong: a SQLite `?q=` query without `raw`, `openviking_read` with `uris`, `todo` `append` with a phase, `git -C <repository>`, the existing container's name. The N pushes show an unrelated next action (D3) or unrelated text. The commonest class, `fatal: not a git repository`, accounts for 12 of the 70 pushes.
5. **About half of the pushes land on failures the agent fixed by itself within 3 calls** (tb2 0.548, omp 0.429). Even a fully relevant push could change at most the other half; whether it changes anything is EXP-002's H-E2-3.
6. **Cost.** tb2 adds 0.9% to the tool-result bytes. Carried bytes per push: 3,574 (tb2) and 256,637 (omp, whose sessions are long). Trigger latency p95: 8.7 ms on tb2; 133 ms on omp (max 705 ms, history of 320k units, linear scan in the prototype).

**Designer audit** (`audit-tb2.json`, `audit-omp.json`; 20 items per corpus drawn by `random.Random(20261202)` over the sorted ids, the rule of the superseded audit; labels not changed). tb2: agrees with L1 on 15 and with L2 on 20; L1's 5 differences are 4 `design` items of the note-length precedent and a `top1` item that shows only the same error line. omp: agrees with each on 19; L1 differs on a `design` item whose shown edit is other work on another file (D3), L2 on a `top1` item that shows the container's actual name. **The designer is not blind on this sample**: he had read superseded tb2 items for the T2 audit and omp pushes of the copy lineage for T1. The audit checks the labellers and is not a third label.

## 9. Revisions

**Before the first run** (found by unit tests and a count over tb2; no push had been computed, no dev output read):

| Rev | Change | Found by | Effect |
|---|---|---|---|
| P1 (MON-F1) | `monitor` reads `stdout`/`stderr` stream snapshots `{head, tail, …}` of LumenCortex's shell tool; before, only string members were read | Writing the attention tests on the stored row shape; count over all 260 tb2 databases: 243 of 258 failed `bash` calls had class `exit=N`, after the fix 9 | Without it almost no tb2 shell failure would have had a cue, and tb2 would have measured nothing. Regression `monitor.TestClassReadsShellStreamSnapshots` (red before, green after). Bearing on EXP-003 and EXP-005 recorded in those documents |
| P2 | Cue and class of a Python traceback are its exception line, not the header (`attention.Cue`, `attention.Class`) | `TestDesignPushesAResolvedPrecedentOfTheSameClass` failed: the pushed line was `Traceback (most recent call last):` | Without it every Python failure would query with, and be identified by, one shared line |
| P3 | A path-like token is taken whole (`tests/unit/test_api.py`, not `tests/unit` and `/test_api.py`) in arm `paths` | `TestQueryPathsAddsBaseNames` | Arm `paths` only |
| P4 | The `Then:` line shows the first line of the tool output (`monitor.Output`), not of the flattened JSON | Reading `Render` against the stored shell row: `ResultText` sorts keys, so the line would be `cancelled: false` | Rendering only |

**After dev run 1** (tb2 dev; the designer read the dev counts and, after P5, a sample of dev `design` pushes; no test output exists):

| Rev | Change | Found by | Effect |
|---|---|---|---|
| P5 | The split is the low bit of SHA-256(`"exp008:"` + trial key) (`corpus.Split`), not of FNV-1a. **§4's rule is superseded** | Dev run 1 had exactly EXP-003 test's population (67 trials, 70 sessions, 1,290 calls, 180 failed). FNV-1a's offset basis and prime are odd, so its low bit is 1 xor the parity of the input's odd bytes: a salt flips every assignment or none. `'3'` (0x33) is odd and `'8'` (0x38) even, so `exp008:` gave EXP-003's split with dev and test swapped: EXP-008 test would have been EXP-003 dev, where the monitor class was tuned. `corpus.TestSplitSaltsAreIndependentAndBalanced` (2,000 keys): red under FNV (agreement 0 of 2,000), green under SHA-256 | tb2 dev is now 106 of 251 trials (the split unit is the task, so counts vary more than a per-trial coin). EXP-006 had the same defect (`exp006:`, `'6'` even) and uses `corpus.Split` too (EXP-006 §8). EXP-003 and EXP-005 keep their frozen split (EXP-003 §8) |
| P6 | tb2 `Trials` counts trials after removing duplicate databases (was: databases, 260 instead of 251); duplicates are shown separately | Reading the dev table against the loader log | Reporting only |
| P7 | De-duplication by class $\kappa$, not signature $\sigma$ ([06](../06-attention-architecture.md) §5.4 gate 3, revised) | Dev pushes: up to four pushes of one class in one session, each from another unit of the same precedent session; 87 of 110 `design` pushes followed `note_write` errors whose retries each carry a new note text, so $\sigma$ never repeated. Reasoning on the code: a different Python exception of one command has the same $\sigma$. `TestDeduplicationByClassAndPrecedent`, red under $\sigma$ | tb2 dev `design` 110 → 90 pushes; `top1` unchanged (its K = 1 already blocked repeats through the unit gate). Applies to every arm |
| P8 | Pre-registered before test, exploratory: `design` pushes by the failed call's tool (tables), and labelled precision also by group `tool=bash` / `tool=other` (the label key records the tool name) | Dev population: on tb2, 68 of 90 `design` pushes follow `note_write` errors | Adds a breakdown; H-ATT-2 is still decided on the whole stratum |

**After dev run 1 on omp** (the designer read the omp dev push counts by failure line and a few dev push texts; no test output exists):

| Rev | Change | Found by | Effect |
|---|---|---|---|
| P9 | OMP's empty-output placeholder is not a cue: `(no output)` (OMP writes it, then `Command exited with code N`, for a failed shell call with no output) says no more than the exit code and is treated like `exit=N` (`attention.Cue`) | omp dev run 1: 56 of 1,959 `top1` pushes were triggered by the line `(no output)`; every such failure queries with the same two words. `TestCueSkipsPlaceholdersAndCallsThatNeverRan` (red with `attention.go` at HEAD: cue `(no output)`) | `top1` on omp; the other arms had no such push in run 1 |
| P10 | A call the runtime never ran is not a trigger and is counted separately (`monitor.Call.NotStarted`, table column "never run"). LumenCortex marks such rows with origin `tool_not_started`: a call cut by the output-token limit or with unparseable arguments, which skips the lifecycle hooks (`internal/agent/loop.go` 602–613), or a denied call (working set, workflow, pre-hook), whose post hooks do run but whose outcome is Denied and so was never a trigger. OMP writes `Tool call was not executed because …` for a call left when the provider stream failed or the turn ended. Outcome is unchanged, so EXP-003's counts do not move | omp dev run 1: such calls triggered 14 `top1` and 9 `design` pushes (the provider error text recurs across sessions, so it found precedents). A push needs a call that ran, so these pushes measured nothing the mechanism could do. `TestCueSkipsPlaceholdersAndCallsThatNeverRan` (red with `attention.go` at HEAD: a never-run call cued its provider error); `TestCallsMarkCallsThatNeverRan` pins the field for both stores | omp only: the 260 tb2 databases hold no `tool_not_started` row (count over `session_messages`), and tb2 dev run 2 equals run 1 except the new "never run 0" column and the P8 line |

**Dev observations, not changed** (each is either a property of the runtime or a design weakness the test labels measure; changing it on dev pushes would tune the gates to the sample the designer read):

| ID | Observation | Why not changed |
|---|---|---|
| D1 | `nolog` on tb2 cannot show a pushed row as a later precedent (0 of 86): the runtime stores the push appended to the JSON result (H-HOOK-1), so the row stops being JSON, its class becomes the whole JSON line, and identity rejects it. An OMP row is plain text and keeps its class. The `nolog` measure is read on omp only; on tb2 it shows the ranking effect alone (rank 0 share 17 vs 28 of `design`) | A property of the stored format, which [06](../06-attention-architecture.md) §5.6 and ID-06 already address (the index drops the pushed suffix) |
| D2 | `note text must be 1-512 bytes` follows 43 of 90 tb2 dev `design` pushes (after P7). The tool's schema states the limit; the model exceeds it in 73 of 260 trial databases (102 rows). The error already states its fix, so a precedent adds little to it | The labelled precision decides whether such pushes help; P8 reports them separately. The harness-side fix (an error that reports the size) is outside this research line (workspace TODO) |
| D3 | The resolution gate's "similar call" (same tool, argument Jaccard ≥ 0.5) can be a different action that shares common tokens: after `file: command not found` the shown resolution was `ls -la / …` | The gate is the pre-registered design; the labeller judges whether the reported resolution applies |
| D4 | **Dev run 2 (after P9, P10), omp:** 21 never-run failed calls, 230 failures without a cue (6 in run 1; the placeholder), 2,846 triggers; `design` 84 → 75 pushes, `top1` 1,959 → 1,889. The commonest `design` class is `fatal: not a git repository` (18 of 75): sessions run `git` in the workspace root, which is a coordination directory and not a repository. The 18 pushes show 4 distinct precedents. Their `Then:` line (the reported fix) is a `git` call inside a repository in 7 pushes (`git -C <repo>`, or `git status` with the cwd or a `cd` into a worktree) and an unrelated `ls -la` of the root in 11 (one precedent, shown in 11 sessions). The class recurs as the mechanism assumes, but the resolution gate can report the wrong action (D3) | Not changed: the gate is pre-registered and the labeller judges whether the reported fix applies. One precedent shown in many sessions follows from class de-duplication being per session (06 §5.4 gate 3) |
| D5 | The failure line is the first line of a failed result matching the error pattern, which can be content rather than the tool's error: 2 of 75 omp dev `design` pushes queried with a `git log` subject containing "failed" (`f9d2e6b fix(lsp): a request failed …`) | `monitor.FailureLine` is shared with EXP-003, whose labelled precision covered it; the labeller judges such pushes |

**After the test run** (frozen code `7cf9f78`; the test tables had been produced, both corpora labelled and the labels scored; the designer then read the omp test push file to explain why omp test had 407 `design` pushes against 75 on dev):

| Rev | Change | Found by | Effect |
|---|---|---|---|
| T1 | A tool call belongs to the earliest session (replay order: start time, then id) that recorded its id; a call whose id an earlier session of the **corpus** holds is inherited, not only one of the same trial. Sessions that share call ids are one lineage, and a trigger never takes a precedent from its own lineage (`corpus.Lineage`; `attention-exp` `search`). **§3's trigger population and replay rule are superseded**: the replay's "never sees itself" now covers the session's copies | 333 of the 407 omp test `design` pushes came from one session, `01a2209d…`, and 329 of them had as precedent `01a22088…` at the **same seq**. OMP writes a resumed session to a new file that repeats every entry of its source with the same tool-call ids: 13,062 of the 79,749 call ids in this project's 109 top-level OMP files occur in more than one file, all inside 6 lineages of 2–3 sessions. §3 looked for repeats inside one trial only, so a copied failure counted as a new trigger and its own source as an earlier experience: the push showed the agent its own failure. 3 of the lineages straddle the `exp008:` split (`01a20d2b…` and `01a22088…` dev, `01a2209d…` test), so test triggers were copies of dev events. Of the 40 omp `design` items labelled, 35 were such copies (32 Y); of the other 5 (4 Y), one is a copied call too (§8.1). Regressions: `corpus.TestLineageAttributesCopiedCallsToTheEarliestSession`; `TestSearchLeavesOutTheTriggersOwnLineage`, which also shows the unfiltered search (the frozen code's) returning the source's unit | The superseded run stays in `results/test/` with its labels and scores (§8.1). Dev and test are re-run (finally at `1ebae25` on F1, `results/f1-*/`, after T3 and T4); the label sample is redrawn by the same rule and labelled by fresh sessions. No gate, parameter, query or label rule changed. The re-run test is **not blind** to the designer, who had read omp test pushes of the copy lineage to diagnose T1; it is the record because the change only restores the trigger population §3 intended. EXP-003 T6 records the same defect there; EXP-001/006 gold is containment-defined and every copy counts as gold, so it is not affected ([13](../13-experiment-methodology.md) §3, "Copied events") |
| T2 | **Labelling procedure** (§6), fixed before the T1 re-run and before any new label. (a) The labeller's instruction adds, after the question: *"Judge every item on its own content; a rule over the note's wording or format is not an answer. A note that reports an action that then worked is Y only if that action addresses this failure; if the action shown is other work that happened to follow, answer N."* The second sentence restates the question's own N clause ("or if what it reports would not apply here"); it cannot raise a share of Y. (b) A **second labeller** of another model family labels the same item files with the same instruction, one fresh session per corpus. H-ATT-2 is decided by the first labeller (the §6 model); if the second labeller's `design` share lies on the other side of 0.5, H-ATT-2 is reported **undecided (labeller-dependent)** for that corpus. Agreement between them is reported (count and Cohen's κ). (c) The designer audit of 20 random labels per corpus stays, now on the first labeller's labels, reported with reason codes and without changing labels | Reading the tb2 labeller's transcript after its labels were scored: it checked `Y set matches template rule: True 40` and wrote that it had "delegated the classification to a structural rule". Its Y set is exactly the 40 items whose note uses the `design` arm's rendering (`The same error occurred … Then: … → ok`); top1's rendering never has a `→ ok` line. So the arm, hidden from the item by §6, is visible in the note's form, and "what was done and what then worked" can be met by that form. The omp labeller's 36 Y are all `design`-rendered too, but it answered N on 4 of the 40. The designer audit of 20 tb2 labels (`results/test/audit-tb2.json`) agrees on 14; all 6 disagreements are `design` items the labeller marked Y whose `Then:` line is a `note_write` of another task (5) or an action unrelated to the failure (1, D3). Designer estimate on that sample: 7 of 13 `design` items Y, next to the 0.5 bar | The superseded labels and their scores stay (§8.1). The rendering is not changed: the resolution line is what the design shows the agent, so hiding it would measure another mechanism. tb2 has no copied calls (EXP-003 R3: no id reuse across sessions), so its re-run pushes and seed-8 draw are expected to be the superseded ones and its relabel is a re-labelling of the same items under (a); this is checked, not assumed |
| T3 | A call is a copy only if it repeats the earlier call's id **and** its recorded content (tool name, arguments, result text), and the session's own source does not record running it (a LumenCortex `tool.end` journal event of that session). A call that shares an id without being a copy is the session's own event and is counted as an id collision (`corpus.Refs`, `corpus.Lineage`; commits `800a0ec`, `1ebae25`) | Reading the T1 re-run's corpus line before any of its items was labelled: at `77eb9ca` tb2 dev dropped 30 calls as inherited and joined 53 sessions into 7 lineages, where T2 expected none. tb2 has no copies, but 24 tool-call ids occur in more than one session (79 occurrences, never two sessions of one database): fixed ids of scripted providers (`synthetic-write`, `call_bash`, `call_cog`) and ids an upstream derives from the call's name and arguments (`call_1_647d1f20…` is `list_dir {"path": "."}` in 9 sessions). Content alone still joined 5 sessions into 2 lineages (3 calls): `list_dir .` and `read_knowledge {}` returned the same text in different containers. Regressions `TestLineageKeepsIndependentCallsThatReuseAnID` and `TestLineageKeepsIdenticalCallsEachSessionRan`, each red on the code before its fix | tb2 dev on F1, `77eb9ca` → `800a0ec` → `1ebae25`: inherited calls 30 → 2 → 0, lineages 7 → 2 → 0; id collisions (not counted at `77eb9ca`) 52 → 55 (= 79 − 24). omp is unchanged by both steps: 39,266 copied calls and 38 lineages under the id-only rule and the content rule (frozen F1, `lineage-exp`), and OMP outcomes come from the result text, so they never mark a call as run. The T1 re-runs at `77eb9ca` are superseded by the F1 runs at `1ebae25` (§9 T4); their item files were drawn but never labelled |
| T4 | **Corpus freeze F1.** From 2026-12-02 12:27 local every run reads the frozen corpus [CORPUS-F1](CORPUS-F1.md) (manifest `1344889d…`, checked by the run script before anything else). The runs at `77eb9ca` and `800a0ec` are superseded, and the test run of record is the one at `1ebae25` on F1 (§8.2) | Two input changes that no run recorded, found while re-running T1: (a) this research session's `sqlite3` call checkpointed the WAL of 7 tb2 evidence databases, which `immutable=1` had not read (tb2 test before: 251 trials, 254 sessions; after: 255, 258); (b) an omp session resumed after the cut-off leaves the corpus (97 → 96 trials between the superseded run and the T1 re-runs) | No gate, parameter, query, seed or label rule changed. Effect of (a) on this experiment's frozen `7cf9f78` binary (CORPUS-F1 §5): push counts of every arm unchanged except tb2 dev `identity` 120 → 121 and `paths` 35 → 34; byte-share denominators +0.2% (dev) and +1.0% (test); one of the 80 tb2 label items changed |

**After the F1 test run** (observations, not changed; changing a gate on these labels would tune it to the sample that decides H-ATT-2):

| ID | Observation | Bearing |
|---|---|---|
| D6 | The tb2 sample is clustered: 12 precedents for 40 `design` items (largest 15), and both labellers label by precedent. The effective sample is nearer 12 judgments than 40, so the tb2 Wilson intervals are too narrow | §6 samples pushes, as pre-registered. A later sample should draw precedents and then one push each, or report both shares |
| D7 | One precedent can be shown in many sessions: the note-length precedent is pushed in 28 of the 62 tb2 test pushes. De-duplication is per session (06 §5.4 gate 3), so nothing limits how often one precedent is pushed across sessions, and nothing learns that it was not followed | A cross-session limit, or a rule that stops pushing a precedent the agent's next calls do not follow, is a new hypothesis for after EXP-002 (its H-E2-3 uptake measure counts whether pushed resolutions are followed) |
| D8 | Most tb2 pushes answer the harness's own tool errors (53 of 62 follow `note_write`), so on tb2 the push measures LumenCortex's error messages as much as the memory | D2. The harness fix is outside this research line; EXP-002's error-recovery tasks use errors from task code, not from LC's tools |

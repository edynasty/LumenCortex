# EXP-003 — Repeated-failure monitor (offline)

- **Status:** run complete 2026-12-01. §1–6 are the pre-registration (committed in `3e8cdc7` before any real-data run) and are unchanged; results in §7, revisions in §8. **H-EF-1 REJECTED; H-META-2, H-NORM (weak), H-CLASS EXPERIMENTALLY_SUPPORTED; H-META-1 undecided** (too few recurrences).
- **Code:** `internal/cogevo/monitor` (signature, ladder, replay; research code, not on any run path), `internal/cogevo/cmd/monitor-exp` (harness), `internal/cogevo/corpus` (loaders shared with EXP-001).
- **Design under test:** [04](../04-target-architecture.md) §4.2. **Questions:** RQ5, RQ8 ([15](../15-implementation-roadmap.md) §1).
- **Level:** L2 (mechanism over stored transcripts, [13](../13-experiment-methodology.md) §1). No model is called. Nothing here says whether a notice would change what a model does; that needs a model in the loop (EXP-002 arm).

## 1. Question

Nothing in LC observes the agent repeating an action that keeps failing. The design proposes a deterministic failure signature

$$\sigma(a, r) = \big(\text{tool},\ \mathrm{norm}(\text{args}),\ \mathrm{class}(r)\big)$$

counted per session, with a Soft Guidance notice at $n_\sigma = 2$ ("this exact action failed the same way twice") and a strategy-change suggestion at $n_\sigma = 3$, neither of which enforces anything. Before any notice reaches a model, three things must be known from the record: **how often** agents repeat failing actions; **how often a repeat is not a mistake** (polling a server that is still starting, a flaky command), which would make the notice a false alarm; and **whether the signature merges the right calls** (same action and same failure) and only those.

## 2. Hypotheses and falsifiers

| ID | Hypothesis | Measured by | Falsified if |
|---|---|---|---|
| H-EF-1 | Repeat loops are common enough to matter: some signature reaches $n_\sigma \ge 3$ in at least 5% of failed TB2 trials | Design arm, test split, trials with reward 0 | Point estimate < 5% |
| H-META-1 | A repeat at $n_\sigma = 2$ is usually not followed by unchanged success: false-alarm rate FA ≤ 0.5 | Design arm, test split, both corpora | FA > 0.5 on either corpus. Undecided if FA ≤ 0.5 < FA_any (§5.2), or if fewer than 20 events have a recurrence |
| H-META-2 | The signature merges the right calls: precision of merged pairs ≥ 0.8 | Labelled pairs, test split | Precision < 0.8 |
| H-NORM | Normalization is needed: exact arguments find fewer than 95% of the design arm's level-2 events | `raw-args` vs design, test split | `raw-args` finds ≥ 95% (norm can be dropped) |
| H-CLASS | The error line is needed: exit status alone merges different failures | Precision of `exit-only` vs design | `exit-only` precision within 0.05 of design (class can be simplified) |

Exploratory, no falsifier: the `jaccard-0.8` and `error-persists` arms; turns, bytes and wall time inside loops; reward of TB2 trials with and without loops (correlation only, never causal).

The thresholds 2 and 3 are the design's, not chosen here. FA ≤ 0.5 and 5% are the bars written in [15](../15-implementation-roadmap.md) §2.1 before this protocol; precision 0.8 and 95% are set here, before any run.

## 3. Arms

Each arm replays every session's tool calls in order through a fresh monitor (`monitor.Replay`).

| Arm | Signature | Action equivalence for "the same action again" |
|---|---|---|
| `design` | (tool, `NormArgs`(args), `Class`(r)) | equal tool and normalized arguments |
| `raw-args` | (tool, args, `Class`(r)) | equal tool and exact arguments |
| `exit-only` | (tool, `NormArgs`(args), `ExitClass`(r)) | as `design` |
| `jaccard-0.8` | as `design`, but a failure joins an earlier signature of the same tool and class when the code-token sets of the normalized arguments have Jaccard ≥ 0.8 | same tool, Jaccard ≥ 0.8 |
| `error-persists` | (tool, `Class`(r)), arguments ignored | same tool |

`NormArgs` masks timestamps, UUIDs, hex ids of ≥ 7 characters, process ids, the macOS per-user temporary directory and generated `/tmp` names; it keeps other numbers and chosen names (`monitor/signature.go`). `Class` is the normalized first error line of the result's error, stderr or stdout (JSON results) or of the text (OMP), digits masked; without an error line, the first non-empty line, else the exit code. The echoed command and the runtime's deadline report are not tool output (EXP-001 R4 lesson). Outcomes come from the runtime, not from the text: LC journal `tool.end` (`ok`, `denied`); OMP the importer's `[error]` marker. A call without a recorded outcome is ignored.

## 4. Data and split

- **tb2:** the 260 LC workspace databases of EXP-001 (`/tmp/lc-dbs-real.txt`, `bench/evidence`, read-only and immutable), every non-maintenance session including subagent child sessions. A **trial** is one database; its reward is the TB2 verifier reward in the trial's `result.json` (250 of 260 have one). A **failed trial** has reward 0.
- **omp:** every top-level OMP session of this project last written before 2026-12-01, with its subagent transcripts, through Core's importer. A **trial** is one top-level session with its subagents. No reward.
- **Split.** Trials are split by an FNV-1a hash of `"exp003:" + key` (even → dev, odd → test), key = TB2 task name (all trials of one task on one side; the trial database's hash when it has no task) or the OMP top-level session id. The split is fixed by this rule before any run.
- **Use of the splits.** Everything that is looked at to find defects in `NormArgs`, `Class`, outcome mapping or the harness is looked at on **dev** only. Defects found there are fixed and recorded as revisions (§8); then the code is frozen and the **test** split is run once. The hypotheses are decided on test. Dev numbers are reported as such.

## 5. Measures

For each arm, corpus and split:

1. **Base rates.** Trials and sessions with $\max_\sigma n_\sigma \ge 2$ and $\ge 3$; for tb2 also among failed trials. 95% Wilson intervals over trials.
2. **What followed each ladder event.** For the event at failure $i$ (the call where $n_\sigma$ first reaches 2, and separately 3), find the first later call $j$ of the same action (arm's equivalence) in the session:
   - none → `none` (the agent did not try the action again);
   - $j$ succeeded and no possibly-mutating call lies strictly between $i$ and $j$ → `success-unchanged`;
   - $j$ succeeded after a possibly-mutating call → `success-after-change`;
   - $j$ failed with the same class → `same-failure`;
   - $j$ failed with another class → `other-failure`;
   - $j$ has no recorded outcome → `unknown`.

   **FA** = `success-unchanged` / (events with a recurrence and a known outcome). It is the share of retries the notice would have called futile and that succeeded without any change in between (polling, flakiness, a server finishing its start). A tool counts as possibly mutating unless it is on the read-only list (`monitor.readOnly`); because unknown tools count as mutating, FA is a lower bound, so **FA_any** = (`success-unchanged` + `success-after-change`) / the same denominator is reported as its upper bound. 95% interval by bootstrap over trials (2,000 resamples, seed fixed per arm and measure).
3. **Cost of loops.** Repeat calls Σ($n_\sigma$ − 1) over signatures with $n_\sigma \ge 2$, as a share of all tool calls and of failed calls; their argument and result bytes as a share of all; for LC, the union of the time spans from the first to the last failure of each signature with $n_\sigma \ge 3$, as a share of the session's tool-call span.
4. **Notices.** The number of notices a deployed monitor would emit (one per failure with $n_\sigma \ge 2$), per 100 tool calls.
5. **Reward (tb2, correlation only).** Mean reward of trials with and without a design-arm loop ($n_\sigma \ge 3$).

## 6. Labelled pairs (H-META-2, H-CLASS)

- **Population.** A pair is two failed calls of the same tool in one session. Strata: for each of `design`, `raw-args`, `exit-only`, `jaccard-0.8`, the pairs (previous failure, current failure) that the arm puts in one signature; and `near-miss`: pairs the design arm does not merge where the later failure's most recent earlier failure of the same tool lies within 10 calls and their normalized arguments have code-token Jaccard ≥ 0.5. `error-persists` asks a different question (same error, different action) and is not labelled.
- **Sampling.** Per split, up to 30 pairs per stratum, uniformly with a fixed seed; a pair drawn by several strata is labelled once.
- **Question** (one label per pair, Y/N): *Is the second call the same action as the first, apart from values that differ between two runs of the same action, and did it fail for the same reason?*
- **Blinding.** The pair file shows only the two calls (tool, arguments, first error line, cut to 300 bytes each) under a random id, in random order; which strata drew a pair is in a separate key file read only when scoring. **Labeller:** a separate agent session that is given the pair file and the question only — no design document, no strata, no key — and that writes `{"id": "Y" | "N"}`; its model is recorded with the scores. The designer does not label. Its judgment is a model's, not a person's, which is a stated limit; the designer reads a random 20 of its labels per split and reports the disagreements without changing them.
- **Scores.** Precision of an arm = share of Y among its own stratum's pairs. The near-miss stratum's share of Y estimates how many true repeats the design arm misses among near pairs; it is not a full recall.
- Pair files contain transcript text and stay in the private directory outside the repository; only counts and scores are committed.

## 7. Results

- **Code:** `db3c23a` (frozen after R1–R3; dev run 4 and the single test run use this tree). `go vet` and `go test ./internal/cogevo/...` pass on it.
- **Commands:** `go build -o /tmp/monitor-exp ./internal/cogevo/cmd/monitor-exp`, then `/tmp/monitor-exp -dbs /tmp/lc-dbs-real.txt -dbroot <workspace>/bench/evidence -omp-root ~/.omp/agent/sessions -split test -out /tmp/exp003/test -private /tmp/exp003-private/test` (54 s wall, 397 MB peak RSS on an M-series Mac); scoring `-score-key …/key.json -score-labels …/labels.json -out …`. Same for `dev`.
- **Committed (counts, scores, labels, locators; no transcript text):** [`EXP-003/results/dev/`](EXP-003/results/dev/), [`EXP-003/results/test/`](EXP-003/results/test/) — `tables.md`, `meta.json`, `metrics.json`, `precision.json`, `pair-key.json` (strata and session/seq locators per pair id), `labels.json`, `audit-ids.json`.
- **Labeller:** `local/combo/deepseek-v4.1-flash:medium` through an OMP `task` session, one fresh session per split, given only the pair file and §6's question. The test session's first turn ended without writing labels; it was asked to finish the same task in a second turn (no other input). Dev 27 Y / 52 N of 79 pairs; test 32 Y / 50 N of 82.
- **Data:** test tb2 67 trials (33 failed), 70 sessions, 1,290 tool calls; test omp 57 trials, 335 sessions, 92,483 calls. Dev tb2 184 trials (57 failed), 3,224 calls; dev omp 40 trials, 54,539 calls (after R3).

### 7.1 Decisions (test split)

| ID | Test result | Dev (not deciding) | Decision |
|---|---|---|---|
| H-EF-1 | Failed tb2 trials with a design-arm $n_\sigma \ge 3$: **0/33**, 0.000 [0.000, 0.104] | 0/57 | **REJECTED** (point estimate < 5%). The test interval alone does not exclude up to ~10%; dev and test together are 0/90, Wilson upper bound 0.041 |
| H-META-1 | Design level-2 events with a recurrence: tb2 0, omp **6** (FA 3/6, FA_any 4/6) | omp 7 (FA 0/7, FA_any 4/7) | **Undecided**: fewer than 20 recurrences. Of the 3 test `success-unchanged`, 1 is the SHA merge (T1) and 2 are OMP edit rejections that themselves display the anchored lines (T3) |
| H-META-2 | Design-stratum precision **22/23 = 0.957** [0.790, 0.992] (omp 21/22, tb2 1/1) | 18/19 = 0.947 [0.754, 0.991] | **Supported** (not < 0.8). The lower bound is just below 0.8 |
| H-NORM | omp: `raw-args` alerts on **16 of 18** design level-2 events = 0.889 [0.672, 0.969]; tb2 1 of 1 | omp 16 of 16; tb2 none | **Supported, weak**: below 95% on omp, but the gain is 2 events, and of normalization's 2 extra labelled merges on test one is Y (test-037) and one is N (test-004, T1). tb2 is uninformative |
| H-CLASS | `exit-only` precision **22/30 = 0.733** [0.556, 0.858] vs design 0.957 | 19/30 = 0.633 vs 0.947 | **Supported**: the error line is needed (gap 0.22 > 0.05) |

### 7.2 What the numbers say

1. **Exact repeats of a failing action are rare.** A deployed design-arm monitor would emit 0.08 notices per 100 tool calls on tb2 test (1 event in 1,290 calls; none in 3,224 dev calls) and 0.02 on omp test (18 in 92,483). No tb2 session in either split reaches $n_\sigma = 3$. LC's TB2 agents practically never re-run an identical failing call.
2. **After a failure, agents change the call.** `error-persists` (same tool and error class, any arguments) fires 4.03 times per 100 calls on tb2 test, and its repeat is followed by success in most cases: FA 0.750 tb2 / 0.649 omp, FA_any 0.781 / 0.866. Because this arm ignores arguments, its `success-unchanged` means a later call of the same tool succeeded **with different arguments** and nothing mutating in between, i.e. the agent corrected the call itself. A notice on "the same error again" would be wrong about three times in four. *(The tb2 numbers of this point are inflated by T5: after the fix, tb2 test fires 1.94 per 100 calls, FA 0.647 [0.438, 0.857] (11/17), FA_any 0.824; the reading holds — about two times in three.)*
3. **Precision falls as the equivalence widens** (test, labelled): `raw-args` 21/21, design 22/23, `exit-only` 22/30, `jaccard-0.8` 15/30. Near-miss pairs the design does not merge: 2/30 Y, and both are pairs whose shown 300 bytes are identical while their error lines are identical too, so their arguments differ beyond the cut; 2/30 is an upper bound on what the design misses among near pairs.
4. **Reward (tb2, correlation only).** Trials with an `error-persists` loop ($n \ge 3$): mean reward 0.273 (11) vs 0.444 (45) without on test, 0.583 (12) vs 0.548 (115) on dev. The sign is not stable across splits; nothing is concluded.
5. **Same-batch repeats** (issued in one assistant message before the earlier result was seen): 1 of 21 omp design events on test, 0 on dev.

### 7.3 Defects found on test (recorded, not applied)

The code was frozen; these are not fixed in the numbers above and do not change any decision except where noted.

| ID | Finding | Evidence | Bearing |
|---|---|---|---|
| T1 | `NormArgs` masks hex strings of ≥ 7 characters, so two **different git commit SHAs** become one argument; a chosen name is treated as a run-variant id | test-004 (labelled N): `get_commit` for two different SHAs merged; it is also one of the 3 FA events | The one design-stratum N; with it removed precision is 22/22 and omp FA 2/5. A next signature should mask a hex string only where a generated id is expected (inside a longer value), not when it is the whole value of an argument |
| T2 | OMP's narration `i` survives when the model emitted the arguments object as **one string** (`arguments: {"i":…,"path":…}`); R2 strips `i` only from parsed objects | test-011 (near-miss; labelled N, the audit would say Y) | Two otherwise identical malformed calls stay apart; affects near-miss only |
| T3 | OMP's `edit` rejection prints the file content at the anchors, which also **displays** them, so the identical retry succeeds with no call in between; and `Class` takes a quoted file line as the error line when the rejection sentence has no error keyword | 2 of the 3 test `success-unchanged` events | These are true false alarms for a notice: a tool whose failure changes the precondition. A monitor must know per tool whether a rejection is self-curing |
| T4 | The two labeller sessions disagree on one pattern: the identical edit whose rejection names a different file's anchors | dev-018 Y, test-013 N (both near-miss) | Near-miss share only |
| T5 (MON-F1) | **Found after the test run, while writing EXP-008** (2026-12-02). `resultText` read a JSON result's `stdout`/`stderr` only when they were strings; LumenCortex's shell tool stores each as a `{head, tail, total, truncated}` snapshot. So 243 of 258 failed tb2 `bash` calls (all 260 databases) had no error line and were classed `exit=N`: on tb2 the design class was the exit-only class for shell calls. The test fixtures used string members, a shape LC never stores | Count over the tb2 databases; regression `TestClassReadsShellStreamSnapshots`, red before the fix and green after; fix `monitor.resultText` (head, then tail when it differs) | **No decision changes.** Mechanical re-run of both splits with the fixed code, same arguments, no relabelling ([`test-mf1/`](EXP-003/results/test-mf1/), [`dev-mf1/`](EXP-003/results/dev-mf1/)): design, `raw-args` and `exit-only` tables and every omp number are identical; tb2 `jaccard-0.8` dev 5 → 4 events. Only tb2 `error-persists` changes: test events 33 → 18, notices 4.03 → 1.94 per 100 calls, FA 0.750 → 0.647 (11/17), FA_any 0.781 → 0.824, failed trials with a loop 8/33 → 3/33; dev FA 0.625 → 0.524 (22/42). The labelled precisions were not redrawn; the tb2 share of every labelled stratum is small (design stratum tb2 1/1) |
| T6 | **Found after the test run, while writing EXP-008** (2026-12-02; EXP-008 §9 T1, T3). R3 left out a call only when its id appeared in an earlier session **of the same trial**. An OMP session resumed into a new file repeats every entry of its source with the same ids, and the source is usually another trial (another top-level file). So copied calls counted as the resumed session's own events. On the frozen corpus F1, 38 omp lineages of 110 sessions share copied calls. 35 of them span more than one top-level trial, and 31 of those hold sessions in both EXP-003 splits ([`CORPUS-F1/results/lineage-omp/`](CORPUS-F1/results/lineage-omp/)), so some test events were copies of dev events | `corpus.Lineage` with the content rule (EXP-008 T3), commit `1ebae25`; regressions in EXP-008 §9 T1/T3. Mechanical re-run of both splits on F1 with that code and the same arguments ([`t6-f1-test/`](EXP-003/results/t6-f1-test/), [`t6-f1-dev/`](EXP-003/results/t6-f1-dev/), by [`CORPUS-F1/run-f1.sh`](CORPUS-F1/run-f1.sh)). Labelled pairs re-scored without relabelling, on the pairs where neither call is a copy (`genuine.json`, by [`CORPUS-F1/run-f1-post.sh`](CORPUS-F1/run-f1-post.sh) and `lineage-exp/genuine.py`) | **No decision changes.** omp test: 33,615 calls left out, all first recorded in another trial; calls 92,483 → 58,812. Design level-2 events 18 → 14, with recurrence still 6 (FA 3/6, FA_any 4/6; H-META-1 undecided); notices 22 → 18 (0.02 → 0.03 per 100 calls). H-NORM: `raw-args` finds 12 of 14 = 0.857 [0.601, 0.960] (weak, unchanged). Labelled pairs on copies, test: design 4 of 23 (all Y), `exit-only` 8 of 30 (7 Y). Genuine pairs: **H-META-2** design 18/19 = 0.947 [0.754, 0.991] (supported); **H-CLASS** `exit-only` 15/22 = 0.682 [0.473, 0.836], gap 0.27 (supported). The labelling draw on the re-run finds 19 design pairs, the 23 minus the 4 copies. omp dev: unchanged, since its 5,651 inherited calls were already the same-trial ones R3 dropped. tb2 has no copies (EXP-008 T3); its changes come from the F1 WAL rows (CORPUS-F1 §2.3): test 69 trials, 34 failed, H-EF-1 0/34; dev 0/59; both splits together 0/93, Wilson upper bound 0.040 |

**Designer audit of 20 random labels per split** (ids in `audit-ids.json`; labels not changed): dev 0 disagreements, 2 borderline (dev-013: same edit, rejection cites another line; dev-076: `Traceback` line names no exception, Y under the cut-text rule); test 1 disagreement (test-011, T2), 1 borderline (test-013, T4). None is in the design stratum.

### 7.4 Conclusion

- **The signature is a sound identity.** Normalized tool + arguments + error class merges the right calls 96% of the time, the error class is needed, and its one false merge is a specific, fixable masking rule (T1). It is kept as a PROTOTYPED primitive for counting and locating repeated failures (evidence for learning and belief revision), not as a trigger.
- **The notice's premise does not hold.** The design (04 §4.2) assumed agents loop on an identical failing action. On LC TB2 that never reaches $n = 3$ (0/90 failed trials over both splits), and on OMP it is 0.02 notices per 100 calls. A notice on this signature would almost never fire, so it cannot be a material source of improvement whatever its effect per firing; that effect stays unknown (H-META-1 undecided, 13 recurrences over both splits and corpora).
- **Widening the signature does not rescue it.** Every wider equivalence fires more often but at precision 0.50 (`jaccard-0.8`) or with FA 0.65–0.75 (`error-persists`): agents already change their call after a failure, and most of those changes succeed.
- **What is not measured.** Persisting with a failing *strategy* through varied calls (different commands against the same failing test, different edits to the same hypothesis) is the plausible form of "repeating a failure". No arm here measures it with acceptable precision; it needs its own observable definition and labelled data, as a new hypothesis rather than a reading of this experiment.

## 8. Revisions

All three were found on the **dev** split, fixed, and covered by a regression test before the test split was run. None changed a hypothesis, an arm, a measure or a threshold.

No revision was made to the test run or its numbers; the test-found defects are in §7.3. One defect (T5, MON-F1) was fixed in the code after the test run, because EXP-008 depends on it; its effect is measured by a separate re-run, and the §7 numbers are the original run's.

| Rev | Change | Found by | Effect |
|---|---|---|---|
| R1 | `corpus.trialResult` passes over a `result.json` without a task name. The agent writes its own `agent/result.json` between the workspace database and the trial's `result.json`, and the walk stopped there (`corpus/lc_test.go`) | Dev run 1: every TB2 reward missing, so every trial was keyed by its database hash instead of its task (§4) | TB2 rewards attached (failed trials measurable). The split key became the task as §4 specifies, so TB2 trials moved between splits after dev run 1; of run 1 only the aggregate tables had been looked at. EXP-001 does not read task or reward and is unaffected |
| R2 | The OMP narration argument `i` (the model's one-line account of a call, added to every OMP tool call) is left out of the action identity (`monitor.actionArgs`, test `TestCallsDropTheNarrationArgument`) | Dev run 2: the same `go test` command with the same cwd and the same failure, under two different `i` sentences, was not merged | omp dev design level-2 events 2 → 17 |
| R3 | A call whose tool-call id appeared in an earlier session of the same trial is left out. An OMP subagent forked with its parent's context repeats the parent's calls with their ids | Dev run 3: one event at the same seq in a parent and in its subagent; that child shares 365 of its 369 tool-call ids with the parent | omp dev: 5,651 inherited calls dropped, one duplicated event gone; tb2: 0 dropped (no id reuse across sessions) |

Observations on dev that changed nothing:

- **Same-batch duplicates.** A failure issued in the same assistant message as the previous failure of its signature was issued before that result was seen. No design-arm event on dev is one; 13 of 237 `error-persists` events are.
- **Weak class for Python.** A Python failure's first error line is `Traceback (most recent call last):`, which names no exception. With identical arguments this rarely matters; it makes `error-persists` and `jaccard-0.8` merge unrelated Python failures. Stated as a limit, not fixed, because fixing it after seeing dev pairs would tune the class to the data.
- **The split is a parity rule, not a pseudo-random draw** (found in [EXP-008](EXP-008-error-triggered-push.md) §9 P5, after this experiment). FNV-1a's offset basis and prime are odd, so the low bit used here is 1 xor the parity of the odd bytes of `"exp003:" + key`; the salt only flips every assignment. The split was fixed before any outcome was seen and does not depend on one, so dev and test stay disjoint and the test split was not tuned on; what it is not is a random assignment, so a property of task names that correlates with byte parity could unbalance the halves. Not changed: EXP-003 and EXP-005 keep this frozen split for comparability; later experiments use `corpus.Split` (SHA-256).

R3 also bears on EXP-001: its omp corpus included forked subagents, whose inherited transcript prefix duplicates the parent's text. Its effect on EXP-001's omp numbers is measured in [EXP-001](EXP-001-session-log-retrieval.md) §2.1 (C7).

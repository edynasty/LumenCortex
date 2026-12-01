# EXP-003 — Repeated-failure monitor (offline)

- **Status:** PROTOCOL, written and committed before the monitor was run on any real session. §1–6 are the pre-registration; results go to §7 and later revisions to §8, never into §1–6.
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

Not run.

## 8. Revisions

All three were found on the **dev** split, fixed, and covered by a regression test before the test split was run. None changed a hypothesis, an arm, a measure or a threshold.

| Rev | Change | Found by | Effect |
|---|---|---|---|
| R1 | `corpus.trialResult` passes over a `result.json` without a task name. The agent writes its own `agent/result.json` between the workspace database and the trial's `result.json`, and the walk stopped there (`corpus/lc_test.go`) | Dev run 1: every TB2 reward missing, so every trial was keyed by its database hash instead of its task (§4) | TB2 rewards attached (failed trials measurable). The split key became the task as §4 specifies, so TB2 trials moved between splits after dev run 1; of run 1 only the aggregate tables had been looked at. EXP-001 does not read task or reward and is unaffected |
| R2 | The OMP narration argument `i` (the model's one-line account of a call, added to every OMP tool call) is left out of the action identity (`monitor.actionArgs`, test `TestCallsDropTheNarrationArgument`) | Dev run 2: the same `go test` command with the same cwd and the same failure, under two different `i` sentences, was not merged | omp dev design level-2 events 2 → 17 |
| R3 | A call whose tool-call id appeared in an earlier session of the same trial is left out. An OMP subagent forked with its parent's context repeats the parent's calls with their ids | Dev run 3: one event at the same seq in a parent and in its subagent; that child shares 365 of its 369 tool-call ids with the parent | omp dev: 5,651 inherited calls dropped, one duplicated event gone; tb2: 0 dropped (no id reuse across sessions) |

Observations on dev that changed nothing:

- **Same-batch duplicates.** A failure issued in the same assistant message as the previous failure of its signature was issued before that result was seen. No design-arm event on dev is one; 13 of 237 `error-persists` events are.
- **Weak class for Python.** A Python failure's first error line is `Traceback (most recent call last):`, which names no exception. With identical arguments this rarely matters; it makes `error-persists` and `jaccard-0.8` merge unrelated Python failures. Stated as a limit, not fixed, because fixing it after seeing dev pairs would tune the class to the data.

R3 also bears on EXP-001: its omp corpus included forked subagents, whose inherited transcript prefix duplicates the parent's text. Its effect on EXP-001's omp numbers is measured in [EXP-001](EXP-001-session-log-retrieval.md) §2.1 (C7).

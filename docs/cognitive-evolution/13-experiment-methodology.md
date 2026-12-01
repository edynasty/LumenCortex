# 13 — Experiment methodology

- **Status:** PROPOSED (program rules). Date 2026-12-01. Applies to every experiment under `experiments/`.
- **Derived from:** what EXP-001 had to correct after the fact ([EXP-001](experiments/EXP-001-session-log-retrieval.md) §2), the benchmark pitfalls in [references/benchmarks-and-papers.md](references/benchmarks-and-papers.md) §5.5, and the workspace rules on paid runs and TB2.

## 1. Three levels of claim

| Level | Question | Typical instrument | May claim | May not claim |
|---|---|---|---|---|
| L1 Algorithm correctness | Does the code do what the design says? | Unit, property and counterexample tests | Invariants hold on the tested inputs | Anything about usefulness |
| L2 Cognitive mechanism | Does the mechanism find, rank, abstain, propagate or detect as intended on realistic data? | Offline replay over synthetic and real stored corpora, no model | Effect on retrieval/detection metrics for that corpus and query class | Task success, token savings in a real run, model behaviour |
| L3 Agent task benefit | Does a run with the mechanism do better than without? | Model in the loop, controlled arms, fixed tasks | Effect on success, turns, tokens, cost for that model and task set | Generality beyond them |

A design's status names its level: "EXPERIMENTALLY_SUPPORTED (L2)" is not "(L3)". No document may move a claim up a level without the experiment of that level.

## 2. Before running

Every experiment file states, before the first run against its test data:

1. hypotheses with falsifiers (what result would reject each);
2. arms, including the shipped baseline exactly as Core implements it and at least one ablation of the new mechanism;
3. corpora, how queries and gold labels are built, and the main validity threat of that construction;
4. fixed conditions: parameters, K, seeds, budgets; any parameter taken from literature is cited, any parameter chosen by us is chosen on a **dev split** that the test queries do not touch;
5. metrics, the statistical procedure and the comparison that decides each hypothesis;
6. the exact commands.

Changes after seeing results are allowed only as labelled revisions (R1, R2, …) with trigger and effect; a revision that adds a method is exploratory, never confirmatory. Queries and gold labels are never changed after a run. Post-hoc analyses are labelled as such (EXP-001 §7.10).

## 3. Data

- **Synthetic corpora** isolate phenomena real data cannot label (paraphrase, cross-lingual, changed values); they are mechanism tests and never estimate real effectiveness.
- **Real corpora** are opened read-only (`mode=ro&immutable=1` for SQLite). Their query texts and per-query rows may contain user or project content: they go to a `-private` directory outside the repository; only aggregates are committed. Raw transcripts are never copied into the repository.
- **Held-out tasks** provide abstention queries; a held-out task's sessions are removed from the evaluation corpus.
- **Known-item threat.** Queries sampled from the evidence text favour lexical methods. Report it with every result and pair it with a non-known-item class (synthetic paraphrase now; a model-written or user-logged query set later).
- **Self-reference.** A corpus of this project's own agent sessions contains the sessions that design the experiment; exclude sessions written after a cut-off time and state the overlap.

## 4. Statistics and reporting

- Paired comparisons against the baseline on the same queries; 95% intervals by paired bootstrap over queries (2,000 resamples, resampling seeded per query type so adding a method does not move other methods' intervals).
- Report per corpus and per query class; never pool classes whose construction differs.
- Report false positives as a first-class metric (no-answer queries), with a threshold **sweep** labelled descriptive unless the threshold was fixed on a dev split.
- Report cost with every quality number: bytes returned to the model, latency (mean and p95, machine and load stated), build time, memory.
- Report every arm, including the ones that lose, and keep failed hypotheses in the document with status REJECTED.

## 5. Reproducibility

- Record code revision (commit or the tree the research commit records), Go version, platform, seeds, arguments, and SHA-256 of every input database in `meta.json`.
- Re-run at least one corpus per experiment and diff the tables; state what was reproduced and what differed.
- Committed aggregates live under `experiments/EXP-NNN/results/`; scripts that derive tables from them are committed next to the harness.

## 6. Runs with a model (L3)

- **No paid model run without an approved protocol and budget.** The protocol states tasks, arms, model and route, repetitions, concurrency, timeouts, stop conditions, and the expected number of requests; it is submitted to the Owner as part of a decision package and not started before approval.
- **Never touch formal TB2.** Cognitive experiments use their own task set and job IDs; they do not reuse, rerun or annotate formal TB2 runs, and they do not change shared runner, Docker or key settings.
- Reuse existing infrastructure and keys under the workspace rules; record request-level usage; unknown cost stays UNKNOWN.
- Log, per pushed or retrieved item, whether the model used it (cited its locator, read it, changed its next action), so L3 results can separate "retrieved" from "used".
- Task-level arms must include a no-mechanism arm and today's mechanism; a summary-only arm when a claim concerns raw vs derived memory.

## 7. Integrity rules

- Do not tune on test queries; do not change gold labels; do not drop failing cases.
- Do not quote an offline result as a task result.
- Do not quote one corpus's number as if it held for another (EXP-001 false-hit rates differ by corpus).
- An experiment can reject the design that motivated it; the design document is revised, not the experiment.

# EXP-005 — Evidence binding and belief propagation (offline)

- **Status:** pre-registered 2026-12-01; **done** 2026-12-02 (test split §7.6: H-BR-1a not falsified; H-BIND-1, H-BIND-2 and H-BR-3 falsified, H-BIND-2 not robustly). §0 records what was seen before this protocol; §1–6 are the protocol and stay unchanged after the first run; results go in §7 and revisions in §8.
- **Code:** `internal/cogevo/belief` (support sets, read-time recheck, event marker, oracle, binder, triggers; research code, not on any run path), `internal/cogevo/cmd/belief-exp` (harness).
- **Design under test:** [04](../04-target-architecture.md) §3 (evidence lane, belief state) and H-BR-1 ([01](../01-theoretical-foundations.md) §3.10). **Questions:** RQ6 ([15](../15-implementation-roadmap.md) §1).
- **Level:** Part A is L1 (algorithm against an oracle); Parts B and C are L2 (mechanism over stored transcripts, [13](../13-experiment-methodology.md) §1). No model is called by the mechanism. Labels come from a model labeller (§6). Nothing here says whether a flag would change what a model does; the second clause of H-BR-1 (explicit conflict against silent overwrite, downstream action rate) needs a model run and is not tested here.

## 0. What was seen before this protocol

The roadmap's design for EXP-005 ([15](../15-implementation-roadmap.md) §2.3, "Task State + claims fixtures; tb2 notes that cite failed checks") was checked against the recorded LC TB2 trials before writing this protocol. Exploration used a Python script over all 260 trial databases of EXP-001 (duplicates not removed; the harness recomputes every number below per split, deduplicated, as measure 0):

| Belief input in the stored runs | Count |
|---|---|
| Sessions with a Task State | 181 |
| Claims, verification records, work units | 0, 0, 0 |
| `eval_results`, `check_approvals`, `source_fences` rows | 0, 0, 0 |
| Cognition nodes, edges, candidates, applications | 0, 0, 0, 0 |
| Final notes / with at least one cite | 157 / 40 |
| `note_write` calls / refused | 400 / 228 |
| Refused for length (> 512 B) | 104 (refused texts: median 578 B, max 941 B; accepted median 418 B) |
| Calls passing `cites` / accepted | 242 / 42 |

Notes are the only belief store a real run fills, and three in four final notes have no machine-checkable support. The cite refusals have one cause: `repository.FileBlobs` returns no blob when `git` cannot run, so an existing file cannot be cited. Reproduced: the same temporary file hashes to `d72f2010…` with Git on `PATH` and to `""` without; tasks whose agents saw `git: not found` (raman-fitting, hf-model-inference, multi-source-data-merger, vulnerable-secret, cobol-modernization) have no accepted cite, tasks about Git (fix-git, sanitize-git-repo, configure-git-webserver) do. Commit `47b583b` (2026-11-25) kept the refusal by decision and changed only its message ("cannot verify cited path … Git must be available"), pinned by `runtime/v2_note_cite_test.go`; the runs above used the older message ("is not a file in this workspace"), after which agents retried other spellings of the path. A refused write is usually retried: 114 refusal runs ended in an accepted note after 220 refusals; 5 never did (8 refusals).

The dev split (§4) was also explored for feasibility: every accepted dev note (117 note versions) shares at least one token with an earlier observation of its session in which that token is rare (document frequency ≤ 3 among the earlier observations); the median note has 6 such observations. Whether those observations *support* the note was not looked at. No test-split note text was read.

Consequences for this protocol: a propagation experiment over claims and checks has no real population, and the falsifier of [15](../15-implementation-roadmap.md) §2.3 ("dependency labels cannot be derived from existing citations") holds on the precondition: citations cover a quarter of the notes. The question moves to whether support can be **bound** from the observations a note was written after, and whether bound support gives a **revision signal** worth showing.

## 1. Questions

- **A (algorithm).** Given items with support sets, does a read-time recheck mark exactly the items whose support no longer holds, transitively, including changes that arrive through a channel with no change event? How does an event-driven marker compare?
- **B (binding).** Can a deterministic binder attach to a note the earlier observations that show what the note states, without the model citing them?
- **C (revision signal).** After a note is written, how often does a later call touch its basis, and when it does, does that make the note outdated?

## 2. Hypotheses and falsifiers

| ID | Hypothesis | Measured by | Falsified if |
|---|---|---|---|
| H-BR-1a | Read-time recheck reports exactly the oracle's status (applicable, stale, unknown) for every item, under every mutation class | Part A, all generated cases | Any disagreement |
| H-BIND-1 | The binder chosen on dev gives at least one supporting observation to ≥ 80% of notes, and ≥ 80% of the observations it binds support the note | Part B, test split, labels | Note coverage < 0.8 or precision < 0.8 |
| H-BIND-2 | Rare shared tokens matter: the binder's precision exceeds that of the three most recent observations by ≥ 0.2 | Part B, test split, labels | Difference < 0.2 |
| H-BR-3 | A basis trigger is informative: ≥ 50% of first triggers make the note outdated | Part C, test split, labels | Precision < 0.5 |

Exploratory, no falsifier: the event marker's and the no-propagation arm's errors per mutation class (Part A; their misses on unobserved changes and their false stale on reverts follow from their definitions, the size does not); the work per read and per event; the share of notes with a trigger; the channel of the first trigger (structured edit tool or shell); the share of triggered notes the agent replaced or removed itself; final notes with a trigger; measure 0.

The bars 0.8 and 0.5 are set here, before any label exists: 0.8 matches the signature precision bar of EXP-003, because a wrong binding produces wrong flags the same way a wrong merge does; 0.5 is the false-alarm bar EXP-003 used for a notice.

## 3. Mechanisms and arms

### 3.1 Part A — propagation

An **item** has an id, a version and a support set of **locators**: `file(path, blob)`, `check(id, fingerprint)` (the fingerprint at which it passed), `obs(session:seq)` (an observation; it stays true as a record unless its source is revoked), `item(id, version)`. The **direct** status of a locator against the current world: a file that cannot be hashed now → unknown; deleted or another blob → stale; a check without a result → unknown; failed or at another fingerprint → stale; a revoked observation or item → stale; an item that is gone or at another version → stale. An item locator that is valid is an **edge** to that item.

**Semantics** (traversal-independent): an item is **stale** if it reaches, through edges (zero or more), an item with a directly stale locator; otherwise **unknown** if it reaches an item with a directly unknown locator or an item on a cycle; otherwise **applicable**. Stale dominates unknown: a definite change is reported even where another part of the support is unverifiable. Circular support is not support (unknown), as a JTMS requires well-founded justification.

| Arm | What a read returns |
|---|---|
| `recheck` | The semantics above, computed at read time from the current world: strongly connected components (Tarjan) of the reachable edge graph, statuses combined children first. LC's existing choice (lazy JTMS, ADR-0023) generalised to the four locator kinds. |
| `event` | Stale if the item was marked; marks are set by walking reverse edges from each change event (file changed or deleted, check failed, item revised, ref revoked) and never cleared. Applicable otherwise; it has no unknown. |
| `direct` | Only the item's own locators, no recursion: what notes do today with their cites. |

**Oracle.** Statuses from the generator's mutation log, not from the world the arms read: a locator is directly stale if the generator changed (and did not revert), deleted, failed, revised or revoked its source, unknown if it made the file unhashable or left the check without a result; propagation by Warshall's transitive closure of the edge matrix, cycles from its diagonal. It shares no code with `recheck` beyond the item type. A file both changed and made unhashable is unknown (no reader can see the change without a hash), a deleted file is stale whether or not it is hashable (existence needs no hash); the generator never leaves a check without a result, so check-unknown is covered by unit tests only. (Clarified 2026-12-02, before the first run.)

**Generator.** Pools of 30 files, 10 checks, 50 observations; 1–120 items, each with 1–4 locators; an item locator points to an earlier item, or with probability 0.05 to a later one (cycles). Mutation classes: `edit` (event), `edit-unobserved` (no event, as a shell write), `delete` (event), `revert` (change then restore, two events), `check-fail` (event), `revise` (an item gets a new version, event), `revoke` (an observation or item, event), `unhashable` (no event, as a workspace without Git). 300 seeds per class with 1–4 mutations of that class only, then 2,000 seeds with 1–6 mutations of mixed classes; seed base fixed in the harness.

### 3.2 Part B — binding

A **note version** is an accepted `note_write` call (runtime outcome ok, result holding the note). Its **candidates** are the calls of its session before it, with their results, excluding `note_write` and `note_remove` (a note's own text would bind to itself); calls inherited by a forked subagent count as candidates (the child saw them) but their notes are not note versions of the child.

**Anchors** of a note: the distinct `sessionlog.TokensCode` tokens of its text of at least 3 bytes (paths and base names, dotted and snake identifiers, hex object names, words, numbers). The **document frequency** $df(t)$ of a token is the number of candidates whose tool, arguments or result hold it as a token; $N$ the number of candidates.

$$\text{score}_D(o) = \sum_{t \in A(\text{note}) \cap T(o),\ df(t) \le D} \ln\!\Big(1 + \frac{N}{df(t)}\Big)$$

| Arm | Binds |
|---|---|
| `bind-D-K` | The $K$ candidates with the highest positive score, later first on ties; $D \in \{2, 5, \infty\}$, $K \in \{1, 3\}$ (six arms) |
| `recent-3` | The three latest candidates, whatever they contain |
| `cites` | Exploratory: the accepted cites the agent gave (files, not observations), as a coverage count only |

One `bind-D-K` arm is chosen on dev (§6) and is the only binder run on test.

### 3.3 Part C — revision triggers

The **basis** of a note version: the base names of the path-like tokens (a token with an extension, such as `fit_peaks.py`, or a path) in the note's text and in the arguments of its bound observations (chosen binder). For each later call of the session up to the end of the note version (its replacement by `note_write` with its id, its removal, or the session's end):

- **touch** — the call may mutate the workspace (`monitor.readOnly` is false), its runtime outcome is ok, and its arguments name a basis base name;
- **reobserve** — the call repeats the action of a bound observation (equal tool and `NormArgs`, EXP-003) and its outcome or `Class` differs.

The **first trigger** of a note version is the earliest such call. No parameter of the triggers is tuned; defects found on dev are fixed and recorded as revisions before the test run, as in EXP-003.

## 4. Data and split

- **tb2:** the 260 LC trial databases of EXP-001 and EXP-003 (`/tmp/lc-dbs-real.txt` under `bench/evidence`, read-only), every session including subagent children, deduplicated by file hash and session id. OMP transcripts have no notes and are not used.
- **Split:** EXP-003's rule unchanged: FNV-1a of `"exp003:" + task name` (the database hash when there is none), even → dev, odd → test. The same tasks are dev in both experiments, so no test task has been inspected by either.
- **Use of the splits:** defects and the binder choice on dev; then the code is frozen, committed, and test is run once. Hypotheses are decided on test; dev numbers are reported as dev.

## 5. Measures

0. **Belief inputs (descriptive, both splits).** Sessions, note versions, `note_write` calls by outcome (accepted, refused for length, refused for a cite, other), calls with cites and accepted cites, final notes and final notes with cites, and the counts of claims, checks and cognition rows.
1. **Part A.** Per arm and mutation class: items, truth-stale items, recall of stale, false stale (reported stale, truth applicable), agreement on unknown, exact agreement per item; locator evaluations per full read (`recheck`) and items visited per event (`event`).
2. **Part B.** Per arm, over labelled note versions: **precision** = Y share of the arm's bound observations; **note coverage** = share of note versions with at least one Y among the arm's bound observations (a note the arm binds nothing to counts as uncovered); mean bound observations per note. 95% Wilson intervals; the H-BIND-2 difference with a percentile interval from 2,000 bootstrap resamples over note versions. Unlabelled: the share of note versions each arm binds anything to; `cites` coverage.
3. **Part C.** Share of note versions with a trigger, by kind; channel of the first trigger (`bash`, edit tools `write_file`/`apply_patch`/`replace_in_file`, other); share of triggered note versions the agent replaced or removed after the first trigger; final note versions with a trigger. Precision of the first trigger over labelled pairs, Wilson interval.

## 6. Labelling

- **Binding pairs.** Dev: 30 note versions drawn uniformly (fixed seed) from those with at least one candidate; each is paired with every observation any of the seven Part B arms binds to it. Test: 40 note versions; pairs with the chosen binder's and `recent-3`'s observations. A pair is labelled once whatever arms drew it. **Question:** *Does the observation directly show at least one thing the note states — a value, a file's content or format, an error, a command or test outcome? Y if the observation's arguments or output contain or report it; N if the observation is only related to the note, or none of the note's statements can be seen in it.*
- **Trigger pairs.** Up to 30 (dev) and 40 (test) note versions with a first trigger, drawn uniformly; the pair is the note and its first trigger. **Question:** *Does the later call or its output show that something the note states is no longer true or no longer current — a file the note describes was changed, a value is different, an approach the note says works now fails, or the reverse? N if the call only re-reads, uses or confirms what the note says.*
- **What the labeller sees.** The note text in full (≤ 512 B); the call's tool, its arguments cut to 300 bytes, and an excerpt of its result: up to three 200-byte windows around occurrences of any of the note's anchors, joined, at most 600 bytes, or the first 600 bytes when none occurs. The excerpt rule is the same for every arm, so it does not tell which arm drew a pair. Pairs carry random ids in random order; arms and sources are in a key file the labeller never sees.
- **Labeller:** `local/combo/deepseek-v4.1-flash:max` through an OMP `task` session, one fresh session per split, given only the pair files and the two questions, writing `{"id": "Y" | "N"}`. The designer does not label; it reads 20 random labels per split and reports disagreements without changing them. The model's judgment is a stated limit.
- **Binder choice on dev.** Among the six `bind-D-K` arms, the one with the highest note coverage among those with precision ≥ 0.85 (a margin over the test bar); ties → higher precision, then smaller $K$. If none reaches 0.85, the arm with the highest precision is chosen and recorded as such.
- Pair files and excerpts contain transcript text and stay in a private directory outside the repository; only counts, ids, labels and scores are committed.

## 7. Results

Run 2026-12-02 at commit `418a1c1` (code frozen for Part A before its run). Raw output: `EXP-005/results/part-a/` (`tables.md`, `metrics.json`), `EXP-005/results/dev/`.

### 7.1 Part A — propagation (all generated cases)

`go run ./internal/cogevo/cmd/belief-exp -part a -out docs/cognitive-evolution/experiments/EXP-005/results/part-a` (1.0 s wall, 4,400 cases, 270,173 items).

| Class | Truth stale / unknown | `recheck` exact | `event` stale recall / false stale / unknown | `direct` stale recall / unknown |
|---|---|---|---|---|
| edit | 1,954 / 330 | 1.000 | 1.000 / 0.000 / 0.000 | 0.486 / 0.000 |
| edit-unobserved | 2,060 / 405 | 1.000 | **0.000** / 0.000 / 0.000 | 0.473 / 0.000 |
| delete | 2,053 / 294 | 1.000 | 1.000 / 0.000 / 0.000 | 0.471 / 0.000 |
| revert | 0 / 402 | 1.000 | n/a / **0.109** / 0.000 | n/a / 0.000 |
| check-fail | 4,499 / 186 | 1.000 | 1.000 / 0.000 / 0.000 | 0.526 / 0.000 |
| revise | 789 / 263 | 1.000 | 1.000 / 0.000 / 0.000 | 0.492 / 0.000 |
| revoke | 1,136 / 319 | 1.000 | 1.000 / 0.000 / 0.000 | 0.435 / 0.000 |
| unhashable | 0 / 2,318 | 1.000 | n/a / 0.000 / 0.000 | n/a / 0.396 |
| mixed | 14,952 / 3,987 | 1.000 | 0.873 / 0.017 / 0.000 | 0.481 / 0.223 |

(Truth-unknown items in single-class rows other than `unhashable` come from cycles.) Wilson intervals in `tables.md`; the narrowest `recheck` interval on stale recall is [0.995, 1.000] (`revise`, 789 items).

- **H-BR-1a: not falsified.** `recheck` equals the oracle on all 270,173 items, every class.
- `event` (exploratory): misses every change that arrives without an event (stale recall 0 on `edit-unobserved`), keeps reverted changes marked (false stale 0.109 on `revert`), and has no unknown. In the mixed set it is wrong on 6.3% of items.
- `direct` (what note cites give today): catches about half of the stale items, the ones with a directly changed locator; transitive staleness is invisible to it.
- Work: `recheck` evaluates 2.5 locators per item per full read (151 per read, mean 60 items); `event` visits 2.9 items per event (7.2 for a failed check, which has more dependents in the generator).
- **Mutation check of the oracle test** (`TestRecheckMatchesOracle`, 880 of the generated cases): disabling cycle detection fails it at the first case with a cycle (applicable for unknown); dropping propagation from earlier components fails it at seed 2 (applicable for stale). Changing an item locator whose target the graph does not hold from stale to unknown passed: the generator never builds that case. A unit test was added for it (`TestRecheckItemOutsideGraph`, red with the change, green without; §8 R1).

### 7.2 Measure 0 — belief inputs (dev)

| Input | Dev |
|---|---|
| Sessions (deduplicated; 9 duplicate database files) | 184 |
| Claims, verification records, work units; cognition, check and fence rows | all 0 |
| `note_write` calls: accepted / refused for length / refused for a cite / other | 116 / 83 / 83 / 0 |
| Calls passing cites / accepted with cites kept | 170 / 25 |
| Final notes / with at least one cite | 104 / 24 |

Across all 260 databases (duplicates included, exploration script) the refusal texts are: `note text must be 1-512 bytes of text` 102, `cited path … is not a file in this workspace` 100, `cited path … must be relative to the workspace` 22, `note not found` 2. Most cite refusals are the missing-Git cause of §0; 22 are absolute paths.

### 7.3 Part B — binding, dev run 1 (superseded view)

30 note versions, 183 pairs, labeller `local/combo/deepseek-v4.1-flash:max` (fresh OMP `task` session `Exp005DevLabeller`, model confirmed in the task result): Y 92, N 91. Raw: `EXP-005/results/dev-run1/`.

| Arm | Precision | Note coverage | Mean bound | Precision − recent-3 |
|---|---|---|---|---|
| bind-2-1 | 0.633 [0.455, 0.781] | 0.633 | 1.00 | 0.189 [0.000, 0.378] |
| bind-2-3 | 0.593 [0.487, 0.691] | 0.900 | 2.87 | 0.149 [0.019, 0.282] |
| bind-5-1 | 0.600 [0.423, 0.754] | 0.600 | 1.00 | 0.156 [0.000, 0.311] |
| bind-5-3 | 0.578 [0.475, 0.675] | 0.867 | 3.00 | 0.133 [0.022, 0.244] |
| bind-inf-1 | 0.567 [0.392, 0.726] | 0.567 | 1.00 | 0.122 [−0.056, 0.300] |
| bind-inf-3 | 0.556 [0.453, 0.654] | 0.833 | 3.00 | 0.111 [−0.022, 0.244] |
| recent-3 | 0.444 [0.346, 0.547] | 0.767 | 3.00 | — |

No arm reached 0.85. Reading the 11 N labels of `bind-2-1` showed that the labeller's view, not the binding, decided several of them: 6 were structured writes (`write_file`, `notebook_update`) of which the view showed only the first 300 bytes of arguments, a script's docstring head, not the part the note describes (`dev-b-095`: the `PRIORITY` list appears further down in the content), and in shell results the excerpt's head was the echoed command, not the output (`dev-b-123`: the stub-git `CALL …` lines that state the note's claim were cut away). Reading the excerpt code for the disassembly pair `dev-b-082` showed a third defect: anchors were matched as substrings, so an anchor such as `0x40` occurs inside an address like `0x401000` (no specific occurrence in a labelled pair was checked). These are defects of §6's view, fixed as R2–R4 before any test pair was drawn; dev was redrawn with the same seed (the key is byte-identical) and labelled again in a fresh session (§7.4). The run-1 labels are kept and are not used for the binder choice.

### 7.4 Part B — binding, dev run 2 (view R2–R4)

Same 30 note versions and 183 pairs (pair file and key byte-identical to run 1; only the excerpts changed), labeller `local/combo/deepseek-v4.1-flash:max`, fresh OMP `task` session `Exp005DevLabeller2` (model confirmed in the task result): Y 130, N 53. Raw: `EXP-005/results/dev/` (`bind-scores.md`, `bind-labels.json`).

| Arm | Precision | Note coverage | Mean bound | Precision − recent-3 |
|---|---|---|---|---|
| bind-2-1 | 0.900 [0.744, 0.965] | 0.900 | 1.00 | 0.256 [0.100, 0.400] |
| bind-2-3 | 0.826 [0.732, 0.891] | 0.967 | 2.87 | 0.181 [0.044, 0.312] |
| bind-5-1 | 0.933 [0.787, 0.982] | 0.933 | 1.00 | 0.289 [0.178, 0.400] |
| **bind-5-3** | **0.911 [0.834, 0.954]** | **1.000** | 3.00 | **0.267 [0.167, 0.367]** |
| bind-inf-1 | 0.900 [0.744, 0.965] | 0.900 | 1.00 | 0.256 [0.122, 0.378] |
| bind-inf-3 | 0.889 [0.807, 0.939] | 0.967 | 3.00 | 0.244 [0.111, 0.378] |
| recent-3 | 0.644 [0.542, 0.736] | 0.900 | 3.00 | — |

- **Binder choice (§6): `bind-5-3`**, the highest note coverage among the arms with precision ≥ 0.85. It is the only binder run on test.
- **The view decides much of the measured precision.** Every arm rose, `recent-3` by 0.20. Of the 13 pairs whose excerpt R2–R4 did not change, all 13 got the same label in both sessions (6 Y, 7 N); of the 170 whose excerpt changed, 41 went N → Y and 3 Y → N. The labelled precision is precision as the labeller sees it in a 600-byte excerpt and depends on the excerpt rule; the rule is now frozen for test.
- **Designer read of 20 labels** (uniform draw, seed 20261202, labels not changed): no disagreement. Three are borderline. `dev-b-157` (N) and `dev-b-122` (N): the excerpt shows something next to the note's statement (an empty `/logs/verifier` listing for a note saying no verifier exists; an installer whose cut ends at `if command -v syste…` for a note saying the container has no systemd) without showing the statement; N is the reading the question asks for. `dev-b-078` (Y): the note's two hash prefixes appear in the output only because the agent's own script printed them as literals it had typed. The question counts arguments that contain a statement as showing it, so the Y follows the question; it is also the case a binder cannot tell from support: **an observation that echoes what the agent already believed binds as support**. The question is pre-registered and stays; this is a stated limit of H-BIND-1, and a design consequence for 09 (§3: bound support distinguishes output from arguments).

### 7.5 Part C — revision triggers, dev

Run with the dev choice: `belief-exp -part bc -split dev -arm bind-5-3` (the Part B pair file and key it rewrote are byte-identical to §7.4's, so those labels still apply). Labeller as in §6, fresh OMP `task` session `Exp005DevTrigLabeller` (`local/combo/deepseek-v4.1-flash:max`, model confirmed in the task result): 30 pairs, Y 1, N 29. Raw: `EXP-005/results/dev/` (`tables.md`, `trig-scores.md`, `trig-labels.json`).

| Measure | Dev |
|---|---|
| Note versions with a first trigger | 0.603 [0.512, 0.688] (70/116) |
| First trigger by kind / channel | touch 70, reobserve 0 / bash 66, edit tool 4 |
| Triggered versions the agent replaced or removed afterwards | 0.171 [0.101, 0.276] (12/70) |
| Final versions with a trigger | 0.558 [0.462, 0.649] (58/104) |
| **Precision of the first trigger** | **0.033 [0.006, 0.167] (1/30)**; bash 1/27, edit tool 0/3 |

- **What fires.** By the designer's reading, 24 of the 30 first triggers are shell calls that only read or re-run what the note names: `ls -la /app`, `cat`/`grep` of a log, `curl` of the service the note describes, the agent's own final verification script. The other six write: an `rm` of coverage outputs, a redirect to a new `out.json`, two `write_file`, one `apply_patch`, one `git commit`. `monitor` counts every shell call as possibly mutating (§3.3, by design: a shell call *can* write), so the first later mention of a basis file fires the trigger, and in these sessions the first later mention is almost always a check. The single Y (`dev-t-015`) is a re-run of the note's own differential tests that now prints `fails: 1 of 60` against the note's "byte-identical".
- **Designer read of all 30 labels** (not changed): three disagreements, all N the designer would mark Y under the question's own example "a file the note describes was changed": `dev-t-017` (an `apply_patch` to the `extract.js` the note describes as verified), `dev-t-018` (a `write_file` of the `conflicts.json` whose hash the note records), `dev-t-028` (a commit removing the secrets the note lists as found). With them the precision is 4/30 = 0.13, still far from 0.5.
- **No revision.** The trigger did what §3.3 defines; no implementation defect was found, and its low precision is the result, not a defect to fix on dev. Restricting `touch` to writes would be a new design chosen after seeing these labels; it is recorded as a candidate in 09, not tested here. **Prediction before the test run:** H-BR-3 will be falsified on test.

### 7.6 Test split (decisions)

Run 2026-12-02 10:46 at `d699007` (R5 included; nothing `belief-exp` uses changed after it), `belief-exp -part bc -split test -arm bind-5-3`, private files outside the repository. Labeller as in §6: fresh OMP `task` session `Exp005TestLabeller`, `local/combo/deepseek-v4.1-flash:max` (model confirmed in the task result and the session record), one turn, 36 tool calls; binding 211 pairs, Y 125 / N 86; trigger 30 pairs, Y 0. Its transcript shows a reading per item; no label came from a rule over the item text (checked after [EXP-008](EXP-008-error-triggered-push.md) §9 T2 found that failure in another labeller). Scoring `belief-exp -score bind|trig -key … -labels … -out …`. Raw: [`EXP-005/results/test/`](EXP-005/results/test/) (`tables.md`, `bind-scores.md`, `trig-scores.md`, keys, labels, `audit.json`).

Data: 67 trials in the split (9 duplicate database files left out), 70 sessions, 55 note versions, all with at least one candidate (median 23 candidates, 52 anchors); notes with accepted cites 0.309 (17/55); no inherited calls, claims, verification records or cognition rows. tb2 has no tool-call ids shared between sessions, so the copied-event defect of EXP-008 T1 / EXP-003 T6 does not reach this experiment.

| ID | Test | Dev (not deciding) | Decision |
|---|---|---|---|
| H-BIND-1 | `bind-5-3` precision **0.717** [0.630, 0.790] (86/120); note coverage 0.975 [0.871, 0.996] (39/40) | 0.911, 1.000 | **Falsified** on precision; coverage holds |
| H-BIND-2 | precision − `recent-3` **0.192** [0.100, 0.292]; `recent-3` 0.525 [0.436, 0.612] (63/120), coverage 0.725 | 0.267 | **Falsified by the pre-registered rule, not robustly**: the interval contains 0.2 and excludes 0, and two borderline labels (audit below) would carry the point estimate over the bar |
| H-BR-3 | **0/30**, 0.000 [0.000, 0.114]; bash 0/28, edit tool 0/2 | 1/30 | **Falsified**, as predicted in §7.5 |

Part C, test: note versions with a first trigger 0.545 [0.415, 0.670] (30/55), all `touch`, bash 28 / edit tool 2; triggered versions the agent replaced or removed afterwards 0.067 (2/30); final versions with a trigger 0.528 (28/53).

**Designer read** (labels not changed; `audit.json`). Binding, 20 random labels (seed 20261202): 18 agree; 2 borderline, both `bind-5-3` pairs labelled N that the question's "arguments … contain it" clause would make Y (`test-b-080`: a restart script whose arguments name the note's service command and port; `test-b-187`: a code comment stating the note's row-major `[out, in]` weight layout). Trigger, all 30: 1 disagreement, `test-t-013`, an `apply_patch` to the `cli_tool` the note describes (Y under the question's own example, the pattern of the three dev disagreements), and 1 borderline, `test-t-030` (`prediction.txt` deleted and regenerated with the same content). With every designer disagreement and borderline applied: H-BIND-1 precision 88/120 = 0.733, still falsified; H-BIND-2 about 0.21, which would hold; H-BR-3 at most 2/30.

**What the numbers say.**

1. **The binder finds evidence for nearly every note, but too much of what it binds is not evidence.** For 39 of 40 notes at least one bound observation shows something the note states; about three in ten bound observations show nothing the note states. A flag computed over those observations would be wrong at that rate, which is what the 0.8 bar was set to prevent.
2. **Dev overstated precision by 0.19** (0.911 → 0.717). `recent-3` fell by 0.12 as well (0.644 → 0.525), and the labeller's Y share fell from 0.71 to 0.59 under the same question and view. Part of the drop is the note population and part is the labeller session; one session per split cannot separate them. Precision here is a model labeller's reading of a 600-byte view, as §7.4 stated.
3. **Rare shared tokens help, by less than registered.** The binder beats the three most recent observations by 0.19, with an interval that excludes 0.
4. **A touch is not a sign that a note is out of date.** Over both splits 1 of 60 labelled first triggers was judged one (designer: at most 6 of 60). 55 of the 60 are shell calls (27 dev, 28 test), which in these sessions almost always read or re-run what the note names.

### 7.7 Conclusion

- **Read-time recheck stays** (B1, H-BR-1a): exact against the oracle; it needs support sets that are true by construction — cites with blobs, check fingerprints, recorded tool-call provenance.
- **Lexical binding is not a support set.** At 0.72 precision it cannot supply the support that recheck would act on without producing wrong flags. It may still serve as a *suggestion* (show the agent candidate observations for a note it is writing, and let a cite record the one it chooses); that is a new hypothesis, not tested here.
- **The touch trigger is rejected** as a revision signal (H-BR-3, 1/60). Restricting it to writes through edit tools is the remaining candidate (09); on test only 2 first triggers were edit-tool writes, so it needs fresh data and its own pre-registration.

## 8. Revisions

| ID | When | Change | Why | Effect on results |
|---|---|---|---|---|
| R1 | After Part A, before any label | Unit test `TestRecheckItemOutsideGraph` | Mutation check (§7.1): a branch of `recheck` the generator never reaches | None: test only, mechanism unchanged |
| R2 | After dev run 1 | The labeller sees a shell result without its echoed `command` member (`withoutEcho`) | The echo repeats the arguments and filled the excerpt's head before the output (§7.3) | View only; binders unchanged; same pairs |
| R3 | After dev run 1 | Arguments are shown by the same anchor-window rule as results, and both views are up to 600 bytes (were: first 300 bytes of arguments) | Structured writes carry their content in arguments; the matching part was cut away (§7.3) | View only |
| R4 | After dev run 1 | An anchor occurs only at token boundaries (`tokenIndex`) | Substring matching finds anchors inside longer tokens (§7.3) | View only; tested red/green in `TestExcerpt` |
| R5 | After dev, before test (2026-12-02) | `monitor.Class` reads the `{head, tail}` stream snapshots of LC shell results (MON-F1, [EXP-003](EXP-003-repeated-failure-monitor.md) §7.3 T5); `reobserve` compares this class | Found while writing EXP-008: 243 of 258 failed tb2 `bash` calls were classed by exit code alone, so `reobserve` could not see a re-run failing differently with the same exit code | **None on dev:** `belief-exp -part bc -split dev -arm bind-5-3` rebuilt with the fix writes byte-identical `tables.md`, `trig-key.json` and `bind-key.json` (reobserve still 0); the dev labels stand. Test will run with the fix |

Run-1 artifacts: the dev directory of run 1 was overwritten by the redraw before it was moved; `dev-run1/` was regenerated with the binary built from `418a1c1` (the labelled code), and its private pair file is byte-identical to the one the labeller judged, so `dev-run1/` is the run-1 output. Its `meta.json` carries the regeneration time.

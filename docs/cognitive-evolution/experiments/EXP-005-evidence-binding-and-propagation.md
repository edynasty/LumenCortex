# EXP-005 — Evidence binding and belief propagation (offline)

- **Status:** pre-registered 2026-12-01. §0 records what was seen before this protocol; §1–6 are the protocol and stay unchanged after the first run; results go in §7 and revisions in §8.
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

Not run.

## 8. Revisions

None.

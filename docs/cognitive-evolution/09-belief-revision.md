# 09 — Belief revision

- **Status by part:**
  - Read-time recheck over support sets (transitive, circular support → unknown, stale dominates unknown): **PROTOTYPED**, algorithm **EXPERIMENTALLY_SUPPORTED** against an independent oracle (EXP-005 Part A, H-BR-1a).
  - Event-driven invalidation as the only mechanism: **REJECTED** (EXP-005 Part A: blind to changes without an event, keeps reverted changes marked).
  - Deterministic binding of notes to the observations they were written after, as automatic support: **REJECTED** (EXP-005 test: precision 0.717 < 0.8). Binding as a suggestion the agent confirms with a cite: **HYPOTHESIS** (§8).
  - Revision trigger on a later call that names a note's basis (`touch`): **REJECTED** (EXP-005: 1 of 60 first triggers showed the note out of date). Restriction to edit-tool writes: **HYPOTHESIS**, not tested.
  - Contradiction between statements about the same subject: **RESEARCHING** (LC candidates have `Conflict`; notes have nothing).
  - Revision of statement *content* (AGM): not pursued; the framework marks, it does not rewrite.
- **Date:** 2026-12-02. Baseline Core `d0e631d`; research code at `research/cognitive-evolution`.
- **Inputs:** [01](01-theoretical-foundations.md) §3.10, [02](02-current-architecture-audit.md), [04](04-target-architecture.md) §3, [10](10-metacognition.md), [EXP-005](experiments/EXP-005-evidence-binding-and-propagation.md).

## 1. Problem

LC keeps what a run learned as text the model wrote: notes, the resolution, the final answer, maintainer candidates. Each statement was true, at best, of the world the model had just observed. Later the world changes (a file is edited, a check fails, a source session is revoked, a dependency is revised) and the statement may no longer hold. The failures belief revision is meant to prevent:

| Failure | Example | Observable? |
|---|---|---|
| Stale statement read as current | A note says `fit.py` uses a linear baseline; a later edit changed it; a later run (or the same run after compaction) acts on the note | Yes, if the note's support is known: the file's blob changed |
| Derived knowledge outlives its source | A summary built from a session that was later revoked | Yes: fences, lineage (already enforced) |
| Transitive staleness | Note B rests on note A; A's file changed; B is read as current | Yes, if B's support names A |
| Own text as evidence | A note cites the agent's earlier note as its proof | Yes: source kind (enforced for claims, 10 §3) |
| Contradiction left silent | Two notes state different values for the same thing | Only if "the same thing" is identifiable |

The binding question comes first: revision needs to know what a statement rests on. In the recorded TB2 runs, three in four final notes have no machine-checkable support (EXP-005 §0, §7.2), claims and verification records are never filled, and the knowledge graph is empty. A revision mechanism over claims has no real population today; one over notes needs their support first.

## 2. Theory and its limits for an LLM agent

- **AGM** (Alchourrón, Gärdenfors & Makinson 1985): expansion, contraction and revision of deductively closed belief sets under rationality postulates; minimal change needs an extra-logical choice (entrenchment). It presupposes a logic in which entailment is decidable (01 §3.10, grade B−). Agent knowledge is natural-language text; entailment between two notes is not computable by the framework, and asking the model to decide it makes the model the judge of its own beliefs.
- **JTMS** (Doyle 1979): each node is IN or OUT according to its justifications; support must be well founded (a node cannot justify itself through a cycle); relabelling follows dependency links. **ATMS** (de Kleer 1986) labels nodes with the assumption sets under which they hold (01 §3.10, grade B).
- **LLM consumers of conflicting context** are receptive to coherent counter-evidence but show confirmation bias when it partly agrees with what they already believe (01 §3.10, L9, grade C). A correct store can still be misused; presentation matters, and that needs a model run.

What transfers: the JTMS structure — a derived item holds while its support holds, support is recomputed from the current world, circular support is not support. The framework can observe support (files at a blob, checks at a fingerprint, recorded observations, other items at a version) without understanding the text.

What does not transfer: (1) TMS justifications are faithful by construction; an LLM's stated reasons are not, so support must come from what was observed or checked, not from what the model says it relied on (01 §3.10). (2) A support set is not a justification: a note can be true for reasons outside its support, and a note can be bound to observations that do not show what it states. Binding precision is therefore an empirical question (EXP-005 Part B), not a property of the algorithm. (3) "Stale" means *the evidence it rested on changed*, not *false*; the framework never decides falsity.

## 3. Existing LC implementation

| Mechanism | Code | Semantics | Population in TB2 |
|---|---|---|---|
| Note cites and applicability | `internal/threadctx/threadctx.go` `MarkStale`, `Apply` | Direct only: every cited file at its recorded blob → `source_checked`; a cited file changed → `unknown`; gone → `source_missing` (text withheld from agents); fenced lineage → `withdrawn`; no cite → `unverified` | Final notes 104 dev, 24 with a cite (EXP-005 §7.2) |
| Cite recording | `internal/repository/blobs.go` `FileBlobs` | A cite needs a Git blob id; without `git` on `PATH` an existing file cannot be cited (EXP-005 §0) | 25 of 170 dev calls passing cites kept them |
| Cognition node dependencies | `internal/session/cognitive_lifecycle.go:20` `checkCognitiveDependencies` | Transitive at read time: pinned version (a uses-only Experience revision allowed), active, time-valid, visible, scope, unchanged sources; path-bounded DFS, depth ≤ 32, cycles refused; returns valid or an error | 0 nodes |
| Candidate applicability | `internal/knowledge/knowledge.go:571` `Decide` | Fixed order: withdrawn, source missing, cited path missing, `Conflict`, cited or source changed → stale, unsupported → candidate-only, fresh pass → current, fresh fail → stale, else unknown | 0 candidates |
| Claims | `internal/verify/claims.go` | Model may only propose; settlement needs external evidence (10 §3) | 0 claims |
| Fences and lineage | ADR-0018, `dependencyLineage` | Revocation reaches derived summaries through materialized lineage | 0 fence rows |

Two observations. First, LC already has the right *kind* of mechanism (lazy, read-time, pinned) in three places with three semantics: notes treat a changed file as `unknown`, candidates treat it as `stale`, cognition nodes return an error. Second, `checkCognitiveDependencies` walks paths, not nodes: a dependency shared by $p$ paths is loaded $p$ times, so work grows with the number of paths (exponentially in depth for a layered DAG, bounded by depth 32). It is correct and irrelevant at today's population of zero; a node-memoized traversal (§5) is $O(V + E)$.

## 4. Candidate designs

| ID | Design | Status | Evidence |
|---|---|---|---|
| B1 | Read-time recheck over typed support sets: file, check, observation, item; transitive; cycles unknown; stale dominates unknown | **PROTOTYPED, supported** | EXP-005 Part A: exact on 270,173 items |
| B2 | Event-driven marking: walk reverse edges from each change event, never clear | **REJECTED** as the mechanism | Part A: stale recall 0 for changes without an event; false stale 0.109 after reverts; wrong on 6.3% of mixed items |
| B3 | Direct check of own locators only (today's note cites) | Baseline | Part A: about half of stale items found; nothing transitive |
| B4 | Bind a note to earlier observations by rare shared tokens (`bind-D-K`) | **REJECTED** as support; kept as a candidate suggestion | EXP-005 test: `bind-5-3` precision 0.717 [0.630, 0.790], coverage 0.975; beats `recent-3` by 0.192 [0.100, 0.292] |
| B5 | Revision trigger: a later call touches a note's basis, or repeats a bound observation with a different outcome | **REJECTED** (`touch`); `reobserve` never fired | EXP-005: first-trigger precision 1/30 dev, 0/30 test; 55 of 60 are shell reads or re-runs |
| B6 | Model-judged contradiction between notes | Not designed | Entailment by the model is self-judgment; needs its own falsifiable protocol |
| B7 | Environment labels (ATMS-lite: commit, toolchain, model) | Deferred | 01 §3.10 decision; no failure observed that needs it yet |

## 5. Formal model and core algorithm

**Items and locators.** An item $x$ has an id, a version and a support set $S(x)$ of locators $\ell \in \{\text{file}(p, b), \text{check}(c, f), \text{obs}(s{:}q), \text{item}(y, v)\}$. The direct status of a locator in world $W$:

$$d_W(\ell) = \begin{cases} \text{unknown} & \text{file not hashable; check without result} \\ \text{stale} & \text{file gone or blob} \ne b;\ \text{check failed or fingerprint} \ne f;\ \text{obs or item revoked};\ \text{item gone or version} \ne v \\ \text{applicable} & \text{otherwise} \end{cases}$$

A valid item locator is an edge $x \to y$. With the order applicable < unknown < stale:

$$\text{status}_W(x) = \max\Big(\max_{y \in R(x)} \max_{\ell \in S(y)} d_W(\ell),\ \ [\,R(x) \text{ meets a cycle}\,]\cdot\text{unknown}\Big)$$

where $R(x)$ is the set of items reachable from $x$ through edges, $x$ included. Stale dominates unknown: a definite change is reported even when another part of the support cannot be verified. A deleted file is stale even when it cannot be hashed (existence needs no hash).

**Algorithm (`belief.Recheck`).** Tarjan's strongly connected components over the edges reachable from the items read; each component's status is the max over its members' own locators, the statuses of the components it points to (already closed), and unknown if the component is cyclic (more than one member or a self-edge). $O(V + E)$ time, $O(V)$ memory for $V$ items read and $E$ locators; no state between reads, so no invalidation protocol and no event channel to trust. Measured: 2.5 locator evaluations per item per full read (Part A).

**Why read time, not events.** Part A shows the two failure modes the definitions predict and gives their size on the generator: a change through a channel without an event (a shell write, a workspace without Git) is invisible to an event marker, and a revert leaves a mark that nothing clears. In LC both channels exist: `bash` can write any file, and the TB2 workspaces lacked Git. An event index can still serve as a cache of "possibly changed" items, with recheck as the authority.

**Binding (`belief.Bind`).** For a note version with anchors $A$ (distinct code-aware tokens of ≥ 3 bytes) and earlier candidate observations $o$ with tokens $T(o)$, $df(t)$ the number of candidates holding $t$, $N$ the number of candidates:

$$\text{score}_D(o) = \sum_{t \in A \cap T(o),\ df(t) \le D} \ln\!\Big(1 + \frac{N}{df(t)}\Big)$$

the top $K$ with positive score bind. $O(\sum_o |T(o)| + |A|)$ per note. No model call.

**Triggers (`belief.FirstTrigger`).** Basis = base names of path-like tokens in the note and in its bound observations' arguments. A later call is a *touch* if it may mutate the workspace, succeeded and names a basis base name; a *reobserve* if it repeats a bound observation's action (EXP-003 `NormArgs`) with a different outcome or error class. $O(\text{calls} \times |\text{basis}|)$.

**Failure modes known before results.** Binding by shared tokens cannot tell an observation that *shows* a value from one that merely *mentions* it (the final `cat results.json` and the script that produced it both contain the numbers). A touch on a basis file says the evidence may have changed, not that the note is wrong; the agent's own next write after a note is often the action the note announced.

## 6. Hypotheses

| ID | Hypothesis | Experiment | Status |
|---|---|---|---|
| H-BR-1a | Read-time recheck reports exactly the oracle's status for every item under every mutation class | EXP-005 Part A | **Not falsified**: 270,173 / 270,173 |
| H-BR-1b | An explicit stale/conflict presentation beats silent overwrite on the downstream rate of acting on stale facts (01 §3.10, second clause) | Needs a model run; not designed | HYPOTHESIS |
| H-BIND-1 | The binder chosen on dev covers ≥ 80% of notes with precision ≥ 0.8 | EXP-005 Part B, test | **Falsified**: coverage 0.975, precision 0.717 [0.630, 0.790] (dev 0.911) |
| H-BIND-2 | Rare tokens matter: binder precision exceeds recent-3 by ≥ 0.2 | EXP-005 Part B, test | **Falsified, not robustly**: 0.192 [0.100, 0.292]; two borderline labels would carry it over |
| H-BR-3 | ≥ 50% of first basis triggers make the note outdated | EXP-005 Part C, test | **Falsified**: 0/30 [0.000, 0.114] (designer ≤ 2/30) |
| H-BIND-S | Shown candidate observations while writing a note, the agent cites one that shows a statement of the note more often than it cites today (17 of 55 test note versions have an accepted cite) | Needs a model run (EXP-002 family) | HYPOTHESIS |

## 7. Code

| Path | Content | Status |
|---|---|---|
| `internal/cogevo/belief/graph.go` | Items, locators, `Recheck` (Tarjan), `Marker` (event arm), `Direct` | PROTOTYPED, not on any run path |
| `internal/cogevo/belief/gen.go` | Generator of items and mutations; Warshall oracle sharing no code with `Recheck` | Test harness |
| `internal/cogevo/belief/notes.go`, `bind.go`, `trigger.go` | Note versions from `note_write`/`note_remove`, binder arms, excerpt rule, triggers | PROTOTYPED |
| `internal/cogevo/cmd/belief-exp` | EXP-005 harness: Part A, split draws, blinded pair files, scoring, binder choice | PROTOTYPED |

## 8. Results and current design conclusion

Source: [EXP-005](experiments/EXP-005-evidence-binding-and-propagation.md) §7 (Part A all generated cases; Parts B and C dev and test, labelled by a model labeller and read by the designer).

1. **The revision algorithm is sound; its inputs are the problem.** Read-time recheck over typed support sets matches the independent oracle on 270,173 items under every mutation class, while event marking misses changes made without an event and keeps reverted changes marked. In the recorded TB2 runs, though, 17 of 55 test note versions carry an accepted cite (25 of 116 accepted dev calls kept cites) and claims, checks and cognition rows are empty, so recheck has little to act on.
2. **Support cannot be inferred lexically.** Binding a note to the earlier observations that share its rare tokens finds an observation showing one of its statements for 39 of 40 notes, but 28% of the observations it binds show none of them. Recheck over such a support set would flag notes for changes to evidence they never rested on. Rare tokens beat recency by 0.19, which is real but too little to close the gap.
3. **"A later call names the note's file" is not a revision signal.** In both splits the first such call is nearly always the agent reading, testing or serving what the note describes; only edit-tool writes and the one re-run whose output changed were judged to make a note out of date.

**Design conclusion (PROPOSED, not FROZEN).**

- Belief state in LC is **read-time recheck over support that is recorded, not inferred**: note cites (file at blob), check runs (fingerprint and outcome), tool-call provenance edges (already recorded for `recall` sources), item versions. One semantics for all three existing mechanisms (§3): a changed support is `stale`, unverifiable support is `unknown`, stale dominates.
- The cheapest lever on the input problem is **cite recording**, not inference: of the `note_write` calls that passed cites, 83 of 170 on dev and 39 of 72 on test were refused for a cite (EXP-005 §7.2, §7.6), mostly because the image had no `git` to compute a blob (EXP-005 §0; over all databases 22 cite refusals were absolute paths). A cite that records a content hash without Git, and an observation locator (`session#seq`) as a cite kind, would let the agent state support the framework can verify. These are Integration Dependency candidates under ID-08, not requests: no experiment has yet shown that more recorded support changes what a model does.
- Lexical binding moves from support to **suggestion** (H-BIND-S): it can propose candidate observations when the agent writes a note; the agent's cite, not the binder, creates support.
- Triggers: none is proposed for production. Re-running a bound observation and comparing outcome (`reobserve`) is the only trigger with a causal story, and it never fired in the recorded runs.

## 9. Open questions

| Question | Why open | What would answer it |
|---|---|---|
| Does an explicit stale mark change what the model does (H-BR-1b)? | No model run yet; L9 suggests confirmation bias can override a mark | A model run with stale and fresh support for the same note (EXP-002 family) |
| Would agents record support if citing were cheap (H-BIND-S)? | 17 of 55 test note versions have an accepted cite, while 83/170 dev and 39/72 test cite attempts were refused, mostly for the missing-Git cause | Model run with Git-free cites and observation locators |
| Contradiction between notes about the same subject | "Same subject" is not identifiable without a model; model-judged entailment is self-judgment | A falsifiable protocol for a model judge, or a structural subject key (file, symbol, value name) |
| Edit-tool writes as a trigger | 2 test first triggers were edit-tool writes; the designer judged 1 Y | Pre-registered on fresh sessions with a larger write population |

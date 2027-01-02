# ADR-0027: AnchorFold + Light context architecture

- **Status:** Accepted
- **Date:** 2026-12-27
- **Owners:** Core maintainers
- **Supersedes:** none; extends [ADR-0024](0024-candidate-context-projection-and-budget-guards.md) with the narrow repair exception below.
- **Superseded by:** none
- [中文](0027-anchorfold-light-context-architecture.zh-CN.md) · [Agent runtime](../reference/agent-runtime.md)

## Context and decision

A large physical model window is not a requirement to send every available row. An early edit or uncertain shell effect can pin most history for a later completion-gate repair. Cutting just a few groups then changes the request prefix without relieving pressure. A runtime observation encoded as an ordinary user row can also end reasoning replay mid-turn.

Keep **truth** in the authorized transcript, execution receipts and Task State. Build a **candidate projection** with a reversible size target and replace eligible closed explorations with frozen anchors. Optionally surface pointers to related, evicted evidence. Neither view is a new transcript, an execution receipt, a verification result or an authority grant.

| Slice | Status | Scope |
|---|---|---|
| 1 | **Implemented / Validated** | Request-only origin, net-savings guard, reversible `WorkingTokens` and local ACP `/space`. Validation here means targeted offline paths, not measured provider economics. |
| 2 | **Implemented / Validated** | Source-tracked marks, two-operation probes, single-anchor Tail Fold, qualified pre-gate repair exception. |
| 3 | **Implemented / Validated** | Two-hop MoveLight for evicted evidence, independent view accounting and validity-first admission. `features.moveLight` defaults to `false` pending controlled benchmark evaluation. |

## Slice 1 — projection, not compaction

[`contextView`, `observeView`, `viewAnchor`](../../internal/agent/validity.go) mark both live `ObserveValidity` splices and `retiredView` as user-role `protocol.OriginContextView` (`context_view`). Splice only between whole groups, before trailing `OriginCompletionBlocked`. [`protocol.EndsEcho`](../../protocol/echo.go) is false for this origin. Real user input, steer, resume, turn and imported boundaries still end replay. Prefix-bound echoes still require the matching prefix and route. Views do not enter `session_messages`, reset `repairStateMachine`, or acknowledge a durable Runtime Notice.

`/space` or `/space status` shows the session's desired working size (including pending changes) and durable history limits. Set a decimal token target of at least 8,000, e.g. `/space 272k`, `/space 320k`, `/space 640k`, `/space 1m` or `/space 272000`. `/space auto` and `/space reset` clear the target (0), not the context. This is a local control, not a model turn. A draft keeps the setting in memory until its first run. For a stored session, `Engine.ContextSpace` reads policy and `Engine.SetContextSpace` queues updates in `task_state_inbox` for the next step boundary or `Start`. It does not replace or interrupt an active prompt or resize an in-flight request.

`taskstate.State.WorkingTokens` is storage-only (public JSON `-`; `storedState` uses `workingTokens,omitempty`). Missing means auto. Cloning, content comparison and automatic shake validation preserve policy. No SQL migration, catalog `Model.Context` change, or frozen Host schema change in Slice 1.

A change to `WorkingTokens` invalidates soft `windowStarts`. The run retains transcript bodies against physical `l.maxContext()`, not $W$. A binding soft aperture selects a reversible `window.Hold` suffix and can trim that selection automatically under pressure, without a new durable shake or automatic handoff. Changing the aperture does not advance `WindowStartSeq` or `ShakeBeforeSeq`. Expansion can bring `FirstSeq` back to 0 only if that history is still available, authorized and fits. It cannot undo a prior durable cut or recover original receipts behind an existing shake. Explicit `/compact` is a separate maintenance operation.

### Active budget ledger

| Symbol | Unit | Meaning |
|---|---|---|
| $C,O,W$ | upstream BPE tokens | Physical `cand.Context`, `OutputBudget`, session `WorkingTokens` (0 = auto). |
| $X,G(X),K_{\text{cfg}}$ | upstream BPE tokens | Guard input ($C$ or $W$), tokenizer/protocol reserve, explicit `keepRecentTokens`. The indicator is 1 only for `anthropic-messages` with at least one tool. |
| $P,S_{\text{eff}},T_{\text{retry}},H$ | local estimator units | Calibrated physical input pool, effective gate slack, per-candidate transcript cap after `CapacityRetry` (unbounded if absent), hard usable ceiling. |
| $F,A,N,U$ | local estimator units | Fixed System + State + Tools, guarded soft target, fixed prefix plus required suffix, usable input. `Available` is $U-F$ for a successful build. |
| $g,\text{Last}(g),s_{\text{repair}},s_{\text{unread}}$ | atomic group; sequence numbers | Group, its last sequence, active `minRequiredSeq`, and `unreadSeq`. $\min^+$ ignores absent (negative) values; **0 is valid**. No required groups means $N=F$. |
| $\theta$; $M,K_0,K$ | percent; local estimator units | Trigger percentage; watermark, initial and effective recent-history targets. Savings, projected usage and step room below are also local, not billed tokens. |

`internal/window/calibration.go` → `Calibration.Limit` converts BPE ceilings to local units. With no underestimation or a nonpositive ceiling it returns the input. Otherwise, for ceiling $x$ and latest whole-prompt observed/estimated ratio $r$ capped at 2.5, it returns $\lceil x/r \rceil-1$ (strictly below equality). The margin is a balancing field, not an upstream token measurement.

#### 1. Soft aperture and elastic repair

`taskstate.Decode` and `workingAperture` treat an undersized stored target as auto. For a stored BPE count $w$, $W=w$ if $w\ge8{,}000$ (`taskstate.MinWorkingTokens`), otherwise $W=0$. The command rejects undersized numeric input. `Engine.contextPlan` applies the latest pending `/space` (including reset) to both estimates and explicit `/compact`. An actual compaction saves the effective target under the run lock without advancing the inbox cursor. A no-op leaves the edit queued and creates no version. ACP gives each control reply its own `messageId`, separate from the live answer.

`PlanMaintenance` deducts `EffectiveGateSlack` even on auto. With no capacity retry, its local hard ceiling is $H_{\rm plan}=P-S_{\rm eff}(P,F,\dots)$; substitute this for $H$ in the same $U$ below. Bare `/compact` targets $\max(0,\lfloor3U/10\rfloor-F)$ local history units before group and floor constraints. Estimation may choose a different suffix.

`internal/agent/policy.go` → `GuardTokens`, `OutputBudget`, `BaseGateSlack`, `EffectiveGateSlack`, `workingAperture`, `usableInput`; `internal/agent/send.go` → `projectRows`. Compute both `ModeFull` and `ModeCompact` independently before `WindowPrefixDecision`. `Engine.EstimateContextWindow` reuses the last answered prefix cost via `maintenanceInputs` in `runtime/compact.go` without starting tools. An empty catalog `[]` counts in $F$ but incurs no tool surcharge. Explicit target tool descriptions take precedence over sampled mode; explicit feedback controls gate slack. A preview is not a receipt.

$$
G(X) = \max(\lfloor X / 16 \rfloor, 512) + 512 \cdot \mathbb{I}[\text{pkg} = \text{anthropic-messages} \land n_{\text{tools}} > 0]
$$

$$
P = \text{cal.Limit}\big(C - O - G(C)\big), \qquad H = \min\big(P - S_{\text{eff}}(P, F, \dots),\ F + T_{\text{retry}}\big)
$$

$$
A = \text{cal.Limit}\big(W - G(W)\big), \qquad N = F + \sum_{\text{Last}(g) \ge \min^+(s_{\text{repair}}, s_{\text{unread}})} \text{tokens}(g)
$$

$$
U = \begin{cases} H, & W \le 0 \lor W \ge C \\ \min\big(H,\ \max(F + 1024,\ A,\ N)\big), & 0 < W < C \end{cases}, \qquad \text{EffectiveMargin} = C - O - U
$$

- Outside repair, reserve at most one quarter of nonnegative $P-F$, rounded down, capped by `BaseGateSlack` (1,950 for compact feedback, 7,718 for detailed). Immediately after `OriginCompletionBlocked` reserve zero; later restore at most the base from room left after $F$ and required repair groups. Neither the 1,024-unit allowance nor repair can exceed $H$. If required history cannot fit, the existing overflow, failover and controlled floor-relaxation rules still apply.
- Count complete groups with `window.GroupTokens`, including the latest assistant exchange and unread results or unconsumed user inputs. Do **not** include `epochSeq - 1` in $N$: an early `note_write` may constrain the State representation, not enlarge $U$.
- $W$ is an input target, not a second physical context: subtract neither $O$ nor $G(C)$ from $W$. At 1:1 calibration with no tool surcharge, $C=1{,}000{,}000$ and $W=272{,}000$ give $A=255{,}000$; $255{,}000+7{,}718=262{,}718<272{,}000$. This is arithmetic, not a pricing guarantee.
- HostAPI 1.5–1.9: `ContextLimit = C`, `UsableLimit = ContextLimit - OutputReserve - EffectiveMargin = U`, `Used = System + State + Tools + History <= UsableLimit`. A sent view counts in History. The identities do not turn an estimate into reported usage.

#### 2. Watermark and recent history

`internal/agent/maintenance.go` → `maintenanceWatermark`, `keepRecentTokens`, `maintainWindow`; `internal/agent/compact.go` → `planSuffix`, `PlanMaintenance`. Exact model overrides provider wildcard, then `thresholdPercent` (default 85, range 10–100).

$$
M = \left\lceil \frac{U \cdot \theta}{100} \right\rceil
$$

`config.Config.Resolve` uses upstream tokens for context $C$ and output reserve $O$. An explicit `limit.output` wins. Inferred reservations start at $O_0=\min(O_{family\ or\ fallback},\max(1,\lfloor C/2\rfloor))$. Only when `limit.context` reduces a known family's native window use $O=\min(O_0,\max(1,\lfloor C/8\rfloor,L))$; otherwise $O=O_0$. Set $L=0$ except for legacy Messages budget encoding, where it is the maximum minimum for declared levels: `config.LegacyThinkingBudget` uses 1024/4096/8192 thinking tokens for low/medium/high plus 1024 output tokens. Insufficient capacity remains a refusal. An inferred reserve does not set an explicit output field on the wire.

`Calibration.SoftTrigger` affects **only when** to start voluntary maintenance. For the latest answered prompt on this route let $E$ be its local estimate and $B$ its observed input tokens. In auto mode without retry or repair, if $E>B\ge16{,}384$, use $T=\max(M,\min(\lfloor0.95U\rfloor,\lceil1.10M\rceil,\lceil ME/B\rceil))$; otherwise $T=M$. Use local tokens for $T,M,U$. Never enlarge the hard limit or the post-cut target. A forced cut does not wait for $T$.

A new run may reuse the last answered suffix on a matching route, aperture and prefix even when the live Echo has expired. It never restores Echo text or converts this hold into a permanent cut. Unread instructions and repair evidence remain mandatory. A preview, failed request or legacy record without compatible evidence cannot establish the hold.

`Config.AuxiliaryCandidates` selects a single named model or an explicitly configured trusted role, never an implicit default chain. `Engine.auxiliaryCompletion` sets one deadline $D=\min(D_{caller},t_0+L)$, with $L=10$ s for titles and $30$ s for summaries. At dispatch time $t$, `auxiliaryCall` gives each non-final candidate $\min(5\,\mathrm{s},\lfloor(D-t)/n\rfloor)$ (nanosecond resolution, $n$ candidates left including this one); the last or only candidate gets the remainder. Cancellation stops dispatch. Each request settles separately; cleanup has its own 5 s limit.

$$
K_0 = \begin{cases}
\text{cal.Limit}(K_{\text{cfg}}), & K_{\text{cfg}} \text{ explicitly configured} \\
\min\!\big(\text{cal.Limit}(200{,}000),\ \max(\text{cal.Limit}(64{,}000),\ \lfloor (M - F)/4 \rfloor)\big), & W > 0 \text{ (default adaptive keep)} \\
\text{cal.Limit}(64{,}000), & W \le 0 \text{ (default keep)}
\end{cases}
$$

The defaults above apply to resolved configuration. Raw `agent.Options` with $W=0$ and `KeepRecentTokens=0` preserve the legacy half-window fallback ($K_0=0$). Skip voluntary maintenance if disabled, below $T$, or if $F \ge M$. Otherwise use $K=K_0$ unless $K_0 \le 0 \lor K_0 \ge M - F$; then use $K = \min(\lfloor \text{Available}/2 \rfloor, \lfloor (M - F)/2 \rfloor)$. This keeps an oversized default from pinning an 8K window (F-06). The adaptive branch tests **positive** $W$, even when $W \ge C$ bypasses the aperture. Whole groups and protected floors take precedence over the target. Bare `/compact` retains its separate 30% target.

#### 3. Net savings before changing the prefix

`internal/agent/maintenance.go` → `minCutSavings`, `maintainWindow`, `commitHandoff`. `plan.before` and `plan.kept` price visible history before and after a proposed cut; previously held-out rows earn no credit. $\text{After}$ is the projected total including fixed costs and replacement overhead.

$$
\Delta_{\min}(U, F) = \min\!\big(16{,}384,\ \lceil \max(0, U - F) / 10 \rceil\big)
$$

$$
\Delta_{\text{net}} = F + \text{plan.before} - \text{After}
$$

For a held window, `forcedCut := built.Dropped > 0 && (in.Hold.Start < 0 || built.FirstSeq > in.Hold.Start)`. Merely reporting dropped groups again is not a new cut.

| Operation | Admission rule |
|---|---|
| Voluntary watermark trim, shake or handoff | Require $\Delta_{\text{net}} \ge \Delta_{\min}(U,F)$ **and** $\text{After}<M$. Rebuild to price a shake, including its stubs. `fitsView` charges optional observations to $\text{After}$ and omits a view that would breach the ceiling. |
| Voluntary automatic summary | Also require $\text{plan.before} - \text{plan.kept} \ge \max(\Delta_{\min}(U,F), 4{,}096)$ before calling a model. Charge the mandatory `handoffText` stub first, then reprice the returned text before committing; reject a replacement that fails either net test or loses another group. |
| `forcedCut` | Do not veto necessary selection with the voluntary thresholds. Ordinary fit, source, spend and repair checks remain. |
| Explicit `/compact`, source retraction, `CapacityRetry` | Independent paths; the voluntary guard cannot block them. |

For example, a floor at sequence 3 may pin over 200K units while exposing only about 2K for removal. A 16,384-unit minimum rejects that voluntary cut before any summary request.

#### 4. Tool-result room per step

`internal/agent/calibration.go` → `followupRoom`, `stepRoom`; `internal/agent/loop.go` → `Loop.Run`. Use the answered window's available history space and the follow-up allowance under the latest route calibration (falling back to available space without a budget).

$$
\text{StepRoom} = \begin{cases}
\min(\text{Window.Available},\ \text{followupRoom}), & W \le 0 \lor W \ge C \\
\min\!\big(\text{Window.Available},\ \text{followupRoom},\ \max(A - F,\ 18{,}432)\big), & 0 < W < C
\end{cases}
$$

The last term limits tool previews even when repair borrows toward $H$. Its 18,432-unit floor cannot override either tighter limit. This is the pool **before** assistant, echo and receipt costs and sharing among calls, not a guaranteed result size.

## Slice 2 — Tail Fold (Implemented / Validated)

1. **Record intent, not a second conversation.** [Format 35](../../internal/migrate/sql/0035_session_context_marks.sql) adds the `STRICT` ledger `session_context_marks`, keyed by `(session_id, revision)`. `Store.CommitToolResult` checks the `RunOwner`, expected revision and execution cause. It commits settlement, tool row, `open` or `close`, immediate `fold` or deferred `candidate`, and their `fold_source` rows together. `Store.AppendContextMarks` activates candidates under pressure. Only the terminal `Store.Update` commits automatic abandonment, atomically with `completed`. `reset` invalidates earlier marks. `Store.ContextMarks` and request admission check session and source-specific fences on every frozen dependency; [purge](../../internal/session/purge.go) removes owned marks and scrubs dependent bodies to `withdrawn` without resurrecting the original rows. `WorkingTokens` stays in Task State.
2. **Use only `probe(open|close)`.** At most one operation per assistant turn. Open freezes the goal and starts at the first row of its atomic group; close fixes the outcome (`refuted`, `abandoned`, `confirmed`) and ends at the last row *before* the close group. Do not split tool exchanges, including writes. Retire unfinished probes as abandoned at completion; never require a probe to finish a task. Resolve nested spans to disjoint coverage; do not stack overlapping replacements.
3. **Replace a contiguous interval by one anchor.** A fold covers whole groups from `From` through `Through` inclusive. Split or decline at user rows, durable notices, withheld or unread content and protected dependencies. Leave user text, notice identity/ACK boundaries and withheld tombstones intact. Never hide a receipt the current State needs: force a fresh delta or select the current State before folding a `note_write`. Keep the preceding prefix and the following rows in order. No holes, duplicate coverage, filler rows, or advancement of `FirstSeq`, `WindowStartSeq` or the repair floor by folding.
4. **Freeze evidence at close.** The anchor is at most **1 KiB** of runtime facts: interval, outcome, bounded causal witnesses (at most **8** sequence/tool/execution/evidence references plus a remaining count), file residue and unknown executions. Unknown mutations stay unknown. Do not infer authorship from disk state or fold without the required residue and source evidence. A later file change must not rewrite anchor bytes. Retraction or withholding takes precedence: suppress unsafe content, using only a body-free tombstone where needed, never model-authored prose as evidence.
5. **Preserve sequence identity.** In `internal/window`, `Entry.Through` is the inclusive end for an anchor; `Entry.Last()` otherwise returns the row's own sequence. `Result.Seqs` aligns with messages (−1 for fixed System/State slots, `From` for an anchor). Use explicit sequences for splice and notice placement, interval ends for coverage, suffix cuts and floors. Drop affected ephemeral splices and never attach an original echo to an anchor. Rebuild from raw groups and committed marks on resume; partial or interrupted transitions must not invent a closed span.
6. **Choose when to fold.** Apply the minimum net saving in group 5 after anchor cost. Refuted or abandoned probes are candidates at close; confirmed probes wait for watermark pressure. If no safe interval qualifies, leave the rows intact.

`ToolContext` keeps `probe` off catalogs with an unknown or <32,000-token tool route. `Loop.prepareProbe` enforces LIFO depth four and masked, single-line labels (≤256 UTF-8 bytes each). `Loop.freezeProbe` freezes `ResidueAtClose` against pinned HEAD using execution-edge paths, not model-proposed targets. Shell effects remain explicitly unknown. Encoding v1 stores the exact UTF-8 anchor, its SHA-256 digest and valid `witness_json` (≤4,096 bytes). `window.ApplyFolds` projects a single user-role `OriginContextView` per segment. `Result.PhysicalRange` and `IndexAfter` use physical coordinates, including inside a fold. Prefix identity covers visible certificates even at unchanged `FirstSeq`; handoffs stream the original public rows, not the anchors.

`probe` is not a workspace effect, a replay action or a reason to repeat a passed check. Its uncommitted execution still reconciles to `outcome_unknown`; atomic settlement rules out an orphan mark, so no Host disposition is needed. For other calls, `probeCertificate.bindExecutions` treats missing records as zero effect only for explicitly non-mutating `tierNone` tools. Each unrecorded `job_wait`, `work_unit_update`, `eval`, `apply_experience` or unclassified `tierNone` call adds one unknown and sets `partial=true`. A missing **required** execution still disqualifies the certificate.

At freeze, reload, Light recall and admission, check source and target refs, the probe's request and message interval (including the closing answer), and both `blob` and `headBlob` in residue, even for deletions. Include frozen input sessions. Discard unsafe pending candidates. On a raced certificate fence, `Loop.send` may rebuild **once** with a body-free replacement before transmission. A consumer fence remains terminal. Failed or timed-out abandonment evidence cannot veto an accepted answer: close without certification. When the current turn boundary has already been trimmed, `Loop.refreshMarks` cannot restore older rows without their run-only echo; with the boundary still present it can reclaim pre-turn history.

`Store.AdmitRequest` rechecks directly fenced messages and answers across the physical window even when no live fold revisions remain. Only an actual tombstone interval hides an assistant's tool arguments. A revoked closing answer lies **outside** the fold: refuse the request rather than transmit the finding. `Engine.contextPlan` also discards the previous sample's soft hold while an aperture edit is pending, pricing from `WindowStartSeq` even on repeated compactions.

### 5. Net fold savings (Implemented / Validated)

$$
\Delta_{\mathrm{fold}} = T_{\mathrm{raw}}([s_{\mathrm{from}}..s_{\mathrm{through}}]) - T_{\mathrm{anchor}} \ge \Delta_{\mathrm{fold,min}} = 8{,}192
$$

`Loop.closeProbe` sums `window.Estimate` of each canonical public message in one inclusive, disjoint segment, excluding run-local echo and pixels. Subtract `window.Estimate(contextView(anchor))`, including the role and origin. Both costs and `minFoldSavings` are local estimator units, not upstream BPE or bytes. Equality qualifies; never pool savings across a split or use `minCutSavings`. `Loop.activateConfirmed` uses the identical close-time certificate under enabled watermark pressure ($\mathrm{Used}\ge M$, including capacity overflow before a cut), before outer prefix maintenance. A confirmed candidate alone never changes the wire.

### Owner-approved fidelity exception (Implemented / Validated, Slice 2 only)

A later gate rejection may place an **already closed and folded**, authorized interval inside the required repair suffix. Keep that pre-gate fold closed only with intact coverage and the frozen causal witnesses above. The model then sees the anchor **instead of verbatim original edits**; it may need to inspect current files or retrieve authorized history. This is a representation exception, not a weaker causal floor. Derive `repairStateMachine`, `MinRequiredSeq` and mutation evidence from raw `historyGroups` for both live and resumed runs. During active repair create no fold intersecting the protected suffix at or after `MinRequiredSeq`; never hide gate feedback, unread rows or new repair progress. A failed provenance check is not an eligible exception. Existing overflow and explicit floor-relaxation rules still apply.

## Slice 3 — MoveLight (Implemented / Validated)

`Engine.prepareRun` binds `Engine.moveLight` only on explicit opt-in. `Loop.observeLight` runs on the final candidate, never in `EstimateContextWindow` or the prefix solver. With no physical eviction, active authorized fold or actually shortened receipt there is no Light splice, reader call, SQLite query or git operation. `window.Result.Shaken` records changed receipts, not all rows below `ShakeBeforeSeq`. A reset excludes the old generation. A new cut, fold, shake or change to the focused file/symbol, edit or typed task targets re-arms the reader. Ordinary step numbers, Task State version churn and repeated idle answers do not.

`Store.LightFacts` reads bounded same-session metadata: physical ranges and residue of active folds, settled file/execution records, passed checks tied to their supporting step, and authorized local cognitive nodes with evicted support. It does not read message or node prose, display thoughts or provider secrets, and does not promote records. Unavailable, failed, withheld and withdrawn support cannot supply a cue. `lightNeighborhood` follows exact path and typed support keys from visible focus to a direct hit, then at most one more hit through that first frontier. Rendered State entries cannot act as bridges. Order by fold first, matching tool next, descending `Through`, then ascending opaque ref, not by a recency score. At most 16 cues and 16 distinct files are sampled. `lightFileCut` brackets two named-file samples with workspace snapshots. `renderLight` marks changed blobs `[stale: …]`, incomplete evidence `[unknown: …]`, and never treats a pointer as proof. Drift drops the read.

The read is partial by design: at most 64 recent fold intervals (withdrawals count as barriers), 128 answered groups, 128 executions, 64 checks and 32 local nodes. An exchange is eligible only when cut, folded or all of its tool receipts were actually shortened. Reject a fold with incomplete or unsafe support. Check support follows the exact step, unit result and qualified evaluation, not equality of evaluation and transcript sequence numbers. A cognitive source pins a run: require that run's entire support, an active visible local leaf and a typed target backed by a file edge. Do not follow aliases or promote, import or infer dependencies. `v:lf:<kind>:<through>:<digest>` binds the session, reset generation and evidence; it does not encode body text.

`Store.LightFocus` restores visible targets only from successful dispatch metadata. A note needs a rendered item ref or a visible own-write receipt. A possible workspace mutation (including a pathless shell) re-arms a carried cue. Each tool receipt needs a matching successful step outcome; refused or missing siblings disqualify the exchange. For checks the unit update must introduce the decision, not copy a prior pass. `admitLight` reapplies `LightWindow` eligibility to the final cut, selected fold revisions, shortened and withheld rows. Fences cover both execution blobs and the exact `residueAtClose` versions.

For legacy sessions without a reset mark but with `context_base_version > 0`, use the newer of the retained reset floor and the window start at the beginning of the last contiguous Task State history. A pinned row before a gap does not prove continuity. This may exclude older compacted evidence rather than recall pre-reset content. Empty validity reads retain the snapshot fence; a retirement without a cursor inherits the latest **validity** cursor, never Light's.

### View quotas (Implemented / Validated, Slice 3)

$$
\text{ViewCap} = \max(1{,}536,\ \lfloor U / 50 \rfloor), \qquad \text{LightCap} = \min(2{,}048,\ \lfloor U / 100 \rfloor)
$$

For the candidate's calibrated usable input $U$ (group 1), let $V$ and $L$ sum `window.Estimate` of complete validity and Light messages respectively, including role, origin and retirement notices. These are local estimator units, **not** upstream BPE tokens. `ViewCap(U)` and `LightCap(U)` in [`validity.go`](../../internal/agent/validity.go) enforce $V+L\le\text{ViewCap}$ and $L\le\text{LightCap}$; the latter never expands the former. `Loop.observeView` reserves its retirement and claims room first, ignoring carried Light. `Loop.observeLight` reserves its own retirement and accepts only whole lines. A zero sublimit or no residual room buys no new cue. `candidateProjection.fitsView` additionally checks physical usage, `maintenance.maxAfter`, spend and unchanged reasoning allowance.

These shared admission ceilings apply when opted in. With Light off, the validity quota still limits appends only: lowering $U$ alone does not evict held observations if the request still fits.

Both owners use `OriginContextView` at `viewAnchor`, before trailing gate feedback, never the fixed State slot. Each deduplicates, seals and retires independently. `runView.forWindow` discards splices anchored inside folded groups and resets on a changed start. `Loop.admit` records each splice digest (`v:after:` or `v:light:`), its source refs including bridges, and the **minimum** observed fence cursor. `admitValidity` checks the cursor and rechecks Light dependencies in the envelope transaction. On capacity, ref/edge pressure or failed Light admission, `Loop.send` removes Light first, re-prices affected prefix-bound echoes and retries validity alone. `tryLatest` prefers a tail correction. No extra provider turn, change to physical coverage, migration or Host API change is required.

### Source boundaries for overflow locators

An overflow hint is not a Tail Fold, probe witness, or MoveLight verdict. It does not enable non-Git certification. `candidateProjection.observeHistory` uses only spare `ViewCap` after validity and Light: for calibrated local units $U$ usable input, $T$ physical input and $V$ prior view cost, room is $\min(512,\operatorname{ViewCap}(U)-V,U-T-V)$ including the wrapper. Omit below 48 or on admission, headroom or budget pressure. `v:history:S` conservatively exposes the whole hidden interval from durable start $S$ to the physical start (exclusive). Recheck sources under the admission lock; never exempt a withheld row. Include that interval in retrospective exposure and revocation. A fold change invalidates the splice; no fold prose or hidden receipt body is a locator.

## Alternatives and consequences

- Lowering catalog capacity or advancing durable floors on shrink loses the ability to expand. Keeping a physical transcript bound costs memory even with a small aperture. Repair can exceed the preferred target.
- Equal-slot placeholders waste space; re-rendering anchors changes prefix bytes. One frozen interval requires explicit sequence mapping. Automatically unfolding all old work at a delayed gate can displace the very evidence being repaired; the qualified exception loses verbatim detail instead.
- A second memory store or always-on retrieval duplicates authority and consumes budget even without eviction. Preserve [source fences](0018-request-provenance-and-fences.md), [cognitive governance](0023-unified-cognitive-lifecycle.md) and [notice delivery](0025-subagent-recovery-contract.md). Neither persisted display thoughts nor hidden reasoning, signatures, encrypted items, failed attempts or echo payloads may feed folds, Light, summaries, handoffs, replay or recovery. Eligible current-turn echo is run memory only.

## Evidence and limits

Offline regression coverage: `TestWorkingTokensProjection` (both mode budgets), `TestWorkingTokensAdaptiveRetention`, `TestEstimateContextWindowSampleGuards`, `TestVoluntaryCutPricesFinalObservation`, `TestWorkingTokensReversible` (1M → 272K → 640K → auto), `TestWorkingTokensRepairRoom` and `TestWorkingTokensEarlyNote`; [voluntary, forced and explicit maintenance](../../internal/agent/maintenance_test.go) (`TestVoluntaryCutNeedsNetHeadroom`, `TestManualMaintenanceSummaryAndFallbacks`), [8K projection](../../internal/agent/context_space_stage3_test.go) (`TestProjectCandidate8KModelClampsCompactSlackWithoutFalseOverflow`) and [observed windows](../../runtime/context_graph_test.go) (`TestContextWindowProjectionLatestAnsweredAndReset`).

[`TestValidityHeldWindowControl` and `TestValidityHeldQuotaRetiresInPlace`](../../internal/agent/validity_test.go) cover request-only splices. [`TestResponsesContextViewPreservesCurrentTurn`](../../provider/openai/responses_boundaries_test.go) distinguishes two retained encrypted items from a real turn boundary. [`TestRequestToolUseAndToolResultMerging`](../../provider/anthropic/wire_test.go) and [`TestReasoningContentEcho`](../../provider/openai/echo_test.go) cover adapter pairing.

[Fold regressions](../../internal/agent/probe_test.go) compare raw repair state with live and batched resume, including a floor inside an anchor, and check echo alignment, note visibility, withheld projection and canonical handoffs. [Certificate tests](../../internal/agent/probe_anchor_test.go) cover pinned residue and bounded witnesses. [View tests](../../internal/agent/movelight_test.go) and [SQLite replay](../../runtime/movelight_integration_test.go) cover zero-cost gating, priority, two-hop support, frozen anchors and stale files. Offline tests do **not** establish cache hits, spend reductions or repair success rates.

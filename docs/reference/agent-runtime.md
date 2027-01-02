# Agent runtime — v0.6

> **Historical v0.6 design.** The graph-promotion loop below is not the current Go request builder. For the current path and tests see the [Go runtime evidence map](../operations/go-runtime-evidence.md).

LumenCortex v0.6 is both a cognitive runtime and a standalone coding-agent harness.

## Managed Goal limits (current Go runtime)

Managed `read_skill` keeps the existing step/token check. `fitSkillResource` caps the serialized JSON at $B=16384-256=16128$ bytes, reserving 256 bytes for Loop deadline metadata. For an oversized resource, start with at most $B$ UTF-8 bytes and halve the retained prefix, backing up to a rune boundary, until the escaped JSON fits. Mark truncation; reject if even metadata alone will not fit. This is a byte bound, not BPE usage. Progress and budget notices append to the Episode transcript, never to the system or tool prefix. Cache identity is per Session; revoked sources, changed permissions and required context cuts take precedence over reuse.

`Store.ClaimGoal` applies $A=L-S-R-U$ per dimension (limit, known spent, outstanding, uncertain; disjoint). Reserve one attempt and take the lesser of available and 8 envelopes, 8 tools, 120000 active ms, respectively; clamp duration again by absolute UTC Unix deadline minus start in ms. Zero tool allowance prohibits tool calls; other exhausted dimensions prohibit starting. Native limits can narrow further. No child, auxiliary judge or dispatch inherits another allowance. `settleCampaign` counts admitted Runs, each tool admission and each envelope once; proven non-transmission releases, unknown transmission freezes. With start $s$, proven end $e$, reserved duration $Q$, charge $\max(0,\min(e-s,Q))$ ms; missing live interval freezes $Q$. Waiting does not extend the deadline. Token and cost caps are not supported here. Provider input plus output counts cache tokens once inside input; local estimates and catalog costs never replace missing upstream usage or billing.

`goalEvidence` maps the current receipt to criterion bits $W$. In `finishGoal`, new evidence means $W\setminus H\ne\emptyset$, then update the Episode high-water $H\gets H\cup W$. Reset stalls on new evidence, otherwise add one per effective unsuccessful attempt; waiting adds zero. Three stalls block. The high-water cannot replace current acceptance. See [ADR-0029](../adr/0029-managed-bots-and-continuous-goals.md).

## Sentinel limits

For an approved discovery Watch, `runtime_event` may add `intervalSeconds` and an initial `at` to read one page from that exact source and event type per slot. `maxItemsPerScan` is 1–32 (default 32); an empty or duplicate-only page starts no analysis. Unrestricted MCP or shell scans are not admissible. Review all `limits`, `episodeLimits` and `window` fields before approval. The default is a fixed lifetime budget, **not** an automatically renewed allowance.

With an explicit `window` on a Watch, `routineWindowBounds` uses UTC calendar days, weeks (Monday start) or months. `clampRoutineQuota` takes the componentwise minimum remaining across lifetime, the optional window and Episode, and the native attempt cap. `maxEpisodes` caps distinct Episodes admitted per window. `settleCampaign` attributes actual deltas to the claim window, even if completion crosses midnight. For example, 12 lifetime requests left, 2 this day and 5 this Episode permit at most 2. Window exhaustion waits for the boundary; it cannot reset a depleted lifetime budget, an exhausted Episode, a stall, a revocation or an uncertain effect.

Only private managed Runs can request a decision. `show_card` accepts one confirm or a single choice among 2–8 options, alone in a complete response. Its closed action references are `action:continue`, `action:pause`, `action:reject`; no tool or callback is authorized. `stageCard` computes expiry as the earliest of the requested TTL (60–604800 s, default 86400 s), original deadline and authority expiry. `publishCard` withholds a question with less than one second left. `withinCardLimit` checks previously published cards in the same Session:

- **Goal:** $N<8$ cards overall, $N_H<2$ cards and $R_H=0$ rejections at the current evidence high-water $H$. New evidence does not reset the eight-card Session cap.
- **Direct Turn:** $N_C<2$ cards and $R_C=0$ rejections in the current chain $C$, for both one-shot Turns and persistent chats. The chain includes only cards with `goal_id IS NULL` and `run_epoch >= root.epoch`, using the Session root pinned by `bot_turn_limits`. No root means no publication. Only explicit user input admitted after settlement starts a new chain and resets direct Turn limits, not a continuation or restart.

A third question or another after rejection in the same chain or at the same high-water blocks with `repeated_decision_request`, even with a new title. A fresh user Turn in the same chat can ask again.

`turnRemainder` subtracts answered requests and started tool results since the latest explicitly admitted user Turn, including all its continuations, from the pinned limits (at most eight each); the current configuration can only narrow them. A two-request, one-tool Turn after one card has one request and no tools left. Waiting never extends its two-minute deadline. A Goal instead keeps its Episode, absolute deadline, campaign ledger and stall count. `BeginRun` appends one runtime notice and consumes the decision in one transaction. Neither the answer nor an interrupted Run passes acceptance.

Routine approval alone leaves `approved_disabled`. One grant creates at most one campaign. The only unattended tool available for explicit approval is `show_card`; an empty list means none. Discovery requires a named runtime event source and type and deduplicates by Task or Run. `advanceRoutineTimer` uses elapsed UTC intervals of 60–31536000 s. For due time $d$, period $p$ and now $t\ge d$ in ms, keep $s=d+\lfloor(t-d)/p\rfloor p$ and advance to $s+p$. A missed 12:01 and 12:02 at 12:03:15 on a one-minute interval admits only 12:03.

At most 16 channels per Home. A send gets 10 s within a 30 s lease. `notify.NextRetry` waits $\max(\text{Retry-After},b+U[0,b/10))$ with successive bases 10 s, 1 min, 5 min, 30 min, 2 h. For example, Retry-After 30 s beats the first delay. At most six automatic attempts, seven total. No retry at expiry (24 h, shortened to a pending item's deadline; tests 10 min). History is eligible for removal seven days after expiry. Delivery is not exactly once: deduplicate by delivery ID. See [ADR-0029](../adr/0029-managed-bots-and-continuous-goals.md).

## Cross-workspace dispatch limits

`WorkspaceSpecs` keeps schemas and ordering independent of inventory. `workspaceList` accepts 1–50 items (default 20), appending entire JSON items while $\sum (|item|_{bytes}+1) \le 16384-512$, reserving space for the cursor. `WorkspaceReceipt` caps action JSON at 2048 bytes and the final list at 16384 bytes. `sentinelReceipt` also requires `window.Estimate(content) <= share` in local estimator units, not upstream BPE tokens. An oversized result is refused before committing an action. `appendDispatchNotices` appends at most eight order references within a 4096-byte tail, never to system instructions or schemas.

For each dimension, `dispatchCapacity` admits one more attempt only if $S_a<L_a$ and $Q_d\le L_d-S_d$ for requests, tools and active milliseconds (spent $S$, approved limit $L$, work-order maximum $Q$). Repeat for applicable Routine episode/window quotas; a new episode must fit the window count. The unique handoff is rechecked after Home settlement; conditional and held reservations are never both charged. `Store.ClaimDispatch` sets $D=\min(D_{goal},D_{order},D_{authority},start+Q_{ms})$ in Unix milliseconds (omit an absent authority expiry). `settleDispatchBudget` adds observed use $E_d$ once; if use or cleanup is uncertain, freeze $U_d=\max(0,Q_d-E_d)$ and block further admission, even when the arithmetic balance is zero. An unused admission with no effects spends no attempt. OMP requires explicit external fallback: zero request/tool limits are not measurements or an upstream cost cap.

`CaptureDispatchBaseline` and `MeasureDispatchChanges` compare HEAD, index and disk (including ignored paths). For each distinct changed path $p\in P$, $s_p$ is the maximum old plus new image size over changed layers (absent = 0). File count $|P|$, change bytes $\sum s_p$ and framed patch bytes $\sum (17+|p|_{bytes}+s_p)$ must each fit their limit. The frame has two 64-bit lengths and a NUL-terminated path; this is not textual diff size. Every path must match an approved path or descendant. A changed HEAD, incomplete witness or exceeded limit cannot pass. Post-run accounting is not sandboxing.

**Implemented: Slice A (0051, Host 1.21).** [ADR-0030 §2.1](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) separates physical accounting from delivery. `repository.MeasureDispatchWitness` classifies changes against the approved base $H_0$ and the final checkout. `repository.SealCandidateTree` uses an isolated index to construct commit $C$ and requires exact equality of literal paths, modes and blob IDs, including deletions:

$$
T=\operatorname{Tree}(C),\qquad \Delta(H_0,T)=\Delta_{\mathrm{deliverable}}.
$$

`evaluator.CandidateVerification.VerifyCandidate` runs each check against a private, read-only Git subject with pinned dependencies and its own scratch space. Before approval, `Engine.DetermineBaselineAcceptance` runs only the business checks on $H_0$ without a Worker or verification charge. The result never rejects a dispatch. After approval, only Guards run at preflight; red Guards or unavailable isolation stop execution. All Guards must also pass on $C$. For a Goal to complete, nonempty terminal Acceptance must pass in full and `dispatch.Candidate.AcceptsGoal` must see a matching `not_green` baseline or explicit `allowPrePassingAcceptance`. An order with no Acceptance checks can pin $C$ without a business certificate.

`session.Store.ClaimDispatch` and `settleDispatchBudget` use frozen `bot_dispatch_reservations`, keyed by dispatch and Episode. Worker `maxWallMs` starts at `BeginRun` and includes cleanup. Guard preflight and final verification share `limits.verifyMs` (1–86,400,000 ms for checks, zero without checks); in-run feedback uses Worker time. Verification does not consume campaign active time.

$$
V_0=\mathrm{verifyMs},\quad b_i=\min(V_i,D-t_i)>0,\qquad
V_{i+1}=V_i-b_i+\begin{cases} b_i-\min(b_i,\max(0,e_i)) & \text{closed}\\ 0 & \text{unknown}\end{cases}.
$$

`session.Store.ReserveVerification` reads remaining $V_i$ and UTC start $t_i$ inside the write transaction. $D$ is the earliest order, Goal or execution-grant deadline (UTC milliseconds). No positive interval means `verify_timeout` before launch. The transaction debits $b_i$ in `dispatch_tickets.verify_remaining_ms` and records `verify_step`. `session.Store.CloseVerification` measures $e_i$ in monotonic milliseconds. Only the issuing Store can close the same debit once. Reopening seals an abandoned interval as `unknown` without refund; a live Run keeps its reservation. Terminal `verify_timeout` and Worker `budget_deadline` are distinct; neither issues a certificate.

**Implemented: Slice B (0052, Host 1.22).** A delivery Goal waits at `paused / waiting_publish` without a model turn. `bot.dispatch.merge` signs a separate decision. `session.Store.MergeCommand` writes `manual_approval_id = operation_id` and the decision together. The publication deadline (Unix milliseconds) is $D_p=\min(D_{goal},D_{approval},D_{authority})$; an absent parent deadline is $+\infty$. The spent Worker clock is not an input. Explicit withdrawal stops unissued work.

`runtime.Engine.VerifyAndPublishDeliveryRef` takes the physical ref lease. For $H_k=H_0$ and a valid single-parent candidate, `repository.DeliveryLease.Synthesize` returns $H_{int}=C$. Proof reuse requires the exact OID, tree, approvals, checks and policy. Otherwise verify again; for a moved base verify the synthesized commit with ordered parents $(H_k,C)$. Reuse costs zero; `session.Store.ReserveMergeVerification` pre-debits $b=\min(V,D_p-t)$ ms only if $b>0$. `CloseMergeVerification` refunds only unused time from the live interval under its fence; a crash refunds zero. `IssueMerge` commits `issuing` before ref CAS. `FinishMerge` records the observation; only an applied result with valid Acceptance can complete the Goal. Unproven history stays `outcome_unknown`, not a retry or synthetic cancellation.

`runtime.Engine.VerifyAndApply` separately records branch, HEAD, index tree and disk evidence in `host_command_receipts`. For $U=\{\text{issuing},\text{partial},\text{outcome_unknown}\}$, `apply_state` in $U$ forbids generic ACK, recycling and downgrade. A partial checkout is never automatically repaired.

**Implemented: Slice C (0053, Host 1.23).** `session.Store.EnvelopeCommand` rotates at most one active envelope per Goal. `session.verifyDerivedOrderAgainstEnvelope` binds the actual issuer, authorization generation, workspace incarnation, scope, approved checks and expiry. The first control turn can derive an order with no order preloaded. An eligible last candidate can publish without a further model request; exactly one manual approval or active envelope must authorize issuance.

`session.AvailableBudget` and `dispatchCapacity` check every applicable limit. On handoff the attempt is charged once, and promotion excludes only the conditional row it replaces. `dispatchAccount.withEvidence`, `settleDispatchBudget` and `session.Store.ReconcileFrozenDispatch` use the original reservation and UTC window:

$$
A_{x,d}^{\neg B}=L_{x,d}-S_{x,d}-U_{x,d}-R_{x,d}^{\neg B},\qquad
\sum_{j\in B\cap x}Q_{j,d}\le A_{x,d}^{\neg B}.
$$

$$
E_{ms}=\min(Q_{ms},\max(0,observed\_wall\_ms)),\quad U'_d=(1-u)(Q_d-E_d),\quad
(\Delta S_d,\Delta U_d)=(E_d-S_d,U'_d-U_d),\quad W(DeliveryOID,ContractRev,ApprovalEpoch)=2^K-1.
$$

For scope $x$ and dimension $d$ (counts or milliseconds), deduct settled, unknown and live reservations including control turns, excluding only the exact replaced members of $B$. Settlement uses this row's prior contribution only. $u$ means known usage; zero start sets $E=0,u=1$. Clamp only billed time and isolate unconfirmed cleanup separately. Completion requires all $1..62$ current criteria, no live writer, pending publication or unresolved effects; never accumulate passes across commits.

For $L=10,S=2,U=0,R=6$, 2 remain, not 8. A known bill with unconfirmed effects freezes the row, not unused quota; unknown usage retains $Q-E$ even after cleanup. Counts over the cap are protocol faults. For nonnegative elapsed time, `overrun_ms` is the excess over billed time. `session.ReduceGoal` separates `waiting_dispatch`, `waiting_publish` and `waiting_reconcile` (stored as paused without a due time). Only a current, complete acceptance bitmap can close the Goal. `session.Store.UpdateGoalBudgetV2` checks old caps, revisions and the exhaustion reason; it preserves the signed digest and does not invent an Episode for an idle watch.

The Target distinguishes executor exit from checkout cleanup. Cancellation alone proves neither. `session.Store.ResolveDispatchHold` fences the old owner and settles a local command; only proven non-start permits a missing zero-use cancellation receipt. `report_contract_drift` stops a managed worker without certifying its output. `runtime.RunSupervisor.RespawnDriftedTask` reuses the parent work unit; a second drifting revision needs human review.

**Implemented: Slice D (0054, Host 1.24).** `session.startGroup` admits 1–8 distinct slots from one Goal, Episode, Target and base. Count members, not the largest ordinal. `session.settleStagedDispatch` checks the entire original call, even when its ID contains `#`. `session.revalidateGroup` uses `session.AvailableBudget` at promotion. For each dimension (counts or milliseconds):

$$
Q_{B,d}=\sum_{i\in B}Q_{i,d}\le L_d-S_d-U_d-R_{\neg B,d}.
$$

Exclude only the original conditional rows being replaced. Failure releases the whole staged group; after promotion, settle each slot once. `session.Store.ClaimMerge` serializes each delivery ref by eligible enqueue time, ordinal and insertion order. An unresolved issue fences the ref. Never rewind an applied sibling to compensate for a conflict.

`session.appendDispatchNotices` takes the longest contiguous prefix fitting 4,096 bytes, up to the claim snapshot. `session.consumeDispatchPage` advances only on safe settlement of a main request carrying that page: $C_{old}\le D\le O\le R$, $C_{new}=D$ on proof, otherwise $C_{new}=C_{old}$ (`consumed_seq`, `delivered_seq`, `observed_seq`, `result_seq`, in episode sequence numbers). `session.projectBatches` counts stalls once per closed decision, not per worker or wake. A scheduler revision is not an authority epoch.

**Implemented: Slice E (0055, Host 1.25).** `checkSeatCapacity` evaluates lifetime limits against the reservation ledger (zero means unlimited). One seat holds at most one live dispatch across Goals. `dispatchCognitionTools` intersects the project switch with the order mask; there is no implicit recall. Until the reviewer submits a complete verdict, only parent messages are visible. `SendWorkerFact` admits up to four calls per sender and Run, at most eight recipients each, after coalescing queued revisions. It leaves 32 of 1,000 root rows for direct traffic. `applyWorkerMessages` bounds the fact suffix by 1,024 local units and remaining view capacity. Only selected sequence numbers are acknowledged.

`suggestSlots` / `slotHint` use up to 31 recent applied publications for the same Goal with positive measured durations. For worker active time $T_w$ and serial verification debit $C_m$ (medians in milliseconds), the suggestion is $\min(8,\max(1,\lfloor T_w/C_m\rfloor))$; absent samples or $C_m\le0$ give 1. Reused certificates provide no timing sample. This is not a grant. `SendWorkerFact` requires $N_{root}+N_{new}-N_{coalesced}\le 1000-32$ rows; `applyWorkerMessages` uses $\min(1024,\mathrm{ViewCap}-V_{used})$ local units per step, including a second drain after a pause. `llm.complete` reports page units separately from measured usage and known cache reads.

With a trusted `@vision` role and no direct image route, `prepareVision` checks the group before the first send:

$$
N_{req}=1+n,\quad 0\le n\le4,\qquad N_{req}\le R_{req}^{free}.
$$

`AdmitRequest` first checks available request count $R_{req}^{free}$ for the current Run and lease. $n$ counts images requiring fallback, plus one `PurposeMain`; direct multimodal or no image gives $n=0$. Reject an unaffordable group before sending any image. Account serially without double reservation; stop on uncertainty. Freeze `session_messages.tool_image_digests` with the tool message; pixels stay in Run memory. Main records `att:` for direct images and `caption:` for descriptions actually sent. `SettleVisionCaption` uses `artifacts.kind='vision_caption'` and attachment origins. `rawSourcesFenced` and fold readers check transitive withdrawal. `window.Estimate(visionReq.Messages)` is in local units, not billed tokens.

## ACP over stdio

Launch `lcx acp` as an external agent, with one JSON-RPC 2.0 object per line on stdin/stdout (64 MiB input frame limit). Diagnostics go to stderr. `initialize` negotiates Agent Client Protocol v1. `lcx --version` and `lcx -v` print one line with the product version and available Git metadata. Use `lcx version --json` for the full revision, timestamp, dirty flag, Go toolchain, platform and executable path. Neither ACP nor these probes opens a workspace based on the launch directory.

- Supply an absolute `cwd` and `mcpServers` (normally `[]`). `session/new` reads the effective model catalog and reserves an ID in memory. The first `session/prompt` opens the workspace and commits the first input once. Closing a probe creates no database. `session/list` with `cwd` opens that store; without it, listing covers only stores already open in this process. Follow `nextCursor` with `cursor` for subsequent pages.
- `session/load` replays visible messages and tool calls/results before replying. It skips withheld rows and internal instructions; it never recovers hidden reasoning. `session/resume` binds without replay. Each binding announces commands immediately after the response. `session/close` cancels the active turn and drops the binding, not the saved transcript. EOF, SIGINT and SIGTERM cancel runs and close engines.
- Reloading or resuming a still-bound session keeps valid model, effort, tier and debug choices. A removed model or a withdrawn grant is not restored from stale settings. Use `/debug` after enabling debugging in trusted configuration; restarting the ACP process is not required.
- **The default is `full`**, including command execution. Set `LCX_ACP_DEFAULT_MODE=workspace` for workspace edits with command approval, or `read-only` for exploration. An eligible workspace-mode command requires `session/request_permission`: allow this call, allow commands for this binding, or deny. Denial returns a failed tool result so the model can continue. Cancellation abandons the prompt and ignores late replies. A role ceiling still applies; this is not a generic MCP or debugger grant.
- Change `mode`, `model`, `thought_level` or `service_tier` between turns. A manual model pick disables cross-model failover; [role chains](go-provider.md#role-chains-and-fast-mode) keep a serving alternate for the rest of a tool turn.
- `/fast [on|off|flex|default|status]` controls the service tier for this binding. `/debug [on|off|status]` reports adapter availability and controls the session grant. Turning it off revokes live debugging; a draft first receives its grant on the next model turn. `/review` uses bounded, protected Git status and patches, including untracked file names, to request a severity-ordered report. It restricts that turn to read/search tools without changing the ordinary session mode.
- During SSE, `agent_message_chunk` updates share a `messageId` per attempt. Committed rows supply only any missing suffix. A discarded attempt is marked with `_meta["lumencortex/streamReset"] = true` and the replacement has a new ID. `agent_thought_chunk` carries display text. `reasoning.persist` defaults to `true`: the accepted attempt’s visible thought text can be shown in history. Hidden reasoning, encrypted items and signatures are never saved. Disable persistence and streaming separately when required.
- `mcpServers` **supplements** global and trusted workspace `mcp.yaml` tools. `full` starts validated client servers without prompting; `workspace` asks via `session/request_permission` for one turn or the current binding. Declining skips that server without hiding configured tools. Enabled and quarantined server IDs stay reserved. See [MCP configuration](plugins-mcp-templates.md#mcpjson-fields).
- `session/new`, `session/load` and `session/resume` advertise enabled, eligible skills after the built-in commands. Disabling `read_skill` in the workspace tool policy hides skill commands and stops slash expansion. The menu refreshes on prompts and picker changes when eligibility or descriptions change. Global precedence: `<globalDir>/skills`, `~/.agents/skills`, then `skills.roots` in order (absolute paths or `~/`, global only, read-only). Trusted `.lumencortex/skills` then `.agents/skills` override globals. `skills.disabled` from either scope excludes IDs from prompts, commands and reads. Remove the ID from `skills.disabled` before enabling it in Desktop. A rejected enable does not change the saved toggle. Limit: 512 per root.
- Start a prompt with `/<skill-id> [instructions]` to ask the model to call `read_skill` first. This is a normal turn, including any attached images, not a permission grant. `/fast`, `/debug`, `/review`, `/compact` and `/space` remain reserved. Unknown names and existing absolute paths remain ordinary input.
- Prompts accept text, resource links (labels, not downloads), embedded text and [images](go-provider.md#image-input) as `image` (`data`, `mimeType`) or `resource` (`uri`, `blob`, `mimeType`). Standard `initialize` precedes `cwd`, so `image` is advertised only for a visible tool-capable image model in the global catalog. The actual session route is checked per request. History shows attachment labels rather than replaying base64.
- One prompt runs per session. `session/update` carries assistant text, tool progress, bounded and redacted tool results, and per-request `used` input tokens against model context `size`. Send `session/cancel` as a notification; the original prompt returns `cancelled` after cleanup. Normal completion returns `end_turn`, output truncation `max_tokens`, and a step or request limit `max_turn_requests`.

- `session/prompt` returns `usage` for this turn when metered, including partial usage on cancellation. `inputTokens` includes cached input. `cachedReadTokens`, `cachedWriteTokens` and `thoughtTokens` are breakdowns, not additions. Missing means unknown; a reported zero is preserved. `usage_update.cost` is a cumulative USD **catalog estimate**, not a bill. It is omitted if a request or an earlier session balance cannot be priced reliably.
- `/compact` keeps the original deterministic, no-model cut to about 30% of usable input. `/compact [shake|summary|remote|trim] [focus]` chooses a strategy. Whole tool exchanges, unread messages and repair evidence take precedence. The gauge shows estimates; scrollback, Task State and validity evidence are not erased.
- `/space` or `/space status` shows the session's desired working size (including pending changes) and durable history limits. Set a decimal token target of at least 8,000, e.g. `/space 272k`, `/space 320k`, `/space 640k`, `/space 1m` or `/space 272000`. `/space auto` and `/space reset` clear the target (0), not the context. This is a local control, not a model turn. A draft keeps the setting in memory until its first run. For a stored session, `Engine.ContextSpace` reads policy and `Engine.SetContextSpace` queues updates in `task_state_inbox` for the next step boundary or `Start`. It does not replace or interrupt an active prompt or resize an in-flight request.

Window estimates charge more for dense, unbroken ASCII such as Base64. For each model route in a session, the latest measured input / local whole-prompt estimate can tighten the usable budget (up to 2.5×). This survives restarts. A held suffix can stay in place across steps; the maintenance and hard capacity rules below determine cuts. This is predictive: a new tokenizer or a change of content can still surprise the estimator.

Switching models refreshes the model, supported reasoning levels and the context gauge together. Image routing also respects a manually locked reasoning level. A real prompt publishes `session_info_update` with the visible title and last activity time; local commands do not create a conversation. Authentication, rate limits, upstream unavailability, configuration errors and context limits have distinct diagnostics without quoting gateway bodies.

The [cache policy](go-provider.md#prompt-caching-and-session-affinity) follows the selected route. A cache retry has a separate request envelope, not another agent step. Sessions reuse a stable non-identifying key; an operator can override either header. The usage gauge is per window, `session/prompt.usage` is per turn, and catalog cost is cumulative when known. Switching to another model never forwards earlier reasoning, even if both providers use the same upstream model name. Runtime notices alone do not end an in-progress tool turn.

A warm follow-up keeps the Task State block and previous updates byte for byte. `session.contextCacheWarm` checks the last possibly sent main request at Start. It must be answered, measured, cache-enabled and have complete lineage. The local rule is `0 ≤ Start − updated_at < T`, with `T = 300 s` for automatic (empty TTL) or `5m`, `3600 s` for `1h` and `86400 s` for `24h`. This predicts reuse, not a provider hit. Recovery, reset, compaction and changed constraint decisions start fresh.

`run.preferNewHead` prefers the current block on a different effective route, disabled caching, or `D ≥ max(2048, floor(U / 8))`. `D` sums `window.Estimate` for admitted live updates and the candidate’s pending update, if any, counting each once; `U` is the candidate's `UsableInput`, both in local estimator units, not upstream BPE tokens. If the current block overflows, an intact old projection can still fit. `candidateProjection.mandatoryLineage` counts the mandatory refs `R` for both blocks, receipt notes and notices. At `R ≥ MaxEnvelopeRefs − 8 = 120`, `Loop.send` reprices the inherited projection with the current block before optional views, spend checks and effort planning. A missing dependency also requires the current block. The accepted answer and new baseline commit together, even if the shorter projection brings old rows back into view. Previews, rejected requests and failed answer saves cannot advance it.

`projectCandidateForSend` combines the progress floor `P` with `run.unseenInput`: `F = min(P, Q, T, I, S)`. `Q` is the latest unanswered prompt, `T` the assistant that issued the unread tool group, `I` the first unanswered user image and `S` the first unread steer. These are zero-based physical row numbers. Ignore absent (−1) terms; the empty minimum is −1. Even if notices displaced the tool bodies from memory, a retry must start at or before `F` or report overflow. A new steer can supersede a read, but `projectCandidate` still protects a live image receipt’s text when dropping pixels. A completion-gate refusal is itself a step, so repair may keep it without the rejected proposal.

Only in R2/R3, if `P = repair.BlockSeq`, `projectCandidateForSend` pins the refusal in `State` instead of sending it twice. Recompute `F` with `P = afterBlock[0].Seq` (the first retained row after the refusal). This needs a nonempty suffix and never relaxes `Q`, `T`, `I` or `S`. `candidatePrices.projectRows` rejects a projection that strips all correction text from a nonempty refusal.

`newestGroupSeq` looks past runtime notices, updates and model-switch markers to the start of the last real group. `Loop.send` keeps that group through retries and failover until an answer or new external input. A window that fits only the notices and not the unread tool exchange overflows. `Store.AdmitRequest` appends only the needed rows, update first, in the request transaction. A rejected projection leaves no row and no retirement marker. A provider failure after admission does not erase that request’s history.

### Context maintenance and titles

The [YAML example](../configuration-example.md) sets the global defaults. Trusted projects may override `compaction`, `title`, `reasoning.persist` and the storage mode. Model-assisted operations may use paid requests. A hard request, token or cost ceiling prevents these auxiliary sends.

ACP includes metered summaries and titles in the next cumulative `usage_update.cost`. These separate requests do not change the main turn's token counts or its context calibration. When delivery or pricing is uncertain the cumulative cost is omitted.

- `compaction.enabled` defaults to true. The watermark uses calibrated usable input. `modelThresholds` and `keepRecentTokens` control when to act and how much recent history to target (equations below). The hard context limit still applies when disabled.
- `methodOrder` defaults to `shake`, `remote`, `summary`, `trim`. Routes with `promptCache` enabled skip shake by default to avoid rewriting the cached prefix. An explicit order or manual shake still applies. No current transport advertises lossless remote compaction, so remote is skipped without a request. Summary asks `compaction.model` (default `@smol`) for goals, decisions, changes and pending work. `/compact summary API compatibility` focuses that handoff. A handoff is not verification evidence. Trim needs no model. Reset discards both the handoff and the projection boundary.
- An explicit method that cannot make progress leaves the window unchanged. Only automatic maintenance falls through to another configured strategy. Committed shake boundaries survive the next turn. Summaries use a bounded sample of the original authorized messages, arguments and receipts, not the shortened display. A hard request, token or cost limit disables auxiliary summarization.
- `title.enabled` defaults to true. Title generation after the first interactive turn does not hold up the answer or overwrite a manual name. Select `title.model` (default `@smol`) and `title.icons` (`none` or `emoji`). With no configured lightweight role, use a cleaned first line. The session list receives `session_info_update` when a title is set.
- If the first turn was interrupted, the next completed turn can still supply the title. Sensitive text is omitted, not saved as a redaction marker. Titles and summaries honor the auxiliary candidate's effort; untrusted projects cannot redirect these calls.
- `reasoning.persist: false` stops new history display writes; it is not a purge. The independent `features.reasoningStream` flag controls live ACP delivery. Past display text is never sent to a model, even during summary, resume or delegation.
- Host API 1.9 adds optional `displayThought` to `session.messageViews`. Desktop displays it separately from the answer. Earlier versions omit it. The per-answer storage cap is 64 KiB; typed Host views omit a display block over 16 KiB. Withheld messages never carry one.
- Host API 1.11 adds the stream `session.reply.watch`: the answer a running session is writing, before it is stored. Each item is new text, a withdrawal (a failed, cancelled or retried attempt) or the transcript row the answer became. Desktop shows it in the thread and reads the stored row when it ends. The live copy is bounded, lives in memory only for the length of the run, and never becomes an event, a transcript row or model input. It carries live reasoning only when `features.reasoningStream` is on, and only the name and size of a tool call being written. It needs its own capability, `sessions.reply.watch.v1`. Older clients and servers keep showing answers when they are stored.
- Desktop groups tool-only assistant steps with their receipts. A result marked `detail_required` identifies the call without disclosing its body. A size omission and a withheld message are distinct states.

### Working space and candidate budgets

[ADR-0027](../adr/0027-anchorfold-light-context-architecture.md) defines the decision. This section describes the active Go path. Both live and retired validity observations use `OriginContextView`: they are request-only, do not end current-turn echo or acknowledge notices, and precede a trailing gate correction.

A change to `WorkingTokens` invalidates soft `windowStarts`. The run retains transcript bodies against physical `l.maxContext()`, not $W$. A binding soft aperture selects a reversible `window.Hold` suffix and can trim that selection automatically under pressure, without a new durable shake or automatic handoff. Changing the aperture does not advance `WindowStartSeq` or `ShakeBeforeSeq`. Expansion can bring `FirstSeq` back to 0 only if that history is still available, authorized and fits. It cannot undo a prior durable cut or recover original receipts behind an existing shake. Explicit `/compact` is a separate maintenance operation.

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

For the stored BPE count $w$, `taskstate.Decode` and `workingAperture` use $W=w$ if $w\ge8{,}000$ (`taskstate.MinWorkingTokens`), otherwise $W=0$ (auto). ACP rejects undersized numeric targets and sends each `/space` reply with a distinct control `messageId`. `Engine.contextPlan` uses the latest pending target or reset for estimates **and** explicit `/compact`. An actual compaction saves the effective target under the run lock without consuming inbox edits or notifications. A no-op leaves the change queued without a new version or compaction event.

`PlanMaintenance` has no capacity retry: use $H_{\rm plan}=P-S_{\rm eff}(P,F,\dots)$ for $H$ below, in local units. `EffectiveGateSlack` applies to every method, including auto with no soft target. Bare `/compact` targets $\max(0,\lfloor3U/10\rfloor-F)$ local history units before group and floor constraints; an estimate can choose a different cut.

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
- HostAPI 1.5–1.11: `ContextLimit = C`, `UsableLimit = ContextLimit - OutputReserve - EffectiveMargin = U`, `Used = System + State + Tools + History <= UsableLimit`. A sent view counts in History. The identities do not turn an estimate into reported usage.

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

Offline regression coverage: `TestWorkingTokensProjection` (both mode budgets), `TestWorkingTokensAdaptiveRetention`, `TestEstimateContextWindowSampleGuards`, `TestVoluntaryCutPricesFinalObservation`, `TestWorkingTokensReversible` (1M → 272K → 640K → auto), `TestWorkingTokensRepairRoom` and `TestWorkingTokensEarlyNote`; [voluntary, forced and explicit maintenance](../../internal/agent/maintenance_test.go) (`TestVoluntaryCutNeedsNetHeadroom`, `TestManualMaintenanceSummaryAndFallbacks`), [8K projection](../../internal/agent/context_space_stage3_test.go) (`TestProjectCandidate8KModelClampsCompactSlackWithoutFalseOverflow`) and [observed windows](../../runtime/context_graph_test.go) (`TestContextWindowProjectionLatestAnsweredAndReset`).

**Physical overflow, not a `/space` cut.** `run.projectMaintenance` first prices the ordinary atomic suffix. With maintenance enabled and $W=0$ or $W\ge C$ (working and physical limits in upstream tokens), a forced advance beyond the previous answer may shorten already observed tool receipts in the excluded prefix. The current candidate must have seen those receipts; never cross unread results, unanswered images, state deltas or an active repair floor. `window.ShakeRange` changes only the candidate copy. For $A$ available history, $U$ usable input and $T$ the repriced input (all calibrated local estimator units), require strictly more complete groups and $T\le U-\lceil A/4\rceil$, including optional views on adoption. Do not increase input under a token or cost ceiling. A held projection reuses the same bytes without charging this headroom again. A smaller candidate cannot advance durable maintenance.

`candidateProjection.observeHistory` may append typed locators from `[WindowStartSeq, firstSeq)` after validity and Light. With $V$ already spent on views, the allowance is $\min(512,\operatorname{ViewCap}(U)-V,U-T-V)$ local units, including the wrapper; below 48 or on any failed `fitsView`/source check omit the hint, never another group. No hidden reasoning, command arguments, output bodies, or replayable summary. Only an accepted answer carries the splice forward. Neither operation changes raw rows, `WindowStartSeq`, `ShakeBeforeSeq`, check/workflow evidence or the repair ledger. `projection.overflow` distinguishes a fresh cut from a held projection and reports eligibility, application, extra groups, handoff suppression and the actual hint sent.

### Probe and frozen Tail Fold

`probe` marks an investigation, not a task or a verification verdict. It is offered only when all tool routes have a known physical context of at least 32,000 tokens and policy permits it. `/space` does not change the catalog. Use `{"action":"open","goal":"check the parser"}` and later `{"action":"close","outcome":"refuted","finding":"the input already parsed"}`. `goal` is required on open, `finding` optional on close; both are secret-masked single lines of at most 256 UTF-8 bytes. The stack holds four probes. A second call in one assistant step gets a tool error. Successful completion abandons any open probes without creating work obligations.

`Loop.closeProbe` starts at the open assistant and stops **before** the close assistant, including none of its sibling calls. Each contiguous segment of complete, settled assistant/tool groups is priced independently. User inputs, steering, imports, resumes, notices, state deltas, deliveries, gate feedback, pending images, unread or unsettled work and nested certificates cannot be crossed. If authorization, execution identity or file residue is missing, keep the raw rows.

$$
\Delta_{\mathrm{fold}} = T_{\mathrm{raw}}([s_{\mathrm{from}}..s_{\mathrm{through}}]) - T_{\mathrm{anchor}} \ge 8{,}192
$$

Both terms use local `window.Estimate` units: sum the public physical messages (inclusive, without run-only echo or pixels), then subtract the **whole** `OriginContextView` anchor message. Equality qualifies. `refuted` and `abandoned` fold at close. `confirmed` stays raw until `Loop.activateConfirmed` sees enabled watermark pressure ($\mathrm{Used}\ge M$ or a capacity cut), before head maintenance. This is independent of the voluntary prefix guard.

`Loop.freezeProbe` freezes at most 1,024 UTF-8 bytes: range, group count, outcome, model labels, path/blob residue against HEAD, partial or unknown shell effects, up to eight sequence/tool/execution/evidence witnesses and overflow/unknown counts. Later edits do not rewrite it. `session_context_marks` stores the certificate, not a replacement transcript. Withholding any covered row or revoking a source replaces the entire anchor with a content-free marker. A fold does not advance the durable floor. It drops interior observations and echo, keeps notice ACKs on physical rows and refreshes State when hidden note receipts matter. Resume and active repair use raw execution history for causal floors, but charge an authorized pre-gate fold only once. No new fold may intersect the active suffix from `MinRequiredSeq` onward. Inspect current files when verbatim edits matter; an anchor is not verification.

The close transaction checks queued and running jobs across the entire session, including a prior run suspended at a workflow gate. Automatic abandonment commits with `completed`, never ahead of it. Resume validates every original sequence and assistant/result pair inside each interval before admitting its anchor. Reclaimed rows retain only updates belonging to the active baseline. When a fold hides a required receipt, a new update expresses the governed state, not the hidden tool output.

An interrupted `probe` may have `outcome_unknown`, but cannot have committed a mark without its result. It needs no workspace disposition, does not invalidate checks and is not an Experience action. `probeCertificate.bindExecutions` requires admission records where mandated. Among tools allowed to omit them, only explicitly non-mutating calls count as zero effect. Each missing `job_wait`, `work_unit_update`, `eval`, `apply_experience` or unclassified call adds one unknown and sets `partial=true`.

Fences cover both ends of provenance edges, requests and messages from open through the closing answer, and residue `blob` **and** `headBlob`, including deleted files. `Loop.activateConfirmed` skips revoked candidates. On a stale fold at admission, `Loop.send` reloads marks and rebuilds once with a body-free marker; a consumer fence still stops the run. An accepted answer survives abandonment timeout or loss of certification. A fold may reclaim pre-turn history only if the live turn's echo boundary is still available; it cannot restore a trimmed assistant's replay payload from disk.

On retry and Resume, `Store.AdmitRequest` checks direct message and request fences even without live anchors. A revoked closing answer outside the tombstone blocks transmission: masking text alone leaves tool arguments visible. While `/space` is pending, `Engine.contextPlan` discards the old sampled hold and prices from `WindowStartSeq`, including on repeated `/compact` calls.

### MoveLight: pointers to evicted evidence

For old sessions with `context_base_version > 0` but no reset mark, the later of a retained reset floor and the oldest window start in the last contiguous Task State history bounds recall. This can exclude compacted evidence across a history gap. Empty validity observations keep their snapshot cursor; a cursorless retirement inherits the last validity cursor, not a trailing Light cursor.

`features.moveLight` is **off by default**, pending controlled benchmarks. When enabled, `Loop.observeLight` runs only at final dispatch after `Loop.observeView`, never for `EstimateContextWindow`. A window with no cut, eligible fold or actually shortened receipt has zero Light messages, tokens, reader calls, SQLite queries and git work. Cuts, new folds, changed shake coverage and meaningful tool or task focus changes trigger a read; repeated idle steps do not. Shaking does not hide a short receipt that stayed intact. A reset excludes the prior generation.

`Engine.moveLight` uses `Store.LightFacts` to locate same-session folds, completed executions and file edges, supported checks and authorized cognitive nodes. `lightNeighborhood` starts at the visible file, symbol, unit, note or claim targets. A direct fact can link one further fact through an exact file or typed support key; a tool name alone cannot create an edge. It prefers folds, then matching tools, newer physical ends and finally stable refs. At most 16 pointers and 16 distinct files qualify. `lightFileCut` samples the named blobs twice between workspace snapshots. `renderLight` labels modified files `[stale: …]` and incomplete evidence `[unknown: …]`; these pointers are not proof. No cross-session body, display thought or Echo is read for Light. No view is stored as a message or promoted into memory.

$$
\text{ViewCap} = \max(1{,}536,\ \lfloor U / 50 \rfloor), \qquad \text{LightCap} = \min(2{,}048,\ \lfloor U / 100 \rfloor)
$$

$U$ is the candidate's calibrated usable input above. Let $V$ and $L$ be the validity and Light costs from `window.Estimate`, counting role, origin and retirement messages. All three are local estimator units, not upstream BPE tokens. `ViewCap(U)` bounds $V+L$; `LightCap(U)` bounds $L$ **within** that total. Each owner reserves retirement room and deduplicates against its own last splice. `observeLight` adds at most one complete `OriginContextView` before trailing gate feedback; no sublimit or residual room means no new pointer. `fitsView` also checks usable room, `maintenance.maxAfter`, spend and reasoning headroom. On pressure, excess refs or a failed Light admission, `Loop.send` removes Light first, rechecks bound Echo and tries validity alone. Neither changes the fixed State message or acknowledges notices. `admitValidity` verifies the oldest fence cursor and all cited sources, including two-hop bridges, before dispatch.

With Light off, the validity quota continues to bound appends only, not an otherwise admissible held prefix. When enabled, possible workspace changes (including shell commands) recheck carried cues. Cold starts use successful dispatch metadata; only rendered or receipted notes seed focus.

The read page is bounded to 64 fold intervals (including withdrawal barriers), 128 answered groups, 128 executions, 64 checks and 32 local nodes. Each tool receipt needs a successful outcome; a shaken group needs every receipt shortened. A check belongs to the step that introduced the qualified pass, not a later summary edit. A local node needs its entire source run evicted and a matching recorded file target. Admission rechecks actual eviction, withheld rows and fences on both execution and fold-close file versions.

### Daily features

In global or trusted workspace `lumencortex.yaml`, use `features` to change defaults. Disabled tool families are removed before the model sees the schema. These switches do not override host authority or session policy.

| Key | Default and scope |
| --- | --- |
| `lsp`, `workUnits`, `notebooks` | LSP and work units default on; existing work retains workflow tools. Notebooks default to `auto`; `true` exposes direct tools, `false` also hides the index. |
| `dap` | `off`; trusted workspaces can use `on-demand`, `auto` or `always`. [Adapter commands](dap-debugger.md) are global-only. |
| `subagents` | On in ACP, off for one-shot `agent`/`resume`; `LCX_SUBAGENTS=0` or `1` overrides the CLI setting. Configure delegation roles in `agents`. Child budgets are separate. |
| `cognition` | ACP follows the stored posture, `agent`/`resume` enable by default. Enabling is durable. `false` cannot undo an enabled database. Enabling permits explicit reads; starting or preparing a run does not search, revalidate or insert knowledge locators into its first request. |
| `moveLight` | Off. Opt in to same-session, evicted-only two-hop pointers. `LCX_MOVE_LIGHT=0` or `1` overrides the setting for CLI `agent`/`resume`. |
| `mcpDirect` | Off: select native MCP tools on demand. `true` offers all permitted native schemas immediately. An explicit allowlist always offers only its permitted names directly. |
| `bashPipeProbe` | On. When off, Bash does not probe the final pipeline for hidden failures. |
| Autonomous CLI audit | `LCX_FIRST_EXIT_AUDIT=1` enables the optional first-exit check, never in interactive turns. |
| `reasoningStream` | On. `LCX_ACP_THOUGHT_STREAM=0` or `1` overrides live ACP thought delivery. `reasoning.persist` separately controls storage for display. |

### Usage by request

Call the read-only `usage_status` with `{}` to plan from `self`, `descendants`, `activeChildSlots` and `childSlotLimit`. It accepts no session ID. `providerQuota: "unknown"` means there is no provider balance observation. No quota is reserved. A terminal `wait_subagent` includes `subtreeUsage` for the child and its descendants when available; an active or withdrawn node does not. These observations are tool results, not changing system instructions or Task State.

`Store.UsageLedger` counts visible sessions once. Per session, for upstream input, cached reads (included in input), output and total tokens, $X=\max(X_{session},\sum X_{step})+\sum X_{aux}$, using $T=\max(total,input+output)$ per receipt. Requests are $\max(N_{session},N_{steps},N_{main+review})+N_{aux}$, excluding proven unsent envelopes. `ExactUsagePrice` records only exact `Cost.PriceUsage` catalog rates: `pricedUsd` sums priced receipts, `unpricedTokens` is total minus priced tokens. `WithCurrentStepPrice` includes the caller's current quote without recounting tokens; older steps without a price remain unpriced. Missing usage adds no estimated tokens, so this is not a bill. `Store.ActiveChildSlots` counts held locks, including reservations before launch.

An `agent_steps` row describes only the accepted answer. Join `projection.requestId` to `llm.complete` by request ID; use session, run, purpose, step and zero-based attempt for grouping. Count each request once, not the step plus the event. Discarded replies and auxiliary compactions are separate requests. A failed send is not a second completion. `inputUsage` partitions input; reasoning is part of `completionTokens`, not an addition to `totalTokens`. Keep known, derived, unavailable and write-not-applicable coverage separate. Missing historical fields are not measurements of zero. These receipts contain counts, never reasoning text.

## Runtime loop

A queued steer becomes **persisted** when it enters history exactly once. It becomes **observed** only when an accepted main answer covers that message. Cancelling, restarting or retrying a smaller window cannot silently drop persisted, unread instructions. If no model can fit them, the run reports a capacity error. Invalid tool identities are rejected before dispatch; the request still counts toward usage.

`projectCandidateForSend` uses `F = min(P, I, S)` for mandatory progress, where P is the existing progress floor, I the earliest unanswered image and S the earliest persisted, unobserved steer. These are zero-based physical message sequences, not tokens. Ignore absent (−1) terms; the empty minimum is −1. Even repair relaxation and a capacity retry must start at or before F; otherwise try another eligible route or report overflow.

```text
Goal
  -> optional Workflow Contract (Facts / Action / Route / Gate)
  -> persistent SQLite FTS5/symbol candidate retrieval
  -> Attention Light + graph propagation
  -> Active Promotion when granularity is too dense
  -> Active Subgraph
  -> bounded Working-Set Pager
  -> LLM
  -> tool_calls
  -> permission gate / Tool Working Set
  -> read / search / LSP / MCP / subagent / edit / bash
  -> tool observations
  -> re-ingest + index refresh after workspace mutation
  -> next reasoning turn
  -> final / max_steps
```

In this historical model the current Active Subgraph and recent complete rounds formed the model input. The Go request budget is enforced by `window.Build`, not by this diagram.

For unattended tasks, specify what must pass and set an explicit deadline or request limit.
The default task prompt asks for a working result by the shortest safe path, then checks every
requirement. Repair demonstrated gaps and recheck. Continue past acceptance only for a requested,
measurable improvement. A prompt is guidance, not a verifier: use approved checks or a workflow for
mandatory conditions. An interactive reply still ends the turn, not necessarily the task.

For `Engine` runs, `Verification.RequireSemantic` needs a configured `semantic` check or an enabled
reviewer. `Verification.RequireIndependent` needs `AgentOptions.Review.Enabled`; neither a check nor
`Verification.Review` alone authorizes a model call. Without a source the run ends `failed/config`
before the auto-effort judge or main model runs. A pending human gate still takes priority. Correct
the options on the next start. A missing or revoked check approval ends a task `failed/spec_unapproved`;
only the host can supply it. With verification enabled, `BeforeVerification` precedes required checks
for a complete proposal. Each required semantic check contributes once, including outside Git.
If additional semantic checks change the workspace fingerprint, earlier passes no longer count and
rechecking uses the existing repair budget. Advisory review alone does not run project checks on a
read-only conversation turn.

The verifier and independent reviewer receive the same bounded objective as the agent (user brief,
otherwise the session goal). A truncated review, a tool turn, or a reply other than the requested JSON
object with `passed` and `findings` cannot certify success. Field names must match exactly and occur
only once, including inside each finding. Blocking findings count even beyond the
16 stored entries. A required review pass can be reused after a hook correction only for the same
proposal and evidence at the same known workspace fingerprint. Otherwise fresh verification is needed;
the single review is not repeated.

`prepareReview` prices the exact encoded request using `I = window.Estimate(request.Messages)`
(local estimator tokens, not billed BPE). It requires `0 < I <= C - O` for model context `C` and
output reserve `O = min(2048, configured output)` (2048 if unset). The same prepared bytes and
model pass `Loop.reviewAdmission` and dispatch once. Custom reviewers without a budgeter use
`max(1, window.Estimate(req))`. `Final` is split at UTF-8 boundaries into at most 16 KiB per segment.
Start with `b = min(answer bytes, 128 KiB)`; if context or the 256 KiB JSON limit is exceeded, try
`floor(b/2)` locally, refusing before dispatch if no candidate fits. A partial input keeps at most
`floor(b/2)` leading and `ceil(b/2)` trailing bytes, rounded inward. Missing byte intervals are
half-open. Only `full` or `chunked_full` can decide verification, never `partial_truncated`.

`Engine.RunOutcome(ctx, sessionID, epoch)` reads an exact run (zero: current). A missing receipt
never inherits a previous success. `TaskCompleted` marks a finished turn, `VerificationPassed`
requires a covered decision with real evidence, and `DeliverySucceeded` also requires verified
artifacts or a verified delivery contract, successful cleanup and no unresolved gates. Evidence
links and repair gaps distinguish execution, artifact, semantic and reporting facts. A required
claim must cite a matching witness, not merely a plausible ID. Review inputs can include approved
check exits, masked file-change summaries and observed instructions, never display thoughts.

At BeforeVerification, AfterVerification, Stop and Completion, a fail-closed hook error interrupts the
run (`hook_denied`) instead of asking the model to repair a broken guard. An explicit safety denial can
request bounded repairs; at the denial limit it still blocks and the run is interrupted. Ordinary
non-safety denials retain their existing override limits. A new Start gets a fresh allowance.

### First action and optional verification

`agent.SystemPrompt` directs the model to match the task domain and **deliverable intent** against the available skill catalog before exploring. Read matching instructions with `read_skill` when offered. A shared implementation medium is not a reason to import presentation conventions: a standalone SVG illustration can use motion mechanics without adding application controls. Repository rules, mandatory workflows and applicable accessibility requirements still apply.

For a standalone output skip unrelated workspace surveys. For existing work prefer a targeted read, search or `list_dir` with a small `limit` over a shell listing. `limit` bounds the sorted entries returned (integer 1–500, default 500), not filesystem I/O; the result budget may shorten the preview further. Prefer the least expensive permitted observation that can change the result or support a material claim. Once obligations are met, stop rather than repeat established evidence and say what remains unverified.

Load large skills separately. If a body exceeds the call's transcript share, `read_skill` reports the limit rather than presenting incomplete instructions. Retry alone or use a larger window.

A user opting out of tests also opts out of discretionary test authoring, browser previews, screenshots, script checks and equivalent review loops, even when a skill normally recommends them. If the user requests test files but declines verification, write the tests without running them. This is an instruction, not a natural-language permission filter. `Loop.Run` still enforces host policy, Workflow Contract and required checks. In an interactive turn without a workflow, a workspace change can trigger required checks; failure keeps the work open rather than suppressing the conversational reply. A waiver neither creates nor clears a gate.

Each Start has no implicit step cap (`config.DefaultMaxSteps=-1`, shared by CLI and Loop).
`MaxSteps=0` means unspecified; `-1` explicitly removes the cap; a positive value is the host's limit.
For `agent` and `resume`, `LCX_MAX_STEPS` accepts those same integers. `LCX_MAX_TOKENS` accepts
nonnegative integers (zero keeps the default). `LCX_MAX_TOOL_CALLS_PER_STEP` accepts a positive cap,
`0` or `-1`; both `0` and `-1` leave any model profile cap in effect. Malformed, out-of-range or
overflowing values reject the run rather than silently removing the limit.
A response/tool cycle consumes one step, including completion corrections; HTTP retries stay inside
that step. Explicit exhaustion is resumable `interrupted/max_steps`, never success. Tool batches are
uncapped unless `MaxToolCallsPerStep` is positive. Permissions and resource concurrency remain enforced.

Desktop leaves the step limit unset by default. In **Run → Max steps**, enter a positive integer to
set a limit or clear the field to use the model profile (unlimited if unset). In a native interactive
turn, if the same sequence of 1–4 tool batches (including arguments and results) occurs three times in
a row, the model can get one reminder to reuse the results or change approach. The reminder uses only
spare context and budget on the next request. It appears in the thread when the model responds, not
as an interruption. New instructions, workspace changes and pending waits break the sequence.
Reminders never end a run, waive checks or replace explicit budgets.

`execution.budget.maxToolCalls` limits a whole run, not a batch. Let $L$ be that effective limit and $U$
be `Spend.ToolCalls` (both in calls, not tokens). `Spend.toolRoom` gives $R=\max(0,L-U)$ for $L>0$,
otherwise $-1$ (unlimited). Of $N$ calls after the step cap, `Loop.Run` stores the first $\min(N,R)$
when limited, otherwise all $N$. It skips the tail without storing results. `Loop.Run` and
`callbackDispatcher.Call` share `Spend.reserveTool`: a top-level tool and each nested action of `eval`
or `apply_experience` count separately. If $R\ne0$, $U'=U+1$ even if the operation later fails; at
$R=0$ the call is refused and $U'=U$. For example, with two slots, `eval` plus one nested read can use
both. A write already stored after `eval` then gets a paired `tool_not_started` error, not an execution.
Nested refusals add no transcript rows. `Spend.admitTools` stops the run before the next model request
with `interrupted/budget:tool_calls`.

Immediate children inherit execution controls; `ChildExecutionOptions` lets the host override their
step/batch caps and tighten their Deadline without extending the parent's lifetime or authority.
There is no default global Deadline. Caller cancellation, host Cancel and explicit Deadline reach
preparation, model requests, retry waits, tools and owned children. A run settles its owned children
and background jobs before the supervisor publishes `run.stopped`; host-started independent runs and
jobs are not adopted by a later Start of their historical parent session.
See [provider retry policy](go-provider.md#retrying-availability-failures).

### Explicit task delivery

Hosts can set `AgentOptions.delivery` (CLI: `LCX_DELIVERY=/absolute/contract.json`):

```json
{"files":[{"path":"src/result.go","changed":true}],"branch":"fix/result","commit":true}
```

These requirements are host-selected, not inferred from model text. Task State captures native
SHA-256 content digests, file type, size, permissions and explicit absence before execution, once.
Baselines survive resume/context reset; a different contract in the same session is rejected.
Paths are literal workspace-relative files; symlink files do not satisfy regular-file delivery.
Lookup walks one component at a time from the real workspace root and follows each intermediate
symlink, confining every step: absence counts only when it is proven inside the workspace. A link
(dangling or not) leading outside, `..` past the root that never enters it again, an absolute target
outside the real root or a
link loop is `verification_unavailable`, never absence. A branch name must satisfy
`git check-ref-format --branch` rules, checked in Go at Start, so an impossible branch is a contract
error with or without Git.
Absolute targets, and relative ones leaving through the root's parent, may use an existing alias of
the workspace root to come back in. Their unvisited path components
are never cleaned before symlink traversal: `link/..`, `missing/..` and `file/..` retain filesystem
semantics. After hashing, verification resolves the declared path again and checks its identity and
metadata, rejecting an intermediate link retargeted during the read. This is not an atomic multi-file
snapshot against arbitrary external writers; blocked filesystem calls can also outlast context deadlines.
`changed` requires a baseline delta; omit it to require existence. `absent:true` requires absence;
combine it with `changed:true` to require an actual deletion. Timestamp changes alone are not proof.
Hashing streams in Go without Git or external hash commands and without the Git snapshot 4 MiB cap.
A missing/unreadable baseline makes only a `changed` (or commit) requirement unavailable, with the
recorded capture cause, each distinct cause reported once; existence and absence are judged on the
current state alone. A regular file where a parent directory was proves absence below it, for plain
and committed (`absent`+`commit`) deletions alike. Old Git-only baselines are never recaptured after work.

Only explicit `branch`/`commit` requirements use Git. A commit needs a descendant of the initial HEAD,
a nonempty delivered tree delta, and clean scoped content (the workspace when no files are listed),
including index-flag checks. Missing Git is `verification_unavailable`, not a request to install Git.
The runtime never initializes a repository or commits for the Agent. Without `commit:true`, dirty
files are allowed. Semantic correctness still belongs to approved Checks/Workflow or an external verifier.

Delivery is **not an Agent Loop gate**. Workflow, Work Units, approved Checks, owned jobs, explicit
execution controls and finite provider recovery retain their existing semantics. Once execution
commits `completed` and owned work stops, the runtime verifies delivery independently. It never sends
a delivery correction to the model or replays a successful tool to repair verification infrastructure.

A host may ask for one. With `LCX_DELIVERY_STOP_HOOK=1` (off by default) the CLI registers the
`cli.delivery` Stop hook: when the run is about to complete and the contract is `failed`, the hook refuses
the stop and names what is missing. It lets the run end when verification is unavailable, when the hook
itself fails, and when less than 120 s remain before `LCX_DEADLINE`; the hook limits bound the refusals.
It reads the contract with `Engine.ObserveDelivery(ctx, sessionID)`, which takes no lock and records
nothing. The settlement after the run still decides `delivery`.

`LCX_FIRST_EXIT_AUDIT=1` (off by default) asks the primary session once per CLI invocation to check key
unstated assumptions against tool evidence independent of the implementation's assumptions. Only if evidence
is missing, run 1–2 minimal independent probes in total. If a probe disproves an assumption or reveals a defect
or omission, fix the deliverable and verify the fix before finishing. If all key assumptions are supported,
answer concisely without speculative edits or an audit report. `cli.first_exit_audit` runs after `cli.delivery`:
a delivery refusal does not spend the audit. It fails open and requires no deadline or at least 240 s remaining.
The audit skips when no tools are offered or when passing depends on the run's one independent review:
a revised answer may no longer be covered. An advisory opinion alone does not prevent an audit.
The audit also skips when the run is in its delivery reserve or at risk of losing its tool window. It
skips if the remaining step or model request limit cannot cover a probe and an answer, if spending one
tool call would block the next turn, or if the last input would no longer be admitted. This Stop hint
(`detail.probeBudgetAvailable`) is not a budget reservation: actual usage, retries and repairs can still
exhaust a limit. It never waives a required check or a host denial.
Both hooks share the Stop limit: after three consecutive refusals, an audit cannot force another round.

`AgentResult.status` is execution status. `AgentResult.delivery` and durable
`TaskState.state.deliveryResult` independently report `pending`, `verified`, `failed`, or
`verification_unavailable`, with run ID, per-path before/after evidence, observed changes, missing
requirements and issues (phase/path/reason). Any inspection error takes precedence over positive or
negative delivery conclusions; confirmed mismatches remain evidence but do not turn unavailable into
failed. Agent Completed remains completed in all three settled delivery outcomes. Failed/interrupted
Agent runs report and keep the Start's `pending` record. No contract leaves `delivery` absent; contract
presence is the Start's record, never inferred from a later (possibly failing) state read.

Baseline and verification inspection each have a 10 s operation timeout; recording terminal evidence
uses bounded 5 s cleanup. These are not Agent step/request/token/cost limits and never cancel its loop.
TaskState queries read recorded delivery evidence rather than executing a verifier. A crash between
Agent completion and verification leaves `completed` plus `pending`, never a fabricated verification.
Use `Engine.VerifyDelivery(ctx, sessionID)` or `lcx delivery-verify <session-id>` to retry only
verification after completion, including after restart; a session without a contract returns
`ErrNoDeliveryContract`. It holds the session/workspace locks and
cannot run against an active Agent. A retry first records `pending` (withdrawing an evidence-based
`done`), as a Start does; if that record cannot be written the retry returns an error and verifies
nothing. Do not use `resume` for a verification outage: resume explicitly
starts more Agent work. CLI exits follow execution errors, not delivery verdicts; benchmarks must
consume the separate delivery field under their own formal rules.

Only `verified` discharges the delivery obligation; it does not by itself prove semantic task success.
Historical evidence versions remain stored. If evidence persistence itself fails, the returned/event
result reports `verification_unavailable` with a persistence issue; the stored outcome stays the
attempt's `pending`, never an earlier `verified`, and execution status is untouched. Every settlement
exit, including an unreadable Task State, publishes `delivery.result`: it is how an asynchronous
(supervised) host learns the outcome. A settlement applies queued host edits before the evidence rule
and consumes them in the same version, so a user `done`/`dropped` is never replaced by an automatic
`done`; an edit queued after that read is applied by the next Start or settlement, like any host edit.

Child result and subagent views carry the same separate delivery result. A verification-only change
updates the task-result cursor without changing the child's execution status; identical verification
evidence is not re-delivered. An unverified completed child retains a parent task obligation.


## Work Unit completion

For each `requiredEvidence` entry, give `work_unit_update` a matching `requirement` and a nonblank `ref` or `summary`. For example: `{"id":"fix","status":"completed","evidence":[{"requirement":"call path","ref":"tx.go:18"}]}`. Supplying `evidence` replaces the list; omitting it keeps the recorded items. A later edit cannot remove required proof. A reference documents a finding, not a check pass.

Only active or verifying units with completed dependencies and the required evidence run their checks on completion. A new unit with checks cannot be seeded as completed. If a task or a terminal workflow action has open units but cannot call `work_unit_update`, the run ends `failed/config` before another model request, including the auto-effort judge. The units remain open. A pending human gate takes precedence. An earlier action can still advance to one that permits updates, and a plain conversation may leave units open.

## Built-in coding tools

An authorized `read_file` recognizes PNG, JPEG, GIF and WebP by content, not suffix (10 MiB per image; a batch still has a 4 MiB source limit). The receipt contains path, `mediaType`, `width`, `height` and `bytes`. Line ranges, revisions and anchors are for text. A successful top-level read on an image-capable route can attach pixels within the shared four-image tool-group limit and result budget. Text-only routes, nested evaluations and exhausted slots get metadata. Only `read_file` and native MCP calls may supply tool images. Unlike user attachments, these pixels are live-only: not transcript text, hooks, diagnostics or cold replay.

The runtime binds host capabilities at admission. A fresh standalone CLI session does not advertise
`recall` without another eligible source, wake-ups without an agent scheduler, or a worker inbox without
workers or a supervisor. `reference_suggest` is interactive only. New history can enable `recall` on a
later run, not midway through a request chain. Access checks and withdrawal fences still apply on use.
Calls in one answer keep their declared order, including workflow transitions and execution records.

The assistant and all its tool results must fit together in the next request. Reducible views normally share half the available transcript space. In a small window, a single call can use idle space up to 12,288 tokens in total if the extra space does not displace current history. The answer, reasoning echo and message overhead always count. Unused shares carry forward.

`read_file` may show a shorter UTF-8 preview (`truncated: true`); an anchored range that cannot fit returns an error instead of registering unseen lines. `search_text`, `find_files` and `list_dir` keep whole rows. Ask for fewer files, narrower paths or smaller line ranges to see more. Foreground commands may show shorter output; follow `middle` with `read_output` when available. `job_wait`, `job_status`, `job_output`, `task_inspect`, `list_subagents` and `wait_subagent` may shorten output or details, not the core status or identity. Required receipts can exceed a share. This does not split or rewrite stored groups or guarantee that a different model or a larger required prefix can fit the same step.

For searches, jobs and child sessions, the workflow, post hooks and provenance checks use the original receipt, not the shortened transcript view. A shorter display does not read or acknowledge a result twice. When shorter, the `search_text` transcript groups matches by path. In `lines`, `line:byteColumn|text` marks a hit and `line|text` marks context. Overlapping context appears once. Direct tool calls still return individual matches.

Core workspace tools:

- `read_file` — pass `path` with optional `anchors`, `start_line`, `end_line`, or pass **only** `files` with 1–8 such objects. A before-tool guard that inspects individual paths disables the batch form. `results` has one ordered row per file, with zero-based `index`, `ok` and the file view or an error. A malformed request fails before opening any file. A batch reads up to 4 MiB of source and returns at most 128 KiB of encoded JSON (64 KiB in an Eval callback). Ordinary previews end between UTF-8 characters and report `truncated`; files above the edit limit have no `rev`. An anchored page that cannot fit is not returned or registered: request a narrower line range. A single plain call retains the 128 KiB text limit.
  A NUL byte marks a file as binary regardless of its extension. The tool checks the full file up to 4 MiB, or only the 128 KiB plain preview for larger files. It stops at the first block containing NUL and returns an error instead of content or an edit snapshot. A single-file error may shorten a long path to fit the result budget. In a batch only that item fails, and only bytes read count toward the source limit. Use a script or command to inspect binary metadata. Without NUL, plain previews still replace invalid UTF-8 bytes; anchored reads require valid UTF-8.
- `list_dir`
- `search_text` — case-sensitive literal `query` by default. Optional `regex: true` selects Go regular expressions (use `foo|bar` for alternatives), `ignore_case: true` folds case, `path` narrows the root, `glob` filters files, and `context` (0–5) adds `before` and `after` lines. Each matching line counts once, with a 1-based line and first matching byte column. For example: `{"query":"func\\s+\\w+","regex":true,"glob":"src/**/*.go","context":1}`.
- `find_files` — `pattern` is a basename or slash-separated glob, relative to the workspace or selected directory. Both tools understand `**` for zero or more directories and alternatives such as `**/*.{ts,tsx}`. File discovery includes dotfiles and ignored names; text search skips hidden and binary files and reads local `.gitignore`, `.ignore` and `.rgignore` rules, not global Git configuration.
- `edit_lines` and `edit_go` — anchored edits and structural Go edits respectively. A run that creates its first Go file can use `edit_go` without restarting.
- `write_file`
- `replace_in_file`
- `apply_patch` — validates an exact multi-hunk / multi-file create-update-delete batch before mutating targets
- `bash` — runs each command in bash (`/bin/bash -lc`, else bash on PATH; POSIX `sh` when bash is not installed; on Windows Git Bash, else `cmd.exe /C`; the tool description names the program actually used); asynchronous, lease-managed and cancellable; stdout/stderr stream as live Agent events; POSIX cancellation terminates the command process group. `mode: "background"` submits the command to the durable job queue instead and returns its job id at once; `timeout_sec` bounds a background job's run time. In the result, `stdout` and `stderr` hold `head`, `tail`, `total` and `truncated`; output that was not cut is in `head` once and `tail` is empty. The result repeats `command` only when a lifecycle hook replaced the arguments of the call. Before ADR-0019 it was named `shell`: host lists naming `shell` (allowlists, denylists, workflow `allowedTools` and tool conditions) mean `bash`. `git_status`/`git_diff` are no longer agent tools; the agent runs `git` through `bash`, and the host Git API is unchanged
- `read_output` — pages through omitted `bash` bytes or [captured MCP output](plugins-mcp-templates.md#tool-results) using the handle in the receipt

Search uses the same Go implementation with or without ripgrep. Neither tool follows symlinks or enters private
state, `.git`, `.lumencortex`, `node_modules`, `dist` or `build`. The default `limit` is 200, maximum 1000.
`truncated` means the answer may be incomplete: narrow the path or glob. Limits include 20,000 entries,
64 directory levels, 512 KiB of results, 1 MiB per text file and 32 MiB of file content. Regex and case-folded
search bound expression complexity and work and skip lines over 64 KiB.

For a successful foreground Bash command, `pipe` lists the final pipeline's stage exit codes if an earlier stage failed with a code other than 141 (SIGPIPE). For example, `false | head` can return `exitCode: 0`, `OK: true`, `pipe: [1, 0]`. This is a hint, not `pipefail`: an absent field does not prove all stages succeeded. A custom EXIT trap or a handoff to a job can prevent collection.

Outside Git, a bounded metadata scan can distinguish an unchanged workspace from a changed one, even when Git is not installed. Without Git, a `.git` entry in the workspace or any physical ancestor rules out this fallback. Permission and execution errors still count as possible changes. The scan skips private state and heavy ignored trees, does not follow symlinks, and gives up after 4096 entries or 100 ms. An inconclusive scan counts as a possible change. This is not a content proof: Bash still invalidates runtime evidence with unknown effects.

With managed jobs, `bash` waits `execution.softTimeoutSeconds` (default 60 s) unless `yield_sec` explicitly selects 1–300 s. The wait counts toward the lifetime; it never extends a deadline. The same process continues under a job ID. Use `mode: "background"` to submit immediately. Commands that may yield are not eligible for exact replay.

The initial lease runs from process start (`execution.leaseSeconds`, default 3600 s). An explicit `timeout_sec` is capped by `execution.shellMaxTimeoutSeconds`. Neither that timeout nor a hard run deadline is renewable.

`execution.watchdog` checks progress locally, with no model call. Its existing `model` setting only determines the default enablement when `enabled` is absent. A permitted live process with fresh output and no interactive prompt can renew up to `maxRenewals` times (default 4). Otherwise `job_wait` wakes and the owner has 120 seconds to call `job_extend` or `job_cancel`. Host emits the live hint `job.lease_expiring`; ACP sends `session_info_update` with `_meta["lumencortex/leaseExpiring"]` (job ID and Unix decision deadline). Only an expired grace period and an idle owner allow reclamation as `lease_expired`.

When a `bash` stream is longer than its result can show, the result adds `middle` (`handle`, `from`, `to`) to
the stream, and `read_output` returns that range in pages of at most 32 KiB, optionally from the next literal
match of `find`. Bytes that were not kept are named as `lost`. The copy holds the first 16 MiB of a stream, at
most 64 MiB per session, and is removed with the session, after `execution.jobRetentionDays`, or when newer
output needs the room. Only the session that ran the command can read it, and only where `bash` is allowed
(ADR-0019 §1).

Background job tools, registered with `bash` and under the same `exec` permission (ADR-0019 §3):

- `job_status` — state, exit code, duration and the bounded head and tail of a job's output (readable while it runs)
- `job_output` — the same bounded view as `job_status`, with its own policy and workflow ID. Reading terminal output records its disposition.
- `job_wait` — waits for one of the named jobs or any active job of the run. It includes the winner's bounded output only when the step permits `job_status` or `job_output` and no before-tool guard needs a separate read. A timeout never reads output or cancels the job; `outputError` leaves the completion metadata available.
- `job_cancel` — a queued job never starts; a running one has its process group killed
- `job_list` — this session's recent jobs

A job's row in `jobs` is its source of truth: every transition is one compare-and-set `UPDATE`, so a
restart finds each job where its last committed transition left it. Output is written head-and-tail,
bounded, under `<state>/jobs/<job_id>/`; the database holds byte counts only.

For a task or an active workflow, a final answer cannot bypass queued or running jobs of that run.
If one finishes during the model request and its notice is still pending, the next step presents the
status before accepting a new answer. A notice is not an output read or proof of success. In a ready
workflow action with `allowedTools: []`, Core first waits locally for its jobs for up to 60 seconds per
report step, shared across jobs and capped by the ordinary tool cutoff. Waiting spends no request or tool
call. A wait timeout does not cancel a job or waive the gate. Step and request limits still apply.

Ordinary top-level conversation turns and human approval waits can keep their jobs. Other endings cancel
remaining run jobs (`run_ended`); host and schedule jobs are never cancelled by a run.
A run whose session has queued, running or `outcome_unknown` jobs starts with one
runtime row (origin `jobs`, ≤ 600 bytes) naming them. The manager that opens a database cancels never-started
jobs of a dead owner; it records running jobs as `outcome_unknown` and does not replay either command. On Unix a
newly managed job's guard reaps its contained group on owner death or job exit. Older unguarded job groups require
manual inspection.

LSP tools when a language server can serve the workspace (see LSP below):

- `lsp_hover`
- `lsp_definition`
- `lsp_references`
- `lsp_document_symbols`
- `lsp_workspace_symbols`
- `lsp_diagnostics`
- `lsp_rename` — write; applies the workspace edit through the file guard and the atomic batch

Subagent tools:

- `subagent_run`
- `subagent_parallel`

**MCP working set (ADR-0021).** `Engine.assembleTools` binds `features.mcpDirect` and the turn's approved ClientMCP. `StepTools` and `discloseMCP` apply policy and grants before disclosure. Even a single MCP tool is deferred by default. A non-nil host/workflow allowlist or `mcpDirect: true` offers permitted native schemas directly; denying the selector never forces direct mode. No eligible tools means no selector.

`selectMCP` matches an exact native name or all query words in names/descriptions, in native-name order. After the zero-based offset let $n$ matches remain, $t_j$ be their registered presentation specs, $R_k$ the JSON receipt string for the first $k$ names plus `nextOffset` when needed, $S$ the call's `Loop.Run` share after reservations, and $P$ the **outgoing** native MCP specs actually sent. $E(x)$ = `window.Estimate(x)` in local estimator units, not upstream BPE. `stepRoom` already excludes the old page, so only net growth is reserved:

$$G_k=\max\left(0,\sum_{j=1}^k E(t_j)-\sum_{p\in P} E(p)\right),\qquad k^*=\max\big(\{0\}\cup\{1\le k\le\min(6,n):G_k+E(R_k)\le S\}\big).$$

Zero means a tool error without changing the page. One successful selection per step reserves $G_{k^*}$ from siblings and **replaces** the page next step. `stepOffer` rechecks visibility. `projectRows` charges $B_{tools}=E(\text{presentStepTools}(\ldots))$ on the actual candidate slice, not individual estimates. Changes can invalidate prefix-bound replay. `EffectivePrompt` reports a fresh offer (`deferred` is not denied); `ToolSchemaCost` prices that initial catalog, not a later selection. Reports never start servers; a missing catalog can be discovered at run start. Dynamic client tools require the matching turn context and session. Each new run, including Resume, starts unselected. Receipts are not grants. Native calls retain their permission checks, execution records and image pairing.

A permitted native tool is reachable for workflow planning if offered now or available through an offered `select_mcp`. Selection does not itself prove an outcome, even for a generic success rule. The new page applies only to a subsequent request, subject to fresh grants. A host run checks reachability after cold discovery and before auto effort.

Configured MCP tools are dynamically registered as:

```text
mcp__<server>__<tool>
```

All tools participate in the same permission gate. File tools are workspace-scoped and reject path traversal.

Permission policies have explicit scopes:

```text
read-only  -> read tools, and the state tools (the run's own working notebook)
workspace  -> reads + workspace writes; no shell without explicit host approval; no external MCP writes
full       -> all configured read/write/exec tools
```

A `state` tool writes only the run's own durable working memory - never a workspace file, a command
or another session - so every policy admits it ([ADR-0020](../adr/0020-agent-notebook.md)).

Unknown policy names are rejected. Ordinary autonomous `--yes` runs default to `full`; TUI without `--yes` remains `read-only`.

One-shot Agent and Chat commands bridge `SIGINT` / `SIGTERM` into the Agent `AbortSignal`, matching the TUI cancellation semantics: active provider/shell work is cancelled and the Session is stored as `interrupted` for resume.

## Working notebooks

In `auto` mode call `use_extension` with `action: "describe"` and `extension: "notebook"` (or `"debugger"` for trusted, authorized debugging). Then use `action: "call"`, the same extension, `method` and `params`. The descriptions travel in the result, not a changing tool prefix. `/debug off` revokes debugging.

A run may keep a **working notebook**: a Markdown document with `## ` sections (Plan, Checklist,
Findings, Experiments, Decisions, Failures, Verification, Handoff) stored in the state database and
owned by the session ([ADR-0020](../adr/0020-agent-notebook.md)). It is external working memory, not
Task State: no status transition, completion-gate decision, check result or job state depends on it,
and a notebook cannot declare a check passed.

```text
notebook_list   {} [session_id]                     titles, versions, sizes, sections
notebook_read   {notebook, [section], [session_id]}  the body, or one section
notebook_update {notebook, op, content, [section], [expected_version]}
```

`op` is `create` (a new title, no version), `replace` (needs `expected_version`), `append` (adds at
the end) or `section` (replaces one `## ` section, creating it at the end when absent). Every write
returns the new version and size; a conflict returns `{"error", "currentVersion"}` and nothing was
written, so the model re-reads and retries.

- Limits: body 256 KiB, title 1…120 characters, 32 notebooks per session, the newest 50 revisions of
  each notebook kept (older pruned in the same transaction).
- Context: when a run starts and its session has notebooks, the Start appends one user row (origin
  `notebook`) with at most 8 titles, versions, update times and section headings, capped at 600
  bytes, plus a line telling the model to read the Handoff section before continuing. Bodies are
  never injected: they are read with `notebook_read`. A session without notebooks gets no row.
- Subagents: a child run has its own notebooks. A run reads its own and those of its direct children
  (`session_id`), refuses any other session, and always writes its own - a parent merges a child's
  findings by reading them and writing its own notebook. Reading a child is a session-source read,
  as `read_thread` is: the result names the child, the tool row derives from it (revoking the child
  fences the reader; deleting it removes the copy), and a child withdrawn as a source reads as
  `{"session", "withdrawn": true}` with nothing of it.
- Hosts: `Notebooks`, `Notebook`, `CreateNotebook`, `SaveNotebook` (compare-and-set, `updated_by`
  `host`), `NotebookRevisions`, `NotebookRevision`, `DeleteNotebook` and `ExportNotebook` (Markdown and
  a file name). Writes publish `notebook.updated` / `notebook.deleted` (id, version, bytes) and a
  content-free journal row. The reads of a session withdrawn as a source return the same entries
  marked `withdrawn` with no title, heading or body; `ExportNotebook` and `SaveNotebook` are refused
  (`ErrNotebookWithdrawn`, checked inside the write).

## Large-repository retrieval

`lcx ingest` builds repository evidence and refreshes the persistent search index.

```bash
lcx ingest .
lcx index stats
lcx search "reserveInventory"
```

The retrieval path is:

```text
query
  -> exact symbol lookup
  -> FTS5 lexical retrieval
  -> candidate node IDs
  -> graph propagation
  -> Attention Light
  -> finite Active Subgraph
```

Search and persistence share the same SQLite database. Exact code identifiers use the `symbols` table; natural-language/code-token recall uses FTS5. Graph mutations mark only changed node IDs in `search_dirty_nodes`; Runtime incrementally replaces those FTS5/symbol rows when the SQLite graph revision advances. A full rebuild is only needed for an empty/new index.

Current synthetic CI benchmark:

```text
100,000 graph nodes
index build       4.88 s
50 symbol queries
query p50         0.150 ms
query p95         0.280 ms
database size     79.60 MB
single mutation   207.87 ms
```

This benchmark measures exact/symbol-heavy code navigation, not semantic-natural-language quality.

## LSP

The LSP client implements Content-Length JSON-RPC over stdio. Nothing is bundled and nothing is
installed: a language server runs only when its command is on `PATH`.

Built-in catalog (language -> command):

```text
go         -> gopls
typescript -> typescript-language-server --stdio   (.ts .tsx .mts .cts .js .jsx .mjs .cjs)
python     -> pyright-langserver --stdio           (.py .pyi)
rust       -> rust-analyzer                        (.rs)
```

Override or extend the catalog in the **global** `lumencortex.json` (`lsp` is read from the global
file only: a server is a process on this machine, and a project file must not name a command that
gets executed):

```json
{
  "lsp": {
    "idleTimeoutSeconds": 600,
    "maxServers": 3,
    "startTimeoutSeconds": 20,
    "requestTimeoutSeconds": 20,
    "servers": {
      "java": { "command": "/opt/jdtls/bin/jdtls", "args": [], "extensions": [".java"] }
    }
  }
}
```

Lifecycle, per workspace:

- **On demand.** A server starts on the first `lsp_*` call that needs its language, bounded by
  `startTimeoutSeconds`; nothing starts at Engine open. Only a run in a trusted workspace starts one
  (ADR-0013): in an untrusted workspace a run uses a server the host started and is offered no `lsp_*`
  tool while none runs.
- **Reuse.** One server per (workspace root, language); concurrent calls share it.
- **Idle reclaim.** One manager-level ticker stops a server unused for `idleTimeoutSeconds`; the next
  call starts it again.
- **Concurrency limit.** At most `maxServers` run at once. Starting another stops the least recently
  used idle server; when every server is busy the call is refused, never queued.
- **Crash.** A server that dies is marked unavailable with `lastError` and restarted on the next need
  after a doubling backoff (500 ms to 30 s). An explicit `LSPStart` ignores the backoff.
- **Close.** `Engine.Close` and `LSPStop` send `shutdown`/`exit`, then kill, and wait: no child process
  survives.
- **Cancellation and timeouts.** The caller's cancellation and the run's tool deadline
  (`protocol.ToolDeadline`) bound a whole `lsp_*` call: the wait behind another start of the same
  language, the start, and the request. A call whose deadline has already passed starts and sends
  nothing. Within that budget a start is bounded by `startTimeoutSeconds` and a request by
  `requestTimeoutSeconds`; a cancelled request sends `$/cancelRequest`.
- **Logging.** Start, ready, idle stop, crash and eviction are logged to the Engine's diagnostics
  log (`language`, `workspace`, `duration_ms`, `error_code`; OBS-001) and published as `lsp.*`
  events (`lsp.started`, `lsp.ready`, `lsp.idle_stop`, `lsp.crashed`, `lsp.evicted`,
  `lsp.unavailable`).

Tools the Agent Loop sees, and only when a server can really serve the workspace (its command is on
`PATH` and the workspace holds a file or a marker of its language):

```text
lsp_hover  lsp_definition  lsp_references  lsp_document_symbols
lsp_workspace_symbols  lsp_diagnostics  lsp_rename (write)
```

A workspace without a usable server gets none of them; a call that cannot reach a server answers with
`ok:false`, a `code` (`unavailable`, `timeout`, `busy`, `cancelled`, `failed`) and a hint telling the
model to use `search_text` or `find_files` instead.

`lsp_rename` asks the server for a workspace edit and applies it through the file tools' guard and
atomic batch (ADR-0016): `write` permission, work-tree mutation recorded, every path checked for
workspace confinement, protected state and symlink escape before anything is written, and the whole
rename refused if one path is.

Hosts read the state without starting anything:

```go
statuses, err := engine.LSPStatus(ctx, sessionID) // language, root, state, pid, startedAt, lastUsedAt, lastError
```

## MCP

Choose `mcp.yaml`, `mcp.yml` or `mcp.json` globally and in the trusted workspace root.
The legacy `.lumencortex/` location remains supported. Example:

```json
{
  "servers": {
    "dbx": {
      "command": "dbx-mcp",
      "args": [],
      "protocolMode": "legacy"
    }
  }
}
```

`command` and `args` name the server process, `protocolMode` selects legacy `initialize` or modern
stateless discovery (default `legacy`), `disabled` keeps an entry without starting it, and the
optional `tools` map overrides tool permissions (below). A project entry with the same id as a
global entry overrides it while the workspace is trusted.

### Project configuration and trust

A project MCP document is a project input: it is used only while the workspace is
listed in the global `trustedWorkspaces` (ADR-0013). Trust is evaluated on every start and every
tool listing, against the Engine workspace and never against a session worktree.

- A server defined only by the project file of an untrusted workspace cannot start: `MCPStart`
  returns `ErrUntrustedWorkspace` and no process is created.
- While untrusted the project file is ignored entirely. An id it shadows resolves to its global
  entry, and that global entry is what the listing shows, so starting it is not a silent
  substitution. A project-only id is listed with `scope: "project"` and `blockedByTrust: true`.
- Withdrawing trust while a project server runs hides its tools from runs (`MCPTools` omits them)
  and refuses new calls, without killing the process.
- The global MCP document is user-owned and is never gated.

### Tool permissions

Each MCP tool is exposed to runs with a permission:

- a tool the server annotates with `readOnlyHint: true` is `read`; anything else is `exec`;
- an entry in the server's `tools` map overrides that per tool, for example
  `{"tools": {"query": {"permission": "read"}}}`. The value must be `read`, `write` or `exec`;
  anything else is a configuration error that names the key.
- An override is honoured only from the global file, or from the project file of a trusted
  workspace, so a project file cannot claim read-only access its server does not declare.

Read-only runs (Ask) see `read` tools only, workspace runs also see `write`, and `exec` needs the
full policy. `MCPTools` reports the effective `permission` and its `permissionSource` (`annotation`
or `override`) for each tool.

```bash
lcx mcp status
lcx mcp tools dbx
lcx mcp call dbx query '{"sql":"select 1"}'
```

MCP tools are also added to normal agent runs unless `--no-mcp` is supplied.

### On-demand lifecycle and limits

No MCP server process exists when an Engine opens. A server starts when a run needs its tool list (its
catalog is not recorded yet) or when a tool of it is called, and stops after `idleTimeoutSeconds`
without a call, on `MCPStop` and on `Engine.Close`. A start that fails, a crash or a hung call is a
tool result with `ok:false` plus a `lastError`; the run continues.

The server entry accepts `transport` (`stdio` default, or `streamable-http` with a `url`; a
`unix:///abs/socket` url reaches a local daemon), `headers`, `env`, `include` (the only tools runs may
see), `callTimeoutSeconds`, `idleTimeoutSeconds`, `maxConcurrentCalls`, `maxResultBytes`, `session`
(ties a server-side session to the run) and `template`. A credential is only ever an `{env:NAME}`
reference, resolved at start or per request and never persisted.

`Engine.Capabilities` is the one view of everything a run could be offered — built-in, `lsp_*` and MCP
tools — with `source`, `permission`, `availability`, `executionConstraints` and `configRequirements`.
Listing it starts nothing. `Engine.MCPServerStates` is the per-server view (enabled, running,
requirements, last error). Templates for the official servers are data: `lcx plugins templates`,
`lcx plugins apply <id>`. See [plugins-mcp-templates.md](plugins-mcp-templates.md) and
[ADR-0021](../adr/0021-capability-registry-and-mcp-lifecycle.md).

## Subagents

Subagents are isolated durable Agent sessions with a focused system prompt and a restricted tool working set.

Two child prompts are built in and not editable (they are part of the harness, adapted from
oh-my-pi under MIT — see `THIRD_PARTY_NOTICES.md`):

- **Explore** (read-only child): the launch forbids writes, commands and spawning, and it has no Git tool (it reads the working tree as it is; a parent that needs a diff examined puts it in the goal); the prompt asks for
  parallel searches within the per-step call limit, one alternate strategy before concluding
  something is absent, inferred thoroughness (quick/medium/thorough, default medium), and a compact
  markdown handoff: Summary, Files as `path:start-end`, Architecture, and a full Report only when the
  goal asks for one.
- **Worker** (execution child): one bounded objective in its own worktree, edit existing files,
  verify with evidence, record durable findings with `note_write`, obey an active Workflow Contract,
  and end with the minimum useful result for the parent. The workspace authority sentence is part of
  this prompt.

### Agent definitions and machine limits

`agent` runs the main conversation on `@default`; `ask` plans read-only on `@plan`. The default delegates are `explore` (read-only, `@smol`), `worker` (isolated workspace, `@task`), `reviewer` (read-only, `@slow`) and `sonic` (mechanical edits, `@smol`, low). Enable `security-reviewer` and `thread-historian` explicitly. Disabled IDs are absent from the tool enum. Disabling a default requires an explicit remaining agent; no tool can start a child from an empty catalog.

Trusted workspace `.lumencortex/agents/` and `.agents/agents/` precede `<globalDir>/agents/` and `~/.agents/agents/`. Name each file `<id>.md`. Use YAML frontmatter followed by Markdown instructions. For example:

```markdown
---
name: API review
description: Check API changes and backward compatibility
use: delegation
policy: read-only
model: "@slow"
---
Compare changed endpoints with their callers. Cite each incompatible change.
```

The file can also specify `effort`, `serviceTier` and `enabled`. Override just those fields or `model` in `agents.<id>`. Limits: 128 custom agents, 4096 bytes per description, 128 KiB per instruction body. The delegation description stays within 6 KiB.

In shared `.agents/agents` directories incompatible files produce a warning and are skipped individually. Native agent directories remain strict. Trusted project Markdown fields override global settings. A specialist's explicitly configured effort can exceed a parent's automatic step classification, never its explicit cap, a host ceiling or `effort.subagentMax`. A Git worktree does not sandbox commands; delegated workspace writers do not inherit full shell access.

Desktop's `config.get` lists Markdown agents without copying their instruction bodies. Edit the body in the Markdown file. Clients older than Host API 1.9 can still read settings, but must upgrade to save a document containing settings they cannot preserve (`VERSION_INCOMPATIBLE`).

Global limits (default / maximum): agents 16 / 64, children per parent 8 / 32, concurrent jobs 16 / 64, LSP servers 16 / 32. LSP startup, request and idle limits default to 45, 30 and 1800 seconds. Only trusted workspaces default to debugger evaluation and 3600-second sessions. Explicit refusal wins. Use `execution.pathPrepend` and non-secret `execution.env` globally for GUI-launched toolchains.

On Unix, configured directories precede the login shell's initialized PATH. Bound provider credentials are excluded from inherited tool environments. Forward credentials to a specific trusted MCP server only through explicit references.

```text
Main Agent
   |
   +-> subagent_run(goal)
   |
   +-> subagent_parallel([
         auth investigation,
         inventory investigation,
         DB investigation
       ])
```

Default subagents are read-oriented and do not:

- recursively spawn more subagents,
- auto-promote,
- auto-ingest,
- create persistent agent-task cognition,
- write tool-observation nodes.

They may still read the shared Context Graph and indexed repository state.

## Multi-session parallel execution

A task file:

```json
[
  {"goal":"inspect authentication flow","role":"security"},
  {"goal":"inspect inventory consistency","role":"domain"},
  {"goal":"inspect transaction boundaries","role":"data"}
]
```

Run:

```bash
lcx parallel tasks.json --concurrency 3
```

Each task receives a distinct durable Session ID. CI verifies that executions actually overlap rather than being serialized.

Parallel mutation is intentionally guarded. Multiple write-capable tasks require either `concurrency=1` or explicit `--unsafe-write-parallel`.

## TUI

Launch:

```bash
lcx tui --provider deepseek --yes
```

The full-screen terminal view exposes:

- current provider/model,
- current Session,
- recent Sessions,
- live Agent events, including streaming shell stdout/stderr while commands are still running,
- current answer/result,
- session switching,
- new-session creation,
- parallel-task launch,
- `Ctrl+C` cancellation for the active Agent run; interrupted Session state remains resumable.

Commands:

```text
:new
:sessions
:use <session-id>
:parallel <tasks.json>
:help
:quit
Ctrl+C   # cancel the active run without discarding its persisted Session
```

Without `--yes`, TUI intentionally remains read-only because a full-screen readline loop and independent permission prompts must not compete for stdin.

## Sessions and resume

Sessions are stored in `lumencortex.db` in the workspace's state directory, outside the workspace by default ([ADR-0016](../adr/0016-external-state-and-workspace-binding.md)) using normalized `sessions`, `session_messages`, and `agent_steps` tables. Session growth uses incremental UPSERTs rather than deleting/reinserting the complete history on every Agent step. The main Agent, TUI and Subagents inside one harness share one SessionStore connection; SQLite WAL supports independent readers/processes.

A session persists:

- complete messages,
- tool rounds,
- context-history snapshots,
- provider/model,
- cumulative token/request usage,
- promotion history,
- current status/error/final output.

Resume:

```bash
lcx sessions
lcx agent "continue the task" --session session_xxx --yes
```

Global step numbers, context history and usage remain continuous across resume.

### Go loop exit contract

Every way the Go loop (`internal/agent`) ends a run, once the session row says `running`, writes one status and one cause in a single store update (`finish`). The cause is stored in `sessions.error_json` as `{"kind", "message", "at"}`; a `completed` run stores none, and the next run clears it. The write ignores the run's cancellation and has its own 5 s timeout. It happens after the step record and before the terminal event.

| Exit | Status | Kind |
|---|---|---|
| run context cancelled by the host (also during a tool, or when a storage/provider error is the cancellation) | `interrupted` | `cancelled` |
| run reached `Options.Deadline` (a request or tool in flight is cancelled; ADR-0019 §2) | `interrupted` | `deadline` |
| step budget exhausted | `interrupted` | `max_steps` |
| run budget refused the next tool call or model request (ADR-0019 §6) | `interrupted` | `budget:tool_calls`, `budget:model_requests`, `budget:tokens`, `budget:cost` |
| a second non-length reply in one step with no tool calls and no non-whitespace text | `interrupted` | `empty_response` |
| reply cut at the output token limit (`finish_reason` `length`) without a tool call | `interrupted` | `output_limit` |
| provider or decision-provider error | `interrupted` | `provider:availability` |
| workflow human gate pending | `waiting_gate` | `workflow_gate` |
| storage error | `failed` | `storage` |
| workflow evaluation error | `failed` | `config` |
| panic in the run | `failed` | `panic` |
| completion accepted | `completed` | — |

If the terminal write itself fails, `Run` returns the cause joined with the write error, publishes no terminal event, and leaves the row `running`; the next run overwrites it. A panic's terminal event is `session.failed`, published after the write like the others, with the panic's stack.

For a complete, non-length reply with no tool calls or visible text, the main loop retries the same candidate once per step. It adds no transcript row or reasoning echo for that first reply. The request envelope closes as `unknown` with reason `empty_response` (sent, no stored answer); `llm.complete` records `discarded: empty_response` and the request ID. Both requests count toward usage and spend. The replacement must pass normal budget, cancellation and fence checks and uses the same prefix unless inputs or admission constraints change. A second empty reply is stored and interrupts the run. A length cutoff does not trigger this retry.

A reply cut at the output limit is never accepted as the answer, in a conversation turn too: it stays in the transcript as the model's message, but the run does not complete with it. It ends the run `output_limit` only where the reply would have completed it: a completion-gate correction (workflow, open work units, failed required checks) still applies and the run continues. The output limit is OpenAI `length` and Anthropic `max_tokens`, and also Anthropic `model_context_window_exceeded` (the reply filled the context window). A provider stream counts as a response only when it ended: an OpenAI-compatible stream at a `finish_reason` or `[DONE]`, an Anthropic stream at `message_stop`. A stream that closes before that, carries an error event, or ends with a `finish_reason` by which the provider says it interrupted the generation (`insufficient_system_resource`, `aborted`; also in a non-streaming response) is an availability error (`stream_incomplete`) that the loop fails over and retries (`execution.retry`, see go-provider.md); the tool calls it carried so far are never executed. A reply the provider withheld, OpenAI `content_filter` or Anthropic `refusal` (streaming or not), is not a response either: it is a bad request, not retried because the same request would meet the filter again, and the run fails `provider:bad_request` without running any call it held or keeping its text. A reply cut at the output limit that holds tool calls continues the run: the calls before the last were finished before the cut and run; the last call was being written when the limit cut the reply and is answered with a tool error and never runs, whatever its arguments, because servers that parse the model's own call format or return a parsed input object close the JSON themselves. When `MaxToolCallsPerStep` dropped the tail of the reply, every call kept was finished and runs.

Tool-call arguments must be a JSON object to run. Text that is not valid JSON, and text that is a JSON string, are stored as a JSON string holding the raw text; other JSON is stored as is. Arguments that are not an object are never executed: the model receives a tool error for that call, and the OpenAI-compatible adapter sends a stored JSON string back as its raw text and any other value as its JSON text, so the model sees what it sent. A call that arrived with no arguments at all is stored as the empty object only when the provider says the model ended the reply itself (`stop`, `tool_calls`; Anthropic `end_turn`, `tool_use`, `stop_sequence`), because some servers send nothing for an argumentless call. After any other finish (`length`, an unknown reason, or an OpenAI-compatible stream that ended at `[DONE]` without a `finish_reason`) nothing shows the call was finished, so it is stored as an empty JSON string and answered with the tool error above. The `bash` tool is the exception: a command the run's cancellation or deadline stops while it executes is answered before the run ends, with one tool row carrying the command's stopped result (`origin: tool_interrupted`) and its admitted execution settled `outcome_unknown` in the same transaction, so a finishing run leaves a paired transcript and terminal provenance. Every other tool keeps the previous behaviour: a stopped call is left without a result row and Reconcile closes it at the next Start. So does `bash` when the process dies before that row commits.

## Mutation persistence

Routine Cognitive Graph writes carry transient mutation hints from `CognitiveGraph` to the Repository. The SQLite layer directly UPSERTs or deletes only hinted node/edge rows and marks only affected node IDs dirty for FTS5/symbol synchronization. Graph snapshots use structural sharing: the node/edge index maps are copied, while immutable node/edge values are shared until replacement.

A 100k-node CI benchmark currently measures a single-node graph update at 129.11ms; the quality gate fails above 500ms.

## Resource diagnostics

`lcx health --resources` shows the local CLI Engine, **not** a resident daemon. Hosts can call `Engine.ResourceSnapshot(ctx)` or inspect `Engine.DiagnosticStats().Resources` (export manifest: `stats.resources`). The daemon's local `WorkspaceManager.ResourceSnapshot` samples the process once and lists ready/quiescing Engines separately. The Host IPC schema is unchanged. These readings are advisory and never enter model context, task state or admission decisions.

- `resource.ObserveProcess`: `heapAllocBytes` is allocated Go heap, `heapInuseBytes` is bytes in used Go spans and `sysBytes` is bytes obtained by the runtime from the OS. These overlap with current process RSS (Linux resident pages × OS page bytes) and Darwin `physFootprintBytes`. Do not add them. Neither is the workspace's explicit `reservedBytes` counter (default soft/hard thresholds: 768 MiB / 1 GiB); daemon admission still uses Go `HeapInuse` by default.
- `walkChildren`: `children.rssBytes` = sum of RSS over distinct reachable managed PIDs, excluding Core. LSP, ACP and background-job roots are tracked until reaped. Darwin includes private group members; Linux follows the command and guard trees via `/proc`, not reparented descendants. Shared pages may be counted by more than one process. `available` with 0 bytes means an observed zero; `unavailable` means no provider, `unknown` means incomplete (including cancellation, changing roots or a 512-process bound). Missing measurements are `null`, not estimates.
- `resource.ObserveSQLite`: `databaseBytes` and `walBytes` are separate file lengths; absent WAL beside a present DB is zero. `pages` is `null` if the live connection is busy or cannot be sampled. `pageSizeBytes` is bytes per SQLite page; `pageCount` includes `freelistCount`. For `cacheSize` $c$ and page size $p$, nominal cache target = $cp$ bytes when $c\ge0$, otherwise $-1024c$ bytes (KiB convention). This setting is not actual cache memory; the driver exposes no `sqlite3_db_status` counter. No extra database connection or checkpoint is requested.

## SQLite storage

By default `storage.mode: central` uses one private directory per canonical workspace. `storage.dir` changes the central root in global settings only. Existing legacy stores remain discoverable when no location is specified. `workspace` keeps state under `.lumencortex/`, writes `*` to its `.gitignore` on first creation and refuses Git-tracked databases. This option does not migrate data.

Tool denials are independent of the history location: they live under `$XDG_STATE_HOME/lumencortex/tool-policies/<workspace-key>/` (default `~/.local/state`). Before changing a pre-upgrade custom root, open each workspace once with the old settings to carry its policy forward. A preview does not migrate it. Settings refuses a move if it cannot verify the old policies. A manual file edit bypasses that check: restore the old root and open the workspaces first. Explicit host `RepoDir` stores stay isolated.

Tool denials remain in the global central workspace directory even when a trusted project switches its database to `workspace`. Existing project-local denials remain effective until the first central policy save.

```text
${XDG_STATE_HOME:-~/.local/state}/lumencortex/workspaces/<key>/lumencortex.db
```

Important tables:

- `graph_nodes` / `graph_edges`
- `cognitive_commits` / `cognitive_refs`
- `sessions` / `session_messages` / `agent_steps`
- `journal`
- `search_documents` / `symbols` / `node_fts`

Cognitive Git stores diffs instead of duplicating the full graph in every commit. Sparse checkpoints are persisted roughly every 50 first-parent commits; history reconstruction starts from the nearest checkpoint and reconstructed snapshots are cached in memory. Pre-v0.6 JSON storage is imported once on open and archived after migration.

### Database maintenance

```bash
lcx db status
lcx db integrity
lcx db checkpoint
lcx db journal 100
```

`status` reports WAL mode, file/WAL sizes, graph/search revisions and table counts. `integrity` runs SQLite `PRAGMA integrity_check`. `checkpoint` performs a WAL checkpoint (TRUNCATE by default), and `journal` reads persisted runtime events.

Cross-process CI also starts two independent Node processes that write separate Agent Sessions concurrently while a third connection reads the database; both sessions must complete without lost updates or lock failures.

## Provider configuration

OpenRouter, Groq, DeepSeek official and arbitrary OpenAI-compatible APIs use the same runtime.

### DeepSeek official

```bash
export DEEPSEEK_API_KEY=...
lcx agent "run tests, fix failures and verify" \
  --provider deepseek \
  --model deepseek-flash \
  --yes
```

### Generic / local

```bash
export LUMENCORTEX_BASE_URL=http://127.0.0.1:8000/v1
export LUMENCORTEX_MODEL=Qwen/Qwen2.5-32B-Instruct-AWQ
export LUMENCORTEX_API_KEY=dummy

lcx agent "run the smoke tests" --provider generic --yes
```

For an unauthenticated local endpoint:

```bash
export LUMENCORTEX_REQUIRE_API_KEY=false
```

## Validation

The core suite, isolated coding-harness suite, 100k-node search benchmark and real-model long-memory workflows are maintained separately so failures can be attributed to the correct layer.


## Workflow Contract

Workflow state is orthogonal to the Cognitive Graph. The contract narrows the current Agent action, computes the visible tool set, observes deterministic tool outcomes into durable Facts, advances Routes, and blocks final completion until a terminal Action is proven. Human Gates persist the Session as `waiting_gate` instead of consuming more model turns.

See `docs/reference/workflow-contract.md` and `examples/workflows/verified-code-fix.json`.


## Related documentation

- [System overview](../architecture/system-overview.md)
- [Agent execution flow](../architecture/execution-flow.md) — canonical step-by-step lifecycle
- [Workflow Contract](workflow-contract.md)
- [Security and trust](security-and-trust.md)
- [Validation evidence](../operations/validation.md)

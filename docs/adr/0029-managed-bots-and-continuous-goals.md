# ADR-0029: Managed Bot Homes, durable Goals and continuous execution

- **Status:** Accepted (architectural contract; each slice requires separate validation)
- **Date:** 2026-12-29
- **Owners:** LumenCortex Owner and Core maintainers
- **Supersedes / superseded by:** none
- **Related:** ADR-0013, ADR-0016, ADR-0018, ADR-0019, ADR-0021, ADR-0025, ADR-0026 and ADR-0028

## Context

A session records a conversation and a Run records one execution. Neither owns a personal assistant's identity, a multi-run acceptance contract, or permission to act while a client is offline. An Agent is a preset, not a principal. Timer prompts cannot prove progress, reconcile an interrupted effect or impose a cumulative limit. Keeping a workspace attachment alive would confuse client lifetime with execution ownership and could activate unrelated scheduled work.

## Bounded native campaign (Slice 2)

For managed `read_skill`, `fitSkillResource` bounds the JSON body to $B=16384-256=16128$ bytes (total byte ceiling minus Loop deadline reserve), independent of the existing token gate. If necessary, take at most $B$ bytes of content, halve the prefix length and round down to a UTF-8 boundary until the escaped truncated resource fits. Refuse if even empty content exceeds the bound. Never rewrite a previously sent result to achieve a cache hit.

`Store.ClaimGoal` reserves from one immutable contract, with CAS increases only. In dimension $d$, available $A_d=L_d-S_d-R_d-U_d$ (authorized limit minus settled, live reservation and uncertain amounts, mutually exclusive). The only live attempt reserves one Run, $Q_r=\min(8,A_r)$ logical provider envelopes, $Q_t=\min(8,A_t)$ skill invocations, and $Q_m=\min(120000,A_m,D-s)$ milliseconds at UTC Unix start $s$, absolute deadline $D$. Reject zero attempts, requests or time; zero tools means **deny tools**. Narrower runtime limits win. A fixed 300 s lease covers execution and cleanup; expiry is never takeover. No decision/child/dispatch budget: those operations are disabled, not given another copy of the reservation.

`settleCampaign` spends one admitted Run and charges each request once by envelope identity (confirmed unsent releases; uncertain freezes), and each tool at admission. Active milliseconds $S_m=\max(0,\min(e-s,Q_m))$ for a proven interval ending at $e$; a lost live interval freezes $Q_m$. Waiting never advances $D$. Upstream input and output tokens, not local estimates, would be summed once; cache reads/writes are input subsets. Missing usage or billing is unknown, not zero. This profile does not offer token or currency guarantees; catalog cost is not a bill.

`goalEvidence` computes a bit set $W$ of current Owner-defined checks. `finishGoal` retains $H'=H\cup W$ for this Episode only. Stalls reset to 0 if $W\setminus H$ is nonempty, increment by 1 for another effective unsuccessful attempt, otherwise stay unchanged. At 3, stop. Acceptance uses current evidence, not the union, before exhaustion; a finished Watch Episode cannot renew its campaign. A JSON field contract verifies shape, not the truth of the claims.

## Decision

Muse is the first global, multi-workspace Bot in a daemon profile. **A Bot is a durable subject; a Goal controls bounded Runs across sessions. Recovery reconciles effects first. Core owns authority, budget, acceptance and stall decisions. Harness guarantees are limited to demonstrated capabilities.** These rules also apply when a model proposes the next action.

Use the existing Engine, RunSupervisor, Loop, SQLite migrations, locks, execution evidence, Scheduler and daemon IPC. No shadow Run ledger, second scheduler, public control endpoint, provider runtime or per-SaaS OAuth in Core. Integrate authorized services through MCP and Skills. Continuous mode is a session-level switch intended by default for Bot/background conversations, never a global opt-in for ordinary interactive sessions. Turning it on does not authorize a Goal. No unsolicited work discovery except through an approved Routine.

### Home, identity and visibility

`<stateDir>/bots/<botID>/` contains:

| Entry | Responsibility |
| --- | --- |
| `bot.json` | Schema, stable ID, display name, desired enable state, Agent, revision and pinned database identity; not a grant |
| `SOUL.md` | Owner-authored identity, style and durable behavior preferences, below Core rules |
| `MEMORY.md` | Confirmed stable preferences and long-lived facts only |
| `skills/<name>/SKILL.md` | Private, source-labelled execution knowledge; not authority |
| `work/` | Private Engine workspace, not an ordinary user project |
| `state/` | Explicitly bound Core repository directory including `lumencortex.db` |

Validate IDs, private directory/file modes and canonical identities; reject links, partial initialization, mismatched profiles and replacement stores. Publish bounded documents privately and atomically under a lock with an expected digest, revision and sensitive-content checks. Conflict means reread, not merge. Unknown publication means inspect, not repeat. Clearing Memory is explicit. No automatic imports, credentials, transcript, thought, task progress (Goal/Task State) or code knowledge (Cognitive Core). Before accepting sourced facts, record provenance and support retraction.

`disabled → starting → ready`; failed opens are `faulted`, invalid grants `blocked`; only explicit recovery/reauthorization restores service. Disable goes through `stopping`. Daemon shutdown releases ownership without resetting desired state. A ready Home is resident without a fake attachment, invisible to workspace RPCs, lists, events and ordinary file tools. It shares pool capacity, quiesce and drain. Do not trust `work/`, discover project instructions, start unrelated MCP, enable arbitrary shell or activate legacy schedules. Restore ownership and reconcile before admitting any new work. Slice 1 admits only manual, finite native Turns.

A Turn has its own ID, origin, authority revision and optional binding. Persist intent and claim before model expenditure. Link it to `(sessionID, runID, epoch)` in **the existing BeginRun transaction**. The supervisor owns accepted work after transport disconnect. Use its authoritative settlement; never infer success from disappearance. Home SQLite holds control, bindings, operations and references, not another transcript. A target Engine owns its own Runs and effects; across databases use durable intent, unique admission and reconciliation by workspace ID, DB incarnation, session, Run, epoch and dispatch ID, not a cross-store transaction.

### Ownership and revocation

- An Engine Reference pins one exact live workspace instance and incarnation for an operation, not a permission or attachment. Acquire and final idle/explicit close sealing share the pool lock. Release is idempotent; last release restarts the idle clock. Do not time out a live reference or keep one while waiting for a timer, event or card. Quiesce rejects new acquisitions; stop cancels work and joins releases before teardown.
- A durable execution lease has an owner, finite expiry and monotonically increasing fence. Slice 1 serializes manual Turns within a Home. Goal claim later atomically verifies revision, eligibility and authority, increments the fence, creates the sole unfinished Attempt and reserves budget. Fence all commits and effects against the exact owner, Attempt and authority revision. Neither lease substitutes for the session Run lock. Expiry means **reconcile**, not permission to replay.
- Intersect the current principal, source grant and generation, Bot and Goal authorization, exact workspace scope and trust, Agent ceiling, Harness capability and call policy. Never copy client tokens. A binding is a dependency, not permission to read or dispatch. Check live authority on admission and before protected actions, not just at handshake. Observe trust changes via explicit setters, full patches, offline edits and grant, scope, expiry or instance changes even with no RPC. Invalidate authority, block affected bindings and pending actions, cancel only their exact Runs/jobs, invalidate stale cards, reconcile, settle and release. Regrant does not resume blocked work.

### Goals, decisions and recovery

Only `draft → authorized ready → running → evaluating` permits a claim from `ready`. Evaluation can return to `ready`, enter `waiting_schedule`, `waiting_event`, `awaiting_card`, `blocked` or `budget_exhausted`, or terminate `completed`/`failed`. Pause suspends admission. Cancellation goes through `cancelling → cancelled` after cleanup. Ownership loss enters `recovering`. Late callbacks cannot revive a terminal state.

Continuous chains bounded Attempts with genuine runtime notices, not synthetic user turns. Watch persists source, event identity, cursor and dedupe key, groups related events into Episodes and returns to waiting after acceptance. No event means no inference. The existing Scheduler wakes the controller; a wake is not authorization to start an Agent.

Apply deterministic checks in order: cancel/pause/drain; lease, fence and incarnation; grants and trust; unresolved effects; settlement; versioned acceptance; remaining time and budget; StallBreaker; cards and dependencies. Only then may a model propose continuation, waiting, a card, a Routine, completion or a blocker. Revalidate before commit. Invalid suggestions fail closed. Evidence is the authorized combination of task outcomes, named checks, artifacts, confirmed delivery, external facts and Owner decisions. A Run finishing, prose, diff or ACP `end_turn` is not acceptance. A proven completion remains valid even at the budget boundary.

CampaignBudget spans Runs, retries, judging, children and dispatches. Per dimension subtract settled, reserved and uncertain amounts from the authorized limit; reserve transactionally before admission, settle once per evidence key and release only proven unused amounts. Bound attempts, model requests, tools, tokens, cost, active time, absolute deadline and concurrent/total dispatches. Waiting does not stop the deadline. Neither reconnect, restart nor an event renews a campaign. Separate provider usage, estimates and actual billing; never count cached tokens twice or price unknown usage at zero. Refuse unprovable hard caps. StallBreaker blocks at three consecutive Attempts without strictly new verified progress by default. More text, tools or plan changes are not progress. Idle waits do not count. Only new qualifying evidence or an explicit Owner decision clears the breaker.

On restart verify ownership, store binding and authority; run normal session/execution recovery; join outstanding intents, Runs, requests, jobs and outcomes; inspect effects and settle before scheduler admission. Proven non-admission is not success; observe still-active work. Unknown effects, changed targets or unaccounted spend block for inspection. Never replay an ambiguous action; retry only with proven non-execution or verified idempotency. Never recover hidden reasoning into prompts, state or Memory.

### Context, Sentinel and dispatch

**Routine sublimits.** Fixed lifetime is the default. Only a reviewed Watch contract can bind calendar windows (UTC day, Monday week or month). For each dimension reserve $\min(A_{lifetime}, A_{window}, A_{episode}, L_{attempt})$, omitting absent sublimits. Record actual spend once against the grant, original claim window and Episode. No reset across pauses or restarts. A new window does not clear uncertain spend or a stall. Timed discovery fetches at most one approved page (1–32 items) per due slot and never analyzes an empty scan. See [runtime examples](../agent-runtime.md#sentinel-limits).

**Sentinel admission bounds.** `stageCard` takes the earliest of creation + requested TTL (60–604800 seconds, default 86400), original Turn or campaign deadline and authority expiry. `publishCard` requires at least 1000 ms remaining. `withinCardLimit` counts only previously published cards in the same Session:

- **Goal:** require $N<8$, $N_H<2$ and $R_H=0$, where $N$ counts all cards, $N_H$ those at the current evidence high-water $H$, and $R_H$ rejections at $H$.
- **Direct Turn (one-shot or persistent chat):** require $N_C<2$ and $R_C=0$. Count cards and rejections only in chain $C$: `goal_id IS NULL` and `run_epoch >= root.epoch` for the Session root pinned by `bot_turn_limits`. A missing root blocks publication. Only a new explicit user input admitted after settlement starts a fresh chain; continuations and restarts do not.

A failed count or rejection check blocks with `repeated_decision_request`. `turnRemainder` subtracts answered envelopes and started tool receipts across the same direct chain from its pinned limits; unknown sends block. An answer adds neither allowance nor evidence.

**Timer and delivery bounds.** `advanceRoutineTimer` uses UTC milliseconds. With first due slot $d$, current time $t\ge d$ and approved interval $p$ (60–31536000 seconds converted to ms), admit only $s=d+\lfloor(t-d)/p\rfloor p$; next due is $s+p$. A late wake never creates a catch-up burst. `notify.NextRetry` schedules attempts 2–6 after the greater of Retry-After or the corresponding base (10 s, 1 min, 5 min, 30 min, 2 h) plus uniform jitter in $[0,10\%)$ of the base. Never schedule at or beyond expiry. One explicit final retry is possible within the seven-attempt ceiling. [Runtime rules](../agent-runtime.md#sentinel-limits).

Build actual and inspectable prompts through the same assembly path. Pin SOUL, authorized Skills and Memory per Run. Keep the system layer and fixed tool prefix stable; append dynamic progress, budget and event data at the tail and disclose MCP tools as a replaceable suffix. Bound tool results. Reuse an execution session when isolation permits; retain session-only affinity, existing cache downgrade and accounting rules. No warm-up calls, shared identities or delayed revocation for cache hits.

`show_card` initially accepts only `confirm` and `choice`. Persist `pending` with `awaiting_card` atomically; settle the Run and release slots and references. Resume only after authenticated, revision-checked, idempotent resolution against the same action digest, resources, trust and budget. A competing, expired, rejected, cancelled or invalidated response cannot execute. Recover pending decisions, not live ACP permission callbacks. `propose_routine` only proposes: separate Owner approval binds trigger, scope, harness, acceptance and budget. Material changes require reapproval. Enabled Routines generate authorized Goals; pause, block or revoke disables triggers. No bypass through wakeups or MCP. Queue redacted OS notifications and Owner-configured HTTPS webhooks with durable event IDs, bounded retries and deduplication. Delivery failure never retries business work; responses cannot grant permission.

`workspace_list` enumerates only permitted targets without activation. `workspace_dispatch` persists intent, verifies identity and capability, reserves budget, pins a target and submits once. Require explicit cold activation. `workspace_steer` fails unsupported when unavailable; `workspace_cancel` targets the exact execution. The frozen `harness` selects `lcx` or OMP via ACP (`omp`). Bound external wall time, paths, changed files and diff bytes; inspect exit status when available (never synthesize zero), ACP stop reason and independent verification. Diff checks are not sandboxing. Do not claim native tools, token budgets, steering or billing when unavailable.

`WorkspaceSpecs` keeps schemas and ordering independent of inventory. `workspaceList` accepts 1–50 items (default 20), appending entire JSON items while $\sum (|item|_{bytes}+1) \le 16384-512$, reserving space for the cursor. `WorkspaceReceipt` caps action JSON at 2048 bytes and the final list at 16384 bytes. `sentinelReceipt` also requires `window.Estimate(content) <= share` in local estimator units, not upstream BPE tokens. An oversized result is refused before committing an action. `appendDispatchNotices` appends at most eight order references within a 4096-byte tail, never to system instructions or schemas.

For each dimension, `dispatchCapacity` admits one more attempt only if $S_a<L_a$ and $Q_d\le L_d-S_d$ for requests, tools and active milliseconds (spent $S$, approved limit $L$, work-order maximum $Q$). Repeat for applicable Routine episode/window quotas; a new episode must fit the window count. The unique handoff is rechecked after Home settlement; conditional and held reservations are never both charged. `Store.ClaimDispatch` sets $D=\min(D_{goal},D_{order},D_{authority},start+Q_{ms})$ in Unix milliseconds (omit an absent authority expiry). `settleDispatchBudget` adds observed use $E_d$ once; if use or cleanup is uncertain, freeze $U_d=\max(0,Q_d-E_d)$ and block further admission, even when the arithmetic balance is zero. An unused admission with no effects spends no attempt. OMP requires explicit external fallback: zero request/tool limits are not measurements or an upstream cost cap.

`CaptureDispatchBaseline` and `MeasureDispatchChanges` compare HEAD, index and disk (including ignored paths). For each distinct changed path $p\in P$, $s_p$ is the maximum old plus new image size over changed layers (absent = 0). File count $|P|$, change bytes $\sum s_p$ and framed patch bytes $\sum (17+|p|_{bytes}+s_p)$ must each fit their limit. The frame has two 64-bit lengths and a NUL-terminated path; this is not textual diff size. Every path must match an approved path or descendant. A changed HEAD, incomplete witness or exceeded limit cannot pass. Post-run accounting is not sandboxing.

### Compatibility, consequences and validation

Use additive daemon-only Host minors, explicit grants, authenticated queries and existing command namespace, ID, sensitive intent digest and durable receipts. Identical retries replay a safe result; changed intent conflicts. Never persist Memory or prompt bodies in global receipts. Do not widen old grants or let Embedded create a second owner. Desktop stays on UDS. Guard downgrade when Bot data exist. Residency costs capacity and conservative reconciliation can require human inspection; these costs avoid an unbounded Loop, duplicate schedulers and speculative retries.

| Slice | Required evidence |
| --- | --- |
| 1. Home and leases | Private creation, CAS race, migration, concurrent enable, bounded native Turn over CLI/IPC, disconnect, restart without replay, idle/close races, selective revocation, drain, old-client isolation |
| 2. Goals | Multi-Run acceptance, cumulative budget, stall, zero-cost idle Watch, dedupe, stale fence, ambiguous-effect recovery and stable wire prefix |
| 3. Sentinel | Restart pending cards, competing answers, expiry, separate approval, revoked Routines and deduplicated notifications |
| 4. Dispatch and Desktop | Authorized native and OMP ACP delivery, unsupported steer, wall/diff limits, exact cancellation, independent verification and DT-08 |

Deferred decisions: resident quotas beyond pool limits, independent workspace Goals, Watch renewal windows, sourced Memory deletion, headless notification adapters and peer-specific accounting. These do not enable extra authority. Update the Host contract, CLI help and corresponding reference guides as each slice ships.

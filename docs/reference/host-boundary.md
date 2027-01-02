# Host boundary assertion (FA-07)

`evalapi.BoundaryReport` schema 1 binds cohort, job, trial, execution and request. `evalruntime.Manager.AssertBoundary` selects only its own interpreter by executable inode, managed cgroup and process group, then brackets `/proc` observation with pidfd/starttime checks. It records generation, UID/GID, namespace identities, cgroup resource settings, mount destinations/source identities/access modes, socket exposure, network policy, bwrap identity and AppArmor label. It neither executes a sandbox command to obtain proof nor accepts a worker report.

A report is an observation, not an authority token. Every enabled cell admission collects again. `BoundaryContext` in host `EvalOptions` enables this gate; model tool arguments cannot supply it. CLI hosts use `LCX_EVAL_REQUIRE_BOUNDARY=1` plus cohort/job/trial/execution IDs. Absent observations are UNKNOWN; negative observations are FAIL; either refuses before Cell side effects. A stale or mismatched report cannot pass schema validation. Reset produces a new process/generation; reports from earlier generations are not reused.

`AssertEvalBoundary` is an owner/session-authorized host API. No arbitrary PID query or DAP target is accepted. Non-Linux platforms return UNKNOWN rather than claiming equivalent controls. Explicit local development without this production gate preserves the existing contained Eval path; that path is not independent-UID isolation.

## Verified native orders (daemon only, Host 1.21)

Slice A is implemented with schema 0051. Use `goal.createV2`, `goal.getV2`, `goal.budget.getV2` and `bot.dispatch.{prepareOrderV2,workOrderV2,authorizeV2,startV2,revokeV2,evidenceV2}`. Re-read the frozen order, then approve its revision and digest. Execution requires execution intent; revocation requires dispatch control, not execution authority. Result inspection or receipt replay cannot start a Worker. A candidate ref is not permission to publish or modify the main checkout.

## Manual delivery and explicit checkout (Host 1.22)

`goal.createDelivery` selects delivery at creation using the checks-mode 1.21 request. `goal.createV2` retains its original meaning. A `waiting_publish` Goal exposes the pending commit and current expected tip via `bot.dispatch.merges` (detail). Approve with `bot.dispatch.merge` (execution plus intent), stop with `bot.dispatch.cancelMerge` (control), or reconcile a specific fence and evidence digest with `bot.dispatch.resolveMerge` (resolve). Neither stop nor reconciliation needs execution authority. Publication does not write the main checkout.

A live `worktree.reconciliation_required` invalidation carries no proof. On reconnect, use the read-only `worktrees.pendingApply` to recover your own outstanding namespace, command ID, state, delivery OID and proof digest without repeating the write. The original namespace must pass history verification.

`worktrees.pendingApply`, `worktrees.verifyAndApply` and `worktrees.resolveApply` require the current attachment, worktree management and Git write permissions. Approve the exact delivery OID, branch and old HEAD. On `partial` or `outcome_unknown`, inspect the original checkout. Resolve using the original namespace, command ID, state and proof digest plus a distinct resolution command ID. Resolution never runs Git or consumes a new receipt slot.

## Single-slot delegation (Host 1.23)

`bot.delegation.prepare / list / authorize / revoke` use Exec, Detail, Exec and Control respectively. Review the exact revision and digest, including the baseline and external route. A live envelope lets a 1.23 client authorize a continuous V2 Goal with `goal.authorize`; it does not itself start a run. Pausing stops admission. Explicit `goal.resume` at 1.23 revalidates the envelope before resuming the same episode. `goal.budget.updateV2` needs both Goal management and authorization, the signed digest and exact before/after caps. Query the current revision again after a conflict.

`worktrees.dispatchHolds` needs an attached workspace, daemon detach, execution read and worktree management. `worktrees.resolveDispatchHold` additionally needs durable receipts and dispatch resolution, not Git write or execution intent. Verify the stopped tree, clean checkout and closed external session before submitting the listed fence and digest. `hub.respawnDriftedTask` requires the parent session, Hub control/view, session read/write and start authority in addition to the attached command grant. It compares the parent Task State version, child, unit and contract revision.

## Dispatch batches (Host 1.24)

`bot.dispatch.startBatch` is a global Exec command with a command ID. `DispatchStartBatchRequest` binds `botId`, `bindingId` and 1–8 distinct `slots` (`slotNo` 1–8, `orderId`, `expectedRevision`, `expectedDigest`). Set `external` for OMP; the daemon checks the actual harness and external permissions. `DispatchBatchResult` replays the original queued `batchId` and slot-to-dispatch mapping, not fresh execution results. Use the existing dispatch controls for one slot and Goal or envelope revocation for group-wide withdrawal. Older clients retain single-order dispatch.

## Roster (Host 1.25)

`bot.roster.appoint`, `clone`, `update` and `archive` require Exec and a durable command ID. Retry with the original ID for the recorded receipt. `clone` copies configuration, not history or authority. Mutations of an existing seat compare `expectedRevision`. `bot.roster.list` requires Detail and pages a single authorized binding. Only 1.25 clients can approve seat management or a non-disabled cognition ceiling.

For `checks`, show the Owner `OrderReceiptV2.baselineStatus` and the full `WorkOrderV2.baselineAcceptance` observation (`green`, `not_green`, or `unknown`, with `baseOid`, `checkSetDigest`, `approvalEpoch`). These are response fields, not client assertions. When `noBusinessAcceptanceCriterion` is true, display **no business acceptance criterion** instead: there is no baseline or Acceptance certificate.

## Private assistant and conversations (daemon only, Host 1.20)

- `lcx bot soul get BOT` / `update BOT --file PATH --expect-digest DIGEST` manage `SOUL.md` (8 KiB). `lcx bot skill list BOT`, `get BOT NAME`, `put BOT NAME --file PATH (--create | --expect-digest DIGEST)` and `delete BOT NAME --expect-digest DIGEST` address only `skills/NAME/SKILL.md` (128 KiB) inside the Home. `bot.soul.get/update` and `bot.skill.list/get/put/delete` reuse `bot.memory.read.v1` / `bot.memory.write.v1`. Creation uses an explicit empty digest; updates and deletes must match the current SHA-256. Private text grants no tool, script or workspace permissions. Background work never edits identity or memory on the user's behalf.
- `bot.chat.list/history/create/send/archive/delete` require `bot.interact.v1` and `bot.memory.read.v1`; deletion additionally requires `bot.manage.v1`. The first send creates `main`, which cannot be archived or deleted. Side chats pin their optional binding at creation. Archive before deleting at the current revision; Session privacy fences govern cleanup. History exposes visible conversation and public tool summaries only. Card and routine links require their respective read grants.
- Every `bot.chat.list` page reports `busy` for the Home's single execution slot, including pending turns and reserved Goal or Routine attempts. Only explicit `false` indicates idle; older 1.20 daemons may omit the field. Only an admitted, visible persistent conversation supplies `runningChat`, even off-page. Other work reports occupancy alone. A waiting card does not itself occupy the Home slot; admission still checks the selected conversation.
- The 1.15 single-turn methods remain available. After disconnect, reconcile the original command address and read history instead of resending with a new ID. Continuous work starts with a draft; the Owner reviews the contract, enables continuous mode and authorizes it explicitly. Notifications reuse 1.17. Webhooks take only a `LCX_NOTIFY_*` variable name; secrets stay in the daemon.

## Managed Goal control (daemon only, Host 1.16)

Use `lcx goal help` with the enabled Bot issuer. `create` saves a draft with acceptance and finite limits; `authorize` starts it. `status`, `attempts`, `decisions`, `evidence`, `budget` and `effects` read current facts with `goal.inspect.v1`. Use the latest Goal revision for `pause`, `resume`, `cancel`, `continuous set`, budget increases and effect reconciliation. Enabling a session or raising a limit does not start it. Management needs `goal.manage.v1`; authorization and resume also require `goal.authorize.v1`, interaction and Memory read. Reuse the original namespace, command ID and arguments after disconnect. An unknown outcome calls for inspection, not a new command. Receipts contain no prompt or answer. Existing clients obtain no new grants.

## Sentinel (daemon only, Host 1.17)

Use `lcx card help`, `lcx routine help` and `lcx notification help` as the enabled Bot issuer. Existing clients gain no permissions. Read the current display, action, revision and digest before answering; `decision` shows consumption and `continuationTurnId` for a resumed direct Turn. Inspect `routine proposal` before `approve`, then review the new revision before `enable`. A material change requires a new proposal. Acknowledgement, execution, acceptance and delivery are separate facts. Preserve command namespace, ID and exact parameters on retry.

Channels are opt-in. `system` uses the local macOS or Linux notification service. For `webhook`, use a public HTTPS endpoint with a simple non-secret route, no credentials, query string, fragment, redirect or proxy. `--secret-env` names a daemon environment variable matching `LCX_NOTIFY_[A-Z][A-Z0-9_]{0,63}` with at least 32 bytes; never pass the secret. The signed JSON POST contains only `schemaVersion` (1), `eventId`, `deliveryId`, `type`, `occurredAt` and `expiresAt`. Verify `LumenCortex-Signature` as `v1=` plus lower-case hex HMAC-SHA256 over `v1\n` + `LumenCortex-Timestamp` (Unix seconds) + `\n` + `LumenCortex-Delivery-Id` + `\n` + raw body. Check time and deduplicate `Idempotency-Key` (delivery ID). A 2xx means endpoint acceptance, not a human decision. Never approve anything via a webhook response.

## Cross-workspace control (daemon only, Host 1.18)

`lcx dispatch --help` lists 18 operations. Use `--request -` with a single JSON object. `workspaces` lists scoped bindings, not grants. `harnesses` does not launch processes. `probe` may start OMP and confirms the selected model and mode only for that probe. `prepare` freezes a work order, `authorize` binds its revision and digest, and `start` uses that exact binding and work-order reference. `ready_only` requires an already open workspace; `managed` permits private activation of the existing identity. An explicit `harness` must match `lcx` or `omp` as granted. `instruction` submits text for native `steer` by reference. `cancel` is a request, not cleanup evidence. `resolve` cannot replay effects or grant execution.

Desktop's global Muse page uses `GetMuseAccess` and `MuseCall` over the authenticated control connection, including when no project is open. Default grants exclude private management. Changing connection or effective capabilities invalidates the previous view. On a lost durable response, reconcile the original namespace and command ID; never resend a permission callback. A live OMP decision is scoped to one permission ID, Run, epoch and fence and is not a Sentinel card.

## Harbor 0.25.0

The installed `BaseEnvironment` and `DockerEnvironment` have no versioned host assertion. `UnifiedExecutionMixin` requires `boundary_schema_version=1`, a trusted `assert_boundary(binding)` method and a fully validated report before setup and before each Eval-enabled executable invocation. It also enables Core's fresh Cell gate. An old method returning None, arbitrary truthy value, container-side `exec` result or config flag is not sufficient. Eval OFF leaves canonical setup/run unchanged. No compatible Harbor host provider is claimed or installed by this change; Eval ON refuses on actual Harbor 0.25.0.

## Exercised evidence

Workspace `bench/evidence/cognitive-agent-execution-platform-20261108/raw/`:

- `boundary-linux-first.*`: real Ubuntu Python interpreter identity, cgroup, six namespace separations, mounts/socket inspection; reset changes process generation; foreign-owner query denied; same-UID Cell refused before a file write. Race enabled.
- `boundary-local-contract.*`: malformed/incomplete/stale/context-mismatched reports rejected; existing macOS identity/revocation scenario passes. CLI package compiled but selected no tests.
- `boundary-adapter-contract.*`: three rejection/opt-out contract cases.
- `boundary-harbor0250-real.*`: actual installed DockerEnvironment rejects schema v1 absence; no containers, Trials or model requests.
- `boundary-real-manager-smoke-corrected.*`: standalone real Manager runs Python `print(42)` and writes its private file with the development gate off; the same side effect is refused when the boundary is required. Both managers dispose successfully. Earlier smoke failed because its driver had not created the required workspace; the failed receipt remains preserved.

The current VM's report is **FAIL**, not deployment PASS: worker and host both have UID 1000, public bwrap is used, and `apparmor_restrict_unprivileged_unconfined=0`. Its non-empty AppArmor label only establishes observed profile attachment (`lc-bwrap-userns (unconfined)`); it does not establish caller isolation or an enforcing confinement profile. FA-01 must supply genuine identity separation and a verified deployment before an overall PASS is possible. No AppArmor or host configuration was changed for FA-07.

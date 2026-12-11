# ADR-0025: Subagent launch, recovery and result delivery

- **Status:** Accepted architectural direction; implementation and independent verification are tracked separately.
- **Baseline:** the integrated E1 commit `017488f`. Schema at that baseline: 0017.
- **Later lineage (header note only; the decision text below is unchanged):** the Core 2.0 unified trunk carries schema 0032; migrations 0018–0032 were added after this baseline, alongside post-RC3 work such as the CR-19 worktree/vault safety fixes and 0031 Host command receipts. This note does not amend the decision.
- **Authority:** the Core planner's SR-00..SR-06 decisions and Q12..Q19 ruling, 2026-11-29. This record does not approve a release or the pending ADR-0024 specification revision.

## Ownership and lifetime

A Session, not a process ID, owns its execution contract. A new execution obtains a new Run ID and monotonically advancing Session epoch at `BeginRun`. The terminal write and the resulting notification must compare against the owning epoch in the **same SQLite transaction** as their side effects. A stale writer cannot settle its successor. The OS run lock and worktree lease serve different purposes: neither replaces the durable epoch. A stored PID never grants authority to signal a process.

A synchronous child is scoped to its parent's Run; a deliberately background child belongs to its parent Session. An ordinary conversation turn can leave explicitly backgrounded work running. An explicit Run stop cancels that Run's Jobs. Session cancellation, revocation and deletion cascade under the appropriate owner and lease checks. `waiting_gate` is not a successful completion or implicit user stop. A surviving Job must retain the protection needed to keep its workspace from being removed or applied underneath it. For Core shutdown the host needs an inventory of active Runs and Jobs before confirmation and bounded drain. A crashed Engine's queued work is not adopted; uncertain executed effects are not replayed.

## Launch and recovery

Persist a Session-scoped, immutable launch contract: role, child mode, model identity, requested/effective Effort and its source, tool and write ceilings, cognition posture, remaining budget, absolute deadline, workspace or worktree, parent and spawn reference. Reuse `sessions` for the contract/epoch, `session_relations` for the spawn edge, and checkpoints for observable Run events. A spawn retry resolves to the same child only when the identity **and contract** match. Child creation, relation and contract must commit together; an uncommitted worktree requires compensation. No independent `agent_runs` state machine. Missing relation or unverifiable legacy contract fails closed.

Before any recovery execution, hold the child's Run lock and apply the same concurrency and worktree admission as Start:

1. **Quiesce:** establish that the predecessor and its managed process groups can no longer act. If this cannot be established, do not launch.
2. **Reconcile:** classify persisted requests and tool executions; an admitted request without an answer is not evidence of non-delivery.
3. **Settle:** use the existing execution and cognition settlement paths; preserve recorded terminal results. Do not replay a completed tool.
4. **Inspect:** consult externally observable pre/post evidence appropriate to the operation. Append the inspection result without overwriting the original unknown outcome. An uninspectable external write needs host disposition.
5. **Classify:** verify workspace identity, parent authority, remaining budget, deadline, retention and tombstone. Refuse unresolved side effects, permission widening, missing authority or expired budgets. No automatic recovery of idle parents or children. The default five fault recoveries are not five fresh budgets; ordinary first starts are not charged as recovery.

The child may only maintain or narrow its execution contract on resume. Model suggestions are not authorization. A newer global activation does not raise cognition; a new response step does not replenish the shared six-request availability-recovery allowance. Protocol adaptation is separately bounded. The initial foreground interval counts toward a command's total lifetime.

## Delivery and stable context

Extend the existing TaskMark / Task State ledger rather than introducing Outbox/Inbox or treating worker messages as a second lifecycle ledger. Commit a terminal transition with its stable notification identity and state version. Re-delivery uses the same ID. Bind ACK to the actual admitted request; observation of delivery is **not** disposition of the result. Pulling, accepting or otherwise disposing a result must be idempotent and independent of duplicate notices. A completed child is never re-executed to retrieve a result.

Use one durable Runtime Notice source for E4 and SR-04 and record its origin in the actual RequestEnvelope. Record stable context baselines by epoch; append notices through the durable transcript, not an ephemeral suffix reconstructed just for a request. Preserve the immutable prefix of unchanged inputs and report observed shape changes without claiming provider-side cache hits. Notifications update an idle parent's state without making a model call. Raw model-private reasoning, credentials and provider echo data are neither launch-contract fields nor recovery or delivery evidence.

## Compatibility and acceptance

Each schema step must upgrade real earlier schemas transactionally, roll back a failed upgrade, and refuse a downgrade that would discard live authority or a delivery obligation. Pruning ordinary checkpoints must not remove the only surviving contract or result. Deletion must fence late arrivals and respect privacy dependencies. New semantics must be exercised against two Engines and on restart, including duplicate spawn, old-epoch writes, crash during a tool, a lost ACK, conflicting leases, budget exhaustion, revocation and deletion. A compiled artifact is not an OS process test, and the accepted direction is not evidence that these cases pass.

Format 23 records the native child's parent, admitted dispatch (when applicable), agent, primary route, role digest and workspace at reservation. A read-only borrower does not become the worktree owner. First launch is limited by the recorded tools, budget, deadline, cognition, eval, effort, sampling and cache settings. Neither the relation, the tool list nor the role digest authorizes a launch. The contract contains no objective, raw instructions or provider credentials. A legacy native reservation without a verifiable basis cannot start; an ordinary Hub association is not a native reservation.

Compatibility: a contract recorded before the model route was fingerprinted stays inspectable with its recorded facts, but it carries no route digest and never acquires a launch grant at first start. A child whose route no longer matches the reservation, or whose agent is no longer eligible for its launch kind, is refused before any request. The route digest covers the candidate models, their upstream identity, endpoint and cache policy, and the reasoning efforts; it never stores a credential reference, header or raw endpoint.

`wait_subagent` and the subagent tree observe a child: a durably running child is reported active even when this Engine does not own its run, but observation grants no stop or lease authority. A running row whose owner has died is unsettled evidence that needs ordinary reconciliation, not replay.

Explicit reconciliation: `ReconcileNativeChild` settles the database residue of one interrupted or stale-running native child of the named parent, in one transaction. It appends the unanswered tool results, marks the request and execution unknown, and reports advisory facts. It sends no request, runs no tool, cancels no job and grants no Resume. A child with a queued, running or unknown job is reported as needing repair. `reconciled` classifies database residue only and is not permission to start another Run. Unknown requests remain potential exposure, not proof of non-delivery. Unknown tool effects require inspection; recovery budget and Resume admission remain separate.

Opening a fresh Engine also leaves a stale-running native child alone while it has Jobs in `queued`, `running` or `outcome_unknown`. The explicit call reports `needs_repair`. A free Run lock is not proof that a Job has stopped. Ordinary abandoned root Sessions and native children without unsettled Jobs retain their existing startup reconciliation.

After reconciliation, a host can call `ListNativeChildUnknownEffects` with the parent, child, current Run ID and epoch. Each page contains only execution IDs, original Run IDs when known, tool names, argument digests and a flag for recorded pre-state. Previous Runs' unresolved effects still count. A zero limit selects 32 entries; the maximum is 100. Pass `Next` as `After` for the next page and stop when `Next` is zero. Each call checks the Run, Jobs, outstanding admissions and fences again. An empty page is not proof that a request was never sent. The view neither inspects the workspace nor issues a verdict or a grant to retry.

### Inspecting an effect

`InspectNativeChildEffect` takes one execution ID from that inventory and a Host command ID. It pins the child's Run/epoch, parent and fences under its Run lock, samples outside the SQLite writer, and checks the source again before appending the result. A managed worktree must still be registered to this child and available for exclusive observation. Format 24 records a bounded witness with new native file and workspace admissions. A legacy digest alone cannot recover the pre-state. A file observation compares confined relative targets, existence, mode and content; a workspace observation compares branch, HEAD, index, tracked, untracked and ignored content. An unsupported or incomplete sample is `unverifiable`. Neither `unchanged` nor `changed` determines whether an operation succeeded. No Git repair or tool replay occurs.

A spawn is observed from its original execution, claim, relation, launch contract and durable child phase; a reservation does not establish first start. No external MCP call is probed: without a verifiable receipt it needs Host disposition. `ObserveNativeChildRead` reads a matched request/call result without creating an inspection record. An interruption marker is not a completed read. A completed native child is never restarted.

Format 25 protects completed `effect.inspect` and `effect.review` records in `hub_commands` from updates and ordinary command retention. `GetNativeChildInspection` and `ListNativeChildInspections` return body-free summaries; the latter pages by command ID (default 32, maximum 100). `ReviewNativeChildEffect` appends an acknowledgement, repair request or authorization request for a particular inspection. Retrying the same command returns its original result; reusing its ID with different intent is rejected. The original `outcome_unknown` and Session status remain unchanged. A Host disposition is **not** Resume, nor does it widen the child's contract.

### Continuing an interrupted child

`RecoverNativeChild` is an explicit Host command bound to the parent, child, previous Run and epoch. Resume keeps the child identity and its verified model, role, workspace and authority. A still-delegated execution agent may resume read-only; it cannot acquire new tools. The request includes a bounded list of removed tools. A completed child is not resumed: Restart or Re-explore creates a successor instead. Repeating a committed command returns its original receipt.

`resume_subagent` requires a live, authorized parent tool dispatch; the relation alone cannot start a child. A parent cannot issue `AuthorizeNativeChildRecovery` or confirm a changed checkout. After the default five fault recoveries, the Host may authorize one additional fault recovery for the exact command. A changed worktree requires confirmation of its current digest. Neither authorization extends the absolute deadline or refills the shared availability budget. The read-only recovery plan never starts a worker.

Formats 26–30 record observed prefix changes, recovery, notification delivery, Host grants and worktree confirmation, respectively. Synchronous and supervised starts share Engine capacity; native children, including resumed children, share their parent's slots across Engines using the same local state. Reaching a limit returns an error before creating a child or writing a recovery admission. A request ACK is evidence of admission, not a claim of transport success, cache hit or result consumption.

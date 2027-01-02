# Data model

This document describes conceptual and persistent state.

## Managed Goals (Home database)

`goals` binds a private control Session, immutable acceptance and authority revision. A Continuous goal reuses one Episode and Session. A Watch commits a cursor and deduplicated inbox together; each event gets an isolated Episode. The session switch never grants execution. `goal_attempts` contains the single unfinished reservation and a monotonic fence. Native Run evidence, effect inspections and the campaign ledger determine a durable decision, not a client acknowledgement. A missing or uncertain effect blocks replay. Owner resolution records an observation, not a retry. See [managed limits](agent-runtime.md#managed-goal-limits-current-go-runtime).

## Pending decisions and Routines (Home database)

For windowed or Episode-capped Routines, `routine_usage` links each attempt to its grant, Episode and original UTC window. Reopening a Home, re-enabling a grant or rolling over to another window never overwrites the lifetime campaign or releases unresolved consumption.

A card is staged with its tool result. Only a settled, clean wait publishes it. A direct Turn stores `awaiting_card`; Goals project this state from `paused` plus reason `awaiting_card`. A decision and its optional single continuation commit together. A resumed direct Turn takes a new fence and epoch within the original Session, not a fresh allowance. Privacy withdrawal removes the display and choice. An immutable Routine proposal is distinct from its grant and activation; a grant pins the exact source, scope, acceptance and lifetime limits. Independent notification deliveries refer to one event and channel revision. An uncertain send never repeats the business transition.

## Dispatch ledgers (0046–0047)

0046 keeps work orders, execution grants, unique dispatches, waits, instructions, receipts, events, outbox and reservations in Home. 0047 keys Target tickets by Home incarnation and dispatch ID, recording the effect boundary before execution and result publication. Recovery inspects the original identity only; even cancellation before Start leaves a tombstone. Retrying an ACK after Home settlement cannot double charge. Downgrade guards preserve populated replay barriers.

For each dimension, `dispatchCapacity` admits one more attempt only if $S_a<L_a$ and $Q_d\le L_d-S_d$ for requests, tools and active milliseconds (spent $S$, approved limit $L$, work-order maximum $Q$). Repeat for applicable Routine episode/window quotas; a new episode must fit the window count. The unique handoff is rechecked after Home settlement; conditional and held reservations are never both charged. `Store.ClaimDispatch` sets $D=\min(D_{goal},D_{order},D_{authority},start+Q_{ms})$ in Unix milliseconds (omit an absent authority expiry). `settleDispatchBudget` adds observed use $E_d$ once; if use or cleanup is uncertain, freeze $U_d=\max(0,Q_d-E_d)$ and block further admission, even when the arithmetic balance is zero. An unused admission with no effects spends no attempt. OMP requires explicit external fallback: zero request/tool limits are not measurements or an upstream cost cap.

`CaptureDispatchBaseline` and `MeasureDispatchChanges` compare HEAD, index and disk (including ignored paths). For each distinct changed path $p\in P$, $s_p$ is the maximum old plus new image size over changed layers (absent = 0). File count $|P|$, change bytes $\sum s_p$ and framed patch bytes $\sum (17+|p|_{bytes}+s_p)$ must each fit their limit. The frame has two 64-bit lengths and a NUL-terminated path; this is not textual diff size. Every path must match an approved path or descendant. A changed HEAD, incomplete witness or exceeded limit cannot pass. Post-run accounting is not sandboxing.

**Implemented: Slice A (0051, Host 1.21).** [ADR-0030 §2.1](../adr/0030-verifiable-delegation-seats-and-merge-gates.md) separates physical accounting from delivery. `repository.MeasureDispatchWitness` classifies changes against the approved base $H_0$ and the final checkout. `repository.SealCandidateTree` uses an isolated index to construct commit $C$ and requires exact equality of literal paths, modes and blob IDs, including deletions:

$$
T=\operatorname{Tree}(C),\qquad \Delta(H_0,T)=\Delta_{\mathrm{deliverable}}.
$$

`session.Store.CachedBaselineAcceptance` reads the observation from the digest-bound `bot_work_orders.spec` in the same Goal and binding. Reuse requires the exact base OID, Acceptance check-set digest and approval epoch. A missing or stale observation is `unknown`, never `not_green`. `evaluator.CandidateVerification.VerifyCandidate` binds fresh Guard and, when configured, Acceptance evidence to $C$. `session.Store.IssueCandidate` records `verified` and `candidate_pin/issuing` together. `RunSupervisor.ReconcileDispatch` checks the original completed Run and the direct ref. It may create a missing ref only under current authority. A conflicting or symbolic ref stays untouched and settles `blocked/outcome_unknown` with measured usage. `session.Store.RecordDispatchResult` commits `pinned`, confirmation and the successful receipt together. Recovery never starts another Worker.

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

## ContextEpoch Base Sequence (0056)

[`0056_context_base_seq.sql`](../../internal/migrate/sql/0056_context_base_seq.sql) adds nullable `sessions.context_base_seq INTEGER NULL CHECK(context_base_seq>=0)`. It records the inclusive transcript floor for `ContextEpoch` state-head reuse, distinguishing an active version `0` epoch from an uninitialized or invalidated legacy pin (`NULL`). `Store.AppendAnchoredAnswer` commits the new version and answer sequence in the same transaction as the accepted answer; downgrade (`0056_context_base_seq.down.sql`) refuses to drop the column while any row has a non-`NULL` `context_base_seq` (including `0`).

## State domains

LumenCortex deliberately separates:

1. Cognitive state,
2. Session/execution state,
3. Workflow state.

Workflow state is persisted through Session metadata rather than a second database subsystem.

## Cognitive Graph state

Conceptual graph snapshot:

```json
{
  "version": 1,
  "nodes": {},
  "edges": {},
  "metadata": {}
}
```

## Node

Common fields:

```json
{
  "id": "node_...",
  "kind": "belief",
  "title": "Submission does not deduct inventory",
  "body": "...",
  "tags": [],
  "status": "active",
  "trustZone": "model_inferred",
  "grade": "static",
  "createdAt": "...",
  "updatedAt": "...",
  "version": 1,
  "metadata": {}
}
```

Optional fields include:

- `evidenceIds[]`,
- `childIds[]`,
- `unresolved[]`,
- `source`,
- `observedAt`,
- `ttlMs`,
- `contentHash`,
- `sourceVersion`,
- `validity`.

## Edge

```json
{
  "id": "edge_...",
  "from": "node_a",
  "to": "node_b",
  "type": "depends_on",
  "weight": 0.9,
  "createdAt": "...",
  "metadata": {}
}
```

Current relation vocabulary includes:

```text
depends_on
derived_from
relates_to
supersedes
abstracts
invalidates
contradicts
verifies
causes
calls
affects
```

## Evidence grade

Evidence grade represents provenance/verification level, not model probability.

| Grade | Meaning |
|---|---|
| `hypothesis` | unverified reasoning |
| `static` | supported by source/static evidence |
| `tested` | supported by a test |
| `runtime` | observed in runtime state |
| `reproduced` | independently reproduced |

A belief or negative node above `hypothesis` must cite evidence.

An evidence node cannot use `model_inferred` as its trust zone.

## Session

A durable Agent Session conceptually contains:

```json
{
  "id": "session_...",
  "createdAt": "...",
  "updatedAt": "...",
  "status": "running",
  "provider": "generic",
  "model": "qwen3:4b-instruct",
  "goal": "...",
  "messages": [],
  "steps": [],
  "metadata": {},
  "usage": {}
}
```

Persisted Session data includes:

- complete message history,
- Agent step records,
- tool calls,
- global step numbering,
- cumulative usage,
- context-history snapshots,
- promotion history,
- recent observation IDs,
- final/error status,
- Workflow snapshot when active.

Core-owned keys of `metadata` (hosts cannot write them): `runtime` (worktree binding), `subagent`
(child provenance: `parentSessionId`, `mode`) and `import` (provenance of a session an OMP import
created: source, OMP session id, path, SHA-256 and size of the imported bytes, conversion counts;
ADR-0011). An imported session is an ordinary idle session; its transcript ends with an `imported`
row and carries no hidden reasoning.

## Workflow snapshot

Stored under `session.metadata.workflow`:

```json
{
  "version": 1,
  "definition": {
    "id": "verified-code-fix",
    "actions": {}
  },
  "currentAction": "verify",
  "facts": {
    "tests": {
      "failed": true,
      "passed": false
    }
  },
  "factSources": {
    "tests.failed": {
      "source": "tool",
      "tool": "bash",
      "step": 1,
      "outcome": "baseline-fails"
    }
  },
  "history": [],
  "status": "running"
}
```

Workflow state is compact task-control state. Large evidence remains in Session messages and/or Context Graph observations.

## Agent step

A step persists enough runtime evidence to reconstruct the run:

- step number,
- timestamp,
- focus,
- selected cognitive context IDs,
- context token use,
- promotion ID,
- finish reason,
- assistant content,
- tool-call summaries,
- optional ingest stats,
- Workflow summary when active.

## Cognitive commit

```json
{
  "id": "...",
  "message": "...",
  "parents": ["..."],
  "createdAt": "...",
  "graphHash": "...",
  "diff": {
    "operations": []
  },
  "metadata": {}
}
```

Cognitive commits store diffs rather than a complete graph snapshot per commit.

Sparse SQLite checkpoints are persisted approximately every 50 first-parent commits to bound reconstruction cost.

## SQLite persistence

Canonical file, in the state directory Core chooses for the workspace (ADR-0016):

```text
$XDG_STATE_HOME/lumencortex/workspaces/<name>-<hash>/lumencortex.db
```

`$XDG_STATE_HOME` applies when it is an absolute path; otherwise the directory is
`~/.local/state/lumencortex/workspaces/<name>-<hash>`. `<hash>` is the first 16 hex digits of the
SHA-256 of the workspace's canonical path. A database an earlier build left in
`<workspace>/.lumencortex/lumencortex.db` is opened in place (legacy mode) until an external one
exists. `metadata.workspace_binding` ties the database to its workspace. Below, the
file names (`db.lock`, `bind.lock`, `backups/`, `checkpoint.pending`) are relative to that state directory.

WAL companions:

```text
lumencortex.db-wal
lumencortex.db-shm
```

Important logical table groups:

### Cognitive graph

- `graph_nodes`,
- `graph_edges`.

### Cognitive Git

- `cognitive_commits`,
- `cognitive_refs`,
- sparse checkpoint storage.

### Sessions

- `sessions`,
- `session_messages`,
- `agent_steps`,
- `session_context_marks` (format 35, [ADR-0027](../adr/0027-anchorfold-light-context-architecture.md)).

#### Probe marks and frozen intervals

[`0035_session_context_marks.sql`](../../internal/migrate/sql/0035_session_context_marks.sql) is an append-only `STRICT` ledger. The owning `session_id` cascades on deletion. `(session_id, revision)` orders transitions; `(session_id, cause, ordinal)` prevents duplicate writes. `CommitToolResult` checks the run and epoch, expected revision and execution binding before committing the probe, tool result, execution settlement and source links together. `open_seq` identifies the probe; `[from_seq, through_seq]` is inclusive. `close` ends before its own assistant group. Reset appends a `reset` barrier. `WorkingTokens` remains in `task_states` and `task_state_inbox`. Downgrade refuses a nonempty ledger.

For each complete segment, `Loop.closeProbe` requires $\Delta_{\mathrm{fold}}=T_{\mathrm{raw}}([s_{\mathrm{from}}..s_{\mathrm{through}}])-T_{\mathrm{anchor}}\ge8{,}192$ local `window.Estimate` units: public physical rows minus the whole anchor message, excluding live echo and pixels. A `fold` is immediately active; a confirmed `candidate` waits for watermark pressure. Both freeze format v1 UTF-8 `anchor` (≤1,024 bytes), `anchor_digest` (SHA-256) and `witness_json` (valid JSON, ≤4,096 bytes, at most eight execution references). They never overwrite `session_messages`.

`fold_source` links `source_revision` to indexed `target_session_id` without a cascading target foreign key. Projection and admission suppress content for missing targets or session and individual source fences on those targets. Privacy purge removes the victim's own marks and scrubs surviving dependent labels, anchors, digests and witnesses to `withdrawn`. Retaining physical coverage prevents fallback to raw text. This is the only in-place erasure exception. `Patch.Abandon` commits with `completed` or rolls back with it; only candidate activation can commit separately.

### Retrieval

- `search_documents`,
- `symbols`,
- FTS5 `node_fts`.

### Runtime

- `journal`.

### Request provenance and approvals (schema v6, ADR-0018)

- `request_envelopes` — one row per provider request (`admitted` → `answered | failed | unknown`): ids,
  purpose, bounded visible-part refs, epochs and digests, never a body. Cascades with its Session.
- `derived_origins` — dependency edges (`kind = message | file | child_session | artifact`) and side-effect
  execution records (`kind = execution`);
  the execution row carries `admitted` → `completed | failed | outcome_unknown` and `lineage_complete`.
  Cascades with the consumer Session; source columns are plain references, so deleting a source keeps the edge.
- `source_fences` — host-owned revocation tombstones; no foreign key, so they survive Session deletion.
- `check_approvals` — host-owned approvals of check definitions and constraint bindings; no foreign key.
- `eval_results` gains nullable `episode_id`, `pre_fingerprint`, `post_fingerprint`, `spec_digest`,
  `approval_epoch`, `episode_status`; legacy rows keep NULL and never satisfy a gate.

Legacy sessions are not backfilled: they hold no envelope or edge and never read as complete lineage.
`run_id` columns are nullable and absent from `sessions`; the runtime draws the id per Start. `Store.Reconcile`
settles admitted requests to `unknown` and admitted executions to `outcome_unknown` (`lineage_complete = 0`),
idempotently and without executing or resending anything.

### Schema version and migration

`PRAGMA user_version` is the only schema version. The Go runtime applies numbered migrations (`internal/migrate/sql/NNNN_*.sql`, currently `0001_v1.sql` through `0006_provenance_and_approvals.sql`) in order, each in one transaction that also sets `user_version`; a gap in the numbering opens no database. A database newer than the binary is refused with `ErrSchemaTooNew` and nothing is written.

- `<state>/db.lock` is the schema lock. Every open Engine holds it shared; a migration or downgrade holds it exclusive, so other processes must close the workspace first. Waits follow the caller's context and last at most 30 s, then `ErrDatabaseInUse`. The kernel drops the lock when a process dies. Per-session run locks are separate.
- Before a change the runner writes `backups/lumencortex.db.v<N>.<UTC>` with `VACUUM INTO` (as `.partial` until complete). Provider reasoning (`reasoning`, `reasoning_content`) is removed from the copy with `secure_delete` before it is renamed, so no backup stores it. Leftovers of an interrupted attempt — the `.partial` copy and the `.partial-journal` (or `-wal`/`-shm`) a crash during the scrub leaves, which still holds the original pages — are deleted under the exclusive lock.
- `checkpoint.pending` is written and fsynced before the first migration. A database that held reasoning is rebuilt with `VACUUM` after the last migration, then the WAL is truncated (`wal_checkpoint(TRUNCATE)`); the marker is removed only when SQLite reports the checkpoint complete. A later Open under the exclusive lock finishes whatever a crash or a blocking reader left undone.
- `lcx db downgrade --to <N>` takes the exclusive lock, backs up, and runs numbered `down/NNNN_*.down.sql` files newest first in one transaction. Version 1 has no down file: `--to 0` is refused and the database is unchanged.
- Legacy Node databases are not supported and are never migrated. A database below the supported version that holds a table only the Node runtime creates (`graph_nodes`, `graph_edges`, `cognitive_commits`, `cognitive_refs`, `cognitive_checkpoints`, `repository_state`, `search_documents`, `symbols`, `node_fts`) is refused with `ErrLegacyNodeDatabase` before the journal mode, a backup, the marker or any migration touches it; start a new state directory. Go has no FTS5 support.
- Refusals (`ErrLegacyNodeDatabase`, `ErrSchemaTooNew`, a refused or no-op `db downgrade`) leave the database file and its WAL byte-identical. When a WAL exists the version is read through a read-only connection, because the last read-write connection to close would checkpoint the WAL into the main file and delete it; SQLite may create the derived `-shm` index.
- Until the Node runtime is removed, it refuses a database whose `user_version` is 1 or greater, before it writes anything, so it can never write to a database Go has migrated.

### Local daemon state

`lcx daemon` keeps its persistent state in the profile state directory (`--state-dir`): `clients.json` (client identities, grants and revocations), `global_receipts.db` (the global control receipt domain: command namespaces, global command receipts, workspace receipt continuity and cleanup obligations) and `receipt_hmac.key`. Each workspace keeps its own command receipts in its `lumencortex.db`.

- One daemon owns a state directory at a time. It holds `<state>/daemon-state.lock` exclusively from startup until it stops, independently of the runtime directory and endpoint: a second daemon is refused with `ErrDaemonStateInUse`. The kernel drops the lock when the owner dies. This proves exclusive access, not resource cleanup. `lcx daemon client` commands do not take the lock or run crash recovery; `client revoke` is principal-scoped and can run while a daemon serves.
- `workspace.close` and `mcp.config.update` record obligations before touching the Engines they may affect. `cleanup_pending` keeps its unresolved slot until the owner proves completion (or proves no cleanup began), including waiting for detached MCP clients and Engine teardown. Ordinary ACK, receipt settlement and GC cannot release that obligation. The last verified release preserves a recorded result; without a result the receipt becomes `outcome_unknown`. If the owner disappears before completion can be recorded, or a legacy receipt has no verifiable owner, the successor preserves `cleanup_pending` and its quota. Reconcile with authorized, owned-resource evidence; restarting again or deleting receipt state is not proof.
- Pruned workspace receipt history remains readable only while the global DB retains a verified proof for the original principal, workspace store, incarnation and receipt sequence. Retention keeps at most 4,096 such proofs without retaining their command namespaces. Missing, expired or invalid proofs require reconciliation; no historical proof allows command replay.

Restoring from a backup: the workspace databases and `global_receipts.db` are separate SQLite databases, a backup of both is not one atomic snapshot, and no exactly-once guarantee spans them. The receipt continuity fence answers `RECONCILIATION_REQUIRED` to a workspace database restored to an earlier backup or rebuilt while the daemon state keeps its history, and to a `global_receipts.db` deleted while a workspace keeps its history. It cannot detect a restore of both to a mutually consistent earlier point. After such a restore, before any client reconnects:

1. Disconnect every consumer and stop the daemon (`lcx daemon stop`).
2. Restore the workspace databases and the daemon state directory.
3. Revoke, in the restored state, every client identity that existed when the backup was taken: `lcx daemon client revoke <clientId>` (the daemon may stay stopped). A fresh handshake alone does not help: the restored state hands the same client its old command namespace back.
4. Check the result: `lcx daemon client list` shows each old identity `revoked`.
5. Register new client identities, give the new tokens to the consumers, then start the daemon and let them reconnect.
6. Reconcile, from session/run state and the external systems, every external effect (files, processes, remote calls) that happened after the backup was taken. The restored receipts do not record those effects, and Core never replays them.

## Persistence data flow

<p align="center">
  <img src="../assets/architecture/persistence-data-flow.png" alt="LumenCortex persistence and data flow" width="100%">
</p>

_Maintainable topology source: [`diagrams/persistence-data-flow.mmd`](../diagrams/persistence-data-flow.mmd)._

## Incremental persistence

Routine graph mutations carry mutation hints so persistence can update affected node/edge rows and dirty search IDs instead of scanning/replacing the full graph.

Session growth is also persisted incrementally rather than replacing the entire Session history on every step.

## Legacy migration

Pre-v0.6 JSON repositories are imported once on open and archived after successful migration.

## Planned data-model additions

Not yet canonical:

- vector/embedding index,
- real Git worktree transaction metadata,
- hot/warm/cold graph tiers,
- richer temporal validity indexing.

# Data model

This document describes conceptual and persistent state.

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
- `agent_steps`.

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
- `lcx-go db downgrade --to <N>` takes the exclusive lock, backs up, and runs numbered `down/NNNN_*.down.sql` files newest first in one transaction. Version 1 has no down file: `--to 0` is refused and the database is unchanged.
- Legacy Node databases are not supported and are never migrated. A database below the supported version that holds a table only the Node runtime creates (`graph_nodes`, `graph_edges`, `cognitive_commits`, `cognitive_refs`, `cognitive_checkpoints`, `repository_state`, `search_documents`, `symbols`, `node_fts`) is refused with `ErrLegacyNodeDatabase` before the journal mode, a backup, the marker or any migration touches it; start a new state directory. Go has no FTS5 support.
- Refusals (`ErrLegacyNodeDatabase`, `ErrSchemaTooNew`, a refused or no-op `db downgrade`) leave the database file and its WAL byte-identical. When a WAL exists the version is read through a read-only connection, because the last read-write connection to close would checkpoint the WAL into the main file and delete it; SQLite may create the derived `-shm` index.
- Until the Node runtime is removed, it refuses a database whose `user_version` is 1 or greater, before it writes anything, so it can never write to a database Go has migrated.

### Local daemon state

`lcx-go daemon` keeps its persistent state in the profile state directory (`--state-dir`): `clients.json` (client identities, grants and revocations), `global_receipts.db` (the global control receipt domain: command namespaces, global command receipts, workspace receipt continuity and cleanup obligations) and `receipt_hmac.key`. Each workspace keeps its own command receipts in its `lumencortex.db`.

- One daemon owns a state directory at a time. It holds `<state>/daemon-state.lock` exclusively from startup until it stops, independently of the runtime directory and endpoint it serves: a second daemon on the same state directory is refused with `ErrDaemonStateInUse`, even with another `--runtime-dir`. The kernel drops the lock when the owner dies, and the next daemon to start runs crash recovery (orphaned reservations, revoked namespaces, cleanup obligations). `lcx-go daemon client` commands never take the lock and never run that recovery; `client revoke` retires only the revoked client's active command namespace, so it is safe while a daemon runs.
- A `cleanup_pending` global receipt (`workspace.close` whose teardown was not confirmed, `mcp.config.update` an open Engine could not apply) keeps its unresolved slot until Core verifies the cleanup: in the running daemon once the Engine has left the workspace pool and its teardown finished without error; after a restart once the daemon process that owned the Engine no longer exists. Phase, outcome, result and command identity never change. A receipt whose original response was never recorded becomes `outcome_unknown` and needs the client's acknowledgement. Neither an acknowledgement nor retention GC releases `cleanup_pending`.

Restoring from a backup: the workspace databases and `global_receipts.db` are separate SQLite databases, a backup of both is not one atomic snapshot, and no exactly-once guarantee spans them. The receipt continuity fence answers `RECONCILIATION_REQUIRED` to a workspace database restored to an earlier backup or rebuilt while the daemon state keeps its history, and to a `global_receipts.db` deleted while a workspace keeps its history. It cannot detect a restore of both to a mutually consistent earlier point. After such a restore, before any client reconnects:

1. Disconnect every consumer and stop the daemon (`lcx-go daemon stop`).
2. Restore the workspace databases and the daemon state directory.
3. Revoke, in the restored state, every client identity that existed when the backup was taken: `lcx-go daemon client revoke <clientId>` (the daemon may stay stopped). A fresh handshake alone does not help: the restored state hands the same client its old command namespace back.
4. Check the result: `lcx-go daemon client list` shows each old identity `revoked`.
5. Register new client identities, give the new tokens to the consumers, then start the daemon and let them reconnect.
6. Reconcile, from session/run state and the external systems, every external effect (files, processes, remote calls) that happened after the backup was taken. The restored receipts do not record those effects, and Core never replays them.

## Persistence data flow

<p align="center">
  <img src="assets/architecture/persistence-data-flow.png" alt="LumenCortex persistence and data flow" width="100%">
</p>

_Maintainable topology source: [`diagrams/persistence-data-flow.mmd`](diagrams/persistence-data-flow.mmd)._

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

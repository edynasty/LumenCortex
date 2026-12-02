-- Host API 1.3 (HP-P2): durable per-principal command namespaces and command receipts.
-- Every IPC mutation is bound to (namespace, command_id, principal_id, workspace_id, method, intent_digest).
-- Receipts hold only identities, digests, status and sanitized outcomes — never raw session content or secrets.
CREATE TABLE host_command_namespaces (
  namespace    TEXT PRIMARY KEY CHECK(length(namespace) BETWEEN 1 AND 128),
  principal_id TEXT NOT NULL CHECK(length(principal_id) BETWEEN 1 AND 128),
  workspace_id TEXT NOT NULL CHECK(length(workspace_id) BETWEEN 1 AND 128),
  status       TEXT NOT NULL CHECK(status IN ('active', 'retired')),
  created_at   TEXT NOT NULL,
  retired_at   TEXT
) STRICT;

CREATE INDEX idx_host_cmd_ns_principal ON host_command_namespaces(principal_id, workspace_id, status);

CREATE TABLE host_command_receipts (
  namespace     TEXT NOT NULL REFERENCES host_command_namespaces(namespace),
  command_id    TEXT NOT NULL CHECK(length(command_id) BETWEEN 1 AND 128),
  principal_id  TEXT NOT NULL CHECK(length(principal_id) BETWEEN 1 AND 128),
  workspace_id  TEXT NOT NULL CHECK(length(workspace_id) BETWEEN 1 AND 128),
  method        TEXT NOT NULL CHECK(length(method) BETWEEN 1 AND 128),
  intent_digest TEXT NOT NULL CHECK(length(intent_digest) BETWEEN 1 AND 128),
  phase         TEXT NOT NULL CHECK(phase IN ('reserved', 'admitted', 'settled', 'rejected', 'tombstone')),
  session_id    TEXT,
  run_id        TEXT,
  run_epoch     INTEGER NOT NULL DEFAULT 0 CHECK(run_epoch >= 0),
  outcome       TEXT,
  result_json   TEXT,
  error_json    TEXT,
  disposition   TEXT NOT NULL DEFAULT '' CHECK(disposition IN ('', 'cleanup_pending', 'outcome_unknown')),
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  PRIMARY KEY (namespace, command_id)
) STRICT;

CREATE INDEX idx_host_cmd_receipts_phase ON host_command_receipts(phase, updated_at);
CREATE INDEX idx_host_cmd_receipts_run ON host_command_receipts(session_id, run_id, run_epoch) WHERE run_id IS NOT NULL;

-- One Home per private database. Merely upgrading a workspace never creates an authority.
CREATE TABLE bot_authority (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1),
  bot_id TEXT NOT NULL UNIQUE,
  client_id TEXT NOT NULL,
  generation TEXT NOT NULL,
  revision INTEGER NOT NULL CHECK(revision>0),
  expires_at TEXT,
  revoked INTEGER NOT NULL CHECK(revoked IN (0,1)),
  reason TEXT NOT NULL DEFAULT ''
) STRICT;

-- Blocked identities are tombstones: a new grant or workspace incarnation needs a new binding.
CREATE TABLE bot_workspace_bindings (
  binding_id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
  workspace_id TEXT NOT NULL,
  canonical_path TEXT NOT NULL,
  db_incarnation TEXT NOT NULL,
  scope_generation INTEGER NOT NULL CHECK(scope_generation>=0),
  authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
  state TEXT NOT NULL CHECK(state IN ('active','blocked')),
  reason TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE UNIQUE INDEX idx_bot_active_workspace ON bot_workspace_bindings(bot_id,workspace_id)
  WHERE state='active';

-- The Turn is also the operation receipt. No user prompt, answer or provider error belongs here.
-- Keep the identity even if the source session is removed. Never reuse a fencing token.
CREATE TABLE bot_turns (
  fence INTEGER PRIMARY KEY AUTOINCREMENT,
  turn_id TEXT NOT NULL UNIQUE,
  bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
  binding_id TEXT REFERENCES bot_workspace_bindings(binding_id),
  operation_id TEXT NOT NULL,
  intent_digest TEXT NOT NULL,
  authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
  lease_until TEXT NOT NULL,
  session_id TEXT UNIQUE,
  run_id TEXT,
  epoch INTEGER,
  state TEXT NOT NULL CHECK(state IN ('pending','running','completed','failed','cancelled','blocked','interrupted')),
  reason TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  settled_at TEXT,
  CHECK((session_id IS NULL AND run_id IS NULL AND epoch IS NULL AND state NOT IN ('running','completed')) OR
        (session_id IS NOT NULL AND run_id IS NOT NULL AND epoch IS NOT NULL AND epoch>0 AND state<>'pending')),
  CHECK((state IN ('pending','running')) = (settled_at IS NULL))
) STRICT;
CREATE UNIQUE INDEX idx_bot_operation ON bot_turns(operation_id);
CREATE UNIQUE INDEX idx_bot_runner ON bot_turns(bot_id) WHERE state IN ('pending','running');

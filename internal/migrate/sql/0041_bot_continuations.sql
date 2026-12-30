-- One private conversation may have several separately fenced direct Turns.
-- The old operation, fence and exact (session, epoch) remain immutable.
CREATE TABLE next_bot_turns (
  fence INTEGER PRIMARY KEY AUTOINCREMENT,
  turn_id TEXT NOT NULL UNIQUE,
  bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
  binding_id TEXT REFERENCES bot_workspace_bindings(binding_id),
  operation_id TEXT NOT NULL,
  intent_digest TEXT NOT NULL,
  authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
  lease_until TEXT NOT NULL,
  session_id TEXT,
  run_id TEXT,
  epoch INTEGER,
  state TEXT NOT NULL CHECK(state IN ('pending','running','completed','failed','cancelled','blocked','interrupted','awaiting_card')),
  reason TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  settled_at TEXT,
  UNIQUE(session_id,epoch),
  CHECK((session_id IS NULL AND run_id IS NULL AND epoch IS NULL AND state NOT IN ('running','completed','awaiting_card')) OR
        (session_id IS NOT NULL AND run_id IS NOT NULL AND epoch IS NOT NULL AND epoch>0 AND state<>'pending')),
  CHECK((state IN ('pending','running')) = (settled_at IS NULL))
) STRICT;
INSERT INTO next_bot_turns SELECT * FROM bot_turns;
DROP TABLE bot_turns;
ALTER TABLE next_bot_turns RENAME TO bot_turns;
CREATE UNIQUE INDEX idx_bot_operation ON bot_turns(operation_id);
CREATE UNIQUE INDEX idx_bot_runner ON bot_turns(bot_id) WHERE state IN ('pending','running');
CREATE TABLE bot_turn_limits (
 session_id TEXT PRIMARY KEY, root_turn_id TEXT NOT NULL UNIQUE REFERENCES bot_turns(turn_id),
 max_requests INTEGER NOT NULL CHECK(max_requests BETWEEN 1 AND 8),
 max_tools INTEGER NOT NULL CHECK(max_tools BETWEEN 0 AND 8), deadline_ms INTEGER NOT NULL
) STRICT;
ALTER TABLE goal_attempts ADD COLUMN resume_id TEXT;

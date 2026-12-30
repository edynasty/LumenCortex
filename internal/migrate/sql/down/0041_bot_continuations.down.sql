CREATE TEMP TABLE continuation_guard (safe INTEGER CHECK(safe=1));
INSERT INTO continuation_guard SELECT NOT EXISTS(SELECT 1 FROM bot_turn_limits)
 AND NOT EXISTS(SELECT 1 FROM bot_turns WHERE state='awaiting_card')
 AND NOT EXISTS(SELECT 1 FROM goal_attempts WHERE resume_id IS NOT NULL);
DROP TABLE continuation_guard;
ALTER TABLE goal_attempts DROP COLUMN resume_id;
DROP TABLE bot_turn_limits;
CREATE TABLE prior_bot_turns (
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
INSERT INTO prior_bot_turns SELECT * FROM bot_turns;
DROP TABLE bot_turns;
ALTER TABLE prior_bot_turns RENAME TO bot_turns;
CREATE UNIQUE INDEX idx_bot_operation ON bot_turns(operation_id);
CREATE UNIQUE INDEX idx_bot_runner ON bot_turns(bot_id) WHERE state IN ('pending','running');

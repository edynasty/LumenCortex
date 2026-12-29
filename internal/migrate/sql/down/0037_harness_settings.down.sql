-- Version 36 cannot represent new executors or replay confirmed settings.
CREATE TEMP TABLE session_harness_guard (safe INTEGER CHECK(safe=1));
INSERT INTO session_harness_guard SELECT NOT EXISTS(
  SELECT 1 FROM sessions WHERE harness NOT IN ('lcx', 'omp', 'agy') OR harness_settings_json IS NOT NULL
);
DROP TABLE session_harness_guard;

DROP TRIGGER session_harness_immutable;
ALTER TABLE sessions DROP COLUMN harness_settings_json;
ALTER TABLE sessions RENAME COLUMN harness TO harness_v37;
ALTER TABLE sessions RENAME COLUMN harness_remote_id TO harness_remote_id_v37;
ALTER TABLE sessions RENAME COLUMN harness_paths_json TO harness_paths_json_v37;

ALTER TABLE sessions ADD COLUMN harness TEXT NOT NULL DEFAULT 'lcx'
  CHECK (harness IN ('lcx', 'omp', 'agy'));
ALTER TABLE sessions ADD COLUMN harness_remote_id TEXT
  CHECK (harness_remote_id IS NULL OR (harness <> 'lcx' AND length(CAST(harness_remote_id AS BLOB)) BETWEEN 1 AND 4096));
ALTER TABLE sessions ADD COLUMN harness_paths_json TEXT
  CHECK (harness_paths_json IS NULL OR (harness <> 'lcx' AND json_valid(harness_paths_json) AND json_type(harness_paths_json) = 'array'));

UPDATE sessions SET harness=harness_v37, harness_remote_id=harness_remote_id_v37, harness_paths_json=harness_paths_json_v37
  WHERE harness_v37 <> 'lcx';
ALTER TABLE sessions DROP COLUMN harness_paths_json_v37;
ALTER TABLE sessions DROP COLUMN harness_remote_id_v37;
ALTER TABLE sessions DROP COLUMN harness_v37;

CREATE TRIGGER session_harness_immutable BEFORE UPDATE OF harness, harness_paths_json, harness_remote_id ON sessions
  WHEN NEW.harness IS NOT OLD.harness OR NEW.harness_paths_json IS NOT OLD.harness_paths_json
    OR (OLD.harness_remote_id IS NOT NULL AND NEW.harness_remote_id IS NOT OLD.harness_remote_id)
BEGIN SELECT RAISE(ABORT, 'immutable session harness'); END;

-- Keep sessions (and every FK, trigger and index on it) in place. Renaming
-- harness also retargets the two dependent column CHECKs, so replace all three.
DROP TRIGGER session_harness_immutable;
ALTER TABLE sessions RENAME COLUMN harness TO harness_v36;
ALTER TABLE sessions RENAME COLUMN harness_remote_id TO harness_remote_id_v36;
ALTER TABLE sessions RENAME COLUMN harness_paths_json TO harness_paths_json_v36;

-- GLOB stops at NUL. Compare the text length with the byte length as well.
ALTER TABLE sessions ADD COLUMN harness TEXT NOT NULL DEFAULT 'lcx'
  CHECK (length(harness) BETWEEN 1 AND 64 AND length(harness) = length(CAST(harness AS BLOB))
    AND harness GLOB '[a-z]*' AND harness NOT GLOB '*[^a-z0-9-]*');
ALTER TABLE sessions ADD COLUMN harness_remote_id TEXT
  CHECK (harness_remote_id IS NULL OR (harness <> 'lcx' AND length(CAST(harness_remote_id AS BLOB)) BETWEEN 1 AND 4096));
ALTER TABLE sessions ADD COLUMN harness_paths_json TEXT
  CHECK (harness_paths_json IS NULL OR (harness <> 'lcx' AND json_valid(harness_paths_json) AND json_type(harness_paths_json) = 'array'));
ALTER TABLE sessions ADD COLUMN harness_settings_json TEXT
  CHECK (harness_settings_json IS NULL OR (harness <> 'lcx' AND harness_remote_id IS NOT NULL
    AND json_valid(harness_settings_json) AND json_type(harness_settings_json) = 'array'
    AND json_array_length(harness_settings_json) BETWEEN 1 AND 64));

UPDATE sessions SET harness=harness_v36, harness_remote_id=harness_remote_id_v36, harness_paths_json=harness_paths_json_v36
  WHERE harness_v36 <> 'lcx';
ALTER TABLE sessions DROP COLUMN harness_paths_json_v36;
ALTER TABLE sessions DROP COLUMN harness_remote_id_v36;
ALTER TABLE sessions DROP COLUMN harness_v36;

CREATE TRIGGER session_harness_immutable BEFORE UPDATE OF harness, harness_paths_json, harness_remote_id ON sessions
  WHEN NEW.harness IS NOT OLD.harness OR NEW.harness_paths_json IS NOT OLD.harness_paths_json
    OR (OLD.harness_remote_id IS NOT NULL AND NEW.harness_remote_id IS NOT OLD.harness_remote_id)
BEGIN SELECT RAISE(ABORT, 'immutable session harness'); END;

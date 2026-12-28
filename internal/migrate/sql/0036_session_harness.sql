-- The legacy metadata_json key "harness" is host-owned, not an executor binding.
-- All sessions created before this migration ran natively.
ALTER TABLE sessions ADD COLUMN harness TEXT NOT NULL DEFAULT 'lcx'
  CHECK (harness IN ('lcx', 'omp', 'agy'));
ALTER TABLE sessions ADD COLUMN harness_remote_id TEXT
  CHECK (harness_remote_id IS NULL OR (harness <> 'lcx' AND length(CAST(harness_remote_id AS BLOB)) BETWEEN 1 AND 4096));
ALTER TABLE sessions ADD COLUMN harness_paths_json TEXT
  CHECK (harness_paths_json IS NULL OR (harness <> 'lcx' AND json_valid(harness_paths_json) AND json_type(harness_paths_json) = 'array'));

-- The first admitted external owner may attach a remote conversation once.
CREATE TRIGGER session_harness_immutable BEFORE UPDATE OF harness, harness_paths_json, harness_remote_id ON sessions
  WHEN NEW.harness IS NOT OLD.harness OR NEW.harness_paths_json IS NOT OLD.harness_paths_json
    OR (OLD.harness_remote_id IS NOT NULL AND NEW.harness_remote_id IS NOT OLD.harness_remote_id)
BEGIN SELECT RAISE(ABORT, 'immutable session harness'); END;

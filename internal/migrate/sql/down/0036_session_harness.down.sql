-- An older Core would treat external history as a native session, even before first Start.
CREATE TEMP TABLE session_harness_guard (safe INTEGER CHECK(safe=1));
INSERT INTO session_harness_guard SELECT NOT EXISTS(SELECT 1 FROM sessions WHERE harness <> 'lcx');
DROP TABLE session_harness_guard;
DROP TRIGGER session_harness_immutable;
ALTER TABLE sessions DROP COLUMN harness_paths_json;
ALTER TABLE sessions DROP COLUMN harness_remote_id;
ALTER TABLE sessions DROP COLUMN harness;

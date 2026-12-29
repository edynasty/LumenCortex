-- An older binary cannot enforce a persisted, unread instruction or preserve a delivery receipt.
CREATE TEMP TABLE run_outcome_guard (safe INTEGER CHECK(safe=1));
INSERT INTO run_outcome_guard SELECT NOT EXISTS(SELECT 1 FROM session_run_outcomes)
  AND NOT EXISTS(SELECT 1 FROM steer_messages WHERE applied_seq>=0 AND observed_seq IS NULL);
DROP TABLE run_outcome_guard;
DROP TABLE session_run_outcomes;
DROP INDEX idx_execution_unsettled;
DROP INDEX idx_steer_unobserved;
ALTER TABLE steer_messages DROP COLUMN observed_seq;

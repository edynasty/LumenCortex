-- Persisted = applied_seq >= 0. Observed requires a covering accepted main answer,
-- not an admission, a failed attempt, or simply a later transcript row.
ALTER TABLE steer_messages ADD COLUMN observed_seq INTEGER
  CHECK (observed_seq IS NULL OR (applied_seq >= 0 AND observed_seq > applied_seq));
UPDATE steer_messages AS s SET observed_seq = (
  SELECT min(e.answered_seq) FROM request_envelopes AS e
  WHERE e.session_id=s.session_id AND e.state='answered' AND e.purpose='main'
    AND e.answered_seq>s.applied_seq AND (s.applied_seq BETWEEN e.first_seq AND e.last_seq
      OR EXISTS (SELECT 1 FROM json_each(e.refs_json) WHERE value GLOB 'v:steer:*'
        AND s.applied_seq < CAST(substr(value,length('v:steer:')+1) AS INTEGER)))
) WHERE applied_seq>=0;
CREATE INDEX idx_steer_unobserved ON steer_messages(session_id, applied_seq)
  WHERE applied_seq>=0 AND observed_seq IS NULL;

-- A clean start must not visit every settled execution while checking for crash residue.
CREATE INDEX idx_execution_unsettled ON derived_origins(session_id)
  WHERE kind='execution' AND outcome='admitted';

-- A run has no positive delivery evidence until its owner writes a terminal receipt.
-- No transcript, diff, tool output or display text is retained in this table.
CREATE TABLE session_run_outcomes (
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  run_id TEXT NOT NULL CHECK(length(run_id) BETWEEN 1 AND 128),
  run_epoch INTEGER NOT NULL CHECK(run_epoch>0),
  task_completed INTEGER NOT NULL CHECK(task_completed IN (0,1)),
  verification_passed INTEGER NOT NULL CHECK(verification_passed IN (0,1)),
  delivery_succeeded INTEGER NOT NULL CHECK(delivery_succeeded IN (0,1)),
  coverage TEXT NOT NULL CHECK(coverage IN ('','full','chunked_full','partial_truncated')),
  facts_json TEXT NOT NULL CHECK(json_valid(facts_json) AND json_type(facts_json)='object' AND length(CAST(facts_json AS BLOB))<=65536),
  PRIMARY KEY(session_id, run_epoch),
  CHECK(delivery_succeeded=0 OR (task_completed=1 AND verification_passed=1 AND coverage IN ('full','chunked_full')))
) STRICT;

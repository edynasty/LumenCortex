-- An older binary cannot honour a recorded launch contract, nor an unstarted native child that a v22 reader would
-- launch without one. Refuse rather than drop them.
CREATE TEMP TABLE child_contract_guard (safe INTEGER CHECK (safe = 1));
INSERT INTO child_contract_guard SELECT NOT EXISTS (SELECT 1 FROM sessions WHERE contract_version <> 0)
  AND NOT EXISTS (SELECT 1 FROM sessions WHERE status = 'created'
    AND COALESCE(json_extract(metadata_json, '$.subagent.parentSessionId'), '') <> '');
DROP TABLE child_contract_guard;
DROP TRIGGER session_contract_immutable;
ALTER TABLE sessions DROP COLUMN contract_json;
ALTER TABLE sessions DROP COLUMN contract_digest;
ALTER TABLE sessions DROP COLUMN contract_version;

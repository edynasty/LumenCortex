-- NULL means no retry contract was recorded for the session yet, not that recovery is unlimited.
ALTER TABLE sessions ADD COLUMN retry_contract_json TEXT
  CHECK (retry_contract_json IS NULL OR (length(retry_contract_json) <= 65536 AND json_valid(retry_contract_json) AND json_type(retry_contract_json) = 'object'));
-- 1 when this admitted main request was charged one recovery from its session's contract.
ALTER TABLE request_envelopes ADD COLUMN recovery_charged INTEGER NOT NULL DEFAULT 0 CHECK (recovery_charged IN (0, 1));

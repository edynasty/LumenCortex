-- An older binary cannot honour a charged recovery or an active contract. Refuse rather than drop them.
CREATE TEMP TABLE retry_contract_guard (safe INTEGER CHECK (safe = 1));
INSERT INTO retry_contract_guard SELECT NOT EXISTS (SELECT 1 FROM sessions WHERE retry_contract_json IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM request_envelopes WHERE recovery_charged = 1);
DROP TABLE retry_contract_guard;
ALTER TABLE request_envelopes DROP COLUMN recovery_charged;
ALTER TABLE sessions DROP COLUMN retry_contract_json;

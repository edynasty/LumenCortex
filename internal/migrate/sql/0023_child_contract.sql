-- A child launch contract is the immutable basis of a native child's first Run. Version 0 means no contract was recorded:
-- it is unknown, never recoverable authority, and is not inferred from older rows.
ALTER TABLE sessions ADD COLUMN contract_version INTEGER NOT NULL DEFAULT 0 CHECK (contract_version IN (0, 1));
ALTER TABLE sessions ADD COLUMN contract_digest TEXT;
ALTER TABLE sessions ADD COLUMN contract_json TEXT
  CHECK ((contract_version = 0 AND contract_digest IS NULL AND contract_json IS NULL)
    OR (contract_version = 1 AND contract_digest IS NOT NULL AND length(contract_digest) = 71 AND substr(contract_digest, 1, 7) = 'sha256:'
      AND contract_json IS NOT NULL AND length(CAST(contract_json AS BLOB)) <= 65536 AND json_valid(contract_json) AND json_type(contract_json) = 'object'));
CREATE TRIGGER session_contract_immutable BEFORE UPDATE OF contract_version, contract_digest, contract_json ON sessions
  WHEN OLD.contract_version <> 0 AND (NEW.contract_version IS NOT OLD.contract_version OR NEW.contract_json IS NOT OLD.contract_json OR NEW.contract_digest IS NOT OLD.contract_digest)
BEGIN SELECT RAISE(ABORT, 'immutable child launch contract'); END;

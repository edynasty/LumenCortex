-- An older binary cannot authenticate or honour an inspection witness. Refuse rather than drop it.
CREATE TEMP TABLE inspection_witness_guard (safe INTEGER CHECK (safe = 1));
INSERT INTO inspection_witness_guard SELECT NOT EXISTS (SELECT 1 FROM derived_origins WHERE inspection_pre_json IS NOT NULL);
DROP TABLE inspection_witness_guard;
DROP TRIGGER derived_inspection_immutable;
ALTER TABLE derived_origins DROP COLUMN inspection_pre_json;

-- An older binary cannot read prefix evidence. Refuse rather than drop it.
CREATE TEMP TABLE prefix_shape_guard (safe INTEGER CHECK (safe = 1));
INSERT INTO prefix_shape_guard SELECT NOT EXISTS (SELECT 1 FROM request_envelopes WHERE prefix_evidence_json IS NOT NULL);
DROP TABLE prefix_shape_guard;
DROP INDEX idx_main_prefix_order;
ALTER TABLE request_envelopes DROP COLUMN prefix_evidence_json;

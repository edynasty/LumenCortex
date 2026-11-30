-- Body-free prefix evidence of a main request: a bounded JSON object, written once with the admission and read to compare the
-- next main request in the same session. NULL means legacy, non-main, fenced or unsampled. It is not cache-hit evidence.
ALTER TABLE request_envelopes ADD COLUMN prefix_evidence_json TEXT
  CHECK (prefix_evidence_json IS NULL OR (length(CAST(prefix_evidence_json AS BLOB)) <= 2048 AND json_valid(prefix_evidence_json) AND json_type(prefix_evidence_json) = 'object'));
CREATE INDEX idx_main_prefix_order ON request_envelopes(session_id) WHERE purpose = 'main' AND state <> 'failed';

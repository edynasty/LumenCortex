-- NULL means no admission-time evidence was recorded, not that reasoning was disabled.
ALTER TABLE request_envelopes ADD COLUMN effort_json TEXT
  CHECK (effort_json IS NULL OR (length(effort_json) <= 256 AND json_valid(effort_json) AND json_type(effort_json) = 'object'));

CREATE TEMP TABLE request_effort_guard (safe INTEGER CHECK (safe = 1));
INSERT INTO request_effort_guard SELECT NOT EXISTS (SELECT 1 FROM request_envelopes WHERE effort_json IS NOT NULL);
DROP TABLE request_effort_guard;
ALTER TABLE request_envelopes DROP COLUMN effort_json;

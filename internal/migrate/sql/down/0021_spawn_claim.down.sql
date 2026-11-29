-- An older binary cannot honour a claim it does not know. Only the migration's own v0 marker may be dropped.
CREATE TEMP TABLE spawn_claim_guard(safe INTEGER CHECK(safe=1));
INSERT INTO spawn_claim_guard SELECT NOT EXISTS(SELECT 1 FROM derived_origins WHERE spawn_claim_json IS NOT NULL AND spawn_claim_json <> '{"version":0}');
DROP TABLE spawn_claim_guard;
ALTER TABLE derived_origins DROP COLUMN spawn_claim_json;

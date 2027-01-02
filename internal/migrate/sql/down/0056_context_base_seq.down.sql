-- A completed Run can still own a reusable head, even at version and sequence zero.
CREATE TEMP TABLE context_base_seq_guard (safe INTEGER CHECK(safe=1));
INSERT INTO context_base_seq_guard SELECT NOT EXISTS(SELECT 1 FROM sessions WHERE context_base_seq IS NOT NULL);
DROP TABLE context_base_seq_guard;
ALTER TABLE sessions DROP COLUMN context_base_seq;

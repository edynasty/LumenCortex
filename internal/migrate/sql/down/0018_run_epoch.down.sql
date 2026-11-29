-- An older binary cannot preserve the run epoch that fences terminal writes. Refuse rather than drop it.
CREATE TEMP TABLE run_epoch_guard (safe INTEGER CHECK(safe=1));
INSERT INTO run_epoch_guard(safe) SELECT CASE WHEN EXISTS(SELECT 1 FROM sessions WHERE run_epoch != 0 OR current_run_id != '') THEN 0 ELSE 1 END;
DROP TABLE run_epoch_guard;
ALTER TABLE sessions DROP COLUMN current_run_id;
ALTER TABLE sessions DROP COLUMN run_epoch;

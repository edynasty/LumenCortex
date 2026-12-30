-- An older binary must not execute a reviewed definition while ignoring
-- its tighter limits or a scheduled discovery's scan cadence.
CREATE TEMP TABLE routine_usage_guard (safe INTEGER CHECK(safe=1));
INSERT INTO routine_usage_guard SELECT NOT EXISTS(SELECT 1 FROM routine_usage)
 AND NOT EXISTS(SELECT 1 FROM routines WHERE json_type(spec,'$.window') IS NOT NULL
  OR json_type(spec,'$.episodeLimits') IS NOT NULL OR json_type(spec,'$.maxItemsPerScan') IS NOT NULL
  OR (json_extract(spec,'$.trigger.kind')='runtime_event' AND json_type(spec,'$.trigger.intervalSeconds') IS NOT NULL));
DROP TABLE routine_usage_guard;
DROP TABLE routine_usage;

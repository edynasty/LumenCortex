-- Older binaries cannot enforce persisted child usage-uncertainty fences across ChildResume.
CREATE TEMP TABLE child_spend_uncertain_usage_guard (safe INTEGER CHECK(safe=1));
INSERT INTO child_spend_uncertain_usage_guard SELECT NOT EXISTS(SELECT 1 FROM child_run_spend WHERE uncertain_usage > 0);
DROP TABLE child_spend_uncertain_usage_guard;
ALTER TABLE child_run_spend DROP COLUMN uncertain_usage;

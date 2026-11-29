-- A claim records the one child a parent dispatch created. Rows admitted before this migration are v0: the dispatch may
-- already have run, so v0 never proves a clean launch and never reconstructs authority.
ALTER TABLE derived_origins ADD COLUMN spawn_claim_json TEXT CHECK (spawn_claim_json IS NULL OR (kind='execution' AND tool_name IN ('spawn_subagent','start_task') AND length(spawn_claim_json)<=1024 AND json_valid(spawn_claim_json) AND json_type(spawn_claim_json)='object'));
UPDATE derived_origins SET spawn_claim_json='{"version":0}' WHERE kind='execution' AND tool_name IN ('spawn_subagent','start_task');

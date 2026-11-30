-- A top-level turn owns the availability allowance. A background child can outlive
-- that turn: its membership stays pinned even after the root starts a new one.
CREATE TABLE retry_allowances (
  root_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  generation INTEGER NOT NULL CHECK (generation > 0),
  ceiling INTEGER NOT NULL CHECK (ceiling >= 0),
  used INTEGER NOT NULL CHECK (used >= 0),
  PRIMARY KEY(root_id,generation)
) STRICT;
CREATE TABLE retry_members (
  session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
  root_id TEXT NOT NULL, generation INTEGER NOT NULL,
  FOREIGN KEY(root_id,generation) REFERENCES retry_allowances(root_id,generation) ON DELETE CASCADE
) STRICT;
CREATE INDEX retry_members_account ON retry_members(root_id,generation);
-- Older contracts charged each child separately. Do not infer availability for
-- such a tree from the root's counter. Fresh top-level turns remain unaffected.
INSERT INTO retry_allowances
 SELECT s.id,s.run_epoch,CASE WHEN EXISTS (SELECT 1 FROM session_relations WHERE parent_session_id=s.id)
 THEN 0 ELSE json_extract(s.retry_contract_json,'$.limit') END,json_extract(s.retry_contract_json,'$.used')
 FROM sessions s WHERE s.run_epoch>0 AND s.retry_contract_json IS NOT NULL AND s.contract_version=0
 AND json_extract(s.metadata_json,'$.subagent') IS NULL
 AND NOT EXISTS(SELECT 1 FROM session_relations WHERE child_session_id=s.id);
INSERT INTO retry_members SELECT root_id,root_id,generation FROM retry_allowances;
CREATE TRIGGER child_retry_member AFTER UPDATE OF contract_json ON sessions WHEN OLD.contract_version=0 AND NEW.contract_version=1
BEGIN
 INSERT INTO retry_members SELECT NEW.id,m.root_id,m.generation FROM retry_members m WHERE m.session_id=json_extract(NEW.contract_json,'$.parentId');
END;
-- Command records contain only identity and accounting. They survive checkpoint
-- retention. Erasing the subject erases its receipts, not independent siblings.
CREATE TABLE child_recovery_commands (
 command_id TEXT PRIMARY KEY, child_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 parent_id TEXT NOT NULL, previous_run TEXT NOT NULL, previous_epoch INTEGER NOT NULL CHECK(previous_epoch>0),
 action TEXT NOT NULL CHECK(action IN ('resume','abandon','restart','re-explore')),
 result_session TEXT NOT NULL, result_run TEXT NOT NULL DEFAULT '', fault_debit INTEGER NOT NULL CHECK(fault_debit IN (0,1))
) STRICT;
CREATE INDEX child_recovery_debits ON child_recovery_commands(child_id,fault_debit);
CREATE UNIQUE INDEX child_recovery_successor ON child_recovery_commands(result_session) WHERE action IN ('restart','re-explore');
CREATE TABLE child_run_spend (
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, run_id TEXT NOT NULL,
 requests INTEGER NOT NULL CHECK(requests>=0), tools INTEGER NOT NULL CHECK(tools>=0),
 tokens INTEGER NOT NULL CHECK(tokens>=0), cost REAL NOT NULL CHECK(cost>=0), unpriced INTEGER NOT NULL CHECK(unpriced>=0),
 PRIMARY KEY(session_id,run_id)
) STRICT;

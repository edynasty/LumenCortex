-- One explicit Host decision for one exhausted Run. Consumption is the matching
-- fault-debit command inserted by BeginRun; there is no mutable credit balance.
CREATE TABLE child_recovery_grants (
 command_id TEXT PRIMARY KEY,
 child_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 parent_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 previous_run TEXT NOT NULL,
 previous_epoch INTEGER NOT NULL CHECK(previous_epoch > 0),
 intent_digest TEXT NOT NULL CHECK(length(intent_digest)=71 AND substr(intent_digest,1,7)='sha256:'),
 UNIQUE(child_id,previous_epoch)
) STRICT;

-- No other action or subject may use the reserved command ID while it is pending.
CREATE TRIGGER bind_child_recovery_grant BEFORE INSERT ON child_recovery_commands
WHEN EXISTS (SELECT 1 FROM child_recovery_grants g WHERE g.command_id=NEW.command_id
 AND (NEW.action!='resume' OR NEW.fault_debit!=1 OR NEW.result_session!=g.child_id
 OR NEW.child_id!=g.child_id OR NEW.parent_id!=g.parent_id OR NEW.previous_run!=g.previous_run
 OR NEW.previous_epoch!=g.previous_epoch))
BEGIN SELECT RAISE(ABORT,'recovery command conflicts with Host grant'); END;

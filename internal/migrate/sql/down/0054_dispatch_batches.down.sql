CREATE TEMP TABLE keep_54(ok INTEGER CHECK(ok=1));
INSERT INTO keep_54 SELECT
 NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=24)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE write_paths IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE authority_epoch<>1)
 AND NOT EXISTS(SELECT 1 FROM goal_episodes WHERE result_seq<>0 OR consumed_seq<>0)
 AND NOT EXISTS(SELECT 1 FROM goal_attempts WHERE observed_seq<>0 OR delivered_seq<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatches WHERE batch_id<>'' OR batch_size<>1 OR slot_no<>1 OR result_seq IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE result_seq IS NOT NULL OR ordinal<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_waits WHERE authority_epoch<>1)
 AND NOT EXISTS(SELECT 1 FROM (SELECT count(*) n FROM bot_dispatches WHERE owner<>'') WHERE n>1);
DROP TABLE keep_54;

DROP TRIGGER target_paths_clear;
DROP TRIGGER target_paths_private;
ALTER TABLE dispatch_tickets DROP COLUMN write_paths;

DROP TRIGGER dispatch_epoch_stop;
DROP TRIGGER batch_aborted;
DROP TRIGGER merge_notice;
DROP TRIGGER dispatch_notice;

DROP TRIGGER dispatch_goal_stop;
CREATE TRIGGER dispatch_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id=NEW.goal_id);
END;

DROP TRIGGER dispatch_authority_stop;
CREATE TRIGGER dispatch_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active';
END;

DROP TRIGGER dispatch_binding_stop;
CREATE TRIGGER dispatch_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
END;

DROP INDEX idx_merge_notice;
DROP INDEX idx_dispatch_notice;
DROP INDEX idx_dispatch_batch;
DROP INDEX idx_dispatch_owner;
DROP INDEX idx_dispatch_goal_slot;

ALTER TABLE bot_dispatch_waits DROP COLUMN authority_epoch;
ALTER TABLE bot_dispatch_merges DROP COLUMN ordinal;
ALTER TABLE bot_dispatch_merges DROP COLUMN result_seq;
ALTER TABLE bot_dispatches DROP COLUMN result_seq;
ALTER TABLE bot_dispatches DROP COLUMN slot_no;
ALTER TABLE bot_dispatches DROP COLUMN batch_size;
ALTER TABLE bot_dispatches DROP COLUMN batch_id;
ALTER TABLE goal_attempts DROP COLUMN delivered_seq;
ALTER TABLE goal_attempts DROP COLUMN observed_seq;
ALTER TABLE goal_episodes DROP COLUMN consumed_seq;
ALTER TABLE goal_episodes DROP COLUMN result_seq;
ALTER TABLE goals DROP COLUMN authority_epoch;

CREATE UNIQUE INDEX idx_dispatch_live ON bot_dispatches(goal_id) WHERE state NOT IN ('cancelled','blocked','failed','succeeded');
CREATE UNIQUE INDEX idx_dispatch_worker ON bot_dispatches((1)) WHERE owner<>'';

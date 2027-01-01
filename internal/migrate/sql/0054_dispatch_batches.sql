ALTER TABLE goals ADD COLUMN authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0);

ALTER TABLE goal_episodes ADD COLUMN result_seq INTEGER NOT NULL DEFAULT 0 CHECK(result_seq>=0);
ALTER TABLE goal_episodes ADD COLUMN consumed_seq INTEGER NOT NULL DEFAULT 0 CHECK(consumed_seq>=0);

ALTER TABLE goal_attempts ADD COLUMN observed_seq INTEGER NOT NULL DEFAULT 0 CHECK(observed_seq>=0);
ALTER TABLE goal_attempts ADD COLUMN delivered_seq INTEGER NOT NULL DEFAULT 0 CHECK(delivered_seq>=0);

ALTER TABLE bot_dispatches ADD COLUMN batch_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_dispatches ADD COLUMN batch_size INTEGER NOT NULL DEFAULT 1 CHECK(batch_size BETWEEN 1 AND 8);
ALTER TABLE bot_dispatches ADD COLUMN slot_no INTEGER NOT NULL DEFAULT 1 CHECK(slot_no BETWEEN 1 AND 8);
ALTER TABLE bot_dispatches ADD COLUMN result_seq INTEGER CHECK(result_seq>0);

ALTER TABLE bot_dispatch_merges ADD COLUMN result_seq INTEGER CHECK(result_seq>0);
ALTER TABLE bot_dispatch_merges ADD COLUMN ordinal INTEGER NOT NULL DEFAULT 1 CHECK(ordinal BETWEEN 1 AND 8);

ALTER TABLE bot_dispatch_waits ADD COLUMN authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0);

DROP INDEX idx_dispatch_live;
DROP INDEX idx_dispatch_worker;
CREATE UNIQUE INDEX idx_dispatch_goal_slot ON bot_dispatches(goal_id,slot_no)
 WHERE state NOT IN ('cancelled','blocked','failed','succeeded');
CREATE INDEX idx_dispatch_owner ON bot_dispatches(owner) WHERE owner<>'';
CREATE UNIQUE INDEX idx_dispatch_batch ON bot_dispatches(goal_id,batch_id,slot_no) WHERE batch_id<>'';
CREATE UNIQUE INDEX idx_dispatch_notice ON bot_dispatches(episode_id,result_seq) WHERE result_seq IS NOT NULL;
CREATE UNIQUE INDEX idx_merge_notice ON bot_dispatch_merges(episode_id,result_seq) WHERE result_seq IS NOT NULL;

-- Import unseen 0046 notices only. A live v50 Home has at most one live dispatch per Goal.
WITH pending AS (SELECT d.dispatch_id,row_number() OVER (PARTITION BY d.episode_id ORDER BY d.created_ms,d.dispatch_id) n
 FROM bot_dispatches d JOIN bot_dispatch_waits w USING(dispatch_id) WHERE w.state='ready')
UPDATE bot_dispatches SET result_seq=(SELECT n FROM pending WHERE pending.dispatch_id=bot_dispatches.dispatch_id)
 WHERE dispatch_id IN (SELECT dispatch_id FROM pending);
UPDATE goal_episodes SET result_seq=coalesce((SELECT max(d.result_seq) FROM bot_dispatches d WHERE d.episode_id=goal_episodes.episode_id),0);
CREATE TRIGGER dispatch_notice AFTER UPDATE OF state ON bot_dispatches
WHEN OLD.result_seq IS NULL AND OLD.state NOT IN ('cancelled','blocked','failed','succeeded')
 AND NEW.state IN ('cancelled','blocked','failed','succeeded') BEGIN
 UPDATE goal_episodes SET result_seq=result_seq+1 WHERE episode_id=NEW.episode_id;
 UPDATE bot_dispatches SET result_seq=(SELECT result_seq FROM goal_episodes WHERE episode_id=NEW.episode_id)
  WHERE dispatch_id=NEW.dispatch_id;
END;
CREATE TRIGGER merge_notice AFTER UPDATE OF state ON bot_dispatch_merges
WHEN OLD.settled_ms IS NULL AND NEW.settled_ms IS NOT NULL AND OLD.result_seq IS NULL BEGIN
 UPDATE goal_episodes SET result_seq=result_seq+1 WHERE episode_id=NEW.episode_id;
 UPDATE bot_dispatch_merges SET result_seq=(SELECT result_seq FROM goal_episodes WHERE episode_id=NEW.episode_id)
  WHERE merge_id=NEW.merge_id;
END;
CREATE TRIGGER batch_aborted AFTER UPDATE OF state ON bot_dispatches
WHEN OLD.batch_id<>'' AND OLD.state='staged' AND NEW.state='cancelled' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id=OLD.goal_id AND batch_id=OLD.batch_id);
 UPDATE bot_dispatches SET state='cancelled',reason='batch_aborted',control_revision=control_revision+1
  WHERE goal_id=OLD.goal_id AND batch_id=OLD.batch_id AND state='staged';
END;
CREATE TRIGGER dispatch_epoch_stop AFTER UPDATE OF desired,state ON goals
WHEN OLD.desired='active' AND (NEW.desired<>'active' OR (NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted')
 AND OLD.state NOT IN ('blocked','cancelled','failed','completed','budget_exhausted'))) BEGIN
 UPDATE goals SET authority_epoch=authority_epoch+1 WHERE goal_id=NEW.goal_id;
END;

DROP TRIGGER dispatch_goal_stop;
CREATE TRIGGER dispatch_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id=NEW.goal_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id=NEW.goal_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='goal_stopped',control_revision=control_revision+1
  WHERE goal_id=NEW.goal_id AND state IN ('staged','queued','admitting','running','reconciling');
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT dispatch_id,'cancel' FROM bot_dispatches WHERE goal_id=NEW.goal_id AND state='cancelling';
END;

DROP TRIGGER dispatch_authority_stop;
CREATE TRIGGER dispatch_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active';
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='authority_revoked',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling');
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT dispatch_id,'cancel' FROM bot_dispatches WHERE state='cancelling';
END;

DROP TRIGGER dispatch_binding_stop;
CREATE TRIGGER dispatch_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.binding_id=NEW.binding_id AND d.state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='binding_changed',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling') AND order_id IN
   (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT d.dispatch_id,'cancel' FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
   WHERE o.binding_id=NEW.binding_id AND d.state='cancelling';
END;

ALTER TABLE dispatch_tickets ADD COLUMN write_paths TEXT CHECK(write_paths IS NULL OR (json_valid(write_paths) AND json_type(write_paths)='array'));
CREATE TRIGGER target_paths_private AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE dispatch_tickets SET write_paths=NULL WHERE session_id=NEW.scope_ref;
END;
CREATE TRIGGER target_paths_clear AFTER UPDATE OF state ON dispatch_tickets WHEN NEW.state IN ('cancelled','settled') BEGIN
 UPDATE dispatch_tickets SET write_paths=NULL WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;

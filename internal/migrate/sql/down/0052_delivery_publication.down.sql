CREATE TEMP TABLE keep_52(ok INTEGER CHECK(ok=1));
INSERT INTO keep_52 SELECT
 NOT EXISTS(SELECT 1 FROM bot_dispatch_merges)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE reason IN ('reduce_pending','waiting_publish','waiting_reconcile'))
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=22)
 AND NOT EXISTS(SELECT 1 FROM host_command_receipts WHERE method='worktrees.verifyAndApply' OR method='worktrees.resolveApply' OR apply_state IS NOT NULL OR apply_checkout IS NOT NULL OR apply_proof IS NOT NULL);
DROP TABLE keep_52;

DROP TRIGGER dispatch_grant_stop;
CREATE TRIGGER dispatch_grant_stop AFTER UPDATE OF state ON bot_execution_grants
WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='grant_revoked',control_revision=control_revision+1
  WHERE grant_id=NEW.grant_id AND state IN ('staged','queued','admitting','running','reconciling');
 UPDATE goals SET state='blocked',reason='dispatch_revoked',revision=revision+1
  WHERE state='paused' AND reason='waiting_dispatch' AND goal_id IN
   (SELECT goal_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='cancelling');
END;
DROP TRIGGER merge_terminal_wake;
DROP TRIGGER merge_approval_identity;
DROP TRIGGER merge_approval_immutable;
DROP TRIGGER merge_manual_required;
DROP TRIGGER merge_private_stop;
DROP TRIGGER merge_grant_stop;
DROP TRIGGER merge_goal_stop;
DROP TRIGGER apply_keep_proof;
DROP TRIGGER apply_keep_unresolved;
DROP INDEX idx_apply_unresolved;

ALTER TABLE host_command_receipts DROP COLUMN apply_proof;
ALTER TABLE host_command_receipts DROP COLUMN apply_state;
ALTER TABLE host_command_receipts DROP COLUMN apply_checkout;

DROP TABLE bot_dispatch_merges;

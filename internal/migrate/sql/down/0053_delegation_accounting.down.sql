CREATE TEMP TABLE keep_53(ok INTEGER CHECK(ok=1));
INSERT INTO keep_53 SELECT
 NOT EXISTS(SELECT 1 FROM bot_delegation_envelopes)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=23)
 AND NOT EXISTS(SELECT 1 FROM bot_work_orders WHERE envelope_id IS NOT NULL OR work_unit_id<>'' OR contract_rev<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE envelope_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM routines WHERE contract_version<>1)
 AND NOT EXISTS(SELECT 1 FROM campaign_budgets WHERE unknown_tools<>0 OR unknown_attempts<>0 OR max_ext_dispatches<>0 OR max_ext_wall_ms<>0 OR ext_dispatches<>0 OR ext_wall_ms<>0 OR unknown_ext_ms<>0 OR unknown_ext_dispatches<>0)
 AND NOT EXISTS(SELECT 1 FROM routine_usage WHERE unknown_tools<>0)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_reservations WHERE state='frozen' OR usage_known<>1 OR effect_confirmed<>1 OR reconciled_from_result_id IS NOT NULL
  OR provisional_ms<>0 OR overrun_ms<>0 OR unknown_attempts<>0 OR max_ext_dispatches<>0 OR max_ext_ms<>0
  OR ext_dispatches<>0 OR unknown_ext_dispatches<>0 OR ext_wall_ms<>0 OR unknown_ext_ms<>0)
 AND NOT EXISTS(SELECT 1 FROM goals WHERE reconcile_event_revision IS NOT NULL OR reason='waiting_reconcile')
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE contract_rev<>0 OR executor_unconfirmed<>0 OR effect_unconfirmed<>0 OR effect_resolution IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM host_command_receipts WHERE method IN ('hub.respawnDriftedTask','worktrees.resolveDispatchHold'));
DROP TABLE keep_53;

DROP TRIGGER envelope_binding_stop;
DROP TRIGGER envelope_authority_stop;
DROP TRIGGER envelope_goal_stop;
DROP TRIGGER envelope_private_stop;
DROP TRIGGER delegation_envelope_stop;

DROP TRIGGER notification_reconcile;
DROP TRIGGER notification_goal;
CREATE TRIGGER notification_goal AFTER UPDATE OF state,reason ON goals WHEN OLD.state<>NEW.state OR NEW.reason='session_fenced' BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='goal_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE goal_id=NEW.goal_id AND
  (source_kind='goal' OR (source_kind='card' AND NEW.state='cancelled') OR NEW.reason='session_fenced'))
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.revision,
 CASE WHEN NEW.reason='stall_no_progress' THEN 'goal.stalled' WHEN NEW.reason IN ('effect_outcome_unknown','budget_unknown') THEN 'goal.reconciliation_required' ELSE 'goal.'||NEW.state END,
 NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.state IN ('completed','blocked','budget_exhausted') AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

DROP VIEW routine_campaign_usage;
CREATE VIEW routine_campaign_usage AS
 SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM routine_usage
 UNION ALL SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM bot_dispatch_reservations WHERE grant_id IS NOT NULL;

DROP TRIGGER target_hold_issue;
DROP TRIGGER target_hold_admit;
DROP TRIGGER target_hold_init;
DROP TRIGGER merge_envelope_immutable;
DROP TRIGGER merge_envelope_binding;
DROP INDEX idx_target_omp_hold;
DROP INDEX idx_work_order_unit;
DROP INDEX idx_work_order_envelope;

ALTER TABLE goals DROP COLUMN reconcile_event_revision;
ALTER TABLE dispatch_tickets DROP COLUMN executor_unconfirmed;
ALTER TABLE dispatch_tickets DROP COLUMN effect_resolution;
ALTER TABLE dispatch_tickets DROP COLUMN effect_unconfirmed;
ALTER TABLE dispatch_tickets DROP COLUMN contract_rev;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_ext_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN ext_wall_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_ext_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_ext_dispatches;
ALTER TABLE bot_dispatch_reservations DROP COLUMN unknown_attempts;
ALTER TABLE bot_dispatch_reservations DROP COLUMN overrun_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN provisional_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN reconciled_from_result_id;
ALTER TABLE bot_dispatch_reservations DROP COLUMN effect_confirmed;
ALTER TABLE bot_dispatch_reservations DROP COLUMN usage_known;
ALTER TABLE routine_usage DROP COLUMN unknown_tools;
ALTER TABLE campaign_budgets DROP COLUMN unknown_ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN unknown_ext_ms;
ALTER TABLE campaign_budgets DROP COLUMN ext_wall_ms;
ALTER TABLE campaign_budgets DROP COLUMN ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN max_ext_wall_ms;
ALTER TABLE campaign_budgets DROP COLUMN max_ext_dispatches;
ALTER TABLE campaign_budgets DROP COLUMN unknown_attempts;
ALTER TABLE campaign_budgets DROP COLUMN unknown_tools;
ALTER TABLE routines DROP COLUMN contract_version;
ALTER TABLE bot_dispatch_merges DROP COLUMN envelope_id;
ALTER TABLE bot_work_orders DROP COLUMN contract_rev;
ALTER TABLE bot_work_orders DROP COLUMN work_unit_id;
ALTER TABLE bot_work_orders DROP COLUMN envelope_id;

DROP TABLE bot_delegation_envelopes;
CREATE TRIGGER merge_manual_required BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NULL BEGIN
 SELECT RAISE(ABORT,'manual publication approval required');
END;

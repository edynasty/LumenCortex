CREATE TABLE bot_delegation_envelopes (
 envelope_id TEXT PRIMARY KEY,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
 goal_id TEXT NOT NULL REFERENCES goals(goal_id),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 scope_generation INTEGER NOT NULL,
 workspace_id TEXT NOT NULL,
 incarnation TEXT NOT NULL,
 target_ref TEXT NOT NULL DEFAULT '',
 spec TEXT NOT NULL CHECK(json_valid(spec) AND json_type(spec)='object'),
 digest TEXT NOT NULL,
 actor TEXT NOT NULL DEFAULT '',
 client_id TEXT NOT NULL DEFAULT '',
 generation TEXT NOT NULL DEFAULT '',
 expires_ms INTEGER NOT NULL,
 state TEXT NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','active','revoked','expired')),
 reason TEXT NOT NULL DEFAULT '',
 created_ms INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX idx_delegation_active_goal ON bot_delegation_envelopes(goal_id) WHERE state='active';
CREATE INDEX idx_delegation_envelope_goal ON bot_delegation_envelopes(goal_id,binding_id,state);

ALTER TABLE bot_work_orders ADD COLUMN envelope_id TEXT REFERENCES bot_delegation_envelopes(envelope_id);
ALTER TABLE bot_work_orders ADD COLUMN work_unit_id TEXT NOT NULL DEFAULT '';
ALTER TABLE bot_work_orders ADD COLUMN contract_rev INTEGER NOT NULL DEFAULT 0 CHECK(contract_rev>=0);

DROP TRIGGER merge_manual_required;
ALTER TABLE bot_dispatch_merges ADD COLUMN envelope_id TEXT REFERENCES bot_delegation_envelopes(envelope_id)
 CHECK((manual_approval_id IS NOT NULL) <> (envelope_id IS NOT NULL));
CREATE TRIGGER merge_envelope_binding BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.envelope_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM bot_delegation_envelopes e
 JOIN bot_work_orders o ON o.envelope_id=e.envelope_id JOIN bot_dispatches d ON d.order_id=o.order_id
 WHERE e.envelope_id=NEW.envelope_id AND e.state='active' AND e.goal_id=NEW.goal_id
 AND e.binding_id=NEW.binding_id AND e.target_ref=NEW.target_ref AND d.dispatch_id=NEW.dispatch_id
 AND d.goal_id=NEW.goal_id AND d.episode_id=NEW.episode_id) BEGIN
 SELECT RAISE(ABORT,'unbound publication envelope');
END;
CREATE TRIGGER merge_envelope_immutable BEFORE UPDATE OF envelope_id ON bot_dispatch_merges BEGIN
 SELECT RAISE(ABORT,'immutable publication envelope');
END;
ALTER TABLE goals ADD COLUMN reconcile_event_revision INTEGER CHECK(reconcile_event_revision IS NULL OR reconcile_event_revision>0);

ALTER TABLE routines ADD COLUMN contract_version INTEGER NOT NULL DEFAULT 1 CHECK(contract_version IN (1,2));

ALTER TABLE campaign_budgets ADD COLUMN unknown_tools INTEGER NOT NULL DEFAULT 0 CHECK(unknown_tools>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_attempts INTEGER NOT NULL DEFAULT 0 CHECK(unknown_attempts>=0);
ALTER TABLE campaign_budgets ADD COLUMN max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0);
ALTER TABLE campaign_budgets ADD COLUMN max_ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_wall_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(ext_dispatches>=0);
ALTER TABLE campaign_budgets ADD COLUMN ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(ext_wall_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_ms>=0);
ALTER TABLE campaign_budgets ADD COLUMN unknown_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_dispatches>=0);

ALTER TABLE routine_usage ADD COLUMN unknown_tools INTEGER NOT NULL DEFAULT 0 CHECK(unknown_tools>=0);

ALTER TABLE bot_dispatch_reservations ADD COLUMN usage_known INTEGER NOT NULL DEFAULT 1 CHECK(usage_known IN (0,1));
ALTER TABLE bot_dispatch_reservations ADD COLUMN effect_confirmed INTEGER NOT NULL DEFAULT 1 CHECK(effect_confirmed IN (0,1));
ALTER TABLE bot_dispatch_reservations ADD COLUMN reconciled_from_result_id TEXT;

ALTER TABLE bot_dispatch_reservations ADD COLUMN provisional_ms INTEGER NOT NULL DEFAULT 0 CHECK(provisional_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN overrun_ms INTEGER NOT NULL DEFAULT 0 CHECK(overrun_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_attempts INTEGER NOT NULL DEFAULT 0 CHECK(unknown_attempts>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN max_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_dispatches>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(ext_wall_ms>=0);
ALTER TABLE bot_dispatch_reservations ADD COLUMN unknown_ext_ms INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ext_ms>=0);

ALTER TABLE dispatch_tickets ADD COLUMN contract_rev INTEGER NOT NULL DEFAULT 0 CHECK(contract_rev>=0);
ALTER TABLE dispatch_tickets ADD COLUMN effect_unconfirmed INTEGER NOT NULL DEFAULT 0 CHECK(effect_unconfirmed IN (0,1));

CREATE INDEX idx_work_order_envelope ON bot_work_orders(envelope_id) WHERE envelope_id IS NOT NULL;
CREATE INDEX idx_work_order_unit ON bot_work_orders(goal_id,work_unit_id) WHERE work_unit_id<>'';
CREATE INDEX idx_target_omp_hold ON dispatch_tickets(workspace_id) WHERE harness='omp' AND effect_unconfirmed=1;

UPDATE bot_dispatch_reservations SET usage_known=0,effect_confirmed=0,unknown_attempts=1-attempts WHERE state='frozen';
UPDATE campaign_budgets SET unknown_attempts=coalesce((SELECT sum(r.unknown_attempts)
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.goal_id=campaign_budgets.goal_id AND r.state='frozen'),0), unknown_tools=coalesce((SELECT sum(r.unknown_tools)
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id)
 WHERE d.goal_id=campaign_budgets.goal_id AND r.state='frozen'),0);
-- Quarantine first. Release only from verified local Target evidence, not from Home availability.
ALTER TABLE dispatch_tickets ADD COLUMN effect_resolution TEXT CHECK(effect_resolution IS NULL OR
 (json_valid(effect_resolution) AND json_type(effect_resolution)='object' AND length(CAST(effect_resolution AS BLOB))<=2048));
ALTER TABLE dispatch_tickets ADD COLUMN executor_unconfirmed INTEGER NOT NULL DEFAULT 0
 CHECK(executor_unconfirmed IN (0,1) AND (executor_unconfirmed=0 OR (session_id IS NOT NULL AND effect_unconfirmed=1)));
UPDATE dispatch_tickets SET executor_unconfirmed=1,effect_unconfirmed=1 WHERE session_id IS NOT NULL;
CREATE TRIGGER target_hold_init AFTER INSERT ON dispatch_tickets WHEN NEW.session_id IS NOT NULL BEGIN
 UPDATE dispatch_tickets SET executor_unconfirmed=1,effect_unconfirmed=1
  WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;
CREATE TRIGGER target_hold_admit BEFORE INSERT ON dispatch_tickets
WHEN NEW.state='preparing' AND EXISTS(SELECT 1 FROM dispatch_tickets t WHERE t.workspace_id=NEW.workspace_id
 AND ((t.harness='omp' AND (t.effect_unconfirmed=1 OR t.state IN ('preparing','running')))
 OR (NEW.harness='omp' AND (t.executor_unconfirmed=1 OR t.state IN ('preparing','running'))))) BEGIN
 SELECT RAISE(ABORT,'shared workspace busy');
END;
CREATE TRIGGER target_hold_issue BEFORE INSERT ON dispatch_effects
WHEN NEW.stage='issuing' AND NEW.effect IN ('acp_launch','acp_session','acp_prompt') BEGIN
 SELECT CASE WHEN NOT EXISTS(SELECT 1 FROM dispatch_tickets t WHERE t.home=NEW.home AND t.dispatch_id=NEW.dispatch_id
  AND t.harness='omp' AND t.state IN ('preparing','running') AND NOT EXISTS(
   SELECT 1 FROM dispatch_tickets s WHERE s.workspace_id=t.workspace_id AND (s.home<>t.home OR s.dispatch_id<>t.dispatch_id)
    AND ((s.harness='omp' AND s.effect_unconfirmed=1) OR s.executor_unconfirmed=1 OR s.state IN ('preparing','running')))) THEN RAISE(ABORT,'shared workspace not exclusive') END;
 UPDATE dispatch_tickets SET effect_unconfirmed=1 WHERE home=NEW.home AND dispatch_id=NEW.dispatch_id;
END;

DROP VIEW routine_campaign_usage;
CREATE VIEW routine_campaign_usage AS
 SELECT grant_id,episode_id,window_ms,attempt_id,NULL AS dispatch_id,attempts,
  requests+unknown_requests AS requests, tools+unknown_tools AS tools, active_ms+unknown_ms AS active_ms,
  0 AS ext_dispatches, 0 AS ext_wall_ms FROM routine_usage
 UNION ALL
 SELECT grant_id,episode_id,window_ms,NULL,dispatch_id,
  CASE WHEN state IN ('conditional','held') THEN 1 ELSE attempts+unknown_attempts END,
  CASE WHEN state IN ('conditional','held') THEN max_requests ELSE requests+unknown_requests END,
  CASE WHEN state IN ('conditional','held') THEN max_tools ELSE tools+unknown_tools END,
  CASE WHEN state IN ('conditional','held') THEN max_ms ELSE active_ms+unknown_ms END,
  CASE WHEN state IN ('conditional','held') THEN max_ext_dispatches ELSE ext_dispatches+unknown_ext_dispatches END,
  CASE WHEN state IN ('conditional','held') THEN max_ext_ms ELSE ext_wall_ms+unknown_ext_ms END
 FROM bot_dispatch_reservations WHERE grant_id IS NOT NULL AND state<>'released';

DROP TRIGGER notification_goal;
CREATE TRIGGER notification_goal AFTER UPDATE OF state,reason ON goals WHEN OLD.state<>NEW.state OR OLD.reason<>NEW.reason OR NEW.reason='session_fenced' BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='goal_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE goal_id=NEW.goal_id AND
  ((source_kind='goal' AND (event_type<>'goal.reconciliation_required' OR NEW.reconcile_event_revision IS NULL
    OR source_revision<>NEW.reconcile_event_revision)) OR (source_kind='card' AND NEW.state='cancelled')
    OR NEW.desired='cancelled' OR NEW.reason='session_fenced'))
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT OR IGNORE INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.revision,
 CASE WHEN NEW.reason='stall_no_progress' THEN 'goal.stalled'
      WHEN NEW.reason IN ('effect_outcome_unknown','budget_unknown','effect_unconfirmed','merge_partial') THEN 'goal.reconciliation_required'
      ELSE 'goal.'||NEW.state END,
 NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.state IN ('completed','blocked','budget_exhausted')
 AND (NEW.acceptance_version=1 OR NEW.reason NOT IN ('effect_outcome_unknown','budget_unknown','effect_unconfirmed','merge_partial'))
 AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

CREATE TRIGGER notification_reconcile AFTER UPDATE OF reconcile_event_revision ON goals
WHEN OLD.reconcile_event_revision IS NOT NEW.reconcile_event_revision BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='reconciliation_closed',revision=revision+1,due_ms=NULL
 WHERE state IN ('queued','retry_wait','delivery_unknown') AND event_id IN
  (SELECT event_id FROM notification_events WHERE source_kind='goal' AND source_id=NEW.goal_id
   AND event_type='goal.reconciliation_required' AND source_revision=OLD.reconcile_event_revision);
 INSERT OR IGNORE INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'goal',NEW.goal_id,NEW.reconcile_event_revision,'goal.reconciliation_required',NEW.bot_id,
  NEW.authority_revision,NEW.binding_id,NEW.control_session_id,NEW.goal_id
 WHERE NEW.reconcile_event_revision IS NOT NULL AND NEW.desired<>'cancelled'
  AND NEW.reason<>'session_fenced' AND NEW.objective<>'';
END;

CREATE TRIGGER delegation_envelope_stop AFTER UPDATE OF state ON bot_delegation_envelopes
WHEN NEW.state IN ('revoked','expired') AND OLD.state IN ('draft','active') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='envelope_revoked',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND (envelope_id=NEW.envelope_id OR dispatch_id IN
   (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.envelope_id=NEW.envelope_id));
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1
  WHERE state='active' AND order_id IN (SELECT order_id FROM bot_work_orders WHERE envelope_id=NEW.envelope_id);
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE o.envelope_id=NEW.envelope_id AND d.state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='envelope_revoked',control_revision=control_revision+1
  WHERE state IN ('staged','queued','admitting','running','reconciling') AND order_id IN
   (SELECT order_id FROM bot_work_orders WHERE envelope_id=NEW.envelope_id);
 INSERT OR IGNORE INTO bot_dispatch_outbox(dispatch_id,kind)
  SELECT d.dispatch_id,'cancel' FROM bot_dispatches d JOIN bot_work_orders o USING(order_id)
   WHERE o.envelope_id=NEW.envelope_id AND d.state='cancelling';
 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE OLD.state='active' AND goal_id=NEW.goal_id AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile')
   AND NOT EXISTS(SELECT 1 FROM bot_dispatches d JOIN bot_execution_grants a USING(grant_id)
    WHERE d.goal_id=NEW.goal_id AND a.state='active' AND d.state IN ('staged','queued','admitting','running','reconciling'))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges WHERE goal_id=NEW.goal_id AND settled_ms IS NULL);
END;

CREATE TRIGGER envelope_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='session_fenced',spec='{}',revision=revision+1
  WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;

CREATE TRIGGER envelope_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired='cancelled' OR NEW.state IN ('cancelled','failed','completed') BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='goal_stopped',revision=revision+1
  WHERE goal_id=NEW.goal_id AND state IN ('draft','active');
END;
CREATE TRIGGER envelope_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='authority_revoked',revision=revision+1
  WHERE bot_id=NEW.bot_id AND state IN ('draft','active');
END;
CREATE TRIGGER envelope_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_delegation_envelopes SET state='revoked',reason='binding_changed',revision=revision+1
  WHERE binding_id=NEW.binding_id AND state IN ('draft','active');
END;

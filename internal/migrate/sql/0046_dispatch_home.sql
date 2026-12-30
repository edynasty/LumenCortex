-- Orders freeze the reviewed contract, including a target independent of a
-- Watch's source. A Routine template is inert: only a concrete occurrence
-- can be consumed. Dependencies are keys, never copies of grant credentials.
CREATE TABLE bot_work_orders (
 order_id TEXT PRIMARY KEY, revision INTEGER NOT NULL CHECK(revision=1),
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id), authority_revision INTEGER NOT NULL,
 issuer TEXT NOT NULL, goal_id TEXT NOT NULL REFERENCES goals,
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings, scope_generation INTEGER NOT NULL,
 workspace_id TEXT NOT NULL, incarnation TEXT NOT NULL,
 routine_id TEXT REFERENCES routines, template_id TEXT REFERENCES bot_work_orders,
 episode_id TEXT REFERENCES goal_episodes, spec TEXT NOT NULL CHECK(json_valid(spec)),
 config_digest TEXT NOT NULL, digest TEXT NOT NULL,
 CHECK(template_id IS NULL OR (routine_id IS NOT NULL AND episode_id IS NOT NULL)),
 UNIQUE(template_id,episode_id)
) STRICT;
CREATE INDEX idx_dispatch_goal ON bot_work_orders(goal_id,episode_id);
CREATE INDEX idx_dispatch_binding ON bot_work_orders(binding_id);
CREATE TABLE bot_execution_grants (
 grant_id TEXT PRIMARY KEY, order_id TEXT NOT NULL UNIQUE REFERENCES bot_work_orders,
 revision INTEGER NOT NULL DEFAULT 1, digest TEXT NOT NULL, actor TEXT NOT NULL,
 client_id TEXT NOT NULL, generation TEXT NOT NULL, expires_ms INTEGER NOT NULL,
 state TEXT NOT NULL DEFAULT 'active' CHECK(state IN ('active','revoked'))
) STRICT;
CREATE TABLE bot_dispatches (
 dispatch_id TEXT PRIMARY KEY, home TEXT NOT NULL, order_id TEXT NOT NULL UNIQUE REFERENCES bot_work_orders,
 goal_id TEXT NOT NULL, episode_id TEXT NOT NULL, attempt_id TEXT REFERENCES goal_attempts,
 execution_id TEXT, call_ref TEXT, grant_id TEXT NOT NULL REFERENCES bot_execution_grants,
 state TEXT NOT NULL CHECK(state IN ('staged','queued','admitting','running','reconciling','cancelling','cancelled','blocked','failed','succeeded')),
 reason TEXT NOT NULL DEFAULT '', control_revision INTEGER NOT NULL DEFAULT 1,
 owner TEXT NOT NULL DEFAULT '', fence INTEGER NOT NULL DEFAULT 0, lease_ms INTEGER NOT NULL DEFAULT 0,
 created_ms INTEGER NOT NULL, started_ms INTEGER NOT NULL DEFAULT 0, deadline_ms INTEGER NOT NULL,
 target TEXT CHECK(json_valid(target)), result_id TEXT, evidence TEXT CHECK(json_valid(evidence)),
 resolution TEXT NOT NULL DEFAULT '',
 FOREIGN KEY(goal_id,episode_id) REFERENCES goal_episodes(goal_id,episode_id),
 UNIQUE(attempt_id,execution_id,call_ref), UNIQUE(dispatch_id,result_id),
 CHECK((attempt_id IS NULL)=(execution_id IS NULL)), CHECK((result_id IS NULL)=(evidence IS NULL))
) STRICT;
CREATE UNIQUE INDEX idx_dispatch_live ON bot_dispatches(goal_id) WHERE state NOT IN ('cancelled','blocked','failed','succeeded');
CREATE UNIQUE INDEX idx_dispatch_worker ON bot_dispatches((1)) WHERE owner<>'';
CREATE INDEX idx_dispatch_grant ON bot_dispatches(grant_id);
CREATE TABLE bot_dispatch_waits (
 dispatch_id TEXT PRIMARY KEY REFERENCES bot_dispatches, generation INTEGER NOT NULL,
 policy_revision INTEGER NOT NULL, direct_draft INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('waiting','ready','consumed','closed')),
 decision TEXT NOT NULL DEFAULT '', run_id TEXT, epoch INTEGER
) STRICT;
CREATE TABLE bot_dispatch_commands (
 operation_id TEXT PRIMARY KEY, actor TEXT NOT NULL, action TEXT NOT NULL,
 intent_digest TEXT NOT NULL, receipt TEXT NOT NULL CHECK(json_valid(receipt))
) STRICT;
CREATE TABLE bot_dispatch_events (
 seq INTEGER PRIMARY KEY, dispatch_id TEXT NOT NULL REFERENCES bot_dispatches,
 state TEXT NOT NULL, reason TEXT NOT NULL, revision INTEGER NOT NULL,
 at_ms INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec')*1000 AS INTEGER))
) STRICT;
CREATE INDEX idx_dispatch_history ON bot_dispatch_events(dispatch_id,seq);
CREATE TABLE bot_dispatch_instructions (
 instruction_id TEXT PRIMARY KEY, dispatch_id TEXT NOT NULL REFERENCES bot_dispatches,
 target TEXT NOT NULL, actor TEXT NOT NULL, body TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('submitted','queued','applied','observed','expired','rejected'))
) STRICT;
CREATE INDEX idx_dispatch_instruction ON bot_dispatch_instructions(dispatch_id,state);
CREATE TABLE bot_dispatch_outbox (
 seq INTEGER PRIMARY KEY, dispatch_id TEXT NOT NULL REFERENCES bot_dispatches,
 kind TEXT NOT NULL CHECK(kind IN ('start','cancel','steer','ack')), ref TEXT NOT NULL DEFAULT '', retry_ms INTEGER NOT NULL DEFAULT 0,
 UNIQUE(dispatch_id,kind,ref)
) STRICT;
CREATE TABLE bot_dispatch_reservations (
 dispatch_id TEXT PRIMARY KEY REFERENCES bot_dispatches,
 state TEXT NOT NULL CHECK(state IN ('conditional','held','released','settled','frozen')),
 grant_id TEXT REFERENCES routine_grants, episode_id TEXT NOT NULL REFERENCES goal_episodes, window_ms INTEGER,
 max_requests INTEGER NOT NULL, max_tools INTEGER NOT NULL, max_ms INTEGER NOT NULL,
 attempts INTEGER NOT NULL DEFAULT 0, requests INTEGER NOT NULL DEFAULT 0,
 tools INTEGER NOT NULL DEFAULT 0, active_ms INTEGER NOT NULL DEFAULT 0,
 unknown_requests INTEGER NOT NULL DEFAULT 0, unknown_tools INTEGER NOT NULL DEFAULT 0, unknown_ms INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX idx_dispatch_scope ON bot_dispatch_reservations(grant_id,episode_id,window_ms);
CREATE VIEW routine_campaign_usage AS
 SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM routine_usage
 UNION ALL SELECT grant_id,episode_id,window_ms,attempts,requests,tools,active_ms FROM bot_dispatch_reservations WHERE grant_id IS NOT NULL;

CREATE TRIGGER dispatch_created AFTER INSERT ON bot_dispatches BEGIN
 INSERT INTO bot_dispatch_events(dispatch_id,state,reason,revision) VALUES(NEW.dispatch_id,NEW.state,NEW.reason,NEW.control_revision);
END;
CREATE TRIGGER dispatch_transition AFTER UPDATE OF state,control_revision ON bot_dispatches
WHEN OLD.state<>NEW.state OR OLD.control_revision<>NEW.control_revision BEGIN
 INSERT INTO bot_dispatch_events(dispatch_id,state,reason,revision) VALUES(NEW.dispatch_id,NEW.state,NEW.reason,NEW.control_revision);
 DELETE FROM bot_dispatch_outbox WHERE dispatch_id=NEW.dispatch_id AND NEW.state NOT IN ('queued','running');
 INSERT INTO bot_dispatch_outbox(dispatch_id,kind) SELECT NEW.dispatch_id,'cancel' WHERE NEW.state='cancelling';
 UPDATE bot_dispatch_instructions SET state='expired' WHERE dispatch_id=NEW.dispatch_id AND NEW.state<>'running' AND state IN ('submitted','queued');
END;
-- Revocation never takes the cleanup lease away from the current worker.
-- Staged rows have no outbox and provably never left this database.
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
CREATE TRIGGER dispatch_goal_stop AFTER UPDATE OF state,desired ON goals
WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id=NEW.goal_id);
END;
CREATE TRIGGER dispatch_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active';
END;
CREATE TRIGGER dispatch_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE binding_id=NEW.binding_id);
END;
CREATE TRIGGER dispatch_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN
  (SELECT order_id FROM bot_work_orders WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 UPDATE bot_work_orders SET spec=json_set(spec,'$.objective','', '$.paths',json('[]')) WHERE goal_id IN
  (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
 UPDATE bot_dispatch_instructions SET body='' WHERE dispatch_id IN
  (SELECT d.dispatch_id FROM bot_dispatches d JOIN bot_work_orders o USING(order_id) WHERE json_extract(o.spec,'$.objective')='');
END;

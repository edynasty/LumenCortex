CREATE TEMP TABLE keep_51(ok INTEGER CHECK(ok=1));
INSERT INTO keep_51 SELECT
 NOT EXISTS(SELECT 1 FROM goals WHERE acceptance_version<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_work_orders WHERE spec_version<>1)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=21)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_reservations WHERE max_verify_ms<>0)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE worker_started_ms<>0 OR verify_remaining_ms<>0 OR verify_step IS NOT NULL OR spec_version<>1 OR acceptance_mode<>'final_sha256' OR base_oid<>'' OR created_ms<>0 OR candidate_tree<>'' OR candidate_oid<>'' OR seal_state<>'none' OR certificate IS NOT NULL OR acceptance_certificate IS NOT NULL);
DROP TABLE keep_51;

DROP TRIGGER dispatch_private_delete;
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

ALTER TABLE dispatch_tickets DROP COLUMN verify_step;
ALTER TABLE dispatch_tickets DROP COLUMN verify_remaining_ms;
ALTER TABLE dispatch_tickets DROP COLUMN worker_started_ms;
ALTER TABLE bot_dispatch_reservations DROP COLUMN max_verify_ms;
ALTER TABLE dispatch_tickets DROP COLUMN acceptance_certificate;
ALTER TABLE dispatch_tickets DROP COLUMN certificate;
ALTER TABLE dispatch_tickets DROP COLUMN seal_state;
ALTER TABLE dispatch_tickets DROP COLUMN candidate_oid;
ALTER TABLE dispatch_tickets DROP COLUMN candidate_tree;
ALTER TABLE dispatch_tickets DROP COLUMN created_ms;
ALTER TABLE dispatch_tickets DROP COLUMN base_oid;
ALTER TABLE dispatch_tickets DROP COLUMN acceptance_mode;
ALTER TABLE dispatch_tickets DROP COLUMN spec_version;
ALTER TABLE bot_dispatch_commands DROP COLUMN contract_minor;
ALTER TABLE bot_work_orders DROP COLUMN spec_version;
ALTER TABLE goals DROP COLUMN acceptance_version;

ALTER TABLE goals ADD COLUMN acceptance_version INTEGER NOT NULL DEFAULT 1 CHECK(acceptance_version IN (1,2));

ALTER TABLE bot_work_orders ADD COLUMN spec_version INTEGER NOT NULL DEFAULT 1 CHECK(spec_version IN (1,2));

ALTER TABLE bot_dispatch_commands ADD COLUMN contract_minor INTEGER NOT NULL DEFAULT 0 CHECK(contract_minor=0 OR contract_minor>=21);

ALTER TABLE dispatch_tickets ADD COLUMN spec_version INTEGER NOT NULL DEFAULT 1 CHECK(spec_version IN (1,2));
ALTER TABLE dispatch_tickets ADD COLUMN acceptance_mode TEXT NOT NULL DEFAULT 'final_sha256' CHECK(acceptance_mode IN ('final_sha256','checks','report_keys'));
ALTER TABLE dispatch_tickets ADD COLUMN base_oid TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN created_ms INTEGER NOT NULL DEFAULT 0 CHECK(created_ms>=0);
ALTER TABLE dispatch_tickets ADD COLUMN candidate_tree TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN candidate_oid TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_tickets ADD COLUMN seal_state TEXT NOT NULL DEFAULT 'none' CHECK(seal_state IN ('none','prepared','verified','pinned','blocked','outcome_unknown'));
ALTER TABLE dispatch_tickets ADD COLUMN certificate TEXT CHECK(certificate IS NULL OR (json_valid(certificate) AND json_type(certificate)='object' AND length(CAST(certificate AS BLOB))<4096));

ALTER TABLE dispatch_tickets ADD COLUMN acceptance_certificate TEXT CHECK(acceptance_certificate IS NULL OR (json_valid(acceptance_certificate) AND json_type(acceptance_certificate)='object' AND length(CAST(acceptance_certificate AS BLOB))<4096));

ALTER TABLE bot_dispatch_reservations ADD COLUMN max_verify_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_verify_ms BETWEEN 0 AND 86400000);
ALTER TABLE dispatch_tickets ADD COLUMN worker_started_ms INTEGER NOT NULL DEFAULT 0 CHECK(worker_started_ms>=0);
ALTER TABLE dispatch_tickets ADD COLUMN verify_remaining_ms INTEGER NOT NULL DEFAULT 0 CHECK(verify_remaining_ms BETWEEN 0 AND 86400000);
ALTER TABLE dispatch_tickets ADD COLUMN verify_step TEXT CHECK(verify_step IS NULL OR (json_valid(verify_step) AND json_type(verify_step)='object'));

DROP TRIGGER dispatch_private_delete;
CREATE TRIGGER dispatch_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active'
  AND order_id IN (SELECT order_id FROM bot_work_orders WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 -- Only trusted identity and numeric cleanup inputs survive. Never copy unknown V2 keys.
 UPDATE bot_work_orders SET spec=CASE WHEN spec_version=1 THEN json_set(spec,'$.objective','', '$.paths',json('[]'))
  ELSE json_object('goalId',goal_id,'bindingId',binding_id,'harness',CASE json_extract(spec,'$.harness') WHEN 'omp' THEN 'omp' WHEN 'lcx' THEN 'lcx' END,
   'limits',json_object('maxRequests',CAST(json_extract(spec,'$.limits.maxRequests') AS INTEGER),
    'maxTools',CAST(json_extract(spec,'$.limits.maxTools') AS INTEGER),
    'maxWallMs',CAST(json_extract(spec,'$.limits.maxWallMs') AS INTEGER),
    'verifyMs',CAST(json_extract(spec,'$.limits.verifyMs') AS INTEGER),
    'deadlineMs',CAST(json_extract(spec,'$.limits.deadlineMs') AS INTEGER))) END
  WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
 UPDATE bot_dispatch_instructions SET body='' WHERE dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref));
 UPDATE goals SET
  objective=CASE WHEN NEW.scope_kind='privacy' THEN '' ELSE objective END,
  acceptance=CASE WHEN NEW.scope_kind='privacy' THEN '{}' ELSE acceptance END,
  state=CASE WHEN active_attempt IS NOT NULL THEN 'recovering' WHEN state IN ('completed','failed','cancelled') THEN state ELSE 'blocked' END,
  reason='session_fenced',due_ms=NULL,revision=revision+1
  WHERE acceptance_version=2 AND (reason<>'session_fenced' OR (NEW.scope_kind='privacy' AND (objective<>'' OR acceptance<>'{}')))
   AND goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
    UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
    UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;

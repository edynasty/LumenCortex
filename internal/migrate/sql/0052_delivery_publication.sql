CREATE TABLE bot_dispatch_merges (
 merge_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL UNIQUE,
 goal_id TEXT NOT NULL, episode_id TEXT NOT NULL,
 dispatch_id TEXT NOT NULL REFERENCES bot_dispatches(dispatch_id),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 manual_approval_id TEXT REFERENCES bot_dispatch_commands(operation_id)
  CHECK(manual_approval_id IS NULL OR manual_approval_id=operation_id),
 target_ref TEXT NOT NULL, source_commit TEXT NOT NULL, source_tree TEXT NOT NULL,
 expected_old_oid TEXT NOT NULL DEFAULT '', candidate_oid TEXT NOT NULL DEFAULT '', candidate_tree TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('staged','queued','verifying','issuing','applied','no_change',
  'superseded_base','conflict','check_failed','outcome_unknown','cancelled','blocked')),
 reason TEXT NOT NULL DEFAULT '',
 certificate TEXT CHECK(certificate IS NULL OR (json_valid(certificate) AND json_type(certificate)='object' AND length(CAST(certificate AS BLOB))<4096)),
 acceptance_certificate TEXT CHECK(acceptance_certificate IS NULL OR (json_valid(acceptance_certificate) AND json_type(acceptance_certificate)='object' AND length(CAST(acceptance_certificate AS BLOB))<4096)),
 owner TEXT NOT NULL DEFAULT '', fence INTEGER NOT NULL DEFAULT 0 CHECK(fence>=0),
 lease_ms INTEGER NOT NULL DEFAULT 0 CHECK(lease_ms>=0), created_ms INTEGER NOT NULL, settled_ms INTEGER,
 publish_deadline_ms INTEGER NOT NULL CHECK(publish_deadline_ms>created_ms),
 FOREIGN KEY(goal_id,episode_id) REFERENCES goal_episodes(goal_id,episode_id),
 CHECK((state IN ('staged','queued','verifying','issuing','outcome_unknown'))=(settled_ms IS NULL)),
 CHECK(state NOT IN ('issuing','applied') OR (expected_old_oid<>'' AND candidate_oid<>'' AND candidate_tree<>'' AND certificate IS NOT NULL))
) STRICT;
CREATE UNIQUE INDEX idx_dispatch_merge_active ON bot_dispatch_merges(dispatch_id)
 WHERE state IN ('staged','queued','verifying','issuing','outcome_unknown','applied','no_change');
CREATE UNIQUE INDEX idx_merge_ref_owner ON bot_dispatch_merges(binding_id,target_ref)
 WHERE state IN ('verifying','issuing','outcome_unknown');
CREATE INDEX idx_dispatch_merge_goal ON bot_dispatch_merges(goal_id,state,created_ms);

ALTER TABLE bot_dispatch_merges ADD COLUMN verify_remaining_ms INTEGER NOT NULL DEFAULT 0 CHECK(verify_remaining_ms BETWEEN 0 AND 86400000);
ALTER TABLE bot_dispatch_merges ADD COLUMN verify_step TEXT CHECK(verify_step IS NULL OR (json_valid(verify_step) AND json_type(verify_step)='object'));

CREATE TRIGGER merge_manual_required BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NULL BEGIN
 SELECT RAISE(ABORT,'manual publication approval required');
END;
CREATE TRIGGER merge_approval_identity BEFORE INSERT ON bot_dispatch_merges
WHEN NEW.manual_approval_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands
 WHERE operation_id=NEW.manual_approval_id AND action='bot.dispatch.merge' AND contract_minor>=22) BEGIN
 SELECT RAISE(ABORT,'unrecognized publication approval');
END;
CREATE TRIGGER merge_approval_immutable BEFORE UPDATE OF manual_approval_id,operation_id,dispatch_id,goal_id,episode_id,binding_id,target_ref,source_commit,source_tree,publish_deadline_ms ON bot_dispatch_merges BEGIN
 SELECT RAISE(ABORT,'immutable publication identity');
END;
CREATE TRIGGER merge_terminal_wake AFTER UPDATE OF state ON bot_dispatch_merges
WHEN OLD.settled_ms IS NULL AND NEW.settled_ms IS NOT NULL BEGIN
 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE goal_id=NEW.goal_id AND episode_id=NEW.episode_id AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile');
END;

DROP TRIGGER dispatch_grant_stop;
CREATE TRIGGER dispatch_grant_stop AFTER UPDATE OF state ON bot_execution_grants
WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_reservations SET state='released' WHERE state='conditional' AND dispatch_id IN
  (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='staged');
 UPDATE bot_dispatches SET state=CASE state WHEN 'staged' THEN 'cancelled' ELSE 'cancelling' END,
  reason='grant_revoked',control_revision=control_revision+1
  WHERE grant_id=NEW.grant_id AND state IN ('staged','queued','admitting','running','reconciling');
 UPDATE goals SET state='blocked',reason='dispatch_revoked',revision=revision+1
  WHERE acceptance_version=1 AND state='paused' AND reason='waiting_dispatch' AND goal_id IN
   (SELECT goal_id FROM bot_dispatches WHERE grant_id=NEW.grant_id AND state='cancelling');

 UPDATE goals SET state='ready',due_ms=CAST(unixepoch('subsec')*1000 AS INTEGER),reason='reduce_pending',revision=revision+1
  WHERE acceptance_version=2 AND state='paused' AND desired='active' AND reason IN ('waiting_dispatch','waiting_publish','waiting_reconcile')
   AND EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.grant_id=NEW.grant_id AND d.goal_id=goals.goal_id
    AND (d.state IN ('cancelling','cancelled') OR (goals.reason='waiting_publish' AND d.state='succeeded' AND d.episode_id=goals.episode_id)))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatches s JOIN bot_execution_grants a USING(grant_id)
    WHERE s.goal_id=goals.goal_id AND a.state='active' AND s.state IN ('staged','queued','admitting','running','reconciling'))
   AND NOT EXISTS(SELECT 1 FROM bot_dispatch_merges m WHERE m.goal_id=goals.goal_id AND m.settled_ms IS NULL);
END;

ALTER TABLE host_command_receipts ADD COLUMN apply_checkout TEXT;
ALTER TABLE host_command_receipts ADD COLUMN apply_state TEXT CHECK(apply_state IN ('issuing','applied','partial','outcome_unknown','unchanged','resolved'));
ALTER TABLE host_command_receipts ADD COLUMN apply_proof TEXT
 CHECK(apply_proof IS NULL OR (json_valid(apply_proof) AND json_type(apply_proof)='object' AND length(CAST(apply_proof AS BLOB))<=4096))
 CHECK(apply_state IS NULL OR (method='worktrees.verifyAndApply' AND coalesce(length(apply_checkout),0)>0 AND apply_proof IS NOT NULL AND
  CASE apply_state WHEN 'issuing' THEN phase='admitted' AND disposition='cleanup_pending'
   WHEN 'partial' THEN phase='settled' AND disposition='outcome_unknown'
   WHEN 'outcome_unknown' THEN phase='settled' AND disposition='outcome_unknown'
   ELSE phase IN ('settled','tombstone') AND disposition='' END));

CREATE UNIQUE INDEX idx_apply_unresolved ON host_command_receipts(apply_checkout)
 WHERE apply_state IN ('issuing','partial','outcome_unknown');
CREATE TRIGGER apply_keep_proof BEFORE UPDATE ON host_command_receipts
WHEN OLD.apply_state IN ('issuing','partial','outcome_unknown') AND
 (NEW.apply_state IS NULL OR NEW.apply_checkout IS NOT OLD.apply_checkout OR NEW.apply_proof IS NOT OLD.apply_proof
  OR (OLD.apply_state IN ('partial','outcome_unknown') AND NEW.apply_state NOT IN ('partial','outcome_unknown','resolved'))) BEGIN
 SELECT RAISE(ABORT,'preserve checkout evidence');
END;
CREATE TRIGGER apply_keep_unresolved BEFORE DELETE ON host_command_receipts
WHEN OLD.apply_state IN ('issuing','partial','outcome_unknown') BEGIN
 SELECT RAISE(ABORT,'checkout requires reconciliation');
END;

CREATE TRIGGER merge_goal_stop AFTER UPDATE OF state,desired ON goals WHEN NEW.desired<>'active' OR NEW.state IN ('blocked','cancelled','failed','completed','budget_exhausted') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='goal_stopped',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND goal_id=NEW.goal_id;
END;

CREATE TRIGGER merge_grant_stop AFTER UPDATE OF state ON bot_execution_grants WHEN NEW.state='revoked' AND OLD.state='active' BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='grant_revoked',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND dispatch_id IN
   (SELECT dispatch_id FROM bot_dispatches WHERE grant_id=NEW.grant_id);
END;

CREATE TRIGGER merge_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_dispatch_merges SET state='cancelled',reason='session_fenced',fence=fence+1,settled_ms=CAST(unixepoch('subsec')*1000 AS INTEGER)
  WHERE state IN ('staged','queued','verifying') AND goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref
   UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
   UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref);
END;

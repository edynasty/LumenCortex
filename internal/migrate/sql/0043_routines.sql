-- One immutable definition per proposal. A changed contract requires a new
-- proposal and a fresh Owner approval. Neither a grant nor a Goal exists at
-- proposal time. The session/run are provenance, not an executable payload.
CREATE TABLE routines (
 routine_id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 binding_id TEXT REFERENCES bot_workspace_bindings(binding_id), authority_revision INTEGER NOT NULL,
 scope_generation INTEGER NOT NULL, incarnation TEXT NOT NULL,
 session_id TEXT NOT NULL, run_id TEXT NOT NULL, epoch INTEGER NOT NULL CHECK(epoch>0), execution_id TEXT NOT NULL,
 spec TEXT NOT NULL CHECK(json_valid(spec)), digest TEXT NOT NULL, deadline_ms INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 state TEXT NOT NULL DEFAULT 'proposed' CHECK(state IN ('proposed','rejected','invalidated','approved_disabled','enabled','paused','disabled','blocked','revoked','completed','expired')),
 reason TEXT NOT NULL DEFAULT '', goal_id TEXT REFERENCES goals, next_ms INTEGER,
 UNIQUE(session_id,run_id,epoch,execution_id), CHECK(state!='enabled' OR goal_id IS NOT NULL)
) STRICT;
CREATE UNIQUE INDEX idx_routine_goal ON routines(goal_id) WHERE goal_id IS NOT NULL;
CREATE INDEX idx_routine_due ON routines(next_ms) WHERE state='enabled' AND next_ms IS NOT NULL;
CREATE INDEX idx_routine_expiry ON routines(deadline_ms) WHERE state IN ('proposed','approved_disabled','enabled','paused','disabled');
CREATE INDEX idx_routine_source ON routines(session_id);
CREATE TABLE routine_grants (
 grant_id TEXT PRIMARY KEY, routine_id TEXT NOT NULL UNIQUE REFERENCES routines,
 digest TEXT NOT NULL, actor TEXT NOT NULL, approved_ms INTEGER NOT NULL,
 client_id TEXT NOT NULL, generation TEXT NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1, state TEXT NOT NULL DEFAULT 'active' CHECK(state IN ('active','revoked','expired'))
) STRICT;
-- Operation replay returns the original body-free result even after a later
-- pause, revoke or privacy fence. It never runs a transition twice.
CREATE TABLE routine_commands (
 operation_id TEXT PRIMARY KEY, routine_id TEXT NOT NULL REFERENCES routines,
 action TEXT NOT NULL, actor TEXT NOT NULL, intent_digest TEXT NOT NULL,
 expected_revision INTEGER NOT NULL, digest TEXT NOT NULL,
 state TEXT NOT NULL, revision INTEGER NOT NULL, goal_id TEXT, grant_revision INTEGER NOT NULL,
 UNIQUE(routine_id,revision)
) STRICT;
-- Event IDs are transport identities. Re-reporting a task/run under another
-- Event ID must not generate an additional Discovery episode.
CREATE TABLE routine_work (
 routine_id TEXT NOT NULL REFERENCES routines, work_key TEXT NOT NULL,
 event_id TEXT NOT NULL, PRIMARY KEY(routine_id,work_key), UNIQUE(routine_id,event_id)
) STRICT;

-- Bind copies of the reviewed objective to the native retraction walk. A
-- Watch's isolated Episode sessions are consumers of its control session;
-- they are not child Runs and confer no additional authority.
CREATE TRIGGER routine_origin AFTER UPDATE OF goal_id ON routines WHEN OLD.goal_id IS NULL AND NEW.goal_id IS NOT NULL
BEGIN
 INSERT INTO derived_origins(session_id,kind,target_ref,source_kind,source_ref,origin_class,lineage_complete,created_at,updated_at)
 SELECT control_session_id,'artifact','routine:'||NEW.routine_id,'session',NEW.session_id,'agent_generated',0,
  strftime('%Y-%m-%dT%H:%M:%fZ','now'),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM goals WHERE goal_id=NEW.goal_id;
END;
-- All Watch Episodes copy the control objective, including manual Watches
-- that predate the Routine tables. A downgrade may have retained the edge.
INSERT INTO derived_origins(session_id,kind,target_ref,source_kind,source_ref,origin_class,lineage_complete,created_at,updated_at)
 SELECT e.session_id,'artifact','episode:'||e.episode_id,'session',g.control_session_id,'agent_generated',0,
  strftime('%Y-%m-%dT%H:%M:%fZ','now'),strftime('%Y-%m-%dT%H:%M:%fZ','now')
 FROM goal_episodes e JOIN goals g USING(goal_id) JOIN sessions s ON s.id=e.session_id
 WHERE g.control_session_id!=e.session_id AND NOT EXISTS(SELECT 1 FROM derived_origins d
  WHERE d.session_id=e.session_id AND d.source_kind='session' AND d.source_ref=g.control_session_id AND d.target_ref='episode:'||e.episode_id);
CREATE TRIGGER routine_episode_origin AFTER INSERT ON goal_episodes
BEGIN
 INSERT INTO derived_origins(session_id,kind,target_ref,source_kind,source_ref,origin_class,lineage_complete,created_at,updated_at)
 SELECT NEW.session_id,'artifact','episode:'||NEW.episode_id,'session',control_session_id,'agent_generated',0,
  strftime('%Y-%m-%dT%H:%M:%fZ','now'),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM goals
 WHERE goal_id=NEW.goal_id AND control_session_id!=NEW.session_id;
END;

-- Settlement, recovery, effect barriers and an unavailable Watch source all
-- stop the same campaign. A paused/disabled attempt must also stay stopped if
-- settlement uncovers an unknown effect. Never supersede an explicit revoke.
CREATE TRIGGER routine_goal_stop AFTER UPDATE OF state ON goals
WHEN NEW.state IN ('blocked','failed','completed','cancelled','budget_exhausted') OR
 (NEW.state='paused' AND NEW.reason='owner_paused')
BEGIN
 UPDATE routines SET state=CASE NEW.state WHEN 'completed' THEN 'completed' WHEN 'paused' THEN 'paused' ELSE 'blocked' END,
  reason=NEW.reason, revision=revision+1
 WHERE goal_id=NEW.goal_id AND (state='enabled' OR (state IN ('paused','disabled') AND NEW.state!='paused'));
END;

-- Revocation is one writer transaction, including the grant fence and the
-- exact Goal's intent. Leave a live attempt, its ledger and active Episode
-- intact for normal settlement/reconciliation by the exclusive owner.
CREATE TRIGGER routine_stop AFTER UPDATE OF state ON routines
WHEN NEW.state IN ('revoked','expired') AND NEW.state!=OLD.state
BEGIN
 UPDATE routine_grants SET state=NEW.state,revision=revision+1 WHERE routine_id=NEW.routine_id AND state='active';
 UPDATE goals SET desired=CASE WHEN NEW.state='revoked' THEN 'cancelled' ELSE 'paused' END,
  state=CASE WHEN active_attempt IS NOT NULL THEN CASE WHEN NEW.state='revoked' THEN 'cancelling' ELSE 'recovering' END
             WHEN NEW.state='revoked' THEN 'cancelled' ELSE 'budget_exhausted' END,
  reason=NEW.reason,due_ms=NULL,revision=revision+1
 WHERE goal_id=NEW.goal_id AND state NOT IN ('completed','failed','cancelled','blocked','budget_exhausted');
 UPDATE goal_episodes SET state='cancelled' WHERE goal_id=NEW.goal_id AND state='active'
  AND EXISTS(SELECT 1 FROM goals WHERE goal_id=NEW.goal_id AND active_attempt IS NULL);
 UPDATE goal_events SET state='cancelled' WHERE goal_id=NEW.goal_id AND state IN ('received','assigned')
  AND EXISTS(SELECT 1 FROM goals WHERE goal_id=NEW.goal_id AND active_attempt IS NULL);
END;
CREATE TRIGGER routine_authority AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR OLD.revision!=NEW.revision OR OLD.generation!=NEW.generation OR OLD.client_id!=NEW.client_id
BEGIN
 UPDATE routines SET state=CASE WHEN state='proposed' THEN 'invalidated' ELSE 'revoked' END,
  reason='authority_revoked',revision=revision+1
 WHERE bot_id=NEW.bot_id AND state IN ('proposed','approved_disabled','enabled','paused','disabled','blocked');
END;
CREATE TRIGGER routine_binding AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state!='active' OR NEW.scope_generation!=OLD.scope_generation OR NEW.db_incarnation!=OLD.db_incarnation
BEGIN
 UPDATE routines SET state=CASE WHEN state='proposed' THEN 'invalidated' ELSE 'revoked' END,
  reason='binding_revoked',revision=revision+1
 WHERE binding_id=NEW.binding_id AND state IN ('proposed','approved_disabled','enabled','paused','disabled','blocked');
END;
CREATE TRIGGER routine_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy')
BEGIN
 -- Stop a manual Watch even before its first Episode exists. A live attempt
 -- must retain its lease until the ordinary outcome/effect settlement.
 UPDATE goals SET state=CASE WHEN active_attempt IS NULL THEN 'blocked' ELSE 'recovering' END,
  reason='session_fenced',due_ms=NULL,revision=revision+1
 WHERE control_session_id=NEW.scope_ref AND mode='watch' AND state NOT IN ('completed','failed','cancelled','blocked')
  AND NOT EXISTS(SELECT 1 FROM routines r WHERE r.goal_id=goals.goal_id);
 UPDATE routines SET spec='{}', state=CASE WHEN EXISTS(SELECT 1 FROM routine_grants a WHERE a.routine_id=routines.routine_id)
  THEN 'revoked' ELSE 'invalidated' END,reason='session_fenced',revision=revision+1
 WHERE spec!='{}' AND (session_id=NEW.scope_ref OR (binding_id IS NULL AND json_extract(spec,'$.trigger.source')=NEW.scope_ref)
  OR goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref)
  OR goal_id IN (SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref));
END;
CREATE TRIGGER routine_redact_goal AFTER UPDATE OF spec ON routines WHEN NEW.spec='{}' AND NEW.goal_id IS NOT NULL
BEGIN
 UPDATE goals SET objective='',acceptance='{}',reason='session_fenced',revision=revision+1
 WHERE objective!='' AND goal_id=NEW.goal_id;
END;

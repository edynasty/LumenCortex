-- A campaign is one explicit grant. Session history and run outcomes stay in
-- their native tables. Control receipts survive privacy deletion; bodies do not.
CREATE TABLE goals (
 goal_id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 binding_id TEXT REFERENCES bot_workspace_bindings(binding_id), authority_revision INTEGER NOT NULL,
 control_session_id TEXT NOT NULL UNIQUE, mode TEXT NOT NULL CHECK(mode IN ('continuous','watch')),
 objective TEXT NOT NULL, acceptance TEXT NOT NULL CHECK(json_valid(acceptance)), spec_digest TEXT NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 desired TEXT NOT NULL DEFAULT 'active' CHECK(desired IN ('active','paused','cancelled')),
 state TEXT NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','ready','waiting_event','running','cancelling','recovering','paused','cancelled','completed','blocked','budget_exhausted','failed')),
 reason TEXT NOT NULL DEFAULT '', episode_id TEXT, active_attempt TEXT,
 fence INTEGER NOT NULL DEFAULT 0 CHECK(fence>=0), due_ms INTEGER, updated_ms INTEGER NOT NULL,
 CHECK((active_attempt IS NOT NULL)=(state IN ('running','cancelling','recovering'))),
 CHECK((state='ready')=(due_ms IS NOT NULL))
) STRICT;
CREATE INDEX idx_goal_due ON goals(due_ms,goal_id) WHERE state='ready';
CREATE TABLE session_goal_policy (
 session_id TEXT PRIMARY KEY, enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)), revision INTEGER NOT NULL DEFAULT 1
) STRICT;
CREATE TABLE goal_episodes (
 episode_id TEXT PRIMARY KEY, goal_id TEXT NOT NULL REFERENCES goals, episode_key TEXT NOT NULL,
 session_id TEXT NOT NULL UNIQUE, state TEXT NOT NULL CHECK(state IN ('active','settled','cancelled','blocked')),
 attempts INTEGER NOT NULL DEFAULT 0, stall_count INTEGER NOT NULL DEFAULT 0, high_water INTEGER NOT NULL DEFAULT 0,
 UNIQUE(goal_id,episode_key), UNIQUE(goal_id,episode_id)
) STRICT;
CREATE UNIQUE INDEX idx_goal_episode ON goal_episodes(goal_id) WHERE state='active';
-- One campaign per immutable goal contract. Increases are explicit CAS grants;
-- a new event or reconnect never creates a fresh campaign.
CREATE TABLE campaign_budgets (
 goal_id TEXT PRIMARY KEY REFERENCES goals, max_attempts INTEGER NOT NULL CHECK(max_attempts>0),
 max_requests INTEGER NOT NULL CHECK(max_requests>0), max_tools INTEGER NOT NULL CHECK(max_tools>=0),
 max_active_ms INTEGER NOT NULL CHECK(max_active_ms>0), deadline_ms INTEGER NOT NULL,
 attempts INTEGER NOT NULL DEFAULT 0, requests INTEGER NOT NULL DEFAULT 0, tools INTEGER NOT NULL DEFAULT 0,
 active_ms INTEGER NOT NULL DEFAULT 0, unknown_requests INTEGER NOT NULL DEFAULT 0, unknown_ms INTEGER NOT NULL DEFAULT 0
) STRICT;
-- The attempt *is* the reservation until settled. Its owner and monotone
-- generation fence delayed admission, not the lifetime of the sqlite writer.
CREATE TABLE goal_attempts (
 attempt_id TEXT PRIMARY KEY, goal_id TEXT NOT NULL, episode_id TEXT NOT NULL,
 ordinal INTEGER NOT NULL, owner TEXT NOT NULL, fence INTEGER NOT NULL, lease_ms INTEGER NOT NULL,
 policy_revision INTEGER NOT NULL, started_ms INTEGER NOT NULL, deadline_ms INTEGER NOT NULL,
 request_limit INTEGER NOT NULL, tool_limit INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('reserved','running','settled')),
 session_id TEXT NOT NULL, run_id TEXT, run_epoch INTEGER, settled_ms INTEGER,
 reason TEXT NOT NULL DEFAULT '', FOREIGN KEY(goal_id,episode_id) REFERENCES goal_episodes(goal_id,episode_id),
 UNIQUE(episode_id,ordinal), UNIQUE(goal_id,fence), UNIQUE(session_id,run_epoch),
 CHECK((state='settled')=(settled_ms IS NOT NULL)), CHECK((run_id IS NULL)=(run_epoch IS NULL)),
 CHECK(state!='running' OR run_epoch IS NOT NULL)
) STRICT;
-- One active owner on the entire Home, including the interval before BeginRun.
CREATE UNIQUE INDEX idx_goal_runner ON goal_attempts((1)) WHERE state!='settled';
CREATE TABLE campaign_ledger (
 attempt_id TEXT NOT NULL REFERENCES goal_attempts, kind TEXT NOT NULL CHECK(kind IN ('request','tool')),
 unit_id TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('reserved','spent','released','unknown')),
 PRIMARY KEY(attempt_id,kind,unit_id)
) STRICT;
CREATE TABLE goal_decisions (
 attempt_id TEXT PRIMARY KEY REFERENCES goal_attempts, state TEXT NOT NULL, reason TEXT NOT NULL,
 evidence INTEGER NOT NULL, stalls INTEGER NOT NULL, decided_ms INTEGER NOT NULL
) STRICT;
CREATE TABLE goal_triggers (
 goal_id TEXT PRIMARY KEY REFERENCES goals, source TEXT NOT NULL, incarnation TEXT NOT NULL,
 event_type TEXT NOT NULL, cursor INTEGER NOT NULL DEFAULT 0, initialized INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE goal_events (
 goal_id TEXT NOT NULL REFERENCES goal_triggers, source_event_id TEXT NOT NULL, cursor INTEGER NOT NULL,
 episode_id TEXT REFERENCES goal_episodes, state TEXT NOT NULL CHECK(state IN ('received','assigned','consumed','cancelled')),
 PRIMARY KEY(goal_id,source_event_id), UNIQUE(goal_id,cursor)
) STRICT;
CREATE INDEX idx_goal_inbox ON goal_events(goal_id,cursor) WHERE state='received';
CREATE TABLE goal_effect_inspections (
 attempt_id TEXT NOT NULL REFERENCES goal_attempts, execution_id TEXT NOT NULL,
 outcome TEXT NOT NULL, disposition TEXT NOT NULL, resolution TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(attempt_id,execution_id)
) STRICT;
-- The only user-authored content in the controller belongs to its private
-- control session. Revoke on the privacy fence, before erasing that session.
CREATE TRIGGER goal_private_delete AFTER INSERT ON source_fences WHEN NEW.scope_kind='privacy'
BEGIN
 UPDATE goals SET objective='',acceptance='{}',revision=revision+1,
  state=CASE WHEN active_attempt IS NOT NULL THEN 'recovering' WHEN state IN ('completed','failed','cancelled') THEN state ELSE 'blocked' END,
  reason='session_fenced',due_ms=NULL
 WHERE control_session_id=NEW.scope_ref OR goal_id IN (SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref);
END;

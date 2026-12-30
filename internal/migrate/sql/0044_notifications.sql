-- A private Home owns one channel registry. Only the current destination and a
-- dedicated environment *name* are held here; no secret, response or message.
CREATE TABLE notification_channels (
 channel_id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL, revision INTEGER NOT NULL CHECK(revision>0),
 kind TEXT NOT NULL CHECK(kind IN ('system','webhook')),
 state TEXT NOT NULL CHECK(state IN ('enabled','disabled','blocked')), reason TEXT NOT NULL DEFAULT '',
 endpoint TEXT NOT NULL, secret_env TEXT NOT NULL,
 CHECK((kind='system' AND endpoint='' AND secret_env='') OR
       (kind='webhook' AND endpoint<>'' AND secret_env GLOB 'LCX_NOTIFY_*'))
) STRICT;

-- The event is an immutable minimal projection, not a serialized business row.
-- No channel at commit time means zero deliveries, never retrospective fanout.
CREATE TABLE notification_events (
 event_id TEXT PRIMARY KEY DEFAULT ('event_'||lower(hex(randomblob(16)))),
 source_kind TEXT NOT NULL CHECK(source_kind IN ('card','routine','goal','test')),
 source_id TEXT NOT NULL, source_revision INTEGER NOT NULL, event_type TEXT NOT NULL,
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id), authority_revision INTEGER NOT NULL,
 binding_id TEXT, session_id TEXT, goal_id TEXT, test_channel_id TEXT,
 occurred_ms INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec')*1000 AS INTEGER)),
 expires_ms INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec')*1000 AS INTEGER)+86400000),
 CHECK((source_kind='test')=(test_channel_id IS NOT NULL)),
 UNIQUE(source_kind,source_id,source_revision,event_type)
) STRICT;
CREATE UNIQUE INDEX idx_notification_test ON notification_events(source_id) WHERE source_kind='test';
CREATE INDEX idx_notification_retention ON notification_events(expires_ms);
CREATE INDEX idx_notification_session ON notification_events(session_id);
CREATE INDEX idx_notification_goal ON notification_events(goal_id);
CREATE INDEX idx_notification_binding ON notification_events(binding_id);

-- due_ms is a send time for queued retries, and a reclaim time while delivering.
-- The monotonic revision fences a late completion after a claim has been lost.
CREATE TABLE notification_deliveries (
 delivery_id TEXT PRIMARY KEY DEFAULT ('delivery_'||lower(hex(randomblob(16)))),
 event_id TEXT NOT NULL REFERENCES notification_events ON DELETE CASCADE,
 channel_id TEXT NOT NULL REFERENCES notification_channels, channel_revision INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0), attempts INTEGER NOT NULL DEFAULT 0 CHECK(attempts BETWEEN 0 AND 7),
 state TEXT NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','delivering','retry_wait','delivery_unknown','accepted','permanent_failure','unavailable','expired','suppressed','exhausted')),
 due_ms INTEGER, reason TEXT NOT NULL DEFAULT '',
 CHECK((due_ms IS NOT NULL)=(state IN ('queued','delivering','retry_wait','delivery_unknown'))),
 UNIQUE(event_id,channel_id)
) STRICT;
CREATE INDEX idx_notification_due ON notification_deliveries(due_ms,delivery_id) WHERE due_ms IS NOT NULL;
CREATE INDEX idx_notification_channel ON notification_deliveries(channel_id,state);
CREATE UNIQUE INDEX idx_notification_sender ON notification_deliveries(channel_id) WHERE state='delivering';

CREATE TRIGGER notification_fanout AFTER INSERT ON notification_events BEGIN
 INSERT INTO notification_deliveries(event_id,channel_id,channel_revision,due_ms)
 SELECT NEW.event_id,channel_id,revision,NEW.occurred_ms FROM notification_channels
 WHERE state='enabled' AND bot_id=NEW.bot_id AND authority_revision=NEW.authority_revision
 AND (NEW.test_channel_id IS NULL OR channel_id=NEW.test_channel_id AND revision=NEW.source_revision);
END;

-- Do not rewrite the outcome of a send already in progress. A worker checks
-- this revision again before sending and before scheduling another attempt.
CREATE TRIGGER notification_channel_changed AFTER UPDATE OF revision ON notification_channels
WHEN OLD.revision<>NEW.revision BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='channel_changed',revision=revision+1,due_ms=NULL
 WHERE channel_id=NEW.channel_id AND state IN ('queued','retry_wait','delivery_unknown');
END;
CREATE TRIGGER notification_authority_changed AFTER UPDATE OF revision,revoked ON bot_authority
WHEN OLD.revision<>NEW.revision OR NEW.revoked=1 BEGIN
 UPDATE notification_channels SET state='blocked',reason='authority_changed',revision=revision+1
 WHERE bot_id=NEW.bot_id AND state='enabled';
END;
CREATE TRIGGER notification_binding_changed AFTER UPDATE OF state ON bot_workspace_bindings
WHEN OLD.state='active' AND NEW.state='blocked' BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='binding_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE binding_id=NEW.binding_id)
 AND state IN ('queued','retry_wait','delivery_unknown');
END;
CREATE TRIGGER notification_private_delete AFTER INSERT ON source_fences
WHEN NEW.scope_kind IN ('privacy','session') BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='session_fenced',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE session_id=NEW.scope_ref OR goal_id IN (
  SELECT goal_id FROM goals WHERE control_session_id=NEW.scope_ref UNION SELECT goal_id FROM goal_episodes WHERE session_id=NEW.scope_ref
  UNION SELECT goal_id FROM goal_triggers WHERE source=NEW.scope_ref UNION SELECT goal_id FROM routines WHERE session_id=NEW.scope_ref))
 AND state IN ('queued','retry_wait','delivery_unknown');
END;

CREATE TRIGGER notification_card AFTER UPDATE OF state,presentation_json ON sentinel_cards
WHEN OLD.state<>NEW.state OR NEW.presentation_json IS NULL BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='card_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE source_kind='card' AND source_id=NEW.card_id)
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id,expires_ms)
 SELECT 'card',NEW.card_id,NEW.revision,'card.'||NEW.state,NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.session_id,NEW.goal_id,
 min(CAST(unixepoch('subsec')*1000 AS INTEGER)+86400000,CASE WHEN NEW.state='pending' THEN NEW.expires_ms ELSE 9223372036854775807 END)
 WHERE NEW.presentation_json IS NOT NULL AND ((OLD.state='staged' AND NEW.state='pending') OR (OLD.state='pending' AND NEW.state='expired'));
END;
CREATE TRIGGER notification_proposal AFTER INSERT ON routines WHEN NEW.state='proposed' BEGIN
 INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,expires_ms)
 VALUES('routine',NEW.routine_id,NEW.revision,'routine.proposed',NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.session_id,
 min(CAST(unixepoch('subsec')*1000 AS INTEGER)+86400000,NEW.deadline_ms));
END;
CREATE TRIGGER notification_routine AFTER UPDATE OF state ON routines WHEN OLD.state<>NEW.state BEGIN
 UPDATE notification_deliveries SET state='suppressed',reason='routine_changed',revision=revision+1,due_ms=NULL
 WHERE event_id IN (SELECT event_id FROM notification_events WHERE (source_kind='routine' AND source_id=NEW.routine_id)
  OR (goal_id=OLD.goal_id AND NEW.state IN ('revoked','paused','disabled','expired','invalidated')))
 AND state IN ('queued','retry_wait','delivery_unknown');
 INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,binding_id,session_id,goal_id)
 SELECT 'routine',NEW.routine_id,NEW.revision,'routine.'||NEW.state,NEW.bot_id,NEW.authority_revision,NEW.binding_id,NEW.session_id,NEW.goal_id
 WHERE NEW.state IN ('enabled','blocked','revoked') AND NEW.reason<>'session_fenced';
END;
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

-- A card is a private, immutable question, not an execution grant. Preserve
-- the historical owner and execution even after source privacy deletion.
CREATE TABLE sentinel_cards (
 card_id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 binding_id TEXT REFERENCES bot_workspace_bindings(binding_id), authority_revision INTEGER NOT NULL,
 session_id TEXT NOT NULL, run_id TEXT NOT NULL, run_epoch INTEGER NOT NULL CHECK(run_epoch>0),
 execution_id TEXT NOT NULL UNIQUE, source_fence INTEGER NOT NULL CHECK(source_fence>0),
 goal_id TEXT REFERENCES goals, episode_id TEXT REFERENCES goal_episodes, attempt_id TEXT REFERENCES goal_attempts,
 turn_id TEXT, policy_revision INTEGER NOT NULL, spec_digest TEXT NOT NULL, high_water INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('staged','pending','answered','rejected','expired','invalidated','cancelled')),
 presentation_json TEXT CHECK(presentation_json IS NULL OR json_valid(presentation_json)),
 decision_digest TEXT NOT NULL, revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 created_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL, published_ms INTEGER, reason TEXT NOT NULL DEFAULT '',
 CHECK((goal_id IS NULL)=(turn_id IS NOT NULL)), CHECK((goal_id IS NULL)=(episode_id IS NULL)),
 CHECK((goal_id IS NULL)=(attempt_id IS NULL)), UNIQUE(session_id,run_epoch)
) STRICT;
CREATE UNIQUE INDEX idx_sentinel_card_session ON sentinel_cards(session_id) WHERE state IN ('staged','pending');
CREATE UNIQUE INDEX idx_sentinel_card_goal ON sentinel_cards(goal_id) WHERE state IN ('staged','pending');
CREATE UNIQUE INDEX idx_sentinel_card_turn ON sentinel_cards(turn_id) WHERE turn_id IS NOT NULL;
CREATE INDEX idx_sentinel_card_expiry ON sentinel_cards(expires_ms) WHERE state='pending';
CREATE INDEX idx_sentinel_card_binding ON sentinel_cards(binding_id,state);
CREATE INDEX idx_sentinel_card_episode ON sentinel_cards(goal_id,episode_id);

CREATE TABLE sentinel_decisions (
 decision_id TEXT PRIMARY KEY, card_id TEXT NOT NULL UNIQUE REFERENCES sentinel_cards,
 choice_id TEXT NOT NULL, action_ref TEXT NOT NULL CHECK(action_ref IN ('action:continue','action:pause','action:reject','cancel')),
 decision_digest TEXT NOT NULL, observed_revision INTEGER NOT NULL, actor TEXT NOT NULL,
 operation_id TEXT NOT NULL UNIQUE, intent_digest TEXT NOT NULL, created_ms INTEGER NOT NULL,
 UNIQUE(decision_id,card_id)
) STRICT;
-- A new direct Turn (not the original one) is attached on claim. Consumption
-- belongs to BeginRun, together with the exact Run and runtime notice.
CREATE TABLE sentinel_continuations (
 continuation_id TEXT PRIMARY KEY, card_id TEXT NOT NULL UNIQUE, decision_id TEXT NOT NULL UNIQUE,
 state TEXT NOT NULL CHECK(state IN ('ready','admitting','consumed','invalidated')),
 turn_id TEXT UNIQUE, run_id TEXT, epoch INTEGER, created_ms INTEGER NOT NULL,
 FOREIGN KEY(decision_id,card_id) REFERENCES sentinel_decisions(decision_id,card_id),
 CHECK((state='consumed')=(run_id IS NOT NULL)), CHECK((run_id IS NULL)=(epoch IS NULL))
) STRICT;
CREATE INDEX idx_sentinel_continuation_ready ON sentinel_continuations(state,created_ms) WHERE state IN ('ready','admitting');

-- Control changes and a response compete for the same SQLite writer. Never
-- change the historical decision when a *future* admission loses authority.
CREATE TRIGGER sentinel_card_goal AFTER UPDATE OF desired,state,reason,episode_id ON goals
BEGIN
 UPDATE sentinel_cards SET state=CASE WHEN NEW.desired='cancelled' THEN 'cancelled' ELSE 'invalidated' END,
  revision=revision+1,reason='owner_changed'
 WHERE goal_id=NEW.goal_id AND state='pending' AND (NEW.desired!='active' OR NEW.state!='paused'
  OR NEW.reason!='awaiting_card' OR NEW.episode_id IS NOT episode_id);
 UPDATE sentinel_continuations SET state='invalidated' WHERE state IN ('ready','admitting')
  AND card_id IN (SELECT card_id FROM sentinel_cards WHERE goal_id=NEW.goal_id AND
   (NEW.desired!='active' OR NEW.state NOT IN ('ready','running') OR NEW.episode_id IS NOT episode_id));
END;
CREATE TRIGGER sentinel_card_policy AFTER UPDATE OF enabled,revision ON session_goal_policy
WHEN NEW.enabled=0 OR NEW.revision!=OLD.revision
BEGIN
 UPDATE sentinel_cards SET state='invalidated',reason='policy_changed',revision=revision+1
  WHERE goal_id IN (SELECT goal_id FROM goals WHERE control_session_id=NEW.session_id) AND state IN ('staged','pending');
 UPDATE sentinel_continuations SET state='invalidated' WHERE state IN ('ready','admitting')
  AND card_id IN (SELECT card_id FROM sentinel_cards JOIN goals USING(goal_id) WHERE control_session_id=NEW.session_id);
END;
CREATE TRIGGER sentinel_card_turn AFTER UPDATE OF state ON bot_turns
BEGIN
 UPDATE sentinel_cards SET state='invalidated',reason='owner_changed',revision=revision+1
  WHERE turn_id=NEW.turn_id AND state='pending' AND NEW.state!='awaiting_card';
 UPDATE sentinel_continuations SET state='invalidated' WHERE turn_id=NEW.turn_id AND state='admitting'
  AND NEW.state NOT IN ('pending','running');
END;
CREATE TRIGGER sentinel_card_authority AFTER UPDATE ON bot_authority WHEN NEW.revoked=1 OR NEW.revision!=OLD.revision
BEGIN
 UPDATE sentinel_cards SET state='invalidated',reason='authority_revoked',revision=revision+1
  WHERE bot_id=NEW.bot_id AND state IN ('staged','pending');
 UPDATE sentinel_continuations SET state='invalidated' WHERE state IN ('ready','admitting')
  AND card_id IN (SELECT card_id FROM sentinel_cards WHERE bot_id=NEW.bot_id);
END;
CREATE TRIGGER sentinel_card_binding AFTER UPDATE OF state ON bot_workspace_bindings WHEN NEW.state!='active'
BEGIN
 UPDATE sentinel_cards SET state='invalidated',reason='binding_revoked',revision=revision+1
  WHERE binding_id=NEW.binding_id AND state IN ('staged','pending');
 UPDATE sentinel_continuations SET state='invalidated' WHERE state IN ('ready','admitting')
  AND card_id IN (SELECT card_id FROM sentinel_cards WHERE binding_id=NEW.binding_id);
END;
CREATE TRIGGER sentinel_card_stop AFTER UPDATE OF state ON sentinel_cards WHEN OLD.state='pending' AND NEW.state='invalidated'
BEGIN
 UPDATE bot_turns SET state='blocked',reason=NEW.reason WHERE turn_id=NEW.turn_id AND state='awaiting_card';
 UPDATE goals SET state='blocked',reason=NEW.reason,revision=revision+1 WHERE goal_id=NEW.goal_id
  AND state='paused' AND reason='awaiting_card';
END;
-- Retract display and model-authored option IDs, not just the live question.
-- A Watch depends on its private control and episode sessions and local source.
CREATE TRIGGER sentinel_card_private AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy')
BEGIN
 UPDATE sentinel_cards SET presentation_json=NULL,revision=revision+1,
  state=CASE WHEN state IN ('staged','pending') THEN 'invalidated' ELSE state END,reason='session_fenced'
 WHERE session_id=NEW.scope_ref OR goal_id IN (SELECT g.goal_id FROM goals g LEFT JOIN goal_triggers t USING(goal_id)
  WHERE g.control_session_id=NEW.scope_ref OR (g.binding_id IS NULL AND t.source=NEW.scope_ref));
END;
CREATE TRIGGER sentinel_card_scrub AFTER UPDATE OF presentation_json ON sentinel_cards
WHEN NEW.presentation_json IS NULL AND OLD.presentation_json IS NOT NULL AND OLD.published_ms IS NOT NULL
BEGIN
 UPDATE sentinel_decisions SET choice_id='' WHERE card_id=NEW.card_id;
 UPDATE goals SET state=CASE WHEN active_attempt IS NULL THEN 'blocked' ELSE state END,
  reason='session_fenced',due_ms=NULL,revision=revision+1 WHERE goal_id=NEW.goal_id
  AND EXISTS(SELECT 1 FROM sentinel_continuations WHERE card_id=NEW.card_id AND state IN ('ready','admitting'));
 UPDATE sentinel_continuations SET state='invalidated' WHERE state IN ('ready','admitting') AND card_id=NEW.card_id;
END;

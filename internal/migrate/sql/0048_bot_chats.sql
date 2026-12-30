-- A Home conversation owns one native Session. Reauthorization creates a
-- different namespace, even for the built-in main conversation.
CREATE TABLE bot_chats (
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
 chat_id TEXT NOT NULL,
 session_id TEXT NOT NULL UNIQUE REFERENCES sessions(id) ON DELETE CASCADE,
 binding_id TEXT REFERENCES bot_workspace_bindings(binding_id),
 title TEXT CHECK(title IS NULL OR length(CAST(title AS BLOB)) BETWEEN 1 AND 160),
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
 PRIMARY KEY(bot_id,authority_revision,chat_id),
 CHECK(CASE WHEN chat_id='main' THEN binding_id IS NULL AND archived=0 ELSE chat_id=session_id END)
) STRICT;

-- The title is private even between the fence and the final purge batch.
CREATE TRIGGER bot_chat_private AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy')
BEGIN
 UPDATE bot_chats SET title=NULL WHERE session_id=NEW.scope_ref;
END;

-- The source of a local Watch is not necessarily its control Session or
-- an Episode. Freeze admission on the same writer as the source fence.
-- A live lease must survive until finishGoal settles the campaign; setting
-- desired='paused' also revokes its active grants via dispatch_goal_stop
-- (0046), including a dispatch whose target is a different workspace.
CREATE TRIGGER bot_watch_source_fenced AFTER INSERT ON source_fences WHEN NEW.scope_kind='session'
BEGIN
 UPDATE goals SET state=CASE WHEN active_attempt IS NULL THEN 'blocked' ELSE 'recovering' END,
  desired='paused',reason='session_fenced',due_ms=NULL,revision=revision+1
 WHERE binding_id IS NULL AND state NOT IN ('completed','failed','cancelled')
  AND EXISTS(SELECT 1 FROM goal_triggers t WHERE t.goal_id=goals.goal_id AND t.source=NEW.scope_ref);
 UPDATE goal_events SET state='cancelled' WHERE state IN ('received','assigned') AND goal_id IN
  (SELECT g.goal_id FROM goals g JOIN goal_triggers t USING(goal_id)
   WHERE g.binding_id IS NULL AND t.source=NEW.scope_ref AND g.reason='session_fenced');
END;

-- Only explicit chat inputs have these fields. The claim pins chat_id before
-- preparation; BeginRun binds its exact user row alongside the Run identity.
ALTER TABLE bot_turns ADD COLUMN chat_id TEXT;
ALTER TABLE bot_turns ADD COLUMN input_seq INTEGER CHECK(input_seq IS NULL OR (input_seq>=0 AND chat_id IS NOT NULL AND session_id IS NOT NULL));
CREATE UNIQUE INDEX idx_bot_chat_input ON bot_turns(session_id,input_seq) WHERE input_seq IS NOT NULL;

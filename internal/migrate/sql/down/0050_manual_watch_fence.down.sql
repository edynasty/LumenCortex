DROP TRIGGER bot_watch_source_fenced;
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

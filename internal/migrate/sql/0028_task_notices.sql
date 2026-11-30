-- A runtime-owned TaskMark shares the Task State inbox: unlike queued host edits it
-- survives application. Terminal writers do not contend with a parent's versioned
-- state or append between an assistant call and its outstanding tool results.
ALTER TABLE task_state_inbox ADD COLUMN notification_id TEXT CHECK(notification_id IS NULL OR length(notification_id)=32);
CREATE UNIQUE INDEX idx_task_notification ON task_state_inbox(notification_id) WHERE notification_id IS NOT NULL;
CREATE INDEX idx_task_notification_source ON task_state_inbox(session_id,json_extract(json,'$.source'),json_extract(json,'$.sourceId')) WHERE notification_id IS NOT NULL;

-- One pointer per run; the ordinary Task State retention keeps that version until the next epoch.
ALTER TABLE sessions ADD COLUMN context_base_version INTEGER NOT NULL DEFAULT 0 CHECK(context_base_version>=0);

CREATE TRIGGER task_terminal_notice AFTER UPDATE OF status ON sessions
WHEN NEW.status <> OLD.status AND (NEW.status IN ('completed','failed','interrupted','waiting_gate') OR (NEW.status='closed' AND NEW.error_json->>'$.kind'='abandoned'))
BEGIN
  INSERT INTO task_state_inbox(session_id,created_at,notification_id,json)
  SELECT r.parent_session_id,NEW.updated_at,lower(hex(randomblob(16))),
    json_object('source',r.kind,'sourceId',NEW.id,'status',NEW.status,'generation',NEW.run_epoch,
                'sourceRunId',NEW.current_run_id,'final',substr(coalesce(NEW.final,''),1,4096),'seq',coalesce((SELECT max(seq) FROM session_messages WHERE session_id=NEW.id),-1))
  FROM session_relations r WHERE r.child_session_id=NEW.id AND r.kind IN ('execution','subagent')
    AND NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref IN (NEW.id,r.parent_session_id));
END;

CREATE TRIGGER job_terminal_notice AFTER UPDATE OF state ON jobs
WHEN OLD.state IN ('queued','running') AND NEW.state NOT IN ('queued','running') AND NEW.session_id IS NOT NULL
BEGIN
  INSERT INTO task_state_inbox(session_id,created_at,notification_id,json)
  SELECT NEW.session_id,strftime('%Y-%m-%dT%H:%M:%fZ','now'),lower(hex(randomblob(16))),
    json_object('source','job','sourceId',NEW.job_id,'status',NEW.state,'generation',1,'sourceRunId',coalesce(NEW.run_id,''),'seq',-1)
  WHERE NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=NEW.session_id);
END;

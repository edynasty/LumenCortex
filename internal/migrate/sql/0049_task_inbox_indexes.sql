-- seq aliases rowid, the ordering suffix of both single-column indexes.
-- Settlement also needs exhausted marks. Only delivery filters attempts and lastRunId.
CREATE INDEX idx_task_notification_pending ON task_state_inbox(session_id)
WHERE notification_id IS NOT NULL
  AND json_extract(json,'$.ackRequestId') IS NULL
  AND json_extract(json,'$.disposition') IS NULL;

-- Match the TEXT affinity of request_envelopes.request_id for indexed IN probes.
CREATE INDEX idx_task_notification_ack ON task_state_inbox(session_id,CAST(json_extract(json,'$.ackRequestId') AS TEXT))
WHERE notification_id IS NOT NULL AND CAST(json_extract(json,'$.ackRequestId') AS TEXT) IS NOT NULL;

CREATE INDEX idx_task_state_inbox_edits ON task_state_inbox(session_id)
WHERE notification_id IS NULL;

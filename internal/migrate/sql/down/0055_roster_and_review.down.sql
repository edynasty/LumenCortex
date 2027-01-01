CREATE TEMP TABLE keep_55(ok INTEGER CHECK(ok=1));
INSERT INTO keep_55 SELECT
 NOT EXISTS(SELECT 1 FROM bot_roster_seats)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands WHERE contract_minor>=25)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatches WHERE seat_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM dispatch_tickets WHERE cognition_mode<>'disabled')
 AND NOT EXISTS(SELECT 1 FROM sessions WHERE first_review_verdict_seq IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM worker_messages WHERE msg_kind<>'direct' OR anchor_path<>'' OR anchor_rev<>'')
 AND NOT EXISTS(SELECT 1 FROM artifacts WHERE kind='vision_caption')
 AND NOT EXISTS(SELECT 1 FROM session_messages WHERE tool_image_digests IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM request_envelopes WHERE purpose='vision')
 AND NOT EXISTS(SELECT 1 FROM request_envelopes r, json_each(r.refs_json) j
  WHERE j.value GLOB 'att:*' OR j.value GLOB 'caption:*')
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref LIKE 'attachment:%')
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE source_kind='attachment');
DROP TABLE keep_55;

ALTER TABLE artifacts RENAME TO artifacts_migrating;
CREATE TABLE artifacts (
  session_id TEXT NOT NULL,
  hash TEXT NOT NULL CHECK (length(hash) = 71 AND substr(hash,1,7) = 'sha256:'),
  kind TEXT NOT NULL CHECK (kind IN ('log','diff')),
  size INTEGER NOT NULL CHECK (size >= 0),
  truncated INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0,1)),
  created_at TEXT NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (session_id, hash),
  FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
) STRICT;
INSERT INTO artifacts(session_id,hash,kind,size,truncated,created_at,data)
 SELECT session_id,hash,kind,size,truncated,created_at,data FROM artifacts_migrating;
DROP TABLE artifacts_migrating;

DROP TRIGGER seat_private_stop;
DROP TRIGGER seat_binding_stop;
DROP TRIGGER seat_authority_stop;
DROP TRIGGER delegation_seat_archive_guard;

DROP INDEX idx_worker_messages_facts;
DROP INDEX idx_dispatch_seat_live;

ALTER TABLE worker_messages DROP COLUMN anchor_rev;
ALTER TABLE worker_messages DROP COLUMN anchor_path;
ALTER TABLE worker_messages DROP COLUMN msg_kind;
ALTER TABLE sessions DROP COLUMN first_review_verdict_seq;
ALTER TABLE session_messages DROP COLUMN tool_image_digests;
ALTER TABLE dispatch_tickets DROP COLUMN cognition_mode;
ALTER TABLE bot_dispatches DROP COLUMN seat_id;

DROP TABLE bot_roster_seats;

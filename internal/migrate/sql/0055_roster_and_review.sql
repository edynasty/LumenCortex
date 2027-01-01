CREATE TABLE bot_roster_seats (
 seat_id TEXT PRIMARY KEY,
 bot_id TEXT NOT NULL REFERENCES bot_authority(bot_id),
 authority_revision INTEGER NOT NULL CHECK(authority_revision>0),
 binding_id TEXT NOT NULL REFERENCES bot_workspace_bindings(binding_id),
 origin_session_id TEXT NOT NULL DEFAULT '',
 display_name TEXT NOT NULL CHECK(length(CAST(display_name AS BLOB))<=160),
 profile_id TEXT NOT NULL,
 paths_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(paths_json) AND json_type(paths_json)='array'),
 state TEXT NOT NULL DEFAULT 'active' CHECK(state IN ('active','paused','archived')),
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 max_requests INTEGER NOT NULL DEFAULT 0 CHECK(max_requests>=0),
 max_tools INTEGER NOT NULL DEFAULT 0 CHECK(max_tools>=0),
 max_active_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_active_ms>=0),
 max_ext_dispatches INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_dispatches>=0),
 max_ext_wall_ms INTEGER NOT NULL DEFAULT 0 CHECK(max_ext_wall_ms>=0),
 created_ms INTEGER NOT NULL,
 updated_ms INTEGER NOT NULL
) STRICT;
CREATE INDEX idx_roster_seat_bot ON bot_roster_seats(bot_id,state);
CREATE INDEX idx_roster_seat_binding ON bot_roster_seats(binding_id,state);

ALTER TABLE bot_dispatches ADD COLUMN seat_id TEXT REFERENCES bot_roster_seats(seat_id);

ALTER TABLE dispatch_tickets ADD COLUMN cognition_mode TEXT NOT NULL DEFAULT 'disabled' CHECK(cognition_mode IN ('disabled','read_only','read_propose'));

ALTER TABLE session_messages ADD COLUMN tool_image_digests TEXT CHECK(tool_image_digests IS NULL OR
 (role='tool' AND json_valid(tool_image_digests) AND json_type(tool_image_digests)='array'
 AND json_array_length(tool_image_digests) BETWEEN 1 AND 4 AND length(CAST(tool_image_digests AS BLOB))<=269));
ALTER TABLE sessions ADD COLUMN first_review_verdict_seq INTEGER CHECK(first_review_verdict_seq IS NULL OR first_review_verdict_seq>=0);
ALTER TABLE worker_messages ADD COLUMN msg_kind TEXT NOT NULL DEFAULT 'direct' CHECK(msg_kind IN ('direct','fact_interface_frozen','fact_finding','fact_blocker'));
ALTER TABLE worker_messages ADD COLUMN anchor_path TEXT NOT NULL DEFAULT '';
ALTER TABLE worker_messages ADD COLUMN anchor_rev TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX idx_dispatch_seat_live ON bot_dispatches(seat_id) WHERE seat_id IS NOT NULL AND state NOT IN ('cancelled','blocked','failed','succeeded');

CREATE INDEX idx_worker_messages_facts ON worker_messages(session_id,recipient_id,msg_kind,seq);

CREATE TRIGGER delegation_seat_archive_guard BEFORE UPDATE OF state ON bot_roster_seats
WHEN NEW.state='archived' AND EXISTS(
 SELECT 1 FROM bot_dispatches WHERE seat_id=NEW.seat_id AND state NOT IN ('cancelled','blocked','failed','succeeded')
) BEGIN
 SELECT RAISE(ABORT,'roster seat has active dispatches');
END;

CREATE TRIGGER seat_authority_stop AFTER UPDATE ON bot_authority
WHEN NEW.revoked OR NEW.revision<>OLD.revision OR NEW.generation<>OLD.generation OR NEW.client_id<>OLD.client_id BEGIN
 UPDATE bot_roster_seats SET state='paused',revision=revision+1 WHERE bot_id=NEW.bot_id AND state='active';
END;
CREATE TRIGGER seat_binding_stop AFTER UPDATE ON bot_workspace_bindings
WHEN NEW.state<>'active' OR NEW.db_incarnation<>OLD.db_incarnation OR NEW.scope_generation<>OLD.scope_generation BEGIN
 UPDATE bot_roster_seats SET state='paused',revision=revision+1 WHERE binding_id=NEW.binding_id AND state='active';
END;
CREATE TRIGGER seat_private_stop AFTER INSERT ON source_fences WHEN NEW.scope_kind IN ('session','privacy') BEGIN
 UPDATE bot_roster_seats SET display_name='',paths_json='[]',profile_id='',
  state=CASE WHEN state='active' THEN 'paused' ELSE state END,revision=revision+1
  WHERE origin_session_id=NEW.scope_ref OR (NEW.scope_kind='privacy' AND origin_session_id='' AND bot_id IN
   (SELECT bot_id FROM goals WHERE control_session_id=NEW.scope_ref UNION SELECT bot_id FROM bot_chats WHERE session_id=NEW.scope_ref));
 UPDATE worker_messages SET anchor_path='',anchor_rev='',body=CASE WHEN msg_kind='direct' THEN body ELSE '[withdrawn]' END
  WHERE session_id=NEW.scope_ref OR sender_id=NEW.scope_ref OR recipient_id=NEW.scope_ref;
END;

ALTER TABLE artifacts RENAME TO artifacts_migrating;
CREATE TABLE artifacts (
  session_id TEXT NOT NULL,
  hash TEXT NOT NULL CHECK (length(hash) = 71 AND substr(hash,1,7) = 'sha256:'),
  kind TEXT NOT NULL CHECK (kind IN ('log','diff','vision_caption')),
  size INTEGER NOT NULL CHECK (size >= 0),
  truncated INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0,1)),
  created_at TEXT NOT NULL,
  data BLOB NOT NULL,
  CHECK (kind<>'vision_caption' OR (truncated=0 AND size=length(data) AND size BETWEEN 1 AND 16384)),
  PRIMARY KEY (session_id, hash),
  FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
) STRICT;
INSERT INTO artifacts(session_id,hash,kind,size,truncated,created_at,data)
 SELECT session_id,hash,kind,size,truncated,created_at,data FROM artifacts_migrating;
DROP TABLE artifacts_migrating;

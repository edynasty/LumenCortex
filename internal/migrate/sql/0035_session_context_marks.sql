-- ADR-0027. Each transition appends a batch at the current session revision.
-- Only the consumer is an owner. A cited session may disappear; its reverse
-- edge must outlive it, including during a multi-transaction privacy purge.
CREATE TABLE session_context_marks (
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  revision INTEGER NOT NULL CHECK (revision > 0),
  cause TEXT NOT NULL CHECK (length(cause) BETWEEN 1 AND 128),
  ordinal INTEGER NOT NULL DEFAULT 0 CHECK (ordinal >= 0),
  kind TEXT NOT NULL CHECK (kind IN ('open','close','candidate','fold','fold_source','reset','withdrawn')),
  withdrawn_kind TEXT NOT NULL DEFAULT '' CHECK (withdrawn_kind IN ('','open','close','candidate','fold')),
  format_version INTEGER NOT NULL DEFAULT 1 CHECK (format_version = 1),
  open_seq INTEGER NOT NULL DEFAULT 0 CHECK (open_seq >= 0),
  from_seq INTEGER NOT NULL DEFAULT 0 CHECK (from_seq >= open_seq),
  through_seq INTEGER NOT NULL DEFAULT 0 CHECK (through_seq >= from_seq),
  goal TEXT NOT NULL DEFAULT '' CHECK (length(CAST(goal AS BLOB)) <= 256),
  outcome TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('','refuted','abandoned','confirmed')),
  finding TEXT NOT NULL DEFAULT '' CHECK (length(CAST(finding AS BLOB)) <= 256),
  anchor TEXT NOT NULL DEFAULT '' CHECK (length(CAST(anchor AS BLOB)) <= 1024),
  anchor_digest TEXT NOT NULL DEFAULT '' CHECK (anchor_digest = '' OR (length(anchor_digest) = 71 AND substr(anchor_digest,1,7) = 'sha256:')),
  witness_json TEXT NOT NULL DEFAULT '{}' CHECK (length(CAST(witness_json AS BLOB)) <= 4096 AND json_valid(witness_json) AND json_type(witness_json) = 'object'),
  source_count INTEGER NOT NULL DEFAULT 0 CHECK (source_count >= 0),
  source_revision INTEGER CHECK (source_revision > 0 AND source_revision < revision),
  target_session_id TEXT CHECK (length(target_session_id) BETWEEN 1 AND 128),
  created_at TEXT NOT NULL,
  PRIMARY KEY(session_id, revision),
  UNIQUE(session_id, cause, ordinal),
  CHECK ((kind = 'fold_source') = (target_session_id IS NOT NULL)),
  CHECK ((kind = 'fold_source') = (source_revision IS NOT NULL)),
  CHECK ((kind = 'withdrawn') = (withdrawn_kind <> '')),
  CHECK (kind = 'open' OR goal = ''),
  CHECK (kind = 'close' OR finding = ''),
  CHECK ((kind IN ('close','candidate','fold')) = (outcome <> '')),
  CHECK ((kind IN ('candidate','fold') AND anchor <> '' AND anchor_digest <> '') OR
         (kind NOT IN ('candidate','fold') AND anchor = '' AND anchor_digest = '' AND witness_json = '{}'))
) STRICT;
CREATE UNIQUE INDEX idx_context_mark_sources ON session_context_marks(session_id,source_revision,target_session_id) WHERE kind='fold_source';
CREATE INDEX idx_context_mark_target ON session_context_marks(target_session_id,session_id,source_revision) WHERE kind='fold_source';
CREATE INDEX idx_context_mark_reset ON session_context_marks(session_id,revision) WHERE kind='reset';
CREATE INDEX idx_context_mark_probe ON session_context_marks(session_id,open_seq,kind);

-- An INSERT OR REPLACE must not bypass immutability on connections with
-- recursive triggers disabled. Never fill revision holes or reuse a cause.
CREATE TRIGGER context_mark_append BEFORE INSERT ON session_context_marks
WHEN NEW.revision<>(SELECT coalesce(max(revision),0)+1 FROM session_context_marks WHERE session_id=NEW.session_id)
  OR EXISTS (SELECT 1 FROM session_context_marks WHERE session_id=NEW.session_id AND cause=NEW.cause AND ordinal=NEW.ordinal)
  OR (NEW.kind='fold_source' AND NOT EXISTS (
    SELECT 1 FROM session_context_marks m WHERE m.session_id=NEW.session_id AND m.revision=NEW.source_revision
      AND m.kind IN ('open','close','candidate','fold') AND m.open_seq=NEW.open_seq AND m.cause=NEW.cause
      AND NEW.revision BETWEEN m.revision+1 AND m.revision+m.source_count))
BEGIN SELECT RAISE(ABORT, 'invalid context mark append'); END;

-- Privacy erasure is the only in-place transition. Retain the original
-- interval and kind so an active fold cannot become raw history again.
CREATE TRIGGER context_mark_immutable BEFORE UPDATE ON session_context_marks
WHEN NOT (NEW.kind='withdrawn' AND NEW.withdrawn_kind=OLD.kind
  AND NEW.session_id=OLD.session_id AND NEW.revision=OLD.revision
  AND NEW.cause=OLD.cause AND NEW.ordinal=OLD.ordinal AND NEW.created_at=OLD.created_at
  AND NEW.open_seq=OLD.open_seq AND NEW.from_seq=OLD.from_seq AND NEW.through_seq=OLD.through_seq
  AND NEW.source_count=OLD.source_count AND EXISTS (
    SELECT 1 FROM session_context_marks src JOIN source_fences f ON f.scope_ref=src.target_session_id
    WHERE src.kind='fold_source' AND src.session_id=OLD.session_id AND src.open_seq=OLD.open_seq
      AND f.scope_kind IN ('session','privacy') AND f.reason='privacy_delete'
      AND EXISTS (SELECT 1 FROM source_fences p WHERE p.epoch=f.epoch AND p.scope_kind='privacy' AND p.state='cleanup_pending')))
BEGIN SELECT RAISE(ABORT, 'immutable context mark'); END;

-- Owner cascade runs after deletion of the session. A bounded cleanup can
-- also erase rows before deleting the owner, or on a maintenance tombstone.
CREATE TRIGGER context_mark_owner_delete BEFORE DELETE ON session_context_marks
WHEN EXISTS (SELECT 1 FROM sessions WHERE id=OLD.session_id) AND NOT EXISTS (
  SELECT 1 FROM source_fences f WHERE f.scope_kind IN ('session','privacy') AND f.scope_ref=OLD.session_id AND f.reason='privacy_delete'
    AND EXISTS (SELECT 1 FROM source_fences p WHERE p.epoch=f.epoch AND p.scope_kind='privacy' AND p.state='cleanup_pending'))
BEGIN SELECT RAISE(ABORT, 'context mark belongs to a live session'); END;

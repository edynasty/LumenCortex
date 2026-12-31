package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Core-owned top-level keys of sessions.metadata_json. Every other key belongs
// to the host. Hosts cannot write these keys; core writes them only through
// SetCoreMetadataKey and RemoveCoreMetadataKey.
const (
	// MetadataKeyRuntime is the worktree binding written by AttachWorktree and RemoveSessionWorktree.
	MetadataKeyRuntime = "runtime"
	// MetadataKeySubagent is written once when a child session is created.
	MetadataKeySubagent = "subagent"
	// MetadataKeyImport is the provenance of a session an import created (ADR-0011), written once
	// with the session.
	MetadataKeyImport = "import"
	// MetadataKeyPurpose names a session Core created for its own work, written once with the session:
	// "maintenance" for a cognitive maintenance session (migration 0014). A host cannot claim it.
	MetadataKeyPurpose = "purpose"
)

var (
	// ErrInvalidMetadataKey reports a key outside ^[A-Za-z0-9_]{1,64}$.
	ErrInvalidMetadataKey = errors.New("invalid metadata key")
	// ErrCoreMetadataKey reports a host write to a core-owned key.
	ErrCoreMetadataKey = errors.New("metadata key is owned by core")
	// ErrInvalidMetadataValue reports a value that is not valid JSON.
	ErrInvalidMetadataValue = errors.New("metadata value is not valid JSON")
)

var metadataKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// IsCoreMetadataKey reports whether key is one of the core-owned metadata keys.
func IsCoreMetadataKey(key string) bool {
	return key == MetadataKeyRuntime || key == MetadataKeySubagent || key == MetadataKeyImport || key == MetadataKeyPurpose
}

// CheckHostMetadata rejects session metadata that sets a core-owned key. It
// accepts an empty value, JSON null and any JSON object.
func CheckHostMetadata(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return fmt.Errorf("session metadata must be a JSON object: %w", err)
	}
	for key := range object {
		if IsCoreMetadataKey(key) {
			return fmt.Errorf("%w: %q", ErrCoreMetadataKey, key)
		}
	}
	return nil
}

// RuntimeBinding extracts the core-owned binding from an already loaded row.
func (v *Session) RuntimeBinding() (json.RawMessage, error) {
	var metadata map[string]json.RawMessage
	if len(v.Metadata) > 0 {
		if err := json.Unmarshal(v.Metadata, &metadata); err != nil {
			return nil, err
		}
	}
	return metadata[MetadataKeyRuntime], nil
}

// RuntimeBindingBounded reads just the core binding. Bound the JSON input before extraction;
// the goal, response, error and usage columns are not inputs to a workspace observation.
func (s *Store) RuntimeBindingBounded(ctx context.Context, id string, limit int) (json.RawMessage, bool, error) {
	var raw sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT CASE WHEN length(CAST(metadata_json AS BLOB)) <= ?
		THEN COALESCE(metadata_json -> '$.runtime', 'null') END FROM sessions WHERE id=?`, limit, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrNotFound
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(raw.String), !raw.Valid, nil
}

// SetHostMetadataKey sets one top-level host-owned metadata key. value must be valid JSON.
func (s *Store) SetHostMetadataKey(ctx context.Context, sessionID, key string, value json.RawMessage) error {
	if err := checkMetadataKey(key); err != nil {
		return err
	}
	if IsCoreMetadataKey(key) {
		return fmt.Errorf("%w: %q", ErrCoreMetadataKey, key)
	}
	return s.setMetadataKey(ctx, sessionID, key, value)
}

// RemoveHostMetadataKey removes one top-level host-owned metadata key. A missing key is not an error.
func (s *Store) RemoveHostMetadataKey(ctx context.Context, sessionID, key string) error {
	if err := checkMetadataKey(key); err != nil {
		return err
	}
	if IsCoreMetadataKey(key) {
		return fmt.Errorf("%w: %q", ErrCoreMetadataKey, key)
	}
	return s.removeMetadataKey(ctx, sessionID, key)
}

// PatchSessionPresentation applies only the named presentation fields in a single UPDATE.
// Use the current row, not a read/replace cycle that could restore an older delegation preference.
func (s *Store) PatchSessionPresentation(ctx context.Context, sessionID string, fields json.RawMessage) error {
	return s.PatchSessionUI(ctx, sessionID, fields)
}

// PatchSessionUI applies an RFC 7396 merge patch to $.ui in a single atomic SQLite UPDATE.
// Root JSON null (accepted by CheckHostMetadata) is normalized to {}, non-object roots (arrays or
// scalars) fail closed with ErrInvalidMetadataValue, and an empty resulting $.ui removes the key.
func (s *Store) PatchSessionUI(ctx context.Context, sessionID string, fields json.RawMessage) error {
	if !json.Valid(fields) {
		return fmt.Errorf("%w: ui patch", ErrInvalidMetadataValue)
	}
	patch := string(fields)
	return s.execObjectMetadata(ctx, sessionID, `
UPDATE sessions
SET metadata_json = CASE
	WHEN json_patch(CASE WHEN json_type(metadata_json, '$.ui') = 'object' THEN metadata_json -> '$.ui' ELSE '{}' END, json(?)) = '{}'
	THEN json_remove(CASE WHEN json_type(metadata_json) = 'null' THEN '{}' ELSE metadata_json END, '$.ui')
	ELSE json_set(
		CASE WHEN json_type(metadata_json) = 'null' THEN '{}' ELSE metadata_json END,
		'$.ui',
		json_patch(CASE WHEN json_type(metadata_json, '$.ui') = 'object' THEN metadata_json -> '$.ui' ELSE '{}' END, json(?))
	)
END,
updated_at = ?
WHERE id = ? AND json_type(metadata_json) IN ('object', 'null')
`, patch, patch)
}

// A generated title cites the original user row even after a newer turn starts.
// Never use a projected fence or a reused session ID to authorize that source.
const titleEligible = `id = ? AND created_at = ?
	AND json_type(metadata_json) IN ('object','null')
	AND COALESCE(json_type(metadata_json, '$.ui'), 'object') = 'object'
	AND json_type(metadata_json, '$.ui.title') IS NULL
	AND json_type(metadata_json, '$.import') IS NULL
	AND NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind = 'session' AND scope_ref = sessions.id)`

// TitleSource returns only a bounded text prefix, never attachments or model output.
func (s *Store) TitleSource(ctx context.Context, id string, created time.Time, fromGoal bool) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx, `SELECT substr(CASE WHEN ? THEN goal ELSE
		(SELECT json_extract(json, '$.content') FROM session_messages
		 WHERE session_id = sessions.id AND seq = 0 AND role = 'user') END, 1, 1024)
		FROM sessions WHERE `+titleEligible, fromGoal, id, created.Format(time.RFC3339Nano)).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return text, err
}

// SetTitleIfAbsent serializes the source fence and the user-title check with the
// write. Materializing the existing list label does not reorder the session list.
func (s *Store) SetTitleIfAbsent(ctx context.Context, id string, created time.Time, title string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET
		metadata_json = json_set(CASE WHEN json_type(metadata_json) = 'null' THEN '{}' ELSE metadata_json END, '$.ui.title', ?),
		updated_at = CASE WHEN goal = ? THEN updated_at ELSE ? END
		WHERE `+titleEligible, title, title, now(), id, created.Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n != 0, err
}

// SetCoreMetadataKey sets one core-owned metadata key (runtime, subagent or import).
func (s *Store) SetCoreMetadataKey(ctx context.Context, sessionID, key string, value json.RawMessage) error {
	if !IsCoreMetadataKey(key) {
		return fmt.Errorf("%w: %q is not a core key", ErrInvalidMetadataKey, key)
	}
	return s.setMetadataKey(ctx, sessionID, key, value)
}

// RemoveCoreMetadataKey removes one core-owned metadata key (runtime, subagent or import).
func (s *Store) RemoveCoreMetadataKey(ctx context.Context, sessionID, key string) error {
	if !IsCoreMetadataKey(key) {
		return fmt.Errorf("%w: %q is not a core key", ErrInvalidMetadataKey, key)
	}
	return s.removeMetadataKey(ctx, sessionID, key)
}

func checkMetadataKey(key string) error {
	if !metadataKeyPattern.MatchString(key) {
		return fmt.Errorf("%w: %q", ErrInvalidMetadataKey, key)
	}
	return nil
}

// The key matches ^[A-Za-z0-9_]{1,64}$, so the quoted JSON path needs no escaping.
// Each patch is one UPDATE: SQLite serializes it against every other writer, and
// it never reads the object into Go and writes it back.
func (s *Store) setMetadataKey(ctx context.Context, sessionID, key string, value json.RawMessage) error {
	if !json.Valid(value) {
		return fmt.Errorf("%w: key %q", ErrInvalidMetadataValue, key)
	}
	return s.execObjectMetadata(ctx, sessionID, `
UPDATE sessions
SET metadata_json = json_set(CASE WHEN json_type(metadata_json) = 'null' THEN '{}' ELSE metadata_json END, '$."' || ? || '"', json(?)), updated_at = ?
WHERE id = ? AND json_type(metadata_json) IN ('object', 'null')
`, key, string(value))
}

func (s *Store) removeMetadataKey(ctx context.Context, sessionID, key string) error {
	return s.execObjectMetadata(ctx, sessionID, `
UPDATE sessions
SET metadata_json = json_remove(CASE WHEN json_type(metadata_json) = 'null' THEN '{}' ELSE metadata_json END, '$."' || ? || '"'), updated_at = ?
WHERE id = ? AND json_type(metadata_json) IN ('object', 'null')
`, key)
}

// execObjectMetadata runs a metadata UPDATE gated on json_type(metadata_json) IN ('object', 'null'),
// distinguishing missing sessions (ErrNotFound) from corrupt non-object roots (ErrInvalidMetadataValue).
func (s *Store) execObjectMetadata(ctx context.Context, sessionID, query string, args ...any) error {
	args = append(args, time.Now().UTC().Format(time.RFC3339Nano), sessionID)
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var rootType string
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(json_type(metadata_json), '') FROM sessions WHERE id = ?`, sessionID).Scan(&rootType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	return fmt.Errorf("%w: session metadata root type %q is not an object", ErrInvalidMetadataValue, rootType)
}

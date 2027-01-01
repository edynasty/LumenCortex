package session

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
	"weak"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/mattn/go-sqlite3"
)

var ErrNotFound = errors.New("session not found")

type Store struct {
	db            *sql.DB
	ws            *migrate.Workspace
	path          string
	dbIncarnation string
	// checkProject and checkDefinitions are what WatchCheckDefinitions set: the project whose check
	// approvals a write of one of the definition files revokes (ADR-0017). Set once before any run.
	checkProject     string
	checkDefinitions []string

	// Host command receipt retention policy and periodic maintenance counter (WP-B1).
	receiptPolicyMu sync.RWMutex
	receiptPolicy   HostReceiptRetentionPolicy
	receiptCommits  atomic.Int64
	writeSeq        atomic.Uint64

	// Accessed only while holding the workspace's sole connection lease.
	stampConn  weak.Pointer[sqlite3.SQLiteConn]
	stampEpoch uint64
}

type Session struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Status    string    `json:"status"`
	Provider  string    `json:"provider,omitempty"`
	Model     string    `json:"model,omitempty"`
	// ModelRef is the catalog reference ("<provider>/<model>") the session is pinned to. Provider
	// and Model above are the provider id and upstream model id of the last Start.
	ModelRef string `json:"modelRef,omitempty"`
	// AgentID is the catalog agent the session runs (ADR-0009), "" for a session no Start has
	// pinned yet (created before migration 0005, or never started).
	AgentID  string          `json:"agentId,omitempty"`
	Goal     string          `json:"goal"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Final    *string         `json:"final,omitempty"`
	Usage    json.RawMessage `json:"usage,omitempty"`
	Error    json.RawMessage `json:"error,omitempty"`
	// RunEpoch counts the Runs this session has begun; CurrentRunID is the newest one. A terminal or usage
	// write that names a Run is applied only while both still match (SR-01d).
	RunEpoch            int64  `json:"-"`
	CurrentRunID        string `json:"-"`
	StartRecoveryNotice bool   `json:"-"` // result of BeginRun only, not a session field
	StartDecisionNotice bool   `json:"-"` // one consumed Sentinel decision, never a new user turn
	// Retry is the session's recovery contract (migration 0020). It is internal: no public JSON exposes it.
	Retry *RetryContract `json:"-"`
	// Executor is Core-owned. Host metadata is never evidence of executor identity.
	Executor HarnessBinding `json:"-"`
}

type Message struct {
	SessionID string          `json:"sessionId"`
	Seq       int64           `json:"seq"`
	Role      string          `json:"role"`
	JSON      json.RawMessage `json:"json"`
}

type Step struct {
	SessionID string          `json:"sessionId"`
	Step      int64           `json:"step"`
	JSON      json.RawMessage `json:"json"`
}

// Open opens the workspace database under repositoryDir, running any pending schema migration first
// (internal/migrate). The Store holds <repositoryDir>/db.lock shared until Close.
func Open(repositoryDir string) (*Store, error) {
	return OpenContext(context.Background(), repositoryDir)
}

// OpenContext is Open with a context that bounds the wait for db.lock and cancels a migration in
// progress. It returns migrate.ErrSchemaTooNew for a database a newer binary migrated, and
// migrate.ErrDatabaseInUse when other processes keep the database open too long for a migration.
func OpenContext(ctx context.Context, repositoryDir string) (*Store, error) {
	return openStore(ctx, repositoryDir)
}

// openStore is OpenContext with migration step hooks (migrate.StepHook).
func openStore(ctx context.Context, repositoryDir string, hooks ...migrate.StepHook) (*Store, error) {
	if err := os.MkdirAll(repositoryDir, 0o755); err != nil {
		return nil, err
	}
	set, err := migrate.Embedded()
	if err != nil {
		return nil, err
	}
	ws, err := migrate.Open(ctx, repositoryDir, set, hooks...)
	if err != nil {
		return nil, err
	}
	inc, err := ensureDBIncarnation(ctx, ws.DB)
	if err != nil {
		return nil, errors.Join(err, ws.Close())
	}
	s := &Store{db: ws.DB, ws: ws, path: filepath.Join(repositoryDir, "lumencortex.db"), dbIncarnation: inc}
	if err := s.recoverDispatchHolds(ctx); err != nil {
		return nil, errors.Join(err, ws.Close())
	}
	if err := s.BackfillCampaignUncertainty(ctx); err != nil {
		return nil, errors.Join(err, ws.Close())
	}
	if err := s.sealInterruptedVerification(ctx); err != nil {
		return nil, errors.Join(err, ws.Close())
	}
	return s, nil
}

func (s *Store) Path() string { return s.path }

// DBIncarnation returns this workspace database's immutable incarnation identifier stored in
// metadata['db_incarnation'].
func (s *Store) DBIncarnation() string { return s.dbIncarnation }

// ActivityStamp observes peer commits on the single pooled connection. SQLite's
// data_version ignores our own commits. total_changes also covers standalone
// autocommit statements (a rollback may harmlessly cause an extra refresh).
func (s *Store) ActivityStamp(ctx context.Context) (string, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	// database/sql can discard a cancelled transaction's physical connection.
	// Both counters restart on replacement. Compare weak identities (not reusable
	// addresses) without retaining a driver connection outside Raw.
	if err := conn.Raw(func(raw any) error {
		id := weak.Make(raw.(*sqlite3.SQLiteConn))
		if id != s.stampConn {
			s.stampConn = id
			s.stampEpoch++
		}
		return nil
	}); err != nil {
		return "", err
	}
	var version, changes int64
	if err := conn.QueryRowContext(ctx, `SELECT data_version, total_changes() FROM pragma_data_version`).Scan(&version, &changes); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d:%d", s.stampEpoch, version, changes, s.writeSeq.Load()), nil
}

func (s *Store) commitWrite(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	s.writeSeq.Add(1)
	return nil
}

// Close closes the database and releases the shared schema lock.
func (s *Store) Close() error { return s.ws.Close() }

func normalizeJSON(raw json.RawMessage, fallback string) string {
	if len(raw) == 0 {
		return fallback
	}
	return string(raw)
}

func (s *Store) Create(ctx context.Context, v Session) error {
	return insertSession(ctx, s.db, v)
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func insertSession(ctx context.Context, db execer, v Session) error {
	if v.CreatedAt.IsZero() {
		v.CreatedAt = time.Now().UTC()
	}
	if v.UpdatedAt.IsZero() {
		v.UpdatedAt = v.CreatedAt
	}
	if v.Status == "" {
		v.Status = "running"
	}
	if v.Executor.Harness == "" {
		v.Executor.Harness = "lcx"
	}
	// Only BindHarness may attach the remote ID and settings, under a live RunOwner.
	if v.Executor.RemoteID != "" || !v.Executor.valid() {
		return ErrInvalid
	}
	var paths any
	if len(v.Executor.Paths) != 0 {
		raw, err := json.Marshal(v.Executor.Paths)
		if err != nil {
			return err
		}
		paths = string(raw)
	}
	_, err := db.ExecContext(ctx, `
INSERT INTO sessions(id, created_at, updated_at, status, provider, model, model_ref, agent_id, goal, metadata_json, final, usage_json, error_json, harness, harness_paths_json)
VALUES(?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, ?)
`, v.ID, v.CreatedAt.Format(time.RFC3339Nano), v.UpdatedAt.Format(time.RFC3339Nano), v.Status,
		v.Provider, v.Model, v.ModelRef, v.AgentID, v.Goal, normalizeJSON(v.Metadata, "{}"), v.Final,
		normalizeJSON(v.Usage, ""), normalizeJSON(v.Error, ""), v.Executor.Harness, paths)
	return err
}

func (s *Store) Get(ctx context.Context, id string) (Session, error) {
	return getSession(ctx, s.db, id)
}

// RunStatus reads only the durable phase, without loading message bodies, results or credentials.
func (s *Store) RunStatus(ctx context.Context, id string) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM sessions WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return status, err
}

// rowQuerier is the part of *sql.DB and *sql.Conn that a single-row read needs, so
// the same read can run inside a transaction.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Share the exact decoder and column list between one-row and page reads.
const sessionColumns = `id, created_at, updated_at, status, provider, model, model_ref, agent_id, goal, metadata_json, final, usage_json, error_json, run_epoch, current_run_id, retry_contract_json,
       harness, COALESCE(harness_remote_id, ''), harness_paths_json, harness_settings_json`

type rowScanner interface {
	Scan(...any) error
}

func getSession(ctx context.Context, q rowQuerier, id string) (Session, error) {
	return scanSession(q.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
}

func scanSession(row rowScanner) (Session, error) {
	var v Session
	var created, updated string
	var provider, model, modelRef, agentID sql.NullString
	var metadata string
	var final, usage, errJSON, retry sql.NullString
	var paths, settings []byte
	err := row.Scan(&v.ID, &created, &updated, &v.Status, &provider, &model, &modelRef, &agentID, &v.Goal, &metadata, &final, &usage, &errJSON, &v.RunEpoch, &v.CurrentRunID, &retry,
		&v.Executor.Harness, &v.Executor.RemoteID, &paths, &settings)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if err := v.decodeContracts(paths, settings, retry); err != nil {
		return Session{}, err
	}
	v.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	v.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	v.Provider = provider.String
	v.Model = model.String
	v.ModelRef = modelRef.String
	v.AgentID = agentID.String
	v.Metadata = json.RawMessage(metadata)
	if final.Valid {
		v.Final = &final.String
	}
	if usage.Valid {
		v.Usage = json.RawMessage(usage.String)
	}
	if errJSON.Valid {
		v.Error = json.RawMessage(errJSON.String)
	}
	return v, nil
}

// Batch observations fail closed on the same malformed contracts as Get.
func (v *Session) decodeContracts(paths, settings []byte, retry sql.NullString) error {
	if paths != nil {
		if err := json.Unmarshal(paths, &v.Executor.Paths); err != nil {
			return err
		}
	}
	if settings != nil {
		decoder := json.NewDecoder(bytes.NewReader(settings))
		decoder.DisallowUnknownFields()
		if !utf8.Valid(settings) || decoder.Decode(&v.Executor.Settings) != nil || len(v.Executor.Settings) == 0 {
			return ErrInvalid
		}
	}
	if !v.Executor.valid() {
		return ErrInvalid
	}
	if retry.Valid {
		contract, err := decodeRetryContract(retry.String)
		if err != nil {
			return err
		}
		v.Retry = contract
	}
	return nil
}

func (s *Store) List(ctx context.Context, limit, offset int) ([]Session, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	// Selection and hydration share one statement snapshot. Keep the inner
	// sort key-only (even for many equal timestamps) and hydrate only the
	// bounded selected IDs. A concurrent delete cannot split these reads.
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionColumns+`
FROM sessions WHERE id IN (
	SELECT id FROM sessions ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?
) ORDER BY updated_at DESC, id DESC
`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Do not reserve a full page of payload structs for an empty/sparse list.
	out := []Session{}
	for rows.Next() {
		v, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return out, nil
}

// SessionCursorItem pairs a loaded Session with its exact raw SQLite updated_at text value
// so keyset pagination matches SQLite's exact lexicographical ordering (V12-02).
type SessionCursorItem struct {
	Session      Session
	UpdatedAtRaw string
}

// ListKeyset selects and hydrates a bounded window in one SQLite read snapshot.
// Across requests a mutable ordering can still move rows; consumers reconcile by ID.
func (s *Store) ListKeyset(ctx context.Context, beforeUpdatedAtRaw, beforeID string, limit int) ([]SessionCursorItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var rows *sql.Rows
	if beforeUpdatedAtRaw == "" && beforeID == "" {
		rows, err = tx.QueryContext(ctx, `
SELECT id, updated_at FROM sessions
ORDER BY updated_at DESC, id DESC
LIMIT ?
`, limit)
	} else {
		rows, err = tx.QueryContext(ctx, `
SELECT id, updated_at FROM sessions
WHERE (updated_at < ? OR (updated_at = ? AND id < ?))
ORDER BY updated_at DESC, id DESC
LIMIT ?
`, beforeUpdatedAtRaw, beforeUpdatedAtRaw, beforeID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type rowKey struct {
		id           string
		updatedAtRaw string
	}
	keys := make([]rowKey, 0, limit)
	for rows.Next() {
		var k rowKey
		if err := rows.Scan(&k.id, &k.updatedAtRaw); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := make([]SessionCursorItem, 0, len(keys))
	for _, k := range keys {
		v, err := getSession(ctx, tx, k.id)
		if err != nil {
			return nil, err
		}
		out = append(out, SessionCursorItem{Session: v, UpdatedAtRaw: k.updatedAtRaw})
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// VisitHostSessions validates the entire visible keyset window, including the
// lookahead, before reading any list payload. The in-memory visitor returns the
// remaining wire budget, or a negative value if this row would not fit. The
// result reports whether a continuation is needed. All reads share one snapshot.
func (s *Store) VisitHostSessions(ctx context.Context, beforeUpdatedAtRaw, beforeID string, limit int, details bool, visit func(SessionCursorItem) (int, error)) (bool, error) {
	if limit <= 0 || limit > 500 || visit == nil {
		return false, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	query := `SELECT id, updated_at, harness, COALESCE(harness_remote_id, ''),
		harness_paths_json, harness_settings_json, retry_contract_json
		FROM sessions WHERE NOT EXISTS (SELECT 1 FROM source_fences
			WHERE scope_kind = 'session' AND scope_ref = sessions.id)`
	var args []any
	if beforeUpdatedAtRaw != "" || beforeID != "" {
		query += ` AND (updated_at, id) < (?, ?)`
		args = append(args, beforeUpdatedAtRaw, beforeID)
	}
	rows, err := tx.QueryContext(ctx, query+` ORDER BY updated_at DESC, id DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	type key struct{ id, updated, harness string }
	keys := make([]key, 0, limit+1)
	for rows.Next() {
		var v Session
		var updated string
		var paths, settings []byte
		var retry sql.NullString
		if err := rows.Scan(&v.ID, &updated, &v.Executor.Harness, &v.Executor.RemoteID, &paths, &settings, &retry); err != nil {
			return false, err
		}
		if err := v.decodeContracts(paths, settings, retry); err != nil {
			return false, err
		}
		keys = append(keys, key{v.ID, updated, v.Executor.Harness})
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if len(keys) == 0 {
		return false, nil
	}
	// Raw goal and final bytes are a lower bound on the encoded item. Only
	// the first item may exceed the budget: the Host must compute its full
	// revision and original wire size before omitting optional fields.
	columns := `NULL, NULL, NULL`
	if details {
		columns = `provider, model, usage_json`
	}
	stmt, err := tx.PrepareContext(ctx, `SELECT created_at, status, model_ref, agent_id,
		goal, metadata_json, final, error_json, `+columns+` FROM sessions WHERE id = ?1
		AND (?2 < 0 OR length(CAST(goal AS BLOB)) + COALESCE(length(CAST(final AS BLOB)), 0) <= ?2)`)
	if err != nil {
		return false, err
	}
	defer stmt.Close()
	remaining := -1
	for i, k := range keys {
		if i == limit || remaining == 0 {
			return true, nil
		}
		var v Session
		var created string
		var modelRef, agent, final, provider, model sql.NullString
		var metadata, errJSON, usage []byte
		err := stmt.QueryRowContext(ctx, k.id, remaining).Scan(&created, &v.Status, &modelRef, &agent,
			&v.Goal, &metadata, &final, &errJSON, &provider, &model, &usage)
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil // key exists in this snapshot, so the byte check failed
		}
		if err != nil {
			return false, err
		}
		v.ID, v.Executor.Harness = k.id, k.harness
		v.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		v.UpdatedAt, _ = time.Parse(time.RFC3339Nano, k.updated)
		v.ModelRef, v.AgentID, v.Provider, v.Model = modelRef.String, agent.String, provider.String, model.String
		v.Metadata, v.Error, v.Usage = metadata, errJSON, usage
		if final.Valid {
			v.Final = &final.String
		}
		remaining, err = visit(SessionCursorItem{Session: v, UpdatedAtRaw: k.updated})
		if err != nil {
			return false, err
		}
		if remaining < 0 {
			return true, nil
		}
	}
	return false, nil
}

// SessionMembership is evidence from the authorized Store's one read-only snapshot.
// Revision is populated only for a proven unfenced present row; it is opaque to the Store.
type SessionMembership struct {
	SessionID string
	Status    string
	Revision  string
}

// ConfirmSessionMembership proves up to 50 identities in this Store only. The trusted revision
// callback must be a pure, in-memory projection of its row; neither callback nor Store may
// perform repair or read a different snapshot. Hydrate just the projection fields, one row at a
// time, never the transcript, task state, usage or retry contract.
func (s *Store) ConfirmSessionMembership(ctx context.Context, ids []string, revision func(Session) string) ([]SessionMembership, error) {
	if len(ids) == 0 || len(ids) > 50 || revision == nil {
		return nil, ErrInvalid
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > 128 || !utf8.ValidString(id) {
			return nil, ErrInvalid
		}
		if _, exists := seen[id]; exists {
			return nil, ErrInvalid
		}
		seen[id] = struct{}{}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	out := make([]SessionMembership, 0, len(ids))
	for _, id := range ids {
		var present bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id = ?)`, id).Scan(&present); err != nil {
			return nil, err
		}
		if !present {
			// Rows deleted after a fence are still absent; do not confuse the tombstone
			// with a live row or consult any other workspace to resolve it.
			out = append(out, SessionMembership{SessionID: id, Status: "absent"})
			continue
		}
		_, fenced, err := sessionFence(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if fenced {
			out = append(out, SessionMembership{SessionID: id, Status: "fenced"})
			continue
		}

		var row Session
		var updated, metadata string
		var modelRef, agentID, final, errJSON sql.NullString
		err = tx.QueryRowContext(ctx, `
SELECT id, updated_at, status, model_ref, agent_id, goal, metadata_json, final, error_json, harness
FROM sessions WHERE id = ?`, id).Scan(&row.ID, &updated, &row.Status, &modelRef, &agentID, &row.Goal, &metadata, &final, &errJSON, &row.Executor.Harness)
		if err != nil {
			// Existence is already established by this exact snapshot. A failed projection
			// cannot be reinterpreted as authoritative absence.
			if errors.Is(err, sql.ErrNoRows) {
				out = append(out, SessionMembership{SessionID: id, Status: "unknown"})
				continue
			}
			return nil, err
		}
		row.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		row.ModelRef, row.AgentID = modelRef.String, agentID.String
		row.Metadata, row.Error = json.RawMessage(metadata), json.RawMessage(errJSON.String)
		if final.Valid {
			row.Final = &final.String
		}
		rev := revision(row)
		if rev == "" {
			out = append(out, SessionMembership{SessionID: id, Status: "unknown"})
			continue
		}
		out = append(out, SessionMembership{SessionID: id, Status: "present", Revision: rev})
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) AppendMessage(ctx context.Context, sessionID, role string, payload any) (int64, error) {
	seq, _, err := s.AppendMessageTaskState(ctx, sessionID, role, payload, nil)
	return seq, err
}

func (s *Store) MessagesBefore(ctx context.Context, sessionID string, beforeSeq int64, limit int) ([]Message, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query := `
SELECT session_id, seq, role, json FROM session_messages
WHERE session_id = ?`
	args := []any{sessionID}
	if beforeSeq >= 0 {
		query += " AND seq < ?"
		args = append(args, beforeSeq)
	}
	query += " ORDER BY seq DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Message, 0, limit)
	for rows.Next() {
		var m Message
		var raw string
		if err := rows.Scan(&m.SessionID, &m.Seq, &m.Role, &raw); err != nil {
			return nil, err
		}
		m.JSON = json.RawMessage(raw)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// RecentMessages returns the newest limit rows, oldest first.
func (s *Store) RecentMessages(ctx context.Context, sessionID string, limit int) ([]Message, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT session_id, seq, role, json FROM session_messages
WHERE session_id = ? ORDER BY seq DESC LIMIT ?
`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Message, 0, limit)
	for rows.Next() {
		var m Message
		var raw string
		if err := rows.Scan(&m.SessionID, &m.Seq, &m.Role, &raw); err != nil {
			return nil, err
		}
		m.JSON = json.RawMessage(raw)
		out = append(out, m)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// NewestMessageSeq is the seq of the session's newest transcript row, -1 when it has none.
func (s *Store) NewestMessageSeq(ctx context.Context, sessionID string) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), -1) FROM session_messages WHERE session_id = ?`, sessionID).Scan(&seq)
	return seq, err
}

// EachMessageFrom calls fn with every row whose seq is at least fromSeq, oldest first. The request
// window reads the transcript from the Task State's windowStartSeq this way, one row at a time.
func (s *Store) EachMessageFrom(ctx context.Context, sessionID string, fromSeq int64, fn func(Message) error) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT session_id, seq, role, json FROM session_messages
WHERE session_id = ? AND seq >= ? ORDER BY seq
`, sessionID, fromSeq)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var m Message
		var raw []byte
		if err := rows.Scan(&m.SessionID, &m.Seq, &m.Role, &raw); err != nil {
			return err
		}
		m.JSON = raw
		if err := fn(m); err != nil {
			return err
		}
	}
	return rows.Err()
}

// LatestStep returns the newest step record's JSON for a session, nil when it has none.
func (s *Store) LatestStep(ctx context.Context, sessionID string) (json.RawMessage, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `
SELECT json FROM agent_steps WHERE session_id = ? ORDER BY step DESC LIMIT 1
`, sessionID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func (s *Store) AppendStep(ctx context.Context, sessionID string, step int64, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO agent_steps(session_id, step, json) VALUES(?, ?, ?)
ON CONFLICT(session_id, step) DO UPDATE SET json = excluded.json
`, sessionID, step, string(raw))
	return err
}

// Journal appends one audit row. The payload is projected through the journal whitelist before it
// is written: a journal row records what happened, never what was said. Tool arguments, tool output,
// goals, final texts and shell commands belong to the transcript and the in-memory event stream;
// a second copy here would be a hidden body store that no reader owns and no deletion reaches.
func (s *Store) Journal(ctx context.Context, event string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	projected, err := projectJournalPayload(raw)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO journal(at, event, payload_json) VALUES(?, ?, ?)`, time.Now().UTC().Format(time.RFC3339Nano), event, string(projected))
	return err
}

// journalPayloadStrings names the fields a journal row may carry as text: the event type, the
// session and related identifiers, sequence labels, the tool name, a status or an exit-code word,
// an agent or model identifier, and a time. Numbers and booleans need no entry — a count, a byte
// size, a sequence number or an exit code cannot carry a body — but a string is content unless it
// is named here, so a field a later change adds to an event stays private until it is named.
var journalPayloadStrings = map[string]bool{
	// the event type
	"type": true, "eventType": true, "event": true,
	// identifiers and sequence labels
	"sessionId": true, "parentSessionId": true, "childSessionId": true,
	"id": true, "ids": true, "seq": true, "nextStep": true, "taskId": true,
	"toolCallId": true, "callId": true, "relationId": true, "check": true,
	"jobId": true, "runId": true, "scheduleId": true, "state": true, "source": true,
	"modelRef": true, "nextModelRef": true, "provider": true, "model": true, "agent": true,
	// Eval provenance is identifiers and digests, never code, paths or output bodies.
	"evalSessionId": true, "targetSessionId": true, "artifactId": true, "sha256": true,
	"requestId": true, "cellId": true, "runtimeId": true, "ownerId": true, "agentId": true, "trialId": true,
	"executionId": true, "workerId": true,
	"action": true, "hookId": true, "decision": true,
	// the tool name
	"name": true, "tool": true, "toolName": true,
	// status and exit code
	"status": true, "phase": true, "class": true, "kind": true, "stream": true,
	// a provider failure's reason code and why a step stopped retrying (protocol.Reason, RecoveryStop*)
	"failure": true, "stop": true,
	"origin": true, "role": true, "ok": true, "denied": true, "cancelled": true,
	// time
	"at": true, "time": true, "timestamp": true, "startedAt": true, "endedAt": true,
}

// journalMaxString bounds a whitelisted string: identifiers, statuses, tool names, event types and
// RFC 3339 times are short, and a longer value is content however it is keyed.
const journalMaxString = 128

// journalPayloadContainer is the one object the projection enters: the agent loop journals an
// event as {"sessionId": ..., "data": <event data>}, and that event data is projected by the same
// whitelist. No other object is entered, so a tool's arguments ({"args": {...}}) can never carry a
// whitelisted key name through to its value.
const journalPayloadContainer = "data"

// projectJournalPayload returns the whitelisted projection of a marshalled payload. A payload
// that is not an object, or that holds nothing whitelisted, becomes {}.
func projectJournalPayload(raw []byte) ([]byte, error) {
	return projectEventMetadata(raw, "")
}

// Only runtime event history retains per-request numeric receipts. The journal
// (empty kind) stays a compact index and never traverses arbitrary usage objects.
func projectEventMetadata(raw []byte, runtimeKind string) ([]byte, error) {
	if runtimeKind != "" {
		raw = diag.RuntimeEventPayload(runtimeKind, raw)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var payload any
	if err := decoder.Decode(&payload); err != nil {
		return nil, err
	}
	projected := projectJournalObject(payload)
	if runtimeKind == "llm.complete" {
		// RuntimeEventPayload has round-tripped this exact field through
		// protocol.Usage. No other nested event object gets this exception.
		fields, _ := payload.(map[string]any)
		if usage, ok := fields["usage"].(map[string]any); ok {
			if projected == nil {
				projected = make(map[string]any)
			}
			projected["usage"] = usage
		}
	}
	if projected == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(projected)
}

// projectJournalObject keeps the whitelisted fields of one payload object and descends through
// journalPayloadContainer. It returns nil when nothing survives.
func projectJournalObject(value any) map[string]any {
	object, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]any, len(object))
	for key, item := range object {
		if key == journalPayloadContainer {
			if nested := projectJournalObject(item); len(nested) > 0 {
				out[key] = nested
			}
			continue
		}
		if projected, keep := journalField(key, item); keep {
			out[key] = projected
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// journalField keeps what one payload field may carry: any number or boolean, and a string or an
// array of strings only under a name journalPayloadStrings allows and only when short enough to be
// an identifier, a status, a tool name or a time.
func journalField(key string, value any) (any, bool) {
	switch typed := value.(type) {
	case bool, json.Number:
		return typed, true
	case string:
		if key == "purpose" && knownPurposes[typed] || key == "discarded" && (typed == "empty_response" || typed == "invalid_tool_calls") {
			return typed, true
		}
		if journalPayloadStrings[key] && len(typed) <= journalMaxString {
			return typed, true
		}
	case []any:
		if !journalPayloadStrings[key] {
			return nil, false
		}
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			projected, keep := journalField(key, item)
			if !keep {
				return nil, false
			}
			out = append(out, projected)
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	}
	return nil, false
}

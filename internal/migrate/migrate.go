// Package migrate owns the workspace database schema (design README §6.1).
//
// PRAGMA user_version is the only schema version. Numbered files NNNN_name.sql in sql/ are applied in
// order, each in one transaction that also sets user_version; a gap in the numbering opens no database.
//
// Cross-process ownership: <stateDir>/db.lock is the run-lock primitive in shared mode. Every open
// Workspace holds it shared from Open to Close; changing the schema (upgrade or downgrade) holds it
// exclusive, so the schema never changes under an open process. Lock order: db.lock before any
// per-session run lock.
//
// Before any change the runner makes a versioned backup with VACUUM INTO, removes provider reasoning
// from the copy, and only then renames it into place. During the change it keeps SQLite's
// secure_delete on and a durable checkpoint.pending marker; after the last transaction it rebuilds the
// file when it held reasoning, truncates the WAL and removes the marker only when SQLite reports the
// checkpoint complete.
//
// Databases created by the legacy Node runtime are not supported: they are refused with
// ErrLegacyNodeDatabase before the journal mode, the backup or any migration touches the file.
package migrate

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// ErrSchemaTooNew means the database was migrated by a newer binary; nothing is written.
var ErrSchemaTooNew = errors.New("database schema is newer than this binary")

// ErrSchemaMismatch means a development branch reused a version for a different schema.
// The database must be opened with its original binary, not relabeled or partially migrated.
var ErrSchemaMismatch = errors.New("database schema does not match this migration sequence")

// ErrDatabaseInUse means a lock could not be taken because another process kept db.lock for the whole
// LockWait. Opening needs it shared while a schema change runs; a schema change needs it exclusive
// while any process has the workspace open. The caller closes the other processes and retries.
var ErrDatabaseInUse = errors.New("database is open in another process; close it to change the schema")

// ErrLegacyNodeDatabase means the file holds tables only the legacy Node runtime writes (graph,
// cognitive Git, search). Node databases are not supported or migrated (design §6.1); the file is left
// exactly as found.
var ErrLegacyNodeDatabase = errors.New("database was created by the legacy Node runtime and is not supported")

// ErrNoDownMigration means a requested downgrade crosses a version that has no down file.
var ErrNoDownMigration = errors.New("no down migration")

// ErrLiveFences means a downgrade would drop the source_fences table while it holds a fence that is not
// cleaned (a committed revocation or an unfinished privacy cleanup).
var ErrLiveFences = errors.New("database holds revocation or privacy fences that a downgrade would discard")

// ErrActiveCommandReceipts protects active or unresolved command receipts when a downgrade
// would remove checkout evidence (0052) or the receipt store itself (0031).
var ErrActiveCommandReceipts = errors.New("database holds active or unresolved host command receipts that a downgrade would discard")

// fencesVersion is the schema version that adds source_fences (0006).
const fencesVersion = 6

// receiptsVersion is the schema version that adds host_command_receipts (0031).
const receiptsVersion = 31

// publicationVersion adds workspace-only checkout evidence to host_command_receipts.
const publicationVersion = 52

// delegationVersion replaces the manual-only publication guard with an exclusive choice.
const delegationVersion = 53
const batchesVersion = 54
const rosterVersion = 55

// LockWait bounds how long Open and Downgrade wait for db.lock. Tests shorten it.
var LockWait = 30 * time.Second

// CheckpointWait bounds how long the post-change WAL checkpoint waits for readers in processes that
// do not respect db.lock. An incomplete checkpoint keeps checkpoint.pending for the next Open.
var CheckpointWait = time.Second

const (
	retryDelay    = 50 * time.Millisecond
	busyTimeoutMS = 5000
	dbFile        = "lumencortex.db"
	dbLockID      = "db"
)

//go:embed sql
var embedded embed.FS

type step struct {
	version int
	name    string
	sql     string
}

// Set is a validated list of numbered migrations and their down files.
type Set struct {
	up   []step
	down map[int]step
}

// Latest is the schema version this binary produces.
func (s *Set) Latest() int { return len(s.up) }

var (
	upRE   = regexp.MustCompile(`^(\d{4})_[A-Za-z0-9_]+\.sql$`)
	downRE = regexp.MustCompile(`^(\d{4})_[A-Za-z0-9_]+\.down\.sql$`)
)

var (
	embeddedOnce sync.Once
	embeddedVal  *Set
	embeddedErr  error
	embeddedPtr  atomic.Pointer[Set]

	freshTemplateMu   sync.Mutex
	freshTemplateData []byte
)

// Embedded loads the migrations compiled into the binary.
func Embedded() (*Set, error) {
	embeddedOnce.Do(func() {
		sub, err := fs.Sub(embedded, "sql")
		if err != nil {
			embeddedErr = err
			return
		}
		embeddedVal, embeddedErr = Load(sub)
		if embeddedErr == nil {
			embeddedPtr.Store(embeddedVal)
		}
	})
	return embeddedVal, embeddedErr
}

const freshInitTemp = dbFile + ".init.tmp"

// embeddedFreshTemplate builds the canonical empty latest-schema SQLite image
// once per process by running the real embedded migration sequence from 0 to
// Latest(), then cleanly truncating the WAL so the file is self-contained.
// Transient TMPDIR failures are not latched so later opens can retry.
func embeddedFreshTemplate(set *Set) ([]byte, error) {
	freshTemplateMu.Lock()
	defer freshTemplateMu.Unlock()
	if freshTemplateData != nil {
		return freshTemplateData, nil
	}
	dir, err := os.MkdirTemp("", "lcx-migrate-tmpl-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, dbFile)
	if err := buildFreshEmbeddedDB(context.Background(), path, set); err != nil {
		return nil, err
	}
	v, err := checkVersion(context.Background(), path, set)
	if err != nil {
		return nil, err
	}
	if v != set.Latest() {
		return nil, fmt.Errorf("fresh template reached version %d, want %d", v, set.Latest())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	freshTemplateData = data
	return freshTemplateData, nil
}

func buildFreshEmbeddedDB(ctx context.Context, path string, set *Set) error {
	db, err := openDB(path)
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return err
	}
	if err := useWAL(ctx, conn); err != nil {
		_ = conn.Close()
		_ = db.Close()
		return err
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA secure_delete = ON`); err != nil {
		_ = conn.Close()
		_ = db.Close()
		return err
	}
	for _, m := range set.up {
		if err := runStep(ctx, conn, m.sql, m.name, m.version, nil); err != nil {
			_ = conn.Close()
			_ = db.Close()
			return err
		}
	}
	complete, err := truncateCheckpoint(ctx, conn)
	if err != nil {
		_ = conn.Close()
		_ = db.Close()
		return err
	}
	if !complete {
		_ = conn.Close()
		_ = db.Close()
		return errors.New("fresh template WAL checkpoint did not complete")
	}
	return errors.Join(conn.Close(), db.Close())
}

// installFreshTemplate atomically publishes a pre-migrated empty latest-schema
// database under exclusive db.lock, running any fresh-safe hooks against the
// private temporary copy before rename. Crash before rename leaves no database;
// crash after rename leaves a complete, durable latest-schema database.
func installFreshTemplate(ctx context.Context, path, stateDir string, set *Set, data []byte, hooks []StepHook) error {
	tmp := filepath.Join(stateDir, freshInitTemp)
	cleanup := func() {
		_ = os.Remove(tmp + "-wal")
		_ = os.Remove(tmp + "-shm")
		_ = os.Remove(tmp)
	}
	cleanup()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if len(hooks) == 0 {
		if err := f.Sync(); err != nil {
			_ = f.Close()
			cleanup()
			return err
		}
	}
	if err := f.Close(); err != nil {
		cleanup()
		return err
	}
	if len(hooks) > 0 {
		if err := applyFreshHooks(ctx, tmp, set, hooks); err != nil {
			cleanup()
			return err
		}
		sf, err := os.OpenFile(tmp, os.O_RDWR, 0)
		if err != nil {
			cleanup()
			return err
		}
		syncErr := sf.Sync()
		closeErr := sf.Close()
		if err := errors.Join(syncErr, closeErr); err != nil {
			cleanup()
			return err
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return err
	}
	return syncDir(stateDir)
}

func applyFreshHooks(ctx context.Context, path string, set *Set, hooks []StepHook) error {
	// path is a private pre-rename temporary copy; installFreshTemplate fsyncs
	// the file and parent directory before and after rename, so avoid duplicate
	// intermediate fsyncs inside this temporary connection.
	tmpDSN := fmt.Sprintf("%s?_busy_timeout=%d&_foreign_keys=on&_synchronous=OFF", SQLiteFileURI(path), busyTimeoutMS)
	db, err := sql.Open("sqlite3", tmpDSN)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return err
	}
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		_ = conn.Close()
		_ = db.Close()
		return err
	}
	for _, m := range set.up {
		for _, hook := range hooks {
			if hook.Version != m.version {
				continue
			}
			if err := hook.Run(ctx, conn); err != nil {
				rollback(conn)
				_ = conn.Close()
				_ = db.Close()
				return fmt.Errorf("migration %s: %w", m.name, err)
			}
		}
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		rollback(conn)
		_ = conn.Close()
		_ = db.Close()
		return err
	}
	complete, err := truncateCheckpoint(ctx, conn)
	if err != nil {
		_ = conn.Close()
		_ = db.Close()
		return err
	}
	if !complete {
		_ = conn.Close()
		_ = db.Close()
		return errors.New("fresh template hook WAL checkpoint did not complete")
	}
	return errors.Join(conn.Close(), db.Close())
}

func allFreshSafe(hooks []StepHook) bool {
	for _, hook := range hooks {
		if !hook.AllowOnFreshTemplate {
			return false
		}
	}
	return true
}

// Load reads NNNN_name.sql from the root of fsys and NNNN_name.down.sql from its down/ directory. The
// up numbers must run 1..N without a gap; every down number must belong to an up file.
func Load(fsys fs.FS) (*Set, error) {
	ups, err := readSteps(fsys, ".", upRE)
	if err != nil {
		return nil, err
	}
	for i, m := range ups {
		if m.version != i+1 {
			return nil, fmt.Errorf("migrations not contiguous from 0001: %s", m.name)
		}
	}
	downs, err := readSteps(fsys, "down", downRE)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	set := &Set{up: ups, down: map[int]step{}}
	for _, d := range downs {
		if d.version > len(ups) {
			return nil, fmt.Errorf("down migration %s has no up migration", d.name)
		}
		if _, dup := set.down[d.version]; dup {
			return nil, fmt.Errorf("two down migrations for version %04d", d.version)
		}
		set.down[d.version] = d
	}
	return set, nil
}

func readSteps(fsys fs.FS, dir string, re *regexp.Regexp) ([]step, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var out []step
	for _, e := range entries {
		m := re.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			continue
		}
		body, err := fs.ReadFile(fsys, filepath.ToSlash(filepath.Join(dir, e.Name())))
		if err != nil {
			return nil, err
		}
		v, _ := strconv.Atoi(m[1])
		out = append(out, step{version: v, name: e.Name(), sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// SQLiteFileURI quotes the filename, not the driver's query options. Literal
// '#', '?' and percent escapes must not redirect SQLite away from the path
// whose ownership and permissions the caller checked.
func SQLiteFileURI(path string) string {
	return "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
}

// dsn is the connection string core has always used, minus journal_mode: switching a database to WAL
// writes its header, which must not happen before the schema version has been accepted.
func dsn(path string) string {
	return fmt.Sprintf("%s?_busy_timeout=%d&_foreign_keys=on&_synchronous=NORMAL", SQLiteFileURI(path), busyTimeoutMS)
}

// openDB opens path with core's single-connection pool (one connection bounds SQLite memory and
// avoids writer contention). The returned pool has not changed the journal mode.
func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", dsn(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

// querier is *sql.DB or *sql.Conn.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// userVersion reads the only schema authority.
func userVersion(ctx context.Context, q querier) (int, error) {
	var v int
	if err := q.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

// legacyNodeTables are tables only the Node runtime creates (src/database.js). Go never writes them,
// so any one of them marks a Node database.
var legacyNodeTables = []string{
	"cognitive_checkpoints", "cognitive_commits", "cognitive_refs", "graph_edges", "graph_nodes",
	"node_fts", "repository_state", "search_documents", "symbols",
}

// rejectLegacyNode returns ErrLegacyNodeDatabase when the database holds a Node table. It only reads:
// callers run it before the journal mode, a backup or any migration touches the file.
func rejectLegacyNode(ctx context.Context, q querier, path string) error {
	var found sql.NullString
	query := `SELECT group_concat(name, ', ') FROM (SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('` +
		strings.Join(legacyNodeTables, `', '`) + `') ORDER BY name)`
	if err := q.QueryRowContext(ctx, query).Scan(&found); err != nil {
		return err
	}
	if found.Valid && found.String != "" {
		return fmt.Errorf("%w: %s has Node tables (%s); use a new state directory", ErrLegacyNodeDatabase, path, found.String)
	}
	return nil
}

// checkVersion checks the version and the identity of the cognition migration sequence before any
// write. Historical Harness and Cognitive branches both used version 13 for different schemas.
// A refused main file and hot WAL stay byte-identical through readOnlySource.
func checkVersion(ctx context.Context, path string, set *Set) (int, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	db, err := sql.Open("sqlite3", readOnlySource(path))
	if err != nil {
		return 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	v, err := userVersion(ctx, db)
	if err != nil {
		return 0, err
	}
	switch {
	case v > set.Latest():
		return v, fmt.Errorf("%w: have user_version %d, binary knows %d", ErrSchemaTooNew, v, set.Latest())
	case v < set.Latest():
		if err := rejectLegacyNode(ctx, db, path); err != nil {
			return v, err
		}
	}
	if err := checkCognitionSchema(ctx, db, v, set); err != nil {
		return v, err
	}
	return v, nil
}

// Canonical mainline owns Hub version 13; the isolated historical Cognitive branch reused 13.
// Verify the branch family before any writer opens. No new schema version authority is stored.
func checkCognitionSchema(ctx context.Context, q querier, version int, set *Set) error {
	if version < 13 || len(set.up) < 13 || set.up[12].name != "0013_hub_control.sql" {
		return nil
	}
	var valid bool
	err := q.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN
		('steer_messages','run_pauses','work_unit_leases','hub_commands')) = 4
		AND (SELECT count(*) FROM pragma_table_info('worker_messages') WHERE name IN
		('delivery_state','delivered_run','delivered_seq','delivered_at','acked_at','attempts')) = 6
		AND (? < 14 OR (SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN
		('maintenance_state','maintenance_sources','maintenance_dedupe','cognition_candidates','cognition_observations')) = 5)
		AND (? < 15 OR (SELECT count(*) FROM pragma_table_info('cognition_candidates') WHERE name IN
		('assertion_json','binding_digest','support_digest','purged_at')) = 4)
		AND (? < 16 OR ((SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN
		('cognition_nodes','cognition_edges')) = 2 AND EXISTS(SELECT 1 FROM pragma_table_info('eval_results') WHERE name='cognition_epoch')))
		AND (? < 17 OR (SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN
		('cognition_applications','cognition_proposals','cognition_decisions','cognition_access')) = 4)
		AND (? < 18 OR (SELECT count(*) FROM pragma_table_info('sessions') WHERE name IN
		('run_epoch','current_run_id')) = 2)
		AND (? < 19 OR EXISTS(SELECT 1 FROM pragma_table_info('request_envelopes') WHERE name='effort_json'))
		AND (? < 20 OR (EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name='retry_contract_json')
		AND EXISTS(SELECT 1 FROM pragma_table_info('request_envelopes') WHERE name='recovery_charged')))
		AND (? < 21 OR EXISTS(SELECT 1 FROM pragma_table_info('derived_origins') WHERE name='spawn_claim_json'))
		AND (? < 24 OR EXISTS(SELECT 1 FROM pragma_table_info('derived_origins') WHERE name='inspection_pre_json'))
		AND (? < 25 OR EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='hub_commands_receipt_immutable'))
		AND (? < 26 OR (EXISTS(SELECT 1 FROM pragma_table_info('request_envelopes') WHERE name='prefix_evidence_json') AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='index' AND name='idx_main_prefix_order')))
		AND (? < 27 OR ((SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('retry_allowances','retry_members','child_recovery_commands','child_run_spend')) = 4
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='child_retry_member')))
		AND (? < 28 OR (EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name='context_base_version')
		AND EXISTS(SELECT 1 FROM pragma_table_info('task_state_inbox') WHERE name='notification_id')
		AND (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('task_terminal_notice','job_terminal_notice')) = 2))
		AND (? < 29 OR (EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='child_recovery_grants')
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='bind_child_recovery_grant')))
		AND (? < 30 OR EXISTS(SELECT 1 FROM pragma_table_info('child_recovery_commands') WHERE name='confirm_worktree_digest'))
		AND (? < 33 OR EXISTS(SELECT 1 FROM pragma_table_info('child_run_spend') WHERE name='uncertain_usage'))
		AND (? < 34 OR EXISTS(SELECT 1 FROM pragma_table_info('session_messages') WHERE name='reasoning_text'))
		AND (? < 35 OR (EXISTS(SELECT 1 FROM pragma_table_list WHERE name='session_context_marks' AND type='table' AND strict=1)
		AND (SELECT count(*) FROM pragma_table_info('session_context_marks') WHERE name IN
		('session_id','revision','cause','ordinal','kind','withdrawn_kind','format_version','open_seq','from_seq','through_seq',
		 'goal','outcome','finding','anchor','anchor_digest','witness_json','source_count','source_revision','target_session_id','created_at')) = 20
		AND (SELECT count(*) FROM sqlite_master WHERE type='index' AND tbl_name='session_context_marks'
		AND name IN ('idx_context_mark_sources','idx_context_mark_target','idx_context_mark_reset','idx_context_mark_probe')) = 4
		AND (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND tbl_name='session_context_marks'
		AND name IN ('context_mark_append','context_mark_immutable','context_mark_owner_delete')) = 3))
		AND (? < 36 OR (EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name='harness'
		AND type='TEXT' AND "notnull"=1 AND dflt_value='''lcx''')
		AND (SELECT count(*) FROM pragma_table_info('sessions') WHERE name IN ('harness_remote_id','harness_paths_json')
		AND type='TEXT' AND "notnull"=0) = 2
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND tbl_name='sessions' AND name='session_harness_immutable')))
		AND (? < 37 OR EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name='harness_settings_json'
		AND type='TEXT' AND "notnull"=0 AND dflt_value IS NULL))
		AND (? < 38 OR (EXISTS(SELECT 1 FROM pragma_table_info('steer_messages') WHERE name='observed_seq' AND type='INTEGER' AND "notnull"=0)
		AND EXISTS(SELECT 1 FROM pragma_table_list WHERE name='session_run_outcomes' AND type='table' AND strict=1)
		AND (SELECT count(*) FROM pragma_table_info('session_run_outcomes') WHERE name IN
		('session_id','run_id','run_epoch','task_completed','verification_passed','delivery_succeeded','coverage','facts_json'))=8
		AND EXISTS(SELECT 1 FROM pragma_index_list('steer_messages') WHERE name='idx_steer_unobserved' AND partial=1)
		AND EXISTS(SELECT 1 FROM pragma_index_list('derived_origins') WHERE name='idx_execution_unsettled' AND partial=1)))
		AND (?1 < 56 OR EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name='context_base_seq'
		AND type='INTEGER' AND "notnull"=0 AND dflt_value IS NULL))
		AND (?1 < 51 OR (
		EXISTS(SELECT 1 FROM pragma_table_info('goals') WHERE name='acceptance_version' AND dflt_value='1')
		AND EXISTS(SELECT 1 FROM pragma_table_info('bot_work_orders') WHERE name='spec_version' AND dflt_value='1')
		AND EXISTS(SELECT 1 FROM pragma_table_info('bot_dispatch_commands') WHERE name='contract_minor')
		AND EXISTS(SELECT 1 FROM pragma_table_info('bot_dispatch_reservations') WHERE name='max_verify_ms')
		AND (SELECT count(*) FROM pragma_table_info('dispatch_tickets') WHERE name IN
		('spec_version','acceptance_mode','base_oid','created_ms','candidate_tree','candidate_oid','seal_state','certificate','acceptance_certificate','worker_started_ms','verify_remaining_ms','verify_step'))=12
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='dispatch_private_delete'
		 AND instr(sql,'acceptance_version=2')>0 AND instr(sql,'session_fenced')>0 AND instr(sql,'$.limits.verifyMs')>0)
		AND (?1>=54 OR (EXISTS(SELECT 1 FROM sqlite_master WHERE name='idx_dispatch_live' AND sql LIKE '%ON bot_dispatches(goal_id) WHERE state NOT IN (''cancelled'',''blocked'',''failed'',''succeeded'')')
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE name='idx_dispatch_worker' AND sql LIKE '%ON bot_dispatches((1)) WHERE owner<>''''')))))
		AND (?1 < 50 OR EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='bot_watch_source_fenced'
		AND instr(sql,'FROM routines r WHERE r.goal_id=goals.goal_id')>0 AND instr(sql,'FROM routines r WHERE r.goal_id=g.goal_id')>0))
		AND (?1 < 49 OR (SELECT count(*) FROM pragma_index_list('task_state_inbox') WHERE partial=1
		AND name IN ('idx_task_notification_pending','idx_task_notification_ack','idx_task_state_inbox_edits'))=3)
		AND (?1 < 48 OR (EXISTS(SELECT 1 FROM pragma_table_list WHERE name='bot_chats' AND type='table' AND strict=1)
		AND (SELECT count(*) FROM pragma_table_info('bot_chats') WHERE name IN ('bot_id','authority_revision','chat_id','session_id','binding_id','title','revision','archived'))=8
		AND EXISTS(SELECT 1 FROM pragma_foreign_key_list('bot_chats') WHERE "table"='sessions' AND "from"='session_id' AND on_delete='CASCADE')
		AND (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('bot_chat_private','bot_watch_source_fenced') AND tbl_name='source_fences')=2
		AND (SELECT count(*) FROM pragma_table_info('bot_turns') WHERE name IN ('chat_id','input_seq'))=2
		AND EXISTS(SELECT 1 FROM pragma_index_list('bot_turns') WHERE name='idx_bot_chat_input' AND "unique"=1 AND partial=1)))
		AND (?1 < 47 OR ((SELECT count(*) FROM pragma_table_list WHERE type='table' AND strict=1 AND name IN
		('dispatch_tickets','dispatch_effects','dispatch_results'))=3
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='dispatch_session_deleted' AND tbl_name='sessions')
		AND (SELECT count(*) FROM pragma_table_info('dispatch_tickets') WHERE name IN ('home','dispatch_id','digest','fence','owner','until_ms','requests','tools','run_id','run_epoch'))=10))
		AND (?1 < 46 OR ((SELECT count(*) FROM pragma_table_list WHERE type='table' AND strict=1 AND name IN
		('bot_work_orders','bot_execution_grants','bot_dispatches','bot_dispatch_waits','bot_dispatch_instructions','bot_dispatch_commands','bot_dispatch_events','bot_dispatch_outbox','bot_dispatch_reservations'))=9
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='view' AND name='routine_campaign_usage')
		AND ((?1<54 AND (SELECT count(*) FROM pragma_index_list('bot_dispatches')
		 WHERE name IN ('idx_dispatch_live','idx_dispatch_worker') AND "unique"=1 AND partial=1)=2)
		 OR (?1>=54 AND (SELECT count(*) FROM pragma_index_list('bot_dispatches')
		 WHERE name IN ('idx_dispatch_goal_slot','idx_dispatch_batch') AND "unique"=1 AND partial=1)=2
		 AND EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name='idx_dispatch_owner' AND "unique"=0 AND partial=1)
		 AND NOT EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name IN ('idx_dispatch_live','idx_dispatch_worker'))))
		AND (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('dispatch_created','dispatch_transition','dispatch_grant_stop','dispatch_goal_stop','dispatch_authority_stop','dispatch_binding_stop','dispatch_private_delete'))=7))
		AND (?1 < 45 OR (EXISTS(SELECT 1 FROM pragma_table_list WHERE type='table' AND name='routine_usage' AND strict=1)
		AND (SELECT count(*) FROM pragma_table_info('routine_usage') WHERE name IN ('attempt_id','grant_id','episode_id','window_ms','attempts','requests','tools','active_ms','unknown_requests','unknown_ms'))=10
		AND (SELECT count(*) FROM pragma_index_list('routine_usage') WHERE name IN ('idx_routine_usage_window','idx_routine_usage_episode'))=2))
		AND (?1 < 41 OR (EXISTS(SELECT 1 FROM pragma_table_list WHERE name='bot_turn_limits' AND type='table' AND strict=1)
		AND EXISTS(SELECT 1 FROM pragma_table_info('goal_attempts') WHERE name='resume_id')
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='bot_turns' AND instr(sql,'awaiting_card')>0)))
		AND (?1 < 42 OR ((SELECT count(*) FROM pragma_table_list WHERE type='table' AND strict=1 AND name IN
		('sentinel_cards','sentinel_decisions','sentinel_continuations'))=3
		AND EXISTS(SELECT 1 FROM pragma_index_list('sentinel_cards') WHERE name='idx_sentinel_card_session' AND "unique"=1 AND partial=1)
        AND EXISTS(SELECT 1 FROM pragma_index_list('sentinel_cards') WHERE name='idx_sentinel_card_goal' AND "unique"=1 AND partial=1)
        AND (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('sentinel_card_goal','sentinel_card_policy','sentinel_card_turn',
        'sentinel_card_authority','sentinel_card_binding','sentinel_card_stop','sentinel_card_private','sentinel_card_scrub'))=8
		AND EXISTS(SELECT 1 FROM pragma_table_info('sentinel_continuations') WHERE name='decision_id')))
		AND (?1 < 43 OR ((SELECT count(*) FROM pragma_table_list WHERE type='table' AND strict=1 AND name IN
        ('routines','routine_grants','routine_commands','routine_work'))=4
        AND (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('routine_origin','routine_episode_origin','routine_goal_stop',
        'routine_stop','routine_authority','routine_binding','routine_private_delete','routine_redact_goal'))=8
		AND EXISTS(SELECT 1 FROM pragma_index_list('routines') WHERE name='idx_routine_goal' AND "unique"=1 AND partial=1)
		AND EXISTS(SELECT 1 FROM pragma_table_info('routines') WHERE name='authority_revision')))
		AND (?1 < 44 OR ((SELECT count(*) FROM pragma_table_list WHERE type='table' AND strict=1 AND name IN
		('notification_channels','notification_events','notification_deliveries'))=3
        AND (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('notification_fanout','notification_channel_changed',
        'notification_authority_changed','notification_binding_changed','notification_private_delete','notification_card',
        'notification_proposal','notification_routine','notification_goal'))=9
        AND EXISTS(SELECT 1 FROM pragma_index_list('notification_deliveries') WHERE name='idx_notification_sender' AND "unique"=1 AND partial=1)
		AND EXISTS(SELECT 1 FROM pragma_index_list('notification_deliveries') WHERE name='idx_notification_due')))
		AND (?1 < 40 OR ((SELECT count(*) FROM pragma_table_list WHERE type='table' AND strict=1 AND name IN
		('goals','session_goal_policy','goal_episodes','goal_attempts','campaign_budgets','campaign_ledger',
		 'goal_decisions','goal_triggers','goal_events','goal_effect_inspections'))=10
		AND (SELECT count(*) FROM pragma_table_info('goals') WHERE name IN ('goal_id','bot_id','binding_id','authority_revision',
		'control_session_id','mode','objective','acceptance','spec_digest','revision','desired','state','reason','episode_id','active_attempt','fence','due_ms','updated_ms'))=18
		AND (SELECT count(*) FROM pragma_table_info('goal_attempts') WHERE name IN ('attempt_id','goal_id','episode_id','ordinal','owner','fence',
		'lease_ms','policy_revision','started_ms','deadline_ms','request_limit','tool_limit','state','session_id','run_id','run_epoch','settled_ms','reason'))=18
		AND EXISTS(SELECT 1 FROM pragma_index_list('goal_attempts') WHERE name='idx_goal_runner' AND "unique"=1 AND partial=1)
		AND EXISTS(SELECT 1 FROM pragma_index_list('goal_episodes') WHERE name='idx_goal_episode' AND "unique"=1 AND partial=1)
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='goal_private_delete')))
		AND (?1 < 39 OR ((SELECT count(*) FROM pragma_table_list WHERE type='table' AND strict=1 AND name IN
		('bot_authority','bot_workspace_bindings','bot_turns'))=3
		AND (SELECT count(*) FROM pragma_table_info('bot_authority') WHERE name IN
		('singleton','bot_id','client_id','generation','revision','expires_at','revoked','reason'))=8
		AND (SELECT count(*) FROM pragma_table_info('bot_workspace_bindings') WHERE name IN
		('binding_id','bot_id','workspace_id','canonical_path','db_incarnation','scope_generation','authority_revision','state','reason'))=9
		AND (SELECT count(*) FROM pragma_table_info('bot_turns') WHERE name IN
		('fence','turn_id','bot_id','binding_id','operation_id','intent_digest','authority_revision','lease_until',
		 'session_id','run_id','epoch','state','reason','created_at','settled_at'))=15
		AND EXISTS(SELECT 1 FROM pragma_index_list('bot_workspace_bindings') WHERE name='idx_bot_active_workspace' AND "unique"=1 AND partial=1)
		AND EXISTS(SELECT 1 FROM pragma_index_list('bot_turns') WHERE name='idx_bot_runner' AND "unique"=1 AND partial=1)
		AND EXISTS(SELECT 1 FROM pragma_index_list('bot_turns') WHERE name='idx_bot_operation' AND "unique"=1 AND partial=0)))
		AND (? < 23 OR ((SELECT count(*) FROM pragma_table_info('sessions') WHERE name IN ('contract_version','contract_digest','contract_json')) = 3
		AND EXISTS(SELECT 1 FROM sqlite_master WHERE type='trigger' AND name='session_contract_immutable')))`,
		version, version, version, version, version, version, version, version, version, version, version, version, version, version, version, version, version, version, version, version, version, version).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return fmt.Errorf("%w at version %d: expected Hub 13, cognition 14, support 15, graph 16, completion 17, run epoch 18, request effort 19, retry contract 20, spawn claim 21, child contract 23, inspection witness 24, inspection receipts 25, prefix evidence 26, child recovery 27, task notices 28, recovery grants 29, worktree confirmation 30, child spend uncertainty 33, display thoughts 34, session context marks 35, session harness 36, harness settings 37, run outcomes 38, bot turns 39, goals 40, direct continuations 41, cards 42, routines 43, notifications 44, routine usage 45, dispatch 46–47, manual watch 50, candidate verification 51, context base sequence 56; preserve this state and use its original branch binary", ErrSchemaMismatch, version)
	}
	if version >= publicationVersion {
		// SQLite stores each CREATE INDEX/TRIGGER statement without its final
		// semicolon. Match the full definitions against the migration, not just
		// names: a missing state or changed key silently weakens exclusivity.
		err := q.QueryRowContext(ctx, `SELECT
			EXISTS(SELECT 1 FROM pragma_table_list WHERE name='bot_dispatch_merges' AND type='table' AND strict=1)
			AND (SELECT count(*) FROM pragma_table_info('bot_dispatch_merges') WHERE name IN (
			 'merge_id','operation_id','goal_id','episode_id','dispatch_id','binding_id','manual_approval_id',
			 'target_ref','source_commit','source_tree','expected_old_oid','candidate_oid','candidate_tree','state',
			 'reason','certificate','acceptance_certificate','owner','fence','lease_ms','created_ms','settled_ms',
			 'publish_deadline_ms','verify_remaining_ms','verify_step'))=25
			AND (SELECT count(*) FROM pragma_table_info('host_command_receipts') WHERE name IN
			 ('apply_checkout','apply_state','apply_proof') AND type='TEXT' AND "notnull"=0 AND dflt_value IS NULL)=3
			AND (SELECT count(*) FROM sqlite_schema WHERE type IN ('index','trigger') AND name IN (
			 'idx_dispatch_merge_active','idx_merge_ref_owner','idx_dispatch_merge_goal','idx_apply_unresolved',
			 'merge_approval_identity','merge_approval_immutable','merge_terminal_wake',
			 'dispatch_grant_stop','apply_keep_proof','apply_keep_unresolved','merge_goal_stop','merge_grant_stop',
			 'merge_private_stop') AND instr(?1,char(10)||sql||';')>0)=13
			AND (?2>=53 OR EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger' AND name='merge_manual_required'
			 AND instr(?1,char(10)||sql||';')>0))`, set.up[publicationVersion-1].sql, version).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return fmt.Errorf("%w at version %d: expected publication and checkout guards (0052)", ErrSchemaMismatch, version)
		}
	}
	if version >= delegationVersion {
		// As in 0052, compare the complete definitions. In particular, checking
		// only the key or name of a partial index cannot prove its predicate.
		err := q.QueryRowContext(ctx, `SELECT
			EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='bot_delegation_envelopes' AND instr(?1,sql||';')=1)
			AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger' AND name='merge_manual_required')
			AND (SELECT count(*) FROM sqlite_schema WHERE type IN ('index','trigger','view') AND name IN (
			 'idx_delegation_active_goal','idx_delegation_envelope_goal','idx_work_order_envelope','idx_work_order_unit','idx_target_omp_hold',
			 'merge_envelope_binding','merge_envelope_immutable','target_hold_init','target_hold_admit','target_hold_issue',
			 'routine_campaign_usage','notification_goal','notification_reconcile','delegation_envelope_stop','envelope_private_stop',
			 'envelope_goal_stop','envelope_authority_stop','envelope_binding_stop') AND instr(?1,char(10)||sql||';')>0)=18
			AND (?3>=54 OR (SELECT count(*) FROM sqlite_schema WHERE type='index' AND name IN ('idx_dispatch_live','idx_dispatch_worker')
			 AND instr(?2,char(10)||sql||';')>0)=2)
			AND EXISTS(SELECT 1 FROM pragma_table_info('bot_work_orders') WHERE name='envelope_id' AND type='TEXT' AND "notnull"=0 AND dflt_value IS NULL)
			AND EXISTS(SELECT 1 FROM pragma_table_info('bot_work_orders') WHERE name='work_unit_id' AND type='TEXT' AND "notnull"=1 AND dflt_value='''''')
			AND EXISTS(SELECT 1 FROM pragma_table_info('bot_work_orders') WHERE name='contract_rev' AND type='INTEGER' AND "notnull"=1 AND dflt_value='0')
			AND EXISTS(SELECT 1 FROM pragma_foreign_key_list('bot_work_orders') WHERE "from"='envelope_id' AND "table"='bot_delegation_envelopes')
			AND EXISTS(SELECT 1 FROM pragma_foreign_key_list('bot_dispatch_merges') WHERE "from"='envelope_id' AND "table"='bot_delegation_envelopes')
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='bot_dispatch_merges'
			 AND instr(sql,'CHECK((manual_approval_id IS NOT NULL) <> (envelope_id IS NOT NULL))')>0)
			AND EXISTS(SELECT 1 FROM pragma_table_info('goals') WHERE name='reconcile_event_revision' AND type='INTEGER' AND "notnull"=0)
			AND EXISTS(SELECT 1 FROM pragma_table_info('routines') WHERE name='contract_version' AND type='INTEGER' AND "notnull"=1 AND dflt_value='1')
			AND (SELECT count(*) FROM pragma_table_info('campaign_budgets') WHERE name IN
			 ('unknown_tools','unknown_attempts','max_ext_dispatches','max_ext_wall_ms','ext_dispatches','ext_wall_ms','unknown_ext_ms','unknown_ext_dispatches')
			 AND type='INTEGER' AND "notnull"=1 AND dflt_value='0')=8
			AND EXISTS(SELECT 1 FROM pragma_table_info('routine_usage') WHERE name='unknown_tools' AND type='INTEGER' AND "notnull"=1 AND dflt_value='0')
			AND (SELECT count(*) FROM pragma_table_info('bot_dispatch_reservations') WHERE name IN
			 ('usage_known','effect_confirmed') AND type='INTEGER' AND "notnull"=1 AND dflt_value='1')=2
			AND EXISTS(SELECT 1 FROM pragma_table_info('bot_dispatch_reservations') WHERE name='reconciled_from_result_id' AND type='TEXT' AND "notnull"=0)
			AND (SELECT count(*) FROM pragma_table_info('bot_dispatch_reservations') WHERE name IN
			 ('provisional_ms','overrun_ms','unknown_attempts','max_ext_dispatches','max_ext_ms','ext_dispatches','unknown_ext_dispatches','ext_wall_ms','unknown_ext_ms')
			 AND type='INTEGER' AND "notnull"=1 AND dflt_value='0')=9
			AND (SELECT count(*) FROM pragma_table_info('dispatch_tickets') WHERE name IN
			 ('contract_rev','effect_unconfirmed','executor_unconfirmed') AND type='INTEGER' AND "notnull"=1 AND dflt_value='0')=3
			AND EXISTS(SELECT 1 FROM pragma_table_info('dispatch_tickets') WHERE name='effect_resolution' AND type='TEXT' AND "notnull"=0 AND dflt_value IS NULL)
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='dispatch_tickets'
			 AND instr(sql,'CHECK(executor_unconfirmed IN (0,1) AND (executor_unconfirmed=0 OR (session_id IS NOT NULL AND effect_unconfirmed=1)))')>0
			 AND instr(sql,'CHECK(effect_unconfirmed IN (0,1))')>0
			 AND instr(sql,'CHECK(effect_resolution IS NULL OR
 (json_valid(effect_resolution) AND json_type(effect_resolution)=''object'' AND length(CAST(effect_resolution AS BLOB))<=2048))')>0)`,
			set.up[delegationVersion-1].sql, set.up[46-1].sql, version).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return fmt.Errorf("%w at version %d: expected delegation, accounting and Target holds (0053)", ErrSchemaMismatch, version)
		}
	}
	if version >= batchesVersion {
		err := q.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM sqlite_schema WHERE type IN ('index','trigger') AND name IN (
			 'idx_dispatch_goal_slot','idx_dispatch_owner','idx_dispatch_batch','idx_dispatch_notice','idx_merge_notice',
			 'dispatch_notice','merge_notice','batch_aborted','dispatch_epoch_stop','dispatch_goal_stop',
			 'dispatch_authority_stop','dispatch_binding_stop','target_paths_private','target_paths_clear')
			 AND instr(?1,char(10)||sql||';')>0)=14
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='goals' AND instr(sql,'authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0)')>0)
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='goal_episodes' AND instr(sql,'result_seq INTEGER NOT NULL DEFAULT 0 CHECK(result_seq>=0)')>0
			 AND instr(sql,'consumed_seq INTEGER NOT NULL DEFAULT 0 CHECK(consumed_seq>=0)')>0)
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='goal_attempts' AND instr(sql,'observed_seq INTEGER NOT NULL DEFAULT 0 CHECK(observed_seq>=0)')>0
			 AND instr(sql,'delivered_seq INTEGER NOT NULL DEFAULT 0 CHECK(delivered_seq>=0)')>0)
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='bot_dispatches' AND instr(sql,'batch_id TEXT NOT NULL DEFAULT ''''')>0
			 AND instr(sql,'batch_size INTEGER NOT NULL DEFAULT 1 CHECK(batch_size BETWEEN 1 AND 8)')>0
			 AND instr(sql,'slot_no INTEGER NOT NULL DEFAULT 1 CHECK(slot_no BETWEEN 1 AND 8)')>0
			 AND instr(sql,'result_seq INTEGER CHECK(result_seq>0)')>0)
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='bot_dispatch_merges' AND instr(sql,'result_seq INTEGER CHECK(result_seq>0)')>0
			 AND instr(sql,'ordinal INTEGER NOT NULL DEFAULT 1 CHECK(ordinal BETWEEN 1 AND 8)')>0)
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='bot_dispatch_waits' AND instr(sql,'authority_epoch INTEGER NOT NULL DEFAULT 1 CHECK(authority_epoch>0)')>0)
			AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='dispatch_tickets' AND instr(sql,'write_paths TEXT CHECK(write_paths IS NULL OR (json_valid(write_paths) AND json_type(write_paths)=''array''))')>0)`, set.up[batchesVersion-1].sql).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return fmt.Errorf("%w at version %d: expected dispatch batch fences and result cursors (0054)", ErrSchemaMismatch, version)
		}
	}
	if version >= rosterVersion {
		err := q.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM sqlite_schema WHERE name IN ('bot_roster_seats','idx_roster_seat_bot','idx_roster_seat_binding','idx_dispatch_seat_live','idx_worker_messages_facts','delegation_seat_archive_guard','seat_authority_stop','seat_binding_stop','seat_private_stop','artifacts') AND instr(char(10)||?1,char(10)||sql||';')>0)=10
 AND EXISTS(SELECT 1 FROM pragma_index_list('bot_dispatches') WHERE name='idx_dispatch_seat_live' AND "unique"=1 AND partial=1)
 AND EXISTS(SELECT 1 FROM pragma_foreign_key_list('bot_dispatches') WHERE "from"='seat_id' AND "table"='bot_roster_seats')
 AND EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name='first_review_verdict_seq')
 AND EXISTS(SELECT 1 FROM pragma_table_info('session_messages') WHERE name='tool_image_digests')
 AND EXISTS(SELECT 1 FROM pragma_table_info('dispatch_tickets') WHERE name='cognition_mode' AND dflt_value='''disabled''')
 AND (SELECT count(*) FROM pragma_table_info('worker_messages') WHERE name IN ('msg_kind','anchor_path','anchor_rev'))=3`, set.up[rosterVersion-1].sql).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return fmt.Errorf("%w at version %d: roster, review or vision schema (0055)", ErrSchemaMismatch, version)
		}
	}
	return nil
}

// The rebuilt table, index and WAL coexist with the original bytes. A
// preflight is not a reservation: SQLite still rolls back a later ENOSPC.
func artifactCopySpace(ctx context.Context, c *sql.Conn, dir string) error {
	var n uint64
	if err := c.QueryRowContext(ctx, `SELECT coalesce(sum(length(data)+length(CAST(session_id AS BLOB))*2+512),0) FROM artifacts`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	free, err := migrationSpace(dir)
	if err != nil {
		return err
	}
	if free/2 < n {
		return errors.New("insufficient space for transactional artifact copy")
	}
	return nil
}

// readOnlySource opens a database for a check that must not change it: read-only when a WAL exists,
// which a read-only connection leaves in place, and read-write otherwise, which with no frames writes
// nothing (checkVersion).
func readOnlySource(path string) string {
	if _, err := os.Stat(path + "-wal"); errors.Is(err, fs.ErrNotExist) {
		return dsn(path)
	}
	return fmt.Sprintf("%s?mode=ro&_busy_timeout=%d", SQLiteFileURI(path), busyTimeoutMS)
}

// refuseLiveFences returns ErrLiveFences when the database at version v holds a fence that is not
// cleaned. It reads through the same no-write connection as checkVersion.
func refuseLiveFences(ctx context.Context, path string, v int) error {
	db, err := sql.Open("sqlite3", readOnlySource(path))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM source_fences WHERE state <> 'cleaned'`).Scan(&n); err != nil {
		return fmt.Errorf("read source fences: %w", err)
	}
	if n > 0 {
		return fmt.Errorf("%w: %d fences are active or awaiting cleanup; database stays at version %d", ErrLiveFences, n, v)
	}
	return nil
}

// refuseActiveReceipts runs before the backup, under the exclusive schema lock. Only
// workspace schemas from 0052 onward can contain an unresolved checkout.
func refuseActiveReceipts(ctx context.Context, path string, v int) error {
	db, err := sql.Open("sqlite3", readOnlySource(path))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var n int
	query := `SELECT count(*) FROM host_command_receipts WHERE phase IN ('reserved', 'admitted') OR disposition IN ('outcome_unknown','cleanup_pending')`
	if v >= publicationVersion {
		query += ` OR apply_state IN ('issuing','partial','outcome_unknown')`
	}
	if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return fmt.Errorf("read host command receipts: %w", err)
	}
	if n > 0 {
		return fmt.Errorf("%w: %d active or unresolved receipts remain; database stays at version %d", ErrActiveCommandReceipts, n, v)
	}
	return nil
}

// keep_53 guards the columns being dropped. It cannot by itself guarantee
// that 0052 can still interpret the facts in the columns it keeps: its usage
// view omits unknown balances, and its V2 contracts only support native jobs.
// Run this check under the same BEGIN IMMEDIATE as the literal DOWN body.
func refuseDelegationHistory(ctx context.Context, conn *sql.Conn) error {
	var reason string
	err := conn.QueryRowContext(ctx, `SELECT CASE
	 WHEN EXISTS(SELECT 1 FROM campaign_budgets WHERE unknown_requests<>0 OR unknown_ms<>0)
	   OR EXISTS(SELECT 1 FROM routine_usage WHERE unknown_requests<>0 OR unknown_ms<>0)
	   OR EXISTS(SELECT 1 FROM bot_dispatch_reservations WHERE unknown_requests<>0 OR unknown_tools<>0 OR unknown_ms<>0)
	   OR EXISTS(SELECT 1 FROM campaign_ledger WHERE state='unknown') THEN 'unresolved usage'
	 WHEN EXISTS(SELECT 1 FROM dispatch_tickets WHERE spec_version=2 AND harness='omp')
	   OR EXISTS(SELECT 1 FROM bot_work_orders WHERE spec_version=2 AND json_extract(spec,'$.harness')='omp') THEN 'external V2 contract'
	 WHEN EXISTS(SELECT 1 FROM notification_events e JOIN notification_deliveries d USING(event_id)
	   WHERE e.event_type='goal.reconciliation_required' AND d.state IN ('queued','retry_wait','delivering','delivery_unknown')) THEN 'pending reconciliation notification'
	 WHEN EXISTS(SELECT 1 FROM host_command_receipts WHERE method IN
	   ('goal.budget.updateV2','bot.delegation.prepare','bot.delegation.authorize','bot.delegation.revoke')) THEN 'delegation command receipt'
	 ELSE '' END`).Scan(&reason)
	if err != nil {
		return err
	}
	if reason != "" {
		return fmt.Errorf("0052 cannot preserve %s", reason)
	}
	return nil
}

// useWAL puts the database in WAL mode, as core always has. It writes the header only when the file
// is not WAL yet.
func useWAL(ctx context.Context, q querier) error {
	var mode string
	return q.QueryRowContext(ctx, `PRAGMA journal_mode = WAL`).Scan(&mode)
}

// rollback aborts the current transaction under a short background-derived context: ctx may already
// be cancelled, which must not stop the ROLLBACK.
func rollback(conn *sql.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = conn.ExecContext(ctx, `ROLLBACK`)
}

// testHookAfterCommit, when non-nil, runs after a migration transaction committed and before the
// next step. Tests use it to stop a helper process mid-upgrade.
var testHookAfterCommit func(version int)

// upgradeLocked migrates the database at path to the latest version. The caller holds db.lock
// exclusively. It re-reads user_version, so a migration another process committed while this one
// waited for the lock is seen and skipped. It returns the version it started from and the version
// reached; after an error the second value is the last version that committed.
//
// A database that is already current is only touched when checkpoint.pending says an earlier run
// stopped before the rebuild that removes stripped reasoning from free space (see scrubKind).
func upgradeLocked(ctx context.Context, path, stateDir string, set *Set, hooks ...StepHook) (from, to int, err error) {
	// Before the journal mode, the backup or any write: a newer or a Node database is refused untouched.
	v, err := checkVersion(ctx, path, set)
	if err != nil {
		return v, v, err
	}
	pending, err := readMarker(stateDir)
	if err != nil {
		return v, v, err
	}
	if v == set.Latest() && pending != markerVacuum {
		return v, v, nil
	}
	if v == 0 && pending == markerNone && allFreshSafe(hooks) && testHookAfterCommit == nil && set != nil && set == embeddedPtr.Load() {
		_, dbErr := os.Stat(path)
		_, walErr := os.Stat(path + "-wal")
		if errors.Is(dbErr, fs.ErrNotExist) && errors.Is(walErr, fs.ErrNotExist) {
			if err := ctx.Err(); err != nil {
				return 0, 0, err
			}
			// If TMPDIR template creation fails transiently, fall through to step-by-step
			// migration directly inside stateDir rather than failing a healthy workspace.
			if data, err := embeddedFreshTemplate(set); err == nil {
				if err := installFreshTemplate(ctx, path, stateDir, set, data, hooks); err != nil {
					return 0, 0, err
				}
				return 0, set.Latest(), nil
			}
		}
	}
	db, err := openDB(path)
	if err != nil {
		return v, v, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return v, v, err
	}
	defer conn.Close()
	if v == set.Latest() {
		return v, v, finishScrub(ctx, conn, stateDir, pending)
	}
	if err := useWAL(ctx, conn); err != nil {
		return v, v, err
	}
	// Zero the bytes of the rows 0001 rewrites (stored provider reasoning) instead of leaving them in
	// free space.
	if _, err := conn.ExecContext(ctx, `PRAGMA secure_delete = ON`); err != nil {
		return v, v, err
	}
	if err := backup(ctx, conn, stateDir, v); err != nil {
		return v, v, err
	}
	kind, err := scrubKind(ctx, conn, pending)
	if err != nil {
		return v, v, err
	}
	// The main file or WAL may hold stripped bytes until the work after the last transaction
	// completes; the marker makes every later Open retry it.
	if err := createMarker(stateDir, kind); err != nil {
		return v, v, err
	}
	cur := v
	defer func() {
		if err != nil {
			finishAfterFailure(conn, stateDir, kind)
		}
	}()
	for _, m := range set.up[v:] {
		if m.version == rosterVersion && m.name == "0055_roster_and_review.sql" {
			if err := artifactCopySpace(ctx, conn, stateDir); err != nil {
				return v, cur, err
			}
		}
		if err := runStep(ctx, conn, m.sql, m.name, m.version, hooks); err != nil {
			return v, cur, err
		}
		cur = m.version
		if testHookAfterCommit != nil {
			testHookAfterCommit(cur)
		}
	}
	if err := finishScrub(ctx, conn, stateDir, kind); err != nil {
		return v, cur, err
	}
	return v, cur, nil
}

// scrubKind decides what must happen after the last transaction. Stripping reasoning with UPDATE and
// secure_delete zeroes the rewritten cells, but page splits in the legacy file can have left older
// copies of those rows in unallocated space of pages the UPDATE never touches (a table's root page
// after it split keeps the bytes of its former leaf content). Only a rebuild of the file removes
// those, so a database that holds reasoning is vacuumed once it is stripped. A marker left by an
// earlier run that stopped before the rebuild keeps that duty even when no reasoning is left.
func scrubKind(ctx context.Context, conn *sql.Conn, pending markerKind) (markerKind, error) {
	if pending == markerVacuum {
		return markerVacuum, nil
	}
	var tables int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='session_messages'`).Scan(&tables); err != nil || tables == 0 {
		return markerCheckpoint, err
	}
	var found int
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_messages WHERE `+reasoningPredicate+`)`).Scan(&found); err != nil {
		return markerCheckpoint, err
	}
	if found == 1 {
		return markerVacuum, nil
	}
	return markerCheckpoint, nil
}

// finishScrub completes a schema change: rebuild the file when the marker says stripped bytes may
// sit in free space, then truncate the WAL. The marker is removed only when the checkpoint is
// complete; after the rebuild it is downgraded to a plain checkpoint marker so that a blocked
// checkpoint is retried without rebuilding again.
func finishScrub(ctx context.Context, conn *sql.Conn, stateDir string, kind markerKind) error {
	if kind == markerVacuum {
		if _, err := conn.ExecContext(ctx, `PRAGMA secure_delete = ON`); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `VACUUM`); err != nil {
			return fmt.Errorf("rebuild database after removing reasoning: %w", err)
		}
		if err := createMarker(stateDir, markerCheckpoint); err != nil {
			return err
		}
	}
	_, err := checkpointAndClearMarker(ctx, conn, stateDir)
	return err
}

// StepHook runs inside the transaction of the migration that reaches Version, after its body and
// before user_version is set, so whatever it writes commits with that version or not at all. An error
// rolls the step back. It runs only when that migration runs.
//
// When AllowOnFreshTemplate is true, the hook declares that its writes target schema objects
// present in the latest embedded schema and may run atomically against the pre-migrated fresh
// database template before it is renamed into place.
type StepHook struct {
	Version              int
	AllowOnFreshTemplate bool
	Run                  func(ctx context.Context, conn *sql.Conn) error
}

// runStep executes one migration body, the hooks of its version, and sets user_version in a single
// transaction.
func runStep(ctx context.Context, conn *sql.Conn, body, name string, version int, hooks []StepHook) error {
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, body); err != nil {
		rollback(conn)
		return fmt.Errorf("migration %s: %w", name, err)
	}
	for _, hook := range hooks {
		if hook.Version != version {
			continue
		}
		if err := hook.Run(ctx, conn); err != nil {
			rollback(conn)
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		rollback(conn)
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		rollback(conn)
		return err
	}
	return nil
}

// finishAfterFailure completes the scrub after an error. A failed run can still have committed
// earlier versions whose rewritten rows are not yet rebuilt or checkpointed. Best effort: the
// original error is returned and the marker stays when the work cannot finish (a reader blocks the
// checkpoint, or the bounded wait ran out); the next Open under the exclusive lock retries it.
func finishAfterFailure(conn *sql.Conn, stateDir string, kind markerKind) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = finishScrub(ctx, conn, stateDir, kind)
}

// Downgrade undoes every migration newer than `to` with the down files, newest first, in one
// transaction, after the same exclusive db.lock and backup as an upgrade. It returns the version the
// database had and the one it has now. `to` equal to the current version changes nothing. A version
// without a down file cannot be undone: the request is refused before the backup, with the database
// untouched. A database newer than this binary is refused with ErrSchemaTooNew. A downgrade below the
// version that holds source fences is refused with ErrLiveFences while a fence is not cleaned: it would
// drop a committed revocation or an unfinished privacy cleanup (DATA §7), so it is refused the same way.
func Downgrade(ctx context.Context, stateDir string, set *Set, to int) (from, now int, err error) {
	path := filepath.Join(stateDir, dbFile)
	if err := statExisting(path); err != nil {
		return 0, 0, err
	}
	lock, err := lockExclusive(ctx, stateDir)
	if err != nil {
		return 0, 0, err
	}
	defer lock.Release()

	// Validate the request before the read-write pool opens (checkVersion): a refused or no-op
	// downgrade leaves the main file and the WAL byte-identical.
	v, err := checkVersion(ctx, path, set)
	if err != nil {
		return v, v, err
	}
	switch {
	case to < 0 || to > v:
		return v, v, fmt.Errorf("cannot downgrade to version %d: database is at version %d", to, v)
	case to == v:
		return v, v, nil
	}
	for i := v; i > to; i-- {
		if _, ok := set.down[i]; !ok {
			return v, v, fmt.Errorf("%w for version %04d (%s): database stays at version %d", ErrNoDownMigration, i, set.up[i-1].name, v)
		}
	}
	if v >= fencesVersion && to < fencesVersion {
		// Under the exclusive lock no Engine can add a fence between this read and the down migration.
		if err := refuseLiveFences(ctx, path, v); err != nil {
			return v, v, err
		}
	}
	if (v >= receiptsVersion && to < receiptsVersion) || (v >= publicationVersion && to < publicationVersion) {
		if err := refuseActiveReceipts(ctx, path, v); err != nil {
			return v, v, err
		}
	}
	kind, err := readMarker(stateDir)
	if err != nil {
		return v, v, err
	}

	db, err := openDB(path)
	if err != nil {
		return v, v, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return v, v, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA secure_delete = ON`); err != nil {
		return v, v, err
	}
	if err := backup(ctx, conn, stateDir, v); err != nil {
		return v, v, err
	}
	if kind == markerNone {
		kind = markerCheckpoint
	}
	if err := createMarker(stateDir, kind); err != nil {
		return v, v, err
	}
	defer func() {
		if err != nil {
			finishAfterFailure(conn, stateDir, kind)
		}
	}()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return v, v, err
	}
	for i := v; i > to; i-- {
		if i == rosterVersion && set.up[i-1].name == "0055_roster_and_review.sql" {
			if err := artifactCopySpace(ctx, conn, stateDir); err != nil {
				rollback(conn)
				return v, v, err
			}
		}
		if i == delegationVersion && set.up[i-1].name == "0053_delegation_accounting.sql" {
			if err := refuseDelegationHistory(ctx, conn); err != nil {
				rollback(conn)
				return v, v, fmt.Errorf("down migration %s: %w", set.down[i].name, err)
			}
		}
		if _, err := conn.ExecContext(ctx, set.down[i].sql); err != nil {
			rollback(conn)
			return v, v, fmt.Errorf("down migration %s: %w", set.down[i].name, err)
		}
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, to)); err != nil {
		rollback(conn)
		return v, v, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		rollback(conn)
		return v, v, err
	}
	if err := finishScrub(ctx, conn, stateDir, kind); err != nil {
		return v, to, err
	}
	return v, to, nil
}

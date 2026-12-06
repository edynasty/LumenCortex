package corpus

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"

	_ "github.com/mattn/go-sqlite3"
)

// LoadDB reads every non-maintenance session of one LumenCortex workspace database, read-only and
// immutable so the evidence file is never written (no WAL, no journal). immutable=1 also means the
// write-ahead log is not read, so a database with a non-empty -wal is refused: its committed
// transactions would be silently missing. Read a frozen, checkpointed copy instead
// (13-experiment-methodology §3); never open the evidence file read-write to checkpoint it.
func LoadDB(path string) ([]*Session, error) {
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > 0 {
		return nil, fmt.Errorf("%s: write-ahead log of %d bytes is not read under immutable=1; load a checkpointed copy", path, fi.Size())
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() + "?mode=ro&immutable=1"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`
SELECT s.id, s.created_at, s.updated_at, s.status, s.goal, substr(COALESCE(s.final, ''), 1, ?),
       COALESCE(json_extract(t.json, '$.brief'), ''),
       COALESCE(json_extract(t.json, '$.resolution.state'), ''),
       COALESCE(json_extract(t.json, '$.notes'), ''),
       CASE WHEN json_valid(s.metadata_json) THEN COALESCE(json_extract(s.metadata_json, '$.purpose'), '') ELSE '' END,
       COALESCE(json_array_length(t.json, '$.claims'), 0),
       CASE WHEN json_extract(t.json, '$.verification') IS NULL THEN 0 ELSE 1 END,
       COALESCE(json_array_length(t.json, '$.workUnits.order'), 0)
FROM sessions s
LEFT JOIN task_states t ON t.session_id = s.id
     AND t.version = (SELECT MAX(version) FROM task_states WHERE session_id = s.id)
ORDER BY s.id`, threadctx.MaxFinalBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []*Session
	for rows.Next() {
		s := Session{Harness: HarnessLC}
		var created, updated, notes, purpose string
		if err := rows.Scan(&s.ID, &created, &updated, &s.Thread.Status, &s.Thread.Goal, &s.Thread.Final, &s.Thread.Brief, &s.Thread.Resolution, &notes, &purpose,
			&s.Beliefs.Claims, &s.Beliefs.Verification, &s.Beliefs.WorkUnits); err != nil {
			rows.Close()
			return nil, err
		}
		if purpose == "maintenance" {
			continue
		}
		s.Thread.ID = s.ID
		s.Created, _ = time.Parse(time.RFC3339Nano, created)
		s.Thread.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		if notes != "" {
			var ns []taskstate.Note
			if json.Unmarshal([]byte(notes), &ns) == nil {
				s.Thread.Notes = ns
			}
		}
		s.Source = path
		out = append(out, &s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	tables, err := tableRows(db)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, s := range out {
		s.DBRows = tables
		mrows, err := db.Query(`SELECT seq, role, json FROM session_messages WHERE session_id = ? ORDER BY seq`, s.ID)
		if err != nil {
			return nil, err
		}
		var rs []sessionlog.Row
		for mrows.Next() {
			var r sessionlog.Row
			if err := mrows.Scan(&r.Seq, &r.Role, &r.JSON); err != nil {
				mrows.Close()
				return nil, err
			}
			rs = append(rs, r)
		}
		mrows.Close()
		if err := mrows.Err(); err != nil {
			return nil, err
		}
		s.Msgs, s.Seqs, _ = sessionlog.DecodeRows(rs)
		if s.Calls, err = callOutcomes(db, s.ID); err != nil {
			return nil, err
		}
		s.Finish()
	}
	return out, nil
}

// tableRows counts the rows of each of BeliefTables the database has.
func tableRows(db *sql.DB) (map[string]int, error) {
	out := make(map[string]int, len(BeliefTables))
	for _, t := range BeliefTables {
		var exists int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, t).Scan(&exists); err != nil {
			return nil, err
		}
		if exists == 0 {
			out[t] = 0
			continue
		}
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + t).Scan(&n); err != nil { // t is from the fixed list above
			return nil, err
		}
		out[t] = n
	}
	return out, nil
}

// callOutcomes reads the journal's tool.end events of one session: ok and denied as the runtime
// recorded them, independent of the result text the model saw.
func callOutcomes(db *sql.DB, sessionID string) (map[string]CallOutcome, error) {
	rows, err := db.Query(`SELECT at, payload_json FROM journal WHERE event = 'tool.end' AND json_extract(payload_json, '$.sessionId') = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]CallOutcome{}
	for rows.Next() {
		var at, payload string
		if err := rows.Scan(&at, &payload); err != nil {
			return nil, err
		}
		var p struct {
			Data struct {
				ToolCallID string `json:"toolCallId"`
				OK         bool   `json:"ok"`
				Denied     bool   `json:"denied"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(payload), &p) != nil || p.Data.ToolCallID == "" {
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, at)
		out[p.Data.ToolCallID] = CallOutcome{Known: true, OK: p.Data.OK, Denied: p.Data.Denied, At: t}
	}
	return out, rows.Err()
}

// trialResult finds the TB2 trial result.json above a workspace database (the trial directory holds
// agent/state/... and result.json), stopping at root. A result.json without a task name, such as the
// agent's own agent/result.json, is passed over.
func trialResult(dbPath, root string) (task string, reward *float64) {
	root = filepath.Clean(root)
	for dir := filepath.Dir(dbPath); strings.HasPrefix(dir, root) && dir != root; dir = filepath.Dir(dir) {
		raw, err := os.ReadFile(filepath.Join(dir, "result.json"))
		if err != nil {
			continue
		}
		var r struct {
			TaskName       string `json:"task_name"`
			VerifierResult *struct {
				Rewards map[string]float64 `json:"rewards"`
			} `json:"verifier_result"`
		}
		if json.Unmarshal(raw, &r) != nil || r.TaskName == "" {
			continue
		}
		if r.VerifierResult != nil {
			if v, ok := r.VerifierResult.Rewards["reward"]; ok {
				reward = &v
			}
		}
		return r.TaskName, reward
	}
	return "", nil
}

// LoadDBList reads every database named in list (paths relative to root) once: identical files by
// content hash, repeated sessions by id. It returns the sources as content hashes, never paths with
// user data. A TB2 trial's task name and verifier reward are attached when its result.json exists.
func LoadDBList(list, root string) ([]*Session, []string, error) {
	var out []*Session
	var sources []string
	err := EachDB(list, root, func(sum string, ss []*Session) error {
		out = append(out, ss...)
		sources = append(sources, sum)
		return nil
	})
	sort.Strings(sources)
	return out, sources, err
}

// EachDB is LoadDBList one database at a time, in list order: fn receives the database's content hash
// and its sessions not already seen in an earlier database.
func EachDB(list, root string, fn func(sum string, ss []*Session) error) error {
	raw, err := os.ReadFile(list)
	if err != nil {
		return err
	}
	seenFile := map[string]bool{}
	seenID := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		path := filepath.Join(root, line)
		sum, err := fileSHA(path)
		if err != nil {
			return err
		}
		if seenFile[sum] {
			continue
		}
		seenFile[sum] = true
		ss, err := LoadDB(path)
		if err != nil {
			return err
		}
		task, reward := trialResult(path, root)
		var fresh []*Session
		for _, s := range ss {
			if !seenID[s.ID] {
				seenID[s.ID] = true
				s.Task, s.Reward = task, reward
				fresh = append(fresh, s)
			}
		}
		if err := fn(sum, fresh); err != nil {
			return err
		}
	}
	return nil
}

func fileSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

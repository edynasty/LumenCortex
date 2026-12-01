package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"

	_ "github.com/mattn/go-sqlite3"
)

// Session is one corpus thread: what the current recall sees (Thread) and the visible transcript a
// raw-log retriever sees (Msgs).
type Session struct {
	ID     string
	Source string // the database file or "synthetic"
	Thread threadctx.Thread
	Msgs   []protocol.Message
	Seqs   []int64
	// Summary is every field current recall ranks, joined (goal, brief, note texts and cited paths,
	// resolution state, final answer cut as recall cuts it).
	Summary string
	// Raw is the whole visible transcript, as sessionlog message units render it.
	Raw string
	// TaskKey groups sessions of the same task (the goal text).
	TaskKey string
}

func (s *Session) finish() {
	var parts []string
	parts = append(parts, s.Thread.Goal, s.Thread.Brief)
	for _, n := range s.Thread.Notes {
		parts = append(parts, n.Text)
		for _, c := range n.Sources() {
			parts = append(parts, c.Path)
		}
	}
	parts = append(parts, s.Thread.Resolution, s.Thread.Final)
	s.Summary = strings.Join(parts, "\n")
	var raw []string
	for _, u := range sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage) {
		raw = append(raw, u.Text)
	}
	s.Raw = strings.Join(raw, "\n")
	s.TaskKey = norm(s.Thread.Goal)
}

// norm lower-cases and collapses white space: the form gold labels are computed in.
func norm(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// LoadDB reads every non-maintenance session of one LumenCortex workspace database, read-only and
// immutable so the evidence file is never written (no WAL, no journal).
func LoadDB(path string) ([]*Session, error) {
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() + "?mode=ro&immutable=1"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`
SELECT s.id, s.updated_at, s.status, s.goal, substr(COALESCE(s.final, ''), 1, ?),
       COALESCE(json_extract(t.json, '$.brief'), ''),
       COALESCE(json_extract(t.json, '$.resolution.state'), ''),
       COALESCE(json_extract(t.json, '$.notes'), ''),
       CASE WHEN json_valid(s.metadata_json) THEN COALESCE(json_extract(s.metadata_json, '$.purpose'), '') ELSE '' END
FROM sessions s
LEFT JOIN task_states t ON t.session_id = s.id
     AND t.version = (SELECT MAX(version) FROM task_states WHERE session_id = s.id)
ORDER BY s.id`, threadctx.MaxFinalBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []*Session
	for rows.Next() {
		var s Session
		var updated, notes, purpose string
		if err := rows.Scan(&s.ID, &updated, &s.Thread.Status, &s.Thread.Goal, &s.Thread.Final, &s.Thread.Brief, &s.Thread.Resolution, &notes, &purpose); err != nil {
			rows.Close()
			return nil, err
		}
		if purpose == "maintenance" {
			continue
		}
		s.Thread.ID = s.ID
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
	for _, s := range out {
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
		s.Msgs, s.Seqs, _ = sessionlog.DecodeRows(rs)
		s.finish()
	}
	return out, nil
}

// Corpus is a set of sessions with unique ids.
type Corpus struct {
	Sessions []*Session
	ByID     map[string]*Session
}

func newCorpus(ss []*Session) (*Corpus, error) {
	c := &Corpus{ByID: map[string]*Session{}}
	sort.Slice(ss, func(a, b int) bool { return ss[a].ID < ss[b].ID })
	for _, s := range ss {
		if _, dup := c.ByID[s.ID]; dup {
			return nil, fmt.Errorf("duplicate session id %s (%s)", s.ID, s.Source)
		}
		c.ByID[s.ID] = s
		c.Sessions = append(c.Sessions, s)
	}
	return c, nil
}

// Threads are the recall candidates, as runtime.rankThreads builds them.
func (c *Corpus) Threads() []threadctx.Thread {
	out := make([]threadctx.Thread, len(c.Sessions))
	for i, s := range c.Sessions {
		out[i] = s.Thread
	}
	return out
}

// Units cuts every session at granularity g.
func (c *Corpus) Units(g sessionlog.Granularity) []sessionlog.Unit {
	var out []sessionlog.Unit
	for _, s := range c.Sessions {
		out = append(out, sessionlog.Extract(s.ID, s.Msgs, s.Seqs, g)...)
	}
	return out
}

// Now is a fixed clock one day after the newest session, so recall's recency factor is deterministic.
func (c *Corpus) Now() time.Time {
	var newest time.Time
	for _, s := range c.Sessions {
		if s.Thread.UpdatedAt.After(newest) {
			newest = s.Thread.UpdatedAt
		}
	}
	return newest.Add(24 * time.Hour)
}

// Package corpus loads the visible history of agent sessions for offline cognitive experiments:
// LumenCortex workspace databases (read-only, immutable) and OMP session transcripts converted by
// Core's own importer. It never writes a source. Research code: nothing here is on a run path.
package corpus

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

// Harness names where a session came from.
const (
	HarnessLC        = "lc"
	HarnessOMP       = "omp"
	HarnessSynthetic = "synthetic"
)

// CallOutcome is what the runtime observed about one tool call, independent of the result text.
type CallOutcome struct {
	// Known is false when the source records no outcome for the call.
	Known  bool
	OK     bool
	Denied bool
	// At is when the call ended; zero when the source does not record it.
	At time.Time
}

// Session is one corpus thread: what the current recall sees (Thread) and the visible transcript a
// raw-log retriever or a behaviour monitor sees (Msgs).
type Session struct {
	ID      string
	Source  string // the database file, the OMP session file, or "synthetic"
	Harness string
	Thread  threadctx.Thread
	Msgs    []protocol.Message
	Seqs    []int64
	// Calls maps a tool call id to its observed outcome: LumenCortex journal tool.end events; for OMP
	// the importer's "[error]" marker on the result.
	Calls map[string]CallOutcome
	// Created is when the session started (LumenCortex created_at; OMP first entry or file time).
	Created time.Time
	// Task is the benchmark task name when the source records one (TB2 trial result.json).
	Task string
	// Reward is the benchmark verifier reward when the source records one.
	Reward *float64
	// Summary is every field current recall ranks, joined (goal, brief, note texts and cited paths,
	// resolution state, final answer cut as recall cuts it).
	Summary string
	// ProvenanceSources lists real authoritative source session IDs from which a derived or
	// episode-note session was produced (P6-ID10-01: prevents synthetic IDs from bypassing fences).
	ProvenanceSources []string
	// Raw is the whole visible transcript, as sessionlog message units render it.
	Raw string
	// TaskKey groups sessions of the same task (the goal text).
	TaskKey string
	// Beliefs is set for LumenCortex sessions only.
	Beliefs BeliefInputs
	// DBRows is shared by the sessions of one LumenCortex database: its belief and check table sizes.
	DBRows map[string]int
}

// BeliefInputs counts what a session's latest Task State holds besides notes, for EXP-005 measure 0:
// the inputs belief revision could work on.
type BeliefInputs struct {
	Claims       int `json:"claims"`
	Verification int `json:"verification"`
	WorkUnits    int `json:"workUnits"`
}

// BeliefTables are the tables EXP-005 measure 0 counts once per database; a table an older database
// lacks counts as empty.
var BeliefTables = []string{"eval_results", "check_approvals", "source_fences", "cognition_nodes", "cognition_edges",
	"cognition_candidates", "cognition_applications", "cognition_observations", "cognition_decisions", "cognition_proposals"}

// Finish derives Summary, Raw and TaskKey once Thread and Msgs are set.
func (s *Session) Finish() {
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
	s.TaskKey = Norm(s.Thread.Goal)
}

// Norm lower-cases and collapses white space: the form gold labels are computed in.
func Norm(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// FirstChars cuts s to at most max bytes without splitting a rune.
func FirstChars(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return strings.ToValidUTF8(s[:max], "")
}

// Corpus is a set of sessions with unique ids, ordered by id.
type Corpus struct {
	Sessions []*Session
	ByID     map[string]*Session
}

// New builds a corpus; a repeated session id is an error.
func New(ss []*Session) (*Corpus, error) {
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

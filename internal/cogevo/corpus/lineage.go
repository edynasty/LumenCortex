package corpus

import (
	"sort"
	"time"
)

// CallRef is what Lineage needs about one session: its id, start time and the ids of its tool calls.
type CallRef struct {
	Session string
	Created time.Time
	Calls   []string
}

// Refs returns the CallRef of every session: the ids of the tool calls its visible messages carry
// (assistant tool calls and tool results).
func Refs(ss []*Session) []CallRef {
	out := make([]CallRef, len(ss))
	for i, s := range ss {
		var ids []string
		for _, m := range s.Msgs {
			for _, c := range m.ToolCalls {
				ids = append(ids, c.ID)
			}
			if m.ToolCallID != "" {
				ids = append(ids, m.ToolCallID)
			}
		}
		out[i] = CallRef{Session: s.ID, Created: s.Created, Calls: ids}
	}
	return out
}

// Lineage says which tool calls of a corpus are copies of a call another session recorded, and which
// sessions share recorded history. A tool-call id names one call: a session that holds an id an
// earlier session already holds copied it (a forked subagent repeats its parent's calls, EXP-003 R3;
// an OMP session resumed or branched into a new file repeats every entry of its source, EXP-008 §9
// T1). Earlier is the replay's order, start time then id (attention.Replay). Sessions linked by a
// shared id form one lineage: what one of them recorded is part of the others' own past.
type Lineage struct {
	owner map[string]string // call id -> the earliest session holding it
	root  map[string]string // session id -> its lineage's earliest session
	size  map[string]int    // lineage root -> sessions in it
}

// NewLineage builds the lineage of the given sessions.
func NewLineage(refs []CallRef) *Lineage {
	order := append([]CallRef(nil), refs...)
	sort.SliceStable(order, func(a, b int) bool {
		if !order[a].Created.Equal(order[b].Created) {
			return order[a].Created.Before(order[b].Created)
		}
		return order[a].Session < order[b].Session
	})
	l := &Lineage{owner: map[string]string{}, root: map[string]string{}, size: map[string]int{}}
	parent := map[string]string{}
	var find func(string) string
	find = func(s string) string {
		for parent[s] != s {
			parent[s] = parent[parent[s]]
			s = parent[s]
		}
		return s
	}
	rank := map[string]int{}
	for i, r := range order {
		parent[r.Session] = r.Session
		rank[r.Session] = i
		for _, id := range r.Calls {
			if id == "" {
				continue
			}
			first, ok := l.owner[id]
			if !ok {
				l.owner[id] = r.Session
				continue
			}
			// Keep the earliest session as the root, so a lineage is named by where it began.
			a, b := find(first), find(r.Session)
			if a != b {
				if rank[a] > rank[b] {
					a, b = b, a
				}
				parent[b] = a
			}
		}
	}
	for _, r := range order {
		root := find(r.Session)
		l.root[r.Session] = root
		l.size[root]++
	}
	return l
}

// Copied reports whether call id in session was first recorded by another session.
func (l *Lineage) Copied(session, id string) bool {
	owner, ok := l.owner[id]
	return ok && id != "" && owner != session
}

// Owner returns the session that first recorded call id ("" when no session holds it).
func (l *Lineage) Owner(id string) string { return l.owner[id] }

// Related reports whether two sessions belong to one lineage (a session is related to itself).
func (l *Lineage) Related(a, b string) bool {
	ra, ok := l.root[a]
	return ok && ra == l.root[b]
}

// Root returns the earliest session of session's lineage ("" for an unknown session).
func (l *Lineage) Root(session string) string { return l.root[session] }

// Shared returns the number of lineages with more than one session and the sessions in them.
func (l *Lineage) Shared() (lineages, sessions int) {
	for _, n := range l.size {
		if n > 1 {
			lineages++
			sessions += n
		}
	}
	return lineages, sessions
}

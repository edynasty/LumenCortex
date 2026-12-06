package corpus

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"time"
)

// CallRef is what Lineage needs about one session: its id, start time and its tool calls.
type CallRef struct {
	Session string
	Created time.Time
	Calls   []CallKey
}

// CallKey is one tool call of a session: its id and its content key. A copy repeats both; two
// independent calls can share an id (EXP-008 §9 T3: scripted providers reuse fixed ids, and an
// upstream derives ids from the call's name and arguments), so the id alone does not name a call.
// Ran is set when the session's own source records running the call (a LumenCortex journal
// tool.end of that session): such a call is the session's own event even when an earlier session
// holds the same id and content, as two trials that start with the same probe call do.
type CallKey struct {
	ID, Key string
	Ran     bool
}

// Refs returns the CallRef of every session. A call's key is its id with a hash of the tool name,
// the arguments and the result text the session recorded for it, so a copied call (same id, same
// recorded call and result) shares the key and an independent call that reuses the id does not.
func Refs(ss []*Session) []CallRef {
	out := make([]CallRef, len(ss))
	for i, s := range ss {
		type rec struct{ name, args, result string }
		recs := map[string]*rec{}
		var ids []string
		get := func(id string) *rec {
			r := recs[id]
			if r == nil {
				r = &rec{}
				recs[id] = r
				ids = append(ids, id)
			}
			return r
		}
		for _, m := range s.Msgs {
			for _, c := range m.ToolCalls {
				if c.ID != "" {
					r := get(c.ID)
					r.name, r.args = c.Name, string(c.Arguments)
				}
			}
			if m.ToolCallID != "" {
				get(m.ToolCallID).result = m.Content
			}
		}
		calls := make([]CallKey, len(ids))
		for j, id := range ids {
			r := recs[id]
			h := sha256.Sum256([]byte(r.name + "\x00" + r.args + "\x00" + r.result))
			// An OMP outcome is read from the result text, so it says nothing about where the call ran.
			ran := s.Harness == HarnessLC && s.Calls[id].Known
			calls[j] = CallKey{ID: id, Key: id + "\x00" + hex.EncodeToString(h[:16]), Ran: ran}
		}
		out[i] = CallRef{Session: s.ID, Created: s.Created, Calls: calls}
	}
	return out
}

// Lineage says which tool calls of a corpus are copies of a call another session recorded, and which
// sessions share recorded history. A session that holds a call (id and content key) an earlier
// session already holds copied it (a forked subagent repeats its parent's calls, EXP-003 R3; an OMP
// session resumed or branched into a new file repeats every entry of its source, EXP-008 §9 T1).
// Earlier is the replay's order, start time then id (attention.Replay). Sessions linked by a shared
// call form one lineage: what one of them recorded is part of the others' own past.
type Lineage struct {
	owner      map[string]string            // call key -> the earliest session holding it
	key        map[string]map[string]string // session -> call id -> its key in that session
	root       map[string]string            // session id -> its lineage's earliest session
	size       map[string]int               // lineage root -> sessions in it
	ambiguous  map[string]map[string]bool   // session -> call id with >=2 independent Ran producers (CE-06)
	collisions int
}

// NewLineage builds the lineage of the given sessions (preserving legacy EXP-008 earliest-owner
// semantics while recording multi-producer ambiguity via Ambiguous). For privacy/provenance
// enforcement (CE-06), use NewStrictLineage which fails closed on ambiguous provenance.
func NewLineage(refs []CallRef) *Lineage {
	return newLineage(refs, false)
}

// NewStrictLineage builds a fail-closed lineage (CE-06): when >=2 independent earlier sessions
// executed the same call key (Ran == true), a later non-Ran session without a persisted parent
// edge is marked Ambiguous and NEVER silently attributed or unioned onto the first producer.
func NewStrictLineage(refs []CallRef) *Lineage {
	return newLineage(refs, true)
}

func newLineage(refs []CallRef, strictAmbiguity bool) *Lineage {
	order := append([]CallRef(nil), refs...)
	sort.SliceStable(order, func(a, b int) bool {
		if !order[a].Created.Equal(order[b].Created) {
			return order[a].Created.Before(order[b].Created)
		}
		return order[a].Session < order[b].Session
	})
	l := &Lineage{
		owner:     map[string]string{},
		key:       map[string]map[string]string{},
		root:      map[string]string{},
		size:      map[string]int{},
		ambiguous: map[string]map[string]bool{},
	}
	producers := map[string][]string{} // base key -> independent sessions that executed it (Ran == true)
	idOwner := map[string]string{}     // call id -> the earliest session holding it, under any key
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
		keys := l.key[r.Session]
		if keys == nil {
			keys = map[string]string{}
			l.key[r.Session] = keys
		}
		for _, c := range r.Calls {
			if c.ID == "" {
				continue
			}
			if _, seen := keys[c.ID]; seen {
				continue
			}
			baseKey := c.Key
			key := baseKey
			first, ok := l.owner[baseKey]
			if c.Ran {
				producers[baseKey] = append(producers[baseKey], r.Session)
			}
			if ok && first != r.Session && c.Ran {
				// The session ran this call itself: an independent call with a copy's content.
				key += "\x00ran:" + r.Session
				ok = false
			}
			if ok && !c.Ran && len(producers[baseKey]) > 1 {
				if l.ambiguous[r.Session] == nil {
					l.ambiguous[r.Session] = map[string]bool{}
				}
				l.ambiguous[r.Session][c.ID] = true
				if strictAmbiguity {
					keys[c.ID] = baseKey + "\x00ambiguous:" + r.Session
					l.owner[keys[c.ID]] = ""
					continue
				}
			}
			keys[c.ID] = key
			if !ok {
				l.owner[key] = r.Session
				if prev, held := idOwner[c.ID]; held && prev != r.Session {
					l.collisions++
				} else if !held {
					idOwner[c.ID] = r.Session
				}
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

// Ambiguous reports whether session's call id matched multiple independent Ran producers so its
// exact copy source cannot be inferred from content equality alone (CE-06).
func (l *Lineage) Ambiguous(session, id string) bool {
	return l.ambiguous[session][id]
}

// Copied reports whether session's call id was first recorded by another session: the same id with
// the same recorded call and result, in a call the session's source does not record running.
func (l *Lineage) Copied(session, id string) bool {
	owner := l.Owner(session, id)
	return owner != "" && owner != session
}

// Owner returns the session that first recorded session's call id ("" when session holds no such id).
func (l *Lineage) Owner(session, id string) string {
	key, ok := l.key[session][id]
	if !ok {
		return ""
	}
	return l.owner[key]
}

// Collisions returns the number of calls that share an id with an earlier session's call without
// being a copy of it (other content, or a call the session ran itself): independent calls that
// reuse an id, which an id-only rule would have taken for copies.
func (l *Lineage) Collisions() int { return l.collisions }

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

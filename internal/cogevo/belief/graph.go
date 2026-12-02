// Package belief is the research code of EXP-005
// (docs/cognitive-evolution/experiments/EXP-005-evidence-binding-and-propagation.md): support sets on
// derived items, a read-time recheck of them against the current world, an event-driven marker and a
// no-propagation arm to compare it with, a generator with an independent oracle, a binder that attaches a
// note to the earlier observations it rests on, and the triggers that would flag a note after it.
// Nothing here is on a run path.
package belief

import (
	"fmt"
	"slices"
)

// Kind is what a locator points at.
type Kind uint8

const (
	// File is a workspace file at a blob (Ref = path, Pin = blob).
	File Kind = iota + 1
	// Check is a check that passed at a fingerprint (Ref = check id, Pin = fingerprint).
	Check
	// Obs is an observation, a recorded tool result (Ref = session:seq). It stays true as a record
	// unless its source is revoked.
	Obs
	// Item is another derived item at a version (Ref = item id, Pin = version).
	Item
)

var kindNames = [...]string{File: "file", Check: "check", Obs: "obs", Item: "item"}

func (k Kind) String() string {
	if int(k) < len(kindNames) && kindNames[k] != "" {
		return kindNames[k]
	}
	return fmt.Sprintf("kind(%d)", k)
}

// Locator is one element of a support set.
type Locator struct {
	Kind     Kind
	Ref, Pin string
}

// Key names the source a locator points at, the unit a change event names.
func (l Locator) Key() string { return l.Kind.String() + ":" + l.Ref }

// Derived is an item whose applicability rests on its support set: a note, a claim, a lesson.
type Derived struct {
	ID, Version string
	Support     []Locator
}

// Status is an item's applicability. The order matters: combining takes the maximum, so a definite
// change (Stale) is reported even where another part of the support cannot be verified (Unknown).
type Status uint8

const (
	Applicable Status = iota
	Unknown
	Stale
)

var statusNames = [...]string{"applicable", "unknown", "stale"}

func (s Status) String() string { return statusNames[s] }

// FileState is what the reader can learn about a file now. Hashable is false when no blob can be
// computed (no Git, a file over the size bound); existence is known without one.
type FileState struct {
	Exists, Hashable bool
	Blob             string
}

// CheckState is a check's latest result; Known is false when it has none.
type CheckState struct {
	Known, Passed bool
	Fingerprint   string
}

// World is the current state a read checks support against.
type World interface {
	File(path string) FileState
	Check(id string) CheckState
	Revoked(key string) bool
	Version(id string) (string, bool)
}

// Graph is a set of derived items with unique ids, in insertion order.
type Graph struct {
	items map[string]*Derived
	order []string
}

// NewGraph builds a graph; a repeated id is an error.
func NewGraph(items []Derived) (*Graph, error) {
	g := &Graph{items: make(map[string]*Derived, len(items))}
	for i := range items {
		d := &items[i]
		if _, dup := g.items[d.ID]; dup {
			return nil, fmt.Errorf("duplicate item %q", d.ID)
		}
		g.items[d.ID] = d
		g.order = append(g.order, d.ID)
	}
	return g, nil
}

// IDs lists the items in insertion order.
func (g *Graph) IDs() []string { return slices.Clone(g.order) }

// Item returns an item by id.
func (g *Graph) Item(id string) (Derived, bool) {
	d, ok := g.items[id]
	if !ok {
		return Derived{}, false
	}
	return *d, true
}

// direct is a locator's own status. edge reports an item locator that holds (the target exists at the
// pinned version and is not revoked): its status is then its target's.
func direct(w World, l Locator) (s Status, edge bool) {
	switch l.Kind {
	case File:
		f := w.File(l.Ref)
		switch {
		case !f.Exists:
			return Stale, false
		case !f.Hashable:
			return Unknown, false
		case f.Blob != l.Pin:
			return Stale, false
		}
		return Applicable, false
	case Check:
		c := w.Check(l.Ref)
		switch {
		case !c.Known:
			return Unknown, false
		case !c.Passed || c.Fingerprint != l.Pin:
			return Stale, false
		}
		return Applicable, false
	case Obs:
		if w.Revoked(l.Key()) {
			return Stale, false
		}
		return Applicable, false
	case Item:
		if w.Revoked(l.Key()) {
			return Stale, false
		}
		if v, ok := w.Version(l.Ref); !ok || v != l.Pin {
			return Stale, false
		}
		return Applicable, true
	}
	return Unknown, false
}

// Recheck computes every item's status at read time from the current world (EXP-005 §3.1, arm
// "recheck"): an item is stale if it reaches, through holding item locators, an item with a directly
// stale locator; otherwise unknown if it reaches a directly unknown locator or an item on a cycle;
// otherwise applicable. It finds the strongly connected components of the edge graph (Tarjan) and
// combines statuses children first, so each locator is evaluated once. evals counts the evaluations.
func Recheck(g *Graph, w World) (out map[string]Status, evals int) {
	out = make(map[string]Status, len(g.order))
	index := map[string]int{}
	low := map[string]int{}
	onStack := map[string]bool{}
	own := map[string]Status{}
	edges := map[string][]string{}
	var stack []string
	var visit func(v string)
	visit = func(v string) {
		index[v], low[v] = len(index), len(index)
		stack = append(stack, v)
		onStack[v] = true
		s := Applicable
		for _, l := range g.items[v].Support {
			evals++
			ls, edge := direct(w, l)
			if edge && g.items[l.Ref] == nil {
				// The world knows the item but the graph does not hold it: there is nothing to rest on.
				ls, edge = Stale, false
			}
			if edge {
				edges[v] = append(edges[v], l.Ref)
			}
			s = max(s, ls)
		}
		own[v] = s
		for _, u := range edges[v] {
			if _, seen := index[u]; !seen {
				visit(u)
				low[v] = min(low[v], low[u])
			} else if onStack[u] {
				low[v] = min(low[v], index[u])
			}
		}
		if low[v] != index[v] {
			return
		}
		var comp []string
		for {
			u := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[u] = false
			comp = append(comp, u)
			if u == v {
				break
			}
		}
		inComp := make(map[string]bool, len(comp))
		for _, u := range comp {
			inComp[u] = true
		}
		s = Applicable
		cyclic := len(comp) > 1
		for _, u := range comp {
			s = max(s, own[u])
			for _, x := range edges[u] {
				if inComp[x] {
					cyclic = cyclic || x == u
					continue
				}
				s = max(s, out[x]) // x closed in an earlier component
			}
		}
		if cyclic {
			s = max(s, Unknown)
		}
		for _, u := range comp {
			out[u] = s
		}
	}
	for _, id := range g.order {
		if _, seen := index[id]; !seen {
			visit(id)
		}
	}
	return out, evals
}

// Direct is the no-propagation arm: each item's own locators only, holding item locators counted as
// applicable. It is what a note's cites give today.
func Direct(g *Graph, w World) map[string]Status {
	out := make(map[string]Status, len(g.order))
	for _, id := range g.order {
		s := Applicable
		for _, l := range g.items[id].Support {
			ls, _ := direct(w, l)
			s = max(s, ls)
		}
		out[id] = s
	}
	return out
}

// Marker is the event arm: it marks items stale by walking reverse edges from each change event and
// never clears a mark. It sees only what an event names; it has no unknown.
type Marker struct {
	g      *Graph
	byKey  map[string][]string // source key -> items whose support names it
	marked map[string]bool
	// Visits counts the items visited while applying events.
	Visits int
}

// NewMarker indexes the graph's locators by source key.
func NewMarker(g *Graph) *Marker {
	m := &Marker{g: g, byKey: map[string][]string{}, marked: map[string]bool{}}
	for _, id := range g.order {
		for _, l := range g.items[id].Support {
			k := l.Key()
			if ids := m.byKey[k]; len(ids) == 0 || ids[len(ids)-1] != id {
				m.byKey[k] = append(ids, id)
			}
		}
	}
	return m
}

// Apply marks the items that depend on the source an event names (a key such as "file:a.go"), and
// their dependents.
func (m *Marker) Apply(key string) {
	queue := slices.Clone(m.byKey[key])
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		m.Visits++
		if m.marked[id] {
			continue
		}
		m.marked[id] = true
		queue = append(queue, m.byKey[Locator{Kind: Item, Ref: id}.Key()]...)
	}
}

// Statuses reports every item: stale if marked, applicable otherwise.
func (m *Marker) Statuses() map[string]Status {
	out := make(map[string]Status, len(m.g.order))
	for _, id := range m.g.order {
		if m.marked[id] {
			out[id] = Stale
		} else {
			out[id] = Applicable
		}
	}
	return out
}

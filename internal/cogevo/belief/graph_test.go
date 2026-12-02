package belief

import (
	"testing"
)

func world() *MapWorld {
	return &MapWorld{
		Files:    map[string]FileState{"a": {Exists: true, Hashable: true, Blob: "b0"}, "b": {Exists: true, Hashable: true, Blob: "b0"}},
		Checks:   map[string]CheckState{"c": {Known: true, Passed: true, Fingerprint: "fp0"}},
		Revokes:  map[string]bool{},
		Versions: map[string]string{"x": "v1", "y": "v1", "z": "v1"},
	}
}

func file(p string) Locator  { return Locator{Kind: File, Ref: p, Pin: "b0"} }
func item(id string) Locator { return Locator{Kind: Item, Ref: id, Pin: "v1"} }

func mustGraph(t *testing.T, items ...Derived) *Graph {
	t.Helper()
	g, err := NewGraph(items)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// A change two edges below an item reaches it; the no-propagation arm misses it.
func TestRecheckPropagatesTransitively(t *testing.T) {
	g := mustGraph(t,
		Derived{ID: "x", Version: "v1", Support: []Locator{file("a")}},
		Derived{ID: "y", Version: "v1", Support: []Locator{item("x")}},
		Derived{ID: "z", Version: "v1", Support: []Locator{item("y"), file("b")}},
	)
	w := world()
	w.Files["a"] = FileState{Exists: true, Hashable: true, Blob: "b1"}
	got, _ := Recheck(g, w)
	for _, id := range []string{"x", "y", "z"} {
		if got[id] != Stale {
			t.Fatalf("%s = %v, want stale", id, got[id])
		}
	}
	if d := Direct(g, w); d["z"] != Applicable || d["x"] != Stale {
		t.Fatalf("direct = %v, want only x stale", d)
	}
}

// Circular support is not support; a definite change still wins over it.
func TestRecheckCycles(t *testing.T) {
	g := mustGraph(t,
		Derived{ID: "x", Version: "v1", Support: []Locator{item("y")}},
		Derived{ID: "y", Version: "v1", Support: []Locator{item("x")}},
		Derived{ID: "z", Version: "v1", Support: []Locator{item("x"), file("a")}},
	)
	w := world()
	got, _ := Recheck(g, w)
	if got["x"] != Unknown || got["y"] != Unknown || got["z"] != Unknown {
		t.Fatalf("cycle: %v, want all unknown", got)
	}
	w.Files["a"] = FileState{Exists: false}
	if got, _ = Recheck(g, w); got["z"] != Stale || got["x"] != Unknown {
		t.Fatalf("after delete: %v, want z stale and x unknown", got)
	}
	self := mustGraph(t, Derived{ID: "x", Version: "v1", Support: []Locator{item("x")}})
	if got, _ := Recheck(self, world()); got["x"] != Unknown {
		t.Fatalf("self-support: %v, want unknown", got)
	}
}

// A revert leaves the item applicable for a reader that rechecks; the event marker keeps its mark,
// and it never sees a change that arrives without an event.
func TestMarkerRevertAndUnobserved(t *testing.T) {
	g := mustGraph(t,
		Derived{ID: "x", Version: "v1", Support: []Locator{file("a")}},
		Derived{ID: "y", Version: "v1", Support: []Locator{file("b")}},
	)
	w := world()
	m := NewMarker(g)
	m.Apply("file:a") // changed then restored: two events, same content as before
	m.Apply("file:a")
	w.Files["b"] = FileState{Exists: true, Hashable: true, Blob: "b9"} // a shell write, no event
	got, _ := Recheck(g, w)
	if got["x"] != Applicable || got["y"] != Stale {
		t.Fatalf("recheck = %v", got)
	}
	if ev := m.Statuses(); ev["x"] != Stale || ev["y"] != Applicable {
		t.Fatalf("marker = %v, want x stale (revert) and y missed", ev)
	}
}

// An unhashable file or a check without a result is unknown, not stale; a deleted file is stale even
// when it cannot be hashed; a definite change wins over unknown.
func TestRecheckUnhashable(t *testing.T) {
	g := mustGraph(t, Derived{ID: "x", Version: "v1", Support: []Locator{file("a"), {Kind: Check, Ref: "c", Pin: "fp0"}}})
	w := world()
	w.Files["a"] = FileState{Exists: true, Hashable: false}
	if got, _ := Recheck(g, w); got["x"] != Unknown {
		t.Fatalf("unhashable: %v", got)
	}
	w.Files["a"] = FileState{Exists: true, Hashable: true, Blob: "b0"}
	w.Checks["c"] = CheckState{}
	if got, _ := Recheck(g, w); got["x"] != Unknown {
		t.Fatalf("check without a result: %v", got)
	}
	w.Files["a"] = FileState{Exists: false, Hashable: false}
	if got, _ := Recheck(g, w); got["x"] != Stale {
		t.Fatalf("deleted unhashable file must be stale: %v", got)
	}
	w.Files["a"] = FileState{Exists: true, Hashable: false}
	w.Checks["c"] = CheckState{Known: true, Passed: true, Fingerprint: "fp1"}
	if got, _ := Recheck(g, w); got["x"] != Stale {
		t.Fatalf("check at another fingerprint must be stale over unknown: %v", got)
	}
}

// An item the world still knows at the pinned version but the graph does not hold gives nothing to
// rest on: stale, not unknown (the generator never builds this case).
func TestRecheckItemOutsideGraph(t *testing.T) {
	g := mustGraph(t, Derived{ID: "x", Version: "v1", Support: []Locator{item("y")}})
	if got, _ := Recheck(g, world()); got["x"] != Stale {
		t.Fatalf("got %v, want stale", got["x"])
	}
}

// Recheck agrees with the oracle on every generated case (H-BR-1a; the harness runs the full set).
func TestRecheckMatchesOracle(t *testing.T) {
	cases := 0
	for _, m := range Mutations {
		for seed := range uint64(60) {
			c := Generate(seed*31+uint64(m), []Mutation{m}, 1+int(seed%4))
			compare(t, c, m.String(), seed)
			cases++
		}
	}
	for seed := range uint64(400) {
		compare(t, Generate(10_000+seed, Mutations, 1+int(seed%6)), "mixed", seed)
		cases++
	}
	if cases == 0 {
		t.Fatal("no cases")
	}
}

func compare(t *testing.T, c Case, class string, seed uint64) {
	t.Helper()
	want := Oracle(c.Graph, c.Log)
	got, _ := Recheck(c.Graph, c.World)
	for _, id := range c.Graph.IDs() {
		if got[id] != want[id] {
			t.Fatalf("%s seed %d item %s: recheck %v, oracle %v", class, seed, id, got[id], want[id])
		}
	}
}

// The oracle is not trivially empty: the generator produces every status.
func TestGeneratorCoversStatuses(t *testing.T) {
	seen := map[Status]bool{}
	for seed := range uint64(200) {
		c := Generate(seed, Mutations, 4)
		for _, s := range Oracle(c.Graph, c.Log) {
			seen[s] = true
		}
	}
	for _, s := range []Status{Applicable, Unknown, Stale} {
		if !seen[s] {
			t.Fatalf("generator never yields %v", s)
		}
	}
}

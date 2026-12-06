package belief

import (
	"fmt"
	"math/rand/v2"
)

// Mutation is a class of change the generator applies (EXP-005 §3.1).
type Mutation uint8

const (
	Edit Mutation = iota
	EditUnobserved
	Delete
	Revert
	CheckFail
	Revise
	Revoke
	Unhashable
)

// Mutations lists every class in order; MutationNames names them.
var (
	Mutations     = []Mutation{Edit, EditUnobserved, Delete, Revert, CheckFail, Revise, Revoke, Unhashable}
	MutationNames = [...]string{"edit", "edit-unobserved", "delete", "revert", "check-fail", "revise", "revoke", "unhashable"}
)

func (m Mutation) String() string { return MutationNames[m] }

// Generator pool sizes and shape (EXP-005 §3.1).
const (
	genFiles    = 30
	genChecks   = 10
	genObs      = 50
	genMaxItems = 120
	genMaxLocs  = 4
	genForward  = 0.05 // probability that an item locator may point at any item (cycles)
)

// MapWorld is a World held in maps.
type MapWorld struct {
	Files    map[string]FileState
	Checks   map[string]CheckState
	Revokes  map[string]bool
	Versions map[string]string
}

func (w *MapWorld) File(path string) FileState { return w.Files[path] }
func (w *MapWorld) Check(id string) CheckState { return w.Checks[id] }
func (w *MapWorld) Revoked(key string) bool    { return w.Revokes[key] }
func (w *MapWorld) Version(id string) (string, bool) {
	v, ok := w.Versions[id]
	return v, ok
}

// fileTruth is the generator's own record of what it did to a file, kept apart from the world.
type fileTruth uint8

const (
	fileOriginal fileTruth = iota
	fileChanged
	fileDeleted
)

// Log is the generator's record of its mutations: what the oracle reads instead of the world.
type Log struct {
	files      map[string]fileTruth
	unhashable map[string]bool
	failed     map[string]bool
	revised    map[string]bool
	revoked    map[string]bool
}

// Case is one generated test: a graph, the world after the mutations, the change events an event-driven
// reader would have received, and the generator's log.
type Case struct {
	Graph  *Graph
	World  *MapWorld
	Events []string
	Log    Log
}

// Generate builds one case from seed with n mutations, each drawn from classes.
func Generate(seed uint64, classes []Mutation, n int) Case {
	rng := rand.New(rand.NewPCG(seed, 0x5eed))
	w := &MapWorld{Files: map[string]FileState{}, Checks: map[string]CheckState{}, Revokes: map[string]bool{}, Versions: map[string]string{}}
	files := make([]string, genFiles)
	for i := range files {
		files[i] = fmt.Sprintf("f%02d", i)
		w.Files[files[i]] = FileState{Exists: true, Hashable: true, Blob: "b0"}
	}
	checks := make([]string, genChecks)
	for i := range checks {
		checks[i] = fmt.Sprintf("c%d", i)
		w.Checks[checks[i]] = CheckState{Known: true, Passed: true, Fingerprint: "fp0"}
	}
	obs := make([]string, genObs)
	for i := range obs {
		obs[i] = fmt.Sprintf("s:%d", i)
	}
	nItems := 1 + rng.IntN(genMaxItems)
	ids := make([]string, nItems)
	for i := range ids {
		ids[i] = fmt.Sprintf("i%03d", i)
		w.Versions[ids[i]] = "v1"
	}
	items := make([]Derived, nItems)
	for i := range items {
		d := Derived{ID: ids[i], Version: "v1"}
		for range 1 + rng.IntN(genMaxLocs) {
			switch Kind(1 + rng.IntN(4)) {
			case File:
				d.Support = append(d.Support, Locator{Kind: File, Ref: files[rng.IntN(genFiles)], Pin: "b0"})
			case Check:
				d.Support = append(d.Support, Locator{Kind: Check, Ref: checks[rng.IntN(genChecks)], Pin: "fp0"})
			case Obs:
				d.Support = append(d.Support, Locator{Kind: Obs, Ref: obs[rng.IntN(genObs)]})
			case Item:
				j := 0
				if i == 0 || rng.Float64() < genForward {
					j = rng.IntN(nItems)
				} else {
					j = rng.IntN(i)
				}
				d.Support = append(d.Support, Locator{Kind: Item, Ref: ids[j], Pin: "v1"})
			}
		}
		items[i] = d
	}
	g, err := NewGraph(items)
	if err != nil {
		panic(err) // ids are generated unique
	}
	c := Case{Graph: g, World: w, Log: Log{files: map[string]fileTruth{}, unhashable: map[string]bool{}, failed: map[string]bool{},
		revised: map[string]bool{}, revoked: map[string]bool{}}}
	blobs := 0
	newBlob := func() string { blobs++; return fmt.Sprintf("b%d", blobs) }
	for range n {
		m := classes[rng.IntN(len(classes))]
		switch m {
		case Edit, EditUnobserved:
			f := files[rng.IntN(genFiles)]
			fs := w.Files[f]
			fs.Exists, fs.Blob = true, newBlob()
			w.Files[f] = fs
			c.Log.files[f] = fileChanged
			if m == Edit {
				c.Events = append(c.Events, Locator{Kind: File, Ref: f}.Key())
			}
		case Delete:
			f := files[rng.IntN(genFiles)]
			fs := w.Files[f]
			fs.Exists, fs.Blob = false, ""
			w.Files[f] = fs
			c.Log.files[f] = fileDeleted
			c.Events = append(c.Events, Locator{Kind: File, Ref: f}.Key())
		case Revert:
			f := files[rng.IntN(genFiles)]
			before := w.Files[f]
			changed := before
			changed.Exists, changed.Blob = true, newBlob()
			w.Files[f] = changed
			w.Files[f] = before
			key := Locator{Kind: File, Ref: f}.Key()
			c.Events = append(c.Events, key, key)
		case CheckFail:
			ch := checks[rng.IntN(genChecks)]
			cs := w.Checks[ch]
			cs.Passed = false
			w.Checks[ch] = cs
			c.Log.failed[ch] = true
			c.Events = append(c.Events, Locator{Kind: Check, Ref: ch}.Key())
		case Revise:
			id := ids[rng.IntN(nItems)]
			w.Versions[id] = newBlob() // any new version string
			c.Log.revised[id] = true
			c.Events = append(c.Events, Locator{Kind: Item, Ref: id}.Key())
		case Revoke:
			var key string
			if rng.IntN(2) == 0 {
				key = Locator{Kind: Obs, Ref: obs[rng.IntN(genObs)]}.Key()
			} else {
				key = Locator{Kind: Item, Ref: ids[rng.IntN(nItems)]}.Key()
			}
			w.Revokes[key] = true
			c.Log.revoked[key] = true
			c.Events = append(c.Events, key)
		case Unhashable:
			f := files[rng.IntN(genFiles)]
			fs := w.Files[f]
			fs.Hashable = false
			w.Files[f] = fs
			c.Log.unhashable[f] = true
		}
	}
	return c
}

// Oracle computes every item's status from the generator's log, not from the world the arms read, by
// Warshall's transitive closure of the item-locator edges (EXP-005 §3.1). It shares only the item type
// with Recheck.
func Oracle(g *Graph, log Log) map[string]Status {
	n := len(g.order)
	at := make(map[string]int, n)
	for i, id := range g.order {
		at[id] = i
	}
	reach := make([][]bool, n)
	stale := make([]bool, n)
	unknown := make([]bool, n)
	for i, id := range g.order {
		reach[i] = make([]bool, n)
		for _, l := range g.items[id].Support {
			switch l.Kind {
			case File:
				switch {
				case log.files[l.Ref] == fileDeleted:
					stale[i] = true
				case log.unhashable[l.Ref]:
					unknown[i] = true
				case log.files[l.Ref] == fileChanged:
					stale[i] = true
				}
			case Check:
				stale[i] = stale[i] || log.failed[l.Ref]
			case Obs:
				stale[i] = stale[i] || log.revoked[l.Key()]
			case Item:
				j, ok := at[l.Ref]
				switch {
				case !ok || log.revoked[l.Key()] || log.revised[l.Ref]:
					stale[i] = true
				default:
					reach[i][j] = true
				}
			}
		}
	}
	for k := range n {
		for i := range n {
			if !reach[i][k] {
				continue
			}
			for j := range n {
				if reach[k][j] {
					reach[i][j] = true
				}
			}
		}
	}
	out := make(map[string]Status, n)
	for i, id := range g.order {
		s := Applicable
		if stale[i] {
			s = Stale
		} else if unknown[i] || reach[i][i] {
			s = Unknown
		}
		for j := range n {
			if !reach[i][j] {
				continue
			}
			switch {
			case stale[j]:
				s = Stale
			case (unknown[j] || reach[j][j]) && s < Unknown:
				s = Unknown
			}
		}
		out[id] = s
	}
	return out
}

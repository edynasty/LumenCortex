package main

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

// callView is what the labeller sees of one call (EXP-003 §6).
type callView struct {
	Tool  string `json:"tool"`
	Args  string `json:"args"`
	Error string `json:"error"`
}

// pairRef is one drawn pair: where it is, and its two calls as shown.
type pairRef struct {
	Corpus  string
	Trial   string
	Session string
	I, J    int
	Seq     [2]int64
	First   callView
	Second  callView
}

func newPair(c, key string, s *corpus.Session, calls []monitor.Call, p [2]int) pairRef {
	view := func(x monitor.Call) callView {
		return callView{Tool: x.Tool, Args: cut(x.Args, cutBytes), Error: cut(monitor.FailureLine(x), cutBytes)}
	}
	return pairRef{Corpus: c, Trial: key, Session: s.ID, I: p[0], J: p[1], Seq: [2]int64{calls[p[0]].Seq, calls[p[1]].Seq},
		First: view(calls[p[0]]), Second: view(calls[p[1]])}
}

// reservoir draws k items uniformly from a stream (Algorithm R), building an item only when it is kept.
type reservoir struct {
	k     int
	seen  int
	items []pairRef
	rng   *rand.Rand
}

func newReservoir(k int, seed uint64, stratum string) *reservoir {
	return &reservoir{k: k, rng: rand.New(rand.NewPCG(seed, hash64(stratum)))}
}

func (r *reservoir) offer(build func() pairRef) {
	r.seen++
	if len(r.items) < r.k {
		r.items = append(r.items, build())
		return
	}
	if j := r.rng.IntN(r.seen); j < r.k {
		r.items[j] = build()
	}
}

func hash64(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

func strata() []string {
	var out []string
	for _, a := range arms {
		if a.labelled {
			out = append(out, a.name)
		}
	}
	return append(out, nearMiss)
}

type drawCount struct {
	Stratum   string `json:"stratum"`
	Available int    `json:"available"`
	Drawn     int    `json:"drawn"`
}

func (st *state) drawCounts() []drawCount {
	var out []drawCount
	for _, s := range strata() {
		r := st.draws[s]
		out = append(out, drawCount{Stratum: s, Available: r.seen, Drawn: len(r.items)})
	}
	return out
}

// keyEntry is what the key file records about one labelled pair; the labeller never reads it.
type keyEntry struct {
	Strata  []string `json:"strata"`
	Corpus  string   `json:"corpus"`
	Trial   string   `json:"trial"`
	Session string   `json:"session"`
	Seq     [2]int64 `json:"seq"`
}

// writePairs writes the blinded pair file and its key: each distinct pair once under a random id, in
// random order.
func (st *state) writePairs() error {
	type id struct {
		session string
		i, j    int
	}
	index := map[id]int{}
	var refs []pairRef
	var keys []keyEntry
	for _, s := range strata() {
		for _, p := range st.draws[s].items {
			k := id{p.Session, p.I, p.J}
			if n, ok := index[k]; ok {
				keys[n].Strata = append(keys[n].Strata, s)
				continue
			}
			index[k] = len(refs)
			refs = append(refs, p)
			keys = append(keys, keyEntry{Strata: []string{s}, Corpus: p.Corpus, Trial: p.Trial, Session: p.Session, Seq: p.Seq})
		}
	}
	rng := rand.New(rand.NewPCG(st.o.seed, hash64("ids")))
	order := rng.Perm(len(refs))
	pf, err := os.Create(filepath.Join(st.o.private, "pairs.jsonl"))
	if err != nil {
		return err
	}
	defer pf.Close()
	enc := json.NewEncoder(pf)
	key := map[string]keyEntry{}
	for n, i := range order {
		pid := fmt.Sprintf("%s-%03d", st.o.split, n+1)
		if err := enc.Encode(map[string]any{"id": pid, "first": refs[i].First, "second": refs[i].Second}); err != nil {
			return err
		}
		key[pid] = keys[i]
	}
	return writeJSON(filepath.Join(st.o.private, "key.json"), key)
}

// precision is one stratum's labelled result.
type precision struct {
	Stratum  string            `json:"stratum"`
	Labelled int               `json:"labelled"`
	Yes      int               `json:"yes"`
	Share    float64           `json:"share"`
	CI       [2]float64        `json:"ci95"`
	ByCorpus map[string][2]int `json:"byCorpus"` // corpus -> {yes, labelled}
	Missing  int               `json:"unlabelled,omitempty"`
}

// score reads a key file and the labeller's answers and writes each stratum's share of Y.
func score(o options) error {
	var key map[string]keyEntry
	var labels map[string]string
	for path, v := range map[string]any{o.scoreKey: &key, o.scoreLabels: &labels} {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, v); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	by := map[string]*precision{}
	for _, s := range strata() {
		by[s] = &precision{Stratum: s, ByCorpus: map[string][2]int{}}
	}
	ids := make([]string, 0, len(key))
	for id := range key {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		k := key[id]
		l, ok := labels[id]
		for _, s := range k.Strata {
			p := by[s]
			if !ok || (l != "Y" && l != "N") {
				p.Missing++
				continue
			}
			p.Labelled++
			bc := p.ByCorpus[k.Corpus]
			bc[1]++
			if l == "Y" {
				p.Yes++
				bc[0]++
			}
			p.ByCorpus[k.Corpus] = bc
		}
	}
	var out []precision
	for _, s := range strata() {
		p := by[s]
		p.Share, p.CI = wilson(p.Yes, p.Labelled)
		out = append(out, *p)
	}
	if o.out == "" {
		return fmt.Errorf("-out is required")
	}
	return writeJSON(filepath.Join(o.out, "precision.json"), out)
}

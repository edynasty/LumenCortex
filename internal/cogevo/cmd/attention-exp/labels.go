package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// labelStrata are the arms whose pushes are labelled (EXP-008 §6).
var labelStrata = []string{"design", "top1"}

// Question is the labeller's question, verbatim from EXP-008 §6.
const Question = "An agent's tool call just failed as shown. A memory system then showed the agent the note. " +
	"Is the note about the same problem, and would what it reports — what was done and what then worked — help fix this " +
	"failure or avoid wasted attempts here? Answer N if it is about a different problem, or if what it reports would not apply here."

// item is one drawn push with what the labeller sees and where it came from.
type item struct {
	Corpus, Stratum, Session, Prec, Self string
	Seq                                  int64
	Identity, Resolved, SameTask         bool
	Goal, Tool, Args, Failure, Note      string
}

// shown is the labeller's view of an item.
type shown struct {
	ID      string `json:"id"`
	Goal    string `json:"goal"`
	Tool    string `json:"tool"`
	Args    string `json:"arguments"`
	Failure string `json:"failure"`
	Note    string `json:"note"`
}

// keyEntry locates a labelled item; it holds no transcript text.
type keyEntry struct {
	Corpus    string   `json:"corpus"`
	Strata    []string `json:"strata"`
	Session   string   `json:"session"`
	Seq       int64    `json:"seq"`
	Precedent string   `json:"precedent"`
	Identity  bool     `json:"identity"`
	Resolved  bool     `json:"resolved"`
	Self      string   `json:"self"`
	SameTask  bool     `json:"sameTask"`
	// Tool is the failed call's tool (scored as bash / other, EXP-008 §9 after dev run 1).
	Tool string `json:"tool"`
}

// reservoir draws k items uniformly from a stream (Algorithm R), building an item only when it is kept.
type reservoir struct {
	k     int
	seen  int
	items []item
	rng   *rand.Rand
}

func newReservoir(k int, seed uint64, stratum string) *reservoir {
	return &reservoir{k: k, rng: rand.New(rand.NewPCG(seed, hash64(stratum)))}
}

func (r *reservoir) offer(build func() item) {
	r.seen++
	if r.k <= 0 {
		return
	}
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

type drawMeta struct {
	Seen      map[string]int `json:"pushesSeen"`
	Drawn     map[string]int `json:"drawn"`
	Items     int            `json:"items"`
	ItemsHash string         `json:"itemsSha256,omitempty"`
}

// writeLabels merges each corpus's strata (a push both strata produced with the same text is one
// item), orders items by a seeded hash, and writes the labeller's file (private) and the key.
func writeLabels(o options, draws map[string]map[string]*reservoir) (map[string]drawMeta, error) {
	meta := map[string]drawMeta{}
	if o.labels <= 0 {
		return meta, nil
	}
	var corpora []string
	for c := range draws {
		corpora = append(corpora, c)
	}
	sort.Strings(corpora)
	key := map[string]keyEntry{}
	for _, c := range corpora {
		m := drawMeta{Seen: map[string]int{}, Drawn: map[string]int{}}
		byText := map[string]*keyEntry{}
		texts := map[string]item{}
		var keys []string
		for _, s := range labelStrata {
			r := draws[c][s]
			m.Seen[s], m.Drawn[s] = r.seen, len(r.items)
			for _, it := range r.items {
				k := fmt.Sprintf("%s\x00%d\x00%s", it.Session, it.Seq, it.Note)
				if e := byText[k]; e != nil {
					e.Strata = append(e.Strata, s)
					continue
				}
				byText[k] = &keyEntry{Corpus: c, Strata: []string{s}, Session: it.Session, Seq: it.Seq, Precedent: it.Prec,
					Identity: it.Identity, Resolved: it.Resolved, Self: it.Self, SameTask: it.SameTask, Tool: it.Tool}
				texts[k] = it
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(a, b int) bool {
			ha, hb := hash64(fmt.Sprint(o.seed)+keys[a]), hash64(fmt.Sprint(o.seed)+keys[b])
			if ha != hb {
				return ha < hb
			}
			return keys[a] < keys[b]
		})
		var view []shown
		for n, k := range keys {
			id := fmt.Sprintf("%s-%03d", c, n+1)
			it := texts[k]
			key[id] = *byText[k]
			view = append(view, shown{ID: id, Goal: it.Goal, Tool: it.Tool, Args: it.Args, Failure: it.Failure, Note: it.Note})
		}
		m.Items = len(view)
		b, err := json.MarshalIndent(map[string]any{"question": Question, "answer": `write {"<id>": "Y" | "N"} for every item`, "items": view}, "", "  ")
		if err != nil {
			return nil, err
		}
		path := filepath.Join(o.private, "items-"+c+".json")
		if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(append(b, '\n'))
		m.ItemsHash = hex.EncodeToString(sum[:])
		meta[c] = m
	}
	return meta, writeJSON(filepath.Join(o.out, "label-key.json"), key)
}

type precision struct {
	Corpus   string     `json:"corpus"`
	Stratum  string     `json:"stratum"`
	Group    string     `json:"group"`
	Yes      int        `json:"yes"`
	Labelled int        `json:"labelled"`
	Missing  int        `json:"missing"`
	Share    float64    `json:"share"`
	CI       [2]float64 `json:"ci95"`
}

// score reads a key file and the labeller's answers and writes each corpus and stratum's share of Y,
// overall and by the agent's own outcome and the precedent's task.
func score(o options) error {
	if o.out == "" {
		return fmt.Errorf("-out is required")
	}
	var key map[string]keyEntry
	labels := map[string]string{}
	b, err := os.ReadFile(o.scoreKey)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &key); err != nil {
		return fmt.Errorf("%s: %w", o.scoreKey, err)
	}
	for _, path := range strings.Split(o.scoreLabels, ",") {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var l map[string]string
		if err := json.Unmarshal(b, &l); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for id, v := range l {
			labels[id] = strings.ToUpper(strings.TrimSpace(v))
		}
	}
	by := map[string]*precision{}
	var order []string
	add := func(c, s, g, l string, ok bool) {
		k := c + "/" + s + "/" + g
		p := by[k]
		if p == nil {
			p = &precision{Corpus: c, Stratum: s, Group: g}
			by[k] = p
			order = append(order, k)
		}
		if !ok || (l != "Y" && l != "N") {
			p.Missing++
			return
		}
		p.Labelled++
		if l == "Y" {
			p.Yes++
		}
	}
	ids := make([]string, 0, len(key))
	for id := range key {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		k := key[id]
		l, ok := labels[id]
		task := "other-task"
		if k.SameTask {
			task = "same-task"
		}
		for _, s := range k.Strata {
			tool := "tool=other"
			if k.Tool == "bash" {
				tool = "tool=bash"
			}
			for _, g := range []string{"all", "self=" + k.Self, task, tool} {
				add(k.Corpus, s, g, l, ok)
			}
		}
	}
	sort.Strings(order)
	var out []precision
	var md strings.Builder
	md.WriteString("# EXP-008 - labelled precision\n\n| Corpus | Stratum | Group | Y / labelled | Share [95% Wilson] | Missing |\n|---|---|---|---|---|---:|\n")
	for _, k := range order {
		p := by[k]
		p.Share, p.CI = wilson(p.Yes, p.Labelled)
		out = append(out, *p)
		fmt.Fprintf(&md, "| %s | %s | %s | %d / %d | %.3f [%.3f, %.3f] | %d |\n", p.Corpus, p.Stratum, p.Group, p.Yes, p.Labelled, p.Share, p.CI[0], p.CI[1], p.Missing)
	}
	if err := os.WriteFile(filepath.Join(o.out, "precision.md"), []byte(md.String()), 0o644); err != nil {
		return err
	}
	return writeJSON(filepath.Join(o.out, "precision.json"), out)
}

// Command lineage-exp is the corpus census of EXP-008 §9 T1 and EXP-003 T6: which sessions of the
// OMP corpus repeat another session's tool calls (corpus.Lineage), how the lineages fall across the
// experiments' splits, and which labelled items of a key file sit on copied calls or take a
// precedent from their own lineage. It reads transcripts through Core's importer and writes counts
// and locators only.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
)

type options struct {
	ompRoot, ompProject, before, keys, out string
}

func main() {
	var o options
	flag.StringVar(&o.ompRoot, "omp-root", "", "the OMP sessions root")
	flag.StringVar(&o.ompProject, "omp-project", "-IdeaProjects-me-LumenCortex", "OMP project directory name")
	flag.StringVar(&o.before, "omp-before", "2026-12-01", "leave out OMP sessions last written on or after this date")
	flag.StringVar(&o.keys, "keys", "", "comma-separated name=path key files (EXP-003 pair-key.json, EXP-008 label-key.json)")
	flag.StringVar(&o.out, "out", "", "results directory (counts and locators only)")
	flag.Parse()
	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

// splitEXP003 is EXP-003's frozen split (FNV-1a, salt "exp003:"; monitor-exp splitOf).
func splitEXP003(key string) string {
	h := fnv.New32a()
	h.Write([]byte("exp003:" + key))
	if h.Sum32()%2 == 0 {
		return "dev"
	}
	return "test"
}

// lineageRow is one lineage of more than one session.
type lineageRow struct {
	Sessions []memberRow `json:"sessions"`
	// Straddles names the splits a lineage's trials fall in under each salt.
	Straddles map[string][]string `json:"splits"`
}

type memberRow struct {
	ID      string `json:"id"`
	Trial   string `json:"trial"`
	Created string `json:"created"`
	Calls   int    `json:"calls"`
	Copied  int    `json:"copied"`
}

// keyItem is the part of an EXP-003 pair or EXP-008 label key entry this census reads.
type keyItem struct {
	Corpus    string          `json:"corpus"`
	Strata    []string        `json:"strata"`
	Session   string          `json:"session"`
	Seq       json.RawMessage `json:"seq"`
	Precedent string          `json:"precedent"`
}

type itemCount struct {
	Items          int      `json:"items"`
	CopiedCall     int      `json:"onCopiedCall"`
	OwnLineagePrec int      `json:"precedentInOwnLineage"`
	Genuine        int      `json:"genuine"`
	CopiedIDs      []string `json:"copiedIds,omitempty"`
}

func run(o options) error {
	if o.ompRoot == "" || o.out == "" {
		return fmt.Errorf("-omp-root and -out are required")
	}
	before, err := time.Parse(time.DateOnly, o.before)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	// callAt maps session -> result seq -> tool-call id; trialOf maps session -> top-level session.
	callAt := map[string]map[int64]string{}
	trialOf := map[string]string{}
	created := map[string]time.Time{}
	var refs []corpus.CallRef
	skipped, err := corpus.EachOMP(o.ompRoot, o.ompProject, 0, before, true, func(tree []*corpus.Session) error {
		for _, s := range tree {
			trialOf[s.ID] = tree[0].ID
			created[s.ID] = s.Created
			m := map[int64]string{}
			for i, msg := range s.Msgs {
				if msg.Role == "tool" && msg.ToolCallID != "" {
					m[s.Seqs[i]] = msg.ToolCallID
				}
			}
			callAt[s.ID] = m
		}
		refs = append(refs, corpus.Refs(tree)...)
		return nil
	})
	if err != nil {
		return err
	}
	lin := corpus.NewLineage(refs)

	// Census: calls and copied calls per session, grouped by lineage.
	groups := map[string][]memberRow{}
	totalCalls, totalCopied := 0, 0
	for id, m := range callAt {
		row := memberRow{ID: id, Trial: trialOf[id], Created: created[id].UTC().Format(time.RFC3339), Calls: len(m)}
		for _, callID := range m {
			if lin.Copied(id, callID) {
				row.Copied++
			}
		}
		totalCalls += row.Calls
		totalCopied += row.Copied
		root := lin.Root(id)
		groups[root] = append(groups[root], row)
	}
	var lineages []lineageRow
	for _, ms := range groups {
		trials := map[string]bool{}
		for _, m := range ms {
			trials[m.Trial] = true
		}
		if len(ms) < 2 || len(trials) < 2 {
			continue // a single session, or one trial's own subagents
		}
		sort.Slice(ms, func(a, b int) bool {
			return ms[a].Created < ms[b].Created || ms[a].Created == ms[b].Created && ms[a].ID < ms[b].ID
		})
		row := lineageRow{Sessions: ms, Straddles: map[string][]string{}}
		for salt, split := range map[string]func(string) string{
			"exp003": splitEXP003,
			"exp008": func(k string) string { return corpus.Split("exp008:", k) },
		} {
			seen := map[string]bool{}
			for t := range trials {
				seen[split(t)] = true
			}
			for _, s := range []string{"dev", "test"} {
				if seen[s] {
					row.Straddles[salt] = append(row.Straddles[salt], s)
				}
			}
		}
		lineages = append(lineages, row)
	}
	sort.Slice(lineages, func(a, b int) bool { return lineages[a].Sessions[0].ID < lineages[b].Sessions[0].ID })

	// Keyed items.
	items := map[string]map[string]*itemCount{} // key name -> stratum -> counts
	if o.keys != "" {
		for _, kv := range strings.Split(o.keys, ",") {
			name, path, ok := strings.Cut(kv, "=")
			if !ok {
				return fmt.Errorf("-keys entry %q is not name=path", kv)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var key map[string]keyItem
			if err := json.Unmarshal(b, &key); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			by := map[string]*itemCount{}
			items[name] = by
			ids := make([]string, 0, len(key))
			for id := range key {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				it := key[id]
				if it.Corpus != "omp" {
					continue
				}
				seqs, err := seqsOf(it.Seq)
				if err != nil {
					return fmt.Errorf("%s %s: %w", name, id, err)
				}
				copied := false
				for _, q := range seqs {
					if callID, ok := callAt[it.Session][q]; ok && lin.Copied(it.Session, callID) {
						copied = true
					}
				}
				own := false
				if it.Precedent != "" {
					prec, _, _ := strings.Cut(it.Precedent, "#")
					own = lin.Related(it.Session, prec)
				}
				for _, s := range append([]string{"all"}, it.Strata...) {
					c := by[s]
					if c == nil {
						c = &itemCount{}
						by[s] = c
					}
					c.Items++
					switch {
					case copied:
						c.CopiedCall++
						c.CopiedIDs = append(c.CopiedIDs, id)
					case own:
						c.OwnLineagePrec++
						c.CopiedIDs = append(c.CopiedIDs, id)
					default:
						c.Genuine++
					}
				}
			}
		}
	}
	nLin, nSess := lin.Shared()
	res := map[string]any{
		"args": os.Args[1:], "at": time.Now().UTC().Format(time.RFC3339), "skippedFiles": skipped,
		"sessions": len(callAt), "calls": totalCalls, "copiedCalls": totalCopied, "idCollisions": lin.Collisions(),
		"lineagesAnyShare": nLin, "sessionsInThem": nSess, "crossTrialLineages": lineages, "keys": items,
	}
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(o.out, "census.json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	writeTables(f, len(callAt), totalCalls, totalCopied, lin.Collisions(), lineages, items)
	return nil
}

func seqsOf(raw json.RawMessage) ([]int64, error) {
	var one int64
	if err := json.Unmarshal(raw, &one); err == nil {
		return []int64{one}, nil
	}
	var many []int64
	if err := json.Unmarshal(raw, &many); err != nil {
		return nil, fmt.Errorf("seq %s: %w", raw, err)
	}
	return many, nil
}

func writeTables(w io.Writer, sessions, calls, copied, collisions int, lineages []lineageRow, items map[string]map[string]*itemCount) {
	fmt.Fprintf(w, "# Corpus lineage census (omp)\n\nGenerated by `lineage-exp`. Sessions %d (with subagents), result rows with a tool-call id %d, of them copies of an earlier session's call %d; calls sharing an earlier session's id that are not copies of it %d.\n\n", sessions, calls, copied, collisions)
	fmt.Fprintln(w, "## Lineages spanning more than one trial\n\n| Sessions (created, calls / copied) | exp003 splits | exp008 splits |\n|---|---|---|")
	for _, l := range lineages {
		var parts []string
		for _, m := range l.Sessions {
			parts = append(parts, fmt.Sprintf("`%s` (%s, %d / %d)", m.ID, m.Created[:10], m.Calls, m.Copied))
		}
		fmt.Fprintf(w, "| %s | %s | %s |\n", strings.Join(parts, "<br>"), strings.Join(l.Straddles["exp003"], "+"), strings.Join(l.Straddles["exp008"], "+"))
	}
	names := make([]string, 0, len(items))
	for n := range items {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "\n## Labelled items of `%s` (omp)\n\n| Stratum | Items | On a copied call | Precedent in own lineage | Genuine |\n|---|---:|---:|---:|---:|\n", n)
		strata := make([]string, 0, len(items[n]))
		for s := range items[n] {
			strata = append(strata, s)
		}
		sort.Strings(strata)
		for _, s := range strata {
			c := items[n][s]
			fmt.Fprintf(w, "| %s | %d | %d | %d | %d |\n", s, c.Items, c.CopiedCall, c.OwnLineagePrec, c.Genuine)
		}
	}
}

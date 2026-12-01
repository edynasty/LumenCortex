// Command retrieval-exp runs EXP-001, the offline comparison of thread recall and raw session-log
// retrieval (docs/cognitive-evolution/experiments/EXP-001-session-log-retrieval.md).
//
// It reads corpora read-only, makes no network or model calls (the embedding baseline is computed
// beforehand by embed.py with a local model), and writes aggregate results to -out. Real-data query
// texts and evidence never go to -out; they go to -private, which must stay outside the repository.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

type options struct {
	corpus, dbList, dbRoot                string
	ompRoot, ompProject, ompBefore        string
	ompLimit                              int
	ompChildren                           bool
	worlds, synthSessions, codes, heldOut int
	cover                                 float64
	seed                                  uint64
	perType                               int
	out, private, exportEmbed, embed      string
}

func main() {
	var o options
	flag.StringVar(&o.corpus, "corpus", "synth", "synth | tb2 | omp")
	flag.StringVar(&o.dbList, "dbs", "", "tb2: file listing LumenCortex databases, one path per line")
	flag.StringVar(&o.dbRoot, "dbroot", ".", "tb2: directory the -dbs paths are relative to")
	flag.StringVar(&o.ompRoot, "omp-root", "", "omp: the OMP sessions root")
	flag.StringVar(&o.ompProject, "omp-project", "-IdeaProjects-me-LumenCortex", "omp: project directory name")
	flag.IntVar(&o.ompLimit, "omp-limit", 60, "omp: newest top-level sessions to read")
	flag.BoolVar(&o.ompChildren, "omp-children", true, "omp: include subagent transcripts as child threads")
	flag.StringVar(&o.ompBefore, "omp-before", "2026-12-01", "omp: leave out sessions last written on or after this date")
	flag.IntVar(&o.worlds, "worlds", 5, "synth: independent worlds")
	flag.IntVar(&o.synthSessions, "synth-sessions", 120, "synth: sessions per world")
	flag.IntVar(&o.codes, "codes", 30, "synth: code identifier atoms per world")
	flag.IntVar(&o.heldOut, "held-out", 4, "synth: families withheld for abstention")
	flag.Float64Var(&o.cover, "cover", 0.0, "synth: chance a placed fact is also written into the final answer")
	flag.Uint64Var(&o.seed, "seed", 1, "sampling seed")
	flag.IntVar(&o.perType, "per-type", 40, "real corpora: queries per type")
	flag.StringVar(&o.out, "out", "", "results directory (aggregates only)")
	flag.StringVar(&o.private, "private", "", "directory for real-data query texts (outside the repository)")
	flag.StringVar(&o.exportEmbed, "export-embed", "", "write units and queries for embed.py to this directory and exit")
	flag.StringVar(&o.embed, "embed", "", "read embed.py output from this directory and add the embedding methods")
	flag.Parse()
	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

type world struct {
	corpus   *Corpus
	queries  []Query
	coverage []AtomCoverage
}

func run(o options) error {
	worlds, sources, err := loadWorlds(o)
	if err != nil {
		return err
	}
	if o.exportEmbed != "" {
		for i, w := range worlds {
			dir := filepath.Join(o.exportEmbed, fmt.Sprintf("w%d", i))
			if err := ExportForEmbedding(dir, w.corpus.Units(sessionlog.GranularityExchange), w.queries); err != nil {
				return err
			}
			fmt.Printf("exported world %d: %d exchange units, %d queries -> %s\n", i, len(w.corpus.Units(sessionlog.GranularityExchange)), len(w.queries), dir)
		}
		return nil
	}
	if o.out == "" {
		return fmt.Errorf("-out is required")
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	var pqs []PerQuery
	var explore []Exploration
	var stats []corpusStats
	var coverage []AtomCoverage
	for i, w := range worlds {
		var emb *Embeddings
		if o.embed != "" {
			if emb, err = LoadEmbeddings(filepath.Join(o.embed, fmt.Sprintf("w%d", i)), w.queries); err != nil {
				return fmt.Errorf("world %d embeddings: %w", i, err)
			}
		}
		ms, st := buildMethods(w.corpus, emb)
		st.World = i
		stats = append(stats, st)
		pqs = append(pqs, Evaluate(i, ms, w.queries)...)
		explore = append(explore, Explore(w.corpus, w.queries, ms[0], methodNamed(ms, "raw-exch-code"))...)
		coverage = append(coverage, w.coverage...)
		if o.corpus == "synth" {
			if err := writeJSON(filepath.Join(o.out, fmt.Sprintf("queries-w%d.json", i)), w.queries); err != nil {
				return err
			}
		} else if o.private != "" {
			if err := writePrivate(o.private, w.queries); err != nil {
				return err
			}
		}
	}
	byType := Aggregate(pqs, func(pq PerQuery) string { return pq.Type })
	byCover := Aggregate(onlyAtoms(pqs), func(pq PerQuery) string { return fmt.Sprintf("%s/covered=%v", pq.Type, pq.Covered) })
	deltas := PairedBootstrap(pqs, "lc-recall", 2000, o.seed)
	abst := AbstentionCurve(pqs, []float64{0, 0.2, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0})
	meta := map[string]any{
		"corpus": o.corpus, "seed": o.seed, "perType": o.perType, "worlds": len(worlds), "cover": o.cover,
		"go": runtime.Version(), "goos": runtime.GOOS, "goarch": runtime.GOARCH, "embed": o.embed != "",
		"sources": sources, "stats": stats, "atomCoverage": coverage, "at": time.Now().UTC().Format(time.RFC3339),
		"args": os.Args[1:],
	}
	for name, v := range map[string]any{"meta.json": meta, "metrics.json": byType, "metrics-by-coverage.json": byCover,
		"deltas.json": deltas, "abstention.json": abst, "exploration.json": aggregateExplore(explore)} {
		if err := writeJSON(filepath.Join(o.out, name), v); err != nil {
			return err
		}
	}
	if err := writeJSONL(filepath.Join(o.out, "perquery.jsonl"), pqs); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	report(io.MultiWriter(f, os.Stdout), byType, byCover, deltas, abst, aggregateExplore(explore), coverage, stats)
	return nil
}

func loadWorlds(o options) ([]world, []string, error) {
	switch o.corpus {
	case "synth":
		var ws []world
		for i := range o.worlds {
			c, qs := Synthetic(SynthConfig{Seed: o.seed + uint64(i)*1000, Sessions: o.synthSessions, HeldOut: o.heldOut, Codes: o.codes, Cover: o.cover})
			ws = append(ws, world{corpus: c, queries: qs})
		}
		return ws, []string{"synthetic"}, nil
	case "tb2":
		ss, sources, err := loadDBs(o.dbList, o.dbRoot)
		if err != nil {
			return nil, nil, err
		}
		return realWorld(ss, sources, o)
	case "omp":
		before, err := time.Parse(time.DateOnly, o.ompBefore)
		if err != nil {
			return nil, nil, err
		}
		ss, err := LoadOMP(o.ompRoot, o.ompProject, o.ompLimit, before, o.ompChildren)
		if err != nil {
			return nil, nil, err
		}
		return realWorld(ss, []string{fmt.Sprintf("omp:%s newest %d before %s children=%v", o.ompProject, o.ompLimit, o.ompBefore, o.ompChildren)}, o)
	}
	return nil, nil, fmt.Errorf("unknown corpus %q", o.corpus)
}

func realWorld(ss []*Session, sources []string, o options) ([]world, []string, error) {
	all, err := newCorpus(ss)
	if err != nil {
		return nil, nil, err
	}
	eval, qs, cov, err := RealQueries(all, o.seed, o.perType)
	if err != nil {
		return nil, nil, err
	}
	return []world{{corpus: eval, queries: qs, coverage: cov}}, sources, nil
}

// loadDBs reads every listed database once (identical files by content hash, repeated sessions by
// id) and returns the sources as content hashes, never paths with user data.
func loadDBs(list, root string) ([]*Session, []string, error) {
	raw, err := os.ReadFile(list)
	if err != nil {
		return nil, nil, err
	}
	seenFile := map[string]bool{}
	seenID := map[string]bool{}
	var out []*Session
	var sources []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		path := filepath.Join(root, line)
		sum, err := fileSHA(path)
		if err != nil {
			return nil, nil, err
		}
		if seenFile[sum] {
			continue
		}
		seenFile[sum] = true
		ss, err := LoadDB(path)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range ss {
			if !seenID[s.ID] {
				seenID[s.ID] = true
				out = append(out, s)
			}
		}
		sources = append(sources, sum)
	}
	sort.Strings(sources)
	return out, sources, nil
}

func fileSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type corpusStats struct {
	World        int                `json:"world"`
	Sessions     int                `json:"sessions"`
	Messages     int                `json:"messages"`
	RawBytes     int                `json:"rawBytes"`
	SummaryBytes int                `json:"summaryBytes"`
	WithNotes    int                `json:"withNotes"`
	WithBrief    int                `json:"withBrief"`
	WithFinal    int                `json:"withFinal"`
	WithResolved int                `json:"withResolution"`
	Units        map[string]int     `json:"units"`
	BuildMS      map[string]float64 `json:"buildMs"`
}

func buildMethods(c *Corpus, emb *Embeddings) ([]Method, corpusStats) {
	st := corpusStats{Sessions: len(c.Sessions), Units: map[string]int{}, BuildMS: map[string]float64{}}
	for _, s := range c.Sessions {
		st.Messages += len(s.Msgs)
		st.RawBytes += len(s.Raw)
		st.SummaryBytes += len(s.Summary)
		if len(s.Thread.Notes) > 0 {
			st.WithNotes++
		}
		if s.Thread.Brief != "" {
			st.WithBrief++
		}
		if s.Thread.Final != "" {
			st.WithFinal++
		}
		if s.Thread.Resolution != "" {
			st.WithResolved++
		}
	}
	timed := func(name string, f func() (Method, *sessionlog.Index)) (Method, *sessionlog.Index) {
		start := time.Now()
		m, ix := f()
		st.BuildMS[name] = float64(time.Since(start).Microseconds()) / 1000
		st.Units[name] = len(ix.Units)
		return m, ix
	}
	summaryUnits := make([]sessionlog.Unit, len(c.Sessions))
	for i, s := range c.Sessions {
		summaryUnits[i] = sessionlog.Unit{SessionID: s.ID, Kind: sessionlog.KindSession, Text: s.Summary}
	}
	lc := lcRecall(c)
	sum, _ := timed("summary-bm25", func() (Method, *sessionlog.Index) {
		ix := sessionlog.Build(summaryUnits, sessionlog.TokensCode, sessionlog.DefaultBM25)
		return Method{Name: "summary-bm25", Run: func(q string) Result { return rawResult(c, ix, ix.Sessions(q, K, sessionlog.AggMax, 1)) }}, ix
	})
	g := func(name string, gr sessionlog.Granularity, t sessionlog.Tokenizer, p sessionlog.BM25, agg sessionlog.Aggregation) (Method, *sessionlog.Index) {
		return timed(name, func() (Method, *sessionlog.Index) { return rawLog(name, c, gr, t, p, agg) })
	}
	msgLC, _ := g("raw-msg-lc", sessionlog.GranularityMessage, sessionlog.TokensLC, sessionlog.DefaultBM25, sessionlog.AggMax)
	msgCode, _ := g("raw-msg-code", sessionlog.GranularityMessage, sessionlog.TokensCode, sessionlog.DefaultBM25, sessionlog.AggMax)
	exch, exchIx := g("raw-exch-code", sessionlog.GranularityExchange, sessionlog.TokensCode, sessionlog.DefaultBM25, sessionlog.AggMax)
	sess, _ := g("raw-session-code", sessionlog.GranularitySession, sessionlog.TokensCode, sessionlog.DefaultBM25, sessionlog.AggMax)
	sum3, _ := g("raw-exch-code-sum3", sessionlog.GranularityExchange, sessionlog.TokensCode, sessionlog.DefaultBM25, sessionlog.AggSumTop3)
	ans, _ := g("raw-exch-code-k0.9b0.4", sessionlog.GranularityExchange, sessionlog.TokensCode, sessionlog.BM25{K1: 0.9, B: 0.4}, sessionlog.AggMax)
	both, _ := timed("raw+summary-exch-code", func() (Method, *sessionlog.Index) {
		ix := sessionlog.Build(append(c.Units(sessionlog.GranularityExchange), summaryUnits...), sessionlog.TokensCode, sessionlog.DefaultBM25)
		return Method{Name: "raw+summary-exch-code", Run: func(q string) Result { return rawResult(c, ix, ix.Sessions(q, K, sessionlog.AggMax, 2)) }}, ix
	})
	newest := Method{Name: "raw-exch-code-newest", Run: func(q string) Result {
		hits := sessionlog.Supersede(exchIx.Sessions(q, 0, sessionlog.AggMax, 2), func(id string) time.Time {
			return c.ByID[id].Thread.UpdatedAt
		})
		return rawResult(c, exchIx, hits[:min(K, len(hits))])
	}}
	ms := []Method{lc, sum, msgLC, msgCode, exch, newest, sess, sum3, ans, both, fused("hybrid-lc+raw", sessionlog.RRFK, lc, exch)}
	if emb != nil {
		e := embedding("embed-exch", c, exchIx, emb)
		ms = append(ms, e, fused("hybrid-raw+embed", sessionlog.RRFK, exch, e), fused("hybrid-lc+raw+embed", sessionlog.RRFK, lc, exch, e))
	}
	return ms, st
}

func methodNamed(ms []Method, name string) Method {
	for _, m := range ms {
		if m.Name == name {
			return m
		}
	}
	panic("no method " + name)
}

func onlyAtoms(pqs []PerQuery) []PerQuery {
	var out []PerQuery
	for _, pq := range pqs {
		if pq.HasAtom && (pq.Type == TypeErr || pq.Type == TypeCmd) {
			out = append(out, pq)
		}
	}
	return out
}

func aggregateExplore(es []Exploration) []Exploration {
	by := map[string]*Exploration{}
	var order []string
	for _, e := range es {
		a := by[e.Type]
		if a == nil {
			a = &Exploration{Type: e.Type}
			by[e.Type] = a
			order = append(order, e.Type)
		}
		n := float64(e.N)
		found := e.Found * n
		a.OracleCalls += e.OracleCalls * found
		a.OracleBytes += e.OracleBytes * found
		a.ExhCalls += e.ExhCalls * found
		a.ExhBytes += e.ExhBytes * found
		a.DirectBytes += e.DirectBytes * n
		a.DirectFound += e.DirectFound * n
		a.Found += found
		a.N += e.N
	}
	out := make([]Exploration, 0, len(order))
	for _, t := range order {
		a := by[t]
		if a.Found > 0 {
			a.OracleCalls /= a.Found
			a.OracleBytes /= a.Found
			a.ExhCalls /= a.Found
			a.ExhBytes /= a.Found
		}
		n := float64(a.N)
		a.Found /= n
		a.DirectFound /= n
		a.DirectBytes /= n
		out = append(out, *a)
	}
	return out
}

func report(w io.Writer, byType, byCover []Metrics, deltas []Delta, abst []Abstention, ex []Exploration, cov []AtomCoverage, stats []corpusStats) {
	fmt.Fprintln(w, "## Corpus")
	for _, s := range stats {
		fmt.Fprintf(w, "- world %d: %d sessions, %d messages, raw %d B, summary fields %d B; notes %d, brief %d, final %d, resolution %d; units %v; build ms %v\n",
			s.World, s.Sessions, s.Messages, s.RawBytes, s.SummaryBytes, s.WithNotes, s.WithBrief, s.WithFinal, s.WithResolved, s.Units, s.BuildMS)
	}
	if len(cov) > 0 {
		fmt.Fprintln(w, "\n## Evidence atoms also present in their session's summary fields (H1)")
		for _, c := range cov {
			fmt.Fprintf(w, "- %s: %d atoms; verbatim in summary %d (%.3f); ≥80%% of tokens in summary %d (%.3f)\n", c.Type, c.Atoms,
				c.Covered, float64(c.Covered)/float64(max(1, c.Atoms)), c.TokenCovered, float64(c.TokenCovered)/float64(max(1, c.Atoms)))
		}
	}
	fmt.Fprintln(w, "\n## Retrieval by query type")
	WriteTable(w, byType)
	if len(byCover) > 0 {
		fmt.Fprintln(w, "\n## Raw-evidence queries split by summary coverage")
		WriteTable(w, byCover)
	}
	fmt.Fprintln(w, "\n## Paired bootstrap against lc-recall (2000 resamples)")
	WriteDeltas(w, deltas)
	fmt.Fprintln(w, "\n## Abstention threshold sweep")
	fmt.Fprintln(w, "| Method | τ | FalseHit | R@1 answered | Answered |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---:|")
	for _, a := range abst {
		fmt.Fprintf(w, "| %s | %.1f | %.3f | %.3f | %.3f |\n", a.Method, a.Tau, a.FalseHit, a.R1, a.Answered)
	}
	fmt.Fprintln(w, "\n## Agent-driven exploration (recall then read_thread pages) vs one raw-log call")
	fmt.Fprintln(w, "| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, e := range ex {
		fmt.Fprintf(w, "| %s | %d | %.3f | %.2f | %.0f | %.2f | %.0f | %.3f | %.0f |\n", e.Type, e.N, e.Found, e.OracleCalls, e.OracleBytes, e.ExhCalls, e.ExhBytes, e.DirectFound, e.DirectBytes)
	}
}

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func writeJSONL[T any](path string, vs []T) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	for _, v := range vs {
		if err := enc.Encode(v); err != nil {
			f.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

type privateQuery struct {
	Query
	Atom string `json:"atom"`
}

func writePrivate(dir string, qs []Query) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	out := make([]privateQuery, len(qs))
	for i, q := range qs {
		out[i] = privateQuery{q, q.Atom}
	}
	return writeJSON(filepath.Join(dir, "queries.json"), out)
}

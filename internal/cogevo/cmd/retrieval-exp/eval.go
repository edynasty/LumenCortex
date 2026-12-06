package main

import (
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
)

// PerQuery is one query's outcome for one method.
type PerQuery struct {
	World      int      `json:"world"`
	Method     string   `json:"method"`
	Query      string   `json:"query"`
	Type       string   `json:"type"`
	Rank       int      `json:"rank"` // 1-based rank of the first gold hit, 0 when absent
	Returned   int      `json:"returned"`
	Confidence float64  `json:"confidence"`
	Bytes      int      `json:"bytes"`
	LatencyUS  int64    `json:"latencyUs"`
	HasAtom    bool     `json:"hasAtom,omitempty"`
	Covered    bool     `json:"covered,omitempty"`
	EvSnippet  bool     `json:"evSnippet,omitempty"` // a snippet/note of a gold hit holds the atom
	EvLocated  bool     `json:"evLocated,omitempty"` // a located unit of a gold hit holds the atom
	HasLatest  bool     `json:"hasLatest,omitempty"`
	Latest1    bool     `json:"latest1,omitempty"` // the top hit holds the current value
	IDs        []string `json:"ids,omitempty"`
}

// Evaluate runs every method on every query of one world.
func Evaluate(world int, ms []Method, qs []Query) []PerQuery {
	var all []PerQuery
	for _, m := range ms {
		m.Run("warm up") // the first call pays lazy allocation
		for _, q := range qs {
			start := time.Now()
			r := m.Run(q.Text)
			d := time.Since(start)
			pq := PerQuery{World: world, Method: m.Name, Query: q.ID, Type: q.Type, Returned: len(r.IDs), Confidence: r.Confidence,
				Bytes: r.Bytes(), LatencyUS: d.Microseconds(), Covered: q.Covered, IDs: r.IDs}
			for i, id := range r.IDs {
				if slices.Contains(q.Gold, id) {
					pq.Rank = i + 1
					break
				}
			}
			if q.Atom != "" && len(q.Gold) > 0 {
				pq.HasAtom = true
				pq.EvSnippet = containsAtom(r, q, func(r Result, id string) []string { return r.Snippets[id] })
				pq.EvLocated = containsAtom(r, q, func(r Result, id string) []string { return append(r.Located[id], r.Snippets[id]...) })
			}
			if q.Latest != "" {
				pq.HasLatest = true
				pq.Latest1 = len(r.IDs) > 0 && r.IDs[0] == q.Latest
			}
			all = append(all, pq)
		}
	}
	return all
}

// containsAtom reports whether evidence text of a gold hit holds the query's atom.
func containsAtom(r Result, q Query, texts func(Result, string) []string) bool {
	for _, id := range r.IDs {
		if !slices.Contains(q.Gold, id) {
			continue
		}
		for _, t := range texts(r, id) {
			if strings.Contains(corpus.Norm(t), q.Atom) {
				return true
			}
		}
	}
	return false
}

// Metrics aggregate one method over one query type (or subset).
type Metrics struct {
	Method    string  `json:"method"`
	Type      string  `json:"type"`
	N         int     `json:"n"`
	R1        float64 `json:"r1"`
	R3        float64 `json:"r3"`
	R8        float64 `json:"r8"`
	MRR       float64 `json:"mrr"`
	EvN       int     `json:"evN"`
	EvSnippet float64 `json:"evSnippet"`
	EvLocated float64 `json:"evLocated"`
	LatestN   int     `json:"latestN"`
	Latest1   float64 `json:"latest1"`
	FalseHit  float64 `json:"falseHit"` // abstention queries that returned anything
	Bytes     float64 `json:"bytes"`
	LatencyUS float64 `json:"latencyUs"`
	P95US     float64 `json:"p95Us"`
}

// Aggregate groups per-query outcomes by method and key (the query type unless key says otherwise),
// in first-seen order.
func Aggregate(pqs []PerQuery, key func(PerQuery) string) []Metrics {
	type group struct {
		m   *Metrics
		lat []int64
		pos int
	}
	groups := map[[2]string]*group{}
	var order [][2]string
	for _, pq := range pqs {
		k := [2]string{pq.Method, key(pq)}
		g := groups[k]
		if g == nil {
			g = &group{m: &Metrics{Method: pq.Method, Type: k[1]}}
			groups[k] = g
			order = append(order, k)
		}
		m := g.m
		m.N++
		m.Bytes += float64(pq.Bytes)
		g.lat = append(g.lat, pq.LatencyUS)
		if pq.Type == TypeAbstain {
			if pq.Returned > 0 {
				m.FalseHit++
			}
			continue
		}
		g.pos++
		if pq.Rank == 1 {
			m.R1++
		}
		if pq.Rank >= 1 && pq.Rank <= 3 {
			m.R3++
		}
		if pq.Rank >= 1 {
			m.R8++
			m.MRR += 1 / float64(pq.Rank)
		}
		if pq.HasAtom {
			m.EvN++
			if pq.EvSnippet {
				m.EvSnippet++
			}
			if pq.EvLocated {
				m.EvLocated++
			}
		}
		if pq.HasLatest {
			m.LatestN++
			if pq.Latest1 {
				m.Latest1++
			}
		}
	}
	out := make([]Metrics, 0, len(order))
	for _, k := range order {
		g := groups[k]
		m := *g.m
		n := float64(m.N)
		m.Bytes /= n
		if neg := m.N - g.pos; neg > 0 {
			m.FalseHit /= float64(neg)
		}
		if g.pos > 0 {
			p := float64(g.pos)
			m.R1, m.R3, m.R8, m.MRR = m.R1/p, m.R3/p, m.R8/p, m.MRR/p
		}
		if m.EvN > 0 {
			m.EvSnippet /= float64(m.EvN)
			m.EvLocated /= float64(m.EvN)
		}
		if m.LatestN > 0 {
			m.Latest1 /= float64(m.LatestN)
		}
		slices.Sort(g.lat)
		var sum int64
		for _, l := range g.lat {
			sum += l
		}
		m.LatencyUS = float64(sum) / n
		m.P95US = float64(g.lat[min(len(g.lat)-1, int(0.95*float64(len(g.lat))))])
		out = append(out, m)
	}
	return out
}

// Delta is a paired bootstrap comparison of one method against a baseline on one query type.
type Delta struct {
	Method   string  `json:"method"`
	Baseline string  `json:"baseline"`
	Type     string  `json:"type"`
	Metric   string  `json:"metric"`
	N        int     `json:"n"`
	Diff     float64 `json:"diff"`
	Lo       float64 `json:"lo"` // 2.5th percentile
	Hi       float64 `json:"hi"` // 97.5th percentile
}

// PairedBootstrap resamples queries (the same resample for both methods) to bound the difference of
// a per-query metric: hit@8 or reciprocal rank for positive types, false hit for abstention.
func PairedBootstrap(pqs []PerQuery, baseline string, resamples int, seed uint64) []Delta {
	type key struct {
		world int
		query string
	}
	val := map[string]map[string]map[key]float64{} // method -> type -> query -> value
	metricOf := map[string]string{}
	add := func(m, t string, k key, v float64) {
		if val[m] == nil {
			val[m] = map[string]map[key]float64{}
		}
		if val[m][t] == nil {
			val[m][t] = map[key]float64{}
		}
		val[m][t][k] = v
	}
	var methods, types []string
	for _, pq := range pqs {
		if !slices.Contains(methods, pq.Method) {
			methods = append(methods, pq.Method)
		}
		k := key{pq.World, pq.Query}
		switch pq.Type {
		case TypeAbstain:
			metricOf[pq.Type] = "falseHit"
			add(pq.Method, pq.Type, k, b2f(pq.Returned > 0))
		default:
			metricOf[pq.Type+":hit8"] = "hit@8"
			metricOf[pq.Type+":mrr"] = "mrr"
			add(pq.Method, pq.Type+":hit8", k, b2f(pq.Rank >= 1))
			rr := 0.0
			if pq.Rank >= 1 {
				rr = 1 / float64(pq.Rank)
			}
			add(pq.Method, pq.Type+":mrr", k, rr)
		}
	}
	for t := range metricOf {
		types = append(types, t)
	}
	sort.Strings(types)
	var out []Delta
	for _, t := range types {
		base := val[baseline][t]
		if len(base) == 0 {
			continue
		}
		keys := make([]key, 0, len(base))
		for k := range base {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(a, b int) bool {
			if keys[a].world != keys[b].world {
				return keys[a].world < keys[b].world
			}
			return keys[a].query < keys[b].query
		})
		for _, m := range methods {
			if m == baseline || len(val[m][t]) != len(base) {
				continue
			}
			diffs := make([]float64, len(keys))
			mean := 0.0
			for i, k := range keys {
				diffs[i] = val[m][t][k] - base[k]
				mean += diffs[i]
			}
			mean /= float64(len(keys))
			// Every method draws the same resamples of a type, so an interval does not depend on
			// which other methods ran or in what order.
			h := fnv.New64a()
			h.Write([]byte(t))
			rng := rand.New(rand.NewPCG(seed, h.Sum64()))
			bs := make([]float64, resamples)
			for r := range bs {
				s := 0.0
				for range keys {
					s += diffs[rng.IntN(len(keys))]
				}
				bs[r] = s / float64(len(keys))
			}
			slices.Sort(bs)
			typ, _, _ := strings.Cut(t, ":")
			out = append(out, Delta{Method: m, Baseline: baseline, Type: typ, Metric: metricOf[t], N: len(keys), Diff: mean,
				Lo: bs[int(0.025*float64(resamples))], Hi: bs[min(resamples-1, int(0.975*float64(resamples)))]})
		}
	}
	return out
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// Abstention is one point of the abstention trade-off: answering only when Confidence >= Tau.
type Abstention struct {
	Method   string  `json:"method"`
	Tau      float64 `json:"tau"`
	FalseHit float64 `json:"falseHit"` // abstention queries answered
	R1       float64 `json:"r1"`       // positive queries answered with a gold top hit
	Answered float64 `json:"answered"` // positive queries answered at all
}

// AbstentionCurve sweeps thresholds over the recorded confidences. A NoSignal method answers
// whenever it returns anything, at every threshold.
func AbstentionCurve(pqs []PerQuery, taus []float64) []Abstention {
	byMethod := map[string][]PerQuery{}
	var methods []string
	for _, pq := range pqs {
		if _, ok := byMethod[pq.Method]; !ok {
			methods = append(methods, pq.Method)
		}
		byMethod[pq.Method] = append(byMethod[pq.Method], pq)
	}
	var out []Abstention
	for _, m := range methods {
		for _, tau := range taus {
			var neg, negAns, pos, posR1, posAns float64
			for _, pq := range byMethod[m] {
				answers := pq.Returned > 0 && (pq.Confidence == NoSignal || pq.Confidence >= tau)
				if pq.Type == TypeAbstain {
					neg++
					if answers {
						negAns++
					}
					continue
				}
				pos++
				if answers {
					posAns++
					if pq.Rank == 1 {
						posR1++
					}
				}
			}
			if neg == 0 || pos == 0 {
				continue
			}
			out = append(out, Abstention{Method: m, Tau: tau, FalseHit: negAns / neg, R1: posR1 / pos, Answered: posAns / pos})
		}
	}
	return out
}

// WriteTable renders metrics as a Markdown table sorted by type, methods in run order.
func WriteTable(w io.Writer, ms []Metrics) {
	fmt.Fprintln(w, "| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |")
	fmt.Fprintln(w, "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	sorted := slices.Clone(ms)
	sort.SliceStable(sorted, func(a, b int) bool { return sorted[a].Type < sorted[b].Type })
	f := func(v float64, show bool) string {
		if !show {
			return "–"
		}
		return fmt.Sprintf("%.3f", v)
	}
	for _, m := range sorted {
		pos := m.Type != TypeAbstain
		fmt.Fprintf(w, "| %s | %s | %d | %s | %s | %s | %s | %s | %s | %s | %s | %.0f | %.0f | %.0f |\n",
			m.Type, m.Method, m.N, f(m.R1, pos), f(m.R3, pos), f(m.R8, pos), f(m.MRR, pos),
			f(m.EvSnippet, m.EvN > 0), f(m.EvLocated, m.EvN > 0), f(m.Latest1, m.LatestN > 0), f(m.FalseHit, !pos),
			m.Bytes, m.LatencyUS, m.P95US)
	}
}

// WriteDeltas renders bootstrap comparisons.
func WriteDeltas(w io.Writer, ds []Delta) {
	fmt.Fprintln(w, "| Type | Metric | Method | N | Δ vs baseline | 95% CI |")
	fmt.Fprintln(w, "|---|---|---|---:|---:|---|")
	for _, d := range ds {
		fmt.Fprintf(w, "| %s | %s | %s | %d | %+.3f | [%+.3f, %+.3f] |\n", d.Type, d.Metric, d.Method, d.N, d.Diff, d.Lo, d.Hi)
	}
}

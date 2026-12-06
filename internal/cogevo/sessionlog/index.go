package sessionlog

import (
	"math"
	"sort"
	"strings"
)

// BM25 parameters. k1 = 1.2 and b = 0.75 are the conventional defaults (Robertson & Zaragoza 2009,
// "The Probabilistic Relevance Framework: BM25 and Beyond"); EXP-001 ablates them rather than tuning
// them on its own test queries.
type BM25 struct {
	K1 float64
	B  float64
}

// DefaultBM25 is the conventional parameter setting.
var DefaultBM25 = BM25{K1: 1.2, B: 0.75}

type posting struct {
	unit int32
	tf   int32
}

// Index is an in-memory inverted index over units. Units are only ever appended (Build, Add).
type Index struct {
	Units     []Unit
	tokenizer Tokenizer
	params    BM25
	postings  map[string][]posting
	lens      []int32
	avgLen    float64
	// Tokens counts every indexed token occurrence (a size measure for EXP-001 cost reporting).
	Tokens int64
}

// Build indexes units with tokenizer t. The index keeps units without copying; a later Add copies
// them once rather than writing into the caller's backing array.
func Build(units []Unit, t Tokenizer, p BM25) *Index {
	ix := &Index{Units: units[:len(units):len(units)], tokenizer: t, params: p, postings: map[string][]posting{}, lens: make([]int32, 0, len(units))}
	ix.index(0)
	return ix
}

// Add appends units (EXP-008: a history that grows as sessions end). Postings, lengths and totals end
// up as one Build over all the units in the same order would leave them, and idf and the average
// length are read at query time, so rankings after Add equal those of that Build.
func (ix *Index) Add(units []Unit) {
	from := len(ix.Units)
	ix.Units = append(ix.Units, units...)
	ix.index(from)
}

// index adds the postings and lengths of Units[from:].
func (ix *Index) index(from int) {
	tf := map[string]int32{}
	for i := from; i < len(ix.Units); i++ {
		clear(tf)
		n := int32(0)
		Stream(ix.Units[i].Text, ix.tokenizer, func(tok string) {
			tf[tok]++
			n++
		})
		ix.lens = append(ix.lens, n)
		ix.Tokens += int64(n)
		for tok, c := range tf {
			ix.postings[tok] = append(ix.postings[tok], posting{unit: int32(i), tf: c})
		}
	}
	if len(ix.Units) > 0 {
		ix.avgLen = float64(ix.Tokens) / float64(len(ix.Units))
	}
}

// idf is the non-negative BM25 idf used by Lucene: ln(1 + (N - df + 0.5) / (df + 0.5)).
func (ix *Index) idf(df int) float64 {
	n := float64(len(ix.Units))
	return math.Log(1 + (n-float64(df)+0.5)/(float64(df)+0.5))
}

// UnitHit is one ranked unit.
type UnitHit struct {
	Unit  int
	Score float64
	// Coverage is the idf-weighted share of the query's indexed terms the unit contains (0..1). It is
	// an abstention signal, not a probability.
	Coverage float64
	// Matched are the query terms the unit contains.
	Matched []string
}

// QueryTerms are the distinct tokens of query under the index's tokenizer.
func (ix *Index) QueryTerms(query string) []string {
	return Distinct(query, ix.tokenizer)
}

// TermIDF returns the distinct query terms with their document frequency and BM25 idf. A term the
// index does not hold has df 0 and the largest idf the index can give (EXP-006 `cov-all`).
func (ix *Index) TermIDF(query string) (terms []string, df []int, idf []float64) {
	terms = ix.QueryTerms(query)
	df = make([]int, len(terms))
	idf = make([]float64, len(terms))
	for i, t := range terms {
		df[i] = len(ix.postings[t])
		idf[i] = ix.idf(df[i])
	}
	return terms, df, idf
}

// EachTerm calls f for every indexed term with its document frequency, in no fixed order.
func (ix *Index) EachTerm(f func(term string, df int)) {
	for t, ps := range ix.postings {
		f(t, len(ps))
	}
}

// Search ranks units by BM25 against query and returns the best k (all positive scores when k <= 0).
// Ties break by unit order, so results are deterministic.
func (ix *Index) Search(query string, k int) []UnitHit {
	return ix.search(query, k, false)
}

// SearchDamped ranks units in ONE single unified IDF space (ix.Units) using standard BM25 for
// units up to avgLen and monotonic log-damped length normalization above avgLen:
//
//	dl <= avgLen: norm = 1 - b + b * (dl / avgLen)                    (identical to Search)
//	dl >  avgLen: norm = 1 + b * 0.20 * ln(dl / avgLen)               (continuous, monotonic)
//
// Fixes P5-MEM-01 / OPUS-ECA-20 without creating a second incompatible passage IDF space:
// short units preserve exact standard BM25 scores and still beat verbose logs on identical terms,
// while long tool logs (20-64 KiB) matching rare + common terms across arbitrary distances are no
// longer buried by a 15-40x linear length penalty.
func (ix *Index) SearchDamped(query string, k int) []UnitHit {
	return ix.search(query, k, true)
}

func (ix *Index) search(query string, k int, logDampLong bool) []UnitHit {
	terms := ix.QueryTerms(query)
	if len(terms) == 0 || len(ix.Units) == 0 {
		return nil
	}
	scores := map[int32]float64{}
	matched := map[int32][]string{}
	idfs := make([]float64, len(terms))
	totalIDF := 0.0
	for i, term := range terms {
		ps := ix.postings[term]
		if len(ps) == 0 {
			continue
		}
		idf := ix.idf(len(ps))
		idfs[i] = idf
		totalIDF += idf
		for _, p := range ps {
			tf := float64(p.tf)
			dl := float64(ix.lens[p.unit])
			var norm float64
			if logDampLong && ix.avgLen > 0 && dl > ix.avgLen {
				norm = 1.0 + ix.params.B*0.20*math.Log(dl/ix.avgLen)
			} else {
				norm = 1 - ix.params.B + ix.params.B*dl/ix.avgLen
			}
			scores[p.unit] += idf * tf * (ix.params.K1 + 1) / (tf + ix.params.K1*norm)
			matched[p.unit] = append(matched[p.unit], term)
		}
	}
	hits := make([]UnitHit, 0, len(scores))
	weight := map[string]float64{}
	for i, term := range terms {
		weight[term] = idfs[i]
	}
	for u, s := range scores {
		cov := 0.0
		for _, term := range matched[u] {
			cov += weight[term]
		}
		if totalIDF > 0 {
			cov /= totalIDF
		}
		hits = append(hits, UnitHit{Unit: int(u), Score: s, Coverage: cov, Matched: matched[u]})
	}
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].Score != hits[b].Score {
			return hits[a].Score > hits[b].Score
		}
		return hits[a].Unit < hits[b].Unit
	})
	if k > 0 && len(hits) > k {
		hits = hits[:k]
	}
	return hits
}

// Aggregation turns unit scores into a session score.
type Aggregation string

const (
	// AggMax scores a session by its best unit (MaxP).
	AggMax Aggregation = "max"
	// AggSumTop3 sums a session's three best unit scores.
	AggSumTop3 Aggregation = "sum3"
)

// SessionHit is one ranked session with the units that support it, best first.
type SessionHit struct {
	SessionID string
	Score     float64
	Coverage  float64 // the best unit's Coverage
	Units     []UnitHit
}

// Sessions ranks sessions by aggregating unit hits and keeps at most perSession supporting units.
// It returns at most k sessions (all when k <= 0).
func (ix *Index) Sessions(query string, k int, agg Aggregation, perSession int) []SessionHit {
	units := ix.Search(query, 0)
	bySession := map[string]*SessionHit{}
	var order []string
	for _, h := range units {
		sid := ix.Units[h.Unit].SessionID
		s := bySession[sid]
		if s == nil {
			s = &SessionHit{SessionID: sid, Coverage: h.Coverage}
			bySession[sid] = s
			order = append(order, sid)
		}
		switch agg {
		case AggSumTop3:
			if len(s.Units) < 3 {
				s.Score += h.Score
			}
		default:
			if len(s.Units) == 0 {
				s.Score = h.Score
			}
		}
		if len(s.Units) < max(perSession, 3) {
			s.Units = append(s.Units, h)
		}
	}
	out := make([]SessionHit, 0, len(order))
	for _, sid := range order {
		s := bySession[sid]
		if len(s.Units) > perSession {
			s.Units = s.Units[:perSession]
		}
		out = append(out, *s)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Score != out[b].Score {
			return out[a].Score > out[b].Score
		}
		return out[a].SessionID < out[b].SessionID
	})
	if k > 0 && len(out) > k {
		out = out[:k]
	}
	return out
}

// MaxSnippetBytes bounds one snippet, as threadctx does.
const MaxSnippetBytes = 300

// snippetLead is how much text a snippet keeps before its first matched term.
const snippetLead = MaxSnippetBytes / 6

// maxProbeHits bounds the occurrences of one term a snippet considers.
const maxProbeHits = 64

// Snippet returns at most MaxSnippetBytes of a unit's text: the window that holds the most distinct
// matched terms, the earliest such window on a tie. A unit is often a tool call with its result, and
// a window at the first match would show the call while the evidence sits in the result (EXP-001
// run 1: 2 of 40 error lines shown at the first match, 40 of 40 in the unit).
func (ix *Index) Snippet(h UnitHit) string {
	text := ix.Units[h.Unit].Text
	if len(text) <= MaxSnippetBytes {
		return text
	}
	lower := strings.ToLower(text)
	if len(lower) != len(text) {
		// Case folding changed byte offsets; offsets into lower would not index text.
		return strings.ToValidUTF8(text[:MaxSnippetBytes], "")
	}
	type occ struct{ at, end, term int }
	var occs []occ
	for ti, term := range h.Matched {
		probe := strings.TrimPrefix(term, "#h:")
		if probe == "" {
			continue
		}
		for from, n := 0, 0; n < maxProbeHits; n++ {
			i := strings.Index(lower[from:], probe)
			if i < 0 {
				break
			}
			occs = append(occs, occ{from + i, from + i + len(probe), ti})
			from += i + len(probe)
		}
	}
	if len(occs) == 0 {
		return strings.ToValidUTF8(text[:MaxSnippetBytes], "")
	}
	sort.Slice(occs, func(a, b int) bool { return occs[a].at < occs[b].at })
	best, bestStart := -1, 0
	seen := make([]int, len(h.Matched))
	for i, o := range occs {
		start := max(0, o.at-snippetLead)
		if i > 0 && max(0, occs[i-1].at-snippetLead) == start {
			continue
		}
		distinct := 0
		lo := sort.Search(len(occs), func(k int) bool { return occs[k].at >= start })
		for j := lo; j < len(occs) && occs[j].at < start+MaxSnippetBytes; j++ {
			if occs[j].end <= start+MaxSnippetBytes && seen[occs[j].term] != i+1 {
				seen[occs[j].term] = i + 1
				distinct++
			}
		}
		if distinct > best {
			best, bestStart = distinct, start
		}
	}
	end := min(len(text), bestStart+MaxSnippetBytes)
	return strings.ToValidUTF8(text[bestStart:end], "")
}

package rawrecall

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

// BM25 holds conventional BM25 parameters (k1=1.2, b=0.75).
type BM25 struct {
	K1 float64
	B  float64
}

// DefaultBM25 uses standard untuned Robertson-Zaragoza defaults.
var DefaultBM25 = BM25{K1: 1.2, B: 0.75}

type posting struct {
	unit int32
	tf   int32
}

// Index is a bounded, rebuildable, in-memory inverted index over authorized visible units.
type Index struct {
	Units     []Unit
	tokenizer Tokenizer
	params    BM25
	postings  map[string][]posting
	lens      []int32
	avgLen    float64
	Tokens    int64
}

// Build constructs an in-memory inverted index over units using tokenizer t and BM25 parameters p.
func Build(units []Unit, t Tokenizer, p BM25) *Index {
	ix := &Index{
		Units:     units[:len(units):len(units)],
		tokenizer: t,
		params:    p,
		postings:  make(map[string][]posting),
		lens:      make([]int32, 0, len(units)),
	}
	ix.index(0)
	return ix
}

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

// UnitCount returns the number of indexed units.
func (ix *Index) UnitCount() int { return len(ix.Units) }

// TermCount returns the number of distinct indexed vocabulary terms.
func (ix *Index) TermCount() int { return len(ix.postings) }

// MemoryBytes estimates the resident in-memory byte footprint of the index (units + postings +
// vocabulary strings + lengths) for reproducible benchmark cost reporting.
func (ix *Index) MemoryBytes() int64 {
	var total int64
	for _, u := range ix.Units {
		total += int64(len(u.SessionID) + len(u.CallID) + len(u.Kind) + len(u.Tool) + len(u.Text))
		total += int64(len(u.ResultSeqs)*8 + 96)
	}
	total += int64(len(ix.lens) * 4)
	for tok, ps := range ix.postings {
		total += int64(len(tok) + 32 + len(ps)*8)
	}
	return total
}

// idf computes non-negative Lucene BM25 IDF: ln(1 + (N - df + 0.5) / (df + 0.5)).
func (ix *Index) idf(df int) float64 {
	n := float64(len(ix.Units))
	return math.Log(1 + (n-float64(df)+0.5)/(float64(df)+0.5))
}

// UnitHit is one ranked unit returned by BM25 search.
type UnitHit struct {
	Unit  int
	Score float64
	// Coverage is the IDF-weighted share (0..1) of ALL query terms (including unseen terms with
	// df=0) present in the unit. It is a lexical match signal, never a factual truth probability.
	Coverage float64
	Matched  []string
}

// QueryTerms returns the distinct query tokens under the index tokenizer.
func (ix *Index) QueryTerms(query string) []string {
	return Distinct(query, ix.tokenizer)
}

// Search ranks units with standard BM25. Ties break deterministically by unit order.
func (ix *Index) Search(query string, k int) []UnitHit {
	return ix.search(query, k, false)
}

// SearchDamped ranks units in one unified IDF space using standard BM25 for dl <= avgLen and
// continuous monotonic log-damped length normalization above avgLen so large tool outputs matching
// specific errors are not buried by linear length penalties.
func (ix *Index) SearchDamped(query string, k int) []UnitHit {
	return ix.search(query, k, true)
}

func (ix *Index) search(query string, k int, logDampLong bool) []UnitHit {
	terms := ix.QueryTerms(query)
	if len(terms) == 0 || len(ix.Units) == 0 {
		return nil
	}
	type accumulator struct {
		score, matchedIDF float64
		matched           []string
	}
	scores := map[int32]accumulator{}
	totalIDF := 0.0
	for _, term := range terms {
		ps := ix.postings[term]
		idf := ix.idf(len(ps))
		// Include unseen query terms (df=0) in totalIDF so Coverage honestly reflects partial match
		// on unanswerable or partially-unseen queries rather than reporting 1.0 on a single common word.
		totalIDF += idf
		if len(ps) == 0 {
			continue
		}
		for _, p := range ps {
			tf := float64(p.tf)
			dl := float64(ix.lens[p.unit])
			var norm float64
			if ix.avgLen <= 0 {
				norm = 1.0
			} else if logDampLong && dl > ix.avgLen {
				norm = 1.0 + ix.params.B*0.20*math.Log(dl/ix.avgLen)
			} else {
				norm = 1 - ix.params.B + ix.params.B*dl/ix.avgLen
			}
			a := scores[p.unit]
			a.score += idf * tf * (ix.params.K1 + 1) / (tf + ix.params.K1*norm)
			// Distinct query terms arrive in first-occurrence order. This
			// adds the same numerator in the same order as the former
			// second pass over matched terms.
			a.matchedIDF += idf
			a.matched = append(a.matched, term)
			scores[p.unit] = a
		}
	}
	hits := make([]UnitHit, 0, len(scores))
	for u, a := range scores {
		cov := a.matchedIDF
		if totalIDF > 0 {
			cov /= totalIDF
		}
		hits = append(hits, UnitHit{Unit: int(u), Score: a.score, Coverage: cov, Matched: a.matched})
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

// Aggregation selects how unit scores combine into a session score.
type Aggregation string

const (
	AggMax     Aggregation = "max"
	AggSumTop3 Aggregation = "sum3"
)

// SessionHit is one ranked session with its best supporting units.
type SessionHit struct {
	SessionID string
	Score     float64
	Coverage  float64
	Units     []UnitHit
}

// Sessions ranks sessions using standard BM25 unit search.
func (ix *Index) Sessions(query string, k int, agg Aggregation, perSession int) []SessionHit {
	return ix.aggregateSessions(ix.Search(query, 0), k, agg, perSession)
}

// SessionsDamped ranks sessions using log-damped BM25 unit search.
func (ix *Index) SessionsDamped(query string, k int, agg Aggregation, perSession int) []SessionHit {
	return ix.aggregateSessions(ix.SearchDamped(query, 0), k, agg, perSession)
}

func (ix *Index) aggregateSessions(units []UnitHit, k int, agg Aggregation, perSession int) []SessionHit {
	if perSession <= 0 {
		perSession = 1
	}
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

// MaxSnippetBytes bounds one returned evidence snippet.
const MaxSnippetBytes = 300

const (
	snippetLead  = MaxSnippetBytes / 6
	maxProbeHits = 64
)

// Snippet returns a rune-safe window of at most MaxSnippetBytes holding the most distinct matched
// query terms (earliest window on a tie), or a rune-safe leading prefix when case-folding changes
// UTF-8 byte length (e.g., Turkish İ).
func (ix *Index) Snippet(h UnitHit) string {
	return SnippetForText(ix.Units[h.Unit].Text, h.Matched)
}

// SnippetForText returns a rune-safe window of text (<= MaxSnippetBytes) holding the most distinct
// matched query terms (earliest window on a tie), or a rune-safe leading prefix when case-folding
// changes UTF-8 byte length.
func SnippetForText(text string, matched []string) string {
	if len(text) <= MaxSnippetBytes {
		return text
	}
	lower := strings.ToLower(text)
	if len(lower) != len(text) {
		return cutUTF8(text, MaxSnippetBytes)
	}
	type occ struct{ at, end, term int }
	var occs []occ
	for ti, term := range matched {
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
		return cutUTF8(text, MaxSnippetBytes)
	}
	sort.Slice(occs, func(a, b int) bool { return occs[a].at < occs[b].at })
	best, bestStart := -1, 0
	seen := make([]int, len(matched))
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
	for bestStart < len(text) && !utf8.RuneStart(text[bestStart]) {
		bestStart++
	}
	if bestStart >= len(text) {
		return cutUTF8(text, MaxSnippetBytes)
	}
	return cutUTF8(text[bestStart:], MaxSnippetBytes)
}

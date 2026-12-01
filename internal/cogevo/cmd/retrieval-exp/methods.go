package main

import (
	"encoding/json"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/threadctx"
)

// K is the result depth every method returns: recall's own maximum.
const K = threadctx.MaxRecallHits

// Result is what one method returned for one query.
type Result struct {
	IDs []string
	// Snippets is, per returned id, the evidence text the result itself shows (snippets, note texts).
	Snippets map[string][]string
	// Located is, per returned id, the full text of every unit the result points at by locator; a
	// reader opens it with one bounded read. Empty for methods without locators.
	Located map[string][]string
	// HitBytes is the JSON size of each returned hit; Overhead is the result's fixed framing.
	HitBytes map[string]int
	Overhead int
	// Confidence is the top hit's abstention signal (query coverage for lexical methods, cosine for
	// embeddings); 0 when nothing was returned, NoSignal for a method that has none (recall).
	Confidence float64
	Latency    time.Duration
}

// NoSignal marks a method that returns every positive match without an abstention score.
const NoSignal = -1.0

func newResult() Result {
	return Result{Snippets: map[string][]string{}, Located: map[string][]string{}, HitBytes: map[string]int{}}
}

// Bytes is the size of the JSON result a model would receive.
func (r Result) Bytes() int {
	n := r.Overhead
	for _, id := range r.IDs {
		n += r.HitBytes[id]
	}
	return n
}

// Method is one compared retriever.
type Method struct {
	Name string
	Run  func(q string) Result
}

var framingBytes = len(`{"context":` + `"` + threadctx.Framing + `","hits":[]}`)

// lcRecall is the shipped baseline: threadctx.Recall over the fields runtime.rankThreads reads.
func lcRecall(c *corpus.Corpus) Method {
	threads := c.Threads()
	now := c.Now()
	return Method{Name: "lc-recall", Run: func(q string) Result {
		r := newResult()
		r.Overhead = framingBytes
		for _, h := range threadctx.Recall(q, threads, now, K) {
			r.IDs = append(r.IDs, h.ID)
			if h.Snippet != "" {
				r.Snippets[h.ID] = append(r.Snippets[h.ID], h.Snippet)
			}
			for _, n := range h.Notes {
				r.Snippets[h.ID] = append(r.Snippets[h.ID], n.Text)
			}
			raw, _ := json.Marshal(h)
			r.HitBytes[h.ID] = len(raw) + 1
		}
		r.Confidence = NoSignal
		return r
	}}
}

// rawLog is a sessionlog index searched at session level with supporting locators.
func rawLog(name string, c *corpus.Corpus, g sessionlog.Granularity, t sessionlog.Tokenizer, p sessionlog.BM25, agg sessionlog.Aggregation) (Method, *sessionlog.Index) {
	ix := sessionlog.Build(c.Units(g), t, p)
	return Method{Name: name, Run: func(q string) Result {
		return rawResult(c, ix, ix.Sessions(q, K, agg, 2))
	}}, ix
}

type locHit struct {
	Loc     string `json:"loc"`
	Kind    string `json:"kind"`
	Tool    string `json:"tool,omitempty"`
	Snippet string `json:"snippet"`
}

type rawHit struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Units []locHit `json:"evidence"`
}

func rawResult(c *corpus.Corpus, ix *sessionlog.Index, hits []sessionlog.SessionHit) Result {
	r := newResult()
	r.Overhead = framingBytes
	for _, h := range hits {
		r.IDs = append(r.IDs, h.SessionID)
		rh := rawHit{ID: h.SessionID, Title: c.ByID[h.SessionID].Thread.Title()}
		for _, uh := range h.Units {
			u := ix.Units[uh.Unit]
			sn := ix.Snippet(uh)
			r.Snippets[h.SessionID] = append(r.Snippets[h.SessionID], sn)
			r.Located[h.SessionID] = append(r.Located[h.SessionID], u.Text)
			rh.Units = append(rh.Units, locHit{Loc: u.Locator(), Kind: string(u.Kind), Tool: u.Tool, Snippet: sn})
		}
		raw, _ := json.Marshal(rh)
		r.HitBytes[h.SessionID] = len(raw) + 1
	}
	if len(hits) > 0 {
		r.Confidence = hits[0].Coverage
	}
	return r
}

// fused fuses the session rankings of methods by reciprocal rank fusion. A fused hit shows the
// evidence of every component that returned it; its size is the largest component entry for it.
func fused(name string, k float64, ms ...Method) Method {
	return Method{Name: name, Run: func(q string) Result {
		results := make([]Result, len(ms))
		lists := make([][]string, len(ms))
		for i, m := range ms {
			results[i] = m.Run(q)
			lists[i] = results[i].IDs
		}
		r := newResult()
		r.Overhead = framingBytes
		for _, f := range sessionlog.RRF(k, lists...) {
			if len(r.IDs) == K {
				break
			}
			r.IDs = append(r.IDs, f.ID)
			for _, res := range results {
				r.Snippets[f.ID] = append(r.Snippets[f.ID], res.Snippets[f.ID]...)
				r.Located[f.ID] = append(r.Located[f.ID], res.Located[f.ID]...)
				r.HitBytes[f.ID] = max(r.HitBytes[f.ID], res.HitBytes[f.ID])
			}
		}
		r.Confidence = NoSignal
		for _, res := range results {
			r.Confidence = max(r.Confidence, res.Confidence)
		}
		return r
	}}
}

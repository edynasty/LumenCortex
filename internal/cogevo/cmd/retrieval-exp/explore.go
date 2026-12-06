package main

import (
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// Exploration simulates the agent-driven path that exists today: recall names threads, and the agent
// pages each one's transcript with read_thread(transcript=true) until the evidence is on a page. The
// page model follows runtime/transcript.go: at most 40 messages and 32 KiB per page, newest first,
// each message cut to 4 KiB, 64 bytes of framing per message. It does not keep tool-call groups
// whole, so page boundaries are approximate.
//
// Two stopping policies bound a real agent:
//   - oracle: the agent skips non-gold hits for free and stops on the page that shows the evidence
//     (a lower bound on cost);
//   - exhaustive: the agent reads every page of each hit ranked above the gold one before it reaches
//     the gold thread (an upper bound for an agent that cannot tell from recall's snippet).
type Exploration struct {
	Type        string  `json:"type"`
	N           int     `json:"n"`
	Found       float64 `json:"found"`       // evidence reached through recall's hits
	OracleCalls float64 `json:"oracleCalls"` // mean tool calls, found queries only
	OracleBytes float64 `json:"oracleBytes"`
	ExhCalls    float64 `json:"exhaustiveCalls"`
	ExhBytes    float64 `json:"exhaustiveBytes"`
	// Direct is one raw-log call: the share whose result located the evidence and its mean size.
	DirectFound float64 `json:"directFound"`
	DirectBytes float64 `json:"directBytes"`
}

const (
	pageMessages = 40
	pageBytes    = 32 << 10
	messageBytes = 4 << 10
	messageFrame = 64
)

type page struct {
	bytes int
	texts []string
}

func pages(s *corpus.Session) []page {
	texts := make([]string, len(s.Msgs))
	for i, m := range s.Msgs {
		text := m.Content
		for _, c := range m.ToolCalls {
			text += "\n" + c.Name + " " + sessionlog.ArgsText(c.Arguments)
		}
		if len(text) > messageBytes {
			text = strings.ToValidUTF8(text[:messageBytes], "")
		}
		texts[i] = text
	}
	var out []page
	cur := page{}
	count := 0
	for i := len(texts) - 1; i >= 0; i-- {
		b := len(texts[i]) + messageFrame
		if count == pageMessages || (count > 0 && cur.bytes+b > pageBytes) {
			out = append(out, cur)
			cur, count = page{}, 0
		}
		cur.bytes += b
		cur.texts = append(cur.texts, texts[i])
		count++
	}
	if count > 0 {
		out = append(out, cur)
	}
	return out
}

// Explore runs the simulation for atom-bearing positive queries with recall as the locator and
// direct as the one-call raw-log alternative.
func Explore(c *corpus.Corpus, qs []Query, recall, direct Method) []Exploration {
	cache := map[string][]page{}
	pagesOf := func(id string) []page {
		if p, ok := cache[id]; ok {
			return p
		}
		p := pages(c.ByID[id])
		cache[id] = p
		return p
	}
	byType := map[string]*Exploration{}
	var order []string
	for _, q := range qs {
		if q.Atom == "" || len(q.Gold) == 0 {
			continue
		}
		e := byType[q.Type]
		if e == nil {
			e = &Exploration{Type: q.Type}
			byType[q.Type] = e
			order = append(order, q.Type)
		}
		e.N++
		r := recall.Run(q.Text)
		calls, bytes := 1, r.Bytes()
		exhCalls, exhBytes := 1, r.Bytes()
		found := false
		for _, id := range r.IDs {
			ps := pagesOf(id)
			gold := slices.Contains(q.Gold, id)
			for _, p := range ps {
				exhCalls++
				exhBytes += p.bytes
				if gold {
					calls++
					bytes += p.bytes
				}
				if gold && pageHolds(p, q.Atom) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if found {
			e.Found++
			e.OracleCalls += float64(calls)
			e.OracleBytes += float64(bytes)
			e.ExhCalls += float64(exhCalls)
			e.ExhBytes += float64(exhBytes)
		}
		d := direct.Run(q.Text)
		if containsAtom(d, q, func(r Result, id string) []string { return append(r.Located[id], r.Snippets[id]...) }) {
			e.DirectFound++
		}
		e.DirectBytes += float64(d.Bytes())
	}
	out := make([]Exploration, 0, len(order))
	for _, typ := range order {
		e := byType[typ]
		if e.Found > 0 {
			e.OracleCalls /= e.Found
			e.OracleBytes /= e.Found
			e.ExhCalls /= e.Found
			e.ExhBytes /= e.Found
		}
		n := float64(e.N)
		e.Found /= n
		e.DirectFound /= n
		e.DirectBytes /= n
		out = append(out, *e)
	}
	return out
}

func pageHolds(p page, atom string) bool {
	for _, t := range p.texts {
		if strings.Contains(corpus.Norm(t), atom) {
			return true
		}
	}
	return false
}

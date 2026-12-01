package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// The embedding baseline is computed outside Go (embed.py, a local ONNX model, no network model
// calls) from files this program exports; Go only does the search, so every method shares one
// evaluation loop.

type exportLine struct {
	I    int    `json:"i"`
	Text string `json:"text"`
}

// ExportForEmbedding writes the exchange units and the query texts embed.py reads.
func ExportForEmbedding(dir string, units []sessionlog.Unit, qs []Query) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	write := func(name string, texts []string) error {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		w := bufio.NewWriter(f)
		enc := json.NewEncoder(w)
		for i, t := range texts {
			if err := enc.Encode(exportLine{i, t}); err != nil {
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
	ut := make([]string, len(units))
	for i, u := range units {
		ut[i] = u.Text
	}
	qt := make([]string, len(qs))
	for i, q := range qs {
		qt[i] = q.Text
	}
	if err := write("units.jsonl", ut); err != nil {
		return err
	}
	return write("queries.jsonl", qt)
}

type embedMeta struct {
	Model     string `json:"model"`
	Dim       int    `json:"dim"`
	Chunks    int    `json:"chunks"`
	Queries   int    `json:"queries"`
	ChunkChar int    `json:"chunk_chars"`
	MaxChunks int    `json:"max_chunks"`
}

// Embeddings are unit-chunk and query vectors, L2-normalized.
type Embeddings struct {
	Meta      embedMeta
	ChunkUnit []int32
	Chunks    [][]float32
	Queries   map[string][]float32 // by query text
}

// LoadEmbeddings reads embed.py's output for the exported queries qs.
func LoadEmbeddings(dir string, qs []Query) (*Embeddings, error) {
	var e Embeddings
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &e.Meta); err != nil {
		return nil, err
	}
	if e.Meta.Queries != len(qs) {
		return nil, fmt.Errorf("embeddings hold %d queries, the query set has %d: re-export", e.Meta.Queries, len(qs))
	}
	ids, err := os.ReadFile(filepath.Join(dir, "chunk_unit.i32"))
	if err != nil {
		return nil, err
	}
	e.ChunkUnit = make([]int32, len(ids)/4)
	for i := range e.ChunkUnit {
		e.ChunkUnit[i] = int32(binary.LittleEndian.Uint32(ids[4*i:]))
	}
	vecs, err := readVectors(filepath.Join(dir, "chunks.f32"), e.Meta.Dim)
	if err != nil {
		return nil, err
	}
	if len(vecs) != len(e.ChunkUnit) {
		return nil, fmt.Errorf("%d chunk vectors for %d chunk ids", len(vecs), len(e.ChunkUnit))
	}
	e.Chunks = vecs
	qv, err := readVectors(filepath.Join(dir, "queries.f32"), e.Meta.Dim)
	if err != nil {
		return nil, err
	}
	e.Queries = map[string][]float32{}
	for i, q := range qs {
		e.Queries[q.Text] = qv[i]
	}
	return &e, nil
}

func readVectors(path string, dim int) ([][]float32, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	n := len(raw) / (4 * dim)
	out := make([][]float32, n)
	for i := range n {
		v := make([]float32, dim)
		var norm float64
		for j := range dim {
			v[j] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*(i*dim+j):]))
			norm += float64(v[j]) * float64(v[j])
		}
		if norm > 0 {
			inv := float32(1 / math.Sqrt(norm))
			for j := range v {
				v[j] *= inv
			}
		}
		out[i] = v
	}
	return out, nil
}

// embedding ranks sessions by their best unit, a unit by its best chunk (cosine). ix must index the
// exported units; it supplies locators and snippets.
func embedding(name string, c *corpus.Corpus, ix *sessionlog.Index, e *Embeddings) Method {
	units := ix.Units
	return Method{Name: name, Run: func(q string) Result {
		qv, ok := e.Queries[q]
		if !ok {
			return newResult()
		}
		best := map[int32]float32{}
		for i, v := range e.Chunks {
			var dot float32
			for j := range v {
				dot += v[j] * qv[j]
			}
			u := e.ChunkUnit[i]
			if s, ok := best[u]; !ok || dot > s {
				best[u] = dot
			}
		}
		type us struct {
			u int32
			s float32
		}
		ranked := make([]us, 0, len(best))
		for u, s := range best {
			ranked = append(ranked, us{u, s})
		}
		sort.Slice(ranked, func(a, b int) bool {
			if ranked[a].s != ranked[b].s {
				return ranked[a].s > ranked[b].s
			}
			return ranked[a].u < ranked[b].u
		})
		bySession := map[string]*sessionlog.SessionHit{}
		var hits []sessionlog.SessionHit
		var order []string
		for _, r := range ranked {
			sid := units[r.u].SessionID
			h := bySession[sid]
			if h == nil {
				if len(order) == K {
					continue
				}
				h = &sessionlog.SessionHit{SessionID: sid, Score: float64(r.s), Coverage: float64(r.s)}
				bySession[sid] = h
				order = append(order, sid)
			}
			if len(h.Units) < 2 {
				// Matched terms let Snippet center on a query word when one occurs.
				h.Units = append(h.Units, sessionlog.UnitHit{Unit: int(r.u), Score: float64(r.s), Matched: ix.QueryTerms(q)})
			}
		}
		for _, sid := range order {
			hits = append(hits, *bySession[sid])
		}
		return rawResult(c, ix, hits)
	}}
}

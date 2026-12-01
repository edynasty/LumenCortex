package sessionlog

import "sort"

// RRFK is the reciprocal-rank-fusion constant of Cormack, Clarke & Buettcher (SIGIR 2009,
// "Reciprocal Rank Fusion outperforms Condorcet and individual rank learning methods"), who found
// k = 60 robust without tuning. EXP-001 uses it as published and does not ablate it.
const RRFK = 60.0

// Fused is one id with its fused score.
type Fused struct {
	ID    string
	Score float64
}

// RRF fuses ranked id lists: score(id) = sum over lists of 1/(k + rank), rank starting at 1. An id
// absent from a list contributes nothing for it. Ties break by id.
func RRF(k float64, lists ...[]string) []Fused {
	score := map[string]float64{}
	for _, list := range lists {
		for i, id := range list {
			score[id] += 1 / (k + float64(i+1))
		}
	}
	out := make([]Fused, 0, len(score))
	for id, s := range score {
		out = append(out, Fused{id, s})
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Score != out[b].Score {
			return out[a].Score > out[b].Score
		}
		return out[a].ID < out[b].ID
	})
	return out
}

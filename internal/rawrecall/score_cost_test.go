package rawrecall

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestScoreAccumulatorEquivalence(t *testing.T) {
	units := []Unit{
		{SessionID: "b", Text: "alpha beta alpha"},
		{SessionID: "a", Text: "alpha beta alpha"},
		{SessionID: "a", Text: "alpha gamma"},
		{SessionID: "a", Text: strings.Repeat("ordinary log line ", 40) + " alpha beta errorToken 配置解析"},
		{SessionID: "b", Text: "beta errorToken"},
		{SessionID: "c", Text: "gamma alone"},
	}
	type observation struct {
		Units    []UnitHit
		Snippets []string
		Max      []SessionHit
		Sum3     []SessionHit
	}
	var observations []observation
	for _, tokenizer := range []Tokenizer{TokensLC, TokensCode} {
		ix := Build(units, tokenizer, DefaultBM25)
		for _, query := range []string{"alpha beta missingword alpha", "errorToken 配置解析", "gamma", "not presentword", "the and of"} {
			for _, k := range []int{0, 1, 3, 9} {
				for _, damped := range []bool{false, true} {
					search, sessions := ix.Search, ix.Sessions
					if damped {
						search, sessions = ix.SearchDamped, ix.SessionsDamped
					}
					o := observation{Units: search(query, k), Max: sessions(query, k, AggMax, 1), Sum3: sessions(query, k, AggSumTop3, 3)}
					for _, h := range o.Units {
						o.Snippets = append(o.Snippets, ix.Snippet(h))
					}
					observations = append(observations, o)
				}
			}
		}
		// Independently check exact tied unit order and the unseen-term
		// denominator. The golden below also freezes all score values.
		tied := Build(units[:2], tokenizer, DefaultBM25).Search("alpha beta missingword", 0)
		if len(tied) != 2 || tied[0].Unit != 0 || tied[1].Unit != 1 ||
			tied[0].Score != tied[1].Score || tied[0].Coverage <= 0 || tied[0].Coverage >= 1 ||
			strings.Join(tied[0].Matched, ",") != "alpha,beta" {
			t.Fatalf("tie/coverage witness: %+v", tied)
		}
	}
	exact, err := json.Marshal(observations)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("native exact observation digest %x", sha256.Sum256(exact))
	// math.Log may differ at the last bits across native architectures.
	// The portable golden normalizes scores to 1e-9 while preserving every
	// rank, term, snippet, empty shape and aggregate.
	round := func(v float64) float64 { return math.Round(v*1e9) / 1e9 }
	roundUnits := func(hits []UnitHit) {
		for i := range hits {
			hits[i].Score = round(hits[i].Score)
			hits[i].Coverage = round(hits[i].Coverage)
		}
	}
	roundSessions := func(hits []SessionHit) {
		for i := range hits {
			hits[i].Score = round(hits[i].Score)
			hits[i].Coverage = round(hits[i].Coverage)
			roundUnits(hits[i].Units)
		}
	}
	for i := range observations {
		roundUnits(observations[i].Units)
		roundSessions(observations[i].Max)
		roundSessions(observations[i].Sum3)
	}
	raw, err := json.Marshal(observations)
	if err != nil {
		t.Fatal(err)
	}
	const want = "4d1f75e985f82aa736ed99ade9c2cbf3b78f0372a15a53b9bcdcefe4526069b8"
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != want {
		t.Fatalf("score equivalence: got %s want %s", got, want)
	}
}

func BenchmarkScoreAccumulator(b *testing.B) {
	const count = 4000
	units := make([]Unit, count)
	for i := range units {
		text := strings.Repeat("common alpha beta ordinary ", i%7+1)
		if i%3 == 0 {
			text += "gamma delta errorToken"
		}
		if i%257 == 0 {
			text += " raremarker"
		}
		units[i] = Unit{SessionID: fmt.Sprintf("session-%03d", i%100), Text: text}
	}
	ix := Build(units, TokensCode, DefaultBM25)
	for _, tc := range []struct {
		name, query string
	}{
		{"dense", "common alpha beta gamma delta missingword"},
		{"sparse", "raremarker missingword"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				got := ix.SessionsDamped(tc.query, 8, AggMax, 3)
				if len(got) != 8 {
					b.Fatalf("unexpected result length %d", len(got))
				}
			}
		})
	}
}

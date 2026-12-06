package main

import (
	"math"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

func TestSignalsCoverageOverAllTerms(t *testing.T) {
	ix := sessionlog.Build([]sessionlog.Unit{
		{SessionID: "s1", FirstSeq: 1, LastSeq: 1, Kind: sessionlog.KindResult, Text: "build failed with error alpha"},
		{SessionID: "s2", FirstSeq: 1, LastSeq: 1, Kind: sessionlog.KindResult, Text: "build passed beta"},
		{SessionID: "s3", FirstSeq: 1, LastSeq: 1, Kind: sessionlog.KindResult, Text: "gamma delta"},
	}, sessionlog.TokensCode, sessionlog.DefaultBM25)

	s := signals(ix, "alpha build", []string{"s1"})
	if !s.Hit || s.GoldRank != 1 || math.Abs(s.CovKnown-1) > 1e-12 || math.Abs(s.CovAll-1) > 1e-12 || !s.Rare || s.Unseen {
		t.Fatalf("known terms: %+v", s)
	}
	// A term the corpus never holds leaves cov-known at 1 (EXP-006 §0) but lowers cov-all, and as the
	// rarest term it fails rare+cov.
	s = signals(ix, "alpha build zzunseenzz", []string{"s1"})
	if !s.Unseen || math.Abs(s.CovKnown-1) > 1e-12 || s.CovAll >= 1 || s.CovAll <= 0 || s.Rare {
		t.Fatalf("unseen term: %+v", s)
	}
	// idf over 3 units: alpha (df 1) 0.98, build (df 2) 0.47, the unseen term ln(8) = 2.08 -> cov-all 0.41.
	for _, r := range []rule{{"cov-known", 1}, {"cov-all", 0.4}} {
		if !r.pass(s) {
			t.Fatalf("%v should pass %+v", r, s)
		}
	}
	for _, r := range []rule{{"cov-all", 0.5}, {"rare+cov", 0}} {
		if r.pass(s) {
			t.Fatalf("%v should not pass %+v", r, s)
		}
	}
	if s := signals(ix, "zzunseenzz", nil); s.Hit || (rule{"cov-known", 0}).pass(s) {
		t.Fatalf("no hit must not be answered: %+v", s)
	}
}

func TestChoose(t *testing.T) {
	ev := func(fh, ag int) ruleEval {
		return ruleEval{FalseHit: wilsonShare(fh, 10), AnsweredGold: wilsonShare(ag, 10)}
	}
	// FalseHit 0.2 is out; 1 and 2 tie on answers, so the earlier rule wins.
	if i, _ := choose([]ruleEval{ev(2, 9), ev(1, 7), ev(0, 7), ev(1, 6)}); i != 1 {
		t.Fatalf("choice %d, want 1", i)
	}
	// No rule reaches 0.10: lowest FalseHit among rules answering at least half with gold.
	if i, reason := choose([]ruleEval{ev(3, 6), ev(2, 4), ev(2, 5)}); i != 2 || reason[:8] != "fallback" {
		t.Fatalf("fallback choice %d (%s), want 2", i, reason)
	}
	if i, _ := choose([]ruleEval{ev(3, 4)}); i != -1 {
		t.Fatalf("choice %d, want none", i)
	}
}

func TestHasCue(t *testing.T) {
	for q, want := range map[string]bool{
		"the latest build":     true,
		"what is it now":       true,
		"当前配置":                 true,
		"latestness of cache":  false,
		"nowhere to be found":  false,
		"currents in the pipe": false,
	} {
		if hasCue(q) != want {
			t.Errorf("hasCue(%q) = %v", q, !want)
		}
	}
}

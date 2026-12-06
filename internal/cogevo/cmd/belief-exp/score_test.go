package main

import (
	"math"
	"strings"
	"testing"
)

func testKey(split string, arms ...string) bindKey {
	all := map[string][2][]string{ // arm -> pair ids of note 1, note 2
		"bind-2-1":   {{"p1"}, {}},
		"bind-inf-3": {{"p1", "p2", "p3"}, {"p6"}},
		"recent-3":   {{"p3", "p4", "p5"}, {"p6", "p7"}},
	}
	k := bindKey{Split: split, Arms: arms, Pairs: map[string]pairKey{}}
	for i := range 2 {
		n := bindKeyNote{Note: []string{"n1", "n2"}[i], Arms: map[string][]string{}}
		for _, a := range arms {
			n.Arms[a] = all[a][i]
			for _, id := range all[a][i] {
				k.Pairs[id] = pairKey{Note: n.Note}
			}
		}
		k.Notes = append(k.Notes, n)
	}
	return k
}

var testLabels = map[string]string{"p1": "Y", "p2": "N", "p3": "Y", "p4": "N", "p5": "N", "p6": "Y", "p7": "N"}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// Precision counts Y over every bound observation; coverage counts notes with a Y, an empty binding
// uncovered; the dev choice takes coverage only among arms at precision ≥ 0.85.
func TestScoreBindDev(t *testing.T) {
	s, err := scoreBind(testKey("dev", "bind-2-1", "bind-inf-3", "recent-3"), testLabels, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]float64{"bind-2-1": {1, 0.5}, "bind-inf-3": {0.75, 1}, "recent-3": {0.4, 1}}
	for _, a := range s.Arms {
		if w := want[a.Arm]; !near(a.Precision.Value, w[0]) || !near(a.Coverage.Value, w[1]) {
			t.Fatalf("%s: precision %v coverage %v, want %v", a.Arm, a.Precision.Value, a.Coverage.Value, w)
		}
		if a.Arm == "bind-2-1" && !near(a.VsRecent.Value, 0.6) {
			t.Fatalf("difference %v, want 0.6", a.VsRecent.Value)
		}
	}
	if s.Choice == nil || s.Choice.Arm != "bind-2-1" || !strings.HasPrefix(s.Choice.Rule, "highest coverage") {
		t.Fatalf("choice %+v", s.Choice)
	}
}

func TestScoreBindTestDecisions(t *testing.T) {
	s, err := scoreBind(testKey("test", "bind-inf-3", "recent-3"), testLabels, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.Decisions["H-BIND-1"], "FALSIFIED") || !strings.HasPrefix(s.Decisions["H-BIND-2"], "not falsified") {
		t.Fatalf("decisions %v", s.Decisions)
	}
	missing := map[string]string{"p1": "Y"}
	if _, err := scoreBind(testKey("test", "bind-inf-3", "recent-3"), missing, 1); err == nil {
		t.Fatal("a label set missing pairs must be refused")
	}
}

func TestChooseBinderFallback(t *testing.T) {
	arms := []armScore{
		{Arm: "bind-5-3", Precision: share{Value: 0.7}, Coverage: share{Value: 0.9}},
		{Arm: "bind-5-1", Precision: share{Value: 0.7}, Coverage: share{Value: 0.9}},
		{Arm: "bind-2-1", Precision: share{Value: 0.6}, Coverage: share{Value: 1}},
		{Arm: "recent-3", Precision: share{Value: 0.95}, Coverage: share{Value: 1}},
	}
	if c := chooseBinder(arms); c.Arm != "bind-5-1" || !strings.HasPrefix(c.Rule, "no arm") {
		t.Fatalf("choice %+v, want bind-5-1 by the fallback", c)
	}
}

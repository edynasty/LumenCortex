package window

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestFoldPhysicalSelection(t *testing.T) {
	rows := entries(user("before"), asst("not an anchor", "a", "b"), tool("b", "secret b"), tool("a", "secret a"),
		asst("another", "c"), tool("c", "secret c"), user("between"), asst("", "d"), tool("d", WithheldContent),
		asst("last", "e"), tool("e", "secret e"))
	rows[1].EchoTokens, rows[4].EchoTokens, rows[9].EchoTokens = 700, 300, 900
	first := Fold{From: 1, Through: 5, Revision: 21, Anchor: "frozen evidence"}
	last := Fold{From: 9, Through: 10, Revision: 17, Anchor: "last evidence"}
	partial, err := ApplyFolds(rows, []Fold{first, last})
	if err != nil {
		t.Fatal(err)
	}
	projected, err := ApplyFolds(partial, []Fold{{From: 7, Through: 8, Anchor: WithheldContent}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		rows[0],
		{Seq: 1, Through: 5, FoldRevision: 21, Msg: protocol.Message{Role: "user", Origin: protocol.OriginContextView, Content: "frozen evidence"}},
		rows[6],
		{Seq: 7, Through: 8, Msg: protocol.Message{Role: "user", Origin: protocol.OriginContextView, Content: WithheldContent}},
		{Seq: 9, Through: 10, FoldRevision: 17, Msg: protocol.Message{Role: "user", Origin: protocol.OriginContextView, Content: "last evidence"}},
	}
	if !reflect.DeepEqual(projected, want) || protocol.EndsEcho(projected[1].Msg) {
		t.Fatalf("expected only canonical anchors and unaffected rows: %+v", projected)
	}
	if rows[1].EchoTokens != 700 || rows[1].Msg.Content != "not an anchor" || rows[5].Msg.Content != "secret c" || partial[3].Msg.Role != "assistant" {
		t.Fatal("folding a candidate mutated its source")
	}
	in := Input{System: []protocol.Message{{Role: "system", Content: "fixed"}}, State: user("state"), Transcript: projected}
	built, err := Build(in, Budget{Context: 8192})
	if err != nil {
		t.Fatal(err)
	}
	if built.FirstSeq != 0 || built.LastSeq != 10 || !slices.Equal(built.Seqs, []int64{-1, -1, 0, 1, 6, 7, 9}) ||
		!slices.Equal(built.FoldRevisions, []int64{21, 17}) || built.Tokens != sumEst(built.Messages) {
		t.Fatalf("lost physical identity or charged folded echo: %+v", built)
	}
	for i, span := range [][2]int64{{-1, -1}, {-1, -1}, {0, 0}, {1, 5}, {6, 6}, {7, 8}, {9, 10}} {
		if a, b := built.PhysicalRange(i); a != span[0] || b != span[1] {
			t.Fatalf("message %d: %d..%d, want %v", i, a, b, span)
		}
	}
	for _, i := range []int{-1, len(built.Messages)} {
		if a, b := built.PhysicalRange(i); a != -1 || b != -1 {
			t.Errorf("invalid message %d claimed %d..%d", i, a, b)
		}
	}
	for seq, slot := range map[int64]int{-1: 2, 0: 3, 1: 4, 3: 4, 5: 4, 6: 5, 8: 6, 9: 7, 10: 7, 11: 7} {
		if got := built.IndexAfter(seq); got != slot {
			t.Errorf("after %d: slot %d, want %d", seq, got, slot)
		}
	}
	in.Hold = &Hold{Start: 8, Floor: 8}
	held, err := Build(in, Budget{Context: 8192})
	if err != nil || held.FirstSeq != 7 || held.LastSeq != 10 || !slices.Equal(held.FoldRevisions, []int64{17}) || !slices.Equal(held.Seqs, []int64{-1, -1, 7, 9}) {
		t.Fatalf("held start split a tombstone or admitted an evicted fold: %+v, %v", held, err)
	}
	// A forced half-budget cut would discard the first fold. Its interior
	// floor must retain the entire interval when the full suffix fits.
	in.Hold = &Hold{Start: 0, Floor: 3}
	cut, err := Build(in, Budget{Context: built.Tokens - Estimate(rows[0].Msg)})
	if err != nil || cut.FirstSeq != 1 || cut.LastSeq != 10 || cut.Held.Floor != 4 || cut.Dropped != 1 {
		t.Fatalf("lost floor in fold: %+v, %v", cut, err)
	}
}

func TestApplyFoldsRejectsPartialAndProtectedCoverage(t *testing.T) {
	base := entries(asst("", "a", "b"), tool("a", "ok"), tool("b", "ok"), asst("", "c"), tool("c", "ok"))
	f := Fold{From: 0, Through: 2, Revision: 1, Anchor: "ok"}
	last := Fold{From: 3, Through: 4, Revision: 2, Anchor: "more"}
	for name, folds := range map[string][]Fold{
		"starts on result": {{1, 2, 1, "bad"}}, "ends within calls": {{0, 1, 1, "bad"}},
		"right partial": {{3, 5, 1, "bad"}}, "second partial": {f, {3, 6, 2, "bad"}},
		"overlap": {f, {2, 4, 2, "bad"}}, "unsorted": {last, f}, "duplicate": {f, f},
		"reversed": {{2, 1, 1, "bad"}}, "negative": {{-1, 2, 1, "bad"}},
		"unversioned": {{0, 2, 0, "unsafe"}}, "bad revision": {{0, 2, -1, "bad"}},
		"not withdrawn": {{0, 2, 1, WithheldContent}}, "blank": {{0, 2, 1, " "}},
		"oversized": {{0, 2, 1, strings.Repeat("a", 1025)}}, "invalid utf8": {{0, 2, 1, "\xff"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := ApplyFolds(base, folds); err == nil || got != nil {
				t.Fatalf("partial projection escaped: %+v, %v", got, err)
			}
		})
	}
	for name, change := range map[string]func([]Entry){
		"withheld":     func(r []Entry) { r[2].Msg = Withhold(r[2].Msg) },
		"image":        func(r []Entry) { r[1].Msg.Images = []protocol.Image{{Data: "image"}} },
		"interrupted":  func(r []Entry) { r[1].Msg.Origin = protocol.OriginToolInterrupted },
		"orphan tail":  func(r []Entry) { r[4].Msg.ToolCallID = "missing" },
		"gap in group": func(r []Entry) { r[1].Seq++ },
		"gap at tail":  func(r []Entry) { r[4].Seq++ },
	} {
		t.Run(name, func(t *testing.T) {
			r := slices.Clone(base)
			change(r)
			if got, err := ApplyFolds(r, []Fold{f}); err == nil || got != nil {
				t.Fatalf("accepted invalid or unsafe transcript: %+v, %v", got, err)
			}
		})
	}
	for _, origin := range []string{"", protocol.OriginRuntimeNotice, protocol.OriginCompletionBlocked} {
		rows := append(slices.Clone(base), Entry{Seq: 5, Msg: protocol.Message{Role: "user", Origin: origin}})
		if _, err := ApplyFolds(rows, []Fold{{0, 5, 1, "bad"}}); err == nil {
			t.Errorf("covered user origin %q", origin)
		}
	}
	if _, err := ApplyFolds(base[3:], []Fold{{0, 4, 1, "bad"}}); err == nil {
		t.Fatal("accepted fold with omitted start")
	}
	if got, err := ApplyFolds(base[3:], []Fold{f, last, {5, 6, 3, "outside"}}); err != nil || !reflect.DeepEqual(got, []Entry{last.Entry()}) {
		t.Fatalf("did not skip disjoint outside intervals: %+v, %v", got, err)
	}
	if _, err := ApplyFolds([]Entry{f.Entry(), last.Entry()}, []Fold{{0, 4, 3, "nested"}}); err == nil {
		t.Fatal("replaced two existing anchors with an overlapping fold")
	}
}

func TestBuildRejectsInvalidPhysicalCoverage(t *testing.T) {
	anchor := Fold{From: 1, Through: 4, Revision: 9, Anchor: "evidence"}.Entry()
	for name, change := range map[string]func([]Entry){
		"negative":        func(r []Entry) { r[0].Seq = -1 },
		"missing":         func(r []Entry) { r[2].Seq++ },
		"overlap":         func(r []Entry) { r[2].Seq-- },
		"tail interval":   func(r []Entry) { r[2].Through = 8 },
		"tail reversed":   func(r []Entry) { r[2].Through = 3 },
		"tail revision":   func(r []Entry) { r[2].FoldRevision = 7 },
		"echo on anchor":  func(r []Entry) { r[1].EchoTokens = 5 },
		"call on anchor":  func(r []Entry) { r[1].Msg.ToolCalls = asst("", "a").ToolCalls },
		"wrong role":      func(r []Entry) { r[1].Msg.Role = "assistant" },
		"withdrawn body":  func(r []Entry) { r[1].FoldRevision = 0 },
		"missing through": func(r []Entry) { r[1].Through = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			rows := []Entry{{Seq: 0, Msg: user("before")}, anchor, {Seq: 5, Msg: user("after")}}
			change(rows)
			if _, err := Build(Input{Transcript: rows, State: user("state"), Hold: &Hold{Start: 5}}, Budget{Context: 8192}); err == nil {
				t.Fatal("accepted malformed physical ranges, including held-out rows")
			}
		})
	}
}

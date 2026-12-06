package belief

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

func call(id, tool, args, result string, o monitor.Outcome) monitor.Call {
	return monitor.Call{ID: id, Tool: tool, Args: args, Result: result, Outcome: o, Mutating: tool == "bash" || EditTools[tool]}
}

// Versions open on an accepted write, end on replacement by id or removal; refusals are classified by
// their error and inherited calls are skipped.
func TestNotesVersions(t *testing.T) {
	calls := []monitor.Call{
		call("p1", NoteWrite, "", `{"note":{"id":"n1","text":"parent"}}`, monitor.OK),
		call("1", NoteWrite, "", `{"error":"note text must be 1-512 bytes of text","deadline":{"remainingSec":3}}`, monitor.Failed),
		call("2", NoteWrite, "", `{"error":"cannot verify cited path \"x.py\": Git must be available"}`, monitor.Failed),
		call("3", NoteWrite, "", `{"note":{"id":"n1","text":"first","cites":[{"path":"a.go","blob":"b"}]},"notes":1,"max":32}`, monitor.OK),
		call("4", "bash", "command: ls", "ok", monitor.OK),
		call("5", NoteWrite, "", `{"note":{"id":"n1","text":"second"},"notes":1}`, monitor.OK),
		call("6", NoteWrite, "", `{"note":{"id":"n2","text":"other"},"notes":2}`, monitor.OK),
		call("7", NoteRemove, "", `{"removed":"n2"}`, monitor.OK),
		call("8", NoteWrite, "", `{"error":"no such note"}`, monitor.Failed),
	}
	raw := map[string]json.RawMessage{
		"2": json.RawMessage(`{"text":"t","cites":["x.py"]}`),
		"3": json.RawMessage(`{"text":"first","cites":["a.go"]}`),
		"5": json.RawMessage(`{"id":"n1","text":"second"}`),
		"7": json.RawMessage(`{"id":"n2"}`),
	}
	inherited := make([]bool, len(calls))
	inherited[0] = true
	writes, versions := Notes(calls, raw, inherited)
	var outcomes []string
	for _, w := range writes {
		outcomes = append(outcomes, WriteOutcomeNames[w.Outcome])
	}
	want := []string{"refused-length", "refused-cite", "accepted", "accepted", "accepted", "refused-other"}
	if !reflect.DeepEqual(outcomes, want) {
		t.Fatalf("outcomes %v, want %v", outcomes, want)
	}
	if !writes[1].CitesGiven || writes[2].CitesKept != 1 {
		t.Fatalf("cites: %+v", writes)
	}
	type span struct {
		id, text, by string
		from, to     int
	}
	var got []span
	for _, v := range versions {
		got = append(got, span{v.ID, v.Text, v.EndBy, v.Call, v.End})
	}
	wantV := []span{{"n1", "first", EndReplaced, 3, 5}, {"n1", "second", EndSessionEnd, 5, 9}, {"n2", "other", EndRemoved, 6, 7}}
	if !reflect.DeepEqual(got, wantV) {
		t.Fatalf("versions %+v, want %+v", got, wantV)
	}
}

func toks(texts ...string) []TokenSet {
	out := make([]TokenSet, len(texts))
	for i, s := range texts {
		out[i] = Tokens(s)
	}
	return out
}

// A token rare among the candidates outweighs common ones; MaxDF drops tokens that are not rare; ties
// go to the later candidate.
func TestBinderPrefersRareAnchors(t *testing.T) {
	ts := toks(
		"cat graphene.dat\n3565 rows comma decimal",
		"ls /app\ngraphene.dat results.json",
		"python fit.py\nG x0=1580.51 gamma=8.60",
		"ls /app\ngraphene.dat results.json",
	)
	cands := []int{10, 11, 12, 13}
	anchors := Anchors("graphene.dat: 3565 rows; G fitted at 1580.51")
	if got := (Binder{MaxDF: 0, K: 2}).Bind(anchors, cands, ts); !reflect.DeepEqual(got, []int{0, 2}) {
		t.Fatalf("bind-inf-2 = %v, want [0 2]", got)
	}
	// graphene.dat occurs in three candidates: with MaxDF 2 it no longer counts, so the listings score 0.
	if got := (Binder{MaxDF: 2, K: 3}).Bind(anchors, cands, ts); !reflect.DeepEqual(got, []int{0, 2}) {
		t.Fatalf("bind-2-3 = %v, want [0 2]", got)
	}
	tie := toks("x results.json", "y results.json")
	if got := (Binder{K: 1}).Bind(Anchors("results.json"), []int{1, 2}, tie); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("tie = %v, want the later candidate", got)
	}
	if got := Recent([]int{4, 5, 6, 7}, 3); !reflect.DeepEqual(got, []int{3, 2, 1}) {
		t.Fatalf("recent = %v", got)
	}
}

func TestParseBinder(t *testing.T) {
	for _, b := range Binders {
		got, err := ParseBinder(b.Name())
		if err != nil || got != b {
			t.Fatalf("%s: %v %v", b.Name(), got, err)
		}
	}
	for _, bad := range []string{"bind-0-1", "bind-x-1", "bind-5-0", "recent-3"} {
		if _, err := ParseBinder(bad); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
}

func TestBaseNames(t *testing.T) {
	got := BaseNames("wrote /app/fitwork/final.py and results.json; e.g. numbers 1580.51, v2.3, ../, /app/cli_tool")
	for _, want := range []string{"final.py", "results.json", "cli_tool"} {
		if !got[want] {
			t.Fatalf("%v lacks %s", got, want)
		}
	}
	for _, not := range []string{"e.g", "1580.51", "v2.3", ".."} {
		if got[not] {
			t.Fatalf("%v holds %s", got, not)
		}
	}
}

// A later successful write of a basis file triggers; a read-only call or a failed write does not; a
// re-run of a bound command with another outcome triggers as reobserve.
func TestFirstTrigger(t *testing.T) {
	calls := []monitor.Call{
		call("0", "bash", "command: python test.py", `{"exitCode":0,"stdout":"5 passed"}`, monitor.OK),
		call("1", NoteWrite, "", `{"note":{"id":"n1","text":"tests pass"}}`, monitor.OK),
		call("2", "read_file", "path: results.json", "{}", monitor.OK),
		call("3", "write_file", "path: results.json", `{"error":"denied"}`, monitor.Failed),
		call("4", "bash", "command: python test.py", `{"exitCode":1,"stdout":"1 failed"}`, monitor.Failed),
		call("5", "write_file", "path: results.json", `{"ok":true}`, monitor.OK),
	}
	basis := BaseNames("results.json holds the fit")
	tr, ok := FirstTrigger(calls, 2, len(calls), basis, []int{0})
	if !ok || tr.Index != 4 || tr.Kind != Reobserve {
		t.Fatalf("got %+v %v, want reobserve at 4", tr, ok)
	}
	tr, ok = FirstTrigger(calls, 2, len(calls), basis, nil)
	if !ok || tr.Index != 5 || tr.Kind != Touch {
		t.Fatalf("got %+v %v, want touch at 5", tr, ok)
	}
	if _, ok := FirstTrigger(calls, 2, 5, basis, nil); ok {
		t.Fatal("a failed write or a read must not trigger")
	}
}

// The excerpt shows windows around the note's anchors in text order, or the head when none occurs.
func TestExcerpt(t *testing.T) {
	text := strings.Repeat("x", 500) + " graphene.dat has 3565 rows " + strings.Repeat("y", 500) + " gamma=8.60 end"
	ex := Excerpt(text, Anchors("graphene.dat 3565 gamma"), 600)
	if !strings.Contains(ex, "graphene.dat has 3565") || !strings.Contains(ex, "gamma=8.60") || !strings.Contains(ex, " … ") {
		t.Fatalf("excerpt %q", ex)
	}
	if ex := Excerpt("abc def", Anchors("unrelated words"), 4); ex != "abc …" {
		t.Fatalf("head %q", ex)
	}
	// R4: an anchor occurs only at token boundaries, so "0x40" is found after its prefix in 0x401000.
	asm := "0x401000: sub rsp,0x8 " + strings.Repeat("z", 400) + " cmp DWORD [rsp+0x40],1"
	if ex := Excerpt(asm, Anchors("rsp+0x40 holds the flag"), 600); !strings.Contains(ex, "[rsp+0x40],1") || strings.Contains(ex, "sub rsp") {
		t.Fatalf("token boundary %q", ex)
	}
}

package runtime

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestMoveLightEmptyBeforeStorage(t *testing.T) {
	// No engine resources are available. A shake watermark without any
	// projected-away receipt is no more of a seed than an ordinary window.
	for _, in := range []agent.LightInput{
		{Paths: []string{"a.go"}, Limit: 2048},
		{Paths: []string{"a.go"}, ShakeBeforeSeq: 7, Limit: 2048},
		{FirstSeq: 8, Tools: []string{"write_file"}, Limit: 2048},
		{FoldRevisions: []int64{3}, Paths: []string{"a.go"}},
	} {
		o, err := new(Engine).moveLight(t.Context(), "s", in)
		if err != nil || o.Text != "" || len(o.Refs) != 0 || o.Fence != 0 {
			t.Fatalf("unexpected evidence for %+v: %+v, %v", in, o, err)
		}
	}
}

func TestMoveLightTwoHopSupportAndExactBudget(t *testing.T) {
	bar := session.LightFile{Path: "pkg/bar.go", Blob: "bar"}
	foo := session.LightFile{Path: "pkg/foo.go", Blob: "foo"}
	third := session.LightFile{Path: "pkg/third.go", Blob: "third"}
	in := agent.LightInput{Paths: []string{bar.Path}, Tools: []string{"write_file"}, StateRefs: []string{"ts:note:live"}}
	facts := []session.LightFact{
		{Kind: "execution", Ref: "v:lf:bridge", From: 7, Through: 8, Files: []session.LightFile{bar, foo}},
		{Kind: "fold", Ref: "v:lf:old", From: 1, Through: 4, Files: []session.LightFile{foo}, Links: []string{"execution:evicted"}, Outcome: "model label"},
		{Kind: "node", Ref: "v:lf:far", From: 5, Through: 6, Links: []string{"execution:evicted"}},
		{Kind: "execution", Ref: "v:lf:nearby", From: 9, Through: 10, Tool: "write_file", Files: []session.LightFile{third}},
		{Kind: "execution", Ref: "v:lf:current", From: 11, Through: 12, Links: []string{"ts:note:live"}, Files: []session.LightFile{bar, third}},
	}
	files := repository.FilesSnapshot{Complete: true, Files: []repository.FileState{{Path: bar.Path, Blob: bar.Blob}, {Path: foo.Path, Blob: "edited"}}}
	var previous string
	for range 2 {
		cues, paths := lightNeighborhood(in, slices.Clone(facts))
		if len(cues) != 2 || len(paths) != 2 || !slices.Contains(paths, bar.Path) || !slices.Contains(paths, foo.Path) {
			t.Fatalf("unrelated, State or third-hop file selected: cues=%+v paths=%v", cues, paths)
		}
		o := renderLight(cues, files, 2048)
		if !strings.HasPrefix(o.Text, "[Light]") || !strings.Contains(o.Text, `fold [1..4] via [7..8] "pkg/foo.go" [stale:`) ||
			strings.Contains(o.Text, "model label") || !slices.Equal(o.Refs, []string{"v:lf:old", "v:lf:bridge"}) {
			t.Fatalf("bad traversal or leaked labels: %+v", o)
		}
		if previous != "" && previous != o.Text {
			t.Fatalf("input order changed the projection: %q then %q", previous, o.Text)
		}
		previous = o.Text
		// The fold fits but there is no room to print its supporting action
		// separately. Admission must still fence both, even at the exact cap.
		one := renderLight(cues[:1], files, 2048)
		limit := window.Estimate(protocol.Message{Role: "user", Origin: protocol.OriginContextView, Content: one.Text})
		if got := renderLight(cues, files, limit); got.Text != one.Text || !slices.Equal(got.Refs, o.Refs) {
			t.Fatalf("exact fit lost pointer or bridge: %+v", got)
		}
		if got := renderLight(cues[:1], files, limit-1); got.Text != "" || len(got.Refs) != 0 {
			t.Fatalf("split a pointer or miscounted role/origin: %+v", got)
		}
		slices.Reverse(facts)
	}
}

func TestMoveLightTypedGraphEdges(t *testing.T) {
	facts := []session.LightFact{
		{Kind: "check", Ref: "v:lf:check", From: 12, Through: 13, Target: "api", Links: []string{"check:api", "unit:repair", "ts:unit:repair"}},
		{Kind: "node", Ref: "v:lf:node", From: 7, Through: 8, Links: []string{"check:api", "node:private", "symbol:handler"}},
		{Kind: "execution", Ref: "v:lf:exec", From: 3, Through: 4, Links: []string{"node:private"}},
	}
	for _, tc := range []struct {
		in   agent.LightInput
		want []string
	}{
		{agent.LightInput{Targets: []string{"unit:repair"}}, []string{"v:lf:check", "v:lf:node"}},
		{agent.LightInput{Targets: []string{"unit:repair"}, StateRefs: []string{"ts:unit:repair"}}, nil},
		{agent.LightInput{Symbols: []string{"handler"}}, []string{"v:lf:check", "v:lf:node", "v:lf:exec"}},
		{agent.LightInput{Symbols: []string{"api"}, Targets: []string{"unit:api"}}, nil},
	} {
		cues, paths := lightNeighborhood(tc.in, slices.Clone(facts))
		out := renderLight(cues, repository.FilesSnapshot{}, 2048)
		if len(paths) != 0 || !slices.Equal(out.Refs, tc.want) || strings.Contains(out.Text, "private") ||
			len(tc.want) != 0 && (!strings.Contains(out.Text, "check:api") || !strings.Contains(out.Text, "[unknown:")) {
			t.Errorf("focus=%+v: got %+v; want %v without raw graph keys", tc.in, out, tc.want)
		}
	}
}

func TestMoveLightFreshnessAgainstRecordedBlob(t *testing.T) {
	root := t.TempDir()
	gitInit(t, root)
	repo, err := repository.New(root)
	if err != nil {
		t.Fatal(err)
	}
	const name = "source.go"
	path := filepath.Join(root, name)
	put(t, path, "v1")
	file := session.LightFile{Path: name, Blob: gitBlob(t, root, name)}
	cue := lightCue{fact: &session.LightFact{Ref: "v:lf:fold", Kind: "fold", From: 4, Through: 9, Files: []session.LightFile{file}}}
	check := func(want string) {
		t.Helper()
		cut, err := lightFileCut(t.Context(), repo, []string{name})
		if err != nil {
			t.Fatal(err)
		}
		o := renderLight([]lightCue{cue}, cut, 2048)
		if !strings.Contains(o.Text, `[4..9] "source.go"`) || strings.Contains(o.Text, "[stale:") != (want == "stale") ||
			strings.Contains(o.Text, "[unknown:") != (want == "unknown") {
			t.Fatalf("freshness %q: %+v", want, o)
		}
	}
	check("unchanged")
	put(t, path, "v2")
	check("stale")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check("stale")
	cue.fact.Files[0].Blob = repository.BlobAbsent
	check("unchanged")
	put(t, path, "v1")
	check("stale")
	cue.fact.Files[0].Blob = ""
	check("unknown")
}

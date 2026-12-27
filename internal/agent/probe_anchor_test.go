package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type probeEdgeStore struct {
	*memoryStore
	paths map[string][]string
}

func (s probeEdgeStore) ProbeFilePaths(_ context.Context, ids []string) ([]string, error) {
	var paths []string
	for _, id := range ids {
		paths = append(paths, s.paths[id]...)
	}
	return paths, nil
}

func probeAnchorGroup(seq int64, callID, name string) []window.Entry {
	return []window.Entry{
		{Seq: seq, EchoTokens: 99, Msg: protocol.Message{Role: "assistant", Content: "private-assistant-body", ToolCalls: []protocol.ToolCall{
			{ID: callID, Name: name, Arguments: json.RawMessage(`{"path":"wire-only.go","content":"never-copy-arguments"}`)},
		}}},
		{Seq: seq + 1, Msg: protocol.Message{Role: "tool", ToolCallID: callID, Content: "never-copy-output"}},
	}
}

func probeAnchorWorkspace(t *testing.T) (*repository.Service, string) {
	t.Helper()
	root := t.TempDir()
	initGitRepoForTest(t, root)
	svc, err := repository.New(root)
	if err != nil {
		t.Fatal(err)
	}
	return svc, root
}

func TestFreezeProbePinsExecutionTargetsAndUnknownShellAtClose(t *testing.T) {
	ctx := t.Context()
	repo, root := probeAnchorWorkspace(t)
	before, err := repo.SnapshotFiles(ctx, []string{"main.go"})
	if err != nil || !before.Complete {
		t.Fatalf("baseline: %v, %v", before, err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package revised\n")
	write("shell.go", "package shell\n")
	write("unrelated.go", "not part of this segment")
	atClose, err := repo.SnapshotFiles(ctx, []string{"main.go", "shell.go"})
	if err != nil || !atClose.Complete {
		t.Fatalf("at close: %v, %v", atClose, err)
	}
	store := probeEdgeStore{memoryStore: &memoryStore{thoughts: map[int64]string{12: "never-copy-display"}}, paths: map[string][]string{
		"e-edit": {"main.go"}, "e-sh": {"shell.go"},
	}}
	l := Loop{Snapshots: repo, Store: store}
	close := session.ContextMark{OpenSeq: 2, From: 2, Through: 20, Goal: "test branch", Finding: "wrong target", Outcome: "refuted"}
	groups := [][]window.Entry{probeAnchorGroup(12, "call-edit", "write_file"), probeAnchorGroup(14, "call-sh", "bash")}
	execs := []session.AnsweredExecutionSummary{
		r303Exec(12, "call-edit", "e-edit", "write_file", MutationProven),
		r303Exec(14, "call-sh", "e-sh", "bash", MutationUnknown),
	}
	execs[0].FileEdgeCount, execs[1].FileEdgeCount = 1, 1
	execs[1].Coverage = session.CoveragePartial
	anchor, raw, ok := l.freezeProbe(ctx, close, groups, execs)
	if !ok {
		t.Fatal("eligible subspan was rejected")
	}
	write("main.go", "package later\n")
	var c probeCertificate
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.From != 12 || c.Through != 15 || c.Groups != 2 || c.Unknown != 1 || !c.ResidueAtClose.Partial || !c.ResidueAtClose.UnknownExternalEffects ||
		len(c.Witnesses) != 2 || c.Witnesses[0].ExecutionID != "e-edit" || c.Witnesses[0].MutationEvidence != MutationProven ||
		c.Witnesses[1].ExecutionID != "e-sh" || c.Witnesses[1].MutationEvidence != MutationUnknown {
		t.Fatalf("wrong causal evidence: %s", raw)
	}
	files := c.ResidueAtClose.Files
	if len(files) != 2 || files[0].Path != "main.go" || files[0].HeadBlob != before.Files[0].Blob || files[0].Blob != atClose.Files[0].Blob ||
		files[1].Path != "shell.go" || files[1].HeadBlob != repository.BlobAbsent || files[1].Blob != atClose.Files[1].Blob {
		t.Fatalf("wrong residue after later write: %+v", files)
	}
	for _, s := range []string{"12..15 groups=2", "outcome=refuted", "test branch", "wrong target", "ResidueAtClose", "partial=true", "shell effects unknown", "12/write_file/e-edit/proven", "14/bash/e-sh/unknown", before.Files[0].Blob, atClose.Files[0].Blob} {
		if !strings.Contains(anchor, s) {
			t.Errorf("missing %q from %s", s, anchor)
		}
	}
	for _, s := range []string{"wire-only.go", "unrelated.go", "never-copy", "private-assistant-body"} {
		if strings.Contains(anchor, s) || strings.Contains(string(raw), s) {
			t.Errorf("unrelated/private data %q entered certificate", s)
		}
	}
}

func TestFreezeProbeBoundedWitnessesAndMaskedLabels(t *testing.T) {
	repo, _ := probeAnchorWorkspace(t)
	l := Loop{Snapshots: repo, Store: probeEdgeStore{paths: map[string][]string{"last-edit": {"main.go"}}}}
	const secret = "sk-abcdefghijklmnopqrstuv"
	mark := session.ContextMark{From: 2, Through: 83, Goal: secret + "\n" + strings.Repeat("目标", 200), Finding: "Bearer abcdefghijklmnopqrst\t" + strings.Repeat("结果", 200), Outcome: "confirmed"}
	var groups [][]window.Entry
	var execs []session.AnsweredExecutionSummary
	for i := range 40 {
		seq := int64(2 + 2*i)
		id := fmt.Sprintf("ex-%032x", i)
		groups = append(groups, probeAnchorGroup(seq, id, "bash"))
		execs = append(execs, r303Exec(seq, id, id, "bash", MutationUnknown))
	}
	groups = append(groups, probeAnchorGroup(82, "edit", "write_file"))
	edit := r303Exec(82, "edit", "last-edit", "write_file", MutationProven)
	edit.FileEdgeCount = 1
	execs = append(execs, edit)
	anchor, raw, ok := l.freezeProbe(t.Context(), mark, groups, execs)
	if !ok || len(anchor) > 1024 || len(raw) > 4096 || !utf8.ValidString(anchor) || !json.Valid(raw) {
		t.Fatalf("unusable certificate: ok=%t anchor=%q witness=%s", ok, anchor, raw)
	}
	var c probeCertificate
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Witnesses) != MaxCausalProgressRefs || c.Overflow != 33 || c.Unknown != 40 || !strings.Contains(anchor, "overflow=33 unknown=40") ||
		!strings.Contains(anchor, "82/write_file/last-edit/proven") || !strings.Contains(anchor, "2/bash/"+execs[0].ExecutionID+"/unknown") {
		t.Fatalf("lost causal evidence or incorrect counts: %s", anchor)
	}
	for _, s := range []string{anchor, string(raw)} {
		if strings.Contains(s, "abcdefghijklmnop") || !strings.Contains(s, "[redacted]") || !strings.Contains(s, "目标") || !strings.Contains(s, "结果") {
			t.Fatalf("lost or unmasked labels: %s", s)
		}
	}
}

func TestFreezeProbeBindsNestedUnknownByParentAndNeverInfersAuthorship(t *testing.T) {
	repo, root := probeAnchorWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package externally_changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := Loop{Snapshots: repo, Store: probeEdgeStore{paths: map[string][]string{"nested": {"main.go"}}}}
	mark := session.ContextMark{From: 9, Through: 10, Goal: "callback", Outcome: "abandoned"}
	groups := [][]window.Entry{probeAnchorGroup(9, "parent", "eval")}
	ex := r303Exec(9, "child", "nested", "write_file", MutationUnknown)
	ex.ParentToolCallID, ex.FileEdgeCount = "parent", 1
	anchor, _, ok := l.freezeProbe(t.Context(), mark, groups, []session.AnsweredExecutionSummary{ex})
	if !ok || !strings.Contains(anchor, "9/write_file/nested/unknown") || !strings.Contains(anchor, "main.go") || strings.Contains(anchor, "proven") {
		t.Fatalf("disk difference cannot upgrade unsealed evidence: %q", anchor)
	}
	ex.ParentToolCallID = "missing"
	if _, _, ok := l.freezeProbe(t.Context(), mark, groups, []session.AnsweredExecutionSummary{ex}); ok {
		t.Fatal("bound callback to the wrong parent")
	}
}

func TestFreezeProbeRequiresEvidenceNotModelClaims(t *testing.T) {
	repo, _ := probeAnchorWorkspace(t)
	mark := session.ContextMark{From: 4, Through: 5, Goal: "read", Outcome: "abandoned"}
	l := Loop{Snapshots: repo}
	if anchor, _, ok := l.freezeProbe(t.Context(), mark, [][]window.Entry{probeAnchorGroup(4, "read", "read_file")}, nil); !ok || !strings.Contains(anchor, "no file edges") {
		t.Fatalf("clean read-only span rejected: %q", anchor)
	}
	edit := r303Exec(4, "call", "ex-edit", "write_file", MutationProven)
	edit.FileEdgeCount = 1
	groups := [][]window.Entry{probeAnchorGroup(4, "call", "write_file")}
	for _, tc := range []struct {
		name   string
		change func(*session.AnsweredExecutionSummary)
		paths  []string
	}{
		{"missing file edge", nil, nil},
		{"unsafe file edge", nil, []string{"../out"}},
		{"secret-shaped target", nil, []string{"sk-012345678901234567890"}},
		{"wrong operation", func(e *session.AnsweredExecutionSummary) { e.ToolName = "bash" }, []string{"main.go"}},
		{"wrong identity", func(e *session.AnsweredExecutionSummary) { e.ToolCallID = "other" }, []string{"main.go"}},
		{"missing identity", func(e *session.AnsweredExecutionSummary) { e.ExecutionID = "" }, []string{"main.go"}},
		{"not settled", func(e *session.AnsweredExecutionSummary) { e.Outcome = session.OutcomeAdmitted }, []string{"main.go"}},
		{"missing residue", func(e *session.AnsweredExecutionSummary) { e.FileEdgeCount = 0 }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ex := edit
			if tc.change != nil {
				tc.change(&ex)
			}
			loop := Loop{Snapshots: repo, Store: probeEdgeStore{paths: map[string][]string{ex.ExecutionID: tc.paths}}}
			if anchor, raw, ok := loop.freezeProbe(t.Context(), mark, groups, []session.AnsweredExecutionSummary{ex}); ok || anchor != "" || raw != nil {
				t.Fatalf("unsafe evidence: %q %s", anchor, raw)
			}
		})
	}
	for _, execs := range [][]session.AnsweredExecutionSummary{nil, {edit, edit}} {
		l.Store = probeEdgeStore{paths: map[string][]string{edit.ExecutionID: {"main.go"}}}
		if _, _, ok := l.freezeProbe(t.Context(), mark, groups, execs); ok {
			t.Fatalf("accepted missing or duplicate admission: %v", execs)
		}
	}
	l.Snapshots = &fakeFiles{}
	if _, _, ok := l.freezeProbe(t.Context(), mark, [][]window.Entry{probeAnchorGroup(4, "read", "read_file")}, nil); ok {
		t.Fatal("accepted an unavailable close snapshot")
	}
}

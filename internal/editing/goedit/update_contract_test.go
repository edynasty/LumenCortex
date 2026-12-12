package goedit

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/editing"
)

// PRE-01 / OPUS-V-01: only Darwin and Linux have an exchange backend.
// On unsupported platforms inspect the plan, never pretend the disk changed.
const hasExchange = runtime.GOOS == "darwin" || runtime.GOOS == "linux"

type updateView struct {
	dirSource
	planned map[string][]byte
}

func (v updateView) Read(path string) ([]byte, error) {
	if b, ok := v.planned[path]; ok {
		return b, nil
	}
	return v.dirSource.Read(path)
}

func (v updateView) text(t *testing.T, path string) string {
	t.Helper()
	b, err := v.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Exercise the real commit including GoTypes on every platform. Assert the
// publication contract separately from the semantic assertions at the call site.
func checkUpdate(t *testing.T, src dirSource, target string, engine *editing.Engine, files int, ops ...Op) updateView {
	t.Helper()
	plan, err := Plan(src, target, ops)
	if err != nil || len(plan.Changes) != files {
		t.Fatalf("plan: %v; want %d changed files, got %+v", err, files, plan.Changes)
	}
	view := updateView{dirSource: src}
	before := make(map[string]os.FileInfo)
	old := make(map[string]string)
	if !hasExchange {
		view.planned = make(map[string][]byte)
		paths, err := src.List(src.root)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			before[path], err = os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			old[path] = readFile(t, path)
		}
		for _, c := range plan.Changes {
			if before[c.Path] == nil || c.Content == nil || c.BaseRev != editing.RevOf([]byte(old[c.Path])) {
				t.Fatalf("not a revision-bound existing-file plan: %+v", c)
			}
			view.planned[c.Path] = *c.Content
		}
	}
	var rec editing.CommitReceipt
	ctx := editing.WithCommitRecorder(context.Background(), func(r editing.CommitReceipt) { rec = r })
	res, err := engine.Commit(ctx, editing.Plan{
		Actor: editing.Actor{Session: "s"}, Tool: "edit_go", Changes: plan.Changes,
		Validate: []editing.Validator{editing.GoTypes()},
	})
	if hasExchange {
		if err != nil || !rec.Committed || res.CommitState != editing.CommitStateCommitted {
			t.Fatalf("commit: %v; result=%+v receipt=%+v", err, res, rec)
		}
		for _, c := range plan.Changes {
			if c.Content == nil || readFile(t, c.Path) != string(*c.Content) {
				t.Fatalf("published bytes differ from plan: %s", c.Path)
			}
		}
		return view
	}
	if editing.CodeOf(err) != editing.CodeUnsupportedFilesystem || !strings.Contains(err.Error(), "nothing was written") ||
		rec.Committed || rec.DirtyFailure || res.CommitState != editing.CommitStatePrePublishFailure ||
		rec.State != res.CommitState || len(res.Files) != files || len(rec.Files) != files {
		t.Fatalf("want clean exchange refusal: %v; result=%+v receipt=%+v", err, res, rec)
	}
	for i, file := range res.Files {
		want := editing.PublishNotAttempted
		if i == 0 {
			want = editing.PublishUnsupported
		}
		r := rec.Files[i]
		if file.Path != filepath.Base(plan.Changes[i].Path) || file.Path != r.Path ||
			file.PublishState != want || r.PublishState != want ||
			file.Changed || file.Published || file.Verified || file.RolledBack || file.NewRev != "" ||
			r.Wrote || r.Published || r.Verified || r.RolledBack || r.NewSHA256 != "" {
			t.Fatalf("unexpected file effect: %+v %+v", file, r)
		}
	}
	entries, err := os.ReadDir(src.root)
	if err != nil || len(entries) != len(before) {
		t.Fatalf("unexpected staging residue: %v %v", entries, err)
	}
	for path, info := range before {
		after, err := os.Lstat(path)
		if err != nil || !os.SameFile(info, after) || readFile(t, path) != old[path] {
			t.Fatalf("refusal did not preserve %s: %v", path, err)
		}
	}
	return view
}

package backend

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestClassifyLSPDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		view hostapi.LSPDiagnosticsView
		want LSPDiagnosticsState
	}{
		{
			name: "not-running",
			view: hostapi.LSPDiagnosticsView{State: "not-running", Complete: true},
			want: LSPDiagNotRunning,
		},
		{
			name: "not-published without stale flag",
			view: hostapi.LSPDiagnosticsView{State: "not-published", Stale: false, Complete: true},
			want: LSPDiagNotPublished,
		},
		{
			name: "stale on not-published",
			view: hostapi.LSPDiagnosticsView{State: "not-published", Stale: true, Complete: true},
			want: LSPDiagStale,
		},
		{
			name: "stale flag overrides published",
			view: hostapi.LSPDiagnosticsView{State: "published", Stale: true, Complete: true},
			want: LSPDiagStale,
		},
		{
			name: "clean when published, complete, not omitted, empty",
			view: hostapi.LSPDiagnosticsView{State: "published", Complete: true, Omitted: false, Diagnostics: nil},
			want: LSPDiagClean,
		},
		{
			name: "not clean when published with diagnostics",
			view: hostapi.LSPDiagnosticsView{
				State:       "published",
				Complete:    true,
				Diagnostics: []hostapi.LSPDiagnosticView{{Message: "undefined: foo"}},
			},
			want: LSPDiagPublished,
		},
		{
			name: "not clean when omitted",
			view: hostapi.LSPDiagnosticsView{State: "published", Complete: true, Omitted: true},
			want: LSPDiagPublished,
		},
		{
			name: "not clean when incomplete",
			view: hostapi.LSPDiagnosticsView{State: "published", Complete: false},
			want: LSPDiagPublished,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyLSPDiagnostics(tc.view); got != tc.want {
				t.Fatalf("classifyLSPDiagnostics(%+v) = %q, want %q", tc.view, got, tc.want)
			}
		})
	}
}

func TestNormalizeLSPPath(t *testing.T) {
	root := t.TempDir()
	got, err := normalizeLSPPath(root, filepath.Join(root, "pkg", "a.go"))
	if err != nil || got != "pkg/a.go" {
		t.Fatalf("abs path: got %q err %v", got, err)
	}
	got, err = normalizeLSPPath(root, "pkg/./b.go")
	if err != nil || got != "pkg/b.go" {
		t.Fatalf("rel path: got %q err %v", got, err)
	}
	if _, err := normalizeLSPPath(root, "../escape.go"); err == nil {
		t.Fatal("expected error for escaping path")
	}
	if _, err := normalizeLSPPath(root, ""); err == nil {
		t.Fatal("expected error for empty path")
	}
}

func TestDaemonLSPFreshWorkspaceNoImplicitStart(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := context.Background()
	f.open(t)
	f.trust(t)

	if err := os.WriteFile(filepath.Join(f.ws, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	statuses, err := f.r.LSPStatus(ctx, "")
	if err != nil {
		t.Fatalf("LSPStatus: %v", err)
	}
	for _, s := range statuses {
		if s.State == "running" || s.State == "idle" {
			t.Fatalf("LSPStatus implicitly started %s: %+v", s.Language, s)
		}
	}

	// If the daemon lists at least one server matching main.go, diagnostics must report not-running
	// without starting it. If no server is configured in the isolated HOME, expect a typed NotFound.
	res, err := f.r.LSPDiagnosticsStatus(ctx, "", "main.go", "", true)
	if err != nil {
		if !isHostCode(err, hostapi.CodeNotFound) {
			t.Fatalf("LSPDiagnosticsStatus unexpected error: %v", err)
		}
		return
	}
	if res.State != LSPDiagNotRunning {
		t.Fatalf("fresh workspace diagnostics state = %q, want %q (%+v)", res.State, LSPDiagNotRunning, res)
	}

	// Verify nothing was implicitly started after querying diagnostics with syncDisk=true.
	after, err := f.r.LSPStatus(ctx, "")
	if err != nil {
		t.Fatalf("LSPStatus after diagnostics: %v", err)
	}
	for _, s := range after {
		if s.State == "running" || s.State == "idle" {
			t.Fatalf("LSPDiagnosticsStatus implicitly started %s: %+v", s.Language, s)
		}
	}

	// Stopping when nothing is running is a safe no-op.
	if err := f.r.StopLSP(ctx, ""); err != nil {
		t.Fatalf("StopLSP on fresh workspace: %v", err)
	}
}

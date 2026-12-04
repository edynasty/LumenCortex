package exp002r

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Run the real tool and snapshot paths with an inert marker. The alternate
// config contains no hook, filter, executable or external reference.
func TestSolGateGitInertControlBoundary(t *testing.T) {
	corpus, spec := opusSnapSpec(t)
	root := t.TempDir()
	ws := filepath.Join(root, "prefork")
	if _, err := MaterializeTaskWorkspace(corpus, spec, ws); err != nil {
		t.Fatal(err)
	}
	before := gtGitState(t, ws)
	rt := NewIsolatedToolRuntime("prefork", ws, filepath.Join(root, "home"), spec.ForbiddenPaths, map[string]string{"TZ": "UTC"}, nil)
	call := func(name string, args map[string]string) ToolExecutionResult {
		b, _ := json.Marshal(args)
		return rt.Execute(context.Background(), ToolCall{ID: "test", Name: name, Args: b})
	}
	marker := "[cogevo]\n\tmarker = inert-fixture-value\n"
	if r := call("write_file", map[string]string{"path": "marker.txt", "content": marker}); !r.OK {
		t.Fatal(r.Output)
	}
	for _, r := range []ToolExecutionResult{
		call("write_file", map[string]string{"path": ".git/config", "content": marker}),
		call("edit_file", map[string]string{"path": ".git/config", "old_str": "bare = false", "new_str": marker}),
		call("bash", map[string]string{"command": "printf inert-fixture-value >> .git/config"}),
	} {
		if r.OK || r.Infrastructure {
			t.Fatalf("not a valid denial: %+v", r)
		}
	}
	if !mapsEqualSnap(before, gtGitState(t, ws)) {
		t.Fatal("tool altered the Git tree")
	}

	// Out-of-band fixture edit distinguishes trusted host configuration from
	// a source config which can be read but must not be consumed by host Git.
	f, err := os.OpenFile(filepath.Join(ws, ".git", "config"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.WriteString("\n" + marker)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("fixture setup: %v %v", writeErr, closeErr)
	}
	check := func(w string) {
		t.Helper()
		v, err := openGitControlView(w)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := v.git("config", "--local", "--list"); err != nil || strings.Contains(out, "cogevo.marker") {
			v.Close()
			t.Fatalf("host Git did not use the trusted config: %v", err)
		}
		v.Close()
		if _, err := os.Stat(v.root); !os.IsNotExist(err) {
			t.Fatalf("control view not reclaimed: %v", err)
		}
		if head, _, err := queryGitHeadAndTree(w); err != nil || head != spec.InitialGitCommitSHA {
			t.Fatalf("HEAD check: %s %v", head, err)
		}
	}
	check(ws)
	snap, err := opusSnapCapture(spec, ws, filepath.Join(root, "backup"))
	if err != nil {
		t.Fatal(err)
	}
	arm := filepath.Join(root, "arm")
	if err := RestoreForkSnapshotToArm(snap, arm); err != nil {
		t.Fatal(err)
	}
	check(arm)
	if got, err := os.ReadFile(filepath.Join(arm, "marker.txt")); err != nil || string(got) != marker {
		t.Fatalf("workspace data lost: %v", err)
	}
}

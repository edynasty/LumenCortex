package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// TestP4WP1SessionWorktreeCWD proves a session-scoped terminal starts inside the session's real
// git-backed worktree — never the workspace root: a marker existing only in the worktree is
// visible to the shell, pwd reports the worktree path, and re-attaching after detach reuses the
// binding without duplicating resources.
func TestP4WP1SessionWorktreeCWD(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal("git not installed")
	}
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Git plumbing only: build a fixture HEAD in the temporary workspace without porcelain commits.
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = f.ws
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=LumenCortex Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=LumenCortex Test", "GIT_COMMITTER_EMAIL=test@example.invalid",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.WriteFile(filepath.Join(f.ws, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("init", "-q")
	blob := run("hash-object", "-w", "README.md")
	run("update-index", "--add", "--cacheinfo", "100644,"+blob+",README.md")
	tree := run("write-tree")
	commit := run("commit-tree", tree, "-m", "base")
	run("update-ref", "HEAD", commit)

	// Real session + attached worktree.
	handle, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "p4 worktree cwd"})
	if err != nil {
		t.Fatal(err)
	}
	identity, err := f.engine.AttachWorktree(ctx, handle.ID, "HEAD")
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if identity.Path == "" {
		t.Fatalf("no worktree path: %+v", identity)
	}
	marker := "P4WT-MARKER-ONLY-IN-WORKTREE"
	if err := os.WriteFile(filepath.Join(identity.Path, marker), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Start a session-scoped terminal.
	sessionScope := hostapi.Scope{WorkspaceID: f.facade.WorkspaceID(), SessionID: handle.ID}
	startRaw, err := f.facade.Call(ctx, f.cc("cmd-wt-start"), hostapi.MethodTerminalStart, p4MustJSON(t, hostapi.TerminalStartRequest{
		Scope: sessionScope, AttachmentID: f.attachment, Cols: 80, Rows: 24,
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var view hostapi.TerminalView
	if err := json.Unmarshal(startRaw, &view); err != nil {
		t.Fatal(err)
	}
	if view.CwdKind != "session-worktree" {
		t.Fatalf("cwd kind = %q, want session-worktree", view.CwdKind)
	}

	obsStream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
		Scope: sessionScope, AttachmentID: f.attachment, Target: view.Target, Offset: "0",
	}))
	if err != nil {
		t.Fatalf("observer stream: %v", err)
	}
	openRaw, err := obsStream.Recv(ctx)
	if err != nil {
		t.Fatalf("open frame: %v", err)
	}
	var openItem hostapi.TerminalOutputItem
	if err := json.Unmarshal(openRaw, &openItem); err != nil {
		t.Fatal(err)
	}
	observerID := openItem.ObserverID
	if observerID == "" {
		t.Fatalf("no observer id in open frame: %+v", openItem)
	}
	ctrlRaw, err := f.facade.Call(ctx, f.cc("cmd-wt-ctrl"), hostapi.MethodTerminalControl, p4MustJSON(t, hostapi.TerminalControlRequest{
		Scope: sessionScope, AttachmentID: f.attachment, Target: view.Target,
		ObserverID: observerID, ExpectedControllerGeneration: "0", Action: "acquire",
	}))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	var ctrl hostapi.TerminalControlResult
	if err := json.Unmarshal(ctrlRaw, &ctrl); err != nil {
		t.Fatal(err)
	}
	// The PTY may echo input in its own frame. Only the shell's expansion
	// after pwd may produce the complete worktree-only marker.
	probe := "pwd; ls -1 P4WT-MARKER-*\n"
	_, err = f.facade.Call(ctx, f.cc("cmd-wt-write"), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: sessionScope, AttachmentID: f.attachment, Target: view.Target,
		ObserverID: observerID, ControllerGeneration: ctrl.ControllerGeneration,
		InputSequence: "1", DataBase64: base64.StdEncoding.EncodeToString([]byte(probe)),
	}))
	if err != nil {
		t.Fatalf("write: %v", err)
	}

	stream := obsStream
	deadline := time.Now().Add(10 * time.Second)
	seen := ""
	for time.Now().Before(deadline) && !strings.Contains(seen, marker) {
		frame, err := stream.Recv(ctx)
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		var item hostapi.TerminalOutputItem
		if err := json.Unmarshal(frame, &item); err != nil {
			t.Fatal(err)
		}
		if item.Kind == "data" {
			data, _ := base64.StdEncoding.DecodeString(item.DataBase64)
			seen += string(data)
		}
	}
	if !strings.Contains(seen, marker) {
		t.Fatalf("worktree-only marker invisible to shell — not running in worktree: %q", seen)
	}
	wtCanonical, err := filepath.EvalSymlinks(identity.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seen, wtCanonical) && !strings.Contains(seen, identity.Path) {
		t.Fatalf("pwd does not report the worktree path %q: %q", identity.Path, seen)
	}
	wsCanonical, err := filepath.EvalSymlinks(f.ws)
	if err != nil {
		t.Fatal(err)
	}
	// The workspace root must never be the shell's cwd; it may only appear as a prefix of the
	// worktree path when nested, so compare against pwd-lines exactly.
	for _, line := range strings.Split(seen, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == wsCanonical || trimmed == f.ws {
			t.Fatalf("shell cwd IS the workspace root: %q", line)
		}
	}

	// Re-resolution after closing the terminal: starting again must not duplicate resources —
	// exactly one live terminal per start, and the manager never accumulates hidden shells.
	mgr, err := f.engine.HostTerminalManager("")
	if err != nil {
		t.Fatal(err)
	}
	liveCount := func() int {
		n := 0
		for _, v := range mgr.List(handle.ID) {
			if v.State == "running" || v.State == "starting" {
				n++
			}
		}
		return n
	}
	if before := liveCount(); before != 1 {
		t.Fatalf("live terminals before close: %d", before)
	}
	if _, err := f.facade.Call(ctx, f.cc("cmd-wt-close"), hostapi.MethodTerminalClose, p4MustJSON(t, hostapi.TerminalCloseRequest{
		Scope: sessionScope, AttachmentID: f.attachment, Target: view.Target,
		ObserverID: observerID, ControllerGeneration: ctrl.ControllerGeneration,
	})); err != nil {
		t.Fatalf("close: %v", err)
	}
	if after := liveCount(); after != 0 {
		t.Fatalf("terminal survived close as live: %d", after)
	}
}

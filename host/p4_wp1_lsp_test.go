package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

var (
	fakeLSPBuildOnce sync.Once
	fakeLSPBuildDir  string
	fakeLSPBuildPath string
	fakeLSPBuildErr  error
)

// CleanupTestArtifacts removes shared test binaries built during package host tests.
func CleanupTestArtifacts() {
	if fakeLSPBuildDir != "" {
		_ = os.RemoveAll(fakeLSPBuildDir)
	}
}

// buildFakeLSP compiles the hermetic test language server once per test binary.
func buildFakeLSP(t *testing.T) string {
	t.Helper()
	fakeLSPBuildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "lcx-host-fake-lsp-")
		if err != nil {
			fakeLSPBuildErr = err
			return
		}
		fakeLSPBuildDir = dir
		_, file, _, _ := runtime.Caller(0)
		pkgDir := filepath.Join(filepath.Dir(file), "..", "internal", "lsp")
		out := filepath.Join(dir, "fake-lsp")
		build := exec.Command("go", "build", "-o", out, "./testdata/fakeserver")
		build.Dir = pkgDir
		if raw, err := build.CombinedOutput(); err != nil {
			fakeLSPBuildErr = &os.PathError{Op: "build fake lsp server", Path: string(raw), Err: err}
			return
		}
		fakeLSPBuildPath = out
	})
	if fakeLSPBuildErr != nil {
		t.Fatalf("cannot build fake lsp server: %v", fakeLSPBuildErr)
	}
	return fakeLSPBuildPath
}

// newP4LSPFixture is a trusted fixture whose global config registers the fake server as the
// pre-registered "go" language server.
func newP4LSPFixture(t *testing.T) *p4Fixture {
	t.Helper()
	return newP4LSPFixtureArgs(t)
}

// newP4LSPFixtureArgs is newP4LSPFixture with explicit fake-server command arguments.
func newP4LSPFixtureArgs(t *testing.T, args ...string) *p4Fixture {
	t.Helper()
	fake := buildFakeLSP(t)
	f := newP4Fixture(t, true)
	// Rewrite the global config to register the fake server for language "go".
	cfgDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex")
	raw, err := os.ReadFile(filepath.Join(cfgDir, "lumencortex.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		t.Fatal(err)
	}
	if args == nil {
		args = []string{}
	}
	doc["lsp"] = map[string]any{
		"servers": map[string]any{
			"go": map[string]any{"command": fake, "args": args},
		},
	}
	updated, _ := json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(cfgDir, "lumencortex.json"), updated, 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestP4WP1LSPEndToEnd drives a real helper language server process through the facade: start,
// controlled disk sync with the exact digest, and published diagnostics bound to the version.
func TestP4WP1LSPEndToEnd(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Status before start: attach-only, nothing running.
	raw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPStatus, p4MustJSON(t, hostapi.LSPStatusRequest{
		Scope: f.scope(), AttachmentID: f.attachment,
	}))
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var status hostapi.LSPStatusView
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	goSeen := false
	for _, item := range status.Items {
		if item.Language == "go" {
			goSeen = true
			if item.State == "running" || item.State == "starting" {
				t.Fatalf("status started a server: %+v", item)
			}
		}
	}
	if !goSeen {
		t.Fatalf("registered go server missing from status: %+v", status.Items)
	}

	// Diagnostics before any server: not-running.
	diagRaw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPDiagnostics, p4MustJSON(t, hostapi.LSPDiagnosticsRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Language: "go", Path: "main.go",
	}))
	if err != nil {
		t.Fatalf("diagnostics not-running: %v", err)
	}
	var diag hostapi.LSPDiagnosticsView
	if err := json.Unmarshal(diagRaw, &diag); err != nil {
		t.Fatal(err)
	}
	if diag.State != "not-running" || len(diag.Diagnostics) != 0 {
		t.Fatalf("pre-start diagnostics: %+v", diag)
	}

	// Start the server.
	startRaw, err := f.facade.Call(ctx, f.cc("cmd-lsp-start"), hostapi.MethodLSPStart, p4MustJSON(t, hostapi.LSPStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Language: "go",
	}))
	if err != nil {
		t.Fatalf("lsp start: %v", err)
	}
	var server hostapi.LSPServerView
	if err := json.Unmarshal(startRaw, &server); err != nil {
		t.Fatal(err)
	}
	if !server.Ready || server.Target == nil || server.Target.Language != "go" {
		t.Fatalf("start view: %+v", server)
	}

	// syncDisk with a wrong digest refuses PRECONDITION_FAILED.
	_, err = f.facade.Call(ctx, f.cc("cmd-sync-bad"), hostapi.MethodLSPSyncDisk, p4MustJSON(t, hostapi.LSPSyncDiskRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target, Path: "main.go",
		ExpectedRevision: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
	}))
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("wrong digest sync: got %v, want PRECONDITION_FAILED", err)
	}

	// Correct digest sync succeeds.
	content, err := os.ReadFile(filepath.Join(f.ws, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	syncRaw, err := f.facade.Call(ctx, f.cc("cmd-sync-good"), hostapi.MethodLSPSyncDisk, p4MustJSON(t, hostapi.LSPSyncDiskRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target, Path: "main.go",
		ExpectedRevision: digest,
	}))
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	var syncResult hostapi.LSPSyncDiskResult
	if err := json.Unmarshal(syncRaw, &syncResult); err != nil {
		t.Fatal(err)
	}
	if syncResult.Revision != digest || syncResult.DocumentVersion == "" || syncResult.DocumentVersion == "0" {
		t.Fatalf("sync result: %+v", syncResult)
	}

	// Diagnostics become published with the fake server's diagnostic.
	deadline := time.Now().Add(15 * time.Second)
	for {
		diagRaw, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodLSPDiagnostics, p4MustJSON(t, hostapi.LSPDiagnosticsRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Language: "go", Path: "main.go",
		}))
		if err != nil {
			t.Fatalf("diagnostics: %v", err)
		}
		var d hostapi.LSPDiagnosticsView
		if err := json.Unmarshal(diagRaw, &d); err != nil {
			t.Fatal(err)
		}
		if d.State == "published" {
			if len(d.Diagnostics) == 0 {
				t.Fatalf("published with no diagnostics: %+v", d)
			}
			if d.Diagnostics[0].Message != "fake diagnostic" {
				t.Fatalf("diagnostic content: %+v", d.Diagnostics[0])
			}
			if d.PublishedRevision != digest {
				t.Fatalf("published revision mismatch: %+v", d)
			}
			// Coordinates must survive: fake server emits line 0 char 0..4.
			if d.Diagnostics[0].EndCharacter != 4 {
				t.Fatalf("coordinates lost: %+v", d.Diagnostics[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never published; last state %+v", d)
		}
		time.Sleep(150 * time.Millisecond)
	}

	// Stop the exact generation.
	stopRaw, err := f.facade.Call(ctx, f.cc("cmd-lsp-stop"), hostapi.MethodLSPStop, p4MustJSON(t, hostapi.LSPStopRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target,
	}))
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	var stopResult hostapi.LSPStopResult
	if err := json.Unmarshal(stopRaw, &stopResult); err != nil {
		t.Fatal(err)
	}
	if !stopResult.Stopped {
		t.Fatalf("stop result: %+v", stopResult)
	}
}

// TestP4WP1LSPPathProtection proves traversal, protected components, absolute paths and escaping
// symlinks are all refused before any read.
func TestP4WP1LSPPathProtection(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx := context.Background()
	// Start a server so the path checks are the gate under test, not server readiness.
	startRaw, err := f.facade.Call(ctx, f.cc("cmd-lsp-start-paths"), hostapi.MethodLSPStart, p4MustJSON(t, hostapi.LSPStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Language: "go",
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var server hostapi.LSPServerView
	if err := json.Unmarshal(startRaw, &server); err != nil {
		t.Fatal(err)
	}
	badDigest := "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	for i, path := range []string{"../escape", ".git/config", ".GIT/config", ".lumencortex/x", "/etc/passwd", "a/../../b", "sub/../.."} {
		_, err := f.facade.Call(ctx, f.cc("cmd-sync-path-"+string(rune('a'+i))), hostapi.MethodLSPSyncDisk, p4MustJSON(t, hostapi.LSPSyncDiskRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target, Path: path,
			ExpectedRevision: badDigest,
		}))
		code := hostapi.CodeOf(err)
		if code != hostapi.CodeInvalidArgument && code != hostapi.CodeNotFound {
			t.Fatalf("path %q: got %v, want INVALID_ARGUMENT or NOT_FOUND", path, err)
		}
	}
	// An escaping symlink inside the workspace.
	if err := os.Symlink("/etc/passwd", filepath.Join(f.ws, "escape.go")); err == nil {
		_, err := f.facade.Call(ctx, f.cc("cmd-sync-symlink"), hostapi.MethodLSPSyncDisk, p4MustJSON(t, hostapi.LSPSyncDiskRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Target: *server.Target, Path: "escape.go",
			ExpectedRevision: badDigest,
		}))
		if hostapi.CodeOf(err) != hostapi.CodeNotFound {
			t.Fatalf("escaping symlink: got %v, want NOT_FOUND", err)
		}
	}
}

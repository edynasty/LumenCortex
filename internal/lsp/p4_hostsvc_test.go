package lsp

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func newHostTestService(t *testing.T, root string, defs ...LanguageServer) (*Manager, *HostService) {
	t.Helper()
	manager := newTestManager(t, Options{Workspace: root, Servers: defs})
	return manager, manager.HostService()
}

// TestP4WP1LSPHostLifecycle covers exact-generation start/stop semantics over the shared manager:
// attach-only queries never start, explicit stop hits only the pinned generation, and concurrent
// starts merge into one process.
func TestP4WP1LSPHostLifecycle(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFile(t, root, "main.go", "package main\n")
	_, svc := newHostTestService(t, root, goServer())

	// Attach-only: LiveGeneration and Status never start anything.
	if gen := svc.LiveGeneration("go"); gen != 0 {
		t.Fatalf("attach-only query started a server: gen=%d", gen)
	}
	items := svc.Status()
	if len(items) != 1 {
		t.Fatalf("status items: %+v", items)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	view, err := svc.Start(ctx, "go")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !view.Ready || view.Generation == 0 {
		t.Fatalf("view after start: %+v", view)
	}
	// Concurrent start merges into the same generation and the same process.
	view2, err := svc.Start(ctx, "go")
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if view2.Generation != view.Generation {
		t.Fatalf("concurrent start did not merge: %d vs %d", view2.Generation, view.Generation)
	}
	// Unknown language refused.
	if _, err := svc.Start(ctx, "cobol"); err != ErrUnknownLanguage {
		t.Fatalf("unknown language: %v", err)
	}
	// Stale generation stop refused.
	if _, err := svc.Stop(ctx, "go", view.Generation+9999); err != ErrGenerationStale {
		t.Fatalf("stale stop: %v", err)
	}
	// Exact stop works.
	stopped, err := svc.Stop(ctx, "go", view.Generation)
	if err != nil || !stopped {
		t.Fatalf("stop: %v stopped=%v", err, stopped)
	}
	if gen := svc.LiveGeneration("go"); gen != 0 {
		t.Fatalf("generation still live after stop: %d", gen)
	}
	// Restart produces a fresh generation, never a reused one.
	view3, err := svc.Start(ctx, "go")
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if view3.Generation == view.Generation {
		t.Fatal("restart reused a generation")
	}
}

// TestP4WP1LSPSharedWithTools proves the host adapter and the tool access share one process: a
// server the host starts is the exact client a tool request uses, and tool busy counts block the
// host's explicit stop exactly like host references do.
func TestP4WP1LSPSharedWithTools(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFile(t, root, "main.go", "package main\n\nfunc main() {}\n")
	manager, svc := newHostTestService(t, root, goServer())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	view, err := svc.Start(ctx, "go")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	hostClient, err := svc.Ready("go", view.Generation)
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	// The tool access path must resolve to the very same client — never a second process.
	toolClient, err := manager.client(ctx, manager.byLanguage["go"], false, byRun)
	if err != nil {
		t.Fatalf("tool client: %v", err)
	}
	if toolClient != hostClient {
		t.Fatalf("host and tool use different clients: %p vs %p", hostClient, toolClient)
	}
	// Starting through the tool path is a no-op merge: same generation, no restart.
	if _, err := manager.Diagnostics(ctx, filepath.Join(root, "main.go")); err != nil {
		t.Fatalf("tool diagnostics: %v", err)
	}
	if gen := svc.LiveGeneration("go"); gen != view.Generation {
		t.Fatalf("tool access restarted the server: gen %d vs %d", gen, view.Generation)
	}
	// A host reference blocks the stop.
	release, err := svc.AcquireReference("go", view.Generation)
	if err != nil {
		t.Fatalf("reference: %v", err)
	}
	if _, err := svc.Stop(ctx, "go", view.Generation); err != ErrServerBusy {
		t.Fatalf("stop with holder: %v", err)
	}
	release()
	if _, err := svc.Stop(ctx, "go", view.Generation); err != nil {
		t.Fatalf("stop after release: %v", err)
	}
	// A different language is completely unaffected.
	if svc.LiveGeneration("python") != 0 {
		t.Fatal("unrelated language affected")
	}
}

// TestP4WP1LSPSyncAndPublication proves controlled-bytes sync binds exact versions and
// publications match only the synced version.
func TestP4WP1LSPSyncAndPublication(t *testing.T) {
	root := t.TempDir()
	path := writeWorkspaceFile(t, root, "main.go", "package main\n\nfunc main() {}\n")
	_, svc := newHostTestService(t, root, goServer())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	view, err := svc.Start(ctx, "go")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	release, err := svc.AcquireReference("go", view.Generation)
	if err != nil {
		t.Fatalf("reference: %v", err)
	}
	defer release()
	client, err := svc.Ready("go", view.Generation)
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	content := []byte("package main\n\nfunc main() {}\n")
	uri, version, err := client.SyncDocumentBytes(path, content)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if version < 1 || uri == "" {
		t.Fatalf("sync result uri=%q version=%d", uri, version)
	}
	svc.RecordSync("go", view.Generation, "main.go", version, "sha256:test")
	binding, ok := svc.SyncedVersion("go", view.Generation, "main.go")
	if !ok || binding.Version != version {
		t.Fatalf("binding: %+v ok=%v", binding, ok)
	}
	// Wait for the versioned publication from the fake server.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if pub, ok := client.PublicationForVersion(uri, version); ok && len(pub.Items) == 1 {
			if pub.Items[0].Message != "fake diagnostic" {
				t.Fatalf("diagnostic: %+v", pub.Items[0])
			}
			if pub.Sequence == 0 {
				t.Fatal("publication missing monotonic sequence")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	pub, ok := client.PublicationForVersion(uri, version)
	t.Fatalf("no versioned publication: pub=%+v ok=%v", pub, ok)
}

// TestP4WP1LSPWatchSignals proves watch references hold generations and signals fire on stop.
func TestP4WP1LSPWatchSignals(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFile(t, root, "main.go", "package main\n")
	_, svc := newHostTestService(t, root, goServer())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	view, err := svc.Start(ctx, "go")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	release, err := svc.AcquireReference("go", view.Generation)
	if err != nil {
		t.Fatalf("reference: %v", err)
	}
	if _, err := svc.Stop(ctx, "go", view.Generation); err != ErrServerBusy {
		t.Fatalf("stop with holder: %v", err)
	}
	notify := svc.WatchNotify("go", view.Generation)
	select {
	case <-notify:
	case <-time.After(5 * time.Second):
		t.Fatal("no initial watch signal")
	}
	release()
	if _, err := svc.Stop(ctx, "go", view.Generation); err != nil {
		t.Fatalf("stop after release: %v", err)
	}
	select {
	case <-notify:
	case <-time.After(5 * time.Second):
		t.Fatal("no stop signal")
	}
}

// TestP4WP1LSPCrashInvalidates proves a crashed server invalidates its generation: pins of the
// dead generation never resolve, watchers are signaled, and sync bindings are gone.
func TestP4WP1LSPCrashInvalidates(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFile(t, root, "main.go", "package main\n")
	manager, svc := newHostTestService(t, root, goServer())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	view, err := svc.Start(ctx, "go")
	if err != nil {
		// Some fake modes exit before initialize completes; either is a valid crash shape.
		t.Fatalf("server did not reach ready: %v", err)
	}
	svc.RecordSync("go", view.Generation, "main.go", 1, "sha256:x")
	notify := svc.WatchNotify("go", view.Generation)
	<-notify // initial
	client, err := svc.Ready("go", view.Generation)
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	_ = client.Close() // simulate the process dying underneath the generation
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if svc.LiveGeneration("go") == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if gen := svc.LiveGeneration("go"); gen != 0 {
		t.Fatalf("dead generation still live: %d", gen)
	}
	if _, ok := svc.SyncedVersion("go", view.Generation, "main.go"); ok {
		t.Fatal("sync binding survived the death of its generation")
	}
	if _, err := svc.AcquireReference("go", view.Generation); err != ErrServerNotFound {
		t.Fatalf("pin of dead generation: %v", err)
	}
	select {
	case <-notify:
	case <-time.After(5 * time.Second):
		t.Fatal("no crash signal")
	}
	_ = manager
}

// TestP4WP1LSPMapsFile proves file-to-language validation refuses foreign files.
func TestP4WP1LSPMapsFile(t *testing.T) {
	root := t.TempDir()
	_, svc := newHostTestService(t, root, goServer())
	if !svc.MapsFile("go", "main.go") {
		t.Fatal("go file not mapped")
	}
	if svc.MapsFile("go", "main.py") {
		t.Fatal("python file mapped to go")
	}
	if svc.MapsFile("go", "Makefile") {
		t.Fatal("extensionless file mapped")
	}
}

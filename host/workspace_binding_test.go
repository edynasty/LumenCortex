package host_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestEmbeddedFilesRemainInTheCanonicalWorkspace(t *testing.T) {
	fixture := newHarness(t, nil, harnessOptions{})
	alias := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(fixture.workspace, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	engine, err := runtime.Open(runtime.Options{Workspace: alias, RepoDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	supervisor, err := runtime.NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { supervisor.Close() })
	server, err := host.NewEmbedded(host.Config{Engine: engine, Supervisor: supervisor, Principal: host.Principal{Name: "workspace-fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	ctx := context.Background()
	client := must[*hostclient.Client](t)(hostclient.Dial(ctx, server, "workspace-fixture", "0"))
	session, err := engine.NewSession(ctx, runtime.SessionOptions{Goal: "canonical workspace"})
	if err != nil {
		t.Fatal(err)
	}
	checks := func() {
		t.Helper()
		for _, scope := range []hostapi.Scope{client.Workspace(), client.Session(session.ID)} {
			file, err := client.ReadFile(ctx, hostapi.ReadFileRequest{Scope: scope, Path: "README.md"})
			if err != nil || file.Content != "hello host\n" {
				t.Fatalf("bound workspace file (session=%q): %+v, %v", scope.SessionID, file, err)
			}
		}
	}
	checks()
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), alias); err != nil {
		t.Fatal(err)
	}
	checks()
}

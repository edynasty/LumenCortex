//go:build unix

package host_test

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestWP8R308HostFIFORevisionAndEditDiff(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	written, err := h.engine.WriteWorkspaceFileCAS(ctx, runtime.WriteWorkspaceFileRequest{Principal: "operator", Path: "target", Content: "text\n", CreateIfMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(h.workspace, "target")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(h.workspace, "target"), 0o600); err != nil {
		t.Fatal(err)
	}
	type outcome struct{ err error }
	bounded := func(label string, call func() error) error {
		t.Helper()
		ch := make(chan outcome, 1)
		go func() {
			ch <- outcome{call()}
		}()
		select {
		case got := <-ch:
			return got.err
		case <-time.After(150 * time.Millisecond):
			if f, openErr := os.OpenFile(filepath.Join(h.workspace, "target"), os.O_RDWR, 0); openErr == nil {
				defer f.Close()
			}
			select {
			case got := <-ch:
				return got.err
			case <-time.After(time.Second):
				t.Fatalf("%s remained blocked after FIFO unblock", label)
			}
		}
		return nil
	}
	err = bounded("fifo revision", func() error {
		_, err := h.client.WP8FilesRevision(ctx, hostapi.WP8FilesRevisionRequest{Scope: h.client.Workspace(), Path: "target"})
		return err
	})
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("fifo revision = %v, want INVALID_ARGUMENT", err)
	}
	err = bounded("fifo editDiff", func() error {
		_, err := h.client.WP8FilesEditDiff(ctx, hostapi.WP8FilesEditDiffRequest{Scope: h.client.Workspace(), Path: "target", BeforeRev: written.Revision})
		return err
	})
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("fifo editDiff = %v, want INVALID_ARGUMENT", err)
	}
}

// TestWP8R305StorageWithoutConfig proves the storage health read never opens the
// workspace configuration: the file is a FIFO that would block any reader forever.
func TestWP8R305StorageWithoutConfig(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	cfgPath := filepath.Join(h.workspace, "lumencortex.json")
	if _, err := os.Lstat(cfgPath); err == nil {
		if err := os.Rename(cfgPath, cfgPath+".moved"); err != nil {
			t.Fatal(err)
		}
		defer os.Rename(cfgPath+".moved", cfgPath)
	}
	if err := syscall.Mkfifo(cfgPath, 0600); err != nil {
		t.Fatal(err)
	}
	type result struct {
		health hostapi.WP8WorkspaceStorageHealthResponse
		err    error
	}
	done := make(chan result, 1)
	go func() {
		health, err := h.client.WP8WorkspaceStorageHealth(ctx, hostapi.WP8WorkspaceStorageHealthRequest{Scope: h.client.Workspace()})
		done <- result{health, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("storage health over config FIFO: %v", r.err)
		}
		if r.health.Database.Kind != "workspace_store" {
			t.Fatalf("database kind = %q, want workspace_store", r.health.Database.Kind)
		}
	case <-time.After(5 * time.Second):
		// Unblock a stuck reader before failing so no goroutine outlives the test.
		if f, err := os.OpenFile(cfgPath, os.O_RDWR, 0); err == nil {
			f.Close()
		}
		t.Fatal("storage health blocked on the config FIFO: WP8 read opened configuration")
	}
}

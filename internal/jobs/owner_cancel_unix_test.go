//go:build !windows

package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// A peer's cancellation of a job that is really running, through its own database connection, stops the
// owner's process group: Cancel returns only after the owner has recorded the terminal state, and the
// process it started is gone when Cancel returns.
func TestPeerCancellationStopsOwnedProcess(t *testing.T) {
	owner, _, dir := newManager(t, defaultLimits())
	peerStore, err := session.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peerStore.Close() })
	peer, err := New(Options{Store: peerStore, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	workspace := t.TempDir()
	pidFile := filepath.Join(workspace, "pid.txt")
	job, err := owner.Submit(context.Background(), Spec{Command: "printf '%s' $$ > pid.txt; exec sleep 30", Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	deadline := time.Now().Add(10 * time.Second)
	for pid == 0 {
		if raw, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
		}
		if pid == 0 && time.Now().After(deadline) {
			t.Fatal("the command never recorded its process")
		}
		time.Sleep(10 * time.Millisecond)
	}
	done, err := peer.Cancel(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.State != session.JobCancelled {
		t.Fatalf("after peer cancel: state=%q, want cancelled by the owner's worker", done.State)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the owned process %d is still present when Cancel returned: %v", pid, err)
	}
}

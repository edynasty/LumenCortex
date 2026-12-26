package jobs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestE1Probe10CancelInStartGapStartsNothing: a local cancel that lands after registration and before the
// command starts must stop the job before any process starts, leaving no pid and no launch. The worker is
// parked by the instance admission seam; release is deferred through a sync.Once so a failing assertion can
// never leave the worker blocked during cleanup.
func TestE1Probe10CancelInStartGapStartsNothing(t *testing.T) {
	manager, store, _ := newManager(t, defaultLimits())
	workspace := t.TempDir()
	entered, releaseCh := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	manager.beforeAdmission = func(string) {
		enterOnce.Do(func() {
			close(entered)
			<-releaseCh
		})
	}
	job, err := manager.Submit(context.Background(), Spec{Command: "printf launched > launched.txt", Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker never reached the start gap")
	}
	claimed, err := manager.Get(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if requested, err := manager.cancelRunning(context.Background(), claimed, stopReason{kind: stopCancel, message: "gap stop"}); err != nil || !requested {
		t.Fatalf("cancel in the gap: requested=%t err=%v", requested, err)
	}
	release()
	done := waitTerminal(t, store, job.ID, 10*time.Second)
	if done.PID != 0 {
		t.Fatalf("a process was started and recorded (pid=%d) after a cancel that landed in the start gap", done.PID)
	}
	if _, err := os.Stat(filepath.Join(workspace, "launched.txt")); !os.IsNotExist(err) {
		t.Fatalf("the command ran after a cancel that landed in the start gap: %v", err)
	}
	if done.State != session.JobCancelled {
		t.Fatalf("state=%q, want cancelled", done.State)
	}
}

// With admission already granted, a local cancel cannot acknowledge a process or
// lose its stop while the launch is in progress but has not published its handle.
func TestE1LocalCancelDuringAdmittedLaunch(t *testing.T) {
	dir := t.TempDir()
	store, err := session.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m, err := New(Options{Store: store, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	m.start = func(dir, command string, stdout, stderr io.Writer, execution config.Execution) (*execCommand, error) {
		close(entered)
		<-resume
		return startCommand(dir, command, stdout, stderr, execution)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	j, err := m.Submit(ctx, Spec{Command: "exec sleep 30", Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	awaitFault(t, entered)
	done := make(chan error, 1)
	go func() {
		row, err := m.Cancel(ctx, j.ID)
		if err == nil && (row.State != session.JobCancelled || row.PID <= 0 || processAlive(row.PID)) {
			err = fmt.Errorf("cancel before owned process reaped: %+v", row)
		}
		done <- err
	}()
	for {
		row, err := store.GetJob(ctx, j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.CancelRequested {
			if row.State != session.JobRunning || row.PID != 0 {
				t.Fatalf("premature confirmation %+v", row)
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
	release()
	if err := awaitFault(t, done); err != nil {
		t.Fatal(err)
	}
}

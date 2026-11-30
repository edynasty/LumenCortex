//go:build windows

package jobs

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"golang.org/x/sys/windows"
)

func TestWindowsIdentityDecoyHelper(t *testing.T) {
	if len(os.Args) == 4 && os.Args[2] == "--" && os.Args[3] == "decoy" {
		time.Sleep(20 * time.Second)
	}
}

func TestWindowsDeadOwnerDoesNotSignalStoredPID(t *testing.T) {
	m, store, _ := newManager(t, defaultLimits())
	decoy := exec.Command(os.Args[0], "-test.run=^TestWindowsIdentityDecoyHelper$", "--", "decoy")
	if err := decoy.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoy.Process.Kill(); _ = decoy.Wait() }()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(decoy.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	const id = "job_dead_owner_decoy"
	e1InsertForeignRunning(t, store, t.TempDir(), id, "dead-peer", e1DeadRunnerPID(t))
	setFixtureRow(t, store, `UPDATE jobs SET pid=? WHERE job_id=?`, decoy.Process.Pid, id)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	j, err := m.Cancel(ctx, id)
	if err != nil || j.State != session.JobOutcomeUnknown || !j.CancelRequested {
		t.Fatalf("stale-owner result: %+v %v", j, err)
	}
	if event, err := windows.WaitForSingleObject(h, 0); err != nil || event != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("stored PID signalled an unrelated live process: event=%d err=%v", event, err)
	}
}

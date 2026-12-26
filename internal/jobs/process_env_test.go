//go:build !windows

package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

func TestQueuedJobUsesExecutionEnvironment(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "lcx-job-tool"), []byte("#!/bin/sh\nprintf '%s' \"$LCX_JOB_MODE\""), 0o700); err != nil {
		t.Fatal(err)
	}
	limits := defaultLimits()
	limits.PathPrepend = []string{bin}
	limits.Env = map[string]string{"LCX_JOB_MODE": "configured"}
	manager, _, _ := newManager(t, limits)
	job, err := manager.Submit(t.Context(), Spec{Command: "lcx-job-tool", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	done, ok, err := manager.Wait(t.Context(), []string{job.ID}, 10*time.Second)
	if err != nil || !ok || done.State != session.JobCompleted {
		t.Fatalf("job state = %s, ok = %v, err = %v", done.State, ok, err)
	}
	output, err := manager.Output(t.Context(), job.ID, 1024)
	if err != nil || output.Stdout.Head != "configured" {
		t.Fatalf("job output = %q, err = %v", output.Stdout.Head, err)
	}
}

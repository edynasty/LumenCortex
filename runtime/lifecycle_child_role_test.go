package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

// The checkout hook is a deterministic boundary after the reservation has
// committed, but before the child can build or send its first request.
func TestReservedExecutionChildDoesNotAdoptChangedRole(t *testing.T) {
	initial := strings.Replace(delegationAgents, `"Fixes one failing test."`, `"Fixes one failing test.", "instructions":"ORIGINAL-FIXER-ROLE"`, 1)
	useGlobalConfig(t, catalogWithAgents(initial))
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	worker := &workerFake{}
	parent := newParentSession(t, e, &scriptedParent{})
	bindRef(e, "b62", worker)
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	fixture := t.TempDir()
	current := filepath.Join(dir, config.FileName)
	next := filepath.Join(fixture, "next.json")
	revised := strings.Replace(initial, "ORIGINAL-FIXER-ROLE", "CHANGED-FIXER-ROLE", 1)
	if err := os.WriteFile(next, []byte(catalogWithAgents(revised)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_FIXTURE_CONFIG_NEXT", next)
	t.Setenv("LCX_FIXTURE_CONFIG_CURRENT", current)
	if err := os.WriteFile(filepath.Join(fixture, "post-checkout"), []byte("#!/bin/sh\ncat \"$LCX_FIXTURE_CONFIG_NEXT\" > \"$LCX_FIXTURE_CONFIG_CURRENT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := execGit(root, "config", "core.hooksPath", fixture); err != nil {
		t.Fatalf("install fixture hook: %v %s", err, out)
	}
	task, err := s.startExecutionTask(context.Background(), parent, "verify the checkout", "", "fixer", AgentOptions{MaxSteps: 4})
	if task.SessionID != "" {
		waitInactive(t, s, task.SessionID)
	}
	if data, readErr := os.ReadFile(current); readErr != nil || !strings.Contains(string(data), "CHANGED-FIXER-ROLE") {
		t.Fatalf("fixture did not reach the post-reservation boundary: %v", readErr)
	}
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if !errors.Is(err, ErrChildLaunchContract) || len(worker.requests) != 0 {
		t.Fatalf("reserved child accepted a changed role: err=%v requests=%d, want a contract refusal before the first send", err, len(worker.requests))
	}
}

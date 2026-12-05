//go:build cgo

package runtime

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

func TestSuccessorProvisionAbortRetainsReservedIdentity(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &workerFake{})
	task, err := s.startExecutionTask(ctx, parent, "verify original checkout", "", "", AgentOptions{MaxSteps: 2})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, task.SessionID)
	row, err := e.store.Get(ctx, task.SessionID)
	if err != nil || row.Status != "completed" {
		t.Fatalf("predecessor status = %q, want completed: %v", row.Status, err)
	}
	faultSQL(t, e, `CREATE TRIGGER refuse_successor_binding BEFORE UPDATE OF metadata_json ON sessions
		WHEN json_extract(OLD.metadata_json, '$.subagent.supersedes') IS NOT NULL
		AND json_extract(OLD.metadata_json, '$.runtime.provisioning')=1
		AND json_extract(NEW.metadata_json, '$.runtime.kind')='worktree'
		BEGIN SELECT RAISE(ABORT,'fixture successor binding refused'); END`)
	cmd := ChildRecoveryCommand{CommandID: "restart-provision-abort", ChildID: row.ID, ParentID: parent, RunID: row.CurrentRunID, Epoch: row.RunEpoch, Action: ChildRestart}
	if _, err := s.RecoverNativeChild(ctx, cmd); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
		t.Fatalf("restart = %v, want local disposal refusal", err)
	}
	reserved, found, err := e.store.ChildCommandResult(ctx, cmd)
	if err != nil || !found || reserved.SessionID == "" || reserved.SessionID == task.SessionID || reserved.RunID != "" {
		t.Fatalf("reserved successor = %+v, found=%t: %v", reserved, found, err)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	if _, err := rs.RecoverNativeChild(ctx, cmd); !errors.Is(err, ErrChildLaunchAborted) {
		t.Fatalf("restart replay = %v, want durable launch abort", err)
	}
	if replayed, found, err := reopened.store.ChildCommandResult(ctx, cmd); err != nil || !found || replayed != reserved {
		t.Fatalf("replayed successor = %+v, found=%t: %v; want %+v", replayed, found, err, reserved)
	}
	abort, err := reopened.ChildLaunchAbort(ctx, reserved.SessionID)
	if err != nil || abort == nil || abort.Stage != session.ChildLaunchAbortStageProvisionBinding ||
		!abort.CheckoutCreated || !abort.RequiresLocalDisposal || !abort.RequiresRegistrationResolution || abort.BindingCommitted {
		t.Fatalf("successor launch abort = %+v: %v", abort, err)
	}
	if abort.WorktreePath == task.Runtime.Path {
		t.Fatalf("successor abort attributes the predecessor's checkout: %+v", abort)
	}
	for _, path := range []string{abort.WorktreePath, task.Runtime.Path} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("checkout not preserved: %v", err)
		}
	}
}

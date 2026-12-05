package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

func newFirstLaunchProposal(t *testing.T, e *Engine, s *RunSupervisor) string {
	t.Helper()
	parent := newParentSession(t, e, &scriptedParent{call: call("propose", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)})
	startAndWait(t, s, parent, "propose a child", DelegationPropose)
	return parent
}

// Fail the Abort checkpoint after its metadata update. Both writes roll back;
// a confirmed claim at the Start boundary must keep the same reservation fenced.
func TestFirstChildLaunchUnsettledAfterRefusal(t *testing.T) {
	for _, mode := range []string{"abort_write_failed", "owner_cancelled"} {
		t.Run(mode, func(t *testing.T) {
			useGlobalConfig(t, catalogWithAgents(delegationAgents))
			root, _ := taskRepo(t)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			parent := newFirstLaunchProposal(t, e, s)
			worker := &workerFake{}
			bindRef(e, "b62", worker)
			ctx := context.Background()
			if mode == "abort_write_failed" {
				faultSQL(t, e, `CREATE TRIGGER refuse_first_epoch BEFORE UPDATE OF run_epoch ON sessions
					WHEN NEW.run_epoch > OLD.run_epoch AND json_extract(OLD.metadata_json, '$.subagent.mode')='execution'
					BEGIN SELECT RAISE(ABORT,'fixture refused first Run'); END`,
					`CREATE TRIGGER refuse_abort_checkpoint BEFORE INSERT ON session_checkpoints
					WHEN NEW.reason='child.launch_aborted' BEGIN SELECT RAISE(ABORT,'fixture refused Abort checkpoint'); END`)
			}
			beforeCommit := false
			const task = "t1"
			var got ExecutionTask
			var startErr error
			func() {
				testHookBeforeBeginRun = func() {
					beforeCommit = true
					children := allChildren(t, e, parent)
					if len(children) != 1 {
						t.Fatalf("first attempt has %d children, want 1", len(children))
					}
					lock, err := e.acquireRun(context.Background(), children[0].ChildSessionID)
					if err == nil {
						_ = lock.Release()
					}
					if !errors.Is(err, ErrRunHeld) {
						t.Fatalf("first attempt lost its Run lock: %v", err)
					}
					if mode == "owner_cancelled" && !s.Cancel(children[0].ChildSessionID) {
						t.Fatal("first launch had no owner to cancel")
					}
				}
				defer func() { testHookBeforeBeginRun = nil }()
				got, startErr = s.StartProposedTask(ctx, parent, task)
			}()
			if !beforeCommit || startErr == nil || got.SessionID != "" {
				t.Fatalf("first attempt did not reach the refusal boundary: reached=%t, task=%+v, error=%v", beforeCommit, got, startErr)
			}
			if mode == "abort_write_failed" {
				if !strings.Contains(startErr.Error(), "fixture refused first Run") || !strings.Contains(startErr.Error(), "fixture refused Abort checkpoint") {
					t.Fatalf("both failures must be retained: %v", startErr)
				}
				faultSQL(t, e, `DROP TRIGGER refuse_first_epoch`, `DROP TRIGGER refuse_abort_checkpoint`)
			} else if !errors.Is(startErr, context.Canceled) {
				t.Fatalf("Start did not preserve owner cancellation: %v", startErr)
			}
			child := allChildren(t, e, parent)[0].ChildSessionID
			s.Close()
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, rs := openTaskEngine(t, root)
			defer reopened.Close()
			defer rs.Close()
			bindRef(reopened, "b62", worker)
			if a, err := reopened.ChildLaunchAbort(ctx, child); err != nil || a != nil {
				t.Fatalf("unsettled attempt fabricated an Abort: %+v, %v", a, err)
			}
			assertFirstLaunchHeld(t, reopened, rs, parent, child)
			if task, err := rs.StartProposedTask(ctx, parent, "t1"); !errors.Is(err, ErrChildLaunchContract) || task.SessionID != "" {
				t.Fatalf("proposal retry admitted an unresolved child: %+v, %v", task, err)
			}
			worker.mu.Lock()
			calls := len(worker.requests)
			worker.mu.Unlock()
			if calls != 0 {
				t.Fatalf("unsettled child sent %d provider requests", calls)
			}
			if _, err := reopened.DeleteSession(ctx, parent, WorktreeCleanup{}); !errors.Is(err, ErrSessionHasDependents) {
				t.Fatalf("parent deletion lost retained child attribution: %v", err)
			}
			if _, err := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
				t.Fatalf("unsettled checkout was not retained: %v", err)
			}
			in, err := reopened.InspectSessionWorktree(ctx, child)
			if err != nil || in.Owner != child || !in.Exists || !in.Registered || !in.BranchExists {
				t.Fatalf("lost local resource attribution: %+v, %v", in, err)
			}
			resolveOnlyTargetRegistration(t, root, in.Path)
			if r, err := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{}); err != nil || r.Worktree.DirectoryRemoved || !r.Worktree.BranchDeleted {
				t.Fatalf("guarded discard after local disposition: %+v, %v", r, err)
			}
			if got := allChildren(t, reopened, parent); len(got) != 0 {
				t.Fatalf("discard left child relations: %+v", got)
			}
		})
	}
}

// A failure to commit the claim is not a refused Run. After it rolls back, a
// later approval must use the original reservation and settle its own decision.
func TestFirstChildLaunchReservedProposal(t *testing.T) {
	for _, mode := range []string{"retry", "refusal"} {
		t.Run(mode, func(t *testing.T) {
			useGlobalConfig(t, catalogWithAgents(delegationAgents))
			root, _ := taskRepo(t)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			parent := newFirstLaunchProposal(t, e, s)
			worker := &workerFake{}
			bindRef(e, "b62", worker)
			ctx := context.Background()
			faultSQL(t, e, `CREATE TRIGGER refuse_first_admission BEFORE INSERT ON session_checkpoints
				WHEN NEW.reason='agent.admission' BEGIN SELECT RAISE(ABORT,'fixture refused admission'); END`)
			if got, err := s.StartProposedTask(ctx, parent, "t1"); err == nil || !strings.Contains(err.Error(), "fixture refused admission") || got.SessionID != "" {
				t.Fatalf("proposal did not reach admission refusal: %+v, %v", got, err)
			}
			faultSQL(t, e, `DROP TRIGGER refuse_first_admission`)
			children := allChildren(t, e, parent)
			if len(children) != 1 {
				t.Fatalf("admission refusal did not retain one reservation: %+v", children)
			}
			child := children[0].ChildSessionID
			if a, err := e.ChildLaunchAbort(ctx, child); err != nil || a != nil {
				t.Fatalf("failure before the claim was recorded as Abort: %+v, %v", a, err)
			}
			if mode == "refusal" {
				faultSQL(t, e, `CREATE TRIGGER refuse_reserved_first_run BEFORE UPDATE OF run_epoch ON sessions
					WHEN NEW.id=OLD.id AND json_extract(OLD.metadata_json, '$.subagent.mode')='execution'
					BEGIN SELECT RAISE(ABORT,'fixture refused reserved first Run'); END`)
				if got, err := s.StartProposedTask(ctx, parent, "t1"); err == nil || !strings.Contains(err.Error(), "fixture refused reserved first Run") || got.SessionID != "" {
					t.Fatalf("reserved proposal did not reach first Run refusal: %+v, %v", got, err)
				}
				faultSQL(t, e, `DROP TRIGGER refuse_reserved_first_run`)
				if a, err := e.ChildLaunchAbort(ctx, child); err != nil || a == nil || a.Stage != session.ChildLaunchAbortStageFirstRunRefused || !a.RequiresLocalDisposal {
					t.Fatalf("reserved proposal lacks its durable disposition: %+v, %v", a, err)
				}
				if got, err := s.StartProposedTask(ctx, parent, "t1"); !errors.Is(err, ErrChildLaunchAborted) || got.SessionID != "" {
					t.Fatalf("aborted reserved proposal was scheduled: %+v, %v", got, err)
				}
				worker.mu.Lock()
				calls := len(worker.requests)
				worker.mu.Unlock()
				if calls != 0 {
					t.Fatalf("refused proposal sent %d requests", calls)
				}
			} else {
				got, err := s.StartProposedTask(ctx, parent, "t1")
				if err != nil || got.SessionID != child {
					t.Fatalf("retry did not start the original reservation: %+v, %v", got, err)
				}
				waitInactive(t, s, child)
				if row, err := e.store.Get(ctx, child); err != nil || row.RunEpoch != 1 || row.CurrentRunID == "" {
					t.Fatalf("retry did not commit the first Run: epoch=%d run=%q error=%v", row.RunEpoch, row.CurrentRunID, err)
				}
			}
			if children := allChildren(t, e, parent); len(children) != 1 || children[0].ChildSessionID != child {
				t.Fatalf("proposal retry changed the reservation: %+v", children)
			}
		})
	}
}

func assertFirstLaunchHeld(t *testing.T, e *Engine, s *RunSupervisor, parent, child string) {
	t.Helper()
	ctx := context.Background()
	// Check the ordinary workspace reader before making any Run request.
	if in, err := e.SessionRuntime(ctx, child); !errors.Is(err, ErrChildLaunchContract) || in.Path != "" {
		t.Fatalf("unsettled child has an operational binding: %+v, %v", in, err)
	}
	if row, err := e.store.Get(ctx, child); err != nil || row.Status != "created" || row.RunEpoch != 0 || row.CurrentRunID != "" {
		t.Fatalf("unsettled child was reported as started: epoch=%d status=%q current=%q error=%v", row.RunEpoch, row.Status, row.CurrentRunID, err)
	}
	if s.Active(child) {
		t.Fatal("unsettled child still has a Supervisor owner")
	}
	if _, err := e.WorktreeHandoffPlan(ctx, child); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("handoff accepted an unsettled child: %v", err)
	}
	if _, _, err := s.StartRun(ctx, child, AgentOptions{parentSessionID: parent}); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("StartRun did not honor the first-launch fence: %v", err)
	}
	if _, err := e.RunAgent(ctx, child, AgentOptions{parentSessionID: parent}); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("RunAgent did not honor the first-launch fence: %v", err)
	}
}

// Use the real recovery entry for both kinds of reservation. The existing
// success test covers an uninterrupted Start; the retained reservation here
// also exercises first-claim release on lease refusal with no preparations.
func TestFirstChildLaunchRecoveryDecision(t *testing.T) {
	for _, mode := range []string{"new_refusal", "reserved_refusal", "reserved_retry"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			root, _ := taskRepo(t)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			worker := &workerFake{}
			parent := newParentSession(t, e, worker)
			origin, err := s.startExecutionTask(ctx, parent, "check before recovery", "", "", AgentOptions{MaxSteps: 2})
			if err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, origin.SessionID)
			old, err := e.store.Get(ctx, origin.SessionID)
			if err != nil || old.Status != "completed" || old.RunEpoch != 1 {
				t.Fatalf("predecessor did not complete: %q, epoch=%d, %v", old.Status, old.RunEpoch, err)
			}
			c := ChildRecoveryCommand{CommandID: "first-launch-restart", ChildID: old.ID, ParentID: parent, RunID: old.CurrentRunID, Epoch: old.RunEpoch, Action: ChildRestart}
			var reserved string
			var checkout string
			if mode != "new_refusal" {
				reserved = "reserved_successor"
				contract, err := e.store.ChildLaunch(ctx, old.ID)
				if err != nil || contract == nil {
					t.Fatalf("predecessor launch contract: %v", err)
				}
				plan, err := e.plannedWorktree(reserved, contract.Workspace.Base)
				if err != nil {
					t.Fatal(err)
				}
				if err := e.store.ReserveChildSuccessor(session.WithHostRecovery(ctx, c), c, reserved, launchBinding(plan), nil); err != nil {
					t.Fatal(err)
				}
				if _, _, err := e.provisionWorktree(ctx, reserved, plan); err != nil {
					t.Fatal(err)
				}
				checkout = plan.Path
			}
			worker.mu.Lock()
			sends := len(worker.requests)
			worker.mu.Unlock()
			if mode == "reserved_retry" {
				lock, err := e.acquireRun(ctx, reserved)
				if err != nil {
					t.Fatal(err)
				}
				_, heldErr := s.RecoverNativeChild(ctx, c)
				if err := lock.Release(); err != nil || !errors.Is(heldErr, ErrRunHeld) {
					t.Fatalf("held Run did not give a retryable refusal: release=%v Start=%v", err, heldErr)
				}
				lease, err := e.acquireWorktreeLease(checkout, true)
				if err != nil {
					t.Fatal(err)
				}
				_, busy := s.RecoverNativeChild(ctx, c)
				if err := lease.Release(); err != nil || !errors.Is(busy, ErrWorktreeBusy) {
					t.Fatalf("held lease did not give a retryable refusal: release=%v Start=%v", err, busy)
				}
				if rec, ok, err := e.store.ChildCommandResult(ctx, c); err != nil || !ok || rec.SessionID != reserved || rec.RunID != "" || rec.Epoch != 0 {
					t.Fatalf("temporary refusal settled or replaced the command: %+v, %t, %v", rec, ok, err)
				}
				result, err := s.RecoverNativeChild(ctx, c)
				if err != nil || result.SessionID != reserved || result.RunID == "" || result.Epoch != 1 {
					t.Fatalf("retry did not admit the same successor: %+v, %v", result, err)
				}
				waitInactive(t, s, reserved)
				if replay, err := s.RecoverNativeChild(ctx, c); err != nil || replay != result {
					t.Fatalf("command replay did not return the original Run: %+v, %v", replay, err)
				}
				if children := allChildren(t, e, parent); len(children) != 2 {
					t.Fatalf("repeat command allocated another child: %+v", children)
				}
				return
			}
			faultSQL(t, e, `CREATE TRIGGER refuse_successor_first_epoch BEFORE UPDATE OF run_epoch ON sessions
				WHEN NEW.run_epoch > OLD.run_epoch AND json_type(OLD.metadata_json,'$.subagent.supersedes') IS NOT NULL
				BEGIN SELECT RAISE(ABORT,'fixture refused successor first Run'); END`)
			if result, err := s.RecoverNativeChild(ctx, c); err == nil || !strings.Contains(err.Error(), "fixture refused successor first Run") || result.RunID != "" {
				t.Fatalf("did not reach successor refusal: %+v, %v", result, err)
			}
			rec, found, err := e.store.ChildCommandResult(ctx, c)
			if err != nil || !found || rec.SessionID == "" || rec.SessionID == old.ID || rec.RunID != "" || rec.Epoch != 0 || (reserved != "" && rec.SessionID != reserved) {
				t.Fatalf("refused successor lost or settled its reservation: %+v, %t, %v", rec, found, err)
			}
			faultSQL(t, e, `DROP TRIGGER refuse_successor_first_epoch`)
			s.Close()
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, rs := openTaskEngine(t, root)
			defer reopened.Close()
			defer rs.Close()
			bindRef(reopened, "b0", worker)
			if a, err := reopened.ChildLaunchAbort(ctx, rec.SessionID); err != nil || a == nil || a.Stage != session.ChildLaunchAbortStageFirstRunRefused || !a.BindingCommitted || !a.RequiresLocalDisposal {
				t.Fatalf("refused successor lacks its durable disposition: %+v, %v", a, err)
			}
			if _, err := rs.RecoverNativeChild(ctx, c); !errors.Is(err, ErrChildLaunchAborted) {
				t.Fatalf("repeated recovery scheduled an aborted successor: %v", err)
			}
			if children := allChildren(t, reopened, parent); len(children) != 2 {
				t.Fatalf("refused recovery command created a duplicate: %+v", children)
			}
			worker.mu.Lock()
			defer worker.mu.Unlock()
			if len(worker.requests) != sends {
				t.Fatalf("refused successor sent %d new requests", len(worker.requests)-sends)
			}
		})
	}
}

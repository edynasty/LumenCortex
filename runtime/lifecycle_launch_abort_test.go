package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

// A refused first Run is not an announced child.
//
//   - Before Git creates a checkout (`before_git`), DB-only rollback removes the child row,
//     relation, and branch/worktree residue completely.
//   - After Git creates a checkout (`clean_binding_refused`, `first_run_refused`), DT04-CR-19
//     Sol Option A forbids automated directory removal and SOL-CR19-SCOPE-01 forbids
//     repository-wide `git worktree prune`. Core preserves the checkout untouched on disk,
//     keeps explicit ownership on the single retained child session and relation, durably fences
//     the failed child as unschedulable across reopen, persists the local-disposal recovery
//     obligation, and cleanly completes DiscardUnstartedSession once the checkout and its target
//     Git registration are disposed locally.
func TestExecutionChildAbortedBeforeFirstRun(t *testing.T) {
	for _, boundary := range []string{"before_git", "clean_binding_refused", "first_run_refused"} {
		t.Run(boundary, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			initGitRepo(t, root)
			e, s := openTaskEngine(t, root)
			p := &executionRetryProvider{}
			parent := newParentSession(t, e, p)
			events, unsub := e.Events(128)
			trees, err := e.repo.GitWorktrees(ctx)
			if err != nil {
				t.Fatal(err)
			}
			branchList := func() string {
				t.Helper()
				v, err := exec.Command("git", "-C", root, "for-each-ref", "--format=%(refname):%(objectname)", "refs/heads").Output()
				if err != nil {
					t.Fatal(err)
				}
				return string(v)
			}
			branches := branchList()
			var sentinel, marker string
			switch boundary {
			case "before_git":
				sentinel = filepath.Join(t.TempDir(), "not-a-directory")
				if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				e.worktreeRoot = sentinel
				marker = sentinel
			case "clean_binding_refused":
				marker = "fixture clean binding refused"
				faultSQL(t, e, `CREATE TRIGGER refuse_clean_binding BEFORE UPDATE OF metadata_json ON sessions
					WHEN json_extract(OLD.metadata_json, '$.runtime.provisioning')=1
					AND json_extract(NEW.metadata_json, '$.runtime.kind')='worktree'
					BEGIN SELECT RAISE(ABORT,'fixture clean binding refused'); END`)
			case "first_run_refused":
				marker = "fixture first run refused"
				faultSQL(t, e, `CREATE TRIGGER refuse_first_child_run BEFORE UPDATE OF run_epoch ON sessions
					WHEN NEW.run_epoch>OLD.run_epoch AND json_extract(OLD.metadata_json, '$.subagent.mode')='execution'
					BEGIN SELECT RAISE(ABORT,'fixture first run refused'); END`)
			}
			_, err = s.startExecutionTask(ctx, parent, "verify the isolated checkout", "", "", AgentOptions{})
			if err == nil || !strings.Contains(err.Error(), marker) {
				t.Fatalf("expected injected %s failure, got %v", boundary, err)
			}
			if p.requests != 0 {
				t.Errorf("provider requests after refusal: %d", p.requests)
			}
			for drained := false; !drained; {
				select {
				case ev := <-events:
					switch ev.Type {
					case "session.start", "worktree.created", "task.started", "run.started":
						t.Errorf("aborted %s launch announced %s", boundary, ev.Type)
					}
				default:
					drained = true
				}
			}
			unsub()

			if boundary == "before_git" {
				defer e.Close()
				defer s.Close()
				rows, err := e.ListSessions(ctx, 50, 0)
				if err != nil || len(rows) != 1 || rows[0].ID != parent {
					t.Errorf("before_git launch left %d sessions instead of the parent alone: %v", len(rows), err)
				}
				edges, err := e.store.AllChildRelations(ctx, parent)
				if err != nil || len(edges) != 0 {
					t.Errorf("before_git launch left %d relations: %v", len(edges), err)
				}
				after, err := e.repo.GitWorktrees(ctx)
				if err != nil || len(after) != len(trees) || branchList() != branches {
					t.Errorf("before_git launch left a Git registration or branch: trees %d -> %d, err %v", len(trees), len(after), err)
				}
				if b, err := os.ReadFile(sentinel); err != nil || string(b) != "keep" {
					t.Errorf("unowned sentinel changed: %v", err)
				}
				return
			}

			// Post-Git abort boundaries must preserve Sol Option A: no automated directory removal,
			// explicit single-child resource attribution, durable unschedulable fence, and persisted
			// recovery obligation across reopen.
			if !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
				t.Fatalf("%s: expected ErrWorktreeAutoMoveUnsupported under Sol Option A, got %v", boundary, err)
			}
			rows, err := e.ListSessions(ctx, 50, 0)
			if err != nil || len(rows) != 2 {
				t.Fatalf("%s: expected parent + 1 attributed aborted child, got %d sessions (%v)", boundary, len(rows), err)
			}
			edges, err := e.store.AllChildRelations(ctx, parent)
			if err != nil || len(edges) != 1 {
				t.Fatalf("%s: expected 1 attributed child relation, got %d (%v)", boundary, len(edges), err)
			}
			child := edges[0].ChildSessionID
			after, err := e.repo.GitWorktrees(ctx)
			if err != nil || len(after) != len(trees)+1 {
				t.Fatalf("%s: expected checkout registration preserved on disk (trees %d -> %d, err %v)", boundary, len(trees), len(after), err)
			}

			// Parent cannot silently cascade-delete while the attributed aborted child remains.
			if _, delErr := e.DeleteSession(ctx, parent, WorktreeCleanup{}); !errors.Is(delErr, ErrSessionHasDependents) {
				t.Fatalf("%s: parent DeleteSession = %v, want ErrSessionHasDependents", boundary, delErr)
			}

			// Close and reopen to prove unschedulable fence and recovery obligation survive restart.
			s.Close()
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, rs := openTaskEngine(t, root)
			defer reopened.Close()
			defer rs.Close()

			abortRec, err := reopened.ChildLaunchAbort(ctx, child)
			if err != nil || abortRec == nil {
				t.Fatalf("%s: ChildLaunchAbort after reopen = %+v, %v; want persisted obligation", boundary, abortRec, err)
			}
			wantStage := session.ChildLaunchAbortStageFirstRunRefused
			wantCommitted := true
			if boundary == "clean_binding_refused" {
				wantStage = session.ChildLaunchAbortStageProvisionBinding
				wantCommitted = false
			}
			if abortRec.SessionID != child || abortRec.ParentSessionID != parent || abortRec.Stage != wantStage ||
				!abortRec.CheckoutCreated || abortRec.BindingCommitted != wantCommitted ||
				!abortRec.RequiresLocalDisposal || !abortRec.RequiresRegistrationResolution ||
				abortRec.WorktreePath == "" || abortRec.Branch == "" || abortRec.AbortedAt.IsZero() {
				t.Fatalf("%s: unexpected persisted ChildLaunchAbort after reopen: %+v", boundary, *abortRec)
			}
			if _, statErr := os.Stat(abortRec.WorktreePath); statErr != nil {
				t.Fatalf("%s: preserved checkout missing on disk: %v", boundary, statErr)
			}

			// Inspection keeps explicit ownership/attribution.
			in, err := reopened.InspectSessionWorktree(ctx, child)
			if err != nil {
				t.Fatalf("%s: InspectSessionWorktree: %v", boundary, err)
			}
			if filepath.Clean(in.Path) != filepath.Clean(abortRec.WorktreePath) || in.Branch != abortRec.Branch {
				t.Fatalf("%s: inspection attribution mismatch: in=%+v abort=%+v", boundary, in, *abortRec)
			}
			if boundary == "first_run_refused" {
				if in.Role != WorktreeOwner || in.Owner != child || !in.Exists || !in.Registered || !in.BranchExists {
					t.Fatalf("%s: inspection = %+v, want owner+exists+registered+branchExists", boundary, in)
				}
			} else if in.Role != WorktreeUncertain {
				t.Fatalf("%s: inspection role = %q, want uncertain for uncommitted binding", boundary, in.Role)
			}

			// Failed child MUST be unschedulable across every execution and workspace entry point.
			if _, startErr := rs.Start(ctx, child, AgentOptions{parentSessionID: parent}); !errors.Is(startErr, ErrChildLaunchAborted) || !errors.Is(startErr, ErrChildLaunchContract) {
				t.Fatalf("%s: rs.Start on aborted child = %v, want ErrChildLaunchAborted", boundary, startErr)
			}
			if _, runErr := reopened.RunAgent(ctx, child, AgentOptions{parentSessionID: parent}); !errors.Is(runErr, ErrChildLaunchAborted) || !errors.Is(runErr, ErrChildLaunchContract) {
				t.Fatalf("%s: RunAgent on aborted child = %v, want ErrChildLaunchAborted", boundary, runErr)
			}
			if _, recErr := rs.RecoverNativeChild(ctx, ChildRecoveryCommand{CommandID: "rec-abort", ChildID: child, ParentID: parent, RunID: "none", Epoch: 1, Action: ChildResume}); recErr == nil {
				t.Fatalf("%s: RecoverNativeChild unexpectedly succeeded on aborted child", boundary)
			}
			wantRuntimeErr := ErrChildLaunchAborted
			if boundary == "clean_binding_refused" {
				wantRuntimeErr = ErrWorktreeMissing
			}
			if usable, rtErr := reopened.SessionRuntime(ctx, child); !errors.Is(rtErr, wantRuntimeErr) || usable.Path != "" {
				t.Fatalf("%s: SessionRuntime = %+v %v, want %v", boundary, usable, rtErr, wantRuntimeErr)
			}
			if _, wsErr := reopened.agentWorkspace(ctx, child); !errors.Is(wsErr, wantRuntimeErr) {
				t.Fatalf("%s: agentWorkspace = %v, want %v", boundary, wsErr, wantRuntimeErr)
			}
			if _, _, leaseErr := reopened.leaseWorkspace(ctx, child); !errors.Is(leaseErr, wantRuntimeErr) {
				t.Fatalf("%s: leaseWorkspace = %v, want %v", boundary, leaseErr, wantRuntimeErr)
			}
			if _, planErr := reopened.WorktreeHandoffPlan(ctx, child); !errors.Is(planErr, wantRuntimeErr) {
				t.Fatalf("%s: WorktreeHandoffPlan = %v, want %v", boundary, planErr, wantRuntimeErr)
			}
			if p.requests != 0 {
				t.Fatalf("%s: aborted child triggered %d provider requests", boundary, p.requests)
			}

			// Verify pre-effect refusal while checkout exists, and clean convergence after local disposal.
			if boundary == "first_run_refused" {
				_, discardErr := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{})
				if !errors.Is(discardErr, ErrWorktreeAutoMoveUnsupported) || !ClassifyCleanupError(discardErr).ProvablyPreEffect {
					t.Fatalf("first_run_refused: DiscardUnstartedSession with checkout present = %v, want pre-effect ErrWorktreeAutoMoveUnsupported", discardErr)
				}
				// Remove only the directory, leaving Git registration -> must refuse with ErrWorktreeRegistrationPending.
				if err := os.RemoveAll(abortRec.WorktreePath); err != nil {
					t.Fatal(err)
				}
				_, pendingErr := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{})
				if !errors.Is(pendingErr, ErrWorktreeRegistrationPending) || !ClassifyCleanupError(pendingErr).ProvablyPreEffect {
					t.Fatalf("first_run_refused: DiscardUnstartedSession with registration pending = %v, want pre-effect ErrWorktreeRegistrationPending", pendingErr)
				}
				// Resolve only the target Git registration locally, then retry DiscardUnstartedSession.
				resolveOnlyTargetRegistration(t, root, abortRec.WorktreePath)
				res, err := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{})
				if err != nil {
					t.Fatalf("first_run_refused: DiscardUnstartedSession after local disposal: %v", err)
				}
				if res.Worktree.DirectoryRemoved || !res.Worktree.BranchDeleted || res.Worktree.Action != "removed" {
					t.Fatalf("first_run_refused: unexpected discard result: %+v", res.Worktree)
				}
			} else {
				_, discardErr := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{})
				if !errors.Is(discardErr, ErrWorktreeOwnership) || !ClassifyCleanupError(discardErr).ProvablyPreEffect {
					t.Fatalf("clean_binding_refused: default DiscardUnstartedSession = %v, want pre-effect ErrWorktreeOwnership", discardErr)
				}
				// Locally dispose target checkout, target registration, and branch, then discard with KeepBranch (uncertain retain-disk contract).
				resolveOnlyTargetRegistration(t, root, abortRec.WorktreePath)
				gitIn(t, root, "branch", "-D", abortRec.Branch)
				res, err := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{KeepBranch: true})
				if err != nil {
					t.Fatalf("clean_binding_refused: DiscardUnstartedSession(KeepBranch) after local disposal: %v", err)
				}
				if res.Worktree.DirectoryRemoved || res.Worktree.Action != "retained" {
					t.Fatalf("clean_binding_refused: unexpected discard result: %+v", res.Worktree)
				}
			}

			// After local disposal + discard, only the parent remains and Git matches baseline.
			finalRows, err := reopened.ListSessions(ctx, 50, 0)
			if err != nil || len(finalRows) != 1 || finalRows[0].ID != parent {
				t.Fatalf("%s: sessions after disposal+discard = %d (%v), want parent alone", boundary, len(finalRows), err)
			}
			finalEdges, err := reopened.store.AllChildRelations(ctx, parent)
			if err != nil || len(finalEdges) != 0 {
				t.Fatalf("%s: relations after disposal+discard = %d (%v), want 0", boundary, len(finalEdges), err)
			}
			finalTrees, err := reopened.repo.GitWorktrees(ctx)
			if err != nil || len(finalTrees) != len(trees) || branchList() != branches {
				t.Fatalf("%s: Git state after disposal+discard: trees %d -> %d, err %v", boundary, len(trees), len(finalTrees), err)
			}
		})
	}
}

// A proposed task whose child launch aborts after creating a checkout stays unschedulable on
// subsequent StartProposedTask retries (even across reopen) until locally disposed and discarded.
func TestProposalLaunchAbortBlocksRetryUntilLocalDisposal(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	parent := newParentSession(t, e, &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)})
	startAndWait(t, s, parent, "propose the check", DelegationPropose)
	worker := &workerFake{}
	bindRef(e, "b62", worker)

	faultSQL(t, e, `CREATE TRIGGER refuse_proposed_first_run BEFORE UPDATE OF run_epoch ON sessions
		WHEN NEW.run_epoch>OLD.run_epoch AND json_extract(OLD.metadata_json, '$.subagent.mode')='execution'
		BEGIN SELECT RAISE(ABORT,'fixture proposed first run refused'); END`)

	task, err := s.StartProposedTask(ctx, parent, "t1")
	if err == nil || task.SessionID != "" || !strings.Contains(err.Error(), "fixture proposed first run refused") || !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
		t.Fatalf("aborted StartProposedTask = (%+v, %v), want fixture error + ErrWorktreeAutoMoveUnsupported", task, err)
	}
	faultSQL(t, e, `DROP TRIGGER refuse_proposed_first_run`)

	edges := allChildren(t, e, parent)
	if len(edges) != 1 {
		t.Fatalf("expected 1 retained aborted child relation, got %d", len(edges))
	}
	child := edges[0].ChildSessionID

	// Even after dropping the trigger and reopening, retrying StartProposedTask MUST NOT schedule the aborted child.
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	bindRef(reopened, "b62", worker)

	retryTask, retryErr := rs.StartProposedTask(ctx, parent, "t1")
	if !errors.Is(retryErr, ErrChildLaunchAborted) || !errors.Is(retryErr, ErrChildLaunchContract) || retryTask.SessionID != "" {
		t.Fatalf("retry StartProposedTask on aborted child = (%+v, %v), want ErrChildLaunchAborted", retryTask, retryErr)
	}
	worker.mu.Lock()
	calls := len(worker.requests)
	worker.mu.Unlock()
	if calls != 0 {
		t.Fatalf("aborted proposal child made %d provider calls", calls)
	}
	abortRec, err := reopened.ChildLaunchAbort(ctx, child)
	if err != nil || abortRec == nil || abortRec.Stage != session.ChildLaunchAbortStageFirstRunRefused {
		t.Fatalf("ChildLaunchAbort after reopen = (%+v, %v), want first_run_refused obligation", abortRec, err)
	}
	resolveOnlyTargetRegistration(t, root, abortRec.WorktreePath)
	if _, err := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{}); err != nil {
		t.Fatalf("DiscardUnstartedSession after local disposal: %v", err)
	}
	if got := allChildren(t, reopened, parent); len(got) != 0 {
		t.Fatalf("aborted proposal child still linked after disposal+discard: %+v", got)
	}
}

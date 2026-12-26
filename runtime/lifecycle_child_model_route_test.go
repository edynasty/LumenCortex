package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// The checkout hook replaces only this test's catalog after SQLite committed
// the reservation. ProviderFactory is the offline fixture, never a real client.
func TestReservedWorkerKeepsItsModelRoute(t *testing.T) {
	const one = `"models": [{"model": "test/b62"}]`
	const two = `"models": [{"model": "test/b62"}, {"model":"test/b63"}]`
	base := catalogWithAgents(delegationAgents)
	withBackup := strings.Replace(base, one, two, 1)
	noTier := strings.Replace(withBackup, two, `"serviceTier":"none", `+two, 1)
	for _, tc := range []struct {
		name, initial, next string
		outage, refuse      bool
	}{
		{"upstream_id", base, strings.Replace(base, `"b62": {"modelID": "b62"}`, `"b62": {"modelID": "b63"}`, 1), false, true},
		{"new_failover", base, withBackup, true, true},
		{"agent_tier_escalation", noTier, strings.Replace(noTier, `"serviceTier":"none"`, `"serviceTier":"priority"`, 1), false, true},
		{"fallback_tier_escalation", withBackup, strings.Replace(withBackup, `"b63": {"modelID": "b63"}`, `"b63": {"modelID": "b63", "serviceTier":"priority"}`, 1), true, true},
		{"delegation_withdrawn", base, strings.Replace(base, `"fixer": {"use": "delegation"`, `"fixer": {"use": "conversation"`, 1), false, true},
		{"policy_narrowed_before_first_start", base, strings.Replace(base, `"policy": "workspace"`, `"policy": "read-only"`, 1), false, true},
		{"recorded_failover", withBackup, strings.Replace(withBackup, `"Talks."`, `"Still talks."`, 1), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.initial == tc.next {
				t.Fatal("catalog fixture did not change")
			}
			useGlobalConfig(t, tc.initial)
			root, _ := taskRepo(t)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			parent := newParentSession(t, e, &scriptedParent{})
			primary, other := &workerFake{}, &workerFake{}
			var unavailableCalls atomic.Int32
			if tc.outage {
				bindRef(e, "b62", &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					unavailableCalls.Add(1)
					return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, RetryAfter: time.Hour, Err: errors.New("offline unavailable")}
				}})
			} else {
				bindRef(e, "b62", primary)
			}
			bindRef(e, "b63", other)
			dir, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			fixture := t.TempDir()
			current := filepath.Join(dir, config.FileName)
			next := filepath.Join(fixture, "next.json")
			if err := os.WriteFile(next, []byte(tc.next), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("LCX_FIXTURE_CONFIG_NEXT", next)
			t.Setenv("LCX_FIXTURE_CONFIG_CURRENT", current)
			if err := os.WriteFile(filepath.Join(fixture, "post-checkout"), []byte("#!/bin/sh\ncat \"$LCX_FIXTURE_CONFIG_NEXT\" > \"$LCX_FIXTURE_CONFIG_CURRENT\"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			if out, err := execGit(root, "config", "core.hooksPath", fixture); err != nil {
				t.Fatalf("install fixture hook: %v %s", err, out)
			}
			factory := e.providerFactory
			var builds atomic.Int32
			e.providerFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
				builds.Add(1)
				return factory(m)
			}
			before := worktreeCount(t, root)
			task, err := s.startExecutionTask(context.Background(), parent, "verify the checkout", "", "fixer", AgentOptions{MaxSteps: 4})
			if task.SessionID != "" {
				waitInactive(t, s, task.SessionID)
			}
			if data, readErr := os.ReadFile(current); readErr != nil || !bytes.Equal(data, []byte(tc.next)) {
				t.Fatalf("post-reservation boundary not reached: %v", readErr)
			}
			primary.mu.Lock()
			n := len(primary.requests) + int(unavailableCalls.Load())
			primary.mu.Unlock()
			other.mu.Lock()
			k := len(other.requests)
			other.mu.Unlock()
			if tc.refuse {
				if !errors.Is(err, ErrChildLaunchContract) || !errors.Is(err, ErrWorktreeAutoMoveUnsupported) || n != 0 || k != 0 || task.SessionID != "" || builds.Load() != 0 {
					t.Fatalf("unapproved worker route: err=%v primary=%d other=%d builds=%d child=%t", err, n, k, builds.Load(), task.SessionID != "")
				}
				// Under DT04-CR-19 Sol Option A, the checkout created before the post-checkout route check
				// is preserved intact on disk, owned by a single unschedulable aborted child with a
				// persisted recovery obligation rather than auto-deleted.
				children := allChildren(t, e, parent)
				if worktreeCount(t, root) != before+1 || len(children) != 1 {
					t.Fatalf("refused post-checkout launch: worktrees=%d (want %d), children=%d (want 1)", worktreeCount(t, root), before+1, len(children))
				}
				child := children[0].ChildSessionID
				abortRec, abortErr := e.ChildLaunchAbort(context.Background(), child)
				if abortErr != nil || abortRec == nil || abortRec.Stage != session.ChildLaunchAbortStageFirstRunRefused ||
					abortRec.ParentSessionID != parent || !abortRec.CheckoutCreated || !abortRec.BindingCommitted ||
					!abortRec.RequiresLocalDisposal || !abortRec.RequiresRegistrationResolution || abortRec.WorktreePath == "" || abortRec.Branch == "" {
					t.Fatalf("expected persisted first_run_refused obligation, got (%+v, %v)", abortRec, abortErr)
				}
				in, inspectErr := e.InspectSessionWorktree(context.Background(), child)
				if inspectErr != nil || in.Role != WorktreeOwner || in.Owner != child || !in.Exists || !in.Registered || !in.BranchExists {
					t.Fatalf("retained child worktree attribution = (%+v, %v), want owner+exists+registered+branchExists", in, inspectErr)
				}
				// Failed child must remain unschedulable and its workspace unusable even if invoked directly.
				if _, startErr := s.Start(context.Background(), child, AgentOptions{parentSessionID: parent}); !errors.Is(startErr, ErrChildLaunchAborted) {
					t.Fatalf("aborted worker child remained schedulable: %v", startErr)
				}
				if _, rtErr := e.SessionRuntime(context.Background(), child); !errors.Is(rtErr, ErrChildLaunchAborted) {
					t.Fatalf("aborted worker child runtime remained usable: %v", rtErr)
				}
				// Local disposal of only the target checkout + registration allows clean discard and branch CAS delete.
				resolveOnlyTargetRegistration(t, root, abortRec.WorktreePath)
				res, discardErr := e.DiscardUnstartedSession(context.Background(), child, WorktreeCleanup{})
				if discardErr != nil || res.Worktree.DirectoryRemoved || !res.Worktree.BranchDeleted {
					t.Fatalf("discard after local disposal = (%+v, %v), want clean branch delete", res, discardErr)
				}
				if worktreeCount(t, root) != before || len(allChildren(t, e, parent)) != 0 {
					t.Fatalf("residual state after local disposal + discard: worktrees=%d (want %d), children=%d", worktreeCount(t, root), before, len(allChildren(t, e, parent)))
				}
			} else if err != nil || n == 0 || k == 0 {
				t.Fatalf("recorded fallback no longer works: err=%v primary=%d other=%d", err, n, k)
			}
		})
	}
}

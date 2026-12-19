package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestHBS08Wave0RegistrationAndVault(t *testing.T) {
	ctx := context.Background()
	r, root := worktreeRuntime(t)
	for _, op := range []string{"remove", "delete"} {
		t.Run(op, func(t *testing.T) {
			row, wt := worktreeSession(t, r, op)
			saved := filepath.Join(t.TempDir(), "preserved-checkout")
			sentinel := "local fixture data"
			writeFile(t, filepath.Join(wt.Path, "untracked"), sentinel)
			if err := os.Rename(wt.Path, saved); err != nil {
				t.Fatal(err)
			}
			cleanup := func() WorktreeCleanup {
				in, err := r.InspectSessionWorktree(ctx, row.ID)
				if err != nil {
					t.Fatal(err)
				}
				out := boundCleanupFromInspection(in, op)
				out.KeepBranch = true
				out.Discard = nil
				if _, err = r.InspectSessionWorktree(ctx, row.ID); err != nil {
					t.Fatal(err)
				}
				return out
			}
			act := func(c WorktreeCleanup) (*WorktreeRefusal, bool, error) {
				if op == "delete" {
					x, e := r.DeleteSessionBound(ctx, row.ID, c)
					return x.Refusal, x.Result != nil, e
				}
				x, e := r.RemoveSessionWorktreeBound(ctx, row.ID, c)
				return x.Refusal, x.Result != nil, e
			}
			other := filepath.Join(canonicalDir(t), "unrelated")
			gitIn(t, root, "worktree", "add", "--detach", other, "HEAD")
			if e := os.Rename(other, other+"-saved"); e != nil {
				t.Fatal(e)
			}
			old := cleanup()
			refusal, success, err := act(old)
			if err != nil || success || refusal == nil || refusal.Code != WorktreeRefusalRegistrationPending {
				t.Fatalf("refusal=%+v success=%v err=%v", refusal, success, err)
			}
			if _, e := r.GetSession(ctx, row.ID); e != nil {
				t.Fatal(e)
			}
			// Explicit fixture-operator resolution: target path is absent; do not prune globally.
			gitIn(t, root, "worktree", "remove", "--force", wt.Path)
			refusal, success, err = act(old)
			if err != nil || success || refusal == nil || refusal.Code != WorktreeRefusalStale {
				t.Fatalf("old witness accepted: %+v %v %v", refusal, success, err)
			}
			fresh := cleanup()
			r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
			if _, success, err = act(fresh); success || !isHostCode(err, hostapi.CodePermissionDenied) {
				t.Fatalf("revocation: %v %v", success, err)
			}
			r.host.embedded.SetGrants(nil)
			if refusal, success, err = act(cleanup()); err != nil || !success || refusal != nil {
				t.Fatalf("fresh: %+v %v %v", refusal, success, err)
			}
			if got := readFile(t, filepath.Join(saved, "untracked")); got != sentinel {
				t.Fatal("preserved checkout changed")
			}
			if got := gitIn(t, root, "worktree", "list", "--porcelain"); !strings.Contains(got, "worktree "+other+"\n") {
				t.Fatal("unrelated registration pruned")
			}
			t.Logf("%s: registration refusal, stale confirmation, live revocation, explicit resolution and fresh success; checkout and unrelated registration retained", op)
		})
	}
	gen := r.Generation()
	view, err := r.ListWorktreeVault(ctx, gen)
	if err != nil || len(view.Items) != 0 {
		t.Fatalf("vault: %+v %v", view, err)
	}
	if _, err = r.InspectWorktreeVault(ctx, gen, "missing"); !isHostCode(err, hostapi.CodeNotFound) && !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("inspect missing: %v", err)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	if _, err = r.ListWorktreeVault(ctx, gen); !isHostCode(err, hostapi.CodePermissionDenied) {
		t.Fatalf("vault revoke: %v", err)
	}
	if _, err = r.ListWorktreeVault(ctx, gen+1); !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatalf("wrong generation: %v", err)
	}
}

func TestHBS08Wave0OwnerCommitBeforeScheduler(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { replyText(w, "scheduled fixture completed") }))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	ctx := context.Background()
	a, b := canonicalDir(t), canonicalDir(t)
	marker := filepath.Join(b, "ran")
	seed, err := lcx.Open(lcx.Options{Workspace: b, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	trigger := lcx.ScheduleTrigger{Kind: "once", At: time.Now().UTC().Add(2 * time.Second).Format(time.RFC3339Nano)}
	schedule, err := seed.CreateSchedule(ctx, lcx.ScheduleRequest{Name: "wave0", Kind: "shell", Command: "echo once >> ran", MissedPolicy: "run_once", Trigger: trigger})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := seed.NewSession(ctx, lcx.SessionOptions{Goal: "scheduled fixture"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := seed.CreateSchedule(ctx, lcx.ScheduleRequest{Name: "wave0-agent", Kind: "agent", SessionID: thread.ID, Prompt: "return the fixture greeting", Policy: "read-only", MissedPolicy: "run_once", Trigger: trigger})
	if err != nil {
		t.Fatal(err)
	}
	if err = seed.Close(); err != nil {
		t.Fatal(err)
	}
	if schedule.NextRunAt == nil {
		t.Fatal("schedule has no due time")
	}
	time.Sleep(time.Until(*schedule.NextRunAt) + 100*time.Millisecond)
	r := New()
	defer r.Close()
	calls := 0
	r.activateScheduler = func(owner context.Context, e *lcx.Engine) error {
		calls++
		if r.engine != e || r.generation != uint64(calls) || r.host == nil || owner.Err() != nil {
			t.Fatal("scheduler entered before owner commit")
		}
		return e.StartScheduler(owner)
	}
	if state, err := r.OpenWorkspace(ctx, a); err != nil || state.HostAPI != hostapi.APIVersion || state.SchedulerActivationUnknown {
		t.Fatalf("open A: %+v %v", state, err)
	}
	first := r.Owner()
	action, cancel := context.WithCancel(ctx)
	r.beforeOwnerCommit = cancel
	if _, err = r.OpenWorkspace(action, b); !errors.Is(err, context.Canceled) || r.Owner() != first || calls != 1 {
		t.Fatalf("failed switch: owner=%+v calls=%d err=%v", r.Owner(), calls, err)
	}
	observer, err := lcx.Open(lcx.Options{Workspace: b, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	before, err := observer.Schedule(ctx, schedule.ID)
	if err != nil || before.FireCount != 0 || before.LastRef != "" {
		t.Fatalf("unowned schedule changed: %+v %v", before, err)
	}
	beforeRun, err := observer.RunIdentity(ctx, thread.ID)
	if err != nil || beforeRun.RunID != "" {
		t.Fatalf("unowned run admitted: %+v %v", beforeRun, err)
	}
	jobs, err := observer.Jobs(ctx, lcx.JobQuery{})
	if err != nil || len(jobs) != 0 || exists(marker) {
		t.Fatalf("unowned admission: %+v %v", jobs, err)
	}
	if err = observer.Close(); err != nil {
		t.Fatal(err)
	}
	r.beforeOwnerCommit = nil
	action, cancel = context.WithCancel(ctx)
	defer cancel()
	activate := r.activateScheduler
	r.activateScheduler = func(owner context.Context, e *lcx.Engine) error {
		cancel()
		if err := activate(owner, e); err != nil {
			return err
		}
		return action.Err() // Lose the acknowledgement after the genuine activation.
	}
	state, err := r.OpenWorkspace(action, b)
	if err != nil || state.Workspace != b || !state.SchedulerActivationUnknown || calls != 2 {
		t.Fatalf("committed B: %+v %v activations=%d", state, err, calls)
	}
	waitUntil(t, "the owned schedule to settle", func() bool {
		jobs, err = r.engine.Jobs(ctx, lcx.JobQuery{})
		return err == nil && len(jobs) == 1 && jobs[0].State == "completed"
	})
	id, run := jobs[0].ID, jobs[0].RunID
	if jobs[0].ScheduleID != schedule.ID || id == "" {
		t.Fatalf("unexpected job: %+v", jobs[0])
	}
	var agentRun lcx.RunIdentity
	waitUntil(t, "the scheduled agent to settle", func() bool {
		agentRun, err = r.engine.RunIdentity(ctx, thread.ID)
		return err == nil && agentRun.RunID != "" && agentRun.Status == "completed"
	})
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	r.activateScheduler = nil
	if _, err = r.OpenWorkspace(ctx, b); err != nil {
		t.Fatal(err)
	}
	jobs, err = r.engine.Jobs(ctx, lcx.JobQuery{})
	if err != nil || len(jobs) != 1 || jobs[0].ID != id || jobs[0].RunID != run || readFile(t, marker) != "once\n" {
		t.Fatalf("reopen: %+v %v", jobs, err)
	}
	persisted, err := r.engine.Schedule(ctx, schedule.ID)
	if err != nil || persisted.FireCount != 1 || persisted.LastRef != id {
		t.Fatalf("persisted occurrence: %+v %v", persisted, err)
	}
	nextRun, err := r.engine.RunIdentity(ctx, thread.ID)
	agentFire, fireErr := r.engine.Schedule(ctx, agent.ID)
	if err != nil || fireErr != nil || nextRun.RunID != agentRun.RunID || nextRun.Epoch != agentRun.Epoch || agentFire.FireCount != 1 || agentFire.LastRef != agentRun.RunID {
		t.Fatalf("persisted run: %+v, occurrence: %+v, errors: %v %v", nextRun, agentFire, err, fireErr)
	}
	t.Logf("unowned candidate: zero jobs and runs; after committed B and lost ACK: Shell job=%s, Agent run=%s epoch=%d; same identities after reopen", id, nextRun.RunID, nextRun.Epoch)
}

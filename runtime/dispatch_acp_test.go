package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/acpclient"
	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func TestDispatchOMPProbe(t *testing.T) {
	e, _ := harnessEngine(t, "resume", true)
	ctx := t.Context()
	spec := dispatch.Spec{Harness: dispatch.OMP, Model: "b", Mode: "plan", Limits: dispatch.Limits{ExternalFallback: true}}
	before, err := e.DispatchAssessment(ctx, spec)
	if err != nil || !before.Registered || before.Probed || before.Admissible || before.Confirmed || before.ConfigDigest == "" {
		t.Fatalf("registration is not a probe: %+v %v", before, err)
	}
	probe, err := e.ProbeDispatch(ctx, spec)
	if err != nil || probe.ConfigDigest != before.ConfigDigest || !probe.Probed || probe.ProbedMS <= 0 || !probe.Confirmed || probe.Model != "b" || probe.Mode != "plan" || probe.Admissible || probe.Steer {
		t.Fatalf("probe without grant: %+v %v", probe, err)
	}
	rows, err := e.HarnessCatalog(ctx, "")
	if err != nil || !slices.ContainsFunc(rows, func(row HarnessCatalogEntry) bool {
		return row.Harness == dispatch.OMP && len(row.ConfigOptions) == 2 && row.ConfigOptions[0].CurrentValue == "b" && row.ConfigOptions[1].CurrentValue == "plan"
	}) {
		t.Fatalf("confirmed probe did not populate picker: %+v %v", rows, err)
	}
	spec.Mode = "unavailable"
	bad, err := e.ProbeDispatch(ctx, spec)
	if err != nil || !bad.Probed || bad.Confirmed || bad.Admissible || bad.Reason != "setup_required" {
		t.Fatalf("unsupported mode: %+v %v", bad, err)
	}
	spec.Limits.Tools = 1
	bad, err = e.ProbeDispatch(ctx, spec)
	if err != nil || bad.Probed || bad.ConfigDigest != "" || bad.Reason != "unsupported_budget" {
		t.Fatalf("hard cap bypass: %+v %v", bad, err)
	}
	if rows, err := e.ListSessions(ctx, 10, 0); err != nil || len(rows) != 0 {
		t.Fatalf("probe created sessions: %v %v", rows, err)
	}
}

func TestDispatchOMPManaged(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { testManagedOMP(t, false) })
	t.Run("envelope", func(t *testing.T) { testManagedOMP(t, true) })
}

func testManagedOMP(t *testing.T, v2 bool) {
	e, main := harnessEngine(t, "dispatch", false)
	s := newRunSupervisor(e)
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	now := time.Now().UnixMilli()
	limits := dispatch.Limits{ExternalFallback: true, DeadlineMS: now + 20000, WallMS: 20000, Files: 1, Bytes: 4096, PatchBytes: 8192}
	spec := dispatch.Spec{Harness: dispatch.OMP, Model: "b", Mode: "plan", GoalID: "goal", BindingID: "binding", Activation: "ready_only", Objective: "approved task", Paths: []string{"calls.log"}, FinalSHA256: config.Digest([]byte("prefix yes")), Limits: limits}
	if v2 {
		r := candidateRun{t: t, e: e}
		spec.SpecVersion, spec.ContractRev, spec.WorkUnitID, spec.EnvelopeID = 2, 3, "unit", "envelope"
		spec.Candidate = &dispatch.Candidate{Mode: "final_sha256", BaseOID: r.git("rev-parse", "HEAD"), TargetBranch: r.git("symbolic-ref", "HEAD")}
	}
	a, err := e.DispatchAssessment(ctx, spec)
	if err != nil || a.ConfigDigest == "" {
		t.Fatalf("assessment: %+v %v", a, err)
	}
	o := dispatch.Order{Spec: spec, ID: "order", Revision: 1, ConfigDigest: a.ConfigDigest, WorkspaceID: WorkspaceIDForCanonical(e.state.Workspace), Incarnation: e.state.DBIncarnation, BotID: "bot", GrantID: "grant", GrantRevision: 1, AuthorityRevision: 1, ScopeGeneration: 1, Issuer: "owner", EpisodeID: "episode"}
	o.Digest = dispatch.OrderDigest(o)
	j := dispatch.Job{Lease: dispatch.Lease{ID: "dispatch", Home: "home", Owner: "worker", Fence: 1, UntilMS: limits.DeadlineMS}, State: "admitting", StartedMS: now, DeadlineMS: limits.DeadlineMS, Order: o}
	var started dispatch.RunRef
	var starts, permissions int
	hooks := dispatch.Hooks{
		Guard: func(ctx context.Context, fn func() error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fn()
		},
		Started: func(_ context.Context, target dispatch.RunRef) error { starts++; started = target; return nil },
		Permission: func(_ context.Context, p dispatch.Permission) (string, error) {
			permissions++
			if p.Target != started || p.Title != "Write README" || p.ID == "" || !slices.Equal(p.Options, []string{"allow_once", "reject_once"}) {
				return "", errors.New("invalid permission")
			}
			return "allow_once", nil
		},
	}
	ev, err := s.ExecuteDispatch(ctx, j, hooks)
	if err != nil || ev.State != "succeeded" || ev.Target != started || ev.ExitCode == nil || *ev.ExitCode != 0 || !ev.Verified || !ev.CleanupConfirmed || !ev.SettingsConfirmed || ev.Changes.Files != 1 {
		t.Fatalf("dispatch evidence: %+v %v", ev, err)
	}
	if ev.Requests != 0 || ev.Tools != 0 || ev.VerifyMSUsed != 0 || ev.WallMS <= 0 || ev.FinalSHA256 != spec.FinalSHA256 {
		t.Fatalf("incorrect external accounting or proof: %+v", ev)
	}
	again, err := s.ExecuteDispatch(ctx, j, hooks)
	if err != nil || again.Digest != ev.Digest || starts != 1 || permissions != 1 {
		t.Fatalf("redelivery restarted: %+v %v starts=%d approvals=%d", again, err, starts, permissions)
	}
	row, err := e.store.Get(ctx, started.SessionID)
	if err != nil || row.Executor.RemoteID != "remote-test-1" || row.RunEpoch != 1 || row.Status != "completed" || !slices.Equal(storedHarnessSettings(row.Executor.Settings), []HarnessSetting{{ID: "model", Value: "b"}, {ID: "mode", Value: "plan"}}) {
		t.Fatalf("binding: %+v %v", row.Executor, err)
	}
	messages, err := e.store.RecentMessages(ctx, started.SessionID, 3)
	if err != nil || len(messages) != 2 || !strings.Contains(string(messages[1].JSON), "prefix yes") || strings.Contains(string(messages[1].JSON), "display-only") {
		t.Fatalf("isolated transcript: %+v %v", messages, err)
	}
	checkout, err := e.recordedRuntime(ctx, started.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(checkout.Path, "calls.log"))
	if err != nil || !slices.Equal(strings.Fields(string(log)), []string{"initialize", "session/new", "session/set_config_option", "session/set_config_option", "session/prompt", "yes"}) {
		t.Fatalf("actual wire effects: %q %v", log, err)
	}
	if _, err := os.Stat(filepath.Join(main, "calls.log")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dispatch wrote to main checkout")
	}
	e.runsMu.Lock()
	parked := e.harnesses.idle[started.SessionID]
	e.runsMu.Unlock()
	if parked != nil {
		t.Fatal("parked one-shot peer")
	}
}

func TestDispatchOMPPermission(t *testing.T) {
	p := acpclient.Permission{ID: "nonce", Title: "Change file\n/private/path", Options: []acpclient.PermissionOption{
		{Kind: "allow_always", OptionID: "allow_once"}, {Kind: "allow_once", OptionID: "yes"}, {Kind: "reject_once", OptionID: "no"},
	}}
	for _, choice := range []string{"allow_once", "reject_once", "allow_always", "yes", ""} {
		hooks := dispatch.Hooks{Permission: func(_ context.Context, q dispatch.Permission) (string, error) {
			if q.Title != "Change file" || q.ID != p.ID || !slices.Equal(q.Options, []string{"allow_once", "reject_once"}) {
				t.Fatalf("unsafe request: %+v", q)
			}
			return choice, nil
		}}
		want := map[string]string{"allow_once": "yes", "reject_once": "no"}[choice]
		if got := dispatchApproval(t.Context(), hooks, dispatch.RunRef{}, p); got != want {
			t.Fatalf("choice %q -> %q, want %q", choice, got, want)
		}
	}
	p.Title = "/private/path"
	got := dispatchApproval(t.Context(), dispatch.Hooks{Permission: func(context.Context, dispatch.Permission) (string, error) {
		t.Fatal("unsafe permission exposed")
		return "", nil
	}}, dispatch.RunRef{}, p)
	if got != "" {
		t.Fatal("unsafe permission approved")
	}
}

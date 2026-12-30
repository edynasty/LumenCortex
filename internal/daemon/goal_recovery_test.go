//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestGoalBreakerSurvivesCoincidentBudgetStopAndRestart(t *testing.T) {
	p := &goalProvider{replies: []string{"No new evidence"}}
	var cfg Config
	f := newBotFixture(t, func(c *Config) {
		c.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }
		cfg = *c
	})
	b := f.enable(t)
	spec := session.GoalSpec{BotID: b.id, AuthorityRevision: b.authority.Revision, Mode: "continuous", Objective: "Return a report", Acceptance: session.GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: session.CampaignLimits{Attempts: 3, Requests: 3, ActiveMS: 60000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()}}
	g := authorizeTestGoal(t, b, spec)
	g = waitGoal(t, b, g.ID, "blocked")
	waitBotSettlement(t, b)
	if err := f.d.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.cli.CloseIdleConnections()
	reopened, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Shutdown(context.Background())
	b, err = reopened.bots.lookup("muse")
	if err != nil || b.engine == nil {
		t.Fatalf("home unavailable: %v", err)
	}
	s := b.engine.BotStore()
	live, err := s.Goal(t.Context(), g.ID)
	if err != nil || live.State != "blocked" || live.Reason != "stall_no_progress" || live.Budget.Attempts != 3 || len(p.calls()) != 3 {
		t.Fatal(live, err)
	}
	limits := spec.Limits
	limits.Attempts++
	limits.Requests++
	if _, err = s.IncreaseGoalBudget(t.Context(), g.ID, live.Revision, limits); !errors.Is(err, session.ErrInvalidTransition) {
		t.Fatalf("budget bypassed breaker: %v", err)
	}
	if _, due, err := s.NextGoal(t.Context()); err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
}
func TestGoalWorkspaceTrustCascade(t *testing.T) {
	ctx := t.Context()
	p := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	defer close(p.release)
	f, b, spec := goalHome(t, p)
	d := f.d
	client, err := d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.workspaces.Open(ctx, client, makeWorkspaceDir(t, f.base, "target"), false)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Workspace.WorkspaceID
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	trust := func(on bool, cmd string) {
		t.Helper()
		doc, err := config.ReadDocument(filepath.Join(dir, config.FileName))
		if err != nil {
			t.Fatal(err)
		}
		botRPC[hostapi.ConfigTrustSetResult](t, f, hostapi.MethodConfigTrustSet, hostapi.ConfigTrustSetRequest{Scope: hostapi.Scope{WorkspaceID: id}, Trusted: on, ExpectedGlobalDigest: doc.Digest}, cmd)
	}
	trust(true, "trust-goal")
	binding := botRPC[hostapi.BotBindingView](t, f, hostapi.MethodBotBindingPut, hostapi.BotBindingPutRequest{BotID: b.id, WorkspaceID: id}, "goal-binding")
	spec.BindingID = binding.BindingID
	g := authorizeTestGoal(t, b, spec)
	select {
	case <-p.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Goal did not run")
	}
	refs := func() int {
		d.workspaces.mu.Lock()
		defer d.workspaces.mu.Unlock()
		return len(d.workspaces.byID[id].references)
	}
	if refs() != 1 {
		t.Fatal("missing reference")
	}
	trust(false, "revoke-goal")
	waitBotSettlement(t, b)
	g = waitGoal(t, b, g.ID, "blocked")
	if g.Reason != "workspace_untrusted" || refs() != 0 || g.ActiveAttempt != "" || g.Budget.Attempts != 1 {
		t.Fatal(g)
	}
	trust(true, "restore-trust")
	if _, err := b.engine.BotStore().GoalControl(ctx, g.ID, g.Revision, "resume"); err == nil {
		t.Fatal("trust restored stale binding")
	}
	if _, due, err := b.engine.BotStore().NextGoal(ctx); err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
}

//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

type dispatchFixture struct {
	*botFixture
	bot             *managedBot
	goal            session.Goal
	order           hostapi.DispatchResult
	start           hostapi.DispatchStartRequest
	workspace, path string
}

func dispatchHome(t *testing.T, p protocol.Provider, activation string) *dispatchFixture {
	t.Helper()
	f, b, spec := goalHome(t, p)
	path := dispatchRepo(t, f.base)
	return prepareDispatchFixture(t, f, b, spec, path, activation)
}

func dispatchRepo(t *testing.T, base string) string {
	t.Helper()
	ctx := t.Context()
	path := makeWorkspaceDir(t, base, "dispatch-target")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "base"}} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = path
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("test checkout: %s: %v", out, err)
		}
	}
	return path
}

func prepareDispatchFixture(t *testing.T, f *botFixture, b *managedBot, spec session.GoalSpec, path, activation string) *dispatchFixture {
	t.Helper()
	ctx := t.Context()
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	v, err := f.d.workspaces.Open(ctx, client, path, false)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Workspace.WorkspaceID
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := config.ReadDocument(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	botRPC[hostapi.ConfigTrustSetResult](t, f, hostapi.MethodConfigTrustSet, hostapi.ConfigTrustSetRequest{Scope: hostapi.Scope{WorkspaceID: id}, Trusted: true, ExpectedGlobalDigest: doc.Digest}, "trust")
	binding := botRPC[hostapi.BotBindingView](t, f, hostapi.MethodBotBindingPut, hostapi.BotBindingPutRequest{BotID: b.id, WorkspaceID: id}, "put")
	g, err := b.engine.BotStore().CreateGoal(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	contract := hostapi.WorkOrderSpec{GoalID: g.ID, BindingID: binding.BindingID, Harness: "lcx", Activation: activation, Objective: "Return accepted", Paths: []string{}, FinalSHA256: config.Digest([]byte("accepted")), Limits: hostapi.DispatchLimits{Requests: 2, Tools: 0, WallMS: 30000, DeadlineMS: spec.Limits.DeadlineMS}}
	o := botRPC[hostapi.DispatchResult](t, f, hostapi.MethodDispatchPrepareOrder, hostapi.PrepareOrderRequest{BotID: b.id, Spec: contract}, "prepare")
	if o.State != "prepared" || o.Digest == "" {
		t.Fatalf("prepare granted execution: %+v", o)
	}
	return &dispatchFixture{botFixture: f, bot: b, goal: g, order: o, start: hostapi.DispatchStartRequest{BotID: b.id, BindingID: binding.BindingID, WorkOrderRef: o.OrderID, ExpectedOrderRevision: o.Revision}, workspace: id, path: path}
}

func (f *dispatchFixture) decision() hostapi.OrderDecisionRequest {
	return hostapi.OrderDecisionRequest{BotID: f.bot.id, OrderID: f.order.OrderID, ExpectedOrderRevision: f.order.Revision, ExpectedDigest: f.order.Digest}
}
func (f *dispatchFixture) authorize(t *testing.T) {
	t.Helper()
	o := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchAuthorize, f.decision(), "grant")
	if o.State != "authorized" || o.OrderID != f.order.OrderID || o.Digest != f.order.Digest {
		t.Fatalf("grant mismatch: %+v", o)
	}
}
func (f *dispatchFixture) wait(t *testing.T, id string) dispatch.Job {
	t.Helper()
	return f.waitWithin(t, id, 8*time.Second)
}
func (f *dispatchFixture) waitWithin(t *testing.T, id string, bound time.Duration) dispatch.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), bound)
	defer cancel()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		j, err := f.bot.engine.BotStore().Dispatch(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Evidence != nil {
			f.bot.mu.Lock()
			w := f.bot.dispatches[id]
			f.bot.mu.Unlock()
			if w != nil {
				select {
				case <-w.done:
					if w.err != nil {
						t.Fatal(w.err)
					}
				case <-ctx.Done():
					t.Fatal("worker did not release Target")
				}
			}
			return j
		}
		select {
		case <-poll.C:
		case <-ctx.Done():
			t.Fatalf("dispatch did not settle: %s/%s fence=%d", j.State, j.Reason, j.Fence)
		}
	}
}

func TestDispatchNativeExactlyOnce(t *testing.T) {
	p := &goalProvider{replies: []string{"accepted"}}
	f := dispatchHome(t, p, "ready_only")
	ctx := t.Context()
	s := f.bot.engine.BotStore()
	for _, test := range []struct{ id, h string }{{"no-grant", ""}, {"mismatch", "omp"}} {
		req := f.start
		req.Harness = test.h
		if _, he, _ := callDaemonRPC[hostapi.DispatchResult](t, f.cli, f.token, hostapi.MethodDispatchStart, req, f.meta(test.id)); he == nil {
			t.Fatal("invalid start accepted", test.id)
		}
		if test.id == "no-grant" {
			f.authorize(t)
		}
	}
	page := botRPC[hostapi.BoundWorkspaces](t, f.botFixture, hostapi.MethodBotWorkspaceList, hostapi.DispatchPageRequest{BotID: f.bot.id}, "")
	if len(page.Items) != 1 || page.Items[0].Availability != "ready" || !slices.Equal(page.Items[0].AllowedHarnesses, []string{"lcx"}) {
		t.Fatalf("bound: %+v", page)
	}
	r := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchStart, f.start, "start")
	j := f.wait(t, r.DispatchID)
	if j.State != "succeeded" || j.Target.WorkspaceID != f.workspace || j.Target.RunID == "" || j.Target.Epoch != 1 || j.Target.CheckoutID == "" || j.Target.SessionID == f.goal.ControlSessionID {
		t.Fatalf("target: %s/%s %+v", j.State, j.Reason, j.Evidence)
	}
	for _, id := range []string{"start", "fresh"} {
		if retry := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchStart, f.start, id); retry.DispatchID != r.DispatchID || retry.Harness != "lcx" {
			t.Fatal("replayed order", retry)
		}
	}
	view := botRPC[hostapi.DispatchEvidenceView](t, f.botFixture, hostapi.MethodDispatchEvidence, hostapi.DispatchGetRequest{BotID: f.bot.id, DispatchID: j.ID}, "")
	if !view.Verified || !view.CleanupConfirmed || view.Requests == nil || *view.Requests != 1 || view.Harness != "lcx" || view.Target.RunID != j.Target.RunID {
		t.Fatalf("evidence: %+v", view)
	}
	if err := s.FinishDispatch(ctx, j.Lease, *j.Evidence, true); err != nil {
		t.Fatal(err)
	}
	g, err := s.Goal(ctx, f.goal.ID)
	if err != nil || g.State != "draft" || g.Budget.Requests != 1 || g.Budget.Attempts != 1 || len(p.calls()) != 1 {
		t.Fatalf("settlement: %+v calls=%d err=%v", g, len(p.calls()), err)
	}
	if _, err := s.NextDispatchAck(ctx); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("outstanding ACK: %v", err)
	}
}

func TestDispatchRevokeLiveOwner(t *testing.T) {
	p := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	f := dispatchHome(t, p, "ready_only")
	defer close(p.release)
	f.authorize(t)
	r := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchStart, f.start, "start")
	select {
	case <-p.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no native request")
	}
	botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchRevoke, f.decision(), "revoke")
	j := f.wait(t, r.DispatchID)
	if j.State == "succeeded" || !j.Evidence.CleanupConfirmed || j.Target.RunID == "" {
		t.Fatalf("revoked owner: %+v", j.Evidence)
	}
	g, err := f.bot.engine.BotStore().Goal(t.Context(), f.goal.ID)
	if err != nil || g.State != "blocked" || g.Budget.Attempts != 1 {
		t.Fatalf("revocation resumed Goal: %+v %v", g, err)
	}
	pool := f.d.workspaces
	pool.mu.Lock()
	refs := len(pool.byID[f.workspace].references)
	pool.mu.Unlock()
	if refs != 0 {
		t.Fatalf("leaked execution references: %d", refs)
	}
}

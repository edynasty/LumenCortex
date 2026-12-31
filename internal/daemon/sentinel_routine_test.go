//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/protocol"
)

func enableSentinelRoutine(t *testing.T, f *botFixture, b *managedBot, p *sentinelProvider, spec session.RoutineSpec) hostapi.RoutineView {
	t.Helper()
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	p.tool, p.args = "propose_routine", string(raw)
	botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotTurnStart, hostapi.BotTurnStartRequest{BotID: b.id, BindingID: spec.BindingID, Input: "Suggest a bounded report"}, "suggest")
	waitBotSettlement(t, b)
	proposals := botRPC[hostapi.RoutineListView](t, f, hostapi.MethodRoutineProposals, hostapi.SentinelListRequest{BotID: b.id}, "")
	if len(proposals.Routines) != 1 || len(p.calls()) != 2 {
		t.Fatalf("proposal not isolated: %+v", proposals)
	}
	r := proposals.Routines[0]
	cmd := hostapi.RoutineControlRequest{BotID: b.id, RoutineID: r.ID, ExpectedRevision: r.Revision, ExpectedDigest: r.Digest}
	ack := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodRoutineApprove, cmd, "approve")
	if ack.State != "approved_disabled" || ack.GoalID != "" || len(p.calls()) != 2 {
		t.Fatalf("approval unexpectedly started work: %+v", ack)
	}
	cmd.ExpectedRevision = ack.Revision
	enabled := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodRoutineEnable, cmd, "activate")
	if enabled.GoalID == "" || enabled.State != "enabled" {
		t.Fatal(enabled)
	}
	return botRPC[hostapi.RoutineView](t, f, hostapi.MethodRoutineGet, hostapi.RoutineGetRequest{BotID: b.id, RoutineID: r.ID}, "")
}

func TestSentinelScheduledDiscoveryThroughIPC(t *testing.T) {
	ctx := t.Context()
	p := &sentinelProvider{}
	f, b, base := goalHome(t, p)
	store := b.engine.BotStore()
	src, err := store.CreateGoal(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Now().UTC().Truncate(time.Second).Add(5 * time.Minute)
	limits := base.Limits
	limits.DeadlineMS = first.Add(72 * time.Hour).UnixMilli()
	quota := session.RoutineQuota{Attempts: 2, Requests: 3, Tools: 0, ActiveMS: 60000}
	r := enableSentinelRoutine(t, f, b, p, session.RoutineSpec{Title: "Daily review", Mode: "watch", Objective: base.Objective, Acceptance: base.Acceptance, Limits: limits,
		RequestedTools: []string{}, Discovery: true, MaxItemsPerScan: 1, Window: &session.RoutineWindow{Period: "daily", MaxEpisodes: 1, Limits: quota}, EpisodeLimits: &quota,
		Trigger: session.RoutineTrigger{Kind: "runtime_event", Source: src.ControlSessionID, EventType: "run.stopped", IntervalSeconds: 86400, At: first.Format(time.RFC3339)}})
	if r.Spec.MaxItemsPerScan != 1 || r.Spec.Window == nil || r.Spec.Window.Period != "daily" || r.Spec.Window.MaxEpisodes != 1 || r.Spec.Window.Limits != hostapi.RoutineQuota(quota) || r.Spec.EpisodeLimits == nil || *r.Spec.EpisodeLimits != hostapi.RoutineQuota(quota) {
		t.Fatal("Owner could not inspect reviewed limits", r)
	}
	scan := func(at time.Time) {
		t.Helper()
		b.mu.Lock()
		defer b.mu.Unlock()
		d := goalSource{bot: b, engine: b.engine}
		if err := d.scanDueWatches(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	scan(first)
	next, err := store.NextRoutineDue(ctx)
	if err != nil || !next.Equal(first.Add(24*time.Hour)) || len(p.calls()) != 2 {
		t.Fatalf("empty scan: next=%v err=%v", next, err)
	}
	for _, id := range []string{"one", "two"} {
		if _, err := store.AppendRuntimeEvent(ctx, pluginapi.Event{ID: id, TaskID: id, RunID: "run", SessionID: src.ControlSessionID, Type: "run.stopped"}); err != nil {
			t.Fatal(err)
		}
	}
	scan(first)
	scan(next.Add(-time.Millisecond))
	if g, err := store.Goal(ctx, r.GoalID); err != nil || g.State != "waiting_event" || g.EpisodeID != "" {
		t.Fatalf("early discovery: %+v %v", g, err)
	}
	scan(next)
	scan(next)
	g, err := store.Goal(ctx, r.GoalID)
	if err != nil || g.State != "ready" || g.EpisodeID == "" {
		t.Fatal(g, err)
	}
	if event, _, err := store.GoalEpisodeEvent(ctx, g.EpisodeID); err != nil || event != "one" {
		t.Fatal(event, err)
	}
	stop := hostapi.RoutineControlRequest{BotID: b.id, RoutineID: r.ID, ExpectedRevision: r.Revision, ExpectedDigest: r.Digest}
	botRPC[hostapi.SentinelResult](t, f, hostapi.MethodRoutineRevoke, stop, "revoke")
	scan(next.Add(24 * time.Hour))
	if g, err = store.Goal(ctx, r.GoalID); err != nil || g.State != "cancelled" || g.Budget.Attempts != 0 || len(p.calls()) != 2 {
		t.Fatal(g, err)
	}
}

func TestSentinelEventDiscoveryLosesApprovalBeforeScan(t *testing.T) {
	ctx, p := t.Context(), &sentinelProvider{}
	f, b, base := goalHome(t, p)
	store := b.engine.BotStore()
	src, err := store.CreateGoal(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	r := enableSentinelRoutine(t, f, b, p, session.RoutineSpec{Title: "Reports", Mode: "watch", Objective: base.Objective, Acceptance: base.Acceptance, Limits: base.Limits, RequestedTools: []string{}, Discovery: true, Trigger: session.RoutineTrigger{Kind: "runtime_event", Source: src.ControlSessionID, EventType: "run.stopped"}})
	b.mu.Lock()
	defer b.mu.Unlock()
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	event, err := store.AppendRuntimeEvent(ctx, pluginapi.Event{ID: "work", TaskID: "task", RunID: "run", SessionID: src.ControlSessionID, Type: "run.stopped"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := store.Goal(ctx, r.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if cursor, err := b.watchWatermark(ctx, client, g); err != nil || cursor != event.Cursor {
		t.Fatal(cursor, err)
	}
	// Simulate the interval between the live gate change and Home reconciliation.
	client.Gate.SetGrants([]string{hostapi.CapRoutineManage, hostapi.CapBotManage, hostapi.CapBotMemoryRead, hostapi.CapBotInteract, hostapi.CapGoalAuthorize, hostapi.CapGoalManage})
	d := goalSource{bot: b, engine: b.engine}
	if err := d.pollWatches(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := store.Goal(ctx, r.GoalID)
	if err != nil || got.State != "blocked" || got.Reason != "routine_revoked" || got.EpisodeID != "" || len(p.calls()) != 2 {
		t.Fatal(got, err)
	}
}

type runningRoutineProvider struct {
	sentinelProvider
	work blockingProvider
}

func (p *runningRoutineProvider) Complete(ctx context.Context, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	out, err := p.sentinelProvider.Complete(ctx, r)
	if len(p.calls()) > 2 {
		return p.work.Complete(ctx, r)
	}
	return out, err
}

func TestSentinelRoutineRevokesExactBoundRun(t *testing.T) {
	for _, reason := range []string{"command", "scope_generation"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			p := &runningRoutineProvider{work: blockingProvider{started: make(chan struct{}), release: make(chan struct{})}}
			defer close(p.work.release)
			f, b, base := goalHome(t, p)
			d := f.d
			client, err := d.clients.Authenticate(f.token)
			if err != nil {
				t.Fatal(err)
			}
			opened, err := d.workspaces.Open(ctx, client, makeWorkspaceDir(t, f.base, "routine"), false)
			if err != nil {
				t.Fatal(err)
			}
			target := opened.Workspace.WorkspaceID
			dir, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			doc, err := config.ReadDocument(filepath.Join(dir, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			botRPC[hostapi.ConfigTrustSetResult](t, f, hostapi.MethodConfigTrustSet, hostapi.ConfigTrustSetRequest{Scope: hostapi.Scope{WorkspaceID: target}, Trusted: true, ExpectedGlobalDigest: doc.Digest}, "trust")
			binding := botRPC[hostapi.BotBindingView](t, f, hostapi.MethodBotBindingPut, hostapi.BotBindingPutRequest{BotID: b.id, WorkspaceID: target}, "binding")
			r := enableSentinelRoutine(t, f, b, &p.sentinelProvider, session.RoutineSpec{Title: "Report", Mode: "continuous", BindingID: binding.BindingID, Objective: base.Objective, Acceptance: base.Acceptance, Limits: base.Limits, RequestedTools: []string{}, Trigger: session.RoutineTrigger{Kind: "once"}})
			select {
			case <-p.work.started:
			case <-time.After(5 * time.Second):
				t.Fatal("routine never reached request")
			}
			page := botRPC[hostapi.BotChatListView](t, f, hostapi.MethodBotChatList, hostapi.BotChatListRequest{BotID: b.id}, "")
			if page.Busy == nil || !*page.Busy || page.RunningChat != nil || len(page.Chats) != 1 || page.Chats[0].TurnID != "" {
				t.Fatal("routine must hold the slot without disclosing its target", page)
			}
			refs := func() int {
				d.workspaces.mu.Lock()
				defer d.workspaces.mu.Unlock()
				return len(d.workspaces.byID[target].references)
			}
			if refs() != 1 {
				t.Fatal("missing reference")
			}
			stop := hostapi.RoutineControlRequest{BotID: b.id, RoutineID: r.ID, ExpectedRevision: r.Revision, ExpectedDigest: r.Digest}
			if reason == "command" {
				result := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodRoutineRevoke, stop, "revoke")
				if result.State != "revoked" || result.Revision <= r.Revision {
					t.Fatal(result)
				}
			} else if err := d.clients.SetWorkspaceScopes("owner", []string{target}); err != nil {
				t.Fatal(err)
			}
			waitBotSettlement(t, b)
			g := waitGoal(t, b, r.GoalID, "cancelled")
			live, err := b.engine.BotStore().Routine(ctx, r.ID)
			if err != nil || live.State != "revoked" || live.Revision <= r.Revision || live.GrantRevision <= r.GrantRevision || refs() != 0 || g.ActiveAttempt != "" || g.Budget.Attempts != 1 || g.DueMS != 0 || len(p.calls()) != 3 {
				t.Fatal(live, g, err)
			}
			stop.ExpectedRevision = live.Revision
			if _, he, _ := callDaemonRPC[hostapi.SentinelResult](t, f.cli, f.token, hostapi.MethodRoutineEnable, stop, f.meta("revive")); he == nil || he.Code != hostapi.CodePreconditionFailed {
				t.Fatalf("revoked grant resumed: %v", he)
			}
		})
	}
}

//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Use the actual daemon, private Engine, UDS and scheduler. Only the model's
// replies are scripted; the first request must have the native tool schema.
type sentinelProvider struct {
	goalProvider
	tool, args string
	resumed    chan struct{}
}

func (p *sentinelProvider) Complete(_ context.Context, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r.Tools = slices.Clone(r.Tools)
	r.Messages = slices.Clone(r.Messages)
	p.requests = append(p.requests, r)
	if len(p.requests) == 1 {
		for _, tool := range r.Tools {
			if tool.Name == p.tool {
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "sentinel-request", Name: p.tool, Arguments: json.RawMessage(p.args)}}}, FinishReason: "tool_calls"}, nil
			}
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "missing tool"}, FinishReason: "stop"}, nil
	}
	if len(p.requests) == 2 && p.resumed != nil {
		close(p.resumed)
	}
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: `{"result":"accepted"}`}, FinishReason: "stop"}, nil
}

func sentinelHome(t *testing.T, p *sentinelProvider) (*botFixture, *managedBot, func() *managedBot) {
	t.Helper()
	var cfg Config
	f := newBotFixture(t, func(c *Config) {
		c.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }
		cfg = *c
	})
	return f, f.enable(t), func() *managedBot {
		t.Helper()
		if err := f.d.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.cli.CloseIdleConnections()
		d, err := Start(cfg)
		if err != nil {
			t.Fatal(err)
		}
		f.d = d
		f.cli = newDurableUnixClient(d.Endpoint().SocketPath)
		cli := f.cli
		t.Cleanup(func() { cli.CloseIdleConnections(); _ = d.Shutdown(context.Background()) })
		b, err := d.bots.lookup("muse")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}

func loseSentinelReceipt(t *testing.T, f *botFixture, method string, p any) {
	t.Helper()
	ctx := t.Context()
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, `CREATE TRIGGER interrupt_receipt BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='gap' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'lost receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.SentinelResult](t, f.cli, f.token, method, p, f.meta("gap")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("missing receipt did not fail closed: %v", he)
	}
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, `DROP TRIGGER interrupt_receipt`); err != nil {
		t.Fatal(err)
	}
}

func pendingCard(t *testing.T, f *botFixture) hostapi.CardView {
	t.Helper()
	list := botRPC[hostapi.CardListView](t, f, hostapi.MethodCardList, hostapi.SentinelListRequest{BotID: "muse"}, "")
	if len(list.Cards) != 1 || list.Cards[0].State != "pending" {
		t.Fatalf("card list: %+v", list)
	}
	return list.Cards[0]
}

func TestSentinelIPCGoalRestartDecisionAndReceiptGap(t *testing.T) {
	p := &sentinelProvider{tool: "show_card", args: `{"kind":"confirm","title":"Run the private check?"}`}
	f, b, restart := sentinelHome(t, p)
	for _, cap := range daemonHandshakeCapabilities(f.d.clients.Gate("owner"), 16) {
		if hostapi.IsSentinelCapability(cap.Name) {
			t.Fatalf("1.16 advertised %s", cap.Name)
		}
	}
	if _, he, _ := callDaemonRPCRawVersion(t, f.cli, f.token, "1.16", hostapi.MethodCardList, hostapi.SentinelListRequest{BotID: b.id}, nil); he == nil || he.Code != hostapi.CodeNotSupported {
		t.Fatalf("legacy invocation: %v", he)
	}
	g := authorizeTestGoal(t, b, session.GoalSpec{BotID: b.id, AuthorityRevision: b.authority.Revision, Mode: "continuous", Objective: "Run the private check", Acceptance: session.GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: session.CampaignLimits{Attempts: 2, Tools: 2, Requests: 2, ActiveMS: 240000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()}})
	g = waitGoal(t, b, g.ID, "awaiting_card")
	waitBotSettlement(t, b)
	card := pendingCard(t, f)
	if g.ActiveAttempt != "" || g.Budget.Requests != 1 || g.Budget.Tools != 1 || card.GoalID != g.ID || card.TurnID != "" || len(p.calls()) != 1 {
		t.Fatal(g, card)
	}
	b = restart()
	after := pendingCard(t, f)
	if after.ID != card.ID || after.ExpiresMS != card.ExpiresMS || after.Digest != card.Digest || len(p.calls()) != 1 {
		t.Fatal(after)
	}
	answer := hostapi.CardAnswerRequest{BotID: b.id, CardID: card.ID, ChoiceID: "confirm", ExpectedRevision: card.Revision, ExpectedDecisionDigest: card.Digest}
	stale := answer
	stale.ExpectedRevision++
	if _, he, _ := callDaemonRPC[hostapi.SentinelResult](t, f.cli, f.token, hostapi.MethodCardAnswer, stale, f.meta("stale")); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale answer: %v", he)
	}
	loseSentinelReceipt(t, f, hostapi.MethodCardAnswer, answer)
	g = waitGoal(t, b, g.ID, "completed")
	waitBotSettlement(t, b)
	get := hostapi.CardGetRequest{BotID: b.id, CardID: card.ID}
	d := botRPC[hostapi.CardView](t, f, hostapi.MethodCardDecision, get, "")
	if g.Budget.Requests != 2 || g.Budget.Attempts != 2 || g.Budget.Tools != 1 || d.ContinuationState != "consumed" || d.DecisionID == "" || d.ContinuationID == "" || d.State != "answered" {
		t.Fatal(g.Budget, d)
	}
	b = restart()
	replay := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodCardAnswer, answer, "gap")
	if replay.DecisionID != d.DecisionID || replay.ContinuationID != d.ContinuationID || replay.GoalID != g.ID {
		t.Fatal(replay)
	}
	changed := answer
	changed.ChoiceID = "reject"
	if _, he, _ := callDaemonRPC[hostapi.SentinelResult](t, f.cli, f.token, hostapi.MethodCardAnswer, changed, f.meta("gap")); he == nil || he.Code != hostapi.CodeIdempotencyConflict {
		t.Fatal(he)
	}
	if _, he, _ := callDaemonRPC[hostapi.SentinelResult](t, f.cli, f.token, hostapi.MethodCardAnswer, answer, f.meta("another")); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatal(he)
	}
	history, err := b.engine.BotStore().GoalHistory(t.Context(), g.ID, 0, 4)
	calls := p.calls()
	if err != nil || len(history) != 2 || history[0].SessionID != history[1].SessionID || history[1].Epoch != history[0].Epoch+1 || len(calls) != 2 || calls[0].CacheAffinity == "" || calls[1].CacheAffinity != calls[0].CacheAffinity {
		t.Fatalf("unexpected replay: %+v %v, calls=%d", history, err, len(calls))
	}
	decisions := 0
	for _, m := range calls[1].Messages {
		if m.Origin == protocol.OriginRuntimeNotice && strings.Contains(m.Content, d.DecisionID) && strings.Contains(m.Content, "confirm") {
			decisions++
		}
	}
	if decisions != 1 {
		t.Fatalf("expected one decision notice; got %d", decisions)
	}
}

func TestSentinelIPCDirectChoice(t *testing.T) {
	p := &sentinelProvider{tool: "show_card", args: `{"kind":"choice","title":"Format?","options":[{"id":"brief","label":"Brief"},{"id":"full","label":"Full"}]}`, resumed: make(chan struct{})}
	f, b, _ := goalHome(t, p)
	turn := botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotTurnStart, hostapi.BotTurnStartRequest{BotID: b.id, Input: "Choose a format"}, "direct")
	waitBotSettlement(t, b)
	orig := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, hostapi.BotTurnGetRequest{BotID: b.id, TurnID: turn.TurnID}, "")
	card := pendingCard(t, f)
	if orig.State != "awaiting_card" || card.GoalID != "" || card.TurnID != turn.TurnID || card.Spec.Options[0].ID != "brief" || len(p.calls()) != 1 {
		t.Fatal(orig, card)
	}
	a := hostapi.CardAnswerRequest{BotID: b.id, CardID: card.ID, ChoiceID: "brief", ExpectedRevision: card.Revision, ExpectedDecisionDigest: card.Digest}
	d := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodCardAnswer, a, "answer")
	select {
	case <-p.resumed:
	case <-time.After(5 * time.Second):
		t.Fatal("direct answer never resumed")
	}
	waitBotSettlement(t, b)
	v := botRPC[hostapi.CardView](t, f, hostapi.MethodCardGet, hostapi.CardGetRequest{BotID: b.id, CardID: card.ID}, "")
	if v.ContinuationState != "consumed" || v.ContinuationTurnID == "" || v.ContinuationTurnID == turn.TurnID || v.DecisionID != d.DecisionID || v.ChoiceID != "brief" {
		t.Fatal(v)
	}
	got := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, hostapi.BotTurnGetRequest{BotID: b.id, TurnID: v.ContinuationTurnID}, "")
	if got.State != "completed" || got.Text != `{"result":"accepted"}` || got.SessionID != orig.SessionID || got.Epoch != orig.Epoch+1 {
		t.Fatal(got)
	}
	if replay := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodCardAnswer, a, "answer"); replay != d || len(p.calls()) != 2 {
		t.Fatal(replay)
	}
}

func TestSentinelIPCRoutineGrantAndRecovery(t *testing.T) {
	spec := session.RoutineSpec{Title: "Already approved", Mode: "continuous", Objective: "Private report", Acceptance: session.GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: session.CampaignLimits{Attempts: 2, Requests: 2, Tools: 0, ActiveMS: 180000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()}, RequestedTools: []string{}, Trigger: session.RoutineTrigger{Kind: "once"}}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	p := &sentinelProvider{tool: "propose_routine", args: string(raw)}
	f, b, restart := sentinelHome(t, p)
	botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotTurnStart, hostapi.BotTurnStartRequest{BotID: b.id, Input: "Suggest a report"}, "proposal")
	waitBotSettlement(t, b)
	list := hostapi.SentinelListRequest{BotID: b.id}
	proposals := botRPC[hostapi.RoutineListView](t, f, hostapi.MethodRoutineProposals, list, "")
	if len(proposals.Routines) != 1 || len(p.calls()) != 2 {
		t.Fatal(proposals)
	}
	r := proposals.Routines[0]
	if r.State != "proposed" || r.GrantID != "" || r.GoalID != "" || r.Spec.Title != spec.Title || r.Spec.RequestedTools == nil {
		t.Fatal(r)
	}
	cmd := hostapi.RoutineControlRequest{BotID: b.id, RoutineID: r.ID, ExpectedRevision: r.Revision, ExpectedDigest: r.Digest}
	if _, he, _ := callDaemonRPC[hostapi.SentinelResult](t, f.cli, f.token, hostapi.MethodRoutineEnable, cmd, f.meta("early")); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatal(he)
	}
	approved := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodRoutineApprove, cmd, "approve")
	active := botRPC[hostapi.RoutineListView](t, f, hostapi.MethodRoutineList, list, "")
	if approved.State != "approved_disabled" || approved.GoalID != "" || len(active.Routines) != 1 || active.Routines[0].GrantID == "" || len(p.calls()) != 2 {
		t.Fatal(approved, active)
	}
	cmd.ExpectedRevision = approved.Revision
	loseSentinelReceipt(t, f, hostapi.MethodRoutineEnable, cmd)
	get := hostapi.RoutineGetRequest{BotID: b.id, RoutineID: r.ID}
	live := botRPC[hostapi.RoutineView](t, f, hostapi.MethodRoutineGet, get, "")
	g := waitGoal(t, b, live.GoalID, "completed")
	waitBotSettlement(t, b)
	b = restart()
	again := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodRoutineEnable, cmd, "gap")
	history := botRPC[hostapi.GoalHistoryView](t, f, hostapi.MethodRoutineHistory, get, "")
	calls := p.calls()
	if again.State != "enabled" || again.GoalID != g.ID || len(history.Attempts) != 1 || history.Attempts[0].Decision != "completed" || len(calls) != 3 || len(calls[2].Tools) != 0 || g.Budget.Tools != 0 {
		t.Fatal(again, history, len(calls))
	}
	if id, _, err := b.engine.BotStore().NextGoal(t.Context()); err != nil || id != "" {
		t.Fatal(id, err)
	}
}

func TestSentinelIPCNotificationNoSecretOrReplay(t *testing.T) {
	const env = "LCX_NOTIFY_OFFLINE"
	t.Setenv(env, "") // the adapter must stop before resolving or dialing a destination
	p := &sentinelProvider{}
	f, b, restart := sentinelHome(t, p)
	channel := hostapi.NotificationChannelPutRequest{BotID: b.id, ChannelID: "alerts", Kind: "webhook", Endpoint: "https://alerts.example/notify", SecretEnv: env}
	created := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodNotificationChannelPut, channel, "put")
	cmd := hostapi.NotificationChannelRequest{BotID: b.id, ChannelID: created.ID, ExpectedRevision: created.Revision}
	loseSentinelReceipt(t, f, hostapi.MethodNotificationChannelTest, cmd)
	list := hostapi.SentinelListRequest{BotID: b.id}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	var n hostapi.NotificationView
	for {
		page := botRPC[hostapi.NotificationListView](t, f, hostapi.MethodNotificationList, list, "")
		if len(page.Deliveries) != 1 {
			t.Fatal(page)
		}
		n = page.Deliveries[0]
		if n.State == "unavailable" {
			break
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal(n)
		}
	}
	restart()
	replay := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodNotificationChannelTest, cmd, "gap")
	if replay.State != "queued" || replay.DeliveryID != n.ID || n.Attempts != 1 || n.Reason != "credential_unavailable" || len(p.calls()) > 0 {
		t.Fatal(replay, n)
	}
	disabled := botRPC[hostapi.SentinelResult](t, f, hostapi.MethodNotificationChannelDisable, cmd, "disable")
	public := botRPC[hostapi.NotificationChannelsView](t, f, hostapi.MethodNotificationChannels, list, "")
	if len(public.Channels) != 1 || public.Channels[0].State != "disabled" || public.Channels[0].Revision != disabled.Revision {
		t.Fatal(public)
	}
	rec, err := f.d.globalReceipts.Get(t.Context(), f.ns, "put", "owner")
	if err != nil || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") || strings.Contains(rec.ResultJSON, env) || strings.Contains(rec.ResultJSON, "alerts.example") {
		t.Fatal("channel receipt was not private", err)
	}
}

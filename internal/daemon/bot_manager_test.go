//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/protocol"
)

type botFixture struct {
	d         *Daemon
	base      string
	cli       *http.Client
	token, ns string
}

func newBotFixture(t *testing.T, configure func(*Config)) *botFixture {
	t.Helper()
	d, base, cli := newTestDaemonWithConfig(t, configure)
	f := &botFixture{d: d, base: base, cli: cli, token: registerAdminClient(t, d, "owner")}
	hs := botRPC[hostapi.HandshakeResponse](t, f, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "bot", HostAPI: hostapi.APIVersion}, "")
	f.ns = hs.CommandNamespace
	if f.ns == "" {
		t.Fatal("no durable namespace")
	}
	v := botRPC[hostapi.BotView](t, f, hostapi.MethodBotCreate, hostapi.BotCreateRequest{BotID: "muse", DisplayName: "Muse"}, "create")
	if v.Enabled || v.State != "disabled" {
		t.Fatalf("creation granted execution: %+v", v)
	}
	return f
}

func (f *botFixture) meta(id string) *hostapi.IPCCommandMeta {
	if id == "" {
		return nil
	}
	return &hostapi.IPCCommandMeta{CommandNamespace: f.ns, CommandID: id}
}

func botRPC[T any](t *testing.T, f *botFixture, method string, p any, id string) T {
	t.Helper()
	v, he, _ := callDaemonRPC[T](t, f.cli, f.token, method, p, f.meta(id))
	if he != nil {
		t.Fatalf("%s (%s): %v", method, id, he)
	}
	return v
}

func (f *botFixture) enable(t *testing.T) *managedBot {
	t.Helper()
	v := botRPC[hostapi.BotView](t, f, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, "enable")
	if v.State != "ready" || !v.Enabled {
		t.Fatal(v)
	}
	b, err := f.d.bots.lookup("muse")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitBotSettlement(t *testing.T, b *managedBot) {
	t.Helper()
	b.mu.Lock()
	active := b.active
	b.mu.Unlock()
	if active == nil {
		return
	}
	select {
	case <-active.done:
		if active.err != nil {
			t.Fatal(active.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Turn was not settled")
	}
}

func TestBotPersonalIPCVersionCASAndReceipts(t *testing.T) {
	f := newBotFixture(t, func(*Config) {})
	get := hostapi.BotMemoryGetRequest{BotID: "muse"}
	if _, he, _ := callDaemonRPCRawVersion(t, f.cli, f.token, "1.19", hostapi.MethodBotSoulGet, get, nil); he == nil || he.Code != hostapi.CodeNotSupported {
		t.Fatalf("1.19 exposed 1.20 method: %v", he)
	}
	old := botRPC[hostapi.BotMemoryView](t, f, hostapi.MethodBotSoulGet, get, "")
	write := hostapi.BotMemoryUpdateRequest{BotID: "muse", Content: "Prefer careful explanations", ExpectedDigest: old.Digest}
	saved := botRPC[hostapi.BotMemoryUpdateResult](t, f, hostapi.MethodBotSoulUpdate, write, "personality")
	if got := botRPC[hostapi.BotMemoryView](t, f, hostapi.MethodBotSoulGet, get, ""); got.Content != write.Content || got.Digest != saved.Digest || saved.Digest == old.Digest {
		t.Fatal("SOUL update lost")
	}
	if _, he, _ := callDaemonRPC[hostapi.BotMemoryUpdateResult](t, f.cli, f.token, hostapi.MethodBotSoulUpdate, write, f.meta("stale-soul")); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale SOUL: %v", he)
	}
	put := hostapi.BotSkillPutRequest{BotID: "muse", Name: "report", Content: "Describe only confirmed changes"}
	created := botRPC[hostapi.BotSkillResult](t, f, hostapi.MethodBotSkillPut, put, "put")
	if again := botRPC[hostapi.BotSkillResult](t, f, hostapi.MethodBotSkillPut, put, "put"); again != created || created.Digest == "" {
		t.Fatal("replay changed skill")
	}
	list := func() []hostapi.BotSkillInfo {
		return botRPC[hostapi.BotSkillListView](t, f, hostapi.MethodBotSkillList, hostapi.BotGetRequest{BotID: "muse"}, "").Skills
	}
	if got := list(); len(got) != 1 || got[0].Name != "report" || got[0].Digest != created.Digest {
		t.Fatal(got)
	}
	if got := botRPC[hostapi.BotSkillView](t, f, hostapi.MethodBotSkillGet, hostapi.BotSkillGetRequest{BotID: "muse", Name: "report"}, ""); got.Content != put.Content || got.Digest != created.Digest {
		t.Fatal("wrong skill")
	}
	put.ExpectedDigest, put.Content = created.Digest, "Review complete changes"
	if _, he, _ := callDaemonRPC[hostapi.BotSkillResult](t, f.cli, f.token, hostapi.MethodBotSkillPut, put, f.meta("put")); he == nil || he.Code != hostapi.CodeIdempotencyConflict {
		t.Fatal("reused identity allowed different input", he)
	}
	next := botRPC[hostapi.BotSkillResult](t, f, hostapi.MethodBotSkillPut, put, "revise")
	del := hostapi.BotSkillDeleteRequest{BotID: "muse", Name: "report", ExpectedDigest: created.Digest}
	if _, he, _ := callDaemonRPC[hostapi.BotSkillResult](t, f.cli, f.token, hostapi.MethodBotSkillDelete, del, f.meta("stale-skill")); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale delete: %v", he)
	}
	del.ExpectedDigest = next.Digest
	botRPC[hostapi.BotSkillResult](t, f, hostapi.MethodBotSkillDelete, del, "remove")
	if len(list()) != 0 {
		t.Fatal("deleted skill still present")
	}
	put.ExpectedDigest = next.Digest
	for method, request := range map[string]any{hostapi.MethodBotSkillDelete: del, hostapi.MethodBotSkillPut: put} {
		// The other editor removed the expected digest before this command.
		// Replaying the same ID must see the same definite refusal, not an
		// uncertain outcome which would block all further Desktop commands.
		for range 2 {
			_, he, _ := callDaemonRPC[hostapi.BotSkillResult](t, f.cli, f.token, method, request, f.meta("gone-"+method))
			if he == nil || he.Code != hostapi.CodePreconditionFailed {
				t.Fatalf("concurrent removal %s: %v", method, he)
			}
		}
	}
	for id, private := range map[string]string{"personality": write.Content, "revise": put.Content} {
		rec, err := f.d.globalReceipts.Get(t.Context(), f.ns, id, "owner")
		if err != nil || strings.Contains(rec.ResultJSON, private) {
			t.Fatalf("private receipt: %v", err)
		}
	}
}

func TestBotChatDeleteFencesManualWatchGoalAndDispatches(t *testing.T) {
	for _, phase := range []string{"waiting_event", "paused", "ready", "waiting_dispatch", "running"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			p := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
			defer close(p.release)
			f, b, spec := goalHome(t, p)
			s := b.engine.BotStore()
			side := botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatCreate, hostapi.BotChatCreateRequest{BotID: b.id, Title: "Watch source"}, "side")
			spec.Mode, spec.Source, spec.EventType, spec.Incarnation = "watch", side.ChatID, "run.stopped", s.DBIncarnation()
			df := prepareDispatchFixture(t, f, b, spec, dispatchRepo(t, f.base), "ready_only")
			df.authorize(t)
			control := hostapi.GoalControlRequest{BotID: b.id, GoalID: df.goal.ID, Revision: df.goal.Revision}
			r := botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalAuthorize, control, "authorize")
			if r.State != "waiting_event" {
				t.Fatalf("zero-turn chat not admitted: %+v", r)
			}
			var dispatchID string
			wantEvents := 0
			switch phase {
			case "paused":
				control.Revision = r.Revision
				botRPC[hostapi.GoalResult](t, f, hostapi.MethodGoalPause, control, "pause")
			case "ready", "waiting_dispatch", "running":
				// Drive the real cursor while holding the scheduler gate. One
				// event is assigned and the other stays in the pending inbox.
				wantEvents = 2
				func() {
					b.mu.Lock()
					defer b.mu.Unlock()
					for _, id := range []string{"source-one", "source-two"} {
						if _, err := s.AppendRuntimeEvent(ctx, pluginapi.Event{SessionID: spec.Source, Type: spec.EventType, ID: id}); err != nil {
							t.Fatal(err)
						}
					}
					at := time.Now()
					if phase == "ready" {
						at = at.Add(time.Minute) // not yet due for a claim
					}
					d := goalSource{bot: b, engine: b.engine}
					if err := d.pollWatches(ctx, at); err != nil {
						t.Fatal(err)
					}
					if phase == "waiting_dispatch" {
						receipt, err := s.DispatchCommand(ctx, dispatch.Command{Action: "start", Actor: "owner", OperationID: "start", IntentDigest: "hmac-" + config.Digest([]byte(df.order.OrderID)),
							BotID: b.id, AuthorityRevision: spec.AuthorityRevision, BindingID: df.start.BindingID, OrderID: df.order.OrderID, Revision: df.order.Revision})
						if err != nil {
							t.Fatal(err)
						}
						dispatchID = receipt.DispatchID
					}
				}()
				if phase != "ready" {
					b.engine.WakeGoals()
					select {
					case <-p.started:
					case <-time.After(6 * time.Second):
						t.Fatal("no live request to cancel")
					}
				}
			}
			if g, err := s.Goal(ctx, df.goal.ID); err != nil || g.State != phase {
				t.Fatal("wrong precondition", g, err)
			}
			archived := botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatArchive, hostapi.BotChatArchiveRequest{BotID: b.id, ChatID: side.ChatID, Archived: true, ExpectedRevision: side.Revision}, "archive")
			botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatDelete, hostapi.BotChatDeleteRequest{BotID: b.id, ChatID: side.ChatID, ExpectedRevision: archived.Revision}, "delete")
			if phase == "running" {
				waitBotSettlement(t, b)
			}
			g, err := s.Goal(ctx, df.goal.ID)
			if err != nil || g.State != "blocked" || g.Reason != "session_fenced" || g.Desired != "paused" || g.ActiveAttempt != "" {
				t.Fatal("source deletion left an executable watch", g, err)
			}
			if o, err := s.DispatchOrder(ctx, df.order.OrderID); err != nil || o.State != "revoked" {
				t.Fatal("execution grant survived", o.State, err)
			}
			if dispatchID != "" {
				if j := df.wait(t, dispatchID); j.State == "succeeded" || !j.Evidence.CleanupConfirmed {
					t.Fatal("target did not cancel and release", j.State, j.Reason)
				}
			}
			db, err := sql.Open("sqlite3", migrate.SQLiteFileURI(s.Path())+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var total, cancelled int
			if err := db.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER (WHERE state='cancelled') FROM goal_events WHERE goal_id=?`, g.ID).Scan(&total, &cancelled); err != nil || total != wantEvents || cancelled != total {
				t.Fatalf("cancelled %d of %d, want %d: %v", cancelled, total, wantEvents, err)
			}
			control.Revision = g.Revision
			if _, he, _ := callDaemonRPC[hostapi.GoalResult](t, f.cli, f.token, hostapi.MethodGoalResume, control, f.meta("resume")); he == nil || he.Code != hostapi.CodeNotFound {
				t.Fatal("fenced watch visible for resume", he)
			}
		})
	}
}

func TestBotChatDeleteAllowedAfterBindingRevoked(t *testing.T) {
	p := &goalProvider{replies: []string{"private response"}}
	df := dispatchHome(t, p, "ready_only")
	f, b := df.botFixture, df.bot
	side := botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatCreate, hostapi.BotChatCreateRequest{BotID: b.id, Title: "Private project", BindingID: df.start.BindingID}, "side")
	send := hostapi.BotChatSendRequest{BotID: b.id, ChatID: side.ChatID, Input: "private-bound-marker-6e515b"}
	botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotChatSend, send, "send")
	waitBotSettlement(t, b)
	history := hostapi.BotChatHistoryRequest{BotID: b.id, ChatID: side.ChatID}
	if h := botRPC[hostapi.BotChatHistoryView](t, f, hostapi.MethodBotChatHistory, history, ""); h.Chat.BindingState != "active" || len(h.Messages) != 2 || h.Messages[0].Text != send.Input {
		t.Fatal("bound chat was not populated")
	}
	botRPC[hostapi.BotBindingView](t, f, hostapi.MethodBotBindingRevoke, hostapi.BotBindingRevokeRequest{BotID: b.id, BindingID: df.start.BindingID}, "revoke")
	list := func(limit int) hostapi.BotChatListView {
		return botRPC[hostapi.BotChatListView](t, f, hostapi.MethodBotChatList, hostapi.BotChatListRequest{BotID: b.id, Limit: limit}, "")
	}
	scope := func(id string) {
		t.Helper()
		if err := f.d.clients.SetWorkspaceScopes("owner", []string{id}); err != nil {
			t.Fatal(err)
		}
	}
	archive := hostapi.BotChatArchiveRequest{BotID: b.id, ChatID: side.ChatID, Archived: true, ExpectedRevision: side.Revision}
	scope("ws_other")
	if page := list(1); len(page.Chats) != 1 || page.Chats[0].ChatID != "main" || page.Next != "" {
		t.Fatal("out-of-scope chat or cursor leaked", page)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotChatHistoryView](t, f.cli, f.token, hostapi.MethodBotChatHistory, history, nil); he == nil || he.Code != hostapi.CodeNotFound {
		t.Fatal("out-of-scope history visible", he)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotChatResult](t, f.cli, f.token, hostapi.MethodBotChatArchive, archive, f.meta("hidden")); he == nil || he.Code != hostapi.CodeNotFound {
		t.Fatal("out-of-scope archive allowed", he)
	}
	for _, id := range []string{"*", df.workspace} {
		scope(id)
		if page := list(10); len(page.Chats) != 2 || page.Chats[1].ChatID != side.ChatID || page.Chats[1].BindingState != "blocked" {
			t.Fatal("blocked chat unavailable for cleanup", page)
		}
	}
	if h := botRPC[hostapi.BotChatHistoryView](t, f, hostapi.MethodBotChatHistory, history, ""); h.Chat.BindingState != "blocked" || len(h.Messages) != 0 {
		t.Fatal("revoked binding disclosed history")
	}
	if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotChatSend, send, f.meta("again")); he == nil {
		t.Fatal("revoked binding admitted input")
	}
	a := botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatArchive, archive, "archive")
	archive.Archived, archive.ExpectedRevision = false, a.Revision
	if _, he, _ := callDaemonRPC[hostapi.BotChatResult](t, f.cli, f.token, hostapi.MethodBotChatArchive, archive, f.meta("restore")); he == nil || len(p.calls()) != 1 {
		t.Fatal("revoked binding revived")
	}
	del := hostapi.BotChatDeleteRequest{BotID: b.id, ChatID: side.ChatID, ExpectedRevision: a.Revision}
	scope("ws_other")
	if _, he, _ := callDaemonRPC[hostapi.BotChatResult](t, f.cli, f.token, hostapi.MethodBotChatDelete, del, f.meta("hidden-delete")); he == nil || he.Code != hostapi.CodeNotFound {
		t.Fatal("out-of-scope deletion allowed", he)
	}
	scope("*")
	botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatDelete, del, "delete")
	if page := list(10); len(page.Chats) != 1 || page.Chats[0].ChatID != "main" {
		t.Fatal("purge left stale metadata", page)
	}
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(b.engine.BotStore().Path() + suffix)
		if suffix == "-wal" && os.IsNotExist(err) {
			continue
		}
		if err != nil || bytes.Contains(data, []byte(send.Input)) {
			t.Fatalf("private input not erased from Home %q: %v", suffix, err)
		}
	}
}

func TestBotChatRunnerAcrossPagesAndWorkspaceScopes(t *testing.T) {
	p := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	defer close(p.release)
	df := dispatchHome(t, p, "ready_only")
	f, b := df.botFixture, df.bot
	side := botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatCreate, hostapi.BotChatCreateRequest{BotID: b.id, Title: "Private project", BindingID: df.start.BindingID}, "new")
	turn := botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotChatSend, hostapi.BotChatSendRequest{BotID: b.id, ChatID: side.ChatID, Input: "private"}, "send")
	first := hostapi.BotChatListRequest{BotID: b.id, Limit: 1}
	page := botRPC[hostapi.BotChatListView](t, f, hostapi.MethodBotChatList, first, "")
	if page.Busy == nil || !*page.Busy || page.RunningChat == nil || page.RunningChat.ChatID != side.ChatID || page.RunningChat.TurnID != turn.TurnID || page.RunningChat.State != "running" || page.Next != "main" || len(page.Chats) != 1 || page.Chats[0].State != "" {
		t.Fatal("off-page runner missing or attributed to the main chat", page)
	}
	second := botRPC[hostapi.BotChatListView](t, f, hostapi.MethodBotChatList, hostapi.BotChatListRequest{BotID: b.id, After: page.Next}, "")
	if second.Busy == nil || !*second.Busy || len(second.Chats) != 1 || second.Chats[0] != *page.RunningChat || second.RunningChat == nil || *second.RunningChat != second.Chats[0] {
		t.Fatal("inconsistent on-page runner", second)
	}
	// A second reader's scope must not change the issuer's grant or stop the Run.
	reader, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	reader.WorkspaceScopes = []string{"ws_other"}
	b.mu.Lock()
	hidden, err := b.listChats(t.Context(), reader, &first)
	b.mu.Unlock()
	if err != nil || hidden.Busy == nil || !*hidden.Busy || hidden.RunningChat != nil || hidden.Next != "" || len(hidden.Chats) != 1 || hidden.Chats[0] != page.Chats[0] {
		t.Fatal("restricted reader learned more than occupancy", hidden, err)
	}
}

func TestBotChatIPCContinuationRestartAndIsolation(t *testing.T) {
	p := &sentinelProvider{tool: "show_card", args: `{"kind":"confirm","title":"Use concise replies?"}`, resumed: make(chan struct{})}
	f, b, restart := sentinelHome(t, p)
	list := func(after string) hostapi.BotChatListView {
		return botRPC[hostapi.BotChatListView](t, f, hostapi.MethodBotChatList, hostapi.BotChatListRequest{BotID: b.id, After: after, Limit: 1}, "")
	}
	history := func(id string) hostapi.BotChatHistoryView {
		return botRPC[hostapi.BotChatHistoryView](t, f, hostapi.MethodBotChatHistory, hostapi.BotChatHistoryRequest{BotID: b.id, ChatID: id}, "")
	}
	if v := list(""); len(v.Chats) != 1 || v.Chats[0].ChatID != "main" || len(history("main").Messages) != 0 {
		t.Fatal(v)
	}
	send := hostapi.BotChatSendRequest{BotID: b.id, ChatID: "main", Input: "first private input"}
	loseSentinelReceipt(t, f, hostapi.MethodBotChatSend, send)
	waitBotSettlement(t, b)
	card := pendingCard(t, f)
	b = restart()
	original := botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotChatSend, send, "gap")
	h := history("main")
	if h.Chat.TurnID != original.TurnID || h.Chat.State != "awaiting_card" || len(p.calls()) != 1 || len(h.Messages) != 2 || h.Messages[0].Text != send.Input || h.Messages[1].Tool != "show_card" || h.Messages[1].CardID != card.ID || strings.Contains(h.Messages[1].Text, card.Spec.Title) {
		t.Fatalf("wrong chat after restart: %+v", h)
	}
	if v := list(""); v.Busy == nil || *v.Busy || v.RunningChat != nil {
		t.Fatal("awaiting a decision occupied the entire Home", v)
	}
	answer := hostapi.CardAnswerRequest{BotID: b.id, CardID: card.ID, ChoiceID: "confirm", ExpectedRevision: card.Revision, ExpectedDecisionDigest: card.Digest}
	botRPC[hostapi.SentinelResult](t, f, hostapi.MethodCardAnswer, answer, "answer")
	select {
	case <-p.resumed:
	case <-time.After(5 * time.Second):
		t.Fatal("answer did not resume")
	}
	waitBotSettlement(t, b)
	send.Input = "respond to my previous message"
	next := botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotChatSend, send, "second")
	waitBotSettlement(t, b)
	h = history("main")
	if h.Chat.TurnID != next.TurnID || h.Chat.State != "completed" || len(p.calls()) != 3 || len(h.Messages) != 5 || h.Messages[3].Text != send.Input || h.Messages[0].Text != "first private input" {
		t.Fatalf("lost chat context: %+v", h)
	}
	if !slices.ContainsFunc(p.calls()[2].Messages, func(m protocol.Message) bool { return m.Content == "first private input" }) {
		t.Fatal("model did not receive prior chat context")
	}
	last := botRPC[hostapi.BotChatHistoryView](t, f, hostapi.MethodBotChatHistory, hostapi.BotChatHistoryRequest{BotID: b.id, ChatID: "main", Limit: 1}, "")
	prior := botRPC[hostapi.BotChatHistoryView](t, f, hostapi.MethodBotChatHistory, hostapi.BotChatHistoryRequest{BotID: b.id, ChatID: "main", Before: last.Next, Limit: 1}, "")
	if last.Next == 0 || len(prior.Messages) != 1 || prior.Messages[0].Text != send.Input {
		t.Fatalf("exclusive page: %+v %+v", last, prior)
	}
	side := botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatCreate, hostapi.BotChatCreateRequest{BotID: b.id, Title: "Side research"}, "create-side")
	if page := list(list("").Next); len(page.Chats) != 1 || page.Chats[0].ChatID != side.ChatID {
		t.Fatal(page)
	}
	send.ChatID, send.Input = side.ChatID, "isolated conversation"
	botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotChatSend, send, "other")
	waitBotSettlement(t, b)
	if v := history(side.ChatID); len(v.Messages) != 2 || v.Messages[0].Text != send.Input {
		t.Fatal("side mixed history", v)
	}
	del := hostapi.BotChatDeleteRequest{BotID: b.id, ChatID: side.ChatID, ExpectedRevision: side.Revision}
	if _, he, _ := callDaemonRPC[hostapi.BotChatResult](t, f.cli, f.token, hostapi.MethodBotChatDelete, del, f.meta("early")); he == nil {
		t.Fatal("deleted non-archived chat")
	}
	archived := botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatArchive, hostapi.BotChatArchiveRequest{BotID: b.id, ChatID: side.ChatID, Archived: true, ExpectedRevision: side.Revision}, "archive")
	if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotChatSend, send, f.meta("archived")); he == nil || len(p.calls()) != 4 {
		t.Fatal("archived chat admitted input")
	}
	if _, he, _ := callDaemonRPC[hostapi.BotChatResult](t, f.cli, f.token, hostapi.MethodBotChatDelete, del, f.meta("stale-delete")); he == nil {
		t.Fatal("deleted chat with stale revision")
	}
	del.ExpectedRevision = archived.Revision
	botRPC[hostapi.BotChatResult](t, f, hostapi.MethodBotChatDelete, del, "delete")
	if _, he, _ := callDaemonRPC[hostapi.BotChatHistoryView](t, f.cli, f.token, hostapi.MethodBotChatHistory, hostapi.BotChatHistoryRequest{BotID: b.id, ChatID: side.ChatID}, nil); he == nil {
		t.Fatal("deleted history exposed")
	}
	if list("").Next != "" || !slices.Equal(history("main").Messages, h.Messages) {
		t.Fatal("side purge affected main or left stale title")
	}
}

func TestBotResidentLifecycleAndPrivateCAS(t *testing.T) {
	f := newBotFixture(t, func(c *Config) { c.MaxWorkspaces = 1 })
	ctx := t.Context()
	if bot.SafeText("note: " + f.token) {
		t.Fatal("daemon-issued credential was admissible as private Bot content")
	}
	for _, cap := range daemonHandshakeCapabilities(f.d.clients.Gate("owner"), 14) {
		if hostapi.IsBotCapability(cap.Name) {
			t.Fatalf("old handshake advertised %s", cap.Name)
		}
	}
	if _, he, _ := callDaemonRPCRawVersion(t, f.cli, f.token, "1.14", hostapi.MethodBotList, hostapi.BotListRequest{}, nil); he == nil || he.Code != hostapi.CodeNotSupported {
		t.Fatalf("legacy dispatch: %v", he)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotView](t, f.cli, f.token, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, nil); he == nil || he.Code != hostapi.CodeInvalidArgument {
		t.Fatalf("missing identity: %v", he)
	}
	get := hostapi.BotMemoryGetRequest{BotID: "muse"}
	before := botRPC[hostapi.BotMemoryView](t, f, hostapi.MethodBotMemoryGet, get, "")
	edit := hostapi.BotMemoryUpdateRequest{BotID: "muse", Content: "Preference: short replies", ExpectedDigest: before.Digest}
	wrote := botRPC[hostapi.BotMemoryUpdateResult](t, f, hostapi.MethodBotMemoryUpdate, edit, "edit")
	if wrote.Digest == before.Digest || wrote.Revision != before.Revision+1 {
		t.Fatal(wrote)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotMemoryUpdateResult](t, f.cli, f.token, hostapi.MethodBotMemoryUpdate, edit, f.meta("stale")); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale write: %v", he)
	}
	edit.ExpectedDigest = wrote.Digest
	edit.Content = "Fact: password is not for storage"
	if _, he, _ := callDaemonRPC[hostapi.BotMemoryUpdateResult](t, f.cli, f.token, hostapi.MethodBotMemoryUpdate, edit, f.meta("unsafe")); he == nil || he.Code != hostapi.CodeInvalidArgument || strings.Contains(he.Message, edit.Content) {
		t.Fatalf("secret write: %v", he)
	}
	got := botRPC[hostapi.BotMemoryView](t, f, hostapi.MethodBotMemoryGet, get, "")
	if got.Content != "Preference: short replies" || got.Digest != wrote.Digest {
		t.Fatal("rejected writes changed private memory")
	}
	rec, err := f.d.globalReceipts.Get(ctx, f.ns, "edit", "owner")
	if err != nil || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") || strings.Contains(rec.ResultJSON, "short replies") {
		t.Fatalf("private receipt: %v", err)
	}
	var wg sync.WaitGroup
	var results [3]hostapi.BotView
	for i := range results {
		wg.Go(func() {
			v, he, _ := callDaemonRPC[hostapi.BotView](t, f.cli, f.token, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, f.meta(fmt.Sprintf("on-%d", i)))
			if he != nil {
				t.Errorf("concurrent enable: %v", he)
			}
			results[i] = v
		})
	}
	wg.Wait()
	for _, v := range results {
		if v.State != "ready" || v.Revision != results[0].Revision {
			t.Fatalf("enable did not single-flight: %+v", results)
		}
	}
	pool := f.d.workspaces
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	if len(pool.List(ctx, client)) != 0 || len(pool.Engines()) != 0 || pool.BudgetStats().ActiveWorkspaces != 1 {
		t.Fatal("resident Home visibility/capacity")
	}
	root := filepath.Join(f.d.paths.StateDir, "bots", "muse")
	alias := filepath.Join(f.base, "alias")
	if err := os.Symlink(filepath.Join(root, "work"), alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{f.d.paths.StateDir, root, alias, filepath.Join(root, "state")} {
		if _, err := pool.Open(ctx, client, path, false); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("public path %q: %v", path, err)
		}
	}
	project := makeWorkspaceDir(t, f.base, "public")
	if _, err := pool.Open(ctx, client, project, false); hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded {
		t.Fatalf("resident bypassed cap: %v", err)
	}
	v := botRPC[hostapi.BotView](t, f, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: false}, "off")
	if v.State != "disabled" || v.Enabled || pool.BudgetStats().ActiveWorkspaces != 0 {
		t.Fatalf("disable: %+v", v)
	}
	if _, err := pool.Open(ctx, client, project, false); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotView](t, f.cli, f.token, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, f.meta("full")); he == nil || he.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("workspace bypassed cap: %v", he)
	}
	if err := f.d.clients.SetWorkspaceScopes("owner", []string{"*"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.clients.SetGrants("owner", slices.DeleteFunc(allIPCGrants(), func(c string) bool { return c == hostapi.CapBotMemoryWrite })); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, f.cli, f.token, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{CommandNamespace: f.ns, CommandID: "edit"}, nil); he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("receipt after grant loss: %v", he)
	}
}

type botTestProvider struct {
	calls atomic.Int32
	live  *blockingProvider
}

func (p *botTestProvider) Model() string { return "bot-local" }
func (p *botTestProvider) Complete(ctx context.Context, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.calls.Add(1)
	return p.live.Complete(ctx, r)
}

func TestBotTurnDisconnectRestartAndCrashGap(t *testing.T) {
	ctx := t.Context()
	p := &botTestProvider{live: &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}}
	var cfg Config
	f := newBotFixture(t, func(c *Config) {
		c.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }
		cfg = *c
	})
	b := f.enable(t)
	inc := b.engine.StateInfo().DBIncarnation
	ask := hostapi.BotTurnStartRequest{BotID: "muse", Input: "private user question"}
	ref := f.meta("ask")
	ref.RequiredCapabilities = []string{hostapi.CapBotMemoryRead}
	turn, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, ref)
	if he != nil {
		t.Fatal(he)
	}
	f.cli.CloseIdleConnections()
	select {
	case <-p.live.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no provider call")
	}
	list := func() hostapi.BotChatListView {
		return botRPC[hostapi.BotChatListView](t, f, hostapi.MethodBotChatList, hostapi.BotChatListRequest{BotID: b.id}, "")
	}
	if v := list(); v.Busy == nil || !*v.Busy || v.RunningChat != nil || len(v.Chats) != 1 || v.Chats[0].TurnID != "" {
		t.Fatal("single turn must hold the slot anonymously", v)
	}
	duplicate, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, ref)
	if he != nil || duplicate != turn || turn.TurnID == "" || p.calls.Load() != 1 {
		t.Fatalf("duplicate start: %v", he)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, f.meta("ask")); he == nil || he.Code != hostapi.CodeIdempotencyConflict {
		t.Fatalf("dropped capability not bound to intent: %v", he)
	}
	for _, tc := range []struct {
		id   string
		code hostapi.Code
	}{{"ask", hostapi.CodeIdempotencyConflict}, {"other", hostapi.CodeRunHeld}} {
		meta := f.meta(tc.id)
		meta.RequiredCapabilities = ref.RequiredCapabilities
		if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, hostapi.BotTurnStartRequest{BotID: "muse", Input: "different"}, meta); he == nil || he.Code != tc.code {
			t.Fatalf("%s: %v", tc.id, he)
		}
	}
	close(p.live.release)
	waitBotSettlement(t, b)
	if v := list(); v.Busy == nil || *v.Busy || v.RunningChat != nil {
		t.Fatal("settled turn still holds the slot", v)
	}
	query := hostapi.BotTurnGetRequest{BotID: "muse", TurnID: turn.TurnID}
	before := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, query, "")
	if before.State != "completed" || before.Text != "done" || before.Epoch == 0 || before.RunID == "" {
		t.Fatalf("disconnected outcome %+v", before)
	}
	rec, err := f.d.globalReceipts.Get(ctx, f.ns, "ask", "owner")
	if err != nil || strings.Contains(rec.ResultJSON, ask.Input) || strings.Contains(rec.ResultJSON, before.Text) || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") {
		t.Fatalf("receipt leaks turn: %v", err)
	}
	// Simulate loss of the final global write after BeginRun has committed.
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, `CREATE TRIGGER fail_bot_settle BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='crash' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'interrupted receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, f.meta("crash")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("unconfirmed admission: %v", he)
	}
	waitBotSettlement(t, b)
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, "DROP TRIGGER fail_bot_settle"); err != nil {
		t.Fatal(err)
	}
	if err := f.d.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	f.cli.CloseIdleConnections()
	if _, err := bot.Create(cfg.StateDir, "broken", "Broken"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.StateDir, "bots", "broken", "bot.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Shutdown(context.Background()) })
	f.d = reopened
	f.cli = newDurableUnixClient(reopened.Endpoint().SocketPath)
	bots := botRPC[hostapi.BotListView](t, f, hostapi.MethodBotList, hostapi.BotListRequest{}, "")
	if len(bots.Bots) != 2 || bots.Bots[0].State != "faulted" || bots.Bots[1].State != "ready" {
		t.Fatalf("fault isolation: %+v", bots)
	}
	live, _ := reopened.bots.lookup("muse")
	if live.engine.StateInfo().DBIncarnation != inc {
		t.Fatal("Home incarnation changed")
	}
	if got := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, query, ""); got != before {
		t.Fatalf("history changed: %+v", got)
	}
	recovered := botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotTurnStart, ask, "crash")
	if recovered.TurnID == turn.TurnID || recovered.TurnID == "" || p.calls.Load() != 2 {
		t.Fatalf("replayed a crash: %+v %d calls", recovered, p.calls.Load())
	}
	query.TurnID = recovered.TurnID
	if got := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, query, ""); got.Text != "done" || got.RunID == before.RunID {
		t.Fatalf("recovery did not return original admission: %+v", got)
	}
	if r, err := reopened.globalReceipts.Get(ctx, f.ns, "crash", "owner"); err != nil || r.Phase != session.HostReceiptSettled || r.Disposition != "" || !json.Valid([]byte(r.ResultJSON)) {
		t.Fatalf("recovered receipt: %+v %v", r, err)
	}
}

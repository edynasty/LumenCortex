//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/provider"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestDispatchBatchSupersededPublishersRemainJoinable(t *testing.T) {
	var b managedBot
	var done []<-chan struct{}
	for fence := int64(1); fence <= 3; fence++ {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done = append(done, ctx.Done())
		b.registerDispatch("merge", fence, &dispatchWorker{cancel: cancel})
	}
	if len(b.dispatches) != 3 {
		t.Fatal("lost a live publisher on repeated takeover")
	}
	for i, ch := range done {
		select {
		case <-ch:
			if i == 2 {
				t.Fatal("cancelled current publisher")
			}
		default:
			if i != 2 {
				t.Fatal("old publisher not stopped")
			}
		}
	}
}

func TestDispatchBatchSharedColdTarget(t *testing.T) {
	ctx := t.Context()
	f := dispatchHome(t, &goalProvider{}, "managed")
	pool := f.d.workspaces
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := f.bot.binding(ctx, client, f.start.BindingID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Close(ctx, client, f.workspace, true, func(*runtime.Engine) error { return nil }, func(*runtime.Engine) {}); err != nil {
		t.Fatal(err)
	}
	first, err := pool.dispatchTarget(ctx, client, binding, "a", true)
	if err != nil {
		t.Fatal(err)
	}
	defer first.release()
	limited, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	second, err := pool.dispatchTarget(limited, client, binding, "b", true)
	if err != nil {
		t.Fatal(err)
	}
	defer second.release()
	if first.engine != second.engine || first.supervisor != second.supervisor || pool.Engines()[f.workspace] != nil {
		t.Fatal("cold engine duplicated or leaked")
	}
	if err = first.release(); err != nil {
		t.Fatal(err)
	}
	third, err := pool.dispatchTarget(limited, client, binding, "c", true)
	if err != nil {
		t.Fatal(err)
	}
	defer third.release()
	if third.engine != second.engine {
		t.Fatal("first peer tore down target")
	}
	if err = second.release(); err != nil {
		t.Fatal(err)
	}
	if err = third.release(); err != nil {
		t.Fatal(err)
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.byID[f.workspace] != nil {
		t.Fatal("last holder failed to drain")
	}
}

func TestDispatchManagedColdAndOrphanReceipt(t *testing.T) {
	p := &goalProvider{replies: []string{"accepted"}}
	f := dispatchHome(t, p, "managed")
	ctx := t.Context()
	f.authorize(t)
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	pool := f.d.workspaces
	var armed *runtime.Engine
	closed, err := pool.Close(ctx, client, f.workspace, true, func(e *runtime.Engine) error { armed = e; return nil }, func(e *runtime.Engine) {
		if armed != e {
			t.Error("different Target closed")
		}
		armed = nil
	})
	if err != nil || !closed.Closed || armed != nil {
		t.Fatalf("close: %+v %v", closed, err)
	}
	page := botRPC[hostapi.BoundWorkspaces](t, f.botFixture, hostapi.MethodBotWorkspaceList, hostapi.DispatchPageRequest{BotID: f.bot.id}, "")
	if len(page.Items) != 1 || page.Items[0].Availability != "closed" || pool.Engines()[f.workspace] != nil {
		t.Fatal("listing activated workspace", page)
	}
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, `CREATE TRIGGER lose_dispatch_receipt BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='lost' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'lost receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.DispatchResult](t, f.cli, f.token, hostapi.MethodDispatchStart, f.start, f.meta("lost")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
		t.Fatal("expected lost outer receipt", he)
	}
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, `DROP TRIGGER lose_dispatch_receipt`); err != nil {
		t.Fatal(err)
	}
	jobs, err := f.bot.engine.BotStore().DispatchList(ctx, "", 2)
	if err != nil || len(jobs) != 1 {
		t.Fatal("lost native dispatch", err)
	}
	j := f.wait(t, jobs[0].ID)
	if j.State != "succeeded" || pool.Engines()[f.workspace] != nil {
		t.Fatalf("cold owner: %s/%s", j.State, j.Reason)
	}
	if err := f.d.recoverGlobalReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	r := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchStart, f.start, "lost")
	if r.DispatchID != j.ID || r.State != "queued" || len(p.calls()) != 1 {
		t.Fatal("receipt recovery reran admission", r)
	}
}

func TestDispatchInstructionAndCancelCAS(t *testing.T) {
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
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	goalRef := hostapi.GoalGetRequest{BotID: f.bot.id, GoalID: f.goal.ID}
	waiting := botRPC[hostapi.GoalView](t, f.botFixture, hostapi.MethodGoalGet, goalRef, "")
	if waiting.State != "waiting_dispatch" || waiting.Budget.ReservedRequests != 2 || waiting.Budget.ReservedMS != 30000 || waiting.Budget.Requests != 0 {
		t.Fatalf("missing live reservation: %s %+v", waiting.State, waiting.Budget)
	}
	if _, err := f.d.workspaces.Close(t.Context(), client, f.workspace, true, nil, nil); hostapi.CodeOf(err) != hostapi.CodeLeaseConflict {
		t.Fatal("live Target unpinned", err)
	}
	v := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchInstruction, hostapi.DispatchInstructionRequest{BotID: f.bot.id, DispatchID: r.DispatchID, ExpectedControlRevision: r.ControlRevision, Instruction: "Read the report only"}, "instruction")
	steer := hostapi.DispatchSteerRequest{BotID: f.bot.id, DispatchID: r.DispatchID, ExpectedControlRevision: r.ControlRevision, InstructionRef: v.InstructionID}
	queued := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchSteer, steer, "steer")
	if queued.State != "queued" || queued.ControlRevision != r.ControlRevision+1 {
		t.Fatal(queued)
	}
	stop := hostapi.DispatchStopRequest{BotID: f.bot.id, DispatchID: r.DispatchID, ExpectedControlRevision: r.ControlRevision, Reason: "owner_request"}
	if _, he, _ := callDaemonRPC[hostapi.DispatchResult](t, f.cli, f.token, hostapi.MethodDispatchCancel, stop, f.meta("stale")); he == nil {
		t.Fatal("stale cancellation accepted")
	}
	stop.ExpectedControlRevision = queued.ControlRevision
	if cancel := botRPC[hostapi.DispatchResult](t, f.botFixture, hostapi.MethodDispatchCancel, stop, "stop"); cancel.State != "cancelling" {
		t.Fatal(cancel)
	}
	j := f.wait(t, r.DispatchID)
	if j.State != "cancelled" && j.State != "blocked" || !j.Evidence.CleanupConfirmed {
		t.Fatalf("cancel: %s/%s %+v", j.State, j.Reason, j.Evidence)
	}
	budget := botRPC[hostapi.GoalBudgetView](t, f.botFixture, hostapi.MethodGoalBudgetGet, goalRef, "")
	if budget.ReservedRequests != 0 || budget.ReservedMS != 0 || budget.Requests+budget.UnknownRequests < 1 {
		t.Fatalf("lost or double charged reservation: %+v", budget)
	}
}

// Assert against the serialized provider wire, not reconstructed messages.
func TestDispatchGoalWirePrefixAcrossRuns(t *testing.T) {
	type wire struct {
		Input    []json.RawMessage `json:"input"`
		Tools    json.RawMessage   `json:"tools"`
		Key      string            `json:"prompt_cache_key"`
		affinity string
	}
	var mu sync.Mutex
	var home []wire
	var target int
	var args string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req wire
		if json.NewDecoder(r.Body).Decode(&req) != nil || r.URL.Path != "/v1/responses" {
			http.Error(w, "unexpected", 400)
			return
		}
		req.affinity = r.Header.Get("X-Session-ID")
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if !bytes.Contains(req.Tools, []byte(`"name":"workspace_dispatch"`)) {
			target++
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"accepted"}]}]}`)
			return
		}
		home = append(home, req)
		switch len(home) {
		case 1:
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"function_call","name":"workspace_list","call_id":"list","arguments":"{}"}]}`)
		case 2:
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","name":"workspace_dispatch","call_id":"handoff","arguments":%q}]}`, args)
		case 3:
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{\"result\":\"ok\"}"}]}]}`)
		default:
			http.Error(w, "unexpected extra run", 400)
		}
	}))
	defer srv.Close()
	client, err := provider.FromModel(config.ResolvedModel{Package: config.PackageOpenAIResponses, BaseURL: srv.URL, ModelID: "m0", Output: 4096}, provider.Options{DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	f := dispatchHome(t, client, "ready_only")
	f.authorize(t)
	mu.Lock()
	args = fmt.Sprintf(`{"bindingId":%q,"workOrderRef":%q,"expectedOrderRevision":1}`, f.start.BindingID, f.order.OrderID)
	mu.Unlock()
	s := f.bot.engine.BotStore()
	ctx := t.Context()
	if _, err := s.GoalControl(ctx, f.goal.ID, f.goal.Revision, "authorize"); err != nil {
		t.Fatal(err)
	}
	f.bot.engine.WakeGoals()
	g := waitGoal(t, f.bot, f.goal.ID, "completed")
	waitBotSettlement(t, f.bot)
	history, err := s.GoalHistory(ctx, g.ID, 0, 4)
	if err != nil || len(history) != 2 || history[0].SessionID != history[1].SessionID || history[0].RunID == history[1].RunID || g.Budget.Attempts != 3 || g.Budget.Tools != 2 || g.Budget.Requests != 4 {
		t.Fatalf("unexpected attempts: %+v %+v %v", history, g.Budget, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(home) != 3 || target != 1 {
		t.Fatalf("home=%d target=%d", len(home), target)
	}
	for i, r := range home {
		if r.affinity == "" || r.affinity != home[0].affinity || r.Key != "pc_"+r.affinity || !bytes.Equal(r.Tools, home[0].Tools) || bytes.Contains(r.Tools, []byte(f.order.OrderID)) {
			t.Fatalf("changed cache identity/schema at request %d", i)
		}
		if i == 0 {
			continue
		}
		prev := home[i-1].Input
		if len(r.Input) <= len(prev) {
			t.Fatal("lost history")
		}
		for k := range prev {
			if !bytes.Equal(prev[k], r.Input[k]) {
				t.Fatalf("rewrote prefix %d:%d", i, k)
			}
		}
		body, _ := json.Marshal(r.Input[len(prev):])
		if bytes.Contains(body, []byte(f.path)) || bytes.Contains(body, []byte("Return accepted")) {
			t.Fatal("Target leaked to Home")
		}
		if i == 1 && (!bytes.Contains(body, []byte(f.order.OrderID)) || len(body) > 16<<10) {
			t.Fatal("list receipt missing or oversized")
		}
		if i == 2 && (!bytes.Contains(body, []byte("Dispatch result")) || !bytes.Contains(body, []byte("staged")) || len(body) > 6<<10) {
			t.Fatal("handoff receipt or bounded result missing")
		}
	}
}

func TestRosterReceiptRecovery(t *testing.T) {
	ctx := t.Context()
	f := dispatchHome(t, &goalProvider{}, "ready_only")
	db := f.d.globalReceipts.db
	p := hostapi.RosterSeatAppointRequest{BotID: f.bot.id, Spec: hostapi.RosterSeatSpec{BindingID: f.start.BindingID, DisplayName: "reviewer", ProfileID: "default", Paths: []string{"src"}}}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER lose_roster BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='lost' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'lost receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.SeatReceipt](t, f.cli, f.token, hostapi.MethodRosterAppoint, p, f.meta("lost")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
		t.Fatal("expected lost receipt", he)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER lose_roster`); err != nil {
		t.Fatal(err)
	}
	if err := f.d.recoverGlobalReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	r := botRPC[hostapi.SeatReceipt](t, f.botFixture, hostapi.MethodRosterAppoint, p, "lost")
	q := hostapi.SeatQuery{BotID: f.bot.id, BindingID: p.Spec.BindingID, Limit: 1}
	read := func(q hostapi.SeatQuery) hostapi.SeatPage {
		return botRPC[hostapi.SeatPage](t, f.botFixture, hostapi.MethodRosterList, q, "")
	}
	page := read(q)
	if len(page.Items) != 1 || page.Items[0].Receipt != r || page.NextCursor != "" || r.Revision != 1 || r.State != "active" {
		t.Fatal("duplicate appointment", r, page)
	}
	cas := hostapi.SeatCAS{BotID: f.bot.id, SeatID: r.SeatID, BindingID: q.BindingID, ExpectedRevision: 1}
	clone := botRPC[hostapi.SeatReceipt](t, f.botFixture, hostapi.MethodRosterClone, cas, "clone")
	if clone.SeatID == r.SeatID || clone.Revision != 1 {
		t.Fatal("clone inherited identity")
	}
	page = read(q)
	q.Cursor = page.NextCursor
	if q.Cursor == "" || read(q).Items[0].Receipt == page.Items[0].Receipt {
		t.Fatal("overlapping pages")
	}
	cas.State = "paused"
	cas.Spec = &p.Spec
	paused := botRPC[hostapi.SeatReceipt](t, f.botFixture, hostapi.MethodRosterUpdate, cas, "pause")
	if paused.State != "paused" || paused.Revision != 2 {
		t.Fatal(paused)
	}
	cas.State, cas.Spec, cas.ExpectedRevision = "", nil, 2
	archived := botRPC[hostapi.SeatReceipt](t, f.botFixture, hostapi.MethodRosterArchive, cas, "archive")
	if archived.State != "archived" || archived.Revision != 3 {
		t.Fatal(archived)
	}
}

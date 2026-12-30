package session

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// Lose Home's lease while Target's local effect is crossing the issue
// boundary. Neither reopening the Target nor changing the command identity
// grants permission for another execution.
func TestDispatchCrashAtIssueBoundary(t *testing.T) {
	ctx := t.Context()
	h, spec := goalFixture(t)
	dir := t.TempDir()
	target, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if target != nil {
			target.Close()
		}
	}()
	b := BotBinding{ID: "binding", BotID: spec.BotID, AuthorityRevision: spec.AuthorityRevision, WorkspaceID: "work", DBIncarnation: target.DBIncarnation(), CanonicalPath: t.TempDir()}
	if err := h.PutBotBinding(ctx, b); err != nil {
		t.Fatal(err)
	}
	g, err := h.CreateGoal(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	cmd := dispatch.Command{BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, Actor: "owner", ConfigDigest: sha("b"), Spec: dispatch.Spec{GoalID: g.ID, BindingID: b.ID, Objective: "check", Harness: "lcx", Activation: "ready_only", FinalSHA256: sha("c"), Limits: dispatch.Limits{Requests: 3, Tools: 1, WallMS: 50000, DeadlineMS: g.Limits.DeadlineMS}}}
	run := func(action string) dispatch.Receipt {
		t.Helper()
		cmd.Action, cmd.OperationID, cmd.IntentDigest = action, action, "hmac-"+sha("a")
		r, err := h.DispatchCommand(ctx, cmd)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return r
	}
	const private = "dispatch-private-objective-6e92"
	cmd.Spec.Objective = private
	o := run("prepareOrder")
	cmd.OrderID, cmd.Revision, cmd.Digest, cmd.BindingID = o.OrderID, o.Revision, o.Digest, b.ID
	run("authorize")
	receipt := run("start")
	j, err := h.ClaimDispatch(ctx, "first")
	if err != nil || j.State != "admitting" || receipt.DispatchID != j.ID {
		t.Fatal(j.State, err)
	}
	ticket, fresh, err := target.PrepareDispatchTarget(ctx, j, "original", "checkout-1")
	if !fresh || err != nil {
		t.Fatal(fresh, err)
	}
	for _, stage := range []string{"planned", "issuing"} {
		if err := target.DispatchEffect(ctx, ticket, "session", stage); err != nil {
			t.Fatal(err)
		}
	}
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}
	target, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.ExecContext(ctx, `UPDATE bot_dispatches SET lease_ms=0 WHERE dispatch_id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	inspect, err := h.ClaimDispatch(ctx, "after-crash")
	if err != nil || inspect.State != "reconciling" || inspect.Fence <= j.Fence || inspect.ID != j.ID {
		t.Fatal(inspect.State, err)
	}
	if err := h.RenewDispatch(ctx, j.Lease); !errors.Is(err, ErrBotConflict) {
		t.Fatal("stale lease renewed", err)
	}
	dup, fresh, err := target.PrepareDispatchTarget(ctx, j, "other", "checkout-2")
	if err != nil || fresh || dup.Target != ticket.Target {
		t.Fatal("duplicate Start created new effect", err)
	}
	if err := target.DispatchEffect(ctx, dup, "session", "issuing"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("issue repeated", err)
	}
	e := dispatch.Evidence{ResultID: "unresolved", DispatchID: j.ID, OrderDigest: j.Order.Digest, Harness: "lcx", Target: ticket.Target, State: "blocked", Reason: "effect_unknown", WallMS: 25}
	e.Digest = dispatch.EvidenceDigest(e)
	if err := h.FinishDispatch(ctx, j.Lease, e, false); !errors.Is(err, ErrBotConflict) {
		t.Fatal("stale lease settled", err)
	}
	for range 2 {
		if err := h.FinishDispatch(ctx, inspect.Lease, e, false); err != nil {
			t.Fatal(err)
		}
	}
	g, err = h.Goal(ctx, g.ID)
	if err != nil || g.State != "blocked" || g.Budget.Attempts != 1 || g.Budget.UnknownRequests != 3 || g.Budget.UnknownMS != 49975 {
		t.Fatal(g, err)
	}
	if _, err := h.ClaimDispatch(ctx, "later"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown issue restarted", err)
	}
	if rec, err := h.DispatchByOperation(ctx, cmd.OperationID, cmd.IntentDigest); err != nil || rec != receipt {
		t.Fatal("lost start receipt", rec, err)
	}
	j.ID = "cancel-first"
	j.Order.ID = "new-order"
	j.Order.Digest = dispatch.OrderDigest(j.Order)
	if _, err := target.CancelDispatchTarget(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, fresh, err := target.PrepareDispatchTarget(ctx, j, "after-cancel", "checkout-3"); fresh || !errors.Is(err, ErrFenced) {
		t.Fatal("cancel-before-start lost", err)
	}
	// Withdrawing the Home source removes private order contents, not the
	// spent order or its single crash settlement. Check the reopened files.
	if _, err := h.RevokeSession(ctx, g.ControlSessionID, "withdrawn"); err != nil {
		t.Fatal(err)
	}
	homePath := h.Path()
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Dir(homePath))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	spent, err := reopened.Dispatch(ctx, receipt.DispatchID)
	if err != nil || spent.Order.Objective != "" || spent.Order.State != "revoked" || spent.Evidence == nil || spent.Evidence.Digest != e.Digest {
		t.Fatalf("order privacy or evidence lost on reopen: %v", err)
	}
	if err := reopened.FinishDispatch(ctx, inspect.Lease, e, false); err != nil {
		t.Fatal(err)
	}
	if n := count(t, reopened, `SELECT count(*) FROM campaign_budgets WHERE goal_id=? AND attempts=1 AND unknown_requests=3 AND unknown_ms=49975`, g.ID); n != 1 {
		t.Fatal("replayed settlement changed the frozen budget")
	}
	for _, file := range []string{homePath, homePath + "-wal"} {
		raw, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, os.ErrNotExist) || bytes.Contains(raw, []byte(private)) {
			t.Fatalf("withdrawn objective remained in %s: %v", filepath.Base(file), err)
		}
	}
}

func TestDispatchRejectsAuthorityAndPayloadInjection(t *testing.T) {
	for tool, raw := range map[string][]string{
		"workspace_list":     {`{"limit":0}`, `{"limit":51}`, `{"path":"/"}`},
		"workspace_dispatch": {`{"bindingId":"b","workOrderRef":"o","expectedOrderRevision":1,"objective":"replace"}`, `{"bindingId":"b","workOrderRef":"o","expectedOrderRevision":1,"harness":"other"}`, `{"bindingId":"b","bindingId":"x","workOrderRef":"o","expectedOrderRevision":1}`},
		"workspace_steer":    {`{"dispatchId":"d","expectedControlRevision":1,"instruction":"raw"}`, `{"dispatchId":"d","expectedControlRevision":0,"instructionRef":"i"}`},
		"workspace_cancel":   {`{"dispatchId":"d","expectedControlRevision":1,"reason":"arbitrary"}`},
	} {
		for _, args := range raw {
			if _, err := PrepareSentinel(tool, []byte(args)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("accepted %s %s", tool, args)
			}
		}
	}
}

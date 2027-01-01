package session

import (
	"encoding/json"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func v2Order(t *testing.T) (*Store, Goal, dispatch.Command) {
	t.Helper()
	ctx := t.Context()
	s, p := goalFixture(t)
	b := BotBinding{ID: "binding", BotID: p.BotID, AuthorityRevision: p.AuthorityRevision, WorkspaceID: "work", DBIncarnation: "db", CanonicalPath: t.TempDir()}
	if err := s.PutBotBinding(ctx, b); err != nil {
		t.Fatal(err)
	}
	checks := []dispatch.PinnedCheck{{ID: "unit", SpecDigest: sha("a"), ApprovalEpoch: 1}}
	c := &dispatch.Candidate{Mode: "checks", BaseOID: strings.Repeat("a", 40), TargetBranch: "refs/heads/main", GuardChecks: checks, AcceptanceChecks: checks, AllowedChecks: checks, AllowPrePassingAcceptance: true}
	p.BindingID = b.ID
	p.Acceptance = GoalAcceptance{Candidate: c}
	g, err := s.CreateGoal(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	cmd := dispatch.Command{ContractMinor: 21, BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, Actor: "owner", Action: "prepareOrder", OperationID: "op", IntentDigest: "hmac-" + sha("a"), ConfigDigest: sha("c"), Spec: dispatch.Spec{SpecVersion: 2, GoalID: g.ID, BindingID: b.ID, Harness: "lcx", Activation: "ready_only", Objective: "private task", Candidate: c, Paths: []string{"src"}, Limits: dispatch.Limits{Requests: 3, Tools: 1, WallMS: 50000, VerifyMS: 60000, DeadlineMS: g.Limits.DeadlineMS}}}
	r, err := s.DispatchCommand(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.OrderID, cmd.Revision, cmd.Digest, cmd.BindingID = r.OrderID, r.Revision, r.Digest, b.ID
	return s, g, cmd
}
func TestV2OrderApprovalAfterClientRestart(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := v2Order(t)
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	o, err := s.DispatchOrder(ctx, cmd.OrderID)
	if err != nil || !reflect.DeepEqual(o.Spec, cmd.Spec) || o.Digest != cmd.Digest || dispatch.OrderDigest(o) != cmd.Digest {
		t.Fatal(o, err)
	}
	cmd.Action = "authorize"
	cmd.OperationID = "grant"
	old := cmd
	old.ContractMinor = 0
	if _, err := s.DispatchCommand(ctx, old); err == nil {
		t.Fatal("legacy approval")
	}
	bad := cmd
	bad.Digest = sha("b")
	if _, err := s.DispatchCommand(ctx, bad); err == nil {
		t.Fatal("digest drift")
	}
	a, err := s.DispatchCommand(ctx, cmd)
	if err != nil || a.State != "authorized" {
		t.Fatal(a, err)
	}
	if b, err := s.DispatchCommand(ctx, cmd); err != nil || b != a {
		t.Fatal("lost durable approval", b, err)
	}
	old.Action = "start"
	old.OperationID = "oldstart"
	if _, err := s.DispatchCommand(ctx, old); err == nil {
		t.Fatal("legacy start")
	}
}
func TestV2CleanupAfterSourceFence(t *testing.T) {
	for _, kind := range []string{"session", "privacy"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			s, g, cmd := v2Order(t)
			for _, a := range []string{"authorize", "start"} {
				cmd.Action, cmd.OperationID = a, a
				if _, err := s.DispatchCommand(ctx, cmd); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec(`UPDATE bot_work_orders SET spec=json_set(spec,'$.unknown','private','$.limits.x','private')`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at)VALUES(?,?,1,'removed','active','t','t')`, kind, g.ControlSessionID); err != nil {
				t.Fatal(err)
			}
			var raw, objective, acceptance, state, reason string
			var noDue bool
			if err := s.db.QueryRow(`SELECT spec,g.objective,g.acceptance,g.state,g.reason,g.due_ms IS NULL FROM bot_work_orders o JOIN goals g USING(goal_id)`).Scan(&raw, &objective, &acceptance, &state, &reason, &noDue); err != nil {
				t.Fatal(err)
			}
			var erased dispatch.Spec
			if json.Unmarshal([]byte(raw), &erased) != nil || strings.Contains(raw, "private") || erased.Limits.VerifyMS != 60000 || erased.Limits.WallMS != 50000 || state != "blocked" || reason != "session_fenced" || !noDue || (objective == "") != (kind == "privacy") || (acceptance == "{}") != (kind == "privacy") {
				t.Fatal(raw, objective, acceptance, state, reason)
			}
			if _, err := s.db.Exec(`UPDATE bot_work_orders SET spec=json_remove(spec,'$.limits')`); err != nil {
				t.Fatal(err)
			}
			j, err := s.ClaimDispatch(ctx, "cleanup")
			if err != nil || j.State != "cancelling" || j.Order.Limits.WallMS != 50000 || j.DeadlineMS <= time.Now().UnixMilli() {
				t.Fatal(j, err)
			}
			e := dispatch.Evidence{DispatchID: j.ID, OrderDigest: j.Order.Digest, ResultID: "lost", State: "blocked", Reason: "effect_unknown", Harness: "lcx", Requests: 1, WallMS: 10}
			e.Digest = dispatch.EvidenceDigest(e)
			if err := s.FinishDispatch(ctx, j.Lease, e, false); err != nil {
				t.Fatal(err)
			}
			if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='frozen' AND unknown_requests=2 AND unknown_ms=49990`) != 1 {
				t.Fatal("reservation upper bounds lost")
			}
		})
	}
}
func TestVerificationBudgetSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	ck := []dispatch.PinnedCheck{{ID: "a", SpecDigest: sha("c"), ApprovalEpoch: 1}}
	j := dispatch.Job{Lease: dispatch.Lease{Home: "home", ID: "order", Owner: "worker", Fence: 1, UntilMS: now + 100000}, State: "admitting", StartedMS: now, DeadlineMS: now + 120000, Order: dispatch.Order{ID: "o", GrantID: "grant", GrantRevision: 1, WorkspaceID: "w", Incarnation: s.DBIncarnation(), Spec: dispatch.Spec{GoalID: "g", BindingID: "b", Activation: "ready_only", Harness: "lcx", Objective: "task", SpecVersion: 2, Limits: dispatch.Limits{Requests: 2, WallMS: 20000, VerifyMS: 10000, DeadlineMS: now + 120000}, Candidate: &dispatch.Candidate{Mode: "checks", BaseOID: strings.Repeat("a", 40), TargetBranch: "refs/heads/main", GuardChecks: ck, AcceptanceChecks: ck, AllowedChecks: ck, AllowPrePassingAcceptance: true}}}}
	j.Order.Digest = dispatch.OrderDigest(j.Order)
	ticket, fresh, err := s.PrepareDispatchTarget(ctx, j, "subject", "checkout")
	if err != nil || !fresh {
		t.Fatal(err)
	}
	other := j
	other.ID = "fenced"
	otherTicket, ok, err := s.PrepareDispatchTarget(ctx, other, "hidden", "other-checkout")
	if err != nil || !ok {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at)VALUES('privacy','hidden',1,'removed','active','t','t')`); err != nil {
		t.Fatal(err)
	}
	if err = s.ReserveVerification(ctx, otherTicket, "baseline", 4000); err != ErrFenced {
		t.Fatalf("fenced target bought checks: %v", err)
	}
	if err = s.ReserveVerification(ctx, ticket, "baseline", 4000); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.CloseVerification(ctx, ticket, "baseline", 700); err != nil {
		t.Fatal(err)
	}
	if err = s.CloseVerification(ctx, ticket, "baseline", 0); err == nil {
		t.Fatal("double refund")
	}
	if err = s.ReserveVerification(ctx, ticket, "final", 9301); err == nil {
		t.Fatal("refilled on reopen")
	}
	if err = s.ReserveVerification(ctx, ticket, "final", 9300); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE verify_remaining_ms=0 AND worker_started_ms=0 AND deadline_ms=?`, j.DeadlineMS) != 1 {
		t.Fatal("worker clock debited")
	}
	if _, err = s.db.Exec(`UPDATE dispatch_tickets SET deadline_ms=1`); err != nil {
		t.Fatal(err)
	}
	ticket.DeadlineMS = 1
	if err = s.CloseVerification(ctx, ticket, "final", 0); err == nil {
		t.Fatal("expired tranche refunded")
	}
}

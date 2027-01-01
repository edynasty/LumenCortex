package session

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/runlock"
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
	cmd.Spec.BaselineAcceptance = c.BaselineKey()
	cmd.Spec.BaselineAcceptance.Status = dispatch.BaselineNotGreen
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
	b := BotBinding{ID: o.BindingID, WorkspaceID: o.WorkspaceID, DBIncarnation: o.Incarnation, ScopeGeneration: o.ScopeGeneration}
	cached, err := s.CachedBaselineAcceptance(ctx, cmd, b)
	if err != nil || cached == nil || *cached != *cmd.Spec.BaselineAcceptance {
		t.Fatalf("baseline lost across restart: %+v %v", cached, err)
	}
	cached.Status = dispatch.BaselineGreen
	changed := o
	changed.BaselineAcceptance = cached
	if dispatch.OrderDigest(changed) == cmd.Digest {
		t.Fatal("approval digest ignores baseline")
	}
	other := cmd
	c := *cmd.Spec.Candidate
	other.Spec.Candidate = &c
	c.BaseOID = strings.Repeat("c", 40)
	if hit, err := s.CachedBaselineAcceptance(ctx, other, b); err != nil || hit != nil {
		t.Fatal("reused a different commit", hit, err)
	}
	c.BaseOID = o.Candidate.BaseOID
	c.AcceptanceChecks = []dispatch.PinnedCheck{{ID: "unit", SpecDigest: sha("b"), ApprovalEpoch: 1}}
	if hit, err := s.CachedBaselineAcceptance(ctx, other, b); err != nil || hit != nil {
		t.Fatal("reused a different predicate", hit, err)
	}
	c.AcceptanceChecks[0].SpecDigest, c.AcceptanceChecks[0].ApprovalEpoch = sha("a"), 2
	if hit, err := s.CachedBaselineAcceptance(ctx, other, b); err != nil || hit != nil {
		t.Fatal("reused a different approval", hit, err)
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
	j := dispatch.Job{Lease: dispatch.Lease{Home: "home", ID: "order", Owner: "worker", Fence: 1, UntilMS: now + 100000}, State: "admitting", StartedMS: now, DeadlineMS: now + 120000, Order: dispatch.Order{ID: "o", GrantID: "grant", GrantRevision: 1, WorkspaceID: "w", Incarnation: s.DBIncarnation(), Spec: dispatch.Spec{GoalID: "g", BindingID: "b", Activation: "ready_only", Harness: "lcx", Objective: "task", SpecVersion: 2, Limits: dispatch.Limits{Requests: 2, WallMS: 20000, VerifyMS: 4000, DeadlineMS: now + 120000}, Candidate: &dispatch.Candidate{Mode: "checks", BaseOID: strings.Repeat("a", 40), TargetBranch: "refs/heads/main", GuardChecks: ck, AcceptanceChecks: ck, AllowedChecks: ck, AllowPrePassingAcceptance: true}}}}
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
	if _, err = s.ReserveVerification(ctx, otherTicket, "baseline"); err != ErrFenced {
		t.Fatalf("fenced target bought checks: %v", err)
	}
	interrupted, err := s.ReserveVerification(ctx, ticket, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	// One in-flight reservation must not turn into a refundable interval on a
	// different Store, including the second recovery pass.
	for restart := 1; restart <= 2; restart++ {
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		s, err = Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.CloseVerification(ctx, interrupted); err == nil {
			t.Errorf("reopen %d refunded an interrupted segment", restart)
		}
		_, left, worker, err := s.VerificationClock(ctx, ticket)
		if err != nil || left != 0 || worker != 0 {
			t.Errorf("reopen %d: balance=%d worker=%d err=%v", restart, left, worker, err)
		}
		if count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE dispatch_id='order' AND json_extract(verify_step,'$.closed')='unknown' AND json_extract(verify_step,'$.reserved')=4000`) != 1 {
			t.Errorf("interrupted charge not sealed on reopen %d", restart)
		}
	}
	defer s.Close()
	if _, err = s.ReserveVerification(ctx, ticket, "terminal"); err != ErrVerificationTimeout {
		t.Error("started without remaining verification budget")
	}
	j.ID = "expired"
	expired, ok, err := s.PrepareDispatchTarget(ctx, j, "late", "late-checkout")
	if err != nil || !ok {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE dispatch_tickets SET deadline_ms=1 WHERE dispatch_id='expired'`); err != nil {
		t.Fatal(err)
	}
	expired.DeadlineMS = 1
	if _, err = s.ReserveVerification(ctx, expired, "baseline"); err != ErrVerificationTimeout {
		t.Errorf("expected verification timeout before starting after D, got %v", err)
	}
	// D, not the original quota, limits this segment. Hold the only writer
	// while it is requested, so that a pre-lock sample cannot buy time.
	j.ID = "waiter"
	j.DeadlineMS = time.Now().Add(2500 * time.Millisecond).UnixMilli()
	waited, ok, err := s.PrepareDispatchTarget(ctx, j, "waiter-session", "waiter-checkout")
	if err != nil || !ok {
		t.Fatal(err)
	}
	lock, err := runlock.TryAcquire(filepath.Join(dir, "runs"), waited.Target.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	type reservationResult struct {
		r   *VerificationReservation
		err error
	}
	pending := make(chan reservationResult, 1)
	go func() { r, err := s.ReserveVerification(ctx, waited, "baseline"); pending <- reservationResult{r, err} }()
	release := time.Now().Add(20 * time.Millisecond)
	<-time.After(time.Until(release))
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	got := <-pending
	if got.err != nil || got.r.start.Before(release) || got.r.reserved != j.DeadlineMS-got.r.start.UnixMilli() {
		t.Fatalf("wrong lock-delayed interval: %+v", got)
	}
	peer, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err = peer.CloseVerification(ctx, got.r); err != ErrFenced {
		t.Fatalf("another Store could close: %v", err)
	}
	if err = s.CloseVerification(ctx, got.r); err != nil {
		t.Fatalf("peer interfered with active owner: %v", err)
	}
	_, closed, _, err := s.VerificationClock(ctx, waited)
	if err != nil || closed <= 4000-got.r.reserved || closed > 4000 {
		t.Fatal(closed, err)
	}
	if err = s.CloseVerification(ctx, got.r); err == nil {
		t.Fatal("second refund")
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if _, after, _, err := again.VerificationClock(ctx, waited); err != nil || after != closed {
		t.Fatal("closed balance changed", after, err)
	}

}

func TestV2ReclaimedLeaseOnlyCompletesPin(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := v2Order(t)
	for _, a := range []string{"authorize", "start"} {
		cmd.Action, cmd.OperationID = a, a
		if _, err := s.DispatchCommand(ctx, cmd); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.ClaimDispatch(ctx, "original")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CheckCandidateRecovery(ctx, first.Lease); err == nil {
		t.Fatal("admitting lease was treated as a recovery claim")
	}
	if _, err = s.db.Exec(`UPDATE bot_dispatches SET lease_ms=1 WHERE dispatch_id=?`, first.ID); err != nil {
		t.Fatal(err)
	}
	next, err := s.ClaimDispatch(ctx, "next")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CheckCandidateRecovery(ctx, next.Lease); err != nil {
		t.Fatal(err)
	}
	if s.CheckDispatch(ctx, next.Lease) == nil || s.CheckCandidateRecovery(ctx, first.Lease) == nil {
		t.Fatal("recovery permitted Start or stale claim")
	}
	if _, err = s.db.Exec(`UPDATE bot_execution_grants SET state='revoked' WHERE grant_id=?`, next.Order.GrantID); err != nil {
		t.Fatal(err)
	}
	if s.CheckCandidateRecovery(ctx, next.Lease) == nil {
		t.Fatal("recovery after revocation")
	}
}

func TestV2UnknownBaselineCannotComplete(t *testing.T) {
	c := &dispatch.Candidate{Mode: "checks", BaseOID: strings.Repeat("a", 40), AcceptanceChecks: []dispatch.PinnedCheck{{ID: "business", SpecDigest: sha("a"), ApprovalEpoch: 4}}}
	proof := &dispatch.VerificationCertificate{BaseOID: c.BaseOID, SubjectOID: strings.Repeat("b", 40), TreeOID: strings.Repeat("c", 40), CheckSetDigest: dispatch.CheckSetDigest(c.AcceptanceChecks), ApprovalEpoch: 4, VerificationID: strings.Repeat("d", 32), PassedBitmap: 1, EvidenceDigest: sha("b")}
	e := dispatch.Evidence{Verified: true, AcceptanceCertificate: proof}
	goal := GoalAcceptance{Candidate: c}
	negative := *c.BaselineKey()
	negative.Status = dispatch.BaselineNotGreen
	if !dispatchAcceptsGoal(goal, e, &negative) {
		t.Fatal("missed verified progress")
	}
	base, set, epoch, green := negative, negative, negative, negative
	base.BaseOID, set.CheckSetDigest, epoch.ApprovalEpoch, green.Status = proof.SubjectOID, sha("b"), 3, dispatch.BaselineGreen
	for name, b := range map[string]*dispatch.BaselineAcceptance{"missing": nil, "unknown": c.BaselineKey(), "base": &base, "predicate": &set, "epoch": &epoch, "green": &green} {
		c.AllowPrePassingAcceptance = false
		if dispatchAcceptsGoal(goal, e, b) {
			t.Errorf("%s: accepted green terminal proof without opt-in", name)
		}
		c.AllowPrePassingAcceptance = true
		if !dispatchAcceptsGoal(goal, e, b) {
			t.Errorf("%s: ignored explicit opt-in", name)
		}
	}
	c.GuardChecks, c.AcceptanceChecks = c.AcceptanceChecks, nil
	e.Certificate, e.AcceptanceCertificate = proof, nil
	spec := dispatch.Spec{SpecVersion: 2, Candidate: c}
	if !spec.Accepts(e) || dispatchAcceptsGoal(goal, e, &negative) {
		t.Fatal("Guard-only proof must satisfy only the order")
	}
	e.AcceptanceCertificate = proof
	if spec.Accepts(e) || dispatchAcceptsGoal(goal, e, &negative) {
		t.Fatal("extraneous business certificate accepted without a predicate")
	}
}

func TestDeliveryCreationDoesNotRewriteExistingGoals(t *testing.T) {
	s, g, _ := v2Order(t)
	p := g.GoalSpec
	p.Acceptance.Delivery = true
	manual, err := s.CreateGoal(t.Context(), p)
	if err != nil {
		t.Fatal("manual publication unavailable", err)
	}
	for id, want := range map[string]bool{manual.ID: true, g.ID: false} {
		stored, err := s.Goal(t.Context(), id)
		if err != nil || stored.Acceptance.Delivery != want {
			t.Fatalf("mutated order completion mode %s: %v %v", id, stored.Acceptance.Delivery, err)
		}
	}
}

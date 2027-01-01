package session

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// Drive the real Home admission, settlement and manual publication ledgers. The
// Target boundary consists only of the signed fixed-field evidence it returns.
func deliveryFixture(t *testing.T, accepted bool) (*Store, dispatch.Command, dispatch.MergeCommand) {
	t.Helper()
	ctx := t.Context()
	s, old, order := v2Order(t)
	p := old.GoalSpec
	p.Limits.Attempts = 1
	p.Acceptance.Delivery = true
	p.Acceptance.Candidate.ReadDeps = []string{"private-read-dependency"}
	r, err := s.CreateCandidateGoal(ctx, p, "create-delivery", "owner", order.IntentDigest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GoalCreation(ctx, "create-delivery", "owner", order.IntentDigest); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("delivery replayed as 1.21: %v", err)
	}
	order.Spec.GoalID, order.Spec.Delivery = r.GoalID, true
	order.Spec.Candidate = p.Acceptance.Candidate
	order.Spec.DeliveryPolicy = sha("f")
	order.OrderID, order.Digest, order.Revision = "", "", 0
	for _, action := range []string{"prepareOrder", "authorize", "start"} {
		order.Action, order.OperationID = action, "delivery-"+action
		rec, err := s.DispatchCommand(ctx, order)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		order.OrderID, order.Digest, order.Revision = rec.OrderID, rec.Digest, rec.Revision
	}
	j, err := s.ClaimDispatch(ctx, "target")
	if err != nil || j.State != "admitting" {
		t.Fatalf("claim target: %s %v", j.State, err)
	}
	guard := dispatch.VerificationCertificate{BaseOID: j.Order.Candidate.BaseOID, SubjectOID: strings.Repeat("b", 40), TreeOID: strings.Repeat("c", 40), CheckSetDigest: dispatch.CheckSetDigest(j.Order.Candidate.GuardChecks), ApprovalEpoch: 1, VerificationID: strings.Repeat("d", 32), PassedBitmap: 1, EvidenceDigest: sha("a")}
	business := guard
	business.VerificationID = strings.Repeat("e", 32)
	if !accepted {
		business.PassedBitmap = 0
	}
	e := dispatch.Evidence{DispatchID: j.ID, OrderDigest: j.Order.Digest, Harness: dispatch.Native, ResultID: "result", State: "succeeded", Verified: true, CleanupConfirmed: true, SettingsConfirmed: true, UsageKnown: true, Requests: 1, WallMS: 5, Certificate: &guard, AcceptanceCertificate: &business,
		Target: dispatch.RunRef{WorkspaceID: j.Order.WorkspaceID, Incarnation: j.Order.Incarnation, SessionID: "target", RunID: "run", CheckoutID: "checkout", Epoch: 1}, Changes: dispatch.Changes{Complete: true, WithinLimits: true, WithinScope: true, Digest: sha("b"), Baseline: guard.BaseOID}}
	e.Digest = dispatch.EvidenceDigest(e)
	for range 2 {
		if err := s.FinishDispatch(ctx, j.Lease, e, true); err != nil {
			t.Fatal(err)
		}
	}
	g, err := s.Goal(ctx, r.GoalID)
	if err != nil || g.State != "waiting_publish" || g.Desired != "active" || g.DueMS != 0 || g.Budget.Attempts != 1 {
		t.Fatalf("candidate settled before publication: state=%s reason=%s attempts=%d err=%v", g.State, g.Reason, g.Budget.Attempts, err)
	}
	pending, err := s.Merges(ctx, g.ID, "", 1)
	if err != nil || len(pending) != 1 || pending[0].State != "pending" || pending[0].SourceCommit != guard.SubjectOID || pending[0].ExpectedOldOID != guard.BaseOID || pending[0].Revision != g.Revision {
		t.Fatalf("pending candidate lost: %+v %v", pending, err)
	}
	return s, order, dispatch.MergeCommand{OperationID: "publish", Actor: "owner", Action: "bot.dispatch.merge", IntentDigest: order.IntentDigest, BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, GoalID: g.ID, DispatchID: j.ID, SourceCommit: guard.SubjectOID, TargetRef: "refs/lcx/delivery/" + g.ID, ExpectedOldOID: guard.BaseOID, ExpectedRevision: g.Revision, VerifyMS: 10000, ExpiryMS: g.Limits.DeadlineMS}
}

func claimPublication(t *testing.T, s *Store, cmd dispatch.MergeCommand) dispatch.Merge {
	t.Helper()
	ctx := t.Context()
	queued, err := s.MergeCommand(ctx, cmd)
	if err != nil || queued.State != "queued" || queued.ID == "" {
		t.Fatalf("approve: %s %v", queued.State, err)
	}
	m, err := s.ClaimMerge(ctx, "publisher", 60000)
	if err != nil || m.ID != queued.ID || m.State != "verifying" || m.RemainingMS != cmd.VerifyMS || m.Job.Evidence == nil {
		t.Fatalf("claim: %s %v", m.State, err)
	}
	m.Certificate, m.AcceptanceCertificate = m.Job.Evidence.Certificate, m.Job.Evidence.AcceptanceCertificate
	m.CandidateOID, m.CandidateTree = m.SourceCommit, m.SourceTree
	m.VerificationPolicy = m.Job.Order.DeliveryPolicy
	return m
}

func TestDeliveryWaitingAndExactlyOncePublication(t *testing.T) {
	ctx := t.Context()
	for _, accepted := range []bool{true, false} {
		s, order, cmd := deliveryFixture(t, accepted)
		for range 3 {
			if _, err := s.ClaimGoal(ctx, cmd.GoalID, cmd.ExpectedRevision, "model"); !errors.Is(err, ErrInvalidTransition) {
				t.Fatalf("model claim while waiting: %v", err)
			}
		}
		if count(t, s, `SELECT count(*) FROM goal_episodes WHERE goal_id=? AND stall_count=0`, cmd.GoalID) != 1 {
			t.Fatal("idle approvals counted as failed attempts")
		}
		if _, err := s.db.Exec(`UPDATE bot_execution_grants SET expires_ms=1 WHERE order_id=?`, order.OrderID); err != nil {
			t.Fatal(err)
		}
		m := claimPublication(t, s, cmd)
		wrong := m
		wrong.CandidateTree = strings.Repeat("f", 40)
		if s.IssueMerge(ctx, wrong) == nil {
			t.Fatal("published a different tree")
		}
		if err := s.IssueMerge(ctx, m, func(_ context.Context, issue func() error) error {
			if err := issue(); err != nil {
				return err
			}
			return ErrBotAuthority
		}); !errors.Is(err, ErrBotAuthority) {
			t.Fatalf("guard refusal did not roll back issuance: %v", err)
		}
		if err := s.IssueMerge(ctx, m); err != nil {
			t.Fatal(err)
		}
		m.EvidenceDigest = sha("d")
		if err := s.FinishMerge(ctx, m, "applied", ""); err != nil {
			t.Fatal(err)
		}
		if err := s.RecoverGoals(ctx, cmd.BotID); err != nil {
			t.Fatal(err)
		}
		want := "budget_exhausted"
		if accepted {
			want = "completed"
		}
		g, err := s.Goal(ctx, cmd.GoalID)
		if err != nil || g.State != want || g.Budget.Attempts != 1 || count(t, s, `SELECT count(*) FROM bot_dispatch_waits WHERE dispatch_id=? AND state='closed'`, m.DispatchID) != 1 {
			t.Fatalf("publication reduction: got=%s want=%s %v", g.State, want, err)
		}
		replayed, err := s.MergeCommand(ctx, cmd)
		if err != nil || replayed.State != "queued" || replayed.ID != m.ID || replayed.Job.ID != "" {
			t.Fatalf("lost original publication receipt: %s %v", replayed.State, err)
		}
		if _, err := s.MergeOperation(ctx, cmd.OperationID, "other", cmd.IntentDigest, cmd.Action); !errors.Is(err, ErrBotConflict) {
			t.Fatalf("receipt not bound to original actor: %v", err)
		}
		if created, err := s.DeliveryGoalCreation(ctx, "create-delivery", "owner", cmd.IntentDigest); err != nil || created.State != "draft" || created.Revision != 1 {
			t.Fatal(created, err)
		}
	}
}

func TestPublicationRevocationAndRecovery(t *testing.T) {
	ctx := t.Context()
	for _, phase := range []string{"pending", "verifying", "issuing", "unknown"} {
		t.Run(phase, func(t *testing.T) {
			s, order, cmd := deliveryFixture(t, true)
			var m dispatch.Merge
			if phase != "pending" {
				m = claimPublication(t, s, cmd)
			}
			issued := phase == "issuing" || phase == "unknown"
			if issued {
				if err := s.IssueMerge(ctx, m); err != nil {
					t.Fatal(err)
				}
			}
			order.Action, order.OperationID = "revoke", "revoke-grant"
			if _, err := s.DispatchCommand(ctx, order); err != nil {
				t.Fatal(err)
			}
			g, err := s.Goal(ctx, cmd.GoalID)
			if err != nil {
				t.Fatal(err)
			}
			if !issued {
				if g.State != "blocked" || g.Reason != "dispatch_revoked" || s.IssueMerge(ctx, m) == nil {
					t.Fatalf("unissued work survived revoke: %s/%s", g.State, g.Reason)
				}
				return
			}
			if g.State != "waiting_reconcile" || s.CheckMerge(ctx, m) == nil {
				t.Fatalf("issued work was cancelled or reauthorized: %s", g.State)
			}
			if _, err := s.db.Exec(`UPDATE bot_dispatch_merges SET lease_ms=0 WHERE merge_id=?`, m.ID); err != nil {
				t.Fatal(err)
			}
			next, err := s.ClaimMerge(ctx, "recovery", 60000)
			if err != nil || next.State != "issuing" || next.Fence <= m.Fence || next.VerificationPolicy != m.VerificationPolicy || s.RenewMerge(ctx, m, 60000) == nil {
				t.Fatalf("stale owner crossed fence: %s %v", next.State, err)
			}
			next.EvidenceDigest = sha("c")
			if phase == "unknown" {
				if err := s.FinishMerge(ctx, next, "outcome_unknown", "history_missing"); err != nil {
					t.Fatal(err)
				}
				if _, err := s.ClaimMerge(ctx, "another", 60000); !errors.Is(err, ErrNotFound) {
					t.Fatalf("automated unknown recovery: %v", err)
				}
				cmd.Action, cmd.OperationID, cmd.MergeID = "bot.dispatch.resolveMerge", "resolve", next.ID
				cmd.ExpectedFence, cmd.ActualOID, cmd.Resolution, cmd.EvidenceDigest = next.Fence, next.ExpectedOldOID, "cancelled", sha("e")
				if _, err := s.MergeCommand(ctx, cmd); err == nil {
					t.Fatal("resolved the wrong observation")
				}
				cmd.EvidenceDigest = next.EvidenceDigest
				if _, err := s.MergeCommand(ctx, cmd); err != nil {
					t.Fatal(err)
				}
			} else if err := s.FinishMerge(ctx, next, "cancelled", "not_applied"); err != nil {
				t.Fatal(err)
			}
			if got, err := s.Goal(ctx, cmd.GoalID); err != nil || got.State != "blocked" || got.Reason != "dispatch_revoked" {
				t.Fatalf("reconciliation left an orphan: %s/%s %v", got.State, got.Reason, err)
			}
		})
	}
}

func TestMergeInterruptedDebitAndRecoveryMarker(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := deliveryFixture(t, true)
	m := claimPublication(t, s, cmd)
	if deadline, err := s.ReserveMergeVerification(ctx, m); err != nil || deadline.UnixMilli() > cmd.ExpiryMS {
		t.Fatal(deadline, err)
	}
	if _, err := s.db.Exec(`UPDATE bot_dispatch_merges SET lease_ms=0`); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next, err := s.ClaimMerge(ctx, "next", 60000)
	if err != nil || next.RemainingMS != 0 || next.VerifyMS != cmd.VerifyMS {
		t.Fatal(next.RemainingMS, next.VerifyMS, err)
	}
	if _, err := s.ReserveMergeVerification(ctx, next); err == nil {
		t.Fatal("interrupted verification renewed")
	}
	if _, err := s.db.Exec(`UPDATE bot_execution_grants SET state='revoked'`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverGoals(ctx, cmd.BotID); err != nil {
		t.Fatal(err)
	}
	if g, err := s.Goal(ctx, cmd.GoalID); err != nil || g.State != "blocked" || g.DueMS != 0 {
		t.Fatalf("unreduced marker: %s %v", g.State, err)
	}
}

func TestMergeManualDecisionsAndEvidenceIsolation(t *testing.T) {
	ctx := t.Context()
	for _, stage := range []string{"pending", "verifying", "issuing"} {
		t.Run(stage, func(t *testing.T) {
			s, _, cmd := deliveryFixture(t, true)
			var m dispatch.Merge
			if stage != "pending" {
				m = claimPublication(t, s, cmd)
				cmd.MergeID, cmd.ExpectedFence = m.ID, m.Fence
			}
			if stage == "issuing" {
				if err := s.IssueMerge(ctx, m); err != nil {
					t.Fatal(err)
				}
				g, err := s.Goal(ctx, cmd.GoalID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec(`INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at) VALUES('privacy',?,1,'removed','active','t','t')`, g.ControlSessionID); err != nil {
					t.Fatal(err)
				}
				if err := s.CheckMerge(ctx, m); err == nil {
					t.Fatal("issued source became writable after privacy fence")
				}
				m.EvidenceDigest = sha("e")
				if err := s.FinishMerge(ctx, m, "applied", "source_fenced"); err != nil {
					t.Fatal(err)
				}
				got, err := s.Merge(ctx, m.ID)
				if err != nil || got.State != "applied" || got.EvidenceDigest != m.EvidenceDigest || got.Job.Order.Candidate != nil {
					t.Fatalf("lost physical evidence or retained source: %s %v", got.State, err)
				}
				if g, err := s.Goal(ctx, cmd.GoalID); err != nil || g.State == "completed" || g.Reason != "session_fenced" {
					t.Fatalf("consumed retracted proof: %s %v", g.State, err)
				}
				if count(t, s, `SELECT count(*) FROM bot_dispatch_commands WHERE receipt LIKE '%private-read-dependency%' OR receipt LIKE '%private task%'`) != 0 {
					t.Fatal("order body entered publication receipt")
				}
				if r, err := s.MergeOperation(ctx, cmd.OperationID, "", cmd.IntentDigest, cmd.Action); err != nil || r.ID != m.ID || r.State != "queued" {
					t.Fatalf("cannot recover orphaned approval: %s %v", r.State, err)
				}
				return
			}
			cmd.Action, cmd.OperationID = "bot.dispatch.cancelMerge", "reject"
			wrong := cmd
			wrong.ExpectedFence++
			if _, err := s.MergeCommand(ctx, wrong); err == nil {
				t.Fatal("rejected under the wrong fence")
			}
			for range 2 {
				if r, err := s.MergeCommand(ctx, cmd); err != nil || r.State != "cancelled" {
					t.Fatalf("reject: %s %v", r.State, err)
				}
			}
			if g, err := s.Goal(ctx, cmd.GoalID); err != nil || g.State != "budget_exhausted" || count(t, s, `SELECT count(*) FROM goal_episodes WHERE goal_id=? AND stall_count=1`, g.ID) != 1 {
				t.Fatalf("replayed decision counted twice: %s %v", g.State, err)
			}
		})
	}
}

func TestDeliveryRebaseVerificationAndNextOrder(t *testing.T) {
	ctx := t.Context()
	s, order, cmd := deliveryFixture(t, true)
	if _, err := s.db.Exec(`UPDATE campaign_budgets SET max_attempts=3 WHERE goal_id=?`, cmd.GoalID); err != nil {
		t.Fatal(err)
	}
	first := claimPublication(t, s, cmd)
	if err := s.FinishMerge(ctx, first, "superseded_base", "base_changed"); err != nil {
		t.Fatal(err)
	}
	page, err := s.Merges(ctx, cmd.GoalID, "", 1)
	if err != nil || len(page) != 1 || page[0].State != "pending" {
		t.Fatalf("new approval unavailable: %+v %v", page, err)
	}
	cmd.ExpectedRevision, cmd.ExpectedOldOID, cmd.OperationID = page[0].Revision, strings.Repeat("f", 40), "reapprove"
	page, err = s.Merges(ctx, cmd.GoalID, "pending", 1)
	if err != nil || len(page) != 1 || page[0].ID != first.ID {
		t.Fatalf("cursor lost original publication: %+v %v", page, err)
	}
	m := claimPublication(t, s, cmd)
	if err := s.IssueMerge(ctx, m); err == nil {
		t.Fatal("borrowed checks across commits")
	}
	deadline, err := s.ReserveMergeVerification(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CloseMergeVerification(ctx, m, deadline); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseMergeVerification(ctx, m, deadline); err == nil {
		t.Fatal("double refund")
	}
	m.CandidateOID, m.CandidateTree = strings.Repeat("e", 40), strings.Repeat("d", 40)
	for _, cert := range []*dispatch.VerificationCertificate{m.Certificate, m.AcceptanceCertificate} {
		cert.BaseOID, cert.SubjectOID, cert.TreeOID = m.ExpectedOldOID, m.CandidateOID, m.CandidateTree
	}
	m.Certificate.VerificationID, m.AcceptanceCertificate.VerificationID = strings.Repeat("1", 32), strings.Repeat("2", 32)
	m.AcceptanceCertificate.PassedBitmap = 0
	if err := s.IssueMerge(ctx, m); err != nil {
		t.Fatal(err)
	}
	m.EvidenceDigest = sha("a")
	if err := s.FinishMerge(ctx, m, "applied", ""); err != nil {
		t.Fatal(err)
	}
	if g, err := s.Goal(ctx, cmd.GoalID); err != nil || g.State != "draft" {
		t.Fatalf("used old green business result: %s %v", g.State, err)
	}
	order.Action, order.OperationID = "prepareOrder", "prepare-next"
	if _, err := s.DispatchCommand(ctx, order); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("accepted obsolete base: %v", err)
	}
	order.Spec.Candidate.BaseOID = m.CandidateOID
	order.Spec.BaselineAcceptance = order.Spec.Candidate.BaselineKey()
	if _, err := s.DispatchCommand(ctx, order); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationAuthorityAndDeadlineTightenBeforeIssue(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := deliveryFixture(t, true)
	stale := cmd
	stale.ExpiryMS = time.Now().UnixMilli()
	if _, err := s.MergeCommand(ctx, stale); err == nil {
		t.Fatal("admitted expired publication")
	}
	m := claimPublication(t, s, cmd)
	if _, err := s.db.Exec(`UPDATE campaign_budgets SET deadline_ms=? WHERE goal_id=?`, time.Now().UnixMilli(), cmd.GoalID); err != nil {
		t.Fatal(err)
	}
	if s.CheckMerge(ctx, m) == nil || s.IssueMerge(ctx, m) == nil {
		t.Fatal("issued after a tightened deadline")
	}
	if err := s.FinishMerge(ctx, m, "cancelled", "deadline"); err != nil {
		t.Fatal(err)
	}
	if g, err := s.Goal(ctx, cmd.GoalID); err != nil || g.State != "budget_exhausted" || g.Reason != "budget_deadline" {
		t.Fatalf("expired slot stranded: %s/%s %v", g.State, g.Reason, err)
	}
}

func TestPublicationMarkerCannotClaimModel(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := deliveryFixture(t, true)
	if _, err := s.db.Exec(`UPDATE goals SET state='ready',reason='reduce_pending',due_ms=0,revision=revision+1 WHERE goal_id=?`, cmd.GoalID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimGoal(ctx, cmd.GoalID, cmd.ExpectedRevision+1, "late"); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("claimed or charged pending marker: %v", err)
	}
	if g, err := s.Goal(ctx, cmd.GoalID); err != nil || g.State != "waiting_publish" || g.DueMS != 0 || count(t, s, `SELECT count(*) FROM goal_attempts WHERE goal_id=?`, g.ID) != 0 {
		t.Fatalf("lost waiting state: %s %v", g.State, err)
	}
}

func TestPublicationPermanentSourceLoss(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := deliveryFixture(t, true)
	m := claimPublication(t, s, cmd)
	if err := s.FinishMerge(ctx, m, "blocked", "source_fenced"); err != nil {
		t.Fatal(err)
	}
	g, err := s.Goal(ctx, cmd.GoalID)
	if err != nil || g.State != "blocked" || g.Reason != "source_fenced" {
		t.Fatal("reoffered withdrawn source", g.State, g.Reason, err)
	}
}

func TestPublicationReconciliationIsDeliverable(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := deliveryFixture(t, true)
	notificationChannel(t, s, "system")
	m := claimPublication(t, s, cmd)
	if err := s.IssueMerge(ctx, m); err != nil {
		t.Fatal(err)
	}
	m.EvidenceDigest = sha("a")
	if err := s.FinishMerge(ctx, m, "outcome_unknown", "missing_history"); err != nil {
		t.Fatal(err)
	}
	w, err := s.claimNotification(ctx, time.Now().Add(time.Second))
	if err != nil || w.EventType != "goal.reconciliation_required" || w.DeliveryID == "" {
		t.Fatal("unresolved publication suppressed", w.EventType, err)
	}
}

func TestPublicationWithdrawnBeforeApproval(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := deliveryFixture(t, true)
	stale := cmd
	stale.ExpectedRevision++
	if err := s.WithdrawPublicationSource(ctx, stale); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	if err := s.WithdrawPublicationSource(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if g, err := s.Goal(ctx, cmd.GoalID); err != nil || g.State != "blocked" || g.Reason != "source_fenced" {
		t.Fatal(g.State, g.Reason, err)
	}
	if _, err := s.MergeCommand(ctx, cmd); err == nil {
		t.Fatal("resurrected erased candidate")
	}
}

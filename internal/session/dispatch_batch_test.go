package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/verify"
)

// Use a signed envelope, real control lease and paired tool origin. The # in
// the original call reference must survive the entire promotion transaction.
func stageBatchFixture(t *testing.T, n int) (*Store, Goal, GoalAttempt) {
	t.Helper()
	return stageWithSeats(t, n, nil)
}
func stageWithSeats(t *testing.T, n int, seats []dispatch.SeatReceipt) (*Store, Goal, GoalAttempt) {
	t.Helper()
	ctx := t.Context()
	s, g, source := signedEnvelopeFixture(t, true, n, func(p *dispatch.EnvelopeSpec) {
		if seats != nil {
			p.AllowSeatManagement = true
			p.MaxCognitionMode = "read_only"
		}
	})
	for i := range seats {
		var err error
		seats[i], err = s.SeatCommand(ctx, dispatch.SeatCommand{Action: "bot.roster.appoint", BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, Actor: source.Actor, OperationID: fmt.Sprintf("seat%d", i), IntentDigest: source.IntentDigest, Spec: dispatch.SeatSpec{BindingID: g.BindingID, OriginSessionID: g.ControlSessionID, DisplayName: "review", Paths: []string{"src"}, MaxRequests: 3}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.EnvelopeCommand(ctx, source); err != nil {
		t.Fatal(err)
	}
	env, err := s.ActiveEnvelope(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	g = controlGoal(t, s, g, "authorize_delegated")
	a := campaignRun(t, s, g)
	g, err = s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	if _, err = s.AdmitRequest(WithGoalLease(ctx, a.Lease()), mainAdmission(a.SessionID, "req")); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendAnsweredForRun(ctx, owner, "req", assistant("batch"), "", nil); err != nil {
		t.Fatal(err)
	}
	stageOrders(t, s, g, a, env, "req", "handoff", "", 0, n, seats...)
	return s, g, a
}

func stageOrders(t *testing.T, s *Store, g Goal, a GoalAttempt, env dispatch.Envelope, request, execution, prefix string, offset, n int, seats ...dispatch.SeatReceipt) {
	t.Helper()
	ctx := t.Context()
	if err := s.AdmitGoalTool(ctx, a.Lease()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	recSQL(t, s, `INSERT INTO derived_origins(session_id,run_id,kind,target_ref,source_kind,source_ref,origin_class,derived_from,lineage_complete,execution_id,tool_name,args_digest,outcome,created_at,updated_at)
 VALUES(?,?,'execution','work','request',?,'tool_execution','origin#two#parts',1,?,'workspace_dispatch',?,'admitted',?,?)`, a.SessionID, a.RunID, request, execution, sha("a"), now, now)
	var slots []string
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		for i := 1; i <= n; i++ {
			d := dispatch.Derivation{EnvelopeID: env.ID, Revision: env.Revision, Harness: dispatch.Native, Objective: "edit", Paths: []string{fmt.Sprintf("src/%sfile%d", prefix, i)}}
			if i <= len(seats) {
				d.SeatID, d.SeatRevision, d.CognitionMode = seats[i-1].ID, seats[i-1].Revision, "read_only"
			}
			o, err := deriveGrantedOrder(ctx, c, g, env, d, fmt.Sprintf("%sorder%d", prefix, i), time.Now().UnixMilli())
			if err != nil {
				return err
			}
			slots = append(slots, fmt.Sprintf(`{"slotNo":%d,"workOrderRef":%q,"expectedOrderRevision":%d}`, 9-i-offset, o.ID, o.Revision))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"bindingId":"binding","slots":[` + strings.Join(slots, ",") + `]}`)
	stage, err := PrepareSentinel("workspace_dispatch", raw)
	if err != nil {
		t.Fatal("approved batch rejected", err)
	}
	stage.ExecutionID = execution
	receipt, err := s.WorkspaceReceipt(ctx, a.Lease(), stage)
	if err != nil || len(receipt) > 2048 || !strings.Contains(receipt, stage.ID) {
		t.Fatal(receipt, err)
	}
	cmd, _, err := parseWorkspace(stage.Tool, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.writeTx(ctx, func(c *sql.Conn) error { return stageWorkspace(ctx, c, g, a, *stage, cmd) }); err != nil {
		t.Fatal("stage", err)
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatches WHERE batch_id=? AND batch_size=? AND state='staged' AND call_ref='origin#two#parts#'||slot_no`, stage.ID, n) != n || count(t, s, `SELECT count(*) FROM bot_dispatch_outbox JOIN bot_dispatches USING(dispatch_id) WHERE batch_id=?`, stage.ID) != 0 {
		t.Fatal("membership or pre-promotion start")
	}
}
func endBatch(t *testing.T, s *Store, a GoalAttempt, clean bool) {
	t.Helper()
	ctx := t.Context()
	recSQL(t, s, `UPDATE derived_origins SET outcome='completed',coverage='complete' WHERE run_id=? AND session_id=? AND outcome='admitted'`, a.RunID, a.SessionID)
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	status := "interrupted"
	stop := json.RawMessage(`{"kind":"sentinel:dispatch_pending"}`)
	if err := s.Update(ctx, a.SessionID, Patch{Owner: &owner, Status: &status, Error: &stop}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRunOutcome(ctx, owner, status, verify.Report{}, "", clean, -1); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
}
func TestDispatchBatchAtomicHandoff(t *testing.T) {
	for _, m := range []string{"revoke", "unclean", "budget", "promote"} {
		t.Run(m, func(t *testing.T) {
			s, _, a := stageBatchFixture(t, 8)
			if m == "revoke" {
				recSQL(t, s, `UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE order_id='order3'`)
			}
			if m == "budget" {
				recSQL(t, s, `UPDATE campaign_budgets SET requests=requests+1`)
			}
			endBatch(t, s, a, m != "unclean")
			if m == "promote" {
				if count(t, s, `SELECT count(*) FROM bot_dispatch_outbox WHERE kind='start'`) != 8 || count(t, s, `SELECT sum(max_requests) FROM bot_dispatch_reservations WHERE state='held'`) != 24 {
					t.Fatal("lost promotion or charged own batch twice")
				}
			} else if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='released'`) != 8 || count(t, s, `SELECT count(*) FROM bot_dispatch_outbox`) != 0 {
				t.Fatal("partial start or leaked hold")
			}
		})
	}
}
func batchClaim(t *testing.T, s *Store, owner string) dispatch.Job {
	t.Helper()
	j, err := s.ClaimDispatch(t.Context(), owner)
	if err != nil || j.State != "admitting" {
		t.Fatalf("claim %s: %s/%s %v", owner, j.State, j.Reason, err)
	}
	return j
}
func TestDispatchBatchFairRecoveryAndCancel(t *testing.T) {
	ctx := t.Context()
	s, g, a := stageBatchFixture(t, 8)
	endBatch(t, s, a, true)
	jobs := make([]dispatch.Job, 4)
	for i := range jobs {
		jobs[i] = batchClaim(t, s, fmt.Sprintf("worker%d", i))
	}
	if _, err := s.ClaimDispatch(ctx, "fifth"); !errors.Is(err, ErrNotFound) {
		t.Fatal("worker ceiling bypassed", err)
	}
	if err := s.DispatchStarted(ctx, jobs[0].Lease, deliveryEvidence(jobs[0], false).Target); err != nil {
		t.Fatal(err)
	}
	recSQL(t, s, `UPDATE bot_dispatches SET lease_ms=1 WHERE dispatch_id=?`, jobs[1].ID)
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if due, err := s.NextDispatchDue(ctx); err != nil || due.After(time.Now()) {
		t.Fatal("healthy owner hid expired sibling", due, err)
	}
	j, err := s.ClaimDispatch(ctx, "recovery")
	if err != nil || j.ID != jobs[1].ID || j.State != "reconciling" || j.Fence <= jobs[1].Fence {
		t.Fatal("expired restarted or starved", j.State, err)
	}
	if err = s.FinishDispatch(ctx, jobs[1].Lease, deliveryEvidence(jobs[1], false), true); err == nil {
		t.Fatal("late owner charged")
	}
	if err = s.FinishDispatch(ctx, j.Lease, deliveryEvidence(j, false), true); err != nil {
		t.Fatal(err)
	}
	if due, err := s.NextDispatchDue(ctx); err != nil || due.After(time.Now()) {
		t.Fatal("free slot starved", due, err)
	}
	next := batchClaim(t, s, "next")
	if next.ID == j.ID {
		t.Fatal("second start")
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	controlGoal(t, s, g, "cancel")
	if count(t, s, `SELECT count(*) FROM bot_dispatches WHERE state='cancelling'`) != 7 || count(t, s, `SELECT count(*) FROM bot_dispatch_outbox WHERE kind='cancel'`) != 7 || count(t, s, `SELECT count(*) FROM bot_dispatch_merges WHERE state='cancelled'`) != 1 || count(t, s, `SELECT count(*) FROM bot_dispatches WHERE owner<>''`) != 4 {
		t.Fatal("cancel lost an owner, a pending publication or its durable cleanup")
	}
}
func TestDispatchBatchPublicationContention(t *testing.T) {
	ctx := t.Context()
	s, g, a := stageBatchFixture(t, 3)
	endBatch(t, s, a, true)
	var jobs []dispatch.Job
	for i := 0; i < 3; i++ {
		jobs = append(jobs, batchClaim(t, s, fmt.Sprintf("w%d", i)))
	}
	done := make(chan error, 3)
	for i, j := range jobs {
		go func() {
			e := deliveryEvidence(j, false)
			e.ResultID = fmt.Sprintf("result%d", i)
			e.Digest = dispatch.EvidenceDigest(e)
			err := s.FinishDispatch(ctx, j.Lease, e, true)
			if err == nil {
				err = s.FinishDispatch(ctx, j.Lease, e, true)
			}
			done <- err
		}()
	}
	for range jobs {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatch_merges m JOIN bot_dispatches d USING(dispatch_id) WHERE m.ordinal=d.slot_no AND m.envelope_id IS NOT NULL AND m.manual_approval_id IS NULL`) != 3 {
		t.Fatal("lost or unsigned publication")
	}
	// At most two earlier contenders can precede the tail. Do not alter
	// created_ms: it is part of the signed publication intent.
	var previous int64
	var lastOrdinal int
	for turn := 0; turn < 3; turn++ {
		m, err := s.ClaimMerge(ctx, "publisher", 60000)
		if err != nil {
			t.Fatal("starved publisher", turn, err)
		}
		ordinal := count(t, s, `SELECT ordinal FROM bot_dispatch_merges WHERE merge_id=?`, m.ID)
		if previous > m.CreatedMS || m.CreatedMS == previous && ordinal <= lastOrdinal {
			t.Fatal("out of order publication", turn, ordinal)
		}
		previous, lastOrdinal = m.CreatedMS, ordinal
		if _, err = s.ClaimMerge(ctx, "competitor", 60000); !errors.Is(err, ErrNotFound) {
			t.Fatal("parallel ref owner", err)
		}
		if turn == 0 {
			e := m.Job.Evidence
			m.Certificate, m.AcceptanceCertificate = e.Certificate, e.AcceptanceCertificate
			m.CandidateOID, m.CandidateTree, m.VerificationPolicy = m.SourceCommit, m.SourceTree, m.Job.Order.DeliveryPolicy
			if err = s.IssueMerge(ctx, m); err != nil {
				t.Fatal(err)
			}
			m.EvidenceDigest = sha("d")
			err = s.FinishMerge(ctx, m, "applied", "")
		} else {
			err = s.FinishMerge(ctx, m, "conflict", "merge_conflict")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := s.RecoverGoals(ctx, g.BotID); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatch_merges WHERE state='applied'`) != 1 || count(t, s, `SELECT count(*) FROM bot_dispatch_merges WHERE state='conflict'`) != 2 || count(t, s, `SELECT result_seq FROM goal_episodes`) != 6 || count(t, s, `SELECT attempts FROM campaign_budgets`) != 4 || count(t, s, `SELECT requests FROM campaign_budgets`) != 4 || count(t, s, `SELECT stall_count FROM goal_episodes`) != 0 {
		t.Fatal("partial failure lost the applied head, double charged or replayed a batch")
	}
}
func TestDispatchBatchContinuousNoticePrefix(t *testing.T) {
	ctx := t.Context()
	s, g, a := stageBatchFixture(t, 8)
	endBatch(t, s, a, true)
	for i := range 8 {
		j := batchClaim(t, s, fmt.Sprintf("worker%d", i))
		e := deliveryEvidence(j, false)
		e.ResultID = fmt.Sprintf("%s%d", strings.Repeat("r", 112), i)
		e.Digest = dispatch.EvidenceDigest(e)
		if err := s.FinishDispatch(ctx, j.Lease, e, true); err != nil {
			t.Fatal(i, err)
		}
	}
	for i := range 10 {
		m, err := s.ClaimMerge(ctx, "publisher", 60000)
		if err != nil {
			t.Fatal(err)
		}
		// Two heads move before verification. Fresh operations must produce
		// their own facts; otherwise all sixteen facts fit in a single page.
		if i < 2 {
			m.ObservedOID = strings.Repeat("d", 40)
			err = s.FinishMerge(ctx, m, "superseded_base", "base_changed")
		} else {
			err = s.FinishMerge(ctx, m, "conflict", "merge_conflict")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if count(t, s, `SELECT result_seq FROM goal_episodes`) != 18 || count(t, s, `SELECT stall_count FROM goal_episodes`) != 1 {
		t.Fatal("not one settled batch")
	}
	consumed := 0
	for turn := 0; turn < 3; turn++ {
		g, err := s.Goal(ctx, g.ID)
		if err != nil || g.State != "ready" {
			t.Fatal(turn, g.State, g.Reason, err)
		}
		a, err := s.ClaimGoal(ctx, g.ID, g.Revision, "controller")
		if err != nil {
			t.Fatal(err)
		}
		lease := a.Lease()
		rid := fmt.Sprintf("page%d", turn)
		if _, _, err = s.BeginRun(ctx, a.SessionID, RunStart{RunID: rid, GoalLease: &lease}); err != nil {
			t.Fatal(err)
		}
		a, err = s.GoalAttempt(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		var n ProjectedNotice
		if err = s.db.QueryRowContext(ctx, `SELECT seq,json->>'$.content' FROM session_messages WHERE session_id=? AND json->>'$.origin'='runtime_notice' ORDER BY seq DESC LIMIT 1`, a.SessionID).Scan(&n.Seq, &n.Content); err != nil {
			t.Fatal(err)
		}
		through := count(t, s, `SELECT delivered_seq FROM goal_attempts WHERE attempt_id=? AND observed_seq=18`, a.ID)
		if through <= consumed || len(n.Content) > 4096 || turn < 2 && through >= 18 || strings.Count(n.Content, " result seq=") != through-consumed {
			t.Fatal("bad prefix", turn, consumed, through, len(n.Content))
		}
		for k := consumed + 1; k <= through; k++ {
			if strings.Count(n.Content, fmt.Sprintf(" seq=%d ", k)) != 1 {
				t.Fatal("gap or duplicate", k)
			}
		}
		if turn > 0 {
			adm := mainAdmission(a.SessionID, rid)
			adm.RunID = rid
			adm.FirstSeq, adm.LastSeq = &n.Seq, &n.Seq
			adm.Notices = NoticeBasis{Epoch: a.Epoch, Visible: []ProjectedNotice{n}}
			if _, err = s.AdmitRequest(WithGoalLease(ctx, a.Lease()), adm); err != nil {
				t.Fatal(err)
			}
			if _, err = s.AppendAnsweredForRun(ctx, RunOwner{SessionID: a.SessionID, RunID: rid, Epoch: a.Epoch}, rid, assistant("observed"), "", nil); err != nil {
				t.Fatal(err)
			}
			consumed = through
		}
		if turn == 0 {
			// Crash after injection, before any provider request. Use the actual
			// stale-run marker; opening the next lease must redeliver this page.
			owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
			stop := json.RawMessage(fmt.Sprintf(`{"kind":%q}`, KindStaleRunRecovered))
			status := "interrupted"
			if err = s.Update(ctx, a.SessionID, Patch{Owner: &owner, Status: &status, Error: &stop}); err != nil {
				t.Fatal(err)
			}
			if err = s.RecoverGoals(ctx, g.BotID); err != nil {
				t.Fatal(err)
			}
		} else {
			completedGoalRun(t, s, a, "observed")
			if err = s.SettleGoal(ctx, a.Lease(), ""); err != nil {
				t.Fatal(err)
			}
		}
		if got := count(t, s, `SELECT consumed_seq FROM goal_episodes`); got != consumed {
			t.Fatal("wrong acknowledged prefix", turn, got, consumed)
		}
	}
	if consumed != 18 {
		t.Fatal("tail lost", consumed)
	}
}
func TestDispatchBatchLastCompletionDuringHandoff(t *testing.T) {
	for _, restage := range []bool{false, true} {
		t.Run(fmt.Sprintf("new=%t", restage), func(t *testing.T) {
			ctx := t.Context()
			s, g, a := stageBatchFixture(t, 2)
			endBatch(t, s, a, true)
			first, last := batchClaim(t, s, "first"), batchClaim(t, s, "last")
			finish := func(j dispatch.Job) {
				e := deliveryEvidence(j, false)
				e.ResultID = "result_" + j.ID
				e.Digest = dispatch.EvidenceDigest(e)
				if err := s.FinishDispatch(ctx, j.Lease, e, true); err != nil {
					t.Fatal(err)
				}
				m, err := s.ClaimMerge(ctx, "publisher", 60000)
				if err != nil {
					t.Fatal(err)
				}
				if err = s.FinishMerge(ctx, m, "conflict", "merge_conflict"); err != nil {
					t.Fatal(err)
				}
			}
			finish(first)
			g, err := s.Goal(ctx, g.ID)
			if err != nil {
				t.Fatal(err)
			}
			a, err = s.ClaimGoal(ctx, g.ID, g.Revision, "controller")
			if err != nil {
				t.Fatal(err)
			}
			l := a.Lease()
			if _, _, err = s.BeginRun(ctx, a.SessionID, RunStart{RunID: "second", GoalLease: &l}); err != nil {
				t.Fatal(err)
			}
			a, err = s.GoalAttempt(ctx, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			g, err = s.Goal(ctx, g.ID)
			if err != nil {
				t.Fatal(err)
			}
			var n ProjectedNotice
			if err = s.db.QueryRowContext(ctx, `SELECT seq,json->>'$.content' FROM session_messages WHERE session_id=? AND json->>'$.origin'='runtime_notice' ORDER BY seq DESC LIMIT 1`, a.SessionID).Scan(&n.Seq, &n.Content); err != nil {
				t.Fatal(err)
			}
			adm := mainAdmission(a.SessionID, "secondReq")
			adm.RunID = a.RunID
			adm.FirstSeq, adm.LastSeq = &n.Seq, &n.Seq
			adm.Notices = NoticeBasis{Epoch: a.Epoch, Visible: []ProjectedNotice{n}}
			if _, err = s.AdmitRequest(WithGoalLease(ctx, l), adm); err != nil {
				t.Fatal(err)
			}
			if _, err = s.AppendAnsweredForRun(ctx, RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}, adm.RequestID, assistant("next"), "", nil); err != nil {
				t.Fatal(err)
			}
			if restage {
				env, err := s.ActiveEnvelope(ctx, g.ID)
				if err != nil {
					t.Fatal(err)
				}
				stageOrders(t, s, g, a, env, adm.RequestID, "next_handoff", "next", 2, 2)
			}
			// These two facts are later than the snapshot and must survive the
			// concurrent controller's commit, even with a new conditional group.
			finish(last)
			if restage {
				endBatch(t, s, a, true)
			} else {
				completedGoalRun(t, s, a, "next")
				if err = s.SettleGoal(ctx, l, ""); err != nil {
					t.Fatal(err)
				}
			}
			g, err = s.Goal(ctx, g.ID)
			if err != nil || g.State != "ready" || count(t, s, `SELECT count(*) FROM goal_episodes WHERE result_seq=4 AND consumed_seq=2 AND stall_count=1`) != 1 {
				t.Fatal("lost final wake or charged an extra stall", g.State, g.Reason, err)
			}
			if restage && count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='held'`) != 2 {
				t.Fatal("new batch not promoted")
			}
		})
	}
}

func TestDispatchBatchUnknownPublisherFencesQueue(t *testing.T) {
	ctx := t.Context()
	s, g, a := stageBatchFixture(t, 2)
	endBatch(t, s, a, true)
	for i := range 2 {
		j := batchClaim(t, s, fmt.Sprintf("slot%d", i))
		e := deliveryEvidence(j, false)
		e.ResultID = "result_" + j.ID
		e.Digest = dispatch.EvidenceDigest(e)
		if err := s.FinishDispatch(ctx, j.Lease, e, true); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.ClaimMerge(ctx, "publisher", 60000)
	if err != nil {
		t.Fatal(err)
	}
	e := m.Job.Evidence
	m.Certificate, m.AcceptanceCertificate = e.Certificate, e.AcceptanceCertificate
	m.CandidateOID, m.CandidateTree, m.VerificationPolicy = m.SourceCommit, m.SourceTree, m.Job.Order.DeliveryPolicy
	if err = s.IssueMerge(ctx, m); err != nil {
		t.Fatal(err)
	}
	m.EvidenceDigest = sha("d")
	if err = s.FinishMerge(ctx, m, "outcome_unknown", "missing_history"); err != nil {
		t.Fatal(err)
	}
	if err = s.RecoverGoals(ctx, g.BotID); err != nil {
		t.Fatal(err)
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil || g.State != "waiting_reconcile" || g.ReconcileEventRevision == 0 || count(t, s, `SELECT result_seq FROM goal_episodes`) != 2 {
		t.Fatal("unknown issue was finalized or lost", g.State, g.Reason, err)
	}
	if _, err = s.ClaimMerge(ctx, "other", 60000); !errors.Is(err, ErrNotFound) {
		t.Fatal("unreconciled ref admitted another slot", err)
	}
	controlGoal(t, s, g, "cancel")
	if count(t, s, `SELECT count(*) FROM bot_dispatch_merges WHERE state='outcome_unknown' AND settled_ms IS NULL`) != 1 || count(t, s, `SELECT count(*) FROM bot_dispatch_merges WHERE state='cancelled'`) != 1 {
		t.Fatal("cancellation hid an unresolved issue")
	}
}

func TestDispatchBatchWakeAndSiblingRevoke(t *testing.T) {
	ctx := t.Context()
	s, g, a := stageBatchFixture(t, 3)
	endBatch(t, s, a, true)
	j, k, h := batchClaim(t, s, "first"), batchClaim(t, s, "second"), batchClaim(t, s, "third")
	if err := s.FinishDispatch(ctx, j.Lease, deliveryEvidence(j, false), true); err != nil {
		t.Fatal(err)
	}
	m, err := s.ClaimMerge(ctx, "publisher", 60000)
	if err != nil {
		t.Fatal(err)
	}
	recSQL(t, s, `UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE grant_id=?`, k.Order.GrantID)
	g, err = s.Goal(ctx, g.ID)
	if err != nil || g.State != "ready" {
		t.Fatal("lost wake", g.State, err)
	}
	if err = s.CheckDispatch(ctx, h.Lease); err != nil {
		t.Fatal("revision change fenced healthy sibling", err)
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatch_merges WHERE merge_id=? AND state='verifying'`, m.ID) != 1 || count(t, s, `SELECT count(*) FROM bot_dispatch_outbox WHERE kind='cancel'`) != 1 {
		t.Fatal("withdrawal escaped slot")
	}
}

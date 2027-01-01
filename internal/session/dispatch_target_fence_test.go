package session

import (
	"errors"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func targetFenceJob(s *Store, home, harness string) dispatch.Job {
	now := time.Now().UnixMilli()
	spec := dispatch.Spec{GoalID: "goal", BindingID: "binding-" + home, Harness: harness, Activation: "ready_only", Objective: "task", FinalSHA256: sha("d"), Limits: dispatch.Limits{Requests: 1, WallMS: 60000, DeadlineMS: now + 60000}}
	if harness == dispatch.OMP {
		spec.Model, spec.Mode = "m", "default"
		spec.Limits.Requests = 0
		spec.Limits.ExternalFallback = true
	}
	o := dispatch.Order{Spec: spec, ID: "order", WorkspaceID: "work", Incarnation: s.DBIncarnation(), GrantID: "grant", GrantRevision: 1, EpisodeID: "episode"}
	o.Digest = dispatch.OrderDigest(o)
	return dispatch.Job{Lease: dispatch.Lease{Home: home, ID: "dispatch", Owner: "worker", Fence: 1, UntilMS: now + 30000}, State: "admitting", StartedMS: now, DeadlineMS: spec.Limits.DeadlineMS, Order: o}
}

func targetFenceRunning(t *testing.T, s *Store, j dispatch.Job) dispatch.Ticket {
	t.Helper()
	ctx := t.Context()
	ticket, fresh, err := s.PrepareDispatchTarget(ctx, j, j.Home, "checkout-"+j.Home)
	if err != nil || !fresh {
		t.Fatal(err, fresh)
	}
	for _, effect := range []string{"session", "checkout"} {
		for _, stage := range []string{"planned", "issuing", "confirmed"} {
			if err := s.DispatchEffect(ctx, ticket, effect, stage); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Create(ctx, Session{ID: j.Home, Goal: "dispatch", Status: "created", Executor: HarnessBinding{Harness: j.Order.Harness}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET current_run_id='run',run_epoch=1,status='running' WHERE id=?1; UPDATE dispatch_tickets SET state='running',run_id='run',run_epoch=1 WHERE home=?1`, j.Home, j.Home); err != nil {
		t.Fatal(err)
	}
	ticket, err = s.DispatchTicket(ctx, j)
	if err != nil || ticket.Target.RunID != "run" {
		t.Fatal(ticket, err)
	}
	return ticket
}

func targetFenceStop(t *testing.T, s *Store, ticket dispatch.Ticket, clean bool) dispatch.Evidence {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), `UPDATE sessions SET status='interrupted' WHERE id=?1; INSERT INTO session_run_outcomes(session_id,run_id,run_epoch,task_completed,verification_passed,delivery_succeeded,coverage,facts_json) VALUES(?1,'run',1,0,0,0,'','{"status":"interrupted"}')`, ticket.Target.SessionID, ticket.Target.SessionID); err != nil {
		t.Fatal(err)
	}
	e := dispatch.Evidence{ResultID: "result_run", DispatchID: ticket.ID, Harness: ticket.Harness, OrderDigest: ticket.Digest, Target: ticket.Target, State: "cancelled", Reason: "cancelled", UsageKnown: true, CleanupConfirmed: clean}
	e.Digest = dispatch.EvidenceDigest(e)
	if err := s.RecordDispatchResult(t.Context(), ticket, e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestDispatchTargetCancellationFence(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j := targetFenceJob(s, "native", dispatch.Native)
	ticket := targetFenceRunning(t, s, j)
	if _, err := s.CancelDispatchTarget(ctx, j); err != nil {
		t.Fatal(err)
	}
	other := targetFenceJob(s, "other", dispatch.OMP)
	if _, ok, err := s.PrepareDispatchTarget(ctx, other, "other", "another"); err == nil || ok {
		t.Fatal("cancelled but still running owner admitted OMP")
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at) VALUES('privacy','native',1,'removed','active','t','t')`); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE home='native' AND state='cancelled' AND executor_unconfirmed AND effect_unconfirmed AND checkout_id='checkout-native'`) != 1 {
		t.Fatal("privacy erased executor quarantine or ticket identity")
	}
	targetFenceStop(t, s, ticket, false)
	if count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE home='native' AND NOT executor_unconfirmed AND effect_unconfirmed`) != 1 {
		t.Fatal("stopped native executor should retain only its dirty checkout")
	}
	ext := targetFenceRunning(t, s, targetFenceJob(s, "external", dispatch.OMP))
	if _, err := s.db.ExecContext(ctx, `UPDATE dispatch_tickets SET executor_unconfirmed=1 WHERE home='native'`); err != nil {
		t.Fatal(err)
	}
	for _, effect := range []string{"acp_launch", "acp_session", "acp_prompt"} {
		if err := s.DispatchEffect(ctx, ext, effect, "prepared"); err != nil {
			t.Fatal(err)
		}
		if err := s.DispatchEffect(ctx, ext, effect, "issuing"); err == nil {
			t.Fatalf("%s issued despite unresolved executor", effect)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE dispatch_tickets SET executor_unconfirmed=0 WHERE home='native'`); err != nil {
		t.Fatal(err)
	}
	if err := s.DispatchEffect(ctx, ext, "acp_launch", "issuing"); err != nil {
		t.Fatal(err)
	}
	targetFenceStop(t, s, ext, false)
	if _, ok, err := s.PrepareDispatchTarget(ctx, targetFenceJob(s, "third", dispatch.Native), "third", "independent"); err == nil || ok {
		t.Fatal("unclean OMP permitted another execution")
	}
}

func TestDispatchTargetRecoverHolds(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var wrongDigest dispatch.Job
	for _, home := range []string{"clean", "wrong_digest", "wrong_order", "wrong_run", "issuing"} {
		j := targetFenceJob(s, home, dispatch.Native)
		if home == "wrong_digest" {
			wrongDigest = j
		}
		ticket := targetFenceRunning(t, s, j)
		ev := targetFenceStop(t, s, ticket, true)
		if err := s.AckDispatchResult(ctx, j, ev); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE dispatch_tickets SET executor_unconfirmed=1,effect_unconfirmed=1;
 UPDATE dispatch_results SET digest='bad' WHERE home='wrong_digest';
 UPDATE dispatch_tickets SET digest='bad' WHERE home='wrong_order';
 UPDATE sessions SET current_run_id='another' WHERE id='wrong_run';
 INSERT INTO dispatch_effects(home,dispatch_id,effect,stage,at_ms) VALUES('issuing','dispatch','candidate_pin','issuing',1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE home='clean' AND NOT executor_unconfirmed AND NOT effect_unconfirmed`) != 1 {
		t.Fatal("valid, acknowledged local evidence could not release historical hold without Home")
	}
	if count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE home<>'clean' AND effect_unconfirmed`) != 4 {
		t.Fatal("corrupt or incomplete evidence released a hold")
	}
	if _, err := s.DispatchResult(ctx, wrongDigest); !errors.Is(err, ErrBotConflict) {
		t.Fatal("accepted wrong digest", err)
	}
}

func TestDispatchHoldZeroStartAtomic(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j := targetFenceJob(s, "lost", dispatch.Native)
	tkt, _, err := s.PrepareDispatchTarget(ctx, j, "unborn", "isolated")
	if err != nil {
		t.Fatal(err)
	}
	ns, err := s.EnsureActiveHostNamespace(ctx, "alice", "work")
	if err != nil {
		t.Fatal(err)
	}
	rec := HostCommandReceipt{Namespace: ns.Namespace, PrincipalID: "alice", WorkspaceID: "work", CommandID: "resolve", Method: "worktrees.resolveDispatchHold", IntentDigest: "bound", ResultJSON: `{"proof":"exact"}`}
	if _, ok, err := s.ReserveHostReceipt(ctx, rec); err != nil || !ok {
		t.Fatal(ok, err)
	}
	rec.Phase, rec.Outcome = HostReceiptSettled, "succeeded"
	list, err := s.DispatchHolds(ctx, "work", 0, 20)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	a := list[0]
	if err = s.ResolveDispatchHold(ctx, a, rec); err == nil {
		t.Fatal("live lease cleared")
	}
	if _, err = s.db.Exec(`UPDATE dispatch_tickets SET until_ms=1`); err != nil {
		t.Fatal(err)
	}
	list, err = s.DispatchHolds(ctx, "work", 0, 20)
	if err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	a = list[0]
	bad := a
	bad.Digest = sha("e")
	if err = s.ResolveDispatchHold(ctx, bad, rec); err == nil {
		t.Fatal("wrong proof")
	}
	if _, err = s.db.Exec(`CREATE TRIGGER fail_hold BEFORE UPDATE OF phase ON host_command_receipts BEGIN SELECT RAISE(ABORT,'fault'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.ResolveDispatchHold(ctx, a, rec); err == nil || count(t, s, `SELECT count(*) FROM dispatch_results`) != 0 {
		t.Fatal("partially committed receipt", err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER fail_hold`); err != nil {
		t.Fatal(err)
	}
	if err = s.ResolveDispatchHold(ctx, a, rec); err != nil {
		t.Fatal(err)
	}
	if err = s.DispatchEffect(ctx, tkt, "session", "planned"); err == nil {
		t.Fatal("delayed launch")
	}
	e, err := s.DispatchResult(ctx, j)
	if err != nil || e.Digest != cancelDispatchEvidence(tkt).Digest {
		t.Fatal("no zero execution evidence", e.ResultID, err)
	}
	if err = s.ResolveDispatchHold(ctx, a, rec); err == nil || count(t, s, `SELECT count(*) FROM dispatch_results`) != 1 {
		t.Fatal("lost fence")
	}
	if n, err := s.GetHostReceipt(ctx, ns.Namespace, rec.CommandID, "alice", "work"); err != nil || n.Phase != HostReceiptSettled {
		t.Fatal(n.Phase, err)
	}
}

func TestDispatchBatchTargetScope(t *testing.T) {
	ctx := t.Context()
	s := provStore(t)
	prepare := func(home, path string) error {
		j := targetFenceJob(s, home, dispatch.Native)
		j.Order.Paths = []string{path}
		j.Order.Digest = dispatch.OrderDigest(j.Order)
		_, _, err := s.PrepareDispatchTarget(ctx, j, home, "checkout-"+home)
		return err
	}
	if err := prepare("first", "src/pkg"); err != nil {
		t.Fatal(err)
	}
	if err := prepare("peer", "src/pkg2"); err != nil {
		t.Fatal("segment prefix treated as subtree", err)
	}
	for h, p := range map[string]string{"child": "src/pkg/a", "parent": "src", "same": "src/pkg"} {
		if err := prepare(h, p); !errors.Is(err, ErrFenced) {
			t.Fatal("concurrent write admitted", p, err)
		}
	}
	recSQL(t, s, `INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at) VALUES('session','first',1,'removed','active','t','t')`)
	if count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE home='first' AND write_paths IS NOT NULL`) != 0 {
		t.Fatal("private paths retained")
	}
	if err := prepare("third", "lib"); !errors.Is(err, ErrFenced) {
		t.Fatal("unknown live scope treated as empty", err)
	}
}

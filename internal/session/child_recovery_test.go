package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func recSQL(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}
func recoveryStart(t *testing.T, s *Store, id, parent, run string, limit int, input bool) RunOwner {
	t.Helper()
	ctx := context.Background()
	a, err := s.AdmitLaunch(ctx, id, run, CognitionInherit, nil, parent)
	if err != nil {
		t.Fatal(err)
	}
	rs := RunStart{RunID: run, Admission: &a, RetryLimit: &limit}
	if input {
		rs.Input = &protocol.Message{Role: "user", Content: "new turn"}
	}
	row, _, err := s.BeginRun(ctx, id, rs)
	if err != nil {
		t.Fatal(err)
	}
	return RunOwner{id, run, row.RunEpoch}
}
func recoverySubject(t *testing.T, s *Store, id, parent string, b config.Budget, until *time.Time) {
	t.Helper()
	c := ChildLaunchContract{Version: 1, ChildID: id, ParentID: parent, Kind: "subagent", Agent: "explore", Model: "test/b0", RoleDigest: reconcileDigest, RouteDigest: reconcileDigest, Policy: "read-only", Tools: []string{"read_file"}, NoDelegation: true, NoMCP: true, AutoCeiling: "high", Budget: b, Deadline: until, Workspace: LaunchBinding{Kind: "local", Path: t.TempDir()}}
	m := fmt.Sprintf(`{"subagent":{"parentSessionId":%q,"mode":"read-only"}}`, parent)
	err := s.CreateChildWithMessage(context.Background(), Session{ID: id, Goal: "initial goal", Status: "created", Metadata: []byte(m)}, protocol.Message{Role: "user", Content: "initial goal"}, Relation{ParentSessionID: parent, ChildSessionID: id, Kind: "subagent", Launch: &c})
	if err != nil {
		t.Fatal(err)
	}
}
func recoveryTree(t *testing.T, b config.Budget, until *time.Time) (*Store, ChildRecoveryCommand) {
	t.Helper()
	s := provStore(t)
	gapSession(t, s, "root", "created", "")
	recoveryStart(t, s, "root", "", "prun", 6, false)
	recoverySubject(t, s, "child", "root", b, until)
	recoveryStart(t, s, "child", "root", "old", 6, false)
	recSQL(t, s, `UPDATE sessions SET status='completed' WHERE id='root'`)
	_, err := s.ReconcileNativeChild(context.Background(), "root", "child")
	if err != nil {
		t.Fatal(err)
	}
	return s, ChildRecoveryCommand{CommandID: "cmd1", ParentID: "root", ChildID: "child", RunID: "old", Epoch: 1, Action: ChildResume}
}
func recoveryBegin(t *testing.T, s *Store, c ChildRecoveryCommand, run string) (Session, error) {
	t.Helper()
	ctx := WithHostRecovery(context.Background(), c)
	a, _, err := s.AdmitChildRecovery(ctx, c, run)
	if err != nil {
		return Session{}, err
	}
	row, _, err := s.BeginRun(ctx, c.ChildID, RunStart{RunID: run, Admission: &a, Recovery: &c})
	return row, err
}

func TestChildRecoveryAtomicFaultBudgetAndReopen(t *testing.T) {
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{}, nil)
	before := transcriptRows(t, s, c.ChildID)
	recSQL(t, s, `CREATE TRIGGER fail_epoch BEFORE UPDATE OF run_epoch ON sessions WHEN new.id='child' BEGIN SELECT RAISE(ABORT,'inject recovery failure'); END`)
	if _, err := recoveryBegin(t, s, c, "new"); err == nil || !strings.Contains(err.Error(), "inject recovery failure") {
		t.Fatalf("injection: %v", err)
	}
	if _, ok, err := s.ChildCommandResult(ctx, c); err != nil || ok || transcriptRows(t, s, c.ChildID) != before {
		t.Fatalf("partial recovery: ok=%v err=%v", ok, err)
	}
	recSQL(t, s, `DROP TRIGGER fail_epoch`)
	var first ChildRecoveryCommand
	for n := 1; n <= 5; n++ {
		newRun := fmt.Sprintf("new%d", n)
		c.CommandID = fmt.Sprintf("cmd%d", n)
		row, err := recoveryBegin(t, s, c, newRun)
		if err != nil || row.RunEpoch != c.Epoch+1 || row.CurrentRunID != newRun {
			t.Fatalf("recovery %d: %+v %v", n, row, err)
		}
		if n == 1 {
			first = c
		}
		if _, err := s.ReconcileNativeChild(ctx, c.ParentID, c.ChildID); err != nil {
			t.Fatal(err)
		}
		c.RunID, c.Epoch = newRun, row.RunEpoch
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
	c.CommandID = "six"
	if _, err := recoveryBegin(t, s, c, "new6"); !errors.Is(err, ErrRecoveryLimit) {
		t.Fatalf("sixth fault: %v", err)
	}
	r, ok, err := s.ChildCommandResult(ctx, first)
	if err != nil || !ok || r.RunID != "new1" || !r.FaultDebit || r.Epoch != 2 {
		t.Fatalf("lost receipt %+v %v", r, err)
	}
	if n := transcriptRows(t, s, c.ChildID); n != before+5 {
		t.Fatalf("appended %d continuation rows", n-before)
	}
}
func TestChildRecoveryAncestorAndGenerationRaces(t *testing.T) {
	ctx := context.Background()
	for _, mutation := range []string{"revoked", "source_fence", "deleted", "orphaned", "closed", "epoch", "unsettled_job", "cancelled"} {
		t.Run(mutation, func(t *testing.T) {
			s, c := recoveryTree(t, config.Budget{}, nil)
			recoverySubject(t, s, "leaf", c.ChildID, config.Budget{}, nil)
			recoveryStart(t, s, "leaf", c.ChildID, "leaf1", 6, false)
			if _, err := s.ReconcileNativeChild(ctx, c.ChildID, "leaf"); err != nil {
				t.Fatal(err)
			}
			c.ParentID, c.ChildID, c.RunID = "child", "leaf", "leaf1"
			a, _, err := s.AdmitChildRecovery(ctx, c, "leaf2")
			if err != nil {
				t.Fatal(err)
			}
			peer, err := Open(filepath.Dir(s.Path()))
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			commitCtx := ctx
			switch mutation {
			case "revoked":
				_, err = peer.RevokeSession(ctx, "root", "race")
			case "source_fence":
				addFence(t, peer, "source", SourceScopeRef(SourceSession, "root"))
			case "deleted":
				err = peer.Delete(ctx, "root")
			case "orphaned":
				recSQL(t, peer, `DELETE FROM session_relations WHERE child_session_id='child'`)
			case "closed":
				recSQL(t, peer, `UPDATE sessions SET status='closed' WHERE id='root'`)
			case "epoch":
				recSQL(t, peer, `UPDATE sessions SET run_epoch=run_epoch+1 WHERE id='leaf'`)
			case "unsettled_job":
				err = peer.InsertJob(ctx, Job{ID: "peer-job", SessionID: "leaf", RunID: "leaf1", Source: JobSourceAgent, State: JobQueued, Command: "test", Workspace: t.TempDir(), RunnerID: "other", RunnerPID: 1, CreatedAt: time.Now().UTC()}, 0, 0)
			case "cancelled":
				var cancel context.CancelFunc
				commitCtx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = s.BeginRun(commitCtx, "leaf", RunStart{RunID: "leaf2", Admission: &a, Recovery: &c})
			if err == nil {
				t.Fatalf("committed after %s", mutation)
			}
			if retryInt(t, s, `SELECT count(*) FROM child_recovery_commands`) != 0 || retryInt(t, s, `SELECT count(*) FROM session_checkpoints WHERE session_id='leaf' AND reason='agent.start'`) != 1 {
				t.Fatal("refused run left a command or start")
			}
		})
	}
}
func TestChildRecoveryRootAllowanceRacesAndNewTurn(t *testing.T) {
	ctx := context.Background()
	s := provStore(t)
	gapSession(t, s, "root", "created", "")
	ro := recoveryStart(t, s, "root", "", "r1", 1, false)
	recoverySubject(t, s, "child", "root", config.Budget{}, nil)
	co := recoveryStart(t, s, "child", "root", "c1", 6, false)
	peer, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for _, o := range []RunOwner{ro, co} {
		a := mainAdmission(o.SessionID, "req-"+o.RunID)
		a.RunID = o.RunID
		admit(t, s, a)
	}
	gate := make(chan struct{})
	done := make(chan error, 2)
	for i, o := range []RunOwner{ro, co} {
		st := []*Store{s, peer}[i]
		go func() { <-gate; done <- st.ChargeRecovery(ctx, o, "req-"+o.RunID) }()
	}
	close(gate)
	var wins, losses int
	for range 2 {
		err := <-done
		if err == nil {
			wins++
		} else if errors.Is(err, ErrRecoveryLimit) {
			losses++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || losses != 1 || retryInt(t, s, `SELECT count(*) FROM request_envelopes WHERE recovery_charged=1`) != 1 {
		t.Fatal("two independent recovery allowances")
	}
	recSQL(t, s, `UPDATE sessions SET status='completed' WHERE id='root'`)
	next := recoveryStart(t, s, "root", "", "r2", 1, true)
	for i, o := range []RunOwner{co, next} {
		a := mainAdmission(o.SessionID, fmt.Sprintf("later%d", i))
		a.RunID = o.RunID
		admit(t, s, a)
		err := s.ChargeRecovery(ctx, o, a.RequestID)
		if i == 0 && !errors.Is(err, ErrRecoveryLimit) || i == 1 && err != nil {
			t.Fatalf("generation %v: %v", o, err)
		}
	}
}
func TestChildRecoveryResourceDeadlineAndTerminal(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		kind, status     string
		allowed, charged bool
	}{{"cancelled", "interrupted", true, false}, {"max_steps", "interrupted", true, false}, {"provider:availability", "interrupted", true, true}, {"deadline", "interrupted", false, false}, {"storage", "failed", false, false}, {"cancelled", "completed", false, false}, {"cancelled", "closed", false, false}, {"workflow_gate", "waiting_gate", false, false}} {
		t.Run(tc.status+"-"+tc.kind, func(t *testing.T) {
			s, c := recoveryTree(t, config.Budget{}, nil)
			recSQL(t, s, `UPDATE sessions SET status=?,error_json=json_object('kind',?,'endCause','user_stopped') WHERE id='child'`, tc.status, tc.kind)
			_, err := recoveryBegin(t, s, c, "new")
			if (err == nil) != tc.allowed {
				t.Fatalf("result %v", err)
			}
			if tc.allowed {
				r, _, err := s.ChildCommandResult(ctx, c)
				if err != nil || r.FaultDebit != tc.charged {
					t.Fatalf("cause accounting %+v %v", r, err)
				}
			}
		})
	}
	t.Run("expired", func(t *testing.T) {
		at := time.Unix(100, 0).UTC()
		s, c := recoveryTree(t, config.Budget{}, &at)
		if _, err := recoveryBegin(t, s, c, "new"); !errors.Is(err, ErrChildLaunchContract) {
			t.Fatalf("expired: %v", err)
		}
	})
	t.Run("uncertain_cost", func(t *testing.T) {
		s, c := recoveryTree(t, config.Budget{CostLimitUSD: 1}, nil)
		a := mainAdmission(c.ChildID, "unknown")
		a.RunID = c.RunID
		admit(t, s, a)
		if _, err := s.ReconcileNativeChild(ctx, c.ParentID, c.ChildID); err != nil {
			t.Fatal(err)
		}
		if _, err := recoveryBegin(t, s, c, "new"); !errors.Is(err, ErrRecoveryLimit) {
			t.Fatalf("unpriced exposure: %v", err)
		}
	})
	t.Run("spent", func(t *testing.T) {
		s, c := recoveryTree(t, config.Budget{MaxModelRequests: 4, MaxToolCalls: 3, TokenBudget: 100, CostLimitUSD: 2}, nil)
		if err := s.RecordChildSpend(ctx, RunOwner{c.ChildID, c.RunID, c.Epoch}, ChildSpend{Requests: 2, Tools: 1, Tokens: 70, Cost: 0.75}); err != nil {
			t.Fatal(err)
		}
		_, b, err := s.AdmitChildRecovery(ctx, c, "new")
		if err != nil || b.MaxModelRequests != 2 || b.MaxToolCalls != 2 || b.TokenBudget != 30 || b.CostLimitUSD != 1.25 {
			t.Fatalf("remaining %+v %v", b, err)
		}
	})
}

func TestChildRecoveryReservationRequiresOriginalCommand(t *testing.T) {
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{}, nil)
	recSQL(t, s, `UPDATE sessions SET status='completed' WHERE id='child'`)
	c.Action = ChildReexplore
	launch, err := s.ChildLaunch(ctx, c.ChildID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveChildSuccessor(ctx, c, "replacement", launch.Workspace, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitLaunch(ctx, "replacement", "next", CognitionInherit, nil, c.ParentID); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("unbound replacement acquired a first-launch claim: %v", err)
	}
	a, err := s.AdmitSuccessorLaunch(ctx, "replacement", "next", CognitionInherit, c)
	if err != nil {
		t.Fatal(err)
	}
	start := RunStart{RunID: "next", Admission: &a}
	if _, _, err := s.BeginRun(ctx, "replacement", start); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("replacement started without its recovery command: %v", err)
	}
	start.Recovery = &c
	r, _, err := s.BeginRun(ctx, "replacement", start)
	if err != nil || r.RunEpoch != 1 {
		t.Fatalf("reserved Start: epoch=%d, %v", r.RunEpoch, err)
	}
}

func TestChildRecoveryReviewIsNotAReplayGrant(t *testing.T) {
	s, id := inspectorFixture(t)
	ctx := context.Background()
	c := ChildRecoveryCommand{CommandID: "go", ParentID: "p", ChildID: id, RunID: "run1", Epoch: 1, Action: ChildResume}
	if _, _, _, err := checkRecovery(ctx, s.db, c); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("unknown effect: %v", err)
	}
	for _, id := range []string{"pending-write", "witnessed-write"} {
		var n int
		cmd := ChildInspectionCommand{CommandID: "i-" + id, RunID: "run1", RunEpoch: 1, ExecutionID: id}
		r, err := s.InspectChild(ctx, "p", c.ChildID, cmd, fixedObserver(&n))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReviewChildInspection(ctx, "p", c.ChildID, ChildInspectionReview{CommandID: "ack-" + id, RunID: "run1", RunEpoch: 1, InspectionID: r.CommandID, Disposition: InspectDisposeAck}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := checkRecovery(ctx, s.db, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewChildInspection(ctx, "p", id, ChildInspectionReview{CommandID: "repair", RunID: "run1", RunEpoch: 1, InspectionID: "i-witnessed-write", Disposition: InspectDisposeRepair}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := checkRecovery(ctx, s.db, c); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("stale ack admitted: %v", err)
	}
	if n := retryInt(t, s, `SELECT count(*) FROM derived_origins WHERE outcome='outcome_unknown'`); n != 2 {
		t.Fatalf("reclassified %d historical effects", 2-n)
	}
}

func TestRecoveryPlanWorktreeDigestBelongsToTheCurrentRun(t *testing.T) {
	s, c := recoveryTree(t, config.Budget{}, nil)
	digest := "sha256:" + strings.Repeat("a", 64)
	planned := func() string {
		t.Helper()
		plan, err := s.NativeChildRecoveryPlan(context.Background(), c.ParentID, "")
		if err != nil || len(plan) != 1 || plan[0].Subject == nil {
			t.Fatalf("plan: %+v %v", plan, err)
		}
		return plan[0].WorktreeDigest
	}
	if got := planned(); got != "" {
		t.Fatalf("a child without a worktree has digest %q", got)
	}
	for _, tc := range []struct {
		name, run, digest string
		epoch             int64
		want              string
	}{
		{"current", c.RunID, digest, c.Epoch, digest},
		{"earlier run", "before", digest, c.Epoch, ""},
		{"earlier epoch", c.RunID, digest, c.Epoch - 1, ""},
		{"malformed", c.RunID, "/private/path", c.Epoch, ""},
	} {
		recSQL(t, s, fmt.Sprintf(`UPDATE sessions SET metadata_json=json_set(metadata_json,'$.subagent.worktreeWitness',json_object('runId','%s','epoch',%d,'digest','%s')) WHERE id='child'`, tc.run, tc.epoch, tc.digest))
		if got := planned(); got != tc.want {
			t.Errorf("%s sample: digest %q, want %q", tc.name, got, tc.want)
		}
	}
}

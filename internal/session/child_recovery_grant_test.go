package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestChildRecoveryStopRequiresHostOrigin(t *testing.T) {
	for _, cause := range []string{"user_stopped", "host_cancelled", ""} {
		t.Run("stop_"+cause, func(t *testing.T) {
			s, c := recoveryTree(t, config.Budget{}, nil)
			recSQL(t, s, `UPDATE sessions SET error_json=json_object('kind','cancelled','endCause',?) WHERE id=?`, cause, c.ChildID)
			_, _, err := s.AdmitChildRecovery(context.Background(), c, "model-run")
			if !errors.Is(err, ErrRunAdmission) {
				t.Fatalf("non-Host Resume of sticky stop: got %v, want ErrRunAdmission", err)
			}
			other := c
			other.CommandID = "different"
			if _, _, err := s.AdmitChildRecovery(WithHostRecovery(context.Background(), other), c, "wrong-host-command"); !errors.Is(err, ErrRunAdmission) {
				t.Fatalf("inherited unrelated Host authority: %v", err)
			}
			if _, err := recoveryBegin(t, s, c, "reopened"); err != nil {
				t.Fatalf("explicit Host continuation of interrupted stop: %v", err)
			}
		})
	}
}

func exhaustFaults(t *testing.T, s *Store, c ChildRecoveryCommand) ChildRecoveryCommand {
	t.Helper()
	ctx := context.Background()
	for i := range DefaultChildFaultRecoveries {
		c.CommandID = fmt.Sprintf("ordinary-%d", i)
		r, err := recoveryBegin(t, s, c, fmt.Sprintf("run-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReconcileNativeChild(ctx, c.ParentID, c.ChildID); err != nil {
			t.Fatal(err)
		}
		c.RunID, c.Epoch = r.CurrentRunID, r.RunEpoch
	}
	c.CommandID = "extra"
	return c
}

func TestChildRecoveryGrantRollbackAndCompetingOwners(t *testing.T) {
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{}, nil)
	if err := s.AuthorizeChildRecovery(WithHostRecovery(ctx, c), c, ""); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("stockpiled early grant: %v", err)
	}
	c = exhaustFaults(t, s, c)
	peer, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	competitor := c
	competitor.CommandID = "alternate"
	gate := make(chan struct{})
	type decision struct {
		cmd ChildRecoveryCommand
		err error
	}
	results := make(chan decision, 2)
	for i, cmd := range []ChildRecoveryCommand{c, competitor} {
		st := []*Store{s, peer}[i]
		go func() { <-gate; results <- decision{cmd, st.AuthorizeChildRecovery(WithHostRecovery(ctx, cmd), cmd, "")} }()
	}
	close(gate)
	var approved, denied int
	for range 2 {
		r := <-results
		switch {
		case r.err == nil:
			approved++
			c = r.cmd
		case errors.Is(r.err, ErrRunAdmission):
			denied++
		default:
			t.Fatal(r.err)
		}
	}
	if approved != 1 || denied != 1 {
		t.Fatalf("decisions %d approved, %d denied", approved, denied)
	}
	host := WithHostRecovery(ctx, c)
	if err := peer.AuthorizeChildRecovery(host, c, ""); err != nil {
		t.Fatal(err)
	}
	// Grant and debit survive ordinary checkpoint pruning, not just process memory.
	if _, err := s.AppendCheckpoint(ctx, c.ChildID, "prune-me", map[string]int{"sample": 1}); err != nil {
		t.Fatal(err)
	}
	recSQL(t, s, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<201) INSERT INTO session_checkpoints(session_id,seq,at,reason,json) SELECT ?,i+(SELECT max(seq) FROM session_checkpoints WHERE session_id=?),'t','sample','{}' FROM n`, c.ChildID, c.ChildID)
	if _, err := s.AppendCheckpoint(ctx, c.ChildID, "sample", nil); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM session_checkpoints WHERE reason='prune-me'`) != 0 {
		t.Fatal("fixture checkpoint survived pruning")
	}
	a, _, err := s.AdmitChildRecovery(host, c, "sixth")
	if err != nil {
		t.Fatal(err)
	}
	start := RunStart{RunID: "sixth", Admission: &a, Recovery: &c}
	if _, _, err := peer.BeginRun(ctx, c.ChildID, start); !errors.Is(err, ErrRecoveryLimit) {
		t.Fatalf("unmarked caller spent Host grant: %v", err)
	}
	recSQL(t, peer, `CREATE TRIGGER block_epoch BEFORE UPDATE OF run_epoch ON sessions WHEN NEW.id='child' BEGIN SELECT RAISE(ABORT,'injected epoch fault'); END`)
	if _, _, err := s.BeginRun(host, c.ChildID, start); err == nil || !strings.Contains(err.Error(), "injected epoch fault") {
		t.Fatalf("rollback injection: %v", err)
	}
	if r, found, err := peer.ChildCommandResult(ctx, c); err != nil || found {
		t.Fatalf("rolled back receipt %+v %t %v", r, found, err)
	}
	recSQL(t, peer, `DROP TRIGGER block_epoch`)
	commits := make(chan error, 2)
	gate = make(chan struct{})
	for _, st := range []*Store{s, peer} {
		go func() { <-gate; _, _, err := st.BeginRun(host, c.ChildID, start); commits <- err }()
	}
	close(gate)
	var wins, stale int
	for range 2 {
		err := <-commits
		if err == nil {
			wins++
		} else if errors.Is(err, ErrRunSuperseded) {
			stale++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || stale != 1 {
		t.Fatalf("grant spent by %d owners; %d fenced", wins, stale)
	}
	r, ok, err := s.ChildCommandResult(ctx, c)
	if err != nil || !ok || r.Epoch != c.Epoch+1 || !r.FaultDebit {
		t.Fatalf("missing spent receipt %+v, %v", r, err)
	}
	if _, err := peer.ReconcileNativeChild(ctx, c.ParentID, c.ChildID); err != nil {
		t.Fatal(err)
	}
	next := c
	next.CommandID, next.RunID, next.Epoch = "seventh", r.RunID, r.Epoch
	if _, err := recoveryBegin(t, peer, next, "ungranted"); !errors.Is(err, ErrRecoveryLimit) {
		t.Fatalf("sixth grant leaked into next epoch: %v", err)
	}
	if err := s.AuthorizeChildRecovery(WithHostRecovery(ctx, next), next, ""); err != nil {
		t.Fatalf("distinct Host decision in next epoch: %v", err)
	}
	abort := next
	abort.CommandID, abort.Action = "abandon", ChildAbandon
	if err := peer.AbandonChild(ctx, abort); err != nil {
		t.Fatal(err)
	}
	if _, err := recoveryBegin(t, s, next, "resurrected"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("pending grant resurrected abandoned child: %v", err)
	}
	if err := s.Delete(ctx, c.ChildID); err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizeChildRecovery(WithHostRecovery(ctx, next), next, ""); err == nil {
		t.Fatal("authorized deleted subject")
	}
	if count(t, s, `SELECT count(*) FROM child_recovery_grants`) != 0 {
		t.Fatal("grant survived subject deletion")
	}
}

func TestChildRecoveryGrantDoesNotWidenLimits(t *testing.T) {
	for _, stop := range []string{"resource_budget", "revoked", "wrong_run", "wrong_parent", "wrong_epoch", "untrusted"} {
		t.Run(stop, func(t *testing.T) {
			ctx := context.Background()
			s, c := recoveryTree(t, config.Budget{MaxModelRequests: 1}, nil)
			c = exhaustFaults(t, s, c)
			if err := s.AuthorizeChildRecovery(WithHostRecovery(ctx, c), c, ""); err != nil {
				t.Fatal(err)
			}
			switch stop {
			case "resource_budget":
				if err := s.RecordChildSpend(ctx, RunOwner{c.ChildID, c.RunID, c.Epoch}, ChildSpend{Requests: 1}); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				_, err := s.RevokeSession(ctx, c.ParentID, "test")
				if err != nil {
					t.Fatal(err)
				}
			case "wrong_run":
				c.RunID = "another-run"
			case "wrong_parent":
				c.ParentID = "different"
			case "wrong_epoch":
				c.Epoch++
			case "untrusted":
				if _, _, err := s.AdmitChildRecovery(ctx, c, "transfer"); !errors.Is(err, ErrRecoveryLimit) {
					t.Fatalf("untrusted spent granted command: %v", err)
				}
				return
			}
			if _, err := recoveryBegin(t, s, c, "transfer"); err == nil {
				t.Fatalf("grant bypassed %s", stop)
			}
			if count(t, s, `SELECT count(*) FROM child_recovery_commands WHERE fault_debit=1`) != DefaultChildFaultRecoveries {
				t.Fatal("denial charged another fault")
			}
		})
	}
}

//go:build darwin || linux

package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/protocol"
)

type candidateRun struct {
	t             *testing.T
	e             *Engine
	sup           *RunSupervisor
	job           dispatch.Job
	hooks         dispatch.Hooks
	db            *sql.DB
	starts, calls int
}

func (r *candidateRun) git(args ...string) string {
	r.t.Helper()
	cmd := exec.CommandContext(r.t.Context(), "git", args...)
	cmd.Dir = r.e.workspace
	b, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatal(args, err, string(b))
	}
	return strings.TrimSpace(string(b))
}
func (r *candidateRun) exec(stmt string) {
	r.t.Helper()
	if _, err := r.db.Exec(stmt); err != nil {
		r.t.Fatal(err)
	}
}
func newCandidateRun(t *testing.T, guard, accept string, allow bool, wall, deadline time.Duration) *candidateRun {
	t.Helper()
	ctx := t.Context()
	e, root := trustedProject(t, `{}`, false)
	r := &candidateRun{t: t, e: e, sup: newRunSupervisor(e)}
	t.Cleanup(func() { r.sup.Close() })
	base := r.git("rev-parse", "HEAD")
	branch := r.git("symbolic-ref", "HEAD")
	checks := fmt.Sprintf(`{"guard":{"kind":"test","command":%q},"accept":{"kind":"test","command":%q}}`, guard, strings.ReplaceAll(accept, "BASE_OID", base))
	setProjectChecks(t, root, checks)
	st, err := e.ApproveChecks(ctx, ApproveChecksRequest{SetDigest: approvalState(t, e).SetDigest, ApprovedBy: ApprovedByUser, Actor: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	c := &dispatch.Candidate{Mode: "checks", BaseOID: base, TargetBranch: branch, AllowPrePassingAcceptance: allow}
	for _, check := range st.Checks {
		pin := dispatch.PinnedCheck{ID: check.Spec.ID, SpecDigest: check.SpecDigest, ApprovalEpoch: st.Epoch}
		c.AllowedChecks = append(c.AllowedChecks, pin)
		if pin.ID == "guard" {
			c.GuardChecks = []dispatch.PinnedCheck{pin}
		} else {
			c.AcceptanceChecks = []dispatch.PinnedCheck{pin}
		}
	}
	e.providerFactory = func(config.ResolvedModel) (protocol.Provider, error) {
		return &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			r.calls++
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "completed"}, FinishReason: "stop"}, nil
		}}, nil
	}
	r.db, err = sql.Open("sqlite3", e.store.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.db.Close() })
	p, err := e.ResolveCandidate(ctx, dispatch.Spec{SpecVersion: 2, GoalID: "goal", BindingID: "binding", Harness: dispatch.Native, Activation: "ready_only", Objective: "report", Candidate: c, Limits: dispatch.Limits{Requests: 2, WallMS: wall.Milliseconds(), VerifyMS: 60000, DeadlineMS: time.Now().Add(deadline).UnixMilli()}})
	if err != nil {
		t.Fatal("resolve:", err)
	}
	a, err := e.DispatchAssessment(ctx, p)
	if err != nil || !a.Admissible {
		t.Fatal("assessment:", a, err)
	}
	o := dispatch.Order{Spec: p, ID: "order", Revision: 1, ConfigDigest: a.ConfigDigest, WorkspaceID: WorkspaceIDForCanonical(e.state.Workspace), Incarnation: e.state.DBIncarnation, BotID: "bot", GrantID: "grant", GrantRevision: 1, AuthorityRevision: 1, ScopeGeneration: 1, Issuer: "owner", EpisodeID: "episode"}
	o.Digest = dispatch.OrderDigest(o)
	r.job = dispatch.Job{Lease: dispatch.Lease{ID: "dispatch", Home: "home", Owner: "owner", Fence: 1, UntilMS: p.Limits.DeadlineMS}, State: "admitting", StartedMS: time.Now().UnixMilli(), DeadlineMS: p.Limits.DeadlineMS, Order: o}
	r.hooks = dispatch.Hooks{Guard: func(ctx context.Context, fn func() error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fn()
	}, Started: func(context.Context, dispatch.RunRef) error { r.starts++; return nil }}
	return r
}
func TestSealCandidateCrashAfterRefBeforeTicket(t *testing.T) {
	for _, window := range []string{"missing", "same", "guard_only", "foreign", "symbolic", "revoked", "expired", "incomplete", "denied", "reclaimed"} {
		t.Run(window, func(t *testing.T) {
			r := newCandidateRun(t, "true", "true", true, 15*time.Second, time.Minute)
			ctx := t.Context()
			if window == "guard_only" {
				r.job.Order.Candidate.AcceptanceChecks = nil
				r.job.Order.Digest = dispatch.OrderDigest(r.job.Order)
			}
			ref := "refs/lcx/dispatch/" + r.job.ID
			// IssueCandidate commits. A real Git lock prevents publication in the
			// pre-ref window; aborting result insertion rolls back pinned AND settled.
			missing := window == "missing" || window == "revoked" || window == "expired" || window == "incomplete" || window == "denied" || window == "reclaimed"
			lock := filepath.Join(r.e.workspace, ".git", ref+".lock")
			if missing {
				if err := os.MkdirAll(filepath.Dir(lock), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(lock, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			r.exec(`CREATE TRIGGER interrupt_result BEFORE INSERT ON dispatch_results BEGIN SELECT RAISE(ABORT,'crash before commit'); END`)
			if _, err := r.sup.ExecuteDispatch(ctx, r.job, r.hooks); err == nil {
				t.Fatal("result committed across injected crash")
			}
			r.exec(`DROP TRIGGER interrupt_result`)
			if missing {
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
			}
			var created int64
			var oid string
			if err := r.db.QueryRow(`SELECT created_ms,candidate_oid FROM dispatch_tickets WHERE state='running' AND seal_state='verified' AND EXISTS(SELECT 1 FROM dispatch_effects WHERE effect='candidate_pin' AND stage='issuing') AND NOT EXISTS(SELECT 1 FROM dispatch_results) AND NOT EXISTS(SELECT 1 FROM dispatch_effects WHERE effect='candidate_pin' AND stage='confirmed')`).Scan(&created, &oid); err != nil {
				t.Fatalf("issuing checkpoint: %v starts=%d calls=%d", err, r.starts, r.calls)
			}
			if !missing && r.git("rev-parse", ref) != oid {
				t.Fatal("expected exact pin before result")
			}
			if missing && r.git("for-each-ref", ref) != "" {
				t.Fatal("pre-ref interruption did not prevent publication")
			}
			// Fast hosts can finish before the next whole Git timestamp.
			if wait := time.Until(time.Unix(created/1000+1, 0)); wait > 0 {
				<-time.After(wait)
			}
			if r.git("show", "-s", "--format=%ct", oid) != fmt.Sprint(created/1000) || time.Now().Unix() <= created/1000 {
				t.Fatalf("expected cross-second recovery for %d", created)
			}
			want, seal := "succeeded", "pinned"
			reason := ""
			switch window {
			case "foreign":
				r.git("update-ref", ref, r.job.Order.Candidate.BaseOID, oid)
				want, seal, reason = "blocked", "outcome_unknown", "outcome_unknown"
			case "symbolic":
				// Even a symbolic ref resolving to *the same C* is not a direct pin.
				r.git("update-ref", "refs/lcx/other/alias", oid, "")
				r.git("symbolic-ref", ref, "refs/lcx/other/alias")
				want, seal, reason = "blocked", "outcome_unknown", "outcome_unknown"
			case "revoked":
				if err := r.sup.CancelDispatch(ctx, r.job); err != nil {
					t.Fatal(err)
				}
				want, seal = "blocked", "blocked"
			case "denied":
				r.hooks.Guard = func(context.Context, func() error) error { return context.Canceled }
				want, seal = "blocked", "blocked"
			case "reclaimed":
				r.exec(`UPDATE dispatch_tickets SET until_ms=1`)
			case "expired":
				r.exec(`UPDATE dispatch_tickets SET deadline_ms=1`)
				want, seal = "blocked", "blocked"
			case "incomplete":
				r.exec(`UPDATE session_run_outcomes SET task_completed=0`)
				want, seal = "blocked", "blocked"
			}
			var ev dispatch.Evidence
			var err error
			if window == "missing" {
				ev, err = r.sup.ExecuteDispatch(ctx, r.job, r.hooks)
			} else {
				j := r.job
				if window == "reclaimed" {
					j.State, j.Owner, j.Fence = "reconciling", "new-owner", 2
				}
				ev, err = r.sup.ReconcileDispatch(ctx, j, r.hooks.Guard)
			}
			if err != nil || ev.State != want || reason != "" && ev.Reason != reason || !ev.UsageKnown || ev.Requests != 1 || ev.Tools != 0 || !ev.CleanupConfirmed || ev.Verified != (want == "succeeded") {
				t.Fatalf("recovery: %s/%s known=%v requests=%d err=%v", ev.State, ev.Reason, ev.UsageKnown, ev.Requests, err)
			}
			if window == "guard_only" && (ev.Certificate == nil || ev.AcceptanceCertificate != nil) {
				t.Fatal("recovery fabricated business evidence")
			}
			var saved, gotSeal, digest string
			var confirmed, wantConfirmed int
			if want == "succeeded" {
				wantConfirmed = 1
			}
			if err = r.db.QueryRow(`SELECT candidate_oid,seal_state,r.digest,(SELECT count(*) FROM dispatch_effects WHERE effect='candidate_pin' AND stage='confirmed') FROM dispatch_tickets d JOIN dispatch_results r USING(home,dispatch_id) WHERE d.state='settled'`).Scan(&saved, &gotSeal, &digest, &confirmed); err != nil || saved != oid || gotSeal != seal || digest != ev.Digest || confirmed != wantConfirmed {
				t.Fatalf("settlement: %s %s %s %d %v", saved, gotSeal, digest, confirmed, err)
			}
			if want == "succeeded" && r.git("rev-parse", ref) != oid || window == "foreign" && r.git("rev-parse", ref) != r.job.Order.Candidate.BaseOID || window == "symbolic" && r.git("symbolic-ref", ref) != "refs/lcx/other/alias" || missing && want == "blocked" && r.git("for-each-ref", ref) != "" {
				t.Fatal("ref changed without authority")
			}
			again, err := r.sup.ReconcileDispatch(ctx, r.job, nil)
			if err != nil || again.Digest != ev.Digest {
				t.Fatal("settled receipt changed", err)
			}
			if window != "denied" {
				again, err = r.sup.ExecuteDispatch(ctx, r.job, r.hooks)
			}
			if err != nil || again.Digest != ev.Digest || r.starts != 1 || r.calls != 1 {
				t.Fatalf("redelivery: starts=%d calls=%d err=%v", r.starts, r.calls, err)
			}
		})
	}
}
func TestVerificationBudgetWorkerClock(t *testing.T) {
	ctx := t.Context()
	r := newCandidateRun(t, "sleep 1.2", "true", true, 2*time.Second, time.Minute)
	r.hooks.Started = func(c context.Context, ref dispatch.RunRef) error {
		r.starts++
		var created, started int64
		d, _ := c.Deadline()
		if err := r.db.QueryRow(`SELECT created_ms,worker_started_ms FROM dispatch_tickets WHERE run_id=?`, ref.RunID).Scan(&created, &started); err != nil || started-created < 1000 || d.UnixMilli() != started+2000 {
			t.Errorf("start=%d created=%d cutoff=%v err=%v", started, created, d, err)
		}
		if n := passedRuntimeResults(t, r.e, ref.SessionID, "accept"); n != 0 {
			t.Errorf("pre-passing allowed but baseline Acceptance ran %d times", n)
		}
		return nil
	}
	ev, err := r.sup.ExecuteDispatch(ctx, r.job, r.hooks)
	if err != nil || ev.State != "succeeded" || ev.WallMS > 2000 || ev.VerifyMSUsed < 2300 || r.starts != 1 {
		t.Fatalf("independent clocks: %s/%s worker=%d verify=%d started=%d err=%v", ev.State, ev.Reason, ev.WallMS, ev.VerifyMSUsed, r.starts, err)
	}
}
func TestVerifyCandidatePreflightArtifact(t *testing.T) {
	for _, tc := range []struct {
		name, cmd string
		allow     bool
		want      string
	}{{"not_built", `if [ "$(git rev-parse HEAD)" = BASE_OID ]; then ./not-built; fi`, false, "succeeded"}, {"already_green", "true", false, "succeeded"}, {"deadline", `if [ "$(git rev-parse HEAD)" != BASE_OID ]; then sleep 15; fi`, true, "blocked"}} {
		t.Run(tc.name, func(t *testing.T) {
			d := time.Minute
			if tc.name == "deadline" {
				d = 8 * time.Second
			}
			r := newCandidateRun(t, "true", tc.cmd, tc.allow, 15*time.Second, d)
			r.hooks.Started = func(ctx context.Context, ref dispatch.RunRef) error {
				r.starts++
				rows, err := r.e.CheckResults(ctx, ref.SessionID, -1, 0)
				if err != nil {
					t.Fatal(err)
				}
				for _, row := range rows {
					if row.Check == "accept" {
						t.Errorf("baseline Acceptance consumed an approved dispatch episode: %s", row.Status)
					}
				}
				return nil
			}
			ev, err := r.sup.ExecuteDispatch(t.Context(), r.job, r.hooks)
			if err != nil || ev.State != tc.want || tc.name == "deadline" && (ev.Reason != "verify_timeout" || ev.Certificate != nil || ev.Requests != 1 || !ev.UsageKnown) || tc.name != "deadline" && (r.starts != 1 || ev.AcceptanceCertificate == nil || !ev.AcceptanceCertificate.AllPassed(1)) {
				t.Fatalf("%s/%s calls=%d err=%v", ev.State, ev.Reason, r.calls, err)
			}
		})
	}
}

func TestVerificationBudgetWorkerDeadline(t *testing.T) {
	r := newCandidateRun(t, "true", "true", true, 100*time.Millisecond, 5*time.Second)
	// The worker expires first; its handoff then returns after the outer D.
	r.hooks.Started = func(ctx context.Context, _ dispatch.RunRef) error {
		r.starts++
		<-ctx.Done()
		<-time.After(time.Until(time.UnixMilli(r.job.DeadlineMS)))
		return ctx.Err()
	}
	ev, err := r.sup.ExecuteDispatch(t.Context(), r.job, r.hooks)
	if err != nil || r.starts != 1 || ev.State != "failed" || ev.Reason != "budget_deadline" || ev.Certificate != nil {
		t.Fatalf("starts=%d state=%s reason=%s err=%v", r.starts, ev.State, ev.Reason, err)
	}
}

func TestDeliveryCertificateReapproval(t *testing.T) {
	r := newCandidateRun(t, "true", "true", true, 15*time.Second, time.Minute)
	ctx := t.Context()
	policy, err := evaluator.DeliveryPolicy(ctx, r.e.workspace, r.job.Order.Candidate.AllowedChecks)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.e.DeliveryHead(ctx, r.job.Order.GoalID, r.job.Order.Candidate); err != nil {
		t.Fatal(err)
	}
	r.job.Order.Delivery, r.job.Order.DeliveryPolicy = true, policy
	r.job.Order.Digest = dispatch.OrderDigest(r.job.Order)
	ev, err := r.sup.ExecuteDispatch(ctx, r.job, r.hooks)
	if err != nil || ev.State != "succeeded" {
		t.Fatal(ev.State, ev.Reason, err)
	}
	r.job.Evidence = &ev
	r.job.Target = ev.Target
	r.job.State = ev.State
	c := r.job.Order.Candidate
	m := dispatch.Merge{Job: r.job, DispatchID: r.job.ID, GoalID: r.job.Order.GoalID, SourceCommit: ev.Certificate.SubjectOID, SourceTree: ev.Certificate.TreeOID, ExpectedOldOID: c.BaseOID, CandidateOID: ev.Certificate.SubjectOID, CandidateTree: ev.Certificate.TreeOID}
	runs := 0
	verify := func(step func(context.Context) error) error { runs++; return step(ctx) }
	if err := r.e.checkDelivery(ctx, &m, verify); err != nil || runs != 0 || *m.Certificate != *ev.Certificate || *m.AcceptanceCertificate != *ev.AcceptanceCertificate {
		t.Fatalf("exact C was not reused: %v %d", err, runs)
	}
	if _, err := r.e.RevokeApproval(ctx, RevokeApprovalRequest{Kind: RevokeChecks}); err != nil {
		t.Fatal(err)
	}
	if err := r.e.checkDelivery(ctx, &m, verify); err == nil || runs != 0 {
		t.Fatalf("executed after revoke: %v %d", err, runs)
	}
	fresh, err := r.e.ApproveChecks(ctx, ApproveChecksRequest{SetDigest: approvalState(t, r.e).SetDigest, ApprovedBy: ApprovedByUser, Actor: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.e.checkDelivery(ctx, &m, verify); err != nil || runs != 1 || m.Certificate.ApprovalEpoch != fresh.Epoch || m.Certificate.VerificationID == ev.Certificate.VerificationID || m.AcceptanceCertificate.VerificationID == ev.AcceptanceCertificate.VerificationID {
		t.Fatalf("reused stale approval: %v %d %+v", err, runs, m.Certificate)
	}
	m.TargetRef = "refs/lcx/delivery/" + m.GoalID
	if _, err = r.e.deliveryProof(ctx, &m); err != nil {
		t.Fatal("reapproved subject lost proof", err)
	}
	stale := m
	stale.VerificationPolicy = config.Digest([]byte("a different verifier"))
	if _, err = r.e.deliveryProof(ctx, &stale); err == nil {
		t.Fatal("borrowed epoch from another verification policy")
	}
	// An identical tree at another OID is a different subject.
	m.CandidateOID = r.git("-c", "user.name=Owner", "-c", "user.email=owner@localhost", "commit-tree", m.CandidateTree, "-p", m.SourceCommit, "-m", "integration")
	if err := r.e.checkDelivery(ctx, &m, verify); err != nil || runs != 2 || m.Certificate.SubjectOID != m.CandidateOID || m.AcceptanceCertificate.SubjectOID != m.CandidateOID {
		t.Fatalf("proof borrowed across commits: %v %d", err, runs)
	}
	if err := r.e.store.CheckDeliverySource(ctx, r.job); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at)VALUES('privacy',?,1,'removed','active','t','t')`, ev.Target.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := r.e.store.CheckDeliverySource(ctx, r.job); err == nil {
		t.Fatal("erased Target still allowed publication")
	}
}

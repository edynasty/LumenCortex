package session

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func claimedLedgerJob(t *testing.T) (*Store, dispatch.Job) {
	t.Helper()
	s, _, cmd := v2Order(t)
	ctx := t.Context()
	for _, a := range []string{"authorize", "start"} {
		cmd.Action = a
		cmd.OperationID = "ledger_" + a
		r, err := s.DispatchCommand(ctx, cmd)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Revision = r.Revision
		cmd.Digest = r.Digest
	}
	j, err := s.ClaimDispatch(ctx, "ledger")
	if err != nil {
		t.Fatal(err)
	}
	return s, j
}

func TestDelegationReceiptCrossProduct(t *testing.T) {
	for _, u := range []bool{true, false} {
		for _, e := range []bool{false, true} {
			t.Run(fmt.Sprintf("known=%t/cleanup=%t", u, e), func(t *testing.T) {
				s, j := claimedLedgerJob(t)
				ctx := t.Context()
				ev := dispatch.Evidence{ResultID: "result_worker", DispatchID: j.ID, OrderDigest: j.Order.Digest, Harness: j.Order.Harness, State: "failed", UsageKnown: u, CleanupConfirmed: e, Requests: 1, WallMS: 25, Target: dispatch.RunRef{WorkspaceID: j.Order.WorkspaceID, Incarnation: j.Order.Incarnation, SessionID: "work", RunID: "worker", CheckoutID: "checkout", Epoch: 1}}
				ev.Digest = dispatch.EvidenceDigest(ev)
				for range 2 {
					if err := s.FinishDispatch(ctx, j.Lease, ev, false); err != nil {
						t.Fatal(err)
					}
				}
				var state string
				var used, unknown, tools, wall int64
				if err := s.db.QueryRowContext(ctx, `SELECT state,requests,unknown_requests,unknown_tools,unknown_ms FROM bot_dispatch_reservations WHERE dispatch_id=?`, j.ID).Scan(&state, &used, &unknown, &tools, &wall); err != nil {
					t.Fatal(err)
				}
				if used != 1 || u && (unknown != 0 || tools != 0 || wall != 0) || !u && (unknown != 2 || tools != 1 || wall != 49975) || (state == "frozen") != (!u || !e) {
					t.Fatalf("%s settled %d unknown %d/%d/%d", state, used, unknown, tools, wall)
				}
				var ku, ce bool
				if err := s.db.QueryRowContext(ctx, `SELECT usage_known,effect_confirmed FROM bot_dispatch_reservations WHERE dispatch_id=?`, j.ID).Scan(&ku, &ce); err != nil || ku != u || ce != e {
					t.Fatal(ku, ce, err)
				}
				for range 2 {
					if err := s.AckDispatch(ctx, j.ID, ev.ResultID); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.db.QueryRowContext(ctx, `SELECT state FROM bot_dispatch_reservations WHERE dispatch_id=?`, j.ID).Scan(&state); err != nil || (state == "frozen") != (!u || !e) {
					t.Fatal("ACK changed debt", state, err)
				}
			})
		}
	}
}

func TestDelegationAdmissionSubtractsExistingHold(t *testing.T) {
	s, j := claimedLedgerJob(t)
	ctx := t.Context()
	// Even a single-slot admission may observe a preexisting reservation. The
	// allocator, unlike the dispatch uniqueness check, must account for it.
	if err := s.writeTx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, `UPDATE campaign_budgets SET max_requests=10,requests=2 WHERE goal_id=?`, j.Order.GoalID); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `UPDATE bot_dispatch_reservations SET max_requests=6 WHERE dispatch_id=?`, j.ID); err != nil {
			return err
		}
		g, err := readGoal(ctx, c, j.Order.GoalID)
		if err != nil {
			return err
		}
		o := j.Order
		o.Limits.WallMS = 1
		o.Limits.Tools = 0
		o.Limits.Requests = 2
		if _, err = dispatchCapacity(ctx, c, g, Routine{}, o, time.Now().UnixMilli()); err != nil {
			return err
		}
		o.Limits.Requests = 3
		if _, err = dispatchCapacity(ctx, c, g, Routine{}, o, time.Now().UnixMilli()); err == nil {
			return fmt.Errorf("10 - 2 - 6 admitted 3")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Start with a genuinely empty Goal. The test constructs no authorization
// rows: a new envelope must suffice for the first control run.
func envelopeFixture(t *testing.T, auto bool) (*Store, Goal, dispatch.EnvelopeCommand) {
	t.Helper()
	return signedEnvelopeFixture(t, auto, 1)
}
func signedEnvelopeFixture(t *testing.T, auto bool, slots int, configure ...func(*dispatch.EnvelopeSpec)) (*Store, Goal, dispatch.EnvelopeCommand) {
	t.Helper()
	s, p := goalFixture(t)
	if slots > 1 {
		p.Limits.Attempts, p.Limits.Requests, p.Limits.Tools = 25, 25, 20
	}
	ctx := t.Context()
	b := BotBinding{ID: "binding", BotID: p.BotID, AuthorityRevision: p.AuthorityRevision, WorkspaceID: "work", DBIncarnation: "db", CanonicalPath: t.TempDir()}
	if err := s.PutBotBinding(ctx, b); err != nil {
		t.Fatal(err)
	}
	pins := []dispatch.PinnedCheck{{ID: "unit", SpecDigest: sha("a"), ApprovalEpoch: 1}}
	cp := &dispatch.Candidate{Mode: "checks", BaseOID: strings.Repeat("a", 40), TargetBranch: "refs/heads/main", GuardChecks: pins, AcceptanceChecks: pins, AllowedChecks: pins, AllowPrePassingAcceptance: true}
	p.BindingID = b.ID
	p.Acceptance = GoalAcceptance{Delivery: true, Candidate: cp}
	g, err := s.CreateGoal(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	var issuer string
	if err = s.db.QueryRow(`SELECT client_id FROM bot_authority WHERE bot_id=?`, p.BotID).Scan(&issuer); err != nil {
		t.Fatal(err)
	}
	spec := dispatch.EnvelopeSpec{NetworkPolicy: "disabled", GoalID: g.ID, BindingID: b.ID, TargetRef: "refs/lcx/delivery/" + g.ID, Delivery: true, AllowedPaths: []string{"src"}, ProtectedPaths: []string{"private-marker"}, AllowedHarnesses: []string{dispatch.Native}, AllowedProfiles: []string{"default"}, MaxCognitionMode: "disabled", Activation: "ready_only", Candidate: cp, ConfigDigest: sha("c"), DeliveryPolicy: sha("f"), MaxPublishVerifyMS: 60000, AllowAutoMerge: auto, ExpiresMS: g.Limits.DeadlineMS, MaxPerOrderLimits: dispatch.Limits{Requests: 3, Tools: 1, WallMS: 50000, VerifyMS: 60000, DeadlineMS: g.Limits.DeadlineMS, Files: 2, Bytes: 1024, PatchBytes: 4096}}
	for _, configure := range configure {
		configure(&spec)
	}
	cmd := dispatch.EnvelopeCommand{Action: "prepare", Spec: spec, BotID: g.BotID, Actor: issuer, AuthorityRevision: g.AuthorityRevision, OperationID: "prepare1", IntentDigest: "hmac-" + sha("b"), GoalRevision: g.Revision}
	r, err := s.EnvelopeCommand(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.ID, cmd.Revision, cmd.Digest = r.ID, r.Revision, r.Digest
	cmd.Action, cmd.OperationID = "authorize", "approve1"
	return s, g, cmd
}

func TestDelegationEmptyBootstrapAndFences(t *testing.T) {
	s, g, cmd := envelopeFixture(t, true)
	ctx := t.Context()
	if _, err := s.ActiveEnvelope(ctx, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("draft granted", err)
	}
	bad := cmd
	bad.Digest = sha("f")
	if _, err := s.EnvelopeCommand(ctx, bad); !errors.Is(err, ErrBotConflict) {
		t.Fatal("wrong digest", err)
	}
	approved, err := s.EnvelopeCommand(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	env, err := s.ActiveEnvelope(ctx, g.ID)
	if err != nil || env.ClientID != cmd.Actor || env.ID != approved.ID {
		t.Fatal("invalid principal", err)
	}
	if orders, err := s.DispatchOrders(ctx, g.ID); err != nil || len(orders) != 0 {
		t.Fatal("preseeded a work order", err)
	}
	if _, err = s.db.Exec(`INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at) VALUES('session',?,1,'removed','active','t','t')`, g.ControlSessionID); err != nil {
		t.Fatal(err)
	}
	var body string
	if err = s.db.QueryRow(`SELECT spec FROM bot_delegation_envelopes WHERE envelope_id=?`, env.ID).Scan(&body); err != nil || body != "{}" {
		t.Fatal("envelope not redacted", err)
	}
	if _, err = s.ActiveEnvelope(ctx, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("fence remained executable", err)
	}
	replay, err := s.EnvelopeCommand(ctx, cmd)
	if err != nil || replay != approved {
		t.Fatal("lost immutable replay", err)
	}
}

func TestDelegationPauseResumesOnlyCurrentEnvelope(t *testing.T) {
	s, g, cmd := envelopeFixture(t, true)
	ctx := t.Context()
	approved, err := s.EnvelopeCommand(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	step := func(action string) {
		t.Helper()
		g, err = s.GoalControl(ctx, g.ID, g.Revision, action)
		if err != nil {
			t.Fatal(action, err)
		}
	}
	step("authorize_delegated")
	episode := g.EpisodeID
	step("pause")
	if _, err = s.ActiveEnvelope(ctx, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("paused goal still admits orders", err)
	}
	step("resume_delegated")
	if episode == "" || g.EpisodeID != episode || g.Desired != "active" || g.State != "ready" {
		t.Fatalf("resume lost episode or intent: %q => %q, %s/%s", episode, g.EpisodeID, g.Desired, g.State)
	}
	step("pause")
	cmd.Action, cmd.OperationID, cmd.Revision = "revoke", "revoke_pause", approved.Revision
	if _, err = s.EnvelopeCommand(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.GoalControl(ctx, g.ID, g.Revision, "resume_delegated"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("resumed without an active envelope", err)
	}
}

func TestDelegationRotationAndNarrowing(t *testing.T) {
	s, g, cmd := envelopeFixture(t, true)
	ctx := t.Context()
	if _, err := s.EnvelopeCommand(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	env, err := s.ActiveEnvelope(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := dispatch.Derivation{EnvelopeID: env.ID, Revision: env.Revision, Harness: dispatch.Native, Objective: "edit src", Paths: []string{"src/a"}}
	ms := time.Now().UnixMilli()
	o, err := env.Derive(d, "order1", "unit1", env.Candidate.BaseOID, ms)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*dispatch.Order){"neighbor": func(o *dispatch.Order) { o.Paths = []string{"src-other"} }, "cost": func(o *dispatch.Order) { o.Limits.WallMS++ }, "issuer": func(o *dispatch.Order) { o.Issuer = "other" }, "target": func(o *dispatch.Order) { o.Incarnation = "other" }, "guard": func(o *dispatch.Order) { o.Candidate.GuardChecks = nil }, "protected": func(o *dispatch.Order) { o.Candidate.ProtectedPaths = nil }, "network": func(o *dispatch.Order) { o.Limits.ExternalFallback = true }} {
		changed := o
		cp := *o.Candidate
		changed.Candidate = &cp
		change(&changed)
		if verifyDerivedOrderAgainstEnvelope(changed, env, ms) == nil {
			t.Fatal("expanded " + name)
		}
	}
	if verifyDerivedOrderAgainstEnvelope(o, env, env.ExpiresMS) == nil {
		t.Fatal("expiry inclusive")
	}
	cmd.Action, cmd.OperationID = "prepare", "prepare2"
	cmd.ID, cmd.Digest, cmd.Revision = "", "", 0
	r, err := s.EnvelopeCommand(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Action, cmd.OperationID, cmd.ID, cmd.Revision, cmd.Digest = "authorize", "approve2", r.ID, r.Revision, r.Digest
	if _, err = s.EnvelopeCommand(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	newer, err := s.ActiveEnvelope(ctx, g.ID)
	if err != nil || newer.ID != r.ID || newer.ID == env.ID {
		t.Fatal("old authorization retained", err)
	}
}

// The reducer's fixture begins at the already handed-off queue boundary.
// Real tool admission, clean interruption and promotion run in the daemon test.
func delegatedJob(t *testing.T, auto bool) (*Store, dispatch.Job) {
	t.Helper()
	s, g, cmd := envelopeFixture(t, auto)
	ctx := t.Context()
	if _, err := s.EnvelopeCommand(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	env, err := s.ActiveEnvelope(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	g, err = s.GoalControl(ctx, g.ID, g.Revision, "authorize")
	if err != nil {
		t.Fatal(err)
	}
	ms := time.Now().UnixMilli()
	d := dispatch.Derivation{EnvelopeID: env.ID, Revision: env.Revision, Harness: dispatch.Native, Objective: "edit", Paths: []string{"src"}}
	err = s.writeTx(ctx, func(c *sql.Conn) error {
		o, err := deriveGrantedOrder(ctx, c, g, env, d, "order_one", ms)
		if err != nil {
			return err
		}
		const id = "dispatch_one"
		if _, err = c.ExecContext(ctx, `INSERT INTO bot_dispatches(dispatch_id,home,order_id,goal_id,episode_id,grant_id,state,created_ms,deadline_ms)VALUES(?,?,?,?,?,?,'queued',?,?)`, id, s.DBIncarnation(), o.ID, g.ID, g.EpisodeID, o.GrantID, ms, o.Limits.DeadlineMS); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, `INSERT INTO bot_dispatch_reservations(dispatch_id,state,episode_id,max_requests,max_tools,max_ms,max_verify_ms)VALUES(?,'held',?,?,?,?,?)`, id, g.EpisodeID, o.Limits.Requests, o.Limits.Tools, o.Limits.WallMS, o.Limits.VerifyMS); err != nil {
			return err
		}
		if err = publishDispatch(ctx, c, id, g); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `UPDATE goals SET state='paused',reason='waiting_dispatch',due_ms=NULL,revision=revision+1 WHERE goal_id=?`, g.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.ClaimDispatch(ctx, "worker")
	if err != nil || j.State != "admitting" {
		t.Fatal(j.State, err)
	}
	return s, j
}

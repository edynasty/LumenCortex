package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// An ordinary caller that remains authorized must see the correct lifecycle
// result for cancellation, expiry and drain. No privilege change is simulated.
func TestP3CR2DeliveryLifecycleAndRejectedReplay(t *testing.T) {
	f := &WorkspaceFacade{}
	grant := hostapi.CapRecoveryChildRecover
	gate := NewGrantGate([]string{grant}, nil)
	env := &callEnv{WorkspaceFacade: f, cc: &CallContext{Gate: gate}, p3: &p3Call{}}
	writes := 0
	write := func(json.RawMessage, *hostapi.CommandReceipt) error { writes++; return nil }
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, done := context.WithDeadline(context.Background(), time.Now().Add(-time.Minute))
	defer done()
	for _, tc := range []struct {
		ctx  context.Context
		code hostapi.Code
	}{{cancelled, hostapi.CodeCancelled}, {expired, hostapi.CodeDeadlineExceeded}} {
		if err := env.p3GuardedWrite(tc.ctx, write)(nil, nil); hostapi.CodeOf(err) != tc.code || writes != 0 {
			t.Fatalf("lifecycle: %v writes=%d", err, writes)
		}
	}
	f.closed.Store(true)
	if err := env.p3GuardedWrite(context.Background(), write)(nil, nil); hostapi.CodeOf(err) != hostapi.CodeServerDraining || writes != 0 {
		t.Fatalf("drain: %v writes=%d", err, writes)
	}
	rec := session.HostCommandReceipt{Phase: session.HostReceiptRejected, ErrorJSON: encodeSanitizedError(hostapi.NewError(hostapi.CodeCapacityExceeded, ""))}
	err := f.deliverReplayedMutation(context.Background(), env, grant, gate.Generation(), nil, rec, write)
	if hostapi.CodeOf(err) != hostapi.CodeServerDraining || writes != 0 {
		t.Fatalf("replayed refusal ignored current drain: %v writes=%d", err, writes)
	}
}

func TestP3CR3ReservedReplayRecheckAndErrorPrecedence(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	ws := t.TempDir()
	if canonical, err := filepath.EvalSymlinks(ws); err == nil {
		ws = canonical
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("LCX_COGNITION", "0")
	cfgDir := filepath.Join(home, "config", "lumencortex")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, config.FileName), []byte(`{"trustedWorkspaces":[`+strconv.Quote(ws)+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	eng, err := runtime.Open(runtime.Options{Workspace: ws, RepoDir: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	sup, err := runtime.NewRunSupervisor(eng)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	f, err := NewWorkspaceFacade(FacadeConfig{Engine: eng, Supervisor: sup})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sess, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "replay guard fixture"})
	if err != nil {
		t.Fatal(err)
	}

	grant := hostapi.CapRecoveryChildRecover
	reqCaps := []string{hostapi.CapRecoveryChild, hostapi.CapExecutionIntent}
	inc := eng.StateInfo().DBIncarnation
	newEnv := func(gate *GrantGate) *callEnv {
		return &callEnv{
			WorkspaceFacade: f,
			cc:              &CallContext{Gate: gate, StrictGrantErrors: true},
			p3: &p3Call{
				method:      hostapi.Method{Name: hostapi.MethodRecoveryChildRecover, Capability: grant},
				scope:       hostapi.Scope{WorkspaceID: f.WorkspaceID(), SessionID: sess.ID},
				incarnation: inc,
			},
		}
	}
	writes := 0
	write := func(json.RawMessage, *hostapi.CommandReceipt) error { writes++; return nil }

	for _, phase := range []string{session.HostReceiptReserved, session.HostReceiptAdmitted} {
		rec := session.HostCommandReceipt{
			Namespace: "ns", CommandID: "cid-" + phase, Method: hostapi.MethodRecoveryChildRecover,
			SessionID: sess.ID, Phase: phase,
		}

		// (a1) Cancelled context on reserved/admitted replay -> CodeCancelled, zero OUTCOME_UNKNOWN Details.
		gate := NewGrantGate(append([]string{grant}, reqCaps...), nil)
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		err := f.deliverReplayedMutation(cancelled, newEnv(gate), grant, gate.Generation(), reqCaps, rec, write)
		if he, ok := hostapi.AsError(err); !ok || he.Code != hostapi.CodeCancelled || len(he.Details) != 0 || writes != 0 {
			t.Fatalf("%s cancel: err=%v writes=%d", phase, err, writes)
		}

		// (a2) DBIncarnation drift -> CodePreconditionFailed, zero OUTCOME_UNKNOWN Details.
		drifted := newEnv(gate)
		drifted.p3.incarnation = "stale-incarnation"
		err = f.deliverReplayedMutation(ctx, drifted, grant, gate.Generation(), reqCaps, rec, write)
		if he, ok := hostapi.AsError(err); !ok || he.Code != hostapi.CodePreconditionFailed || len(he.Details) != 0 || writes != 0 {
			t.Fatalf("%s incarnation drift: err=%v writes=%d", phase, err, writes)
		}

		// (a3) Draining/closed facade -> CodeServerDraining, zero OUTCOME_UNKNOWN Details.
		f.closed.Store(true)
		err = f.deliverReplayedMutation(ctx, newEnv(gate), grant, gate.Generation(), reqCaps, rec, write)
		if he, ok := hostapi.AsError(err); !ok || he.Code != hostapi.CodeServerDraining || len(he.Details) != 0 || writes != 0 {
			t.Fatalf("%s drain: err=%v writes=%d", phase, err, writes)
		}

		// (b1) Simultaneous grant revocation + drain -> CodePermissionDenied strictly precedes recheckP3.
		revokedGen := gate.Generation()
		gate.SetGrants([]string{})
		err = f.deliverReplayedMutation(ctx, newEnv(gate), grant, revokedGen, reqCaps, rec, write)
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied || writes != 0 {
			t.Fatalf("%s revoked+drain precedence: err=%v writes=%d", phase, err, writes)
		}
		err = f.deliverGuardedResponse(ctx, gate, grant, revokedGen, reqCaps, json.RawMessage(`{}`), nil, newEnv(gate).p3GuardedWrite(ctx, write))
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied || writes != 0 {
			t.Fatalf("%s guardedWrite revoked+drain precedence: err=%v writes=%d", phase, err, writes)
		}
		f.closed.Store(false)
	}

	// (a4) & (b2) Fenced session on reserved/admitted replay -> CodeNotFound (zero OUTCOME_UNKNOWN Details);
	// with simultaneous grant revocation -> CodePermissionDenied strictly precedes fence.
	peer, err := session.Open(eng.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := peer.RevokeSession(ctx, sess.ID, "r3-fence"); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{session.HostReceiptReserved, session.HostReceiptAdmitted} {
		rec := session.HostCommandReceipt{
			Namespace: "ns", CommandID: "cid-fence-" + phase, Method: hostapi.MethodRecoveryChildRecover,
			SessionID: sess.ID, Phase: phase,
		}
		gate := NewGrantGate(append([]string{grant}, reqCaps...), nil)
		err := f.deliverReplayedMutation(ctx, newEnv(gate), grant, gate.Generation(), reqCaps, rec, write)
		if he, ok := hostapi.AsError(err); !ok || he.Code != hostapi.CodeNotFound || len(he.Details) != 0 || writes != 0 {
			t.Fatalf("%s fenced replay leaked outcome_unknown: err=%v writes=%d", phase, err, writes)
		}
		revokedGen := gate.Generation()
		gate.SetGrants([]string{})
		err = f.deliverReplayedMutation(ctx, newEnv(gate), grant, revokedGen, reqCaps, rec, write)
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied || writes != 0 {
			t.Fatalf("%s revoked+fenced precedence: err=%v writes=%d", phase, err, writes)
		}
	}

	// (c) HostSessionAccess cancel and underlying SQL errors propagate as CodeCancelled / CodeInternal (never swallowed to CodeNotFound).
	cancelledCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if accessErr := eng.HostSessionAccess(cancelledCtx, sess.ID); hostapi.CodeOf(newEnv(NewGrantGate(nil, nil)).p3Error(accessErr)) != hostapi.CodeCancelled {
		t.Fatalf("cancelled HostSessionAccess mapped to %v, want CodeCancelled", accessErr)
	}
	eng2, err := runtime.Open(runtime.Options{Workspace: ws, RepoDir: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	sup2, err := runtime.NewRunSupervisor(eng2)
	if err != nil {
		eng2.Close()
		t.Fatal(err)
	}
	f2, err := NewWorkspaceFacade(FacadeConfig{Engine: eng2, Supervisor: sup2})
	if err != nil {
		sup2.Close()
		eng2.Close()
		t.Fatal(err)
	}
	s2, err := eng2.NewSession(ctx, runtime.SessionOptions{Goal: "sql-error-fixture"})
	if err != nil {
		f2.Close()
		sup2.Close()
		eng2.Close()
		t.Fatal(err)
	}
	inc2 := eng2.StateInfo().DBIncarnation
	// Drop source_fences on this isolated temp DB to force a genuine SQL error inside HostSessionAccess.
	rawDB := openRawSQLite(t, eng2.StateInfo().Path)
	if _, err := rawDB.ExecContext(ctx, `DROP TABLE source_fences`); err != nil {
		f2.Close()
		sup2.Close()
		eng2.Close()
		t.Fatal(err)
	}
	env2 := &callEnv{
		WorkspaceFacade: f2,
		cc:              &CallContext{Gate: NewGrantGate(append([]string{grant}, reqCaps...), nil), StrictGrantErrors: true},
		p3: &p3Call{
			method:      hostapi.Method{Name: hostapi.MethodRecoveryChildRecover, Capability: grant},
			scope:       hostapi.Scope{WorkspaceID: f2.WorkspaceID(), SessionID: s2.ID},
			incarnation: inc2,
		},
	}
	if err := env2.recheckP3(ctx); hostapi.CodeOf(err) != hostapi.CodeInternal {
		t.Fatalf("SQL error inside HostSessionAccess mapped to %v, want CodeInternal (not NOT_FOUND)", err)
	}
	f2.Close()
	sup2.Close()
	eng2.Close()
}

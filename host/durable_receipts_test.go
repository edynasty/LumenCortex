package host

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestV12_04_PostCommitEncodeFailurePreservesDurableTruth verifies V12-04 & M-P2-05:
// When Core commits session.create, execution.startIntent, or session.delete over daemon IPC and
// response encoding fails AFTER commit, the durable SQLite receipt MUST preserve admitted/settled/
// tombstone truth with disposition='outcome_unknown' and NEVER overwrite the receipt to 'rejected'.
func TestV12_04_PostCommitEncodeFailurePreservesDurableTruth(t *testing.T) {
	ctx := context.Background()
	f := newLinearFixture(t)
	ns, err := f.engine.EnsureActiveHostNamespace(ctx, "cli-v12-04", f.h.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	mkCC := func(cmdID string) *CallContext {
		return &CallContext{
			ClientID:            "cli-v12-04",
			Principal:           Principal{Name: "alice"},
			IntentAuthority:     IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
			Gate:                gate,
			AllowEmbeddedLegacy: false,
			TransportKind:       hostapi.TransportDaemon,
			WireProtocol:        hostapi.WireProtocolVersion,
			ServerInstanceID:    "daemon-v12-04",
			StrictGrantErrors:   true,
			CommandMeta:         &hostapi.IPCCommandMeta{CommandNamespace: ns.Namespace, CommandID: cmdID},
			HandshakeNamespace:  ns.Namespace,
		}
	}

	// 1. session.create commits in Core, then response encoding fails.
	f.h.facade.testEncodeHook = func(method string, _ any) error {
		if method == hostapi.MethodCreateSession {
			return errors.New("injected encode failure")
		}
		return nil
	}
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID()}
	_, err = f.h.facade.Call(ctx, mkCC("cmd-create-enc-fail"), hostapi.MethodCreateSession,
		mustJSON(t, hostapi.CreateSessionRequest{Scope: scope, Goal: "encode-fail-goal"}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("post-commit encode failure on session.create: got %v, want OUTCOME_UNKNOWN", err)
	}
	f.h.facade.testEncodeHook = nil

	// SQLite receipt MUST be settled (NEVER rejected) with disposition=outcome_unknown and the committed sessionId.
	rec, err := f.engine.GetHostReceipt(ctx, ns.Namespace, "cmd-create-enc-fail", "cli-v12-04", f.h.WorkspaceID())
	if err != nil {
		t.Fatalf("GetHostReceipt(create): %v", err)
	}
	if rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionOutcomeUnknown || rec.SessionID == "" {
		t.Fatalf("create receipt after encode failure = %+v, want phase=settled disposition=outcome_unknown non-empty sessionId", rec)
	}
	// Replaying the same commandId MUST NOT create a second session.
	sessionsBefore, err := f.engine.ListSessions(ctx, 10, 0)
	if err != nil || len(sessionsBefore) != 1 {
		t.Fatalf("sessions after committed create = %d err=%v, want 1", len(sessionsBefore), err)
	}
	_, replayErr := f.h.facade.Call(ctx, mkCC("cmd-create-enc-fail"), hostapi.MethodCreateSession,
		mustJSON(t, hostapi.CreateSessionRequest{Scope: scope, Goal: "encode-fail-goal"}))
	if hostapi.CodeOf(replayErr) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("replay of outcome_unknown create: got %v, want OUTCOME_UNKNOWN", replayErr)
	}
	sessionsAfter, _ := f.engine.ListSessions(ctx, 10, 0)
	if len(sessionsAfter) != 1 {
		t.Fatalf("replay created duplicate session: got %d sessions, want 1", len(sessionsAfter))
	}

	// 2. session.delete commits tombstone in SQLite, then response encoding fails.
	f.h.facade.testEncodeHook = func(method string, _ any) error {
		if method == hostapi.MethodDeleteSession {
			return errors.New("injected delete encode failure")
		}
		return nil
	}
	delScope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: rec.SessionID}
	_, err = f.h.facade.Call(ctx, mkCC("cmd-delete-enc-fail"), hostapi.MethodDeleteSession,
		mustJSON(t, hostapi.DeleteSessionRequest{Scope: delScope}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("post-commit encode failure on session.delete: got %v, want OUTCOME_UNKNOWN", err)
	}
	f.h.facade.testEncodeHook = nil

	delRec, err := f.engine.GetHostReceipt(ctx, ns.Namespace, "cmd-delete-enc-fail", "cli-v12-04", f.h.WorkspaceID())
	if err != nil {
		t.Fatalf("GetHostReceipt(delete): %v", err)
	}
	if delRec.Phase != session.HostReceiptTombstone || delRec.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("delete receipt after encode failure = %+v, want phase=tombstone disposition=outcome_unknown", delRec)
	}
	// Public command.receipt lookup reports durable settled receipt (NEVER rejected).
	rawPub, err := f.h.facade.Call(ctx, mkCC("lookup"), hostapi.MethodCommandReceipt, mustJSON(t, hostapi.ReceiptRequest{
		Scope: scope, CommandNamespace: ns.Namespace, CommandID: "cmd-delete-enc-fail",
	}))
	if err != nil {
		t.Fatalf("command.receipt after delete encode failure: %v", err)
	}
	var pub hostapi.CommandReceipt
	if err := json.Unmarshal(rawPub, &pub); err != nil {
		t.Fatal(err)
	}
	if pub.Durability != hostapi.ReceiptDurabilityDurable || pub.Phase != hostapi.PhaseSettled || pub.DispositionRef != session.HostDispositionOutcomeUnknown {
		t.Fatalf("public delete receipt = %+v, want durable settled with outcome_unknown dispositionRef", pub)
	}
}

// TestWPB2PostSideEffectErrorsNeverSettleAsRejectedAcrossWorkspaceMutations verifies WP-B2:
// Once an irreversible workspace IPC mutation commits (session.create, session.updateUi,
// session.patchPresentation, tools.policy.update), any subsequent handler/read-back error MUST
// commit phase='settled' with disposition='outcome_unknown' (NEVER 'rejected'), return
// OUTCOME_UNKNOWN, and prevent re-execution on replay. True pre-effect validation errors STILL
// settle cleanly as 'rejected'.
func TestWPB2PostSideEffectErrorsNeverSettleAsRejectedAcrossWorkspaceMutations(t *testing.T) {
	ctx := context.Background()
	f := newLinearFixture(t)
	ns, err := f.engine.EnsureActiveHostNamespace(ctx, "cli-wpb2", f.h.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	mkCC := func(cmdID string) *CallContext {
		return &CallContext{
			ClientID:            "cli-wpb2",
			Principal:           Principal{Name: "alice"},
			IntentAuthority:     IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
			Gate:                gate,
			AllowEmbeddedLegacy: false,
			TransportKind:       hostapi.TransportDaemon,
			WireProtocol:        hostapi.WireProtocolVersion,
			ServerInstanceID:    "daemon-wpb2",
			StrictGrantErrors:   true,
			CommandMeta:         &hostapi.IPCCommandMeta{CommandNamespace: ns.Namespace, CommandID: cmdID},
			HandshakeNamespace:  ns.Namespace,
		}
	}
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID()}

	// Control: provably pre-effect error (empty goal) MUST still settle as 'rejected'.
	_, err = f.h.facade.Call(ctx, mkCC("cmd-pre-effect-reject"), hostapi.MethodCreateSession,
		mustJSON(t, hostapi.CreateSessionRequest{Scope: scope, Goal: ""}))
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("empty goal: got %v, want INVALID_ARGUMENT", err)
	}
	preRec, err := f.engine.GetHostReceipt(ctx, ns.Namespace, "cmd-pre-effect-reject", "cli-wpb2", f.h.WorkspaceID())
	if err != nil || preRec.Phase != session.HostReceiptRejected {
		t.Fatalf("pre-effect error receipt = %+v err=%v, want rejected", preRec, err)
	}

	// 1. session.create commits NewSession, then post-effect read-back fails.
	f.h.facade.testPostEffectHook = func(method string) error {
		return errors.New("injected post-effect failure on " + method)
	}
	createPayload := mustJSON(t, hostapi.CreateSessionRequest{Scope: scope, Goal: "wpb2-created"})
	_, err = f.h.facade.Call(ctx, mkCC("cmd-create-post-err"), hostapi.MethodCreateSession, createPayload)
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("post-effect error on session.create: got %v, want OUTCOME_UNKNOWN", err)
	}
	createRec, err := f.engine.GetHostReceipt(ctx, ns.Namespace, "cmd-create-post-err", "cli-wpb2", f.h.WorkspaceID())
	if err != nil || createRec.Phase != session.HostReceiptSettled || createRec.Disposition != session.HostDispositionOutcomeUnknown || createRec.SessionID == "" {
		t.Fatalf("session.create post-effect receipt = %+v err=%v, want settled/outcome_unknown with sessionID", createRec, err)
	}
	// Replay of the same command MUST NOT create a second session!
	f.h.facade.testPostEffectHook = nil
	_, err = f.h.facade.Call(ctx, mkCC("cmd-create-post-err"), hostapi.MethodCreateSession, createPayload)
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("replay of outcome_unknown create: got %v, want OUTCOME_UNKNOWN", err)
	}
	listBefore, err := f.engine.ListSessions(ctx, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	createdCount := 0
	for _, s := range listBefore {
		if s.Goal == "wpb2-created" {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("found %d sessions for wpb2-created after replay, want 1", createdCount)
	}
	sessScope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: createRec.SessionID}

	// 2. session.updateUi, session.patchPresentation, tools.policy.update: post-effect failure -> settled/outcome_unknown (NEVER rejected).
	title1 := "renamed-via-ui"
	title2 := "renamed-via-presentation"
	policyViewRaw, err := f.h.facade.Call(ctx, mkCC("q-policy"), hostapi.MethodToolPolicyGet, mustJSON(t, hostapi.ToolPolicyRequest{Scope: scope}))
	if err != nil {
		t.Fatal(err)
	}
	var policyView hostapi.ToolPolicyView
	if err := json.Unmarshal(policyViewRaw, &policyView); err != nil {
		t.Fatal(err)
	}
	f.h.facade.testPostEffectHook = func(method string) error {
		return errors.New("injected post-effect failure on " + method)
	}
	cases := []struct {
		cmdID  string
		method string
		body   json.RawMessage
	}{
		{"cmd-ui-post-err", hostapi.MethodUpdateSessionUI, mustJSON(t, hostapi.UpdateSessionUIRequest{Scope: sessScope, Title: &title1})},
		{"cmd-pres-post-err", hostapi.MethodPatchPresentation, mustJSON(t, hostapi.UpdateSessionUIRequest{Scope: sessScope, Title: &title2})},
		{"cmd-policy-post-err", hostapi.MethodToolPolicyUpdate, mustJSON(t, hostapi.UpdateToolPolicyRequest{Scope: scope, ExpectedRevision: policyView.Revision, DisabledToolIDs: []string{"bash"}})},
	}
	for _, tc := range cases {
		_, err := f.h.facade.Call(ctx, mkCC(tc.cmdID), tc.method, tc.body)
		if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
			t.Fatalf("%s post-effect error: got %v, want OUTCOME_UNKNOWN", tc.method, err)
		}
		rec, rerr := f.engine.GetHostReceipt(ctx, ns.Namespace, tc.cmdID, "cli-wpb2", f.h.WorkspaceID())
		if rerr != nil || rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionOutcomeUnknown {
			t.Fatalf("%s receipt = %+v err=%v, want settled/outcome_unknown (NEVER rejected)", tc.method, rec, rerr)
		}
	}
	f.h.facade.testPostEffectHook = nil
}

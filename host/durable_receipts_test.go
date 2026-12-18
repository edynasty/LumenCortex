package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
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
			HostAPIMinor:        3,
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
			HostAPIMinor:        3,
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

type blockingRunProvider struct {
	started chan struct{}
}

func (p *blockingRunProvider) Model() string { return "test/m0" }

func (p *blockingRunProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return protocol.ProviderResponse{}, ctx.Err()
}

// TestP2Final03RemainingWorkspaceMutationsPostEffectAndRevocation closes ALL 6 remaining workspace
// post-effect coverage gaps from Opus's HP_P2_COMMAND_RECEIPT_COVERAGE.json (jobs.cancel,
// execution.stopRun, execution.stopSubtree, checks.approveCurrent, checks.acceptResult,
// workflow.approveGate) and verifies workspace revocation during post-effect failure returns
// PERMISSION_DENIED with zero disclosure.
func TestP2Final03RemainingWorkspaceMutationsPostEffectAndRevocation(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	ws := filepath.Join(home, "ws-rem")
	for _, dir := range []string{filepath.Join(home, "xdg", "lumencortex"), ws} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Initialize git repository + trusted config + checks spec so checks/jobs/workflow all operate.
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("rem\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "README.md"}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	globalCfg := `{"model":"test/m0","trustedWorkspaces":["` + filepath.ToSlash(ws) + `"],"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0"}}}}}`
	if err := os.WriteFile(filepath.Join(home, "xdg", "lumencortex", config.FileName), []byte(globalCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	wsCfg := `{"checks":{"gate":{"kind":"test","command":"exit 1"}}}`
	if err := os.WriteFile(filepath.Join(ws, config.FileName), []byte(wsCfg), 0o644); err != nil {
		t.Fatal(err)
	}

	bp := &blockingRunProvider{started: make(chan struct{}, 4)}
	engine, err := runtime.Open(runtime.Options{
		Workspace:       ws,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return bp, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	sup, err := runtime.NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	h, err := NewEmbedded(Config{Engine: engine, Supervisor: sup, Principal: Principal{Name: "f03-rem"}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	ns, err := engine.EnsureActiveHostNamespace(ctx, "cli-f03-rem", h.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	mkCC := func(cmdID string) *CallContext {
		return &CallContext{
			ClientID:            "cli-f03-rem",
			Principal:           Principal{Name: "f03-rem"},
			IntentAuthority:     IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
			Gate:                gate,
			AllowEmbeddedLegacy: false,
			TransportKind:       hostapi.TransportDaemon,
			HostAPIMinor:        3,
			WireProtocol:        hostapi.WireProtocolVersion,
			ServerInstanceID:    "daemon-f03-rem",
			StrictGrantErrors:   true,
			CommandMeta:         &hostapi.IPCCommandMeta{CommandNamespace: ns.Namespace, CommandID: cmdID},
			HandshakeNamespace:  ns.Namespace,
		}
	}
	wsScope := hostapi.Scope{WorkspaceID: h.WorkspaceID()}
	sess, err := engine.NewSession(ctx, runtime.SessionOptions{Goal: "rem-matrix"})
	if err != nil {
		t.Fatal(err)
	}
	sessScope := hostapi.Scope{WorkspaceID: h.WorkspaceID(), SessionID: sess.ID}

	// 1. checks.approveCurrent + 2. checks.acceptResult post-effect errors -> settled/outcome_unknown.
	setRaw, err := h.facade.Call(ctx, mkCC("q-check-set"), hostapi.MethodCheckApproval, mustJSON(t, hostapi.CheckApprovalRequest{Scope: wsScope}))
	if err != nil {
		t.Fatal(err)
	}
	var setView hostapi.CheckApprovalView
	if err := json.Unmarshal(setRaw, &setView); err != nil {
		t.Fatal(err)
	}
	h.facade.testPostEffectHook = func(method string) error {
		return errors.New("injected post-effect on " + method)
	}
	_, err = h.facade.Call(ctx, mkCC("cmd-checks-approve"), hostapi.MethodApproveCurrentChecks, mustJSON(t, hostapi.ApproveCurrentChecksRequest{
		Scope: wsScope, SetDigest: setView.SetDigest, ExpectedEpoch: setView.ApprovalRevision, ExpectedState: "",
	}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("checks.approveCurrent post-effect: got %v, want OUTCOME_UNKNOWN", err)
	}
	h.facade.testPostEffectHook = nil
	cvRaw, err := h.facade.Call(ctx, mkCC("q-check-sess"), hostapi.MethodSessionChecks, mustJSON(t, hostapi.SessionChecksRequest{Scope: sessScope}))
	if err != nil {
		t.Fatal(err)
	}
	var cv hostapi.SessionChecksView
	if err := json.Unmarshal(cvRaw, &cv); err != nil || len(cv.Checks) == 0 || cv.Checks[0].Acceptance == nil {
		t.Fatalf("checks session view after committed approval: cv=%+v err=%v", cv, err)
	}
	target := cv.Checks[0].Acceptance
	h.facade.testPostEffectHook = func(method string) error {
		return errors.New("injected post-effect on " + method)
	}
	_, err = h.facade.Call(ctx, mkCC("cmd-checks-accept"), hostapi.MethodAcceptCheckResult, mustJSON(t, hostapi.AcceptCheckResultRequest{
		Scope:                 sessScope,
		CheckID:               cv.Checks[0].ID,
		ExpectedSpecDigest:    target.SpecDigest,
		ExpectedApprovalEpoch: target.ApprovalEpoch,
		ExpectedFingerprint:   target.Fingerprint,
		DecisionRef:           "dec-f03",
	}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("checks.acceptResult post-effect: got %v, want OUTCOME_UNKNOWN", err)
	}

	// 3. workflow.approveGate post-effect error -> settled/outcome_unknown.
	h.facade.testPostEffectHook = nil
	const wfJSON = `{"id":"approval","facts":{"ready":true},"actions":{"done":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},"gates":[{"id":"ship","type":"human","fact":"approved","equals":true}]}}}`
	wfSess, err := engine.NewSession(ctx, runtime.SessionOptions{Goal: "wf-gate"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Start(ctx, wfSess.ID, runtime.AgentOptions{Workflow: json.RawMessage(wfJSON), MaxSteps: 2}); err != nil {
		t.Fatalf("start workflow run: %v", err)
	}
	var wfSummary hostapi.WorkflowView
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw, rerr := h.facade.Call(ctx, mkCC("q-wf"), hostapi.MethodWorkflowSummary, mustJSON(t, hostapi.WorkflowSummaryRequest{Scope: hostapi.Scope{WorkspaceID: h.WorkspaceID(), SessionID: wfSess.ID}}))
		if rerr == nil && json.Unmarshal(raw, &wfSummary) == nil && len(wfSummary.PendingGates) == 1 {
			execRaw, _ := h.facade.Call(ctx, mkCC("q-ex"), hostapi.MethodGetExecution, mustJSON(t, hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: h.WorkspaceID(), SessionID: wfSess.ID}}))
			var ex hostapi.RunView
			if json.Unmarshal(execRaw, &ex) == nil && !ex.ActiveHere {
				time.Sleep(25 * time.Millisecond)
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(wfSummary.PendingGates) != 1 {
		t.Fatalf("expected 1 pending workflow gate, got %+v", wfSummary)
	}
	h.facade.testPostEffectHook = func(method string) error {
		return errors.New("injected post-effect on " + method)
	}
	_, err = h.facade.Call(ctx, mkCC("cmd-wf-approve"), hostapi.MethodApproveWorkflowGate, mustJSON(t, hostapi.ApproveWorkflowGateRequest{
		Scope:            hostapi.Scope{WorkspaceID: h.WorkspaceID(), SessionID: wfSess.ID},
		WorkflowID:       wfSummary.WorkflowID,
		ActionID:         wfSummary.CurrentAction,
		GateID:           wfSummary.PendingGates[0].ID,
		ExpectedRevision: wfSummary.Revision,
		ExpectedRunID:    wfSummary.RunID,
		ExpectedRunEpoch: wfSummary.RunEpoch,
	}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("workflow.approveGate post-effect: got %v, want OUTCOME_UNKNOWN", err)
	}

	// 4. execution.stopRun post-effect error -> settled/outcome_unknown (on a live blocking run!).
	h.facade.testPostEffectHook = nil
	runSess, err := engine.NewSession(ctx, runtime.SessionOptions{Goal: "block-stop-run"})
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := sup.StartHostRun(ctx, runSess.ID, runtime.AgentOptions{}, nil, nil, nil)
	if err != nil {
		t.Fatalf("StartHostRun: %v", err)
	}
	select {
	case <-bp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("blocking run did not enter provider")
	}
	h.facade.testPostEffectHook = func(method string) error {
		return errors.New("injected post-effect on " + method)
	}
	_, err = h.facade.Call(ctx, mkCC("cmd-stop-run"), hostapi.MethodStopRun, mustJSON(t, hostapi.StopRunRequest{
		Scope:        hostapi.Scope{WorkspaceID: h.WorkspaceID(), SessionID: runSess.ID},
		RunID:        admitted.RunID,
		SessionEpoch: strconv.FormatInt(admitted.Epoch, 10),
	}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("execution.stopRun post-effect: got %v, want OUTCOME_UNKNOWN", err)
	}

	// 5. execution.stopSubtree post-effect error -> settled/outcome_unknown.
	_, err = h.facade.Call(ctx, mkCC("cmd-stop-subtree"), hostapi.MethodStopSubtree, mustJSON(t, hostapi.StopSubtreeRequest{
		Scope: sessScope,
		Targets: []hostapi.StopTarget{{
			SessionID:    sess.ID,
			RunID:        "run-fake-ended",
			SessionEpoch: "1",
		}},
	}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("execution.stopSubtree post-effect: got %v, want OUTCOME_UNKNOWN", err)
	}

	// 6. jobs.cancel post-effect error -> settled/outcome_unknown.
	h.facade.testPostEffectHook = nil
	job, err := engine.SubmitJob(ctx, runtime.JobRequest{SessionID: sess.ID, Command: "sleep 30", TimeoutSeconds: 30})
	if err != nil {
		t.Fatalf("SubmitJob: %v", err)
	}
	h.facade.testPostEffectHook = func(method string) error {
		return errors.New("injected post-effect on " + method)
	}
	_, err = h.facade.Call(ctx, mkCC("cmd-job-cancel"), hostapi.MethodCancelJob, mustJSON(t, hostapi.JobRequest{
		Scope: sessScope, JobID: job.ID,
	}))
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("jobs.cancel post-effect: got %v, want OUTCOME_UNKNOWN", err)
	}

	// 7. Workspace revocation during post-effect failure returns PERMISSION_DENIED with zero details!
	h.facade.testPostEffectHook = func(method string) error {
		gate.SetGrants(nil)
		return errors.New("post-effect failure concurrent with workspace revocation")
	}
	_, revErr := h.facade.Call(ctx, mkCC("cmd-rev-ws"), hostapi.MethodCreateSession, mustJSON(t, hostapi.CreateSessionRequest{
		Scope: wsScope, Goal: "revoked-ws-session",
	}))
	h.facade.testPostEffectHook = nil
	heRev, ok := hostapi.AsError(revErr)
	if !ok || heRev.Code != hostapi.CodePermissionDenied {
		t.Fatalf("workspace revocation during post-effect error: got %v, want PERMISSION_DENIED", revErr)
	}
	if len(heRev.Details) != 0 {
		t.Fatalf("workspace revoked response leaked details: %s", string(heRev.Details))
	}

	for _, cid := range []string{"cmd-checks-approve", "cmd-checks-accept", "cmd-wf-approve", "cmd-stop-run", "cmd-stop-subtree", "cmd-job-cancel"} {
		r, rerr := engine.GetHostReceipt(ctx, ns.Namespace, cid, "cli-f03-rem", h.WorkspaceID())
		if rerr != nil || r.Phase != session.HostReceiptSettled || r.Disposition != session.HostDispositionOutcomeUnknown {
			t.Fatalf("receipt %s = %+v err=%v, want settled/outcome_unknown", cid, r, rerr)
		}
	}
}

// The D-10 facade is tested with deterministic in-process providers. The
// fixture never invokes a real provider, shell, crash helper or sandbox.
type d10ReceiptProvider func(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error)

func (d10ReceiptProvider) Model() string { return "d10-receipt-fixture" }

func (p d10ReceiptProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	return p(ctx, req)
}

type d10ReceiptNamespace struct {
	owner, status string
	committed     int64
	pending       int64
}

// d10ReceiptContinuity represents the independent coordinator's public
// contract, not the daemon transport. Actual reservations, settlements,
// rotation, and GC are performed by the production facade and SQLite stores.
type d10ReceiptContinuity struct {
	workspace, store, incarnation string
	ns                            map[string]*d10ReceiptNamespace
}

func (d *d10ReceiptContinuity) Verify(_ context.Context, i WorkspaceContinuityInfo) (string, string, error) {
	n := d.ns[i.Namespace]
	if n == nil || i.WorkspaceID != d.workspace || i.StoreID != d.store || i.DBIncarnation != d.incarnation {
		return "", "", session.ErrHostNamespaceUnknown
	}
	if n.owner != i.PrincipalID {
		return "", "", session.ErrHostReceiptForbidden
	}
	if i.CurrentSeq != n.committed || n.pending != 0 {
		return "", "", errors.New("fixture continuity sequence mismatch")
	}
	return n.status, i.Namespace, nil
}

func (d *d10ReceiptContinuity) BeginReserve(ctx context.Context, i WorkspaceContinuityInfo) (int64, error) {
	status, _, err := d.Verify(ctx, i)
	if err != nil {
		return 0, err
	}
	if status != session.HostNamespaceActive {
		return 0, session.ErrHostNamespaceUnknown
	}
	n := d.ns[i.Namespace]
	n.pending = n.committed + 1
	return n.pending, nil
}

func (d *d10ReceiptContinuity) ConfirmReserve(_ context.Context, i WorkspaceContinuityInfo, seq int64) error {
	n := d.ns[i.Namespace]
	if n == nil || n.owner != i.PrincipalID || seq != n.pending || n.pending != n.committed+1 {
		return errors.New("fixture confirmation did not match reservation")
	}
	n.committed, n.pending = seq, 0
	return nil
}

func (d *d10ReceiptContinuity) AbortReserve(_ context.Context, i WorkspaceContinuityInfo, seq int64) {
	if n := d.ns[i.Namespace]; n != nil && n.owner == i.PrincipalID && n.pending == seq {
		n.pending = 0
	}
}

func (d *d10ReceiptContinuity) FilterRetiredNamespaces(_ context.Context, workspace string, ids []string) ([]string, error) {
	if workspace != d.workspace {
		return nil, session.ErrHostNamespaceUnknown
	}
	var retired []string
	for _, id := range ids {
		if n := d.ns[id]; n != nil && n.status == session.HostNamespaceRetired {
			retired = append(retired, id)
		}
	}
	return retired, nil
}

func TestP3CD10AuthorizationSurvivesGCAndIsConsumedOnce(t *testing.T) {
	for _, encodeFault := range []bool{false, true} {
		t.Run(strconv.FormatBool(encodeFault), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			home := t.TempDir()
			ws := t.TempDir()
			if canonical, err := filepath.EvalSymlinks(ws); err == nil {
				ws = canonical
			}
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			t.Setenv("LCX_COGNITION", "0")
			for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
				t.Setenv(name, "")
				os.Unsetenv(name)
			}
			dir := filepath.Join(home, "config", "lumencortex")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			doc := `{"trustedWorkspaces":[` + strconv.Quote(ws) + `],"model":"test/parent","agents":{"explore":{"models":[{"model":"test/child"}]}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"parent":{"modelID":"synthetic-parent"},"child":{"modelID":"synthetic-child"}}}}}`
			if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0o600); err != nil {
				t.Fatal(err)
			}

			parentFinish := make(chan struct{})
			childCalls := make(chan struct{}, 16)
			spawned := false
			parentProvider := d10ReceiptProvider(func(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if !spawned {
					spawned = true
					return protocol.ProviderResponse{
						Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
							ID: "synthetic-spawn", Name: "spawn_subagent", Arguments: json.RawMessage(`{"goal":"report a fixture observation"}`),
						}}}, FinishReason: "tool_calls",
					}, nil
				}
				select {
				case <-parentFinish:
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "parent settled"}, FinishReason: "stop"}, nil
				case <-ctx.Done():
					return protocol.ProviderResponse{}, ctx.Err()
				}
			})
			childProvider := d10ReceiptProvider(func(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				select {
				case childCalls <- struct{}{}:
				default:
					return protocol.ProviderResponse{}, errors.New("fixture dispatched too many child requests")
				}
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "fixture observed"}, FinishReason: "stop"}, nil
			})
			eng, err := runtime.Open(runtime.Options{Workspace: ws, RepoDir: t.TempDir(), DeferScheduler: true, ProviderFactory: func(m config.ResolvedModel) (protocol.Provider, error) {
				switch m.Ref {
				case "test/parent":
					return parentProvider, nil
				case "test/child":
					return childProvider, nil
				default:
					return nil, errors.New("unexpected fixture route")
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer eng.Close()
			supervisor, err := runtime.NewRunSupervisor(eng)
			if err != nil {
				t.Fatal(err)
			}
			defer supervisor.Close()
			f, err := NewWorkspaceFacade(FacadeConfig{Engine: eng, Supervisor: supervisor})
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()

			parent, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "seed the read-only child"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := supervisor.Start(ctx, parent.ID, runtime.AgentOptions{Policy: "read-only", MaxSteps: 4}); err != nil {
				t.Fatal(err)
			}
			waitTick := func() {
				t.Helper()
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(2 * time.Millisecond):
				}
			}
			var childID string
			for childID == "" {
				nodes, err := supervisor.SubagentTree(ctx, parent.ID)
				if err != nil || len(nodes) > 1 {
					t.Fatalf("expected one synthetic child: %+v err=%v", nodes, err)
				}
				if len(nodes) == 1 && nodes[0].Status == "completed" && !supervisor.Active(nodes[0].SessionID) {
					childID = nodes[0].SessionID
				} else {
					waitTick()
				}
			}
			close(parentFinish)
			for supervisor.Active(parent.ID) {
				waitTick()
			}
			if len(childCalls) != 1 {
				t.Fatalf("initial child made %d synthetic requests", len(childCalls))
			}
			peer, err := session.Open(eng.StateInfo().Path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			db := openRawSQLite(t, eng.StateInfo().Path)
			// Seed only the already-abandoned owner state after the real first
			// launch. Keep its immutable contract, epoch and answered envelope.
			if _, err := db.ExecContext(ctx, `UPDATE sessions SET status='running', final=NULL WHERE id=? AND status='completed'`, childID); err != nil {
				t.Fatal(err)
			}
			if _, err := peer.ReconcileNativeChild(ctx, parent.ID, childID); err != nil {
				t.Fatal(err)
			}
			before, err := eng.NativeChildSubject(ctx, parent.ID, childID)
			if err != nil || before.Status != "interrupted" || before.RunEpoch != 1 {
				t.Fatalf("first synthetic stale owner: %+v %v", before, err)
			}
			// Each fault uses the real SQLite recovery debit and advances the
			// generation. Reconcile the inactive owner without spawning workers.
			for i := range session.DefaultChildFaultRecoveries {
				n := strconv.Itoa(i)
				cmd := session.ChildRecoveryCommand{
					CommandID: "ordinary-fault-" + n, ParentID: parent.ID, ChildID: childID,
					RunID: before.RunID, Epoch: before.RunEpoch, Action: session.ChildResume,
				}
				hctx := session.WithHostRecovery(ctx, cmd)
				a, _, err := peer.AdmitChildRecovery(hctx, cmd, "abandoned-run-"+n)
				if err != nil {
					t.Fatal(err)
				}
				row, _, err := peer.BeginRun(hctx, childID, session.RunStart{RunID: a.RunID, Admission: &a, Recovery: &cmd})
				if err != nil || row.RunEpoch != before.RunEpoch+1 {
					t.Fatalf("fault %d failed to advance: %+v %v", i, row, err)
				}
				result, found, err := peer.ChildCommandResult(hctx, cmd)
				if err != nil || !found || !result.FaultDebit || result.Epoch != row.RunEpoch {
					t.Fatalf("fault %d lacked a real debit: %+v %t %v", i, result, found, err)
				}
				if _, err := peer.ReconcileNativeChild(ctx, parent.ID, childID); err != nil {
					t.Fatal(err)
				}
				before, err = eng.NativeChildSubject(ctx, parent.ID, childID)
				if err != nil || before.Status != "interrupted" {
					t.Fatalf("fault %d stale-owner proof: %+v %v", i, before, err)
				}
			}

			workspace := f.WorkspaceID()
			ccStore := &d10ReceiptContinuity{
				workspace: workspace, store: eng.HostReceiptStoreID(), incarnation: eng.StateInfo().DBIncarnation,
				ns: make(map[string]*d10ReceiptNamespace),
			}
			newNS := func(owner string) string {
				t.Helper()
				n, err := eng.EnsureActiveHostNamespace(ctx, owner, workspace)
				if err != nil {
					t.Fatal(err)
				}
				ccStore.ns[n.Namespace] = &d10ReceiptNamespace{owner: owner, status: session.HostNamespaceActive}
				return n.Namespace
			}
			rotate := func(old, owner string) string {
				t.Helper()
				n, err := eng.RotateHostNamespace(ctx, owner, workspace)
				if err != nil || n.Namespace == old || n.Namespace == "" {
					t.Fatalf("rotation: %+v %v", n, err)
				}
				ccStore.ns[old].status = session.HostNamespaceRetired
				ccStore.ns[n.Namespace] = &d10ReceiptNamespace{owner: owner, status: session.HostNamespaceActive}
				return n.Namespace
			}
			gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
			call := func(owner, ns, id, method string, req any) ([]byte, *hostapi.CommandReceipt, error) {
				t.Helper()
				cc := &CallContext{
					ClientID: owner, Principal: Principal{Name: owner}, Gate: gate,
					HostAPIMinor: 5, TransportKind: hostapi.TransportDaemon, WireProtocol: hostapi.WireProtocolVersion,
					HandshakeNamespace: ns, WorkspaceContinuity: ccStore, StrictGrantErrors: true,
					CommandMeta: &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id},
				}
				var out []byte
				var receipt *hostapi.CommandReceipt
				err := f.CallWithReceiptWriter(ctx, cc, method, mustJSON(t, req), func(b json.RawMessage, r *hostapi.CommandReceipt) error {
					out = append([]byte(nil), b...)
					receipt = r
					return nil
				})
				return out, receipt, err
			}
			old := newNS("owner")
			scope := hostapi.Scope{WorkspaceID: workspace, SessionID: childID}
			recover := hostapi.RecoveryChildRecoverRequest{
				Scope: scope, ParentID: parent.ID, RunID: before.RunID, RunEpoch: strconv.FormatInt(before.RunEpoch, 10),
				SubjectRevision: before.Revision, Action: "resume",
			}
			authorize := hostapi.RecoveryChildAuthorizeRequest{
				Scope: scope, ParentID: parent.ID, RunID: before.RunID, RunEpoch: recover.RunEpoch,
				SubjectRevision: before.Revision, Action: "resume",
			}
			checkStill := func() {
				t.Helper()
				now, err := eng.NativeChildSubject(ctx, parent.ID, childID)
				if err != nil || now != before || supervisor.Active(childID) || len(childCalls) != 1 {
					t.Fatalf("refusal or grant changed child: before=%+v after=%+v sends=%d err=%v", before, now, len(childCalls), err)
				}
			}
			if out, _, err := call("owner", old, "unapproved", hostapi.MethodRecoveryChildRecover, recover); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || len(out) != 0 {
				t.Fatalf("unapproved extra fault: %s %v", out, err)
			}
			checkStill()
			h1, pub, err := call("owner", old, "grant", hostapi.MethodRecoveryChildAuthorize, authorize)
			var grant hostapi.RecoveryChildAuthorizeResult
			if err != nil || pub == nil || pub.Phase != hostapi.PhaseSettled ||
				json.Unmarshal(h1, &grant) != nil || grant.Authorization.CommandNamespace != old ||
				grant.Authorization.CommandID != "grant" || grant.Decision != "recorded" {
				t.Fatalf("H1: %s %+v %v", h1, pub, err)
			}
			checkStill()

			// Create more retired clean receipts than this test's policy retains.
			// MaintainHostReceipts must demonstrably reclaim controls while H1 stays.
			for i := range 3 {
				_, _, err := call("owner", old, "clean-"+strconv.Itoa(i), hostapi.MethodCreateSession,
					hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: workspace}, Goal: "retired clean control"})
				if err != nil {
					t.Fatal(err)
				}
			}
			active := rotate(old, "owner")
			policy := eng.HostReceiptRetentionPolicy()
			policy.MaxRetiredReceipts = 0
			eng.SetHostReceiptRetentionPolicy(policy)
			gc, err := eng.MaintainHostReceipts(ctx)
			if err != nil || gc.DeletedRetiredReceipts < 3 {
				t.Fatalf("GC did not clean retired control receipts: %+v %v", gc, err)
			}
			h1Rec, err := eng.GetHostReceipt(ctx, old, "grant", "owner", workspace)
			if err != nil || h1Rec.SessionID != childID || h1Rec.RunID != before.RunID || h1Rec.RunEpoch != before.RunEpoch {
				t.Fatalf("H1 not retained with original subject while outstanding: %+v %v", h1Rec, err)
			}
			recover.Authorization = &grant.Authorization
			foreign := newNS("different-owner")
			if out, _, err := call("different-owner", foreign, "wrong-owner", hostapi.MethodRecoveryChildRecover, recover); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || len(out) != 0 {
				t.Fatalf("wrong H1 owner: %s %v", out, err)
			}
			checkStill()
			changed := recover
			changed.ConfirmWorktreeDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
			if out, _, err := call("owner", active, "wrong-digest", hostapi.MethodRecoveryChildRecover, changed); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || len(out) != 0 {
				t.Fatalf("different H1 digest: %s %v", out, err)
			}
			checkStill()

			// Small caps trigger maintenance inside every terminal receipt commit.
			// Use the ordinary cap for H2 so physical deletion can be attributed
			// to the explicit post-debit GC instead of the commit's automatic GC.
			if _, err := eng.GetHostReceipt(ctx, old, "grant", "owner", workspace); err != nil {
				t.Fatalf("negative H2 controls lost an outstanding grant: %v", err)
			}
			probePolicy := policy
			probePolicy.MaxRetiredReceipts = session.DefaultHostMaxRetiredReceipts
			eng.SetHostReceiptRetentionPolicy(probePolicy)

			encodedEvents := 0
			if encodeFault {
				f.testEncodeHook = func(method string, resp any) error {
					if method == hostapi.MethodRecoveryChildRecover {
						encodedEvents++
						return errors.New("fixture post-effect encode failure")
					}
					return nil
				}
			}
			h2, pub, err := call("owner", active, "resume", hostapi.MethodRecoveryChildRecover, recover)
			f.testEncodeHook = nil
			if encodeFault {
				if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || len(h2) != 0 || encodedEvents != 1 {
					t.Fatalf("post-effect failure: %s %v, hooks=%d", h2, err, encodedEvents)
				}
				row, err := eng.GetHostReceipt(ctx, active, "resume", "owner", workspace)
				if err != nil || row.Phase != session.HostReceiptSettled || row.Disposition != session.HostDispositionOutcomeUnknown {
					t.Fatalf("post-effect result was not durably uncertain: %+v %v", row, err)
				}
			} else {
				var result hostapi.RecoveryChildRecoverResult
				if err != nil || pub == nil || pub.Phase != hostapi.PhaseSettled || json.Unmarshal(h2, &result) != nil ||
					result.Result.ResultSessionID != childID || result.Result.ResultRunID == "" ||
					result.Result.ResultEpoch != strconv.FormatInt(before.RunEpoch+1, 10) || !result.Result.FaultDebit ||
					result.Result.Stage != "admitted" {
					t.Fatalf("H2: %s %+v %v", h2, pub, err)
				}
			}
			for supervisor.Active(childID) {
				waitTick()
			}
			after, err := eng.NativeChildSubject(ctx, parent.ID, childID)
			if err != nil || after.RunEpoch != before.RunEpoch+1 || after.RunID == before.RunID ||
				after.Status != "completed" || len(childCalls) != 2 {
				t.Fatalf("H2 did not resume exactly once: %+v %v sends=%d", after, err, len(childCalls))
			}
			if _, err := eng.GetHostReceipt(ctx, old, "grant", "owner", workspace); err != nil {
				t.Fatalf("H1 disappeared before the explicit post-debit GC: %v", err)
			}
			eng.SetHostReceiptRetentionPolicy(policy)
			gc, err = eng.MaintainHostReceipts(ctx)
			if err != nil || gc.DeletedRetiredReceipts == 0 {
				t.Fatalf("consumed H1 did not become reclaimable: %+v %v", gc, err)
			}
			// A missing retired receipt must not appear never executed to a caller.
			if _, err := eng.GetHostReceipt(ctx, old, "grant", "owner", workspace); !errors.Is(err, session.ErrHostNamespaceUnknown) {
				t.Fatalf("missing retired H1 must require reconciliation: %v", err)
			}
			var kept int
			if err := db.QueryRowContext(ctx, "SELECT count(*) FROM host_command_receipts WHERE namespace=? AND command_id=?", old, "grant").Scan(&kept); err != nil || kept != 0 {
				t.Fatalf("consumed H1 physical rows after explicit GC: %d, %v", kept, err)
			}

			if replay, _, err := call("owner", active, "resume", hostapi.MethodRecoveryChildRecover, recover); encodeFault &&
				(hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || len(replay) != 0) ||
				!encodeFault && (err != nil || string(replay) != string(h2)) {
				t.Fatalf("same H2 did not replay the durable disposition: %s %v", replay, err)
			}
			if out, _, err := call("owner", active, "different-H2", hostapi.MethodRecoveryChildRecover, recover); hostapi.CodeOf(err) != hostapi.CodeStaleEpoch || len(out) != 0 {
				t.Fatalf("different H2 reused consumed authorization: %s %v", out, err)
			}
			last, err := eng.NativeChildSubject(ctx, parent.ID, childID)
			if err != nil || last != after || len(childCalls) != 2 {
				t.Fatalf("replay/refusal dispatched another Run: %+v %v sends=%d", last, err, len(childCalls))
			}

		})
	}
}

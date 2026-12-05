package host_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/runtime"
)

// gateWorkflow waits at one human gate before any model request: its terminal action is already
// satisfied, so a run stops at the gate with zero provider calls.
const gateWorkflow = `{"id":"approval","facts":{"ready":true},"actions":{"done":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},"gates":[{"id":"ship","type":"human","fact":"approved","equals":true}]}}}`

// A client that was not granted the 1.1 approval capability is refused by its own negotiated view,
// before any request: the server never falls back to the 1.0 approval.
func TestV11ApprovalsRequireTheirCapability(t *testing.T) {
	h := newHarness(t, answer("unused"), harnessOptions{trusted: true, git: true,
		checks: `{"gate": {"kind": "test", "command": "exit 1"}}`})
	ctx := context.Background()
	handle, err := h.engine.NewSession(ctx, runtime.SessionOptions{Goal: "no grants"})
	if err != nil {
		t.Fatal(err)
	}
	// The grants are replaced before a client negotiates: the handshake then reports the 1.1 approval
	// capabilities as not permitted, and the client refuses without calling.
	h.server.SetGrants([]string{hostapi.CapChecksRead})
	restricted, err := hostclient.Dial(ctx, h.server, "restricted", "0")
	if err != nil {
		t.Fatal(err)
	}
	s := hostapi.SessionView{SessionID: handle.ID}
	if _, err := restricted.ApproveCurrentChecks(ctx, hostapi.ApproveCurrentChecksRequest{Scope: restricted.Workspace(), SetDigest: "sha256:00"}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("approveCurrent without its capability: %v", err)
	}
	if _, err := restricted.ChecksSessionView(ctx, s.SessionID); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("sessionView without its capability: %v", err)
	}
	if _, err := restricted.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{Scope: restricted.Session(s.SessionID)}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("acceptResult without its capability: %v", err)
	}
	if _, err := restricted.WorkflowSummary(ctx, s.SessionID); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("workflow.summary without its capability: %v", err)
	}
	if _, err := restricted.ApproveWorkflowGate(ctx, hostapi.ApproveWorkflowGateRequest{Scope: restricted.Session(s.SessionID)}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("workflow.approveGate without its capability: %v", err)
	}
}

// checks.approveCurrent approves exactly the generation the client was shown; a concurrent or stale
// approval is PRECONDITION_FAILED and nothing is approved twice, and checks.acceptResult records the
// check at the exact target it reported.
func TestChecksApprovalAndAcceptanceThroughTheClient(t *testing.T) {
	h := newHarness(t, answer("unused"), harnessOptions{trusted: true, git: true,
		checks: `{"gate": {"kind": "test", "command": "exit 1"}}`})
	ctx := context.Background()
	s := h.session("approve the gate")

	before, err := h.client.ChecksSessionView(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if before.Approved || len(before.Checks) != 1 || before.Checks[0].Approved || before.Checks[0].Acceptance != nil ||
		before.Checks[0].Refused != "spec_unapproved" || before.Env.Head == "" {
		t.Fatalf("an unapproved check offered an acceptance target: %+v", before)
	}
	setView, err := h.client.CheckApproval(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if setView.Approved || setView.ApprovalRevision != 0 {
		t.Fatalf("fixture: the set starts approved: %+v", setView)
	}

	if _, err := h.client.ApproveCurrentChecks(ctx, hostapi.ApproveCurrentChecksRequest{Scope: h.client.Workspace(),
		SetDigest: "sha256:00", ExpectedEpoch: setView.ApprovalRevision, ExpectedState: ""}); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("a foreign set digest: %v", err)
	}
	approved, err := h.client.ApproveCurrentChecks(ctx, hostapi.ApproveCurrentChecksRequest{Scope: h.client.Workspace(),
		SetDigest: setView.SetDigest, ExpectedEpoch: setView.ApprovalRevision, ExpectedState: ""})
	if err != nil {
		t.Fatal(err)
	}
	if !approved.Approved || approved.Epoch != 1 || approved.ApprovalRevision != 1 {
		t.Fatalf("the approval: %+v", approved)
	}
	// The generation was consumed: an approval naming it again has no winner.
	if _, err := h.client.ApproveCurrentChecks(ctx, hostapi.ApproveCurrentChecksRequest{Scope: h.client.Workspace(),
		SetDigest: setView.SetDigest, ExpectedEpoch: setView.ApprovalRevision, ExpectedState: ""}); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("a second approval of one generation: %v", err)
	}

	after, err := h.client.ChecksSessionView(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Approved || after.Epoch != 1 || after.ApprovalRevision != 1 || after.Checks[0].Acceptance == nil {
		t.Fatalf("the approved session view: %+v", after)
	}
	target := after.Checks[0].Acceptance

	if _, err := h.client.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{Scope: h.client.Session(s.SessionID),
		CheckID: after.Checks[0].ID, ExpectedSpecDigest: target.SpecDigest, ExpectedApprovalEpoch: target.ApprovalEpoch,
		ExpectedFingerprint: "elsewhere"}); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("a foreign fingerprint: %v", err)
	}
	accepted, err := h.client.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{Scope: h.client.Session(s.SessionID),
		CheckID: after.Checks[0].ID, ExpectedSpecDigest: target.SpecDigest, ExpectedApprovalEpoch: target.ApprovalEpoch,
		ExpectedFingerprint: target.Fingerprint, DecisionRef: "decision-1"})
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Status != "passed" || accepted.Provenance != "human:desktop-test" || accepted.Fingerprint != target.Fingerprint {
		t.Fatalf("the acceptance: %+v", accepted)
	}
	final, err := h.client.ChecksSessionView(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !final.Checks[0].Satisfied || final.Checks[0].Newest == nil || final.Checks[0].Newest.Seq != accepted.Seq {
		t.Fatalf("the accepted check is not satisfied: %+v", final.Checks[0])
	}
	if h.provider.calls.Load() != 0 {
		t.Fatalf("approval paths made %d model requests", h.provider.calls.Load())
	}
}

// workflow.summary reports the gate identity and the preconditions an approval names; approveGate
// decides it only for that state, writes the next Task State revision, and leaves the session
// waiting_gate with zero model requests.
func TestWorkflowGateApprovalThroughTheClient(t *testing.T) {
	h := newHarness(t, answer("must not run"), harnessOptions{trusted: true})
	ctx := context.Background()
	s := h.session("wait at the gate")
	if _, err := h.supervisor.Start(ctx, s.SessionID, runtime.AgentOptions{Workflow: json.RawMessage(gateWorkflow), MaxSteps: 2}); err != nil {
		t.Fatalf("run to the gate: %v", err)
	}
	// The supervisor settles the run before it releases the run lock: wait until execution.get reports no
	// active run here, which is exactly the state a gate approval requires.
	deadline := time.Now().Add(20 * time.Second)
	for {
		exec, err := h.client.GetExecution(ctx, s.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		if !exec.ActiveHere {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the gated run never became idle")
		}
		time.Sleep(10 * time.Millisecond)
	}
	view, err := h.client.WorkflowSummary(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Present || view.WorkflowID != "approval" || view.CurrentAction != "done" || len(view.WaitingGates) != 1 ||
		view.WaitingGates[0].ID != "ship" || !view.WaitingGates[0].WaitingForApproval || view.WorkflowStatus != "waiting_gate" || view.Revision == "" {
		t.Fatalf("the gate view: %+v", view)
	}
	statusBefore := view.SessionStatus
	req := hostapi.ApproveWorkflowGateRequest{Scope: h.client.Session(s.SessionID), WorkflowID: view.WorkflowID,
		ActionID: view.CurrentAction, GateID: "ship", ExpectedRevision: view.Revision, ExpectedRunID: view.RunID,
		ExpectedRunEpoch: view.RunEpoch}
	if _, err := h.client.ApproveWorkflowGate(ctx, func() hostapi.ApproveWorkflowGateRequest { r := req; r.ExpectedRevision = "tv999"; return r }()); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("a foreign revision: %v", err)
	}
	if _, err := h.client.ApproveWorkflowGate(ctx, func() hostapi.ApproveWorkflowGateRequest { r := req; r.ExpectedRunID = "run-other"; return r }()); hostapi.CodeOf(err) != hostapi.CodeStaleEpoch {
		t.Fatalf("a foreign run: %v", err)
	}
	approved, err := h.client.ApproveWorkflowGate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Revision == view.Revision || approved.SessionStatus != statusBefore || len(approved.PendingGates) != 0 {
		t.Fatalf("the approved view: %+v", approved)
	}
	if h.provider.calls.Load() != 0 {
		t.Fatalf("the gate path made %d model requests", h.provider.calls.Load())
	}
	// The gate is decided: the same view cannot decide it again.
	if _, err := h.client.ApproveWorkflowGate(ctx, hostapi.ApproveWorkflowGateRequest{Scope: h.client.Session(s.SessionID),
		WorkflowID: approved.WorkflowID, ActionID: approved.CurrentAction, GateID: "ship", ExpectedRevision: approved.Revision,
		ExpectedRunID: approved.RunID, ExpectedRunEpoch: approved.RunEpoch}); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("a decided gate: %v", err)
	}
}

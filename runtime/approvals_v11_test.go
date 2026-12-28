package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// The approval of a check set is bound to the generation the host read: of two approvals naming the
// same generation exactly one commits, and the other writes nothing.
func TestApproveCurrentChecksCommitsOneGeneration(t *testing.T) {
	engine, _ := trustedProject(t, `{"gate": {"kind": "test", "command": "exit 1"}}`, false)
	ctx := context.Background()
	state := approvalState(t, engine)
	if state.ApprovalRevision != 0 || state.Approved {
		t.Fatalf("fixture: the project starts approved or with a revision: %+v", state)
	}
	req := ApproveChecksCurrentRequest{SetDigest: state.SetDigest, ExpectedEpoch: state.ApprovalRevision,
		ExpectedState: "", ApprovedBy: ApprovedByUser, Actor: "desktop-user"}
	first, err := engine.PrepareCheckSetApproval(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := engine.PrepareCheckSetApproval(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Commit(ctx); err != nil {
		t.Fatalf("the first approval: %v", err)
	}
	if _, err := second.Commit(ctx); !errors.Is(err, ErrApprovalStale) {
		t.Fatalf("the second approval of one generation: %v, want ErrApprovalStale", err)
	}
	after := approvalState(t, engine)
	if !after.Approved || after.Epoch != 1 || after.ApprovalRevision != 1 {
		t.Fatalf("after one winner: %+v", after)
	}
}

// A request whose digest is not the current set is refused before anything is written.
func TestApproveCurrentChecksRefusesAChangedSet(t *testing.T) {
	engine, _ := trustedProject(t, `{"gate": {"kind": "test", "command": "exit 1"}}`, false)
	ctx := context.Background()
	if _, err := engine.PrepareCheckSetApproval(ctx, ApproveChecksCurrentRequest{SetDigest: "sha256:00",
		ExpectedEpoch: 0, ExpectedState: "", ApprovedBy: ApprovedByUser, Actor: "desktop-user"}); !errors.Is(err, ErrApprovalStale) {
		t.Fatalf("a foreign digest: %v", err)
	}
	if got := approvalState(t, engine); got.Approved {
		t.Fatalf("a refused approval wrote: %+v", got)
	}
}

// A revoked approval's generation is still nameable: the host approves the current set under the next
// epoch, and an approval naming the pre-revocation state is refused.
func TestApproveCurrentChecksNamesTheRevokedGeneration(t *testing.T) {
	engine, _ := trustedProject(t, `{"gate": {"kind": "test", "command": "exit 1"}}`, false)
	ctx := context.Background()
	approveChecks(t, engine)
	if _, err := engine.RevokeApproval(ctx, RevokeApprovalRequest{Kind: RevokeChecks}); err != nil {
		t.Fatal(err)
	}
	state := approvalState(t, engine)
	if state.Approved || state.ApprovalRevision != 1 || state.Previous == nil || state.Previous.State != session.ApprovalRevoked {
		t.Fatalf("fixture: %+v", state)
	}
	if _, err := engine.PrepareCheckSetApproval(ctx, ApproveChecksCurrentRequest{SetDigest: state.SetDigest,
		ExpectedEpoch: 1, ExpectedState: session.ApprovalActive, ApprovedBy: ApprovedByUser, Actor: "desktop-user"}); !errors.Is(err, ErrApprovalStale) {
		t.Fatalf("the pre-revocation state: %v", err)
	}
	prepared, err := engine.PrepareCheckSetApproval(ctx, ApproveChecksCurrentRequest{SetDigest: state.SetDigest,
		ExpectedEpoch: 1, ExpectedState: session.ApprovalRevoked, ApprovedBy: ApprovedByUser, Actor: "desktop-user"})
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := prepared.Commit(ctx)
	if err != nil || epoch != 2 {
		t.Fatalf("approval after revocation: epoch=%d err=%v", epoch, err)
	}
	if got := approvalState(t, engine); !got.Approved || got.Epoch != 2 || got.ApprovalRevision != 2 {
		t.Fatalf("after re-approval: %+v", got)
	}
}

// The legacy approval names the generation it read itself, so a revocation that lands between its read
// and its write refuses instead of being silently replaced.
func TestLegacyApproveChecksCannotReplaceARevocation(t *testing.T) {
	engine, _ := trustedProject(t, `{"gate": {"kind": "test", "command": "exit 1"}}`, false)
	ctx := context.Background()
	approveChecks(t, engine)
	prepared, err := engine.PrepareLegacyCheckSetApproval(ctx, ApproveChecksRequest{SetDigest: approvalState(t, engine).SetDigest,
		ApprovedBy: ApprovedByUser, Actor: "test-user"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.RevokeApproval(ctx, RevokeApprovalRequest{Kind: RevokeChecks}); err != nil {
		t.Fatal(err)
	}
	if _, err := prepared.Commit(ctx); !errors.Is(err, ErrApprovalStale) {
		t.Fatalf("approval prepared before a revocation: %v", err)
	}
}

// An acceptance is bound to the definition, approval epoch and workspace fingerprint the person saw. It
// is written only when all three still hold, and it writes one human result row, no Task State version
// and no approval.
func TestAcceptCheckResultIsBoundToTheTarget(t *testing.T) {
	engine, root := trustedProject(t, `{"gate": {"kind": "test", "command": "exit 1"}}`, false)
	ctx := context.Background()
	approveChecks(t, engine)
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "accept the gate"})
	if err != nil {
		t.Fatal(err)
	}
	version, err := engine.TaskState(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	info, err := engine.SessionChecks(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Checks) != 1 || info.Checks[0].Acceptance == nil {
		t.Fatalf("fixture: no acceptance target %+v", info)
	}
	check := info.Checks[0]
	req := AcceptCheckRequest{SessionID: handle.ID, CheckID: check.Spec.ID, ExpectedSpecDigest: check.SpecDigest,
		ExpectedApprovalEpoch: check.Acceptance.ApprovalEpoch, ExpectedFingerprint: check.Acceptance.Fingerprint,
		Actor: "desktop-user", DecisionRef: "decision-1"}
	prepared, err := engine.PrepareCheckAcceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	result, err := prepared.Commit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "passed" || !strings.HasPrefix(result.Provenance, "human:desktop-user") ||
		result.Fingerprint != check.Acceptance.Fingerprint || result.SpecDigest != check.SpecDigest ||
		result.ApprovalEpoch != check.Acceptance.ApprovalEpoch {
		t.Fatalf("the recorded acceptance: %+v", result)
	}
	fresh, err := engine.SessionChecks(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !fresh.Checks[0].Satisfied {
		t.Fatalf("accepted but not satisfied: %+v", fresh.Checks[0])
	}
	// Acceptance is evidence, not resolution: no Task State version and no approval changed.
	if got, err := engine.TaskState(ctx, handle.ID); err != nil || got.Version != version.Version {
		t.Fatalf("the acceptance wrote Task State: before=%d after=%d err=%v", version.Version, got.Version, err)
	}
	if state := approvalState(t, engine); !state.Approved || state.ApprovalRevision != 1 {
		t.Fatalf("the acceptance changed the approval: %+v", state)
	}

	// A target the person did not see is refused without a row.
	if _, err := engine.PrepareCheckAcceptance(ctx, AcceptCheckRequest{SessionID: handle.ID, CheckID: check.Spec.ID,
		ExpectedSpecDigest: check.SpecDigest, ExpectedApprovalEpoch: check.Acceptance.ApprovalEpoch,
		ExpectedFingerprint: "elsewhere", Actor: "desktop-user"}); !errors.Is(err, ErrAcceptanceStale) {
		t.Fatalf("a foreign fingerprint: %v", err)
	}
	for _, wrong := range []AcceptCheckRequest{
		{SessionID: handle.ID, CheckID: check.Spec.ID, ExpectedSpecDigest: "sha256:00", ExpectedApprovalEpoch: check.Acceptance.ApprovalEpoch, ExpectedFingerprint: check.Acceptance.Fingerprint, Actor: "desktop-user"},
		{SessionID: handle.ID, CheckID: check.Spec.ID, ExpectedSpecDigest: check.SpecDigest, ExpectedApprovalEpoch: 99, ExpectedFingerprint: check.Acceptance.Fingerprint, Actor: "desktop-user"},
	} {
		if _, err := engine.PrepareCheckAcceptance(ctx, wrong); !errors.Is(err, ErrApprovalStale) {
			t.Fatalf("a foreign definition: %v", err)
		}
	}
	rows, err := engine.CheckResults(ctx, handle.ID, -1, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("the refused acceptances wrote rows: %d %v", len(rows), err)
	}

	// The workspace moving between prepare and commit refuses the write: the row would have covered
	// content the person did not see.
	moved, err := engine.PrepareCheckAcceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root+"/README.txt", "changed after the person looked\n")
	if _, err := moved.Commit(ctx); !errors.Is(err, ErrAcceptanceStale) {
		t.Fatalf("acceptance after a workspace change: %v", err)
	}
	if rows, err := engine.CheckResults(ctx, handle.ID, -1, 0); err != nil || len(rows) != 1 {
		t.Fatalf("the moved acceptance wrote a row: %d %v", len(rows), err)
	}
}

// A check whose definition is not approved has no acceptance target, and acceptance refuses with
// ErrSpecUnapproved: accepting a result never approves the definition that produced it.
func TestAcceptCheckResultRefusesAnUnapprovedDefinition(t *testing.T) {
	engine, _ := trustedProject(t, `{"gate": {"kind": "test", "command": "exit 1"}}`, false)
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "unapproved"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := engine.SessionChecks(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Checks) != 1 || info.Checks[0].Approved || info.Checks[0].Acceptance != nil || info.Checks[0].Refused != AcceptanceRefusedSpecUnapproved {
		t.Fatalf("an unapproved check offered an acceptance target: %+v", info.Checks)
	}
	if _, err := engine.PrepareCheckAcceptance(ctx, AcceptCheckRequest{SessionID: handle.ID, CheckID: info.Checks[0].Spec.ID,
		ExpectedSpecDigest: info.Checks[0].SpecDigest, ExpectedApprovalEpoch: 0,
		ExpectedFingerprint: "sha256:00", Actor: "desktop-user"}); !errors.Is(err, ErrSpecUnapproved) {
		t.Fatalf("an unapproved acceptance: %v", err)
	}
	if state := approvalState(t, engine); state.Approved {
		t.Fatalf("the refused acceptance approved the set: %+v", state)
	}
}

func TestWorkflowToolCannotGrantHumanApproval(t *testing.T) {
	e := openTestEngine(t)
	ctx := t.Context()
	id := newTestSession(t, e, "inspect the directory before approval").ID
	wf := []byte(`{"id":"ship","actions":{"review":{"terminal":true,"allowedTools":["list_dir"],
		"outcomes":[{"when":{"tool":"list_dir","ok":true},"set":{"ready":true,"approved":true}},
			{"when":{"tool":"bash"},"set":{"ready":false}}],
		"completeWhen":{"fact":"ready"},"gates":[{"id":"release","type":"human","fact":"approved"}]}}}`)
	batch := toolCallResponse("inspect", "list_dir", `{"path":"."}`)
	batch.Message.ToolCalls = append(batch.Message.ToolCalls, toolCallResponse("refused", "bash", `{"command":"true"}`).Message.ToolCalls...)
	p := &notebookProvider{responses: []protocol.ProviderResponse{batch, finalResponse("unapproved")}}
	result, err := e.runAgentWith(ctx, id, p, AgentOptions{Workflow: wf, MaxSteps: 3})
	if err != nil || result.Status != "waiting_gate" || len(p.requests) != 1 || result.Spend.ToolCalls != 1 {
		t.Fatalf("tool or refused sibling changed the gate: %+v %v", result, err)
	}
	view, err := e.SessionWorkflow(ctx, id)
	if err != nil || view.CanFinish || len(view.WaitingGates) != 1 || view.WaitingGates[0].ID != "release" {
		t.Fatalf("gate after reload: %+v %v", view, err)
	}
	if _, err := e.ApproveWorkflowGate(ctx, id, "release", "owner"); err != nil {
		t.Fatal(err)
	}
	view, err = e.SessionWorkflow(ctx, id)
	if err != nil || !view.CanFinish || len(view.PendingGates) != 0 {
		t.Fatalf("explicit approval lost: %+v %v", view, err)
	}
}

// A human gate is decided only while the Task State revision, workflow, action and run identity the
// client names still hold, and only while the gate is still pending. The approval writes the next Task
// State version and leaves the session waiting_gate: it starts no model.
func TestApproveWorkflowGateIsBoundToTheShownRevision(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	handle := waitingGateSession(t, engine)

	view, err := engine.SessionWorkflow(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Present || view.WorkflowID != "approval" || view.CurrentAction != "done" || len(view.WaitingGates) != 1 ||
		view.WaitingGates[0].ID != "ship" || view.WaitingGates[0].Type != "human" {
		t.Fatalf("the gate view: %+v", view)
	}
	if view.SessionStatus != "waiting_gate" {
		t.Fatalf("fixture status %q", view.SessionStatus)
	}

	for _, wrong := range []WorkflowGatePreconditions{
		{WorkflowID: "approval", Action: "done", Revision: view.Revision + 1, RunID: view.RunID, RunEpoch: view.RunEpoch},
		{WorkflowID: "other", Action: "done", Revision: view.Revision, RunID: view.RunID, RunEpoch: view.RunEpoch},
		{WorkflowID: "approval", Action: "other", Revision: view.Revision, RunID: view.RunID, RunEpoch: view.RunEpoch},
		{WorkflowID: "approval", Action: "done", Revision: view.Revision, RunID: "run-other", RunEpoch: view.RunEpoch},
		{WorkflowID: "approval", Action: "done", Revision: view.Revision, RunID: view.RunID, RunEpoch: view.RunEpoch + 1},
	} {
		if _, err := engine.PrepareWorkflowGateApproval(ctx, WorkflowGateApproval{SessionID: handle.ID, GateID: "ship",
			Actor: "alice", Preconditions: &wrong}); err == nil {
			t.Fatalf("a foreign precondition was accepted: %+v", wrong)
		}
	}
	if _, err := engine.PrepareWorkflowGateApproval(ctx, WorkflowGateApproval{SessionID: handle.ID, GateID: "nope", Actor: "alice"}); !errors.Is(err, ErrUnknownWorkflowGate) {
		t.Fatalf("an unknown gate: %v", err)
	}

	ready, err := engine.PrepareWorkflowGateApproval(ctx, WorkflowGateApproval{SessionID: handle.ID, GateID: "ship",
		Actor: "alice", Preconditions: &WorkflowGatePreconditions{WorkflowID: view.WorkflowID, Action: view.CurrentAction,
			Revision: view.Revision, RunID: view.RunID, RunEpoch: view.RunEpoch}})
	if err != nil {
		t.Fatal(err)
	}
	// The run lock this approval holds is the single winner: a second approval of the same state waits for
	// no one.
	if _, err := engine.PrepareWorkflowGateApproval(ctx, WorkflowGateApproval{SessionID: handle.ID, GateID: "ship",
		Actor: "bob", Preconditions: &WorkflowGatePreconditions{WorkflowID: view.WorkflowID, Action: view.CurrentAction,
			Revision: view.Revision, RunID: view.RunID, RunEpoch: view.RunEpoch}}); !errors.Is(err, ErrRunHeld) {
		t.Fatalf("a concurrent approval while the lock is held: %v", err)
	}
	after, err := ready.Commit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ready.After(ctx)
	if after.Revision != view.Revision+1 || after.SessionStatus != "waiting_gate" ||
		len(after.PendingGates) != 0 || after.RunID != view.RunID || after.RunEpoch != view.RunEpoch {
		t.Fatalf("the approved view: %+v", after)
	}
	// The gate is decided now: the same view cannot approve it again.
	if _, err := engine.PrepareWorkflowGateApproval(ctx, WorkflowGateApproval{SessionID: handle.ID, GateID: "ship",
		Actor: "bob", Preconditions: &WorkflowGatePreconditions{WorkflowID: after.WorkflowID, Action: after.CurrentAction,
			Revision: after.Revision, RunID: after.RunID, RunEpoch: after.RunEpoch}}); !errors.Is(err, ErrWorkflowGateNotPending) {
		t.Fatalf("a decided gate: %v", err)
	}
}

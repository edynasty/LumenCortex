package backend

// Host-boundary behaviour fixtures for approval and permission decisions (docs/desktop-2.0/
// host-integration/BASELINE.md, fixtures APR-01, PERM-01, PERM-02). They run the Desktop adapter
// against the real Core Engine, RunSupervisor and SQLite store with a scripted local provider. Every
// fixture here is INVARIANT: the decision is Core's, and both the Embedded Adapter and the Daemon
// Client must keep the observable result.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type gateSummary struct {
	Status       string `json:"status"`
	PendingGates []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"pendingGates"`
}

func decodeGateSummary(t *testing.T, value any) gateSummary {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var summary gateSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatalf("workflow summary %s: %v", raw, err)
	}
	return summary
}

func waitRunReleased(t *testing.T, r *Runtime, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		state, err := r.State(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		active := false
		for _, run := range state.ActiveRuns {
			active = active || run.SessionID == sessionID
		}
		if !active {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("session %s still has an active run", sessionID)
}

// TestHostBaseline_APR01_HumanGateWaitsForApproval: a run whose workflow carries a human gate stops in
// waiting_gate before any model request; the gate is listed as pending; approving it from the summary
// the page read (actor "desktop-user") leaves no pending human gate; the next Start completes the
// session. Approving an unknown gate, or from a summary of another Task State revision (DT-04c), is
// refused and changes nothing. This is the approval path of the conversation card
// and the inbox (frontend/src/lib/workflow-gate.ts).
func TestHostBaseline_APR01_HumanGateWaitsForApproval(t *testing.T) {
	configPath := useConfigDir(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		replyText(w, "migration applied")
	}))
	defer server.Close()
	writeTestCatalog(t, configPath, server.URL+"/v1", "test/a")
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()

	session, err := r.CreateSession(ctx, "apply the migration")
	if err != nil {
		t.Fatal(err)
	}
	workflow := []byte(`{"version": 1, "id": "baseline-gate", "title": "Baseline migration", "entry": "apply",
		"facts": {"ready": true},
		"actions": {"apply": {"title": "Apply migration", "terminal": true,
			"completeWhen": {"fact": "ready", "equals": true},
			"gates": [{"id": "apply-0007", "type": "human", "title": "Apply migration 0007", "fact": "approved", "equals": true}]}}}`)
	r.mu.RLock()
	supervisor := r.supervisor
	r.mu.RUnlock()
	opts := agentOptionsFor(AgentConfig{MaxSteps: 4}, nil, "")
	opts.Workflow = workflow
	if _, err := supervisor.Start(ctx, session.ID, opts); err != nil {
		t.Fatal(err)
	}
	waitRunReleased(t, r, session.ID)
	waiting := waitStatus(t, r, session.ID, "waiting_gate")
	if requests.Load() != 0 {
		t.Fatalf("a gated run made %d model requests before approval", requests.Load())
	}
	summary, err := r.WorkflowSummary(ctx, session.ID)
	if err != nil || summary == nil {
		t.Fatalf("workflow summary = %v, %v", summary, err)
	}
	pending := decodeGateSummary(t, summary)
	if len(pending.PendingGates) != 1 || pending.PendingGates[0].ID != "apply-0007" || pending.PendingGates[0].Type != "human" {
		t.Fatalf("session %s (%s) lists pending gates %+v, want the one human gate apply-0007", session.ID, waiting.Status, pending.PendingGates)
	}

	if _, err := r.ApproveWorkflowGate(ctx, session.ID, "no-such-gate", *summary); err == nil {
		t.Fatal("approving an unknown gate succeeded")
	}
	if again := decodeGateSummary(t, mustSummary(t, r, session.ID)); len(again.PendingGates) != 1 {
		t.Fatalf("a refused approval changed the pending gates to %+v", again.PendingGates)
	}
	// The approval names the state the person was shown: a summary of another Task State revision is
	// refused and changes nothing (the page then reads the summary again).
	stale := *summary
	stale.Revision = "tv999999"
	if _, err := r.ApproveWorkflowGate(ctx, session.ID, "apply-0007", stale); err == nil {
		t.Fatal("approving from a stale summary succeeded")
	}
	if again := decodeGateSummary(t, mustSummary(t, r, session.ID)); len(again.PendingGates) != 1 {
		t.Fatalf("a stale approval changed the pending gates to %+v", again.PendingGates)
	}

	approved, err := r.ApproveWorkflowGate(ctx, session.ID, "apply-0007", *summary)
	if err != nil {
		t.Fatal(err)
	}
	for _, gate := range decodeGateSummary(t, approved).PendingGates {
		if gate.Type == "human" {
			t.Fatalf("after approval a human gate is still pending: %+v", gate)
		}
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, r, session.ID, "completed")
}

func mustSummary(t *testing.T, r *Runtime, sessionID string) any {
	t.Helper()
	summary, err := r.WorkflowSummary(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return summary
}

// TestHostBaseline_PERM01_DisabledToolIsNotRun: a tool the user disabled in Settings (tool permissions)
// is never executed: the model asks for write_file, Core withholds it, the file is not written, and the
// run still ends on the model's reply. The page holds no permission logic of its own; it only saves the
// list (SaveToolPermissions).
func TestHostBaseline_PERM01_DisabledToolIsNotRun(t *testing.T) {
	configPath := useConfigDir(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			replyToolCall(w, "w", "write_file", `{"path":"denied.txt","content":"must not exist\n"}`)
			return
		}
		replyText(w, "could not write")
	}))
	defer server.Close()
	writeTestCatalog(t, configPath, server.URL+"/v1", "test/a")
	workspace := canonicalDir(t)
	r := openRuntime(t, workspace)
	ctx := context.Background()
	if _, err := r.SaveToolPermissions(ToolPermissions{Disabled: []string{"write_file"}}); err != nil {
		t.Fatal(err)
	}
	session, err := r.CreateSession(ctx, "write denied.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitRunReleased(t, r, session.ID)
	if requests.Load() < 2 {
		t.Fatalf("the run made %d model requests; the tool call was never answered", requests.Load())
	}
	if _, err := os.Stat(filepath.Join(workspace, "denied.txt")); !os.IsNotExist(err) {
		t.Fatalf("a disabled tool wrote its file (stat err %v)", err)
	}
	current, err := r.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status == "running" {
		t.Fatalf("session still running after its run was released")
	}
}

// TestHostBaseline_PERM02_ReadOnlyPolicyRefusesWrites: the read-only policy the composer offers is
// enforced by Core: a write_file the model asks for is refused and the file is not written.
func TestHostBaseline_PERM02_ReadOnlyPolicyRefusesWrites(t *testing.T) {
	configPath := useConfigDir(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			replyToolCall(w, "w", "write_file", `{"path":"readonly.txt","content":"must not exist\n"}`)
			return
		}
		replyText(w, "read-only")
	}))
	defer server.Close()
	writeTestCatalog(t, configPath, server.URL+"/v1", "test/a")
	workspace := canonicalDir(t)
	r := openRuntime(t, workspace)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "write readonly.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitRunReleased(t, r, session.ID)
	if requests.Load() < 2 {
		t.Fatalf("the run made %d model requests; the tool call was never answered", requests.Load())
	}
	if _, err := os.Stat(filepath.Join(workspace, "readonly.txt")); !os.IsNotExist(err) {
		t.Fatalf("the read-only policy let write_file run (stat err %v)", err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "no-such-policy", MaxSteps: 4}); err == nil || !strings.Contains(err.Error(), "polic") {
		t.Fatalf("an unknown policy was accepted (err %v)", err)
	}
}

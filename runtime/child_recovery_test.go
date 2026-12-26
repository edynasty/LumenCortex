package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Reserve through the production contract and first-start boundary. This
// fixture intentionally does not model a parent tool dispatch.
func recoveryReadChild(t *testing.T, ctrl *subagentController, goal string) string {
	t.Helper()
	ctx := context.Background()
	e := ctrl.supervisor.engine
	opts := ctrl.childOptions("test/b0", "explore")
	edge := session.Relation{ParentSessionID: ctrl.parentID, Kind: RelationSubagent}
	var err error
	edge.Launch, err = e.snapshotChildLaunch(ctx, edge, "explore", opts, SessionRuntime{Path: e.workspace, Kind: RuntimeLocal})
	if err != nil {
		t.Fatal(err)
	}
	h, err := e.createLinkedSession(ctx, SessionOptions{Goal: goal, Metadata: map[string]any{session.MetadataKeySubagent: map[string]string{"parentSessionId": ctrl.parentID, "mode": "read-only"}}}, &edge)
	if err != nil {
		t.Fatal(err)
	}
	opts.Deadline = edge.Launch.Deadline
	if _, err := ctrl.supervisor.Start(ctx, h.ID, opts); err != nil {
		t.Fatal(err)
	}
	return h.ID
}

// Each fake call is an actual Core envelope/tool dispatch. After reopening the
// Engine the original tool result must be in the transcript exactly once.
func TestHostChildRecoveryReopenWithoutToolReplay(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	t.Cleanup(func() { s.Close(); _ = e.Close() })
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("observed", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, p)
	ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
	id := recoveryReadChild(t, &ctrl, "inventory once")
	waitInactive(t, s, id)
	old, err := e.store.Get(ctx, id)
	if err != nil || old.Status != "interrupted" || p.requests != 1 {
		t.Fatalf("first run: %+v; requests %d, %v", old, p.requests, err)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	peer, sup := openTaskEngine(t, root)
	defer peer.Close()
	defer sup.Close()
	after := &recordingProvider{final: "done"}
	bindRef(peer, "b0", after)
	cmd := ChildRecoveryCommand{ParentID: parent, ChildID: id, CommandID: "host-resume", RunID: old.CurrentRunID, Epoch: old.RunEpoch, Action: ChildResume}
	if _, err := sup.Start(ctx, id, AgentOptions{}); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("ordinary Start bypassed recovery: %v", err)
	}
	r, err := sup.RecoverNativeChild(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, sup, id)
	if r.SessionID != id || r.Epoch != 2 || r.RunID == old.CurrentRunID || r.FaultDebit || len(after.requests) != 1 {
		t.Fatalf("resumed %+v calls=%d", r, len(after.requests))
	}
	var pairs int
	for _, m := range after.requests[0].Messages {
		if m.Role == "tool" && m.ToolCallID == "observed" {
			pairs++
		}
	}
	if pairs != 1 {
		t.Fatalf("resume sent %d recorded results for original tool", pairs)
	}
	r2, err := sup.RecoverNativeChild(ctx, cmd)
	if err != nil || r2 != r || len(after.requests) != 1 {
		t.Fatalf("duplicate replay: %+v %v", r2, err)
	}
	cmd.CommandID, cmd.RunID, cmd.Epoch = "done", r.RunID, r.Epoch
	if _, err := sup.RecoverNativeChild(ctx, cmd); !errors.Is(err, session.ErrInvalidTransition) {
		t.Fatalf("completed child resumed: %v", err)
	}
	cmd.Action, cmd.CommandID = ChildReexplore, "new-identity"
	next, err := sup.RecoverNativeChild(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, sup, next.SessionID)
	if next.SessionID == id || next.Epoch != 1 || len(after.requests) != 2 {
		t.Fatalf("replacement %+v calls=%d", next, len(after.requests))
	}
	for _, m := range after.requests[1].Messages {
		if m.ToolCallID == "observed" {
			t.Fatal("copied predecessor transcript to new identity")
		}
	}
	repeat, err := sup.RecoverNativeChild(ctx, cmd)
	if err != nil || repeat != next || len(after.requests) != 2 {
		t.Fatalf("duplicate spawned a second successor %+v %v", repeat, err)
	}
}

// A workspace policy can be relaxed after reservation. The gateway survives
// recovery, but cannot acquire an unreserved method or re-execute a prior call.
func TestChildRecoveryPreservesExtensionMethodCeiling(t *testing.T) {
	ctx := t.Context()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer func() { s.Close(); _ = e.Close() }()
	parent := newParentSession(t, e, &notebookProvider{responses: []protocol.ProviderResponse{describeNotebooks()}})
	policy, err := e.UpdateToolPolicy(ctx, 0, []string{"notebook_update"})
	if err != nil {
		t.Fatal(err)
	}
	ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
	id := recoveryReadChild(t, &ctrl, "read only")
	waitInactive(t, s, id)
	old, err := e.store.Get(ctx, id)
	if err != nil || old.Status != "interrupted" {
		t.Fatalf("initial run %+v: %v", old, err)
	}
	if _, err := e.UpdateToolPolicy(ctx, policy.Revision, nil); err != nil {
		t.Fatal(err)
	}
	p := &notebookProvider{responses: []protocol.ProviderResponse{
		notebookMethod("write", "notebook_update", `{"notebook":"denied","op":"create","content":"blocked"}`),
	}}
	bindRef(e, "b0", p)
	cmd := ChildRecoveryCommand{ParentID: parent, ChildID: id, CommandID: "resume", RunID: old.CurrentRunID, Epoch: old.RunEpoch, Action: ChildResume}
	if _, err := s.RecoverNativeChild(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, id)
	if len(p.requests) != 1 || !hasTool(p.requests[0], "use_extension") {
		t.Fatalf("gateway unavailable on recovery: %d requests", len(p.requests))
	}
	for _, msg := range p.requests[0].Messages {
		if msg.Origin == protocol.OriginRuntimeNotice && strings.Contains(msg.Content, "notebook_read") {
			t.Fatalf("available notebook method reported as removed: %s", msg.Content)
		}
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND role='tool' AND json_extract(json,'$.tool_call_id')='write' AND json_extract(json,'$.origin')=?`, id, protocol.OriginToolNotStarted); n != 1 {
		t.Fatalf("recovery did not refuse the unreserved write before dispatch: %d denials", n)
	}
	if docs, err := e.Notebooks(ctx, id); err != nil || len(docs) != 0 {
		t.Fatalf("child acquired a notebook write on recovery: %+v %v", docs, err)
	}
}

func TestHostChildAbandonHeldAndReopen(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &lifecycleProvider{entered: make(chan struct{})}
	parent := newParentSession(t, e, p)
	ctrl := subagentController{supervisor: s, parentID: parent}
	id := recoveryReadChild(t, &ctrl, "hold child")
	<-p.entered
	peer, other := openTaskEngine(t, root)
	defer peer.Close()
	defer other.Close()
	row, err := peer.store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cmd := ChildRecoveryCommand{CommandID: "abandon", ParentID: parent, ChildID: id, RunID: row.CurrentRunID, Epoch: row.RunEpoch, Action: ChildAbandon}
	if _, err := other.RecoverNativeChild(ctx, cmd); !errors.Is(err, ErrRunHeld) {
		t.Fatalf("peer abandoned held child: %v", err)
	}
	if !s.Cancel(parent) {
		t.Fatal("parent cancellation did not reach child")
	}
	waitInactive(t, s, id)
	if fields := sessionErrorFields(t, e, id); fields["kind"] != "cancelled" || fields["endCause"] != "user_stopped" {
		t.Fatalf("cancellation became %+v", fields)
	}
	r, err := other.RecoverNativeChild(ctx, cmd)
	if err != nil || r.FaultDebit || r.Epoch != 1 || r.RunID != row.CurrentRunID {
		t.Fatalf("abandon %+v %v", r, err)
	}
	got, err := e.store.Get(ctx, id)
	if err != nil || got.Status != "closed" || sessionErrorFields(t, e, id)["kind"] != "abandoned" {
		t.Fatalf("abandon status %+v %v", got, err)
	}
	again, err := s.RecoverNativeChild(ctx, cmd)
	if err != nil || again != r {
		t.Fatalf("duplicate abandon %+v %v", again, err)
	}
	cmd.CommandID = "retry"
	cmd.Action = ChildResume
	if _, err := s.RecoverNativeChild(ctx, cmd); !errors.Is(err, session.ErrInvalidTransition) {
		t.Fatalf("abandoned child resumed: %v", err)
	}
}

func TestHostChildRestartRetainsOriginalWorktree(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &workerFake{}
	parent := newParentSession(t, e, p)
	task, err := s.startExecutionTask(ctx, parent, "read current task", "", "", AgentOptions{MaxSteps: 2})
	if err != nil {
		t.Fatal(err)
	}
	id := task.SessionID
	waitInactive(t, s, id)
	row, err := e.store.Get(ctx, id)
	if err != nil || row.Status != "completed" {
		t.Fatalf("predecessor status=%q cause=%s: %v", row.Status, row.Error, err)
	}
	old, err := e.SessionRuntime(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cmd := ChildRecoveryCommand{CommandID: "restart", ChildID: id, ParentID: parent, RunID: row.CurrentRunID, Epoch: row.RunEpoch, Action: ChildRestart}
	r, err := s.RecoverNativeChild(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, r.SessionID)
	if successor, err := e.store.Get(ctx, r.SessionID); err != nil || successor.Status != "completed" {
		t.Fatalf("successor status=%q cause=%s: %v", successor.Status, successor.Error, err)
	}
	newBinding, err := e.SessionRuntime(ctx, r.SessionID)
	if err != nil || old.Path == newBinding.Path || old.Base != newBinding.Base || newBinding.Owner != r.SessionID || newBinding.Owner == old.Owner {
		t.Fatalf("bindings old=%+v new=%+v %v", old, newBinding, err)
	}
	if got, err := e.SessionRuntime(ctx, id); err != nil || got != old {
		t.Fatalf("obsolete worktree was changed: %+v %v", got, err)
	}
	cmd.Action, cmd.CommandID = ChildReexplore, "forbidden"
	if _, err := s.RecoverNativeChild(ctx, cmd); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("write-capable re-explore: %v", err)
	}
}

package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// R-27/R-28: the idle parent receives one result per actual child generation,
// not one per recovery command or a mutable pointer to the last child result.
func TestTaskNoticeNativeResumeDeliversBothGenerations(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer func() { s.Close(); _ = e.Close() }()
	initial := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("first", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, initial)
	ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
	child := recoveryReadChild(t, &ctrl, "record the inventory")
	waitInactive(t, s, child)
	prior, err := e.store.Get(ctx, child)
	if err != nil || prior.Status != "interrupted" || prior.RunEpoch != 1 {
		t.Fatalf("predecessor %+v: %v", prior, err)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e, s = openTaskEngine(t, root)
	second := &recordingProvider{final: "finished inventory"}
	bindRef(e, "b0", second)
	cmd := ChildRecoveryCommand{CommandID: "resume-once", Action: ChildResume, ParentID: parent, ChildID: child, RunID: prior.CurrentRunID, Epoch: prior.RunEpoch}
	resumed, err := s.RecoverNativeChild(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, child)
	if again, err := s.RecoverNativeChild(ctx, cmd); err != nil || again != resumed || len(second.requests) != 1 {
		t.Fatalf("repeated recovery %+v, sends %d: %v", again, len(second.requests), err)
	}
	if r, err := e.store.LastMainRequest(ctx, parent); err != nil || r != nil {
		t.Fatalf("idle parent issued a request: %+v, %v", r, err)
	}
	marks, err := e.store.TaskNotifications(ctx, parent)
	if err != nil || len(marks) != 2 || marks[0].SourceRunID != prior.CurrentRunID || marks[1].SourceRunID != resumed.RunID || marks[0].NotificationID == marks[1].NotificationID {
		t.Fatalf("terminal identities %+v: %v", marks, err)
	}
	reader := &recordingProvider{final: "noted"}
	if _, err := e.RunAgent(ctx, parent, AgentOptions{ModelRef: bindRef(e, "b1", reader), Interactive: true}); err != nil {
		t.Fatal(err)
	}
	if len(reader.requests) != 1 {
		t.Fatalf("explicit parent turn used %d requests", len(reader.requests))
	}
	acked, err := e.store.TaskNotifications(ctx, parent)
	if err != nil || len(acked) != 2 {
		t.Fatalf("acknowledgements %+v: %v", acked, err)
	}
	lines := make(map[string]int)
	if err := e.store.EachMessageFrom(ctx, parent, 0, func(m session.Message) error {
		var row protocol.Message
		if err := json.Unmarshal(m.JSON, &row); err != nil {
			return err
		}
		if row.Origin == protocol.OriginRuntimeNotice {
			lines[row.Content]++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("expected two distinct parent transcript notices, got %v", lines)
	}
	for i, m := range acked {
		want := []string{"interrupted", "completed"}[i]
		if m.SourceID != child || m.Generation != int64(i+1) || m.Status != want || m.NotificationID != marks[i].NotificationID || m.Attempts != 1 || m.Disposition != "" || m.AckRequestID == "" {
			t.Fatalf("generation %d: %+v", i+1, m)
		}
		env, err := e.store.Request(ctx, m.AckRequestID)
		if err != nil || !slices.Contains(env.Refs, "notice:id:"+m.NotificationID) {
			t.Fatalf("missing notice in admitted envelope: %+v, %v", env, err)
		}
		for range 2 {
			view, err := e.InspectTaskResult(ctx, parent, m.NotificationID)
			if err != nil || view["generation"] != m.Generation || view["status"] != want || (view["final"] == "finished inventory") != (i == 1) {
				t.Fatalf("reading generation %d: %+v, %v", i+1, view, err)
			}
		}
	}
	for body, n := range lines {
		if n != 1 || !slices.ContainsFunc(reader.requests[0].Messages, func(m protocol.Message) bool { return m.Content == body }) {
			t.Fatalf("parent sent a missing or duplicate notice: copies=%d %q", n, body)
		}
	}
}

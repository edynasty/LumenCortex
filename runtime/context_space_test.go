package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestContextSpaceQueuedAcrossRestartAndStep(t *testing.T) {
	ctx := t.Context()
	opts := Options{Workspace: t.TempDir()}
	e, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	id := newTestSession(t, e, "test local controls").ID
	brief := "keep the user's brief"
	if _, err := e.EditTaskState(ctx, id, TaskStateEdit{Brief: &brief}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.ContextSpace(ctx, id); err != nil || got != (ContextSpaceStatus{}) {
		t.Fatalf("unrelated edit affected status: %+v, %v", got, err)
	}
	for _, n := range []int{1_000_000, 272_000} {
		got, err := e.SetContextSpace(ctx, id, n)
		if err != nil || got != (ContextSpaceStatus{WorkingTokens: n, Pending: true}) {
			t.Fatalf("set %d: %+v, %v", n, got, err)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	e = reopened
	if got, err := e.ContextSpace(ctx, id); err != nil || got != (ContextSpaceStatus{WorkingTokens: 272_000, Pending: true}) {
		t.Fatalf("after restart: %+v, %v", got, err)
	}
	if next, err := e.store.NextMessageSeq(ctx, id); err != nil || next != 1 {
		t.Fatalf("control added transcript rows: next=%d, %v", next, err)
	}
	if state, err := e.loadTaskState(ctx, id); err != nil || state.WorkingTokens != 0 || state.Brief != "" {
		t.Fatalf("idle edit applied prematurely: %+v, %v", state, err)
	}
	if rows, err := e.store.InboxEdits(ctx, id); err != nil || len(rows) != 3 {
		t.Fatalf("queued edits lost: %+v, %v", rows, err)
	}
	provider := &exitProvider{fn: func(ctx context.Context, step int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		want := 272_000
		if step > 1 {
			want = 640_000
		}
		if got, err := e.ContextSpace(ctx, id); err != nil || got != (ContextSpaceStatus{WorkingTokens: want}) {
			t.Errorf("at step %d: %+v, %v", step, got, err)
		}
		if step == 1 {
			got, err := e.SetContextSpace(ctx, id, 640_000)
			if err != nil || !got.Pending || got.WorkingTokens != 640_000 {
				t.Errorf("active change: %+v, %v", got, err)
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "list", Name: "list_dir", Arguments: json.RawMessage(`{"path":"."}`)}}}}, nil
		}
		return finalResponse("finished"), nil
	}}
	result, err := e.runAgentWith(ctx, id, provider, AgentOptions{Policy: "read-only", MaxSteps: 3})
	if err != nil || result.Status != "completed" || provider.n != 2 {
		t.Fatalf("status=%s, calls=%d, err=%v", result.Status, provider.n, err)
	}
	info, err := e.TaskState(ctx, id)
	if err != nil || info.PendingEdits != 0 || info.State.WorkingTokens != 640_000 || info.State.Brief != brief {
		t.Fatalf("applied state: %+v, %v", info, err)
	}
	if raw, err := json.Marshal(info); err != nil || bytes.Contains(raw, []byte("workingTokens")) {
		t.Fatalf("private aperture in host view: %s, %v", raw, err)
	}
}

func TestContextSpacePreservesDurableFloorsAndRejectsInvalidAccess(t *testing.T) {
	ctx := t.Context()
	e, id := notebookEngine(t)
	if _, err := e.ContextSpace(ctx, "unknown"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("missing session read: %v", err)
	}
	if _, err := e.SetContextSpace(ctx, "unknown", 8000); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("missing session edit: %v", err)
	}
	for _, n := range []int{-1, 1, 7999} {
		if _, err := e.SetContextSpace(ctx, id, n); err == nil {
			t.Fatalf("accepted %d tokens", n)
		}
	}
	if _, err := e.ResetContext(ctx, id); err != nil {
		t.Fatal(err)
	}
	state, err := e.loadTaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	state.ShakeBeforeSeq = 2
	if _, err := e.putTaskState(ctx, id, taskstate.ReasonAutomaticShake, state, 0, nil); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{8000, 0} {
		got, err := e.SetContextSpace(ctx, id, n)
		if err != nil || got != (ContextSpaceStatus{WorkingTokens: n, Pending: true, WindowStartSeq: 1, ShakeBeforeSeq: 2}) {
			t.Fatalf("set %d: %+v, %v", n, got, err)
		}
	}
	if _, err := e.store.RevokeSession(ctx, id, "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.ContextSpace(ctx, id); !errors.Is(err, session.ErrFenced) || got != (ContextSpaceStatus{}) {
		t.Fatalf("withdrawn read: %+v, %v", got, err)
	}
	if _, err := e.SetContextSpace(ctx, id, 640_000); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("withdrawn write: %v", err)
	}
	if rows, err := e.store.InboxEdits(ctx, id); err != nil || len(rows) != 2 {
		t.Fatalf("invalid or fenced edit reached the inbox: %+v, %v", rows, err)
	}
}

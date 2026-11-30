package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A read-only call of a native child is observed from its answer and the tool rows after it, and a repeated call id in another
// answer never attaches its result to this one. Nothing is written and no body leaves the store.
func TestSR03InspectorReadObservationIsBodyFree(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	admit(t, store, mainAdmission(child, "read-req"))
	call := protocol.ToolCall{ID: "r1", Name: "read_file", Arguments: json.RawMessage(`{"path":"secret-path.txt"}`)}
	if _, err := store.AppendAnswered(ctx, child, "read-req", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ctx, child, "tool", protocol.Message{Role: "tool", ToolCallID: "r1", Name: "read_file", Content: "private file body"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	before := transcriptRows(t, store, child)
	got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "read-req", "r1")
	if err != nil || got.Observation != ReadResultRecorded {
		t.Fatalf("recorded read = %+v (%v)", got, err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"secret-path.txt", "private file body", "read_file"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("the observation exposes %q", leak)
		}
	}
	if transcriptRows(t, store, child) != before {
		t.Fatal("observing a read appended transcript rows")
	}
	if _, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "read-req", "missing-call"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown call id: %v, want not found", err)
	}
	if _, err := store.ObserveChildRead(ctx, "other", child, "run1", 1, "read-req", "r1"); err == nil {
		t.Fatal("a foreign parent observed a read")
	}
	if _, err := store.ObserveChildRead(ctx, "p", child, "run1", 2, "read-req", "r1"); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("a superseded epoch observed a read: %v", err)
	}
}

// A synthetic interruption is not a durable result: the call is unknown, not recorded.
func TestSR03InspectorReadSyntheticInterruptionIsUnknown(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	admit(t, store, mainAdmission(child, "lost-read"))
	call := protocol.ToolCall{ID: "r2", Name: "read_file", Arguments: json.RawMessage(`{}`)}
	if _, err := store.AppendAnswered(ctx, child, "lost-read", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "lost-read", "r2")
	if err != nil || got.Observation != ReadUnknown || got.Reason != "synthetic_interruption" {
		t.Fatalf("interrupted read = %+v (%v), want unknown from the synthetic interruption", got, err)
	}
}

// Only an allowlisted read-only tool is observed. A write-capable name is refused, and a repeated call id whose tool row
// names another tool is ambiguous, never a recorded result.
func TestSR03InspectorReadRefusesWritesAndAmbiguity(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	admit(t, store, mainAdmission(child, "write-req"))
	write := protocol.ToolCall{ID: "w1", Name: "write_file", Arguments: json.RawMessage(`{}`)}
	if _, err := store.AppendAnswered(ctx, child, "write-req", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{write}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ctx, child, "tool", protocol.Message{Role: "tool", ToolCallID: "w1", Name: "write_file", Content: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "write-req", "w1"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a write-capable call was observed as a read: %v", err)
	}

	admit(t, store, mainAdmission(child, "dup-req"))
	read := protocol.ToolCall{ID: "r9", Name: "read_file", Arguments: json.RawMessage(`{}`)}
	if _, err := store.AppendAnswered(ctx, child, "dup-req", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{read}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ctx, child, "tool", protocol.Message{Role: "tool", ToolCallID: "r9", Name: "list_dir", Content: "other"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "dup-req", "r9")
	if err != nil || got.Observation == ReadResultRecorded || got.Reason != "ambiguous_result" {
		t.Fatalf("a tool row naming another tool = %+v (%v), want ambiguous", got, err)
	}
}

// A call the loop refused before dispatch is durably not started: the stored origin proves the tool never ran.
func TestSR03InspectorReadNotStartedIsDurable(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	admit(t, store, mainAdmission(child, "refused-req"))
	call := protocol.ToolCall{ID: "r5", Name: "read_file", Arguments: json.RawMessage(`"{\"path\":"`)}
	if _, err := store.AppendAnswered(ctx, child, "refused-req", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendMessage(ctx, child, "tool", protocol.Message{Role: "tool", ToolCallID: "r5", Name: "read_file", Content: "refused", Origin: protocol.OriginToolNotStarted}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "refused-req", "r5")
	if err != nil || got.Observation != ReadNotStarted || got.Reason != "pre_dispatch_refusal" {
		t.Fatalf("refused read = %+v (%v), want not_started from the durable origin", got, err)
	}
}

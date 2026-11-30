package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// readAnswer admits and answers one main request of an interrupted child with the named tool call, and returns its id.
func readAnswer(t *testing.T, store *Store, child, request, callID, toolName string) {
	t.Helper()
	ctx := context.Background()
	admit(t, store, mainAdmission(child, request))
	call := protocol.ToolCall{ID: callID, Name: toolName, Arguments: json.RawMessage(`{}`)}
	if _, err := store.AppendAnswered(ctx, child, request, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
}

func appendTool(t *testing.T, store *Store, child, callID, name, content, origin string) {
	t.Helper()
	if _, err := store.AppendMessage(context.Background(), child, "tool", protocol.Message{Role: "tool", ToolCallID: callID, Name: name, Content: content, Origin: origin}); err != nil {
		t.Fatal(err)
	}
}

// Each of the four builtin read-only tools is observed; a durable result is recorded only from its own row.
func TestSR03InspectorReadBuiltinsAreObserved(t *testing.T) {
	ctx := context.Background()
	for i, name := range []string{"read_file", "list_dir", "search_text", "find_files"} {
		t.Run(name, func(t *testing.T) {
			store, child := reconcileFixture(t)
			req, id := fmt.Sprintf("rb-%d", i), fmt.Sprintf("call-%d", i)
			readAnswer(t, store, child, req, id, name)
			appendTool(t, store, child, id, name, "ok", "")
			if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
				t.Fatal(err)
			}
			got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, req, id)
			if err != nil || got.Observation != ReadResultRecorded {
				t.Fatalf("%s = %+v (%v), want a recorded result", name, got, err)
			}
		})
	}
}

// A later answer that reuses the call id never supplies the older result, and a missing result is unknown.
func TestSR03InspectorReadLaterAnswerDoesNotLendResult(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	readAnswer(t, store, child, "first", "dup", "read_file")
	appendTool(t, store, child, "dup", "read_file", "first result", "")
	readAnswer(t, store, child, "second", "dup", "read_file")
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "second", "dup")
	if err != nil || got.Observation != ReadUnknown || got.Reason == "durable_tool_result" {
		t.Fatalf("the later answer read an older result: %+v (%v)", got, err)
	}
}

// A synthetic interruption is unknown, a durable not-started origin is not_started, and a foreign origin is unknown.
func TestSR03InspectorReadOriginsAreClassified(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name, origin, want string
	}{
		{"synthetic", protocol.OriginToolInterrupted, ReadUnknown},
		{"not started", protocol.OriginToolNotStarted, ReadNotStarted},
		{"foreign origin", "imported", ReadUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, child := reconcileFixture(t)
			readAnswer(t, store, child, "req", "c1", "read_file")
			appendTool(t, store, child, "c1", "read_file", "x", tc.origin)
			if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
				t.Fatal(err)
			}
			got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "req", "c1")
			if err != nil || got.Observation != tc.want {
				t.Fatalf("%s = %+v (%v), want %s", tc.name, got, err, tc.want)
			}
		})
	}
}

// A call with no tool row is unknown, and a write-capable name is refused rather than observed.
func TestSR03InspectorReadMissingAndWriteRefused(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	readAnswer(t, store, child, "miss", "m1", "read_file")
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "miss", "m1"); err != nil || got.Observation != ReadUnknown {
		t.Fatalf("missing result = %+v (%v), want unknown", got, err)
	}
	readAnswer(t, store, child, "wr", "w1", "write_file")
	if _, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "wr", "w1"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a write-capable call was observed: %v", err)
	}
}

// More than the bounded group of tool rows is unknown, never a scan of the rest.
func TestSR03InspectorReadGroupIsBounded(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	readAnswer(t, store, child, "big", "b1", "read_file")
	for i := 0; i < maxReadGroup; i++ {
		appendTool(t, store, child, fmt.Sprintf("other-%04d", i), "list_dir", "x", "")
	}
	appendTool(t, store, child, "b1", "read_file", "late", "")
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	got, err := store.ObserveChildRead(ctx, "p", child, "run1", 1, "big", "b1")
	if err != nil || got.Observation != ReadUnknown || got.Reason != "group_truncated" {
		t.Fatalf("an over-long group = %+v (%v), want unknown group_truncated", got, err)
	}
}

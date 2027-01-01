package agent

import (
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Only a message a person wrote, or a model switch, ends the echo: a row the runtime writes belongs to
// the turn it interrupts.
func TestEchoOutlivesRuntimeRows(t *testing.T) {
	const a config.ModelRef = "p/a"
	for origin, keeps := range map[string]bool{
		protocol.OriginDeadline: true, protocol.OriginRuntimeNotice: true, protocol.OriginJobs: true,
		protocol.OriginCompletionBlocked: true, protocol.OriginTaskResult: true, protocol.OriginNotebook: true,
		protocol.OriginKnowledge: true, protocol.OriginWorkerMessage: true, protocol.OriginRepeatedSteps: true,
		"": false, protocol.OriginSteer: false, protocol.OriginTurn: false, protocol.OriginResume: false,
		protocol.OriginImported: false, protocol.OriginImportedNotice: false, protocol.OriginImportedMarker: false,
	} {
		r := &run{}
		r.appendRow(1, protocol.Message{Role: "user", Content: "q"})
		r.appendAssistant(2, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c", Name: "read"}}}, a, protocol.NewEcho("k", []byte("E"), 7))
		r.appendRow(3, protocol.Message{Role: "tool", ToolCallID: "c", Content: "r"})
		r.appendRow(4, protocol.Message{Role: "user", Origin: origin, Content: "row"})
		built, err := window.Build(window.Input{Transcript: r.transcript}, window.Budget{Context: 8192})
		if err != nil {
			t.Fatal(err)
		}
		got := r.requestEcho(built, a)
		if (got != nil) != keeps || (r.transcript[1].EchoTokens == 7) != keeps {
			t.Errorf("origin %q: echo sent=%v tokens=%d, want kept=%v", origin, got != nil, r.transcript[1].EchoTokens, keeps)
		}
		// The turn a runtime row interrupts still belongs to a: b may not continue it.
		if due, _ := TurnBoundary(r.turnRows(), "p/b"); due != keeps {
			t.Errorf("origin %q: a switch of model needs a boundary=%v, want %v", origin, due, keeps)
		}
		if due, _ := TurnBoundary(r.turnRows(), a); due {
			t.Errorf("origin %q: the producing model needs a boundary", origin)
		}
	}
}

// A note the run wrote reaches the model through the result of its note_write call, so no call without a
// transcript row of its own may write one.
func TestNestedCallsCannotWriteNotes(t *testing.T) {
	for _, name := range []string{toolNoteWrite, toolNoteRemove} {
		if callbackSpec(protocol.ToolSpec{Name: name, Permission: "read"}) {
			t.Fatalf("a nested call may use %s", name)
		}
	}
}

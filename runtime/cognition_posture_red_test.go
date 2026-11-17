package runtime

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// This fixture compiles against 4865632 as well as the fix. The provider is
// reached only after admission. Enable commits from a second real Engine before
// the first Run emits a tool action and its terminal state.
func TestPostureNoSourcesAfterConcurrentEnable(t *testing.T) {
	a := openTestEngine(t)
	b, err := Open(Options{Workspace: a.workspace})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	id := newTestSession(t, a, "admitted while cognition was off").ID
	p := &cognitionProvider{respond: func(n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 0 {
			if err := b.EnableCognition(context.Background()); err != nil {
				return protocol.ProviderResponse{}, err
			}
			return cogCall("note_write", `{"text":"ordinary task state after concurrent enable"}`), nil
		}
		return cogFinal("done"), nil
	}}
	result, err := a.runAgentWith(context.Background(), id, p, AgentOptions{Policy: "full", Interactive: true, MaxSteps: 3})
	if err != nil || result.Status != "completed" {
		t.Fatalf("run=%+v err=%v", result, err)
	}
	state, err := b.CognitionState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sources := countRows(t, a, `SELECT count(*) FROM maintenance_sources WHERE session_id=?`, id); sources != 0 || state.Dirty != 0 {
		t.Fatalf("off-admitted Run became a cognitive source after another Engine enabled: sources=%d dirty=%d", sources, state.Dirty)
	}
}

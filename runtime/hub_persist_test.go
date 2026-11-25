package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
)

// TestHubRefusedPauseNotReported pins the order of a durable pause: when the store refuses the pause, no
// event advertises it as paused, the run ends failed without a provider call, and no pause row exists.
func TestHubRefusedPauseNotReported(t *testing.T) {
	useGlobalConfig(t, withConcurrency(4, 3))
	e := openTestEngine(t)
	p := &hubScriptProvider{}
	id := newParentSession(t, e, p)
	// An independent connection installs the refusal, as a locked or full database would.
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER refuse_pause BEFORE INSERT ON run_pauses BEGIN SELECT RAISE(ABORT,'injected pause failure'); END`); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := e.Events(256)
	defer unsubscribe()
	advertisesPause := func(ev Event) bool {
		if ev.Type == "agent.paused" {
			return true
		}
		var data struct {
			Status string `json:"status"`
		}
		return ev.Type == "debug.agent.state" && json.Unmarshal(ev.Data, &data) == nil && data.Status == "paused"
	}
	// The run is bounded: a build that pauses anyway is cancelled by the deferred cleanup, not left to hang.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var result AgentResult
	done := make(chan error, 1)
	go func() {
		var err error
		result, err = e.RunAgent(ctx, id, AgentOptions{Policy: "workspace", Interactive: true, MaxSteps: 5, Debug: &AgentDebugOptions{PauseOnStart: true}})
		done <- err
	}()
	var runErr error
	refusals := 0
	observe := func(ev Event) {
		if advertisesPause(ev) {
			t.Fatalf("a refused pause was advertised: %s %s", ev.Type, ev.Data)
		}
		if ev.Type == "hub.state.error" {
			refusals++
		}
	}
wait:
	for {
		select {
		case ev := <-events:
			observe(ev)
		case runErr = <-done:
			break wait
		case <-ctx.Done():
			t.Fatal("a refused pause kept the run active")
		}
	}
	for drained := false; !drained; {
		select {
		case ev := <-events:
			observe(ev)
		default:
			drained = true
		}
	}
	if refusals == 0 {
		t.Fatal("a refused pause was not reported as hub.state.error")
	}
	if result.Status != agent.StatusFailed {
		t.Fatalf("run status = %q (err %v), want %q", result.Status, runErr, agent.StatusFailed)
	}
	if n := p.count(); n != 0 {
		t.Fatalf("provider was called %d times behind a refused pause", n)
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM run_pauses WHERE session_id=?`, id).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("pause rows = %d, want none", rows)
	}
}

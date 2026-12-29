package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// TestContextResetDropsEarlierRowsFromTheNextRequest: after ResetContext the next request starts at the
// reset - no message written before it is sent again - while a run without a reset still carries the
// earlier turns.
func TestContextResetDropsEarlierRowsFromTheNextRequest(t *testing.T) {
	engine, sessionID := notebookEngine(t)
	ctx := context.Background()
	run := func(input string) *notebookProvider {
		t.Helper()
		provider := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("answered " + input)}}
		result, err := engine.runAgentWith(ctx, sessionID, provider, AgentOptions{Policy: "read-only", MaxSteps: 2, Input: input})
		if err != nil {
			t.Fatal(err)
		}
		if result.Status != "completed" {
			t.Fatalf("run %q = %#v", input, result)
		}
		return provider
	}
	carries := func(provider *notebookProvider, text string) bool {
		for _, message := range provider.messages() {
			if strings.Contains(message.Content, text) {
				return true
			}
		}
		return false
	}

	const first, second, third = "SENTINEL-FIRST-7c1d", "SENTINEL-SECOND-7c1d", "SENTINEL-THIRD-7c1d"
	run(first)
	if control := run(second); !carries(control, first) {
		t.Fatal("without a reset the next request should still carry the earlier turn")
	}
	if _, err := engine.ResetContext(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	after := run(third)
	if carries(after, first) || carries(after, second) {
		t.Fatalf("the request after a reset carries pre-reset rows: %#v", after.messages())
	}
	if !carries(after, third) {
		t.Fatalf("the request after a reset lost its own input: %#v", after.messages())
	}
}

func TestContextResetProtectsUnreadSteer(t *testing.T) {
	ctx := t.Context()
	e, id := notebookEngine(t)
	const body = "keep the workspace read only"
	if _, err := e.SteerAgent(ctx, id, "", body, "queued"); err != nil {
		t.Fatal(err)
	}
	// The queue has no physical row to hide yet.
	before, err := e.ResetContext(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	start, _, err := e.store.BeginRun(ctx, id, session.RunStart{RunID: "stopped", Input: &protocol.Message{Role: "user", Content: "continue"}})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := e.store.PendingSteerMessages(ctx, id, 1)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queued=%v err=%v", queued, err)
	}
	seq, err := e.store.PersistSteer(ctx, session.RunOwner{SessionID: id, RunID: "stopped", Epoch: start.RunEpoch}, queued[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ResetContext(ctx, id); !errors.Is(err, session.ErrInvalidTransition) {
		t.Fatalf("reset over unanswered steer: %v", err)
	}
	if after, err := e.TaskState(ctx, id); err != nil || after.State.WindowStartSeq != before.State.WindowStartSeq {
		t.Fatalf("rejected reset moved start to %d: %v", after.State.WindowStartSeq, err)
	}
	p := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("acknowledged")}}
	if _, err := e.runAgentWith(ctx, id, p, AgentOptions{Policy: "read-only", MaxSteps: 2, Input: "resume"}); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(p.messages(), func(m protocol.Message) bool {
		return m.Origin == protocol.OriginSteer && strings.Contains(m.Content, body)
	}) {
		t.Fatal("the next request lost the unread steer")
	}
	if after, err := e.ResetContext(ctx, id); err != nil || after.State.WindowStartSeq <= seq {
		t.Fatalf("reset after accepted answer: start=%d err=%v", after.State.WindowStartSeq, err)
	}
}

func TestContextResetRecoversOnlyLegacyUnreadSteers(t *testing.T) {
	ctx := t.Context()
	e, id := notebookEngine(t)
	start, _, err := e.store.BeginRun(ctx, id, session.RunStart{RunID: "old", Input: &protocol.Message{Role: "user", Content: "RETIRED-input"}})
	if err != nil {
		t.Fatal(err)
	}
	owner := session.RunOwner{SessionID: id, RunID: "old", Epoch: start.RunEpoch}
	persist := func(text string) int64 {
		t.Helper()
		m, err := e.store.QueueSteerMessage(ctx, id, owner.RunID, text, text)
		if err != nil {
			t.Fatal(err)
		}
		seq, err := e.store.PersistSteer(ctx, owner, m)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	first, last := int64(0), persist("RETIRED-observed")
	if _, err := e.store.AdmitRequest(ctx, session.RequestAdmission{SessionID: id, RunID: owner.RunID, RequestID: "old-answer", Purpose: session.PurposeMain, FirstSeq: &first, LastSeq: &last}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AppendAnsweredForRun(ctx, owner, "old-answer", protocol.Message{Role: "assistant", Content: "RETIRED-answer"}, "RETIRED-display", nil); err != nil {
		t.Fatal(err)
	}
	unread := []int64{persist("keep-one"), persist("keep-two")}
	if _, err := e.store.Reconcile(ctx, id); err != nil {
		t.Fatal(err)
	}
	// Seed a pre-0038 reset directly; the public operation now refuses it.
	state, err := e.loadTaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	state.WindowStartSeq = unread[1] + 1
	if _, err := e.putTaskState(ctx, id, taskstate.ReasonContextReset, state, 0, nil); err != nil {
		t.Fatal(err)
	}
	run := func(input string, want []string) {
		t.Helper()
		p := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("ok")}}
		if _, err := e.runAgentWith(ctx, id, p, AgentOptions{Policy: "read-only", MaxSteps: 2, Input: input}); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range p.messages() {
			if strings.Contains(m.Content, "RETIRED-") {
				t.Fatalf("retired content leaked: %q", m.Content)
			}
			if m.Origin == protocol.OriginSteer && m.Role == "user" {
				got = append(got, m.Content)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: steers=%q want=%q", input, got, want)
		}
	}
	// No new input: the last physical user row is itself behind the reset.
	run("", []string{protocol.SteerHeader + "\nkeep-one", protocol.SteerHeader + "\nkeep-two"})
	run("continue", nil)
	steers, err := e.store.SteerMessages(ctx, id, 8)
	if err != nil || len(steers) != 3 {
		t.Fatalf("steers=%v err=%v", steers, err)
	}
	for i, seq := range unread {
		m := steers[i+1]
		ids, err := e.store.RequestsExposing(ctx, id, seq, "")
		if err != nil || len(ids) != 1 || m.AppliedSeq != seq || m.ObservedSeq == nil {
			t.Fatalf("seq=%d exposure=%v steer=%+v err=%v", seq, ids, m, err)
		}
		a, err := e.store.Request(ctx, ids[0])
		if err != nil || a.AnsweredSeq == nil || *a.AnsweredSeq != *m.ObservedSeq || a.FirstSeq == nil || *a.FirstSeq < state.WindowStartSeq {
			t.Fatalf("recovered envelope=%+v err=%v", a, err)
		}
	}
	if ids, err := e.store.RequestsExposing(ctx, id, last, ""); err != nil || !slices.Equal(ids, []string{"old-answer"}) {
		t.Fatalf("already observed steer attributed to recovery: %v err=%v", ids, err)
	}
	if err := e.store.EachMessageFrom(ctx, id, state.WindowStartSeq, func(row session.Message) error {
		var m protocol.Message
		if err := json.Unmarshal(row.JSON, &m); err != nil {
			return err
		}
		if m.Origin == protocol.OriginSteer || strings.Contains(m.Content, "keep-") || strings.Contains(m.Content, "RETIRED-") {
			t.Fatalf("recovery copied retired input into the transcript at %d", row.Seq)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestContextResetAfterACancelledToolResumes: a run cancelled during a real bash call leaves the call
// without a result. ResetContext repairs that before it moves the window, so the repair row stays
// before the window start with its call, and the next run starts on a paired transcript.
func TestContextResetAfterACancelledToolResumes(t *testing.T) {
	engine := openTestEngine(t)
	handle := newTestSession(t, engine, "reset a cancelled run")
	supervisor, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	events, unsubscribe := engine.Events(512)
	defer unsubscribe()
	provider := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "reset-sleep", Name: "bash", Arguments: json.RawMessage(`{"command":"echo reset-ready && exec sleep 30"}`)},
		}}, FinishReason: "tool_calls"}, nil
	}}
	if _, err := supervisor.startWith(context.Background(), handle.ID, provider, AgentOptions{Policy: "full", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitForEventWith(t, events, "tool.output", "reset-ready")
	if !supervisor.Cancel(handle.ID) {
		t.Fatal("run was not active")
	}
	waitUntilIdle(t, supervisor, handle.ID, 15*time.Second)

	info, err := engine.ResetContext(context.Background(), handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	var results []int64
	if err := engine.store.EachMessageFrom(context.Background(), handle.ID, 0, func(row session.Message) error {
		var msg protocol.Message
		if err := json.Unmarshal(row.JSON, &msg); err != nil {
			return err
		}
		if row.Role == "tool" && msg.ToolCallID == "reset-sleep" {
			results = append(results, row.Seq)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0] >= info.State.WindowStartSeq {
		t.Fatalf("result rows of the cancelled call at %v, window start %d: want one, before the window",
			results, info.State.WindowStartSeq)
	}

	result, err := engine.runAgentWith(context.Background(), handle.ID, &finalProvider{},
		AgentOptions{Policy: "read-only", MaxSteps: 2, Input: "continue after reset"})
	if err != nil || result.Status != "completed" {
		t.Fatalf("reset then resume status=%s error=%v; want completed", result.Status, err)
	}
}

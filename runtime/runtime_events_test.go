package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestRuntimeEventsRecoverDisconnectedSubscriber(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	opts := Options{Workspace: workspace, RepoDir: filepath.Join(workspace, "state")}
	engine, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	h, err := engine.NewSession(ctx, SessionOptions{Goal: "event recovery"})
	if err != nil {
		t.Fatal(err)
	}
	engine.noteRunStarted(h.ID, "event-run")
	slow, stop := engine.events.subscribeSession(1, h.ID)
	for i := 0; i < 8; i++ {
		engine.events.publish("tool.completed", h.ID, map[string]any{"name": "read_file", "ok": true, "index": i})
	}
	newest := <-slow
	stop()
	if newest.Cursor == 0 || newest.Sequence != 8 {
		t.Fatalf("live identity %+v", newest)
	}
	for i := 0; i < 500; i++ {
		engine.events.publish("tool.output", h.ID, map[string]any{"chunk": "stream text", "stream": "stdout"})
	}
	page, err := engine.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 9 {
		t.Fatalf("live output entered durable history: %d", len(page.Events))
	}
	cursor := page.Cursor
	if err = engine.Close(); err != nil {
		t.Fatal(err)
	}
	engine, err = Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	page, err = engine.ResumeRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID})
	if err != nil || page.Cursor != cursor || len(page.Events) != 9 {
		t.Fatalf("reopen %+v %v", page, err)
	}
	next, err := engine.ResumeRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID, After: cursor})
	if err != nil || len(next.Events) != 0 {
		t.Fatalf("duplicated resume %+v %v", next, err)
	}
}

func TestRuntimeEventPersistenceFailureIsObservable(t *testing.T) {
	engine := openTestEngine(t)
	h, err := engine.NewSession(context.Background(), SessionOptions{Goal: "storage fault"})
	if err != nil {
		t.Fatal(err)
	}
	if err = engine.store.Close(); err != nil {
		t.Fatal(err)
	}
	event := engine.events.publish("tool.started", h.ID, map[string]any{"name": "bash"})
	if event.Reliability != "unavailable" || event.Cursor != 0 || engine.EventStats().PersistenceFailures != 1 {
		t.Fatalf("failure hidden %+v %+v", event, engine.EventStats())
	}
	if _, err = engine.QueryRuntimeEvents(context.Background(), RuntimeEventQuery{SessionID: h.ID}); err == nil {
		t.Fatal("query reported complete history after failed persistence")
	}
}

func TestRuntimeEventRedactionPrecedesSubscriptions(t *testing.T) {
	bus := newEventBus()
	ch, stop := bus.subscribe(2)
	defer stop()
	bus.publish("tool.started", "s", map[string]any{"args": `{"password":"PASSWORD-SENTINEL","reasoning":"PRIVATE-SENTINEL","path":"a.go"}`, "scratchpad": "PRIVATE-SENTINEL", "chunk": "Authorization: Bearer abcdefghijklmnop"})
	event := <-ch
	raw, _ := json.Marshal(event)
	for _, secret := range []string{"PASSWORD-SENTINEL", "PRIVATE-SENTINEL", "abcdefghijklmnop"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret leaked: %s", raw)
		}
	}
	if !strings.Contains(string(raw), "a.go") {
		t.Fatal("non-secret diagnostic argument lost")
	}
}

func TestCompletionReceiptIsNumericOnlyAndScoped(t *testing.T) {
	e := openTestEngine(t)
	h := newTestSession(t, e, "receipt redaction")
	data := json.RawMessage(`{"requestId":"receipt","discarded":"invalid_tool_calls","reasoning":"PRIVATE", "usage":{
		"inputUsage":{"cacheRead":{"tokens":8,"known":1,"content":"PRIVATE"}},
		"outputUsage":{"reasoning":{"tokens":3,"known":1,"text":"PRIVATE","signature":"PRIVATE"}},
		"echo":"PRIVATE","message":"PRIVATE"},"args":{"usage":{"outputUsage":{"reasoning":{"tokens":99}}}}}`)
	live := e.events.publish("llm.complete", h.ID, data)
	page, err := e.QueryRuntimeEvents(t.Context(), RuntimeEventQuery{SessionID: h.ID, Type: "llm.complete"})
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("history: %+v, %v", page, err)
	}
	for _, ev := range []Event{live, page.Events[0]} {
		var receipt struct {
			RequestID, Discarded string
			Usage                protocol.Usage
		}
		decodeJSON(t, ev.Data, &receipt)
		if receipt.RequestID != "receipt" || receipt.Discarded != "invalid_tool_calls" ||
			strings.Contains(string(ev.Data), "PRIVATE") || strings.Count(string(ev.Data), `"reasoning"`) != 1 ||
			receipt.Usage.OutputUsage == nil || receipt.Usage.OutputUsage.Reasoning != (protocol.TokenBucket{Tokens: 3, Known: 1}) {
			t.Fatalf("invalid numeric projection: %s", ev.Data)
		}
	}
	for _, tc := range []struct {
		kind string
		raw  json.RawMessage
	}{
		{"tool.start", data},
		{"llm.complete", json.RawMessage(`{"usage":{"outputUsage":{"reasoning":{"tokens":"PRIVATE"}}}}`)},
		{"llm.complete", json.RawMessage(`{"usage":{"outputUsage":{"reasoning":"PRIVATE"}}}`)},
	} {
		ev := e.events.publish(tc.kind, h.ID, tc.raw)
		if strings.Contains(string(ev.Data), `"reasoning"`) {
			t.Fatalf("untrusted reasoning survived: %s", ev.Data)
		}
	}
}

func TestRuntimeEventSubscriptionIsSessionScopedAndCancellable(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	a, err := engine.NewSession(ctx, SessionOptions{Goal: "one"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := engine.NewSession(ctx, SessionOptions{Goal: "two"})
	if err != nil {
		t.Fatal(err)
	}
	stream, cancel, err := engine.SubscribeRuntimeEvents(ctx, a.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	engine.events.publish("tool.completed", b.ID, map[string]any{"name": "foreign"})
	engine.events.publish("tool.completed", a.ID, map[string]any{"name": "own"})
	select {
	case event := <-stream:
		if event.SessionID != a.ID {
			t.Fatal("cross-session event")
		}
	case <-time.After(time.Second):
		t.Fatal("event absent")
	}
	cancel()
	select {
	case _, ok := <-stream:
		if ok {
			t.Fatal("stream open")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel blocked")
	}
	if _, _, err = engine.SubscribeRuntimeEvents(ctx, "", 1); err == nil {
		t.Fatal("unscoped subscription accepted")
	}
	if _, err = engine.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: "missing"}); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("missing session %v", err)
	}
}

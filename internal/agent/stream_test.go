package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestLoopDeltaCommitsBeforeToolsAndStaysRunLocal(t *testing.T) {
	store := envStore("stream")
	const thought = "private-observation-only"
	const fragment = "speculative-text-only"
	var deltas []protocol.StreamDelta
	var late func(protocol.StreamDelta)
	var events []Event
	var order []string
	provider := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 2 {
			late(protocol.StreamDelta{Text: "late"})
			if strings.Contains(fmt.Sprint(req.Messages), thought) {
				t.Error("thought replayed to next provider request")
			}
			return answerOf("done"), nil // A non-streaming answer still commits.
		}
		late = req.OnDelta
		// Provider data cannot forge loop-owned identity or settlement.
		req.OnDelta(protocol.StreamDelta{Thought: thought, Step: 99, RequestID: "foreign", Reset: true, Committed: true, Seq: 99})
		req.OnDelta(protocol.StreamDelta{Text: fragment})
		if len(deltas) != 2 {
			t.Fatal("fragments were not delivered synchronously")
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "checking", ToolCalls: []protocol.ToolCall{
			call("first", "bash", `{}`), call("second", "bash", `{}`),
		}}}, nil
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Emit: func(e Event) {
		events = append(events, e)
		if e.Type == "tools.deferred" || e.Type == "tool.start" {
			order = append(order, e.Type)
		}
	}}
	opts := Options{Session: testRef, MaxSteps: 2, MaxToolCallsPerStep: 1, PersistThoughts: true, OnDelta: func(d protocol.StreamDelta) {
		deltas = append(deltas, d)
		if d.Committed {
			env := store.request(d.RequestID)
			if env == nil || env.AnsweredSeq == nil || *env.AnsweredSeq != d.Seq || store.messages[d.Seq].Role != "assistant" {
				t.Fatal("commit did not identify a stored assistant answer")
			}
			order = append(order, "committed")
		}
	}}
	res, err := loop.Run(t.Context(), store.state.ID, opts)
	if err != nil || res.Final != "done" || len(store.requests) != 2 {
		t.Fatalf("result=%+v err=%v requests=%v", res, err, states(store.envelopes()))
	}
	late(protocol.StreamDelta{Thought: "after-run"})
	first, second := store.requests[0], store.requests[1]
	if len(store.thoughts) != 1 || store.thoughts[*first.AnsweredSeq] != thought {
		t.Fatal("tool step's display thought was lost or copied into a subsequent answer")
	}
	want := []protocol.StreamDelta{
		{Step: 1, RequestID: first.RequestID, Thought: thought},
		{Step: 1, RequestID: first.RequestID, Text: fragment},
		{Step: 1, RequestID: first.RequestID, Committed: true, Seq: *first.AnsweredSeq},
		{Step: 2, RequestID: second.RequestID, Committed: true, Seq: *second.AnsweredSeq},
	}
	if !slices.Equal(deltas, want) || !slices.Equal(order, []string{"committed", "tools.deferred", "tool.start", "committed"}) {
		t.Fatalf("deltas=%+v order=%v", deltas, order)
	}
	// Inspect public event data directly too: StreamDelta itself excludes its
	// fields from JSON, so marshaling alone would hide an accidental event.
	raw, err := json.Marshal([]any{opts, store.messages, store.steps, store.state, store.ts, store.envelopes(), store.cause, res, events})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{thought, fragment} {
		if strings.Contains(string(raw), secret) || strings.Contains(fmt.Sprint(events), secret) {
			t.Error("speculative data escaped into durable records or public events")
		}
	}
}

func TestDisplayThoughtBoundWithoutObserver(t *testing.T) {
	store := envStore("stream-bound")
	prefix := strings.Repeat("x", session.MaxDisplayThoughtBytes-2)
	p := &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		req.OnDelta(protocol.StreamDelta{Thought: "raw", LiveOnly: true})
		req.OnDelta(protocol.StreamDelta{Thought: prefix})
		req.OnDelta(protocol.StreamDelta{Thought: "\u6587"})
		req.OnDelta(protocol.StreamDelta{Thought: "tail"})
		return answerOf("done"), nil
	}}
	loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}
	result, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 1, PersistThoughts: true})
	if err != nil || result.Final != "done" || len(store.thoughts) != 1 || store.thoughts[1] != prefix {
		t.Fatalf("display history did not keep the complete UTF-8 prefix: bytes=%d err=%v", len(store.thoughts[1]), err)
	}
}

func TestLoopDeltaResetsBeforeRetryOrFailover(t *testing.T) {
	const other = config.ModelRef("test/other")
	for _, kind := range []string{"empty", "availability", "failover", "identity"} {
		t.Run(kind, func(t *testing.T) {
			store := envStore("retry")
			var deltas []protocol.StreamDelta
			var firstCallback func(protocol.StreamDelta)
			p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					firstCallback = req.OnDelta
					req.OnDelta(protocol.StreamDelta{Thought: "discard"})
					switch kind {
					case "empty":
						return answerOf(""), nil
					case "identity":
						conflict := answerOf("wrong")
						conflict.Meta = &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseID}}
						return conflict, nil
					default:
						return protocol.ProviderResponse{}, unavailable(protocol.ReasonStreamIncomplete, 0, 0)
					}
				}
				firstCallback(protocol.StreamDelta{Text: "stale"})
				req.OnDelta(protocol.StreamDelta{Text: "done"})
				return answerOf("done"), nil
			}}
			models := testModels(p)
			opts := Options{Session: testRef, MaxSteps: 1, PersistThoughts: true, OnDelta: func(d protocol.StreamDelta) { deltas = append(deltas, d) }}
			if kind == "availability" {
				opts.Recovery = Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1}
			} else if kind != "empty" {
				opts.Failover = []config.ModelRef{other}
				models[other] = testModel(other, p)
			}
			loop := Loop{Models: models, Store: store, Tools: fakeTools{}, Emit: func(e Event) {
				if e.Type == "llm.request" && len(store.requests) == 2 {
					if len(deltas) != 2 || !deltas[1].Reset {
						t.Fatal("next request announced before resetting discarded output")
					}
					if len(opts.Failover) != 0 && e.Data["modelRef"] != other {
						t.Fatal("retry did not switch candidates")
					}
				}
			}}
			res, err := loop.Run(t.Context(), store.state.ID, opts)
			if err != nil || res.Final != "done" || len(store.requests) != 2 {
				t.Fatalf("result=%+v err=%v requests=%v", res, err, states(store.envelopes()))
			}
			first, second := store.requests[0], store.requests[1]
			want := []protocol.StreamDelta{
				{Step: 1, RequestID: first.RequestID, Thought: "discard"},
				{Step: 1, RequestID: first.RequestID, Reset: true},
				{Step: 1, RequestID: second.RequestID, Text: "done"},
				{Step: 1, RequestID: second.RequestID, Committed: true, Seq: *second.AnsweredSeq},
			}
			if len(store.thoughts) != 0 {
				t.Fatal("discarded fragments reached the accepted retry")
			}
			if first.State != session.RequestUnknown || !slices.Equal(deltas, want) {
				t.Fatalf("deltas=%+v states=%v", deltas, states(store.envelopes()))
			}
		})
	}
}

func TestLoopDeltaResetsUnstoredAnswer(t *testing.T) {
	for _, kind := range []string{"cancel", "cancel-returning-answer", "fence", "storage", "panic", "observer-panic"} {
		t.Run(kind, func(t *testing.T) {
			store := envStore("unstored")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			const thought = "not-for-panic-reports"
			p := &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				req.OnDelta(protocol.StreamDelta{Thought: thought})
				switch kind {
				case "cancel":
					cancel()
					return protocol.ProviderResponse{}, ctx.Err()
				case "cancel-returning-answer":
					cancel()
				case "panic":
					panic("broken provider")
				}
				return answerOf("uncommitted"), nil
			}}
			log := &eventLog{}
			loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, Emit: log.emit}
			store.fenceAnswer = kind == "fence"
			if kind == "storage" {
				loop.Store = &faultStore{memoryStore: store, failAppend: func(protocol.Message) error { return errors.New("disk full") }}
			}
			var deltas []protocol.StreamDelta
			_, err := loop.Run(ctx, store.state.ID, Options{Session: testRef, MaxSteps: 1, PersistThoughts: true, OnDelta: func(d protocol.StreamDelta) {
				deltas = append(deltas, d)
				if kind == "observer-panic" && d.Thought != "" {
					panic(d.Thought)
				}
			}})
			if len(store.thoughts) != 0 {
				t.Fatal("uncommitted thought was saved")
			}
			if err == nil || len(store.messages) != 1 || len(store.requests) != 1 || store.requests[0].State != session.RequestUnknown {
				t.Fatalf("err=%v messages=%v states=%v", err, store.messages, states(store.envelopes()))
			}
			id := store.requests[0].RequestID
			if !slices.Equal(deltas, []protocol.StreamDelta{{Step: 1, RequestID: id, Thought: thought}, {Step: 1, RequestID: id, Reset: true}}) {
				t.Fatalf("deltas=%+v", deltas)
			}
			if strings.Contains(fmt.Sprint(store.cause, log.events, err), thought) {
				t.Fatal("private observation escaped through the failure path")
			}
		})
	}
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

// T1-S2: every provider request has a durable envelope before it is sent, the envelope describes
// what was actually sent, and only a stored answer makes it answered.

func envStore(id string) *memoryStore {
	store := &memoryStore{state: SessionState{ID: id, Goal: "goal " + id, Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	return store
}

func answerOf(text string) protocol.ProviderResponse {
	return protocol.ProviderResponse{Message: protocol.Message{Content: text}, FinishReason: "stop"}
}

func states(envs []session.RequestEnvelope) []string {
	out := make([]string, len(envs))
	for i, e := range envs {
		out[i] = string(e.State)
		if e.Reason != "" {
			out[i] += ":" + e.Reason
		}
	}
	return out
}

// The envelope's window, Task State version, system layers and tool digest are those of the request
// the provider received, step by step, and the answered envelope points at the stored assistant row.
func TestEnvelopeDescribesTheRequestThatWasSent(t *testing.T) {
	store := envStore("env")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("1", "bash", `{"command":"ok"}`)}}, FinishReason: "tool_calls"},
		answerOf("done"),
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	opts := Options{Session: testRef, MaxSteps: 4, RunID: "run-1", SystemPrompt: "BASE", Instructions: "extra",
		SystemLayers: []SystemLayer{{Kind: "project-instructions", Source: "AGENTS.md", Text: "layer text"}}}
	if _, err := loop.Run(context.Background(), "env", opts); err != nil {
		t.Fatal(err)
	}
	envs := store.envelopes()
	if len(envs) != 2 || len(provider.seen) != 2 {
		t.Fatalf("envelopes=%d requests=%d, want one each", len(envs), len(provider.seen))
	}
	for i, env := range envs {
		req := provider.seen[i]
		if env.State != session.RequestAnswered || env.AnsweredSeq == nil {
			t.Fatalf("envelope %d = %+v, want answered", i, env)
		}
		if env.Purpose != session.PurposeMain || env.RunID != "run-1" || env.Step != i+1 || env.Attempt != 0 {
			t.Errorf("envelope %d identity = %+v", i, env)
		}
		if env.ToolSpecsDigest != toolSpecsDigest(req.Tools) {
			t.Errorf("envelope %d tool digest %s does not match the tools sent", i, env.ToolSpecsDigest)
		}
		// The transcript rows in the request are exactly the interval [first, last].
		sent := len(req.Messages) - 4 // the system prompt, one layer, the instructions and the state block
		if want := int(*env.LastSeq - *env.FirstSeq + 1); sent != want {
			t.Errorf("envelope %d interval [%d,%d] covers %d rows, the request carried %d", i, *env.FirstSeq, *env.LastSeq, want, sent)
		}
		if got := store.messages[*env.AnsweredSeq]; got.Role != "assistant" {
			t.Errorf("envelope %d answered_seq %d is %q, want the assistant row", i, *env.AnsweredSeq, got.Role)
		}
		if !env.LineageComplete {
			t.Errorf("envelope %d lineage incomplete", i)
		}
	}
	// The second request saw the first answer and the tool result as well.
	if *envs[1].LastSeq <= *envs[0].LastSeq {
		t.Errorf("second window ends at %d, first at %d: it must include the rows written in between", *envs[1].LastSeq, *envs[0].LastSeq)
	}
	joined := strings.Join(envs[0].Refs, " ")
	for _, want := range []string{"ts:v0", "sys:prompt:", "sys:project-instructions:", "sys:instructions:"} {
		if !strings.Contains(joined, want) {
			t.Errorf("refs %v lack %q", envs[0].Refs, want)
		}
	}
	for _, ref := range envs[0].Refs {
		if strings.Contains(ref, "BASE") || strings.Contains(ref, "layer text") || strings.Contains(ref, "goal") {
			t.Errorf("ref %q carries body text", ref)
		}
	}
}

func TestAnswerCallIdentityIsScopedToTheSentWindow(t *testing.T) {
	history := []protocol.Message{
		{Role: "assistant", ToolCalls: []protocol.ToolCall{call("old", "bash", `{}`)}},
		{Role: "tool", ToolCallID: "old", Content: "ok"},
		{Role: "user", Content: "old"},
	}
	// IDs are opaque, not tool names. Unknown tools and malformed arguments
	// still reach the ordinary per-call refusal and pairing path.
	calls := []protocol.ToolCall{
		call("old", "mcp__"+strings.Repeat("x", 16)+"__"+strings.Repeat("y", 40), `{}`),
		call(`opaque:id/2`, "unknown-tool_9", `{`),
	}
	if err := validateAnswerCalls(calls, history[2:]); err != nil {
		t.Fatalf("pruned ID rejected: %v", err)
	}
	if err := validateAnswerCalls(calls, history); err == nil {
		t.Fatal("reused an ID from the selected window")
	}
}

func TestInvalidAnswerRejectsWholeBatchBeforeTruncation(t *testing.T) {
	for _, tc := range []struct{ name, id, tool string }{
		{"empty-id", "", "bash"},
		{"blank-id", "\t\u3000", "bash"},
		{"invalid-utf8-id", "\xff", "bash"},
		{"duplicate", "private-first", "apply_patch"},
		{"prior-call", "prior", "bash"},
		{"blank-name", "private-id", " "},
		{"invalid-name", "private-id", "private/name"},
		{"oversized-name", "private-id", strings.Repeat("a", 65)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				req.OnDelta(protocol.StreamDelta{Thought: "private-thought"})
				out := toolStep(call("private-first", "bash", `{"command":"private-argument"}`), call(tc.id, tc.tool, `{}`))
				out.Message.Content = "private-text"
				out.Echo = protocol.NewEcho("test", []byte("private-echo"), 3)
				out.Usage = completeFlatUsage(11, 7)
				return out, nil
			}}
			assertRejectedAnswer(t, p, "", Options{MaxToolCallsPerStep: 1})
		})
	}
}

func assertRejectedAnswer(t *testing.T, p protocol.Provider, pkg string, opts Options) {
	t.Helper()
	store := envStore("malformed")
	store.messages = append(store.messages,
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("prior", "bash", `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: "prior", Name: "bash", Content: "ok"},
		protocol.Message{Role: "user", Content: "continue"})
	before := slices.Clone(store.messages)
	store.state.Usage = protocol.Usage{Requests: 1, PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}
	tools := okTools()
	log := &eventLog{}
	model := testModel(testRef, p)
	model.ProviderPkg = pkg
	const fallback config.ModelRef = "test/fallback"
	other := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("should not retry")}}
	loop := Loop{Store: store, Tools: tools, Emit: log.emit, Models: map[config.ModelRef]Model{testRef: model, fallback: testModel(fallback, other)}}
	var terminals []protocol.StreamDelta
	opts.Session, opts.Failover, opts.MaxSteps, opts.PersistThoughts = testRef, []config.ModelRef{fallback}, 3, true
	opts.OnDelta = func(d protocol.StreamDelta) {
		if d.Committed || d.Reset {
			terminals = append(terminals, d)
		}
	}
	result, err := loop.Run(t.Context(), store.state.ID, opts)
	assertExit(t, store, result, StatusInterrupted, KindProviderAvailability)
	var pe *protocol.ProviderError
	if !errors.As(err, &pe) || pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse {
		t.Fatalf("expected a malformed provider answer, got %v", err)
	}
	if !slices.Equal(states(store.envelopes()), []string{"unknown:invalid_tool_calls"}) || store.requests[0].AnsweredSeq != nil || len(other.seen) != 0 {
		t.Fatalf("unexpected settlement or retry: %v", states(store.envelopes()))
	}
	if !slices.Equal(terminals, []protocol.StreamDelta{{Step: 1, RequestID: store.requests[0].RequestID, Reset: true}}) {
		t.Fatalf("stream settlements: %+v", terminals)
	}
	receipts := log.of("llm.complete")
	if len(receipts) != 1 || len(log.of("provider.failover")) != 0 {
		t.Fatalf("expected one terminal receipt for a rejected answer: %+v", log.events)
	}
	receipt := receipts[0]
	metered, _ := receipt["usage"].(protocol.Usage)
	if receipt["requestId"] != store.requests[0].RequestID || receipt["discarded"] != "invalid_tool_calls" ||
		receipt["modelRef"] != testRef || receipt["purpose"] != session.PurposeMain || receipt["sessionRequests"] != result.Usage.Requests ||
		metered.PromptTokens != 11 || metered.CompletionTokens != 7 || metered.TotalTokens != 18 || !reflect.DeepEqual(receipt["spend"], result.Spend) {
		t.Fatalf("wrong discarded request receipt: %+v", receipt)
	}
	if !reflect.DeepEqual(store.messages, before) || len(store.steps) != 0 || len(store.thoughts) != 0 || len(store.executions) != 0 || tools.executed != 0 || result.Spend.ToolCalls != 0 {
		t.Fatalf("rejected batch had effects: rows=%d steps=%d executions=%d tools=%d", len(store.messages), len(store.steps), len(store.executions), tools.executed)
	}
	if strings.Contains(fmt.Sprint(store.cause, log.events, err, store.messages, store.ts), "private-") {
		t.Fatal("discarded answer escaped into history, errors or events")
	}
	u := result.Usage
	if u.Requests != 2 || u.PromptTokens != 14 || u.CompletionTokens != 9 || u.TotalTokens != 23 || u.InputUsage == nil || u.InputUsage.CompleteOutputs != 1 ||
		!reflect.DeepEqual(u, store.state.Usage) || result.Spend.ModelRequests != 1 || result.Spend.KnownTokens != 18 {
		t.Fatalf("rejected answer was not metered exactly once: usage=%+v saved=%+v spend=%+v", u, store.state.Usage, result.Spend)
	}
}

func TestInvalidAnswerAcrossProviderWires(t *testing.T) {
	for _, pkg := range []string{config.PackageOpenAICompatible, config.PackageOpenAIResponses, config.PackageAnthropicMessages} {
		for _, stream := range []bool{false, true} {
			for _, tc := range []struct{ name, id, tool string }{
				{"blank-id", " ", "bash"}, {"duplicate", "private-first", "bash"}, {"prior-call", "prior", "bash"},
				{"nameless", "private-id", ""}, {"invalid-name", "private-id", "private name"},
			} {
				t.Run(fmt.Sprintf("%s/stream=%t/%s", pkg, stream, tc.name), func(t *testing.T) {
					body := invalidAnswerWire(pkg, stream, tc.id, tc.tool)
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						if stream {
							w.Header().Set("Content-Type", "text/event-stream")
						} else {
							w.Header().Set("Content-Type", "application/json")
						}
						fmt.Fprint(w, body)
					}))
					defer srv.Close()
					m := config.ResolvedModel{ModelID: "m", BaseURL: srv.URL, Package: pkg, Output: 4096}
					p, err := provider.FromModel(m, provider.Options{DisableStreaming: !stream})
					if err != nil {
						t.Fatal(err)
					}
					assertRejectedAnswer(t, p, pkg, Options{Budget: config.Budget{MaxToolCalls: 1}})
				})
			}
		}
	}
}

// The bad call follows an executable one. Streamed usage arrives at the end,
// not alongside the malformed field, and must still be counted.
func invalidAnswerWire(pkg string, stream bool, id, name string) string {
	sse := func(events ...string) string { return "data: " + strings.Join(events, "\n\ndata: ") + "\n\n" }
	switch pkg {
	case config.PackageOpenAICompatible:
		calls := fmt.Sprintf(`[{"index":0,"id":"private-first","type":"function","function":{"name":"bash","arguments":"{}"}},`+
			`{"index":1,"id":%q,"type":"function","function":{"name":%q,"arguments":"{}"}}]`, id, name)
		const usage = `{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}`
		if stream {
			return sse(`{"choices":[{"delta":{"tool_calls":`+calls+`},"finish_reason":"tool_calls"}]}`,
				`{"choices":[],"usage":`+usage+`}`, `[DONE]`)
		}
		return `{"choices":[{"message":{"role":"assistant","tool_calls":` + calls + `},"finish_reason":"tool_calls"}],"usage":` + usage + `}`
	case config.PackageOpenAIResponses:
		doc := fmt.Sprintf(`{"status":"completed","output":[{"type":"function_call","call_id":"private-first","name":"bash","arguments":"{}"},`+
			`{"type":"function_call","call_id":%q,"name":%q,"arguments":"{}"}],"usage":{"input_tokens":11,"output_tokens":7,"total_tokens":18}}`, id, name)
		if stream {
			return sse(`{"type":"response.completed","response":` + doc + `}`)
		}
		return doc
	case config.PackageAnthropicMessages:
		const first = `{"type":"tool_use","id":"private-first","name":"bash","input":{}}`
		second := fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":{}}`, id, name)
		if stream {
			return sse(`{"type":"message_start","message":{"usage":{"input_tokens":11}}}`,
				`{"type":"content_block_start","index":0,"content_block":`+first+`}`, `{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":`+second+`}`, `{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":7}}`, `{"type":"message_stop"}`)
		}
		return `{"content":[` + first + `,` + second + `],"stop_reason":"tool_use","usage":{"input_tokens":11,"output_tokens":7}}`
	default:
		panic("unknown test provider")
	}
}

func TestFoldAdmissionIdentityAndDisplayIsolation(t *testing.T) {
	store := &viewShapeStore{memoryStore: envStore("fold-admission")}
	store.messages = append(store.messages,
		protocol.Message{Role: "assistant", Content: "old assistant", ToolCalls: []protocol.ToolCall{call("a", "read", `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: "a", Content: "old receipt"},
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("b", "read", `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: "b", Content: "another receipt"})
	store.thoughts = map[int64]string{1: "persisted display only"}
	r := &run{}
	if err := r.load(t.Context(), store, store.state.ID, nil, 8192); err != nil {
		t.Fatal(err)
	}
	loop := Loop{Store: store}
	project := func(folds ...window.Fold) string {
		t.Helper()
		rows, err := window.ApplyFolds(r.transcript, folds)
		if err != nil {
			t.Fatal(err)
		}
		w, err := window.Build(window.Input{State: protocol.Message{Role: "user", Content: "state"}, Transcript: rows}, window.Budget{Context: 8192})
		if err != nil {
			t.Fatal(err)
		}
		p := candidateProjection{Window: w, Mode: ModeFull}
		req := protocol.ProviderRequest{Messages: w.Messages}
		m := &Model{Ref: testRef}
		mandatory, err := p.mandatoryLineage(&Options{}, m, 0, nil, session.NoticeBasis{})
		if err != nil {
			t.Fatal(err)
		}
		_, _, cause := loop.admit(t.Context(), store.state.ID, 1, 0, &Options{}, m,
			session.RequestEffort{Source: "default"}, mandatory, &p, &req)
		if cause != nil {
			t.Fatal(cause)
		}
		i := len(store.shapes) - 1
		shape := store.shapes[i]
		if shape.FirstSeq != 0 || *store.requests[i].LastSeq != 4 {
			t.Fatal("a fold moved the physical window")
		}
		raw, err := json.Marshal(shape)
		if err != nil || strings.Contains(string(raw), "frozen") || strings.Contains(string(raw), store.thoughts[1]) {
			t.Fatalf("prefix telemetry retained content: %v", err)
		}
		for _, m := range req.Messages {
			if strings.Contains(m.Content, store.thoughts[1]) {
				t.Fatal("display-only text reached the projection")
			}
		}
		return shape.Folds
	}
	if project() != "" {
		t.Fatal("unfolded requests changed legacy prefix evidence")
	}
	f := window.Fold{From: 1, Through: 2, Revision: 4, Anchor: "frozen"}
	base := project(f)
	if base == "" || project(f) != base {
		t.Fatal("missing or unstable fold measurement")
	}
	for _, changed := range []window.Fold{
		{From: 1, Through: 2, Revision: 5, Anchor: "frozen"},
		{From: 1, Through: 2, Revision: 4, Anchor: "frozen differently"},
		{From: 1, Through: 4, Revision: 4, Anchor: "frozen"},
		{From: 3, Through: 4, Revision: 4, Anchor: "frozen"},
	} {
		if project(changed) == base {
			t.Fatal("an interval, revision or content change went unobserved")
		}
	}
	withdrawn := window.Fold{From: 1, Through: 2, Anchor: window.WithheldContent}
	if d := project(withdrawn, window.Fold{From: 3, Through: 4, Revision: 12, Anchor: "frozen"}); d == base || !slices.Equal(store.revisions[len(store.revisions)-1], []int64{12}) {
		t.Fatal("withdrawn fold confused admission identity")
	}
}

func TestToolSpecsDigestFollowsWhatTheModelSees(t *testing.T) {
	base := []protocol.ToolSpec{{Name: "a", Description: "d", Parameters: map[string]any{"type": "object", "x": 1}}}
	same := []protocol.ToolSpec{{Name: "a", Description: "d", Parameters: map[string]any{"x": 1, "type": "object"}, Permission: "write", MutatesWorkspace: true}}
	if toolSpecsDigest(base) != toolSpecsDigest(same) {
		t.Error("map order or a permission flag the model never sees changed the digest")
	}
	for name, changed := range map[string][]protocol.ToolSpec{
		"name":        {{Name: "b", Description: "d", Parameters: base[0].Parameters}},
		"description": {{Name: "a", Description: "e", Parameters: base[0].Parameters}},
		"schema":      {{Name: "a", Description: "d", Parameters: map[string]any{"type": "object", "x": 2}}},
		"extra tool":  append(append([]protocol.ToolSpec(nil), base...), protocol.ToolSpec{Name: "c"}),
		"empty":       nil,
	} {
		if toolSpecsDigest(changed) == toolSpecsDigest(base) {
			t.Errorf("a changed %s left the digest unchanged", name)
		}
	}
}

// Ids the model chose may hold any character; a ref keeps the store's alphabet and stays stable.
func TestRefIDKeepsRefsInsideTheStoreAlphabet(t *testing.T) {
	if got := refID("unit-1"); got != "unit-1" {
		t.Errorf("a plain id changed: %q", got)
	}
	odd := "naïve id/with spaces\nand a very long tail " + strings.Repeat("z", 200)
	a, b := refID(odd), refID(odd)
	if a != b || a == odd || refID(odd+"x") == a {
		t.Errorf("refID(odd) = %q, %q: want stable, distinct, rewritten", a, b)
	}
	alphabet := regexp.MustCompile(`^[A-Za-z0-9._:/@#+=%~-]{1,96}$`)
	if !alphabet.MatchString("ts:unit:"+a) || !strings.HasPrefix(a, "h") {
		t.Errorf("ref id %q is outside the store's alphabet", a)
	}
}

// A capacity rejection retried on the same model and a failover to a second model are three attempts
// in total here: each has its own envelope, the rejected ones end unknown, the answered one answered.
func TestEveryAttemptHasItsOwnEnvelope(t *testing.T) {
	const small, large = config.ModelRef("test/small"), config.ModelRef("test/large")
	ps := &sequenceProvider{errs: []error{
		&protocol.ProviderError{Class: protocol.ClassCapacity, Err: errors.New("too long")},
		&protocol.ProviderError{Class: protocol.ClassAvailability, Err: errors.New("overloaded")},
	}}
	pl := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
	ms, ml := testModel(small, ps), testModel(large, pl)
	store := envStore("att")
	store.messages = oldRows(60) // enough rows for the halved window of the retry to be a window
	loop := Loop{Models: map[config.ModelRef]Model{small: ms, large: ml}, Store: store, Tools: fakeTools{}}
	result, err := loop.Run(context.Background(), "att", Options{Session: small, Failover: []config.ModelRef{large}, MaxSteps: 2, RunID: "r"})
	if err != nil || result.Status != StatusCompleted {
		t.Fatalf("result %+v err %v", result, err)
	}
	envs := store.envelopes()
	want := []string{"unknown:capacity_rejected", "unknown:provider_error", "answered"}
	if got := states(envs); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("envelope states = %v, want %v", got, want)
	}
	for i, env := range envs {
		if env.Attempt != i || env.Step != 1 {
			t.Errorf("envelope %d: step %d attempt %d, want step 1 attempt %d", i, env.Step, env.Attempt, i)
		}
	}
	// One admission per provider attempt: the clients were called three times in all, once per envelope.
	if calls := ps.calls + len(pl.seen); calls != len(envs) || store.admissions != len(envs) {
		t.Errorf("provider attempts=%d admissions=%d envelopes=%d, want equal", calls, store.admissions, len(envs))
	}
	ids := map[string]bool{}
	for _, env := range envs {
		ids[env.RequestID] = true
	}
	if len(ids) != 3 {
		t.Errorf("request ids are not distinct: %v", ids)
	}
}

type sequenceProvider struct {
	errs  []error
	calls int
}

func (p *sequenceProvider) Model() string { return "seq" }
func (p *sequenceProvider) Complete(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	defer func() { p.calls++ }()
	if p.calls < len(p.errs) {
		return protocol.ProviderResponse{}, p.errs[p.calls]
	}
	return protocol.ProviderResponse{}, errors.New("unexpected extra request")
}

// A provider error, a network error and a cancelled context all leave the request unknown: none of
// them proves the request was not delivered, and none is recorded as failed or answered.
func TestUndeliveredOrUnansweredRequestsAreUnknown(t *testing.T) {
	cases := map[string]struct {
		err    error
		reason string
		kind   string
	}{
		"provider error": {&protocol.ProviderError{Class: protocol.ClassAuth, Err: errors.New("denied")}, "provider_error", KindProviderAuth},
		"network error":  {errors.New("connection reset by peer"), "provider_error", KindProviderAvailability},
		"cancelled":      {context.Canceled, "cancelled", KindCancelled},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store := envStore("unk")
			loop := Loop{Models: testModels(&sequenceProvider{errs: []error{tc.err}}), Store: store, Tools: fakeTools{}}
			ctx := context.Background()
			if name == "cancelled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				loop.Models = testModels(cancelAfterProvider{cancel: cancel})
			}
			result, _ := loop.Run(ctx, "unk", Options{Session: testRef, MaxSteps: 2})
			if result.Status == StatusCompleted {
				t.Fatalf("result %+v", result)
			}
			envs := store.envelopes()
			if len(envs) != 1 || envs[0].State != session.RequestUnknown || envs[0].Reason != tc.reason {
				t.Fatalf("envelopes = %v, want one unknown:%s", states(envs), tc.reason)
			}
			if store.cause["kind"] != tc.kind {
				t.Errorf("run cause = %v, want %s", store.cause["kind"], tc.kind)
			}
		})
	}
}

type cancelAfterProvider struct{ cancel context.CancelFunc }

func (p cancelAfterProvider) Model() string { return "cancel" }
func (p cancelAfterProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.cancel()
	return protocol.ProviderResponse{}, ctx.Err()
}

// A context that ended before the request would be sent sends nothing and records no envelope.
func TestCancelledBeforeSendRecordsNothing(t *testing.T) {
	store := envStore("pre")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("never")}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	_, _ = loop.Run(ctx, "pre", Options{Session: testRef, MaxSteps: 2})
	if len(provider.seen) != 0 || len(store.envelopes()) != 0 {
		t.Fatalf("requests=%d envelopes=%d, want none", len(provider.seen), len(store.envelopes()))
	}
}

// R-1: a fenced session at admission sends nothing and runs no tool; the run ends failed/fenced and
// the failed envelope the store committed is the only record.
func TestFencedAtAdmissionSendsNothing(t *testing.T) {
	store := envStore("fa")
	store.admitErr = session.ErrFenced
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("never")}}
	tools := &scriptTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
		return protocol.ToolResult{OK: true}, nil
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: tools}
	result, err := loop.Run(context.Background(), "fa", Options{Session: testRef, MaxSteps: 3})
	if !errors.Is(err, session.ErrFenced) {
		t.Fatalf("err = %v, want ErrFenced", err)
	}
	assertExit(t, store, result, StatusFailed, KindFenced)
	if len(provider.seen) != 0 || tools.executed != 0 {
		t.Fatalf("requests=%d tools=%d: a fenced session sends and runs nothing", len(provider.seen), tools.executed)
	}
	if got := states(store.envelopes()); fmt.Sprint(got) != "[failed:fenced]" {
		t.Fatalf("envelopes = %v", got)
	}
}

// R-1: a fence that appears between the request and its answer keeps the answer out of the
// transcript, ends the envelope unknown, and neither retries the request nor runs the answer's tools.
func TestFencedBeforeAnswerStoresNothingAndRunsNothing(t *testing.T) {
	store := envStore("fb")
	store.fenceAnswer = true
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("1", "bash", `{"command":"rm -rf x"}`)}}, FinishReason: "tool_calls"},
		answerOf("never"),
	}}
	tools := &scriptTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
		return protocol.ToolResult{OK: true}, nil
	}}
	rows := len(store.messages)
	loop := Loop{Models: testModels(provider), Store: store, Tools: tools}
	result, err := loop.Run(context.Background(), "fb", Options{Session: testRef, MaxSteps: 3})
	if !errors.Is(err, session.ErrFenced) {
		t.Fatalf("err = %v, want ErrFenced", err)
	}
	assertExit(t, store, result, StatusFailed, KindFenced)
	if len(provider.seen) != 1 || tools.executed != 0 || len(store.messages) != rows {
		t.Fatalf("requests=%d tools=%d rows %d->%d: want one request, no tool, no new row", len(provider.seen), tools.executed, rows, len(store.messages))
	}
	if got := states(store.envelopes()); fmt.Sprint(got) != "[unknown:fenced_before_answer]" {
		t.Fatalf("envelopes = %v", got)
	}
}

func TestEmptyRetryIsSharedAcrossFailover(t *testing.T) {
	const other = config.ModelRef("test/other")
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("identityConflict=%t", conflict), func(t *testing.T) {
			store := envStore("fallback")
			first := answerOf("")
			if conflict {
				first.Meta = &protocol.ResponseMeta{Diagnostics: []string{protocol.DiagnosticConflictingResponseID}}
			}
			primary := &flakyProvider{script: []any{first, unavailable(protocol.ReasonServerError, 502, 0)}}
			backup := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf(""), answerOf("done")}}
			models := testModels(primary)
			models[other] = testModel(other, backup)
			loop := Loop{Store: store, Tools: fakeTools{}, Models: models}
			res, err := loop.Run(t.Context(), "fallback", Options{Session: testRef, Failover: []config.ModelRef{other}, MaxSteps: 1})
			if conflict {
				// The identity error must not take the step's empty-reply allowance.
				if err != nil || res.Final != "done" || len(primary.seen) != 1 || len(backup.seen) != 2 {
					t.Fatalf("conflict: err=%v, envelopes=%v", err, states(store.envelopes()))
				}
			} else {
				assertExit(t, store, res, StatusInterrupted, KindEmptyResponse)
				if len(primary.seen) != 2 || len(backup.seen) != 1 {
					t.Fatalf("failover replenished the empty-reply allowance: %v", states(store.envelopes()))
				}
			}
		})
	}
}

func TestEmptyRetryRespectsFenceAndCancellation(t *testing.T) {
	for _, kind := range []string{KindFenced, KindCancelled} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			store := envStore("guard")
			p := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if kind == KindFenced {
					store.admitErr = session.ErrFenced
				} else {
					cancel()
				}
				return protocol.ProviderResponse{FinishReason: "stop", Usage: completeFlatUsage(10, 20)}, nil
			}}
			loop := Loop{Store: store, Tools: fakeTools{}, Models: testModels(p)}
			res, err := loop.Run(ctx, "guard", Options{Session: testRef, MaxSteps: 1})
			if err == nil || store.cause["kind"] != kind || p.n != 1 || res.Usage.TotalTokens != 30 || len(store.messages) != 1 ||
				store.requests[0].State != session.RequestUnknown || store.requests[0].Reason != KindEmptyResponse {
				t.Fatalf("err=%v cause=%v usage=%+v envelopes=%v", err, store.cause, res.Usage, states(store.envelopes()))
			}
		})
	}
}

// Admission that cannot be written is a storage failure: nothing is sent.
func TestAdmissionStorageFailureSendsNothing(t *testing.T) {
	store := envStore("sf")
	store.admitErr = errors.New("database is locked")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("never")}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	result, _ := loop.Run(context.Background(), "sf", Options{Session: testRef, MaxSteps: 2})
	assertExit(t, store, result, StatusFailed, KindStorage)
	if len(provider.seen) != 0 {
		t.Fatalf("a request was sent without an envelope")
	}
}

// An answer the store cannot write leaves the request unknown, never answered.
func TestAnswerNotStoredLeavesTheRequestUnknown(t *testing.T) {
	store := envStore("ns")
	fs := &faultStore{memoryStore: store, failAppend: func(m protocol.Message) error {
		if m.Role == "assistant" {
			return errors.New("disk full")
		}
		return nil
	}}
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("lost")}}
	loop := Loop{Models: testModels(provider), Store: fs, Tools: fakeTools{}}
	result, _ := loop.Run(context.Background(), "ns", Options{Session: testRef, MaxSteps: 2})
	assertExit(t, store, result, StatusFailed, KindStorage)
	if got := states(store.envelopes()); fmt.Sprint(got) != "[unknown:answer_not_stored]" {
		t.Fatalf("envelopes = %v", got)
	}
}

type panicProvider struct{}

func (panicProvider) Model() string { return "panic" }
func (panicProvider) Complete(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	panic("adapter bug")
}

// A panic inside the client still settles the envelope: the request may have been sent.
func TestPanicInTheClientSettlesTheEnvelope(t *testing.T) {
	store := envStore("pn")
	loop := Loop{Models: testModels(panicProvider{}), Store: store, Tools: fakeTools{}}
	result, _ := loop.Run(context.Background(), "pn", Options{Session: testRef, MaxSteps: 2})
	assertExit(t, store, result, StatusFailed, KindPanic)
	if got := states(store.envelopes()); fmt.Sprint(got) != "[unknown:panic]" {
		t.Fatalf("envelopes = %v", got)
	}
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

type memoryStore struct {
	mu       sync.Mutex
	state    SessionState
	messages []protocol.Message
	thoughts map[int64]string
	steps    map[int64]any
	cause    map[string]any // sessions.error_json as last written

	// ts is the newest Task State version (Version 0: none); reasons lists the reason of every
	// version written, in order. inbox holds queued host edits. putErr fails every Task State write.
	ts      taskstate.State
	reasons []string
	inbox   []taskstate.QueuedEdit
	putErr  error

	// requests are the envelopes the loop admitted, in order, with the state the store's rules give
	// them (the real store's state machine: admitted -> answered | unknown | failed, terminal after).
	// admitErr fails every AdmitRequest with that error (session.ErrFenced stores a failed envelope
	// first, as the real store does); fenceAnswer makes AppendAnswered find the session fenced.
	requests    []*session.RequestEnvelope
	admitErr    error
	fenceAnswer bool
	admissions  int // AdmitRequest calls, whatever their result
	// incompleteEnvelopes stores every envelope lineage-incomplete, as the real store does for a cut
	// ref list.
	incompleteEnvelopes bool

	// executions are the admitted tool executions in order with their post record once committed (the
	// real store's machine: admitted -> completed | failed | outcome_unknown). edges are the committed
	// derived edges. execErr fails every AdmitExecution with that error; commitErr every
	// CommitToolResult (session.ErrFenced settles the execution first, as the real store does).
	executions []*memoryExecution
	edges      []session.DerivedEdge
	execErr    error
	commitErr  error
}

type memoryExecution struct {
	admission session.ExecutionAdmission
	post      *session.ExecutionResult
	fileEdges int
}

func (s *memoryStore) AdmitExecution(_ context.Context, a session.ExecutionAdmission) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.execErr != nil {
		return s.execErr
	}
	s.executions = append(s.executions, &memoryExecution{admission: a})
	return nil
}

func (s *memoryStore) CommitToolResult(_ context.Context, c ToolResultCommit) (int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var x *memoryExecution
	if c.Execution != nil {
		x = s.execution(c.Execution.ExecutionID)
		if x == nil {
			return 0, 0, session.ErrExecutionNotFound
		}
		if x.post != nil {
			return 0, 0, session.ErrInvalidTransition
		}
		if s.commitErr == nil || errors.Is(s.commitErr, session.ErrFenced) {
			post := *c.Execution
			x.post = &post
		}
	}
	if s.commitErr != nil {
		return 0, 0, s.commitErr
	}
	var version int64
	if c.Change != nil {
		v, err := s.putLocked(*c.Change)
		if err != nil {
			return 0, 0, err
		}
		version = v
	}
	if x != nil {
		for _, e := range c.Edges {
			if e.Kind == "file" {
				x.fileEdges++
			}
		}
	}
	s.messages = append(s.messages, c.Message)
	s.edges = append(s.edges, c.Edges...)
	return int64(len(s.messages) - 1), version, nil
}

func (s *memoryStore) ListAnsweredExecutions(_ context.Context, sessionID string, fromSeq int64) ([]session.AnsweredExecutionSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fromSeq < 0 {
		fromSeq = 0
	}
	answeredByReq := map[string]int64{}
	for _, r := range s.requests {
		if r.SessionID == sessionID && r.State == session.RequestAnswered && r.AnsweredSeq != nil && *r.AnsweredSeq >= fromSeq {
			answeredByReq[r.RequestID] = *r.AnsweredSeq
		}
	}
	var out []session.AnsweredExecutionSummary
	for _, x := range s.executions {
		if sessionID != "" && x.admission.SessionID != sessionID {
			continue
		}
		seq, ok := answeredByReq[x.admission.RequestID]
		if !ok {
			continue
		}
		outcome := session.OutcomeAdmitted
		postRef := ""
		var coverage session.Coverage
		if x.post != nil {
			outcome = x.post.Outcome
			postRef = x.post.PostRef
			coverage = x.post.Coverage
		}
		out = append(out, session.AnsweredExecutionSummary{
			AnsweredSeq:      seq,
			RequestID:        x.admission.RequestID,
			ExecutionID:      x.admission.ExecutionID,
			ToolCallID:       x.admission.ToolCallID,
			ParentToolCallID: x.admission.ParentToolCallID,
			ToolName:         x.admission.ToolName,
			PreRef:           x.admission.PreRef,
			PostRef:          postRef,
			PreUnavailable:   x.admission.PreUnavailable,
			Coverage:         coverage,
			Outcome:          outcome,
			FileEdgeCount:    x.fileEdges,
		})
	}
	slices.SortStableFunc(out, func(a, b session.AnsweredExecutionSummary) int {
		switch {
		case a.AnsweredSeq < b.AnsweredSeq:
			return -1
		case a.AnsweredSeq > b.AnsweredSeq:
			return 1
		default:
			return 0
		}
	})
	return out, nil
}

func (s *memoryStore) execution(id string) *memoryExecution {
	for _, x := range s.executions {
		if x.admission.ExecutionID == id {
			return x
		}
	}
	return nil
}

func (s *memoryStore) Get(context.Context, string) (SessionState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, nil
}
func (s *memoryStore) Transcript(_ context.Context, _ string, fromSeq int64, fn func(int64, protocol.Message) error) error {
	s.mu.Lock()
	rows := append([]protocol.Message(nil), s.messages...)
	s.mu.Unlock()
	for seq := max(fromSeq, 0); seq < int64(len(rows)); seq++ {
		if err := fn(seq, rows[seq]); err != nil {
			return err
		}
	}
	return nil
}
func (s *memoryStore) AppendMessage(_ context.Context, _ string, m protocol.Message, change *TaskStateChange) (int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var version int64
	if change != nil {
		v, err := s.putLocked(*change)
		if err != nil {
			return 0, 0, err
		}
		version = v
	}
	s.messages = append(s.messages, m)
	return int64(len(s.messages) - 1), version, nil
}
func (*memoryStore) ChargeRecovery(context.Context, session.RunOwner, string) error {
	return errors.New("memory fixture has no durable recovery contract")
}

func (s *memoryStore) AdmitRequest(_ context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.admissions++
	env := session.RequestEnvelope{
		RequestID: a.RequestID, SessionID: a.SessionID, RunID: a.RunID, Step: a.Step, Attempt: a.Attempt, Purpose: a.Purpose,
		State: session.RequestAdmitted, FirstSeq: a.FirstSeq, LastSeq: a.LastSeq, Refs: a.Refs, ToolSpecsDigest: a.ToolSpecsDigest,
		Effort: a.Effort, ProjectionVersion: a.ProjectionVersion, LineageComplete: a.LineageComplete && !s.incompleteEnvelopes,
	}
	if errors.Is(s.admitErr, session.ErrFenced) {
		env.State, env.Reason = session.RequestFailed, session.ReasonFenced
	}
	if s.admitErr != nil && !errors.Is(s.admitErr, session.ErrFenced) {
		return session.RequestEnvelope{}, s.admitErr
	}
	if s.admitErr == nil {
		for i, row := range a.Tail {
			if row.Seq != int64(len(s.messages)+i) || row.Seq != *a.LastSeq-int64(len(a.Tail)-1-i) {
				return session.RequestEnvelope{}, session.ErrTaskStateConflict
			}
		}
		for _, row := range a.Tail {
			s.messages = append(s.messages, row.Message)
		}
	}
	s.requests = append(s.requests, &env)
	return env, s.admitErr
}
func (s *memoryStore) AppendAnswered(_ context.Context, _ string, requestID string, m protocol.Message, displayThought string, usage *protocol.Usage) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	env := s.request(requestID)
	if env == nil || env.State != session.RequestAdmitted {
		return 0, session.ErrInvalidTransition
	}
	if s.fenceAnswer {
		env.State, env.Reason = session.RequestUnknown, session.ReasonFencedAnswer
		return 0, session.ErrFenced
	}
	s.messages = append(s.messages, m)
	seq := int64(len(s.messages) - 1)
	if displayThought != "" {
		if s.thoughts == nil {
			s.thoughts = make(map[int64]string)
		}
		s.thoughts[seq] = displayThought
	}
	if usage != nil {
		s.state.Usage = *usage
	}
	env.State, env.AnsweredSeq = session.RequestAnswered, &seq
	return seq, nil
}
func (s *memoryStore) SettleRequest(_ context.Context, requestID string, st session.Settlement) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	env := s.request(requestID)
	if env == nil {
		return session.ErrRequestNotFound
	}
	if env.State != session.RequestAdmitted {
		return session.ErrInvalidTransition
	}
	env.State, env.Reason = st.To, st.Reason
	return nil
}
func (s *memoryStore) request(id string) *session.RequestEnvelope {
	for _, env := range s.requests {
		if env.RequestID == id {
			return env
		}
	}
	return nil
}

// envelopes returns a copy of the admitted envelopes.
func (s *memoryStore) envelopes() []session.RequestEnvelope {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]session.RequestEnvelope, len(s.requests))
	for i, env := range s.requests {
		out[i] = *env
	}
	return out
}
func (s *memoryStore) AppendStep(_ context.Context, _ string, step int64, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.steps == nil {
		s.steps = map[int64]any{}
	}
	s.steps[step] = v
	return nil
}
func (s *memoryStore) NextStep(context.Context, string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.steps)) + 1, nil
}
func (s *memoryStore) NewestMessageSeq(context.Context, string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.messages)) - 1, nil
}
func (s *memoryStore) TaskState(context.Context, string) (taskstate.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ts.Clone(), nil
}
func (s *memoryStore) InboxEdits(context.Context, string) ([]taskstate.QueuedEdit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]taskstate.QueuedEdit(nil), s.inbox...), nil
}
func (s *memoryStore) PutTaskState(_ context.Context, _ string, change TaskStateChange) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putLocked(change)
}

// putLocked applies the store's rules: base must be the newest version, the write stores a copy and
// consumes the applied edits.
func (s *memoryStore) putLocked(change TaskStateChange) (int64, error) {
	if s.putErr != nil {
		return 0, s.putErr
	}
	if change.Next.Version != s.ts.Version {
		return 0, fmt.Errorf("task state conflict: base %d, newest %d", change.Next.Version, s.ts.Version)
	}
	next := change.Next.Clone()
	next.Version = s.ts.Version + 1
	s.ts = next
	s.reasons = append(s.reasons, change.Reason)
	if change.InboxThrough > 0 {
		kept := s.inbox[:0]
		for _, e := range s.inbox {
			if e.Seq > change.InboxThrough {
				kept = append(kept, e)
			}
		}
		s.inbox = kept
	}
	return next.Version, nil
}

// queue adds a host edit as the runtime's EditTaskState would.
func (s *memoryStore) queue(e taskstate.Edit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seq := int64(len(s.inbox)) + 1
	if n := len(s.inbox); n > 0 {
		seq = s.inbox[n-1].Seq + 1
	}
	s.inbox = append(s.inbox, taskstate.QueuedEdit{Seq: seq, At: time.Now().UTC(), Edit: e})
}

// seed stores the workflow and work-unit seeds as version 1, as a Start would.
// seedGoal stores the user row every real session has before its first request: a request records the
// transcript window it was built from, and a window of no rows cannot be recorded.
func (s *memoryStore) seedGoal() {
	s.messages = append(s.messages, protocol.Message{Role: "user", Content: s.state.Goal})
}
func (s *memoryStore) seed(t *testing.T, workflowJSON, workUnitsJSON []byte) {
	t.Helper()
	next := s.ts.Clone()
	if _, err := next.Seed(workflowJSON, workUnitsJSON); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutTaskState(context.Background(), s.state.ID, TaskStateChange{Reason: taskstate.ReasonStart, Next: next}); err != nil {
		t.Fatal(err)
	}
}
func (s *memoryStore) Update(_ context.Context, _ string, p SessionPatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Status != nil {
		s.state.Status = *p.Status
	}
	if p.ClearFinal {
		s.state.Final = ""
	} else if p.Final != nil {
		s.state.Final = *p.Final
	}
	if p.ClearError {
		s.cause = nil
	} else if p.Error != nil {
		s.cause = p.Error
	}
	if p.Usage != nil {
		s.state.Usage = *p.Usage
	}
	return nil
}

type scriptedProvider struct {
	mu        sync.Mutex
	responses []protocol.ProviderResponse
	seen      []protocol.ProviderRequest
}

func (p *scriptedProvider) Model() string { return "fake" }
func (p *scriptedProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen = append(p.seen, req)
	if len(p.responses) == 0 {
		return protocol.ProviderResponse{}, errors.New("no scripted response")
	}
	r := p.responses[0]
	p.responses = p.responses[1:]
	return r, nil
}

type fakeTools struct{}

func (fakeTools) Specs(allow []string) []protocol.ToolSpec {
	all := []protocol.ToolSpec{{Name: "bash"}, {Name: "apply_patch"}}
	if allow == nil {
		return all
	}
	set := map[string]bool{}
	for _, n := range allow {
		set[n] = true
	}
	out := []protocol.ToolSpec{}
	for _, s := range all {
		if set[s.Name] {
			out = append(out, s)
		}
	}
	return out
}
func (fakeTools) Execute(_ context.Context, name string, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	switch name {
	case "bash":
		code := 0
		if fmt.Sprint(args["command"]) == "test-fail" {
			code = 1
		}
		raw, _ := json.Marshal(map[string]any{"exitCode": code})
		return protocol.ToolResult{OK: code == 0, Content: string(raw)}, nil
	case "apply_patch":
		return protocol.ToolResult{OK: true, Content: `{"changed":true}`, MutatesWorkspace: true}, nil
	}
	return protocol.ToolResult{}, errors.New("unknown tool")
}

func call(id, name, args string) protocol.ToolCall {
	return protocol.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}
}

// Every request carries the transcript from windowStartSeq, newest rows included, cut to the budget
// by whole groups: the 100 old user rows do not all fit the small model, the rows the run wrote do.
func TestLoopWorkflowAndWindowedTranscript(t *testing.T) {
	store := &memoryStore{state: SessionState{ID: "s1", Goal: "fix it", Status: "running"}, steps: map[int64]any{}}
	for i := range 100 {
		store.messages = append(store.messages, protocol.Message{Role: "user", Content: fmt.Sprintf("old-%d %s", i, strings.Repeat("x", 200))})
	}
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("1", "bash", `{"command":"test-fail"}`)}}},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("2", "apply_patch", `{}`)}}},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("3", "bash", `{"command":"test-pass"}`)}}},
		{Message: protocol.Message{Content: "done"}},
	}}
	workflow := []byte(`{"id":"wf","entry":"diagnose","facts":{"failed":false,"changed":false,"passed":false},"actions":{"diagnose":{"allowedTools":["shell"],"outcomes":[{"when":{"result":"exitCode","notEquals":0},"set":{"failed":true}}],"routes":[{"to":"repair","when":{"fact":"failed","equals":true}}]},"repair":{"allowedTools":["apply_patch"],"outcomes":[{"when":{"tool":"apply_patch","ok":true},"set":{"changed":true}}],"completeWhen":{"fact":"changed","equals":true},"routes":[{"to":"verify"}]},"verify":{"terminal":true,"allowedTools":["shell"],"outcomes":[{"when":{"result":"exitCode","equals":0},"set":{"passed":true}}],"completeWhen":{"fact":"passed","equals":true}}}}`)
	model := testModel(testRef, provider)
	model.Context, model.Output = 6000, 1000
	loop := Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: store, Tools: fakeTools{}}
	store.seed(t, workflow, nil)
	result, err := loop.Run(context.Background(), "s1", Options{Session: testRef, MaxSteps: 8})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || result.Final != "done" {
		t.Fatalf("result=%#v", result)
	}
	if len(provider.seen) != 4 {
		t.Fatalf("requests=%d", len(provider.seen))
	}
	for i, req := range provider.seen {
		transcript := req.Messages[2:] // System, Task State block
		if len(transcript) == 0 || len(transcript) >= 100+2*i {
			t.Fatalf("request %d holds %d transcript rows, want the newest rows cut to the budget", i, len(transcript))
		}
		newest := store.messages[100+2*i-1]
		if got := transcript[len(transcript)-1]; got.Role != newest.Role || got.Content != newest.Content {
			t.Fatalf("request %d ends with %+v, want the newest stored row %+v", i, got, newest)
		}
		if i > 0 && transcript[len(transcript)-2].Role != "assistant" {
			t.Fatalf("request %d: tool result without its assistant row: %+v", i, transcript[len(transcript)-2:])
		}
	}
	record := store.steps[1].(stepRecord)
	if record.Window == nil || record.Window.Dropped == 0 || record.Window.FirstSeq <= 0 {
		t.Fatalf("step window = %+v, want old groups dropped", record.Window)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyStep(raw); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
}

func TestWorkflowCannotRequestUnobtainableEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		opts         Options
	}{
		{"no route", `"outcomes":[{"set":{"done":true}}]`, Options{}},
		{"no writer", `"terminal":true,"completeWhen":{"fact":"tested"}`, Options{}},
		{"empty set", `"terminal":true,"completeWhen":{"fact":"tested"},"outcomes":[{"set":{}}]`, Options{}},
		{"unrelated evidence", `"terminal":true,"completeWhen":{"all":[{"fact":"edited"},{"fact":"tested"}]},"outcomes":[{"when":{"tool":"apply_patch"},"set":{"edited":true}},{"when":{"tool":"bash"},"set":{"tested":true}}]`, Options{ToolDenylist: []string{"bash"}}},
		{"disabled completion", `"terminal":true,"completeWhen":false,"outcomes":[{"set":{"tested":true}}]`, Options{}},
		{"empty catalog", `"terminal":true,"completeWhen":{"fact":"tested"},"outcomes":[{"when":{"ok":true},"set":{"tested":true}}]`, Options{ToolAllowlist: []string{}}},
		{"denied alternatives", `"terminal":true,"completeWhen":{"fact":"tested"},"outcomes":[{"when":{"any":[{"tool":"shell"},{"tool":["apply_patch","missing"]}]},"set":{"tested":true}}]`, Options{ToolDenylist: []string{"bash", "apply_patch"}, Interactive: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newState("blocked")
			store.seed(t, []byte(`{"id":"test","actions":{"verify":{`+tc.action+`}}}`), nil)
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answer("done")}}
			tc.opts.Session, tc.opts.MaxSteps = testRef, 2
			result, err := (&Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}).Run(t.Context(), "blocked", tc.opts)
			assertExit(t, store, result, StatusFailed, KindConfig)
			if err == nil || !strings.Contains(err.Error(), "verify") || len(p.seen) != 0 || len(store.requests) != 0 || len(blockedRows(store)) != 0 || result.Final != "" {
				t.Fatalf("err=%v requests=%d result=%+v", err, len(p.seen), result)
			}
		})
	}
}

func TestWorkflowAdmissionPreservesCancellation(t *testing.T) {
	for _, tc := range []struct {
		cause error
		kind  string
	}{{ErrUserStopped, KindCancelled}, {ErrRunDeadline, KindDeadline}} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			store := newState("discover")
			store.seed(t, []byte(finishableWorkflow), nil)
			p := &scriptedProvider{}
			loop := Loop{Models: testModels(p), Store: store, Tools: catalogFake{}, DiscoverTools: func(context.Context) { cancel(tc.cause) }}
			result, err := loop.Run(ctx, "discover", Options{Session: testRef})
			assertExit(t, store, result, StatusInterrupted, tc.kind)
			if !errors.Is(err, tc.cause) || len(p.seen) != 0 || len(store.requests) != 0 {
				t.Fatalf("cancelled discovery: %+v, %v, requests=%d", result, err, len(p.seen))
			}
		})
	}
}

func TestWorkflowChecksTheCurrentActionOnly(t *testing.T) {
	store := newState("stages")
	store.seed(t, []byte(`{"id":"wf","entry":"check","actions":{
		"check":{"outcomes":[{"when":{"all":[{"any":[{"tool":"missing"},{"tool":["shell","missing"]}]},{"not":{"ok":false}}]},"set":{"tested":true}}],
		"routes":[{"to":"repair","when":{"fact":"tested"}}]},
		"repair":{"terminal":true,"allowedTools":["bash"],"completeWhen":{"fact":"edited"},
		"outcomes":[{"when":{"tool":"apply_patch"},"set":{"edited":true}}]}}}`), nil)
	p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("check"), answer("not fixed")}}
	result, err := (&Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}).Run(t.Context(), "stages", Options{Session: testRef, MaxSteps: 3})
	assertExit(t, store, result, StatusFailed, KindConfig)
	if err == nil || !strings.Contains(err.Error(), "repair") || len(p.seen) != 1 || store.ts.Workflow.CurrentAction != "repair" || store.ts.Workflow.Facts["tested"] != true {
		t.Fatalf("lost progress or admitted a blocked step: %+v, %v, requests=%d", store.ts.Workflow, err, len(p.seen))
	}
}

func TestWorkflowPauseDoesNotStartAnotherStep(t *testing.T) {
	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			store := newState("pause")
			store.seed(t, []byte(`{"id":"wf","actions":{"review":{"terminal":true,
				"outcomes":[{"when":{"tool":"bash","ok":true},"set":{"verified":true}}],
				"completeWhen":{"fact":"verified"},"gates":[{"type":"human","id":"ship"}]}}}`), nil)
			brief := "include the verification result"
			p := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				store.queue(taskstate.Edit{Brief: &brief})
				return shellCall("verify"), nil
			}}
			loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}
			result, err := loop.Run(t.Context(), "pause", Options{Session: testRef, MaxSteps: limit})
			assertExit(t, store, result, StatusWaitingGate, KindWorkflowGate)
			if err != nil || !result.WaitingGate || result.Final != "" || p.n != 1 || len(store.steps) != 1 || len(store.inbox) != 1 {
				t.Fatalf("pause: %+v %v, requests=%d steps=%d inbox=%d", result, err, p.n, len(store.steps), len(store.inbox))
			}
			wf, err := store.ts.RestoreWorkflow()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := wf.Approve("ship", "owner"); err != nil {
				t.Fatal(err)
			}
			store.ts.SetWorkflow(wf)
			store.state.Status = StatusRunning
			report := &scriptedProvider{responses: []protocol.ProviderResponse{answer("verified")}}
			loop.Models = testModels(report)
			result, err = loop.Run(t.Context(), "pause", Options{Session: testRef, MaxSteps: 1})
			if err != nil || result.Final != "verified" || len(report.seen) != 1 || !strings.Contains(taskBlock(report.seen[0]), brief) || len(store.inbox) != 0 {
				t.Fatalf("resume lost input: %+v %v, inbox=%d", result, err, len(store.inbox))
			}
		})
	}
}

func TestLoopRejectsPrematureFinal(t *testing.T) {
	store := &memoryStore{state: SessionState{ID: "s2", Goal: "verify", Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "done too early"}}, {Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("1", "bash", `{"command":"test-pass"}`)}}}, {Message: protocol.Message{Content: "done"}}}}
	workflow := []byte(`{"id":"wf","facts":{"passed":false},"actions":{"verify":{"terminal":true,"allowedTools":["shell"],"outcomes":[{"when":{"result":"exitCode","equals":0},"set":{"passed":true}}],"completeWhen":{"fact":"passed","equals":true}}}}`)
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	store.seed(t, workflow, nil)
	result, err := loop.Run(context.Background(), "s2", Options{Session: testRef, MaxSteps: 5})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" {
		t.Fatalf("result=%#v", result)
	}
	found := false
	for _, m := range store.messages {
		if m.Role == "user" && len(m.Content) > 0 && m.Content[:min(8, len(m.Content))] == "Workflow" {
			found = true
			if m.Origin != protocol.OriginCompletionBlocked {
				t.Fatalf("workflow correction origin=%q, want completion_blocked", m.Origin)
			}
		}
	}
	if !found {
		t.Fatal("missing workflow correction message")
	}
	// The model sees the correction: the next request ends with it.
	next := provider.seen[1].Messages
	if last := next[len(next)-1]; last.Origin != protocol.OriginCompletionBlocked {
		t.Fatalf("request after the blocked final ends with %+v, want the correction", last)
	}
}

type cancelProvider struct{}

func (cancelProvider) Model() string { return "cancel" }
func (cancelProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	<-ctx.Done()
	return protocol.ProviderResponse{}, ctx.Err()
}

func TestLoopPersistsInterruptionOnCancellation(t *testing.T) {
	store := &memoryStore{state: SessionState{ID: "cancel", Goal: "wait", Status: "running"}, steps: map[int64]any{}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop := Loop{Models: testModels(cancelProvider{}), Store: store, Tools: fakeTools{}}
	_, err := loop.Run(ctx, "cancel", Options{Session: testRef, MaxSteps: 2})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if store.state.Status != "interrupted" {
		t.Fatalf("status=%s", store.state.Status)
	}
}

// Each system layer is one system message after the base prompt; a blank layer adds nothing.
func TestLoopAddsSystemLayers(t *testing.T) {
	store := &memoryStore{
		state: SessionState{ID: "skills", Goal: "build", Status: "running"},
		steps: map[int64]any{},
	}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "done"}}}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	_, err := loop.Run(context.Background(), "skills", Options{
		Session:  testRef,
		MaxSteps: 2,
		SystemLayers: []SystemLayer{
			{Kind: "project-instructions", Source: "/ws/AGENTS.md", Text: "Skill instruction: use repository conventions."},
			{Kind: "skills", Source: "skills", Text: "   "},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(provider.seen) != 1 {
		t.Fatalf("requests=%d", len(provider.seen))
	}
	messages := provider.seen[0].Messages
	if len(messages) < 3 {
		t.Fatalf("messages=%#v", messages)
	}
	if messages[0].Role != "system" || messages[1].Role != "system" {
		t.Fatalf("system messages=%#v", messages[:2])
	}
	if messages[1].Content != "Skill instruction: use repository conventions." {
		t.Fatalf("layer=%q", messages[1].Content)
	}
	if messages[2].Role == "system" && messages[2].Content == "   " {
		t.Fatalf("a blank layer was sent: %#v", messages)
	}
}

// The denylist names the command tool by its pre-ADR-0019 name: it still denies bash.
func TestLoopToolDenylistHidesAndRejectsDeniedTool(t *testing.T) {
	store := &memoryStore{
		state: SessionState{ID: "deny", Goal: "test deny", Status: "running"},
		steps: map[int64]any{},
	}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{
			Message: protocol.Message{
				Role: "assistant",
				ToolCalls: []protocol.ToolCall{
					call("blocked-shell", "bash", `{"command":"echo should-not-run"}`),
				},
			},
			FinishReason: "tool_calls",
		},
		{
			Message:      protocol.Message{Role: "assistant", Content: "done"},
			FinishReason: "stop",
		},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	result, err := loop.Run(context.Background(), "deny", Options{
		Session:      testRef,
		MaxSteps:     2,
		ToolDenylist: []string{"shell"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" {
		t.Fatalf("result=%#v", result)
	}
	if len(provider.seen) == 0 {
		t.Fatal("provider did not receive request")
	}
	for _, spec := range provider.seen[0].Tools {
		if spec.Name == "bash" {
			t.Fatalf("denied shell leaked into provider tools: %#v", provider.seen[0].Tools)
		}
	}
	foundDeniedResult := false
	for _, message := range store.messages {
		if message.Role == "tool" && message.ToolCallID == "blocked-shell" {
			foundDeniedResult = strings.Contains(message.Content, "not allowed")
		}
	}
	if !foundDeniedResult {
		t.Fatalf("denied tool result missing from messages: %#v", store.messages)
	}
}

func TestLoopToolDenylistRemovesSpecAndRejectsDirectCall(t *testing.T) {
	store := &memoryStore{
		state: SessionState{ID: "deny", Goal: "do not shell", Status: "running"},
		steps: map[int64]any{},
	}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{
			Message: protocol.Message{
				ToolCalls: []protocol.ToolCall{call("deny-1", "bash", `{"command":"echo should-not-run"}`)},
			},
			FinishReason: "tool_calls",
		},
		{
			Message:      protocol.Message{Content: "done"},
			FinishReason: "stop",
		},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	result, err := loop.Run(context.Background(), "deny", Options{
		Session:      testRef,
		MaxSteps:     3,
		ToolDenylist: []string{"bash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" {
		t.Fatalf("result=%#v", result)
	}
	if len(provider.seen) == 0 {
		t.Fatal("provider request missing")
	}
	for _, spec := range provider.seen[0].Tools {
		if spec.Name == "bash" {
			t.Fatalf("denied tool leaked into provider request: %#v", provider.seen[0].Tools)
		}
	}
	foundDenied := false
	for _, message := range store.messages {
		if message.Role == "tool" && message.ToolCallID == "deny-1" {
			foundDenied = strings.Contains(message.Content, "not allowed")
		}
	}
	if !foundDenied {
		t.Fatalf("denied tool result missing: %#v", store.messages)
	}
}

// A model that calls the command tool by its old name (a resumed history still shows "shell") is told
// the new name and nothing runs; once bash is denied as well, the old name gets the plain refusal.
func TestLoopCallByRenamedToolNameIsCorrected(t *testing.T) {
	for _, tc := range []struct {
		name     string
		denylist []string
		want     string
	}{
		{"offered", nil, "tool shell was renamed to bash: call bash with the same arguments"},
		{"denied", []string{"bash"}, "tool is not allowed in the current working set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryStore{state: SessionState{ID: "renamed", Goal: "g", Status: "running"}, steps: map[int64]any{}}
			store.seedGoal()
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{
				toolStep(call("old-1", "shell", `{"command":"echo x"}`)),
				answer("done"),
			}}
			tools := &tierTools{}
			loop := Loop{Models: testModels(provider), Store: store, Tools: tools}
			result, err := loop.Run(context.Background(), "renamed", Options{
				Session: testRef, MaxSteps: 3, ToolDenylist: tc.denylist,
			})
			if err != nil || result.Status != "completed" {
				t.Fatalf("result=%#v err=%v", result, err)
			}
			if len(tools.executed) != 0 {
				t.Fatalf("executed %v, want nothing", tools.executed)
			}
			var content string
			for _, message := range store.messages {
				if message.Role == "tool" && message.ToolCallID == "old-1" {
					content = message.Content
				}
			}
			if !strings.Contains(content, tc.want) {
				t.Fatalf("tool result = %q, want it to contain %q", content, tc.want)
			}
		})
	}
}

// fakeChecks is a Checks whose verdicts come from per-check queues of statuses; an empty queue passes.
type fakeChecks struct {
	all, required []string
	queue         map[string][]string
	err           error
	calls         []string // "<workUnitID>:<ids>"
	seq           int64
	mutations     int  // Mutated calls: side-effect tools completed
	setChanged    bool // the approved set was changed since: SetApproved is false
}

func (f *fakeChecks) Configured() ([]string, []string) { return f.all, f.required }

func (f *fakeChecks) Mutated() { f.mutations++ }

func (f *fakeChecks) SetApproved(context.Context) (bool, error) { return !f.setChanged, nil }

func (f *fakeChecks) Decide(ctx context.Context, ids []string, unit string) ([]evaluator.Verdict, error) {
	f.calls = append(f.calls, unit+":"+strings.Join(ids, ","))
	if f.err != nil {
		return nil, f.err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]evaluator.Verdict, 0, len(ids))
	for _, id := range ids {
		status := evaluator.StatusPassed
		if q := f.queue[id]; len(q) > 0 {
			status, f.queue[id] = q[0], q[1:]
		}
		if !slices.Contains(f.all, id) {
			status = evaluator.StatusError
		}
		// "episode:<status>" is a pass in an episode that did not close (ADR-0017): it decides nothing.
		episode := evaluator.EpisodeClosed
		if rest, ok := strings.CutPrefix(status, "episode:"); ok {
			status, episode = evaluator.StatusPassed, rest
		}
		f.seq++
		out = append(out, evaluator.Verdict{
			Result: evaluator.Result{Check: id, Kind: evaluator.KindTest, Status: status, Provenance: evaluator.ProvenanceRuntime,
				Seq: f.seq, Artifacts: []string{"sha256:" + strings.Repeat("a", 64)}},
			Passed:  status == evaluator.StatusPassed && episode == evaluator.EpisodeClosed,
			Tail:    "FAIL TestTransaction (" + status + ")",
			Episode: episode,
		})
	}
	return out, nil
}

// ADR-0017 at the completion gate: a required check the host has not approved, or whose definition
// changed while its episode ran, ends a non-interactive run failed/spec_unapproved at once, without a
// correction the model could not act on. A pass in a scope_changed episode is an ordinary failure the
// model is told about, under the episode's status.
func TestCompletionGateEndsOnUnapprovedChecks(t *testing.T) {
	for _, status := range []string{evaluator.StatusSpecUnapproved, "episode:" + evaluator.EpisodeSpecUnapproved} {
		t.Run(status, func(t *testing.T) {
			store := &memoryStore{state: SessionState{ID: "u", Goal: "g", Status: "running"}, steps: map[int64]any{}}
			store.seedGoal()
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "done"}, FinishReason: "stop"},
				{Message: protocol.Message{Content: "done again"}, FinishReason: "stop"},
			}}
			checks := &fakeChecks{all: []string{"go-test"}, required: []string{"go-test"}, queue: map[string][]string{"go-test": {status}}}
			result, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Checks: checks}).
				Run(context.Background(), "u", Options{Session: testRef, MaxSteps: 3})
			if !errors.Is(err, ErrChecksUnapproved) || result.Status != StatusFailed || store.cause["kind"] != KindSpecUnapproved {
				t.Fatalf("status=%s cause=%v err=%v", result.Status, store.cause, err)
			}
			if len(provider.seen) != 1 {
				t.Fatalf("the model was asked %d times, want once", len(provider.seen))
			}
			for _, m := range store.messages {
				if m.Origin == protocol.OriginCompletionBlocked {
					t.Fatalf("a correction was appended: %q", m.Content)
				}
			}
		})
	}
	t.Run("scope_changed", func(t *testing.T) {
		store := &memoryStore{state: SessionState{ID: "s", Goal: "g", Status: "running"}, steps: map[int64]any{}}
		store.seedGoal()
		provider := &scriptedProvider{responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Content: "done"}, FinishReason: "stop"},
			{Message: protocol.Message{Content: "done again"}, FinishReason: "stop"},
		}}
		checks := &fakeChecks{all: []string{"go-test"}, required: []string{"go-test"}, queue: map[string][]string{"go-test": {"episode:" + evaluator.EpisodeScopeChanged}}}
		result, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Checks: checks}).
			Run(context.Background(), "s", Options{Session: testRef, MaxSteps: 3})
		if err != nil || result.Status != StatusCompleted || result.Final != "done again" {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		var blocked string
		for _, m := range store.messages {
			if m.Origin == protocol.OriginCompletionBlocked {
				blocked = m.Content
			}
		}
		if !strings.Contains(blocked, "go-test: scope_changed") {
			t.Fatalf("correction: %q", blocked)
		}
	})
}

// The set-level gate: when the approved set was changed so that it requires nothing (emptied, its only
// required check removed or made optional), a non-interactive run still ends spec_unapproved, and no
// check is decided.
func TestCompletionGateRefusesAChangedSetThatRequiresNothing(t *testing.T) {
	store := &memoryStore{state: SessionState{ID: "e", Goal: "g", Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}}}
	checks := &fakeChecks{setChanged: true}
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Checks: checks}).
		Run(context.Background(), "e", Options{Session: testRef, MaxSteps: 3})
	if !errors.Is(err, ErrChecksUnapproved) || result.Status != StatusFailed || store.cause["kind"] != KindSpecUnapproved || len(checks.calls) != 0 {
		t.Fatalf("status=%s cause=%v err=%v decided=%v", result.Status, store.cause, err, checks.calls)
	}
}

// Every side-effect tool that completes (a file tool, the shell) tells the checks, so no episode closed
// before it is reused; a call that was denied and ran nothing does not.
func TestSideEffectToolsInvalidateInRunEpisodes(t *testing.T) {
	store := &memoryStore{state: SessionState{ID: "m", Goal: "g", Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			call("p", "apply_patch", `{"patch":"x"}`), call("s", "bash", `{"command":"ls"}`), call("r", "read_file", `{"path":"a"}`),
		}}, FinishReason: "tool_calls"},
		{Message: protocol.Message{Content: "done"}, FinishReason: "stop"},
	}}
	checks := &fakeChecks{all: []string{"go-test"}, required: []string{"go-test"}}
	if _, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Checks: checks}).
		Run(context.Background(), "m", Options{Session: testRef, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	if checks.mutations != 2 {
		t.Fatalf("Mutated called %d times, want 2 (apply_patch, shell; not the denied read_file)", checks.mutations)
	}
}

// I8 at the loop: work_unit_update cannot carry a check result; completing a unit decides its checks
// through the evaluator, records the verdicts on the unit, and completes it only when all pass.
func TestWorkUnitChecksAreDecidedByTheEvaluator(t *testing.T) {
	store := &memoryStore{
		state: SessionState{ID: "work-units", Goal: "repair the transaction bug", Status: "running"},
		steps: map[int64]any{},
	}
	store.seedGoal()
	complete := `{"id":"repair","status":"completed","summary":"verified","evidence":[{"requirement":"production path","ref":"service.go:42"}]}`
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{Content: "done too early"}, FinishReason: "stop"},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("forged", "work_unit_update",
			`{"id":"repair","status":"completed","verification_results":[{"check":"focused","status":"passed"}]}`)}}, FinishReason: "tool_calls"},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("first", "work_unit_update", complete)}}, FinishReason: "tool_calls"},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("second", "work_unit_update", complete)}}, FinishReason: "tool_calls"},
		{Message: protocol.Message{Content: "all work units complete"}, FinishReason: "stop"},
	}}
	checks := &fakeChecks{all: []string{"focused"}, queue: map[string][]string{"focused": {evaluator.StatusFailed}}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Checks: checks}
	store.seed(t, nil, []byte(`{"workUnits":[{"id":"repair","goal":"repair the transaction bug",
		"requiredEvidence":["production path"],"checks":["focused"]}]}`))
	result, err := loop.Run(context.Background(), "work-units", Options{Session: testRef, MaxSteps: 6})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusCompleted || result.Final != "all work units complete" {
		t.Fatalf("result=%#v", result)
	}
	toolRow := func(id string) protocol.Message {
		for _, m := range store.messages {
			if m.Role == "tool" && m.ToolCallID == id {
				return m
			}
		}
		t.Fatalf("no result for %s", id)
		return protocol.Message{}
	}
	if forged := toolRow("forged"); !strings.Contains(forged.Content, "cannot set verification_results") {
		t.Fatalf("a model-written check result was not refused: %s", forged.Content)
	}
	if first := toolRow("first"); !strings.Contains(first.Content, `"verdicts"`) || !strings.Contains(first.Content, "focused: failed") {
		t.Fatalf("a failing verdict did not refuse completion with the verdicts: %s", first.Content)
	}
	if second := toolRow("second"); !strings.Contains(second.Content, `"passed":true`) {
		t.Fatalf("passing completion lacks its verdict: %s", second.Content)
	}
	if want := []string{"repair:focused", "repair:focused"}; !slices.Equal(checks.calls, want) {
		t.Fatalf("evaluator calls=%v, want %v (the forged call must not run checks)", checks.calls, want)
	}
	unit := store.ts.WorkUnits.Items["repair"]
	if unit.Status != taskstate.WorkCompleted || len(unit.CheckResults) != 1 || unit.CheckResults[0].Status != evaluator.StatusPassed || unit.CheckResults[0].Seq != 2 {
		t.Fatalf("unit=%+v", unit)
	}
	blocked := 0
	for _, m := range store.messages {
		if m.Origin == protocol.OriginCompletionBlocked && strings.Contains(m.Content, "Work Unit completion gate rejected") {
			blocked++
		}
	}
	if blocked != 1 {
		t.Fatalf("completion_blocked rows=%d, want 1", blocked)
	}

	// Without an evaluator a unit's checks cannot be decided, so it cannot complete; an unconfigured
	// check cannot be listed.
	store2 := &memoryStore{state: SessionState{ID: "no-eval", Goal: "g", Status: "running"}, steps: map[int64]any{}}
	store2.seedGoal()
	store2.seed(t, nil, []byte(`{"workUnits":[{"id":"u","goal":"g","checks":["focused"]}]}`))
	provider2 := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			call("c", "work_unit_update", `{"id":"u","status":"completed"}`),
			call("n", "work_unit_create", `{"goal":"other","checks":["nope"]}`),
		}}, FinishReason: "tool_calls"},
		{Message: protocol.Message{Content: "stop"}, FinishReason: "stop"},
	}}
	// The unit cannot complete, so the gate keeps refusing the final answer until the step limit.
	result2, _ := (&Loop{Models: testModels(provider2), Store: store2, Tools: fakeTools{}}).Run(context.Background(), "no-eval", Options{Session: testRef, MaxSteps: 2})
	if result2.Status != StatusInterrupted || store2.cause["kind"] != KindMaxSteps {
		t.Fatalf("status=%s cause=%v, want interrupted/max_steps", result2.Status, store2.cause)
	}
	if store2.ts.WorkUnits.Items["u"].Status == taskstate.WorkCompleted || len(store2.ts.WorkUnits.Order) != 1 {
		t.Fatalf("units=%+v", store2.ts.WorkUnits)
	}
}

func TestWorkUnitRejectsIneligibleCompletionBeforeRunningChecks(t *testing.T) {
	store := newState("preflight")
	store.seed(t, nil, []byte(`[{"id":"fix","goal":"fix rollback","checks":["focused"],"requiredEvidence":["call path","reproduction"]},
		{"id":"other","goal":"independent work","checks":["focused"]}]`))
	checks := &fakeChecks{all: []string{"focused"}}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{
		toolStep(call("pending", "work_unit_update", `{"id":"other","status":"completed"}`),
			call("empty", "work_unit_update", `{"id":"fix","status":"completed","evidence":[{"requirement":"call path"},{"requirement":"reproduction","ref":" "}]}`)),
		toolStep(call("record", "work_unit_update", `{"id":"fix","evidence":[{"requirement":"call path","ref":"tx.go:18"},{"requirement":"reproduction","summary":"rollback skipped on error"}]}`),
			call("replace", "work_unit_update", `{"id":"fix","status":"completed","evidence":[]}`),
			call("finish", "work_unit_update", `{"id":"fix","status":"completed"}`),
			call("finish-other", "work_unit_update", `{"id":"other","status":"completed"}`)),
		answer("verified"),
	}}
	loop := Loop{Store: store, Models: testModels(p), Tools: fakeTools{}, Checks: checks}
	result, err := loop.Run(t.Context(), "preflight", Options{Session: testRef, MaxSteps: 3})
	if err != nil || result.Final != "verified" || !slices.Equal(checks.calls, []string{"fix:focused", "other:focused"}) {
		t.Fatalf("result=%+v err=%v decisions=%v", result, err, checks.calls)
	}
	if !slices.ContainsFunc(p.seen[0].Messages, func(m protocol.Message) bool {
		return strings.Contains(m.Content, "call path") && strings.Contains(m.Content, "reproduction")
	}) {
		t.Fatal("the first request did not tell the agent which evidence it needs")
	}
	for id, want := range map[string]string{"pending": "pending -> completed", "empty": "call path, reproduction", "replace": "call path, reproduction"} {
		if !slices.ContainsFunc(store.messages, func(m protocol.Message) bool {
			var refusal struct{ Error string }
			return m.Role == "tool" && m.ToolCallID == id && json.Unmarshal([]byte(m.Content), &refusal) == nil && strings.Contains(refusal.Error, want)
		}) {
			t.Errorf("%s: no actionable refusal naming %q", id, want)
		}
	}
	if u := store.ts.WorkUnits.Items["fix"]; u.Status != taskstate.WorkCompleted || len(u.Evidence) != 2 || len(u.CheckResults) != 1 || u.CheckResults[0].Seq != 1 {
		t.Fatalf("the rejected replacement lost recorded evidence or ran a check: %+v", u)
	}
}

func TestWorkUnitGateRespectsWorkflowToolAvailability(t *testing.T) {
	const units = `[{"id":"u","goal":"verify"}]`
	for _, tc := range []struct {
		name, workflow string
		opts           Options
		status, kind   string
		requests       int
	}{
		{"task denylist", "", Options{ToolDenylist: []string{"work_unit_update"}}, StatusFailed, KindConfig, 0},
		{"terminal waiting on denied update", `{"id":"wf","actions":{"work":{"terminal":true,"allowedTools":["work_unit_update"],"outcomes":[{"when":{"tool":"work_unit_update","ok":true},"set":{"done":true}}],"completeWhen":{"fact":"done","equals":true}}}}`, Options{ToolDenylist: []string{"work_unit_update"}}, StatusFailed, KindConfig, 0},
		{"task allowlist", "", Options{ToolAllowlist: []string{"work_unit_list"}}, StatusFailed, KindConfig, 0},
		{"conversation", "", Options{Interactive: true, ToolDenylist: []string{"work_unit_update"}}, StatusCompleted, "", 1},
		{"finishable workflow", `{"id":"wf","actions":{"done":{"terminal":true,"completeWhen":true,"allowedTools":[]}}}`, Options{Interactive: true}, StatusFailed, KindConfig, 0},
		{"human gate", `{"id":"wf","actions":{"done":{"terminal":true,"completeWhen":true,"allowedTools":[],"gates":[{"id":"review","type":"human","fact":"approved"}]}}}`, Options{}, StatusWaitingGate, KindWorkflowGate, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newState("gated")
			store.seed(t, []byte(tc.workflow), []byte(units))
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answer("done")}}
			tc.opts.Session = testRef
			result, err := (&Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}).Run(t.Context(), "gated", tc.opts)
			assertExit(t, store, result, tc.status, tc.kind)
			if (err != nil) != (tc.status == StatusFailed) || len(p.seen) != tc.requests || len(blockedRows(store)) != 0 || len(store.ts.Units().Incomplete()) != 1 {
				t.Fatalf("err=%v requests=%d corrections=%v units=%+v", err, len(p.seen), blockedRows(store), store.ts.WorkUnits)
			}
		})
	}
	t.Run("later action grants update", func(t *testing.T) {
		store := newState("staged")
		store.seed(t, []byte(`{"id":"wf","entry":"test","actions":{
			"test":{"allowedTools":["bash"],"outcomes":[{"when":{"tool":"bash","ok":true},"set":{"tested":true}}],"completeWhen":{"fact":"tested","equals":true},"routes":[{"to":"done"}]},
			"done":{"terminal":true,"completeWhen":true,"allowedTools":["work_unit_update"]}}}`), []byte(units))
		p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("test"),
			toolStep(call("finish", "work_unit_update", `{"id":"u","status":"completed"}`)), answer("verified")}}
		result, err := (&Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}).Run(t.Context(), "staged", Options{Session: testRef, MaxSteps: 3})
		if err != nil || result.Final != "verified" || store.ts.WorkUnits.Items["u"].Status != taskstate.WorkCompleted {
			t.Fatalf("later action could not close the unit: %+v %v", result, err)
		}
	})
}

// The completion gate decides every required check (design §4.7): a failing one appends a
// completion_blocked row naming the check, its status, artifacts and output tail, and the run goes on;
// once it passes the run completes. Optional checks are not decided by the gate.
func TestCompletionGateDecidesRequiredChecks(t *testing.T) {
	store := &memoryStore{state: SessionState{ID: "gate", Goal: "g", Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{Content: "done"}, FinishReason: "stop"},
		{Message: protocol.Message{Content: "done, fixed"}, FinishReason: "stop"},
	}}
	checks := &fakeChecks{all: []string{"go-test", "lint"}, required: []string{"go-test"},
		queue: map[string][]string{"go-test": {evaluator.StatusFailed}, "lint": {evaluator.StatusFailed, evaluator.StatusFailed}}}
	result, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Checks: checks}).
		Run(context.Background(), "gate", Options{Session: testRef, MaxSteps: 3})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusCompleted || result.Final != "done, fixed" {
		t.Fatalf("result=%+v", result)
	}
	if want := []string{":go-test", ":go-test"}; !slices.Equal(checks.calls, want) {
		t.Fatalf("gate decided %v, want only the required check twice", checks.calls)
	}
	var blocked string
	for _, m := range store.messages {
		if m.Origin == protocol.OriginCompletionBlocked {
			blocked = m.Content
		}
	}
	for _, want := range []string{"go-test: failed", "sha256:aaaa", "FAIL TestTransaction"} {
		if !strings.Contains(blocked, want) {
			t.Fatalf("completion_blocked row lacks %q:\n%s", want, blocked)
		}
	}
}

// Deciding checks is part of the run: cancellation interrupts it and an evaluator store failure ends
// it failed/storage. Neither counts as a check outcome.
func TestCheckDecisionFailuresEndTheRun(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status string
		kind   string
	}{
		{"cancelled", context.Canceled, StatusInterrupted, KindCancelled},
		{"store", fmt.Errorf("%w: disk full", evaluator.ErrStore), StatusFailed, KindStorage},
		{"workspace", errors.New("git diff: not a repository"), StatusFailed, KindConfig},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, viaUnit := range []bool{false, true} {
				store := &memoryStore{state: SessionState{ID: "f", Goal: "g", Status: "running"}, steps: map[int64]any{}}
				store.seedGoal()
				first := protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}
				if viaUnit {
					store.seed(t, nil, []byte(`{"workUnits":[{"id":"u","goal":"g","checks":["go-test"]}]}`))
					first = protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
						call("c", "work_unit_update", `{"id":"u","status":"completed"}`)}}, FinishReason: "tool_calls"}
				}
				checks := &fakeChecks{all: []string{"go-test"}, required: []string{"go-test"}, err: c.err}
				result, _ := (&Loop{Models: testModels(&scriptedProvider{responses: []protocol.ProviderResponse{first}}), Store: store,
					Tools: fakeTools{}, Checks: checks}).Run(context.Background(), "f", Options{Session: testRef, MaxSteps: 3})
				if result.Status != c.status || store.cause == nil || store.cause["kind"] != c.kind {
					t.Fatalf("viaUnit=%v: status=%s cause=%v, want %s/%s", viaUnit, result.Status, store.cause, c.status, c.kind)
				}
				if viaUnit && store.ts.WorkUnits.Items["u"].Status == taskstate.WorkCompleted {
					t.Fatal("a failed decision completed the unit")
				}
			}
		})
	}
}

func TestLoopCanCreateWorkUnitsWithoutASeed(t *testing.T) {
	store := &memoryStore{
		state: SessionState{ID: "dynamic-work-unit", Goal: "implement a bounded change", Status: "running"},
		steps: map[int64]any{},
	}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{
			Message: protocol.Message{ToolCalls: []protocol.ToolCall{
				call("wu-create", "work_unit_create", `{"id":"dynamic","goal":"implement the change","risk":"low"}`),
			}},
			FinishReason: "tool_calls",
		},
		{
			Message: protocol.Message{ToolCalls: []protocol.ToolCall{
				call("wu-complete", "work_unit_update", `{"id":"dynamic","status":"completed","summary":"done"}`),
			}},
			FinishReason: "tool_calls",
		},
		{Message: protocol.Message{Content: "done"}, FinishReason: "stop"},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	result, err := loop.Run(context.Background(), "dynamic-work-unit", Options{Session: testRef, MaxSteps: 5})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" {
		t.Fatalf("result=%#v", result)
	}
	if len(provider.seen) < 1 {
		t.Fatal("provider saw no requests")
	}
	names := toolNames(provider.seen[0].Tools)
	if !containsString(names, "work_unit_create") || !containsString(names, "work_unit_update") {
		t.Fatalf("missing dynamic Work Unit tools: %#v", names)
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// outageProvider fails its first request with an availability error carrying retryAfter, then
// answers from script.
type outageProvider struct {
	scriptedProvider
	retryAfter time.Duration
	failed     bool
}

func (p *outageProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if !p.failed {
		p.failed = true
		return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, RetryAfter: p.retryAfter, Err: errors.New("overloaded")}
	}
	return p.scriptedProvider.Complete(ctx, req)
}

// I14 across steps: after an availability failover the next step's candidate list leaves the failed
// model out and says why, every step record replays and traces to the model that answered, the
// provider's Retry-After sets how long the model stays out, and a later success clears the mark.
func TestLoopFailoverTraceAcrossStepsAndHealth(t *testing.T) {
	const a, b = config.ModelRef("test/a"), config.ModelRef("test/b")
	now := time.Unix(1_000_000, 0)
	health := NewHealth(func() time.Time { return now })
	pa := &outageProvider{retryAfter: time.Hour}
	pb := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("c1", "bash", `{"command":"ok"}`)}}, FinishReason: "tool_calls"},
		{Message: protocol.Message{Content: "done"}, FinishReason: "stop"},
	}}
	store := &memoryStore{state: SessionState{ID: "trace", Goal: "trace", Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	loop := Loop{Models: map[config.ModelRef]Model{a: testModel(a, pa), b: testModel(b, pb)}, Health: health, Store: store, Tools: fakeTools{}}
	_, _, startDecision := ModelDecision("", a, "", a, false, "sha256:cfg")
	result, err := loop.Run(context.Background(), "trace", Options{Session: a, Failover: []config.ModelRef{b}, MaxSteps: 4, Decisions: []Decision{startDecision}})
	if err != nil || result.Status != StatusCompleted || result.Final != "done" {
		t.Fatalf("result %+v err %v", result, err)
	}
	if len(store.steps) != 2 {
		t.Fatalf("steps=%d, want 2", len(store.steps))
	}
	for step := int64(1); step <= 2; step++ {
		raw, err := json.Marshal(store.steps[step])
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyStep(raw); err != nil {
			t.Fatalf("step %d: %v\n%s", step, err, raw)
		}
		rec := store.steps[step].(stepRecord)
		if rec.ModelRef != b {
			t.Fatalf("step %d answered by %s, want %s", step, rec.ModelRef, b)
		}
		budget := rec.ContextBudget
		if budget == nil || budget.Version != 1 || budget.ContextLimit != loop.Models[b].Context ||
			budget.UsableLimit != budget.ContextLimit-budget.OutputReserve-budget.EffectiveMargin ||
			budget.System+budget.State+budget.Tools+budget.History != rec.Window.Tokens ||
			budget.History < 0 || budget.LimitSource != "configured" {
			t.Fatalf("step %d budget does not describe answered fallback: %+v, window %+v", step, budget, rec.Window)
		}
	}
	second := store.steps[2].(stepRecord)
	var in candidatesInputs
	var out candidatesOutput
	if err := decodeDecision(second.Decisions[0], &in, &out); err != nil || second.Decisions[0].Rule != RuleModelCandidatesRetained {
		t.Fatalf("step 2 starts with %s (%v), want %s", second.Decisions[0].Rule, err, RuleModelCandidatesRetained)
	}
	if in.Session != a || !slices.Equal(in.Unavailable, []config.ModelRef{a}) || !slices.Equal(out.Candidates, []config.ModelRef{b, a}) {
		t.Fatalf("step 2 candidates: session %s unavailable %v -> %v", in.Session, in.Unavailable, out.Candidates)
	}

	// The model stays out for the hour the provider asked for, not the 30 s default.
	now = now.Add(31 * time.Minute)
	if health.Available(a) {
		t.Fatal("the provider's Retry-After was not recorded: the model came back after the default window")
	}
	now = now.Add(30 * time.Minute)
	if !health.Available(a) {
		t.Fatal("the model is still out after its Retry-After")
	}

	// An advisory (no Retry-After) mark may be bypassed when no alternative is healthy.
	// A successful request clears this guessed interval, not a live explicit provider cooldown.
	health.Fail(a, 0)
	pa.scriptedProvider.responses = []protocol.ProviderResponse{{Message: protocol.Message{Content: "a is back"}, FinishReason: "stop"}}
	store2 := &memoryStore{state: SessionState{ID: "back", Goal: "back", Status: "running"}, steps: map[int64]any{}}
	store2.seedGoal()
	loop.Store = store2
	if r, err := loop.Run(context.Background(), "back", Options{Session: a, MaxSteps: 2}); err != nil || r.Final != "a is back" {
		t.Fatalf("result %+v err %v", r, err)
	}
	if !health.Available(a) {
		t.Fatal("a success did not clear the model's mark")
	}
}

// The system prefix is ordered: the base prompt, the global instructions, the project instructions,
// the skills prompt, then the agent's instructions (ADR-0013).
func TestLoopOrdersSystemLayersThenInstructions(t *testing.T) {
	store := &memoryStore{state: SessionState{ID: "order", Goal: "build", Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "done"}}}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	_, err := loop.Run(context.Background(), "order", Options{
		Session:  testRef,
		MaxSteps: 2,
		SystemLayers: []SystemLayer{
			{Kind: "global-instructions", Source: "global", Text: "global instructions"},
			{Kind: "project-instructions", Source: "project", Text: "project instructions"},
			{Kind: "skills", Source: "skills", Text: "skills"},
		},
		Instructions: "instructions",
	})
	if err != nil {
		t.Fatal(err)
	}
	messages := provider.seen[0].Messages
	want := []string{"", "global instructions", "project instructions", "skills", "instructions"}
	if len(messages) < len(want) {
		t.Fatalf("system prefix=%#v", messages)
	}
	for i, content := range want {
		if messages[i].Role != "system" || (content != "" && messages[i].Content != content) {
			t.Fatalf("system prefix=%#v", messages)
		}
	}
}

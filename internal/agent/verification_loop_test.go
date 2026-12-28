package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

// scriptedChecks is a Checks over a fixed verdict list. approved is the host approval state.
type scriptedChecks struct {
	verdicts []evaluator.Verdict
	decided  int
}

func (f *scriptedChecks) Configured() (all, required []string) {
	for _, v := range f.verdicts {
		all = append(all, v.Result.Check)
		if v.Result.Kind != "" {
			required = append(required, v.Result.Check)
		}
	}
	return all, required
}

func (f *scriptedChecks) Decide(context.Context, []string, string) ([]evaluator.Verdict, error) {
	f.decided++
	return f.verdicts, nil
}

func (f *scriptedChecks) Mutated() {}

func (f *scriptedChecks) SetApproved(context.Context) (bool, error) { return true, nil }

// scriptedVerifier answers each Verify call with the next scripted verdict list.
type scriptedVerifier struct {
	mu      sync.Mutex
	results [][]verify.Verdict
	calls   int
	goal    string
	err     error
}

func (v *scriptedVerifier) Verify(_ context.Context, req verify.VerifyRequest) ([]verify.Verdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.goal = req.Goal
	index := v.calls
	v.calls++
	if index >= len(v.results) {
		return nil, v.err
	}
	return v.results[index], nil
}

// recordingTools records every executed call on top of fakeTools.
type recordingTools struct {
	fakeTools
	mu    sync.Mutex
	calls []string
}

func (r *recordingTools) Execute(ctx context.Context, name string, args map[string]any, out func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, name)
	r.mu.Unlock()
	return r.fakeTools.Execute(ctx, name, args, out)
}

func newRunningStore(id string) *memoryStore {
	store := &memoryStore{state: SessionState{ID: id, Goal: "deliver the report", Status: "running"}, steps: map[int64]any{}}
	store.seedGoal()
	return store
}

func completionBlocked(store *memoryStore) []protocol.Message {
	var out []protocol.Message
	for _, message := range store.messages {
		if message.Origin == protocol.OriginCompletionBlocked {
			out = append(out, message)
		}
	}
	return out
}

func TestVerificationUsesTheAgentsBoundedObjective(t *testing.T) {
	for _, tc := range []struct{ name, goal, brief, want string }{
		{"session goal", "deliver in metres", "", "deliver in metres"},
		{"brief wins", "old objective", "deliver in feet", "deliver in feet"},
		{"long goal", strings.Repeat("界", 2000) + "outside the task block", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newRunningStore("objective")
			store.state.Goal, store.ts.Brief = tc.goal, tc.brief
			verifier := &scriptedVerifier{}
			reviewer := &resultReviewer{result: verify.ReviewResult{Passed: true}}
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{answer("report attached")}}
			loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Verifier: verifier, Reviewer: reviewer}
			res, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 1,
				Verification: VerificationOptions{Review: true, RequireIndependent: true}})
			if err != nil || res.Status != StatusCompleted || verifier.calls != 1 || reviewer.calls != 1 {
				t.Fatalf("result=%+v err=%v verifier=%d reviewer=%d", res, err, verifier.calls, reviewer.calls)
			}
			goal := reviewer.request.Goal
			if goal == "" || goal != verifier.goal || (tc.want != "" && goal != tc.want) || len(goal) > 4096 || strings.Contains(goal, "outside the task block") {
				t.Fatalf("review goal=%q verifier goal=%q", goal, verifier.goal)
			}
			if !slices.ContainsFunc(provider.seen[0].Messages, func(m protocol.Message) bool {
				return strings.Contains(m.Content, "Objective:\n"+goal+"\n")
			}) {
				t.Fatal("review did not cover the objective shown to the agent")
			}
		})
	}
}

// A model's own claim is not verification: the independent semantic level fails once, the bounded
// feedback reaches the model, and the repaired proposal passes. The failed attempt stays recorded.
func TestLoopRepairsAfterIndependentSemanticFailure(t *testing.T) {
	store := newRunningStore("repair")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{Content: "done"}},
		{Message: protocol.Message{Content: "done, with the unit fixed"}},
	}}
	verifier := &scriptedVerifier{results: [][]verify.Verdict{
		{{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Check: "independent", Status: verify.StatusFailed,
			Detail: "the report is in feet, the contract asks for metres"}},
		{{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Check: "independent", Status: verify.StatusPassed}},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Verifier: verifier}
	result, err := loop.Run(context.Background(), "repair", Options{
		Session: testRef, MaxSteps: 6, Verification: VerificationOptions{RequireSemantic: true, MaxRepairs: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusCompleted || result.Final != "done, with the unit fixed" {
		t.Fatalf("result=%+v", result)
	}
	blocked := completionBlocked(store)
	if len(blocked) != 1 || !strings.Contains(blocked[0].Content, "metres") {
		t.Fatalf("corrections=%+v", blocked)
	}
	record := store.ts.Verification
	if record == nil || record.Status != string(verify.StatusPassed) {
		t.Fatalf("verification=%+v", record)
	}
	if len(record.Attempts) != 1 || record.Attempts[0].Status != verify.StatusFailed {
		t.Fatalf("the failed attempt must be preserved: %+v", record.Attempts)
	}
	if verifier.calls != 2 {
		t.Fatalf("verify calls=%d", verifier.calls)
	}
}

// A required semantic level with no independent verdict is UNKNOWN; after the repair budget the run
// stops as unverified instead of completing on the model's word.
func TestLoopStopsAtUnknownSemanticWithinBudget(t *testing.T) {
	store := newRunningStore("unknown")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{Content: "done"}},
		{Message: protocol.Message{Content: "done"}},
		{Message: protocol.Message{Content: "done"}},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}
	_, err := loop.Run(context.Background(), "unknown", Options{
		Session: testRef, MaxSteps: 8, Verification: VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
	})
	if !errors.Is(err, ErrSemanticUnverified) {
		t.Fatalf("err=%v", err)
	}
	if store.state.Status != StatusInterrupted {
		t.Fatalf("status=%s", store.state.Status)
	}
	record := store.ts.Verification
	if record == nil || record.Status != string(verify.StatusUnknown) {
		t.Fatalf("verification=%+v", record)
	}
	if len(record.Attempts) < 2 {
		t.Fatalf("attempts=%+v", record.Attempts)
	}
}

func TestVerificationFailureCannotBeReplacedByAReview(t *testing.T) {
	for _, tc := range []struct {
		err          error
		status, kind string
	}{
		{context.Canceled, StatusInterrupted, KindCancelled},
		{evaluator.ErrStore, StatusFailed, KindStorage},
		{errors.New("cannot inspect workspace"), StatusFailed, KindConfig},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			store := newRunningStore("verification-error")
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answer("done")}}
			reviewer := &resultReviewer{result: verify.ReviewResult{Passed: true}}
			loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, Verifier: &scriptedVerifier{err: tc.err}, Reviewer: reviewer}
			result, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef,
				Verification: VerificationOptions{RequireIndependent: true, Review: true}})
			if !errors.Is(err, tc.err) || result.Status != tc.status || result.ExitKind != tc.kind || store.cause["kind"] != tc.kind || reviewer.calls != 0 || len(p.seen) != 1 {
				t.Fatalf("result=%+v err=%v cause=%v review=%d requests=%d", result, err, store.cause, reviewer.calls, len(p.seen))
			}
		})
	}
}

func TestRevokedEpisodeStopsEvenWhenTheCommandFailed(t *testing.T) {
	store := newRunningStore("approval")
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answer("done")}}
	checks := &scriptedChecks{verdicts: []evaluator.Verdict{{Episode: evaluator.EpisodeSpecUnapproved,
		Result: evaluator.Result{Check: "units", Kind: evaluator.KindSemantic, Status: evaluator.StatusFailed}}}}
	loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, Checks: checks}
	result, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef})
	if !errors.Is(err, ErrChecksUnapproved) || result.ExitKind != KindSpecUnapproved || checks.decided != 1 || len(completionBlocked(store)) != 0 {
		t.Fatalf("result=%+v err=%v decisions=%d", result, err, checks.decided)
	}
}

// A Stop hook can ask for more work, but its denials are finite: the run ends.
func TestLoopStopDenialsAreFinite(t *testing.T) {
	registry, err := verify.NewRegistry(verify.Version)
	if err != nil {
		t.Fatal(err)
	}
	registry.MaxStopDenials = 1
	if err := registry.Register(&lifecycleTestHook{id: "hold", version: 1, events: []verify.Event{verify.EventStop},
		run: func(context.Context, verify.Request) (verify.Result, error) {
			return verify.Result{Decision: verify.DecisionDeny, Feedback: "record the evidence first"}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	store := newRunningStore("stop")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{Content: "done"}},
		{Message: protocol.Message{Content: "done"}},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Hooks: registry}
	result, err := loop.Run(context.Background(), "stop", Options{Session: testRef, MaxSteps: 6})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusCompleted {
		t.Fatalf("result=%+v", result)
	}
	blocked := completionBlocked(store)
	if len(blocked) != 1 || !strings.Contains(blocked[0].Content, "record the evidence first") {
		t.Fatalf("corrections=%+v", blocked)
	}
}

// A PreToolUse deny answers the call without running the tool, and the model sees why.
func TestLoopPreToolUseDenySkipsExecution(t *testing.T) {
	registry, err := verify.NewRegistry(verify.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(&lifecycleTestHook{id: "no-bash", version: 1, events: []verify.Event{verify.EventBeforeToolCall},
		run: func(_ context.Context, req verify.Request) (verify.Result, error) {
			if req.ToolName == "bash" {
				return verify.Result{Decision: verify.DecisionDeny, Feedback: "bash is not allowed for this task"}, nil
			}
			return verify.Result{Decision: verify.DecisionContinue}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	store := newRunningStore("deny")
	tools := &recordingTools{}
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("1", "bash", `{"command":"true"}`)}}},
		{Message: protocol.Message{Content: "done"}},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: tools, Hooks: registry}
	result, err := loop.Run(context.Background(), "deny", Options{Session: testRef, MaxSteps: 5})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusCompleted {
		t.Fatalf("result=%+v", result)
	}
	if len(tools.calls) != 0 {
		t.Fatalf("the denied tool ran: %v", tools.calls)
	}
	var toolRow protocol.Message
	for _, message := range store.messages {
		if message.Role == "tool" {
			toolRow = message
		}
	}
	if !strings.Contains(toolRow.Content, "denied by a lifecycle hook") || !strings.Contains(toolRow.Content, "not allowed") {
		t.Fatalf("tool row=%q", toolRow.Content)
	}
}

// The cancellation and timeout exits run their hooks; the audit reaches the event stream.
func TestLoopObservesCancellationHook(t *testing.T) {
	registry, err := verify.NewRegistry(verify.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(&lifecycleTestHook{id: "on-cancel", version: 1, events: []verify.Event{verify.EventOnCancel},
		run: func(context.Context, verify.Request) (verify.Result, error) {
			return verify.Result{Decision: verify.DecisionContinue}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{state: SessionState{ID: "cancel-hook", Goal: "wait", Status: "running"}, steps: map[int64]any{}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var mu sync.Mutex
	var events []string
	loop := Loop{Models: testModels(cancelProvider{}), Store: store, Tools: fakeTools{}, Hooks: registry,
		Emit: func(event Event) {
			mu.Lock()
			events = append(events, event.Type)
			mu.Unlock()
		}}
	_, _ = loop.Run(ctx, "cancel-hook", Options{Session: testRef, MaxSteps: 2})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(events, "hook.OnCancel") {
		t.Fatalf("events=%v", events)
	}
}

// The claim ledger is written by the model tool and read by the completion gate, but a model's own
// claim is a proposal, never a condition: the host decides what the gate requires, so a run whose
// model asks for a required claim still completes and the model is told what was recorded.
func TestLoopClaimToolRecordsAProposalNotACondition(t *testing.T) {
	store := newRunningStore("claims")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call("1", "claim_write", `{"kind":"assumption","statement":"the input is metres","required":true}`)}}},
		{Message: protocol.Message{Content: "done"}},
	}}
	verifier := &scriptedVerifier{results: [][]verify.Verdict{
		{{Level: verify.LevelSemantic, Source: verify.SourceApprovedSpec, Check: "host-check", Status: verify.StatusPassed}},
		{{Level: verify.LevelSemantic, Source: verify.SourceApprovedSpec, Check: "host-check", Status: verify.StatusPassed}},
	}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Verifier: verifier}
	result, err := loop.Run(context.Background(), "claims", Options{
		Session: testRef, MaxSteps: 6, Verification: VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
	})
	if err != nil || result.Status != StatusCompleted {
		t.Fatalf("status=%s err=%v", result.Status, err)
	}
	if len(store.ts.Claims) != 1 || store.ts.Claims[0].Status != verify.ClaimProposed {
		t.Fatalf("claims=%+v", store.ts.Claims)
	}
	if store.ts.Claims[0].CountsAsRequired() {
		t.Fatalf("the model's claim became a completion condition: %+v", store.ts.Claims[0])
	}
	var toolRow string
	for _, message := range store.messages {
		if message.Role == "tool" {
			toolRow = message.Content
		}
	}
	if !strings.Contains(toolRow, `"required":false`) || !strings.Contains(toolRow, "only the host or the user") {
		t.Fatalf("the model was not told what was recorded: %q", toolRow)
	}
	if blocked := completionBlocked(store); len(blocked) != 0 {
		t.Fatalf("the proposal blocked completion: %+v", blocked)
	}
}

// The verification record is durable: a later reader sees the levels and the attempts.
func TestVerificationRecordIsDurable(t *testing.T) {
	store := newRunningStore("durable")
	provider := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "done"}}}}
	verifier := &scriptedVerifier{results: [][]verify.Verdict{{
		{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Check: "independent", Status: verify.StatusPassed},
	}}}
	loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Verifier: verifier}
	if _, err := loop.Run(context.Background(), "durable", Options{
		Session: testRef, MaxSteps: 2, Verification: VerificationOptions{RequireSemantic: true},
	}); err != nil {
		t.Fatal(err)
	}
	state, err := store.TaskState(context.Background(), "durable")
	if err != nil {
		t.Fatal(err)
	}
	if state.Verification == nil || state.Verification.Status != string(verify.StatusPassed) {
		t.Fatalf("verification=%+v", state.Verification)
	}
	if state.Verification.UpdatedAt.IsZero() || state.Verification.UpdatedAt.After(time.Now().Add(time.Minute)) {
		t.Fatalf("updatedAt=%v", state.Verification.UpdatedAt)
	}
}

// Required checks that keep failing stop at the host's repair limit as unverified, not at the step budget.
func TestRequiredChecksStopAtRepairLimit(t *testing.T) {
	for _, tc := range []struct {
		maxRepairs, want int
	}{{0, 3}, {1, 2}, {99, 6}} {
		t.Run(fmt.Sprintf("maxRepairs=%d", tc.maxRepairs), func(t *testing.T) {
			store := newRunningStore("required-repair")
			provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				return answer("done"), nil
			}}
			checks := &scriptedChecks{verdicts: []evaluator.Verdict{{Result: evaluator.Result{Check: "compile", Kind: evaluator.KindBuild, Status: evaluator.StatusFailed}}}}
			loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Checks: checks}
			result, err := loop.Run(context.Background(), "required-repair", Options{
				Session: testRef, MaxSteps: 20, Verification: VerificationOptions{MaxRepairs: tc.maxRepairs},
			})
			if !errors.Is(err, ErrSemanticUnverified) || result.Status != StatusInterrupted {
				t.Fatalf("result=%+v err=%v, want unverified and interrupted", result, err)
			}
			if provider.n != tc.want || checks.decided != tc.want {
				t.Fatalf("proposals=%d decided=%d, want %d", provider.n, checks.decided, tc.want)
			}
			if blocked := completionBlocked(store); len(blocked) != tc.want-1 {
				t.Fatalf("corrections=%d, want %d", len(blocked), tc.want-1)
			}
			record := store.ts.Verification
			if record == nil || record.Status != string(verify.StatusFailed) || len(record.Attempts) != tc.want {
				t.Fatalf("failed attempts not persisted: %+v", record)
			}
		})
	}
}

// A controlled stop records only its own end cause: a provider error that arrives after the stop is not written
// to the durable record, nor returned as the run's error.
func TestControlledStopDoesNotPersistLateProviderError(t *testing.T) {
	store := newRunningStore("controlled-stop")
	ctx, stop := context.WithCancelCause(context.Background())
	stop(ErrUserStopped)
	const opaque = "opaque-provider-test-sentinel"
	loop := Loop{Store: store}
	result, err := loop.exit(ctx, SessionState{ID: "controlled-stop", Status: "running"}, protocol.Usage{},
		ExitCause{Status: StatusFailed, Kind: KindProviderAvailability, Err: errors.New(opaque)})
	if result.Status != StatusInterrupted || !errors.Is(err, context.Canceled) || !errors.Is(err, ErrUserStopped) {
		t.Fatalf("result=%s err=%v, want interrupted by the user stop", result.Status, err)
	}
	if strings.Contains(fmt.Sprint(err), opaque) {
		t.Fatalf("the returned error carries the late provider error: %v", err)
	}
	if store.cause["kind"] != KindCancelled || store.cause["endCause"] != "user_stopped" {
		t.Fatalf("durable cause = %+v, want cancelled by the user", store.cause)
	}
	if strings.Contains(fmt.Sprint(store.cause), opaque) {
		t.Fatalf("the durable record carries the late provider error: %+v", store.cause)
	}
}

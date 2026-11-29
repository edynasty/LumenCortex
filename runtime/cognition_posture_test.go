package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// SOL-CR-004: the Cognition posture of a Run is an admission credential, not a per-call query.
// A run admitted while the project had no durable maintenance_state stays non-cognitive even when
// another Engine (or process) calls EnableCognition while the run is in flight: the request list,
// the tool decisions and the terminal source are all bound to that admitted flag. These tests run
// against the real Engine, the real SQLite store and scripted providers, and use channels (never
// sleeps) to establish both writer orders.
//
// The baseline catalog of a full-policy run is exactly 29 tools; a durably enabled project adds
// exactly the six cognitive tools (read_knowledge and the five Experience tools), so an enabled run
// offers exactly 35. Both counts are user-visible: they are what the model receives.

const (
	postureBaselineTools = 29
	postureEnabledTools  = 35
	// postureEnableWithin bounds only the failure path when a second Engine's EnableCognition does
	// not finish while a run is held at its first provider request. The test still releases the run
	// only after Enable returned, so success never depends on timing.
	postureEnableWithin = 20 * time.Second
)

// postureCognitiveTools are the six tools a durably enabled project adds to a full-policy run.
var postureCognitiveTools = []string{
	"read_knowledge",
	"recall_experiences",
	"adopt_experience",
	"apply_experience",
	"propose_experience",
	"assess_cognition",
}

// postureProvider scripts a run and keeps every request, so a test can assert what each model step
// was offered. respond may block (the admitted-first tests release it by closing a channel); it
// never sleeps.
type postureProvider struct {
	mu       sync.Mutex
	requests []protocol.ProviderRequest
	respond  func(n int, req protocol.ProviderRequest) protocol.ProviderResponse
}

func (p *postureProvider) Model() string { return "posture" }

func (p *postureProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	n := len(p.requests)
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	return p.respond(n, req), nil
}

func (p *postureProvider) request(t *testing.T, n int) protocol.ProviderRequest {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if n >= len(p.requests) {
		t.Fatalf("request %d of %d", n, len(p.requests))
	}
	return p.requests[n]
}

func (p *postureProvider) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// assertPostureCatalog asserts the exact count and the presence/absence of the six cognitive tools
// on every request of the run, with the full list in the failure so fixture drift is diagnosable.
func assertPostureCatalog(t *testing.T, p *postureProvider, want int, cognitive bool) {
	t.Helper()
	for i := range p.calls() {
		req := p.request(t, i)
		names := toolNames(req)
		if len(names) != want {
			t.Fatalf("request %d offered %d tools, want %d: %v", i, len(names), want, names)
		}
		for _, name := range postureCognitiveTools {
			if got := containsString(names, name); got != cognitive {
				t.Fatalf("request %d: tool %s offered=%v, want %v: %v", i, name, got, cognitive, names)
			}
		}
	}
}

// postureDirty is the project's dirty revision, read from the real state database. A run queues its
// terminal source only when its own admitted credential was enabled; a refusal must leave it at 0.
func postureDirty(t *testing.T, engine *Engine) int {
	t.Helper()
	return countRows(t, engine, `SELECT COALESCE((SELECT dirty_revision FROM maintenance_state WHERE id = 1), 0)`)
}

// postureEnabledRow reports whether a durable maintenance row exists at all.
func postureEnabledRow(t *testing.T, engine *Engine) bool {
	t.Helper()
	return countRows(t, engine, `SELECT count(*) FROM maintenance_state WHERE id = 1`) == 1
}

// postureNoCognitionRecords asserts that an admitted-off run wrote no cognition record of any kind:
// no Maintenance source, no candidate or proposal, no Experience node, no application and no
// decision. The ordinary transcript is untouched and is asserted separately.
func postureNoCognitionRecords(t *testing.T, engine *Engine) {
	t.Helper()
	for _, table := range []string{
		"maintenance_sources",
		"cognition_candidates",
		"cognition_proposals",
		"cognition_nodes",
		"cognition_applications",
		"cognition_decisions",
	} {
		if n := countRows(t, engine, `SELECT count(*) FROM `+table); n != 0 {
			t.Fatalf("an admitted-off run wrote %d row(s) to %s", n, table)
		}
	}
}

// TestCognitionPostureInheritSnapshotsDurableState: the zero-value mode is Inherit, the Runtime
// default. An Inherit run admitted while the project is off behaves like the pre-cognition Runtime;
// after EnableCognition a new Inherit run sees the enabled catalog and produces its terminal source.
// No existing default API is silently turned on.
func TestCognitionPostureInheritSnapshotsDurableState(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	engine := openEngineAt(t, workspace)

	off := newTestSession(t, engine, "inherit before enablement")
	offProvider := &postureProvider{respond: func(int, protocol.ProviderRequest) protocol.ProviderResponse {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "ordinary answer"}, FinishReason: "stop"}
	}}
	result, err := engine.runAgentWith(ctx, off.ID, offProvider, AgentOptions{Policy: "full", MaxSteps: 2})
	if err != nil || result.Status != "completed" {
		t.Fatalf("off run = %+v, %v", result, err)
	}
	assertPostureCatalog(t, offProvider, postureBaselineTools, false)
	if postureEnabledRow(t, engine) || postureDirty(t, engine) != 0 {
		t.Fatal("an unenabled project recorded maintenance state or a source")
	}
	postureNoCognitionRecords(t, engine)

	if err := engine.EnableCognition(ctx); err != nil {
		t.Fatal(err)
	}
	on := newTestSession(t, engine, "inherit after enablement")
	onProvider := &postureProvider{respond: func(int, protocol.ProviderRequest) protocol.ProviderResponse {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "cognitive answer"}, FinishReason: "stop"}
	}}
	result, err = engine.runAgentWith(ctx, on.ID, onProvider, AgentOptions{Policy: "full", MaxSteps: 2})
	if err != nil || result.Status != "completed" {
		t.Fatalf("enabled run = %+v, %v", result, err)
	}
	assertPostureCatalog(t, onProvider, postureEnabledTools, true)
	if !postureEnabledRow(t, engine) || postureDirty(t, engine) != 1 {
		t.Fatalf("an enabled run did not queue exactly one terminal source")
	}
}

// TestCognitionPostureExplicitModesRequireDurableState: explicit enabled needs a committed
// EnableCognition; explicit disabled is accepted before enablement and refused after it with
// ErrCognitionPostureConflict. Both refusals happen before Reconcile, checks, auto effort or any
// provider request, and leave the session and its transcript exactly as they were.
func TestCognitionPostureExplicitModesRequireDurableState(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	engine := openEngineAt(t, workspace)

	// An explicit opt-out on a project that never enabled cognition keeps the exact baseline catalog
	// and writes no cognition record.
	off := newTestSession(t, engine, "explicit opt-out")
	offProvider := &postureProvider{respond: func(int, protocol.ProviderRequest) protocol.ProviderResponse { return cogFinal("opt-out answer") }}
	offResult, err := engine.runAgentWith(ctx, off.ID, offProvider, AgentOptions{Policy: "full", MaxSteps: 2, Cognition: CognitionDisabled})
	if err != nil || offResult.Status != "completed" {
		t.Fatalf("explicit disabled before enablement = %+v, %v", offResult, err)
	}
	if names := toolNames(offProvider.request(t, 0)); len(names) != postureBaselineTools {
		t.Fatalf("explicit disabled offered %d tools, want %d: %v", len(names), postureBaselineTools, names)
	}
	postureNoCognitionRecords(t, engine)

	// Explicit enabled without durable activation fails closed before anything runs.
	fresh := newTestSession(t, engine, "enabled without activation")
	freshProvider := completingProvider("must not be asked")
	_, err = engine.runAgentWith(ctx, fresh.ID, freshProvider, AgentOptions{Policy: "full", MaxSteps: 2, Cognition: CognitionEnabled})
	if err == nil {
		t.Fatal("an explicit enabled run started without EnableCognition")
	}
	if !errors.Is(err, ErrCognitionPostureConflict) && !errors.Is(err, ErrCognitionDisabled) {
		t.Fatalf("enabled without activation: %v, want ErrCognitionPostureConflict or ErrCognitionDisabled", err)
	}
	if freshProvider.n != 0 {
		t.Fatalf("a refused enabled run made %d provider request(s)", freshProvider.n)
	}
	if info, _ := sessionState(t, engine, fresh.ID); info.Status != "created" {
		t.Fatalf("a refused enabled run changed the session to %q", info.Status)
	}

	// Durable activation wins: explicit enabled then works, and its own terminal run is a source.
	if err := engine.EnableCognition(ctx); err != nil {
		t.Fatal(err)
	}
	enabled := newTestSession(t, engine, "durably enabled")
	enabledProvider := &postureProvider{respond: func(int, protocol.ProviderRequest) protocol.ProviderResponse { return cogFinal("enabled answer") }}
	enabledResult, err := engine.runAgentWith(ctx, enabled.ID, enabledProvider, AgentOptions{Policy: "full", MaxSteps: 2, Cognition: CognitionEnabled})
	if err != nil || enabledResult.Status != "completed" {
		t.Fatalf("explicit enabled after activation = %+v, %v", enabledResult, err)
	}
	if names := toolNames(enabledProvider.request(t, 0)); len(names) != postureEnabledTools {
		t.Fatalf("explicit enabled offered %d tools, want %d: %v", len(names), postureEnabledTools, names)
	}
	if postureDirty(t, engine) != 1 {
		t.Fatal("an explicit enabled terminal run did not queue its source")
	}

	// A durably enabled project refuses an explicit opt-out before any provider, Reconcile, check or
	// auto-effort work. The request also names Effort auto, whose judge would otherwise be a model
	// request: zero requests proves the admission was decided first.
	disabled := newTestSession(t, engine, "opt-out after enablement")
	disabledProvider := completingProvider("must not be asked either")
	before := len(transcript(t, disabled))
	_, err = engine.runAgentWith(ctx, disabled.ID, disabledProvider, AgentOptions{
		Policy: "full", MaxSteps: 2, Effort: config.EffortAuto, Cognition: CognitionDisabled,
	})
	if !errors.Is(err, ErrCognitionPostureConflict) {
		t.Fatalf("explicit disabled after enablement: %v, want ErrCognitionPostureConflict", err)
	}
	if disabledProvider.n != 0 {
		t.Fatalf("a conflict-refused run made %d provider request(s)", disabledProvider.n)
	}
	if got := len(transcript(t, disabled)); got != before {
		t.Fatalf("a conflict-refused run changed the transcript: %d -> %d", before, got)
	}
	if info, _ := sessionState(t, engine, disabled.ID); info.Status != "created" {
		t.Fatalf("a conflict-refused run changed the session to %q", info.Status)
	}
	if n := countRows(t, engine, `SELECT count(*) FROM agent_steps WHERE session_id=?`, disabled.ID); n != 0 {
		t.Fatalf("a conflict-refused run recorded %d step(s)", n)
	}
}

// TestCognitionPostureAdmitFirstFreezesRunWhileAnotherEngineEnables is the primary SOL-CR-004
// regression. Run A is admitted Inherit while the project is off; it stops at its first provider
// request, so admission and BeginRun are already committed. A second Engine on the same state
// database then calls EnableCognition, which must complete while A is still in flight (proving the
// admission transaction never spans external work). A's later requests, tool decisions and terminal
// write still see the exact frozen off credential: 29 tools, no cognitive tool executes, no source,
// no Experience origin. The run does not pick up the concurrent enable at any later step.
func TestCognitionPostureAdmitFirstFreezesRunWhileAnotherEngineEnables(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	a := openEngineAt(t, workspace)

	entered, release := make(chan struct{}), make(chan struct{})
	provider := &postureProvider{respond: func(n int, _ protocol.ProviderRequest) protocol.ProviderResponse {
		switch n {
		case 0:
			close(entered)
			<-release
			return toolCalls(tc("read-1", "read_file", `{"path":"posture.md"}`))
		case 1:
			return toolCalls(tc("state-1", "note_write", `{"text":"ordinary task state is still available"}`))
		case 2:
			// The six cognitive tools are absent, so this call is denied by the step's working set.
			return toolCalls(tc("cog-1", "read_knowledge", `{"ref":""}`))
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "ordinary terminal answer"}, FinishReason: "stop"}
	}}
	handle := newTestSession(t, a, "run B binds, then works on")
	if err := os.WriteFile(filepath.Join(workspace, "posture.md"), []byte("ordinary workspace evidence\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		result AgentResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		r, e := a.runAgentWith(ctx, handle.ID, provider, AgentOptions{Policy: "full", MaxSteps: 6})
		done <- outcome{result: r, err: e}
	}()

	select {
	case <-entered:
	case <-time.After(20 * time.Second):
		t.Fatal("run A never reached its first provider request")
	}
	// A is now past its admission and BeginRun. A second Engine of the same workspace must be able
	// to commit the durable enable while A is held; if admission held a transaction or the run lock
	// this would not return until release.
	b := openEngineAt(t, workspace)
	enabled := make(chan error, 1)
	go func() { enabled <- b.EnableCognition(ctx) }()
	select {
	case err := <-enabled:
		if err != nil {
			t.Fatalf("EnableCognition while a run is held: %v", err)
		}
	case <-time.After(postureEnableWithin):
		t.Fatal("EnableCognition did not complete while the admitted run was held at its first request")
	}

	close(release)
	var got outcome
	select {
	case got = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("run A did not finish after EnableCognition completed")
	}
	if got.err != nil || got.result.Status != "completed" {
		t.Fatalf("held run = %+v, %v", got.result, got.err)
	}

	// Every request of A, including the ones after the concurrent enable, carries the frozen catalog.
	assertPostureCatalog(t, provider, postureBaselineTools, false)

	// The denied cognitive tool call is a visible refusal, not a silently executed cognition path:
	// its result is the step's working-set denial.
	denied := lastToolResult(provider.request(t, provider.calls()-1), "cog-1")
	if denied == "" || !strings.Contains(denied, "not allowed") {
		t.Fatalf("an admitted-off run's read_knowledge call was not refused by the working set: %q", denied)
	}

	// A's terminal write is not a source and created no Experience origin, even though the project
	// was enabled before it ended. The durable enable itself is visible as the maintenance row.
	if !postureEnabledRow(t, b) {
		t.Fatal("the concurrent enable was not durable")
	}
	if postureDirty(t, b) != 0 {
		t.Fatal("the admitted-off run advanced dirty_revision after a concurrent enable")
	}
	if n := countRows(t, b, `SELECT count(*) FROM maintenance_sources`); n != 0 {
		t.Fatalf("the admitted-off run queued %d maintenance source(s)", n)
	}
	postureNoCognitionRecords(t, b)
}

// A new Engine may narrow the committed posture, never expand it on this session.
func TestCognitionPostureResumeCannotExpandAfterEnable(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	engine := openEngineAt(t, workspace)
	handle := newTestSession(t, engine, "resume re-admits")

	supervisor, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	entered := make(chan struct{})
	blocked := &exitProvider{fn: func(ctx context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			close(entered)
		}
		<-ctx.Done()
		return protocol.ProviderResponse{}, ctx.Err()
	}}
	if _, err := supervisor.startWith(ctx, handle.ID, blocked, AgentOptions{Policy: "full", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	<-entered
	if !supervisor.Cancel(handle.ID) {
		t.Fatal("Cancel reported no active run")
	}
	waitUntilIdle(t, supervisor, handle.ID, 15*time.Second)
	if info, cause := sessionState(t, engine, handle.ID); info.Status != "interrupted" || cause == nil || cause.Kind != "cancelled" {
		t.Fatalf("interrupted run = %q %+v", info.Status, cause)
	}

	// The durable enable is committed after the first run's admission.
	if err := engine.EnableCognition(ctx); err != nil {
		t.Fatal(err)
	}
	other := openEngineAt(t, workspace)
	provider := &postureProvider{respond: func(int, protocol.ProviderRequest) protocol.ProviderResponse { return cogFinal("resumed cognitively") }}
	result, err := other.runAgentWith(ctx, handle.ID, provider, AgentOptions{
		Input: "continue after the enable", Policy: "full", MaxSteps: 2, Cognition: CognitionInherit,
	})
	if err != nil || result.Status != "completed" {
		t.Fatalf("resume = %+v, %v", result, err)
	}
	assertPostureCatalog(t, provider, postureBaselineTools, false)
	report, err := other.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: handle.ID, Policy: "full"})
	if err != nil || provider.calls() != 1 {
		t.Fatalf("resume preview err=%v provider calls=%d", err, provider.calls())
	}
	for _, tool := range report.Tools {
		if tool.Included && containsString(postureCognitiveTools, tool.Name) {
			t.Fatalf("canonical capability preview widened: %s", tool.Name)
		}
	}
	if postureDirty(t, other) != 0 || result.Cognition != nil {
		t.Fatalf("resumed ordinary run performed cognitive settlement: %+v", result.Cognition)
	}
	postureNoCognitionRecords(t, other)
}

// TestCognitionPostureIndirectReadThreadStaysOrdinary: hiding the six direct tools is not enough if
// read_thread embeds a project's Experience context. A run admitted off before a concurrent durable
// enable calls read_thread after that enable; the ordinary thread evidence is still served (the
// reader is a normal tool), but no Experience or cognition projection is attached. Existing
// Experience lifecycle tests cover the positive projection; this covers the admitted-off boundary.
func TestCognitionPostureIndirectReadThreadStaysOrdinary(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	a := openEngineAt(t, workspace)
	writeFile(t, filepath.Join(workspace, "thread.md"), "ordinary thread evidence\n")

	// A completed ordinary thread is what the admitted-off run reads.
	target := newTestSession(t, a, "earlier ordinary thread")
	if result, err := a.runAgentWith(ctx, target.ID, completingProvider("the earlier work concluded"), AgentOptions{Policy: "full", MaxSteps: 2}); err != nil || result.Status != "completed" {
		t.Fatalf("target run = %+v, %v", result, err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	provider := &postureProvider{respond: func(n int, _ protocol.ProviderRequest) protocol.ProviderResponse {
		switch n {
		case 0:
			close(entered)
			<-release
			return toolCalls(tc("thread-1", "read_thread", `{"id":"`+target.ID+`","transcript":true}`))
		case 1:
			return toolCalls(tc("read-1", "read_file", `{"path":"thread.md"}`))
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "ordinary conclusion"}, FinishReason: "stop"}
	}}
	handle := newTestSession(t, a, "read an ordinary thread")
	done := make(chan error, 1)
	go func() {
		_, err := a.runAgentWith(ctx, handle.ID, provider, AgentOptions{Policy: "full", MaxSteps: 4})
		done <- err
	}()
	<-entered

	b := openEngineAt(t, workspace)
	if err := b.EnableCognition(ctx); err != nil {
		t.Fatalf("EnableCognition while a run is held: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertPostureCatalog(t, provider, postureBaselineTools, false)

	view := lastToolResult(provider.request(t, 1), "thread-1")
	if view == "" {
		t.Fatal("read_thread returned no view")
	}
	if strings.Contains(view, `"experience"`) || strings.Contains(view, `"cognition`) || strings.Contains(view, "read_knowledge") {
		t.Fatalf("read_thread on an admitted-off run exposed cognition after enablement: %s", view)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(view), &decoded); err != nil {
		t.Fatalf("read_thread view is not JSON: %v; %s", err, view)
	}
	if _, ok := decoded["experience"]; ok {
		t.Fatalf("read_thread view carries Experience context: %s", view)
	}
	// Ordinary evidence is not withheld: the file the run read is still served.
	ordinary := lastToolResult(provider.request(t, 2), "read-1")
	if ordinary == "" || !strings.Contains(ordinary, "ordinary thread evidence") {
		t.Fatalf("ordinary file evidence was withheld: %q", ordinary)
	}
}

// TestCognitionPostureBFirstRefusalHasNoExecutionSideEffects: the second order. Durable enablement
// is committed first, then a Runtime Disabled run is refused before auto effort, constraints, checks,
// Reconcile and the first provider request. Execution state, transcript and step records are
// unchanged, and no maintenance source is queued by the refusal.
func TestCognitionPostureBFirstRefusalHasNoExecutionSideEffects(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	engine := openEngineAt(t, workspace)
	if err := engine.EnableCognition(ctx); err != nil {
		t.Fatal(err)
	}
	handle := newTestSession(t, engine, "durable enable first")
	writeFile(t, filepath.Join(workspace, "planned.md"), "workspace content the constraint checks must not read\n")
	provider := completingProvider("must never be asked")

	beforeMessages := len(transcript(t, handle))
	beforeInfo, _ := sessionState(t, engine, handle.ID)
	_, err := engine.runAgentWith(ctx, handle.ID, provider, AgentOptions{
		Input: "this Input must not be appended", Policy: "full", MaxSteps: 2,
		// Auto effort would judge the turn with a model request before admission in the old flow.
		Effort: config.EffortAuto, Cognition: CognitionDisabled,
	})
	if !errors.Is(err, ErrCognitionPostureConflict) {
		t.Fatalf("B-first explicit disabled: %v, want ErrCognitionPostureConflict", err)
	}
	if provider.n != 0 {
		t.Fatalf("the refused run made %d provider request(s)", provider.n)
	}
	if got := len(transcript(t, handle)); got != beforeMessages {
		t.Fatalf("the refused run appended a row: %d -> %d", beforeMessages, got)
	}
	afterInfo, _ := sessionState(t, engine, handle.ID)
	if afterInfo.Status != beforeInfo.Status {
		t.Fatalf("the refused run changed status %q -> %q", beforeInfo.Status, afterInfo.Status)
	}
	if n := countRows(t, engine, `SELECT count(*) FROM maintenance_sources`); n != 0 {
		t.Fatalf("the refused run queued %d maintenance source(s)", n)
	}
	if postureDirty(t, engine) != 0 {
		t.Fatal("the refused run advanced dirty_revision")
	}
}

// cpAssertOffDatabase asserts the admitted-off outcome at the state database boundary: the durable
// enable exists, but the run produced no source, no dirty revision and no cognition record.
func cpAssertOffDatabase(t *testing.T, engine *Engine) {
	t.Helper()
	if !postureEnabledRow(t, engine) {
		t.Fatal("the enable process did not commit a durable maintenance row")
	}
	if postureDirty(t, engine) != 0 {
		t.Fatal("an admitted-off process run advanced dirty_revision")
	}
	if n := countRows(t, engine, `SELECT count(*) FROM maintenance_sources`); n != 0 {
		t.Fatalf("an admitted-off process run queued %d maintenance source(s)", n)
	}
	postureNoCognitionRecords(t, engine)
}

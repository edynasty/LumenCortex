package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// openHubWorkspace opens a workspace whose global catalog points at reply, a scripted provider. It is
// the same real-Engine path the app runs, with no model request leaving the process.
func openHubWorkspace(t *testing.T, reply http.HandlerFunc) *Runtime {
	t.Helper()
	if reply == nil {
		reply = func(w http.ResponseWriter, _ *http.Request) { replyText(w, "done") }
	}
	server := httptest.NewServer(reply)
	t.Cleanup(server.Close)
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r := New()
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return r
}

// awaitHubAgent waits until the root's Hub projection reports state ("" accepts any state) and returns
// the agent row it saw, so a test never sleeps on a fixed duration.
func awaitHubAgent(t *testing.T, r *Runtime, id, state string) HubAgent {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var last HubView
	for time.Now().Before(deadline) {
		view, err := r.HubView(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		last = view
		for _, agent := range view.Agents {
			if agent.SessionID == id && (state == "" || agent.State == state) {
				return agent
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("agent %s never reached %q: %+v", id, state, last.Agents)
	return HubAgent{}
}

func hubArgs(t *testing.T, args HubArgs) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// hubEvents collects the durable events a session recorded, keyed by cursor.
func hubEvents(t *testing.T, r *Runtime, sessionID string) []Event {
	t.Helper()
	page, err := r.QueryRuntimeEvents(context.Background(), RuntimeEventQuery{SessionID: sessionID, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return page.Events
}

func cursorOf(events []Event, eventType string) uint64 {
	for _, event := range events {
		if event.Type == eventType {
			return event.Cursor
		}
	}
	return 0
}

// TestHubControlPlaneDrivesARealRun is the Desktop acceptance path: the real Engine's Hub View lists the
// run, the real Hub command plane pauses it, a steer queued behind the pause reaches the next model
// request, resume continues it, cancel stops the next run, retry starts a new one, a stale revision is
// refused with its code, and a repeated CommandID returns the first result instead of a second effect.
func TestHubControlPlaneDrivesARealRun(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	r := openHubWorkspace(t, func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		replyText(w, "acknowledged")
	})
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "hub control")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{
		Policy: "workspace", MaxSteps: 4, Debug: &lcx.AgentDebugOptions{PauseOnStart: true},
	}); err != nil {
		t.Fatal(err)
	}
	paused := awaitHubAgent(t, r, session.ID, lcx.HubStatePaused)
	view, err := r.HubView(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Agents) != 1 {
		t.Fatalf("hub view lists %d agents, want only the root: %+v", len(view.Agents), view.Agents)
	}
	root := view.Agents[0]
	if root.Role != "main" || !root.Live || root.Boundary.Event != "BeforeModelCall" ||
		root.Revision != paused.Revision || root.RunID == "" || root.Model == "" {
		t.Fatalf("projected root %+v", root)
	}
	if view.Cursor == 0 {
		t.Fatal("hub view has no event cursor")
	}

	// A steer is queued while the run is paused; its CommandID makes the retry idempotent.
	steerCommand := HubCommand{
		SessionID: session.ID, CommandID: "steer-1", ExpectedRevision: paused.Revision, Verb: lcx.HubVerbSteer,
		Args: hubArgs(t, HubArgs{Text: "focus on the rollback path"}),
	}
	steered, err := r.ControlHub(ctx, steerCommand)
	if err != nil {
		t.Fatal(err)
	}
	if steered.Status != lcx.HubAccepted || steered.Note != "steer queued" {
		t.Fatalf("steer outcome %+v", steered)
	}
	duplicate, err := r.ControlHub(ctx, steerCommand)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.Status != lcx.HubDuplicate || !duplicate.Duplicate || duplicate.Code != HubOutcomeDuplicate {
		t.Fatalf("duplicate outcome %+v", duplicate)
	}

	// Resume applies the queued steer to the request the pause guarded (F-STEER-1).
	resumed, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID, CommandID: "resume-1", ExpectedRevision: steered.Revision, Verb: lcx.HubVerbResume,
	})
	if err != nil || resumed.Status != lcx.HubAccepted {
		t.Fatalf("resume %+v %v", resumed, err)
	}
	waitIdle(t, r, ctx)

	mu.Lock()
	firstRequest := ""
	if len(bodies) > 0 {
		firstRequest = bodies[0]
	}
	mu.Unlock()
	if !strings.Contains(firstRequest, "focus on the rollback path") {
		t.Fatalf("the steer did not reach the guarded model request: %q", firstRequest)
	}

	events := hubEvents(t, r, session.ID)
	queuedCursor, appliedCursor, requestCursor := cursorOf(events, "agent.steer.queued"),
		cursorOf(events, "agent.steer.applied"), cursorOf(events, "llm.request")
	if queuedCursor == 0 || appliedCursor == 0 || requestCursor == 0 {
		t.Fatalf("steer events queued=%d applied=%d request=%d", queuedCursor, appliedCursor, requestCursor)
	}
	if !(queuedCursor < appliedCursor && appliedCursor < requestCursor) {
		t.Fatalf("steer order queued=%d applied=%d request=%d", queuedCursor, appliedCursor, requestCursor)
	}
	steerQueued := 0
	for _, event := range events {
		if event.Type == "agent.steer.queued" {
			steerQueued++
		}
	}
	if steerQueued != 1 {
		t.Fatalf("a duplicate command queued %d steers", steerQueued)
	}

	// A stale revision is refused as an outcome, not applied to the run that moved on.
	stale, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID, CommandID: "stale-1", ExpectedRevision: paused.Revision + 99, Verb: lcx.HubVerbPause,
	})
	if err != nil {
		t.Fatalf("a stale revision failed the bridge instead of returning an outcome: %v", err)
	}
	if stale.Status != lcx.HubRejected || stale.Code != HubOutcomeStaleRevision {
		t.Fatalf("stale outcome %+v", stale)
	}

	// Cancel stops a live run.
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{
		Policy: "workspace", MaxSteps: 4, Debug: &lcx.AgentDebugOptions{PauseOnStart: true},
	}); err != nil {
		t.Fatal(err)
	}
	live := awaitHubAgent(t, r, session.ID, lcx.HubStatePaused)
	cancelled, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID, CommandID: "cancel-1", ExpectedRevision: live.Revision, Verb: lcx.HubVerbCancel,
	})
	if err != nil || cancelled.Status != lcx.HubAccepted {
		t.Fatalf("cancel %+v %v", cancelled, err)
	}
	waitIdle(t, r, ctx)
	stopped := awaitHubAgent(t, r, session.ID, "")
	if stopped.Live {
		t.Fatalf("a cancelled run is still live: %+v", stopped)
	}

	// Retry starts a new run from the last safe state and names the run it continues.
	retried, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID, CommandID: "retry-1", Verb: lcx.HubVerbRetry,
	})
	if err != nil || retried.Status != lcx.HubAccepted {
		t.Fatalf("retry %+v %v", retried, err)
	}
	waitIdle(t, r, ctx)
	afterRetry := awaitHubAgent(t, r, session.ID, "")
	if afterRetry.RetryOf == "" {
		t.Fatalf("the retried run does not name its predecessor: %+v", afterRetry)
	}
}

// TestHubRunStartedByACommandOutlivesTheCall pins the lifetime of a run a Hub verb starts. Core's
// RunSupervisor.Start derives the run's context from the command's, and the Wails binding bounds every
// command and cancels its context when it returns. The run must outlive that call and still stop when the
// workspace closes, through the supervisor's shutdown like any run StartAgent began (DFR-01).
func TestHubRunStartedByACommandOutlivesTheCall(t *testing.T) {
	var requests, cancelled atomic.Int32
	// The first model request waits for release, every later one for hold.
	release, hold := make(chan struct{}), make(chan struct{})
	var releaseOnce, holdOnce sync.Once
	releaseFirst := func() { releaseOnce.Do(func() { close(release) }) }
	r := openHubWorkspace(t, func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		gate := hold
		if requests.Add(1) == 1 {
			gate = release
		}
		select {
		case <-gate:
			replyText(w, "done")
		case <-req.Context().Done():
			cancelled.Add(1)
		}
	})
	t.Cleanup(func() { releaseFirst(); holdOnce.Do(func() { close(hold) }) })
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "hub run lifetime")
	if err != nil {
		t.Fatal(err)
	}
	// A paused run that is cancelled leaves the options Retry starts the next run with; it never reached
	// the provider.
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{
		Policy: "workspace", MaxSteps: 4, Debug: &lcx.AgentDebugOptions{PauseOnStart: true},
	}); err != nil {
		t.Fatal(err)
	}
	paused := awaitHubAgent(t, r, session.ID, lcx.HubStatePaused)
	if outcome, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID, CommandID: "lifetime-cancel", ExpectedRevision: paused.Revision, Verb: lcx.HubVerbCancel,
	}); err != nil || outcome.Status != lcx.HubAccepted {
		t.Fatalf("cancel %+v %v", outcome, err)
	}
	waitIdle(t, r, ctx)

	// retry calls the bridge the way the Wails binding does: a bounded context, cancelled on return.
	retry := func(commandID string) {
		t.Helper()
		callCtx, cancel := context.WithTimeout(ctx, time.Minute)
		outcome, err := r.ControlHub(callCtx, HubCommand{SessionID: session.ID, CommandID: commandID, Verb: lcx.HubVerbRetry})
		cancel()
		if err != nil || outcome.Status != lcx.HubAccepted {
			t.Fatalf("retry %+v %v", outcome, err)
		}
	}
	retry("lifetime-retry-1")
	waitUntil(t, "the retried run to reach the provider or stop", func() bool {
		return requests.Load() > 0 || !r.isActive(t, session.ID)
	})
	if requests.Load() == 0 || cancelled.Load() != 0 {
		current, _ := r.GetSession(ctx, session.ID)
		t.Fatalf("the run Retry started stopped with the command's context: requests=%d cancelled=%d status=%q",
			requests.Load(), cancelled.Load(), current.Status)
	}
	releaseFirst()
	waitIdle(t, r, ctx)
	if current, err := r.GetSession(ctx, session.ID); err != nil || current.Status != "completed" {
		t.Fatalf("the retried run ended %q (%v), want completed", current.Status, err)
	}

	// Closing the workspace still stops a run a command started: the supervisor shuts it down.
	retry("lifetime-retry-2")
	waitUntil(t, "the second retried run to reach the provider", func() bool { return requests.Load() > 1 })
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the shutdown to cancel the run's model request", func() bool { return cancelled.Load() > 0 })
}

// TestHubHandoffOfAWorktreeOwnerIsARefusal pins how the bridge reports Core's worktree owner rule (L9): a
// handoff of the session that owns a worktree is refused in the source's current state, so it is an outcome
// with its own code the panel can explain, never a bridge failure (DFR-07).
func TestHubHandoffOfAWorktreeOwnerIsARefusal(t *testing.T) {
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	source, identity := worktreeSession(t, r, "worktree owner")
	if identity.Owner != source.ID {
		t.Fatalf("session %s does not own its worktree: %+v", source.ID, identity)
	}
	target, err := r.CreateSession(ctx, "handoff target")
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := r.ControlHub(ctx, HubCommand{
		SessionID: source.ID, CommandID: "handoff-owned", Verb: lcx.HubVerbHandoff,
		Args: hubArgs(t, HubArgs{Target: target.ID}),
	})
	if err != nil {
		t.Fatalf("the owner rule failed the bridge instead of returning an outcome: %v", err)
	}
	if outcome.Status != lcx.HubRejected || outcome.Code != "worktree_owned" || outcome.Error == "" {
		t.Fatalf("worktree owner handoff outcome %+v", outcome)
	}
}

// TestHubEventStreamReportsItsEnd pins the stream's end: a stream the caller stops ends quietly, and one
// that ends any other way - here the workspace closes under it - sends a last notice marked closed with
// the reason, so the panel stops treating it as live and reads the view instead (DFR-06).
func TestHubEventStreamReportsItsEnd(t *testing.T) {
	r := openHubWorkspace(t, nil)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "hub stream end")
	if err != nil {
		t.Fatal(err)
	}
	type wire struct {
		Closed bool   `json:"closed"`
		Error  string `json:"error"`
	}
	read := func(notice HubEventNotice) wire {
		raw, err := json.Marshal(notice)
		if err != nil {
			t.Error(err)
		}
		var shape wire
		_ = json.Unmarshal(raw, &shape)
		return shape
	}

	stopped := make(chan HubEventNotice, 64)
	stop, err := r.SubscribeHubEvents(ctx, session.ID, 0, 0, func(notice HubEventNotice) { stopped <- notice })
	if err != nil {
		t.Fatal(err)
	}
	stop()
	close(stopped)
	for notice := range stopped {
		if read(notice).Closed {
			t.Fatalf("a stream its caller stopped reported a close: %+v", notice)
		}
	}

	notices := make(chan HubEventNotice, 64)
	stopLive, err := r.SubscribeHubEvents(ctx, session.ID, 0, 0, func(notice HubEventNotice) { notices <- notice })
	if err != nil {
		t.Fatal(err)
	}
	defer stopLive()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case notice := <-notices:
			if shape := read(notice); shape.Closed {
				if shape.Error == "" || notice.SessionID != session.ID {
					t.Fatalf("closing notice %+v names no reason or another session", notice)
				}
				return
			}
		case <-timeout:
			t.Fatal("the stream ended with the workspace but never said so")
		}
	}
}

// TestHubEventStreamReplaysEveryDurableEvent pins the replay bound: a subscriber resuming behind more
// durable events than one replay page set holds still receives every one of them, in cursor order, instead
// of continuing live past a range it never read (DFR-06).
func TestHubEventStreamReplaysEveryDurableEvent(t *testing.T) {
	r := openHubWorkspace(t, nil)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "hub replay bound")
	if err != nil {
		t.Fatal(err)
	}
	// More durable events than eight pages of 200, the bound the replay used to stop at.
	for i := range 1700 {
		if _, err := r.ControlHub(ctx, HubCommand{
			SessionID: session.ID, CommandID: fmt.Sprintf("bulk-%d", i), Verb: lcx.HubVerbAttach,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var durable []uint64
	for after := uint64(0); ; {
		page, err := r.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: session.ID, After: after, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Events {
			durable = append(durable, event.Cursor)
		}
		if !page.HasMore {
			break
		}
		after = page.Cursor
	}
	if len(durable) <= 1600 {
		t.Fatalf("only %d durable events; the test needs more than one replay page set", len(durable))
	}
	var (
		mu        sync.Mutex
		delivered []uint64
	)
	stop, err := r.SubscribeHubEvents(ctx, session.ID, 0, 0, func(notice HubEventNotice) {
		mu.Lock()
		defer mu.Unlock()
		for _, event := range notice.Events {
			if event.Cursor != 0 {
				delivered = append(delivered, event.Cursor)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	last := durable[len(durable)-1]
	deadline := time.Now().Add(15 * time.Second)
	for {
		mu.Lock()
		reached := len(delivered) > 0 && delivered[len(delivered)-1] >= last
		count := len(delivered)
		mu.Unlock()
		if reached {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the replay delivered %d of %d durable events and stopped", count, len(durable))
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(delivered) != len(durable) {
		t.Fatalf("delivered %d events, durable history holds %d", len(delivered), len(durable))
	}
	for i := range durable {
		if delivered[i] != durable[i] {
			t.Fatalf("event %d: delivered cursor %d, durable cursor %d", i, delivered[i], durable[i])
		}
	}
}

// TestHubEventStreamResumesFromCursor pins the cursor contract the panel depends on: a subscriber reads
// durable history from the cursor it holds, and a second subscription past that cursor replays nothing it
// already saw.
func TestHubEventStreamResumesFromCursor(t *testing.T) {
	r := openHubWorkspace(t, nil)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "hub events")
	if err != nil {
		t.Fatal(err)
	}
	// A command with no live run still records durable events; attach is pure observation.
	for i := range 3 {
		if _, err := r.ControlHub(ctx, HubCommand{
			SessionID: session.ID, CommandID: fmt.Sprintf("attach-%d", i), Verb: lcx.HubVerbAttach,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var (
		mu     sync.Mutex
		seen   = map[uint64]bool{}
		cursor uint64
	)
	stop, err := r.SubscribeHubEvents(ctx, session.ID, 0, 64, func(notice HubEventNotice) {
		mu.Lock()
		defer mu.Unlock()
		for _, event := range notice.Events {
			if event.Cursor != 0 {
				seen[event.Cursor] = true
			}
		}
		if notice.Cursor > cursor {
			cursor = notice.Cursor
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "history replay", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return cursor > 0
	})
	stop()

	mu.Lock()
	history := len(seen)
	resumeFrom := cursor
	mu.Unlock()
	page, err := r.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: session.ID, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if history != len(page.Events) {
		t.Fatalf("replayed %d of %d durable events", history, len(page.Events))
	}
	if resumeFrom != page.HighWatermark {
		t.Fatalf("replay stopped at cursor %d, high watermark %d", resumeFrom, page.HighWatermark)
	}

	// Past the cursor, only new events are delivered.
	var resumed []Event
	resumedCh := make(chan struct{}, 1)
	stopSecond, err := r.SubscribeHubEvents(ctx, session.ID, resumeFrom, 64, func(notice HubEventNotice) {
		mu.Lock()
		defer mu.Unlock()
		for _, event := range notice.Events {
			if event.Cursor <= resumeFrom {
				t.Errorf("resumed stream replayed cursor %d <= %d", event.Cursor, resumeFrom)
			}
			resumed = append(resumed, event)
		}
		select {
		case resumedCh <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stopSecond()
	if _, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID, CommandID: "attach-resumed", Verb: lcx.HubVerbAttach,
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-resumedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("the resumed stream delivered nothing after the cursor")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(resumed) == 0 || resumed[0].Type != "hub.command.accepted" {
		t.Fatalf("resumed events %+v", resumed)
	}
}

// TestHubEventStreamRepairsAGapFromDurableHistory pins the loss contract: when the live subscription had
// to drop deliveries, Core reports hub.events.gap and Desktop reads the durable range again, so the panel
// shows a gap indicator instead of a silently incomplete stream.
func TestHubEventStreamRepairsAGapFromDurableHistory(t *testing.T) {
	r := openHubWorkspace(t, nil)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "hub gap")
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu      sync.Mutex
		notices []HubEventNotice
	)
	gate := make(chan struct{})
	var blocking atomic.Bool
	deliver := func(notice HubEventNotice) {
		if blocking.Load() {
			<-gate
		}
		mu.Lock()
		notices = append(notices, notice)
		mu.Unlock()
	}
	stop, err := r.SubscribeHubEvents(ctx, session.ID, 0, 1, deliver)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	waitUntil(t, "initial replay", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(notices) > 0
	})
	blocking.Store(true)
	for i := range 10 {
		if _, err := r.ControlHub(ctx, HubCommand{
			SessionID: session.ID, CommandID: fmt.Sprintf("attach-%d", i), Verb: lcx.HubVerbAttach,
		}); err != nil {
			t.Fatal(err)
		}
	}
	close(gate)
	waitUntil(t, "gap repair", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, notice := range notices {
			if notice.Gap != nil {
				return true
			}
		}
		return false
	})

	mu.Lock()
	delivered := map[uint64]bool{}
	var gap *HubEventGap
	repaired := 0
	for _, notice := range notices {
		if notice.Gap != nil {
			gap = notice.Gap
		}
		if notice.Repaired {
			repaired++
		}
		for _, event := range notice.Events {
			if event.Cursor != 0 {
				delivered[event.Cursor] = true
			}
		}
	}
	mu.Unlock()
	if gap == nil || gap.Lost <= 0 || gap.From == 0 || gap.To < gap.From {
		t.Fatalf("gap %+v", gap)
	}
	if repaired == 0 {
		t.Fatal("a gap was reported without a repaired page")
	}
	// Every durable event the session recorded reached the subscriber, gap or not.
	for _, event := range hubEvents(t, r, session.ID) {
		if event.Cursor == 0 {
			continue
		}
		if !delivered[event.Cursor] {
			t.Fatalf("cursor %d (%s) was never delivered", event.Cursor, event.Type)
		}
	}
}

// Core answers a command that ran but whose outcome it could not journal with the result and
// ErrHubCommandUnrecorded, and a retried id whose first execution has no recorded outcome with
// ErrHubCommandPending. Both are Core's answer about the command, not a broken bridge: the UI gets the
// outcome (so it applies the state the command produced and does not ask the user to send it again) and
// a code that tells it to read the view.
func TestHubJournalAnswersAreOutcomesNotBridgeFailures(t *testing.T) {
	ran := HubCommandResult{Status: lcx.HubAccepted, Verb: lcx.HubVerbSteer, CommandID: "c1",
		Note: "steer queued", Agent: HubAgent{SessionID: "s1", State: "running", Revision: 9}}
	command := HubCommand{SessionID: "s1", CommandID: "c1", Verb: lcx.HubVerbSteer, ExpectedRevision: 8}
	unrecorded := fmt.Errorf("%w: %w", lcx.ErrHubCommandUnrecorded, io.ErrUnexpectedEOF)
	out, err := hubControlOutcome(command, ran, unrecorded)
	if err != nil {
		t.Fatalf("unrecorded outcome failed the call: %v", err)
	}
	if out.Status != lcx.HubAccepted || out.Code != HubOutcomeUnrecorded || out.Revision != 9 || out.Note != "steer queued" {
		t.Fatalf("unrecorded outcome = %+v", out)
	}

	pending := HubCommandResult{Status: lcx.HubPending, Verb: lcx.HubVerbSteer, CommandID: "c1", Error: lcx.ErrHubCommandPending.Error()}
	out, err = hubControlOutcome(command, pending, lcx.ErrHubCommandPending)
	if err != nil {
		t.Fatalf("pending outcome failed the call: %v", err)
	}
	if out.Status != lcx.HubPending || out.Code != HubOutcomePending {
		t.Fatalf("pending outcome = %+v", out)
	}

	// A refusal joined with an unrecorded outcome keeps its refusal code.
	refused := HubCommandResult{Status: lcx.HubRejected, Verb: lcx.HubVerbPause, CommandID: "c2"}
	out, err = hubControlOutcome(HubCommand{SessionID: "s1", CommandID: "c2", Verb: lcx.HubVerbPause},
		refused, errors.Join(lcx.ErrHubStaleRevision, unrecorded))
	if err != nil || out.Status != lcx.HubRejected || out.Code != HubOutcomeStaleRevision {
		t.Fatalf("refused+unrecorded = %+v, %v", out, err)
	}

	// Anything else still fails the call.
	if _, err := hubControlOutcome(command, HubCommandResult{}, lcx.ErrRunSupervisorClosed); err == nil {
		t.Fatal("a closed supervisor did not fail the call")
	}

	// A verb that failed for a non-refusal reason stays a failure when its record could not be written
	// either: the unrecorded answer does not turn a store or cancellation error into an outcome.
	storeErr := errors.New("database is locked")
	failed := HubCommandResult{Status: lcx.HubRejected, Verb: lcx.HubVerbSteer, CommandID: "c1", Error: storeErr.Error()}
	for _, cause := range []error{storeErr, context.Canceled} {
		if out, err := hubControlOutcome(command, failed, errors.Join(cause, unrecorded)); err == nil {
			t.Fatalf("%v joined with an unrecorded outcome became an outcome: %+v", cause, out)
		}
	}
}

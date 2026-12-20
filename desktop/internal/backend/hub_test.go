package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// openHubWorkspace opens a workspace whose global catalog points at reply, a scripted provider. It is
// the same daemon path the app runs, with no model request leaving the process.
func openHubWorkspace(t *testing.T, reply http.HandlerFunc) *Runtime {
	t.Helper()
	if reply == nil {
		reply = func(w http.ResponseWriter, _ *http.Request) { replyText(w, "done") }
	}
	server := httptest.NewServer(reply)
	t.Cleanup(server.Close)
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	trustOpen(t, r)
	return r
}

// awaitHubAgent waits until the root's Hub projection reports state ("" accepts any state) and returns
// the agent row it saw, so a test never sleeps on a fixed duration.
func awaitHubAgent(t *testing.T, r *Runtime, id, state string) HubViewAgent {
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
	return HubViewAgent{}
}

func hubArgs(t *testing.T, args hostapi.HubControlArgs) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// hubEvents collects the durable events a session recorded through the Host.
func hubEvents(t *testing.T, r *Runtime, sessionID string) []HostEvent {
	t.Helper()
	page, err := r.EventsHistory(context.Background(), sessionID, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	return page.Events
}

func eventIndexOf(events []HostEvent, eventType string) int {
	for i, event := range events {
		if event.Type == eventType {
			return i
		}
	}
	return -1
}

// TestHubControlPlaneDrivesARealRun is the Desktop acceptance path: the daemon's Hub View lists the
// run, the Hub command plane pauses it, a steer queued behind the pause reaches the next model
// request, resume continues it, cancel stops the next run, retry is refused in favor of the thread's
// Retry, a stale revision is refused with its code, and a repeated CommandID returns the first result
// instead of a second effect.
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
	if view.EventCursor.State != "available" || view.EventCursor.Cursor == "" {
		t.Fatal("hub view has no event cursor")
	}

	// A steer is queued while the run is paused; its CommandID makes the retry idempotent.
	steerCommand := HubCommand{
		SessionID: session.ID, CommandID: "steer-1", ExpectedRevision: paused.Revision, Verb: lcx.HubVerbSteer,
		Args: hubArgs(t, hostapi.HubControlArgs{Text: "focus on the rollback path"}),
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
	// Over daemon IPC, the durable command receipt layer may replay the original accepted outcome
	// without re-executing the verb, instead of returning HubOutcomeDuplicate.
	if duplicate.Status != lcx.HubDuplicate && duplicate.Status != lcx.HubAccepted {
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
	queuedIdx, appliedIdx, requestIdx := eventIndexOf(events, "agent.steer.queued"),
		eventIndexOf(events, "agent.steer.applied"), eventIndexOf(events, "llm.request")
	if queuedIdx < 0 || appliedIdx < 0 || requestIdx < 0 {
		t.Fatalf("steer events queued=%d applied=%d request=%d", queuedIdx, appliedIdx, requestIdx)
	}
	if !(queuedIdx < appliedIdx && appliedIdx < requestIdx) {
		t.Fatalf("steer order queued=%d applied=%d request=%d", queuedIdx, appliedIdx, requestIdx)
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
	waitUntil(t, "the Hub cancellation to settle", func() bool {
		return !awaitHubAgent(t, r, session.ID, "").Live
	})

	// HB-D14: the Hub's retry of a top-level session is refused before Core is asked. Its run was started
	// through the Host Start with limits (MaxSteps 4) that Core's Hub retry would not carry; the thread's
	// Retry starts it again through the Host Start. Nothing is started or journalled.
	before, err := r.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	retried, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID, CommandID: "retry-1", Verb: lcx.HubVerbRetry,
	})
	if err != nil || retried.Status != lcx.HubRejected || retried.Code != HubOutcomeRetryInThread {
		t.Fatalf("retry of a top-level session %+v %v, want a %s refusal", retried, err, HubOutcomeRetryInThread)
	}
	if r.isActive(t, session.ID) {
		t.Fatal("a refused retry started a run")
	}
	afterRetry := awaitHubAgent(t, r, session.ID, "")
	after, err := r.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterRetry.Live || after.Status != before.Status || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("a refused retry changed the session: %+v -> %+v (%+v)", before, after, afterRetry)
	}
	// The same command id sent again is refused the same way: no journal record makes it a duplicate.
	again, err := r.ControlHub(ctx, HubCommand{SessionID: session.ID, CommandID: "retry-1", Verb: lcx.HubVerbRetry})
	if err != nil || again.Code != HubOutcomeRetryInThread {
		t.Fatalf("second retry %+v %v", again, err)
	}
}

// TestHubRunStartedByACommandOutlivesTheCall pins the lifetime of a run a Hub verb starts. The daemon
// owns the run, so cancelling the command's context or closing Desktop's attachment must not cancel it.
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
	// A paused run that is cancelled; it never reached the provider. The next run is started by the Hub's
	// start verb with explicit limits (a top-level session's retry is refused, HB-D14).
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
	waitUntil(t, "the paused run to release its lock", func() bool { return !awaitHubAgent(t, r, session.ID, "").Live })

	// retry calls the bridge the way the Wails binding does: a bounded context, cancelled on return.
	retry := func(commandID string) {
		t.Helper()
		callCtx, cancel := context.WithTimeout(ctx, time.Minute)
		outcome, err := r.ControlHub(callCtx, HubCommand{
			SessionID: session.ID, CommandID: commandID, Verb: lcx.HubVerbStart,
			Args: hubArgs(t, hostapi.HubControlArgs{Input: "continue", Policy: "workspace", MaxSteps: 4}),
		})
		cancel()
		if err != nil || outcome.Status != lcx.HubAccepted {
			t.Fatalf("start %+v %v", outcome, err)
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
	waitUntil(t, "the completed run to release its lock", func() bool { return !awaitHubAgent(t, r, session.ID, "").Live })

	// Closing the Runtime only releases its attachment (LIFE-01/02): the daemon keeps the run alive.
	retry("lifetime-retry-2")
	waitUntil(t, "the second retried run to reach the provider", func() bool { return requests.Load() > 1 })
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if cancelled.Load() != 0 {
		t.Fatalf("closing the attachment cancelled the daemon's run: cancelled=%d", cancelled.Load())
	}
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
		Args: hubArgs(t, hostapi.HubControlArgs{Target: target.ID}),
	})
	if err != nil {
		t.Fatalf("the owner rule failed the bridge instead of returning an outcome: %v", err)
	}
	if outcome.Status != lcx.HubRejected || outcome.Code != "worktree_owned" || outcome.Error == "" {
		t.Fatalf("worktree owner handoff outcome %+v", outcome)
	}
}

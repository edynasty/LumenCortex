package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Exercise the bound methods over a real isolated UDS daemon and a local stdio peer. No provider,
// installed agent or user account is involved. This peer has no cross-process resume capability.
func TestHarnessSessionThroughDaemon(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 for the local ACP test peer")
	}
	dir := canonicalTempDir(t)
	peer, trace := filepath.Join(dir, "peer.py"), filepath.Join(dir, "requests")
	if err := os.WriteFile(peer, []byte(`import json, os, sys

def send(**fields):
    print(json.dumps(dict(jsonrpc="2.0", **fields)), flush=True)

def update(kind, text):
    send(method="session/update", params=dict(sessionId="peer-thread", update=dict(
        sessionUpdate=kind, content=dict(type="text", text=text))))

model = dict(id="model", type="select", name="Model", currentValue="one",
             options=[dict(value=v, name=v) for v in ["one", "two"]])
turns = 0
authenticated = False
for line in sys.stdin:
    req = json.loads(line)
    method, p = req["method"], req["params"]
    if method in ["initialize", "session/prompt"]:
        with open(sys.argv[1], "a") as trace:
            print(method, os.getpid(), file=trace)
    if method == "initialize":
        result = dict(protocolVersion=1, agentInfo=dict(name="test-agent", version="test"),
                      authMethods=[dict(id="local", name="Local")],
                      agentCapabilities=dict(loadSession=False, promptCapabilities=dict(embeddedContext=True)))
    elif method == "authenticate":
        assert p["methodId"] == "local"
        authenticated = True
        result = {}
    elif method == "session/new":
        assert authenticated
        result = dict(sessionId="peer-thread", configOptions=[model])
    elif method == "session/set_config_option":
        assert p["configId"] == "model"
        model["currentValue"] = p["value"]
        result = dict(configOptions=[model])
    elif method == "session/prompt":
        assert model["currentValue"] == "two" and p["sessionId"] == "peer-thread"
        prompt = json.dumps(p["prompt"])
        assert "display only" not in prompt and "note.txt" in prompt
        assert any(b["type"] == "resource" and "File: note.txt" in b["resource"]["text"]
                   and "attached note" in b["resource"]["text"] for b in p["prompt"])
        turns += 1
        if turns == 2:
            assert "follow up" in prompt and "first answer" not in prompt
            update("agent_message_chunk", "continued")
        else:
            assert turns == 1 and "first turn" in prompt
            update("agent_thought_chunk", "display only")
            update("agent_message_chunk", "first answer")
            send(id="permission", method="session/request_permission", params=dict(
                sessionId="peer-thread", toolCall=dict(title="Read note", toolCallId="read"),
                options=[dict(optionId="once", name="Allow once", kind="allow_once"),
                         dict(optionId="always", name="Allow this session", kind="allow_always"),
                         dict(optionId="never", name="Reject this session", kind="reject_always")]))
            answer = json.loads(sys.stdin.readline())
            assert answer["id"] == "permission" and answer["result"]["outcome"] == dict(outcome="selected", optionId="once")
        result = dict(stopReason="end_turn")
    else:
        raise ValueError(method)
    send(id=req["id"], result=result)
`), 0o600); err != nil {
		t.Fatal(err)
	}
	custom := hostapi.HarnessDescriptor{ID: "test-agent-2", Label: "Local Test", LoginCommand: "test-agent auth login"}
	catalog, err := json.Marshal(map[string]any{"harnesses": map[string]any{
		custom.ID: map[string]any{"path": python, "args": []string{"-I", peer, trace}, "authMethod": "local",
			"label": custom.Label, "loginCommand": custom.LoginCommand},
	}})
	if err != nil {
		t.Fatal(err)
	}
	baselineHome(t, string(catalog))
	workspace := canonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(workspace, "note.txt"), []byte("attached note"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := baselineApp(t, workspace)
	cfg := backend.AgentConfig{Harness: custom.ID, HarnessSettings: []hostapi.HarnessSetting{{ID: "model", Value: "two"}}}
	generation := app.backend.Generation()
	entries, err := app.ListHarnesses(generation)
	if err != nil || !slices.Contains(entries, custom) {
		t.Fatalf("registry: %+v, %v", entries, err)
	}
	cached, err := app.HarnessCatalog("", generation)
	if err != nil || !slices.ContainsFunc(cached, func(entry hostapi.HarnessCatalogEntry) bool {
		return entry.Harness == custom.ID && entry.Label == custom.Label && entry.Status == "registered" && len(entry.ConfigOptions) == 0
	}) {
		t.Fatalf("passive catalog: %+v, %v", cached, err)
	}
	if _, err := os.Stat(trace); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registry and cache reads must not launch the peer: %v", err)
	}
	if rejected, err := app.CreateHarnessSession("unknown", nil, backend.RuntimeLocal, "", "unregistered", generation); err == nil || rejected.ID != "" {
		t.Fatalf("created unregistered session: %+v, %v", rejected, err)
	}
	probe, err := app.DiscoverHarness("", cfg.Harness, cfg.HarnessSettings, generation)
	if err != nil || probe.Status != "ready" || len(probe.ConfigOptions) != 1 || probe.ConfigOptions[0].CurrentValue != "two" {
		t.Fatalf("draft probe: %+v, %v", probe, err)
	}
	row, err := app.CreateHarnessSession("first turn", []string{"note.txt"}, backend.RuntimeLocal, "", cfg.Harness, generation)
	if err != nil || row.ID == "" || row.Harness != cfg.Harness {
		t.Fatalf("create: %+v, %v", row, err)
	}
	listed, err := app.ListSessions(10, "")
	if err != nil || len(listed.Sessions) != 1 || listed.Sessions[0].ID != row.ID || listed.Sessions[0].Harness != cfg.Harness {
		t.Fatalf("session list: %+v, %v", listed, err)
	}
	started, err := app.StartAgent(row.ID, cfg)
	if err != nil || started.RunID == "" {
		t.Fatalf("start: %+v, %v", started, err)
	}
	var live hostapi.HarnessView
	waitFor(t, "one-shot permission", func() bool {
		live, err = app.HarnessState(row.ID)
		if err != nil || live.Status == "failed" {
			t.Fatalf("live view: %+v, %v", live, err)
		}
		return live.Permission != nil
	})
	if live.RunID != started.RunID || live.Text != "first answer" || live.Thought != "display only" || live.Permission.ID == "" {
		t.Fatalf("live run: %+v", live)
	}
	for _, kind := range []string{"allow_once", "allow_always", "reject_always"} {
		if !slices.ContainsFunc(live.Permission.Options, func(o hostapi.HarnessPermissionOption) bool { return o.Kind == kind }) {
			t.Fatalf("missing permission choice %s: %+v", kind, live.Permission)
		}
	}
	if _, err := app.AnswerHarnessPermission(row.ID, "stale", live.Permission.ID, "once"); err == nil {
		t.Fatal("a stale run resolved the pending permission")
	}
	if _, err := app.AnswerHarnessPermission(row.ID, live.RunID, live.Permission.ID, "once"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first run release", func() bool { return !activeRun(t, app, row.ID) })
	if _, err := app.AnswerHarnessPermission(row.ID, live.RunID, live.Permission.ID, "once"); err == nil {
		t.Fatal("the same permission was consumed twice")
	}
	if got, err := app.GetSession(row.ID); err != nil || got.Harness != cfg.Harness || got.Status != "completed" {
		t.Fatalf("accepted session: %+v, %v", got, err)
	}
	page, err := app.MessagePage(row.ID, 0, 10)
	if err != nil || len(page.Messages) == 0 || page.Messages[len(page.Messages)-1].DisplayThought != "display only" {
		t.Fatalf("accepted answer lost its display thought: %+v, %v", page, err)
	}
	checkState := func() {
		t.Helper()
		state, err := app.HarnessState(row.ID)
		if err != nil || state.Harness != custom.ID || state.Status != "completed" || !slices.Equal(state.Settings, cfg.HarnessSettings) ||
			len(state.ConfigOptions) != 1 || state.ConfigOptions[0].CurrentValue != "two" || state.Thought != "" || state.Text != "" || state.Permission != nil {
			t.Fatalf("settled settings and presentation: %+v, %v", state, err)
		}
	}
	checkState()
	// No discovery, model selection or transcript replay is needed on a continuation.
	follow := backend.AgentConfig{Harness: custom.ID, HarnessPaths: []string{"note.txt"}}
	if _, err := app.ContinueAgent(row.ID, "follow up", follow); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "continued run release", func() bool { return !activeRun(t, app, row.ID) })
	checkState()
	text := assistantText(t, app, row.ID)
	if strings.Count(text, "first answer") != 1 || strings.Count(text, "continued") != 1 || strings.Contains(text, "display only") {
		t.Fatalf("unexpected assistant history: %s", text)
	}
	raw, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	// Exactly one draft probe, then one resident process for both prompts.
	fields := strings.Fields(string(raw))
	if len(fields) != 8 || fields[0] != "initialize" || fields[2] != "initialize" || fields[4] != "session/prompt" || fields[6] != "session/prompt" ||
		fields[3] != fields[5] || fields[5] != fields[7] {
		t.Fatalf("unexpected process lifecycle:\n%s", raw)
	}
}

// SR-06 (Sol exact creation.review.go.txt reproducer): calling CreateSessionWithRuntime("...", nil,
// "worktree", "HEAD") on a non-Git workspace must NOT persist an orphan session while returning an
// empty Session.ID and error, and must trigger zero model requests.
func TestSR06_SolProbe_WorktreeCreateFailureLeavesNoHiddenSession(t *testing.T) {
	var modelCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		modelCalls.Add(1)
		http.Error(w, "no model call expected", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"settings": {"baseURL": "`+server.URL+`/v1"}, "models": {"a": {"modelID": "upstream-a"}}}}}`, nil)

	before, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Sessions) != 0 {
		t.Fatalf("unexpected initial sessions: %d", len(before.Sessions))
	}

	// isolatedApp opens a plain non-git t.TempDir(); worktree provisioning must fail cleanly before
	// creating any session!
	row, createErr := app.CreateSessionWithRuntime("ordinary worktree task", nil, "worktree", "HEAD")
	if createErr == nil {
		t.Fatal("fixture did not exercise worktree provision failure")
	}

	after, err := app.GetState()
	if err != nil {
		t.Fatal(err)
	}
	if row.ID == "" && len(after.Sessions) != 0 {
		t.Fatalf("failed create persisted %d session(s) (first=%q) without returning identity; err=%v",
			len(after.Sessions), after.Sessions[0].ID, createErr)
	}
	if modelCalls.Load() != 0 {
		t.Fatalf("unexpected model requests: %d", modelCalls.Load())
	}
	_ = context.Background()
}

// wantStale asserts the Wails boundary's pre-dispatch stale stop: no result, no error, and the typed
// refusal the cleanup dialog acts on (backend.WorktreeRefusalStale).
func wantStale(t *testing.T, what string, refusal *backend.WorktreeRefusal, hasResult bool, err error) {
	t.Helper()
	if err != nil || refusal == nil || refusal.Code != backend.WorktreeRefusalStale || hasResult {
		t.Fatalf("%s = refusal %+v hasResult=%v err=%v; want a stale refusal, no result, no error", what, refusal, hasResult, err)
	}
}

// R3-SOL-07: Wails App boundary MUST enforce mandatory owner binding on DeleteSession and
// RemoveSessionWorktree (fail-closed on unbound calls AND stale workspace/generation/token calls,
// even when Workspace A and Workspace B contain the exact same sessionId).
func TestR4AppBoundaryEnforcesDeleteRemoveBinding(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	wsA := t.TempDir()
	wsB := t.TempDir()

	app := newTestApp(t)
	t.Cleanup(func() { app.shutdown(t.Context()) })

	// 1. Open A and create session S.
	stateA, err := app.OpenWorkspace(wsA)
	if err != nil {
		t.Fatalf("OpenWorkspace A: %v", err)
	}
	if stateA.WorkspaceGeneration == 0 {
		t.Fatalf("expected non-zero WorkspaceGeneration from App.OpenWorkspace")
	}
	sessA, err := app.CreateSession("app-A-session")
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}

	// 2. Unbound DeleteSession / RemoveSessionWorktree at the Wails App boundary MUST fail closed!
	{
		out, err := app.DeleteSession(sessA.ID, backend.WorktreeCleanup{})
		wantStale(t, "unbound App.DeleteSession", out.Refusal, out.Result != nil, err)
	}
	{
		out, err := app.RemoveSessionWorktree(sessA.ID, backend.WorktreeCleanup{})
		wantStale(t, "unbound App.RemoveSessionWorktree", out.Refusal, out.Result != nil, err)
	}

	// 3. Seed B with the EXACT SAME sessionId.
	if _, err := app.OpenWorkspace(wsB); err != nil {
		t.Fatalf("OpenWorkspace B (seed): %v", err)
	}
	sessB, err := app.CreateSession("app-B-precious")
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}
	// Close B before asking the test fixture Engine for its state location and rekeying the row.
	if _, err := app.OpenWorkspace(wsA); err != nil {
		t.Fatalf("reopen A: %v", err)
	}
	probe, err := lcx.Open(lcx.Options{Workspace: wsB, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	dbB := filepath.Join(probe.StateInfo().Path, "lumencortex.db")
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	sql := "PRAGMA foreign_keys = OFF; " +
		"UPDATE sessions SET id = '" + sessA.ID + "' WHERE id = '" + sessB.ID + "';"
	if out, err := exec.Command("sqlite3", dbB, sql).CombinedOutput(); err != nil {
		t.Fatalf("sqlite3 rekey B: %v\n%s", err, string(out))
	}

	// 4. Inspect S while on A, then switch App to B -> submitting A's bound Delete/Remove MUST refuse!
	inspA, err := app.InspectSessionWorktree(sessA.ID)
	if err != nil {
		t.Fatalf("App.InspectSessionWorktree A: %v", err)
	}
	if _, err := app.OpenWorkspace(wsB); err != nil {
		t.Fatalf("OpenWorkspace B: %v", err)
	}
	gotB, err := app.GetSession(sessA.ID)
	if err != nil || gotB.Goal != "app-B-precious" {
		t.Fatalf("expected B to hold shared sessionId %s: got=%+v err=%v", sessA.ID, gotB, err)
	}

	staleDelete := backend.WorktreeCleanup{
		ExpectedWorkspace:           inspA.Workspace,
		ExpectedWorkspaceGeneration: inspA.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    inspA.CheckoutIdentity,
		ExpectedOperation:           "delete",
		InspectionToken:             inspA.InspectionToken,
	}
	{
		out, err := app.DeleteSession(sessA.ID, staleDelete)
		wantStale(t, "stale A App.DeleteSession on B", out.Refusal, out.Result != nil, err)
	}
	staleRemove := staleDelete
	staleRemove.ExpectedOperation = "remove"
	{
		out, err := app.RemoveSessionWorktree(sessA.ID, staleRemove)
		wantStale(t, "stale A App.RemoveSessionWorktree on B", out.Refusal, out.Result != nil, err)
	}

	// B's session is still completely intact!
	stillB, err := app.GetSession(sessA.ID)
	if err != nil || stillB.Goal != "app-B-precious" {
		t.Fatalf("B session was modified after stale A call: %+v, %v", stillB, err)
	}

	// 5. Properly inspected & bound DeleteSession on active B succeeds!
	inspB, err := app.InspectSessionWorktree(sessA.ID)
	if err != nil {
		t.Fatalf("App.InspectSessionWorktree B: %v", err)
	}
	validDelete := backend.WorktreeCleanup{
		ExpectedWorkspace:           inspB.Workspace,
		ExpectedWorkspaceGeneration: inspB.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    inspB.CheckoutIdentity,
		ExpectedOperation:           "delete",
		InspectionToken:             inspB.InspectionToken,
	}
	if _, err := app.InspectSessionWorktree(sessA.ID); err != nil { // the dialog's re-read (OPUS-R5-D01)
		t.Fatal(err)
	}
	out, err := app.DeleteSession(sessA.ID, validDelete)
	if err != nil || out.Result == nil {
		t.Fatalf("valid bound App.DeleteSession on B failed: outcome=%+v err=%v", out, err)
	}
}

// Round 5 Workpack B3: a refused history read crosses the Wails bridge as structure, not prose.
// GetEventsHistory answers a HostEventsHistoryResult whose Refusal carries the Host contract's Code,
// Retry, Message and Details (hostapi.Error), so the page decides from Code/Retry and never from a
// message. A refusal is an answer, not a failed call: the error channel (which Wails reduces to
// error.Error()) stays empty.
func TestR5HistoryRefusalCarriesTheContractsCodeAndRetry(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		code  string
		retry string
	}{
		{
			name:  "unknown required event type",
			err:   hostapi.NewError(hostapi.CodeNotSupported, `event e2 has required/unpublished type "session.frobnicated"`),
			code:  "NOT_SUPPORTED",
			retry: "never",
		},
		{
			name:  "newer envelope schema",
			err:   hostapi.NewError(hostapi.CodeSchemaTooNew, "event e1 has schema 2, this Desktop reads up to 1"),
			code:  "SCHEMA_TOO_NEW",
			retry: "never",
		},
		{
			// The transient refusal whose prose happens to name a permission denial: the page must
			// retry it from the preserved cursor, which only the code/retry class can say.
			name:  "transient service refusal",
			err:   hostapi.NewError(hostapi.CodeUnavailable, "recovering after a permission denied response from storage"),
			code:  "UNAVAILABLE",
			retry: "after_reconcile",
		},
		{
			// Not a Host error: the contract's rule for an unknown failure is INTERNAL, which is
			// retried after a reconcile — the same class the page gave it before this change.
			name:  "an error that is not a Host error",
			err:   errors.New("no workspace is open"),
			code:  "INTERNAL",
			retry: "after_reconcile",
		},
		{
			// The read's own deadline: retried from the preserved cursor, never failed closed.
			name:  "the read's deadline",
			err:   context.DeadlineExceeded,
			code:  "DEADLINE_EXCEEDED",
			retry: "after_reconcile",
		},
	}
	for _, tc := range cases {
		refusal := hostEventsHistoryRefusal(tc.err)
		if refusal.Code != tc.code {
			t.Errorf("%s: code = %q, want %q", tc.name, refusal.Code, tc.code)
		}
		if refusal.Retry != tc.retry {
			t.Errorf("%s: retry = %q, want %q", tc.name, refusal.Retry, tc.retry)
		}
		if refusal.Message == "" {
			t.Errorf("%s: the refusal carries no readable message", tc.name)
		}
		// The message is the text the page shows, never a second classification: it does not repeat
		// the code the DTO already carries.
		if len(refusal.Message) > len(refusal.Code)+2 && refusal.Message[:len(refusal.Code)+2] == refusal.Code+": " {
			t.Errorf("%s: message %q repeats the code", tc.name, refusal.Message)
		}
	}
}

func TestR5HistoryRefusalKeepsTheHostsDetails(t *testing.T) {
	refusal := hostEventsHistoryRefusal(hostapi.NewError(hostapi.CodeCursorScopeMismatch, "").
		WithDetails(hostapi.CursorResetDetails{Reason: hostapi.CursorResetRetention}))
	if len(refusal.Details) == 0 {
		t.Fatalf("refusal %+v dropped the Host's details", refusal)
	}
	var details hostapi.CursorResetDetails
	if err := json.Unmarshal(refusal.Details, &details); err != nil {
		t.Fatalf("details %s: %v", refusal.Details, err)
	}
	if details.Reason != hostapi.CursorResetRetention {
		t.Fatalf("details reason = %q, want %q", details.Reason, hostapi.CursorResetRetention)
	}
}

// The page's own fields are embedded, so a successful read is the JSON it always was; a refusal adds
// one member and still answers `events` as an array, which is what the TypeScript wire type declares.
func TestR5HistoryResultWireShape(t *testing.T) {
	fields := func(t *testing.T, result HostEventsHistoryResult) map[string]json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	page := fields(t, HostEventsHistoryResult{HostEventsPage: backend.HostEventsPage{
		Events: []backend.HostEvent{{ID: "e1", Type: "session.complete"}}, NextCursor: "c2", HasMore: true,
	}})
	for _, key := range []string{"events", "nextCursor", "hasMore"} {
		if _, ok := page[key]; !ok {
			t.Errorf("a successful read has no %q: %v", key, page)
		}
	}
	for _, absent := range []string{"refusal", "page", "HostEventsPage"} {
		if _, ok := page[absent]; ok {
			t.Errorf("a successful read nests %q instead of embedding the page: %v", absent, page)
		}
	}

	refused := fields(t, HostEventsHistoryResult{
		HostEventsPage: backend.HostEventsPage{Events: []backend.HostEvent{}},
		Refusal:        &HostEventsHistoryRefusal{Code: "NOT_SUPPORTED", Retry: "never", Message: "event type unsupported by this Desktop"},
	})
	var events []backend.HostEvent
	if err := json.Unmarshal(refused["events"], &events); err != nil {
		t.Fatalf("a refusal's events is not an array: %s", refused["events"])
	}
	var refusal HostEventsHistoryRefusal
	if err := json.Unmarshal(refused["refusal"], &refusal); err != nil {
		t.Fatalf("a refusal has no readable refusal member: %v (%s)", err, refused["refusal"])
	}
	if refusal.Code != "NOT_SUPPORTED" || refusal.Retry != "never" {
		t.Fatalf("refusal = %+v, want NOT_SUPPORTED/never", refusal)
	}
}

// End to end through the real App and Host: a refused read answers, with the Host's code and retry
// class, instead of rejecting with a message the page would have to parse.
func TestR5GetEventsHistoryAnswersARefusalInsteadOfAnError(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	baselineHome(t, provider.catalog())
	app := baselineApp(t, canonicalTempDir(t))

	result, err := app.GetEventsHistory("session-under-test", "not-a-cursor-of-this-server", 10)
	if err != nil {
		t.Fatalf("the refusal came back as a Wails error, which carries only its text: %v", err)
	}
	if result.Refusal == nil {
		t.Fatalf("result %+v carries neither a page nor a refusal", result)
	}
	if result.Refusal.Code != string(hostapi.CodeInvalidArgument) {
		t.Errorf("code = %q, want %q", result.Refusal.Code, hostapi.CodeInvalidArgument)
	}
	if result.Refusal.Retry != string(hostapi.RetryNever) {
		t.Errorf("retry = %q, want %q", result.Refusal.Retry, hostapi.RetryNever)
	}
	if result.Refusal.Message == "" {
		t.Error("the refusal carries no readable message")
	}
	if result.Events == nil || len(result.Events) != 0 {
		t.Errorf("a refusal answered events %v, want an empty page", result.Events)
	}
	if result.HasMore || result.NextCursor != "" || result.Reset != "" {
		t.Errorf("a refusal answered a page: %+v", result.HostEventsPage)
	}
}

// HB-S08 Round 5, Workpack D at the Wails boundary: an owner checkout is only removed when the
// confirmation names the HEAD and status digest Desktop inspected, and a discard is only sent for a
// target Core would honor it for. Both are Desktop's own refusals before dispatch (Core 9ccc200 has no
// identity compare-and-swap for a non-discard cleanup); Core's lease and matrix stay the authority.
func newAppWorktreeFixture(t *testing.T) (*App, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-m", "initial")

	app := newTestApp(t)
	t.Cleanup(func() { app.shutdown(t.Context()) })
	if _, err := app.OpenWorkspace(root); err != nil {
		t.Fatal(err)
	}
	trust(t, app)
	return app, root
}

func TestR5AppRefusesOwnerRemovalWithoutInspectedIdentity(t *testing.T) {
	app, _ := newAppWorktreeFixture(t)
	session, err := app.CreateSessionWithRuntime("owner removal at the boundary", nil, backend.RuntimeWorktree, "HEAD")
	if err != nil || session.ID == "" || session.WorktreeError != "" {
		t.Fatalf("create worktree session: %+v, %v", session, err)
	}
	insp, err := app.InspectSessionWorktree(session.ID)
	if err != nil || insp.Role != "owner" || !insp.Exists || insp.Head == "" || insp.CheckoutIdentity == "" || insp.Path != "" {
		t.Fatalf("inspection = %+v, %v", insp, err)
	}

	checkout := sessionCheckout(t, app, session.ID)
	base := backend.WorktreeCleanup{
		ExpectedWorkspace:           insp.Workspace,
		ExpectedWorkspaceGeneration: insp.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    insp.CheckoutIdentity,
		ExpectedOperation:           "delete",
		InspectionToken:             insp.InspectionToken,
	}
	if out, err := app.DeleteSession(session.ID, base); err != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalStale || out.Result != nil {
		t.Fatalf("owner removal without head/digest = %+v, %v; want a stale refusal", out, err)
	}
	other := base
	other.ExpectedHead = insp.Head
	other.ExpectedStatusDigest = "sha256:another"
	if out, err := app.DeleteSession(session.ID, other); err != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalStale || out.Result != nil {
		t.Fatalf("owner removal with another digest = %+v, %v; want a stale refusal", out, err)
	}
	if _, err := os.Stat(checkout); err != nil {
		t.Fatalf("refused removals changed the checkout: %v", err)
	}
	if _, err := app.GetSession(session.ID); err != nil {
		t.Fatalf("refused removals changed the session: %v", err)
	}

	valid := base
	valid.ExpectedHead = insp.Head
	valid.ExpectedStatusDigest = insp.StatusDigest
	if _, err := app.InspectSessionWorktree(session.ID); err != nil { // the dialog's re-read (OPUS-R5-D01)
		t.Fatal(err)
	}
	out, err := app.DeleteSession(session.ID, valid)
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalAutoMoveUnsupported {
		t.Fatalf("valid bound delete = %+v, %v", out, err)
	}
	if _, err := os.Stat(checkout); err != nil {
		t.Fatalf("Core changed the checkout despite refusal: %v", err)
	}
}

func TestR5AppRefusesDiscardForLocalSession(t *testing.T) {
	app, _ := newAppWorktreeFixture(t)
	session, err := app.CreateSession("local target at the boundary")
	if err != nil {
		t.Fatal(err)
	}
	insp, err := app.InspectSessionWorktree(session.ID)
	if err != nil || insp.Role != "" || insp.CheckoutIdentity != "" {
		t.Fatalf("local inspection = %+v, %v", insp, err)
	}
	cleanup := backend.WorktreeCleanup{
		ExpectedWorkspace:           insp.Workspace,
		ExpectedWorkspaceGeneration: insp.WorkspaceGeneration,
		ExpectedOperation:           "delete",
		InspectionToken:             insp.InspectionToken,
		Discard:                     &backend.WorktreeDiscard{ExpectHead: "head", ExpectStatusDigest: "digest"},
	}
	if out, err := app.DeleteSession(session.ID, cleanup); err != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalStale || out.Result != nil {
		t.Fatalf("discard for a local target = %+v, %v; want a stale refusal", out, err)
	}
	if _, err := app.GetSession(session.ID); err != nil {
		t.Fatalf("refused discard changed the session: %v", err)
	}
}

// projectRecorder keeps the newest project:state of each project and how many arrived.
type projectRecorder struct {
	mu   sync.Mutex
	last map[string]backend.ProjectState
	n    map[string]int
}

func recordProjects(app *App) *projectRecorder {
	r := &projectRecorder{last: map[string]backend.ProjectState{}, n: map[string]int{}}
	app.emitProject = func(_ context.Context, state backend.ProjectState) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.last[state.Path] = state
		r.n[state.Path]++
	}
	return r
}

func (r *projectRecorder) of(path string) (backend.ProjectState, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last[path], r.n[path]
}

func TestUnchangedProjectSkipsEncodingButKeepsUnseenAndErrorRecovery(t *testing.T) {
	app := &App{ctx: t.Context()}
	recorder := recordProjects(app)
	l := &listedProject{active: []string{"ended"}}
	state := backend.ProjectState{Path: "project", State: backend.WorkspaceState{Sessions: []backend.Session{{ID: "ended"}}}}
	app.projects.listed = map[string]*listedProject{state.Path: l}
	show := func(asked bool, err error) { app.showProject(t.Context(), state.Path, l, state, err, asked) }
	show(false, nil)
	state.Unchanged = true
	if allocs := testing.AllocsPerRun(50, func() { show(false, nil) }); allocs != 0 {
		t.Fatalf("unchanged poll made %.1f allocations", allocs)
	}
	if got, n := recorder.of(state.Path); n != 1 || !slices.Equal(got.Unseen, []string{"ended"}) {
		t.Fatalf("unseen state lost: %v, emitted %d times", got.Unseen, n)
	}
	app.ShowThread("ended")
	show(false, nil)
	if got, n := recorder.of(state.Path); n != 2 || len(got.Unseen) != 0 {
		t.Fatalf("unseen change not sent once: %v, emitted %d times", got.Unseen, n)
	}
	show(false, errors.New("unavailable"))
	show(false, nil)
	show(true, nil)
	if got, n := recorder.of(state.Path); n != 5 || got.Error != "" || len(got.State.Sessions) != 1 {
		t.Fatalf("error recovery or explicit refresh suppressed: %+v, emitted %d times", got, n)
	}
}

// A run that goes on in another project is seen from the open one: it is listed while it runs, its
// thread is unseen once it ended, and showing the thread settles that.
func TestListProjectsFollowsRunsOfAProjectThatIsNotOpen(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	provider.hold.Store(true)
	baselineHome(t, provider.catalog())
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	app := baselineApp(t, first)
	projects := recordProjects(app)
	session, err := app.CreateSession("work in the first project")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.OpenWorkspace(second); err != nil {
		t.Fatal(err)
	}
	generation := app.backend.Generation()
	missing := filepath.Join(second, "gone")
	if err := app.ListProjects([]string{second, first, missing}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "every listed project", func() bool {
		_, a := projects.of(first)
		_, b := projects.of(second)
		_, c := projects.of(missing)
		return a > 0 && b > 0 && c > 0
	})
	left, _ := projects.of(first)
	if left.State.Workspace != first || len(left.State.Sessions) != 1 || left.State.Sessions[0].ID != session.ID || len(left.State.ActiveRuns) != 1 || left.Error != "" || len(left.Unseen) != 0 {
		t.Fatalf("the project left behind: %+v", left)
	}
	if open, _ := projects.of(second); open.State.Workspace != second || open.Error != "" {
		t.Fatalf("the open project: %+v", open)
	}
	if gone, _ := projects.of(missing); gone.Error == "" || gone.State.Sessions == nil {
		t.Fatalf("a folder that is gone: %+v", gone)
	}

	provider.releaseAll()
	waitFor(t, "the end of the run", func() bool {
		left, _ := projects.of(first)
		return len(left.State.ActiveRuns) == 0 && slices.Equal(left.Unseen, []string{session.ID})
	})
	if app.backend.Generation() != generation {
		t.Fatal("listing a project replaced the open one")
	}
	app.ShowThread(session.ID)
	if left, _ := projects.of(first); len(left.Unseen) != 0 {
		t.Fatalf("a thread the user looks at stayed unseen: %v", left.Unseen)
	}

	// Acting on a thread there opens nothing, and the list has the change without being asked again.
	title, archived := "renamed from the list", true
	if _, err := app.UpdateListedSession(first, session.ID, backend.SessionUIPatch{Title: &title, Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the renamed thread", func() bool {
		left, _ := projects.of(first)
		return len(left.State.Sessions) == 1 && left.State.Sessions[0].Title == title && left.State.Sessions[0].Archived
	})
	if app.backend.Generation() != generation {
		t.Fatal("changing a listed project's thread replaced the open project")
	}
	if _, err := app.UpdateListedSession(filepath.Join(first, "unlisted"), session.ID, backend.SessionUIPatch{Title: &title}); !errors.Is(err, errProjectNotListed) {
		t.Fatalf("a project that is not listed: %v", err)
	}

	if err := app.ListProjects(make([]string, maxListedProjects+1)); err == nil {
		t.Fatal("an unbounded list was accepted")
	}
	// A project that is not named any more is let go at once; the next list starts it afresh.
	attached := func(path string) int {
		status, err := app.GetDaemonStatus()
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range status.Workspaces {
			if w.Workspace.Path == path {
				return w.Attachments
			}
		}
		return 0
	}
	if err := app.ListProjects([]string{second}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first project to be let go", func() bool { return attached(first) == 0 })
	_, before := projects.of(first)
	if err := app.ListProjects([]string{first}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first project to be listed again", func() bool { _, n := projects.of(first); return n > before })
	if n := attached(first); n != 1 {
		t.Fatalf("%d attachments of the project listed again", n)
	}
	app.shutdown(context.Background())
	app.projects.followers.Wait()
	if err := app.ListProjects([]string{first}); err != errAppClosing {
		t.Fatalf("a closed window listed a project: %v", err)
	}
}

func TestStopListedSessionStopsARunOfAProjectThatIsNotOpen(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	provider.hold.Store(true)
	t.Cleanup(provider.releaseAll)
	baselineHome(t, provider.catalog())
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	app := baselineApp(t, first)
	projects := recordProjects(app)
	session, err := app.CreateSession("work in the first project")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartAgent(session.ID, backend.AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.OpenWorkspace(second); err != nil {
		t.Fatal(err)
	}
	if err := app.ListProjects([]string{first, second}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the run", func() bool { left, _ := projects.of(first); return len(left.State.ActiveRuns) == 1 })
	outcome, err := app.StopListedSession(first, session.ID)
	if err != nil || !slices.Equal(outcome.Requested, []string{session.ID}) {
		t.Fatalf("StopListedSession = %+v, %v", outcome, err)
	}
	waitFor(t, "the stopped run to end", func() bool { left, _ := projects.of(first); return len(left.State.ActiveRuns) == 0 })
}

func TestSettleMarksOnlyThreadsNobodyLooksAt(t *testing.T) {
	row := func(id, parent string, archived bool) backend.Session {
		return backend.Session{ID: id, ParentSessionID: parent, Archived: archived}
	}
	rows := []backend.Session{row("a", "", false), row("b", "", false), row("child", "a", false), row("old", "", true)}
	run := func(ids ...string) (out []backend.ActiveRun) {
		for _, id := range ids {
			out = append(out, backend.ActiveRun{SessionID: id})
		}
		return out
	}
	var l listedProject
	for _, step := range []struct {
		active []string
		shown  string
		unseen []string
	}{
		{[]string{"a", "b", "child", "old", "unlisted"}, "", nil},
		{nil, "b", []string{"a"}}, // b is on screen; a child, an archived and an unlisted row are no threads to look at
		{nil, "", []string{"a"}},
		{[]string{"a"}, "", nil}, // it runs again
		{nil, "", []string{"a"}},
	} {
		l.settle(backend.WorkspaceState{Sessions: rows, ActiveRuns: run(step.active...)}, step.shown)
		if !slices.Equal(l.unseen, step.unseen) {
			t.Fatalf("after %v with %q shown: %v, want %v", step.active, step.shown, l.unseen, step.unseen)
		}
	}
}

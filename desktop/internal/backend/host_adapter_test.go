package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// DT-04b/DT-08: the migrated bindings reach Core through the Host adapter over the managed lcx
// daemon. These tests drive the real backend.Runtime (the object every Wails binding delegates to).

func TestHarnessIntentKeepsNativeOptionsOutOfExternalRequests(t *testing.T) {
	cfg := AgentConfig{
		Harness: "agy", HarnessSettings: []hostapi.HarnessSetting{{ID: "mode", Value: "plan"}}, HarnessPaths: []string{"src/input.go"},
		Agent: "native", ModelRef: "a/b", Effort: "high", Policy: "workspace", Delegation: "isolated",
		MaxTokens: 10, MaxSteps: 2, MaxToolCallsPerStep: 1, ToolDenylist: []string{"shell"},
	}
	req, err := startIntentRequest("session", "follow up", cfg)
	if err != nil || req.Scope.SessionID != "session" || req.Input != "follow up" || req.Mode != hostapi.ModeInteractive || req.Harness != "agy" ||
		!slices.Equal(req.HarnessSettings, cfg.HarnessSettings) || !slices.Equal(req.HarnessPaths, cfg.HarnessPaths) ||
		!slices.Contains(req.RequiredCapabilities, hostapi.CapExternalHarness) || !slices.Contains(req.RequiredCapabilities, hostapi.CapStartRefusals) {
		t.Fatalf("external intent: %+v, %v", req, err)
	}
	if req.AgentID != "" || req.ModelRef != "" || req.Effort != "" || req.Policy != "" || req.Delegation != "" || req.Limits != nil || len(req.DeniedToolIDs) != 0 {
		t.Fatalf("native options reached the external agent: %+v", req)
	}
	r := &Runtime{}
	cfg.Debug = &lcx.AgentDebugOptions{PauseOnStart: true}
	if _, err := r.StartAgent(t.Context(), "session", cfg); !errors.Is(err, ErrStartOptionUnsupported) {
		t.Fatalf("external debug should fail before dispatch: %v", err)
	}
	for _, p := range []string{"/tmp/file", "../file", "a/../b", `C:\\file`} {
		if _, err := startIntentRequest("session", "follow up", AgentConfig{Harness: "agy", HarnessPaths: []string{p}}); err == nil {
			t.Fatalf("accepted non-canonical path %q", p)
		}
	}
	if _, err := r.StartAgent(t.Context(), "session", AgentConfig{Harness: "lcx", HarnessSettings: cfg.HarnessSettings}); !errors.Is(err, ErrStartOptionUnsupported) {
		t.Fatalf("external settings silently dropped on a native start: %v", err)
	}
	for _, id := range []string{"opencode", "external-2"} {
		intent, err := startIntentRequest("session", "continue", AgentConfig{Harness: id})
		if err != nil || intent.Harness != id || !slices.Contains(intent.RequiredCapabilities, hostapi.CapExternalHarness) {
			t.Fatalf("external continuation %q: %+v, %v", id, intent, err)
		}
	}
	for _, id := range []string{"../agent", "Agent", "agent --exec", "1agent", "a_b"} {
		if _, err := startIntentRequest("session", "continue", AgentConfig{Harness: id}); !errors.Is(err, errInvalidHarness) {
			t.Fatalf("invalid harness %q: %v", id, err)
		}
	}
}

func TestFastRejectsUnsupportedStartsBeforeDispatch(t *testing.T) {
	r := &Runtime{}
	for _, cfg := range []AgentConfig{
		{Harness: "agy", ServiceTier: "priority"}, {Harness: "other", ServiceTier: "none"},
		{ServiceTier: "fast"}, {ServiceTier: " priority "}, {ServiceTier: "flex", Debug: &lcx.AgentDebugOptions{}},
	} {
		if _, err := r.StartAgent(t.Context(), "session", cfg); !errors.Is(err, ErrStartOptionUnsupported) {
			t.Errorf("unsupported service tier reached workspace: %+v, %v", cfg, err)
		}
	}
}

func TestHarnessStaleGenerationStopsBeforeDispatch(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := t.Context()
	displayed := r.Generation()
	if _, err := r.OpenWorkspace(ctx, canonicalDir(t)); err != nil {
		t.Fatal(err)
	}
	useInterceptedClient(t, r, func(method string, _ json.RawMessage) (json.RawMessage, bool, error) {
		if method != hostapi.MethodHandshake {
			t.Fatalf("stale composer reached the new workspace: %s", method)
		}
		return nil, false, nil
	})
	for _, generation := range []uint64{0, displayed} {
		if entries, err := r.ListHarnesses(ctx, generation); !errors.Is(err, ErrWorkspaceChanged) || entries != nil {
			t.Fatalf("registry at generation %d: %+v, %v", generation, entries, err)
		}
		for _, refresh := range []string{"", "stale", "all"} {
			if entries, err := r.HarnessCatalog(ctx, refresh, generation); !errors.Is(err, ErrWorkspaceChanged) || entries != nil {
				t.Fatalf("catalog %q at generation %d: %+v, %v", refresh, generation, entries, err)
			}
		}
		for _, id := range []string{"", "existing"} {
			if view, err := r.ProbeHarness(ctx, id, "agy", nil, generation); !errors.Is(err, ErrWorkspaceChanged) || view.Status != "" {
				t.Fatalf("probe session %q at generation %d: %+v, %v", id, generation, view, err)
			}
		}
		for _, kind := range []string{RuntimeLocal, RuntimeWorktree} {
			if row, err := r.CreateHarnessSession(ctx, "private draft", nil, kind, "", "agy", generation); !errors.Is(err, ErrWorkspaceChanged) || row.ID != "" {
				t.Fatalf("create %s at generation %d: %+v, %v", kind, generation, row, err)
			}
		}
	}
}

func TestHarnessRegistryDiscardedAcrossWorkspaceSwitch(t *testing.T) {
	r, workspace := openHostRuntime(t)
	ctx := t.Context()
	generation := r.Generation()
	wantScope := r.host.client.Workspace()
	useInterceptedClient(t, r, func(method string, raw json.RawMessage) (json.RawMessage, bool, error) {
		if method == hostapi.MethodHandshake {
			return nil, false, nil
		}
		var req hostapi.ListHarnessesRequest
		if err := json.Unmarshal(raw, &req); method != hostapi.MethodListHarnesses || err != nil || req.Scope != wantScope {
			t.Fatalf("unexpected registry request %s: %+v, %v", method, req, err)
		}
		for _, target := range []string{canonicalDir(t), workspace} {
			if _, err := r.OpenWorkspace(ctx, target); err != nil {
				t.Fatal(err)
			}
		}
		return json.RawMessage(`{"harnesses":[{"id":"external-2","label":"Private agent"}]}`), true, nil
	})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.ListHarnesses(cancelled, generation); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled registry request: %v", err)
	}
	if entries, err := r.ListHarnesses(ctx, generation); !errors.Is(err, ErrWorkspaceChanged) || entries != nil {
		t.Fatalf("registry leaked across attachments: %+v, %v", entries, err)
	}
}

func TestHarnessCatalogDiscardedAcrossWorkspaceSwitch(t *testing.T) {
	r, workspace := openHostRuntime(t)
	ctx := t.Context()
	generation := r.Generation()
	wantScope := r.host.client.Workspace()
	tr := daemonWorkspaceTransport(t, r)
	dialSubWP2Fixture(t, r, &subWP2Transport{Transport: tr, call: func(rpcCtx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method == hostapi.MethodHandshake {
			return tr.Call(rpcCtx, method, raw)
		}
		var req hostapi.HarnessCatalogRequest
		if err := json.Unmarshal(raw, &req); method != hostapi.MethodHarnessCatalog || err != nil || req.Scope != wantScope || req.Refresh != "stale" {
			t.Fatalf("unexpected catalog request %s: %+v, %v", method, req, err)
		}
		for _, target := range []string{canonicalDir(t), workspace} {
			if _, err := r.OpenWorkspace(ctx, target); err != nil {
				t.Fatal(err)
			}
		}
		if !errors.Is(rpcCtx.Err(), context.Canceled) {
			t.Fatal("workspace switch did not cancel in-flight discovery")
		}
		// Even a transport that won the race with cancellation may not
		// publish the previous attachment's response in the new workspace.
		return json.RawMessage(`{"entries":[{"harness":"example","label":"Private agent","status":"ready"}]}`), nil
	}})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.HarnessCatalog(cancelled, "all", generation); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled discovery: %v", err)
	}
	if _, err := r.HarnessCatalog(ctx, "force", generation); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("invalid refresh: %v", err)
	}
	if entries, err := r.HarnessCatalog(ctx, "stale", generation); !errors.Is(err, ErrWorkspaceChanged) || entries != nil {
		t.Fatalf("catalog leaked across attachments: %+v, %v", entries, err)
	}
}

func TestHarnessRejectsStaleSnapshotsAndNeverRetriesPermission(t *testing.T) {
	r, workspace := openHostRuntime(t)
	ctx := t.Context()
	other := canonicalDir(t)
	calls := 0
	lost := hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	useInterceptedClient(t, r, func(method string, raw json.RawMessage) (json.RawMessage, bool, error) {
		switch method {
		case hostapi.MethodHandshake:
			return nil, false, nil
		case hostapi.MethodAnswerHarnessPermission:
			calls++
			var req hostapi.AnswerHarnessPermissionRequest
			if err := json.Unmarshal(raw, &req); err != nil || req.Scope.SessionID != "s" || req.RunID != "r" || req.PermissionID != "p" || req.OptionID != "" {
				t.Fatalf("bad cancel request: %+v, %v", req, err)
			}
			return nil, true, lost
		case hostapi.MethodProbeHarness:
			for _, target := range []string{other, workspace} {
				if _, err := r.OpenWorkspace(ctx, target); err != nil {
					t.Fatal(err)
				}
			}
			return json.RawMessage(`{"harness":"agy","status":"ready"}`), true, nil
		default:
			t.Fatalf("unexpected dispatch: %s", method)
			return nil, true, nil
		}
	})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.HarnessState(cancelled, "s"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
	if _, err := r.AnswerHarnessPermission(ctx, "s", "r", "p", ""); hostCode(err) != hostapi.CodeOutcomeUnknown || calls != 1 {
		t.Fatalf("lost answer: %v, calls=%d", err, calls)
	}
	if stale, err := r.ProbeHarness(ctx, "", "agy", nil, r.Generation()); !errors.Is(err, ErrWorkspaceChanged) || stale.Status != "" {
		t.Fatalf("probe result crossed a workspace generation: %+v, %v", stale, err)
	}
}

func TestDaemonExecutableFromPath(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "lcx")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, bin); err != nil {
		t.Fatal(err)
	}
	t.Setenv(DaemonBinaryEnv, "")
	t.Setenv("PATH", dir)
	if got, err := daemonExecutable(); err != nil || got != bin {
		t.Fatalf("daemon executable = %q, %v; want %q", got, err, bin)
	}
}

func openHostRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	root := t.TempDir()
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	return r, root
}

func hostCode(err error) hostapi.Code {
	var e *hostapi.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// One owner: a session the Host created is read back unchanged by GetSession and ListSessions, and
// the Host's view carries every field a new session has.
func TestHostCreateSessionIsTheEnginesSession(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	created, err := r.CreateSession(ctx, "write the release notes")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := r.GetSession(ctx, created.ID)
	if err != nil {
		t.Fatalf("the Host's session could not be read back: %v", err)
	}
	if created.ID != stored.ID || created.Goal != stored.Goal || created.Status != stored.Status ||
		!created.CreatedAt.Equal(stored.CreatedAt) || !created.UpdatedAt.Equal(stored.UpdatedAt) ||
		created.ModelRef != stored.ModelRef || created.Agent != stored.Agent || created.Final != nil {
		t.Fatalf("created=%+v stored=%+v", created, stored)
	}
	// The created row is read back through session.rows.get: a new thread records the local runtime,
	// no delegation, no cause and no usage (not a zero usage).
	if created.Kind != "thread" || created.Runtime == nil || created.Runtime.Kind != RuntimeLocal || created.Delegation != "none" ||
		created.Cause != nil || created.Usage != nil || created.Provider != "" || created.Model != "" {
		t.Fatalf("a new session row: %+v", created)
	}
	list, err := r.ListSessions(ctx, 10, "")
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].ID != created.ID || list.NextPageToken != "" {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if _, err := r.CreateSession(ctx, "  "); hostCode(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("an empty goal: err=%v, want INVALID_ARGUMENT", err)
	}
}

// The adapter lives and dies with the workspace's Engine: switching projects closes the old Host
// before its supervisor and Engine, and closing the Runtime leaves no Host behind.
func TestHostAdapterFollowsTheWorkspace(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	old := r.host
	oldWorkspace := old.client.Workspace()
	if _, err := r.OpenWorkspace(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if r.host == old || r.host.client.Workspace() == oldWorkspace {
		t.Fatal("a new project must get its own Host over its own Engine")
	}
	// In the daemon session, switching projects releases Desktop's attachment but keeps the previous
	// workspace open in the daemon (LIFE-01/02); only Close drops Desktop's client.
	if _, err := old.client.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: oldWorkspace, Goal: "late"}); err != nil {
		t.Fatalf("expected daemon workspace to remain open after attachment release: err=%v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if r.host != nil {
		t.Fatal("Close left a Host")
	}
	if _, err := r.CreateSession(ctx, "after close"); err != ErrNoWorkspace {
		t.Fatalf("err=%v, want ErrNoWorkspace", err)
	}
}

// The file binding keeps Core's revision token and confinement through the Host: equal bytes read
// as the same revision, changed bytes as another, and a symlink is followed only inside the checkout.
func TestHostReadFileRevisionAndSymlinks(t *testing.T) {
	r, root := openHostRuntime(t)
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	for path, data := range map[string]string{filepath.Join(root, "a.txt"): "one\n", outside: "secret\n"} {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.ReadWorkspaceFile(ctx, "a.txt")
	if err != nil || first.File == nil {
		t.Fatalf("%+v err=%v", first, err)
	}
	again, _ := r.ReadWorkspaceFile(ctx, "a.txt")
	if again.File == nil || again.File.Revision != first.File.Revision {
		t.Fatalf("equal bytes must keep the revision: %+v vs %+v", again.File, first.File)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, _ := r.ReadWorkspaceFile(ctx, "a.txt")
	if changed.File == nil || changed.File.Revision == first.File.Revision || changed.File.Content != "two\n" {
		t.Fatalf("changed bytes must change the revision: %+v", changed.File)
	}

	if err := os.Symlink("a.txt", filepath.Join(root, "inside-link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside-link.txt")); err != nil {
		t.Fatal(err)
	}
	if inside, err := r.ReadWorkspaceFile(ctx, "inside-link.txt"); err != nil || inside.File == nil || inside.File.Content != "two\n" {
		t.Fatalf("a link inside the checkout: %+v err=%v", inside, err)
	}
	escaped, err := r.ReadWorkspaceFile(ctx, "outside-link.txt")
	if err != nil || escaped.File != nil || escaped.Problem != FileRefused {
		t.Fatalf("a link out of the checkout: %+v err=%v, want problem %q and no content", escaped, err, FileRefused)
	}
}

// DT-04c: a run held elsewhere reaches the page as Core's own text, which it localizes; a Host code that
// stands for several Core errors stays the Host's answer.
func TestHostRunHeldReachesThePageAsCoresText(t *testing.T) {
	if err := pageError(hostapi.NewError(hostapi.CodeRunHeld, "")); !errors.Is(err, lcx.ErrRunHeld) {
		t.Fatalf("RUN_HELD reached the page as %v", err)
	}
	stale := hostapi.NewError(hostapi.CodePreconditionFailed, "")
	if err := pageError(stale); err != stale {
		t.Fatalf("PRECONDITION_FAILED reached the page as %v", err)
	}
}

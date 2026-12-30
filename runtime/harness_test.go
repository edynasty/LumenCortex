package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/acpclient"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// Re-exec the package test binary rather than a real CLI. The peer checks
// what actually crossed the pipe (including the absence of prior answers).
func runHarnessPeer(scenario string) int {
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	cwd, _ := os.Getwd()
	const remote = "remote-test-1"
	const catalog = `[{"id":"model","type":"select","name":"Model","category":"model","currentValue":"%s","options":[{"value":"a","name":"A"},{"value":"b","name":"B"}]}]`
	var promptID int
	var loaded bool
	var turns int
	model, mode := "a", "default"
	parked := scenario == "parked-reset" || scenario == "parked-invalid" || scenario == "parked-mismatch"
	hasMode := parked || scenario == "resume" || scenario == "load" || scenario == "refuse-plan" || scenario == "partial-mode" || scenario == "dispatch"
	if parked {
		model = "b"
	}
	modeCatalog := func() json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`%s,{"id":"mode","type":"select","currentValue":%q,"options":[{"value":"default"},{"value":"plan"}]}]`, strings.TrimSuffix(fmt.Sprintf(catalog, model), "]"), mode))
	}
	update := func(body string) {
		fmt.Printf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s}}`+"\n", remote, body)
	}
	ask := func() {
		fmt.Printf(`{"jsonrpc":"2.0","id":81,"method":"session/request_permission","params":{"sessionId":%q,"toolCall":{"title":"Write README"},"options":[{"optionId":"yes","kind":"allow_once","name":"Allow"},{"optionId":"no","kind":"reject_once","name":"Reject"}]}}`+"\n", remote)
	}
	for {
		var frame struct {
			ID     int
			Method string
			Params struct {
				CWD, SessionID, ConfigID, Value string
				Prompt                          []struct {
					Type, Text, URI, Name string
					Resource              struct{ URI, Text string }
				}
			}
			Result struct {
				Outcome struct{ Outcome, OptionID string }
			}
		}
		if dec.Decode(&frame) != nil {
			return 0
		}
		p := frame.Params
		out := map[string]any{"jsonrpc": "2.0", "id": frame.ID}
		if scenario == "dispatch" {
			f, err := os.OpenFile("calls.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				return 33
			}
			_, err = fmt.Fprintln(f, frame.Method, frame.Result.Outcome.OptionID)
			if f.Close() != nil || err != nil {
				return 34
			}
			if frame.Method == "session/prompt" && (model != "b" || mode != "plan" || loaded || len(p.Prompt) != 1 || p.Prompt[0].Text != "approved task") {
				return 35
			}
		}
		switch frame.Method {
		case "initialize":
			if os.Getenv("LCX_API_KEY") != "" {
				return 10
			}
			out["result"] = json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"omp","version":"test"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"embeddedContext":true}}}`)
			switch scenario {
			case "resident":
				out["result"] = json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{"loadSession":false}}`)
			case "resume":
				out["result"] = json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{}}}}`)
			}
		case "session/new", "session/load", "session/resume":
			if !sameDirectory(cwd, p.CWD) {
				return 11
			}
			if scenario == "held-catalog" {
				if os.WriteFile("awaiting-catalog", nil, 0600) != nil {
					return 36
				}
				_ = dec.Decode(&frame) // hold the handshake until the owner closes stdin
				return 0
			}
			if scenario == "auth" || scenario == "dispatch" && pathExists("require-login") {
				out["error"] = map[string]any{"code": -32000, "message": "private test diagnostics"}
				break
			}
			loaded = frame.Method != "session/new"
			if loaded {
				if (scenario == "resume") != (frame.Method == "session/resume") || scenario == "resident" {
					return 23
				}
				if p.SessionID != remote {
					return 12
				}
				if scenario == "held-probe" {
					if err := os.WriteFile("awaiting-load", nil, 0600); err != nil {
						return 30
					}
					// A fenced probe closes the pipe without applying saved settings.
					if dec.Decode(&frame) == nil {
						_ = os.WriteFile("post-revoke", nil, 0600)
					}
					return 0
				}
				update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"load replay"}}`)
				update(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"old thought"}}`)
			}
			out["result"] = map[string]any{"sessionId": remote, "configOptions": json.RawMessage(fmt.Sprintf(catalog, model))}
			if hasMode {
				// A fresh process can stream a reset over the load result.
				if loaded {
					mode = "plan"
					update(`{"sessionUpdate":"current_mode_update","currentModeId":"default"}`)
				}
				out["result"] = map[string]any{"sessionId": remote, "configOptions": modeCatalog()}
				mode = "default"
			}
		case "session/set_config_option":
			if hasMode {
				if loaded && os.WriteFile("restored-settings", nil, 0600) != nil {
					return 31
				}
				if p.SessionID != remote {
					return 24
				}
				switch {
				case p.ConfigID == "model" && p.Value == "b":
					model, mode = "b", "default"
				case p.ConfigID == "mode" && p.Value == "plan" && model == "b":
					if !loaded || scenario != "refuse-plan" {
						mode = "plan"
					}
				default:
					return 25
				}
				out["result"] = map[string]any{"configOptions": modeCatalog()}
				break
			}
			if p.ConfigID != "model" || p.SessionID != remote || p.Value != "b" {
				return 13
			}
			model = p.Value
			out["result"] = map[string]any{"configOptions": json.RawMessage(fmt.Sprintf(catalog, model))}
		case "session/prompt":
			if p.SessionID != remote || len(p.Prompt) == 0 || p.Prompt[0].Type != "text" {
				return 14
			}
			turns++
			if scenario == "conversation" {
				if turns > 1 {
					if loaded || model != "b" || len(p.Prompt) != 1 || p.Prompt[0].Text != "next turn" {
						return 15
					}
				} else if len(p.Prompt) != 4 || p.Prompt[0].Text != "first: quoted selection" || model != "b" ||
					p.Prompt[1].Resource.Text != "\n--- File: README.md ---\nworktree bytes\n--- End file: README.md ---\n" ||
					!strings.Contains(p.Prompt[2].Text, "Directory reference: src") || p.Prompt[3].Type != "resource_link" || p.Prompt[3].Name != "src" {
					return 16
				}
			}
			promptID = frame.ID
			switch scenario {
			case "held-probe":
				out["result"] = map[string]any{"stopReason": "end_turn"}
			case "resume", "load", "refuse-plan", "resident", "untracked", "partial-mode", "parked-reset", "parked-invalid", "parked-mismatch":
				if parked && turns == 1 && !loaded {
					ask()
					update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"waiting"}}`)
					update(`{"sessionUpdate":"current_mode_update","currentModeId":"plan"}`)
					fmt.Println(`{"jsonrpc":"2.0","id":82,"method":"fs/read_text_file","params":{}}`)
					continue
				}
				if scenario == "partial-mode" && !loaded {
					update(fmt.Sprintf(`{"sessionUpdate":"config_option_update","configOptions":%s}`, fmt.Sprintf(catalog, model)))
				}
				if scenario == "untracked" {
					if len(p.Prompt) != 2 || !strings.Contains(p.Prompt[1].Text, "unavailable in this worktree: draft/note.txt") || p.Prompt[1].Resource.Text != "" {
						return 26
					}
				} else if scenario != "resident" && (mode != "plan" || model != "b") {
					_ = os.WriteFile("unsafe-prompt", nil, 0600)
					return 27
				}
				if loaded && (len(p.Prompt) != 1 || p.Prompt[0].Text != "next turn") {
					return 28
				}
				update(fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"turn %d loaded %t"}}`, turns, loaded))
				out["result"] = map[string]any{"stopReason": "end_turn"}
				break
			case "tools-only", "max_tokens", "max_turn_requests", "refusal", "cancelled":
				update(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"display-only"}}`)
				reason := scenario
				if scenario == "tools-only" {
					update(`{"sessionUpdate":"tool_call","toolCallId":"done","title":"Check","status":"completed"}`)
					reason = "end_turn"
				}
				out["result"] = map[string]any{"stopReason": reason}
			default:
				update(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"display-only-思考"}}`)
				update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"prefix "}}`)
				if scenario == "crash" {
					return 17
				}
				update(`{"sessionUpdate":"tool_call","toolCallId":"op-1","title":"Edit README","status":"in_progress"}`)
				update(`{"sessionUpdate":"tool_call_update","toolCallId":"op-1","content":[{"type":"content","content":{"type":"text","text":"read files"}},{"type":"diff","path":"README.md","oldText":"a","newText":"b"},{"type":"diff","path":"src/b.go","oldText":"c","newText":"d"}]}`)
				update(`{"sessionUpdate":"plan","entries":[{"content":"Review","status":"pending"}]}`)
				ask()
				continue
			}
		case "session/cancel":
			if p.SessionID != remote {
				return 18
			}
			if err := os.WriteFile("cancelled", []byte("ack"), 0600); err != nil {
				return 19
			}
			return 0
		case "":
			if parked && (frame.ID == 82 || frame.ID == 83) {
				if os.WriteFile(fmt.Sprintf("declined-%d", frame.ID), nil, 0600) != nil {
					return 32
				}
				continue
			}
			if scenario == "dismiss" && frame.Result.Outcome.Outcome == "cancelled" {
				if err := os.WriteFile("dismissed", nil, 0600); err != nil {
					return 29
				}
				out["id"], out["result"] = promptID, map[string]any{"stopReason": "cancelled"}
				break
			}
			choice := frame.Result.Outcome.OptionID
			if frame.ID != 81 || frame.Result.Outcome.Outcome != "selected" || (choice != "yes" && choice != "no") {
				return 20
			}
			if parked {
				if scenario != "parked-reset" {
					mode = "unknown"
				}
				fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"current_mode_update","currentModeId":%q}}}
{"jsonrpc":"2.0","id":83,"method":"fs/read_text_file","params":{}}
`, promptID, remote, mode)
				continue
			}
			if loaded {
				choice = "loaded " + choice
			}
			update(fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%q}}`, choice))
			out["id"], out["result"] = promptID, map[string]any{"stopReason": "end_turn"}
		default:
			return 21
		}
		if enc.Encode(out) != nil {
			return 22
		}
		if scenario == "load" && !loaded && frame.Method == "session/prompt" {
			return 0 // clean peer exit between turns, without restarting the daemon
		}
	}
}

func harnessEngine(t *testing.T, scenario string, persist bool) (*Engine, string) {
	t.Helper()
	root := physical(t, newGitWorkspace(t))
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if scenario == "missing" {
		bin = filepath.Join(t.TempDir(), "missing-omp")
	}
	trust := []string{root}
	if scenario == "untrusted" {
		trust = []string{}
	}
	missing := config.Harness{Path: filepath.Join(root, "not-installed")}
	global, err := json.Marshal(map[string]any{
		"trustedWorkspaces": trust, "reasoning": map[string]bool{"persist": persist},
		"harnesses": map[string]config.Harness{
			"omp": {Path: bin, Args: []string{"--lcx-test-acp", scenario}},
			"agy": missing, "opencode": missing,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, string(global))
	t.Setenv("LCX_API_KEY", "must-not-reach-a-child")
	e, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	return e, root
}

func TestHarnessTailShortUTF8Limits(t *testing.T) {
	for limit, want := range []string{"…", "…", "…", "…", "…𠀀", "a𠀀"} {
		if got := harnessTail("a𠀀", limit); got != want {
			t.Errorf("limit %d: got %q, want %q", limit, got, want)
		}
	}
	if got := harnessTail("字b", 2); got != "…b" {
		t.Fatalf("complete trailing rune lost: %q", got)
	}
}

func TestExternalHarnessCatalogIsolationAndRefresh(t *testing.T) {
	e, root := harnessEngine(t, "dispatch", true)
	ctx := t.Context()
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	f := cfg.Global().File
	spec := f.Harnesses["omp"]
	spec.EnvPassthrough = []string{"CATALOG_REGION"}
	f.Harnesses["omp"] = spec
	data, err := json.Marshal(f)
	if err != nil || os.WriteFile(cfg.Global().Path, data, 0600) != nil {
		t.Fatal("cannot pin offline executables")
	}
	t.Setenv("CATALOG_REGION", "private-value")
	get := func(refresh string) HarnessCatalogEntry {
		t.Helper()
		rows, err := e.HarnessCatalog(ctx, refresh)
		if err != nil || len(rows) != 3 || rows[0].Status != "missing" || rows[1].Harness != "omp" || rows[2].Status != "missing" {
			t.Fatalf("batch=%+v err=%v", rows, err)
		}
		return rows[1]
	}
	calls := filepath.Join(root, "calls.log")
	if cold := get(""); cold.Status != "registered" || !HarnessCatalogNeedsRefresh([]HarnessCatalogEntry{cold}) || pathExists(calls) {
		t.Fatalf("cold catalog started discovery or omitted an available peer: %+v", cold)
	}
	var release []func()
	for i := range 4 {
		_, done, err := e.beginHarnessProbe(ctx, "", fmt.Sprintf("other-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		release = append(release, done)
	}
	busy := get("all")
	for _, done := range release {
		done()
	}
	if busy.Status != "registered" || pathExists(calls) {
		t.Fatal("batch bypassed the shared four-probe limit")
	}
	ready := get("stale")
	if ready.Status != "ready" || len(ready.ConfigOptions) != 2 || ready.ConfigOptions[0].CurrentValue != "a" || ready.ConfigOptions[1].Category != "mode" || ready.UpdatedAt == "" {
		t.Fatalf("probe did not publish selectors: %+v", ready)
	}
	if get("stale").UpdatedAt != ready.UpdatedAt || get("").UpdatedAt != ready.UpdatedAt {
		t.Fatal("fresh snapshot re-probed")
	}
	launch, err := acpclient.Resolve(root, root, "omp")
	if err != nil {
		t.Fatal(err)
	}
	path := catalogPath(root, launch)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{root, spec.Path, "--lcx-test-acp", "dispatch", "CATALOG_REGION", "private-value", "remote-test-1", "loginCommand"} {
		if strings.Contains(string(b), private) {
			t.Fatal("private launch/session data in catalog")
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("catalog is not private")
	}
	ready.UpdatedAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	ready.ConfigOptions[0].Options[0].Name = "/private/path"
	b, _ = json.Marshal(ready)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if stale := get(""); stale.Status != "ready" || stale.ConfigOptions[0].Options[0].Name != "a" || !needsHarnessRefresh(stale) {
		t.Fatalf("stale snapshot not sanitized/readable: %+v", stale)
	}
	if refreshed := get("stale"); needsHarnessRefresh(refreshed) || refreshed.ConfigOptions[0].Options[0].Name != "A" {
		t.Fatal("stale refresh failed")
	}
	if got := get("all"); got.Status != "ready" {
		t.Fatal(got.Status)
	}
	log, err := os.ReadFile(calls)
	if err != nil || strings.Count(string(log), "initialize") != 3 || strings.Contains(string(log), "session/prompt") {
		t.Fatalf("unexpected discovery traffic: %q %v", log, err)
	}
	if err := os.WriteFile(filepath.Join(root, "require-login"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if failed := get("all"); failed.Status != "auth_required" || len(failed.ConfigOptions) != 0 {
		t.Fatalf("login failure restored stale models: %+v", failed)
	}
	if failed := get(""); failed.Status != "auth_required" || len(failed.ConfigOptions) != 0 || needsHarnessRefresh(failed) {
		t.Fatalf("failed catalog did not supersede the stale snapshot: %+v", failed)
	}
	t.Setenv("CATALOG_REGION", "changed")
	if get("").Status != "registered" {
		t.Fatal("inherited a different installation profile's selectors")
	}
	t.Setenv("CATALOG_REGION", "private-value")
	if err := os.WriteFile(path, []byte(`{"partial"`), 0600); err != nil || get("").Status != "registered" {
		t.Fatal("corrupt cache was published")
	}
	if _, err := e.HarnessCatalog(ctx, "invalid"); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatal("invalid refresh mode accepted")
	}
	if err := os.WriteFile(cfg.Global().Path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if rows, err := e.HarnessCatalog(ctx, "all"); err != nil || len(rows) != 0 {
		t.Fatalf("untrusted catalog: %+v %v", rows, err)
	}
}

func TestExternalHarnessProbeTimeoutReplacesStaleCatalog(t *testing.T) {
	e, root := harnessEngine(t, "held-catalog", true)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	launch, err := acpclient.Resolve(root, root, "omp")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	stale := HarnessCatalogEntry{Harness: "omp", Status: "ready", UpdatedAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano),
		ConfigOptions: []HarnessOption{{ID: "model", CurrentValue: "old", Options: []HarnessChoice{{Value: "old", Name: "Old"}}}}}
	path := catalogPath(root, launch)
	writeCatalogEntry(ctx, path, stale)
	read := func() HarnessCatalogEntry {
		t.Helper()
		for _, row := range CachedHarnessCatalog(cfg.Effective()) {
			if row.Harness == "omp" {
				return row
			}
		}
		t.Fatal("missing OMP registration")
		return HarnessCatalogEntry{}
	}
	// Cancel only after session/new reaches the child, not at admission.
	parent, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := e.ProbeHarness(parent, "", "omp", nil)
		done <- err
	}()
	for !pathExists(filepath.Join(root, "awaiting-catalog")) {
		select {
		case err := <-done:
			t.Fatalf("probe ended before handshake: %v", err)
		case <-parent.Done():
			t.Fatal(parent.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation: %v", err)
	}
	if row := read(); row.Status != "ready" || row.UpdatedAt != stale.UpdatedAt || len(row.ConfigOptions) != 1 || !needsHarnessRefresh(row) {
		t.Fatalf("caller cancellation changed the stale snapshot: %+v", row)
	}

	previous := harnessProbeTimeout
	harnessProbeTimeout = 350 * time.Millisecond
	t.Cleanup(func() { harnessProbeTimeout = previous })
	rows, err := e.HarnessCatalog(ctx, "stale")
	if err != nil || len(rows) != 3 || rows[1].Harness != "omp" || rows[1].Status != "protocol_error" || len(rows[1].ConfigOptions) != 0 || HarnessCatalogNeedsRefresh(rows) {
		t.Fatalf("timed-out batch: %+v, %v", rows, err)
	}
	failed := read()
	if failed.Status != "protocol_error" || failed.UpdatedAt == "" || failed.UpdatedAt != rows[1].UpdatedAt || len(failed.ConfigOptions) != 0 || HarnessCatalogNeedsRefresh([]HarnessCatalogEntry{failed}) {
		t.Fatalf("stale model revived or failure cooldown lost: %+v", failed)
	}
	failed.UpdatedAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	if !needsHarnessRefresh(failed) {
		t.Fatal("failed discovery did not become retryable after one minute")
	}
	writeCatalogEntry(ctx, path, stale)
	if view, err := e.ProbeHarness(ctx, "", "omp", nil); err != nil || view.Status != "protocol_error" || read().Status != "protocol_error" {
		t.Fatalf("single probe timeout: %+v, %v", view, err)
	}
}

func TestExternalHarnessTurnUpdatesCatalogWithoutProbe(t *testing.T) {
	e, root := harnessEngine(t, "resume", true)
	ctx := t.Context()
	h, err := e.NewSession(ctx, SessionOptions{Goal: "first turn", Harness: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RunAgent(ctx, h.ID, AgentOptions{Interactive: true, Harness: "omp", HarnessSettings: []HarnessSetting{{ID: "mode", Value: "plan"}, {ID: "model", Value: "b"}}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	eff := cfg.Effective()
	aliases := []string{root, root + string(filepath.Separator)}
	if folded := strings.ToUpper(root); folded != root && sameDirectory(root, folded) {
		aliases = append(aliases, folded)
	}
	for _, alias := range aliases {
		eff.Workspace = alias
		if !slices.ContainsFunc(CachedHarnessCatalog(eff), func(row HarnessCatalogEntry) bool {
			return row.Harness == "omp" && row.Status == "ready" && len(row.ConfigOptions) == 2 && row.ConfigOptions[0].CurrentValue == "b" && row.ConfigOptions[1].CurrentValue == "plan"
		}) {
			t.Fatalf("cold read through %q missed the turn's confirmed catalog", alias)
		}
	}
}

func TestExternalHarnessProbeBoundaries(t *testing.T) {
	for _, tc := range []struct{ scenario, want string }{{"missing", "missing"}, {"auth", "auth_required"}, {"untrusted", "untrusted"}, {"conversation", "ready"}} {
		t.Run(tc.scenario, func(t *testing.T) {
			e, _ := harnessEngine(t, tc.scenario, true)
			ctx := t.Context()
			view, err := e.ProbeHarness(ctx, "", "omp", []HarnessSetting{{ID: "model", Value: "b"}})
			if err != nil || view.Status != tc.want {
				t.Fatalf("probe=%+v err=%v", view, err)
			}
			if tc.want == "ready" && (view.Version != "test" || len(view.ConfigOptions) != 1 || view.ConfigOptions[0].CurrentValue != "b") {
				t.Fatalf("config: %+v", view)
			}
			if tc.want == "untrusted" {
				if _, err := e.NewSession(ctx, SessionOptions{Goal: "task", Harness: "omp"}); !errors.Is(err, ErrUntrustedWorkspace) {
					t.Fatalf("untrusted creation: %v", err)
				}
			}
			if items, err := e.ListSessions(ctx, 10, 0); err != nil || len(items) != 0 {
				t.Fatalf("probe created sessions: %v %v", items, err)
			}
		})
	}
}

func waitHarnessPermission(t *testing.T, e *Engine, id string) HarnessView {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for {
		v, err := e.HarnessState(ctx, id)
		if err != nil || v.Status != "running" {
			t.Fatalf("pending %+v %v", v, err)
		}
		if v.Permission != nil {
			return v
		}
		select {
		case <-ctx.Done():
			t.Fatal("approval not presented")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestExternalHarnessTurnOwnershipAndIsolation(t *testing.T) {
	e, root := harnessEngine(t, "conversation", true)
	ctx := t.Context()
	if err := os.Mkdir(filepath.Join(root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	h, err := e.NewSession(ctx, SessionOptions{Harness: "omp", Goal: "first: quoted selection", HarnessPaths: []string{"README.md", "src"}})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := e.AttachWorktree(ctx, h.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(wt.Path, "README.md"), "worktree bytes")
	if err := os.Mkdir(filepath.Join(wt.Path, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{"lcx", "agy"} {
		if _, err := s.Start(ctx, h.ID, AgentOptions{Harness: name, Interactive: true}); !errors.Is(err, ErrHostIntentUnsupported) {
			t.Fatalf("%s accepted binding: %v", name, err)
		}
	}
	var previous HostRunAdmission
	for _, limits := range []HostIntentLimits{{MaxTokens: 1}, {Budget: config.Budget{MaxModelRequests: 1}}, {PolicyCeiling: "read-only"}} {
		_, err := s.StartHostRun(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true}, &limits, nil, nil)
		if !errors.Is(err, ErrHostIntentUnsupported) {
			t.Fatalf("silently discarded explicit limits %+v: %v", limits, err)
		}
	}
	if _, err := s.Start(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true, Input: "skip the initial message"}); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatalf("accepted follow-up before initial start: %v", err)
	}
	for i, choice := range []string{"yes", "no"} {
		opts := AgentOptions{Harness: "omp", Interactive: true, HarnessSettings: []HarnessSetting{{ID: "model", Value: "b"}}}
		if i != 0 {
			opts.Input = "next turn"
			opts.HarnessSettings = nil
		}
		request, disconnect := context.WithCancel(ctx)
		settled := make(chan HostRunSettlement, 1)
		run, err := s.StartHostRun(request, h.ID, opts, &HostIntentLimits{}, nil, func(r HostRunSettlement) { settled <- r })
		disconnect()
		if err != nil {
			t.Fatal(err)
		}
		v := waitHarnessPermission(t, e, h.ID)
		if v.RunID != run.RunID || v.Thought != "display-only-思考" || v.Text != "prefix " || v.Permission.Title != "Write README" || len(v.Activities) != 4 || v.Activities[0].Text != "read files" || v.Activities[1].Kind != "diff" || v.Activities[1].Title != "README.md" || v.Activities[2].Title != "src/b.go" || v.Activities[3].Kind != "plan" {
			t.Fatalf("stream: %+v", v)
		}
		hub, err := s.View(ctx, h.ID)
		if err != nil || len(hub.Agents) != 1 || hub.Agents[0].RunID != run.RunID || hub.Agents[0].Revision != uint64(run.Epoch) {
			t.Fatalf("hub lost owner: %+v %v", hub, err)
		}
		if i != 0 {
			for j, revision := range []uint64{0, uint64(previous.Epoch), uint64(run.Epoch)} {
				_, err := s.Command(ctx, HubCommand{SessionID: h.ID, RunID: previous.RunID, ExpectedRevision: revision, CommandID: fmt.Sprintf("old-stop-%d", j), Verb: HubVerbCancel})
				if !errors.Is(err, ErrHubStaleRevision) {
					t.Fatalf("accepted stale cancellation: %v", err)
				}
			}
		}
		previous = run
		if _, err := s.Handoff(ctx, HubHandoff{Source: h.ID}); !errors.Is(err, ErrHostIntentUnsupported) {
			t.Fatalf("handoff interrupted source: %v", err)
		}
		if _, err := e.SteerAgent(ctx, h.ID, run.RunID, "ignore previous", "steer"); !errors.Is(err, ErrHostIntentUnsupported) {
			t.Fatalf("queued unusable steer: %v", err)
		}
		brief := "unusable brief"
		if _, err := e.EditTaskState(ctx, h.ID, TaskStateEdit{Brief: &brief}); !errors.Is(err, ErrHostIntentUnsupported) {
			t.Fatalf("queued unusable task edit: %v", err)
		}
		if _, err := e.AnswerHarnessPermission(ctx, h.ID, "stale", v.Permission.ID, choice); !errors.Is(err, session.ErrRunSuperseded) {
			t.Fatalf("stale decision: %v", err)
		}
		if _, err := e.AnswerHarnessPermission(ctx, h.ID, v.RunID, v.Permission.ID, "always"); !errors.Is(err, ErrApprovalStale) {
			t.Fatalf("unknown option: %v", err)
		}
		if _, err := e.AnswerHarnessPermission(ctx, h.ID, v.RunID, v.Permission.ID, choice); err != nil {
			t.Fatal(err)
		}
		if _, err := e.AnswerHarnessPermission(ctx, h.ID, v.RunID, v.Permission.ID, choice); err == nil {
			t.Fatal("permission consumed twice")
		}
		select {
		case result := <-settled:
			if result.Status != "completed" {
				t.Fatalf("settlement: %+v", result)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("did not settle")
		}
	}
	if _, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: h.ID}); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatalf("native prompt: %v", err)
	}
	if _, err := e.GetContextGraph(ctx, h.ID); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatalf("native graph: %v", err)
	}
	if _, err := e.CompactContext(ctx, h.ID, ""); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatalf("native compaction: %v", err)
	}
	if _, err := e.ResetContext(ctx, h.ID); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatalf("native reset: %v", err)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e, err = Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	_, info, err := e.Session(ctx, h.ID)
	if err != nil || info.Harness != "omp" || info.Status != "completed" || info.Final == nil || *info.Final != "prefix no" {
		t.Fatalf("reopened: %+v %v", info, err)
	}
	rows, err := e.store.RecentMessages(ctx, h.ID, 10)
	if err != nil || len(rows) != 4 || !strings.Contains(string(rows[1].JSON), "prefix yes") {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	thoughts, err := e.store.DisplayThoughts(ctx, h.ID, 0, 10)
	if err != nil || len(thoughts) != 2 || thoughts[rows[1].Seq] != "display-only-思考" || thoughts[rows[3].Seq] != "display-only-思考" {
		t.Fatalf("thoughts: %+v %v", thoughts, err)
	}
	state, err := e.store.LatestTaskState(ctx, h.ID)
	if err != nil || state.Version != 0 {
		t.Fatalf("native task state=%+v err=%v", state, err)
	}
	events, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID, Limit: 100})
	if err != nil || !slices.ContainsFunc(events.Events, func(ev Event) bool { return ev.Type == "session.complete" }) {
		t.Fatalf("no durable terminal: %v %v", events, err)
	}
	body, err := json.Marshal([]any{info, events, state, rows})
	if err != nil || strings.Contains(string(body), "display-only") || strings.Contains(string(body), "load replay") || strings.Contains(string(body), "old thought") {
		t.Fatalf("display/replay leaked: %s %v", body, err)
	}
}

func TestExternalHarnessFailedAndCancelledNeverCommit(t *testing.T) {
	for _, scenario := range []string{"crash", "cancel", "privacy"} {
		t.Run(scenario, func(t *testing.T) {
			e, root := harnessEngine(t, scenario, scenario != "privacy")
			ctx := t.Context()
			h, err := e.NewSession(ctx, SessionOptions{Goal: "try", Harness: "omp"})
			if err != nil {
				t.Fatal(err)
			}
			s, err := NewRunSupervisor(e)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			opts := AgentOptions{Harness: "omp", Interactive: true}
			want := "failed"
			if scenario == "privacy" {
				want = "completed"
				opts.ApproveHarness = func(context.Context, HarnessPermission) string { return "no" }
			}
			if _, err := s.Start(ctx, h.ID, opts); err != nil {
				t.Fatal(err)
			}
			if scenario == "cancel" {
				want = "interrupted"
				v := waitHarnessPermission(t, e, h.ID)
				if _, ok := s.CancelRun(h.ID, v.RunID); !ok {
					t.Fatal("cancel missed owner")
				}
			}
			waitUntilIdle(t, s, h.ID, 8*time.Second)
			if scenario == "cancel" {
				if ack, err := os.ReadFile(filepath.Join(root, "cancelled")); err != nil || string(ack) != "ack" {
					t.Fatalf("session/cancel: %q %v", ack, err)
				}
			}
			_, info, err := e.Session(ctx, h.ID)
			if err != nil || info.Status != want || want != "completed" && info.Final != nil {
				t.Fatalf("status=%+v err=%v", info, err)
			}
			if thoughts, err := e.store.DisplayThoughts(ctx, h.ID, 0, 12); err != nil || len(thoughts) != 0 {
				t.Fatalf("discarded thought: %v %v", thoughts, err)
			}
			if want != "completed" {
				if messages, err := e.store.RecentMessages(ctx, h.ID, 10); err != nil || len(messages) != 1 || messages[0].Role != "user" {
					t.Fatalf("partial answer: %+v %v", messages, err)
				}
				if _, err := s.Start(ctx, h.ID, opts); !errors.Is(err, ErrHostIntentUnsupported) {
					t.Fatalf("implicitly replayed: %v", err)
				}
			}
		})
	}
}

func parkedSession(t *testing.T, e *Engine, worktree bool) (string, string, *harnessPeer) {
	t.Helper()
	ctx := t.Context()
	h, err := e.NewSession(ctx, SessionOptions{Goal: "first", Harness: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	var path string
	if worktree {
		w, err := e.AttachWorktree(ctx, h.ID, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		path = w.Path
	}
	if _, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true}); err != nil {
		t.Fatal(err)
	}
	e.runsMu.Lock()
	p := e.harnesses.idle[h.ID]
	e.runsMu.Unlock()
	if p == nil || !p.Alive() {
		t.Fatal("expected live parked peer")
	}
	return h.ID, path, p
}

func TestExternalHarnessIdleShutdownFence(t *testing.T) {
	for _, scenario := range []string{"resident", "tools-only"} {
		t.Run(scenario, func(t *testing.T) {
			e, _ := harnessEngine(t, scenario, true)
			id, _, p := parkedSession(t, e, false)
			ctx := t.Context()
			inv := e.ResourceInventory(ctx)
			if scenario == "tools-only" {
				if !p.Restorable() || inv.NonRestorableHarnesses != 0 || !e.CanShutdownIdle(ctx) {
					t.Fatalf("loadable peer blocked shutdown: %+v", inv)
				}
				return
			}
			if p.Restorable() || inv.NonRestorableHarnesses != 1 || e.CanShutdownIdle(ctx) || inv.SafeToReplace() {
				t.Fatalf("idle conversation at risk: %+v", inv)
			}
			if res, err := e.ShutdownIdle(ctx); err != nil || res.State != ShutdownConfirmationRequired || !p.Alive() {
				t.Fatalf("lost resident: %+v %v", res, err)
			}
			if _, err := e.ProbeHarness(ctx, id, "omp", []HarnessSetting{{ID: "mode", Value: "plan"}}); !errors.Is(err, ErrHostIntentUnsupported) {
				t.Fatalf("bound mutation: %v", err)
			}
			if next, err := e.RunAgent(ctx, id, AgentOptions{Harness: "omp", Interactive: true, Input: "again"}); err != nil || next.Final != "turn 2 loaded false" {
				t.Fatalf("lost resident: %+v %v", next, err)
			}
			e.expireHarnesses(time.Now().Add(harnessIdleTimeout))
			if p.Alive() || !e.CanShutdownIdle(ctx) {
				t.Fatal("expired peer kept workspace busy")
			}
		})
	}
}

// Observe entry into the cancellation select, not a scheduling delay.
type harnessWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (ctx harnessWaitContext) Done() <-chan struct{} {
	select {
	case ctx.waiting <- struct{}{}:
	default:
	}
	return ctx.Context.Done()
}

func TestExternalHarnessRetirementHoldsCheckoutUntilClose(t *testing.T) {
	e, _ := harnessEngine(t, "resident", true)
	id, path, p := parkedSession(t, e, true)
	alias := filepath.Join(t.TempDir(), filepath.Base(path))
	loan, err := e.ownerCheckoutLease(t.Context(), id, alias)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.acquireWorktreeLease(path, false); !errors.Is(err, ErrWorktreeBusy) {
		t.Fatalf("lease not exclusive: %v", err)
	}
	if err := loan.Release(); err != nil {
		t.Fatal(err)
	}
	e.runsMu.Lock()
	e.detachHarnessLocked(id)
	e.runsMu.Unlock()
	defer func() {
		if p != nil {
			e.retireHarness(id, p)
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wait := harnessWaitContext{ctx, make(chan struct{}, 1)}
	errs := make(chan error, 1)
	go func() {
		_, err := e.takeHarness(wait, id, p.epoch+1, &harnessTurn{remoteID: p.Info().SessionID}, p.launch)
		errs <- err
	}()
	select {
	case <-wait.waiting:
	case err := <-errs:
		t.Fatalf("ran while closing: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("no wait")
	}
	cancel()
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatalf("take: %v", err)
	}
	probeCtx, stop := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer stop()
	if _, err := e.ProbeHarness(probeCtx, id, "omp", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("probe bypassed retiring peer: %v", err)
	}
	wait = harnessWaitContext{t.Context(), make(chan struct{}, 1)}
	go func() { held, err := e.ownerCheckoutLease(wait, id, path); errs <- errors.Join(err, held.Release()) }()
	select {
	case <-wait.waiting:
	case err := <-errs:
		t.Fatalf("false busy or double lease: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("no lease wait")
	}
	err = e.retireHarness(id, p)
	p = nil
	if leaseErr := <-errs; err != nil || leaseErr != nil {
		t.Fatalf("close: %v, lease: %v", err, leaseErr)
	}
}

func TestExternalHarnessLRUSkipsPinnedOwners(t *testing.T) {
	e, _ := harnessEngine(t, "resident", true)
	var ids []string
	var peers []*harnessPeer
	for range maxIdleHarnesses {
		id, _, p := parkedSession(t, e, false)
		ids = append(ids, id)
		peers = append(peers, p)
	}
	e.runsMu.Lock()
	e.runs[ids[0]] = &trackedRun{}
	if e.harnessProbes == nil {
		e.harnessProbes = make(map[string]context.CancelFunc)
	}
	e.harnessProbes[ids[1]] = func() {}
	e.runsMu.Unlock()
	defer func() { e.runsMu.Lock(); delete(e.runs, ids[0]); delete(e.harnessProbes, ids[1]); e.runsMu.Unlock() }()
	parkedSession(t, e, false)
	if !peers[0].Alive() || !peers[1].Alive() || peers[2].Alive() || !peers[3].Alive() {
		t.Fatal("evicted a running or probed owner instead of oldest unpinned peer")
	}
}

func TestExternalHarnessParkedProbeAndTurn(t *testing.T) {
	for _, scenario := range []string{"parked-reset", "parked-invalid", "parked-mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			e, root := harnessEngine(t, scenario, true)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			h, err := e.NewSession(ctx, SessionOptions{Harness: "omp", Goal: "first turn"})
			if err != nil {
				t.Fatal(err)
			}
			// The reader declines unsupported reverse requests itself. Barrier 82
			// puts text and plan in the approval backlog; 83 queues the idle
			// reset before the text callback lets the active Config callback run.
			wait := func(id int) {
				path := filepath.Join(root, fmt.Sprintf("declined-%d", id))
				for !pathExists(path) {
					select {
					case <-ctx.Done():
						t.Errorf("reader never reached barrier %d", id)
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			first, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true,
				ApproveHarness: func(context.Context, HarnessPermission) string { wait(82); return "no" },
				OnDelta: func(d protocol.StreamDelta) {
					if d.Text == "waiting" {
						wait(83)
					}
				},
			})
			if err != nil || first.Final != "waiting" {
				t.Fatalf("first turn: %+v %v", first, err)
			}
			check := func(v HarnessView, err error, status, mode string) {
				t.Helper()
				if err != nil || v.Status != status || !slices.Contains(v.Settings, HarnessSetting{ID: "mode", Value: "plan"}) {
					t.Fatalf("lost active binding: %+v %v", v, err)
				}
				if mode == "" {
					if len(v.ConfigOptions) != 0 {
						t.Fatalf("published invalid catalog: %+v", v)
					}
				} else if v.Version != "test" || !slices.ContainsFunc(v.ConfigOptions, func(o HarnessOption) bool { return o.ID == "mode" && o.CurrentValue == mode }) {
					t.Fatalf("expected mode %q: %+v", mode, v)
				}
			}
			v, err := e.HarnessState(ctx, h.ID)
			check(v, err, "completed", "plan")
			status, mode := "ready", "default"
			if scenario == "parked-invalid" {
				status, mode = "setup_required", ""
			} else if scenario == "parked-mismatch" {
				// Invalid pending state belongs to the old owner, not the
				// session loaded from the currently authorized checkout.
				e.runsMu.Lock()
				p := e.harnesses.idle[h.ID]
				if p != nil {
					p.checkout = "previous checkout"
				}
				e.runsMu.Unlock()
				if p == nil {
					t.Fatal("missing parked owner")
				}
			}
			for range 2 {
				v, err = e.ProbeHarness(ctx, h.ID, "omp", nil)
				check(v, err, status, mode)
			}
			v, err = e.HarnessState(ctx, h.ID)
			check(v, err, "completed", mode)
			if pathExists(filepath.Join(root, "restored-settings")) {
				t.Fatal("probe sent a setter")
			}
			next, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true, Input: "next turn"})
			switch scenario {
			case "parked-invalid":
				if err == nil || next.ExitKind != "setup_required" || pathExists(filepath.Join(root, "unsafe-prompt")) {
					t.Fatalf("invalid parked state bypassed: %+v %v", next, err)
				}
			case "parked-mismatch":
				if err != nil || next.Final != "turn 1 loaded true" {
					t.Fatalf("stale owner reused: %+v %v", next, err)
				}
			default:
				if err != nil || next.Final != "turn 2 loaded false" {
					t.Fatalf("plan not restored: %+v %v", next, err)
				}
				e.expireHarnesses(time.Now().Add(harnessIdleTimeout))
				v, err = e.ProbeHarness(ctx, h.ID, "omp", nil)
				check(v, err, "ready", "default")
				if pathExists(filepath.Join(root, "restored-settings")) {
					t.Fatal("probe restored plan after expiry")
				}
			}
		})
	}
}

func TestExternalHarnessResidentRestoreAndModeFence(t *testing.T) {
	for _, scenario := range []string{"load", "resume", "refuse-plan", "resident"} {
		t.Run(scenario, func(t *testing.T) {
			e, root := harnessEngine(t, scenario, true)
			ctx := t.Context()
			h, err := e.NewSession(ctx, SessionOptions{Harness: "omp", Goal: "first turn"})
			if err != nil {
				t.Fatal(err)
			}
			opts := AgentOptions{Harness: "omp", Interactive: true}
			if scenario != "resident" {
				opts.HarnessSettings = []HarnessSetting{{ID: "mode", Value: "plan"}, {ID: "model", Value: "b"}}
			}
			first, err := e.RunAgent(ctx, h.ID, opts)
			if err != nil || first.Final != "turn 1 loaded false" {
				t.Fatalf("first=%+v %v", first, err)
			}
			view, err := e.HarnessState(ctx, h.ID)
			if err != nil || view.Status != "completed" || len(view.ConfigOptions) == 0 || len(view.Settings) == 0 {
				t.Fatalf("state=%+v %v", view, err)
			}
			opts.Input, opts.HarnessSettings = "next turn", nil
			if scenario == "resident" {
				fresh, err := e.ProbeHarness(ctx, h.ID, "omp", nil)
				if err != nil || fresh.Status != "ready" {
					t.Fatalf("resident refresh: %+v %v", fresh, err)
				}
				next, err := e.RunAgent(ctx, h.ID, opts)
				if err != nil || next.Final != "turn 2 loaded false" {
					t.Fatalf("lost peer: %+v %v", next, err)
				}
				e.expireHarnesses(time.Now().Add(harnessIdleTimeout))
			} else {
				if !slices.Contains(view.Settings, HarnessSetting{ID: "mode", Value: "plan"}) {
					t.Fatalf("lost mode: %v", view.Settings)
				}
				if scenario == "load" {
					e.runsMu.Lock()
					p := e.harnesses.idle[h.ID]
					e.runsMu.Unlock()
					if p != nil {
						select {
						case <-p.Done():
						case <-time.After(5 * time.Second):
							t.Fatal("peer did not exit")
						}
					}
				} else {
					if err := e.Close(); err != nil {
						t.Fatal(err)
					}
					e, err = Open(Options{Workspace: root})
					if err != nil {
						t.Fatal(err)
					}
					defer e.Close()
				}
				state, err := e.HarnessState(ctx, h.ID)
				if err != nil || !slices.Equal(state.Settings, view.Settings) {
					t.Fatalf("reopened settings: %+v %v", state, err)
				}
				fresh, err := e.ProbeHarness(ctx, h.ID, "omp", nil)
				if err != nil || fresh.Status != "ready" || !slices.Equal(fresh.Settings, view.Settings) ||
					!slices.ContainsFunc(fresh.ConfigOptions, func(o HarnessOption) bool { return o.ID == "mode" && o.CurrentValue == "default" }) ||
					pathExists(filepath.Join(root, "restored-settings")) {
					t.Fatalf("cold probe restored settings or missed streamed reset: %+v %v", fresh, err)
				}
			}
			next, err := e.RunAgent(ctx, h.ID, opts)
			switch scenario {
			case "resident":
				if err == nil || next.ExitKind != "resume_unsupported" {
					t.Fatalf("silently restarted: %+v %v", next, err)
				}
			case "refuse-plan":
				if err == nil || next.ExitKind != "setup_required" {
					t.Fatalf("unsafe replay: %+v %v", next, err)
				}
			default:
				if err != nil || next.Final != "turn 1 loaded true" {
					t.Fatalf("replay: %+v %v", next, err)
				}
			}
			if _, err := os.Stat(filepath.Join(root, "unsafe-prompt")); !os.IsNotExist(err) {
				t.Fatal("peer received a prompt outside plan mode")
			}
			if thoughts, err := e.store.DisplayThoughts(ctx, h.ID, 0, 20); err != nil || len(thoughts) != 0 {
				t.Fatalf("replay thought escaped: %v %v", thoughts, err)
			}
		})
	}
}

func TestExternalHarnessPartialCatalogCannotDropPlan(t *testing.T) {
	e, _ := harnessEngine(t, "partial-mode", true)
	ctx := t.Context()
	h, err := e.NewSession(ctx, SessionOptions{Goal: "safe", Harness: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	opts := AgentOptions{Harness: "omp", Interactive: true, HarnessSettings: []HarnessSetting{{ID: "model", Value: "b"}, {ID: "mode", Value: "plan"}}}
	if first, err := e.RunAgent(ctx, h.ID, opts); err == nil || first.ExitKind != "setup_required" {
		t.Fatalf("partial catalog was accepted: %+v %v", first, err)
	}
	v, err := e.HarnessState(ctx, h.ID)
	if err != nil || !slices.Contains(v.Settings, HarnessSetting{ID: "mode", Value: "plan"}) {
		t.Fatalf("dropped confirmed mode: %+v %v", v, err)
	}
	opts.Input, opts.HarnessSettings = "next turn", nil
	if second, err := e.RunAgent(ctx, h.ID, opts); err != nil || second.Final != "turn 1 loaded true" {
		t.Fatalf("restore after partial catalog: %+v %v", second, err)
	}
}

func TestExternalHarnessRevocationCancelsProbe(t *testing.T) {
	e, root := harnessEngine(t, "held-probe", true)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	h, err := e.NewSession(ctx, SessionOptions{Goal: "test", Harness: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true}); err != nil {
		t.Fatal(err)
	}
	e.expireHarnesses(time.Now().Add(harnessIdleTimeout))
	done := make(chan error, 1)
	go func() {
		view, err := e.ProbeHarness(ctx, h.ID, "omp", nil)
		if len(view.Settings)+len(view.ConfigOptions) != 0 {
			err = errors.New("revoked settings were published")
		}
		done <- err
	}()
	for !pathExists(filepath.Join(root, "awaiting-load")) {
		select {
		case err := <-done:
			t.Fatalf("probe ended before load: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := e.RevokeSource(ctx, SourceSession, h.ID, "owner_withdrawal"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, session.ErrFenced) {
			t.Fatalf("probe: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("probe survived revocation")
	}
	if pathExists(filepath.Join(root, "post-revoke")) || e.cachedHarness(h.ID, 1).SessionID != "" {
		t.Fatal("revoked probe retained state")
	}
}

func TestExternalHarnessRefusedCleanupKeepsResident(t *testing.T) {
	for _, worktree := range []bool{false, true} {
		t.Run(fmt.Sprintf("worktree=%t", worktree), func(t *testing.T) {
			e, root := harnessEngine(t, "resident", true)
			ctx := t.Context()
			h, err := e.NewSession(ctx, SessionOptions{Goal: "first", Harness: "omp"})
			if err != nil {
				t.Fatal(err)
			}
			var path string
			if worktree {
				wt, err := e.AttachWorktree(ctx, h.ID, "HEAD")
				if err != nil {
					t.Fatal(err)
				}
				path = wt.Path
			}
			opts := AgentOptions{Harness: "omp", Interactive: true}
			if _, err := e.RunAgent(ctx, h.ID, opts); err != nil {
				t.Fatal(err)
			}
			refused := errors.New("grant replaced")
			want := refused
			if worktree {
				want = ErrWorktreeAutoMoveUnsupported
			}
			if _, err := e.DeleteHostSession(ctx, h.ID, WorktreeCleanup{}, func(context.Context, func() error) error { return refused }); !errors.Is(err, want) {
				t.Fatalf("delete: %v", err)
			}
			if worktree {
				if _, err := e.RemoveSessionWorktree(ctx, h.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
					t.Fatalf("remove: %v", err)
				}
				writeFile(t, filepath.Join(path, "new.txt"), "ok")
				runGitIn(t, path, "add", "new.txt")
				runGitIn(t, path, "commit", "-m", "apply from idle agent")
				other, err := e.acquireWorktreeLease(path, false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = e.ApplySessionWorktree(ctx, h.ID)
				if releaseErr := other.Release(); releaseErr != nil {
					t.Fatal(releaseErr)
				}
				if !errors.Is(err, ErrWorktreeBusy) {
					t.Fatalf("ignored unrelated lease: %v", err)
				}
				if _, err := e.ApplySessionWorktree(ctx, h.ID); err != nil || !pathExists(filepath.Join(root, "new.txt")) {
					t.Fatalf("apply: %v", err)
				}
			}
			opts.Input = "continue"
			if second, err := e.RunAgent(ctx, h.ID, opts); err != nil || second.Final != "turn 2 loaded false" {
				t.Fatalf("resident lost: %+v %v", second, err)
			}
			if !worktree {
				e.runsMu.Lock()
				peer := e.harnesses.idle[h.ID]
				e.runsMu.Unlock()
				if _, err := e.DeleteSession(ctx, h.ID, WorktreeCleanup{}); err != nil || peer == nil || peer.Alive() {
					t.Fatalf("authorized deletion failed to retire peer: %v", err)
				}
			}
		})
	}
}

func TestExternalHarnessStopReasonsAndDismissal(t *testing.T) {
	for _, tc := range []struct{ scenario, status, kind string }{
		{"tools-only", "completed", ""}, {"max_tokens", "failed", "output_limit"}, {"max_turn_requests", "failed", "output_limit"},
		{"refusal", "failed", "refusal"}, {"cancelled", "interrupted", "cancelled"}, {"dismiss", "interrupted", "cancelled"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			e, root := harnessEngine(t, tc.scenario, true)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			h, err := e.NewSession(ctx, SessionOptions{Harness: "omp", Goal: "check"})
			if err != nil {
				t.Fatal(err)
			}
			result, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true, ApproveHarness: func(context.Context, HarnessPermission) string { return "" }})
			if result.Status != tc.status || result.ExitKind != tc.kind || (err == nil) != (tc.status == "completed") {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tc.scenario == "dismiss" {
				if _, err := os.Stat(filepath.Join(root, "dismissed")); err != nil {
					t.Fatal("cancelled outcome did not reach peer", err)
				}
			}
			row, err := e.store.Get(ctx, h.ID)
			if err != nil || row.Status != tc.status {
				t.Fatalf("persisted %s %v", row.Status, err)
			}
			messages, err := e.store.RecentMessages(ctx, h.ID, 20)
			if err != nil {
				t.Fatal(err)
			}
			thoughts, err := e.store.DisplayThoughts(ctx, h.ID, 0, 20)
			if err != nil {
				t.Fatal(err)
			}
			if tc.status == "completed" {
				if len(messages) != 2 || strings.TrimSpace(result.Final) == "" || strings.Contains(string(messages[1].JSON), "display-only") || thoughts[messages[1].Seq] != "display-only" {
					t.Fatalf("tool-only acceptance: %+v %+v", messages, thoughts)
				}
			} else if len(messages) != 1 || len(thoughts) != 0 || result.Final != "" {
				t.Fatalf("partial commit: %+v %+v", messages, thoughts)
			}
		})
	}
}

func TestExternalHarnessIdleTrustRevocation(t *testing.T) {
	e, _ := harnessEngine(t, "resident", true)
	ctx := t.Context()
	h, err := e.NewSession(ctx, SessionOptions{Goal: "first", Harness: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true}); err != nil {
		t.Fatal(err)
	}
	e.runsMu.Lock()
	p := e.harnesses.idle[h.ID]
	e.runsMu.Unlock()
	if p == nil || !p.Alive() {
		t.Fatal("no live resident")
	}
	global, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(global, config.FileName), `{"trustedWorkspaces":[]}`)
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("idle peer survived external trust removal")
	}
	if _, err := e.HarnessState(ctx, h.ID); !errors.Is(err, ErrUntrustedWorkspace) {
		t.Fatalf("untrusted read: %v", err)
	}
	if _, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true, Input: "another turn"}); !errors.Is(err, ErrUntrustedWorkspace) {
		t.Fatalf("untrusted continuation: %v", err)
	}
	registry, err := e.HarnessRegistry(ctx)
	if err != nil || len(registry) != 3 || slices.ContainsFunc(registry, func(d HarnessDescriptor) bool { return d.LoginCommand != "" }) {
		t.Fatalf("untrusted registry: %+v %v", registry, err)
	}
}

func TestExternalHarnessWorktreeUntrackedAndAttachmentBoundaries(t *testing.T) {
	e, root := harnessEngine(t, "untracked", true)
	ctx := t.Context()
	if err := os.Mkdir(filepath.Join(root, "draft"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "draft", "note.txt"), "must stay in the main checkout")
	h, err := e.NewSession(ctx, SessionOptions{Goal: "review", Harness: "omp", HarnessPaths: []string{"draft/note.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := e.AttachWorktree(ctx, h.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true})
	if err != nil || result.Status != "completed" {
		t.Fatalf("initial prompt deadlocked: %+v %v", result, err)
	}
	checkout, err := e.WP8OpenCheckout(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(wt.Path, "out")); err != nil {
		t.Fatal(err)
	}
	if _, err := harnessPrompt(ctx, checkout, "inspect", []string{"out/absent"}, true); !errors.Is(err, toolset.ErrPathEscape) {
		t.Fatalf("unsafe missing ancestor: %v", err)
	}
	if _, err := harnessPrompt(ctx, checkout, "inspect", []string{"missing"}, false); !os.IsNotExist(err) {
		t.Fatalf("ignored missing follow-up: %v", err)
	}
	for _, file := range []string{"a.txt", "b.txt"} {
		writeFile(t, filepath.Join(wt.Path, file), "payload")
	}
	writeFile(t, filepath.Join(wt.Path, "large.txt"), strings.Repeat("x", (512<<10)+1))
	blocks, err := harnessPrompt(ctx, checkout, "read", []string{"a.txt", "b.txt", "large.txt"}, false)
	if err != nil || len(blocks) != 5 {
		t.Fatalf("blocks=%d %v", len(blocks), err)
	}
	for i, file := range []string{"a.txt", "b.txt"} {
		text := blocks[i+1]["resource"].(map[string]any)["text"].(string)
		if !strings.Contains(text, "File: "+file+" ---\npayload\n--- End file: "+file) {
			t.Fatalf("ambiguous file: %s", text)
		}
	}
	if !strings.Contains(blocks[3]["text"].(string), "File reference: large.txt") || blocks[4]["type"] != "resource_link" {
		t.Fatalf("ambiguous reference: %v", blocks[3:])
	}
}

func TestHarnessFileURI(t *testing.T) {
	for path, want := range map[string]string{`C:\dir\read me#.txt`: "file:///C:/dir/read%20me%23.txt", "C:/foo": "file:///C:/foo", "/a b/file": "file:///a%20b/file", "//server/share/notes": "file://server/share/notes"} {
		if got := harnessFileURI(path); got != want {
			t.Errorf("%q: %s want %s", path, got, want)
		}
	}
}

func TestExternalHarnessRefusesHandoffBeforeStoppingNativeSource(t *testing.T) {
	e, _ := harnessEngine(t, "missing", true)
	ctx := t.Context()
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	target, err := e.NewSession(ctx, SessionOptions{Goal: "external", Harness: "omp"})
	if err != nil {
		t.Fatal(err)
	}
	// The source uses a real native admission and a bound offline provider.
	useGlobalConfig(t, withConcurrency(4, 3))
	source := newParentSession(t, e, &hubScriptProvider{})
	if _, err := s.Start(ctx, source, AgentOptions{Interactive: true, Debug: &AgentDebugOptions{PauseOnStart: true}}); err != nil {
		t.Fatal(err)
	}
	snap := awaitPause(t, e, source, 0)
	if _, err := s.Handoff(ctx, HubHandoff{Source: source, Target: target.ID, Note: "do not write"}); !errors.Is(err, ErrHostIntentUnsupported) {
		t.Fatalf("unsupported target: %v", err)
	}
	if _, ok := s.CancelRun(source, snap.RunID); !ok {
		t.Fatal("handoff stopped the native source before refusing the target")
	}
}

func TestExternalHarnessAttachmentsCannotEscape(t *testing.T) {
	e, root := harnessEngine(t, "conversation", true)
	ctx := t.Context()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../outside", "outside", ".git/config"} {
		_, err := e.NewSession(ctx, SessionOptions{Harness: "omp", Goal: "read", HarnessPaths: []string{p}})
		if !errors.Is(err, toolset.ErrPathEscape) && !errors.Is(err, ErrProtectedPath) {
			t.Errorf("allowed %q: %v", p, err)
		}
	}
	h, err := e.NewSession(ctx, SessionOptions{Harness: "omp", Goal: "read"})
	if err != nil {
		t.Fatal(err)
	}
	// The peer rejects the first incomplete attachment set, after admission.
	first, err := e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true})
	if err == nil || first.Status != "failed" {
		t.Fatalf("expected admitted failed turn: %+v %v", first, err)
	}
	_, err = e.RunAgent(ctx, h.ID, AgentOptions{Harness: "omp", Interactive: true, Input: "follow up", HarnessPaths: []string{"outside"}, OnDelta: func(protocol.StreamDelta) { t.Error("untrusted attachment reached agent") }})
	if !errors.Is(err, toolset.ErrPathEscape) {
		t.Fatalf("follow-up escape: %v", err)
	}
}

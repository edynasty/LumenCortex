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
	model := "a"
	update := func(body string) {
		fmt.Printf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s}}`+"\n", remote, body)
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
		switch frame.Method {
		case "initialize":
			if os.Getenv("LCX_API_KEY") != "" {
				return 10
			}
			out["result"] = json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"omp","version":"test"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"embeddedContext":true}}}`)
		case "session/new", "session/load":
			if !sameDirectory(cwd, p.CWD) {
				return 11
			}
			if scenario == "auth" {
				out["error"] = map[string]any{"code": -32000, "message": "private test diagnostics"}
				break
			}
			loaded = frame.Method == "session/load"
			if loaded {
				if p.SessionID != remote {
					return 12
				}
				update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"load replay"}}`)
				update(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"old thought"}}`)
			}
			out["result"] = map[string]any{"sessionId": remote, "configOptions": json.RawMessage(fmt.Sprintf(catalog, model))}
		case "session/set_config_option":
			if p.ConfigID != "model" || p.SessionID != remote || p.Value != "b" {
				return 13
			}
			model = p.Value
			out["result"] = map[string]any{"configOptions": json.RawMessage(fmt.Sprintf(catalog, model))}
		case "session/prompt":
			if p.SessionID != remote || len(p.Prompt) == 0 || p.Prompt[0].Type != "text" {
				return 14
			}
			if scenario == "conversation" {
				if loaded {
					if len(p.Prompt) != 1 || p.Prompt[0].Text != "next turn" {
						return 15
					}
				} else {
					if len(p.Prompt) != 3 || p.Prompt[0].Text != "first: quoted selection" || model != "b" || p.Prompt[1].Resource.Text != "worktree bytes" || p.Prompt[2].Type != "resource_link" || p.Prompt[2].Name != "src" {
						return 16
					}
				}
			}
			promptID = frame.ID
			update(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"display-only-思考"}}`)
			update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"prefix "}}`)
			if scenario == "crash" {
				return 17
			}
			update(`{"sessionUpdate":"tool_call","toolCallId":"op-1","title":"Edit README","status":"in_progress"}`)
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"op-1","content":[{"type":"content","content":{"type":"text","text":"read files"}},{"type":"diff","path":"README.md","oldText":"a","newText":"b"},{"type":"diff","path":"src/b.go","oldText":"c","newText":"d"}]}`)
			update(`{"sessionUpdate":"plan","entries":[{"content":"Review","status":"pending"}]}`)
			fmt.Printf(`{"jsonrpc":"2.0","id":81,"method":"session/request_permission","params":{"sessionId":%q,"toolCall":{"title":"Write README"},"options":[{"optionId":"yes","kind":"allow_once","name":"Allow"},{"optionId":"no","kind":"reject_once","name":"Reject"}]}}`+"\n", remote)
			continue
		case "session/cancel":
			if p.SessionID != remote {
				return 18
			}
			if err := os.WriteFile("cancelled", []byte("ack"), 0600); err != nil {
				return 19
			}
			return 0
		case "":
			choice := frame.Result.Outcome.OptionID
			if frame.ID != 81 || frame.Result.Outcome.Outcome != "selected" || (choice != "yes" && choice != "no") {
				return 20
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
	global, err := json.Marshal(map[string]any{
		"trustedWorkspaces": trust, "reasoning": map[string]bool{"persist": persist},
		"harnesses": map[string]any{"omp": map[string]any{"path": bin, "args": []string{"--lcx-test-acp", scenario}}},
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
	if err != nil || info.Harness != "omp" || info.Status != "completed" || info.Final == nil || *info.Final != "prefix loaded no" {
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

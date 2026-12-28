package acpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeLaunch(t *testing.T, scenario string) Launch {
	t.Helper()
	return launchIn(t, t.TempDir(), scenario)
}

func launchIn(t *testing.T, dir, scenario string) Launch {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Launch{
		Harness: "omp", Path: path, Dir: dir, Args: []string{"-test.run=^TestACPProcess$"},
		Env: []string{"LCX_ACP_PEER=" + scenario, "GORACE=atexit_sleep_ms=0"},
	}
}

var question = []map[string]any{{"type": "text", "text": "question"}}

const models = `{"type":"select","id":"model","name":"Model","currentValue":"a","options":[{"group":"g","name":"Group","options":[{"value":"a","name":"A"},{"value":"b","name":"B"}]}]}`
const effort = `{"type":"select","id":"thinking","name":"Effort","category":"thought_level","currentValue":"low","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}`
const permissionRequest = `{"jsonrpc":"2.0","id":9007199254740993,"method":"session/request_permission","params":{"sessionId":"bound","toolCall":{"title":"Write","rawInput":{"secret":"private"},"locations":[{"path":"notes.txt"}]},"options":[{"optionId":"yes","name":"Allow once","kind":"allow_once"},{"optionId":"forever","name":"Always","kind":"allow_always"},{"optionId":"no","name":"Deny","kind":"reject_once"}]}}`

// TestACPProcess runs in a separate OS process. Its stdout is strictly ACP.
// Unexpected client messages terminate the conversation without an end_turn.
func TestACPProcess(t *testing.T) {
	scenario := os.Getenv("LCX_ACP_PEER")
	if scenario == "" {
		return
	}
	defer os.Exit(0)
	fmt.Fprintln(os.Stderr, "private diagnostics")
	dec := json.NewDecoder(os.Stdin)
	var msg struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ProtocolVersion    int
			ClientCapabilities map[string]any
			Cwd, SessionID     string
			ConfigID, Value    string
			MCPServers, Prompt []map[string]any
		}
		Error  struct{ Code int }
		Result struct {
			Outcome struct{ Outcome, OptionID string }
		}
	}
	require := func(ok bool) {
		if !ok {
			os.Exit(2)
		}
	}
	next := func(method string) {
		msg.Method, msg.ID, msg.Result.Outcome.OptionID = "", nil, ""
		require(dec.Decode(&msg) == nil && msg.Method == method)
	}
	reply := func(body string) {
		fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n", msg.ID, body)
	}
	update := func(id, body string) {
		fmt.Printf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s}}`+"\n", id, body)
	}
	next("initialize")
	require(msg.Params.ProtocolVersion == 1 && len(msg.Params.ClientCapabilities) == 0)
	switch scenario {
	case "timeout":
		time.Sleep(20 * time.Second)
		return
	case "wrong-id":
		fmt.Println(`{"jsonrpc":"2.0","id":999,"result":{"protocolVersion":1}}`)
		return
	case "oversize":
		fmt.Println(strings.Repeat(" ", maxFrame) + `{}`)
		return
	case "bad-version":
		reply(`{"protocolVersion":2}`)
		return
	}
	reply(`{"protocolVersion":1,"agentInfo":{"name":"generic","version":"2.5"},"authMethods":[{"id":"login"}],"agentCapabilities":{"loadSession":true,"mcpCapabilities":{"http":true},"promptCapabilities":{"embeddedContext":true}}}`)
	if scenario == "load" || scenario == "lost" {
		next("session/load")
		require(msg.Params.SessionID == "bound")
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old"}}`)
		update("bound", `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"old"}}`)
		if scenario == "lost" {
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32001,"message":"private"}}`+"\n", msg.ID)
			return
		}
		reply(`{}`)
	} else {
		next("session/new")
		require(msg.Params.MCPServers != nil && filepath.IsAbs(msg.Params.Cwd))
		switch scenario {
		case "auth":
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"private","data":{"token":"private"}}}`+"\n", msg.ID)
			return
		case "setup":
			reply(`{"sessionId":"bound","configOptions":[` + effort + `,{"type":"select","id":"mode","currentValue":"normal","options":[{"value":"normal"}]}]}`)
			return
		case "configure":
			require(len(msg.Params.MCPServers) == 1 && msg.Params.MCPServers[0]["type"] == "http")
			reply(`{"sessionId":"bound","configOptions":[` + models + `]}`)
			next("session/set_config_option")
			require(msg.Params.SessionID == "bound" && msg.Params.ConfigID == "model" && msg.Params.Value == "b")
			changed := strings.Replace(models, `"currentValue":"a"`, `"currentValue":"b"`, 1)
			reply(`{"configOptions":[` + changed + `,` + effort + `]}`)
			next("session/set_config_option")
			require(msg.Params.ConfigID == "thinking" && msg.Params.Value == "high")
			reply(`{"configOptions":[` + changed + `,` + strings.Replace(effort, `"currentValue":"low"`, `"currentValue":"high"`, 1) + `]}`)
		default:
			reply(`{"sessionId":"bound"}`)
		}
	}
	if scenario == "probe" || scenario == "bind-error" || scenario == "bad-setting" {
		if dec.Decode(&msg) != io.EOF {
			_ = os.WriteFile("unexpected", []byte(msg.Method), 0600)
		}
		return
	}
	if scenario == "blocked-write" {
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		_ = os.WriteFile("writing", b[:], 0600)
		time.Sleep(20 * time.Second)
		return
	}
	next("session/prompt")
	require(msg.Params.SessionID == "bound" && msg.Params.Prompt[0]["text"] == "question")
	promptID := string(msg.ID)
	if scenario == "configure" {
		require(len(msg.Params.Prompt) == 3 && msg.Params.Prompt[1]["type"] == "resource" && msg.Params.Prompt[2]["type"] == "resource_link")
	}
	if scenario == "tree" || scenario == "tree-crash" {
		child := exec.Command("/bin/sleep", "20")
		child.Stdout, child.Stdin = os.Stdout, os.Stdin
		require(child.Start() == nil)
		require(os.WriteFile("pids", fmt.Appendf(nil, "%d %d", os.Getpid(), child.Process.Pid), 0600) == nil)
		if scenario == "tree-crash" {
			return
		}
	}
	update("foreign", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"foreign"}}`)
	update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fresh","_meta":{"signature":"private"}}}`)
	switch scenario {
	case "tree", "cancel", "approval-cancel", "approval-eof":
		if strings.HasPrefix(scenario, "approval-") {
			fmt.Println(permissionRequest)
			if scenario == "approval-eof" {
				return
			}
		}
		next("session/cancel")
		require(msg.ID == nil && msg.Params.SessionID == "bound")
		_ = os.WriteFile("cancelled", []byte("yes"), 0600)
		time.Sleep(20 * time.Second)
		return
	case "incomplete":
		reply(`{"stopReason":"max_tokens"}`)
		return
	case "truncated":
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`, promptID)
		return
	case "malformed":
		fmt.Println(`not json`)
	case "eof":
		return
	case "load":
		update("bound", `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"visible"}}`)
		update("bound", `{"sessionUpdate":"config_option_update","configOptions":[`+models+`]}`)
		update("bound", `{"sessionUpdate":"plan","entries":[{"status":"pending","content":"review"}]}`)
		update("bound", `{"sessionUpdate":"tool_call","toolCallId":"tool","status":"pending","title":"Edit","rawInput":{"secret":"private"}}`)
		update("bound", `{"sessionUpdate":"tool_call_update","toolCallId":"tool","status":"completed","rawOutput":"private","content":[{"type":"content","content":{"type":"text","text":"edited"}},{"type":"diff","path":"notes.txt","oldText":"from","newText":"to"}]}`)
		for _, method := range []string{"fs/read_text_file", "terminal/create"} {
			fmt.Printf(`{"jsonrpc":"2.0","id":"server","method":%q,"params":{}}`+"\n", method)
			next("")
			require(string(msg.ID) == `"server"` && msg.Error.Code == -32601)
		}
		for _, want := range []string{"yes", "no", ""} {
			fmt.Println(permissionRequest)
			next("")
			require(string(msg.ID) == "9007199254740993" && msg.Result.Outcome.OptionID == want)
			require(msg.Result.Outcome.Outcome == map[bool]string{true: "cancelled", false: "selected"}[want == ""])
		}
	}
	fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", promptID)
}

func TestRunLoadIsolatesReplayAndLimitsDelegation(t *testing.T) {
	var text, thought string
	var activity []Activity
	var catalog []Option
	var ids []string
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	info, err := Run(ctx, fakeLaunch(t, "load"), "bound", nil, question, Callbacks{
		Text: func(v string) { text += v }, Thought: func(v string) { thought += v },
		Activity: func(v Activity) { activity = append(activity, v) }, Config: func(v []Option) { catalog = v },
		Permission: func(ctx context.Context, p Permission) string {
			if p.ID == "" || p.Title != "Write\nnotes.txt" || len(p.Options) != 2 || p.Options[0].Kind != "allow_once" || p.Options[1].Kind != "reject_once" {
				t.Fatalf("permission projection: %+v", p)
			}
			ids = append(ids, p.ID)
			return []string{"yes", "no", "forever"}[len(ids)-1]
		},
	})
	if err != nil || info.SessionID != "bound" || info.Version != "2.5" || text != "fresh" || thought != "visible" {
		t.Fatalf("info=%+v text=%q thought=%q err=%v", info, text, thought, err)
	}
	if len(ids) != 3 || ids[0] == ids[1] || ids[1] == ids[2] || len(catalog) != 1 || catalog[0].Options[1].Value != "b" {
		t.Fatalf("permissions=%v config=%+v", ids, catalog)
	}
	if len(activity) != 4 || activity[0].Text != "[pending] review" || activity[1].Title != "Edit" || activity[2].Text != "edited" ||
		activity[3].Kind != "diff" || activity[3].Text != "- from\n+ to" || strings.Contains(fmt.Sprint(activity), "private") {
		t.Fatalf("activity: %+v", activity)
	}
}

func TestRunConfiguresFromReplacementCatalog(t *testing.T) {
	launch := fakeLaunch(t, "configure")
	launch.MCPServers = []map[string]any{{"type": "http", "name": "trusted", "url": "https://example.invalid"}}
	settings := []Setting{{"model", "b"}, {"thinking", "high"}}
	prompt := []map[string]any{question[0], {"type": "resource", "resource": map[string]string{"uri": "file:///notes", "text": "notes"}}, {"type": "resource_link", "uri": "file:///src", "name": "src"}}
	ready := false
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := Run(ctx, launch, "", settings, prompt, Callbacks{
		Ready: func(i Info) error {
			ready = len(i.ConfigOptions) == 2 && i.ConfigOptions[0].CurrentValue == "b" && i.ConfigOptions[1].CurrentValue == "high"
			return nil
		},
		Text: func(string) {
			if !ready {
				t.Fatal("output before configuration and binding")
			}
		},
	})
	if err != nil || !ready {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
}

func TestRunRefusesUnnegotiatedOrIncompleteTurns(t *testing.T) {
	bindErr := errors.New("lost fence")
	for _, tc := range []struct {
		scenario string
		want     error
	}{
		{"probe", nil}, {"auth", ErrAuth}, {"setup", ErrSetup}, {"missing", ErrMissing}, {"lost", ErrProtocol},
		{"sse", ErrSetup}, {"bind-error", bindErr}, {"bad-setting", ErrSetup}, {"wrong-id", ErrProtocol},
		{"bad-version", ErrProtocol}, {"oversize", ErrProtocol}, {"incomplete", ErrProtocol}, {"malformed", ErrProtocol},
		{"eof", ErrProtocol}, {"truncated", ErrProtocol}, {"approval-eof", ErrProtocol},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			launch := fakeLaunch(t, tc.scenario)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var settings []Setting
			var cb Callbacks
			remote, prompt := "", question
			switch tc.scenario {
			case "probe":
				prompt = nil
			case "lost":
				remote = "bound"
			case "sse":
				launch.MCPServers = []map[string]any{{"type": "sse"}}
			case "missing":
				launch.Path = filepath.Join(launch.Dir, "missing")
			case "bad-setting":
				settings = []Setting{{"model", "absent"}}
			case "bind-error":
				cb.Ready = func(Info) error { return bindErr }
			case "approval-eof":
				cb.Permission = func(ctx context.Context, _ Permission) string { <-ctx.Done(); return "yes" }
			}
			_, err := Run(ctx, launch, remote, settings, prompt, cb)
			if err != tc.want {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if b, err := os.ReadFile(filepath.Join(launch.Dir, "unexpected")); !os.IsNotExist(err) {
				t.Fatalf("unexpected method %s", b)
			}
		})
	}
}

func TestRunInterruptsBlockedIOAndApproval(t *testing.T) {
	for _, scenario := range []string{"cancel", "approval-cancel", "blocked-write", "timeout"} {
		t.Run(scenario, func(t *testing.T) {
			launch := fakeLaunch(t, scenario)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cb := Callbacks{}
			prompt := question
			want := context.Canceled
			switch scenario {
			case "timeout":
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 300*time.Millisecond)
				defer stop()
				want = context.DeadlineExceeded
			case "cancel":
				cb.Text = func(string) { cancel() }
			case "approval-cancel":
				cb.Permission = func(ctx context.Context, _ Permission) string { cancel(); <-ctx.Done(); return "yes" }
			case "blocked-write":
				prompt = []map[string]any{{"type": "text", "text": strings.Repeat("x", maxFrame/2)}}
				go func() {
					for ctx.Err() == nil {
						if _, err := os.Stat(filepath.Join(launch.Dir, "writing")); err == nil {
							cancel()
							return
						}
						time.Sleep(10 * time.Millisecond)
					}
				}()
			}
			started := time.Now()
			_, err := Run(ctx, launch, "", nil, prompt, cb)
			if err != want || time.Since(started) > 4*time.Second {
				t.Fatalf("returned after %v: %v, want %v", time.Since(started), err, want)
			}
			if scenario == "cancel" || scenario == "approval-cancel" {
				if _, err := os.Stat(filepath.Join(launch.Dir, "cancelled")); err != nil {
					t.Fatalf("peer did not receive session/cancel: %v", err)
				}
			}
		})
	}
}

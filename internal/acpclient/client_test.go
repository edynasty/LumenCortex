package acpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
const modes = `{"type":"select","id":"mode","currentValue":"edit","options":[{"value":"edit"},{"value":"plan"},{"value":"default"}]}`
const permissionRequest = `{"jsonrpc":"2.0","id":9007199254740993,"method":"session/request_permission","params":{"sessionId":"bound","toolCall":{"title":"Write","rawInput":{"secret":"private"},"locations":[{"path":"notes.txt"}]},"options":[{"optionId":"yes","name":"Allow once","kind":"allow_once"},{"optionId":"forever","name":"Always\nallow","kind":"allow_always"},{"optionId":"no","name":"Deny","kind":"reject_once"},{"optionId":"never","name":"Always deny","kind":"reject_always"}]}}`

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
			ProtocolVersion                     int
			ClientCapabilities                  map[string]any
			Cwd, SessionID                      string
			ConfigID, ModeID, ModelID, MethodID string
			Value                               any
			MCPServers, Prompt                  []map[string]any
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
	if scenario == "idle" {
		next("session/prompt")
		reply(`{"stopReason":"end_turn"}`)
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"late"}}`)
		fmt.Println(permissionRequest)
		next("")
		require(msg.Result.Outcome.Outcome == "cancelled")
		require(os.WriteFile("idle", nil, 0600) == nil)
		next("session/prompt")
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"second"}}`)
		reply(`{"stopReason":"end_turn"}`)
		return
	}
	next("initialize")
	require(msg.Params.ProtocolVersion == 1 && len(msg.Params.ClientCapabilities) == 0)
	switch scenario {
	case "dispatch", "dispatch-lost", "dispatch-rejected", "dispatch-exit", "dispatch-drift", "dispatch-forced", "dispatch-legacy":
		reply(`{"protocolVersion":1,"agentInfo":{"name":"omp"},"agentCapabilities":{"loadSession":true}}`)
		next("session/new")
		require(msg.Params.SessionID == "" && msg.Params.MCPServers != nil && len(msg.Params.MCPServers) == 0)
		if scenario == "dispatch-legacy" {
			reply(`{"sessionId":"bound","modes":{"currentModeId":"edit","availableModes":[{"id":"edit"}]},"models":{"currentModelId":"a","availableModels":[{"modelId":"a"},{"modelId":"b"}]}}`)
			next("session/set_model")
			reply(`{}`)
		} else {
			reply(`{"sessionId":"bound","configOptions":[` + models + `,` + modes + `]}`)
		}
		if dec.Decode(&msg) == io.EOF {
			return
		}
		require(msg.Method == "session/prompt" && msg.Params.SessionID == "bound" && len(msg.Params.Prompt) == 1 && msg.Params.Prompt[0]["text"] == "question")
		require(os.WriteFile("delivered", []byte("1"), 0600) == nil)
		if scenario == "dispatch-lost" {
			return
		}
		if scenario == "dispatch-drift" {
			update("bound", `{"sessionUpdate":"current_mode_update","currentModeId":"plan"}`)
		}
		if scenario == "dispatch-rejected" {
			fmt.Println(permissionRequest)
			if dec.Decode(&msg) == nil && msg.Result.Outcome.OptionID != "" {
				_ = os.WriteFile("selected", nil, 0600)
			}
			return
		}
		update("bound", `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"private"}}`)
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done"}}`)
		reply(`{"stopReason":"end_turn"}`)
		if scenario == "dispatch-exit" {
			os.Exit(17)
		}
		if scenario == "dispatch-forced" {
			time.Sleep(20 * time.Second)
		}
		if dec.Decode(&msg) == nil && msg.Method == "session/prompt" {
			_ = os.WriteFile("duplicate", nil, 0600)
		}
		return
	case "stream-new", "stream-load", "stream-resume":
		method := strings.TrimPrefix(scenario, "stream-")
		caps := `{}`
		switch method {
		case "load":
			caps = `{"loadSession":true}`
		case "resume":
			caps = `{"sessionCapabilities":{"resume":{}}}`
		}
		reply(`{"protocolVersion":1,"agentCapabilities":` + caps + `}`)
		next("session/" + method)
		require((method == "new" && msg.Params.SessionID == "") || (method != "new" && msg.Params.SessionID == "bound"))
		// Neither the discriminator, the session nor the method need be
		// known until the end of a fragmented, multi-MiB replay.
		fmt.Println(`{"params":{"update":{"content":{"text":"` + strings.Repeat("private", 700000) + `","type":"text"},"sessionUpdate":"agent_thought_chunk"},"sessionId":"bound"},"method":"session/update","jsonrpc":"2.0"}`)
		update("bound", `{"sessionUpdate":"tool_call","toolCallId":"old","title":"private"}`)
		update("bound", `{"sessionUpdate":"plan","entries":[{"content":"private"}]}`)
		fmt.Println(`{"params":{"update":{"configOptions":[` + models + `,` + strings.Repeat(" ", 40<<10) + modes + `],"sessionUpdate":"config_option_update"},"sessionId":"bound"},"method":"session/update","jsonrpc":"2.0"}`)
		update("bound", `{"currentModelId":"b","sessionUpdate":"current_model_update"}`)
		update("bound", `{"currentModeId":"plan","sessionUpdate":"current_mode_update"}`)
		update("foreign", `{"sessionUpdate":"current_mode_update","currentModeId":"edit"}`)
		if method == "load" {
			reply(`{}`)
		} else {
			reply(`{"sessionId":"bound","configOptions":[` + models + `,` + modes + `]}`)
		}
		next("session/prompt")
		require(len(msg.Params.Prompt) == 1 && msg.Params.Prompt[0]["text"] == "question")
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fresh"}}`)
		reply(`{"stopReason":"end_turn"}`)
		return
	case "switch-tier", "switch-category", "switch-default", "switch-explicit", "switch-invalid", "restore-tier":
		reply(`{"protocolVersion":1}`)
		next("session/new")
		id, category, initial := "service_tier", "", "flex"
		if scenario == "switch-category" {
			id, category, initial = "speed", "model_config", "scale"
		} else if scenario == "switch-default" {
			initial = "priority"
		}
		menu := func(model, tier string) string {
			choices := `{"value":"none"},{"value":"priority"}`
			if model == "a" {
				choices += `,{"value":"flex"},{"value":"scale"}`
			}
			m := strings.Replace(models, `"currentValue":"a"`, `"currentValue":"`+model+`"`, 1)
			return fmt.Sprintf(`{"sessionId":"bound","configOptions":[%s,{"type":"select","id":%q,"category":%q,"currentValue":%q,"options":[%s]},%s]}`, m, id, category, tier, choices, modes)
		}
		reply(menu("a", initial))
		next("session/prompt")
		reply(`{"stopReason":"end_turn"}`)
		if scenario == "restore-tier" {
			next("session/set_config_option")
			require(msg.Params.ConfigID == id && msg.Params.Value == "priority")
			reply(menu("a", "priority"))
		} else {
			next("session/set_config_option")
			require(msg.Params.ConfigID == "model" && msg.Params.Value == "b")
			reply(menu("b", "none"))
			if scenario == "switch-explicit" {
				next("session/set_config_option")
				require(msg.Params.ConfigID == id && msg.Params.Value == "priority")
				reply(menu("b", "priority"))
			}
		}
		next("session/prompt")
		reply(`{"stopReason":"end_turn"}`)
		return
	case "typed-reset-before", "typed-reset-after":
		reply(`{"protocolVersion":1}`)
		next("session/new")
		update("bound", `{"sessionUpdate":"config_option_update","configOptions":[`+modes+`]}`)
		reply(`{"sessionId":"bound"}`)
		next("session/set_config_option")
		require(msg.Params.ConfigID == "mode" && msg.Params.Value == "plan")
		plan := strings.Replace(modes, `"currentValue":"edit"`, `"currentValue":"plan"`, 1)
		ack := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"configOptions":[%s]}}`+"\n", msg.ID, plan)
		const reset = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"bound","update":{"sessionUpdate":"current_mode_update","currentModeId":"edit"}}}` + "\n"
		// One write puts both frames in the reader's buffer. Only a reset
		// preceding the acknowledgement can be superseded by its catalog.
		if scenario == "typed-reset-before" {
			fmt.Print(reset + ack)
			next("session/prompt")
			reply(`{"stopReason":"end_turn"}`)
		} else {
			fmt.Print(ack + reset)
			if dec.Decode(&msg) != io.EOF {
				_ = os.WriteFile("unexpected", []byte(msg.Method), 0600)
			}
		}
		return
	case "refuse-mode", "refuse-model", "refuse-reset", "refuse-catalog", "missing-session", "missing-discriminator":
		reply(`{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}`)
		next("session/load")
		// A mode reset may arrive before its menu. The setup result still
		// claims plan; restoration must notice and attempt the setter.
		update("bound", `{"sessionUpdate":"current_mode_update","currentModeId":"edit"}`)
		reply(`{"modes":{"currentModeId":"plan","availableModes":[{"id":"edit"},{"id":"plan"},{"id":"default"}]},"models":{"currentModelId":"a","availableModels":[{"modelId":"a"},{"modelId":"b"}]}}`)
		if scenario == "refuse-model" {
			next("session/set_model")
			require(msg.Params.ModelID == "b")
			update("bound", `{"sessionUpdate":"current_model_update","currentModelId":"a"}`)
		} else {
			next("session/set_mode")
			require(msg.Params.ModeID == "plan")
			switch scenario {
			case "missing-session":
				fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"current_mode_update","currentModeId":"edit"}}}`)
			case "missing-discriminator":
				update("bound", `{"currentModeId":"edit"}`)
			case "refuse-catalog":
				update("bound", `{"sessionUpdate":"config_option_update","configOptions":[`+modes+`]}`)
			case "refuse-reset":
				update("bound", `{"sessionUpdate":"current_mode_update","currentModeId":"default"}`)
			default:
				update("bound", `{"sessionUpdate":"current_mode_update","currentModeId":"edit"}`)
			}
		}
		reply(`null`)
		if dec.Decode(&msg) != io.EOF {
			_ = os.WriteFile("unexpected", []byte(msg.Method), 0600)
		}
		return
	case "state-gap":
		reply(`{"protocolVersion":1}`)
		next("session/new")
		reply(`{"sessionId":"bound","configOptions":[` + models + `,` + modes + `]}`)
		next("session/prompt")
		reply(`{"stopReason":"end_turn"}`)
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"private"}}`)
		update("bound", `{"sessionUpdate":"config_option_update","configOptions":[`+models+`,`+modes+`,`+effort+`]}`)
		update("bound", `{"sessionUpdate":"current_mode_update","currentModeId":"plan"}`)
		update("bound", `{"sessionUpdate":"current_model_update","currentModelId":"b"}`)
		fmt.Println(permissionRequest)
		next("")
		require(msg.Result.Outcome.Outcome == "cancelled")
		require(os.WriteFile("idle", nil, 0600) == nil)
		next("session/prompt")
		reply(`{"stopReason":"end_turn"}`)
		return
	case "legacy", "mixed", "wrong-auth", "denied-auth":
		reply(`{"protocolVersion":1,"authMethods":[{"id":"local"}]}`)
		next("authenticate")
		require(msg.Params.MethodID == "local" && scenario != "wrong-auth")
		if scenario == "denied-auth" {
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"private"}}`+"\n", msg.ID)
			return
		}
		reply(`null`)
		next("session/new")
		const legacy = `"modes":{"currentModeId":"plan","availableModes":[{"id":"edit","name":"Edit"},{"id":"plan","name":"Plan"}]},"models":{"currentModelId":"a","availableModels":[{"modelId":"a","name":"A"},{"modelId":"b","name":"B"}]}`
		const resetMode = `{"sessionUpdate":"current_mode_update","currentModeId":"edit"}`
		const toggle = `{"type":"boolean","id":"verify","name":"Verify","currentValue":false}`
		if scenario == "legacy" {
			reply(`{"sessionId":"bound",` + legacy + `}`)
			next("session/set_model")
			require(msg.Params.SessionID == "bound" && msg.Params.ModelID == "b")
			update("bound", resetMode)
			reply(`{}`)
		} else {
			reply(`{"sessionId":"bound",` + legacy + `,"configOptions":[` + models + `,` + toggle + `]}`)
			next("session/set_config_option")
			require(msg.Params.ConfigID == "model" && msg.Params.Value == "b")
			update("bound", resetMode)
			changed := strings.Replace(models, `"currentValue":"a"`, `"currentValue":"b"`, 1)
			reply(`{"configOptions":[` + changed + `,` + toggle + `]}`)
			next("session/set_config_option")
			require(msg.Params.ConfigID == "verify" && msg.Params.Value == true)
			reply(`{"configOptions":[` + changed + `,` + strings.Replace(toggle, "false", "true", 1) + `]}`)
		}
		next("session/set_mode")
		require(msg.Params.SessionID == "bound" && msg.Params.ModeID == "plan")
		reply(`null`)
		next("session/prompt")
		require(msg.Params.SessionID == "bound" && msg.Params.Prompt[1]["type"] == "text" && msg.Params.Prompt[1]["text"] == "labelled file")
		reply(`{"stopReason":"end_turn"}`)
		return
	case "timeout":
		time.Sleep(20 * time.Second)
		return
	case "wrong-id":
		fmt.Println(`{"jsonrpc":"2.0","id":999,"result":{"protocolVersion":1}}`)
		return
	case "oversize":
		chunk := strings.Repeat("x", 64<<10)
		fmt.Print(`{"method":"session/update","params":{"text":"`)
		for range maxFrame / len(chunk) {
			fmt.Print(chunk)
		}
		fmt.Println(`"},"jsonrpc":"2.0"}`)
		return
	case "bad-version":
		reply(`{"protocolVersion":2}`)
		return
	}
	reply(`{"protocolVersion":1,"agentInfo":{"name":"generic","version":"2.5"},"authMethods":[{"id":"login"}],"agentCapabilities":{"loadSession":true,"mcpCapabilities":{"http":true},"promptCapabilities":{"embeddedContext":true}}}`)
	if scenario == "load" || scenario == "lost" || scenario == "unsupported" || scenario == "large-load" {
		next("session/load")
		require(msg.Params.SessionID == "bound")
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old"}}`)
		update("bound", `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"old"}}`)
		if scenario == "unsupported" {
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"unknown method"}}`+"\n", msg.ID)
			return
		}
		if scenario == "large-load" {
			fmt.Print(`{"params":{"sessionId":"bound","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"`)
			chunk := strings.Repeat(`}][\"\\{`, 4096)
			for range 180 {
				fmt.Print(chunk)
			}
			fmt.Println(`"}}},"method":"session/update","id":null,"jsonrpc":"2.0"}`)
		}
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
	if scenario == "tools-only" {
		update("bound", `{"sessionUpdate":"tool_call","toolCallId":"a","title":"Read","status":"completed"}`)
		reply(`{"stopReason":"end_turn"}`)
		return
	}
	update("foreign", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"foreign"}}`)
	update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fresh","_meta":{"signature":"private"}}}`)
	switch scenario {
	case "closed-idle":
		require(os.Stdin.Close() == nil)
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n%s\n", promptID, permissionRequest)
		return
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
	case "user-cancel", "user-cancel-end":
		fmt.Println(permissionRequest)
		next("")
		require(string(msg.ID) == "9007199254740993" && msg.Result.Outcome.Outcome == "cancelled" && msg.Result.Outcome.OptionID == "")
		require(os.WriteFile("dismissed", nil, 0600) == nil)
		stop := "cancelled"
		if scenario == "user-cancel-end" {
			stop = "end_turn"
		}
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":%q}}`+"\n", promptID, stop)
		return
	case "stale-approval":
		fmt.Println(permissionRequest)
		update("bound", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"between"}}`)
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", promptID)
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	case "large-load":
		fmt.Println(`{"jsonrpc":"2.0","id":null,"method":"session/update","params":{"sessionId":"bound","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"-null"}}}}`)
		part := `{"type":"content","content":{"type":"text","text":"bounded"}}`
		update("bound", `{"sessionUpdate":"tool_call_update","toolCallId":"a","content":[`+strings.Repeat(part+",", 256)+`{"type":"content","content":{"type":"text","text":"omitted"}}]}`)
		update("bound", `{"sessionUpdate":"tool_call_update","toolCallId":"a","content":[{"type":"content","content":{"type":"text","text":"`+strings.Repeat("x", 5<<20)+`"}}]}`)
	case "max_tokens", "max_turn_requests", "refusal", "cancelled", "unknown":
		reply(`{"stopReason":"` + scenario + `"}`)
		return
	case "missing-stop":
		reply(`{}`)
		return
	case "null-final":
		reply(`null`)
		return
	case "bogus-final":
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"method":"session/update","result":{"stopReason":"end_turn"}}`+"\n", promptID)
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
		for _, want := range []string{"yes", "no", "forever", "never"} {
			fmt.Println(permissionRequest)
			next("")
			require(string(msg.ID) == "9007199254740993" && msg.Result.Outcome.OptionID == want)
			require(msg.Result.Outcome.Outcome == "selected")
		}
	}
	fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", promptID)
}

func TestSetupStreamOverridesSessionResultWithoutReplay(t *testing.T) {
	for _, method := range []string{"new", "load", "resume"} {
		t.Run(method, func(t *testing.T) {
			remote := "bound"
			if method == "new" {
				remote = ""
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			s, err := Open(ctx, fakeLaunch(t, "stream-"+method), remote)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if s.Restorable() != (method != "new") {
				t.Fatal("restore capability does not match handshake")
			}
			var text string
			err = s.Turn(ctx, []Setting{{"mode", "plan"}, {"model", "b"}}, nil, question, Callbacks{
				Ready: func(info Info) error {
					if info.SessionID != "bound" || !slices.Equal(Confirmed(info.ConfigOptions), []Setting{{"model", "b"}, {"mode", "plan"}}) {
						t.Fatalf("setup discarded streamed choices: %+v", info)
					}
					return nil
				},
				Text:     func(s string) { text += s },
				Thought:  func(string) { t.Fatal("replayed thought") },
				Activity: func(Activity) { t.Fatal("replayed activity") },
			})
			if err != nil || text != "fresh" {
				t.Fatalf("turn err=%v text bytes=%d", err, len(text))
			}
		})
	}
}

func TestRestorableNegotiation(t *testing.T) {
	for _, tc := range []struct {
		caps string
		want bool
	}{
		{`{}`, false}, {`{"sessionCapabilities":{"resume":false}}`, false},
		{`{"sessionCapabilities":{"resume":null}}`, false}, {`{"sessionCapabilities":{"resume":"true"}}`, false},
		{`{"sessionCapabilities":{"resume":true}}`, true}, {`{"sessionCapabilities":{"resume":{}}}`, true},
		{`{"loadSession":true,"sessionCapabilities":{"resume":false}}`, true},
	} {
		var s Session
		if err := json.Unmarshal([]byte(tc.caps), &s.c.caps); err != nil || s.Restorable() != tc.want {
			t.Errorf("capabilities %s: restorable=%v err=%v", tc.caps, s.Restorable(), err)
		}
	}
}

func TestTypedSetterRespectsWireOrder(t *testing.T) {
	for _, tc := range []struct {
		scenario, mode string
		wantErr        error
	}{
		{"typed-reset-before", "plan", nil},
		{"typed-reset-after", "edit", ErrSetup},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			launch := fakeLaunch(t, tc.scenario)
			ready := false
			info, err := Run(ctx, launch, "", []Setting{{"mode", "plan"}}, question, Callbacks{Ready: func(Info) error {
				ready = true
				return nil
			}})
			if err != tc.wantErr || ready != (tc.wantErr == nil) || !slices.Equal(Confirmed(info.ConfigOptions), []Setting{{"mode", tc.mode}}) {
				t.Fatalf("ready=%t info=%+v err=%v", ready, info, err)
			}
			if b, err := os.ReadFile(filepath.Join(launch.Dir, "unexpected")); !os.IsNotExist(err) {
				t.Fatalf("unexpected message %q", b)
			}
		})
	}
}

func TestLegacySetterRefusalBlocksPrompt(t *testing.T) {
	for _, tc := range []struct {
		scenario, id, request, reported string
		wantErr                         error
	}{
		{"refuse-mode", "mode", "plan", "edit", ErrSetup}, {"refuse-model", "model", "b", "a", ErrSetup},
		{"refuse-reset", "mode", "plan", "default", ErrSetup}, {"refuse-catalog", "mode", "plan", "edit", ErrSetup},
		{"missing-session", "mode", "plan", "edit", ErrProtocol}, {"missing-discriminator", "mode", "plan", "edit", ErrProtocol},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			launch := fakeLaunch(t, tc.scenario)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			s, err := Open(ctx, launch, "bound")
			if err != nil {
				t.Fatal(err)
			}
			err = s.Turn(ctx, []Setting{{tc.id, tc.request}}, nil, question, Callbacks{Ready: func(Info) error {
				t.Error("admitted prompt after refused setting")
				return nil
			}})
			_ = s.Close()
			options := s.Info().ConfigOptions
			if i := optionIndex(options, tc.id); err != tc.wantErr || i < 0 || options[i].CurrentValue != tc.reported {
				t.Fatalf("refusal overwritten: %v, options=%+v", err, options)
			}
			if b, err := os.ReadFile(filepath.Join(launch.Dir, "unexpected")); !os.IsNotExist(err) {
				t.Fatalf("unexpected message %q", b)
			}
		})
	}
}

func TestParkedStatePushesPrecedeNextAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	launch := fakeLaunch(t, "state-gap")
	s, err := Open(ctx, launch, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cb := Callbacks{
		Text:       func(string) { t.Fatal("idle text replayed") },
		Permission: func(context.Context, Permission) string { t.Fatal("idle permission escaped"); return "" },
	}
	if err := s.Turn(ctx, nil, nil, question, cb); err != nil {
		t.Fatal(err)
	}
	// The automatic rejection is a barrier for all three preceding pushes.
	for {
		if _, err := os.Stat(filepath.Join(launch.Dir, "idle")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("parked reader blocked behind state pushes")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if got := Confirmed(s.Info().ConfigOptions); !slices.Equal(got, []Setting{{"model", "a"}, {"mode", "edit"}}) {
		t.Fatalf("snapshot consumed future idle state: %+v", got)
	}
	want := []Setting{{"model", "b"}, {"mode", "plan"}, {"thinking", "low"}}
	info, err := s.Inspect()
	if got := Confirmed(info.ConfigOptions); err != nil || !slices.Equal(got, want) {
		t.Fatalf("parked catalog: %+v, err=%v", got, err)
	}
	if err := s.Turn(ctx, want, nil, question, cb); err != nil {
		t.Fatal(err)
	}
}

func TestStatePushDuringReadyBlocksStalePrompt(t *testing.T) {
	launch := fakeLaunch(t, "probe")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s, err := Open(ctx, launch, "")
	if err != nil {
		t.Fatal(err)
	}
	err = s.Turn(ctx, nil, nil, question, Callbacks{Ready: func(Info) error {
		if !s.c.queueState([]byte(`{"sessionId":"bound","update":{"configOptions":[` + modes + `],"sessionUpdate":"config_option_update"}}`)) {
			t.Error("failed to inject late catalog")
		}
		return nil
	}})
	info, inspectErr := s.Inspect()
	_ = s.Close()
	if err != ErrSetup || inspectErr != nil || !slices.Equal(Confirmed(info.ConfigOptions), []Setting{{"mode", "edit"}}) {
		t.Fatalf("late state was not respected: %v, %+v, inspect=%v", err, info, inspectErr)
	}
	if b, err := os.ReadFile(filepath.Join(launch.Dir, "unexpected")); !os.IsNotExist(err) {
		t.Fatalf("unexpected method %q", b)
	}
}

func TestHarnessV1AuthenticationAndSettings(t *testing.T) {
	for _, scenario := range []string{"legacy", "mixed", "wrong-auth", "denied-auth"} {
		t.Run(scenario, func(t *testing.T) {
			l := fakeLaunch(t, scenario)
			l.Harness, l.AuthMethod = "custom-v1", "local"
			if scenario == "wrong-auth" {
				l.AuthMethod = "unknown"
			}
			changes := []Setting{{"mode", "plan"}, {"model", "b"}}
			if scenario == "mixed" {
				changes = append(changes, Setting{"verify", "true"})
			}
			prompt := []map[string]any{question[0], {"type": "resource", "resource": map[string]any{"text": "labelled file"}}}
			info, err := Run(t.Context(), l, "", changes, prompt, Callbacks{})
			if strings.HasSuffix(scenario, "-auth") {
				if !errors.Is(err, ErrAuth) {
					t.Fatalf("authentication failure: %v", err)
				}
				return
			}
			if err != nil || len(info.ConfigOptions) != len(changes) {
				t.Fatalf("info=%+v err=%v", info, err)
			}
			for _, s := range changes {
				if i := optionIndex(info.ConfigOptions, s.ID); i < 0 || info.ConfigOptions[i].CurrentValue != s.Value {
					t.Fatalf("missing %v in %+v", s, info)
				}
			}
			if prompt[1]["type"] != "resource" {
				t.Fatal("modified caller's attachment")
			}
		})
	}
	l := fakeLaunch(t, "setup")
	l.Harness = "custom-v1"
	if info, err := Run(t.Context(), l, "", nil, nil, Callbacks{}); err != nil || len(info.ConfigOptions) != 2 {
		t.Fatalf("misclassified non-OMP peer: %+v, %v", info, err)
	}
}

func TestHarnessV1CatalogLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString(`[{"id":"model","type":"select","currentValue":"v0","options":[`)
	name := strings.Repeat("m", 64)
	for i := range 8192 {
		if i != 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"value":"v%d","name":"%s"}`, i, name)
	}
	var c catalog
	if err := json.Unmarshal([]byte(b.String()+`]}]`), &c); err != nil || len(c) != 1 || !c[0].accepts("v8191") {
		t.Fatalf("aggregate catalog: %v", err)
	}
	if err := new(client).replaceOptions(c); err != nil {
		t.Fatalf("projecting 8192 choices: %v", err)
	}
	// A compact legacy menu can grow past the wire limit through escaping
	// and the name fallback. The peer did not send typed configOptions.
	var legacy sessionResult
	var menu strings.Builder
	menu.WriteString(`{"models":{"availableModels":[`)
	padding := strings.Repeat("<", 100)
	for i := range 4000 {
		if i != 0 {
			menu.WriteByte(',')
		}
		fmt.Fprintf(&menu, `{"modelId":"m%d%s"}`, i, padding)
	}
	if err := json.Unmarshal([]byte(menu.String()+`]}}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if err := new(client).setCatalog(legacy); !errors.Is(err, ErrProtocol) {
		t.Fatalf("legacy projection escaped limit: %v", err)
	}
	for _, suffix := range []string{`,{"value":"v8192"}]}]`, strings.Repeat(" ", 4<<20) + `]}]`} {
		if err := json.Unmarshal([]byte(b.String()+suffix), &c); !errors.Is(err, ErrProtocol) {
			t.Fatalf("oversized catalog: %v", err)
		}
	}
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
			if p.ID == "" || p.Title != "Write\nnotes.txt" || len(p.Options) != 4 || p.Options[0].Kind != "allow_once" || p.Options[1].Kind != "allow_always" || p.Options[2].Kind != "reject_once" || p.Options[3].Kind != "reject_always" {
				t.Fatalf("permission projection: %+v", p)
			}
			ids = append(ids, p.ID)
			return []string{"yes", "no", "forever", "never"}[len(ids)-1]
		},
	})
	if err != nil || info.SessionID != "bound" || info.Version != "2.5" || text != "fresh" || thought != "visible" {
		t.Fatalf("info=%+v text=%q thought=%q err=%v", info, text, thought, err)
	}
	if len(ids) != 4 || ids[0] == ids[1] || ids[1] == ids[2] || ids[2] == ids[3] || len(catalog) != 1 || catalog[0].Options[1].Value != "b" {
		t.Fatalf("permissions=%v config=%+v", ids, catalog)
	}
	if len(activity) != 4 || activity[0].Text != "[pending] review" || activity[1].Title != "Edit" || activity[2].Text != "edited" ||
		activity[3].Kind != "diff" || activity[3].Text != "- from\n+ to" || strings.Contains(fmt.Sprint(activity), "private") {
		t.Fatalf("activity: %+v", activity)
	}
}

func TestPermissionPatchesAndBoundsPublicDetails(t *testing.T) {
	c := client{info: Info{SessionID: "bound"}}
	// No Activity callback: the summary still has to survive a partial update.
	for _, u := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"id","title":"Patch","kind":"edit","locations":[{"path":"before.go"}],"rawInput":"private"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"id","locations":[{"path":"after.go"}],"rawOutput":"private"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"id","status":"pending"}`,
	} {
		if err := c.update([]byte(`{"sessionId":"bound","update":` + u + `}`)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		call string
		want []string
	}{
		{`{"toolCallId":"id"}`, []string{"Patch", "edit", "after.go"}},
		{`{"toolCallId":"other","rawInput":"private"}`, []string{"other", "unavailable"}},
		{`{"rawInput":{"data":"private"}}`, []string{"unavailable"}},
		{`{"toolCallId":"id","title":"Replace","content":[{"type":"diff","path":"after.go","oldText":"Bearer private-value","newText":"` + strings.Repeat("界", 200000) + `"}]}`, []string{"Replace", "edit", "after.go", "[redacted]", "[truncated]"}},
	} {
		p, ok := c.permission([]byte(`{"sessionId":"bound","toolCall":` + tc.call + `,"options":[{"optionId":"y","kind":"allow_once","name":"Allow\nBearer private-value"}]}`))
		if !ok || len(p.Options) != 1 || !strings.Contains(p.Options[0].Name, "[redacted]") || len(p.Title) > maxDisplayText || strings.Contains(fmt.Sprint(p), "private") || strings.Contains(p.Title, "before.go") {
			t.Fatalf("unsafe or missing permission, ok=%v title bytes=%d", ok, len(p.Title))
		}
		for _, want := range tc.want {
			if !strings.Contains(p.Title, want) {
				t.Errorf("missing permission detail %q", want)
			}
		}
	}
	for _, raw := range []string{
		`{"sessionId":"foreign","toolCall":{"toolCallId":"id"},"options":[{"optionId":"y","kind":"allow_once"}]}`,
		`{"sessionId":"bound","toolCall":{"toolCallId":"id"},"options":[{"optionId":"y","kind":"allow_once"},{"optionId":"y","kind":"reject_once"}]}`,
		`{"sessionId":"bound","toolCall":{"toolCallId":"id"},"options":[{"optionId":"y","kind":"future"}]}`,
	} {
		if _, ok := c.permission([]byte(raw)); ok {
			t.Error("permission with foreign session or ambiguous options accepted")
		}
	}
}

func TestCompletedPromptSurvivesFailedIdleDecline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s, err := Open(ctx, fakeLaunch(t, "closed-idle"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var text string
	err = s.Turn(ctx, nil, nil, question, Callbacks{
		Text:       func(v string) { text += v },
		Permission: func(context.Context, Permission) string { t.Fatal("late permission reached the caller"); return "" },
	})
	if err != nil || text != "fresh" {
		t.Fatalf("lost completed answer: text=%q err=%v", text, err)
	}
	select {
	case <-s.Done():
		if s.Alive() {
			t.Fatal("retained peer after failed decline")
		}
	case <-ctx.Done():
		t.Fatal("peer did not disconnect")
	}
}

func TestPeerExitDrainsFinalResultBehindSlowUpdate(t *testing.T) {
	stdout, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	defer writer.Close()
	output := &peerOutput{pipe: stdout}
	done, drained := make(chan struct{}), make(chan struct{})
	const final = `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n"
	if _, err := writer.WriteString(final); err != nil {
		t.Fatal(err)
	}
	go func() { output.drain(done); close(drained) }()
	defer close(done)
	// Model CPU work after the peer exited, with an inherited writer that
	// won't provide EOF. The final result is already waiting in the pipe.
	select {
	case <-drained:
		t.Fatal("cut off pending result")
	case <-time.After(2 * stopGrace):
	}
	r := bufio.NewReader(output)
	if got, err := r.ReadString('\n'); err != nil || got != final {
		t.Fatalf("lost response: %q %v", got, err)
	}
	stalled := make(chan error, 1)
	go func() { _, err := r.ReadByte(); stalled <- err }()
	select {
	case err := <-stalled:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("expected a forced close of inherited pipe, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stalled drain")
	}
}

func TestRunDiscardsLargeReplayAndBoundsToolOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var text string
	var updates []Activity
	_, err := Run(ctx, fakeLaunch(t, "large-load"), "bound", nil, question, Callbacks{
		Text:     func(s string) { text += s },
		Activity: func(a Activity) { updates = append(updates, a) },
	})
	if err != nil || text != "fresh-null" || len(updates) != 2 {
		t.Fatalf("err=%v text bytes=%d activities=%d", err, len(text), len(updates))
	}
	for _, a := range updates {
		if a.Kind != "tool_call_update" || !strings.Contains(a.Text, "[truncated]") || len(a.Text) > maxDisplayText || strings.Contains(a.Text, "omitted") {
			t.Errorf("unbounded or unmarked output: %s, %d bytes", a.Kind, len(a.Text))
		}
	}
}

func TestReplayFramingPreservesEnvelopeAndLateID(t *testing.T) {
	payload := strings.Repeat(`\"}\\[`, 20000)
	for _, tc := range []struct {
		body, id, method string
	}{
		{`"params":{"text":"` + payload + `"},"method":"session/request_permission","id":123`, "123", "session/request_permission"},
		{`"result":{"params":"` + payload + `"},"id":456`, "456", ""},
	} {
		input := `{"jsonrpc":"2.0",` + tc.body + "}\n"
		data, size, err := readFrame(bufio.NewReaderSize(strings.NewReader(input), 64), false)
		var f frame
		if err != nil || size != len(input) || json.Unmarshal(data, &f) != nil || string(f.ID) != tc.id || f.Method != tc.method {
			t.Fatalf("envelope misclassified: size=%d id=%s method=%q err=%v", size, f.ID, f.Method, err)
		}
		if tc.method == "" && !strings.Contains(string(f.Result), payload) || tc.method != "" && len(f.Params) > 64 {
			t.Fatalf("unexpected retained payload: params=%d result=%d", len(f.Params), len(f.Result))
		}
	}
}

func TestIdleNotificationsAndPermissionsDoNotReachNextPrompt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	launch := fakeLaunch(t, "idle")
	tr, err := start(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()
	var text string
	c := client{transport: tr, info: Info{SessionID: "bound"}, cb: Callbacks{
		Text:       func(s string) { text += s },
		Permission: func(context.Context, Permission) string { t.Fatal("stale approval"); return "" },
	}}
	for i := range 2 {
		if i == 1 {
			for ctx.Err() == nil {
				if _, err := os.Stat(filepath.Join(launch.Dir, "idle")); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		var result struct{ StopReason string }
		if err := c.call(ctx, "session/prompt", nil, &result); err != nil || result.StopReason != "end_turn" {
			t.Fatalf("prompt %d: %+v, %v", i, result, err)
		}
	}
	if text != "second" {
		t.Fatalf("idle output became part of next turn: %q", text)
	}
}

func TestOMPOnlyIsolatesConnectWarningsFromAnswer(t *testing.T) {
	const warning = `MCP server "notes" failed to connect: Bearer private-value`
	for _, name := range []string{"omp", "custom"} {
		var text, thought string
		var activity []Activity
		c := client{harness: name, info: Info{SessionID: "bound"}, cb: Callbacks{
			Text: func(s string) { text += s }, Thought: func(s string) { thought += s },
			Activity: func(a Activity) { activity = append(activity, a) },
		}}
		for _, item := range []struct{ kind, text string }{{"agent_message_chunk", warning}, {"agent_thought_chunk", warning}, {"agent_message_chunk", "I saw: " + warning}} {
			if err := c.update(fmt.Appendf(nil, `{"sessionId":"bound","update":{"sessionUpdate":%q,"content":{"type":"text","text":%q}}}`, item.kind, item.text)); err != nil {
				t.Fatal(err)
			}
		}
		if thought != warning || !strings.HasSuffix(text, "I saw: "+warning) {
			t.Fatal("ordinary answer or thought misclassified")
		}
		if name == "omp" {
			if len(activity) != 1 || activity[0].Kind != "warning" || strings.Contains(activity[0].Text, "private") || text != "I saw: "+warning {
				t.Fatal("OMP diagnostic was not isolated and masked")
			}
		} else if len(activity) != 0 || !strings.HasPrefix(text, warning) {
			t.Fatal("OMP heuristic applied to unrelated agent")
		}
	}
}

func TestCurrentModeAndModelUpdatesKeepPriorSnapshots(t *testing.T) {
	var seen [][]Option
	c := client{info: Info{SessionID: "bound", ConfigOptions: []Option{
		{ID: "mode", CurrentValue: "default", Options: []Choice{{Value: "plan"}, {Value: "default"}}},
		{ID: "model", CurrentValue: "a", Options: []Choice{{Value: "a"}, {Value: "b"}}},
	}}, cb: Callbacks{Config: func(options []Option) { seen = append(seen, options) }}}
	for _, update := range []string{
		`{"sessionUpdate":"current_mode_update","currentModeId":"plan"}`,
		`{"sessionUpdate":"current_model_update","currentModelId":"b"}`,
	} {
		if err := c.update([]byte(`{"sessionId":"bound","update":` + update + `}`)); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 2 || seen[0][0].CurrentValue != "plan" || seen[0][1].CurrentValue != "a" || seen[1][1].CurrentValue != "b" {
		t.Fatalf("current mode/model snapshots: %+v", seen)
	}
}

func TestPeerErrorClassificationDoesNotExportMessages(t *testing.T) {
	for _, tc := range []struct {
		method, problem string
		want            error
	}{
		{"authenticate", `{"code":-32603,"message":"private"}`, ErrAuth},
		{"session/new", `{"code":401,"message":"private"}`, ErrAuth},
		{"session/new", `{"code":-32603,"message":"Not logged in: private"}`, ErrAuth},
		{"session/load", `{"code":-32001,"message":"private"}`, ErrProtocol},
		{"session/resume", `{"code":-32601,"message":"private"}`, ErrResumeUnsupported},
	} {
		if err := rpcFailure(tc.method, json.RawMessage(tc.problem)); err != tc.want {
			t.Fatalf("%s returned unexpected error category", tc.method)
		}
	}
}

func TestModelSwitchRestoresOnlyApplicableSettings(t *testing.T) {
	for _, tc := range []struct{ scenario, id, model, explicit, want string }{
		{"switch-tier", "service_tier", "b", "", "none"},
		{"switch-category", "speed", "b", "", "none"},
		{"switch-default", "service_tier", "b", "", "none"},
		{"switch-explicit", "service_tier", "b", "priority", "priority"},
		{"switch-invalid", "service_tier", "b", "flex", ""},
		{"restore-tier", "service_tier", "a", "", "priority"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			s, err := Open(ctx, fakeLaunch(t, tc.scenario), "")
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.Turn(ctx, nil, nil, question, Callbacks{}); err != nil {
				t.Fatal(err)
			}
			saved := Confirmed(s.Info().ConfigOptions)
			if tc.scenario == "restore-tier" {
				// A prior binding used priority, but the same model re-opened on flex.
				saved[1].Value = "priority"
			}
			requested := []Setting{{"model", tc.model}}
			if tc.explicit != "" {
				requested = append([]Setting{{tc.id, tc.explicit}}, requested...)
			}
			err = s.Turn(ctx, saved, requested, question, Callbacks{})
			if tc.want == "" {
				if !errors.Is(err, ErrSetup) {
					t.Fatalf("explicit unsupported tier not rejected: %v", err)
				}
				return
			}
			want := []Setting{{"model", tc.model}, {tc.id, tc.want}, {"mode", "edit"}}
			if got := Confirmed(s.Info().ConfigOptions); err != nil || !slices.Equal(got, want) {
				t.Fatalf("second turn: got %+v, want %+v, err=%v", got, want, err)
			}
		})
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
		{"bad-version", ErrProtocol}, {"oversize", ErrProtocol}, {"malformed", ErrProtocol}, {"unsupported", ErrResumeUnsupported},
		{"max_tokens", ErrOutputLimit}, {"max_turn_requests", ErrOutputLimit}, {"refusal", ErrRefusal}, {"cancelled", context.Canceled},
		{"unknown", ErrProtocol}, {"missing-stop", ErrProtocol}, {"null-final", ErrProtocol}, {"bogus-final", ErrProtocol},
		{"eof", ErrProtocol}, {"truncated", ErrProtocol}, {"approval-eof", ErrProtocol}, {"stale-approval", ErrProtocol},
		{"user-cancel", context.Canceled}, {"user-cancel-end", context.Canceled}, {"tools-only", nil},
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
			case "lost", "unsupported":
				remote = "bound"
			case "sse":
				launch.MCPServers = []map[string]any{{"type": "sse"}}
			case "missing":
				launch.Path = filepath.Join(launch.Dir, "missing")
			case "bad-setting":
				settings = []Setting{{"model", "absent"}}
			case "bind-error":
				cb.Ready = func(Info) error { return bindErr }
			case "approval-eof", "stale-approval":
				cb.Permission = func(ctx context.Context, _ Permission) string { <-ctx.Done(); return "" }
			case "user-cancel", "user-cancel-end":
				cb.Permission = func(context.Context, Permission) string { return "" }
			}
			_, err := Run(ctx, launch, remote, settings, prompt, cb)
			if err != tc.want {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if strings.HasPrefix(tc.scenario, "user-cancel") {
				if _, err := os.Stat(filepath.Join(launch.Dir, "dismissed")); err != nil {
					t.Fatalf("cancelled outcome not delivered: %v", err)
				}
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
				prompt = []map[string]any{{"type": "text", "text": strings.Repeat("x", 2<<20)}}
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

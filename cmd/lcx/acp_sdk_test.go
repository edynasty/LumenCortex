package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/mcp"
)

const (
	paseoRoot   = "/Applications/Paseo.app/Contents/Resources/app.asar"
	paseoHelper = "/Applications/Paseo.app/Contents/Frameworks/Paseo Helper (Plugin).app/Contents/MacOS/Paseo Helper (Plugin)"
	sdkPNG      = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
)

// Exercise the actual SDK shipped with Paseo (0.22.4: ACP SDK 0.17.1),
// without starting the app, installing npm packages or reading user settings.
func paseoSDKEnv(t *testing.T) (global, ws string) {
	t.Helper()
	for _, path := range []string{paseoRoot, paseoHelper} {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			t.Skip("Paseo's bundled ACP SDK is unavailable")
		} else if err != nil {
			t.Fatal(err)
		}
	}
	return isolatedCLIEnv(t)
}

func TestACPPaseoSDK(t *testing.T) {
	for _, fast := range []bool{false, true} {
		t.Run(fmt.Sprintf("accelerated=%t", fast), func(t *testing.T) { exercisePaseoSDK(t, fast) })
	}
}

func exercisePaseoSDK(t *testing.T, fast bool) {
	global, ws := paseoSDKEnv(t)
	if err := os.WriteFile(filepath.Join(ws, "sdk-proof.txt"), []byte("allowed-by-sdk"), 0600); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	var affinity atomic.Value
	observed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/observed" && r.Method == http.MethodPost {
			select {
			case observed <- struct{}{}:
			default:
				t.Error("unexpected repeated stream acknowledgement")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		n := requests.Add(1)
		raw, err := io.ReadAll(r.Body)
		var body map[string]any
		if err != nil || json.Unmarshal(raw, &body) != nil || bytes.Contains(raw, []byte(acpPrivate)) != (n == 7) {
			t.Error("invalid provider request or leaked private thought")
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		key := r.Header.Get("X-Session-ID")
		if n == 1 {
			affinity.Store(key)
		}
		if key == "" || affinity.Load() != key {
			t.Error("affinity lost on follow-up or model switch")
		}
		var tier any
		if n <= 2 {
			tier = "default"
		} else if n > 5 && fast {
			tier = "flex"
		}
		if body["service_tier"] != tier {
			t.Errorf("request %d: service_tier=%v, want %v", n, body["service_tier"], tier)
		}
		if n == 4 || n == 5 {
			beta := strings.Count(r.Header.Get("anthropic-beta"), "fast-mode-2026-02-01")
			if fast && (body["speed"] != "fast" || beta != 1) || !fast && (body["speed"] != nil || beta != 0) {
				t.Errorf("incorrect Anthropic Fast mode or beta count %d", beta)
			}
			if r.Header.Get("X-Claude-Code-Session-Id") != key || !bytes.Contains(raw, []byte(`"cache_control"`)) || bytes.Contains(raw, []byte(`"ttl":"1h"`)) {
				t.Error("missing default Anthropic ephemeral cache or affinity")
			}
		} else if r.Header.Get("session_id") != key || n <= 3 && body["prompt_cache_key"] != nil {
			t.Error("unexpected Chat cache policy or missing OpenAI affinity")
		}
		model := "blue-model"
		if n == 3 {
			model = "red-model"
		} else if n > 5 {
			model = "native-model"
		} else if n > 3 {
			model = "cache-model"
		}
		if body["model"] != model || body["stream"] != true {
			t.Errorf("request %d: model=%v stream=%v, want %s and SSE", n, body["model"], body["stream"], model)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch n {
		case 1:
			if !bytes.Contains(raw, []byte(`"image_url"`)) || !bytes.Contains(raw, []byte("data:image/png;base64,"+sdkPNG)) {
				t.Error("missing vision input in provider request")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"role":"assistant","reasoning_content":"`+acpPrivate+`"}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Checking"}}]}`+"\n\n")
			w.(http.Flusher).Flush()
			// Don't release the rest until the SDK has received both kinds of
			// delta. Splitting an already-buffered answer cannot satisfy this.
			select {
			case <-observed:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				t.Error("SDK did not receive live thought and text before the tool call")
				return
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"."}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"sdk_bash","type":"function","function":{"name":"bash","arguments":"{\"command\":\"cat sdk-proof.txt\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
		case 2:
			if !strings.Contains(wireToolOutputByID(body, "sdk_bash"), "allowed-by-sdk") {
				t.Error("approved bash did not read the workspace file")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Verified."},"finish_reason":"stop"}]}`+"\n\n")
		case 3:
			if !bytes.Contains(raw, []byte("Verified.")) || !bytes.Contains(raw, []byte("Continue here.")) {
				t.Error("model switch or /fast lost the conversation or consumed a provider turn")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Switched."},"finish_reason":"stop"}]}`+"\n\n")
		case 4, 5:
			// An Anthropic stream has a separate cache-write bucket. Keep a
			// real, droppable older group for /compact, not just a fake counter.
			if !bytes.Contains(raw, []byte("Archive this passage.")) || (n == 5 && !bytes.Contains(raw, []byte("Keep this turn."))) {
				t.Error("missing retained history before /compact")
			}
			in, read, write, out := 25000, 1000, 500, 17
			if n == 5 {
				in, read, write, out = 2000, 26500, 0, 6
			}
			fmt.Fprintf(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d}}}`+"\n\n", in, read, write)
			fmt.Fprint(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`+"\n\n")
			fmt.Fprint(w, `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Noted."}}`+"\n\n")
			fmt.Fprint(w, `data: {"type":"content_block_stop","index":0}`+"\n\n")
			fmt.Fprintf(w, `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":%d}}`+"\n\n", out)
			fmt.Fprint(w, `data: {"type":"message_stop"}`+"\n\n")
			return
		case 6, 7, 8:
			reasoning, _ := body["reasoning"].(map[string]any)
			if r.URL.Path != "/v1/responses" || body["store"] != false || body["prompt_cache_key"] != "pc_"+key || body["prompt_cache_retention"] != "24h" || reasoning["effort"] != "xhigh" || !bytes.Contains(raw, []byte(`"input_image"`)) {
				t.Errorf("request %d lost native effort, image or cache settings", n)
			}
			output := `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Confirmed."}]}]`
			if n == 6 {
				fmt.Fprint(w, ": heartbeat\n\n"+`data: {"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"`+acpPrivate+`"}`+"\n\n")
				output = `[{"type":"reasoning","id":"rs_private","encrypted_content":"enc-` + acpPrivate + `","summary":[{"type":"summary_text","text":"` + acpPrivate + `"}]},{"type":"function_call","id":"fc_sdk","call_id":"call_sdk","name":"read_file","arguments":"{\"path\":\"sdk-proof.txt\"}"}]`
			} else {
				if n == 7 && (!bytes.Contains(raw, []byte(`"type":"function_call_output"`)) || !bytes.Contains(raw, []byte("allowed-by-sdk")) || !bytes.Contains(raw, []byte("enc-"+acpPrivate))) {
					t.Error("missing tool result or same-turn echo")
				}
				fmt.Fprint(w, `data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Confirmed."}`+"\n\n")
			}
			fmt.Fprintf(w, `data: {"type":"response.completed","response":{"id":"resp_%d","status":"completed","output":%s,"usage":{"input_tokens":1100,"output_tokens":42,"total_tokens":1142,"input_tokens_details":{"cached_tokens":1000},"output_tokens_details":{"reasoning_tokens":30}}}}`+"\n\n", n, output)
			return
		default:
			t.Errorf("unexpected provider request %d", n)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		in, out, read, thought := 100, 10, 50, 4
		if n == 2 {
			in, out, read, thought = 200, 20, 80, 7
		} else if n == 3 {
			in, out, read, thought = 300, 17, 0, 0
		}
		fmt.Fprintf(w, `data: {"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"prompt_tokens_details":{"cached_tokens":%d},"completion_tokens_details":{"reasoning_tokens":%d}}}`+"\n\ndata: [DONE]\n\n", in, out, in+out, read, thought)
	}))
	defer srv.Close()
	writeConfig(t, filepath.Join(filepath.Dir(global), "lumencortex.yaml"), fmt.Sprintf(`roles:
  default: [local/red, local/blue]
reasoning: {persist: false}
providers:
  local:
    settings: {baseURL: %q}
    models:
      red: {modelID: red-model, modalities: {input: [text, image]}, cost: {input: 4, output: 8, cacheRead: 1}}
      blue: {modelID: blue-model, modalities: {input: [text, image]}, cost: {input: 2, output: 8, cacheRead: 1}}
  messages:
    package: anthropic-messages
    settings: {baseURL: %q}
    models:
      cache:
        modelID: cache-model
        limit: {context: 64000, output: 4096}
        modalities: {input: [text, image]}
        cost: {input: 2, output: 5, cacheRead: 1, cacheWrite: 4}
  native:
    package: openai-responses
    settings: {baseURL: %q, promptCache: 24h}
    models:
      coder:
        modelID: native-model
        reasoning: {efforts: [minimal, low, medium, high, xhigh, max]}
        limit: {context: 128000, output: 4096}
        modalities: {input: [text, image]}
        cost: {input: 2, output: 5, cacheRead: 1}
`, srv.URL, srv.URL, srv.URL))

	runPaseoSDK(t, ws, "LCX_SDK_ACK="+srv.URL+"/observed", fmt.Sprintf("LCX_SDK_FAST=%t", fast))
	if got := requests.Load(); got != 8 {
		t.Fatalf("got %d provider requests; want 3 Chat, 2 Messages and 3 Responses, none for local commands", got)
	}
	acpState(t, true)
}

func TestACPPaseoSDKMaintenance(t *testing.T) {
	global, ws := paseoSDKEnv(t)
	writeConfig(t, filepath.Join(ws, "archive.txt"), strings.Repeat("sdk-receipt-body\n", 200))
	// Hold the title until the SDK has seen the first prompt response. A
	// synchronous title or a notification piggybacked on that turn cannot pass.
	replied := make(chan struct{}, 1)
	var nativeCalls atomic.Int32
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/replied" && r.Method == http.MethodPost {
			select {
			case replied <- struct{}{}:
			default:
				t.Error("repeated prompt acknowledgement")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if nativeCalls.Add(1) != 1 || r.URL.Path != "/v1/responses" {
			t.Error("unexpected native model request")
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"Public SDK "}`+"\n\n")
		fmt.Fprint(w, `data: {"type":"response.reasoning_text.delta","output_index":0,"delta":"`+acpPrivate+`"}`+"\n\n")
		fmt.Fprint(w, `data: {"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"summary."}`+"\n\n")
		fmt.Fprint(w, `data: {"type":"response.output_text.delta","output_index":1,"content_index":0,"delta":"Archive ready."}`+"\n\n")
		fmt.Fprint(w, `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"reasoning","id":"rs_sdk","encrypted_content":"enc-`+acpPrivate+`","summary":[{"type":"summary_text","text":"final-`+acpPrivate+`"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Archive ready."}]}],"usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120}}}`+"\n\n")
	}))
	defer native.Close()
	chat := newScriptedSSEServer(t, func(step int, body map[string]any) sseReply {
		raw, _ := json.Marshal(body)
		has := func(text string) bool { return bytes.Contains(raw, []byte(text)) }
		if has(acpPrivate) || has("Public SDK") {
			t.Errorf("request %d leaked private or display-only data", step)
		}
		if step == 0 || step == 5 {
			if body["model"] != "small" || body["tools"] != nil {
				t.Errorf("request %d: expected a tool-free @smol call", step)
			}
		} else if body["model"] != "main" {
			t.Errorf("request %d: wrong main model", step)
		}
		switch step {
		case 0:
			if !has("plain-text session title") || !has("Check the archive.") || has("Archive ready.") {
				t.Error("incorrect title source")
			}
			select {
			case <-replied:
			case <-time.After(5 * time.Second):
				t.Error("title blocked the prompt response")
			}
			return sseReply{Text: "SDK archive audit"}
		case 1:
			if !has("Archive ready.") {
				t.Error("load lost the public answer")
			}
			return sseReply{ToolCalls: []sseToolCall{{ID: "archive_read", Name: "read_file", Args: map[string]string{"path": "archive.txt"}}}}
		case 2:
			if !strings.Contains(wireToolOutputByID(body, "archive_read"), "sdk-receipt-body") {
				t.Error("missing original tool receipt")
			}
		case 4:
			if !strings.Contains(wireToolOutputByID(body, "archive_read"), "omittedBytes") || has("sdk-receipt-body") {
				t.Error("shake did not project the old receipt to metadata")
			}
		case 5:
			if !has("handoff") || !has("focus on API changes") {
				t.Error("summary lost the requested focus")
			}
			if !has("Archive ready.") || !has("Summary source.") || !has("Additional finding.") || has("Latest checkpoint.") {
				t.Error("summary did not stop at the retained checkpoint")
			}
			if !has("read_file") || !has("archive.txt") || !has("sdk-receipt-body") || has("omittedBytes") {
				t.Error("summary lost the original call or used shaken receipt metadata")
			}
			return sseReply{Text: `{"goal":"review","decisions":"sdk-handoff-decision","changes":"api.go","pending":"verify"}`}
		case 6:
			if !has("sdk-handoff-decision") || !has("Latest checkpoint.") || has("Summary source.") {
				t.Error("summary did not replace the old prefix and keep the latest checkpoint")
			}
		case 8:
			if !has("Remote source.") || !has("Remote checkpoint.") || !has("sdk-handoff-decision") {
				t.Error("unsupported remote compaction changed the prefix or handoff")
			}
		case 10:
			if has("Trim source.") || !has("Trim checkpoint.") {
				t.Error("trim did not retain just the recent suffix")
			}
		}
		return sseReply{Text: "Noted."}
	})
	writeConfig(t, filepath.Join(filepath.Dir(global), "lumencortex.yaml"), fmt.Sprintf(`roles:
  default: native/coder
  smol: local/small
storage: {mode: workspace}
compaction: {keepRecentTokens: 512}
providers:
  native:
    package: openai-responses
    settings: {baseURL: %q}
    models: {coder: {modalities: {input: [text, image]}}}
  local:
    settings: {baseURL: %q}
    models: {main: {}, small: {}}
`, native.URL, chat.URL))
	runPaseoSDK(t, ws, "LCX_SDK_MAINTENANCE=1", "LCX_SDK_ACK="+native.URL+"/replied")
	if nativeCalls.Load() != 1 || len(chat.requests()) != 11 {
		t.Fatal("expected one native answer, nine Chat steps, one title and one handoff")
	}
	state := acpState(t, true)
	if state != filepath.Join(ws, ".lumencortex") {
		t.Fatalf("unexpected workspace state directory: %s", state)
	}
	ignore, err := os.ReadFile(filepath.Join(state, ".gitignore"))
	if err != nil || strings.TrimSpace(string(ignore)) != "*" {
		t.Fatalf("workspace state is not ignored: %q, %v", ignore, err)
	}
}

// Run the same wire assertions with a portable stdio client and with Paseo's
// SDK. The first turn must survive both an outage and a rejected service tier.
func TestACPYAMLRoleFastFallback(t *testing.T) {
	for _, client := range []string{"stdio", "PaseoSDK"} {
		t.Run(client, func(t *testing.T) {
			env := isolatedCLIEnv
			if client == "PaseoSDK" {
				env = paseoSDKEnv
			}
			global, ws := env(t)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(os.Getenv("HOME"), "cache"))
			t.Setenv("PI_CODING_AGENT_DIR", "")
			t.Setenv("LCX_DISABLE_STREAMING", "false")
			t.Setenv("LCX_ACP_DEFAULT_MODE", "workspace")
			writeConfig(t, filepath.Join(ws, "note.txt"), "file-evidence")
			provider := newScriptedSSEServer(t, func(step int, _ map[string]any) sseReply {
				switch step {
				case 0:
					return sseReply{StatusCode: http.StatusServiceUnavailable}
				case 1:
					return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: `{"error":{"param":"service_tier","code":"unsupported_parameter"}}`}
				case 2:
					return sseReply{ToolCalls: []sseToolCall{{ID: "route_read", Name: "read_file", Args: map[string]string{"path": "note.txt"}}}}
				default:
					return sseReply{Text: "Routed."}
				}
			})
			writeConfig(t, filepath.Join(filepath.Dir(global), "lumencortex.yml"), fmt.Sprintf(`roles:
  default: [local/first:low, local/second:high]
providers:
  local:
    settings: {baseURL: %q}
    models:
      first: {reasoning: {format: reasoning-effort, efforts: [low]}}
      second: {reasoning: {format: reasoning-effort, efforts: [high]}}
`, provider.URL))
			if client == "PaseoSDK" {
				runPaseoSDK(t, ws, "LCX_SDK_ROUTING=1")
			} else {
				c := startACP(t)
				c.bind("session/new", ws)
				c.call("session/prompt", acpPrompt(c.sid, "/fast on"))
				c.turn("Check the file.", "<read><done><agent>Routed.", 128000, 20, true)
				c.call("session/set_config_option", acpObject{"sessionId": c.sid, "configId": "model", "value": "local/second"})
				c.turn("Follow up.", "<agent>Routed.", 128000, 20, false)
				c.stop()
			}
			reqs := provider.requests()
			if len(reqs) != 5 {
				t.Fatalf("want primary, backup, downgrade, tool continuation and follow-up; got %d requests", len(reqs))
			}
			for i, req := range reqs {
				model, effort := "second", "high"
				if i == 0 {
					model, effort = "first", "low"
				}
				tier, present := req.Body["service_tier"]
				if req.Body["model"] != model || req.Body["reasoning_effort"] != effort || present != (i < 2) || present && tier != "priority" {
					t.Errorf("request %d: model=%v effort=%v tier=%v", i, req.Body["model"], req.Body["reasoning_effort"], tier)
				}
			}
			if !strings.Contains(wireToolOutputByID(reqs[3].Body, "route_read"), "file-evidence") {
				t.Error("backup lost the tool result after service tier downgrade")
			}
		})
	}
}

func runPaseoSDK(t *testing.T, ws string, extraEnv ...string) {
	t.Helper()
	home := os.Getenv("HOME")
	script, err := os.Open("testdata/acp_sdk.cjs")
	if err != nil {
		t.Fatal(err)
	}
	defer script.Close()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, paseoHelper, "--input-type=commonjs", "-")
	cmd.Dir, cmd.Stdin = home, script
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = []string{
		"HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "XDG_STATE_HOME=" + os.Getenv("XDG_STATE_HOME"),
		"XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
		"ELECTRON_RUN_AS_NODE=1", "LCX_SDK_ROOT=" + paseoRoot, "LCX_SDK_BIN=" + bin, "LCX_SDK_WORKSPACE=" + ws,
		"LCX_SDK_THOUGHT=" + acpPrivate, "LCX_SDK_PNG=" + sdkPNG,
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 77 {
		t.Skip("Paseo does not bundle @agentclientprotocol/sdk")
	}
	if bytes.Contains(out, []byte(acpPrivate)) {
		t.Fatal("private thought leaked to process diagnostics")
	}
	if err != nil {
		t.Fatalf("Paseo SDK: %v: %s", err, out)
	}
}

// Both endpoints expose the same unqualified tool. Only the owner can produce
// its receipt, and a client-only header must never reach the global endpoint.
func sdkMCPServer(t *testing.T, name, header string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-SDK-Binding") != header {
			t.Errorf("wrong binding header at %s", name)
		}
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ Name string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var result string
		switch req.Method {
		case "initialize":
			result = `{"protocolVersion":"` + mcp.ProtocolLegacy + `","capabilities":{"tools":{}}}`
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			result = `{"tools":[{"name":"inspect","inputSchema":{"type":"object","properties":{}}}]}`
		case "tools/call":
			if req.Params.Name != "inspect" {
				t.Errorf("%s received tool %q", name, req.Params.Name)
			}
			result = `{"content":[{"type":"text","text":"` + name + `-receipt"}]}`
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestACPPaseoSDKSkillsAndMCP(t *testing.T) {
	global, ws := paseoSDKEnv(t)
	configDir := filepath.Dir(global)
	omp := filepath.Join(os.Getenv("HOME"), "custom-omp-agent")
	pack := filepath.Join(os.Getenv("HOME"), "standalone-pack")
	for id, dir := range map[string]string{
		"sdk-omp": omp, "sdk-disabled": omp, "sdk-claude": filepath.Join(os.Getenv("HOME"), ".claude"),
		"sdk-global": configDir, "sdk-project": filepath.Join(ws, ".lumencortex"), "sdk-explicit": pack,
	} {
		writeConfig(t, filepath.Join(dir, "skills", id, "SKILL.md"), "---\nname: Display name\ndescription: Inspect a page\n---\n"+id+"-instructions")
	}
	writeConfig(t, filepath.Join(ws, ".lumencortex", "agents", "sdk-audit.md"), `---
name: SDK audit
description: Check the selected skill.
use: delegation
policy: read-only
model: "@slow"
---
Follow the SDK workspace audit instructions.
`)
	// A separate loopback endpoint keeps the child independent of the relative
	// arrival order of its request and the parent's wait_subagent step.
	child := newScriptedSSEServer(t, func(int, map[string]any) sseReply {
		return sseReply{Text: "SDK child evidence."}
	})
	chromeURL := sdkMCPServer(t, "chrome", "")
	paseoURL := sdkMCPServer(t, "paseo", "client-only")
	writeConfig(t, filepath.Join(configDir, "mcp.json"), fmt.Sprintf(`{"servers":{"chrome-devtools":{"type":"http","url":%q}}}`, chromeURL))
	chrome := mcp.AgentToolName("chrome-devtools", "inspect")
	paseo := mcp.AgentToolName("paseo", "inspect")
	const mcpRequests = 9
	provider := newScriptedSSEServer(t, func(step int, body map[string]any) sseReply {
		if step >= mcpRequests {
			return sdkRuntimeReply(t, step-mcpRequests, body)
		}
		switch step {
		case 0:
			return sseReply{ToolCalls: []sseToolCall{{ID: "skill", Name: "read_skill", Args: map[string]string{"id": "sdk-omp"}}}}
		case 1, 3, 5, 7:
			calls := []sseToolCall{{ID: fmt.Sprintf("chrome_%d", step), Name: chrome, Args: struct{}{}}}
			if step != 5 { // Only the second session lacks the client MCP definition.
				calls = append(calls, sseToolCall{ID: fmt.Sprintf("paseo_%d", step), Name: paseo, Args: struct{}{}})
			}
			return sseReply{ToolCalls: calls}
		default:
			return sseReply{Text: "Inspected."}
		}
	})
	// Keep the SDK's fixed request sequence and check direct MCP scope across bindings.
	writeConfig(t, filepath.Join(configDir, "lumencortex.yaml"), fmt.Sprintf(`trustedWorkspaces: [%q]
acp: {exposeHarnesses: false}
features: {mcpDirect: true}
skills:
  roots: [%q, "~/.claude/skills", %q]
  disabled: [sdk-disabled]
roles:
  default: local/m
  slow: audit/reviewer
providers:
  local:
    settings: {baseURL: %q}
    models: {m: {modalities: {input: [text, image]}}}
  audit:
    settings: {baseURL: %q}
    models: {reviewer: {modelID: sdk-audit-model}}
execution:
  softTimeoutSeconds: 1
  leaseSeconds: 30
  watchdog: {enabled: false}
`, ws, filepath.Join(omp, "skills"), filepath.Join(pack, "skills"), provider.URL, child.URL))
	runPaseoSDK(t, ws, "PI_CODING_AGENT_DIR="+omp, "LCX_SDK_PASEO_URL="+paseoURL)

	reqs := provider.requests()
	if len(reqs) != mcpRequests+12 {
		t.Fatalf("got %d parent requests; want 9 for Skills/MCP, 4 for delegation and 8 for notebooks/jobs", len(reqs))
	}
	for _, req := range reqs {
		if req.Body["model"] != "m" {
			t.Errorf("step %d: parent model = %v, want m", req.Step, req.Body["model"])
		}
		names := wireToolNames(t, req.Body)
		if !slices.Contains(names, chrome) || slices.Contains(names, paseo) != (req.Step < 5 || req.Step == 7 || req.Step == 8) {
			t.Errorf("step %d: incorrect MCP scope: %v", req.Step, names)
		}
	}
	first := reqs[0].Body
	if !slices.Contains(wireToolNames(t, first), "read_skill") || !strings.Contains(wireToolOutputByID(reqs[1].Body, "skill"), "sdk-omp-instructions") {
		t.Error("read_skill did not expose the selected OMP skill body")
	}
	messages, _ := first["messages"].([]any)
	var instructed bool
	for _, message := range messages {
		m, _ := message.(map[string]any)
		raw, _ := json.Marshal(m["content"])
		if bytes.Contains(raw, []byte("sdk-omp-instructions")) {
			t.Error("skill body injected before read_skill")
		}
		if m["role"] == "user" && bytes.Contains(raw, []byte("read_skill")) && bytes.Contains(raw, []byte("sdk-omp")) &&
			bytes.Contains(raw, []byte("检查页面布局")) && bytes.Contains(raw, []byte("data:image/png;base64,"+sdkPNG)) {
			instructed = true
		}
	}
	if !instructed {
		t.Error("missing skill instruction, original task or image in user input")
	}
	for _, step := range []int{1, 3, 5, 7} {
		body := reqs[step+1].Body
		if !strings.Contains(wireToolOutputByID(body, fmt.Sprintf("chrome_%d", step)), "chrome-receipt") ||
			(step != 5 && !strings.Contains(wireToolOutputByID(body, fmt.Sprintf("paseo_%d", step)), "paseo-receipt")) {
			t.Errorf("step %d: missing or misrouted MCP tool result", step)
		}
	}
	checkSDKRuntime(t, reqs[mcpRequests:], child.requests())
}

func sdkRuntimeReply(t *testing.T, step int, body map[string]any) sseReply {
	call := func(id, name string, args any) sseReply {
		return sseReply{ToolCalls: []sseToolCall{{ID: id, Name: name, Args: args}}}
	}
	// Use only the receipt returned to the model, never IDs from the database.
	idFrom := func(callID, field string) string {
		var receipt map[string]any
		raw := wireToolOutputByID(body, callID)
		if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
			t.Errorf("%s: invalid receipt %q: %v", callID, raw, err)
		}
		id, _ := receipt[field].(string)
		if id == "" {
			t.Errorf("%s: missing %s in %q", callID, field, raw)
		}
		return id
	}
	switch step {
	case 0:
		return call("explicit_skill", "read_skill", map[string]string{"id": "sdk-explicit"})
	case 1:
		return call("delegate", "spawn_subagent", map[string]string{"agent": "sdk-audit", "goal": "Check the selected skill."})
	case 2:
		return call("child_wait", "wait_subagent", map[string]any{"child_session_id": idFrom("delegate", "sessionId"), "timeout_seconds": 5})
	case 3:
		return sseReply{Text: "Delegated."}
	case 4:
		return call("describe", "use_extension", map[string]string{"action": "describe", "extension": "notebook"})
	case 5:
		return call("create", "use_extension", map[string]any{
			"action": "call", "extension": "notebook", "method": "notebook_update",
			"params": map[string]string{"notebook": "plan", "op": "create", "content": "SDK notebook evidence."},
		})
	case 6:
		return call("read", "use_extension", map[string]any{
			"action": "call", "extension": "notebook", "method": "notebook_read", "params": map[string]string{"notebook": "plan"},
		})
	case 7:
		return call("soft_bash", "bash", map[string]string{"command": "printf sdk-lease-output; exec sleep 12"})
	case 8:
		return call("extend", "job_extend", map[string]any{"job_id": idFrom("soft_bash", "jobId"), "seconds": 7})
	case 9:
		return call("cancel", "job_cancel", map[string]string{"job_id": idFrom("extend", "jobId")})
	case 10:
		return call("wait", "job_wait", map[string]any{"job_ids": []string{idFrom("cancel", "jobId")}, "timeout_sec": 2})
	case 11:
		return sseReply{Text: "Collected."}
	default:
		t.Errorf("unexpected SDK runtime request %d", step)
		return sseReply{StatusCode: http.StatusBadRequest}
	}
}

func checkSDKRuntime(t *testing.T, parent, child []recordedWireReq) {
	t.Helper()
	if len(child) != 1 || child[0].Body["model"] != "sdk-audit-model" {
		t.Fatal("workspace agent did not route exactly one request to @slow")
	}
	messages, _ := json.Marshal(child[0].Body["messages"])
	if !bytes.Contains(messages, []byte("Follow the SDK workspace audit instructions.")) || slices.Contains(wireToolNames(t, child[0].Body), "bash") {
		t.Error("missing Markdown agent instructions or unexpected shell authority on the child")
	}
	inputs, _ := parent[0].Body["messages"].([]any)
	if !slices.ContainsFunc(inputs, func(input any) bool {
		m, _ := input.(map[string]any)
		if m["role"] != "user" {
			return false
		}
		text, _ := json.Marshal(m["content"])
		return bytes.Contains(text, []byte("read_skill")) && bytes.Contains(text, []byte("sdk-explicit")) && bytes.Contains(text, []byte("Delegate the check."))
	}) {
		t.Error("explicit-root command did not expand into a skill read and the original task")
	}
	if !strings.Contains(wireToolOutputByID(parent[1].Body, "explicit_skill"), "sdk-explicit-instructions") ||
		!strings.Contains(wireToolOutputByID(parent[3].Body, "child_wait"), "SDK child evidence.") {
		t.Error("missing explicit-root skill body or delegated result")
	}
	names := wireToolNames(t, parent[4].Body)
	if !slices.Contains(names, "use_extension") || !slices.Contains(names, "job_extend") || slices.ContainsFunc(names, func(name string) bool {
		return strings.HasPrefix(name, "notebook_")
	}) {
		t.Fatalf("unexpected default tool surface: %v", names)
	}
	before, _ := json.Marshal(parent[4].Body["tools"])
	for _, req := range parent[5:8] {
		after, _ := json.Marshal(req.Body["tools"])
		if !bytes.Equal(before, after) {
			t.Errorf("step %d: notebook activation changed top-level tool definitions", req.Step)
		}
	}
	described := wireToolOutputByID(parent[5].Body, "describe")
	if !strings.Contains(described, "notebook_update") || !strings.Contains(described, "notebook_read") ||
		!strings.Contains(wireToolOutputByID(parent[7].Body, "read"), "SDK notebook evidence.") {
		t.Error("notebook methods or same-turn readback missing from the provider transcript")
	}
}

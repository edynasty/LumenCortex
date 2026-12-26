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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the actual SDK shipped with Paseo (0.22.4: ACP SDK 0.17.1),
// without starting the app, installing npm packages or reading user settings.
func TestACPPaseoSDK(t *testing.T) {
	const root = "/Applications/Paseo.app/Contents/Resources/app.asar"
	const helper = "/Applications/Paseo.app/Contents/Frameworks/Paseo Helper (Plugin).app/Contents/MacOS/Paseo Helper (Plugin)"
	for _, path := range []string{root, helper} {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			t.Skip("Paseo's bundled ACP SDK is unavailable")
		} else if err != nil {
			t.Fatal(err)
		}
	}
	global, ws := isolatedCLIEnv(t)
	home := os.Getenv("HOME")
	if err := os.WriteFile(filepath.Join(ws, "sdk-proof.txt"), []byte("allowed-by-sdk"), 0600); err != nil {
		t.Fatal(err)
	}
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	var requests atomic.Int32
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
		if err != nil || json.Unmarshal(raw, &body) != nil || bytes.Contains(raw, []byte(acpPrivate)) {
			t.Error("invalid provider request or leaked private thought")
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		model := "blue-model"
		if n == 3 {
			model = "red-model"
		} else if n > 3 {
			model = "cache-model"
		}
		if body["model"] != model || body["stream"] != true {
			t.Errorf("request %d: model=%v stream=%v, want %s and SSE", n, body["model"], body["stream"], model)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch n {
		case 1:
			if !bytes.Contains(raw, []byte(`"image_url"`)) || !bytes.Contains(raw, []byte("data:image/png;base64,"+png)) {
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
				t.Error("/source lost the conversation or consumed a provider turn")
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
	writeConfig(t, global, fmt.Sprintf(`{
	  "model":"local/red", "activeSource":"red",
	  "sources":{"red":{"model":"local/red"},"blue":{"model":"local/blue"}},
	  "providers":{"local":{"settings":{"baseURL":%q},"models":{
	    "red":{"modelID":"red-model","modalities":{"input":["text","image"]},"cost":{"input":4,"output":8,"cacheRead":1}},
	    "blue":{"modelID":"blue-model","modalities":{"input":["text","image"]},"cost":{"input":2,"output":8,"cacheRead":1}}
	  }},"messages":{"package":"anthropic-messages","settings":{"baseURL":%q},"models":{
	    "cache":{"modelID":"cache-model","limit":{"context":64000,"output":4096},"modalities":{"input":["text","image"]},"cost":{"input":2,"output":5,"cacheRead":1,"cacheWrite":4}}
	  }}}
	}`, srv.URL, srv.URL))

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
	cmd := exec.CommandContext(ctx, helper, "--input-type=commonjs", "-")
	cmd.Dir, cmd.Stdin = home, script
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = []string{
		"HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "XDG_STATE_HOME=" + os.Getenv("XDG_STATE_HOME"),
		"XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
		"ELECTRON_RUN_AS_NODE=1", "LCX_SDK_ROOT=" + root, "LCX_SDK_BIN=" + bin, "LCX_SDK_WORKSPACE=" + ws,
		"LCX_SDK_ACK=" + srv.URL + "/observed", "LCX_SDK_THOUGHT=" + acpPrivate, "LCX_SDK_PNG=" + png,
	}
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
	if got := requests.Load(); got != 5 {
		t.Fatalf("got %d provider requests; want two steps and three follow-ups, no request for local commands", got)
	}
	acpState(t, true)
}

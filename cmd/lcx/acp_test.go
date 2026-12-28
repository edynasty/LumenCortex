package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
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

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

const acpPrivate = "ACP-PRIVATE-REASONING-718a"

type acpObject = map[string]any

type acpUpdate struct {
	SessionUpdate                   string
	AvailableCommands               []json.RawMessage
	Content                         json.RawMessage
	ToolCallID, Kind, Status, Title string
	RawInput                        struct{ Path string }
	RawOutput                       json.RawMessage
	Locations                       []struct{ Path string }
	Used, Size                      int
}

type acpResult struct {
	ProtocolVersion   int
	AgentInfo         struct{ Name, Title, Version string }
	AgentCapabilities struct {
		LoadSession         bool
		PromptCapabilities  struct{ EmbeddedContext, Image bool }
		SessionCapabilities map[string]acpObject
	}
	SessionID, StopReason string
	Sessions              []struct{ SessionID, Cwd string }
	Modes                 struct {
		CurrentModeID  string
		AvailableModes []struct{ ID, Name string }
	}
	Models struct {
		CurrentModelID  string
		AvailableModels []struct {
			ModelID, Name string
			Meta          struct {
				SupportsReasoningEffort bool
				ReasoningEfforts        []struct{ ID, Label string }
			} `json:"_meta"`
		}
	}
	ConfigOptions []struct {
		ID, Category, Type, CurrentValue string
		Options                          []struct{ Value, Name string }
	}
}

type acpFrame struct {
	JSONRPC, Method string
	ID              int
	Params          struct {
		SessionID string
		Update    acpUpdate
	}
	Result json.RawMessage
	Error  *struct {
		Code    int
		Message string
	}
}

// Read one complete line, not a stream of JSON tokens: stray stdout, missing
// newlines or two frames written on the same line must fail the test.
type acpClient struct {
	t      *testing.T
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	stderr bytes.Buffer
	nextID int
	sid    string
}

func startACP(t *testing.T) *acpClient {
	t.Helper()
	// Bound both a blocked read and Wait, including failures before initialization.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "acp")
	cmd.Dir = os.Getenv("HOME") // deliberately not the client's workspace
	cmd.Env = append(os.Environ(), "LCX_TEST_RUN_MAIN=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	c := &acpClient{t: t, cmd: cmd, in: in, out: bufio.NewReader(out)}
	cmd.Stderr = &c.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
			t.Logf("acp stderr: %s", c.stderr.String())
		}
	})
	r, _ := c.call("initialize", acpObject{"protocolVersion": 1, "clientCapabilities": acpObject{}})
	info, caps := r.AgentInfo, r.AgentCapabilities
	if r.ProtocolVersion != 1 || info.Name != "lumencortex" || info.Title != "LumenCortex" || info.Version != lcx.GoRuntimePreviewVersion ||
		!caps.LoadSession || !caps.PromptCapabilities.EmbeddedContext || caps.PromptCapabilities.Image {
		t.Fatalf("initialize: %+v", r)
	}
	for _, key := range []string{"list", "resume", "close"} {
		if caps.SessionCapabilities[key] == nil {
			t.Fatalf("missing session capability %s: %+v", key, caps)
		}
	}
	return c
}

func (c *acpClient) stop() {
	c.t.Helper()
	if err := c.in.Close(); err != nil {
		c.t.Fatal(err)
	}
	rest, err := io.ReadAll(c.out)
	if waitErr := c.cmd.Wait(); waitErr != nil || err != nil || len(rest) != 0 || strings.Contains(c.stderr.String(), acpPrivate) {
		c.t.Fatalf("acp EOF: read=%v wait=%v extra stdout=%q stderr=%s", err, waitErr, rest, c.stderr.String())
	}
}

func (c *acpClient) send(method string, params acpObject) int {
	c.t.Helper()
	frame := acpObject{"jsonrpc": "2.0", "method": method, "params": params}
	if method != "session/cancel" {
		c.nextID++
		frame["id"] = c.nextID
	}
	if err := json.NewEncoder(c.in).Encode(frame); err != nil {
		c.t.Fatal(err)
	}
	return c.nextID
}

func (c *acpClient) read() acpFrame {
	c.t.Helper()
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("acp read: %v, partial frame %q", err, line)
	}
	var f acpFrame
	if err := json.Unmarshal(line, &f); err != nil || f.JSONRPC != "2.0" || bytes.Contains(line, []byte(acpPrivate)) {
		c.t.Fatalf("invalid or private acp frame: %v: %s", err, line)
	}
	if f.Method != "" && (f.Method != "session/update" || f.ID != 0 || f.Params.SessionID != c.sid || f.Params.Update.SessionUpdate == "") {
		c.t.Fatalf("unexpected server message: %s", line)
	}
	return f
}

func (c *acpClient) reply(id int) (acpFrame, []acpUpdate) {
	c.t.Helper()
	var updates []acpUpdate
	for {
		f := c.read()
		if f.Method != "" {
			updates = append(updates, f.Params.Update)
			continue
		}
		if f.ID != id || (f.Error == nil) == (f.Result == nil) {
			c.t.Fatalf("expected reply %d, got %+v", id, f)
		}
		return f, updates
	}
}

func (c *acpClient) call(method string, params acpObject) (acpResult, []acpUpdate) {
	c.t.Helper()
	f, updates := c.reply(c.send(method, params))
	if f.Error != nil {
		c.t.Fatalf("%s: %+v", method, f.Error)
	}
	var result acpResult
	if err := json.Unmarshal(f.Result, &result); err != nil {
		c.t.Fatalf("%s: %s: %v", method, f.Result, err)
	}
	return result, updates
}

func (c *acpClient) bind(method, cwd string) (acpResult, []acpUpdate) {
	c.t.Helper()
	params := acpObject{"cwd": cwd, "mcpServers": []any{}}
	if method != "session/new" {
		params["sessionId"] = c.sid
	}
	r, updates := c.call(method, params)
	if method == "session/new" {
		c.sid = r.SessionID
	}
	if c.sid == "" || r.Models.CurrentModelID == "" || r.Modes.CurrentModeID == "" || len(r.ConfigOptions) != 4 {
		c.t.Fatalf("%s: incomplete session: %+v", method, r)
	}
	if method != "session/load" && len(updates) != 0 {
		c.t.Fatalf("%s replayed %v", method, updates)
	}
	f := c.read()
	u := f.Params.Update
	var names []string
	for _, data := range u.AvailableCommands {
		var command struct{ Name, Description string }
		if json.Unmarshal(data, &command) != nil || command.Description == "" {
			c.t.Fatal("invalid command description")
		}
		names = append(names, command.Name)
	}
	if f.Method != "session/update" || u.SessionUpdate != "available_commands_update" || !slices.Equal(names, []string{"fast", "debug", "review", "compact", "space"}) {
		c.t.Fatalf("%s: expected immediate command list after result, got %s %s %v", method, f.Method, u.SessionUpdate, names)
	}
	return r, updates
}

func acpWorkspace(t *testing.T, handler http.HandlerFunc, effort string) string {
	t.Helper()
	global, ws := isolatedCLIEnv(t)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(os.Getenv("HOME"), "cache"))
	t.Setenv("LCX_ACP_DEFAULT_MODE", "")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	if effort != "" {
		effort = fmt.Sprintf(`"effort":{"default":%q},`, effort)
	}
	writeConfig(t, global, fmt.Sprintf(`{
	  "model":"local/m", "reasoning":{"persist":false}, %s
	  "providers":{"local":{"settings":{"baseURL":%q},"models":{
	    "a":{"modelID":"alternate","limit":{"context":64000,"output":1024},"reasoning":{"format":"reasoning-effort","efforts":["low","high"]}},
	    "m":{"modelID":"primary","limit":{"context":32000,"output":1024},"reasoning":{"format":"reasoning-effort","efforts":["low","medium"]}},
	    "z":{},"excluded":{"toolCalling":false}
	  }}}
	}`, effort, srv.URL))
	return ws
}

// Check the whole private home, including launch cwd, workspace, state DB and WAL.
func acpState(t *testing.T, wantDB bool) string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(os.Getenv("HOME"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		if d.Name() == "lumencortex.db" {
			dirs = append(dirs, filepath.Dir(path))
		}
		if !wantDB && d.Name() == "db.lock" {
			t.Errorf("probe created %s", path)
		}
		data, err := os.ReadFile(path)
		if bytes.Contains(data, []byte(acpPrivate)) {
			t.Errorf("private reasoning persisted in %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if wantDB && len(dirs) == 1 {
		return dirs[0]
	}
	if wantDB || len(dirs) != 0 {
		t.Fatalf("want DB=%t, found %v", wantDB, dirs)
	}
	return ""
}

func TestACPVersion(t *testing.T) {
	_, ws := isolatedCLIEnv(t)
	for _, arg := range []string{"--version", "-v"} {
		out, stderr, err := runCLISubprocess(t, ws, nil, arg)
		if err != nil || stderr != "" || out != currentBuild().concise()+"\n" {
			t.Fatalf("%s: %v stdout=%q stderr=%q", arg, err, out, stderr)
		}
	}
	out, stderr, err := runCLISubprocess(t, ws, nil, "version", "--json")
	var got map[string]any
	b := currentBuild()
	if err != nil || stderr != "" || json.Unmarshal([]byte(out), &got) != nil || got["version"] != lcx.GoRuntimePreviewVersion || got["commit"] != b.Commit || got["commitTime"] != b.CommitTime || got["modified"] != b.Modified || got["goVersion"] != b.GoVersion || got["os"] != b.OS || got["arch"] != b.Arch || got["executable"] != b.Executable {
		t.Fatalf("version --json: %v stdout=%q stderr=%q", err, out, stderr)
	}
	out, stderr, err = runCLISubprocess(t, ws, nil, "version")
	if err != nil || stderr != "" || !strings.Contains(out, "Go: "+b.GoVersion) || !strings.Contains(out, "Executable: "+b.Executable) || !strings.Contains(out, "Platform: "+b.OS+"/"+b.Arch) {
		t.Fatalf("version: %v stdout=%q stderr=%q", err, out, stderr)
	}
	for _, arg := range []string{"--help", "-h", "help"} {
		out, stderr, err := runCLISubprocess(t, ws, nil, arg)
		for _, command := range strings.Fields("agent acp daemon sessions worktree checks db plugins provider version update") {
			if err != nil || stderr != "" || !strings.Contains(out, "\n  "+command+" ") {
				t.Fatalf("%s missing %s: %v %s %s", arg, command, err, out, stderr)
			}
		}
	}
	if out, _, err := runCLISubprocess(t, ws, nil, "version", "--invalid"); err == nil || out != "" {
		t.Fatalf("invalid flag accepted: %s", out)
	}
	acpState(t, false)
}

func checkACPOptions(t *testing.T, r acpResult, mode, model, effort string, levels []string) {
	t.Helper()
	current := map[string]string{"mode": mode, "model": model, "thought_level": effort, "service_tier": "none"}
	for _, opt := range r.ConfigOptions {
		category := opt.ID
		if opt.ID == "service_tier" {
			category = "" // ACP reserves categories for its standard pickers.
		}
		if opt.Category != category || opt.Type != "select" || opt.CurrentValue == "" || opt.CurrentValue != current[opt.ID] {
			t.Fatalf("unexpected option: %+v; want %v", opt, current)
		}
		delete(current, opt.ID)
		var values []string
		for _, v := range opt.Options {
			if v.Name == "" {
				t.Fatalf("unnamed option: %+v", opt)
			}
			values = append(values, v.Value)
		}
		if !slices.Contains(values, opt.CurrentValue) || (opt.ID == "thought_level" && !slices.Equal(values, levels)) {
			t.Fatalf("wrong choices: %+v", opt)
		}
	}
	if len(current) != 0 {
		t.Fatalf("missing options: %v", current)
	}
}

func TestACPProbe(t *testing.T) {
	for _, tc := range []struct{ name, override, mode, effort, level string }{
		{"close", "", "full", "", "auto"}, {"eof", "workspace", "workspace", "low", "low"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := acpWorkspace(t, func(http.ResponseWriter, *http.Request) { t.Error("probe contacted provider") }, tc.effort)
			t.Setenv("LCX_ACP_DEFAULT_MODE", tc.override)
			c := startACP(t)
			r, _ := c.bind("session/new", ws)
			modes := map[string]string{"full": "Full Access", "workspace": "Workspace Write", "read-only": "Read Only"}
			for _, m := range r.Modes.AvailableModes {
				if m.Name == "" || m.Name != modes[m.ID] {
					t.Fatalf("unexpected mode: %+v", m)
				}
				delete(modes, m.ID)
			}
			if len(modes) != 0 || r.Modes.CurrentModeID != tc.mode || r.Models.CurrentModelID != "local/m" {
				t.Fatalf("session/new: %+v", r)
			}
			var ids []string
			for _, m := range r.Models.AvailableModels {
				ids = append(ids, m.ModelID)
				var levels []string
				for _, e := range m.Meta.ReasoningEfforts {
					if e.Label == "" || (e.ID == "auto" && e.Label != "Auto") {
						t.Fatalf("bad effort: %+v", e)
					}
					levels = append(levels, e.ID)
				}
				want := map[string][]string{"local/m": {"auto", "low", "medium"}, "local/a": {"auto", "low", "high"}, "local/z": {"auto"}}[m.ModelID]
				if m.Name == "" || m.Meta.SupportsReasoningEffort != (len(want) > 1) || !slices.Equal(levels, want) {
					t.Fatalf("bad model: %+v", m)
				}
			}
			if !slices.Equal(ids, []string{"local/m", "local/a", "local/z"}) {
				t.Fatalf("model picker: %v", ids)
			}
			checkACPOptions(t, r, tc.mode, "local/m", tc.level, []string{"auto", "low", "medium"})
			acpState(t, false)
			if tc.name == "close" {
				c.call("session/close", acpObject{"sessionId": c.sid})
			}
			c.stop()
			acpState(t, false)
		})
	}
}

func acpPrompt(id, text string) acpObject {
	return acpObject{"sessionId": id, "prompt": []acpObject{{"type": "text", "text": text}}}
}

// Reassemble chunks so assertions are independent of how SSE tokens are split.
func checkACPTranscript(t *testing.T, updates []acpUpdate, want string, read bool) {
	t.Helper()
	var text strings.Builder
	var role, callID string
	var completed bool
	for _, u := range updates {
		switch u.SessionUpdate {
		case "user_message_chunk", "agent_message_chunk":
			var block struct{ Type, Text string }
			if err := json.Unmarshal(u.Content, &block); err != nil || block.Type != "text" {
				t.Fatalf("bad message: %s", u.Content)
			}
			if role != u.SessionUpdate {
				role = u.SessionUpdate
				if role == "user_message_chunk" {
					text.WriteString("<user>")
				} else {
					text.WriteString("<agent>")
				}
			}
			text.WriteString(block.Text)
		case "tool_call":
			role = ""
			text.WriteString("<read>")
			if callID != "" || u.ToolCallID == "" || u.Kind != "read" || u.Status != "in_progress" || u.Title == "" || u.RawInput.Path != "note.txt" || len(u.Locations) == 0 || filepath.Base(u.Locations[0].Path) != "note.txt" {
				t.Fatalf("read start: %+v", u)
			}
			callID = u.ToolCallID
		case "tool_call_update":
			if callID == "" || u.ToolCallID != callID || completed {
				t.Fatalf("unpaired tool update: %+v", u)
			}
			if u.Status == "completed" {
				if !bytes.Contains(u.RawOutput, []byte("file-evidence")) && !bytes.Contains(u.Content, []byte("file-evidence")) {
					t.Fatalf("missing read result: %+v", u)
				}
				text.WriteString("<done>")
				completed = true
			}
		}
	}
	if text.String() != want || completed != read || (callID != "") != read {
		t.Fatalf("transcript %q, tool=%q completed=%t; want %q, read=%t", text.String(), callID, completed, want, read)
	}
}

func (c *acpClient) turn(text, answer string, size, used int, read bool) {
	c.t.Helper()
	r, updates := c.call("session/prompt", acpPrompt(c.sid, text))
	if r.StopReason != "end_turn" {
		c.t.Fatalf("stopReason=%q", r.StopReason)
	}
	checkACPTranscript(c.t, updates, answer, read)
	var usage acpUpdate
	for _, u := range updates {
		if u.SessionUpdate == "usage_update" {
			usage = u
		}
	}
	if usage.Size != size || usage.Used != used {
		c.t.Fatalf("usage: %d/%d, want %d/%d", usage.Used, usage.Size, used, size)
	}
}

func TestACPTurnsAndRestart(t *testing.T) {
	// Opt out of both display storage (acpWorkspace) and live delivery.
	// The default-on SDK fixture separately checks summary vs. private deltas.
	t.Setenv("LCX_ACP_THOUGHT_STREAM", "0")
	var step atomic.Int32
	secondTurn := make(chan acpObject, 1)
	ws := acpWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		var body acpObject
		if err != nil || json.Unmarshal(raw, &body) != nil || bytes.Contains(raw, []byte(acpPrivate)) {
			t.Error("invalid request or leaked reasoning")
			http.Error(w, "bad request", 400)
			return
		}
		n := step.Add(1)
		model, effort := "primary", "low"
		if n == 3 {
			model, effort = "alternate", "high"
		}
		if body["model"] != model || body["reasoning_effort"] != effort {
			t.Errorf("request %d: model=%v effort=%v", n, body["model"], body["reasoning_effort"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"role":"assistant","reasoning_content":"`+acpPrivate+`"}}]}`+"\n\n")
		switch n {
		case 1:
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Inspecting."}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_read","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
		case 2:
			if !strings.Contains(wireToolOutputByID(body, "call_read"), "file-evidence") {
				t.Error("missing tool output on continuation")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Found it."},"finish_reason":"stop"}]}`+"\n\n")
		case 3:
			if !bytes.Contains(raw, []byte("Found it.")) || !bytes.Contains(raw, []byte("Next question.")) {
				t.Error("lost history on second turn")
			}
			secondTurn <- body
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Second answer."},"finish_reason":"stop"}]}`+"\n\n")
		default:
			t.Errorf("unexpected provider request %d", n)
			return
		}
		fmt.Fprintf(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":%d,\"completion_tokens\":8,\"total_tokens\":%d}}\n\ndata: [DONE]\n\n", n*100, n*100+8)
	}, "low")
	if err := os.WriteFile(filepath.Join(ws, "note.txt"), []byte("file-evidence\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := startACP(t)
	c.bind("session/new", ws)
	c.turn("Read note.txt.", "<agent>Inspecting.<read><done><agent>Found it.", 32000, 200, true)
	c.call("session/set_mode", acpObject{"sessionId": c.sid, "modeId": "read-only"})
	for _, change := range []struct{ key, value, level string }{{"model", "local/a", "low"}, {"thought_level", "high", "high"}} {
		r, _ := c.call("session/set_config_option", acpObject{"sessionId": c.sid, "configId": change.key, "value": change.value})
		checkACPOptions(t, r, "read-only", "local/a", change.level, []string{"auto", "low", "high"})
	}
	c.turn("Next question.", "<agent>Second answer.", 64000, 300, false)
	select {
	case body := <-secondTurn:
		tools := wireToolNames(t, body)
		if !slices.Contains(tools, "read_file") || slices.Contains(tools, "write_file") {
			t.Fatalf("read-only tools: %v", tools)
		}
	default:
		t.Fatal("no second-turn provider request")
	}
	c.stop()

	// Add a genuine runtime-origin row to make filtering non-vacuous even if
	// this particular pair of turns needed no internal steering.
	store, err := session.OpenContext(t.Context(), acpState(t, true))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.AppendMessage(t.Context(), c.sid, "user", protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "[runtime] internal steering"})
	if closeErr := store.Close(); err != nil || closeErr != nil {
		t.Fatalf("append notice: %v, close: %v", err, closeErr)
	}

	restarted := startACP(t)
	restarted.sid = c.sid
	list, _ := restarted.call("session/list", acpObject{"cwd": ws})
	if len(list.Sessions) != 1 || list.Sessions[0].SessionID != c.sid || list.Sessions[0].Cwd != ws {
		t.Fatalf("sessions: %+v", list.Sessions)
	}
	loaded, history := restarted.bind("session/load", ws)
	if loaded.Models.CurrentModelID != "local/a" {
		t.Fatalf("lost pinned model: %+v", loaded.Models)
	}
	checkACPTranscript(t, history, "<user>Read note.txt.<agent>Inspecting.<read><done><agent>Found it.<user>Next question.<agent>Second answer.", true)
	restarted.call("session/close", acpObject{"sessionId": c.sid})
	restarted.bind("session/resume", ws)
	restarted.stop()
	acpState(t, true)
}

func TestACPBrokenStdoutExitsThroughMain(t *testing.T) {
	isolatedCLIEnv(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "acp")
	cmd.Env = append(os.Environ(), "LCX_TEST_RUN_MAIN=1")
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n")
	cmd.Stdout = w
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || !strings.Contains(stderr.String(), "lcx:") {
		t.Fatalf("closed output bypassed normal shutdown: %v, %s", err, stderr.String())
	}
}

func TestACPCancelBlockedPrompt(t *testing.T) {
	started, aborted := make(chan struct{}, 1), make(chan struct{}, 1)
	ws := acpWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case started <- struct{}{}:
		case <-t.Context().Done():
			return
		}
		select {
		case <-r.Context().Done():
		case <-t.Context().Done():
			return
		}
		select {
		case aborted <- struct{}{}:
		case <-t.Context().Done():
		}
	}, "low")
	c := startACP(t)
	c.bind("session/new", ws)
	pending := c.send("session/prompt", acpPrompt(c.sid, "Wait."))
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("prompt did not reach provider")
	}
	conflict, _ := c.reply(c.send("session/prompt", acpPrompt(c.sid, "Overlap.")))
	if conflict.Error == nil || conflict.Error.Message == "" || conflict.Error.Code == -32000 {
		t.Fatalf("overlapping turn accepted: %+v", conflict)
	}
	c.send("session/cancel", acpObject{"sessionId": c.sid})
	f, _ := c.reply(pending)
	var result acpResult
	if f.Error != nil || json.Unmarshal(f.Result, &result) != nil || result.StopReason != "cancelled" {
		t.Fatalf("cancelled prompt: result=%s error=%+v", f.Result, f.Error)
	}
	select {
	case <-aborted:
	case <-time.After(3 * time.Second):
		t.Fatal("provider request not cancelled")
	}
	c.stop()
}

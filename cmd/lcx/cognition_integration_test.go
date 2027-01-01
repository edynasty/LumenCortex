package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	lcx "github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

type sseToolCall struct {
	ID   string
	Name string
	Args any
}

type sseReply struct {
	StatusCode int
	ErrorBody  string
	Text       string
	ToolCalls  []sseToolCall
}

type recordedWireReq struct {
	Step int
	Body map[string]any
}

type scriptedSSEServer struct {
	*httptest.Server
	mu      sync.Mutex
	reqs    []recordedWireReq
	handler func(step int, body map[string]any) sseReply
}

func newScriptedSSEServer(t *testing.T, handler func(step int, body map[string]any) sseReply) *scriptedSSEServer {
	t.Helper()
	s := &scriptedSSEServer{handler: handler}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		step := len(s.reqs)
		s.reqs = append(s.reqs, recordedWireReq{Step: step, Body: body})
		fn := s.handler
		s.mu.Unlock()

		reply := fn(step, body)
		if reply.StatusCode >= 400 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(reply.StatusCode)
			if reply.ErrorBody != "" {
				_, _ = w.Write([]byte(reply.ErrorBody))
			} else {
				_, _ = w.Write([]byte(`{"error":{"message":"scripted failure","type":"invalid_request_error"}}`))
			}
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		if len(reply.ToolCalls) > 0 {
			deltas := make([]map[string]any, 0, len(reply.ToolCalls))
			for idx, tc := range reply.ToolCalls {
				rawArgs, _ := json.Marshal(tc.Args)
				deltas = append(deltas, map[string]any{
					"index": idx,
					"id":    tc.ID,
					"type":  "function",
					"function": map[string]any{
						"name":      tc.Name,
						"arguments": string(rawArgs),
					},
				})
			}
			chunk, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{
					"delta":         map[string]any{"role": "assistant", "tool_calls": deltas},
					"finish_reason": "tool_calls",
				}},
				"usage": map[string]any{"prompt_tokens": 20, "completion_tokens": 10, "total_tokens": 30},
			})
			_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			return
		}

		chunk, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta":         map[string]any{"role": "assistant", "content": reply.Text},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 20, "completion_tokens": 8, "total_tokens": 28},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *scriptedSSEServer) setHandler(fn func(step int, body map[string]any) sseReply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handler = fn
}

func (s *scriptedSSEServer) requests() []recordedWireReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedWireReq(nil), s.reqs...)
}

func isolatedCLIEnv(t *testing.T) (globalFile, ws string) {
	t.Helper()
	globalFile, ws = cliEnv(t)
	home := filepath.Dir(filepath.Dir(globalFile))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	for _, k := range []string{"LCX_COGNITION", "LCX_COGNITION_MAINTAINER", "LCX_COGNITION_AUTO", "LCX_COGNITION_MAX_STEPS", "LCX_COGNITION_TIMEOUT"} {
		t.Setenv(k, "")
	}
	return globalFile, ws
}

func runCLISubprocess(t *testing.T, ws string, extraEnv map[string]string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = ws
	env := append(os.Environ(), "LCX_TEST_RUN_MAIN=1")
	for k, v := range extraEnv {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func wireToolNames(t *testing.T, body map[string]any) []string {
	t.Helper()
	rawTools, ok := body["tools"].([]any)
	if !ok {
		t.Fatalf("missing tools array in wire body: %#v", body["tools"])
	}
	names := make([]string, 0, len(rawTools))
	for _, entry := range rawTools {
		m, _ := entry.(map[string]any)
		fn, _ := m["function"].(map[string]any)
		if name, _ := fn["name"].(string); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// Compare capabilities by name: replacing a tool with another is a regression
// even if the number of tools is unchanged. This fixture uses the full policy.
func assertCLIWireTools(t *testing.T, body map[string]any, cognition, history bool) {
	t.Helper()
	want := strings.Fields(`apply_patch bash edit_go edit_lines find_files job_cancel job_extend job_list job_output job_status job_wait
		list_dir note_remove note_write probe read_file read_output read_thread replace_in_file search_text usage_status use_extension
		work_unit_create work_unit_list work_unit_update write_file`)
	if history {
		want = append(want, "recall")
	}
	if cognition {
		want = append(want, "read_knowledge", "recall_experiences", "adopt_experience", "apply_experience", "propose_experience", "assess_cognition")
	}
	got := wireToolNames(t, body)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("cognition=%t wire tools:\n got %v\nwant %v", cognition, got, want)
	}
}

func wireToolOutputByID(body map[string]any, callID string) string {
	msgs, _ := body["messages"].([]any)
	for i := len(msgs) - 1; i >= 0; i-- {
		m, _ := msgs[i].(map[string]any)
		if m["role"] == "tool" && m["tool_call_id"] == callID {
			if c, ok := m["content"].(string); ok {
				return c
			}
		}
	}
	return ""
}

func wireHasCognitionIndex(body map[string]any) bool {
	msgs, _ := body["messages"].([]any)
	for _, raw := range msgs {
		m, _ := raw.(map[string]any)
		if m["role"] == "user" {
			if c, _ := m["content"].(string); strings.Contains(c, "[runtime] Project cognition index") {
				return true
			}
		}
	}
	return false
}

func wireMaintenanceRefs(body map[string]any) []string {
	msgs, _ := body["messages"].([]any)
	for _, raw := range msgs {
		m, _ := raw.(map[string]any)
		if m["role"] != "user" {
			continue
		}
		content, _ := m["content"].(string)
		if !strings.HasPrefix(content, "Maintenance batch.") {
			continue
		}
		_, payload, ok := strings.Cut(content, "\n")
		if !ok {
			return nil
		}
		var batch struct {
			Sources []struct {
				Ref string `json:"ref"`
			} `json:"sources"`
		}
		if err := json.Unmarshal([]byte(payload), &batch); err != nil {
			return nil
		}
		refs := make([]string, len(batch.Sources))
		for i, src := range batch.Sources {
			refs[i] = src.Ref
		}
		return refs
	}
	return nil
}

func openWorkspaceDB(t *testing.T, ws string, readOnly bool) (*sql.DB, string) {
	t.Helper()
	out, errOut, err := runCLISubprocess(t, ws, nil, "health")
	if err != nil {
		t.Fatalf("health: %v stderr=%s", err, errOut)
	}
	var h struct {
		Database string `json:"database"`
	}
	if err := json.Unmarshal([]byte(out), &h); err != nil || h.Database == "" {
		t.Fatalf("health json=%s err=%v", out, err)
	}
	dsn := "file:" + filepath.ToSlash(h.Database)
	if readOnly {
		dsn += "?mode=ro"
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, h.Database
}

func countTableRows(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func globalFor32K(url string) string {
	return fmt.Sprintf(`{
	  "model": "local/m",
	  "providers": {"local": {
	    "settings": {"baseURL": %q, "apiKey": "{env:LOCAL_TEST_KEY}", "headers": {"X-Org": "acme"}},
	    "models": {
	      "m": {"modelID": "upstream-model", "limit": {"context": 32000, "output": 1000},
	        "reasoning": {"format": "reasoning-effort", "efforts": ["low", "high"]}},
	      "maint": {"modelID": "upstream-maintainer", "limit": {"context": 32000, "output": 1000}}
	    }
	  }}
	}`, url)
}

func TestCLIOptInReadOnlySubagents(t *testing.T) {
	global, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "test-only")
	t.Setenv("LCX_POLICY", "full")
	t.Setenv("LCX_COGNITION", "0")
	t.Setenv("LCX_DEADLINE", "30s")
	t.Setenv("LCX_MAX_STEPS", "5")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	server := newScriptedSSEServer(t, func(i int, body map[string]any) sseReply {
		if i == 0 {
			return sseReply{ToolCalls: []sseToolCall{{ID: "launch", Name: "spawn_subagent", Args: map[string]any{"goal": "inspect tests"}}}}
		}
		raw := wireToolOutputByID(body, "launch")
		if raw == "" {
			return sseReply{Text: "child findings"}
		}
		var node lcx.SubagentNode
		if json.Unmarshal([]byte(raw), &node) != nil || node.SessionID == "" {
			return sseReply{Text: "launch failed"}
		}
		result := wireToolOutputByID(body, "wait")
		if result == "" {
			return sseReply{ToolCalls: []sseToolCall{{ID: "wait", Name: "wait_subagent", Args: map[string]any{"child_session_id": node.SessionID, "timeout_seconds": 10}}}}
		}
		if strings.Contains(result, "child findings") {
			return sseReply{Text: "parent delivered"}
		}
		return sseReply{Text: "missing child"}
	})
	writeConfig(t, global, globalFor32K(server.URL))
	run := func(args ...string) lcx.AgentResult {
		t.Helper()
		out, errOut, err := runCLISubprocess(t, ws, map[string]string{"LCX_SUBAGENTS": "1"}, args...)
		var result lcx.AgentResult
		if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Status != "completed" || result.SessionID == "" {
			t.Fatalf("CLI %v: %v %s %s", args, err, out, errOut)
		}
		return result
	}
	result := run("agent", "ask one reader")
	reqs := server.requests()
	if result.Final != "parent delivered" || len(reqs) != 4 || result.Spend.ModelRequests != 3 {
		t.Fatalf("parent final=%q spend=%+v; requests=%d", result.Final, result.Spend, len(reqs))
	}
	children := 0
	for _, req := range reqs {
		names := wireToolNames(t, req.Body)
		for _, name := range []string{"wakeup_schedule", "wakeup_cancel", "start_task", "read_knowledge"} {
			if slices.Contains(names, name) {
				t.Fatalf("unexpected authority %s", name)
			}
		}
		if !slices.Contains(names, "spawn_subagent") {
			children++
			if slices.Contains(names, "bash") || slices.Contains(names, "write_file") || !slices.Contains(names, "search_text") {
				t.Fatalf("child tools %v", names)
			}
		} else if !slices.Contains(names, "wait_subagent") || !slices.Contains(names, "bash") {
			t.Fatalf("parent tools %v", names)
		}
	}
	if children != 1 {
		t.Fatalf("got %d child requests", children)
	}
	server.setHandler(func(int, map[string]any) sseReply { return sseReply{Text: "resumed"} })
	if resumed := run("resume", result.SessionID); resumed.Final != "resumed" || len(server.requests()) != 5 || !slices.Contains(wireToolNames(t, server.requests()[4].Body), "spawn_subagent") {
		t.Fatal("resume lost explicit grant")
	}
	out, errOut, err := runCLISubprocess(t, ws, map[string]string{"LCX_SUBAGENTS": "0"}, "resume", result.SessionID)
	if err != nil || !strings.Contains(out, "resumed") || len(server.requests()) != 6 || slices.Contains(wireToolNames(t, server.requests()[5].Body), "spawn_subagent") {
		t.Fatalf("resume inherited authority: %v %s", err, errOut)
	}
	_, errOut, err = runCLISubprocess(t, ws, map[string]string{"LCX_SUBAGENTS": "maybe"}, "agent", "invalid")
	if err == nil || !strings.Contains(errOut, "LCX_SUBAGENTS") || len(server.requests()) != 6 {
		t.Fatalf("malformed opt-in: %v %s", err, errOut)
	}
}

func TestRedGreenCLICognitionDefaultActivation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalFile, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "rg-key")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_POLICY", "full")

	srv := newScriptedSSEServer(t, func(int, map[string]any) sseReply {
		return sseReply{Text: "ok"}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))

	out, errOut, err := runCLISubprocess(t, ws, nil, "agent", "verify default cognition activation")
	if err != nil {
		t.Fatalf("agent failed: %v stdout=%s stderr=%s", err, out, errOut)
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 wire request, got %d", len(reqs))
	}
	assertCLIWireTools(t, reqs[0].Body, true, false)

	db, _ := openWorkspaceDB(t, ws, true)
	if n := countTableRows(t, db, "maintenance_state"); n != 1 {
		t.Fatalf("expected maintenance_state=1, got %d", n)
	}
	if stOut, stErr, err := runCLISubprocess(t, ws, nil, "cognition", "status"); err != nil || !strings.Contains(stOut, `"enabled": true`) {
		t.Fatalf("cognition status failed: %v stdout=%s stderr=%s", err, stOut, stErr)
	}
}

func TestCognitionEnvAndArgsFailClosed(t *testing.T) {
	for _, tc := range []struct {
		env map[string]string
	}{
		{map[string]string{"LCX_COGNITION": "not-a-bool"}},
		{map[string]string{"LCX_COGNITION_MAINTAINER": "invalid-model-ref"}},
		{map[string]string{"LCX_COGNITION_AUTO": "not-a-bool"}},
		{map[string]string{"LCX_COGNITION_MAX_STEPS": "0"}},
		{map[string]string{"LCX_COGNITION_MAX_STEPS": "-3"}},
		{map[string]string{"LCX_COGNITION_TIMEOUT": "0s"}},
		{map[string]string{"LCX_COGNITION_TIMEOUT": "bogus"}},
		{map[string]string{"LCX_COGNITION": "0", "LCX_COGNITION_TIMEOUT": "bogus"}},
	} {
		for _, k := range []string{"LCX_COGNITION", "LCX_COGNITION_MAINTAINER", "LCX_COGNITION_AUTO", "LCX_COGNITION_MAX_STEPS", "LCX_COGNITION_TIMEOUT"} {
			t.Setenv(k, "")
		}
		for k, v := range tc.env {
			t.Setenv(k, v)
		}
		if _, err := cognitionConfigFromEnv(); err == nil {
			t.Fatalf("expected error for env %+v", tc.env)
		}
	}
	if _, _, _, err := parseCognitionAssessArgs([]string{"--query", "hello"}); err == nil {
		t.Fatal("expected assess without --session to fail")
	}
	if _, _, _, err := parseCognitionAssessArgs([]string{"--session", "s1", "--session", "s2"}); err == nil {
		t.Fatal("expected duplicate --session in assess to fail")
	}
	if _, _, _, err := parseCognitionAssessArgs([]string{"--session", "s1", "--query", "q1", "--query", "q2"}); err == nil {
		t.Fatal("expected duplicate --query in assess to fail")
	}
	if _, _, _, err := parseCognitionAssessArgs([]string{"--session", "--query", "q1"}); err == nil {
		t.Fatal("expected flag-as-value --session --query in assess to fail")
	}
	if _, _, _, err := parseCognitionExperienceArgs([]string{"exp_1"}); err == nil {
		t.Fatal("expected experience without --session to fail")
	}
	if _, _, _, err := parseCognitionExperienceArgs([]string{"--session", "s1", "--session", "s2", "exp_1"}); err == nil {
		t.Fatal("expected duplicate --session in experience to fail")
	}
	if _, _, _, err := parseCognitionExperienceArgs([]string{"--session", "--bad", "exp_1"}); err == nil {
		t.Fatal("expected flag-as-value --session in experience to fail")
	}
	if _, _, _, err := parseCognitionExperienceArgs([]string{"--session", "s1", "exp_1", "-1"}); err == nil {
		t.Fatal("expected negative experience version to fail")
	}
	if _, _, _, err := parseCognitionRecallExpArgs([]string{"--session", "s1", "--session", "s2", "query"}); err == nil {
		t.Fatal("expected duplicate --session in recall-experiences to fail")
	}
	if _, _, _, err := parseCognitionRecallExpArgs([]string{"--session", "--bad", "query"}); err == nil {
		t.Fatal("expected flag-as-value --session in recall-experiences to fail")
	}
	if _, _, _, err := parseCognitionRecallExpArgs([]string{"--session", "s1", "query", "99"}); err == nil {
		t.Fatal("expected out-of-range recall limit to fail")
	}
}

func TestCLICognitionOptOutAndRefusalWhenAlreadyEnabled(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalFile, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "optout-key")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_POLICY", "full")

	srv := newScriptedSSEServer(t, func(int, map[string]any) sseReply {
		return sseReply{Text: "baseline non-cognitive"}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))

	// A fresh workspace with cognition disabled exposes only its baseline tools and writes no cognitive state.
	out, errOut, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "agent", "say hello")
	if err != nil {
		t.Fatalf("agent with LCX_COGNITION=0: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	var baseRes lcx.AgentResult
	if err := json.Unmarshal([]byte(out), &baseRes); err != nil {
		t.Fatalf("decode agent result: %v\n%s", err, out)
	}
	if baseRes.Status != "completed" || baseRes.Cognition != nil {
		t.Fatalf("unexpected result when LCX_COGNITION=0: %+v", baseRes)
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 SSE request, got %d", len(reqs))
	}
	if stream, _ := reqs[0].Body["stream"].(bool); !stream {
		t.Fatalf("expected stream=true, got %v", reqs[0].Body["stream"])
	}
	assertCLIWireTools(t, reqs[0].Body, false, false)
	db, _ := openWorkspaceDB(t, ws, true)
	for _, tbl := range []string{"maintenance_state", "maintenance_sources", "cognition_nodes", "cognition_proposals", "cognition_decisions", "cognition_applications", "derived_origins"} {
		if n := countTableRows(t, db, tbl); n != 0 {
			t.Fatalf("expected %s=0 with LCX_COGNITION=0, got %d", tbl, n)
		}
	}

	// 1b. Reviewer F1 & F2 regressions on an un-enabled workspace DB:
	// - LCX_COGNITION=0 `cognition enable` must fail closed without writing maintenance_state.
	// - `resume no-such-session` (default LCX_COGNITION=true) must fail closed on missing session before writing maintenance_state.
	if _, enErr, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "cognition", "enable"); err == nil || !strings.Contains(enErr, "LCX_COGNITION=0") {
		t.Fatalf("expected LCX_COGNITION=0 cognition enable to fail closed, got err=%v stderr=%s", err, enErr)
	}
	if n := countTableRows(t, db, "maintenance_state"); n != 0 {
		t.Fatalf("LCX_COGNITION=0 cognition enable mutated maintenance_state: %d", n)
	}
	if _, resMissingErr, err := runCLISubprocess(t, ws, nil, "resume", "session_nonexistent_id"); err == nil {
		t.Fatalf("expected resume missing session to fail, stderr=%s", resMissingErr)
	}
	if n := countTableRows(t, db, "maintenance_state"); n != 0 {
		t.Fatalf("refused resume missing session mutated maintenance_state on un-enabled DB: %d", n)
	}

	// 2. Enable cognition via a default agent run.
	out2, errOut2, err := runCLISubprocess(t, ws, nil, "agent", "enable cognition")
	if err != nil {
		t.Fatalf("default agent: %v\nstdout=%s\nstderr=%s", err, out2, errOut2)
	}
	var cogRes lcx.AgentResult
	if err := json.Unmarshal([]byte(out2), &cogRes); err != nil {
		t.Fatal(err)
	}
	assertCLIWireTools(t, srv.requests()[1].Body, true, true)

	// 3. CC-TB2-002A regression: once persistent cognition is enabled in this workspace DB,
	// LCX_COGNITION=0 must fail closed before creating any session or sending any model request.
	sessionsBefore := countTableRows(t, db, "sessions")
	reqsBefore := len(srv.requests())
	_, refusalErr, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "agent", "sentinel-must-not-create-session")
	if err == nil || !strings.Contains(refusalErr, "LCX_COGNITION=0 refused") {
		t.Fatalf("expected fail-closed refusal for LCX_COGNITION=0 on enabled DB, got err=%v stderr=%s", err, refusalErr)
	}
	if sessionsAfter := countTableRows(t, db, "sessions"); sessionsAfter != sessionsBefore {
		t.Fatalf("refused LCX_COGNITION=0 created orphan session: before=%d after=%d", sessionsBefore, sessionsAfter)
	}
	if len(srv.requests()) != reqsBefore {
		t.Fatalf("refused LCX_COGNITION=0 sent model request")
	}
	if _, resumeRefusal, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "resume", cogRes.SessionID); err == nil || !strings.Contains(resumeRefusal, "LCX_COGNITION=0 refused") {
		t.Fatalf("expected resume with LCX_COGNITION=0 on enabled DB to fail closed, got err=%v stderr=%s", err, resumeRefusal)
	}
	reqsBeforeMaintRefusal := len(srv.requests())
	if _, maintRefusal, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "cognition", "maintain"); err == nil || !strings.Contains(maintRefusal, "LCX_COGNITION=0") {
		t.Fatalf("expected cognition maintain with LCX_COGNITION=0 to fail closed, got err=%v stderr=%s", err, maintRefusal)
	}
	if len(srv.requests()) != reqsBeforeMaintRefusal {
		t.Fatal("refused LCX_COGNITION=0 cognition maintain sent a model request")
	}
}

func TestCLICognitionSingleSessionLifecycleAndAuditSubcommands(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalFile, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "single-session-key")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_POLICY", "full")

	proposal := knowledge.ExperienceProposal{
		ProblemPattern:  "verify README exists before finishing",
		ProblemType:     "inspection",
		Context:         "Fresh repository with no pre-approved host checks.",
		ProposedCause:   "Single-session trial without check bindings extracts needs_evidence.",
		Preconditions:   []knowledge.Assertion{{Kind: knowledge.AssertFileExists, Target: "README.md", Value: "present"}},
		Strategy:        []string{"Read README.md before finalizing."},
		ExpectedOutcome: knowledge.Assertion{Kind: knowledge.AssertFileExists, Target: "README.md", Value: "present"},
		ExpectedResult:  "passed",
		CitedPaths:      []string{"README.md"},
	}

	srv := newScriptedSSEServer(t, func(step int, body map[string]any) sseReply {
		switch step {
		case 0:
			return sseReply{ToolCalls: []sseToolCall{{ID: "read_1", Name: "read_file", Args: map[string]any{"path": "README.md"}}}}
		case 1:
			return sseReply{ToolCalls: []sseToolCall{
				{ID: "assess_1", Name: "assess_cognition", Args: map[string]any{"query": "README", "ids": []string{}, "action": "continue"}},
				{ID: "prop_1", Name: "propose_experience", Args: map[string]any{"proposal": proposal}},
			}}
		default:
			if out := wireToolOutputByID(body, "assess_1"); !strings.Contains(out, `"recommendation"`) {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "unexpected assess_cognition output: " + out}
			}
			if out := wireToolOutputByID(body, "prop_1"); !strings.Contains(out, `"state":"pending"`) {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "unexpected propose_experience output: " + out}
			}
			return sseReply{Text: "single session completed"}
		}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))

	out, errOut, err := runCLISubprocess(t, ws, map[string]string{"LCX_EVENTS": "1"}, "agent", "inspect readme")
	if err != nil {
		t.Fatalf("agent: %v\nstdout=%s\nstderr=%s", err, out, errOut)
	}
	var res lcx.AgentResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("decode AgentResult: %v\n%s", err, out)
	}
	if res.Status != "completed" || res.Cognition == nil || res.Cognition.Extracted != 1 || len(res.Cognition.Errors) != 0 {
		t.Fatalf("unexpected AgentResult: %+v", res)
	}
	if !strings.Contains(errOut, `"cognition.finalized"`) {
		t.Fatalf("expected cognition.finalized event in LCX_EVENTS stream, got:\n%s", errOut)
	}

	reqs := srv.requests()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 SSE steps, got %d", len(reqs))
	}
	if wireHasCognitionIndex(reqs[0].Body) {
		t.Fatal("fresh single-session run unexpectedly injected non-empty Project cognition index")
	}

	// Verify official CLI read-only audit subcommands (no SQLite bypass required).
	if _, emptyScopeErr, err := runCLISubprocess(t, ws, nil, "cognition", "scope", "", "project"); err == nil {
		t.Fatalf("expected cognition scope with empty session id to fail closed, stderr=%s", emptyScopeErr)
	}
	if _, emptyCgErr, err := runCLISubprocess(t, ws, nil, "cognition", "context-graph", "   "); err == nil {
		t.Fatalf("expected cognition context-graph with blank session id to fail closed, stderr=%s", emptyCgErr)
	}
	for _, kind := range []string{"project", "workspace", "session", "reader", "source"} {
		scopeOut, scopeErr, err := runCLISubprocess(t, ws, nil, "cognition", "scope", res.SessionID, kind)
		if err != nil {
			t.Fatalf("cognition scope %s: %v stderr=%s", kind, err, scopeErr)
		}
		var sc lcx.CognitiveScope
		if err := json.Unmarshal([]byte(scopeOut), &sc); err != nil || string(sc.Kind) != kind || sc.OwnerID == "" || sc.ProjectID == "" {
			t.Fatalf("invalid scope %s: %s err=%v", kind, scopeOut, err)
		}
	}

	cgOut, cgErr, err := runCLISubprocess(t, ws, nil, "cognition", "context-graph", res.SessionID)
	if err != nil {
		t.Fatalf("cognition context-graph: %v stderr=%s", err, cgErr)
	}
	var cg lcx.ContextGraphView
	if err := json.Unmarshal([]byte(cgOut), &cg); err != nil || cg.SessionID != res.SessionID {
		t.Fatalf("invalid ContextGraphView: %s err=%v", cgOut, err)
	}
	var expNodeID string
	for _, n := range cg.Nodes {
		if n.Kind == "experience" {
			expNodeID = strings.TrimPrefix(n.ID, "experience:")
		}
	}
	if expNodeID == "" {
		t.Fatalf("expected experience node in ContextGraphView, got nodes=%+v", cg.Nodes)
	}

	expOut, expErr, err := runCLISubprocess(t, ws, nil, "cognition", "experience", "--session", res.SessionID, expNodeID)
	if err != nil {
		t.Fatalf("cognition experience: %v stderr=%s", err, expErr)
	}
	var expNode lcx.CognitiveNode
	if err := json.Unmarshal([]byte(expOut), &expNode); err != nil || expNode.Experience == nil {
		t.Fatalf("decode experience node: %v %s", err, expOut)
	}
	if expNode.Experience.State != knowledge.ExperienceNeedsEvidence || expNode.Experience.Validation.Reason != "outcome_not_qualified" {
		t.Fatalf("expected needs_evidence/outcome_not_qualified without host checks, got state=%q reason=%q", expNode.Experience.State, expNode.Experience.Validation.Reason)
	}
	if expNode.Experience.Origin.Source.SessionID != res.SessionID || expNode.Experience.Origin.Source.RunID == "" {
		t.Fatalf("missing provenance on extracted experience: %+v", expNode.Experience.Origin)
	}
	expVerOut, expVerErr, err := runCLISubprocess(t, ws, nil, "cognition", "experience", "--session="+res.SessionID, expNodeID, strconv.FormatInt(expNode.Version, 10))
	if err != nil {
		t.Fatalf("cognition experience with explicit version: %v stderr=%s", err, expVerErr)
	}
	var expVerNode lcx.CognitiveNode
	if err := json.Unmarshal([]byte(expVerOut), &expVerNode); err != nil || expVerNode.ID != expNodeID || expVerNode.Version != expNode.Version {
		t.Fatalf("unexpected explicit-version experience node: %s err=%v", expVerOut, err)
	}

	assessOut, assessErr, err := runCLISubprocess(t, ws, nil, "cognition", "assess", "--session", res.SessionID, "--query", "verify README", expNodeID)
	if err != nil {
		t.Fatalf("cognition assess: %v stderr=%s", err, assessErr)
	}
	var assessed lcx.CognitiveAssessment
	if err := json.Unmarshal([]byte(assessOut), &assessed); err != nil || assessed.Recommendation == "" {
		t.Fatalf("invalid cognition assess output: %s err=%v", assessOut, err)
	}

	recallOut, recallErr, err := runCLISubprocess(t, ws, nil, "cognition", "recall-experiences", "--session", res.SessionID, "verify README", "5")
	if err != nil {
		t.Fatalf("cognition recall-experiences: %v stderr=%s", err, recallErr)
	}
	var matches []lcx.ExperienceMatch
	if err := json.Unmarshal([]byte(recallOut), &matches); err != nil || len(matches) != 1 || matches[0].ID != expNodeID {
		t.Fatalf("unexpected recall-experiences output: %s err=%v", recallOut, err)
	}

	db, _ := openWorkspaceDB(t, ws, true)
	var execOrigins int
	if err := db.QueryRow(`SELECT COUNT(*) FROM derived_origins WHERE session_id = ? AND kind = 'execution' AND tool_name = 'read_file'`, res.SessionID).Scan(&execOrigins); err != nil || execOrigins != 1 {
		t.Fatalf("expected RecordExperienceActions to record read_file execution origin, got %d err=%v", execOrigins, err)
	}
}

func TestCLICognitionSynchronousAutoMaintainWithoutShutdownRace(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalFile, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "auto-maint-key")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_POLICY", "read-only")

	srv := newScriptedSSEServer(t, func(_ int, body map[string]any) sseReply {
		if refs := wireMaintenanceRefs(body); len(refs) > 0 {
			cand, _ := json.Marshal(map[string]any{
				"candidates": []any{map[string]any{
					"claimType":  "fact",
					"subject":    "readme status",
					"claim":      "README.md documents the scratch repository.",
					"rationale":  "Observed during task inspection.",
					"sourceRefs": []string{refs[0]},
					"citedPaths": []string{"README.md"},
				}},
			})
			return sseReply{Text: string(cand)}
		}
		return sseReply{Text: "task finished"}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))

	// CC-TB2-002B regression: LCX_COGNITION_AUTO=1 runs MaintainCognition synchronously before
	// engine.Close(), so it never races stopCognition() and commits cursorRevision == dirtyRevision.
	// Also verify LCX_COGNITION_MAINTAINER, LCX_COGNITION_MAX_STEPS, and LCX_COGNITION_TIMEOUT route
	// the maintainer pass to the configured maintainer model rather than the default agent model.
	maintEnv := map[string]string{
		"LCX_COGNITION_AUTO":       "1",
		"LCX_COGNITION_MAINTAINER": "local/maint",
		"LCX_COGNITION_MAX_STEPS":  "4",
		"LCX_COGNITION_TIMEOUT":    "30s",
	}
	out, errOut, err := runCLISubprocess(t, ws, maintEnv, "agent", "summarize readme")
	if err != nil {
		t.Fatalf("agent with LCX_COGNITION_AUTO=1: %v\nout=%s\nstderr=%s", err, out, errOut)
	}
	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests (1 agent + 1 synchronous maintainer), got %d", len(reqs))
	}
	if gotAgentModel, _ := reqs[0].Body["model"].(string); gotAgentModel != "upstream-model" {
		t.Fatalf("expected main agent model upstream-model, got %q", gotAgentModel)
	}
	if gotMaintModel, _ := reqs[1].Body["model"].(string); gotMaintModel != "upstream-maintainer" {
		t.Fatalf("expected maintainer model upstream-maintainer from LCX_COGNITION_MAINTAINER, got %q", gotMaintModel)
	}

	statusOut, statusErr, err := runCLISubprocess(t, ws, nil, "cognition", "status")
	if err != nil {
		t.Fatalf("cognition status: %v stderr=%s", err, statusErr)
	}
	var st struct {
		Enabled bool                     `json:"enabled"`
		State   session.MaintenanceState `json:"state"`
	}
	if err := json.Unmarshal([]byte(statusOut), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || st.State.Dirty == 0 || st.State.Cursor != st.State.Dirty || st.State.Pending != "idle" || st.State.LastError != "" {
		t.Fatalf("expected completed synchronous maintenance without race, got state=%+v", st.State)
	}

	readOut, _, err := runCLISubprocess(t, ws, nil, "cognition", "read")
	if err != nil || !strings.Contains(readOut, "kc_") {
		t.Fatalf("expected kc_* candidate from synchronous auto-maintain, got out=%s err=%v", readOut, err)
	}
	var listView struct {
		Candidates []struct {
			ID string `json:"id"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal([]byte(readOut), &listView); err != nil || len(listView.Candidates) == 0 || !strings.HasPrefix(listView.Candidates[0].ID, "kc_") {
		t.Fatalf("decode cognition read list: %v out=%s", err, readOut)
	}
	singleReadOut, singleReadErr, err := runCLISubprocess(t, ws, nil, "cognition", "read", listView.Candidates[0].ID)
	if err != nil || !strings.Contains(singleReadOut, listView.Candidates[0].ID) || !strings.Contains(singleReadOut, "README.md documents the scratch repository.") {
		t.Fatalf("cognition read <kc_id> failed: err=%v out=%s stderr=%s", err, singleReadOut, singleReadErr)
	}

	// Verify main run is unaffected even if the synchronous maintainer fails (HTTP 400).
	srv.setHandler(func(_ int, body map[string]any) sseReply {
		if len(wireMaintenanceRefs(body)) > 0 {
			return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: `{"error":{"message":"maintainer bad request"}}`}
		}
		return sseReply{Text: "second task finished"}
	})
	out2, errOut2, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION_AUTO": "1"}, "agent", "second task")
	if err != nil {
		t.Fatalf("main agent run should succeed even when maintainer fails: err=%v out=%s stderr=%s", err, out2, errOut2)
	}
	var res2 lcx.AgentResult
	if err := json.Unmarshal([]byte(out2), &res2); err != nil || res2.Status != "completed" {
		t.Fatalf("invalid stdout AgentResult after maintainer failure: %s err=%v", out2, err)
	}
	if !strings.Contains(errOut2, "cognitive maintenance warning") {
		t.Fatalf("expected warning on stderr when maintainer fails, got: %s", errOut2)
	}
}

func TestCLICognitionCrossSessionClosedLoopNegativeLearningIsolationAndRecovery(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalFile, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "closed-loop-key")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_DISABLE_RETRIES", "true")
	t.Setenv("LCX_POLICY", "full")

	projectCfg := filepath.Join(ws, config.FileName)
	writeConfig(t, projectCfg, `{
	  "checks": {
	    "port": {"kind": "test", "command": ". ./config.env && test \"$PORT\" = 8080", "required": false},
	    "reused": {"kind": "test", "command": "grep -qx ready build/reused && ! test -f build/poison", "required": false},
	    "reused2": {"kind": "test", "command": "grep -qx ready build/reused2", "required": false}
	  }
	}`)
	if err := os.WriteFile(filepath.Join(ws, "config.env"), []byte("PORT=8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, ws, "add", config.FileName, "config.env")
	gitRun(t, ws, "commit", "-m", "add config and checks")

	srv := newScriptedSSEServer(t, func(int, map[string]any) sseReply { return sseReply{Text: "unused"} })
	writeConfig(t, globalFile, fmt.Sprintf(`{
	  "model": "local/m",
	  "trustedWorkspaces": [%q],
	  "providers": {"local": {
	    "settings": {"baseURL": %q, "apiKey": "{env:LOCAL_TEST_KEY}", "headers": {"X-Org": "acme"}},
	    "models": {"m": {"modelID": "upstream-model", "limit": {"context": 32000, "output": 1000},
	      "reasoning": {"format": "reasoning-effort", "efforts": ["low", "high"]}}}
	  }}
	}`, ws, srv.URL))

	engine, err := lcx.Open(lcx.Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := engine.CheckApprovalState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApproveChecks(ctx, lcx.ApproveChecksRequest{
		SetDigest:  st.SetDigest,
		ApprovedBy: lcx.ApprovedByUser,
		Actor:      "owner",
	}); err != nil {
		t.Fatal(err)
	}
	specDigest := func(id string) string {
		for _, item := range st.Checks {
			if item.Spec.ID == id {
				return item.SpecDigest
			}
		}
		t.Fatalf("missing check spec %q", id)
		return ""
	}
	portAssertion := knowledge.Assertion{Kind: knowledge.AssertPortValue, Target: "service", Value: "8080"}
	reusedAssertion := knowledge.Assertion{Kind: knowledge.AssertFileExists, Target: "build/reused", Value: "present"}
	reused2Assertion := knowledge.Assertion{Kind: knowledge.AssertFileExists, Target: "build/reused2", Value: "present"}
	for _, b := range []struct {
		a       knowledge.Assertion
		checkID string
	}{
		{portAssertion, "port"},
		{reusedAssertion, "reused"},
		{reused2Assertion, "reused2"},
	} {
		if _, err := engine.ApproveConstraintBinding(ctx, lcx.ApproveBindingRequest{
			ConstraintRef:    b.a.Ref(),
			ConstraintDigest: b.a.ValueDigest(),
			CheckID:          b.checkID,
			SpecDigest:       specDigest(b.checkID),
			Scope:            session.SourceScopeProject,
			ApprovedBy:       lcx.ApprovedByUser,
			Actor:            "owner",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}

	// 1. Session A (Origin): writes build/reused ("ready\n") and build/reused2 ("ready\n") + proposes two experiences.
	originProposal1 := knowledge.ExperienceProposal{
		ProblemPattern:  "build marker procedure",
		ProblemType:     "build",
		Context:         "Local workspace whose service port comes from config.env.",
		ProposedCause:   "The reusable build marker was not written yet.",
		Preconditions:   []knowledge.Assertion{portAssertion},
		Strategy:        []string{"Write build/reused with write_file before reporting completion."},
		ExpectedOutcome: reusedAssertion,
		ExpectedResult:  "passed",
		CitedPaths:      []string{"config.env"},
	}
	originProposal2 := knowledge.ExperienceProposal{
		ProblemPattern:  "secondary marker recovery procedure",
		ProblemType:     "build",
		Context:         "Secondary marker for crash-recovery verification.",
		ProposedCause:   "Secondary marker missing.",
		Preconditions:   []knowledge.Assertion{portAssertion},
		Strategy:        []string{"Write build/reused2 with write_file."},
		ExpectedOutcome: reused2Assertion,
		ExpectedResult:  "passed",
		CitedPaths:      []string{"config.env"},
	}
	srv.setHandler(func(step int, _ map[string]any) sseReply {
		switch step {
		case 0:
			return sseReply{ToolCalls: []sseToolCall{
				{ID: "w1", Name: "write_file", Args: map[string]any{"path": "build/reused", "content": "ready\n"}},
				{ID: "w2", Name: "write_file", Args: map[string]any{"path": "build/reused2", "content": "ready\n"}},
			}}
		case 1:
			return sseReply{ToolCalls: []sseToolCall{
				{ID: "p1", Name: "propose_experience", Args: map[string]any{"proposal": originProposal1}},
				{ID: "p2", Name: "propose_experience", Args: map[string]any{"proposal": originProposal2}},
			}}
		default:
			return sseReply{Text: "origin validated"}
		}
	})
	originOut, errOut, err := runCLISubprocess(t, ws, nil, "agent", "build marker procedure")
	if err != nil {
		t.Fatalf("origin agent: %v\nout=%s\nstderr=%s", err, originOut, errOut)
	}
	var originRes lcx.AgentResult
	if err := json.Unmarshal([]byte(originOut), &originRes); err != nil {
		t.Fatal(err)
	}
	if originRes.Status != "completed" || originRes.Cognition == nil || originRes.Cognition.Extracted != 2 || len(originRes.Cognition.Errors) != 0 {
		t.Fatalf("origin cognition failed: %+v", originRes)
	}

	// 2. Run `lcx cognition maintain` to produce a qualified kc_* candidate.
	srv.setHandler(func(_ int, body map[string]any) sseReply {
		refs := wireMaintenanceRefs(body)
		cand, _ := json.Marshal(map[string]any{
			"candidates": []any{map[string]any{
				"claimType":  "fact",
				"subject":    "service port",
				"rationale":  "config.env verified by port check",
				"sourceRefs": refs[:1],
				"citedPaths": []string{"config.env"},
				"assertion":  portAssertion,
			}},
		})
		return sseReply{Text: string(cand)}
	})
	maintOut, errOut, err := runCLISubprocess(t, ws, nil, "cognition", "maintain")
	if err != nil || !strings.Contains(maintOut, `"qualified": 1`) {
		t.Fatalf("maintain: %v out=%s err=%s", err, maintOut, errOut)
	}

	if err := os.Remove(filepath.Join(ws, "build", "reused")); err != nil {
		t.Fatal(err)
	}

	// 3. Session B explicitly pulls knowledge, recalls, adopts and applies the exact action.
	baseReqCount := len(srv.requests())
	var expID string
	var expVer int64
	srv.setHandler(func(globalStep int, body map[string]any) sseReply {
		switch globalStep - baseReqCount {
		case 0:
			if wireHasCognitionIndex(body) {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "unsolicited cognition index"}
			}
			return sseReply{ToolCalls: []sseToolCall{
				{ID: "rk1", Name: "read_knowledge", Args: map[string]any{}},
				{ID: "rec1", Name: "recall_experiences", Args: map[string]any{"query": "build marker procedure"}},
			}}
		case 1:
			var list lcx.KnowledgeList
			knowledge := wireToolOutputByID(body, "rk1")
			if err := json.Unmarshal([]byte(knowledge), &list); err != nil || len(list.Candidates) != 1 || list.Candidates[0].Applicability != "current" {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "knowledge pull failed: " + knowledge}
			}
			var recalled struct {
				Matches []lcx.ExperienceMatch `json:"matches"`
			}
			raw := wireToolOutputByID(body, "rec1")
			if err := json.Unmarshal([]byte(raw), &recalled); err != nil || len(recalled.Matches) == 0 {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "recall failed: " + raw}
			}
			for _, m := range recalled.Matches {
				if m.ProblemPattern == "build marker procedure" {
					expID, expVer = m.ID, m.Version
				}
			}
			return sseReply{ToolCalls: []sseToolCall{{ID: "adopt1", Name: "adopt_experience", Args: map[string]any{"id": expID, "version": expVer}}}}
		case 2:
			var adopted lcx.ExperienceAdoption
			raw := wireToolOutputByID(body, "adopt1")
			if err := json.Unmarshal([]byte(raw), &adopted); err != nil || adopted.ID == "" {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "adopt failed: " + raw}
			}
			return sseReply{ToolCalls: []sseToolCall{{
				ID:   "apply1",
				Name: "apply_experience",
				Args: map[string]any{
					"id":         expID,
					"adoptionId": adopted.ID,
					"actions": []map[string]any{
						{"tool": "write_file", "arguments": map[string]any{"path": "build/reused", "content": "ready\n"}},
						{"tool": "write_file", "arguments": map[string]any{"path": "build/reused2", "content": "ready\n"}},
					},
				},
			}}}
		default:
			raw := wireToolOutputByID(body, "apply1")
			if !strings.Contains(raw, `"state":"completed"`) || !strings.Contains(raw, `"outcomeCheck":"held"`) {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "apply_experience did not hold outcome: " + raw}
			}
			return sseReply{Text: "consumer closed loop"}
		}
	})
	consOut, errOut, err := runCLISubprocess(t, ws, nil, "agent", "reuse build marker for service port")
	if err != nil {
		t.Fatalf("consumer agent: %v\nout=%s\nstderr=%s", err, consOut, errOut)
	}
	var consRes lcx.AgentResult
	if err := json.Unmarshal([]byte(consOut), &consRes); err != nil {
		t.Fatal(err)
	}
	if consRes.Status != "completed" || consRes.Cognition == nil || consRes.Cognition.Feedback != 1 || len(consRes.Cognition.Errors) != 0 {
		t.Fatalf("expected Feedback=1, got %+v", consRes)
	}

	// 4. Reader-Scoped Privacy Check via official CLI (`cognition experience`):
	// Session B sees its own Use/Feedback; unrelated Session C sees 0 Uses!
	expBOut, _, err := runCLISubprocess(t, ws, nil, "cognition", "experience", "--session", consRes.SessionID, expID)
	if err != nil {
		t.Fatal(err)
	}
	var nodeForB lcx.CognitiveNode
	if err := json.Unmarshal([]byte(expBOut), &nodeForB); err != nil || len(nodeForB.Experience.Uses) != 1 || nodeForB.Experience.Uses[0].Feedback == nil || nodeForB.Experience.Uses[0].Feedback.Outcome != "success" {
		t.Fatalf("Session B expected 1 success feedback Use, got %+v err=%v", nodeForB, err)
	}

	sessCOut, _, err := runCLISubprocess(t, ws, nil, "session-new", "unrelated reader")
	if err != nil {
		t.Fatal(err)
	}
	var sessC lcx.SessionHandle
	if err := json.Unmarshal([]byte(sessCOut), &sessC); err != nil {
		t.Fatal(err)
	}
	expCOut, _, err := runCLISubprocess(t, ws, nil, "cognition", "experience", "--session", sessC.ID, expID)
	if err != nil {
		t.Fatal(err)
	}
	var nodeForC lcx.CognitiveNode
	if err := json.Unmarshal([]byte(expCOut), &nodeForC); err != nil || len(nodeForC.Experience.Uses) != 0 {
		t.Fatalf("privacy leak: unrelated Session C saw Uses=%+v", nodeForC.Experience.Uses)
	}

	// Cross-workspace isolation via CLI.
	wsOther := t.TempDir()
	initCLIGitRepo(t, wsOther)
	if _, _, err := runCLISubprocess(t, wsOther, nil, "cognition", "enable"); err != nil {
		t.Fatal(err)
	}
	otherSessOut, _, err := runCLISubprocess(t, wsOther, nil, "session-new", "other workspace reader")
	if err != nil {
		t.Fatal(err)
	}
	var otherSess lcx.SessionHandle
	if err := json.Unmarshal([]byte(otherSessOut), &otherSess); err != nil {
		t.Fatal(err)
	}
	otherRecallOut, _, err := runCLISubprocess(t, wsOther, nil, "cognition", "recall-experiences", "--session", otherSess.ID, "build marker")
	if err != nil || strings.TrimSpace(otherRecallOut) != "[]" {
		t.Fatalf("cross-workspace leak: out=%s err=%v", otherRecallOut, err)
	}

	// 5. Anti-poisoning:
	// (a) Interrupted origin (HTTP 500 -> StatusInterrupted) extracts 0 nodes.
	dbRO, _ := openWorkspaceDB(t, ws, true)
	distinctBefore := 0
	if err := dbRO.QueryRow(`SELECT COUNT(DISTINCT id) FROM cognition_nodes WHERE kind='experience'`).Scan(&distinctBefore); err != nil {
		t.Fatal(err)
	}
	if distinctBefore != 2 {
		t.Fatalf("expected distinctBefore=2 before interrupted origin test, got %d", distinctBefore)
	}
	badInterruptedProp := originProposal1
	badInterruptedProp.ProblemPattern = "interrupted origin pattern"
	baseReqCount = len(srv.requests())
	srv.setHandler(func(globalStep int, _ map[string]any) sseReply {
		if globalStep-baseReqCount == 0 {
			return sseReply{ToolCalls: []sseToolCall{{ID: "pi1", Name: "propose_experience", Args: map[string]any{"proposal": badInterruptedProp}}}}
		}
		return sseReply{StatusCode: http.StatusInternalServerError}
	})
	intOut, intErrOut, err := runCLISubprocess(t, ws, nil, "agent", "interrupted origin")
	if err == nil {
		t.Fatal("expected interrupted origin CLI run to return non-zero")
	}
	var intRes lcx.AgentResult
	if err := json.Unmarshal([]byte(intOut), &intRes); err != nil || intRes.Status != "interrupted" {
		t.Fatalf("expected Status=interrupted on HTTP 500, got out=%s stderr=%s err=%v", intOut, intErrOut, err)
	}
	if gotDelta := len(srv.requests()) - baseReqCount; gotDelta < 2 {
		t.Fatalf("expected propose_experience step + HTTP 500 step (>=2 requests), got %d", gotDelta)
	}
	distinctAfterInterrupt := 0
	if err := dbRO.QueryRow(`SELECT COUNT(DISTINCT id) FROM cognition_nodes WHERE kind='experience'`).Scan(&distinctAfterInterrupt); err != nil {
		t.Fatal(err)
	}
	if distinctAfterInterrupt != distinctBefore {
		t.Fatalf("interrupted origin extracted experience node: before=%d after=%d", distinctBefore, distinctAfterInterrupt)
	}

	// (b) Genuinely Failed origin (HTTP 400 -> StatusFailed after tool execution) extracts state="rejected" (failed_origin_is_not_success), NEVER validated!
	badFailedRunProp := originProposal1
	badFailedRunProp.ProblemPattern = "failed run origin pattern"
	baseReqCount = len(srv.requests())
	srv.setHandler(func(globalStep int, _ map[string]any) sseReply {
		switch globalStep - baseReqCount {
		case 0:
			return sseReply{ToolCalls: []sseToolCall{
				{ID: "rf1", Name: "read_file", Args: map[string]any{"path": "config.env"}},
				{ID: "pf1", Name: "propose_experience", Args: map[string]any{"proposal": badFailedRunProp}},
			}}
		default:
			return sseReply{StatusCode: http.StatusBadRequest}
		}
	})
	failRunOut, _, err := runCLISubprocess(t, ws, nil, "agent", "failed run origin")
	if err == nil {
		t.Fatalf("expected HTTP 400 run to exit non-zero, stdout=%s", failRunOut)
	}
	var failRunRes lcx.AgentResult
	if err := json.Unmarshal([]byte(failRunOut), &failRunRes); err != nil || failRunRes.Status != "failed" {
		t.Fatalf("expected status=failed on HTTP 400, got %+v err=%v", failRunRes, err)
	}
	var rejectedReason string
	if err := dbRO.QueryRow(`SELECT json_extract(json, '$.experience.validation.reason') FROM cognition_nodes WHERE json_extract(json, '$.title') = 'failed run origin pattern' ORDER BY version DESC LIMIT 1`).Scan(&rejectedReason); err != nil || rejectedReason != "failed_origin_is_not_success" {
		t.Fatalf("expected failed_origin_is_not_success rejection, got reason=%q err=%v", rejectedReason, err)
	}

	// (c) Completed run with failed tool action (bash exit 1) extracts state="rejected" (failed_origin_action_is_not_success)!
	badActionProp := originProposal1
	badActionProp.ProblemPattern = "failed action origin pattern"
	baseReqCount = len(srv.requests())
	srv.setHandler(func(globalStep int, _ map[string]any) sseReply {
		switch globalStep - baseReqCount {
		case 0:
			return sseReply{ToolCalls: []sseToolCall{
				{ID: "bf1", Name: "bash", Args: map[string]any{"command": "exit 1"}},
				{ID: "pba1", Name: "propose_experience", Args: map[string]any{"proposal": badActionProp}},
			}}
		default:
			return sseReply{Text: "completed despite failed bash"}
		}
	})
	if out, errOut, err := runCLISubprocess(t, ws, nil, "agent", "failed action origin"); err != nil {
		t.Fatalf("completed run with failed bash: %v out=%s stderr=%s", err, out, errOut)
	}
	var rejectedActionReason string
	if err := dbRO.QueryRow(`SELECT json_extract(json, '$.experience.validation.reason') FROM cognition_nodes WHERE json_extract(json, '$.title') = 'failed action origin pattern' ORDER BY version DESC LIMIT 1`).Scan(&rejectedActionReason); err != nil || rejectedActionReason != "failed_origin_action_is_not_success" {
		t.Fatalf("expected failed_origin_action_is_not_success rejection, got reason=%q err=%v", rejectedActionReason, err)
	}

	// 6. Counterexample / Negative Learning: when an untracked environmental blocker (build/poison) causes the
	// approved outcome check to fail in a closed episode after exact action execution, feedback records
	// Outcome="failure" ("outcome_counterexample") and transitions the Experience to "needs_revision".
	if err := os.WriteFile(filepath.Join(ws, "build", "poison"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseReqCount = len(srv.requests())
	srv.setHandler(func(globalStep int, body map[string]any) sseReply {
		switch globalStep - baseReqCount {
		case 0:
			return sseReply{ToolCalls: []sseToolCall{{ID: "adD", Name: "adopt_experience", Args: map[string]any{"id": expID, "version": nodeForB.Version}}}}
		case 1:
			var adopted lcx.ExperienceAdoption
			raw := wireToolOutputByID(body, "adD")
			if err := json.Unmarshal([]byte(raw), &adopted); err != nil || adopted.ID == "" {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "adopt D failed: " + raw}
			}
			return sseReply{ToolCalls: []sseToolCall{{
				ID:   "apD",
				Name: "apply_experience",
				Args: map[string]any{
					"id":         expID,
					"adoptionId": adopted.ID,
					"actions": []map[string]any{
						{"tool": "write_file", "arguments": map[string]any{"path": "build/reused", "content": "ready\n"}},
						{"tool": "write_file", "arguments": map[string]any{"path": "build/reused2", "content": "ready\n"}},
					},
				},
			}}}
		default:
			raw := wireToolOutputByID(body, "apD")
			if !strings.Contains(raw, `"outcomeCheck":"not_held"`) {
				return sseReply{StatusCode: http.StatusBadRequest, ErrorBody: "expected outcomeCheck=not_held, got: " + raw}
			}
			return sseReply{Text: "counterexample observed"}
		}
	})
	consDOut, consDErr, err := runCLISubprocess(t, ws, nil, "agent", "counterexample consumer D")
	if err != nil {
		t.Fatalf("consumer D: %v out=%s stderr=%s", err, consDOut, consDErr)
	}
	var consDRes lcx.AgentResult
	if err := json.Unmarshal([]byte(consDOut), &consDRes); err != nil || consDRes.Cognition == nil || consDRes.Cognition.Feedback != 1 {
		t.Fatalf("expected Consumer D Feedback=1, got %+v err=%v", consDRes, err)
	}
	expDOut, _, err := runCLISubprocess(t, ws, nil, "cognition", "experience", "--session", consDRes.SessionID, expID)
	if err != nil {
		t.Fatal(err)
	}
	var nodeForD lcx.CognitiveNode
	if err := json.Unmarshal([]byte(expDOut), &nodeForD); err != nil || nodeForD.Experience == nil {
		t.Fatalf("decode nodeForD: %v %s", err, expDOut)
	}
	if nodeForD.Experience.State != knowledge.ExperienceNeedsRevision || len(nodeForD.Experience.Uses) != 1 ||
		nodeForD.Experience.Uses[0].Feedback == nil || nodeForD.Experience.Uses[0].Feedback.Outcome != "failure" {
		t.Fatalf("expected needs_revision with failure feedback, got state=%q uses=%+v", nodeForD.Experience.State, nodeForD.Experience.Uses)
	}
	_ = os.Remove(filepath.Join(ws, "build", "poison"))
	_ = os.Remove(filepath.Join(ws, "build", "reused2"))

	// Find exp2 ID via recall-experiences; verify needs_revision warning (exp1) gets priority first!
	rec2Out, _, err := runCLISubprocess(t, ws, nil, "cognition", "recall-experiences", "--session", sessC.ID, "secondary marker recovery")
	if err != nil {
		t.Fatal(err)
	}
	var rec2Matches []lcx.ExperienceMatch
	if err := json.Unmarshal([]byte(rec2Out), &rec2Matches); err != nil || len(rec2Matches) < 2 {
		t.Fatalf("expected both warning and validated matches, got %s err=%v", rec2Out, err)
	}
	if rec2Matches[0].ID != expID || rec2Matches[0].State != knowledge.ExperienceNeedsRevision {
		t.Fatalf("expected protected needs_revision warning prioritized first, got %+v", rec2Matches)
	}
	var exp2ID string
	var exp2Ver int64
	for _, m := range rec2Matches {
		if m.ProblemPattern == "secondary marker recovery procedure" {
			exp2ID, exp2Ver = m.ID, m.Version
		}
	}
	if exp2ID == "" {
		t.Fatalf("missing secondary marker recovery procedure in %+v", rec2Matches)
	}

	// Crash recovery on exp2 + verify adopting needs_revision exp1 fails closed.
	recEngine, err := lcx.Open(lcx.Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	pendingSess, err := recEngine.NewSession(ctx, lcx.SessionOptions{Goal: "pending interruption"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recEngine.AdoptExperience(ctx, pendingSess.ID, expID, nodeForD.Version); err == nil {
		t.Fatal("expected AdoptExperience on needs_revision experience to be refused")
	}
	pendingAdopt, err := recEngine.AdoptExperience(ctx, pendingSess.ID, exp2ID, exp2Ver)
	if err != nil {
		t.Fatal(err)
	}
	_ = recEngine.Close()

	dbRW, _ := openWorkspaceDB(t, ws, false)
	if _, err := dbRW.Exec(`CREATE TRIGGER application_fault BEFORE UPDATE ON cognition_applications BEGIN SELECT RAISE(ABORT, 'simulated crash before settlement'); END`); err != nil {
		t.Fatal(err)
	}
	baseReqCount = len(srv.requests())
	srv.setHandler(func(globalStep int, _ map[string]any) sseReply {
		if globalStep-baseReqCount == 0 {
			return sseReply{ToolCalls: []sseToolCall{{
				ID:   "apCrash",
				Name: "apply_experience",
				Args: map[string]any{
					"id":         exp2ID,
					"adoptionId": pendingAdopt.ID,
					"actions": []map[string]any{
						{"tool": "write_file", "arguments": map[string]any{"path": "build/reused", "content": "ready\n"}},
						{"tool": "write_file", "arguments": map[string]any{"path": "build/reused2", "content": "ready\n"}},
					},
				},
			}}}
		}
		return sseReply{Text: "done after faulted settlement"}
	})
	crashOut, errOut, err := runCLISubprocess(t, ws, nil, "resume", pendingSess.ID)
	if err != nil {
		t.Fatalf("resume with trigger fault: %v out=%s err=%s", err, crashOut, errOut)
	}
	var crashRes lcx.AgentResult
	if err := json.Unmarshal([]byte(crashOut), &crashRes); err != nil {
		t.Fatal(err)
	}
	if crashRes.Cognition == nil || len(crashRes.Cognition.Errors) == 0 {
		t.Fatalf("expected surfaced cognition settlement error under trigger fault: %+v", crashRes)
	}
	if _, err := dbRW.Exec(`DROP TRIGGER application_fault`); err != nil {
		t.Fatal(err)
	}
	var execBefore int
	if err := dbRO.QueryRow(`SELECT COUNT(*) FROM derived_origins WHERE session_id = ? AND kind = 'execution'`, pendingSess.ID).Scan(&execBefore); err != nil {
		t.Fatal(err)
	}
	if execBefore != 2 {
		t.Fatalf("expected 2 recorded executions (apply_experience + write_file callback) before crash recovery, got %d", execBefore)
	}
	if err := os.Remove(filepath.Join(ws, "build", "reused2")); err != nil {
		t.Fatalf("expected build/reused2 to exist from apply_experience before trigger fault: %v", err)
	}

	// Reopen Engine via `cognition status` -> recoverCognitiveRuns settles pending application to "unknown" without replaying write_file.
	if _, errOut, err := runCLISubprocess(t, ws, nil, "cognition", "status"); err != nil {
		t.Fatalf("reopen cognition status: %v stderr=%s", err, errOut)
	}
	var settledState string
	if err := dbRO.QueryRow(`SELECT state FROM cognition_applications WHERE session_id = ? AND adoption_id = ?`, pendingSess.ID, pendingAdopt.ID).Scan(&settledState); err != nil || settledState != "unknown" {
		t.Fatalf("expected pending application settled to unknown on reopen, got %q err=%v", settledState, err)
	}
	if _, err := os.Stat(filepath.Join(ws, "build", "reused2")); !os.IsNotExist(err) {
		t.Fatalf("recovery unexpectedly replayed write_file: stat err=%v", err)
	}
	var execAfter int
	if err := dbRO.QueryRow(`SELECT COUNT(*) FROM derived_origins WHERE session_id = ? AND kind = 'execution'`, pendingSess.ID).Scan(&execAfter); err != nil || execAfter != execBefore {
		t.Fatalf("recovery changed execution count: before=%d after=%d err=%v", execBefore, execAfter, err)
	}
}

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

// The second request must contain the whole new step, byte-for-byte as committed.
// Historical overflow and candidate failover are separate projection contracts.
func runLookupStep(t *testing.T, dir string, capacity int, calls ...protocol.ToolCall) []protocol.Message {
	t.Helper()
	const sid = "lookups"
	ctx := t.Context()
	raw, err := session.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err := raw.Create(ctx, session.Session{ID: sid, Goal: "inspect", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := raw.BeginRun(ctx, sid, session.RunStart{RunID: "run", Input: &protocol.Message{Role: "user", Content: "inspect"}}); err != nil {
		t.Fatal(err)
	}
	set, err := toolset.New(toolset.Options{Workspace: dir, Policy: toolset.PolicyFull, SessionID: sid})
	if err != nil {
		t.Fatal(err)
	}
	first := toolStep(calls...)
	first.Echo = protocol.NewEcho("thinking", []byte(strings.Repeat("r", 9000)), 3000)
	p := &scriptedProvider{responses: []protocol.ProviderResponse{first, answerOf("done")}}
	m := testModel(testRef, p)
	m.Context, m.Output = capacity, 8192
	var steps []json.RawMessage
	store := realSQLiteAgentStore{s: raw, steps: &steps}
	hooks, _ := verify.NewRegistry(verify.Version)
	if err := hooks.Register(&lifecycleTestHook{id: "advice", version: 1, events: []verify.Event{verify.EventAfterToolCall},
		run: func(_ context.Context, req verify.Request) (verify.Result, error) {
			if req.ToolName == "read_file" {
				return verify.Result{Decision: verify.DecisionContinue, Feedback: strings.Repeat("&", 1024)}, nil
			}
			return verify.Result{Decision: verify.DecisionContinue}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	l := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: set, Hooks: hooks}
	res, err := l.Run(ctx, sid, Options{Session: testRef, RunID: "run", MaxSteps: 3, Deadline: time.Now().Add(time.Minute)})
	if err != nil || res.Final != "done" || len(p.seen) != 2 {
		t.Fatalf("next request: %d requests, status=%s, err=%v", len(p.seen), res.Status, err)
	}
	assertAllStepsVerify(t, steps)
	rows := toolRows(p.seen[1].Messages)
	if len(rows) != len(calls) {
		t.Fatalf("got %d tool rows for %d calls", len(rows), len(calls))
	}
	var liveCalls []protocol.ToolCall
	for _, m := range p.seen[1].Messages {
		if len(m.ToolCalls) != 0 {
			liveCalls = m.ToolCalls
		}
	}
	i := 0
	if err := store.Transcript(ctx, sid, 0, func(_ int64, row protocol.Message) error {
		if len(row.ToolCalls) != 0 && !reflect.DeepEqual(row.ToolCalls, liveCalls) {
			t.Fatal("assistant tool call text changed across SQLite replay")
		}
		if row.Role == "tool" {
			if i >= len(rows) || row.ToolCallID != calls[i].ID || row.Content != rows[i].Content || !strings.Contains(row.Content, `"deadline":`) {
				t.Fatalf("missing or rewritten result at index %d", i)
			}
			i++
		}
		return nil
	}); err != nil || i != len(rows) {
		t.Fatalf("stored results: %d, err=%v", i, err)
	}
	return rows
}

func TestStepBudgetDoesNotNarrowCallbackInputs(t *testing.T) {
	dir := t.TempDir()
	body := strings.Repeat("9", 30<<10)
	if err := os.WriteFile(filepath.Join(dir, "data"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	set, err := toolset.New(toolset.Options{Workspace: dir, Policy: toolset.PolicyFull, SessionID: "nested"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"eval", "apply_experience"} {
		t.Run(name, func(t *testing.T) {
			store := &settlingStore{}
			store.state = SessionState{ID: "nested", Status: "running"}
			store.steps = map[int64]any{}
			loop := Loop{Store: store, Tools: set}
			parent := call("outer", name, `{}`)
			caller := loop.toolCallback("nested", "run", "req", 1, parent, set.Specs(nil), &Spend{}, config.Budget{}, true)
			ctx := toolset.WithResultBudget(protocol.WithToolCallID(t.Context(), parent.ID), 1600)
			if name == "eval" {
				ctx = evalapi.WithCallDepth(ctx, 1)
			}
			out, err := caller.Call(ctx, "read_file", map[string]any{"path": "data"})
			var view struct {
				Content   string
				Truncated bool
			}
			if err != nil || !out.OK || json.Unmarshal([]byte(out.Content), &view) != nil || view.Truncated || view.Content != body {
				t.Fatalf("worker received %d of %d bytes: %.100s, err=%v", len(view.Content), len(body), out.Content, err)
			}
		})
	}
}

// A clipped child result must not hide a failure from a hook or a Workflow.
func TestStepBudgetObserversSeeOriginalReceipt(t *testing.T) {
	set, err := toolset.New(toolset.Options{Workspace: t.TempDir(), Policy: toolset.PolicyReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	final := strings.Repeat("detail ", 16000) + "FAIL"
	reads := 0
	set.BindTaskInspector(func(context.Context, string) (map[string]any, error) {
		reads++
		return map[string]any{"sessionId": "child", "status": "completed", "final": final}, nil
	})
	store := newState("parent")
	store.seed(t, []byte(`{"id":"wf","facts":{"failureSeen":false},"actions":{"review":{"terminal":true,"allowedTools":["task_inspect"],"outcomes":[{"when":{"result":"final","contains":"FAIL"},"set":{"failureSeen":true}}],"completeWhen":{"fact":"failureSeen","equals":true}}}}`), nil)
	hooks, _ := verify.NewRegistry(verify.Version)
	saw := make(chan bool, 1)
	if err := hooks.Register(&lifecycleTestHook{id: "observe", version: 1, events: []verify.Event{verify.EventAfterToolCall},
		run: func(_ context.Context, req verify.Request) (verify.Result, error) {
			saw <- strings.Contains(req.ToolResult.Content, "FAIL")
			return verify.Result{Decision: verify.DecisionContinue}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(call("i", "task_inspect", `{"notification_id":"notice"}`)), answerOf("done")}}
	m := testModel(testRef, p)
	m.Context, m.Output = 48000, 8192
	loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: m}, Tools: set, Hooks: hooks}
	res, err := loop.Run(t.Context(), "parent", Options{Session: testRef, MaxSteps: 2})
	if err != nil || res.Final != "done" || reads != 1 || len(saw) != 1 || !<-saw {
		t.Fatalf("observers missed the original failure: reads=%d status=%s err=%v", reads, res.Status, err)
	}
	rows := toolRows(p.seen[1].Messages)
	if len(rows) != 1 || !strings.Contains(rows[0].Content, `"truncated":true`) || strings.Contains(rows[0].Content, "FAIL") {
		t.Fatal("native receipt escaped the transcript budget")
	}
}

func TestStepBudgetGroupedReads(t *testing.T) {
	dir := t.TempDir()
	body := strings.Repeat("look up the report 0123456789\n", 630)
	var singles []protocol.ToolCall
	var paths []string
	for i := range 5 {
		path := fmt.Sprintf("file%d", i)
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		arg := fmt.Sprintf(`{"path":%q}`, path)
		paths = append(paths, arg)
		singles = append(singles, call(path, "read_file", arg))
	}
	batch := func(n int) protocol.ToolCall {
		return call(fmt.Sprintf("batch%d", n), "read_file", `{"files":[`+strings.Join(paths[:n], ",")+`]}`)
	}
	sh := call("cmd", "bash", `{"command":"echo ok"}`)
	for name, calls := range map[string][]protocol.ToolCall{
		"single batch": {batch(5)}, "multiple batches": {batch(5), batch(3)},
		"separate calls": singles, "leading command": append([]protocol.ToolCall{sh}, singles...),
		"trailing command": append(singles, sh), "mixed batch": {batch(5), sh},
	} {
		t.Run(name, func(t *testing.T) {
			cut := false
			for _, row := range runLookupStep(t, dir, 48000, calls...) {
				if row.Name == "bash" {
					if !strings.Contains(row.Content, `"exitCode":0`) {
						t.Fatalf("command failed: %.200s", row.Content)
					}
					continue
				}
				type preview struct {
					Content, Path, Rev string
					Truncated          bool
				}
				var view struct {
					preview
					Results []preview
				}
				if err := json.Unmarshal([]byte(row.Content), &view); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(row.ToolCallID, "batch") {
					if fmt.Sprintf("batch%d", len(view.Results)) != row.ToolCallID {
						t.Fatalf("missing batch results: %.120s", row.Content)
					}
				} else {
					view.Results = []preview{view.preview}
				}
				for j, file := range view.Results {
					want := row.ToolCallID
					if len(view.Results) > 1 {
						want = fmt.Sprintf("file%d", j)
					}
					if file.Path != want || len(file.Content) == 0 || !strings.HasPrefix(body, file.Content) || file.Truncated != (file.Content != body) || file.Rev != editing.RevOf([]byte(body)) {
						t.Fatalf("invalid preview of %s: %.120s", want, row.Content)
					}
					cut = cut || file.Truncated
				}
			}
			if !cut {
				t.Fatal("expected at least one shortened preview")
			}
		})
	}
}

// A legal preview that used to fill almost the whole window must leave the
// earlier exchange visible. A normal read must still be returned in full.
func TestStepBudgetRetainsEarlierExchange(t *testing.T) {
	for _, size := range []int{6000, 128 << 10} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			dir := t.TempDir()
			body := strings.Repeat("x", size)
			if err := os.WriteFile(filepath.Join(dir, "data"), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			set, err := toolset.New(toolset.Options{Workspace: dir, Policy: toolset.PolicyFull, SessionID: "history"})
			if err != nil {
				t.Fatal(err)
			}
			store := newState("history")
			prior := strings.Repeat("old fact ", 1800)
			store.messages = append(store.messages, protocol.Message{Role: "assistant", Content: prior}, protocol.Message{Role: "user", Content: "inspect"})
			p := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(call("a", "read_file", `{"path":"data"}`)), answerOf("done")}}
			m := testModel(testRef, p)
			m.Context, m.Output = 48000, 8192
			loop := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: set}
			if _, err := loop.Run(t.Context(), "history", Options{Session: testRef, MaxSteps: 2}); err != nil {
				t.Fatal(err)
			}
			seen := false
			for _, msg := range p.seen[1].Messages {
				seen = seen || msg.Role == "assistant" && msg.Content == prior
			}
			var result struct {
				Content   string
				Truncated bool
			}
			rows := toolRows(p.seen[1].Messages)
			if len(rows) != 1 || json.Unmarshal([]byte(rows[0].Content), &result) != nil || !seen || result.Content == "" || !strings.HasPrefix(body, result.Content) || result.Truncated != (size > 6000) || !result.Truncated && result.Content != body {
				t.Fatalf("history=%t, preview=%d of %d, truncated=%t", seen, len(result.Content), size, result.Truncated)
			}
		})
	}
}

func TestStepBudgetSearchTranscript(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("before\n中a & b\na & b|\n\na & b\nafter\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rows := runLookupStep(t, dir, 48000, call("hits", "search_text", ` { "query": "a & b", "context": 2 } `))
	var result struct {
		Matches []struct {
			Path  string
			Lines []string
		}
		Truncated bool
		Engine    string
	}
	if err := json.Unmarshal([]byte(rows[0].Content), &result); err != nil || result.Truncated || result.Engine != "go" || len(result.Matches) != 1 || result.Matches[0].Path != "file" {
		t.Fatalf("missing search metadata: %s (%v)", rows[0].Content, err)
	}
	if got := strings.Join(result.Matches[0].Lines, "\n"); got != "1|before\n2:4|中a & b\n3:1|a & b|\n4|\n5:1|a & b\n6|after" {
		t.Fatalf("lost a hit or repeated overlapping context: %q", got)
	}
}

func TestStepBudgetLargeWindow(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"9", "a", "&"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat(strings.Repeat(name, 63<<10)+"\n", 8)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{1, 2} {
		key := "9"
		if n == 2 {
			key = "a"
		}
		t.Run(key, func(t *testing.T) {
			var calls []protocol.ToolCall
			for i := range n {
				calls = append(calls, call(fmt.Sprint(i), "search_text", fmt.Sprintf(`{"query":%q,"glob":%q}`, key, key)))
			}
			if n == 2 {
				calls = append(calls, call("escaped", "read_file", `{"path":"&"}`))
			}
			for _, row := range runLookupStep(t, dir, 272000, calls...) {
				var result struct {
					Matches   []struct{ Lines []string }
					Content   string
					Truncated bool
				}
				if err := json.Unmarshal([]byte(row.Content), &result); err != nil || !result.Truncated {
					t.Fatalf("missing truncation: %.160s (%v)", row.Content, err)
				}
				if row.Name == "read_file" {
					if !strings.HasPrefix(result.Content, "&&") {
						t.Fatal("lost escaped preview")
					}
				} else if len(result.Matches) != 1 || len(result.Matches[0].Lines) == 0 || len(result.Matches[0].Lines) >= 8 {
					t.Fatalf("wanted a prefix of one file: %.160s", row.Content)
				} else {
					for j, line := range result.Matches[0].Lines {
						if line != fmt.Sprintf("%d:1|", j+1)+strings.Repeat(key, 63<<10) {
							t.Fatalf("incomplete leading match %d: %.160s", j+1, line)
						}
					}
				}
			}
		})
	}
}

func TestStepBudgetMixedEscaping(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX redirection")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data"), []byte(strings.Repeat("<>汉\"\\\n", 6000)), 0600); err != nil {
		t.Fatal(err)
	}
	rows := runLookupStep(t, dir, 48000, call("read", "read_file", `{"path":"data"}`), call("cmd", "bash", `{"command":"cat data; cat data >&2"}`))
	var out struct {
		ExitCode       *int
		Stdout, Stderr struct {
			Truncated  bool
			Head, Tail string
		}
	}
	if err := json.Unmarshal([]byte(rows[1].Content), &out); err != nil || out.ExitCode == nil || *out.ExitCode != 0 || !out.Stdout.Truncated || !out.Stderr.Truncated || out.Stdout.Head == "" || out.Stderr.Tail == "" {
		t.Fatalf("expected a bounded command receipt: %.160s (%v)", rows[1].Content, err)
	}
}

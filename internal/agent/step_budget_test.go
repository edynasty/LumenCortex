package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	i := 0
	if err := store.Transcript(ctx, sid, 0, func(_ int64, row protocol.Message) error {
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
					Matches []struct {
						Text string
						Line int
					}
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
				} else if len(result.Matches) == 0 || len(result.Matches) >= 8 || len(result.Matches[0].Text) != 63<<10 || result.Matches[0].Line != 1 {
					t.Fatalf("wanted complete leading matches: %.160s", row.Content)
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

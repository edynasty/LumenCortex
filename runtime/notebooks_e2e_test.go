package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// notebookProvider records every request it is asked to answer and replies with its script.
type notebookProvider struct {
	mu        sync.Mutex
	requests  []protocol.ProviderRequest
	responses []protocol.ProviderResponse
}

func (p *notebookProvider) Model() string { return "notebook-script" }

func (p *notebookProvider) Complete(_ context.Context, request protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, request)
	if len(p.responses) == 0 {
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
	}
	response := p.responses[0]
	p.responses = p.responses[1:]
	return response, nil
}

// messages returns every message of every request, in order.
func (p *notebookProvider) messages() []protocol.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []protocol.Message
	for _, request := range p.requests {
		out = append(out, request.Messages...)
	}
	return out
}

func toolCallResponse(id, name, arguments string) protocol.ProviderResponse {
	return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
		{ID: id, Name: name, Arguments: json.RawMessage(arguments)},
	}}}
}

func finalResponse(text string) protocol.ProviderResponse {
	return protocol.ProviderResponse{Message: protocol.Message{Content: text}}
}

func useNativeNotebooks(t *testing.T) {
	t.Helper()
	useGlobalConfig(t, strings.Replace(boundCatalog("test/b0"), `{`, `{"features":{"notebooks":true},`, 1))
}

func describeNotebooks() protocol.ProviderResponse {
	return toolCallResponse("describe", "use_extension", `{"action":"describe","extension":"notebook"}`)
}

func notebookMethod(id, method, params string) protocol.ProviderResponse {
	return toolCallResponse(id, "use_extension", `{"action":"call","extension":"notebook","method":"`+method+`","params":`+params+`}`)
}

// TestNotebooksSurviveCloseReopenAndContextReset: a notebook written through the Engine API is durable
// across a Close and a reopen, and a run whose context was reset still reads it.
func TestNotebooksSurviveCloseReopenAndContextReset(t *testing.T) {
	useNativeNotebooks(t)
	workspace := t.TempDir()
	ctx := context.Background()
	engine, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "durable notebook"})
	if err != nil {
		t.Fatal(err)
	}
	body := "# Plan\n\n## Handoff\nSENTINEL-HANDOFF-4f21 continue with internal/session\n"
	created, err := engine.CreateNotebook(ctx, handle.ID, "plan", body)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	infos, err := reopened.Notebooks(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Version != 1 || infos[0].Title != "plan" {
		t.Fatalf("after reopen: %#v", infos)
	}
	if doc, err := reopened.Notebook(ctx, handle.ID, created.ID); err != nil || doc.Body != body {
		t.Fatalf("after reopen: %#v, %v", doc, err)
	}

	if _, err := reopened.ResetContext(ctx, handle.ID); err != nil {
		t.Fatal(err)
	}
	provider := &notebookProvider{responses: []protocol.ProviderResponse{
		toolCallResponse("1", "notebook_read", `{"notebook":"plan","section":"Handoff"}`),
		finalResponse("read it"),
	}}
	result, err := reopened.runAgentWith(ctx, handle.ID, provider, AgentOptions{Policy: "read-only", MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" {
		t.Fatalf("run = %#v", result)
	}
	var found bool
	for _, message := range provider.messages() {
		if message.Role == "tool" && strings.Contains(message.Content, "SENTINEL-HANDOFF-4f21") {
			found = true
		}
	}
	if !found {
		t.Fatal("the run after a context reset could not read the notebook")
	}
}

// TestNotebookIndexRowCarriesNoBody: the run-start index lists titles, versions and sections, and no
// request of the run ever holds a notebook body the model did not ask for.
func TestNotebookIndexRowCarriesNoBody(t *testing.T) {
	engine, sessionID := notebookEngine(t)
	ctx := context.Background()
	for i := range 8 {
		title := fmt.Sprintf("notebook-%d", i)
		body := fmt.Sprintf("# %s\n\n## Plan\n\nSENTINEL-BODY-%d\n\n## Handoff\n\ncontinue\n", title, i)
		if _, err := engine.CreateNotebook(ctx, sessionID, title, body); err != nil {
			t.Fatal(err)
		}
	}
	provider := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("nothing to do")}}
	if _, err := engine.runAgentWith(ctx, sessionID, provider, AgentOptions{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}

	var index *protocol.Message
	for i, message := range provider.messages() {
		if message.Origin == protocol.OriginNotebook {
			index = &provider.messages()[i]
			break
		}
	}
	if index == nil {
		t.Fatal("the run got no notebook index row")
	}
	if len(index.Content) > 600 {
		t.Fatalf("index row is %d bytes", len(index.Content))
	}
	for _, want := range []string{"Working notebooks", "notebook-7 (v1, updated ", "sections: Plan, Handoff", "more (notebook_list)", "use_extension", "notebook_read"} {
		if !strings.Contains(index.Content, want) {
			t.Fatalf("index row %q does not mention %q", index.Content, want)
		}
	}
	for _, message := range provider.messages() {
		if strings.Contains(message.Content, "SENTINEL-BODY-") {
			t.Fatalf("a request carried a notebook body: %q", message.Content)
		}
	}
	t.Logf("index row for 8 notebooks: %d bytes", len(index.Content))

	// A session without notebooks gets no row.
	other, err := engine.NewSession(ctx, SessionOptions{Goal: "no notebooks"})
	if err != nil {
		t.Fatal(err)
	}
	second := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("ok")}}
	if _, err := engine.runAgentWith(ctx, other.ID, second, AgentOptions{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	for _, message := range second.messages() {
		if message.Origin == protocol.OriginNotebook {
			t.Fatalf("a session without notebooks got an index row: %q", message.Content)
		}
	}
}

// TestNotebookIndexRowIsBounded: 8 notebooks with long titles and many sections still produce one
// bounded row, never a second row.
func TestNotebookIndexRowIsBounded(t *testing.T) {
	engine, sessionID := notebookEngine(t)
	ctx := context.Background()
	for i := range 8 {
		title := strings.Repeat("t", 60) + fmt.Sprint(i)
		var body strings.Builder
		body.WriteString("# x\n")
		for s := range 12 {
			fmt.Fprintf(&body, "\n## Section %d\n\ntext\n", s)
		}
		if _, err := engine.CreateNotebook(ctx, sessionID, title, body.String()); err != nil {
			t.Fatal(err)
		}
	}
	provider := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("ok")}}
	if _, err := engine.runAgentWith(ctx, sessionID, provider, AgentOptions{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, message := range provider.messages() {
		if message.Origin == protocol.OriginNotebook {
			rows++
			if len(message.Content) > 600 {
				t.Fatalf("index row is %d bytes", len(message.Content))
			}
		}
	}
	if rows != 1 {
		t.Fatalf("index rows = %d, want 1", rows)
	}
}

// TestSaveNotebookConcurrentWritersHaveOneWinner: the Engine's compare-and-set has exactly one winner
// when several hosts write the same version at once.
func TestSaveNotebookConcurrentWritersHaveOneWinner(t *testing.T) {
	engine, sessionID := notebookEngine(t)
	ctx := context.Background()
	if _, err := engine.CreateNotebook(ctx, sessionID, "plan", "start\n"); err != nil {
		t.Fatal(err)
	}
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := range writers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = engine.SaveNotebook(ctx, sessionID, "plan", fmt.Sprintf("writer %d\n", i), 1)
		}(i)
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
			continue
		}
		var conflict *NotebookConflict
		if !errors.As(err, &conflict) || !errors.Is(err, ErrNotebookConflict) || conflict.CurrentVersion != 2 {
			t.Fatalf("loser = %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("winners = %d, want 1", won)
	}
	if doc, err := engine.Notebook(ctx, sessionID, "plan"); err != nil || doc.Version != 2 {
		t.Fatalf("final notebook = %#v, %v", doc, err)
	}
}

// TestNotebookEventsCarryNoBody: notebook.updated and notebook.deleted report the id, version and size
// only, never the body.
func TestNotebookEventsCarryNoBody(t *testing.T) {
	engine, sessionID := notebookEngine(t)
	ctx := context.Background()
	stream, cancel := engine.Events(32)
	defer cancel()

	doc, err := engine.CreateNotebook(ctx, sessionID, "plan", "# Plan\n\n## Handoff\nSENTINEL-EVENT-BODY\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SaveNotebook(ctx, sessionID, doc.ID, "# Plan\n\n## Handoff\nSENTINEL-EVENT-BODY-2\n", doc.Version); err != nil {
		t.Fatal(err)
	}
	if err := engine.DeleteNotebook(ctx, sessionID, doc.ID); err != nil {
		t.Fatal(err)
	}
	seen := map[string]json.RawMessage{}
	for drained := false; !drained; {
		select {
		case event := <-stream:
			seen[event.Type] = event.Data
			if strings.Contains(string(event.Data), "SENTINEL-EVENT-BODY") {
				t.Fatalf("event %s carries a body: %s", event.Type, event.Data)
			}
		default:
			drained = true
		}
	}
	raw, ok := seen["notebook.updated"]
	if !ok {
		t.Fatalf("no notebook.updated event: %v", seen)
	}
	var updated struct {
		NotebookID string `json:"notebookId"`
		Version    int64  `json:"version"`
		Bytes      int    `json:"bytes"`
	}
	decodeJSON(t, raw, &updated)
	if updated.NotebookID != doc.ID || updated.Version != 2 || updated.Bytes == 0 {
		t.Fatalf("notebook.updated = %s", raw)
	}
	raw, ok = seen["notebook.deleted"]
	if !ok {
		t.Fatalf("no notebook.deleted event: %v", seen)
	}
	var deleted struct {
		NotebookID string `json:"notebookId"`
		Version    int64  `json:"version"`
		Bytes      int    `json:"bytes"`
	}
	decodeJSON(t, raw, &deleted)
	if deleted.NotebookID != doc.ID || deleted.Version != 2 || deleted.Bytes == 0 {
		t.Fatalf("notebook.deleted = %s", raw)
	}
}

// A notebook read of a child is a session-source read, as read_thread is (RT-state-3, ADR-0018): the
// parent's notebook_list and notebook_read rows each store an edge citing the child, so revoking the
// child reaches and fences the parent. A read of the run's own notebooks cites nothing. After the
// revocation a run of another parent reads the child withdrawn: its run completes, its requests carry
// none of the child's notebook, and it stores no edge citing the child.
func TestNotebookReaderIsFencedWhenItsChildIsRevoked(t *testing.T) {
	t.Run("native", func(t *testing.T) {
		useNativeNotebooks(t)
		checkNotebookReaderFence(t, false)
	})
	t.Run("automatic", func(t *testing.T) { checkNotebookReaderFence(t, true) })
}

func checkNotebookReaderFence(t *testing.T, automatic bool) {
	call := toolCallResponse
	if automatic {
		call = notebookMethod
	}
	engine, parent := notebookEngine(t)
	ctx := context.Background()
	child, _ := childWithNotebook(t, engine, parent)
	if _, err := engine.CreateNotebook(ctx, parent, "plan", "# Plan\n"); err != nil {
		t.Fatal(err)
	}
	reader := &notebookProvider{responses: []protocol.ProviderResponse{
		call("nb1", "notebook_read", `{"notebook":"research","session_id":"`+child+`"}`),
		call("nb2", "notebook_list", `{"session_id":"`+child+`"}`),
		call("nb3", "notebook_read", `{"notebook":"plan"}`),
		finalResponse("read"),
	}}
	if automatic {
		reader.responses = slices.Insert(reader.responses, 0, describeNotebooks())
	}
	if r, err := engine.runAgentWith(ctx, parent, reader, AgentOptions{Input: "read the child's notebook", Policy: "read-only", MaxSteps: 6}); err != nil || r.Status != "completed" {
		t.Fatalf("reader run %+v %v", r, err)
	}
	if automatic {
		assertNotebookGateway(t, reader, 5)
	}
	cites := `SELECT count(*) FROM derived_origins WHERE session_id = ? AND source_kind = 'session' AND source_ref = ?`
	if n := countRows(t, engine, cites, parent, child); n != 2 {
		t.Fatalf("the parent stored %d edges citing the child, want one per notebook read of it", n)
	}
	if n := countRows(t, engine, cites, parent, parent); n != 0 {
		t.Fatalf("the parent stored %d edges citing itself", n)
	}

	rep, err := engine.RevokeSource(ctx, SourceSession, child, "user_revoked")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rep.Sessions, parent) {
		t.Fatalf("the revocation reached %v, not the parent that read the child's notebook", rep.Sessions)
	}
	if fenced, err := engine.store.SessionWithdrawn(ctx, parent); err != nil || !fenced {
		t.Fatalf("parent withdrawn %v %v", fenced, err)
	}

	// A second parent of the same child reads it only after the revocation.
	other, err := engine.NewSession(ctx, SessionOptions{Goal: "another parent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.store.AddRelation(ctx, session.Relation{ParentSessionID: other.ID, ChildSessionID: child, Kind: RelationSubagent}); err != nil {
		t.Fatal(err)
	}
	late := &notebookProvider{responses: []protocol.ProviderResponse{
		call("nb1", "notebook_read", `{"notebook":"research","session_id":"`+child+`"}`),
		call("nb2", "notebook_list", `{"session_id":"`+child+`"}`),
		finalResponse("read"),
	}}
	if automatic {
		late.responses = slices.Insert(late.responses, 0, describeNotebooks())
	}
	if r, err := engine.runAgentWith(ctx, other.ID, late, AgentOptions{Input: "read the child's notebook", Policy: "read-only", MaxSteps: 5}); err != nil || r.Status != "completed" {
		t.Fatalf("late reader run %+v %v", r, err)
	}
	tools := 0
	for _, m := range late.messages() {
		if strings.Contains(m.Content, notebookSentinel) {
			t.Fatalf("the late reader's request carries the revoked child's notebook in a %s row: %q", m.Role, m.Content)
		}
		if m.Role == "tool" && strings.Contains(m.Content, `"withdrawn":true`) {
			tools++
		}
	}
	if tools == 0 {
		t.Fatal("no tool row of the late reader marks the child withdrawn")
	}
	if n := countRows(t, engine, cites, other.ID, child); n != 0 {
		t.Fatalf("the late reader stored %d edges citing the withdrawn child", n)
	}
}

func assertNotebookGateway(t *testing.T, p *notebookProvider, requests int) {
	t.Helper()
	if len(p.requests) != requests {
		t.Fatalf("provider received %d requests, want %d", len(p.requests), requests)
	}
	first := p.requests[0].Tools
	gateways := 0
	for _, spec := range first {
		if spec.Name == "use_extension" {
			gateways++
		}
		if strings.HasPrefix(spec.Name, "notebook_") || strings.HasPrefix(spec.Name, "debug_") {
			t.Fatalf("automatic operation leaked into provider specs: %s", spec.Name)
		}
	}
	if gateways != 1 {
		t.Fatalf("got %d gateways, want one", gateways)
	}
	for i, req := range p.requests[1:] {
		if !reflect.DeepEqual(first, req.Tools) {
			t.Fatalf("tool prefix changed on request %d", i+2)
		}
	}
	for _, m := range p.requests[1].Messages {
		if m.Role == "tool" && m.ToolCallID == "describe" && m.Name == "use_extension" {
			for _, method := range []string{"notebook_read", "notebook_list", "notebook_update"} {
				if !strings.Contains(m.Content, method) {
					t.Fatalf("describe missing %s: %s", method, m.Content)
				}
			}
			return
		}
	}
	t.Fatal("missing gateway describe result")
}

func TestAutomaticNotebookUpdateChecksVersionAndDoesNotReplay(t *testing.T) {
	ctx := t.Context()
	e, id := notebookEngine(t)
	if _, err := e.CreateNotebook(ctx, id, "plan", "initial\n"); err != nil {
		t.Fatal(err)
	}
	p := &notebookProvider{responses: []protocol.ProviderResponse{
		describeNotebooks(),
		notebookMethod("append", "notebook_update", `{"notebook":"plan","op":"append","content":"once"}`),
		notebookMethod("stale", "notebook_update", `{"notebook":"plan","op":"replace","content":"stale","expected_version":1}`),
		finalResponse("done"),
	}}
	if r, err := e.runAgentWith(ctx, id, p, AgentOptions{Policy: "read-only", MaxSteps: 5}); err != nil || r.Status != "completed" {
		t.Fatalf("write run %+v %v", r, err)
	}
	assertNotebookGateway(t, p, 4)
	if !slices.ContainsFunc(p.requests[3].Messages, func(m protocol.Message) bool {
		return m.Role == "tool" && m.Name == "use_extension" && m.ToolCallID == "stale" && strings.Contains(m.Content, `"currentVersion":2`)
	}) {
		t.Fatal("stale gateway replacement did not return the current version under the original tool name")
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openEngineAt(t, e.workspace)
	if r, err := reopened.runAgentWith(ctx, id, &notebookProvider{}, AgentOptions{Input: "continue", Policy: "read-only", MaxSteps: 2}); err != nil || r.Status != "completed" {
		t.Fatalf("continuation %+v %v", r, err)
	}
	doc, err := reopened.Notebook(ctx, id, "plan")
	if err != nil || doc.Version != 2 || strings.Count(doc.Body, "once") != 1 || strings.Contains(doc.Body, "stale") {
		t.Fatalf("notebook after replay = %+v, %v", doc, err)
	}
	execs, err := reopened.store.ListAnsweredExecutions(ctx, id, 0)
	if err != nil || len(execs) != 2 || execs[0].ToolName != "notebook_update" || execs[0].Outcome != session.OutcomeComplete ||
		execs[1].ToolName != "notebook_update" || execs[1].Outcome != session.OutcomeFailed {
		t.Fatalf("durable method admissions = %+v, %v", execs, err)
	}
}

// The first call advances the workflow. Even a second call in the same
// provider reply must obey the new method ceiling as well as the old one.
func TestAutomaticNotebookWorkflowTransition(t *testing.T) {
	ctx := t.Context()
	e, id := notebookEngine(t)
	wf := json.RawMessage(`{"id":"notes","entry":"create","facts":{"saved":false},"actions":{
		"create":{"allowedTools":["use_extension","notebook_update"],
			"outcomes":[{"when":{"all":[{"tool":"notebook_update","ok":true},{"arg":"notebook","equals":"plan"}]},"set":{"saved":true}}],
			"routes":[{"to":"locked","when":{"fact":"saved","equals":true}}]},
		"locked":{"terminal":true,"allowedTools":["use_extension","notebook_read"]}}}`)
	writes := notebookMethod("first", "notebook_update", `{"notebook":"plan","op":"create","content":"first"}`)
	second := notebookMethod("second", "notebook_update", `{"notebook":"plan","op":"append","content":"blocked"}`)
	writes.Message.ToolCalls = append(writes.Message.ToolCalls, second.Message.ToolCalls...)
	p := &notebookProvider{responses: []protocol.ProviderResponse{describeNotebooks(), writes, finalResponse("done")}}
	if r, err := e.runAgentWith(ctx, id, p, AgentOptions{Policy: "read-only", MaxSteps: 4, Workflow: wf}); err != nil || r.Status != "completed" {
		t.Fatalf("workflow run %+v %v", r, err)
	}
	state, err := e.loadTaskState(ctx, id)
	if err != nil || state.Workflow == nil || state.Workflow.CurrentAction != "locked" {
		t.Fatalf("workflow missed the native method or its arguments: %+v %v", state.Workflow, err)
	}
	if doc, err := e.Notebook(ctx, id, "plan"); err != nil || doc.Version != 1 || doc.Body != "first" {
		t.Fatalf("post-transition write reached notebook: %+v %v", doc, err)
	}
}

func TestAutomaticNotebookMethodGuards(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts AgentOptions
		hook bool
	}{
		{"denied method", AgentOptions{ToolDenylist: []string{"notebook_update"}}, false},
		{"gateway only", AgentOptions{ToolAllowlist: []string{"use_extension", "notebook_read"}}, false},
		{"workflow", AgentOptions{Workflow: json.RawMessage(`{"id":"read","entry":"view","actions":{"view":{"terminal":true,"allowedTools":["use_extension","notebook_read"]}}}`)}, false},
		{"safety hook", AgentOptions{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, id := notebookEngine(t)
			ctx := t.Context()
			if tc.hook {
				if err := e.RegisterLifecycleHook(&platformHook{id: "guard", events: []LifecycleEvent{LifecycleBeforeToolCall},
					fn: func(_ context.Context, req LifecycleRequest) (LifecycleResult, error) {
						if req.ToolName == "notebook_update" && req.ToolArgs["notebook"] == "denied" {
							return LifecycleResult{Decision: HookDeny, Feedback: "private notebook policy"}, nil
						}
						return LifecycleResult{Decision: HookContinue}, nil
					}}); err != nil {
					t.Fatal(err)
				}
			}
			p := &notebookProvider{responses: []protocol.ProviderResponse{
				describeNotebooks(),
				notebookMethod("write", "notebook_update", `{"notebook":"denied","op":"create","content":"blocked"}`),
				finalResponse("done"),
			}}
			tc.opts.Policy, tc.opts.MaxSteps = "read-only", 4
			if r, err := e.runAgentWith(ctx, id, p, tc.opts); err != nil || r.Status != "completed" || len(p.requests) != 3 {
				t.Fatalf("run %+v %v; requests=%d", r, err, len(p.requests))
			}
			if !slices.ContainsFunc(p.requests[1].Messages, func(m protocol.Message) bool {
				return m.ToolCallID == "describe" && strings.Contains(m.Content, "notebook_read") && strings.Contains(m.Content, "notebook_update") == tc.hook
			}) {
				t.Fatal("describe did not reflect the method ceiling")
			}
			if !slices.ContainsFunc(p.requests[2].Messages, func(m protocol.Message) bool {
				return m.ToolCallID == "write" && m.Origin == protocol.OriginToolNotStarted && (!tc.hook || strings.Contains(m.Content, "private notebook policy"))
			}) {
				t.Fatal("gateway write was not refused before dispatch")
			}
			if docs, err := e.Notebooks(ctx, id); err != nil || len(docs) != 0 {
				t.Fatalf("refused method wrote notebooks: %+v, %v", docs, err)
			}
		})
	}
}

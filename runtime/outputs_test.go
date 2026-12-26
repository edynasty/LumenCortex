package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

// bigCommand prints 636 KB whose middle, which a result cuts, holds one line of its own.
const bigCommand = `i=0; while [ $i -lt 53 ]; do printf '%12000s\n' $i; i=$((i+1)); [ $i -eq 30 ] && echo needle-in-the-middle; done; :`

// scriptedTools answers each request with the next function, then stops.
type scriptedTools struct {
	steps    []func(protocol.ProviderRequest) protocol.ProviderResponse
	requests []protocol.ProviderRequest
}

func (p *scriptedTools) Model() string { return "steps" }

func (p *scriptedTools) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.requests = append(p.requests, req)
	if len(p.requests) > len(p.steps) {
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}, nil
	}
	return p.steps[len(p.requests)-1](req), nil
}

func (p *scriptedTools) call(id, name string, args func(protocol.ProviderRequest) string) *scriptedTools {
	p.steps = append(p.steps, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		return toolCalls(tc(id, name, args(req)))
	})
	return p
}

func fixed(args string) func(protocol.ProviderRequest) string {
	return func(protocol.ProviderRequest) string { return args }
}

func bashArgs(command string) string {
	raw, _ := json.Marshal(map[string]string{"command": command})
	return string(raw)
}

type cutStream struct {
	Head, Tail string
	Total      int64
	Truncated  bool
	Middle     *struct {
		Handle   string
		From, To int64
	}
	Lost *struct{ From, To int64 }
}

func stdoutOf(t *testing.T, content string) cutStream {
	t.Helper()
	var out struct{ Stdout cutStream }
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		t.Fatalf("bash result %q: %v", content, err)
	}
	return out.Stdout
}

func runTools(t *testing.T, engine *Engine, id string, p *scriptedTools, opts AgentOptions) []protocol.Message {
	t.Helper()
	opts.Policy, opts.MaxSteps = "full", len(p.steps)+2
	if opts.Input == "" {
		opts.Input = "go"
	}
	res, err := engine.runAgentWith(context.Background(), id, p, opts)
	if err != nil || res.Status != "completed" {
		t.Fatalf("run %+v %v", res, err)
	}
	return p.requests[len(p.requests)-1].Messages
}

func skipWithoutSh(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the commands are POSIX shell")
	}
}

// cutOutput runs one command whose output is cut and returns its handle.
func cutOutput(t *testing.T, engine *Engine, id string) string {
	t.Helper()
	p := (&scriptedTools{}).call("big", "bash", fixed(bashArgs(bigCommand)))
	runTools(t, engine, id, p, AgentOptions{})
	out := stdoutOf(t, lastToolResult(p.requests[1], "big"))
	if out.Middle == nil || out.Lost != nil {
		t.Fatalf("cut output of %d bytes: middle %+v lost %+v", out.Total, out.Middle, out.Lost)
	}
	return out.Middle.Handle
}

func keptFiles(t *testing.T, engine *Engine, id string) []string {
	t.Helper()
	files, err := engine.outputs.Files([]string{id})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// A model reads what its bash result cut: the run that made it, and a later run of the session after a
// restart. The tool list does not change on the way.
func TestAgentReadsWhatItsBashResultCut(t *testing.T) {
	skipWithoutSh(t)
	workspace := t.TempDir()
	engine, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	h := newTestSession(t, engine, "find the needle")
	var handle string
	find := func(protocol.ProviderRequest) string {
		return `{"handle":"` + handle + `","offset":0,"find":"needle","limit":64}`
	}
	p := (&scriptedTools{}).
		call("small", "bash", fixed(bashArgs("echo hello"))).
		call("big", "bash", fixed(bashArgs(bigCommand))).
		call("find", "read_output", func(req protocol.ProviderRequest) string {
			handle = stdoutOf(t, lastToolResult(req, "big")).Middle.Handle
			return find(req)
		})
	runTools(t, engine, h.ID, p, AgentOptions{})
	last := p.requests[3]
	if small := lastToolResult(last, "small"); strings.Contains(small, "middle") || strings.Contains(small, "lost") {
		t.Fatalf("a whole result changed: %s", small)
	}
	big := stdoutOf(t, lastToolResult(last, "big"))
	if big.Total < 600_000 || strings.Contains(big.Head+big.Tail, "needle") || big.Middle.From != shell.DefaultHeadBytes || big.Middle.To != big.Total-shell.DefaultTailBytes {
		t.Fatalf("cut result of %d bytes, middle %+v", big.Total, big.Middle)
	}
	if got := lastToolResult(last, "find"); !strings.Contains(got, `needle-in-the-middle\n`) || !strings.Contains(got, `"match":`) {
		t.Fatalf("read_output: %s", got)
	}
	for i, req := range p.requests {
		if fmt.Sprint(req.Tools) != fmt.Sprint(p.requests[0].Tools) {
			t.Fatalf("request %d offers other tools", i)
		}
	}
	if files := keptFiles(t, engine, h.ID); len(files) != 1 {
		t.Fatalf("kept files %q, want one for the one cut stream", files)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	if engine, err = Open(Options{Workspace: workspace}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	again := (&scriptedTools{}).call("again", "read_output", find)
	if got := lastToolResult(protocol.ProviderRequest{Messages: runTools(t, engine, h.ID, again, AgentOptions{})}, "again"); !strings.Contains(got, "needle-in-the-middle") {
		t.Fatalf("a later run reads %s", got)
	}
}

// A handle works for the session whose result named it and says nothing to any other: not to a child,
// not to one that printed the handle itself, and not whether it was ever issued.
func TestKeptOutputStaysWithItsSession(t *testing.T) {
	skipWithoutSh(t)
	engine, _ := gitEngine(t)
	owner := newTestSession(t, engine, "owner")
	handle := cutOutput(t, engine, owner.ID)
	never := "out_" + strings.Repeat("0", 32)
	ctx := context.Background()
	child := newTestSession(t, engine, "child")
	if err := engine.store.AddRelation(ctx, session.Relation{ParentSessionID: owner.ID, ChildSessionID: child.ID, Kind: RelationSubagent}); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"another session": newTestSession(t, engine, "other").ID, "a child": child.ID} {
		var answers []string
		for _, h := range []string{handle, never} {
			page, err := engine.runOutputs(id).Read(ctx, h, outputs.Query{Limit: 100})
			if !errors.Is(err, outputs.ErrUnavailable) || page.Data != "" {
				t.Fatalf("%s: %+v %v", name, page, err)
			}
			answers = append(answers, err.Error())
		}
		if answers[0] != answers[1] {
			t.Fatalf("%s tells an issued handle from another: %q", name, answers)
		}
	}
	// A handle this session only printed is in its transcript, and still opens nothing.
	parrot := newTestSession(t, engine, "parrot")
	read := func(h string) func(protocol.ProviderRequest) string {
		return fixed(`{"handle":"` + h + `","offset":0}`)
	}
	p := (&scriptedTools{}).
		call("echo", "bash", fixed(bashArgs("echo "+handle+" "+never))).
		call("issued", "read_output", read(handle)).
		call("never", "read_output", read(never)).
		call("path", "read_output", read("../lumencortex.db"))
	req := protocol.ProviderRequest{Messages: runTools(t, engine, parrot.ID, p, AgentOptions{})}
	if a, b := lastToolResult(req, "issued"), lastToolResult(req, "never"); a != b || !strings.Contains(a, "error") || strings.Contains(a, "data") {
		t.Fatalf("a printed handle: %s, one never issued: %s", a, b)
	}
	if got := lastToolResult(req, "path"); !strings.Contains(got, "no kept output with this handle") {
		t.Fatalf("a path as handle: %s", got)
	}
}

// A step names a handle only when it offers read_output, and read_output goes with bash: under the run's
// tool lists, under a workflow's, and for the rest of a step whose first call moved the workflow on.
func TestReadOutputGoesWithBash(t *testing.T) {
	skipWithoutSh(t)
	engine, _ := gitEngine(t)
	handle := cutOutput(t, engine, newTestSession(t, engine, "owner").ID)
	read := fixed(`{"handle":"` + handle + `","offset":0}`)
	for _, denied := range []string{"read_output", " read_output ", "bash"} {
		id := newTestSession(t, engine, "without "+denied).ID
		p := (&scriptedTools{}).call("big", "bash", fixed(bashArgs(bigCommand))).call("read", "read_output", read)
		req := protocol.ProviderRequest{Messages: runTools(t, engine, id, p, AgentOptions{ToolDenylist: []string{denied}})}
		for _, spec := range p.requests[0].Tools {
			if spec.Name == "read_output" {
				t.Fatalf("without %s read_output is offered", denied)
			}
		}
		if got := lastToolResult(req, "read"); !strings.Contains(got, "not allowed") {
			t.Fatalf("without %s read_output returns %s", denied, got)
		}
		if got := lastToolResult(req, "big"); strings.Contains(got, "out_") || len(keptFiles(t, engine, id)) != 0 {
			t.Fatalf("without %s the result names a handle, files %q", denied, keptFiles(t, engine, id))
		}
		capabilities, err := engine.Capabilities(context.Background(), CapabilityQuery{Denylist: []string{denied}})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range capabilities {
			if c.ToolID == "read_output" && (c.Enabled || c.DisabledReason != "denylist") {
				t.Fatalf("without %s the catalog lists %+v", denied, c)
			}
		}
	}

	bashOnly := `{"id":"w","entry":"run","facts":{"ran":false},"actions":{"run":{"terminal":true,"allowedTools":["bash"],` +
		`"outcomes":[{"when":{"tool":"bash","ok":true},"set":{"ran":true}}],"completeWhen":{"fact":"ran","equals":true}}}}`
	id := newTestSession(t, engine, "a workflow with bash alone").ID
	p := (&scriptedTools{}).call("big", "bash", fixed(bashArgs(bigCommand)))
	runTools(t, engine, id, p, AgentOptions{Workflow: json.RawMessage(bashOnly)})
	if got := lastToolResult(p.requests[1], "big"); !stdoutOf(t, got).Truncated || strings.Contains(got, "out_") || len(keptFiles(t, engine, id)) != 0 {
		t.Fatalf("a workflow without read_output: the result names a handle, files %q", keptFiles(t, engine, id))
	}

	moves := `{"id":"w","entry":"run","facts":{"ran":false},"actions":{"run":{"allowedTools":["bash","read_output"],` +
		`"outcomes":[{"when":{"tool":"bash","ok":true},"set":{"ran":true}}],"completeWhen":{"fact":"ran","equals":true},"routes":[{"to":"after"}]},` +
		`"after":{"terminal":true,"allowedTools":["read_output"],"completeWhen":{"fact":"ran","equals":true}}}}`
	id = newTestSession(t, engine, "a workflow that leaves bash behind").ID
	p = &scriptedTools{steps: []func(protocol.ProviderRequest) protocol.ProviderResponse{func(req protocol.ProviderRequest) protocol.ProviderResponse {
		return toolCalls(tc("ran", "bash", bashArgs("true")), tc("read", "read_output", read(req)))
	}}}
	runTools(t, engine, id, p, AgentOptions{Workflow: json.RawMessage(moves)})
	if got := lastToolResult(p.requests[1], "read"); !strings.Contains(got, "not allowed") {
		t.Fatalf("after the workflow withdrew bash read_output returns %s", got)
	}
}

// Another session's read_thread and cognitive maintenance see that a page was read, not the page.
func TestOtherReadersSeeNoKeptPage(t *testing.T) {
	skipWithoutSh(t)
	engine, root := gitEngine(t)
	ctx := context.Background()
	owner := newTestSession(t, engine, "owner")
	p := (&scriptedTools{}).
		call("big", "bash", fixed(bashArgs(bigCommand))).
		call("page", "read_output", func(req protocol.ProviderRequest) string {
			return `{"handle":"` + stdoutOf(t, lastToolResult(req, "big")).Middle.Handle + `","offset":0,"find":"needle","limit":64}`
		})
	runTools(t, engine, owner.ID, p, AgentOptions{})
	agent, err := threadReader{engine: engine, sessionID: newTestSession(t, engine, "reader").ID, workspace: root}.ReadThread(ctx, owner.ID, true, -1)
	if err != nil {
		t.Fatal(err)
	}
	maintenance, err := engine.readThread(ctx, owner.ID, root, true, transcriptRequest{want: true, before: -1})
	if err != nil {
		t.Fatal(err)
	}
	for name, view := range map[string]ThreadView{"read_thread": agent.(ThreadView), "maintenance": maintenance} {
		seen := map[string]transcriptMessage{}
		for _, m := range view.Transcript.Messages {
			seen[m.ToolCallID] = m
		}
		if big, page := seen["big"], seen["page"]; big.Content == "" || page.ToolCallID == "" || page.Content != "" || !page.Cut {
			t.Fatalf("%s: bash result %d bytes, page %+v", name, len(big.Content), page)
		}
	}
}

// Once the session is revoked its kept output is not read any more, though the copy still exists.
func TestRevokedSessionReadsNoKeptOutput(t *testing.T) {
	skipWithoutSh(t)
	engine, _ := gitEngine(t)
	ctx := context.Background()
	h := newTestSession(t, engine, "revoked")
	handle := cutOutput(t, engine, h.ID)
	read := func() error {
		_, err := engine.runOutputs(h.ID).Read(ctx, handle, outputs.Query{Limit: 100})
		return err
	}
	if err := read(); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.RevokeSource(ctx, SourceSession, h.ID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	if err := read(); !errors.Is(err, outputs.ErrUnavailable) || len(keptFiles(t, engine, h.ID)) != 1 {
		t.Fatalf("after the revocation: %v", err)
	}
}

// Deleting a session removes its kept output, which the preview names; other sessions keep theirs. A
// deletion that cannot remove a copy stays pending with the rows in place, and the next one finishes it.
func TestSessionDeletionRemovesItsKeptOutput(t *testing.T) {
	skipWithoutSh(t)
	engine, _ := gitEngine(t)
	ctx := context.Background()
	h, other := newTestSession(t, engine, "delete"), newTestSession(t, engine, "keep")
	cutOutput(t, engine, h.ID)
	cutOutput(t, engine, other.ID)
	// A copy of the other session that names the deleted one goes with it, like the transcript rows that do.
	mention := (&scriptedTools{}).call("mention", "bash", fixed(bashArgs("echo "+h.ID+"; "+bigCommand)))
	runTools(t, engine, other.ID, mention, AgentOptions{})
	mentioned := stdoutOf(t, lastToolResult(mention.requests[1], "mention")).Middle.Handle
	files := keptFiles(t, engine, h.ID)
	p, err := engine.DeletionPreview(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, o := range p.Outside {
		if o.Kind == "commandOutput" {
			listed = append(listed, o.Path)
		}
	}
	if len(files) != 1 || fmt.Sprint(listed) != fmt.Sprint(files) {
		t.Fatalf("preview lists %q, kept %q", listed, files)
	}
	if os.Geteuid() != 0 {
		dir := filepath.Dir(files[0])
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		_, err := engine.DeleteSession(ctx, h.ID, WorktreeCleanup{})
		if chmod := os.Chmod(dir, 0o700); chmod != nil {
			t.Fatal(chmod)
		}
		if err == nil {
			t.Fatal("a deletion that left the copy reported success")
		}
		if pending, err := engine.store.PendingPrivacyDeletion(ctx, h.ID); err != nil || pending == nil {
			t.Fatalf("pending deletion %v %v", pending, err)
		}
	}
	if _, err := engine.DeleteSession(ctx, h.ID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	if left := keptFiles(t, engine, h.ID); len(left) != 0 {
		t.Fatalf("kept output survived the deletion: %q", left)
	}
	if left := keptFiles(t, engine, other.ID); len(left) != 1 || strings.Contains(left[0], mentioned) {
		t.Fatalf("another session's kept output: %q", left)
	}
	if _, err := engine.runOutputs(other.ID).Read(ctx, mentioned, outputs.Query{Limit: 100}); !errors.Is(err, outputs.ErrUnavailable) {
		t.Fatalf("the handle of a result the deletion emptied: %v", err)
	}
}

// Put the reference only in the retained middle, never in the inline preview.
func binaryMention(id string) string {
	return bashArgs(fmt.Sprintf(`printf '%%%ds\000%%s\n' x %s; `, shell.DefaultHeadBytes, id) + bigCommand)
}

// The page is another transcript copy even when its stream bytes are binary.
func TestDeletionErasesBinaryOutputMentions(t *testing.T) {
	skipWithoutSh(t)
	e, _ := gitEngine(t)
	victim, owner := newTestSession(t, e, "delete"), newTestSession(t, e, "keep")
	p := (&scriptedTools{}).call("binary", "bash", fixed(binaryMention(victim.ID))).
		call("page", "read_output", func(req protocol.ProviderRequest) string {
			handle := stdoutOf(t, lastToolResult(req, "binary")).Middle.Handle
			return fmt.Sprintf(`{"handle":%q,"offset":%d,"limit":64}`, handle, shell.DefaultHeadBytes)
		})
	runTools(t, e, owner.ID, p, AgentOptions{})
	if got := lastToolResult(p.requests[2], "page"); !strings.Contains(got, `"encoding":"base64"`) {
		t.Fatalf("not a binary page: %q", got)
	}
	if preview, err := e.DeletionPreview(t.Context(), victim.ID); err != nil || preview.Copies != 1 {
		t.Errorf("preview counted %d copies, want the binary page: %v", preview.Copies, err)
	}
	if _, err := e.DeleteSession(t.Context(), victim.ID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND role='tool'
		AND json_extract(json,'$.tool_call_id')='page' AND json_extract(json,'$.content')=?`, owner.ID, session.RemovedContent); n != 1 {
		t.Fatal("the base64 page naming the deleted session survived")
	}
}

// A maintenance candidate is a copy too. Only its id, not the source session's, is in the
// retained bytes and in the binary page the other session read from them.
func TestDeletionIncludesDerivedOutputCopies(t *testing.T) {
	skipWithoutSh(t)
	w := newPrivacyWorld(t)
	e := w.f.engine
	owner := newTestSession(t, e, "reader")
	count := func() int64 {
		t.Helper()
		p, err := e.DeletionPreview(t.Context(), w.a)
		if err != nil {
			t.Fatal(err)
		}
		return p.Copies
	}
	before := count()
	p := (&scriptedTools{}).call("binary", "bash", fixed(binaryMention(w.free))).
		call("derived", "read_output", func(req protocol.ProviderRequest) string {
			handle := stdoutOf(t, lastToolResult(req, "binary")).Middle.Handle
			return fmt.Sprintf(`{"handle":%q,"offset":%d,"limit":256}`, handle, shell.DefaultHeadBytes)
		})
	runTools(t, e, owner.ID, p, AgentOptions{})
	if got := lastToolResult(p.requests[2], "derived"); !strings.Contains(got, `"encoding":"base64"`) || len(keptFiles(t, e, owner.ID)) != 1 {
		t.Fatalf("derived page: %q", got)
	}
	if n := count() - before; n != 1 {
		t.Errorf("preview change = %d copies, want 1", n)
	}
	if _, err := e.DeleteSession(t.Context(), w.a, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND role='tool'
		AND json_extract(json,'$.tool_call_id')='derived' AND json_extract(json,'$.content')=?`, owner.ID, session.RemovedContent); n != 1 {
		t.Error("the candidate page survived")
	}
	if len(keptFiles(t, e, owner.ID)) != 0 {
		t.Error("the kept stream mentioning the candidate survived")
	}
}

// The bash result names a deleted source on stderr, not in its retained stdout.
// A different call's metadata cannot stand in for the emptied issuing result.
func TestEmptiedBashResultCannotBeReissuedByCallID(t *testing.T) {
	skipWithoutSh(t)
	engine, _ := gitEngine(t)
	ctx := context.Background()
	victim, owner := newTestSession(t, engine, "delete"), newTestSession(t, engine, "keep")
	var handle string
	p := (&scriptedTools{}).call("big", "bash", fixed(bashArgs("echo "+victim.ID+" >&2; "+bigCommand)))
	p.steps = append(p.steps, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		handle = stdoutOf(t, lastToolResult(req, "big")).Middle.Handle
		return toolCalls(tc(`"handle":"`+handle+`"`, "bash", bashArgs("true")))
	})
	runTools(t, engine, owner.ID, p, AgentOptions{})
	read := func() (outputs.Page, error) {
		return engine.runOutputs(owner.ID).Read(ctx, handle, outputs.Query{Limit: 64, Find: "needle"})
	}
	if page, err := read(); err != nil || !strings.Contains(page.Data, "needle") {
		t.Fatalf("before deletion: %v", err)
	}
	if _, err := engine.DeleteSession(ctx, victim.ID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	if page, err := read(); !errors.Is(err, outputs.ErrUnavailable) || page.Data != "" {
		t.Fatalf("after deletion: page bytes=%d, err=%v", len(page.Data), err)
	}
}

// The job sweep, which every Open runs, applies the retention to kept output and removes that of a
// session whose row is gone.
func TestSweepRemovesExpiredAndOrphanedKeptOutput(t *testing.T) {
	skipWithoutSh(t)
	engine, _ := gitEngine(t)
	ctx := context.Background()
	fresh, expired := newTestSession(t, engine, "fresh"), newTestSession(t, engine, "expired")
	cutOutput(t, engine, fresh.ID)
	cutOutput(t, engine, expired.ID)
	old := time.Now().Add(-365 * 24 * time.Hour)
	if err := os.Chtimes(keptFiles(t, engine, expired.ID)[0], old, old); err != nil {
		t.Fatal(err)
	}
	c := engine.outputs.Capture("session_gone")
	_, _ = c.Writer("stdout").Write([]byte("orphan"))
	if handle, _ := c.Publish("stdout", 6, 0); handle == "" {
		t.Fatal("no orphan to sweep")
	}
	if err := engine.jobs.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int{fresh.ID: 1, expired.ID: 0, "session_gone": 0} {
		if files := keptFiles(t, engine, id); len(files) != want {
			t.Errorf("%s keeps %q, want %d", id, files, want)
		}
	}
	if _, err := engine.store.Get(ctx, "session_gone"); !errors.Is(err, session.ErrNotFound) {
		t.Fatal(err)
	}
}

package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/anthropic"
)

// While the window drops nothing, every message a run already sent is sent again unchanged, with the
// reasoning echo of every step.
func TestSentMessagesNeverChange(t *testing.T) {
	unit := `{"id":"u1","goal":"do it"}`
	done := `{"id":"u1","status":"completed","summary":"ok"}`
	list, note := `{"path":"."}`, `{"text":"port is 8080"}`
	type c [2]string
	for name, tc := range map[string]struct {
		opts    AgentOptions
		updates int // a note the run wrote needs none: its result shows it
		calls   []c
	}{
		"autonomous unit":        {AgentOptions{}, 2, []c{{"list_dir", list}, {"work_unit_create", unit}, {"list_dir", list}, {"work_unit_update", done}}},
		"autonomous note+unit":   {AgentOptions{}, 2, []c{{"note_write", note}, {"list_dir", list}, {"work_unit_create", unit}, {"work_unit_update", done}}},
		"autonomous note_remove": {AgentOptions{}, 1, []c{{"note_write", note}, {"list_dir", list}, {"note_remove", `{"id":"n1"}`}, {"list_dir", list}}},
		"budgeted note":          {AgentOptions{Budget: &config.Budget{TokenBudget: 1 << 40}}, 0, []c{{"list_dir", list}, {"note_write", note}, {"list_dir", list}}},
		"interactive notes":      {AgentOptions{Interactive: true}, 0, []c{{"note_write", note}, {"list_dir", list}, {"note_write", `{"text":"host is a"}`}}},
		"interactive unit":       {AgentOptions{Interactive: true}, 1, []c{{"list_dir", list}, {"work_unit_create", unit}, {"list_dir", list}}},
	} {
		t.Run(name, func(t *testing.T) {
			engine, id := notebookEngine(t)
			p := &notebookProvider{}
			for i, call := range tc.calls {
				r := toolCallResponse(fmt.Sprint("c", i), call[0], call[1])
				r.Echo = protocol.NewEcho("k", []byte(fmt.Sprint("E", i)), 1)
				p.responses = append(p.responses, r)
			}
			p.responses = append(p.responses, finalResponse("done"))
			for i := range p.responses {
				p.responses[i].Usage = protocol.Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7,
					InputUsage: &protocol.InputUsage{CompleteInputs: 1, CompleteOutputs: 1, Ordinary: protocol.TokenBucket{Tokens: 5, Known: 1}}}
			}
			tc.opts.Policy, tc.opts.MaxSteps = "workspace", 9
			res, err := engine.runAgentWith(context.Background(), id, p, tc.opts)
			if err != nil || res.Status != "completed" {
				t.Fatalf("%s %v", res.Status, err)
			}
			for i := 1; i < len(p.requests); i++ {
				prev, next := p.requests[i-1], p.requests[i]
				if !reflect.DeepEqual(prev.Tools, next.Tools) {
					t.Errorf("request %d: tools changed", i+1)
				}
				for k := range prev.Messages {
					if !reflect.DeepEqual(prev.Messages[k], next.Messages[k]) {
						t.Errorf("request %d rewrote message %d", i+1, k)
						break
					}
				}
			}
			last, echoes := p.requests[len(p.requests)-1], 0
			updates := 0
			for _, m := range last.Messages {
				if session.IsContextDelta(m) {
					updates++
				}
			}
			if updates != tc.updates {
				t.Errorf("the run appended %d Task State updates, want %d", updates, tc.updates)
			}
			for _, e := range last.Echo {
				if !e.IsZero() {
					echoes++
				}
			}
			if echoes != len(tc.calls) {
				t.Errorf("the last request carries %d of %d echoes", echoes, len(tc.calls))
			}
		})
	}
}

// The deadline reserve row is appended without costing the run its echo.
func TestDeadlineRowKeepsEcho(t *testing.T) {
	engine, id := notebookEngine(t)
	p := &slowProvider{delay: map[int]time.Duration{1: 2200 * time.Millisecond}}
	deadline := time.Now().Add(4 * time.Second)
	res, err := engine.runAgentWith(context.Background(), id, p, AgentOptions{Policy: "workspace", MaxSteps: 6, Deadline: &deadline})
	last := p.requests[len(p.requests)-1]
	var rows, echoes int
	for i, m := range last.Messages {
		if m.Origin == protocol.OriginDeadline {
			rows++
		}
		if i < len(last.Echo) && !last.Echo[i].IsZero() {
			echoes++
		}
	}
	if rows != 2 || echoes != 2 {
		t.Fatalf("status=%s err=%v deadline rows=%d echoes=%d, want 2 and 2", res.Status, err, rows, echoes)
	}
}

type slowProvider struct {
	notebookProvider
	delay map[int]time.Duration
}

func (p *slowProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	n := len(p.requests)
	p.requests = append(p.requests, req)
	time.Sleep(p.delay[n])
	if n >= 2 {
		return finalResponse("done"), nil
	}
	r := toolCallResponse(fmt.Sprint("c", n), "list_dir", `{"path":"."}`)
	r.Echo = protocol.NewEcho("k", []byte("E"), 1)
	return r, nil
}

// prefixCheckServer applies the documented Claude prefix check: a thinking block is accepted only behind
// the system, tools and earlier messages it was produced after, and behind the same previous thinking
// block. A block's signature records both.
type prefixCheckServer struct {
	script   []string // tool_use JSON {"name","input"} per answered request; then text
	n        int      // answered
	thinking []int    // blocks per answered request
	refused  []string
}

func withoutThinking(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if k != "cache_control" {
				out[k] = withoutThinking(e)
			}
		}
		return out
	case []any:
		var out []any
		for _, e := range x {
			if m, ok := e.(map[string]any); !ok || m["type"] != "thinking" {
				out = append(out, withoutThinking(e))
			}
		}
		return out
	}
	return v
}

func prefixSignature(body map[string]any, before []any) string {
	raw, _ := json.Marshal([]any{withoutThinking(body["system"]), withoutThinking(body["tools"]), withoutThinking(before)})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func (s *prefixCheckServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	msgs, _ := body["messages"].([]any)
	w.Header().Set("Content-Type", "application/json")
	blocks, previous := 0, ""
	for i, m := range msgs {
		content, _ := m.(map[string]any)["content"].([]any)
		for _, b := range content {
			block, _ := b.(map[string]any)
			if block["type"] != "thinking" {
				continue
			}
			signature, _ := block["signature"].(string)
			prefix, before, _ := strings.Cut(signature, "|")
			if prefix != prefixSignature(body, msgs[:i]) || (blocks > 0 && before != previous) {
				s.refused = append(s.refused, fmt.Sprintf("request %d, message %d", s.n+1, i))
				w.WriteHeader(400)
				fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"The block is bound to a different conversation"}}`)
				return
			}
			blocks, previous = blocks+1, prefix
		}
	}
	s.thinking = append(s.thinking, blocks)
	think := fmt.Sprintf(`{"type":"thinking","thinking":"t%d","signature":%q}`, s.n, prefixSignature(body, msgs)+"|"+previous)
	s.n++
	if s.n > len(s.script) {
		fmt.Fprintf(w, `{"content":[%s,{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`, think)
		return
	}
	fmt.Fprintf(w, `{"content":[%s,{"type":"tool_use","id":"c%d",%s],"stop_reason":"tool_use","usage":{"input_tokens":5,"output_tokens":2}}`, think, s.n, strings.TrimPrefix(s.script[s.n-1], "{"))
}

// A server that refuses a thinking block whose prefix changed never refuses a request of a run, and a
// run whose window holds everything sends back all of its thinking.
func TestPrefixCheckedThinking(t *testing.T) {
	list := `{"name":"list_dir","input":{"path":"."}}`
	note := `{"name":"note_write","input":{"text":"port is 8080"}}`
	var reads, long []string
	for i := range 20 {
		read := fmt.Sprintf(`{"name":"read_file","input":{"path":"f%d.txt"}}`, i%10)
		if i < 10 {
			reads = append(reads, read)
		}
		if long = append(long, read); i%3 == 2 {
			long = append(long, fmt.Sprintf(`{"name":"note_write","input":{"text":"fact %d"}}`, i))
		}
	}
	for name, tc := range map[string]struct {
		context int
		script  []string
		opts    AgentOptions
		edit    bool
		all     bool // the last request carries every thinking block
	}{
		"autonomous note":        {64000, []string{list, note, list}, AgentOptions{}, false, true},
		"interactive note":       {64000, []string{list, note, list}, AgentOptions{Interactive: true}, false, true},
		"host edit":              {64000, []string{list, list, list}, AgentOptions{}, true, true},
		"window slide":           {32000, reads, AgentOptions{}, false, false},
		"slide with notes":       {32000, long, AgentOptions{}, false, false},
		"interactive with notes": {32000, long, AgentOptions{Interactive: true}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			useGlobalConfig(t, strings.ReplaceAll(modelConfig(""), `"context": 8000`, fmt.Sprintf(`"context": %d`, tc.context)))
			e, root := gitEngine(t)
			for i := range 10 {
				if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%d.txt", i)), []byte(strings.Repeat(fmt.Sprintf("line %d of a file\n", i), 700)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			h := newTestSession(t, e, "Check the files")
			srv := &prefixCheckServer{script: tc.script}
			hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.edit && srv.n == 1 {
					brief := "revised criterion"
					if _, err := e.EditTaskState(context.Background(), h.ID, TaskStateEdit{Brief: &brief}); err != nil {
						t.Error(err)
					}
				}
				srv.ServeHTTP(w, r)
			}))
			defer hs.Close()
			client, err := anthropic.New(anthropic.Config{Model: "claude-loopback", BaseURL: hs.URL, DisableStreaming: true})
			if err != nil {
				t.Fatal(err)
			}
			bindRef(e, "c", client)
			tc.opts.ModelRef, tc.opts.MaxSteps = "test/c", 40
			res, err := e.RunAgent(context.Background(), h.ID, tc.opts)
			if err != nil || res.Status != "completed" || len(srv.refused) > 0 {
				t.Fatalf("status=%s err=%v refused=%v", res.Status, err, srv.refused)
			}
			if got := srv.thinking[len(srv.thinking)-1]; tc.all && got != len(tc.script) {
				t.Errorf("the last request carries %d of %d thinking blocks: %v", got, len(tc.script), srv.thinking)
			}
		})
	}
}

func answeredPrefix(t *testing.T, e *Engine, id string) *session.RequestEnvelope {
	t.Helper()
	env, err := e.store.LastMainRequest(t.Context(), id)
	if err != nil || env == nil || env.State != session.RequestAnswered || env.Prefix == nil || !env.LineageComplete {
		t.Fatalf("last main request: %+v, %v", env, err)
	}
	return env
}

// Check the actual ordered prefix as well as the local evidence. Neither proves an upstream hit.
func assertWarmTurn(t *testing.T, prev, next *session.RequestEnvelope, before, after protocol.ProviderRequest) {
	t.Helper()
	if next.RunID == prev.RunID || next.Prefix.PreviousRequestID != prev.RequestID || !slices.Equal(next.Prefix.Reasons, []string{session.PrefixReasonSameObserved}) {
		t.Fatalf("request %s -> %s: %+v", prev.RequestID, next.RequestID, next.Prefix)
	}
	if !reflect.DeepEqual(before.Tools, after.Tools) || len(after.Messages) <= len(before.Messages) || !reflect.DeepEqual(before.Messages, after.Messages[:len(before.Messages)]) {
		t.Fatal("a warm turn changed the tools or rewrote the preceding request's messages")
	}
	for _, echo := range after.Echo {
		if !echo.IsZero() {
			t.Fatal("a provider echo survived the Run boundary")
		}
	}
}

// A receipt can still be in the window when the render budget omits its note. Reopening a warm
// thread must keep the receipts and their extra refs, but neither display thoughts nor echoes.
func TestReceiptRefsBeyondTheRenderedNotes(t *testing.T) {
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"title":{"enabled":false}`), `"context": 8000`, `"context": 64000`))
	e, root := gitEngine(t)
	id := newTestSession(t, e, "keep the notes").ID
	var before, after protocol.ProviderRequest
	bindRef(e, "a", &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n <= 6 {
			text := strings.Repeat(fmt.Sprint(n), 500)
			return toolCalls(tc(fmt.Sprint("c", n), "note_write", `{"text":"`+text+`"}`)), nil
		}
		before = req
		req.OnDelta(protocol.StreamDelta{Thought: "display-only-summary"})
		r := finalResponse("notes saved")
		r.Echo = protocol.NewEcho("private", []byte("private-signature"), 1)
		return r, nil
	}})
	if res := run(t, e, id, AgentOptions{Interactive: true, MaxSteps: 8}); res.Status != "completed" {
		t.Fatalf("run: %s", res.Status)
	}
	env := answeredPrefix(t, e, id)
	state, err := e.loadTaskState(t.Context(), id)
	if err != nil || len(state.Notes) != 6 || *env.FirstSeq != 0 || *env.LastSeq != 12 || env.Prefix.Shape.DisableCache || env.Prefix.Shape.CacheTTL != "" {
		t.Fatalf("expected six receipts with automatic caching, got %+v, %v", env, err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = openEngineAt(t, root)
	bindRef(e, "a", &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		after = req
		return finalResponse("continued"), nil
	}})
	if res := run(t, e, id, AgentOptions{Interactive: true, Input: "continue"}); res.Status != "completed" {
		t.Fatalf("reopened: %s", res.Status)
	}
	next := answeredPrefix(t, e, id)
	assertWarmTurn(t, env, next, before, after)
	for _, sent := range []*session.RequestEnvelope{env, next} {
		if sent.ProjectionVersion != 4 {
			t.Errorf("receipt projection v%d, want extended receipts", sent.ProjectionVersion)
		}
		for _, n := range state.Notes {
			ref := "ts:note:" + n.ID
			if i := slices.Index(sent.Refs, ref); i < 0 || slices.Contains(sent.Refs[i+1:], ref) {
				t.Errorf("want one %s in %v", ref, sent.Refs)
			}
		}
	}
	if _, delta := effectiveState(t, after.Messages); delta {
		t.Fatal("a warm turn restated notes already supplied by receipts")
	}
	thoughts, err := e.store.DisplayThoughts(t.Context(), id, 0, *next.LastSeq)
	if err != nil || len(thoughts) != 1 || thoughts[*env.AnsweredSeq] != "display-only-summary" {
		t.Fatalf("accepted display history: rows=%d err=%v", len(thoughts), err)
	}
	data, err := json.Marshal(after.Messages)
	if err != nil || !strings.Contains(string(data), "notes saved") || strings.Contains(string(data), "display-only-summary") || strings.Contains(string(data), "private-signature") {
		t.Fatal("reopening did not replay just the visible answer")
	}
}

// Keep the catalog alias and wire model constant. A path change or cache disablement retires
// only previously admitted updates. A simultaneous edit belongs in the head, not a new row.
func TestTaskStateReanchorsOnWireRouteOrCacheOff(t *testing.T) {
	type request struct {
		resumeWireFrame
		path   string
		cached bool
	}
	var mu sync.Mutex
	var last request
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		frame, err := decodeResumeFrame(raw)
		if err != nil {
			t.Error(err)
		}
		mu.Lock()
		last = request{frame, r.URL.Path, strings.Contains(string(raw), `"cache_control"`)}
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`)
	}))
	defer srv.Close()
	const goal = "inspect route"
	e := openTestEngine(t)
	e.providerFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
		return anthropic.FromModel(m, anthropic.Options{DisableStreaming: true})
	}
	type turn struct{ path, cache, brief string }
	first := turn{"first", "5m", ""}
	warm := turn{"first", "5m", "first revision"}
	switchRoute := turn{"second", "5m", "edit on route change"}
	cacheOff := turn{"first", "off", "edit on cache disablement"}
	for name, turns := range map[string][]turn{
		"historical updates":     {first, warm, {"second", "5m", ""}, {"second", "5m", "second revision"}, {"second", "off", ""}},
		"route and edit":         {first, switchRoute},
		"cache off and edit":     {first, cacheOff},
		"route with history":     {first, warm, switchRoute},
		"cache off with history": {first, warm, cacheOff},
	} {
		t.Run(name, func(t *testing.T) {
			id := newTestSession(t, e, goal).ID
			want := []protocol.Message{{Role: "user", Content: goal}}
			var previous request
			retireBefore := 0
			mu.Lock()
			start := calls
			mu.Unlock()
			for i, turn := range turns {
				url := srv.URL + "/" + turn.path
				useGlobalConfig(t, fmt.Sprintf(`{"model":"test/a","title":{"enabled":false},"agents":{"agent":{"instructions":"Report observations only."}},
					"providers":{"test":{"package":"anthropic-messages","settings":{"baseURL":%q,"promptCache":%q},"models":{"a":{"limit":{"context":64000,"output":1000}}}}}}`, url, turn.cache))
				if turn.brief != "" {
					if _, err := e.EditTaskState(t.Context(), id, TaskStateEdit{Brief: &turn.brief}); err != nil {
						t.Fatal(err)
					}
				}
				prompt := fmt.Sprint("turn ", i+1)
				if res := run(t, e, id, AgentOptions{Input: prompt}); res.Status != "completed" {
					t.Fatalf("turn %d: %s", i+1, res.Status)
				}
				mu.Lock()
				got, n := last, calls-start
				mu.Unlock()
				env := answeredPrefix(t, e, id)
				if n != i+1 || !strings.HasPrefix(got.path, "/"+turn.path+"/") || got.cached != (turn.cache != "off") ||
					env.Prefix.Shape.State != config.Digest([]byte(got.text)) || env.Prefix.Shape.DisableCache != (turn.cache == "off") {
					t.Fatalf("turn %d: %d HTTP calls, path %s, cache %t, evidence %+v", i+1, n, got.path, got.cached, env.Prefix)
				}
				ts, err := e.loadTaskState(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				current := taskstate.Render(goal, ts, nil)
				want = append(want, protocol.Message{Role: "user", Content: prompt})
				if i > 0 && turn.path == turns[i-1].path && turn.cache != "off" {
					if !slices.Equal(previous.System, got.System) || !slices.Equal(previous.Tools, got.Tools) || !slices.Equal(previous.state, got.state) ||
						len(got.blocks) <= len(previous.blocks) || !slices.Equal(previous.blocks, got.blocks[:len(previous.blocks)]) ||
						!slices.Equal(env.Prefix.Reasons, []string{session.PrefixReasonSameObserved}) {
						t.Fatalf("turn %d changed the warm HTTP prefix: %+v", i+1, env.Prefix)
					}
					update := got.blocks[len(got.blocks)-1].Text
					if !strings.HasPrefix(update, fmt.Sprintf("[runtime] Task State update for run epoch %d.", i+1)) || !strings.Contains(update, turn.brief) {
						t.Fatalf("turn %d omitted its host edit: %q", i+1, update)
					}
					want = append(want, session.ContextDelta(previous.text, current, int64(i+1)))
				} else if i > 0 {
					cause := session.PrefixReasonRoute
					if turn.cache == "off" {
						cause = session.PrefixReasonCachePolicy
					}
					if got.text != current || !strings.Contains(got.text, turn.brief) || !slices.Contains(env.Prefix.Reasons, cause) || !slices.Contains(env.Prefix.Reasons, session.PrefixReasonState) {
						t.Fatalf("turn %d did not promote current state: %+v", i+1, env.Prefix)
					}
					retireBefore = len(want) - 1
				}
				// Every transcript row before the answer has one text block in this fixture.
				// Only the wire retires older deltas; the stored rows stay intact.
				if len(got.blocks) != len(want) {
					t.Fatalf("turn %d: %d wire blocks, want %d: %+v", i+1, len(got.blocks), len(want), got.blocks)
				}
				for seq, m := range want {
					text := m.Content
					if seq < retireBefore && session.IsContextDelta(m) {
						text = session.RetiredContextDelta
					}
					if b := got.blocks[seq]; b.Type != "text" || b.Text != text {
						t.Fatalf("turn %d: wire block %d = %+v, want %q", i+1, seq, b, text)
					}
				}
				answer := int64(len(want))
				if env.FirstSeq == nil || *env.FirstSeq != 0 || env.LastSeq == nil || *env.LastSeq != answer-1 ||
					env.AnsweredSeq == nil || *env.AnsweredSeq != answer || env.PrevUserSeq != nil {
					t.Fatalf("turn %d: want main window [0,%d], answer %d and nil prev_user_seq: %+v", i+1, answer-1, answer, env)
				}
				want = append(want, protocol.Message{Role: "assistant", Content: "done"})
				rows, err := e.store.RecentMessages(t.Context(), id, len(want)+1)
				if err != nil || len(rows) != len(want) {
					t.Fatalf("turn %d: %d stored rows, want %d: %v", i+1, len(rows), len(want), err)
				}
				for seq, row := range rows {
					var m protocol.Message
					decodeJSON(t, row.JSON, &m)
					w := want[seq]
					if row.Seq != int64(seq) || row.Role != w.Role || m.Role != w.Role || m.Origin != w.Origin || m.Content != w.Content {
						t.Fatalf("turn %d: row %d (%s) = %+v, want seq %d: %+v", i+1, row.Seq, row.Role, m, seq, w)
					}
				}
				previous = got
			}
		})
	}
}

// A withheld note reaches no other agent through the thread's Task State update rows.
func TestStateUpdateRowsAreGoverned(t *testing.T) {
	const secret = "WITHHELDZEPHYR773"
	note := tc("n1", "note_write", `{"text":"`+secret+`","cites":["gone.go"]}`)
	unit := tc("u", "work_unit_create", `{"id":"u1","goal":"do it"}`)
	done := tc("d", "work_unit_update", `{"id":"u1","status":"completed","summary":"ok"}`)
	for name, script := range map[string]struct {
		interactive bool
		calls       []protocol.ToolCall
	}{
		"note": {false, []protocol.ToolCall{note}}, "interactive note": {true, []protocol.ToolCall{note}},
		"note unit": {false, []protocol.ToolCall{note, unit, done}}, "interactive unit note": {true, []protocol.ToolCall{unit, note, done}},
	} {
		t.Run(name, func(t *testing.T) {
			useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"title":{"enabled":false}`), `"context": 8000`, `"context": 64000`))
			engine, root := gitEngine(t)
			ctx := context.Background()
			if err := os.WriteFile(filepath.Join(root, "gone.go"), []byte("package gone\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			var rs []protocol.ProviderResponse
			for _, c := range script.calls {
				rs = append(rs, toolCalls(c))
			}
			rs = append(rs, protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"})
			p := &threadProvider{responses: rs}
			bindRef(engine, "a", p)
			src := newTestSession(t, engine, "governed state update")
			if res := run(t, engine, src.ID, AgentOptions{MaxSteps: 8, Interactive: script.interactive}); res.Status != "completed" {
				t.Fatalf("src run: %+v", res)
			}
			prev := answeredPrefix(t, engine, src.ID)
			before := p.requests[len(p.requests)-1]
			brief := "recheck the cited source"
			if _, err := engine.EditTaskState(ctx, src.ID, TaskStateEdit{Brief: &brief}); err != nil {
				t.Fatal(err)
			}
			if res := run(t, engine, src.ID, AgentOptions{Input: "continue", Interactive: script.interactive}); res.Status != "completed" {
				t.Fatalf("warm turn: %+v", res)
			}
			after := p.requests[len(p.requests)-1]
			assertWarmTurn(t, prev, answeredPrefix(t, engine, src.ID), before, after)
			state, err := engine.loadTaskState(ctx, src.ID)
			got, updated := effectiveState(t, after.Messages)
			if err != nil || !updated || got != taskstate.Render("governed state update", state, nil) || !strings.Contains(got, secret) || !strings.Contains(got, brief) {
				t.Fatalf("warm state differs from the edited thread: %v", err)
			}
			if len(script.calls) > 1 && (!strings.Contains(got, "1 completed") || !slices.ContainsFunc(before.Messages, session.IsContextDelta)) {
				t.Fatal("the first Run did not carry work-unit updates across the boundary")
			}
			if !slices.ContainsFunc(after.Messages[len(before.Messages):], func(m protocol.Message) bool {
				return session.IsContextDelta(m) && strings.HasPrefix(m.Content, "[runtime] Task State update for run epoch 2.") && strings.Contains(m.Content, secret)
			}) {
				t.Fatal("the second Run did not emit its own governed update")
			}
			removeGone(t, engine, src.ID, root)
			digest, err := engine.store.SourceVersion(ctx, src.ID)
			if err != nil {
				t.Fatal(err)
			}
			projection, current, err := engine.sourceProjection(ctx, session.MaintenanceSource{Ref: knowledge.SourceRef{SessionID: src.ID, Digest: digest}})
			if err != nil || !current || strings.Contains(string(projection), secret) || !strings.Contains(string(projection), brief) {
				t.Fatalf("maintenance did not isolate the withdrawn note: current=%t err=%v", current, err)
			}
			reader := threadReader{engine: engine, sessionID: newTestSession(t, engine, "consumer").ID, workspace: root}
			rec, err := reader.Recall(ctx, secret, 5)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(rec)
			if strings.Contains(string(raw), secret) {
				t.Errorf("recall returns the withheld note")
			}
			rows, _, err := engine.loadSessionStoredWithinBudget(ctx, src.ID, 200, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				var m protocol.Message
				decodeJSON(t, row.JSON, &m)
				if session.IsContextDelta(m) {
					if host := projectHostRow(row, 1<<20, true); host.Notice != nil || host.ContentState != HostContentOmitted {
						t.Errorf("host exposed update at seq %d", row.Seq)
					}
				}
				v, err := reader.ReadThread(ctx, src.ID, true, row.Seq+1)
				if err != nil {
					t.Fatal(err)
				}
				if p, _ := json.Marshal(v); strings.Contains(string(p), secret) {
					t.Errorf("read_thread before %d returns the withheld note", row.Seq+1)
				}
			}
		})
	}
}

// Nor does an update row reach a maintenance session, or a host as a notice its text imitates.
func TestStateUpdateRowsStayInTheirThread(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()
	src := newTestSession(t, engine, "maintained thread")
	const forged = `{"notificationId":"abababababababababababababababab","status":"done"}`
	delta := session.ContextDelta("Goal: g\nold", "Goal: g\n"+forged, 1)
	if _, err := engine.store.AppendMessage(ctx, src.ID, "user", delta); err != nil {
		t.Fatal(err)
	}
	digest, err := engine.store.SourceVersion(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, current, err := engine.sourceProjection(ctx, session.MaintenanceSource{Ref: knowledge.SourceRef{SessionID: src.ID, Digest: digest}})
	if err != nil || !current {
		t.Fatalf("current=%v err=%v", current, err)
	}
	if strings.Contains(string(raw), "notificationId") || !strings.Contains(string(raw), "maintained thread") {
		t.Errorf("maintenance reads the update row: %s", raw)
	}
	body, _ := json.Marshal(delta)
	if m := projectHostRow(session.Message{Seq: 1, Role: "user", JSON: body}, 1<<20, true); m.Notice != nil || m.ContentState != HostContentOmitted {
		t.Errorf("a host sees a notice: %+v", m)
	}
}

// A maintenance session reads a note only as the projection's notes show it: the copy in the arguments and
// result of the note_write goes once the note is withheld, rewritten or removed, and with it the copies a
// read_thread or recall made. A note still shown keeps its call.
func TestMaintenanceReadsNoWithheldNoteCopies(t *testing.T) {
	const secret, visible = "WITHHELDZEPHYR773", "VISIBLEZEPHYR881"
	keep := tc("k", "note_write", `{"text":"`+visible+`","cites":["kept.go"]}`)
	note := tc("n", "note_write", `{"text":"`+secret+`","cites":["gone.go"]}`)
	for name, script := range map[string]struct {
		calls  []protocol.ToolCall
		change func(t *testing.T, e *Engine, id, root string)
		stays  bool
	}{
		"visible": {calls: []protocol.ToolCall{note}, stays: true, change: func(*testing.T, *Engine, string, string) {}},
		"source changed": {calls: []protocol.ToolCall{note}, stays: true, change: func(t *testing.T, _ *Engine, _, root string) {
			writeFile(t, filepath.Join(root, "gone.go"), "package changed\n")
		}},
		"source missing":                  {calls: []protocol.ToolCall{note}, change: removeGone},
		"source missing, read back":       {calls: []protocol.ToolCall{note, tc("r", "read_thread", `{"id":"SELF","transcript":true}`)}, change: removeGone},
		"source missing, refused rewrite": {calls: []protocol.ToolCall{note, tc("w", "note_write", `{"id":"n9","text":"`+secret+`"}`)}, change: removeGone},
		"rewritten":                       {calls: []protocol.ToolCall{note, tc("w", "note_write", `{"id":"n2","text":"other"}`)}, change: func(*testing.T, *Engine, string, string) {}},
		"removed":                         {calls: []protocol.ToolCall{note, tc("w", "note_remove", `{"id":"n2"}`)}, change: func(*testing.T, *Engine, string, string) {}},
		"rewritten by the user": {calls: []protocol.ToolCall{note}, change: func(t *testing.T, e *Engine, id, _ string) {
			if _, err := e.EditTaskState(context.Background(), id, TaskStateEdit{Note: &taskstate.NoteEdit{ID: "n2", Text: "the user's"}}); err != nil {
				t.Fatal(err)
			}
			if res := run(t, e, id, AgentOptions{}); res.Status != "completed" { // applies the queued edit
				t.Fatalf("second run: %+v", res)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			useGlobalConfig(t, modelConfig(""))
			engine, root := gitEngine(t)
			ctx := context.Background()
			for _, f := range []string{"gone.go", "kept.go"} {
				writeFile(t, filepath.Join(root, f), "package gone\n")
			}
			src := newTestSession(t, engine, "maintained notes")
			rs := []protocol.ProviderResponse{toolCalls(keep)}
			for _, c := range script.calls {
				c.Arguments = json.RawMessage(strings.ReplaceAll(string(c.Arguments), "SELF", src.ID))
				rs = append(rs, toolCalls(c))
			}
			bindRef(engine, "a", &threadProvider{responses: rs})
			if res := run(t, engine, src.ID, AgentOptions{MaxSteps: 8}); res.Status != "completed" {
				t.Fatalf("src run: %+v", res)
			}
			script.change(t, engine, src.ID, root)
			digest, err := engine.store.SourceVersion(ctx, src.ID)
			if err != nil {
				t.Fatal(err)
			}
			raw, current, err := engine.sourceProjection(ctx, session.MaintenanceSource{Ref: knowledge.SourceRef{SessionID: src.ID, Digest: digest}})
			if err != nil || !current {
				t.Fatalf("current=%v err=%v", current, err)
			}
			input, err := maintenanceInput([]batchSource{{projection: raw}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// The note itself, its arguments and its result.
			if n := strings.Count(input, visible); n != 3 {
				t.Errorf("the visible note appears %d times, want 3: %s", n, input)
			}
			want := 0
			if script.stays {
				want = 3
			}
			if n := strings.Count(input, secret); n != want {
				t.Errorf("the note appears %d times, want %d: %s", n, want, input)
			}
		})
	}
}

// What a maintenance session sees of a note_write that made a visible note comes from that note alone. The
// stored row may hold more: a field given twice, a cite before it was cleaned, hook feedback, or calls
// that share its id. The time report a run with a deadline adds takes nothing away.
func TestMaintenanceRendersNoteWritesFromTheNote(t *testing.T) {
	const secret, visible = "WITHHELDZEPHYR773", "VISIBLEZEPHYR881"
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	ctx := context.Background()
	writeFile(t, filepath.Join(root, "kept.go"), "package kept\n")
	src := newTestSession(t, engine, "maintained notes")
	args := `{"text":"` + visible + `","cites":["kept.go"]}`
	bindRef(engine, "a", &threadProvider{responses: []protocol.ProviderResponse{toolCalls(tc("k", "note_write", args))}})
	deadline := time.Now().Add(time.Hour)
	if res := run(t, engine, src.ID, AgentOptions{MaxSteps: 4, Deadline: &deadline}); res.Status != "completed" {
		t.Fatalf("src run: %+v", res)
	}
	project := func() string {
		t.Helper()
		digest, err := engine.store.SourceVersion(ctx, src.ID)
		if err != nil {
			t.Fatal(err)
		}
		raw, current, err := engine.sourceProjection(ctx, session.MaintenanceSource{Ref: knowledge.SourceRef{SessionID: src.ID, Digest: digest}})
		if err != nil || !current {
			t.Fatalf("current=%v err=%v", current, err)
		}
		return string(raw)
	}
	state, err := engine.loadTaskState(ctx, src.ID)
	if err != nil || len(state.Notes) != 1 {
		t.Fatalf("notes=%v err=%v", state.Notes, err)
	}
	receipt, _ := json.Marshal(map[string]any{"note": state.Notes[0], "notes": 1, "max": 32})
	good := string(receipt)
	if raw := project(); strings.Count(raw, visible) != 3 {
		t.Fatalf("a run with a deadline lost its visible note_write: %s", raw)
	}
	want := 3
	for _, c := range []struct {
		name  string
		calls []protocol.ToolCall
		rows  []protocol.Message
		shown int // how often the group shows the note
	}{
		{"repeated argument", []protocol.ToolCall{tc("d", "note_write", `{"text":"`+secret+`","text":"`+visible+`","cites":["kept.go"]}`)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: good}}, 2},
		{"unclean cite", []protocol.ToolCall{tc("d", "note_write", `{"text":"`+visible+`","cites":["`+secret+`/../kept.go"]}`)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: good}}, 2},
		{"repeated result field", []protocol.ToolCall{tc("d", "note_write", args)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: `{"note":{"text":"` + secret + `"},` + good[1:]}}, 2},
		{"hook feedback", []protocol.ToolCall{tc("d", "note_write", args)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: good + "\n\n[hook] " + secret}}, 2},
		{"no ids", []protocol.ToolCall{tc("", "recall", `{"query":"`+secret+`"}`), tc("", "note_write", args)}, []protocol.Message{{Name: "note_write", Content: good}}, 0},
		{"shared id", []protocol.ToolCall{tc("d", "recall", `{"query":"`+secret+`"}`), tc("d", "note_write", args)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: good}}, 0},
		{"two note_writes, one id", []protocol.ToolCall{tc("d", "note_write", `{"text":"`+secret+`"}`), tc("d", "note_write", args)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: good}}, 0},
		{"two results", []protocol.ToolCall{tc("d", "note_write", args)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: good}, {ToolCallID: "d", Name: "note_write", Content: secret}}, 0},
		{"another name", []protocol.ToolCall{tc("d", " Note_Write", `{"text":"`+secret+`"}`)}, []protocol.Message{{ToolCallID: "d", Name: "note_write", Content: good}}, 0},
	} {
		if _, err := engine.store.AppendMessage(ctx, src.ID, "assistant", protocol.Message{Role: "assistant", ToolCalls: c.calls}); err != nil {
			t.Fatal(err)
		}
		for _, m := range c.rows {
			m.Role = "tool"
			if _, err := engine.store.AppendMessage(ctx, src.ID, "tool", m); err != nil {
				t.Fatal(err)
			}
		}
		want += c.shown
		raw := project()
		if strings.Contains(raw, secret) {
			t.Errorf("%s: the projection holds text that is not in the note: %s", c.name, raw)
		}
		if n := strings.Count(raw, visible); n != want {
			t.Errorf("%s: the note appears %d times, want %d", c.name, n, want)
			want = n
		}
	}
}

func removeGone(t *testing.T, _ *Engine, _, root string) {
	if err := os.Remove(filepath.Join(root, "gone.go")); err != nil {
		t.Fatal(err)
	}
}

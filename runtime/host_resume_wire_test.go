package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/anthropic"
)

type resumeWireBlock struct {
	Type, Text, Content, ID, Name string
	ToolID                        string `json:"tool_use_id"`
}
type resumeWireFrame struct {
	System, Tools json.RawMessage
	state         json.RawMessage
	text          string
	blocks        []resumeWireBlock
	names         []string
	prefixSystem  string
}

func decodeResumeFrame(raw []byte) (resumeWireFrame, error) {
	var body struct {
		System, Tools json.RawMessage
		Messages      []struct {
			Role    string
			Content []json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return resumeWireFrame{}, err
	}
	f := resumeWireFrame{System: body.System, Tools: body.Tools}
	var system []struct{ Text string }
	if err := json.Unmarshal(body.System, &system); err != nil {
		return f, err
	}
	var parts strings.Builder
	for _, s := range system {
		parts.WriteString(config.Digest([]byte(s.Text)))
	}
	f.prefixSystem = config.Digest([]byte(parts.String()))
	var tools []struct{ Name string }
	if err := json.Unmarshal(body.Tools, &tools); err != nil {
		return f, err
	}
	for _, x := range tools {
		f.names = append(f.names, x.Name)
	}
	for i, m := range body.Messages {
		for j, b := range m.Content {
			var v resumeWireBlock
			if err := json.Unmarshal(b, &v); err != nil {
				return f, err
			}
			if i == 0 && j == 0 {
				if m.Role != "user" || v.Type != "text" || !strings.HasPrefix(v.Text, taskstate.BlockHeader) {
					return f, fmt.Errorf("no leading Task State block")
				}
				f.state, f.text = b, v.Text
			} else {
				f.blocks = append(f.blocks, v)
			}
		}
	}
	return f, nil
}
func (f resumeWireFrame) receipt(id string) int {
	return slices.IndexFunc(f.blocks, func(b resumeWireBlock) bool { return b.Type == "tool_result" && b.ToolID == id })
}

// R16, V15, V16 share the same real execution child. No task tool is injected:
// the HTTP responder refuses a call unless the request actually offered it.
func TestHostResumeWireRoleNotesAndThreeSteps(t *testing.T) {
	const role = "Report only observations made in this fixture."
	const goal = "Inspect the fixture without editing files."
	const before = "First inventory was recorded."
	const after = "Restored inventory was recorded."
	catalog := strings.Replace(delegationAgents, `"Fixes one failing test."`, `"Fixes one failing test.","instructions":"`+role+`"`, 1)
	initial := catalogWithAgents(catalog)
	useGlobalConfig(t, initial)
	var mu sync.Mutex
	var frames []resumeWireFrame
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "body", 400)
			return
		}
		f, err := decodeResumeFrame(raw)
		if err != nil {
			t.Error(err)
			http.Error(w, "decode", 400)
			return
		}
		mu.Lock()
		frames = append(frames, f)
		n := len(frames)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		name, args, id := "list_dir", `{"path":"."}`, fmt.Sprintf("inventory-%d", n)
		switch n {
		case 1:
			name, args, id = "note_write", `{"text":"`+before+`"}`, "before-note"
		case 4:
			// The native worker owns an actual work unit. Settle it before the step cap,
			// so a final answer after Resume can pass the normal completion gate.
			name, args, id = "work_unit_update", `{"id":"task","status":"completed","summary":"Inspected the fixture."}`, "completed-unit"
		case 7:
			name, args, id = "note_write", `{"text":"`+after+`"}`, "after-note"
		case 8:
			fmt.Fprint(w, `{"content":[{"type":"text","text":"Inventory recorded."}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":3}}`)
			return
		case 2, 3, 5, 6:
		default:
			t.Errorf("unexpected request %d", n)
			http.Error(w, "unexpected", 400)
			return
		}
		if !slices.Contains(f.names, name) {
			t.Errorf("not granted %s (request %d, tools %v)", name, n, f.names)
			http.Error(w, "not granted", 400)
			return
		}
		fmt.Fprintf(w, `{"content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":3}}`, id, name, args)
	}))
	defer srv.Close()
	client, err := anthropic.New(anthropic.Config{Model: "fixture", BaseURL: srv.URL, PromptCache: "1h", DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer func() { s.Close(); _ = e.Close() }()
	parent := newParentSession(t, e, &recordingProvider{})
	bindRef(e, "b62", client)
	started, err := s.startExecutionTask(ctx, parent, goal, "", "fixer", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	child := started.SessionID
	waitInactive(t, s, child)
	prior, err := e.store.Get(ctx, child)
	if err != nil || prior.Status != "interrupted" || prior.RunEpoch != 1 {
		t.Fatalf("predecessor %s epoch %d: %v", prior.Status, prior.RunEpoch, err)
	}
	launch, err := e.store.ChildLaunch(ctx, child)
	if err != nil || launch == nil || launch.Agent != "fixer" || !slices.Contains(launch.Tools, "note_write") {
		t.Fatalf("missing original child/notes contract: %+v %v", launch, err)
	}
	original, err := e.loadTaskState(ctx, child)
	if err != nil || len(original.Notes) != 1 || original.Notes[0].Text != before {
		t.Fatalf("first durable note: %+v %v", original.Notes, err)
	}
	// Preserve the role, route and Note grant. Withdrawing workspace write triggers
	// the production recovery notice; no test inserts a message or edits the contract.
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, strings.Replace(initial, `"policy": "workspace"`, `"policy": "read-only"`, 1))
	e, s = openTaskEngine(t, root)
	bindRef(e, "b62", client)
	resumed, err := s.RecoverNativeChild(ctx, ChildRecoveryCommand{Action: ChildResume, CommandID: "wire-resume", ParentID: parent, ChildID: child, RunID: prior.CurrentRunID, Epoch: prior.RunEpoch})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, child)
	now, err := e.store.Get(ctx, child)
	if err != nil || now.Status != "completed" || resumed.SessionID != child || resumed.Epoch != 2 || resumed.RunID == prior.CurrentRunID || now.CurrentRunID != resumed.RunID {
		t.Fatalf("resumed %+v status=%s error=%s: %v", resumed, now.Status, now.Error, err)
	}
	mu.Lock()
	defer mu.Unlock()
	envs := make([]session.RequestEnvelope, 0, 8)
	for _, r := range envelopeRows(t, e, child) {
		if r.Purpose != session.PurposeMain {
			continue
		}
		v, err := e.store.Request(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		envs = append(envs, v)
	}
	if len(frames) != 8 || len(envs) != 8 {
		t.Fatalf("want four steps per run; HTTP=%d envelopes=%d", len(frames), len(envs))
	}
	for i, f := range frames {
		v := envs[i]
		rid := prior.CurrentRunID
		if i >= 4 {
			rid = resumed.RunID
		}
		if v.RunID != rid || v.State != session.RequestAnswered || v.Attempt != 0 || v.FirstSeq == nil || v.LastSeq == nil || v.Prefix == nil || v.Prefix.Shape.System != f.prefixSystem || v.Prefix.Shape.State != config.Digest([]byte(f.text)) || (i > 0 && v.Step != envs[i-1].Step+1) {
			t.Fatalf("HTTP request %d does not match envelope: %+v", i+1, v)
		}
		t.Logf("request=%s run=%s step=%d attempt=%d window=%d..%d receipt=%t systemWire=%s stateWire=%s toolsWire=%s tailBlocks=%d", v.RequestID, v.RunID, v.Step, v.Attempt, *v.FirstSeq, *v.LastSeq, v.Prefix.Shape.ReceiptNotes, config.Digest(f.System), config.Digest(f.state), config.Digest(f.Tools), len(f.blocks))
	}
	t.Run("R16_role", func(t *testing.T) {
		roleBytes, _ := json.Marshal([2]string{workerPrompt + "\n" + policyAuthority(config.PolicyWorkspace), role})
		if launch.RoleDigest != config.Digest(roleBytes) || !bytes.Contains(frames[0].System, []byte(role)) || !bytes.Equal(frames[0].System, frames[4].System) {
			t.Fatalf("role contract %s; first/resume System bytes identical=%t", launch.RoleDigest, bytes.Equal(frames[0].System, frames[4].System))
		}
		if !slices.Contains(frames[0].names, "write_file") || slices.Contains(frames[4].names, "write_file") {
			t.Fatal("expected real policy narrowing, not a different role")
		}
	})
	t.Run("V16_three_resumed_steps", func(t *testing.T) {
		base := frames[4]
		for i := 5; i <= 6; i++ {
			f := frames[i]
			id := fmt.Sprintf("inventory-%d", i)
			if !bytes.Equal(base.System, f.System) || !bytes.Equal(base.state, f.state) || !bytes.Equal(base.Tools, f.Tools) || f.receipt(id) < 0 || frames[i-1].receipt(id) >= 0 || *envs[i].LastSeq <= *envs[i-1].LastSeq {
				t.Fatalf("step %d: same System=%t State=%t ordered tools=%t; new tool receipt %q at %d; windows %d -> %d", envs[i].Step, bytes.Equal(base.System, f.System), bytes.Equal(base.state, f.state), bytes.Equal(base.Tools, f.Tools), id, f.receipt(id), *envs[i-1].LastSeq, *envs[i].LastSeq)
			}
		}
	})
	t.Run("V15_durable_notice_between_note_receipts", func(t *testing.T) {
		last := frames[7]
		var notice string
		var pos [3]int64
		counts := [3]int{}
		if err := e.store.EachMessageFrom(ctx, child, 0, func(r session.Message) error {
			var m protocol.Message
			if err := json.Unmarshal(r.JSON, &m); err != nil {
				return err
			}
			k := -1
			switch {
			case m.Role == "tool" && m.Name == "note_write" && m.ToolCallID == "before-note":
				k = 0
			case m.Origin == protocol.OriginRuntimeNotice && strings.HasPrefix(m.Content, "[runtime] Recovery evidence:") && strings.Contains(m.Content, `"write_file"`):
				k = 1
				notice = m.Content
			case m.Role == "tool" && m.Name == "note_write" && m.ToolCallID == "after-note":
				k = 2
			}
			if k >= 0 {
				counts[k]++
				pos[k] = r.Seq
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if counts != [3]int{1, 1, 1} || !(pos[0] < pos[1] && pos[1] < pos[2]) {
			t.Fatalf("durable positions %v counts %v", pos, counts)
		}
		at := slices.IndexFunc(last.blocks, func(b resumeWireBlock) bool { return b.Type == "text" && b.Text == notice })
		a, b := last.receipt("before-note"), last.receipt("after-note")
		if a < 0 || at <= a || b <= at || !strings.Contains(last.blocks[a].Content, before) || !strings.Contains(last.blocks[b].Content, after) {
			t.Fatalf("received HTTP order [%d %d %d]", a, at, b)
		}
		ts, err := e.loadTaskState(ctx, child)
		if err != nil || len(ts.Notes) != 2 || ts.Notes[0].Text != before || ts.Notes[1].Text != after {
			t.Fatalf("durable notes %+v: %v", ts.Notes, err)
		}
		if !envs[1].Prefix.Shape.ReceiptNotes || !strings.Contains(frames[1].text, fableReceiptHint) {
			t.Fatal("receipt mode was not active before recovery")
		}
		for _, i := range []int{4, 7} {
			v := envs[i]
			if v.Prefix.Shape.ReceiptNotes || v.ProjectionVersion != 2 || !slices.Contains(v.Refs, "origin:runtime_notice") || *v.FirstSeq > pos[1] || *v.LastSeq < pos[1] {
				t.Fatalf("recovery notice not bound to canonical envelope %s: %+v", v.RequestID, v)
			}
		}
		if canonical := taskstate.Render(now.Goal, ts, nil); last.text != canonical {
			t.Fatalf("last sent Task State differs from durable canonical state\nsent: %s\nwant: %s", last.text, canonical)
		}
		if !slices.Contains(envs[7].Refs, "ts:note:"+ts.Notes[0].ID) || !slices.Contains(envs[7].Refs, "ts:note:"+ts.Notes[1].ID) {
			t.Fatal("missing canonical note refs")
		}
		t.Logf("durable seq=%v wire block indexes=[%d %d %d]; original receipt -> canonical; both note IDs retained", pos, a, at, b)
	})
}

package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/provider/anthropic"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestContextEpochRealHTTPNoticeACKReopenReset(t *testing.T) {
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"failover":["test/b"]`), `"context": 8000`, `"context": 64000`))
	e, root := gitEngine(t)
	peer := openEngineAt(t, root)
	h := newTestSession(t, e, "Check the file")
	child := newTestSession(t, peer, "private child goal")
	ctx := context.Background()
	if err := peer.store.AddRelation(ctx, session.Relation{ParentSessionID: h.ID, ChildSessionID: child.ID, Kind: RelationSubagent}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wires [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		mu.Lock()
		wires = append(wires, raw)
		n := len(wires)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			brief := "Use the revised acceptance criterion"
			if _, err := peer.EditTaskState(ctx, h.ID, TaskStateEdit{Brief: &brief}); err != nil {
				t.Error(err)
			}
			status, final := "completed", "child final delivered only on pull"
			if err := peer.store.Update(ctx, child.ID, session.Patch{Status: &status, Final: &final}); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"content":[{"type":"tool_use","id":"read","name":"list_dir","input":{"path":"."}}],"stop_reason":"tool_use","usage":{"input_tokens":5,"output_tokens":2}}`)
			return
		}
		if n == 2 {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(529)
			fmt.Fprint(w, `{"type":"error","error":{"type":"overloaded_error","message":"offline failover fixture"}}`)
			return
		}
		if n == 3 {
			marks, err := peer.store.TaskNotifications(ctx, h.ID)
			if err != nil || len(marks) != 1 || marks[0].AckRequestID == "" || marks[0].Disposition != "" {
				t.Errorf("before model pulls the result: %+v %v", marks, err)
				return
			}
			fmt.Fprintf(w, `{"content":[{"type":"tool_use","id":"pull","name":"task_inspect","input":{"notification_id":%q}}],"stop_reason":"tool_use","usage":{"input_tokens":5,"output_tokens":2}}`, marks[0].NotificationID)
			return
		}
		fmt.Fprint(w, `{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`)
	}))
	defer srv.Close()
	client, err := anthropic.New(anthropic.Config{Model: "claude-loopback", BaseURL: srv.URL, PromptCache: "1h", DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	bindRef(e, "c", client)
	backup, err := anthropic.New(anthropic.Config{Model: "claude-loopback-backup", BaseURL: srv.URL, PromptCache: "1h", DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	bindRef(e, "b", backup)
	opts := AgentOptions{Interactive: true, MaxSteps: 3, ModelRef: "test/c"}
	if res, err := e.RunAgent(ctx, h.ID, opts); err != nil || res.Status != "completed" {
		t.Fatalf("run %+v %v", res, err)
	}
	type block struct {
		Type, Text string
		Cache      json.RawMessage `json:"cache_control"`
	}
	type body struct {
		System, Tools json.RawMessage
		Messages      []struct{ Content []json.RawMessage }
	}
	decode := func(i int) body {
		mu.Lock()
		defer mu.Unlock()
		if i >= len(wires) {
			t.Fatalf("missing HTTP request %d (%d)", i, len(wires))
		}
		var b body
		decodeJSON(t, wires[i], &b)
		return b
	}
	first, second := decode(0), decode(1)
	state := func(b body) json.RawMessage {
		for _, m := range b.Messages {
			for _, raw := range m.Content {
				var v block
				decodeJSON(t, raw, &v)
				if strings.HasPrefix(v.Text, taskstate.BlockHeader) {
					return raw
				}
			}
		}
		t.Fatal("missing window state")
		return nil
	}
	if !bytes.Equal(state(first), state(second)) || !bytes.Equal(first.System, second.System) || !bytes.Equal(first.Tools, second.Tools) {
		t.Fatalf("HTTP static prefix changed\n%s\n%s", state(first), state(second))
	}
	third := decode(2)
	if !bytes.Equal(state(second), state(third)) || !bytes.Equal(second.Tools, third.Tools) || !bytes.Equal(second.System, third.System) || !bytes.Contains(wires[2], []byte(`"model":"claude-loopback-backup"`)) {
		t.Fatal("failover changed stable state, tools or system, or did not use the backup")
	}
	decode(3)
	if !bytes.Contains(wires[3], []byte("child final delivered only on pull")) {
		t.Fatal("task_inspect was not offered or did not return the recorded child result")
	}
	for i := 0; i < 3; i++ {
		if markers := bytes.Count(wires[i], []byte(`"cache_control"`)); markers > 4 || markers < 3 {
			t.Fatalf("request %d markers: %d", i, markers)
		}
		b := decode(i)
		var tools, system []json.RawMessage
		decodeJSON(t, b.Tools, &tools)
		decodeJSON(t, b.System, &system)
		if !bytes.Contains(tools[len(tools)-1], []byte(`"ttl":"1h"`)) || !bytes.Contains(system[len(system)-1], []byte(`"ttl":"1h"`)) {
			t.Fatalf("request %d lost its static cache breakpoints", i)
		}
	}
	raws := string(wires[1])
	for _, needle := range []string{"Recorded terminal transition", "Task State update for run epoch", "revised acceptance criterion", `"ttl":"1h"`} {
		if !strings.Contains(raws, needle) {
			t.Fatalf("missing %s in second HTTP body", needle)
		}
	}
	if strings.Contains(string(state(second)), "revised acceptance") || strings.Contains(raws, "child final delivered only on pull") {
		t.Fatal("delta leaked into baseline or notification exposed unread child body")
	}
	marks, err := peer.store.TaskNotifications(ctx, h.ID)
	if err != nil || len(marks) != 1 || marks[0].AckRequestID == "" || marks[0].Disposition != "read" {
		t.Fatalf("marks %+v %v", marks, err)
	}
	env, err := peer.store.Request(ctx, marks[0].AckRequestID)
	if err != nil || !slices.Contains(env.Refs, "origin:runtime_notice") || !slices.Contains(env.Refs, "notice:id:"+marks[0].NotificationID) {
		t.Fatalf("envelope %+v %v", env, err)
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = openEngineAt(t, root)
	v, err := e.InspectTaskResult(ctx, h.ID, marks[0].NotificationID)
	if err != nil || v["final"] != "child final delivered only on pull" {
		t.Fatalf("reopened read %+v %v", v, err)
	}
	if _, err := e.ResetContext(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	bindRef(e, "c", client)
	bindRef(e, "b", backup)
	opts.Input = "after reset"
	if res, err := e.RunAgent(ctx, h.ID, opts); err != nil || res.Status != "completed" {
		t.Fatalf("after reset %+v %v", res, err)
	}
	b := decode(4)
	if !strings.Contains(string(state(b)), "revised acceptance criterion") || strings.Contains(string(wires[4]), marks[0].NotificationID) {
		t.Fatal("reset sent old notices or lost new baseline")
	}
}

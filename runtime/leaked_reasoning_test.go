package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/openai"
)

// leakServer answers the first request with a tool step whose text is content, then a final answer; as
// JSON, or as a stream cut at every size bytes.
func leakServer(t *testing.T, content, reasoning string, stream bool, size int, later *bytes.Buffer) *httptest.Server {
	n := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		finish, call := "stop", []any(nil)
		text, thought := "done", ""
		if n == 1 {
			finish, text, thought = "tool_calls", content, reasoning
			call = []any{map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": "list_dir", "arguments": `{"path":"."}`}}}
		} else {
			_, _ = io.Copy(later, r.Body)
		}
		reply := func(field string, msg map[string]any, finish any) []byte {
			raw, err := json.Marshal(map[string]any{"id": "r", "model": "m", "choices": []any{map[string]any{"index": 0, field: msg, "finish_reason": finish}}})
			if err != nil {
				t.Error(err)
			}
			return raw
		}
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			msg := map[string]any{"role": "assistant", "content": text, "tool_calls": call}
			if thought != "" {
				msg["reasoning_content"] = thought
			}
			_, _ = w.Write(reply("message", msg, finish))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if thought != "" {
			fmt.Fprintf(w, "data: %s\n\n", reply("delta", map[string]any{"reasoning_content": thought}, nil))
		}
		for len(text) > 0 {
			k := min(size, len(text))
			fmt.Fprintf(w, "data: %s\n\n", reply("delta", map[string]any{"content": text[:k]}, nil))
			text = text[k:]
		}
		if call != nil {
			fmt.Fprintf(w, "data: %s\n\n", reply("delta", map[string]any{"tool_calls": call}, nil))
		}
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", reply("delta", map[string]any{}, finish))
	}))
}

func TestInteractiveRawReasoningStaysLiveOnly(t *testing.T) {
	const private = "wire-only-reasoning"
	for _, echo := range []string{"none", "reasoning_content"} {
		t.Run(echo, func(t *testing.T) {
			var later bytes.Buffer
			server := leakServer(t, "checking", private, true, 5, &later)
			defer server.Close()
			client, err := openai.New(openai.Config{Endpoint: server.URL, Model: "m", ReasoningEcho: echo})
			if err != nil {
				t.Fatal(err)
			}
			e := openTestEngine(t)
			h := newTestSession(t, e, "list files")
			var streamed string
			result, err := e.runAgentWith(t.Context(), h.ID, client, AgentOptions{Interactive: true, MaxSteps: 3, OnDelta: func(d protocol.StreamDelta) {
				streamed += d.Thought
			}})
			if err != nil || result.Final != "done" || streamed != private || strings.Contains(later.String(), private) != (echo == "reasoning_content") {
				t.Fatalf("stream or same-turn echo lost: %s %v", result.Status, err)
			}
			if n := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND (reasoning_text<>'' OR instr(json,?)>0)`, h.ID, private); n != 0 {
				t.Fatalf("raw reasoning persisted in %d rows", n)
			}
		})
	}
}

// Reasoning a gateway leaks into a tool step's text reaches neither stored copy of the step, whatever the
// nesting of its tags; the text behind closed blocks does.
func TestLeakedReasoningIsNeverStored(t *testing.T) {
	const hidden, public = "HIDDENZEPHYR", "PUBLICZEPHYR"
	const o1, c1, o2, c2 = "<thinking>", "</thinking>", "<think>", "</think>"
	// All subtests run read-only list_dir against distinct session IDs and fresh
	// httptest servers, so sharing one Engine amortizes 120 identical openings
	// without relaxing any per-session persistence check.
	var currentClient protocol.Provider
	engine, err := Open(Options{
		Workspace: t.TempDir(),
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return currentClient, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	db, err := sql.Open("sqlite3", "file:"+engine.store.Path()+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for name, tc := range map[string]struct {
		content string
		public  bool
	}{
		"outer unclosed":       {o1 + "A" + o2 + "B" + c2 + hidden, false},
		"outer unclosed, swap": {o2 + "A" + o1 + "B" + c1 + hidden, false},
		"same name":            {o1 + "A" + o1 + "B" + c1 + hidden, false},
		"mismatched":           {o1 + "A" + c2 + hidden, false},
		"second block open":    {o1 + "A" + c1 + o1 + "B" + o2 + "C" + c2 + hidden, false},
		"surplus closing tag":  {o1 + "A" + c1 + hidden + c1 + "B", false},
		"leading BOM":          {"\ufeff" + o1 + hidden + c1 + public, true},
		"zero width space":     {" \u200b\n" + o2 + hidden + c2 + public, true},
		"mixed case":           {"<Thinking>" + hidden + "</THINKING>" + public, true},
		"mixed case nested":    {o2 + "A<THINKING>B" + c2 + hidden, false},
		"damaged short tag":    {o2 + "A" + "<think" + "\nB" + c2 + hidden, false},
		"damaged second block": {o1 + "A" + c1 + public + "<think" + "\n" + hidden, true},
		"damaged closing tag":  {o2 + "A" + "</think" + "\n" + hidden + c2 + "B", false},
		"adjacent":             {o1 + "A" + c1 + o2 + hidden + c2 + public, true},
		"nested, closed":       {o1 + "A" + o2 + hidden + c2 + hidden + c1 + public, true},
	} {
		for _, stream := range []bool{false, true} {
			for _, reasoning := range []string{"", "R" + hidden} {
				for _, echo := range []string{"", "reasoning_content"} {
					t.Run(fmt.Sprintf("%s/stream=%v/reasoning=%v/echo=%v", name, stream, reasoning != "", echo != ""), func(t *testing.T) {
						var later bytes.Buffer
						srv := leakServer(t, tc.content, reasoning, stream, 5, &later)
						defer srv.Close()
						h := newTestSession(t, engine, "list the files")
						client, err := openai.New(openai.Config{Endpoint: srv.URL, Model: "m", ReasoningEcho: echo, DisableStreaming: !stream})
						if err != nil {
							t.Fatal(err)
						}
						currentClient = client
						res, err := engine.RunAgent(context.Background(), h.ID, AgentOptions{Policy: "read-only", MaxSteps: 3})
						if err != nil || res.Status != "completed" {
							t.Fatalf("status=%s err=%v", res.Status, err)
						}
						for _, table := range []string{"session_messages", "agent_steps"} {
							var stored string
							if err := db.QueryRow(`SELECT group_concat(json, char(10)) FROM `+table+` WHERE session_id = ?`, h.ID).Scan(&stored); err != nil {
								t.Fatal(err)
							}
							if strings.Contains(stored, hidden) {
								t.Errorf("%s holds the reasoning", table)
							}
							if strings.Contains(stored, public) != tc.public || !strings.Contains(stored, "list_dir") {
								t.Errorf("%s lost the step: %s", table, stored)
							}
						}
						// The run returns it to the provider only as reasoning, and only when that asks for it.
						if sent := strings.Contains(later.String(), hidden); sent != (echo != "") {
							t.Errorf("the next request returns it: %v", sent)
						}
					})
				}
			}
		}
	}
}

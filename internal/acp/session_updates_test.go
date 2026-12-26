package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestSessionInfoTracksCommittedListAcrossResume(t *testing.T) {
	p := testPeer(t, func(protocol.ProviderRequest) protocol.ProviderResponse { return textAnswer("answer") })
	id := p.newSession(`[]`)
	type summary struct{ Title, UpdatedAt string }
	var previous time.Time
	for _, text := range []string{"Inspect a file\nsecond line", "continue"} {
		if !previous.IsZero() {
			p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/close","params":{"sessionId":%q}}`, id))
			p.read(`"id":2`)
			p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"session/resume","params":{"cwd":%q,"sessionId":%q,"mcpServers":[]}}`, p.cwd, id))
			p.read(`"id":3`)
			p.read("available_commands_update")
		}
		p.ask(id, fmt.Sprintf(`{"type":"text","text":%q}`, text))
		var info summary
		for {
			f := p.read(`"jsonrpc":"2.0"`)
			if f.Method == "" {
				if !bytes.Contains(f.Result, []byte(`"end_turn"`)) {
					t.Fatal("turn did not complete")
				}
				break
			}
			var msg struct {
				SessionID string
				Update    struct {
					summary
					SessionUpdate string
				}
			}
			if json.Unmarshal(f.Params, &msg) != nil || msg.SessionID != id {
				t.Fatal("misrouted session update")
			}
			if msg.Update.SessionUpdate == "session_info_update" {
				if info.Title != "" {
					t.Fatal("duplicate session summary")
				}
				info = msg.Update.summary
			}
		}
		p.send(`{"jsonrpc":"2.0","id":4,"method":"session/list"}`)
		var list struct{ Sessions []summary }
		at, err := time.Parse(time.RFC3339Nano, info.UpdatedAt)
		if json.Unmarshal(p.read(`"id":4`).Result, &list) != nil || len(list.Sessions) != 1 || info.Title != "Inspect a file" || list.Sessions[0] != info || err != nil || !at.After(previous) {
			t.Fatalf("session info %+v, list %+v, previous %v", info, list, previous)
		}
		previous = at
	}
	if got := commandTurn(p, id, "/fast"); strings.Contains(got, "session_info_update") {
		t.Fatal("local probe fabricated a timestamp")
	}
}

func TestSessionTitlesMaskBeforeClipping(t *testing.T) {
	for _, input := range []string{
		strings.Repeat("x", 147) + " sk-PRIVATE01234567890123456789",
		"AWS_SECRET_ACCESS_KEY=PRIVATE", "curl -H 'X-API-Key: PRIVATE' https://example.test",
		`{"reasoning_content":"PRIVATE"}`, "API_KEY=PRIVATE", "Authorization: Bearer PRIVATE", "https://x.test?token=PRIVATE",
	} {
		if name := title(input); name == "" || strings.Contains(name, "PRIVATE") {
			t.Fatal("private title")
		}
	}
	name, _ := sessionSummary(lcx.SessionInfo{Goal: "old", Metadata: json.RawMessage(`{"ui":{"title":"Edited name"},"other":"PRIVATE"}`)})
	if name != "Edited name" {
		t.Fatal("ignored user-edited title")
	}
}

func TestLoadDoesNotReplayCredentialValues(t *testing.T) {
	var updates []map[string]any
	p := transcriptProjection([]lcx.Message{
		{Seq: 0, JSON: json.RawMessage(`{"role":"user","content":"check Bearer PRIVATE-CREDENTIAL"}`)},
		{Seq: 1, JSON: json.RawMessage(`{"role":"assistant","content":"verified sk-PRIVATE-CREDENTIAL-123"}`)},
		{Seq: 2, JSON: json.RawMessage(`{"role":"user","content":"{\"inner\":{\"password\":\"PRIVATE\"}}"}`)},
		{Seq: 3, JSON: json.RawMessage(`{"role":"assistant","content":"AWS_SECRET_ACCESS_KEY=PRIVATE"}`)},
	}, &updates)
	p.history = true
	if err := p.advance(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	projected := strings.Join(projectedSequence(updates), " ")
	if strings.Contains(projected, "PRIVATE") || !strings.Contains(projected, "check") || !strings.Contains(projected, "verified") {
		t.Fatal("unredacted or missing messages")
	}
}

func TestTurnFailuresAreClassifiedWithoutUpstreamText(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status, code int
		hint         string
	}{
		{"missing", 0, -32000, "missing"}, {"denied", 401, -32000, "rejected"},
		{"throttle", 429, -32029, "429"}, {"outage", 503, -32053, "503"},
		{"capacity", 413, -32013, "/compact"}, {"request", 400, -32040, "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := factoryPeer(t, nil)
			key := "PRIVATE_CREDENTIAL"
			if tc.status == 0 {
				key = ""
			}
			t.Setenv("LCX_PRIVATE_KEY", key)
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 0 || r.Header.Get("Authorization") != "Bearer "+key {
					t.Error("unexpected credential dispatch")
					w.WriteHeader(401)
					return
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"error":{"message":"PRIVATE upstream payload","reasoning":"PRIVATE"}}`)
			}))
			defer h.Close()
			setConfig(t, fmt.Sprintf(`{"model":"local/m","execution":{"retry":{"disabled":true}},"providers":{"local":{"settings":{"baseURL":%q,"apiKey":"{env:LCX_PRIVATE_KEY}"},"models":{"m":{}}}}}`, h.URL))
			id := p.newSession(`[]`)
			p.ask(id, `{"type":"text","text":"go"}`)
			for {
				f := p.read(`"jsonrpc":"2.0"`)
				if bytes.Contains(f.Params, []byte("PRIVATE")) || bytes.Contains(f.Error, []byte("PRIVATE")) {
					t.Fatal("private data leaked through ACP")
				}
				if f.Method != "" {
					continue
				}
				var e rpcError
				if json.Unmarshal(f.Error, &e) != nil || e.Code != tc.code || !strings.Contains(e.Message, tc.hint) {
					t.Fatalf("wrong error: %+v", e)
				}
				break
			}
		})
	}
}

func TestManualModelOutageDoesNotUseAnotherRoleCandidate(t *testing.T) {
	p := factoryPeer(t, nil)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "chosen" {
			t.Errorf("sent a manually pinned turn to %q: %v", req.Model, err)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":{"message":"temporarily unavailable"}}`)
	}))
	defer h.Close()
	setConfig(t, fmt.Sprintf(`{"roles":{"default":["local/primary","local/chosen"]},"execution":{"retry":{"disabled":true}},"providers":{"local":{"settings":{"baseURL":%q},"models":{"primary":{},"chosen":{}}}}}`, h.URL))
	id := p.newSession(`[]`)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/set_model","params":{"sessionId":%q,"modelId":"local/chosen"}}`, id))
	p.read(`"currentValue":"local/chosen"`)
	p.read("usage_update")
	p.read(`"id":2`)
	commandTurn(p, id, "/fast on")
	p.ask(id, `{"type":"text","text":"go"}`)
	for {
		f := p.read(`"jsonrpc":"2.0"`)
		if f.Method == "session/update" {
			continue
		}
		if !bytes.Contains(f.Error, []byte(`"code":-32053`)) {
			t.Fatalf("expected the selected model's outage: %s", f.Error)
		}
		break
	}
}

func TestInvalidConfigurationDoesNotCommitDraft(t *testing.T) {
	p := factoryPeer(t, nil)
	id := p.newSession(`[]`)
	setConfig(t, `{"providers":"PRIVATE"}`)
	p.ask(id, `{"type":"text","text":"hello"}`)
	if f := p.read(`"code":-32004`); bytes.Contains(f.Error, []byte("PRIVATE")) {
		t.Fatal("config value exposed")
	}
	p.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	p.read(`"sessions":[]`)
}

func TestResponsesRouteSwitchesModelWindowEffortAndVision(t *testing.T) {
	p := factoryPeer(t, func(m config.ResolvedModel) (protocol.Provider, error) {
		return testProvider(func(req protocol.ProviderRequest) protocol.ProviderResponse {
			if m.Package != config.PackageOpenAIResponses || m.Ref != "native/vision" || req.ReasoningEffort != "low" {
				t.Errorf("unexpected route: %s %s %s", m.Package, m.Ref, req.ReasoningEffort)
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "seen"}, Usage: protocol.Usage{PromptTokens: 81, CompletionTokens: 1}}
		}), nil
	})
	setConfig(t, `{"roles":{"default":["local/text","native/vision:low"]},"providers":{
			"local":{"models":{"text":{"limit":{"context":32000},"reasoning":{"format":"reasoning-effort","efforts":["high"]}}}},
			"native":{"package":"openai-responses","models":{"vision":{"limit":{"context":96000},"reasoning":{"efforts":["low"]},"modalities":{"input":["text","image"]}}}}
		}}`)
	id := p.newSession(`[]`)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/set_config_option","params":{"sessionId":%q,"configId":"thought_level","value":"high"}}`, id))
	p.read("config_option_update")
	p.read(`"id":2`)
	pic := `{"type":"image","mimeType":"image/png","data":"` + pngData + `"}`
	p.ask(id, pic)
	p.read(`"code":-32602`)
	p.send(`{"jsonrpc":"2.0","id":3,"method":"session/list"}`)
	p.read(`"sessions":[]`)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"session/set_model","params":{"sessionId":%q,"modelId":"native/vision"}}`, id))
	switches := string(p.read("config_option_update").Params) + string(p.read("usage_update").Params)
	p.read(`"id":5`)
	for _, want := range []string{`"currentValue":"native/vision"`, `"currentValue":"low"`, `"contextWindow":96000`, `"supportsImageInput":true`, `"size":96000`, `"used":0`, `"id":"service_tier"`} {
		if !strings.Contains(switches, want) {
			t.Fatalf("missing %s in %s", want, switches)
		}
	}
	p.ask(id, pic)
	updates := p.finish("end_turn")
	for _, want := range []string{`"size":96000`, `"used":81`, `"title":"Image attachment"`} {
		if !strings.Contains(updates, want) {
			t.Fatalf("missing %s in %s", want, updates)
		}
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"session/set_model","params":{"sessionId":%q,"modelId":"local/text"}}`, id))
	p.read(`"currentValue":"auto"`)
	gauge := p.read(`"size":32000`)
	if !bytes.Contains(gauge.Params, []byte(`"used":81`)) {
		t.Fatal("lost previous window on model change")
	}
	p.read(`"id":4`)
	p.ask(id, pic)
	p.read(`"code":-32602`)
}

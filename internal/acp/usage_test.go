package acp

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestPromptUsageTerminations(t *testing.T) {
	for _, stop := range []string{"end_turn", "max_tokens", "max_turn_requests", "cancelled"} {
		t.Run(stop, func(t *testing.T) {
			p := testPeer(t, func(protocol.ProviderRequest) protocol.ProviderResponse {
				answer := protocol.ProviderResponse{
					Message: protocol.Message{Role: "assistant", Content: "Checking."},
					Usage: protocol.Usage{PromptTokens: 80, CompletionTokens: 8, TotalTokens: 88,
						InputUsage: &protocol.InputUsage{
							Ordinary:       protocol.TokenBucket{Known: 1, Tokens: 50},
							Read:           protocol.TokenBucket{Known: 1, Tokens: 20},
							Write:          protocol.TokenBucket{Known: 1, Tokens: 10},
							CompleteInputs: 1, CompleteOutputs: 1,
						},
						OutputUsage: &protocol.OutputUsage{Reasoning: protocol.TokenBucket{Known: 1}},
					},
				}
				switch stop {
				case "max_tokens":
					answer.FinishReason = protocol.FinishLength
				case "max_turn_requests":
					answer.Message.ToolCalls = []protocol.ToolCall{{ID: "check", Name: "list_dir", Arguments: json.RawMessage(`{"path":"."}`)}}
				case "cancelled":
					answer.Message.ToolCalls = []protocol.ToolCall{{ID: "check", Name: "bash", Arguments: json.RawMessage(`{"command":"pwd"}`)}}
				}
				return answer
			})
			t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
			setConfig(t, `{"model":"local/m","execution":{"budget":{"maxModelRequests":1}},"providers":{"local":{"models":{"m":{"cost":{"input":2,"output":4,"cacheRead":1,"cacheWrite":3}}}}}}`)
			id := p.newSession(`[]`)
			p.ask(id, `{"type":"text","text":"Inspect the directory."}`)
			var sawCost, permission, cancelled bool
			for {
				f := p.read(`"jsonrpc":"2.0"`)
				switch f.Method {
				case "session/update":
					var event struct {
						Update struct {
							SessionUpdate string
							Used          int
							Cost          struct {
								Amount   float64
								Currency string
							}
						}
					}
					if err := json.Unmarshal(f.Params, &event); err != nil {
						t.Fatal(err)
					}
					if u := event.Update; u.SessionUpdate == "usage_update" {
						if u.Used != 80 || u.Cost.Amount != 182e-6 || u.Cost.Currency != "USD" {
							t.Fatalf("expected one cache-aware catalog charge, got %s", f.Params)
						}
						sawCost = true
					}
				case "session/request_permission":
					if stop != "cancelled" || permission {
						t.Fatalf("unexpected permission request: %s", f.Params)
					}
					permission = true
				default:
					var got struct {
						StopReason string
						Usage      map[string]int64
					}
					want := map[string]int64{"inputTokens": 80, "outputTokens": 8, "totalTokens": 88, "cachedReadTokens": 20, "cachedWriteTokens": 10, "thoughtTokens": 0}
					if json.Unmarshal(f.Result, &got) != nil || got.StopReason != stop || !maps.Equal(got.Usage, want) || !sawCost || cancelled != (stop == "cancelled") {
						t.Fatalf("usage for %s: %s error=%s sawCost=%v cancelled=%v", stop, f.Result, f.Error, sawCost, cancelled)
					}
					return
				}
				// The permission request and the projected event can arrive in
				// either order. Cancel only once both are on the wire.
				if permission && sawCost && !cancelled {
					p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":%q}}`, id))
					cancelled = true
				}
			}
		})
	}
}

func TestRejectedToolAnswerUpdatesUsageOnceBeforeError(t *testing.T) {
	p := testPeer(t, func(protocol.ProviderRequest) protocol.ProviderResponse {
		call := protocol.ToolCall{ID: "private-duplicate", Name: "list_dir", Arguments: json.RawMessage(`{}`)}
		return protocol.ProviderResponse{
			Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call, call}},
			Usage:   protocol.Usage{PromptTokens: 37, CompletionTokens: 4, TotalTokens: 41},
		}
	})
	id := p.newSession(`[]`)
	p.ask(id, `{"type":"text","text":"Inspect the directory."}`)
	updates := 0
	for {
		f := p.read(`"jsonrpc":"2.0"`)
		if strings.Contains(string(f.Params), "private-duplicate") || strings.Contains(string(f.Error), "private-duplicate") {
			t.Fatal("rejected tool call reached ACP")
		}
		if f.Method != "session/update" {
			var failure rpcError
			if json.Unmarshal(f.Error, &failure) != nil || failure.Code != -32053 || updates != 1 {
				t.Fatalf("expected one usage update before provider failure: updates=%d error=%s", updates, f.Error)
			}
			return
		}
		var event struct {
			Update struct {
				SessionUpdate string
				Used          int
			}
		}
		if err := json.Unmarshal(f.Params, &event); err != nil {
			t.Fatal(err)
		}
		if event.Update.SessionUpdate == "usage_update" {
			updates++
			if event.Update.Used != 37 {
				t.Fatalf("wrong discarded prompt usage: %s", f.Params)
			}
		}
	}
}

func TestPromptUsageResumeAndLocalCommand(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		u := protocol.Usage{PromptTokens: 12, CompletionTokens: 3, TotalTokens: 15}
		if req.Messages[len(req.Messages)-1].Content == "first" {
			u.InputUsage = &protocol.InputUsage{Read: protocol.TokenBucket{Known: 1, Tokens: 8}}
			u.OutputUsage = &protocol.OutputUsage{Reasoning: protocol.TokenBucket{Known: 1, Tokens: 2}}
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, Usage: u}
	})
	id := p.newSession(`[]`)
	turn := func(text string, want map[string]int64) {
		t.Helper()
		p.ask(id, fmt.Sprintf(`{"type":"text","text":%q}`, text))
		for {
			f := p.read(`"jsonrpc":"2.0"`)
			if f.Method == "session/update" {
				var params struct{ Update map[string]json.RawMessage }
				if json.Unmarshal(f.Params, &params) != nil || params.Update["cost"] != nil {
					t.Fatalf("unexpected cost without a price: %s", f.Params)
				}
				continue
			}
			var got struct {
				StopReason string
				Usage      map[string]int64
			}
			if json.Unmarshal(f.Result, &got) != nil || got.StopReason != "end_turn" || !maps.Equal(got.Usage, want) || (got.Usage == nil) != (want == nil) {
				t.Fatalf("%s: got %s error=%s want %v", text, f.Result, f.Error, want)
			}
			return
		}
	}
	turn("first", map[string]int64{"inputTokens": 12, "outputTokens": 3, "totalTokens": 15, "cachedReadTokens": 8, "thoughtTokens": 2})
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/close","params":{"sessionId":%q}}`, id))
	p.read(`"result"`)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"session/resume","params":{"cwd":%q,"sessionId":%q,"mcpServers":[]}}`, p.cwd, id))
	p.read(`"result"`)
	p.read("available_commands_update")
	turn("/fast", nil)
	turn("second", map[string]int64{"inputTokens": 12, "outputTokens": 3, "totalTokens": 15})
}

func TestCompactSummaryCostIsCumulativeButNotMainUsage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		priced bool
	}{{"priced", true}, {"missing-usage", false}} {
		t.Run(tc.name, func(t *testing.T) {
			p := factoryPeer(t, func(m config.ResolvedModel) (protocol.Provider, error) {
				return testProvider(func(protocol.ProviderRequest) protocol.ProviderResponse {
					answer := textAnswer("ok")
					in := int64(10)
					if m.Ref == "local/small" {
						answer = textAnswer(`{"goal":"keep the contract","decisions":"","changes":"","pending":""}`)
						if !tc.priced {
							return answer
						}
						in = 100
					}
					answer.Usage = protocol.Usage{PromptTokens: in, CompletionTokens: 2, TotalTokens: in + 2, InputUsage: &protocol.InputUsage{
						Ordinary: protocol.TokenBucket{Known: 1, Tokens: in}, Read: protocol.TokenBucket{Known: 1},
						WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1,
					}}
					return answer
				}), nil
			})
			setConfig(t, `{"roles":{"default":"local/m","smol":"local/small"},"title":{"enabled":false},"compaction":{"keepRecentTokens":2000},"providers":{"local":{"models":{
				"m":{"limit":{"context":64000,"output":2048},"cost":{"input":1,"output":2}},"small":{"cost":{"input":3,"output":4}}
			}}}}`)
			id := p.newSession(`[]`)
			for _, text := range []string{"intro", strings.Repeat("ab ", 1000), strings.Repeat("cd ", 1000), strings.Repeat("ef ", 1000), "recent"} {
				commandTurn(p, id, text)
			}
			for i, cmd := range []string{"/compact summary", "/compact trim", "continue"} {
				p.ask(id, fmt.Sprintf(`{"type":"text","text":%q}`, cmd))
				var gauge struct {
					Update struct {
						Used int64
						Cost *struct{ Amount float64 }
					}
				}
				var reply promptResponse
				var sawUsage, sawSummary bool
				for {
					f := p.read(`"jsonrpc":"2.0"`)
					if f.Method != "session/update" {
						if json.Unmarshal(f.Result, &reply) != nil || reply.StopReason != "end_turn" {
							t.Fatalf("%s: unexpected end: %s %s", cmd, f.Result, f.Error)
						}
						break
					}
					if strings.Contains(string(f.Params), `"sessionUpdate":"usage_update"`) {
						if err := json.Unmarshal(f.Params, &gauge); err != nil {
							t.Fatal(err)
						}
						sawUsage = true
					}
					sawSummary = sawSummary || strings.Contains(string(f.Params), "Method: summary")
				}
				if !sawUsage || i == 0 && !sawSummary {
					t.Fatalf("%s: usage update=%t, summary=%t", cmd, sawUsage, sawSummary)
				}
				want := 5*14e-6 + 308e-6 // five main calls plus one differently priced summary
				if i == 2 {
					want += 14e-6
					if gauge.Update.Used != 10 {
						t.Fatalf("summary polluted main gauge: %d", gauge.Update.Used)
					}
				}
				if c := gauge.Update.Cost; (c != nil) != tc.priced || c != nil && math.Abs(c.Amount-want) > 1e-12 {
					t.Fatalf("%s: cumulative price = %+v, want priced=%t amount=%v", cmd, c, tc.priced, want)
				}
				if i < 2 && reply.Usage != nil || i == 2 && (reply.Usage == nil || reply.Usage.TotalTokens != 12) {
					t.Fatalf("%s: wrong main usage: %+v", cmd, reply.Usage)
				}
			}
		})
	}
}

func TestUsageStartsAtAdmissionNotBinding(t *testing.T) {
	meter := usageMeter{baseline: protocol.Usage{Requests: 1, PromptTokens: 30}}
	result := lcx.AgentResult{InitialUsage: json.RawMessage(`{"requests":2,"promptTokens":130,"completionTokens":25}`), Usage: protocol.Usage{Requests: 3, PromptTokens: 150, CompletionTokens: 26}}
	result.Spend.ModelRequests = 1
	result.Spend.KnownCostUSD = .1
	got := meter.finish(result, sessionCost{priced: true, usd: 1})
	if got == nil || got.InputTokens != 20 || got.OutputTokens != 1 || got.TotalTokens != 21 || !meter.cost.incomplete {
		t.Fatalf("foreign prompt charged to this turn: %+v, %+v", got, meter.cost)
	}
}

func TestUsageUpdateNeverCountsOnlySuccessfulRetries(t *testing.T) {
	var updates []map[string]any
	p := transcriptProjection(nil, &updates)
	b := &binding{selection: selection{catalog: []catalogModel{{ref: "a", context: 128}}}}
	events := make(chan lcx.Event, 1)
	events <- lcx.Event{SessionID: "s", Type: "llm.complete", Data: json.RawMessage(`{"modelRef":"a","usage":{"promptTokens":37},"sessionRequests":2,"spend":{"modelRequests":2,"knownCostUsd":0.01,"uncertainUsageRequests":1}}`)}
	close(events)
	if err := p.stream(t.Context(), events, b); err != nil || len(updates) != 1 || updates[0]["used"] != int64(37) || updates[0]["cost"] != nil {
		t.Fatalf("reported partial price: %v %v", updates, err)
	}
}

func TestPromptUsageBounds(t *testing.T) {
	for _, tc := range []struct {
		usage protocol.Usage
		want  map[string]int64
	}{
		{protocol.Usage{}, nil},
		{protocol.Usage{Requests: 1}, map[string]int64{"totalTokens": 0, "inputTokens": 0, "outputTokens": 0}},
		{protocol.Usage{TotalTokens: 91}, map[string]int64{"totalTokens": 91, "inputTokens": 0, "outputTokens": 0}},
		{protocol.Usage{PromptTokens: 10, CompletionTokens: 4, TotalTokens: 7}, map[string]int64{"totalTokens": 14, "inputTokens": 10, "outputTokens": 4}},
		{protocol.Usage{PromptTokens: -1, CompletionTokens: 3, InputUsage: &protocol.InputUsage{Read: protocol.TokenBucket{Known: 1, Tokens: -3}}}, map[string]int64{"totalTokens": 3, "inputTokens": 0, "outputTokens": 3, "cachedReadTokens": 0}},
		{protocol.Usage{PromptTokens: math.MaxInt64, CompletionTokens: 1}, map[string]int64{"totalTokens": math.MaxInt64, "inputTokens": math.MaxInt64, "outputTokens": 1}},
	} {
		raw, err := json.Marshal(turnUsage(protocol.Usage{}, tc.usage))
		var got map[string]int64
		if err != nil || json.Unmarshal(raw, &got) != nil || !maps.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("usage %+v: %s (%v), want %v", tc.usage, raw, err, tc.want)
		}
	}
}

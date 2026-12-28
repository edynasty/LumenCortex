package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestAuxiliaryCostTracksDeliveryNotAcceptance(t *testing.T) {
	useGlobalConfig(t, `{"model":"test/a","title":{"enabled":false},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{"cost":{"input":1,"output":2}}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "account for discarded replies")
	cfg, err := config.Load(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	ref := bindRef(e, "a", &exitProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		switch n {
		case 1:
			return protocol.ProviderResponse{}, &protocol.ProviderError{PreSend: true}
		case 2:
			return protocol.ProviderResponse{FinishReason: protocol.FinishLength, Usage: protocol.Usage{
				PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12,
				InputUsage: &protocol.InputUsage{Ordinary: protocol.TokenBucket{Known: 1, Tokens: 10}, Read: protocol.TokenBucket{Known: 1}, WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1},
			}}, nil
		default:
			// Conflicting upstream identities disprove a pre-send classification.
			return protocol.ProviderResponse{}, &protocol.ProviderError{PreSend: true, Diagnostic: protocol.DiagnosticConflictingResponseID}
		}
	}})
	ctx := t.Context()
	for i, want := range []struct {
		usd      float64
		complete bool
	}{{0, true}, {14e-6, true}, {0, false}} {
		if _, err := e.auxiliaryCompletion(ctx, cfg, auxiliaryRequest{SessionID: h.ID, Purpose: session.PurposeWatchdog, Model: ref, MaxTokens: 256, Data: "status"}); err == nil {
			t.Fatalf("call %d accepted", i+1)
		}
		if usd, complete, err := e.AuxiliaryCost(ctx, h.ID); err != nil || usd != want.usd || complete != want.complete {
			t.Fatalf("call %d: got %v, %t, %v; want %+v", i+1, usd, complete, err, want)
		}
	}
}

func TestParseHandoffRequiresCompleteUnambiguousEvidence(t *testing.T) {
	const body = `{"pending":"verify","decisions":"keep {a}","goal":"review","changes":""}`
	const want = "goal: review\ndecisions: keep {a}\npending: verify"
	for _, input := range []string{body, "Handoff:\n```json\n" + body + "\n```"} {
		if got, err := parseHandoff(input); err != nil || got != want {
			t.Errorf("wrapped handoff: %q, %v", got, err)
		}
	}
	text := "- **Goal**: review\n- Decisions: keep a\n- Changes:\n- **Pending:** verify"
	if got, err := parseHandoff(text); err != nil || got != strings.Replace(want, "{a}", "a", 1) {
		t.Errorf("labeled handoff: %q, %v", got, err)
	}
	for _, input := range []string{body + body, "not a handoff", "goal: only", body[:len(body)-1],
		strings.Replace(body, `"changes":""`, `"goal":"dup","changes":""`, 1),
		strings.Replace(body, `"changes":""`, `"changes":null`, 1),
		strings.Replace(body, "verify", "signature=PRIVATE", 1),
		"draft: <think>" + body + "</think>", "<THINKING>" + body, body + "</reasoning>",
	} {
		if got, err := parseHandoff(input); err == nil || got != "" {
			t.Errorf("accepted unsafe or partial handoff: %q", got)
		}
	}
}

func TestPrivateCompactionDraftDoesNotMoveWindow(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/a","smol":"test/b"},"title":{"enabled":false},"compaction":{"keepRecentTokens":2000},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{},"b":{}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "preserve visible context")
	compactHistory(t, e, h.ID, 28)
	before := taskStateOf(t, e, h.ID)
	judge := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return finalResponse(`<think>{"goal":"private draft","changes":"","decisions":"","pending":""}</think>`), nil
	}}
	bindRef(e, "b", judge)
	report, err := e.CompactContextWith(t.Context(), h.ID, "test/a", "summary", "")
	after := taskStateOf(t, e, h.ID)
	if err != nil || judge.n != 1 || report.Method != "" || report.Before != report.After || before.WindowStartSeq != after.WindowStartSeq || after.Handoff != nil {
		t.Fatalf("private draft affected history: %+v, err %v, calls %d", report, err, judge.n)
	}
}

func TestExplicitCompactionHandoff(t *testing.T) {
	useGlobalConfig(t, `{"roles":{"default":"test/a","smol":"test/b:low"},"title":{"enabled":false},"compaction":{"keepRecentTokens":2000},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{"limit":{"context":64000,"output":2048}},"b":{"reasoning":{"format":"reasoning-effort","efforts":["low","high"]}}}}}}`)
	e := openTestEngine(t)
	h := newTestSession(t, e, "recover the contract")
	ctx := t.Context()
	compactHistory(t, e, h.ID, 28)
	count := rowCount(t, h)
	judge := &exitProvider{fn: func(_ context.Context, n int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if !r.DisablePromptCache || r.CacheAffinity != "" {
			t.Error("auxiliary compaction inherited main prompt caching")
		}
		if n != 1 || r.ReasoningEffort != "low" || len(r.Tools) != 0 || len(r.Echo) != 0 || len(r.Messages) != 2 || !strings.Contains(r.Messages[0].Content, "handoff") || !strings.Contains(r.Messages[1].Content, "review api") || strings.Contains(r.Messages[1].Content, "history-turn-27") {
			t.Errorf("invalid maintenance call %d", n)
		}
		return finalResponse(`{"goal":"G","decisions":"retain the published endpoint","changes":"api.go","pending":"probe legacy clients"}`), nil
	}}
	bindRef(e, "b", judge)
	before := taskStateOf(t, e, h.ID)
	report, err := e.CompactContextWith(ctx, h.ID, "test/a", "summary", "review api")
	if err != nil || report.Before <= report.After || report.Method != "summary" || judge.n != 1 || rowCount(t, h) != count || taskStateOf(t, e, h.ID).WindowStartSeq <= before.WindowStartSeq {
		t.Fatalf("manual summary %+v %v, calls %d", report, err, judge.n)
	}
	if n := countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='compaction' AND state='answered' AND last_seq>=first_seq`, h.ID); n != 1 {
		t.Fatalf("no bounded handoff admission: %d", n)
	}
	var requests []string
	main := &exitProvider{fn: func(_ context.Context, _ int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if r.DisablePromptCache || r.CacheAffinity == "" {
			t.Error("main request lost its cache affinity after compaction")
		}
		raw, _ := json.Marshal(r.Messages)
		requests = append(requests, string(raw))
		return finalResponse("ok"), nil
	}}
	bindRef(e, "a", main)
	for _, input := range []string{"continue", "new subject"} {
		if r := run(t, e, h.ID, AgentOptions{Interactive: true, Input: input}); r.Status != "completed" {
			t.Fatal(r.Status)
		}
		if input == "continue" {
			if _, err := e.ResetContext(ctx, h.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(requests) != 2 || !strings.Contains(requests[0], "retain the published endpoint") || strings.Contains(requests[0], "history-turn-00") || !strings.Contains(requests[0], "history-turn-27") || strings.Contains(requests[1], "retain the published endpoint") {
		t.Fatal("handoff absent, original prefix replayed or reset resurrected summary")
	}
}

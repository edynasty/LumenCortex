package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/anthropic"
	"github.com/edynasty/LumenCortex/provider/openai"
)

const auxiliaryChainConfig = `{
	"roles":{"default":"test/a","smol":["test/b:low","test/c:high"]},
	"compaction":{"keepRecentTokens":2000},
	"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{
		"a":{"limit":{"context":64000,"output":2048}},
		"b":{"reasoning":{"format":"reasoning-effort","efforts":["low"]}},
		"c":{"reasoning":{"format":"reasoning-effort","efforts":["medium"]},"cost":{"input":1,"output":2}}
	}}}}`

func TestAuxiliaryDeadlineSharesOnlyRemainingTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		blocked := &exitProvider{fn: func(call context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			<-call.Done()
			return protocol.ProviderResponse{}, call.Err()
		}}
		for i := range 3 {
			start := time.Now()
			_, timedOut, err := auxiliaryCall(ctx, blocked, protocol.ProviderRequest{}, 3-i)
			if !timedOut || err != context.DeadlineExceeded || time.Since(start) != 4*time.Second || (ctx.Err() != nil) != (i == 2) {
				t.Fatalf("attempt %d: elapsed=%v, provider=%v, parent=%v", i, time.Since(start), err, ctx.Err())
			}
		}
	})
}

func TestAuxiliaryCompactionFailoverIsolatedAndSettled(t *testing.T) {
	// Local capacity checks must not consume an attempt ordinal.
	settings := strings.Replace(auxiliaryChainConfig, `"smol":[`, `"smol":["test/small",`, 1)
	useGlobalConfig(t, strings.Replace(settings, `"models":{`, `"models":{"small":{"limit":{"context":1024,"output":512}},`, 1))
	e := openTestEngine(t)
	bindRef(e, "small", &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		t.Fatal("undersized route dispatched")
		return protocol.ProviderResponse{}, nil
	}})
	h := newTestSession(t, e, "preserve the contract")
	compactHistory(t, e, h.ID, 28)
	faultSQL(t, e, `UPDATE session_messages SET reasoning_text='display-private' WHERE role='assistant'`)
	var input string
	first := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second || req.ReasoningEffort != "low" || len(req.Messages) != 2 {
			t.Fatal("unbounded or incorrect first route")
		}
		input = req.Messages[1].Content
		if !strings.Contains(input, "history-turn-00") || strings.Contains(input, "display-private") || len(req.Echo) != 0 {
			t.Fatal("summary source was not the public prefix")
		}
		req.OnDelta(protocol.StreamDelta{Thought: "stream-private"})
		req.Messages[1].Content = "adapter-private"
		partial := finalResponse("discarded-private")
		partial.Echo = protocol.NewEcho("test", []byte("echo-private"), 1)
		return partial, context.DeadlineExceeded
	}}
	second := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if req.ReasoningEffort != "medium" || !req.DisablePromptCache || len(req.Echo) != 0 || len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[1].Content != input {
			t.Fatal("candidate did not get its own compatible effort and the same bounded input")
		}
		if countRows(t, e, `SELECT count(*) FROM request_envelopes x JOIN request_envelopes y
			ON x.session_id=y.session_id AND x.first_seq=y.first_seq AND x.last_seq=y.last_seq
			WHERE x.session_id=? AND x.purpose='compaction' AND y.purpose='compaction' AND x.request_id<>y.request_id
			AND x.attempt=0 AND x.state='unknown' AND y.attempt=1 AND y.state='admitted' AND x.refs_json<>y.refs_json`, h.ID) != 1 {
			t.Fatal("first delivery not settled before next admission, or source/route evidence lost")
		}
		r := finalResponse(`{"goal":"retain public contract","changes":"","decisions":"","pending":""}`)
		r.Usage = completeRuntimeUsage(10, 2)
		return r, nil
	}}
	bindRef(e, "b", first)
	bindRef(e, "c", second)
	report, err := e.CompactContextWith(t.Context(), h.ID, "test/a", "summary", "")
	if err != nil || report.Method != "summary" || first.n != 1 || second.n != 1 {
		t.Fatalf("compaction=%+v, err=%v, calls=%d/%d", report, err, first.n, second.n)
	}
	if countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='compaction' AND state='answered'
		AND json_extract(decision_json,'$.totalTokens')=12 AND json_extract(effort_json,'$.requested')='high'
		AND json_extract(effort_json,'$.effective')='medium'`, h.ID) != 1 {
		t.Fatal("successful candidate was not metered at its own effective effort")
	}
	if _, complete, err := e.AuxiliaryCost(t.Context(), h.ID); err != nil || complete {
		t.Fatalf("timeout delivery was reported as fully priced: %t, %v", complete, err)
	}
}

func TestAuxiliaryCompactionRequiresAuthority(t *testing.T) {
	useGlobalConfig(t, auxiliaryChainConfig)
	e := openTestEngine(t)
	h := newTestSession(t, e, "no maintenance spend")
	compactHistory(t, e, h.ID, 28)
	for _, id := range []string{"a", "b", "c"} {
		bindRef(e, id, &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			t.Fatal("implicit or budget-limited summary sent to a provider")
			return protocol.ProviderResponse{}, nil
		}})
	}
	for _, settings := range []string{
		strings.Replace(auxiliaryChainConfig, `"smol":`, `"task":`, 1),
		`{"execution":{"budget":{"maxModelRequests":1}},` + auxiliaryChainConfig[1:],
		strings.Replace(auxiliaryChainConfig, `"b":{`, `"b":{"profile":{"budget":{"costLimitUsd":1}},`, 1),
	} {
		useGlobalConfig(t, settings)
		report, err := e.CompactContextWith(t.Context(), h.ID, "test/a", "summary", "")
		if err != nil || report.Method != "" || report.Before != report.After {
			t.Fatalf("unauthorized summary advanced the window: %+v, err=%v", report, err)
		}
	}
	if countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=?`, h.ID) != 0 {
		t.Fatal("unauthorized summary reached admission")
	}
}

func TestAuxiliaryRefusalSurvivesStalledErrorBody(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"responses", http.StatusUnauthorized},
		{"messages", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, auxiliaryChainConfig)
			e := openTestEngine(t)
			h := newTestSession(t, e, "private conversation")
			cfg, err := config.Load(e.workspace)
			if err != nil {
				t.Fatal(err)
			}
			flushed := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				w.(http.Flusher).Flush()
				close(flushed)
				<-r.Context().Done()
			}))
			defer server.Close()
			var first protocol.Provider
			if tc.name == "responses" {
				first, err = openai.New(openai.Config{BaseURL: server.URL, Model: "b", Responses: true})
			} else {
				first, err = anthropic.New(anthropic.Config{BaseURL: server.URL, Model: "b", ReasoningFormat: config.ReasoningAdaptive})
			}
			if err != nil {
				t.Fatal(err)
			}
			bindRef(e, "b", first)
			second := completingProvider("must not receive the transcript")
			bindRef(e, "c", second)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			_, err = e.summarizer(cfg, cfg.Effective(), h.ID, "", config.Budget{})(ctx, 0, 0, "private conversation", "")
			select {
			case <-flushed:
			default:
				t.Fatalf("refusal headers not sent: %v", err)
			}
			if err == nil || ctx.Err() != nil || second.n != 0 || countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND purpose='compaction' AND attempt=0`, h.ID) != 1 {
				t.Fatalf("auth refusal escaped child timeout: %v, parent=%v, fallback=%d", err, ctx.Err(), second.n)
			}
		})
	}
}

func TestAuxiliaryStopsAtSafetyBoundaries(t *testing.T) {
	useGlobalConfig(t, auxiliaryChainConfig)
	e := openTestEngine(t)
	cfg, err := config.Load(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, state string
		failure     *protocol.ProviderError
	}{
		{"identity", "unknown", &protocol.ProviderError{Class: protocol.ClassAvailability, PreSend: true, Diagnostic: protocol.DiagnosticConflictingResponseID}},
		{"auth", "unknown", &protocol.ProviderError{Class: protocol.ClassAuth}},
		{"bad request", "failed", &protocol.ProviderError{Class: protocol.ClassBadRequest, PreSend: true}},
		{"cancel", "unknown", &protocol.ProviderError{Class: protocol.ClassAvailability}},
		{"provider cancellation", "unknown", &protocol.ProviderError{Class: protocol.ClassCancelled}},
		{"explicit", "unknown", &protocol.ProviderError{Class: protocol.ClassAvailability}},
		{"rejected tools", "answered", &protocol.ProviderError{Class: protocol.ClassAvailability, RejectedToolUsage: &protocol.Usage{PromptTokens: 6, CompletionTokens: 3}}},
		{"settlement", "admitted", &protocol.ProviderError{Class: protocol.ClassAvailability}},
		{"malformed", "answered", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestSession(t, e, "no replay")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.name == "settlement" {
				faultSQL(t, e, `CREATE TRIGGER deny_aux_settlement BEFORE UPDATE OF state ON request_envelopes
					WHEN OLD.purpose='compaction' BEGIN SELECT RAISE(ABORT,'settlement denied'); END`)
				defer faultSQL(t, e, `DROP TRIGGER deny_aux_settlement`)
			}
			first := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if tc.name == "cancel" {
					cancel()
				}
				if tc.failure == nil {
					return finalResponse(`{"goal":"incomplete"}`), nil
				}
				return protocol.ProviderResponse{}, tc.failure
			}}
			bindRef(e, "b", first)
			for _, id := range []string{"a", "c"} {
				bindRef(e, id, &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					t.Fatal("sent transcript outside the authorized attempt")
					return protocol.ProviderResponse{}, nil
				}})
			}
			eff := cfg.Effective()
			if tc.name == "explicit" {
				eff.Compaction.Model = "test/b"
			}
			summarize := e.summarizer(cfg, eff, h.ID, "", config.Budget{})
			if text, err := summarize(ctx, 0, 0, "public transcript", ""); err == nil || text != "" || first.n != 1 {
				t.Fatalf("text=%q, err=%v, calls=%d", text, err, first.n)
			}
			rows, err := readEnvelopes(e.store.Path(), h.ID)
			if err != nil || len(rows) != 1 || rows[0].State != tc.state {
				t.Fatalf("envelopes=%+v, err=%v", rows, err)
			}
			if tc.name == "rejected tools" && !strings.Contains(rows[0].Decision, `"totalTokens":9`) {
				t.Fatalf("dropped rejected answer usage: %s", rows[0].Decision)
			}
		})
	}
}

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
		if _, err := e.auxiliaryCompletion(ctx, cfg, auxiliaryRequest{SessionID: h.ID, Purpose: session.PurposeCompaction, Candidates: cfg.AuxiliaryCandidates(string(ref)), MaxTokens: 256, Data: "status"}); err == nil {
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

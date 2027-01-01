package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func repetitionNotices(messages []protocol.Message) int {
	var count int
	for _, m := range messages {
		if m.Origin == protocol.OriginRepeatedSteps {
			count++
		}
	}
	return count
}

func TestInteractiveRepeatedBatchesAdviseAfterSettlement(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		prefix, period, last   int
		steps, tools, requests int
		kind                   string
	}{
		{"same failure", 0, 1, 7, 0, 0, 0, ""},
		{"alternating", 0, 2, 8, 0, 0, 0, ""},
		{"wrapped history", 5, 4, 17, 0, 0, 0, ""},
		{"explicit step limit", 0, 1, 3, 3, 0, 0, KindMaxSteps},
		{"tool budget", 0, 1, 3, 0, 6, 0, KindBudgetToolCalls},
		{"request budget", 0, 1, 3, 0, 0, 3, KindBudgetModelRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newState("repeat")
			p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				want := 0
				if n > tc.prefix+3*tc.period {
					want = 1
				}
				if got := repetitionNotices(req.Messages); got != want {
					t.Errorf("request %d saw %d notices, want %d", n, got, want)
				}
				if n > tc.last {
					return answer("finished"), nil
				}
				cmd := fmt.Sprintf("inspect-%d", (n-1)%tc.period)
				if n <= tc.prefix {
					cmd = fmt.Sprintf("setup-%d", n)
				}
				args := fmt.Sprintf(`{"command":%q,"timeout_sec":1}`, cmd)
				if n%2 == 0 {
					args = fmt.Sprintf(`{ "timeout_sec":1, "command":%q }`, cmd)
				}
				return toolStep(call(fmt.Sprintf("a%d", n), "bash", `{"command":"check"}`), call(fmt.Sprintf("b%d", n), "bash", args)), nil
			}}
			tools := &scriptTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
				return protocol.ToolResult{Content: fmt.Sprintf(`{"durationNanos":%d,"exitCode":1,"stderr":"same error"}`, p.n)}, nil
			}}
			opts := Options{Session: testRef, Interactive: true, MaxSteps: tc.steps, Budget: config.Budget{MaxToolCalls: tc.tools, MaxModelRequests: tc.requests}}
			result, err := (&Loop{Models: testModels(p), Store: store, Tools: tools}).Run(t.Context(), "repeat", opts)
			notices := repetitionNotices(store.messages)
			if tc.kind == "" {
				if err != nil || result.Final != "finished" || p.n != tc.last+1 || notices != 1 {
					t.Fatalf("result=%+v requests=%d notices=%d err=%v", result, p.n, notices, err)
				}
			} else if err == nil || result.Status != StatusInterrupted || result.ExitKind != tc.kind || store.cause["kind"] != tc.kind || p.n != tc.last || notices != 0 {
				t.Fatalf("result=%+v cause=%v requests=%d notices=%d err=%v", result, store.cause, p.n, notices, err)
			}
			rows := toolRows(store.messages)
			if len(store.steps) != p.n || len(rows) != 2*tc.last || rows[len(rows)-1].ToolCallID != fmt.Sprintf("b%d", tc.last) || result.Spend.ToolCalls != len(rows) {
				t.Fatalf("incomplete settlement: steps=%d tool rows=%d spend=%+v", len(store.steps), len(rows), result.Spend)
			}
		})
	}
}

func TestRepetitionSurvivesUnansweredAttempt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		reason protocol.Reason
	}{
		{"retry", 503, protocol.ReasonServerError},
		{"failover", 503, protocol.ReasonServerError},
		{"rate limit", 429, protocol.ReasonRateLimited},
		{"gateway", 502, protocol.ReasonServerError},
		{"timeout", 0, protocol.ReasonTimeout},
		{"tier", 400, protocol.ReasonServiceTierUnsupported},
		{"cache", 400, protocol.ReasonCacheUnsupported},
		{"retention", 400, protocol.ReasonRetentionUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := unavailable(tc.reason, tc.status, 0)
			if tc.status == 400 {
				failure = &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: tc.reason}
			}
			store := newState("retry")
			p := &flakyProvider{script: []any{shellCall("a"), shellCall("b"), shellCall("c"), failure, shellCall("d"), answerOf("done")}}
			m := testModel(testRef, p)
			m.ServiceTier, m.CacheTTL = "priority", "24h"
			loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
			opts := Options{Session: testRef, Interactive: true, MaxSteps: 5, Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}}
			if tc.name == "failover" {
				const backup config.ModelRef = "test/backup"
				loop.Models[backup] = testModel(backup, p)
				opts.Failover = []config.ModelRef{backup}
			}
			result, err := loop.Run(t.Context(), store.state.ID, opts)
			if err != nil || result.Final != "done" || len(p.seen) != 6 || len(store.requests) != 6 {
				t.Fatalf("result=%+v requests=%d err=%v", result, len(p.seen), err)
			}
			for _, i := range []int{3, 4} {
				ms := p.seen[i].Messages
				if store.requests[i].Step != 4 || repetitionNotices(ms) != 1 || ms[len(ms)-1].Origin != protocol.OriginRepeatedSteps {
					t.Fatalf("attempt %d of step 4 missed the tail advice", i-3)
				}
			}
			retry := p.seen[4]
			switch tc.name {
			case "failover":
				if retry.Messages[len(retry.Messages)-2].Origin != protocol.OriginTurn {
					t.Fatal("retry did not cross the model boundary")
				}
			case "tier":
				if p.seen[3].ServiceTier != "priority" || retry.ServiceTier != "" {
					t.Fatal("service tier was not dropped")
				}
			case "cache":
				if p.seen[3].CacheAffinityOnly || !retry.CacheAffinityOnly {
					t.Fatal("prompt cache was not downgraded")
				}
			case "retention":
				if p.seen[3].OmitCacheRetention || !retry.OmitCacheRetention {
					t.Fatal("cache retention was not dropped")
				}
			}
			// Step five sees the saved row in history, not a second tail splice.
			last := p.seen[5].Messages
			seq := store.requests[4].AnsweredSeq
			if store.requests[3].State != session.RequestUnknown || seq == nil || *seq < 1 || store.messages[*seq-1].Origin != protocol.OriginRepeatedSteps ||
				repetitionNotices(store.messages) != 1 || repetitionNotices(last) != 1 || last[len(last)-1].ToolCallID != "d" {
				t.Fatal("the answered request did not record exactly one reminder before its assistant row")
			}
		})
	}
}

func TestRepetitionRearmsAfterDifferentBatch(t *testing.T) {
	store := newState("cycles")
	p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("a"), shellCall("b"), shellCall("c"),
		toolStep(call("d", "bash", `{"command":"other"}`)), shellCall("e"), shellCall("f"), shellCall("g"), answerOf("done")}}
	result, err := (&Loop{Store: store, Models: testModels(p), Tools: fakeTools{}}).Run(t.Context(), store.state.ID, Options{Session: testRef, Interactive: true})
	if err != nil || result.Final != "done" || len(p.seen) != 8 || repetitionNotices(store.messages) != 2 {
		t.Fatalf("independent cycles: requests=%d notices=%d err=%v", len(p.seen), repetitionNotices(store.messages), err)
	}
	for i, req := range p.seen {
		if (req.Messages[len(req.Messages)-1].Origin == protocol.OriginRepeatedSteps) != (i == 3 || i == 7) {
			t.Fatalf("unexpected advice boundary on request %d", i+1)
		}
	}
}

// Withdraw a projected fold just as the fourth request reaches admission.
type repetitionFoldStore struct {
	*probeHistory
	fenced bool
}

func (s *repetitionFoldStore) AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	if a.Step == 4 && !s.fenced && len(a.FoldRevisions) != 0 {
		s.fenced = true
		s.marks.Folds[0].Kind = "withdrawn"
		return session.RequestEnvelope{}, session.ErrFoldFenced
	}
	return s.memoryStore.AdmitRequest(ctx, a)
}

func TestRepetitionSurvivesFoldReprojection(t *testing.T) {
	store := &repetitionFoldStore{probeHistory: &probeHistory{memoryStore: envStore("fenced")}}
	from := store.exchange("read_file", "old source")
	store.marks = session.ContextState{Revision: 1, Folds: []session.ContextMark{{Revision: 1, Kind: "fold", From: from, Through: from + 1, Anchor: "old fold"}}}
	store.messages = append(store.messages, protocol.Message{Role: "user", Content: "continue"})
	p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("a"), shellCall("b"), shellCall("c"), answerOf("done")}}
	result, err := (&Loop{Store: store, Models: testModels(p), Tools: fakeTools{}}).Run(t.Context(), store.state.ID, Options{Session: testRef, Interactive: true, Resumed: true})
	if err != nil || result.Final != "done" || !store.fenced || len(p.seen) != 4 || repetitionNotices(store.messages) != 1 || repetitionNotices(p.seen[3].Messages) != 1 {
		t.Fatalf("fold reprojection: fenced=%t requests=%d notices=%d err=%v", store.fenced, len(p.seen), repetitionNotices(store.messages), err)
	}
	for _, msg := range p.seen[3].Messages {
		if msg.Content == "old fold" || msg.Content == "old source" {
			t.Fatal("withdrawn content reached the provider")
		}
	}
}

func TestRepetitionPreservesUnreadResultsAndOutputReserve(t *testing.T) {
	for _, limit := range []string{"window", "tokens", "cost", "refs"} {
		t.Run(limit, func(t *testing.T) {
			store := newState("room")
			p := &scriptedProvider{}
			cand, m := holdModel(testRef, 12000)
			m.Client = p
			h := holdSim{t: t, run: &run{spend: &Spend{}}}
			h.row(store.messages[0])
			opts := Options{Session: testRef, Interactive: true, MaxTokens: m.Output}
			canonical := canonicalStepInput{SystemPrompt: "solve", State: protocol.Message{Role: "user", Content: "goal"}}
			project := func() candidateProjection {
				return h.must(projectCandidate(h.run, cand, m, opts, canonical, h.transcript, noRepair, -1))
			}
			var batch toolBatchDigest
			advance := func(proj candidateProjection) {
				h.answer(testRef, proj, 500, protocol.Echo{})
				pair := h.transcript[len(h.transcript)-2:]
				store.messages = append(store.messages, pair[0].Msg, pair[1].Msg)
				batch.add(pair[0].Msg.ToolCalls[0], nil, protocol.ToolResult{OK: true, Content: pair[1].Msg.Content})
				h.repetition.settle(&batch)
			}
			for range 3 {
				advance(project())
			}
			p.responses = []protocol.ProviderResponse{toolStep(call(fmt.Sprint("c", h.seq), "read_file", `{}`)), answerOf("done")}
			base := project()
			switch limit {
			case "window":
				// The last pair fits, but making a hint the newest group would evict it.
				h.transcriptCap = map[config.ModelRef]int{testRef: base.Window.Costs[0]}
			case "tokens":
				opts.Budget.TokenBudget = int64(base.Window.Tokens + base.Budget.Output)
			case "cost":
				m.Price = &config.Cost{Input: 1, Output: 1}
				opts.Budget.CostLimitUSD = float64(base.Window.Tokens+base.Budget.Output+1) / 1e6
			case "refs":
				modelRefs, err := EncodeEnvelopeModelRef(testRef)
				if err != nil {
					t.Fatal(err)
				}
				fixed := requestRefs(modelRefs, opts, base.SentLayers, base.Mode, 0, nil)
				for i := range session.MaxEnvelopeRefs - len(fixed) {
					canonical.StateRefs = append(canonical.StateRefs, fmt.Sprintf("v:note:n%d", i))
				}
			}
			loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: m}, Health: NewHealth(nil)}
			var decisions []Decision
			usage := &protocol.Usage{}
			fourth, cause := loop.send(t.Context(), "room", "goal", 4, opts, 0, []Candidate{cand}, h.run, canonical, 4, usage, &decisions)
			if cause != nil || len(p.seen) != 1 {
				t.Fatalf("affordable request lost: cause=%v requests=%d", cause, len(p.seen))
			}
			req := p.seen[0]
			last := req.Messages[len(req.Messages)-1]
			want := store.messages[len(store.messages)-1]
			if last.Role != "tool" || last.ToolCallID != want.ToolCallID || last.Content != want.Content || repetitionNotices(req.Messages) != 0 || req.MaxTokens != m.Output {
				t.Fatalf("request lost results or reserve: last=%s/%s notices=%d reserve=%d", last.Role, last.ToolCallID, repetitionNotices(req.Messages), req.MaxTokens)
			}
			if limit == "refs" && (len(store.requests) != 1 || len(store.requests[0].Refs) != session.MaxEnvelopeRefs) {
				t.Fatal("dropping advice displaced a reference or sent an extra request")
			}
			// Settle the fourth identical batch, then lift the constraint. No
			// attempt at projection or admission could have consumed the advice.
			advance(candidateProjection{Window: fourth.Window, Tools: fourth.sentTools})
			h.transcriptCap, canonical.StateRefs, opts.Budget = nil, nil, config.Budget{}
			_, cause = loop.send(t.Context(), "room", "goal", 5, opts, 0, []Candidate{cand}, h.run, canonical, 5, usage, &decisions)
			if cause != nil || len(p.seen) != 2 || repetitionNotices(p.seen[1].Messages) != 1 {
				t.Fatalf("missing advice after capacity returned: requests=%d cause=%v", len(p.seen), cause)
			}
		})
	}
}

func TestRepetitionDefersToLateSteer(t *testing.T) {
	store := &steerTestStore{memoryStore: envStore("steering")}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("a"), shellCall("b"), shellCall("c"), answerOf("done")}}
	loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, DebugBoundary: func(_ context.Context, b DebugBoundary) error {
		if b.Event == "BeforeModelCall" && b.Step == 4 {
			store.enqueueSteer("steering", "do something else")
		}
		return nil
	}}
	result, err := loop.Run(t.Context(), "steering", Options{Session: testRef, Interactive: true})
	if err != nil || result.Final != "done" || len(p.seen) != 4 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	ms := p.seen[3].Messages
	if ms[len(ms)-1].Origin != protocol.OriginSteer || repetitionNotices(ms) != 0 || repetitionNotices(store.messages) != 0 {
		t.Fatalf("hint survived a new instruction: %+v", ms)
	}
}

func TestRepetitionDefersToRacedTaskNotice(t *testing.T) {
	store := &advancingStore{memoryStore: newState("notice")}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("a"), shellCall("b"), shellCall("c"), answerOf("done")}}
	loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, DebugBoundary: func(_ context.Context, b DebugBoundary) error {
		if b.Event == "BeforeModelCall" && b.Step == 4 {
			store.first = -1 // inject a completed job during admission, after inputs were read
		}
		return nil
	}}
	result, err := loop.Run(t.Context(), "notice", Options{Session: testRef, Interactive: true})
	if err != nil || result.Final != "done" || len(p.seen) != 4 || store.notices != 1 {
		t.Fatalf("unexpected retry: result=%+v requests=%d notices=%d err=%v", result, len(p.seen), store.notices, err)
	}
	ms := p.seen[3].Messages
	if ms[len(ms)-1].Origin != protocol.OriginRuntimeNotice || repetitionNotices(ms) != 0 || repetitionNotices(store.messages) != 0 {
		t.Fatalf("hint survived a new task notice: %+v", ms)
	}
}

func TestRepetitionEmptyRetryRecordsOnlyAnsweredAdvice(t *testing.T) {
	store := newState("retry")
	p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("a"), shellCall("b"), shellCall("c"), answerOf(""), answerOf("done")}}
	loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}
	result, err := loop.Run(t.Context(), "retry", Options{Session: testRef, Interactive: true})
	if err != nil || result.Final != "done" || len(p.seen) != 5 {
		t.Fatalf("retry: result=%+v requests=%d err=%v", result, len(p.seen), err)
	}
	if !sameRetryInput(p.seen[3], p.seen[4]) || repetitionNotices(p.seen[4].Messages) != 1 || repetitionNotices(store.messages) != 1 {
		t.Fatal("empty retry duplicated or lost the reminder")
	}
}

func TestInteractiveLongRunAndProgressBreakRepetition(t *testing.T) {
	for _, scenario := range []string{"changing output", "edits", "new input", "job_wait", "wait_subagent", "lease decision", "worker message", "retry then success"} {
		t.Run(scenario, func(t *testing.T) {
			store := newState("progress")
			name, last := "bash", 5
			switch scenario {
			case "changing output":
				last = 30
			case "job_wait", "wait_subagent":
				name = scenario
			case "lease decision":
				name = jobWaitTool
			case "worker message":
				name = toolWaitSubagent
			case "retry then success":
				last = 3
			}
			p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if scenario == "new input" {
					brief := "inspect again after refresh"
					if n == 3 {
						store.queue(taskstate.Edit{Brief: &brief})
					}
					if n == 4 && !strings.Contains(taskBlock(req), brief) {
						t.Error("new input did not reach the next request")
					}
				}
				if n > last {
					return answer("finished"), nil
				}
				return toolStep(call(fmt.Sprint(n), name, `{"command":"check"}`)), nil
			}}
			tools := specTools{names: []string{name}, scriptTools: &scriptTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
				out := protocol.ToolResult{OK: true, Content: `{}`}
				switch scenario {
				case "changing output":
					out.Content = fmt.Sprintf(`{"durationNanos":7,"stdout":"line %d"}`, p.n)
				case "edits":
					out.MutatesWorkspace = p.n == 3
				case "job_wait", "wait_subagent":
					out.Content = `{"timedOut":true}`
				case "lease decision":
					out.Content = `{"timedOut":false,"leaseDecisionJobId":"job-1"}`
				case "worker message":
					out.Content = `{"timedOut":false,"messagePending":true,"node":{"active":true}}`
				case "retry then success":
					out.OK = p.n == 3
				}
				return out, nil
			}}}
			result, err := (&Loop{Models: testModels(p), Store: store, Tools: tools}).Run(t.Context(), "progress", Options{Session: testRef, Interactive: true})
			if err != nil || result.Final != "finished" || tools.executed != last || p.n != last+1 || repetitionNotices(store.messages) != 0 {
				t.Fatalf("result=%+v requests=%d tools=%d notices=%d err=%v", result, p.n, tools.executed, repetitionNotices(store.messages), err)
			}
		})
	}
}

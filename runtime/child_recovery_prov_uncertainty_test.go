package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func childUncertaintyConfig(budgetJSON string, priced bool) string {
	costBlock := ""
	if priced {
		costBlock = `,"cost":{"input":1.0,"output":2.0,"cacheRead":0.1,"cacheWrite":1.25}`
	}
	return fmt.Sprintf(`{
		"model":"test/b0",
		"execution":{"retry":{"disabled":true},"budget":%s},
		"agents":{"explore":{"models":[{"model":"test/b0"}]}},
		"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{
			"b0":{"modelID":"b0","limit":{"context":128000,"output":4096}%s}
		}}}
	}`, budgetJSON, costBlock)
}

type childUncertaintyProvider struct {
	calls atomic.Int32
	fn    func(call int, req protocol.ProviderRequest) (protocol.ProviderResponse, error)
}

func (p *childUncertaintyProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	n := int(p.calls.Add(1))
	return p.fn(n, req)
}

func (p *childUncertaintyProvider) Model() string { return "b0" }

// CORE-V8-PROV-D3-01: a sent transport failure on a priced model sets
// UncertainUsageRequests=1 while leaving UnknownCostRequests=0. Persisting
// UncertainUsage ensures ChildResume and ParentRecoveryPlan honor the same
// hard-budget fence across recovery boundaries as intra-run admission.
func TestChildRecoveryHardBudgetBlocksSentFailureOnPricedModel(t *testing.T) {
	for _, tc := range []struct {
		name       string
		budgetJSON string
	}{
		{name: "token_budget", budgetJSON: `{"tokenBudget":50000}`},
		{name: "cost_limit", budgetJSON: `{"costLimitUsd":10.0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			useGlobalConfig(t, childUncertaintyConfig(tc.budgetJSON, true))
			root, _ := taskRepo(t)
			e, runs := openTaskEngine(t, root)
			defer func() { runs.Close(); _ = e.Close() }()

			p := &childUncertaintyProvider{fn: func(call int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if call == 1 {
					return protocol.ProviderResponse{}, &protocol.ProviderError{
						Class:  protocol.ClassAvailability,
						Status: 503,
						Err:    errors.New("upstream unavailable after send"),
					}
				}
				return finalResponse("bypassed hard budget"), nil
			}}
			parent := newParentSession(t, e, p)
			ctrl := subagentController{supervisor: runs, parentID: parent}
			child := recoveryReadChild(t, &ctrl, "check workspace")
			waitInactive(t, runs, child)

			before, err := e.store.Get(ctx, child)
			if err != nil || before.Status != "interrupted" || sessionErrorFields(t, e, child)["kind"] != "provider:availability" {
				t.Fatalf("first run: status=%s errJSON=%s calls=%d err=%v", before.Status, before.Error, p.calls.Load(), err)
			}
			if p.calls.Load() != 1 {
				t.Fatalf("expected 1 outbound call in run 1, got %d", p.calls.Load())
			}

			plan, err := e.store.ParentRecoveryPlan(ctx, parent, "")
			if err != nil || len(plan) != 1 || plan[0].SessionID != child || plan[0].Reason != "budget_or_authorization" {
				t.Errorf("ParentRecoveryPlan=%+v err=%v, want reason=budget_or_authorization", plan, err)
			}

			cmd := ChildRecoveryCommand{
				CommandID: "resume-" + tc.name,
				ParentID:  parent,
				ChildID:   child,
				RunID:     before.CurrentRunID,
				Epoch:     before.RunEpoch,
				Action:    ChildResume,
			}
			got, err := runs.RecoverNativeChild(ctx, cmd)
			if !errors.Is(err, session.ErrRecoveryLimit) || got != (ChildRecoveryResult{}) {
				waitInactive(t, runs, child)
				t.Fatalf("RecoverNativeChild admitted resume after uncertain sent failure: res=%+v err=%v calls=%d", got, err, p.calls.Load())
			}
			if p.calls.Load() != 1 {
				t.Fatalf("refused resume dispatched provider calls=%d, want 1", p.calls.Load())
			}
		})
	}
}

// CORE-V8-PROV-D3-01: when an answered tool call on a priced model omits usage,
// step 2 halts with budget:tokens / budget:cost (zero fault debit in D3).
// ChildResume must refuse instead of resetting UncertainUsageRequests to 0 and
// allowing repeated zero-fault resumptions under the same hard budget.
func TestChildRecoveryHardBudgetBlocksUncertainAnsweredUsageZeroFaultLoop(t *testing.T) {
	for _, tc := range []struct {
		name       string
		budgetJSON string
		wantKind   string
	}{
		{name: "token_budget_absent_usage", budgetJSON: `{"tokenBudget":50000}`, wantKind: agent.KindBudgetTokens},
		{name: "cost_limit_absent_usage", budgetJSON: `{"costLimitUsd":10.0}`, wantKind: agent.KindBudgetCost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			useGlobalConfig(t, childUncertaintyConfig(tc.budgetJSON, true))
			root, _ := taskRepo(t)
			e, runs := openTaskEngine(t, root)
			defer func() { runs.Close(); _ = e.Close() }()

			p := &childUncertaintyProvider{fn: func(call int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if call == 1 {
					// Answered tool call with completely absent usage on a priced model:
					// UncertainUsageRequests=1, UnknownCostRequests=0.
					return toolCallResponse("read-1", "list_dir", `{"path":"."}`), nil
				}
				return finalResponse("bypassed zero-fault budget fence"), nil
			}}
			parent := newParentSession(t, e, p)
			ctrl := subagentController{supervisor: runs, parentID: parent}
			child := recoveryReadChild(t, &ctrl, "list workspace")
			waitInactive(t, runs, child)

			before, err := e.store.Get(ctx, child)
			if err != nil || before.Status != "interrupted" || sessionErrorFields(t, e, child)["kind"] != tc.wantKind {
				t.Fatalf("first run: status=%s errJSON=%s calls=%d err=%v, want %s", before.Status, before.Error, p.calls.Load(), err, tc.wantKind)
			}
			if p.calls.Load() != 1 {
				t.Fatalf("expected 1 outbound call before step-2 fence, got %d", p.calls.Load())
			}

			plan, err := e.store.ParentRecoveryPlan(ctx, parent, "")
			if err != nil || len(plan) != 1 || plan[0].SessionID != child || plan[0].Reason != "budget_or_authorization" {
				t.Errorf("ParentRecoveryPlan=%+v err=%v, want reason=budget_or_authorization", plan, err)
			}

			cmd := ChildRecoveryCommand{
				CommandID: "resume-" + tc.name,
				ParentID:  parent,
				ChildID:   child,
				RunID:     before.CurrentRunID,
				Epoch:     before.RunEpoch,
				Action:    ChildResume,
			}
			got, err := runs.RecoverNativeChild(ctx, cmd)
			if !errors.Is(err, session.ErrRecoveryLimit) || got != (ChildRecoveryResult{}) {
				waitInactive(t, runs, child)
				t.Fatalf("RecoverNativeChild allowed zero-fault resume loop: res=%+v err=%v calls=%d", got, err, p.calls.Load())
			}
			if p.calls.Load() != 1 {
				t.Fatalf("refused resume dispatched provider calls=%d, want 1", p.calls.Load())
			}
		})
	}
}

// Preserves CM-F03 Binding B (price-only uncertainty blocks CostLimitUSD only,
// not TokenBudget-only) and ensures children without TokenBudget/CostLimitUSD
// remain resumable after uncertain usage.
func TestChildRecoveryPreservesPriceOnlyAndUncappedSemantics(t *testing.T) {
	t.Run("unpriced_complete_usage_admits_token_budget_only", func(t *testing.T) {
		ctx := context.Background()
		useGlobalConfig(t, childUncertaintyConfig(`{"tokenBudget":50000}`, false))
		root, _ := taskRepo(t)
		e, runs := openTaskEngine(t, root)
		defer func() { runs.Close(); _ = e.Close() }()

		completeUsage := protocol.Usage{
			PromptTokens:     120,
			CompletionTokens: 30,
			TotalTokens:      150,
			InputUsage: &protocol.InputUsage{
				Ordinary:           protocol.TokenBucket{Tokens: 120, Known: 1},
				Read:               protocol.TokenBucket{Known: 1},
				WriteNotApplicable: 1,
				CompleteInputs:     1,
				CompleteOutputs:    1,
			},
		}
		p := &childUncertaintyProvider{fn: func(call int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if call == 1 {
				resp := toolCallResponse("read-1", "list_dir", `{"path":"."}`)
				resp.Usage = completeUsage
				return resp, nil
			}
			resp := finalResponse("completed with known tokens")
			resp.Usage = completeUsage
			return resp, nil
		}}
		parent := newParentSession(t, e, p)
		ctrl := subagentController{supervisor: runs, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
		child := recoveryReadChild(t, &ctrl, "list workspace")
		waitInactive(t, runs, child)

		before, err := e.store.Get(ctx, child)
		if err != nil || before.Status != "interrupted" || sessionErrorFields(t, e, child)["kind"] != "max_steps" {
			t.Fatalf("first run: status=%s errJSON=%s err=%v", before.Status, before.Error, err)
		}

		plan, err := e.store.ParentRecoveryPlan(ctx, parent, "")
		if err != nil || len(plan) != 1 || plan[0].Reason != "candidate" || plan[0].Resources == nil || plan[0].Resources.TokenBudget != 50000-150 {
			t.Fatalf("ParentRecoveryPlan=%+v err=%v, want candidate with TokenBudget=%d", plan, err, 50000-150)
		}

		cmd := ChildRecoveryCommand{
			CommandID: "resume-unpriced-token-only",
			ParentID:  parent,
			ChildID:   child,
			RunID:     before.CurrentRunID,
			Epoch:     before.RunEpoch,
			Action:    ChildResume,
		}
		got, err := runs.RecoverNativeChild(ctx, cmd)
		if err != nil || got.Epoch != before.RunEpoch+1 {
			t.Fatalf("expected unpriced complete-usage child to resume under TokenBudget-only: res=%+v err=%v", got, err)
		}
		waitInactive(t, runs, child)
		after, err := e.store.Get(ctx, child)
		if err != nil || after.Status != "completed" || p.calls.Load() != 2 {
			t.Fatalf("resumed child did not complete: status=%s calls=%d err=%v", after.Status, p.calls.Load(), err)
		}
	})

	t.Run("uncapped_uncertain_usage_still_resumes", func(t *testing.T) {
		ctx := context.Background()
		useGlobalConfig(t, childUncertaintyConfig(`{"maxModelRequests":4}`, true))
		root, _ := taskRepo(t)
		e, runs := openTaskEngine(t, root)
		defer func() { runs.Close(); _ = e.Close() }()

		p := &childUncertaintyProvider{fn: func(call int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if call == 1 {
				// Absent usage sets UncertainUsageRequests=1, which must not block
				// children that have neither TokenBudget nor CostLimitUSD.
				return toolCallResponse("read-1", "list_dir", `{"path":"."}`), nil
			}
			return finalResponse("recovered"), nil
		}}
		parent := newParentSession(t, e, p)
		ctrl := subagentController{supervisor: runs, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
		child := recoveryReadChild(t, &ctrl, "list workspace")
		waitInactive(t, runs, child)

		before, err := e.store.Get(ctx, child)
		if err != nil || before.Status != "interrupted" || sessionErrorFields(t, e, child)["kind"] != "max_steps" {
			t.Fatalf("first run: status=%s errJSON=%s err=%v", before.Status, before.Error, err)
		}

		plan, err := e.store.ParentRecoveryPlan(ctx, parent, "")
		if err != nil || len(plan) != 1 || plan[0].Reason != "candidate" || plan[0].Resources == nil || plan[0].Resources.MaxModelRequests != 3 {
			t.Fatalf("ParentRecoveryPlan=%+v err=%v, want candidate with MaxModelRequests=3", plan, err)
		}

		cmd := ChildRecoveryCommand{
			CommandID: "resume-uncapped",
			ParentID:  parent,
			ChildID:   child,
			RunID:     before.CurrentRunID,
			Epoch:     before.RunEpoch,
			Action:    ChildResume,
		}
		got, err := runs.RecoverNativeChild(ctx, cmd)
		if err != nil || got.FaultDebit || got.Epoch != before.RunEpoch+1 {
			t.Fatalf("expected uncapped child to resume: res=%+v err=%v", got, err)
		}
		waitInactive(t, runs, child)
		after, err := e.store.Get(ctx, child)
		if err != nil || after.Status != "completed" || p.calls.Load() != 2 {
			t.Fatalf("resumed uncapped child did not complete: status=%s calls=%d err=%v", after.Status, p.calls.Load(), err)
		}
	})
}

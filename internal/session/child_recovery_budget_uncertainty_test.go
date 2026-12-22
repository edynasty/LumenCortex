package session

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

// CORE-V8-PROV-D3-01: verify exact separation between UncertainUsage (fences both
// TokenBudget and CostLimitUSD) and Unpriced (price-only; fences CostLimitUSD only)
// across AdmitChildRecovery and ParentRecoveryPlan.
func TestChildRecoveryBudgetUncertaintyMatrix(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		budget    config.Budget
		spend     ChildSpend
		wantAdmit bool
	}{
		{
			name:      "uncertain_usage_blocks_token_budget",
			budget:    config.Budget{TokenBudget: 10000},
			spend:     ChildSpend{Requests: 1, Tokens: 100, Cost: 0.01, Unpriced: 0, UncertainUsage: 1},
			wantAdmit: false,
		},
		{
			name:      "uncertain_usage_blocks_cost_limit",
			budget:    config.Budget{CostLimitUSD: 5.0},
			spend:     ChildSpend{Requests: 1, Tokens: 100, Cost: 0.01, Unpriced: 0, UncertainUsage: 1},
			wantAdmit: false,
		},
		{
			name:      "uncertain_usage_blocks_both_limits",
			budget:    config.Budget{TokenBudget: 10000, CostLimitUSD: 5.0},
			spend:     ChildSpend{Requests: 1, Tokens: 100, Cost: 0.01, Unpriced: 0, UncertainUsage: 1},
			wantAdmit: false,
		},
		{
			name:      "uncertain_usage_allows_request_limit_only",
			budget:    config.Budget{MaxModelRequests: 4},
			spend:     ChildSpend{Requests: 1, Tokens: 100, Cost: 0.01, Unpriced: 0, UncertainUsage: 1},
			wantAdmit: true,
		},
		{
			name:      "price_only_unpriced_allows_token_budget_only",
			budget:    config.Budget{TokenBudget: 10000},
			spend:     ChildSpend{Requests: 1, Tokens: 250, Cost: 0, Unpriced: 1, UncertainUsage: 0},
			wantAdmit: true,
		},
		{
			name:      "price_only_unpriced_blocks_cost_limit",
			budget:    config.Budget{CostLimitUSD: 5.0},
			spend:     ChildSpend{Requests: 1, Tokens: 250, Cost: 0, Unpriced: 1, UncertainUsage: 0},
			wantAdmit: false,
		},
		{
			name:      "price_only_unpriced_blocks_when_both_limits_active",
			budget:    config.Budget{TokenBudget: 10000, CostLimitUSD: 5.0},
			spend:     ChildSpend{Requests: 1, Tokens: 250, Cost: 0, Unpriced: 1, UncertainUsage: 0},
			wantAdmit: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, c := recoveryTree(t, tc.budget, nil)
			if err := s.RecordChildSpend(ctx, RunOwner{c.ChildID, c.RunID, c.Epoch}, tc.spend); err != nil {
				t.Fatal(err)
			}

			plan, err := s.ParentRecoveryPlan(ctx, c.ParentID, "")
			if err != nil || len(plan) != 1 || plan[0].SessionID != c.ChildID {
				t.Fatalf("ParentRecoveryPlan=%+v err=%v", plan, err)
			}
			wantReason := "budget_or_authorization"
			if tc.wantAdmit {
				wantReason = "candidate"
			}
			if plan[0].Reason != wantReason {
				t.Fatalf("ParentRecoveryPlan reason=%q, want %q (entry=%+v)", plan[0].Reason, wantReason, plan[0])
			}

			_, rem, err := s.AdmitChildRecovery(WithHostRecovery(ctx, c), c, "run2")
			if tc.wantAdmit {
				if err != nil {
					t.Fatalf("AdmitChildRecovery refused valid resume: %v", err)
				}
				if tc.budget.TokenBudget > 0 && rem.TokenBudget != tc.budget.TokenBudget-tc.spend.Tokens {
					t.Fatalf("remaining TokenBudget=%d, want %d", rem.TokenBudget, tc.budget.TokenBudget-tc.spend.Tokens)
				}
				if tc.budget.MaxModelRequests > 0 && rem.MaxModelRequests != tc.budget.MaxModelRequests-tc.spend.Requests {
					t.Fatalf("remaining MaxModelRequests=%d, want %d", rem.MaxModelRequests, tc.budget.MaxModelRequests-tc.spend.Requests)
				}
				return
			}
			if !errors.Is(err, ErrRecoveryLimit) {
				t.Fatalf("AdmitChildRecovery err=%v, want ErrRecoveryLimit", err)
			}
		})
	}
}

func TestChildRecoveryPreSendRefusalPreservesBudget(t *testing.T) {
	ctx := context.Background()
	budget := config.Budget{MaxModelRequests: 1, TokenBudget: 10000, CostLimitUSD: 2}
	s, c := recoveryTree(t, budget, nil)
	a := mainAdmission(c.ChildID, "not-sent")
	a.RunID = c.RunID
	admit(t, s, a)
	if err := s.SettleRequest(ctx, a.RequestID, Settlement{To: RequestFailed, Reason: "provider_error"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordChildSpend(ctx, RunOwner{c.ChildID, c.RunID, c.Epoch}, ChildSpend{}); err != nil {
		t.Fatal(err)
	}

	plan, err := s.NativeChildRecoveryPlan(ctx, c.ParentID, "")
	if err != nil || len(plan) != 1 || plan[0].Subject == nil || plan[0].Resources == nil || *plan[0].Resources != budget {
		t.Fatalf("pre-send refusal changed the recovery plan: %+v, %v", plan, err)
	}
	bound := WithRecoveryRevision(WithHostRecovery(ctx, c), c, plan[0].Subject.Revision)
	admission, remaining, err := s.AdmitChildRecovery(bound, c, "next")
	if err != nil || remaining != budget {
		t.Fatalf("remaining budget = %+v, want %+v, err=%v", remaining, budget, err)
	}
	row, _, err := s.BeginRun(bound, c.ChildID, RunStart{RunID: "next", Admission: &admission, Recovery: &c})
	if err != nil || row.RunEpoch != c.Epoch+1 {
		t.Fatalf("resume after local refusal: epoch=%d, err=%v", row.RunEpoch, err)
	}
}

// Verify AuthorizeChildRecovery and multi-Run summation also honor UncertainUsage.
func TestChildRecoveryUncertaintyBlocksGrantAndMultiRunSum(t *testing.T) {
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{TokenBudget: 10000}, nil)
	// Run 1: clean spend (no uncertainty) -> resumes cleanly.
	if err := s.RecordChildSpend(ctx, RunOwner{c.ChildID, c.RunID, c.Epoch}, ChildSpend{Requests: 1, Tokens: 100, UncertainUsage: 0}); err != nil {
		t.Fatal(err)
	}
	// Exhaust all 5 ordinary fault recoveries cleanly across runs 2..6.
	for n := 1; n <= DefaultChildFaultRecoveries; n++ {
		nextRun := fmt.Sprintf("run-%d", n+1)
		c.CommandID = fmt.Sprintf("cmd-%d", n)
		row, err := recoveryBegin(t, s, c, nextRun)
		if err != nil {
			t.Fatalf("clean recovery %d failed: %v", n, err)
		}
		// Final run records uncertain usage before reconciliation.
		unc := 0
		if n == DefaultChildFaultRecoveries {
			unc = 1
		}
		if err := s.RecordChildSpend(ctx, RunOwner{c.ChildID, nextRun, row.RunEpoch}, ChildSpend{Requests: 1, Tokens: 100, UncertainUsage: unc}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReconcileNativeChild(ctx, c.ParentID, c.ChildID); err != nil {
			t.Fatal(err)
		}
		c.RunID, c.Epoch = nextRun, row.RunEpoch
	}

	// Fault allowance is now 0, and run-6 recorded UncertainUsage=1.
	// AuthorizeChildRecovery must still refuse with ErrRecoveryLimit rather than
	// issuing a grant for an uncertain hard-budget child.
	c.CommandID = "grant-after-uncertain"
	if err := s.AuthorizeChildRecovery(WithHostRecovery(ctx, c), c, ""); !errors.Is(err, ErrRecoveryLimit) {
		t.Fatalf("AuthorizeChildRecovery err=%v, want ErrRecoveryLimit", err)
	}
}

// Verify pre-0033 legacy child_run_spend rows (upgraded with uncertain_usage = 0,
// requests == envelope count) are still fenced under TokenBudget/CostLimitUSD when
// the run left a request_envelopes row in state='unknown', while MaxModelRequests-only
// remains resumable.
func TestChildRecoveryLegacyUnknownEnvelopeFencesHardBudgets(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		budget    config.Budget
		wantAdmit bool
	}{
		{name: "token_budget_blocked", budget: config.Budget{TokenBudget: 10000}, wantAdmit: false},
		{name: "cost_limit_blocked", budget: config.Budget{CostLimitUSD: 5.0}, wantAdmit: false},
		{name: "request_limit_only_allowed", budget: config.Budget{MaxModelRequests: 4}, wantAdmit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := recoveryTree(t, tc.budget, nil)
			a := mainAdmission(c.ChildID, "legacy-unk")
			a.RunID = c.RunID
			admit(t, s, a)
			if err := s.SettleRequest(ctx, a.RequestID, Settlement{To: RequestUnknown, Reason: "provider_error"}); err != nil {
				t.Fatal(err)
			}
			// Simulate a pre-0033 row: requests matches envelope count, unpriced=0, uncertain_usage=0.
			if err := s.RecordChildSpend(ctx, RunOwner{c.ChildID, c.RunID, c.Epoch}, ChildSpend{Requests: 1, Tokens: 100, Cost: 0.01, Unpriced: 0, UncertainUsage: 0}); err != nil {
				t.Fatal(err)
			}
			_, err := recoveryBegin(t, s, c, "run2")
			if tc.wantAdmit {
				if err != nil {
					t.Fatalf("MaxModelRequests-only resume refused: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrRecoveryLimit) {
				t.Fatalf("legacy unknown-envelope resume err=%v, want ErrRecoveryLimit", err)
			}
		})
	}
}

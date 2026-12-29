package agent

import (
	"errors"
	"fmt"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

// ErrBudgetExhausted is the error of a run its budget stopped (ADR-0019 §6).
var ErrBudgetExhausted = errors.New("run budget exhausted")

// Spend is what one run used against its budget (ADR-0019 §6). Known tokens come from provider
// usage; estimates fill missing or incomplete usage. KnownCostUSD and EstimatedCostUSD are catalog
// list-price estimates (Plane 3a), never upstream ActualCostUSD (Plane 3c). Unpriced or missing-tariff
// requests increment UnknownCostRequests (cost-limit fence only), while failed sent/ambiguous attempts
// and incomplete/errant usage increment UncertainUsageRequests (fencing both TokenBudget and CostLimitUSD
// for subsequent admission).
type Spend struct {
	ToolCalls              int     `json:"toolCalls"`
	ModelRequests          int     `json:"modelRequests"`
	KnownTokens            int64   `json:"knownTokens"`
	EstimatedTokens        int64   `json:"estimatedTokens"`
	KnownCostUSD           float64 `json:"knownCostUsd"`
	EstimatedCostUSD       float64 `json:"estimatedCostUsd"`
	UnknownCostRequests    int     `json:"unknownCostRequests"`
	UncertainUsageRequests int     `json:"uncertainUsageRequests,omitempty"`
	// warned: budget.warning was reported for this run.
	warned bool
}

func (s *Spend) tokens() int64 { return s.KnownTokens + s.EstimatedTokens }

func (s *Spend) cost() float64 { return s.KnownCostUSD + s.EstimatedCostUSD }

// toolRoom is the tool calls the budget still admits, or -1 for no limit.
func (s *Spend) toolRoom(b config.Budget) int {
	if b.MaxToolCalls <= 0 {
		return -1
	}
	return max(0, b.MaxToolCalls-s.ToolCalls)
}

// reserveTool checks and charges one call under exclusive ownership. Loop.Run
// dispatches serially, callbackDispatcher.Call holds mu, and close drains the
// dispatcher before the loop resumes. A stored call is not a reservation.
func (s *Spend) reserveTool(b config.Budget) bool {
	if s.toolRoom(b) == 0 {
		return false
	}
	s.ToolCalls++
	return true
}

const toolBudgetExhaustedFormat = "tool budget exhausted: the run used all %d tool calls"

// admitTools is the exit of a run whose budget admits no further tool call. It is checked before the
// next model request: the reply could only ask for tools the run may not execute.
func (s *Spend) admitTools(b config.Budget) *ExitCause {
	if s.toolRoom(b) != 0 {
		return nil
	}
	return budgetExit(KindBudgetToolCalls, toolBudgetExhaustedFormat, s.ToolCalls)
}

// admitRequest is the exit of a run whose budget does not admit a request of input estimated tokens to
// m, or nil. The request's output is not known before it is sent, so a sent request may overshoot the
// token and cost limits by its reply. Any prior usage-uncertain request blocks subsequent admission
// under active TokenBudget or CostLimitUSD; price-only uncertainty blocks only CostLimitUSD.
func (s *Spend) admitRequest(b config.Budget, m Model, input int) *ExitCause {
	if b.MaxModelRequests > 0 && s.ModelRequests >= b.MaxModelRequests {
		return budgetExit(KindBudgetModelRequests, "the run sent %d model requests, its limit", s.ModelRequests)
	}
	if b.TokenBudget > 0 {
		if s.UncertainUsageRequests > 0 {
			return budgetExit(KindBudgetTokens, "the run has %d request(s) with uncertain usage, so its token budget of %d cannot admit another request",
				s.UncertainUsageRequests, b.TokenBudget)
		}
		if s.tokens()+int64(input) > b.TokenBudget {
			return budgetExit(KindBudgetTokens, "the run used %d tokens (%d known, %d estimated) and the next request needs about %d more; the budget is %d",
				s.tokens(), s.KnownTokens, s.EstimatedTokens, input, b.TokenBudget)
		}
	}
	if b.CostLimitUSD > 0 {
		if m.Price == nil {
			return budgetExit(KindBudgetCost, "model %s has no configured cost, so the run's cost limit of $%.4f cannot admit it; set the model's cost or remove the limit",
				m.Ref, b.CostLimitUSD)
		}
		if s.UncertainUsageRequests > 0 {
			return budgetExit(KindBudgetCost, "the run has %d request(s) with uncertain usage, so its cost limit of $%.4f cannot admit another request",
				s.UncertainUsageRequests, b.CostLimitUSD)
		}
		if s.UnknownCostRequests > 0 {
			return budgetExit(KindBudgetCost, "the run has %d request(s) with unknown cost, so its cost limit of $%.4f cannot admit another request",
				s.UnknownCostRequests, b.CostLimitUSD)
		}
		next := float64(input) * m.Price.MaxInputRate() / 1e6
		if s.cost()+next > b.CostLimitUSD {
			return budgetExit(KindBudgetCost, "the run cost $%.4f ($%.4f known, $%.4f estimated) and the next request's input costs about $%.4f; the limit is $%.4f",
				s.cost(), s.KnownCostUSD, s.EstimatedCostUSD, next, b.CostLimitUSD)
		}
	}
	return nil
}

func isUsageUncertain(usage protocol.Usage) bool {
	b := usage.InputUsage
	return b == nil || b.CompleteInputs == 0 || b.CompleteOutputs == 0 || config.HasErrantUsage(b)
}

func isCostUnknown(price *config.Cost, usage protocol.Usage) bool {
	if price == nil {
		return true
	}
	b := usage.InputUsage
	if b == nil {
		return false
	}
	if b.Read.Tokens > 0 && price.CacheRead == nil {
		return true
	}
	if b.Write.Tokens > 0 && price.CacheWrite == nil {
		return true
	}
	if b.WriteNotApplicable == 0 && (b.Write.Known == 0 || b.Write.Invalid > 0) && price.CacheWrite == nil {
		return true
	}
	if b.Read.Known == 0 && price.CacheRead == nil {
		return true
	}
	return false
}

// record settles one answered request to m. input and output fill missing or incomplete usage.
func (s *Spend) record(m Model, usage protocol.Usage, input, output int) {
	s.ModelRequests++
	s.recordTokens(usage, input, output)
	if isUsageUncertain(usage) {
		s.UncertainUsageRequests++
	}
	if m.Price == nil {
		s.UnknownCostRequests++
		return
	}
	cost, exact := m.Price.PriceUsage(usage, input, output)
	if exact {
		s.KnownCostUSD += cost
	} else {
		s.EstimatedCostUSD += cost
	}
	if isCostUnknown(m.Price, usage) {
		s.UnknownCostRequests++
	}
}

// recordFailedSent settles one sent or delivery-ambiguous failed request. It always marks usage
// uncertainty so active hard TokenBudget or CostLimitUSD limits will not admit another request,
// while conservatively accounting local input and any observed output estimate.
func (s *Spend) recordFailedSent(m Model, input, observedOutput int) {
	s.ModelRequests++
	s.UncertainUsageRequests++
	in := max(int64(0), int64(input))
	out := max(int64(0), int64(observedOutput))
	s.EstimatedTokens += in + out
	if m.Price == nil {
		s.UnknownCostRequests++
		return
	}
	cost, _ := m.Price.PriceUsage(protocol.Usage{}, int(in), int(out))
	s.EstimatedCostUSD += cost
}

// recordReview settles one independent reviewer attempt through the same Spend policy used for
// normal model calls. Only ReviewAttemptPreSendRefused proves non-transmission; an empty RequestID
// with the zero-value ReviewAttemptAmbiguous settles fail-closed.
func (s *Spend) recordReview(reviewModel Model, reviewed verify.ReviewResult, reviewErr error, input int) (recorded bool, total int64) {
	if reviewed.AttemptState == verify.ReviewAttemptPreSendRefused {
		return false, 0
	}
	if reviewed.ModelResolved {
		actual := Model{Ref: config.ModelRef(reviewed.Model), Price: reviewed.ModelPrice}
		if reviewed.AttemptState == verify.ReviewAttemptAnswered {
			s.record(actual, reviewed.Usage, input, reviewed.ObservedOutputTokens)
			return true, max(reviewed.Usage.TotalTokens, reviewed.Usage.PromptTokens+reviewed.Usage.CompletionTokens)
		}
		if reviewed.Usage.TotalTokens > 0 || reviewed.Usage.PromptTokens > 0 || reviewed.Usage.CompletionTokens > 0 {
			s.ModelRequests++
			total = s.recordTokens(reviewed.Usage, input, reviewed.ObservedOutputTokens)
			s.UncertainUsageRequests++
			if actual.Price == nil {
				s.UnknownCostRequests++
			} else {
				cost, _ := actual.Price.PriceUsage(reviewed.Usage, input, reviewed.ObservedOutputTokens)
				s.EstimatedCostUSD += cost
				if isCostUnknown(actual.Price, reviewed.Usage) {
					s.UnknownCostRequests++
				}
			}
			return true, total
		}
		s.recordFailedSent(actual, input, reviewed.ObservedOutputTokens)
		if reviewed.CostUnpriced && actual.Price != nil {
			s.UnknownCostRequests++
		}
		return true, 0
	}
	// Custom/fake reviewer that did not resolve a catalog model price directly.
	s.ModelRequests++
	total = s.recordTokens(reviewed.Usage, input, reviewed.ObservedOutputTokens)
	if reviewed.AttemptState == verify.ReviewAttemptSent ||
		(reviewed.AttemptState == verify.ReviewAttemptAmbiguous && reviewErr != nil) ||
		isUsageUncertain(reviewed.Usage) {
		s.UncertainUsageRequests++
	}
	if reviewed.CostKnown {
		s.KnownCostUSD += reviewed.CostUSD
		if reviewed.CostUnpriced {
			s.UnknownCostRequests++
		}
	} else {
		if reviewed.CostUSD > 0 {
			s.EstimatedCostUSD += reviewed.CostUSD
		}
		if reviewed.CostUSD <= 0 || reviewed.CostUnpriced {
			s.UnknownCostRequests++
		}
	}
	_ = reviewModel
	return true, total
}

func (s *Spend) recordTokens(usage protocol.Usage, input, output int) int64 {
	in, out := usage.PromptTokens, usage.CompletionTokens
	reported := max(usage.TotalTokens, in+out)
	s.KnownTokens += reported
	b := usage.InputUsage
	if b == nil {
		if reported == 0 {
			s.EstimatedTokens += max(int64(0), int64(input)) + max(int64(0), int64(output))
		}
		return reported
	}
	errant := config.HasErrantUsage(b)
	pureTotalOnly := !errant && b.ReportedTotals > 0 &&
		b.CompleteInputs == 0 && b.CompleteOutputs == 0 && in == 0 && out == 0 && usage.TotalTokens > 0
	if pureTotalOnly {
		return reported
	}
	effIn, effOut := in, out
	if b.CompleteInputs == 0 || errant {
		effIn = max(effIn, int64(input))
	}
	if b.CompleteOutputs == 0 || errant {
		effOut = max(effOut, int64(output))
	}
	if delta := effIn + effOut - reported; delta > 0 {
		s.EstimatedTokens += delta
	}
	return reported
}

// warn reports, once per run, whether the cost warning is due: known and estimated cost reached it, or
// a request went to a model whose cost is unknown or whose usage was uncertain.
func (s *Spend) warn(b config.Budget) bool {
	if b.CostWarningUSD <= 0 || s.warned {
		return false
	}
	if s.cost() >= b.CostWarningUSD || s.UnknownCostRequests > 0 || s.UncertainUsageRequests > 0 {
		s.warned = true
		return true
	}
	return false
}

// budgetWarning reports budget.warning the first time the run's cost warning is due.
func (l *Loop) budgetWarning(sessionID string, step int64, b config.Budget, s *Spend) {
	if !s.warn(b) {
		return
	}
	data := s.view(b)
	data["step"] = step
	l.emit("budget.warning", sessionID, data)
}

// view is the spend and the limits it is measured against, for events and the diagnostics log.
func (s *Spend) view(b config.Budget) map[string]any {
	return map[string]any{
		"toolCalls": s.ToolCalls, "modelRequests": s.ModelRequests,
		"knownTokens": s.KnownTokens, "estimatedTokens": s.EstimatedTokens,
		"knownCostUsd": s.KnownCostUSD, "estimatedCostUsd": s.EstimatedCostUSD,
		"unknownCostRequests": s.UnknownCostRequests, "uncertainUsageRequests": s.UncertainUsageRequests,
		"budget": b,
	}
}

func budgetExit(kind, format string, args ...any) *ExitCause {
	return &ExitCause{Status: StatusInterrupted, Kind: kind, Err: fmt.Errorf("%w: "+format, append([]any{ErrBudgetExhausted}, args...)...)}
}

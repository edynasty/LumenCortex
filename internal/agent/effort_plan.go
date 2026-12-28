package agent

import (
	"fmt"
	"slices"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// wireEffortKey accepts semantic keys only, never arbitrary adapter text.
func wireEffortKey(client protocol.Provider, level config.Effort) string {
	enc, ok := client.(protocol.EffortEncoder)
	if !ok || !level.IsLevel() {
		return ""
	}
	key := enc.EffortEncoding(string(level))
	if config.ValidEffortEncoding(level, key) {
		return key
	}
	return ""
}

// WireEfforts intersects a route's catalog declaration with the actual adapter's faithful encodings.
func WireEfforts(client protocol.Provider, declared []config.Effort) []config.Effort {
	var out []config.Effort
	for _, level := range declared {
		if wireEffortKey(client, level) != "" && !slices.Contains(out, level) {
			out = append(out, level)
		}
	}
	return out
}

func (l *Loop) lockedFailover(opts Options) ([]config.ModelRef, error) {
	level := opts.Effort
	if !level.IsLevel() {
		return opts.Failover, nil
	}
	primary := l.Models[opts.Session]
	key := wireEffortKey(primary.Client, level)
	if key == "" || !slices.Contains(primary.Efforts, level) {
		return nil, fmt.Errorf("model %s cannot faithfully represent explicit effort %q (supported: %v)",
			opts.Session, level, WireEfforts(primary.Client, primary.Efforts))
	}
	var refs []config.ModelRef
	for _, ref := range opts.Failover {
		m := l.Models[ref]
		if slices.Contains(m.Efforts, level) && wireEffortKey(m.Client, level) == key {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

// effortPlanInput is what one request's reasoning effort and output are planned from.
type effortPlanInput struct {
	ref       config.ModelRef
	def       config.Effort
	override  config.Effort
	ceiling   config.Effort
	efforts   []config.Effort
	taskState int64
	// planner reports the output a legacy budget effort needs; nil, or a planner that reports no requirement
	// for "", leaves the request on the historical plan.
	planner protocol.EffortOutputPlanner
	// explicit is the run's max_tokens (0 for none); limit is the model's configured limit.output when limitSet.
	explicit int
	limit    int
	limitSet bool
	// reserve is the output the request starts from: OutputBudget(explicit, candidate).
	reserve int
	// maxTokens is what a request sends when its effort is not planned.
	maxTokens int
	// input is the request's estimated input tokens; budget, spend and price are the run's limits and usage.
	input  int
	budget config.Budget
	spend  *Spend
	price  *config.Cost
}

// effortInput keeps request admission and discretionary preflight on the same route policy.
func (s *Spend) effortInput(opts *Options, cand Candidate, m *Model, input int, taskState int64) effortPlanInput {
	def, ceiling := opts.EffortDefault, opts.EffortAutoCeiling
	if ce, ok := opts.CandidateEfforts[cand.Ref]; ok {
		def, ceiling = ce.Default, ce.AutoCeiling
	}
	// Only the caller or an explicit model limit sets max_tokens. The effective
	// default reserves capacity without setting the wire parameter (D4).
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 && m.OutputSet {
		maxTokens = m.Output
	}
	planner, _ := m.Client.(protocol.EffortOutputPlanner)
	return effortPlanInput{
		ref: cand.Ref, def: def, override: opts.Effort, ceiling: ceiling, efforts: WireEfforts(m.Client, m.Efforts),
		taskState: taskState, planner: planner,
		explicit: opts.MaxTokens, limit: m.Output, limitSet: m.OutputSet,
		reserve: OutputBudget(opts.MaxTokens, cand), maxTokens: maxTokens,
		input: input, budget: opts.Budget, spend: s, price: m.Price,
	}
}

// planEffortOutput decides the reasoning effort a request sends and the max_tokens it reserves. Any
// provider that enforces a configured limit.output refuses an explicit max_tokens above it here, before
// admission. A provider that reports the output a legacy budget effort needs also gets its output planned
// for the level the request sends: an explicit override must be exact; a default is fitted down to the
// supported levels. Neither is lowered to fit the output, so it is refused when the selected
// level's minimum output does not fit, while an auto effort is lowered among the levels that fit. A list
// with no level at or below the auto ceiling has no auto level: the request carries no reasoning parameter,
// as on every model, and is planned as the request without thinking that it is. An effort the request's
// own reserve cannot hold is a bad request; one that only the run's remaining token or cost budget cannot
// hold ends the run as that budget does. Other providers keep the historical plan.
func planEffortOutput(in effortPlanInput) (config.Effort, int, Decision, *ExitCause) {
	if in.override.IsLevel() && !slices.Contains(in.efforts, in.override) {
		cause := exitFor(protocol.ClassBadRequest, fmt.Errorf("model %s cannot faithfully represent explicit effort %q (supported: %v)", in.ref, in.override, in.efforts))
		return "", 0, Decision{}, &cause
	}
	if in.planner == nil {
		sent, decision := EffortDecision(in.def, in.override, in.taskState, in.efforts, in.ceiling)
		return sent, in.maxTokens, decision, nil
	}
	if in.explicit > 0 && in.limitSet && in.explicit > in.limit {
		cause := exitFor(protocol.ClassBadRequest, fmt.Errorf("max_tokens %d is above the configured output limit %d of model %s", in.explicit, in.limit, in.ref))
		return "", 0, Decision{}, &cause
	}
	if _, legacy := in.planner.MinimumOutputForEffort(""); !legacy {
		sent, decision := EffortDecision(in.def, in.override, in.taskState, in.efforts, in.ceiling)
		return sent, in.maxTokens, decision, nil
	}
	capacity, bound, cause := runBudgetCap(in)
	if cause != nil {
		return "", 0, Decision{}, cause
	}
	// An auto effort is lowered among the listed levels at or below its ceiling. A list with none of them
	// is not planned there: EffortDecision sends no reasoning parameter for it (effort.auto_unavailable).
	if in.override == "" && in.ceiling != "" && floorEffort(in.def, in.ceiling, in.efforts) != "" {
		return planAutoEffort(in, capacity, bound)
	}
	requested := in.override
	if requested == "" {
		requested = in.def
	}
	sent, decision := EffortDecision(in.def, in.override, in.taskState, in.efforts, in.ceiling)
	need, known := in.planner.MinimumOutputForEffort(string(sent))
	if !known {
		cause := exitFor(protocol.ClassBadRequest, fmt.Errorf("reasoning effort %q has no planned output for model %s", sent, in.ref))
		return "", 0, Decision{}, &cause
	}
	if need > capacity {
		level := string(sent)
		if sent != "" && sent != requested {
			level = fmt.Sprintf("%s (fitted from %s)", sent, requested)
		}
		if need <= in.reserve {
			return "", 0, Decision{}, budgetShortfall(in, bound, capacity, fmt.Sprintf("reasoning effort %s needs %d", level, need))
		}
		cause := exitFor(protocol.ClassBadRequest, fmt.Errorf("reasoning effort %s needs %d output tokens but this request reserves %d for model %s: lower the effort or raise max_tokens",
			level, need, in.reserve, in.ref))
		return "", 0, Decision{}, &cause
	}
	return sent, capacity, decision, nil
}

// planAutoEffort lowers an auto effort to the levels at or below its ceiling that fit the output the
// request reserves. The eligible levels are the decision's input, so a replay sees the same set.
func planAutoEffort(in effortPlanInput, capacity int, bound string) (config.Effort, int, Decision, *ExitCause) {
	ceiling := min(effortIndex(in.ceiling), effortIndex(in.def))
	var eligible []config.Effort
	// held: the request's own reserve holds some level, whatever the run's budget leaves of it.
	held := false
	for _, level := range in.efforts {
		if !level.IsLevel() || effortIndex(level) > ceiling {
			continue
		}
		need, known := in.planner.MinimumOutputForEffort(string(level))
		if !known {
			continue
		}
		held = held || need <= in.reserve
		if need <= capacity {
			eligible = append(eligible, level)
		}
	}
	if len(eligible) == 0 {
		if held {
			return "", 0, Decision{}, budgetShortfall(in, bound, capacity, fmt.Sprintf("no reasoning effort at or below the auto ceiling %s fits them", in.ceiling))
		}
		cause := exitFor(protocol.ClassBadRequest, fmt.Errorf("no reasoning effort at or below the auto ceiling %s fits the %d output tokens this request reserves for model %s: check the configured output, advertised efforts and auto ceiling",
			in.ceiling, in.reserve, in.ref))
		return "", 0, Decision{}, &cause
	}
	sent, decision := EffortDecision(in.def, "", in.taskState, eligible, in.ceiling)
	return sent, capacity, decision, nil
}

// budgetShortfall is the exit of a request whose effort the request's own reserve holds and the run's
// remaining budget does not. The budget stopped the run (ADR-0019 §6); the request is not malformed.
// bound is the limit that set capacity, short is what that capacity is short of.
func budgetShortfall(in effortPlanInput, bound string, capacity int, short string) *ExitCause {
	if bound == KindBudgetCost {
		return budgetExit(KindBudgetCost, "the run's cost limit leaves %d output tokens for model %s and %s: it cost $%.4f and the limit is $%.4f",
			capacity, in.ref, short, in.spend.cost(), in.budget.CostLimitUSD)
	}
	return budgetExit(KindBudgetTokens, "the run's token budget leaves %d output tokens for model %s and %s: it used %d tokens and the request's input needs about %d more; the budget is %d",
		capacity, in.ref, short, in.spend.tokens(), in.input, in.budget.TokenBudget)
}

// runBudgetCap is the output a request may reserve: the reserve, reduced by what the run's token and cost limits
// still admit once the request's input is charged. The input is estimated at the highest configured input rate
// with no cache rebate, so the reduction never assumes a cheaper request than the one that is sent. bound names
// the limit that set the result below the reserve (KindBudgetTokens or KindBudgetCost), "" when neither did.
func runBudgetCap(in effortPlanInput) (capacity int, bound string, cause *ExitCause) {
	room := float64(in.reserve)
	if in.budget.TokenBudget > 0 {
		if tokens := float64(in.budget.TokenBudget - in.spend.tokens() - int64(in.input)); tokens < room {
			room, bound = tokens, KindBudgetTokens
		}
		if room < 1 {
			return 0, "", budgetExit(KindBudgetTokens, "the run has no tokens left for %s's output: it used %d tokens and the request's input needs about %d more; the budget is %d",
				in.ref, in.spend.tokens(), in.input, in.budget.TokenBudget)
		}
	}
	if in.budget.CostLimitUSD > 0 && in.price != nil && in.price.Output > 0 {
		inputCost := float64(in.input) * in.price.MaxInputRate() / 1e6
		if cost := (in.budget.CostLimitUSD - in.spend.cost() - inputCost) * 1e6 / in.price.Output; cost < room {
			room, bound = cost, KindBudgetCost
		}
		if room < 1 {
			return 0, "", budgetExit(KindBudgetCost, "the run has no cost left for %s's output: it cost $%.4f and the request's input costs about $%.4f more; the limit is $%.4f",
				in.ref, in.spend.cost(), inputCost, in.budget.CostLimitUSD)
		}
	}
	return int(room), bound, nil
}

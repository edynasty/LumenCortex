package workflow

import (
	"errors"
	"fmt"
	"slices"
)

func New(def *Definition, restored *State) (*Runtime, error) {
	definition, err := Validate(def)
	if err != nil {
		return nil, err
	}
	runtime := &Runtime{
		Definition:    definition,
		CurrentAction: definition.Entry,
		Facts:         deepMap(definition.Facts),
		FactSources:   map[string]any{},
		History:       []map[string]any{},
		Status:        "running",
	}
	if restored != nil {
		runtime.CurrentAction = restored.CurrentAction
		if runtime.CurrentAction == "" {
			runtime.CurrentAction = definition.Entry
		}
		if definition.Actions[runtime.CurrentAction] == nil {
			return nil, fmt.Errorf("persisted workflow references unknown action: %s", runtime.CurrentAction)
		}
		if restored.Facts != nil {
			runtime.Facts = deepMap(restored.Facts)
		}
		if restored.FactSources != nil {
			runtime.FactSources = deepMap(restored.FactSources)
		}
		if restored.History != nil {
			runtime.History = cloneSlice(restored.History)
			if len(runtime.History) > maxHistory {
				runtime.History = runtime.History[len(runtime.History)-maxHistory:]
			}
		}
		if restored.Status != "" {
			runtime.Status = restored.Status
		}
	} else {
		seedFactSources(runtime.FactSources, runtime.Facts, "")
		runtime.appendHistory(map[string]any{"at": nowISO(), "type": "start", "action": runtime.CurrentAction})
	}
	if err := runtime.assertRequirements(); err != nil {
		return nil, err
	}
	if _, err := runtime.advance("hydrate"); err != nil {
		return nil, err
	}
	return runtime, nil
}

func (r *Runtime) Action() *Action { return r.Definition.Actions[r.CurrentAction] }

func (r *Runtime) IsToolAllowed(name string) bool {
	allowed := r.Action().AllowedTools
	if allowed == nil {
		return true
	}
	for _, candidate := range *allowed {
		if candidate == name {
			return true
		}
	}
	return false
}

func (r *Runtime) EffectiveAllowlist(base []string) []string {
	actionTools := r.Action().AllowedTools
	if actionTools == nil {
		return slices.Clone(base)
	}
	if base == nil {
		return slices.Clone(*actionTools)
	}
	baseSet := map[string]bool{}
	for _, name := range base {
		baseSet[name] = true
	}
	out := []string{}
	for _, name := range *actionTools {
		if baseSet[name] {
			out = append(out, name)
		}
	}
	return out
}

func (r *Runtime) ObserveTool(obs ToolObservation) (ObserveResult, error) {
	before := r.CurrentAction
	// A refused call has a transcript receipt, but no execution to observe.
	// This also covers later calls in a batch after an action change or pause.
	if truthy(obs.Result["denied"]) || r.Status == "waiting_gate" || !r.IsToolAllowed(obs.Tool) {
		return ObserveResult{BeforeAction: before, CurrentAction: before, Status: r.Status}, nil
	}
	changed := []ChangedFact{}
	if obs.Args == nil {
		obs.Args = map[string]any{}
	}
	if obs.Result == nil {
		obs.Result = map[string]any{}
	}
	ctx := EvalContext{Facts: r.Facts, Tool: obs.Tool, Args: obs.Args, Result: obs.Result, ResultData: parseResultContent(obs.Result["content"])}
	for _, outcome := range r.Action().Outcomes {
		matched, err := Evaluate(outcome.When, ctx)
		if err != nil {
			return ObserveResult{}, err
		}
		if !matched {
			continue
		}
		for path, value := range outcome.Set {
			previous, existed := getPath(r.Facts, path)
			if err := setPath(r.Facts, path, deepAny(value)); err != nil {
				return ObserveResult{}, err
			}
			r.expireApprovals(path)
			r.FactSources[path] = map[string]any{
				"at": nowISO(), "source": "tool", "action": before, "outcome": outcome.ID,
				"tool": obs.Tool, "step": obs.Step, "args": compact(obs.Args), "result": compactResult(obs.Result, ctx.ResultData),
			}
			if !existed || !same(previous, value) {
				changed = append(changed, ChangedFact{Path: path, Previous: previous, Value: value})
			}
		}
	}
	paths := make([]string, 0, len(changed))
	for _, fact := range changed {
		paths = append(paths, fact.Path)
	}
	r.appendHistory(map[string]any{"at": nowISO(), "type": "tool", "action": before, "tool": obs.Tool, "step": obs.Step, "ok": truthy(obs.Result["ok"]), "facts": paths})
	transition, err := r.advance("tool:" + obs.Tool)
	if err != nil {
		return ObserveResult{}, err
	}
	return ObserveResult{ChangedFacts: changed, Transition: transition, BeforeAction: before, CurrentAction: r.CurrentAction, Status: r.Status}, nil
}

func (r *Runtime) Approve(gateID, actor string) (*Transition, error) {
	if actor == "" {
		actor = "human"
	}
	var gate *Gate
	for i := range r.Action().Gates {
		if r.Action().Gates[i].ID == gateID {
			gate = &r.Action().Gates[i]
			break
		}
	}
	if gate == nil {
		return nil, fmt.Errorf("unknown gate %s for action %s", gateID, r.CurrentAction)
	}
	if gate.Type != "human" {
		return nil, fmt.Errorf("gate %s is not a human gate", gateID)
	}
	value := any(true)
	if gate.HasEquals {
		value = gate.Equals
	}
	if err := setPath(r.Facts, gate.Fact, deepAny(value)); err != nil {
		return nil, err
	}
	r.FactSources[gate.Fact] = map[string]any{"at": nowISO(), "source": "human", "actor": actor, "action": r.CurrentAction, "gate": gate.ID}
	r.appendHistory(map[string]any{"at": nowISO(), "type": "approve", "action": r.CurrentAction, "gate": gate.ID, "actor": actor})
	return r.advance("approve:" + gate.ID)
}

func (r *Runtime) CanFinish() bool { return r.Action().Terminal && r.actionSatisfied(r.Action()) }

// CheckProgress rejects only a proven dead end in the current action. Predicted
// writes are not evidence: only ObserveTool and Approve can change the workflow.
func (r *Runtime) CheckProgress(available func(string) bool) error {
	if r.Status == "ready_to_finish" || r.Status == "waiting_gate" {
		return nil
	}
	a := r.Action()
	if !a.Terminal && len(a.Routes) == 0 {
		return fmt.Errorf("workflow action %q is not terminal and has no route", r.CurrentAction)
	}
	if a.CompleteWhen == false {
		return fmt.Errorf("workflow action %q cannot complete: completeWhen is false", r.CurrentAction)
	}

	// Later outcomes can depend on earlier writes, including across calls.
	// Revisit only unmatched rules; each rule contributes its constants once.
	p := actionProspects{facts: r.Facts, available: available, writes: make(map[string]factWrites)}
	pending := make([]int, 0, len(a.Outcomes))
	for i := range a.Outcomes {
		if len(a.Outcomes[i].Set) != 0 {
			pending = append(pending, i)
		}
	}
	var scans []conditionScan
	for len(pending) != 0 {
		left := pending[:0]
		for _, i := range pending {
			o := &a.Outcomes[i]
			var scan *conditionScan
			if scans != nil {
				scan = &scans[i]
			}
			if p.match(o.When, scan) == never {
				left = append(left, i)
				continue
			}
			p.add(o.Set)
		}
		if len(left) == len(pending) {
			break
		}
		pending = left
		// A single remaining rule cannot trigger another pass on itself.
		if len(pending) > 1 && scans == nil {
			scans = make([]conditionScan, len(a.Outcomes))
		}
	}
	if len(p.writes) == 0 {
		return fmt.Errorf("workflow action %q cannot advance: no available tool can supply a fact under the current policy and outcomes", r.CurrentAction)
	}
	if p.match(a.CompleteWhen, nil) == never {
		return fmt.Errorf("workflow action %q cannot satisfy completeWhen with the available outcomes", r.CurrentAction)
	}
	mayPause := false
	for _, gate := range a.Gates {
		if gate.Type == "human" {
			// A granted approval only needs repeating if a tool can retire it.
			mayPause = mayPause || !r.gateSatisfied(gate) || len(p.writes[gate.Fact].values) != 0 || p.indirectWrite(gate.Fact)
		} else if p.match(gate.Condition, nil) == never {
			return fmt.Errorf("workflow action %q cannot satisfy gate %q with the available outcomes", r.CurrentAction, gate.ID)
		}
	}
	// A human pause precedes route selection. Without explicit completeWhen,
	// a nonterminal action still needs a matching route to reach that pause.
	if a.Terminal || (mayPause && a.CompleteWhen != nil) {
		return nil
	}
	for _, route := range a.Routes {
		match := p.match(route.When, nil)
		if match != never && (mayPause || p.match(r.Definition.Actions[route.To].Requires, nil) != never) {
			return nil
		}
		if match == always { // advance never falls through a blocked first match
			break
		}
	}
	return fmt.Errorf("workflow action %q cannot take any route with the available outcomes", r.CurrentAction)
}

// A predicate can be false, undecided or true across all prospective writes.
// Treat separate predicates independently: an uncertain combination is allowed.
type prospect uint8

const (
	never prospect = iota
	maybe
	always
)

type factWrites struct {
	values []any
	nested bool // a descendant write can change the shape of this fact
}

type actionProspects struct {
	facts     map[string]any
	available func(string) bool
	writes    map[string]factWrites
}

func (p actionProspects) add(set map[string]any) {
	for path, value := range set {
		w := p.writes[path]
		w.values = append(w.values, value)
		p.writes[path] = w
		for i, ch := range path {
			if ch == '.' {
				parent := p.writes[path[:i]]
				parent.nested = true
				p.writes[path[:i]] = parent
			}
		}
	}
}

func (p actionProspects) indirectWrite(path string) bool {
	if p.writes[path].nested {
		return true
	}
	for i, ch := range path {
		if ch == '.' && len(p.writes[path[:i]].values) != 0 {
			return true // replacing a parent can also remove this path
		}
	}
	return false
}

// During one preflight facts are fixed and possible writes only accumulate.
// Each revisited leaf needs to compare only new values. Once two values
// disagree it stays uncertain, including under negation.
type conditionScan struct {
	children []conditionScan
	compared int
	started  bool
	initial  bool
	mixed    bool
}

func (s *conditionScan) child(i, count int) *conditionScan {
	if s == nil {
		return nil
	}
	if s.children == nil {
		s.children = make([]conditionScan, count)
	}
	return &s.children[i]
}

// Validate normalizes conditions. In this ordering all takes the minimum,
// any the maximum, and not swaps never and always while preserving maybe.
func (p actionProspects) match(condition any, scan *conditionScan) prospect {
	if condition == nil || condition == true {
		return always
	}
	if condition == false {
		return never
	}
	m := condition.(map[string]any)
	if not, ok := m["not"]; ok {
		return always - p.match(not, scan)
	}
	if all, ok := m["all"].([]any); ok {
		result := always
		for i, item := range all {
			result = min(result, p.match(item, scan.child(i, len(all))))
			if result == never {
				break
			}
		}
		return result
	}
	if anyOf, ok := m["any"].([]any); ok {
		result := never
		for i, item := range anyOf {
			result = max(result, p.match(item, scan.child(i, len(anyOf))))
			if result == always {
				break
			}
		}
		return result
	}
	if names, ok := m["tool"]; ok && !matchesTool(names, p.available) {
		return never
	}
	if path, ok := m["fact"].(string); ok {
		if scan == nil {
			scan = &conditionScan{}
		}
		if scan.mixed || p.indirectWrite(path) {
			return maybe
		}
		if !scan.started {
			value, exists := getPath(p.facts, path)
			scan.initial = compareValue(value, exists, m)
			scan.started = true
		}
		values := p.writes[path].values
		for _, v := range values[scan.compared:] {
			if compareValue(v, true, m) != scan.initial {
				scan.mixed = true
				return maybe
			}
		}
		scan.compared = len(values)
		if !scan.initial {
			return never
		}
		if m["tool"] == nil && m["arg"] == nil && m["result"] == nil && m["ok"] == nil && m["mutatesWorkspace"] == nil {
			return always
		}
	}
	return maybe // an available tool is not a prediction of the call or its result
}

func (r *Runtime) WaitingHumanGates() []GateSummary {
	action := r.Action()
	if !r.baseCompletionSatisfied(action) {
		return nil
	}
	for _, gate := range action.Gates {
		if gate.Type != "human" && !r.gateSatisfied(gate) {
			return nil
		}
	}
	out := []GateSummary{}
	for _, gate := range action.Gates {
		if gate.Type == "human" && !r.gateSatisfied(gate) {
			out = append(out, gateSummary(gate))
		}
	}
	return out
}

func (r *Runtime) PendingGates() []GateSummary {
	out := []GateSummary{}
	for _, gate := range r.Action().Gates {
		if !r.gateSatisfied(gate) {
			out = append(out, gateSummary(gate))
		}
	}
	return out
}

func (r *Runtime) Summary() Summary {
	action := r.Action()
	return Summary{ID: r.Definition.ID, Title: r.Definition.Title, CurrentAction: r.CurrentAction, CurrentTitle: action.Title, Terminal: action.Terminal, Status: r.Status, AllowedTools: cloneStringPtr(action.AllowedTools), CanFinish: r.CanFinish(), PendingGates: r.PendingGates(), Facts: deepMap(r.Facts)}
}

func (r *Runtime) Snapshot() Snapshot {
	definition, _ := clone(r.Definition)
	return Snapshot{Version: 1, Definition: definition, CurrentAction: r.CurrentAction, Facts: deepMap(r.Facts), FactSources: deepMap(r.FactSources), History: cloneSlice(r.History), Status: r.Status}
}

func (r *Runtime) advance(reason string) (*Transition, error) {
	var transition *Transition
	for guard := 0; guard < maxTransitions; guard++ {
		action := r.Action()
		if len(r.WaitingHumanGates()) > 0 {
			r.Status = "waiting_gate"
			return transition, nil
		}
		if !r.actionSatisfied(action) {
			r.Status = "running"
			return transition, nil
		}
		if action.Terminal {
			r.Status = "ready_to_finish"
			return transition, nil
		}
		var route *Route
		for i := range action.Routes {
			matched, err := Evaluate(action.Routes[i].When, EvalContext{Facts: r.Facts})
			if err != nil {
				return nil, err
			}
			if matched {
				route = &action.Routes[i]
				break
			}
		}
		if route == nil {
			r.Status = "running"
			return transition, nil
		}
		target := r.Definition.Actions[route.To]
		if target.Requires != nil {
			matched, err := Evaluate(target.Requires, EvalContext{Facts: r.Facts})
			if err != nil {
				return nil, err
			}
			if !matched {
				r.Status = "blocked"
				return transition, nil
			}
		}
		from := r.CurrentAction
		r.CurrentAction = route.To
		r.expireApprovals("")
		transition = &Transition{From: from, To: route.To, Reason: reason}
		r.appendHistory(map[string]any{"at": nowISO(), "type": "transition", "from": from, "to": route.To, "reason": reason})
	}
	return nil, errors.New("workflow automatic transition limit exceeded; possible route cycle")
}

func (r *Runtime) actionSatisfied(action *Action) bool {
	if !r.baseCompletionSatisfied(action) {
		return false
	}
	for _, gate := range action.Gates {
		if !r.gateSatisfied(gate) {
			return false
		}
	}
	return true
}

func (r *Runtime) baseCompletionSatisfied(action *Action) bool {
	if action.CompleteWhen != nil {
		matched, _ := Evaluate(action.CompleteWhen, EvalContext{Facts: r.Facts})
		return matched
	}
	if action.Terminal {
		return true
	}
	for _, route := range action.Routes {
		matched, _ := Evaluate(route.When, EvalContext{Facts: r.Facts})
		if matched {
			return true
		}
	}
	return false
}

// An approval covers one visit to its action. A new visit (empty path) or
// a tool replacing any part of the approved value retires the decision.
// Restoring the same action is not a transition and preserves its approvals.
func (r *Runtime) expireApprovals(path string) {
	for _, gate := range r.Action().Gates {
		if gate.Type != "human" || (path != "" && !pathsOverlap(path, gate.Fact)) {
			continue
		}
		source, _ := r.FactSources[gate.Fact].(map[string]any)
		if source["source"] == "human" && source["action"] == r.CurrentAction {
			source["expired"] = true
		}
	}
}

func (r *Runtime) gateSatisfied(gate Gate) bool {
	if gate.Type == "human" {
		source, _ := r.FactSources[gate.Fact].(map[string]any)
		if source["source"] != "human" || source["action"] != r.CurrentAction || source["gate"] != gate.ID || source["expired"] == true {
			return false
		}
		actual, exists := getPath(r.Facts, gate.Fact)
		expected := any(true)
		if gate.HasEquals {
			expected = gate.Equals
		}
		return exists && same(actual, expected)
	}
	matched, _ := Evaluate(gate.Condition, EvalContext{Facts: r.Facts})
	return matched
}

func (r *Runtime) assertRequirements() error {
	action := r.Action()
	if action.Requires == nil {
		return nil
	}
	matched, err := Evaluate(action.Requires, EvalContext{Facts: r.Facts})
	if err != nil {
		return err
	}
	if !matched {
		return fmt.Errorf("workflow action requirements are not satisfied for %s", r.CurrentAction)
	}
	return nil
}

func (r *Runtime) appendHistory(value map[string]any) {
	r.History = append(r.History, value)
	if len(r.History) > maxHistory {
		r.History = r.History[len(r.History)-maxHistory:]
	}
}

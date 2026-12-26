package runtime

import (
	"cmp"
	"context"
	"fmt"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/provider"
)

func (o AgentOptions) delegatedEffortInputs() taskstate.ChildEffortInputs {
	in := o.childEffortInputs
	if host := o.ChildExecution; host != nil {
		in.Lock, in.Max = host.Effort, host.EffortMax
	}
	return in
}

// A profile can authorize its own effort only when it actually supplies the
// selection and no untrusted workspace document could have set it.
func (p *modelPlan) hasAuthorizedChildProfile(in taskstate.ChildEffortInputs) bool {
	return p.childProfileAuthorized && p.childProfileEffort.IsLevel() && in.Lock == "" && in.Suggestion == ""
}

// The parent's Auto classification describes its own work. A concrete child
// profile authorized independently by configuration need not use that level.
// A tool suggestion, unencoded parent request or explicit parent level never
// grants this exception. The host/config ceiling still applies in every case.
func parentDispatchCeiling(parent *session.RequestEffort, configuredChild bool) config.Effort {
	if configuredChild && parent.Requested == config.EffortAuto && parent.Resolved.IsLevel() && parent.Effective.IsLevel() {
		return parent.SubagentMax
	}
	return config.MinEffort(parent.SubagentMax, cmp.Or(parent.Effective, parent.Resolved, parent.Requested))
}

// The parent's option can be Auto, a default, or a primary model that never answered. Only the
// answered envelope of this call proves the actual parent effort. Host-only launches have no such call.
func (e *Engine) childLaunchEffort(ctx context.Context, edge session.Relation, plan *modelPlan, opts AgentOptions) (*session.ChildEffortPolicy, config.Effort, error) {
	in := opts.childEffortInputs
	for _, v := range []config.Effort{in.Lock, in.Max, in.Suggestion} {
		if v != "" && !v.IsLevel() {
			return nil, "", fmt.Errorf("%w: invalid child effort %q", ErrChildLaunchContract, v)
		}
	}
	if ref := edge.SpawnRef; ref != nil {
		x, err := e.store.Execution(ctx, ref.ExecutionID)
		if err != nil {
			return nil, "", err
		}
		if x.SessionID != edge.ParentSessionID || x.RunID != ref.ParentRunID || x.ToolCallID != ref.ToolCallID || x.RequestID == "" {
			return nil, "", ErrChildLaunchContract
		}
		in.RequestID = x.RequestID
	}
	policy := &session.ChildEffortPolicy{Ceiling: config.MinEffort(cmp.Or(in.Max, config.EffortMax), plan.subagentMax), Source: session.ChildEffortUnspecified}
	if in.RequestID != "" {
		r, err := e.store.Request(ctx, in.RequestID)
		if err != nil {
			return nil, "", err
		}
		if r.SessionID != edge.ParentSessionID || r.Purpose != session.PurposeMain || r.State != session.RequestAnswered || r.Effort == nil {
			return nil, "", fmt.Errorf("%w: unverified parent effort", ErrChildLaunchContract)
		}
		policy.Source, policy.Requested = session.ChildEffortParent, r.Effort.Effective
		policy.Ceiling = config.MinEffort(policy.Ceiling, parentDispatchCeiling(r.Effort, plan.hasAuthorizedChildProfile(in)))
	}
	switch {
	case in.Lock != "":
		policy.Source, policy.Requested = session.ChildEffortHost, in.Lock
	case in.Suggestion != "":
		policy.Source, policy.Requested = session.ChildEffortSuggestion, in.Suggestion
	case plan.childProfileEffort != "":
		policy.Source, policy.Requested = session.ChildEffortProfile, plan.childProfileEffort
	}
	target := policy.Requested
	if target.IsLevel() {
		target = config.MinEffort(target, policy.Ceiling)
	}
	if policy.Source == session.ChildEffortHost && (target != policy.Requested || provider.EffortEncoding(plan.resolved, target) == "") {
		return nil, "", fmt.Errorf("%w: model %s cannot honor host effort %q within ceiling %q", ErrChildLaunchContract, plan.session, policy.Requested, policy.Ceiling)
	}
	return policy, target, nil
}

func (e *Engine) originalChildPlan(ctx context.Context, cfg *config.Config, c *session.ChildLaunchContract) (*modelPlan, error) {
	parent, err := e.store.Get(ctx, c.ParentID)
	if err != nil {
		return nil, err
	}
	return resolveModelPlan(cfg, startRequest{model: config.ModelRef(c.Model), defaultAgent: c.Agent, child: true, parentAgent: parent.AgentID, grant: agent.AgentGrant{Policy: c.Policy}})
}

// The primary's grant is persisted separately. Only a host lock or a caller
// suggestion overrides the entire profile; otherwise each fallback keeps its
// own level within the same parent, host and configuration ceilings.
func (p *modelPlan) reserveChildEfforts(policy *session.ChildEffortPolicy, primary config.Effort) {
	p.effort = primary
	if policy.Source == session.ChildEffortHost || policy.Source == session.ChildEffortSuggestion {
		p.effortFor = nil
		return
	}
	delete(p.effortFor, p.session)
	p.capChildEfforts(policy.Ceiling)
}

func (p *modelPlan) capChildEfforts(ceiling config.Effort) {
	for ref, level := range p.effortFor {
		if level.IsLevel() {
			p.effortFor[ref] = config.MinEffort(level, ceiling)
		}
	}
}

func applyChildEffort(plan *modelPlan, opts *AgentOptions, c *session.ChildLaunchContract, target config.Effort) error {
	policy := c.ChildEffort
	ceiling := config.MinEffort(policy.Ceiling, plan.subagentMax)
	if prior := opts.restoredEffort; prior != nil {
		if target == config.EffortAuto {
			ceiling = config.MinEffort(ceiling, config.MinEffort(plan.auto.max, config.Effort(c.AutoCeiling)))
		}
		target = prior.Effective
		if opts.ModelRef != plan.session {
			return ErrChildLaunchContract
		}
		// Pin the selected route on recovery, whether or not its previous request was answered.
		plan.failover = nil
		plan.candidates = plan.candidates[:1]
		plan.effortFor = nil
	} else if opts.Effort != "" && opts.Effort != target {
		return fmt.Errorf("%w: conflicting first-start effort", ErrChildLaunchContract)
	}
	if target.IsLevel() {
		target = config.MinEffort(target, ceiling)
	}
	if policy.Source == session.ChildEffortHost && (target != policy.Requested || provider.EffortEncoding(plan.resolved, target) == "") {
		return fmt.Errorf("%w: current policy cannot honor child effort lock", ErrChildLaunchContract)
	}
	if prior := opts.restoredEffort; prior != nil && prior.Effective != target {
		return fmt.Errorf("%w: current ceiling no longer permits recorded effort", ErrChildLaunchContract)
	}
	opts.childEffort = policy
	plan.effort = target
	if ceiling != policy.Ceiling {
		plan.capChildEfforts(ceiling)
	}
	opts.Effort = ""
	// A derived default is fitted down by each candidate's actual adapter, never up.
	// An explicit lock and a restored request must be carried exactly (including the off vs omitted distinction).
	if policy.Source == session.ChildEffortHost || opts.restoredEffort != nil {
		opts.Effort = target
	}
	plan.auto.max = config.MinEffort(plan.auto.max, ceiling)
	return nil
}

// restoreChildEffort restores only the model/effort portion of a native child contract. Its caller
// must hold the run lock and independently establish recovery authority; an answer is not that grant.
func (e *Engine) restoreChildEffort(ctx context.Context, childID string, opts *AgentOptions) error {
	c, err := e.store.ChildLaunch(ctx, childID)
	if err != nil {
		return err
	}
	if c == nil || c.ChildEffort == nil || c.RouteDigest == "" {
		return ErrChildLaunchContract
	}
	r, err := e.store.LastMainRequest(ctx, childID)
	if err != nil {
		return err
	}
	cfg, err := config.LoadSource(e.workspace, opts.Source)
	if err != nil {
		return err
	}
	plan, err := e.originalChildPlan(ctx, cfg, c)
	if err != nil {
		return err
	}
	if !plan.permitsChildPolicy(c, opts.recovery) {
		return fmt.Errorf("%w: recovery eligibility changed", ErrChildLaunchContract)
	}
	if err := plan.verifyChildRoute(c); err != nil {
		return err
	}
	reserved := plan.effort
	// An unknown envelope proves the admission plan, not delivery, usage or an
	// answer. Never skip it in favor of a potentially different earlier route.
	var ref config.ModelRef
	var prior session.RequestEffort
	if r != nil {
		if (r.State != session.RequestAnswered && r.State != session.RequestUnknown) || r.Effort == nil || r.Effort.ChildSource != c.ChildEffort.Source || r.Effort.ChildRequested != c.ChildEffort.Requested {
			return fmt.Errorf("%w: no verified admitted child effort", ErrChildLaunchContract)
		}
		ref, err = agent.DecodeEnvelopeModelRef(r.Refs)
		if err != nil || ref == "" {
			return fmt.Errorf("%w: unverified admitted model", ErrChildLaunchContract)
		}
		reserved = cmp.Or(plan.effortFor[ref], reserved)
		prior = *r.Effort
	} else {
		// No possibly-sent main request: only the original committed Start and a
		// deterministic reservation can authorize the next request. An unresolved
		// Auto selection cannot be reproduced by running its judge again.
		row, err := e.store.Get(ctx, childID)
		if err != nil {
			return err
		}
		ref = config.ModelRef(c.Model)
		cmd := opts.recovery
		if cmd == nil || cmd.Action != ChildResume || cmd.ChildID != childID || row.RunEpoch < 1 || row.RunEpoch != cmd.Epoch || row.CurrentRunID != cmd.RunID ||
			row.ModelRef != c.Model || row.Provider != plan.resolved.ProviderID || row.Model != plan.resolved.ModelID || reserved == config.EffortAuto {
			return fmt.Errorf("%w: no verified pre-request model and effort", ErrChildLaunchContract)
		}
		prior.ChildSource, prior.ChildRequested = c.ChildEffort.Source, c.ChildEffort.Requested
		prior.Effective = reserved
		prior.Encoding = provider.EffortEncoding(plan.resolved, reserved)
		if reserved != "" && prior.Encoding == "" {
			return fmt.Errorf("%w: reserved effort cannot be represented exactly", ErrChildLaunchContract)
		}
	}
	if opts.ModelRef != "" && opts.ModelRef != ref || opts.Effort != "" && opts.Effort != prior.Effective {
		return fmt.Errorf("%w: recovery cannot replace the pinned model or effort", ErrChildLaunchContract)
	}
	max := config.MinEffort(plan.subagentMax, c.ChildEffort.Ceiling)
	if reserved.IsLevel() {
		max = config.MinEffort(max, reserved)
	}
	if reserved == config.EffortAuto {
		max = config.MinEffort(max, config.MinEffort(plan.auto.max, config.Effort(c.AutoCeiling)))
	}
	for _, candidate := range plan.candidates {
		if candidate.Ref != ref || !candidate.ToolCalling {
			continue
		}
		if provider.EffortEncoding(candidate, prior.Effective) != prior.Encoding {
			return fmt.Errorf("%w: recorded effort encoding changed", ErrChildLaunchContract)
		}
		if prior.Effective != "" && (reserved == "" || reserved.IsLevel() && config.MinEffort(prior.Effective, reserved) != prior.Effective || config.MinEffort(prior.Effective, c.ChildEffort.Ceiling) != prior.Effective) {
			return fmt.Errorf("%w: receipt exceeds original grant", ErrChildLaunchContract)
		}
		if prior.Effective != "" && config.MinEffort(prior.Effective, max) != prior.Effective {
			if c.ChildEffort.Source == session.ChildEffortHost || opts.Effort != "" {
				return fmt.Errorf("%w: current ceiling excludes exact effort", ErrChildLaunchContract)
			}
			levels := config.EffortLevels()
			narrowed := false
			for i := len(levels) - 1; i >= 0; i-- {
				level := levels[i]
				if config.MinEffort(level, max) != level {
					continue
				}
				if key := provider.EffortEncoding(candidate, level); key != "" {
					prior.Effective, prior.Encoding, narrowed = level, key, true
					break
				}
			}
			if !narrowed {
				return fmt.Errorf("%w: no faithful narrower recovery effort", ErrChildLaunchContract)
			}
		}
		opts.childAgent = c.Agent
		opts.ModelRef = ref
		opts.Effort = prior.Effective
		opts.restoredEffort = &prior
		// A receipt records the selection, not trust. Require the verified
		// reservation and the current authorized profile to agree.
		opts.restoredProfileAuthorized = prior.ChildSource == session.ChildEffortProfile &&
			prior.ChildRequested == plan.childProfileEffort && plan.hasAuthorizedChildProfile(opts.childEffortInputs)
		return nil
	}
	return fmt.Errorf("%w: dispatched model is no longer a candidate", ErrChildLaunchContract)
}

package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// launchBinding is the normalized workspace binding a contract compares: never the mutable head or provisioning state.
func launchBinding(r SessionRuntime) session.LaunchBinding {
	kind := r.Kind
	if kind == "" {
		kind = RuntimeLocal
	}
	return session.LaunchBinding{Kind: kind, Path: filepath.Clean(r.Path), Branch: r.Branch, Base: r.Base, Owner: r.Owner}
}

// A pre-canonical Engine could reserve a local launch through an alias. Keep the
// persisted contract and accept that spelling only while it names the same workspace.
func launchBindingMatches(current, reserved session.LaunchBinding) bool {
	if current.Kind == RuntimeLocal && reserved.Kind == RuntimeLocal && sameDirectory(current.Path, reserved.Path) {
		current.Path = reserved.Path
	}
	return current == reserved
}

// snapshotChildLaunch records the immutable basis of a native child's first Run from the configuration and the binding in
// force now. It starts nothing and reads no provider credentials.
func (e *Engine) snapshotChildLaunch(ctx context.Context, r session.Relation, agentID string, opts AgentOptions, binding SessionRuntime) (*session.ChildLaunchContract, error) {
	cfg, err := config.LoadSource(e.workspace, opts.Source)
	if err != nil {
		return nil, err
	}
	eff := cfg.Effective()
	parent, err := e.store.Get(ctx, r.ParentSessionID)
	if err != nil {
		return nil, err
	}
	plan, err := resolveModelPlan(cfg, startRequest{model: opts.ModelRef, effort: opts.Effort, defaultAgent: agentID,
		child: true, parentAgent: parent.AgentID, grant: agent.AgentGrant{Policy: opts.Policy}})
	if err != nil {
		return nil, err
	}
	if !plan.childEligible {
		return nil, fmt.Errorf("%w: agent %s is not eligible for this child", ErrChildLaunchContract, agentID)
	}
	model := plan.resolved
	policy, effort, err := e.childLaunchEffort(ctx, r, plan, opts)
	if err != nil {
		return nil, err
	}
	plan.reserveChildEfforts(policy, effort)
	routeDigest, err := plan.childRouteDigest(childRouteVersion)
	if err != nil {
		return nil, err
	}
	role, err := json.Marshal([2]string{opts.SystemPrompt, plan.instructions})
	if err != nil {
		return nil, err
	}
	workspace := binding.Path
	if r.Kind == RelationExecution {
		// Its new checkout does not exist yet. Snapshot the originating workspace;
		// actual registration in the child's checkout can remove, not add, tools.
		parent, err := e.SessionRuntime(ctx, r.ParentSessionID)
		if err != nil {
			return nil, err
		}
		workspace = parent.Path
	}
	cognition, err := e.store.ChildCognitionCeiling(ctx, r.ParentSessionID)
	if err != nil {
		return nil, err
	}
	if a := opts.parentAdmission; a != nil {
		cognition = cognition && a.SessionID == r.ParentSessionID && a.Enabled && a.Requested != session.CognitionDisabled
	}
	prompt := assemblePrompt(promptInput{workspace: e.workspace, globalDir: plan.globalDir, trusted: plan.trusted, base: opts.SystemPrompt, agentID: plan.agentID, agentSource: plan.agentSource, agentInstructions: plan.instructions, skills: e.skillRegistry.WithConfig(eff.Skills)})
	deny, err := e.toolDenylist(ctx, opts.ToolDenylist, eff.DisabledTools)
	if err != nil {
		return nil, err
	}
	allow := protocol.CanonicalToolNames(opts.ToolAllowlist)
	tools, err := e.assembleTools(ctx, toolPlan{
		cfg: cfg, workspace: workspace, sessionID: r.ChildSessionID, parentID: r.ParentSessionID,
		workUnits: len(opts.Workflow) > 0 || len(opts.WorkUnits) > 0,
		policy:    plan.grant.Policy, trusted: plan.trusted, cognition: &cognition, allow: allow, deny: deny,
		skills: newSkillReader(prompt.Skills.Eligible), eval: opts.EvalEnabled,
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0)
	// Freeze the same relation-scoped catalog that will be mounted at Start.
	var catalog agent.Tools = tools
	if contractOf(r).Unit != "" {
		catalog = contractTools{tools}
	}
	for _, st := range agent.IncludedStepTools(catalog, agent.StepToolsInput{
		Allowlist: allow, Denylist: deny, Context: agent.ToolContext(plan.models, plan.session, plan.failover),
	}) {
		names = append(names, st.Spec.Name)
	}
	budget := runBudget(model.Profile, eff.Execution.Budget, opts.Budget)
	if over := opts.proposalBudgetCeiling; over != nil {
		budget = intersectProposalBudget(budget, *over)
	}
	var deadline *time.Time
	if opts.Deadline != nil {
		d := opts.Deadline.UTC()
		deadline = &d
	}
	if ctxDeadline, ok := ctx.Deadline(); ok {
		d := ctxDeadline.UTC()
		if deadline == nil || d.Before(*deadline) {
			deadline = &d
		}
	}
	autoCeiling := plan.auto.max
	var kernel string
	var lease int64
	if opts.sharedEvalSession != "" {
		kernel, lease = config.Digest([]byte(opts.sharedEvalSession)), int64(opts.sharedEvalLease)
	}
	return &session.ChildLaunchContract{
		Version: 1, ChildID: r.ChildSessionID, RouteDigest: routeDigest, Kind: r.Kind, ParentID: r.ParentSessionID, Agent: plan.agentID, Model: string(plan.session),
		Source: opts.Source, ChildEffort: policy,
		RoleDigest: config.Digest(role), Policy: plan.grant.Policy, SpawnRef: r.SpawnRef,
		// The exhaustive ceiling already excludes workspace-disabled tools. Do not
		// copy an unrelated workspace policy into the size-bounded contract.
		ExtensionMethods: tools.ExtensionMethods(),
		Tools:            names, Deny: sortedUnion(protocol.CanonicalToolNames(opts.ToolDenylist), nil), NoDelegation: true, NoMCP: true, EvalEnabled: opts.EvalEnabled, CognitionCeiling: cognition,
		EvalKernelDigest: kernel, EvalLeaseNanos: lease,
		MaxSteps: opts.MaxSteps, MaxToolCallsPerStep: opts.MaxToolCallsPerStep, MaxTokens: opts.MaxTokens, Temperature: opts.Temperature,
		Budget: budget, Deadline: deadline, Effort: string(effort), AutoCeiling: string(autoCeiling), Cache: model.PromptCache,
		Workspace: launchBinding(binding),
	}, nil
}

const childRouteVersion = 2

// childRouteDigest fingerprints the ordered candidates, including their effective service
// tiers and effort grants, and the judge when auto applies. It stores no credentials.
func (p *modelPlan) childRouteDigest(version int) (string, error) {
	type route struct {
		Ref         config.ModelRef
		ModelID     string
		Package     string
		BaseURL     string
		Endpoint    string
		Cache       string
		Format      string
		ToolCalling bool
		Default     config.Effort
		Efforts     []config.Effort
		ServiceTier string `json:"serviceTier,omitempty"`
	}
	entry := func(m config.ResolvedModel, effort config.Effort) route {
		return route{Ref: m.Ref, ModelID: m.ModelID, Package: m.Package, BaseURL: m.BaseURL, Endpoint: m.Endpoint,
			Cache: m.PromptCache, Format: m.ReasoningFormat, ToolCalling: m.ToolCalling, Default: effort, Efforts: m.Efforts}
	}
	routes := make([]route, 0, len(p.candidates))
	for _, m := range p.candidates {
		r := entry(m, cmp.Or(p.effortFor[m.Ref], p.effort))
		if tier := p.models[m.Ref].ServiceTier; tier != "none" {
			r.ServiceTier = tier
		}
		routes = append(routes, r)
	}
	var judge *route
	if p.needsAuto("") && p.auto != nil && p.auto.judge.Ref != "" {
		j := entry(p.auto.judge, "")
		judge = &j
	}
	raw, err := json.Marshal(struct {
		Version    int
		Candidates []route
		Judge      *route
	}{version, routes, judge})
	if err != nil {
		return "", err
	}
	return config.Digest(raw), nil
}

// verifyChildRoute leaves the verified efforts on the plan for dispatch or recovery.
func (p *modelPlan) verifyChildRoute(c *session.ChildLaunchContract) error {
	p.reserveChildEfforts(c.ChildEffort, config.Effort(c.Effort))
	digest, err := p.childRouteDigest(childRouteVersion)
	if err != nil || digest == c.RouteDigest {
		return err
	}
	// V1 applied one effort to the entire chain and never granted a service tier.
	// A nonempty wire tier remains in the hash, so it cannot match a V1 record.
	p.effortFor = nil
	digest, err = p.childRouteDigest(1)
	if err != nil {
		return err
	}
	if digest != c.RouteDigest {
		return fmt.Errorf("%w: the child model route changed since reservation", ErrChildLaunchContract)
	}
	return nil
}

// A new reservation or successor must qualify for its launch kind. Only a
// Resume of the original execution child can keep that identity at a newly
// read-only ceiling. spawnAgents comes from the same config snapshot and
// contains only read-only agents still eligible for delegation.
func (p *modelPlan) permitsChildPolicy(c *session.ChildLaunchContract, cmd *session.ChildRecoveryCommand) bool {
	if p.childEligible && p.grant.Policy == c.Policy {
		return true
	}
	return cmd != nil && cmd.Action == ChildResume && cmd.ChildID == c.ChildID &&
		c.Kind == RelationExecution && c.Policy == config.PolicyWorkspace && p.grant.Policy == config.PolicyReadOnly &&
		p.agentID == c.Agent && slices.ContainsFunc(p.spawnAgents, func(a config.AgentInfo) bool { return a.ID == c.Agent })
}

// verifyFirstLaunch refuses a native child whose recorded basis no longer matches the plan and binding a Run would use.
// A native child without a verifiable basis never starts. It narrows the options the Run uses; it never widens them.
func (e *Engine) verifyFirstLaunch(ctx context.Context, sessionID string, cfg *config.Config, plan *modelPlan, opts *AgentOptions) error {
	row, err := e.store.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	native := nativeChildMarker(row.Metadata)
	c, err := e.store.ChildLaunch(ctx, sessionID)
	if err != nil {
		return err
	}
	if c == nil {
		if native {
			return fmt.Errorf("%w: native child %s has no recorded launch basis", ErrChildLaunchContract, sessionID)
		}
		return nil
	}
	refuse := func(why string) error { return fmt.Errorf("%w: %s", ErrChildLaunchContract, why) }
	if opts.Source != c.Source {
		return refuse("the child source changed since reservation")
	}
	if !plan.permitsChildPolicy(c, opts.recovery) || c.RouteDigest == "" {
		return refuse("unverified child model route or delegation grant")
	}
	if c.ChildEffort == nil {
		return refuse("child reservation predates effort provenance")
	}
	if row.RunEpoch > 0 && opts.restoredEffort == nil {
		return refuse("subsequent child execution requires verified recovery admission")
	}
	routePlan := plan
	if opts.restoredEffort != nil {
		routePlan, err = e.originalChildPlan(ctx, cfg, c)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(routePlan.candidates, func(m config.ResolvedModel) bool { return m.Ref == plan.session && m.ToolCalling }) {
			return refuse("recovered model no longer in reserved route")
		}
	}
	if err := routePlan.verifyChildRoute(c); err != nil {
		return err
	}
	if routePlan.models[plan.session].ServiceTier != plan.models[plan.session].ServiceTier {
		return refuse("the recovered model service tier changed")
	}
	if !native || opts.parentSessionID != c.ParentID || !opts.disableMCP || !opts.disableSubagents || opts.EvalEnabled && !c.EvalEnabled {
		return refuse("the native launch identity or grant changed")
	}
	if opts.sharedEvalSession != "" && (config.Digest([]byte(opts.sharedEvalSession)) != c.EvalKernelDigest || int64(opts.sharedEvalLease) > c.EvalLeaseNanos) {
		return refuse("the shared eval grant changed since reservation")
	}
	if c.Agent != plan.agentID || config.ModelRef(c.Model) != routePlan.session {
		return refuse("the agent or model changed since reservation")
	}
	role, err := json.Marshal([2]string{opts.SystemPrompt, plan.instructions})
	if err != nil {
		return err
	}
	if config.Digest(role) != c.RoleDigest {
		return refuse("the agent's role changed since reservation")
	}
	if routePlan.resolved.PromptCache != c.Cache {
		return refuse("the cache policy changed since reservation")
	}
	reserved := cmp.Or(routePlan.effortFor[plan.session], routePlan.effort)
	if err := applyChildEffort(plan, opts, c, reserved); err != nil {
		return err
	}
	plan.auto.max = agent.CappedAutoEffort(plan.auto.max, config.Effort(c.AutoCeiling))
	identity, err := e.SessionRuntime(ctx, sessionID)
	if err != nil {
		return err
	}
	if !launchBindingMatches(launchBinding(identity), c.Workspace) {
		return refuse("the workspace binding changed since reservation")
	}
	if c.Kind == RelationExecution {
		opts.worktreeLaunch = c
	}
	if opts.admission != nil && opts.admission.Enabled && !c.CognitionCeiling {
		return refuse("cognition was not allowed when the child was reserved")
	}
	if c.Deadline != nil {
		if !time.Now().Before(*c.Deadline) {
			return agent.ErrRunDeadline
		}
		if opts.Deadline == nil || opts.Deadline.After(*c.Deadline) {
			return refuse("the deadline is missing or later than the reserved one")
		}
	}
	ceiling := c.Budget
	if opts.proposalBudgetCeiling != nil {
		ceiling = intersectProposalBudget(ceiling, *opts.proposalBudgetCeiling)
	}
	opts.proposalBudgetCeiling = &ceiling
	if opts.recovery != nil && opts.recovery.Action == ChildResume {
		opts.resumeToolCeiling = sortedUnion(c.Tools, c.ExtensionMethods)
	}
	opts.ToolAllowlist = boundChildTools(protocol.CanonicalToolNames(opts.ToolAllowlist), childToolCeiling(c, cfg.Effective().Features))
	opts.ToolDenylist = sortedUnion(c.Deny, protocol.CanonicalToolNames(opts.ToolDenylist))
	narrow := func(current, limit int) int {
		if limit > 0 && (current <= 0 || limit < current) {
			return limit
		}
		return current
	}
	opts.MaxSteps = narrow(opts.MaxSteps, c.MaxSteps)
	opts.MaxToolCallsPerStep = narrow(opts.MaxToolCallsPerStep, c.MaxToolCallsPerStep)
	opts.MaxTokens = narrow(opts.MaxTokens, c.MaxTokens)
	if opts.Temperature != nil && (c.Temperature == nil || *opts.Temperature != *c.Temperature) {
		return refuse("the sampling temperature changed since reservation")
	}
	opts.Temperature = c.Temperature
	return nil
}

// nativeChildMarker reports whether a session was created as a native child by the runtime.
func nativeChildMarker(metadata json.RawMessage) bool {
	var m struct {
		Subagent struct {
			ParentSessionID string `json:"parentSessionId"`
		} `json:"subagent"`
	}
	return json.Unmarshal(metadata, &m) == nil && m.Subagent.ParentSessionID != ""
}

// A gateway reservation does not grant new methods after a restart or a
// configuration change, and cannot become a grant for a top-level tool.
func childToolCeiling(c *session.ChildLaunchContract, features config.Features) []string {
	if len(c.ExtensionMethods) == 0 {
		return c.Tools
	}
	out := slices.Clone(c.Tools)
	for _, name := range c.ExtensionMethods {
		if features.Notebooks == "auto" && strings.HasPrefix(name, "notebook_") ||
			features.DAP == "auto" && strings.HasPrefix(name, "debug_") {
			out = append(out, name)
		}
	}
	return out
}

// Only the recovery notice compares method names. They are not provider tools.
func withExtensionMethods(specs []protocol.ToolSpec, tools *toolset.Set) []protocol.ToolSpec {
	if slices.ContainsFunc(specs, func(spec protocol.ToolSpec) bool { return spec.Name == toolset.ToolUseExtension }) {
		for _, name := range tools.ExtensionMethods() {
			specs = append(specs, protocol.ToolSpec{Name: name})
		}
	}
	return specs
}

func sortedUnion(a, b []string) []string {
	out := append(slices.Clone(a), b...)
	slices.Sort(out)
	return slices.Compact(out)
}

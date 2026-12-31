package runtime

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/wireroute"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

// ProviderFactory builds the provider client of one resolved catalog model. The Engine calls it
// before a run starts, once per model the run may use. Options.ProviderFactory replaces the
// default, which is provider.FromModel: it selects the adapter by the provider's package
// (openai-compatible, openai-responses, anthropic-messages).
type ProviderFactory func(config.ResolvedModel) (protocol.Provider, error)

var (
	// ErrUnknownModel reports a model reference that is empty or not in the provider catalog. The
	// host offers its model picker; nothing was written.
	ErrUnknownModel = config.ErrUnknownModel
	// ErrModelWithoutToolCalling reports a session model whose configuration sets toolCalling: false.
	ErrModelWithoutToolCalling = errors.New("model does not support tool calling")
	// ErrInvalidEffort reports an effort outside the concrete levels and auto.
	ErrInvalidEffort = errors.New("effort must be one of none, minimal, low, medium, high, xhigh, max, auto")
	// ErrUnknownAgent reports an agent id that is not in the catalog: requested by the host, or
	// pinned by a session whose agent was since removed. The host offers its agent picker; nothing
	// was written. A removed agent never falls back to another one, which could widen authority.
	ErrUnknownAgent = agent.ErrAgentNotInCatalog
	// ErrAgentNotForConversation reports a requested agent whose use is delegation only.
	ErrAgentNotForConversation = errors.New("agent runs only as a delegated child")
	// ErrAgentUseMismatch reports a delegation agent the launch kind may not run (ADR-0009 A3):
	// spawn_subagent runs read-only delegation agents, start_task workspace ones.
	ErrAgentUseMismatch = errors.New("agent cannot run this kind of child")
)

func defaultProviderFactory(m config.ResolvedModel) (protocol.Provider, error) {
	return provider.FromModel(m, provider.Options{})
}

// startRequest is what planModels reads from the Start besides configuration.
type startRequest struct {
	model, storedModel config.ModelRef
	manual             bool
	tier               string
	effort             config.Effort
	// agent is the host's choice, storedAgent the session's pin and defaultAgent the launch kind's
	// default (agent for a thread, explore or worker for a child).
	agent, storedAgent, defaultAgent string
	// child is a delegated run: the host's agent is ignored and use is not checked. parentAgent is
	// the parent session's agent, whose list a child agent without its own inherits.
	child       bool
	parentAgent string
	grant       agent.AgentGrant
}

// modelPlan is everything a Start decides from configuration before it writes anything: the agent,
// models, and the checks the run decides (one load, so the gate and the evidence rule see the same
// checks).
type modelPlan struct {
	agentID       string
	agentRule     string
	agentDecision agent.Decision
	// grant is the host's grant after the agent's ceilings.
	grant        agent.AgentGrant
	instructions string
	session      config.ModelRef
	resolved     config.ResolvedModel
	rule         string
	decision     agent.Decision
	// failover is the agent's own list, else the configured failover; it follows the session model.
	failover []config.ModelRef
	models   map[config.ModelRef]agent.Model
	// candidates are the distinct models a Run may send, primary first then fallbacks in send order.
	candidates []config.ResolvedModel
	// childEligible is whether the agent may run a child of the grant's launch kind, checked against the configuration
	// this plan was resolved from.
	childEligible bool
	// effort is the default of every candidate effortFor does not name: the agent's effort, else
	// effort.default. effortFor holds the list entries with their own effort.
	effort                 config.Effort
	effortFor              map[config.ModelRef]config.Effort
	childProfileEffort     config.Effort
	childProfileAuthorized bool // no untrusted workspace document could have supplied the profile
	subagentMax            config.Effort
	// auto is the auto effort resolver's configuration with defaults applied. It is always set;
	// the judge client is built only when a Start actually resolves auto.
	auto *autoPlan
	// checks are the effective configuration's checks (design §4.7); untrusted workspace checks are
	// already dropped by config.
	checks []evaluator.Spec
	// spawnAgents and taskAgents are the catalog agents spawn_subagent and start_task may run
	// (ADR-0009 A3): the tools' agent enums.
	spawnAgents, taskAgents []config.AgentInfo
	// trusted, globalDir and agentSource are what this Start's configuration says about the Engine
	// workspace: its trust (ADR-0013), the user's global directory, and where the agent's definition
	// came from. They come from this Start's load, never from a cached Engine flag, so a trust change
	// applies to the next run.
	trusted     bool
	globalDir   string
	agentSource string
}

// autoPlan is the resolved effort.auto settings of one Start. judge is zero when no judge model is
// configured or it is not in the catalog; the heuristic then decides.
type autoPlan struct {
	max     config.Effort
	timeout time.Duration
	judge   config.ResolvedModel
}

// resolveModelPlan describes the candidates and grants from one configuration snapshot.
// It does not construct clients or resolve credentials; bindClients runs after launch verification.
func resolveModelPlan(cfg *config.Config, req startRequest) (*modelPlan, error) {
	if !agent.ValidEffortRequest(req.effort) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidEffort, req.effort)
	}
	eff := cfg.Effective()
	if !agent.ValidEffortRequest(eff.EffortDefault) {
		return nil, fmt.Errorf("%w: configured default %q", ErrInvalidEffort, eff.EffortDefault)
	}
	requested := req.agent
	if req.child {
		requested = ""
	}
	agentID, agentRule, grant, agentDecision, err := agent.AgentDecision(requested, req.storedAgent, req.defaultAgent, req.grant,
		func(id string) (agent.AgentCeilings, bool) {
			a, ok := eff.Agent(id)
			return agent.AgentCeilings{Policy: a.Policy, Delegation: a.Delegation, Digest: a.Digest}, ok
		})
	if err != nil {
		return nil, err
	}
	def, _ := eff.Agent(agentID)
	if agentRule == agent.RuleAgentUser && !def.ForConversation() {
		return nil, fmt.Errorf("%w: %s", ErrAgentNotForConversation, agentID)
	}
	// An agent without its own list inherits: a child its parent agent's list, else (and for a
	// thread) the configured failover after the pinned model, exactly as before agents had lists.
	// The configured model only pins a new session.
	list := def.Models
	var agentFirst config.ModelRef
	if len(list) > 0 {
		agentFirst = list[0].Model
	} else if parent, ok := eff.Agent(req.parentAgent); req.child && ok && len(parent.Models) > 0 {
		list = parent.Models
	} else {
		for _, ref := range eff.Failover {
			list = append(list, config.AgentModel{Model: ref})
		}
	}
	ref, rule, decision := agent.ModelDecision(req.model, req.storedModel, agentFirst, eff.Model,
		agent.AgentSwitched(req.storedAgent, agentID),
		config.Digest([]byte(cfg.Global().Digest+"\n"+cfg.Workspace().Digest)))
	if ref == "" {
		return nil, fmt.Errorf("%w: no model was requested, pinned or configured", ErrUnknownModel)
	}
	resolved, err := cfg.Resolve(ref)
	if err != nil {
		return nil, err
	}
	if !resolved.ToolCalling {
		return nil, fmt.Errorf("%w: %s", ErrModelWithoutToolCalling, ref)
	}
	auto := &autoPlan{max: config.DefaultAutoMax, timeout: time.Duration(config.DefaultAutoTimeout) * time.Second}
	if eff.Auto != nil {
		auto.max, auto.timeout = eff.Auto.Max, eff.Auto.Timeout
		if eff.Auto.Model != "" {
			judge, err := cfg.Resolve(eff.Auto.Model)
			if err != nil {
				return nil, fmt.Errorf("effort.auto model %s: %w", eff.Auto.Model, err)
			}
			auto.judge = judge
		}
	}
	plan := &modelPlan{
		agentID: agentID, agentRule: agentRule, agentDecision: agentDecision, grant: grant, instructions: def.Instructions,
		session: ref, resolved: resolved, rule: rule, decision: decision,
		models: map[config.ModelRef]agent.Model{}, effort: eff.EffortDefault, effortFor: map[config.ModelRef]config.Effort{},
		auto: auto, checks: evaluator.Specs(eff.Checks),
		spawnAgents: eff.DelegationAgents(config.AgentInfo.SpawnEligible),
		taskAgents:  eff.DelegationAgents(config.AgentInfo.TaskEligible),
		trusted:     eff.Trusted,
		globalDir:   eff.GlobalDir,
		agentSource: def.Source,
		childEligible: (req.grant.Policy == config.PolicyReadOnly && def.SpawnEligible()) ||
			(req.grant.Policy == config.PolicyWorkspace && def.TaskEligible()),
	}
	plan.subagentMax = eff.SubagentMax
	plan.childProfileEffort = def.Effort
	if req.child {
		plan.childProfileAuthorized = eff.Trusted || cfg.Workspace().Digest == ""
	}
	for _, entry := range def.Models {
		if entry.Model == ref && entry.Effort != "" {
			plan.childProfileEffort = entry.Effort
			break
		}
	}
	if def.Effort != "" {
		plan.effort = def.Effort
	}
	for _, m := range list {
		if req.manual && !req.child && req.model != "" && m.Model != ref {
			continue
		}
		// Preserve the complete configured chain in decision evidence. Candidate
		// construction de-duplicates the pinned reference before dispatch.
		if !req.manual || req.child || req.model == "" {
			plan.failover = append(plan.failover, m.Model)
		}
		// A child replaces the default with its reserved primary effort. Even an
		// entry equal to today's default can then be a distinct fallback.
		if m.Effort != "" && (req.child || m.Effort != plan.effort) {
			plan.effortFor[m.Model] = m.Effort
		}
	}
	for _, candidate := range append([]config.ModelRef{ref}, plan.failover...) {
		if _, done := plan.models[candidate]; done {
			continue
		}
		m := resolved
		if candidate != ref {
			if m, err = cfg.Resolve(candidate); err != nil {
				return nil, fmt.Errorf("agent %s model %s: %w", agentID, candidate, err)
			}
		}
		tier := cmp.Or(req.tier, def.ServiceTier, m.ServiceTier)
		if err := config.ValidateServiceTier(m.Package, tier); err != nil {
			if candidate == ref && req.tier != "" {
				return nil, err
			}
			tier = ""
		}
		var pres agent.PresentationOptions
		if m.Profile != nil {
			pres = agent.PresentationOptions{
				ToolDescriptions: m.Profile.ToolDescriptions,
				Feedback:         m.Profile.Feedback,
			}
		}
		built := agent.Model{
			Ref: candidate, ProviderID: m.ProviderID, ModelID: m.ModelID,
			Context: m.Context, DefaultContext: !m.ContextSet, Output: m.Output, OutputSet: m.OutputSet,
			ToolCalling: m.ToolCalling, Efforts: m.Efforts, Price: m.Cost,
			InputModalities: m.InputModalities,
			ProviderPkg:     m.Package, Presentation: pres,
			RouteDigest: modelRouteDigest(m), CacheTTL: m.PromptCache,
			ServiceTier: tier,
		}
		plan.candidates = append(plan.candidates, m)
		plan.models[candidate] = built
	}
	return plan, nil
}

// modelRouteDigest identifies the actual wire, not the catalog alias, prices or
// optional request settings. Resolution has already selected the normalized
// package and the exact model ID sent by both adapters. Exclude credentials,
// headers, userinfo, query strings and fragments even from the hash input.
func modelRouteDigest(m config.ResolvedModel) string {
	endpoint, _ := wireroute.Endpoint(m.Package, m.BaseURL, m.Endpoint)
	u, err := url.Parse(endpoint)
	identity := [5]string{m.Package, m.ModelID, "logical", string(m.Ref)}
	if err == nil && u.Host != "" {
		host := strings.ToLower(u.Host)
		if u.Scheme == "https" {
			host = strings.TrimSuffix(host, ":443")
		} else if u.Scheme == "http" {
			host = strings.TrimSuffix(host, ":80")
		}
		identity = [5]string{m.Package, m.ModelID, u.Scheme, host, cmp.Or(u.EscapedPath(), "/")}
	}
	route, _ := json.Marshal(identity)
	return config.Digest(route)
}

// bindClients builds the provider client of every tool-calling candidate. It runs once the Run is admitted.
func (p *modelPlan) bindClients(factory ProviderFactory) error {
	for _, m := range p.candidates {
		if !m.ToolCalling {
			continue
		}
		v := p.models[m.Ref]
		client, err := factory(m)
		if err != nil {
			return fmt.Errorf("model %s: %w", m.Ref, err)
		}
		v.Client = client
		p.models[m.Ref] = v
	}
	return nil
}

// needsAuto reports whether any candidate of the run would request "auto": the override, or with no
// override the agent's default or a list entry.
func (p *modelPlan) needsAuto(override config.Effort) bool {
	if override != "" {
		return override == config.EffortAuto
	}
	if p.effort == config.EffortAuto {
		return true
	}
	for _, e := range p.effortFor {
		if e == config.EffortAuto {
			return true
		}
	}
	return false
}

// delegationAgent checks, against the configuration as it is now, that agentID may run a child of the
// launch kind eligible describes. It is the launch's last check before a child exists: the tool's
// enum was built at the parent's Start and a proposal may be started much later.
func (e *Engine) delegationAgent(agentID string, eligible func(config.AgentInfo) bool) error {
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return err
	}
	a, ok := cfg.Effective().Agent(agentID)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownAgent, agentID)
	}
	if !eligible(a) {
		return fmt.Errorf("%w: %s", ErrAgentUseMismatch, agentID)
	}
	return nil
}

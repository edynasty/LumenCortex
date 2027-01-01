package config

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"
)

// MergeProviderSettings applies a workspace provider's settings over the global ones (nil when the
// provider exists only in the workspace). Only a trusted workspace may do so: an untrusted one gets
// ErrUntrustedOverride, and the loader drops the entry with a warning.
//
// Fields merge one by one; a headers set, even an empty one, replaces the global set. Changing baseURL or
// endpoint, which would send the global credential elsewhere, needs the workspace's own apiKey, a
// reference different from the global one, or ErrCredentialRedirect results. A redirected provider
// never inherits the global headers, which may carry credentials too.
func MergeProviderSettings(global *ProviderSettings, ws ProviderSettings, trusted bool) (ProviderSettings, error) {
	if !trusted {
		return ProviderSettings{}, ErrUntrustedOverride
	}
	if global == nil {
		return cloneSettings(ws), nil
	}
	redirect := (ws.BaseURL != "" && ws.BaseURL != global.BaseURL) ||
		(ws.Endpoint != "" && ws.Endpoint != global.Endpoint)
	if redirect && (ws.APIKey == "" || ws.APIKey == global.APIKey) {
		return ProviderSettings{}, ErrCredentialRedirect
	}
	out := cloneSettings(*global)
	if redirect {
		out.Headers = nil
	}
	if ws.BaseURL != "" {
		out.BaseURL = ws.BaseURL
	}
	if ws.Endpoint != "" {
		out.Endpoint = ws.Endpoint
	}
	if ws.APIKey != "" {
		out.APIKey = ws.APIKey
	}
	if ws.Headers != nil {
		out.Headers = maps.Clone(ws.Headers)
	}
	if ws.PromptCache != "" {
		out.PromptCache = ws.PromptCache
	}
	if ws.ServiceTier != "" {
		out.ServiceTier = ws.ServiceTier
	}
	if ws.TimeoutSeconds != 0 {
		out.TimeoutSeconds = ws.TimeoutSeconds
	}
	if ws.IdleTimeoutSeconds != 0 {
		out.IdleTimeoutSeconds = ws.IdleTimeoutSeconds
	}
	return out, nil
}

func (c *Config) merge(source string) error {
	g, w := c.global.File, c.workspace.File
	trusted := c.eff.Trusted

	model := g.Model
	failover := slices.Clone(g.Failover)
	effort := cloneEffortPolicy(g.Effort)

	drop := func(key, what string) {
		c.eff.Warnings = append(c.eff.Warnings, c.untrustedWarning(key, what))
	}

	if len(w.TrustedWorkspaces) > 0 {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnUntrustedOverride, Path: c.workspace.Path, Key: "trustedWorkspaces", Err: ErrUntrustedOverride,
			Message: fmt.Sprintf("ignored trustedWorkspaces in %s: trust is read from the global file %s only",
				c.workspace.Path, c.global.Path),
		})
	}
	if w.DisabledTools != nil {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "disabledTools",
			Message: fmt.Sprintf("ignored disabledTools in %s: use the global file %s or the workspace tool policy", c.workspace.Path, c.global.Path),
		})
	}
	c.eff.DisabledTools = g.DisabledTools
	// Concurrency bounds this machine's resources: a project file never changes it, trusted or not.
	if w.Concurrency != nil {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "concurrency",
			Message: fmt.Sprintf("ignored concurrency in %s: concurrency limits are read from the global file %s only",
				c.workspace.Path, c.global.Path),
		})
	}
	c.eff.Concurrency = g.Concurrency.Limits()
	// Execution bounds this machine's processes and log too: global file only.
	if w.Execution != nil {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "execution",
			Message: fmt.Sprintf("ignored execution in %s: execution limits are read from the global file %s only",
				c.workspace.Path, c.global.Path),
		})
	}
	c.eff.Execution = g.Execution.Limits()
	if w.Harnesses != nil {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "harnesses",
			Message: fmt.Sprintf("ignored harnesses in %s: external harnesses are read from the global file %s only",
				c.workspace.Path, c.global.Path),
		})
	}
	c.eff.Harnesses = g.Harnesses
	// A project may narrow exposure, never undo a machine-wide opt-out.
	if g.ACP != nil {
		c.eff.ACP = *g.ACP
	}
	if trusted && w.ACP != nil && !Enabled(w.ACP.ExposeHarnesses, true) {
		c.eff.ACP = *w.ACP
	}
	// The worktree quarantine vault lives under this machine's state: global file only.
	if w.WorktreeQuarantine != nil {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "worktreeQuarantine",
			Message: fmt.Sprintf("ignored worktreeQuarantine in %s: quarantine vault limits are read from the global file %s only",
				c.workspace.Path, c.global.Path),
		})
	}
	c.eff.WorktreeQuarantine = g.WorktreeQuarantine.Limits()
	// Language servers are processes on this machine too, and a workspace file must not name a
	// command: global file only.
	if w.LSP != nil {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "lsp",
			Message: fmt.Sprintf("ignored lsp in %s: language server settings are read from the global file %s only",
				c.workspace.Path, c.global.Path),
		})
	}
	c.eff.LSP = g.LSP.Limits()
	if w.DAP != nil {
		c.eff.Warnings = append(c.eff.Warnings, Warning{
			Code: WarnGlobalOnly, Path: c.workspace.Path, Key: "dap",
			Message: fmt.Sprintf("ignored dap in %s: debug adapter settings are read from the global file %s only",
				c.workspace.Path, c.global.Path),
		})
	}
	c.eff.DAP = g.DAP.limits(trusted)
	if err := c.mergeSkills(); err != nil {
		return err
	}
	c.eff.Features = Features{DAP: "off", Notebooks: "auto"}.over(g.Features)
	if trusted {
		c.eff.Features = c.eff.Features.over(w.Features)
	} else if w.Features != nil {
		drop("features", "feature overrides")
	}

	overrides := w.Providers
	if !trusted {
		for _, id := range sortedKeys(overrides) {
			drop("providers."+id, "provider "+id)
		}
		overrides = nil
	}
	providers, mergeErr := mergedCatalog(g.Providers, overrides, c.workspace.Path)
	if mergeErr != nil {
		return mergeErr
	}
	// A trusted project can replace an API key without making the old
	// credential safe to pass to children. Never accept untrusted env names.
	c.eff.Execution.bindProviderEnv(g.Providers, overrides)
	c.mergeChecks()

	// An untrusted workspace may only choose among the models of global providers. Providers is
	// still the global catalog here, because the loop above dropped every workspace provider.
	if w.Model != "" {
		if trusted || validateAgentModels("model", []AgentModel{{Model: w.Model}}, providers) == nil {
			model = w.Model
		} else {
			drop("model", "model "+string(w.Model))
		}
	}
	if w.Failover != nil {
		if trusted || allModels(providers, w.Failover) {
			failover = slices.Clone(w.Failover)
		} else {
			drop("failover", "failover list")
		}
	}
	if w.Effort != nil {
		effort = cloneEffortPolicy(w.Effort)
		// An untrusted workspace may choose only among the models of global providers, like
		// failover and agent models. An auto judge it names elsewhere is ignored (the heuristic
		// classifier still applies).
		if effort.Auto != nil && effort.Auto.Model != "" && !trusted && !hasModel(providers, effort.Auto.Model) {
			drop("effort.auto.model", "effort.auto.model "+string(effort.Auto.Model))
			effort.Auto.Model = ""
		}
	}

	refs := append([]ModelRef{model}, failover...)
	if effort != nil && effort.Auto != nil && effort.Auto.Model != "" {
		refs = append(refs, effort.Auto.Model)
	}
	for _, ref := range refs {
		if ref != "" && !hasModel(providers, ref) {
			return fmt.Errorf("%w: model reference %q: %w", ErrInvalidConfig, ref, ErrUnknownModel)
		}
	}
	c.providers = providers
	c.eff.Model, c.eff.Failover = model, failover
	// Preset conversion needs the merged catalog; building it here keeps one source for a load.
	c.eff.Catalog = c.Catalog()
	if effort != nil {
		c.eff.EffortDefault = effort.Default
		c.eff.Auto = resolvedAutoPolicy(effort.Auto)
		c.eff.SubagentMax = effort.SubagentMax
		if g.Effort != nil {
			c.eff.SubagentMax = MinEffort(c.eff.SubagentMax, g.Effort.SubagentMax)
		}
	}
	if err := c.mergeSources(source, drop); err != nil {
		return err
	}
	explicit, err := c.mergeRoles(drop)
	if err != nil {
		return err
	}
	defs, err := c.mergeAgents(drop)
	if err != nil {
		return err
	}
	if c.eff.Agents, err = c.agentCatalog(defs, providers); err != nil {
		return err
	}
	if err = c.bindSourceAgents(); err != nil {
		return err
	}
	if err = c.bindAgentRoles(c.eff.Agents, explicit); err != nil {
		return err
	}
	if err = c.bindAgentRoles(c.eff.DisabledAgents, explicit); err != nil {
		return err
	}
	if err := c.mergeMaintenance(drop); err != nil {
		return err
	}
	return c.eff.resolveAuxiliaries()
}

func (c *Config) mergeChecks() {
	checks := cloneChecks(c.global.File.Checks)
	if checks == nil {
		checks = map[string]Check{}
	}
	for id, check := range checks {
		check.Source = CheckSourceGlobal
		checks[id] = check
	}
	w := c.workspace.File
	for _, id := range sortedKeys(w.Checks) {
		if !c.eff.Trusted {
			c.eff.Warnings = append(c.eff.Warnings, c.untrustedWarning("checks."+id, "check "+id))
			continue
		}
		check := cloneCheck(w.Checks[id])
		check.Source = CheckSourceWorkspace
		checks[id] = check
	}
	c.eff.Checks = checks
}
func (c *Config) untrustedWarning(key, what string) Warning {
	return Warning{
		Code: WarnUntrustedOverride, Path: c.workspace.Path, Key: key,
		TrustEntry: c.eff.Workspace, TrustFile: c.global.Path, Err: ErrUntrustedOverride,
		Message: fmt.Sprintf("ignored %s in %s: workspace %s is not trusted, so the global configuration applies. "+
			"To use it, add %q to trustedWorkspaces in %s",
			what, c.workspace.Path, c.eff.Workspace, c.eff.Workspace, c.global.Path),
	}
}

func hasModel(providers map[string]Provider, ref ModelRef) bool {
	pid, key, ok := ref.Split()
	if !ok {
		return false
	}
	_, found := providers[pid].Models[key]
	return found
}

func allModels(providers map[string]Provider, refs []ModelRef) bool {
	for _, r := range refs {
		if !hasModel(providers, r) {
			return false
		}
	}
	return true
}

// mergeProvider applies a trusted workspace provider entry over the global one with the same id
// (nil when the id is workspace-only), field by field.
// A trusted project can change a protocol while inheriting model or provider
// settings. Check the same effective catalog before publishing and loading.
func mergedCatalog(global, overrides map[string]Provider, path string) (map[string]Provider, error) {
	providers := cloneProviders(global)
	if providers == nil {
		providers = map[string]Provider{}
	}
	for _, id := range sortedKeys(overrides) {
		gp, ok := providers[id]
		var base *Provider
		if ok {
			base = &gp
		}
		merged, err := mergeProvider(base, overrides[id])
		if err != nil {
			return nil, fmt.Errorf("%w: workspace provider %q in %s: %w", ErrInvalidConfig, id, path, err)
		}
		providers[id] = merged
	}
	if err := validatePromptCaches(providers, true); err != nil {
		return nil, err
	}
	if err := ValidateProviderReasoning(providers); err != nil {
		return nil, err
	}
	return providers, nil
}

func mergeProvider(global *Provider, ws Provider) (Provider, error) {
	out := Provider{}
	var gs *ProviderSettings
	if global != nil {
		out = cloneProvider(*global)
		gs = global.Settings
	}
	if ws.Name != "" {
		out.Name = ws.Name
	}
	if ws.Package != "" {
		out.Package = ws.Package
	}
	if gs != nil || ws.Settings != nil {
		var wsSettings ProviderSettings
		if ws.Settings != nil {
			wsSettings = *ws.Settings
		}
		merged, err := MergeProviderSettings(gs, wsSettings, true)
		if err != nil {
			return Provider{}, err
		}
		out.Settings = &merged
	}
	for _, key := range sortedKeys(ws.Models) {
		if out.Models == nil {
			out.Models = map[string]Model{}
		}
		out.Models[key] = mergeModel(out.Models[key], ws.Models[key])
	}
	return out, nil
}

func mergeModel(base, ws Model) Model {
	out := cloneModel(base)
	if ws.Name != "" {
		out.Name = ws.Name
	}
	if ws.ModelID != "" {
		out.ModelID = ws.ModelID
	}
	if ws.PromptCache != "" {
		out.PromptCache = ws.PromptCache
	}
	if ws.ServiceTier != "" {
		out.ServiceTier = ws.ServiceTier
	}
	if ws.Limit != nil {
		l := Limit{}
		if out.Limit != nil {
			l = *out.Limit
		}
		if ws.Limit.Context != 0 {
			l.Context = ws.Limit.Context
		}
		if ws.Limit.Output != 0 {
			l.Output = ws.Limit.Output
		}
		out.Limit = &l
	}
	if ws.Reasoning != nil {
		r := Reasoning{}
		if out.Reasoning != nil {
			r = *out.Reasoning
		}
		if ws.Reasoning.Format != "" {
			r.Format = ws.Reasoning.Format
		}
		if ws.Reasoning.Efforts != nil {
			r.Efforts = slices.Clone(ws.Reasoning.Efforts)
		}
		if ws.Reasoning.Echo != "" {
			r.Echo = ws.Reasoning.Echo
		}
		out.Reasoning = &r
	}
	if ws.ToolCalling != nil {
		v := *ws.ToolCalling
		out.ToolCalling = &v
	}
	if ws.Modalities != nil {
		out.Modalities = &Modalities{Input: slices.Clone(ws.Modalities.Input)}
	}
	if ws.Cost != nil {
		out.Cost = ws.Cost.clone()
	}
	if ws.Profile != nil {
		p := *ws.Profile
		if ws.Profile.Budget != nil {
			b := *ws.Profile.Budget
			p.Budget = &b
		}
		out.Profile = &p
	}
	return out
}

func cloneDocument(d Document) Document {
	d.File = cloneFile(d.File)
	return d
}

// ExposesHarnesses is the ACP server's admission gate, including on rebind.
func (e Effective) ExposesHarnesses() bool {
	return e.Trusted && Enabled(e.ACP.ExposeHarnesses, true)
}

var builtinHarnesses = map[string]Harness{
	"omp":      {Label: "OMP", LoginCommand: "omp login"},
	"agy":      {Label: "Antigravity", LoginCommand: "agy acp --login"},
	"opencode": {Label: "OpenCode", LoginCommand: "opencode auth login"},
}

// HarnessRegistry returns an independent launch catalog without probing any
// executable or reading credentials. Only built-ins may use PATH discovery.
func (e Effective) HarnessRegistry() map[string]Harness {
	out := maps.Clone(builtinHarnesses)
	for id, spec := range e.Harnesses {
		if !ValidExternalHarnessID(id) || NativeHarnessPath(spec.Path) {
			// A forbidden built-in override must not fall back to PATH.
			delete(out, id)
			continue
		}
		preset := out[id]
		spec.Label = cmp.Or(spec.Label, preset.Label, id)
		spec.LoginCommand = cmp.Or(spec.LoginCommand, preset.LoginCommand)
		out[id] = spec.clone()
	}
	for id, spec := range out {
		if spec.Args == nil {
			spec.Args = []string{"acp"}
			out[id] = spec
		}
	}
	return out
}

func (h Harness) clone() Harness {
	h.Args = slices.Clone(h.Args)
	h.EnvPassthrough = slices.Clone(h.EnvPassthrough)
	h.MCPServers = slices.Clone(h.MCPServers)
	return h
}

func cloneHarnesses(in map[string]Harness) map[string]Harness {
	out := maps.Clone(in)
	for name, h := range out {
		out[name] = h.clone()
	}
	return out
}

func cloneFile(f File) File {
	out := f
	out.Failover = slices.Clone(f.Failover)
	out.DisabledTools = slices.Clone(f.DisabledTools)
	out.Harnesses = cloneHarnesses(f.Harnesses)
	if f.ACP != nil {
		out.ACP = &ACP{ExposeHarnesses: cloneFlag(f.ACP.ExposeHarnesses)}
	}
	out.Roles = cloneRoles(f.Roles)
	if f.Compaction != nil {
		v := f.Compaction.clone()
		out.Compaction = &v
	}
	if f.Storage != nil {
		v := *f.Storage
		out.Storage = &v
	}
	if f.Title != nil {
		v := *f.Title
		v.Enabled = cloneFlag(v.Enabled)
		out.Title = &v
	}
	if f.Reasoning != nil {
		out.Reasoning = &ReasoningDisplay{Persist: cloneFlag(f.Reasoning.Persist)}
	}
	if f.Skills != nil {
		s := f.Skills.clone()
		out.Skills = &s
	}
	out.Effort = cloneEffortPolicy(f.Effort)
	out.Agents = cloneAgents(f.Agents)
	out.Sources = cloneSources(f.Sources)
	if f.Features != nil {
		features := f.Features.clone()
		out.Features = &features
	}
	if f.DAP != nil {
		dap := f.DAP.clone()
		out.DAP = &dap
	}
	if f.Concurrency != nil {
		limits := *f.Concurrency
		out.Concurrency = &limits
	}
	if f.Execution != nil {
		execution := *f.Execution
		execution.Watchdog = f.Execution.Watchdog.clone()
		execution.PathPrepend, execution.Env = slices.Clone(f.Execution.PathPrepend), maps.Clone(f.Execution.Env)
		if f.Execution.Budget != nil {
			b := *f.Execution.Budget
			execution.Budget = &b
		}
		if f.Execution.Retry != nil {
			r := *f.Execution.Retry
			execution.Retry = &r
		}
		out.Execution = &execution
	}
	if f.WorktreeQuarantine != nil {
		q := *f.WorktreeQuarantine
		out.WorktreeQuarantine = &q
	}
	out.Providers = cloneProviders(f.Providers)
	out.Checks = cloneChecks(f.Checks)
	out.TrustedWorkspaces = slices.Clone(f.TrustedWorkspaces)
	return out
}

// resolvedAutoPolicy applies the documented defaults to effort.auto: an xhigh ceiling, an 8 second
// judge timeout, clamped to the schema's 1..60 range. A ceiling that is not a concrete level falls
// back to the default; the schema rejects it before it gets here.
func resolvedAutoPolicy(a *AutoEffort) *AutoEffortPolicy {
	if a == nil {
		return nil
	}
	ceiling := a.Max
	if !ceiling.IsLevel() {
		ceiling = DefaultAutoMax
	}
	seconds := a.TimeoutSeconds
	if seconds <= 0 {
		seconds = DefaultAutoTimeout
	}
	seconds = min(max(seconds, 1), 60)
	return &AutoEffortPolicy{Model: a.Model, Max: ceiling, Timeout: time.Duration(seconds) * time.Second}
}

func cloneEffortPolicy(p *EffortPolicy) *EffortPolicy {
	if p == nil {
		return nil
	}
	out := *p
	if p.Auto != nil {
		a := *p.Auto
		out.Auto = &a
	}
	return &out
}

func cloneProviders(in map[string]Provider) map[string]Provider {
	if in == nil {
		return nil
	}
	out := make(map[string]Provider, len(in))
	for id, p := range in {
		out[id] = cloneProvider(p)
	}
	return out
}

func cloneProvider(p Provider) Provider {
	out := p
	if p.Settings != nil {
		s := cloneSettings(*p.Settings)
		out.Settings = &s
	}
	if p.Models != nil {
		out.Models = make(map[string]Model, len(p.Models))
		for k, m := range p.Models {
			out.Models[k] = cloneModel(m)
		}
	}
	return out
}

func cloneSettings(s ProviderSettings) ProviderSettings {
	s.Headers = maps.Clone(s.Headers)
	return s
}

func cloneModel(m Model) Model {
	out := m
	if m.Limit != nil {
		l := *m.Limit
		out.Limit = &l
	}
	if m.Reasoning != nil {
		r := *m.Reasoning
		r.Efforts = slices.Clone(m.Reasoning.Efforts)
		out.Reasoning = &r
	}
	if m.ToolCalling != nil {
		v := *m.ToolCalling
		out.ToolCalling = &v
	}
	if m.Modalities != nil {
		out.Modalities = &Modalities{Input: slices.Clone(m.Modalities.Input)}
	}
	out.Cost = m.Cost.clone()
	if m.Profile != nil {
		p := *m.Profile
		if m.Profile.Budget != nil {
			b := *m.Profile.Budget
			p.Budget = &b
		}
		out.Profile = &p
	}
	return out
}

func cloneChecks(in map[string]Check) map[string]Check {
	if in == nil {
		return nil
	}
	out := make(map[string]Check, len(in))
	for id, c := range in {
		out[id] = cloneCheck(c)
	}
	return out
}

func cloneCheck(c Check) Check {
	c.Files = slices.Clone(c.Files)
	c.ReadOnlyDeps = slices.Clone(c.ReadOnlyDeps)
	if c.Required != nil {
		v := *c.Required
		c.Required = &v
	}
	return c
}

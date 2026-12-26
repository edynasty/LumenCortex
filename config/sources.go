package config

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
)

// Source is a named routing overlay, not another provider or agent definition.
// Omitted lists inherit; an explicit empty list removes inherited candidates.
type Source struct {
	Name        string                  `json:"name,omitempty"`
	Description string                  `json:"description,omitempty"`
	Model       ModelRef                `json:"model,omitempty"`
	Failover    []ModelRef              `json:"failover,omitzero"`
	Effort      Effort                  `json:"effort,omitempty"`
	AgentModels map[string][]AgentModel `json:"agentModels,omitzero"`
}

func cloneSources(in map[string]Source) map[string]Source {
	out := maps.Clone(in)
	for id, s := range out {
		s.Failover = slices.Clone(s.Failover)
		s.AgentModels = maps.Clone(s.AgentModels)
		for agent, models := range s.AgentModels {
			s.AgentModels[agent] = slices.Clone(models)
		}
		out[id] = s
	}
	return out
}

// Select the profile before resolving roles. Neither a workspace routing
// profile nor its selection is accepted without trust.
func (c *Config) mergeSources(selected string, drop func(key, what string)) error {
	g, w := c.global.File, c.workspace.File
	e := &c.eff
	e.Sources = g.Sources
	active := g.ActiveSource
	if e.Trusted {
		active = cmp.Or(w.ActiveSource, active)
		if w.Sources != nil {
			e.Sources = make(map[string]Source, len(g.Sources)+len(w.Sources))
			maps.Copy(e.Sources, g.Sources)
			for id, overlay := range w.Sources {
				base := g.Sources[id]
				overlay.Name = cmp.Or(overlay.Name, base.Name)
				overlay.Description = cmp.Or(overlay.Description, base.Description)
				overlay.Model = cmp.Or(overlay.Model, base.Model)
				overlay.Effort = cmp.Or(overlay.Effort, base.Effort)
				if overlay.Failover == nil {
					overlay.Failover = base.Failover
				}
				if overlay.AgentModels == nil {
					overlay.AgentModels = base.AgentModels
				}
				e.Sources[id] = overlay
			}
		}
	} else {
		for _, id := range sortedKeys(w.Sources) {
			drop("sources."+id, "source "+id)
		}
		if w.ActiveSource != "" {
			drop("activeSource", "source selection")
		}
	}
	if active != "" {
		if _, ok := e.Sources[active]; !ok {
			return invalid("activeSource: unknown source %q", active)
		}
	}
	e.ActiveSource = cmp.Or(selected, active)
	if e.ActiveSource == "" {
		return nil
	}
	s, ok := e.Sources[e.ActiveSource]
	if !ok {
		return invalid("unknown source %q", e.ActiveSource)
	}
	e.Model = cmp.Or(s.Model, e.Model)
	if s.Failover != nil {
		e.Failover = s.Failover
	}
	e.EffortDefault = cmp.Or(s.Effort, e.EffortDefault)
	return nil
}

// The default agent's own list would otherwise shadow the selected
// model/failover. Explicit agentModels.agent still outranks both.
func (s Source) agentRoute(id string) ([]AgentModel, bool) {
	models, override := s.AgentModels[id]
	return models, override || id == AgentDefault && (s.Model != "" || s.Failover != nil)
}

// Validate against the completed catalog. Only the effective copy receives
// the selected routes, never the definitions in either editable document.
func (c *Config) bindSourceAgents() error {
	e := &c.eff
	for _, id := range sortedKeys(e.Sources) {
		if err := c.validateSource(id, e.Sources[id]); err != nil {
			return err
		}
	}
	if e.ActiveSource == "" {
		return nil
	}
	s := e.Sources[e.ActiveSource]
	for i := range e.Agents {
		a := &e.Agents[i]
		if models, override := s.agentRoute(a.ID); override {
			a.role = ""
			a.Models = models
			a.Digest = agentDigest(*a)
		}
	}
	return nil
}

// Validate inactive profiles as well: every profile advertised to a client must
// be selectable against this catalog, including its delegated agent routes.
func (c *Config) validateSource(id string, s Source) error {
	path := "sources." + id
	if s.Model != "" {
		if err := validateAgentModels(path+".model", []AgentModel{{Model: s.Model}}, c.providers); err != nil {
			return err
		}
	}
	for i, ref := range s.Failover {
		if !hasModel(c.providers, ref) {
			return fmt.Errorf("%w: %s.failover[%d] %q: %w", ErrInvalidConfig, path, i, ref, ErrUnknownModel)
		}
	}
	for _, agent := range sortedKeys(s.AgentModels) {
		at := path + ".agentModels." + agent
		// A saved route is valid while its agent is disabled. Selection still
		// applies only to the active catalog above; a profile cannot enable it.
		matches := func(a AgentInfo) bool { return a.ID == agent }
		catalog := c.eff.Agents
		i := slices.IndexFunc(catalog, matches)
		if i < 0 {
			catalog = c.eff.DisabledAgents
			i = slices.IndexFunc(catalog, matches)
			if i < 0 {
				return invalid("%s: unknown agent", at)
			}
		}
		if err := validateAgentModels(at, s.AgentModels[agent], c.providers); err != nil {
			return err
		}
		if err := validateAgentTier(at, catalog[i].ServiceTier, s.AgentModels[agent], c.providers); err != nil {
			return err
		}
	}
	return nil
}

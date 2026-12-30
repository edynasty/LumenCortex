package config

import "path/filepath"

// LoadBot loads the global provider route and ceilings without enumerating
// project files, shared Markdown agents, skills, or machine integrations. A
// Home is not a project, even if its work directory appears in the trust list.
func LoadBot() (*Config, error) {
	dir, err := GlobalDir()
	if err != nil {
		return nil, err
	}
	doc, err := ReadDocument(filepath.Join(dir, FileName))
	if err != nil {
		return nil, err
	}
	g := doc.File
	// Keep model choices, not an agent's instructions or authority. Only the
	// default native agent can own a manual Turn. Other source overrides can
	// refer to Markdown agents intentionally absent from this catalog.
	doc.File = File{
		Providers: g.Providers, Model: g.Model, Failover: g.Failover, Roles: g.Roles,
		Effort: g.Effort, Execution: g.Execution, DisabledTools: g.DisabledTools,
		ActiveSource: g.ActiveSource,
	}
	if a, ok := g.Agents[AgentDefault]; ok {
		doc.File.Agents = map[string]Agent{AgentDefault: {
			Model: a.Model, Models: a.Models, Effort: a.Effort, ServiceTier: a.ServiceTier, Enabled: a.Enabled,
		}}
	}
	if src, ok := g.Sources[g.ActiveSource]; ok {
		for id := range src.AgentModels {
			if id != AgentDefault {
				delete(src.AgentModels, id)
			}
		}
		doc.File.Sources = map[string]Source{g.ActiveSource: src}
	}
	// Deliberately leave both discovery roots empty throughout merge.
	c := &Config{global: doc}
	if err := c.merge(""); err != nil {
		return nil, err
	}
	e := &c.eff
	e.Title.Enabled = new(bool)
	e.Compaction.Enabled = new(bool)
	e.Reasoning.Persist = new(bool)
	e.Features.Notebooks = "off"
	// An auto judge is another model request independent of the manual Turn.
	e.Auto = nil
	if e.EffortDefault == EffortAuto {
		e.EffortDefault = ""
	}
	for i := range e.Agents {
		a := &e.Agents[i]
		a.Instructions = ""
		if a.Effort == EffortAuto {
			a.Effort = ""
		}
		for j := range a.Models {
			if a.Models[j].Effort == EffortAuto {
				a.Models[j].Effort = ""
			}
		}
		a.Digest = agentDigest(*a)
	}
	return c, nil
}

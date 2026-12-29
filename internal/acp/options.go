package acp

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/provider"
)

var permissionModes = [...]struct{ id, name string }{
	{"full", "Full Access"},
	{"workspace", "Workspace Write"},
	{"read-only", "Read Only"},
}

// Keep only picker data; even ModelInfo contains credential environment names.
type catalogModel struct {
	ref       config.ModelRef
	name      string
	context   int
	efforts   []config.Effort
	preferred config.Effort
	image     bool
	pkg       string
	tier      string
}

type selection struct {
	mode         string
	model        config.ModelRef
	manual       bool // only an explicit model selection disables role failover
	effort       config.Effort
	override     config.Effort // empty preserves Core's per-candidate default and failover rules
	tier         string
	tierOverride string         // empty inherits each candidate's configured service tier
	catalog      []catalogModel // immutable, ordered by ref
}

// The configured effort list may exceed what the chosen wire format encodes.
// Resolve is credential-free and does not create a provider or an Engine.
func pickerCatalog(cfg *config.Config) config.Effective {
	eff := cfg.Effective()
	for i, m := range eff.Catalog {
		if !m.ToolCalling || len(m.Efforts) == 0 {
			continue
		}
		resolved, err := cfg.Resolve(m.Ref)
		if err != nil {
			eff.Catalog[i].Efforts = nil
			continue
		}
		eff.Catalog[i].Efforts = slices.DeleteFunc(slices.Clone(m.Efforts), func(level config.Effort) bool {
			return provider.EffortEncoding(resolved, level) == ""
		})
	}
	return eff
}

func newSelection(eff config.Effective, mode string, pinned config.ModelRef, agentID string) (selection, error) {
	var c selection
	profile, _ := eff.Agent(cmp.Or(agentID, config.AgentDefault))
	var first config.ModelRef
	if len(profile.Models) > 0 {
		first = profile.Models[0].Model
	}
	if err := c.set("mode", mode); err != nil {
		return selection{}, err
	}
	levels := config.EffortLevels()
	for _, m := range eff.Catalog {
		if !m.ToolCalling {
			continue
		}
		entry := catalogModel{ref: m.Ref, name: cmp.Or(m.ModelName, string(m.Ref)), context: m.Context}
		entry.image = slices.Contains(m.InputModalities, "image")
		entry.pkg = m.Package
		entry.tier = cmp.Or(profile.ServiceTier, m.ServiceTier, "none")
		if config.ValidateServiceTier(m.Package, entry.tier) != nil {
			entry.tier = "none" // A cross-protocol candidate cannot inherit every agent tier.
		}
		entry.preferred = cmp.Or(profile.Effort, eff.EffortDefault)
		for _, candidate := range profile.Models {
			if candidate.Model == m.Ref && candidate.Effort != "" {
				entry.preferred = candidate.Effort
				break
			}
		}
		for _, level := range levels {
			if slices.Contains(m.Efforts, level) {
				entry.efforts = append(entry.efforts, level)
			}
		}
		c.catalog = append(c.catalog, entry)
	}
	if len(c.catalog) == 0 {
		c.effort = config.EffortAuto
		return c, nil
	}
	slices.SortFunc(c.catalog, func(a, b catalogModel) int { return cmp.Compare(a.ref, b.ref) })
	// A saved session's old model may no longer be in this workspace's catalog.
	current := cmp.Or(c.lookup(pinned), c.lookup(first), c.lookup(eff.Model), &c.catalog[0])
	c.selectModel(current)
	return c, nil
}

func (c selection) lookup(ref config.ModelRef) *catalogModel {
	i, found := slices.BinarySearchFunc(c.catalog, ref, func(m catalogModel, ref config.ModelRef) int {
		return cmp.Compare(m.ref, ref)
	})
	if !found {
		return nil
	}
	return &c.catalog[i]
}

func (c selection) contextSize(ref config.ModelRef) int {
	if m := c.lookup(ref); m != nil {
		return m.context
	}
	return 0
}

// A manual effort locks failover to candidates with the same wire semantics
// (agent.lockedFailover). Check before NewSession commits a draft attachment.
func (c selection) acceptsImages(cfg *config.Config, eff config.Effective, agentID string) bool {
	primary, err := cfg.Resolve(c.model)
	if err != nil || !primary.ToolCalling {
		return false
	}
	if slices.Contains(primary.InputModalities, "image") {
		return true
	}
	if c.manual {
		return false
	}
	eligible := func(ref config.ModelRef) bool {
		m, err := cfg.Resolve(ref)
		if err != nil || !m.ToolCalling || !slices.Contains(m.InputModalities, "image") {
			return false
		}
		if !c.override.IsLevel() {
			return true
		}
		key := provider.EffortEncoding(primary, c.override)
		return key != "" && key == provider.EffortEncoding(m, c.override)
	}
	profile, _ := eff.Agent(cmp.Or(agentID, config.AgentDefault))
	if len(profile.Models) > 0 {
		return slices.ContainsFunc(profile.Models, func(m config.AgentModel) bool { return eligible(m.Model) })
	}
	return slices.ContainsFunc(eff.Failover, eligible)
}

// Revalidate explicit settings against the new picker, not the last model
// saved by a turn. Inherited defaults and automatic failover stay automatic.
func (c *selection) restore(previous selection) {
	c.mode = previous.mode
	current := c.lookup(c.model)
	if previous.manual {
		if chosen := c.lookup(previous.model); chosen != nil {
			current, c.manual = chosen, true
		}
	}
	if current != nil {
		c.override, c.tierOverride = previous.override, previous.tierOverride
		c.selectModel(current)
	}
}

func (c *selection) selectModel(m *catalogModel) {
	c.model = m.ref
	if config.ValidateServiceTier(m.pkg, c.tierOverride) != nil {
		c.tierOverride = ""
	}
	c.tier = cmp.Or(c.tierOverride, m.tier)
	if c.override.IsLevel() && !slices.Contains(m.efforts, c.override) {
		c.override = "" // fall back to this route's default, not an explicit auto request
	}
	c.effort = cmp.Or(c.override, m.preferred)
	if !slices.Contains(m.efforts, c.effort) {
		c.effort = config.EffortAuto
	}
}

func (c *selection) set(key, value string) error {
	switch key {
	case "mode":
		for _, m := range permissionModes {
			if value == m.id {
				c.mode = value
				return nil
			}
		}
		return errors.New("unknown permission mode")
	case "model":
		m := c.lookup(config.ModelRef(value))
		if m == nil {
			return errors.New("model is unavailable or does not support tool calling")
		}
		c.selectModel(m)
		c.manual = true
	case "service_tier":
		m := c.lookup(c.model)
		if m == nil || value == "" {
			return errors.New("unsupported service tier for the current model")
		}
		if config.ValidateServiceTier(m.pkg, value) != nil {
			if value == "fast" && config.ValidateServiceTier(m.pkg, "priority") == nil {
				value = "priority"
			} else {
				return errors.New("unsupported service tier for the current model")
			}
		}
		c.tier, c.tierOverride = value, value
	case "thought_level":
		level := config.Effort(value)
		m := c.lookup(c.model)
		if m == nil || (level != config.EffortAuto && !slices.Contains(m.efforts, level)) {
			return errors.New("unsupported reasoning effort for the current model")
		}
		c.effort, c.override = level, level
	default:
		return errors.New("unknown session configuration option")
	}
	return nil
}

func selectOption(id, name, current string, options []map[string]any) map[string]any {
	return map[string]any{
		"type": "select", "id": id, "category": id, "name": name,
		"currentValue": current, "options": options,
	}
}

func effortLabel(e config.Effort) string {
	if e == config.EffortXHigh {
		return "Extra High"
	}
	return strings.ToUpper(string(e[:1])) + string(e[1:])
}

func (c selection) describe() map[string]any {
	var modes, modeOptions []map[string]any
	for _, mode := range permissionModes {
		modes = append(modes, map[string]any{"id": mode.id, "name": mode.name})
		modeOptions = append(modeOptions, map[string]any{"value": mode.id, "name": mode.name})
	}
	options := []map[string]any{selectOption("mode", "Mode", c.mode, modeOptions)}
	result := map[string]any{
		"modes":         map[string]any{"currentModeId": c.mode, "availableModes": modes},
		"configOptions": options,
	}
	current := c.lookup(c.model)
	if current == nil {
		return result
	}

	var models, modelOptions []map[string]any
	addModel := func(m *catalogModel) {
		id := string(m.ref)
		levels := []map[string]any{{"id": "auto", "label": "Auto"}}
		for _, e := range m.efforts {
			levels = append(levels, map[string]any{"id": string(e), "label": effortLabel(e)})
		}
		mTiers := config.ServiceTiers(m.pkg)
		if mTiers == nil {
			mTiers = []string{}
		}
		meta := map[string]any{
			"contextWindow": m.context, "supportsImageInput": m.image,
			"supportsReasoningEffort": len(m.efforts) > 0, "reasoningEfforts": levels,
			"serviceTiers":       mTiers,
			"defaultServiceTier": m.tier,
			"supportsFastMode":   slices.Contains(mTiers, "priority"),
		}
		models = append(models, map[string]any{"modelId": id, "name": m.name, "_meta": meta})
		modelOptions = append(modelOptions, map[string]any{"value": id, "name": m.name, "_meta": meta})
	}
	addModel(current)
	for i := range c.catalog {
		if c.catalog[i].ref != c.model {
			addModel(&c.catalog[i])
		}
	}
	effortOptions := []map[string]any{{"value": "auto", "name": "Auto"}}
	for _, e := range current.efforts {
		effortOptions = append(effortOptions, map[string]any{"value": string(e), "name": effortLabel(e)})
	}
	tiers := config.ServiceTiers(current.pkg)
	tierOptions := make([]map[string]any, 0, len(tiers))
	for _, tier := range tiers {
		name := tier
		switch tier {
		case "priority":
			name = "Fast (priority)"
		case "none":
			name = "Standard (none)"
		}
		tierOptions = append(tierOptions, map[string]any{"value": tier, "name": name})
	}
	tierOption := selectOption("service_tier", "Service Tier", c.tier, tierOptions)
	tierOption["category"] = "model_config"
	tierOption["_meta"] = map[string]any{
		"fastValue":        "priority",
		"standardValue":    "none",
		"supportsFastMode": slices.Contains(tiers, "priority"),
	}
	result["models"] = map[string]any{"currentModelId": string(c.model), "availableModels": models}
	result["configOptions"] = append(options,
		selectOption("model", "Model", string(c.model), modelOptions),
		selectOption("thought_level", "Reasoning Effort", string(c.effort), effortOptions),
		tierOption,
	)
	return result
}

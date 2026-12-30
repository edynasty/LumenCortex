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
	pinned       string         // empty until NewSession commits; "lcx" or one external executor
	peers        []harnessPicker
	external     harnessRoute // never interpreted as a native model or permission policy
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
	if c.external.id != "" {
		return false
	}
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
	if previous.external.id != "" && (c.pinned == "" || c.pinned == previous.external.id) {
		// Only uncommitted user choices survive a rebind. The same session's
		// confirmed settings came from storage, not the previous picker.
		saved := c.external.saved
		c.external = previous.external
		c.external.saved = saved
		return
	}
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
	if key != "model" && c.external.id != "" {
		return c.setHarnessOption(key, value)
	}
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
			return c.setHarnessModel(value)
		}
		if c.pinned != "" && c.pinned != "lcx" {
			return errors.New("cannot change the session executor")
		}
		c.external = harnessRoute{}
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
	options := make([]map[string]any, 0, 4)
	result := map[string]any{}
	current := c.lookup(c.model)
	selected := string(c.model)
	modeID, modeName := c.mode, "Mode"
	peer := c.peer(c.external.id)
	if c.external.id == "" {
		for _, mode := range permissionModes {
			modes = append(modes, map[string]any{"id": mode.id, "name": mode.name})
			modeOptions = append(modeOptions, map[string]any{"value": mode.id, "name": mode.name})
		}
	} else {
		current, selected = nil, ""
		if peer != nil {
			if model := c.external.current(peer.model); model != "" {
				selected = c.harnessModelID(peer.id, model)
			}
			if peer.mode != nil {
				modeID, modeName = c.external.current(peer.mode), peer.mode.Name
				if modeID == "" {
					modeID = defaultModeID(peer.mode)
					modes = append(modes, map[string]any{"id": modeID, "name": "Agent default"})
					modeOptions = append(modeOptions, map[string]any{"value": modeID, "name": "Agent default"})
				}
				for _, choice := range peer.mode.Options {
					modes = append(modes, map[string]any{"id": choice.Value, "name": choice.Name})
					modeOptions = append(modeOptions, map[string]any{"value": choice.Value, "name": choice.Name})
				}
			}
		}
	}
	if len(modes) > 0 {
		options = append(options, selectOption("mode", modeName, modeID, modeOptions))
		result["modes"] = map[string]any{"currentModeId": modeID, "availableModes": modes}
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
	if current != nil {
		addModel(current)
	}
	if c.pinned == "" || c.pinned == "lcx" {
		for i := range c.catalog {
			if &c.catalog[i] != current {
				addModel(&c.catalog[i])
			}
		}
	}
	for _, h := range c.peers {
		meta := map[string]any{"supportsImageInput": false, "supportsReasoningEffort": h.thought != nil}
		for _, choice := range h.model.Options {
			id := c.harnessModelID(h.id, choice.Value)
			name := "[" + h.label + "] " + choice.Name
			models = append(models, map[string]any{"modelId": id, "name": name, "_meta": meta})
			modelOptions = append(modelOptions, map[string]any{"value": id, "name": name, "_meta": meta})
			if id == selected {
				last := len(models) - 1
				models[0], models[last] = models[last], models[0]
				modelOptions[0], modelOptions[last] = modelOptions[last], modelOptions[0]
			}
		}
	}
	if len(models) > 0 {
		result["models"] = map[string]any{"currentModelId": selected, "availableModels": models}
		options = append(options, selectOption("model", "Model", selected, modelOptions))
	}
	if current == nil {
		if peer != nil && peer.thought != nil {
			var levels []map[string]any
			for _, choice := range peer.thought.Options {
				levels = append(levels, map[string]any{"value": choice.Value, "name": choice.Name})
			}
			options = append(options, selectOption("thought_level", peer.thought.Name, c.external.current(peer.thought), levels))
		}
		result["configOptions"] = options
		return result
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
	options = append(options, selectOption("thought_level", "Reasoning Effort", string(c.effort), effortOptions))
	if len(tierOptions) > 0 {
		tierOption := selectOption("service_tier", "Service Tier", c.tier, tierOptions)
		tierOption["category"] = "model_config"
		tierOption["_meta"] = map[string]any{
			"fastValue":        "priority",
			"standardValue":    "none",
			"supportsFastMode": slices.Contains(tiers, "priority"),
		}
		options = append(options, tierOption)
	}
	result["configOptions"] = options
	return result
}

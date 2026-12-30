package acpclient

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/internal/diag"
)

const (
	maxOptions      = 64
	maxChoices      = 8192
	maxCatalogBytes = 4 << 20
)

// The public representation is a choice list even for booleans. Only this
// adapter needs to know which RPC and JSON type each choice requires.
type catalog []Option

func (cat *catalog) UnmarshalJSON(data []byte) error {
	var raw []struct {
		ID, Name, Category, Type string
		CurrentValue, Options    json.RawMessage
	}
	if len(data) > maxCatalogBytes || json.Unmarshal(data, &raw) != nil || len(raw) > maxOptions {
		return ErrProtocol
	}
	result := make(catalog, 0, len(raw))
	remaining := maxChoices
	for _, item := range raw {
		o := Option{ID: item.ID, Name: display(cmp.Or(item.Name, item.ID), 256), Category: display(item.Category, 128)}
		switch item.Type {
		case "boolean":
			if string(item.CurrentValue) != "true" && string(item.CurrentValue) != "false" {
				return ErrProtocol
			}
			o.boolean, o.CurrentValue = true, string(item.CurrentValue)
			o.Options = []Choice{{Value: "false", Name: "false"}, {Value: "true", Name: "true"}}
		case "select":
			var groups []struct {
				Choice
				Options []Choice
			}
			if json.Unmarshal(item.Options, &groups) != nil || json.Unmarshal(item.CurrentValue, &o.CurrentValue) != nil {
				return ErrProtocol
			}
			for _, g := range groups {
				if g.Options == nil {
					o.Options = append(o.Options, g.Choice)
				} else {
					o.Options = append(o.Options, g.Options...)
				}
			}
		default:
			continue
		}
		remaining -= len(o.Options)
		if remaining < 0 || !validOption(o) || optionIndex(result, o.ID) >= 0 {
			return ErrProtocol
		}
		result = append(result, o)
	}
	*cat = result
	return nil
}

func validOption(o Option) bool {
	if !validID(o.ID) || diag.IsSecretKey(o.ID) || strings.IndexFunc(o.ID, unicode.IsControl) >= 0 || o.CurrentValue != "" && !validID(o.CurrentValue) {
		return false
	}
	for i, choice := range o.Options {
		if !validID(choice.Value) || strings.IndexFunc(choice.Value, unicode.IsControl) >= 0 {
			return false
		}
		o.Options[i].Name = display(cmp.Or(choice.Name, choice.Value), 256)
	}
	return true
}

type sessionResult struct {
	SessionID     string
	ConfigOptions catalog
	Modes         *struct {
		CurrentModeID  string
		AvailableModes []struct{ ID, Name string }
	}
	Models *struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID, Name string }
	}
}

func optionIndex(options []Option, id string) int {
	return slices.IndexFunc(options, func(o Option) bool { return o.ID == id })
}

func optionKind(o Option) string {
	switch {
	case o.Category == "model" || o.ID == "model":
		return "model"
	case o.Category == "mode" || o.ID == "mode":
		return "mode"
	case o.Category == "thought_level" || o.ID == "thinking" || o.ID == "thought_level" || o.ID == "effort":
		return "thought_level"
	case o.Category == "model_config" || o.ID == "service_tier":
		return "model_config"
	}
	return ""
}

func hasKind(options []Option, kind string) bool {
	return slices.ContainsFunc(options, func(o Option) bool { return optionKind(o) == kind })
}

func (c *client) setCatalog(r sessionResult) error {
	// Prefer a typed configOption to the corresponding legacy menu. Some
	// peers publish both with different values; those lists are not a union.
	if m := r.Modes; m != nil && !hasKind(r.ConfigOptions, "mode") {
		if len(m.AvailableModes) > maxChoices {
			return ErrProtocol
		}
		o := Option{ID: "mode", Name: "Mode", Category: "mode", CurrentValue: m.CurrentModeID, setter: "session/set_mode"}
		for _, item := range m.AvailableModes {
			o.Options = append(o.Options, Choice{item.ID, item.Name})
		}
		if !validOption(o) {
			return ErrProtocol
		}
		c.legacy = append(c.legacy, o)
	}
	if m := r.Models; m != nil && !hasKind(r.ConfigOptions, "model") {
		if len(m.AvailableModels) > maxChoices {
			return ErrProtocol
		}
		o := Option{ID: "model", Name: "Model", Category: "model", CurrentValue: m.CurrentModelID, setter: "session/set_model"}
		for _, item := range m.AvailableModels {
			o.Options = append(o.Options, Choice{item.ModelID, item.Name})
		}
		if !validOption(o) {
			return ErrProtocol
		}
		c.legacy = append(c.legacy, o)
	}
	return c.replaceOptions(r.ConfigOptions)
}

// No option already handed to a callback is ever mutated in place.
func (c *client) replaceOptions(options []Option) error {
	for _, legacy := range c.legacy {
		if !hasKind(options, legacy.ID) {
			options = append(options, legacy)
		}
	}
	if len(options) > maxOptions {
		return ErrProtocol
	}
	remaining := maxChoices
	// Legacy lists and fallback names can exceed the raw configOptions
	// budget. Avoid encoding ordinary catalogs twice: at most six bytes per
	// input byte after JSON escaping, plus the fixed object keys.
	upper := 2
	for _, o := range options {
		remaining -= len(o.Options)
		if remaining < 0 {
			return ErrProtocol
		}
		upper += 96 + 6*(len(o.ID)+len(o.Name)+len(o.Category)+len(o.CurrentValue))
		for _, choice := range o.Options {
			upper += 32 + 6*(len(choice.Value)+len(choice.Name))
		}
	}
	if upper > maxCatalogBytes {
		encoded, err := json.Marshal(options)
		if err != nil || len(encoded) > maxCatalogBytes {
			return ErrProtocol
		}
	}
	// A partial replacement must never erase a confirmed permission mode.
	// Refuse it before the Config callback can replace the durable snapshot.
	for _, prior := range c.info.ConfigOptions {
		if optionKind(prior) != "mode" || prior.CurrentValue == "" {
			continue
		}
		i := optionIndex(options, prior.ID)
		if i < 0 || optionKind(options[i]) != "mode" || !options[i].accepts(options[i].CurrentValue) {
			return ErrSetup
		}
	}
	c.info.ConfigOptions = options
	return nil
}

func (c *client) current(kind, value string) error {
	i := slices.IndexFunc(c.info.ConfigOptions, func(o Option) bool { return optionKind(o) == kind })
	if i < 0 {
		return nil
	}
	if !c.info.ConfigOptions[i].accepts(value) {
		return ErrSetup
	}
	c.info.ConfigOptions = slices.Clone(c.info.ConfigOptions)
	c.info.ConfigOptions[i].CurrentValue = value
	if j := optionIndex(c.legacy, kind); j >= 0 {
		c.legacy[j].CurrentValue = value
	}
	return nil
}

func (c *client) set(ctx context.Context, o Option, value string) error {
	id := c.info.SessionID
	if o.setter != "" {
		if err := c.call(ctx, o.setter, map[string]string{"sessionId": id, o.ID + "Id": value}, &struct{}{}); err != nil {
			return err
		}
		// Legacy acknowledgements carry no catalog. Infer success only in
		// the absence of an explicit report about this particular control.
		if reported, err := c.applyPending(o.ID); err != nil || reported {
			return err
		}
		if c.dispatch != nil {
			// A bare legacy ACK cannot prove a dispatch's approved model or mode.
			return ErrSetup
		}
		return c.current(o.ID, value)
	}
	var v any = value
	if o.boolean {
		v, _ = strconv.ParseBool(value)
	}
	var result struct{ ConfigOptions catalog }
	if err := c.call(ctx, "session/set_config_option", map[string]any{"sessionId": id, "configId": o.ID, "value": v}, &result); err != nil {
		return err
	}
	// The returned catalog supersedes earlier pushes, never a later reset.
	states, boundary := c.takePending()
	if _, err := c.applyStates(states[:boundary], ""); err != nil {
		return err
	}
	if result.ConfigOptions == nil {
		return ErrSetup
	}
	if err := c.replaceOptions(result.ConfigOptions); err != nil {
		return err
	}
	_, err := c.applyStates(states[boundary:], "")
	return err
}

// A model change can replace both the effort and model-specific menus, even
// when a previously selected value still exists. Apply the model first and
// the permission mode last, then verify choices against the final catalog.
func (c *client) configure(ctx context.Context, saved, requested []Setting) error {
	if len(saved) > maxOptions || len(requested) > maxOptions {
		return ErrSetup
	}
	if _, err := c.applyPending(""); err != nil {
		return err
	}
	options := c.info.ConfigOptions
	kind := func(id string) string {
		if i := optionIndex(options, id); i >= 0 {
			return optionKind(options[i])
		}
		return optionKind(Option{ID: id})
	}
	changedModel := false
	for i, s := range requested {
		if slices.ContainsFunc(requested[:i], func(old Setting) bool { return old.ID == s.ID }) {
			return ErrSetup
		}
		if kind(s.ID) == "model" && slices.ContainsFunc(saved, func(old Setting) bool { return old.ID == s.ID && old.Value != s.Value }) {
			changedModel = true
		}
	}
	settings := make([]Setting, 0, len(saved)+len(requested))
	for _, s := range saved {
		if changedModel {
			switch kind(s.ID) {
			case "thought_level", "model_config":
				continue
			}
		}
		if slices.ContainsFunc(requested, func(new Setting) bool { return new.ID == s.ID }) {
			continue
		}
		settings = append(settings, s)
	}
	settings = append(settings, requested...)
	priority := func(s Setting) int {
		switch kind(s.ID) {
		case "model":
			return -1
		case "mode":
			return 1
		}
		return 0
	}
	slices.SortStableFunc(settings, func(a, b Setting) int { return priority(a) - priority(b) })
	for _, s := range settings {
		i := optionIndex(c.info.ConfigOptions, s.ID)
		if i < 0 || !c.info.ConfigOptions[i].accepts(s.Value) {
			return ErrSetup
		}
		o := c.info.ConfigOptions[i]
		if o.CurrentValue != s.Value {
			if err := c.set(ctx, o, s.Value); err != nil {
				return err
			}
		}
	}
	if _, err := c.applyPending(""); err != nil {
		return err
	}
	for _, s := range settings {
		i := optionIndex(c.info.ConfigOptions, s.ID)
		if i < 0 || c.info.ConfigOptions[i].CurrentValue != s.Value || !c.info.ConfigOptions[i].accepts(s.Value) {
			return ErrSetup
		}
	}
	return ctx.Err()
}

// Confirmed returns the exact, ordered snapshot reported by the peer, never
// the requested overrides or human-readable display content.
func Confirmed(options []Option) []Setting {
	var settings []Setting
	for _, o := range options {
		if o.CurrentValue != "" && o.accepts(o.CurrentValue) {
			settings = append(settings, Setting{ID: o.ID, Value: o.CurrentValue})
		}
	}
	return settings
}

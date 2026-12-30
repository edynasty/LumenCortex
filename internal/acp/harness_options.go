package acp

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Only public, normalized selectors enter the picker. The peer's actual setter
// IDs are opaque and can differ from both its categories and LCX's controls.
type harnessPicker struct {
	id, label            string
	model, mode, thought *lcx.HarnessOption
}

func harnessPickers(entries []lcx.HarnessCatalogEntry) []harnessPicker {
	var peers []harnessPicker
	for _, entry := range entries {
		if entry.Status != "ready" {
			continue
		}
		p := harnessPicker{id: entry.Harness, label: cmp.Or(entry.Label, entry.Harness)}
		for i := range entry.ConfigOptions {
			o := &entry.ConfigOptions[i]
			if len(o.Options) == 0 {
				continue
			}
			switch o.Category {
			case "model":
				p.model = o
			case "mode":
				p.mode = o
			case "thought_level":
				p.thought = o
			}
		}
		if p.model != nil {
			peers = append(peers, p)
		}
	}
	return peers
}

func (c selection) peer(id string) *harnessPicker {
	for i := range c.peers {
		if c.peers[i].id == id {
			return &c.peers[i]
		}
	}
	return nil
}

// Never promote an obsolete selection to a different executor when a cache
// expires, trust is withdrawn, or a live binding is replaced.
func (c *selection) replacePeers(peers []harnessPicker) {
	c.peers = peers
	switch c.pinned {
	case "":
	case "lcx":
		c.peers = nil
	default:
		p := c.peer(c.pinned)
		c.peers = nil
		if p != nil {
			c.peers = []harnessPicker{*p}
		}
	}
}

// A native provider key can itself look like a namespace. A second slash
// cannot occur in a native ModelRef, nor at the start of a valid harness ID.
func (c selection) harnessModelID(id, value string) string {
	key := "acp:" + id + "/" + value
	if c.lookup(config.ModelRef(key)) != nil {
		return "acp:/" + id + "/" + value
	}
	return key
}

type harnessRoute struct {
	id                   string
	model, mode, thought lcx.HarnessSetting   // explicit changes for the next turn
	saved                []lcx.HarnessSetting // confirmed by this session; restored by Core, not reissued here
}

func offers(o *lcx.HarnessOption, value string) bool {
	return o != nil && slices.ContainsFunc(o.Options, func(choice lcx.HarnessChoice) bool { return choice.Value == value })
}

func (r harnessRoute) current(o *lcx.HarnessOption) string {
	for _, setting := range [...]lcx.HarnessSetting{r.model, r.mode, r.thought} {
		if setting.ID == o.ID && offers(o, setting.Value) {
			return setting.Value
		}
	}
	for _, setting := range r.saved {
		if setting.ID == o.ID && offers(o, setting.Value) {
			return setting.Value
		}
	}
	// A shared cache may have been populated by another session's full-access
	// turn. Neither claim that mode is active here nor request it at launch.
	if o.Category == "thought_level" && offers(o, o.CurrentValue) {
		return o.CurrentValue
	}
	return ""
}

// A client may automatically echo its first/current mode. An explicit neutral
// option prevents that behavior from granting the peer's first advertised mode.
func defaultModeID(o *lcx.HarnessOption) string {
	id := "agent-default"
	for offers(o, id) {
		id += "-"
	}
	return id
}

func (c *selection) setHarnessModel(value string) error {
	unavailable := errors.New("model is unavailable or does not support tool calling")
	key, ok := strings.CutPrefix(value, "acp:")
	if !ok {
		return unavailable
	}
	// Split once: the peer may use slashes, colons or other opaque bytes.
	id, model, ok := strings.Cut(strings.TrimPrefix(key, "/"), "/")
	p := c.peer(id)
	if !ok || p == nil || !offers(p.model, model) || c.harnessModelID(id, model) != value {
		return unavailable
	}
	r := &c.external
	if r.id != id {
		*r = harnessRoute{id: id}
		c.override, c.tierOverride = "", ""
	} else if r.current(p.model) != model {
		// The peer can replace the entire effort ladder on a model change.
		// Preserve the mode: dropping an explicit restriction could elevate it.
		r.thought = lcx.HarnessSetting{}
		if p.thought != nil {
			r.saved = slices.DeleteFunc(slices.Clone(r.saved), func(s lcx.HarnessSetting) bool { return s.ID == p.thought.ID })
		}
	}
	r.model = lcx.HarnessSetting{ID: p.model.ID, Value: model}
	return nil
}

func (c *selection) setHarnessOption(key, value string) error {
	r := &c.external
	if p := c.peer(r.id); p != nil {
		switch {
		case key == "mode" && p.mode != nil && r.current(p.mode) == "" && value == defaultModeID(p.mode):
			return nil
		case key == "mode" && offers(p.mode, value):
			r.mode = lcx.HarnessSetting{ID: p.mode.ID, Value: value}
			return nil
		case key == "thought_level" && offers(p.thought, value):
			r.thought = lcx.HarnessSetting{ID: p.thought.ID, Value: value}
			return nil
		}
	}
	return errors.New("unsupported option for the current external model")
}

func (c selection) harnessSettings() ([]lcx.HarnessSetting, bool) {
	r := c.external
	p := c.peer(r.id)
	if p == nil || r.current(p.model) == "" {
		return nil, false
	}
	var settings []lcx.HarnessSetting
	for _, item := range [...]struct {
		o *lcx.HarnessOption
		s lcx.HarnessSetting
	}{{p.model, r.model}, {p.thought, r.thought}, {p.mode, r.mode}} {
		if item.s.ID == "" {
			continue
		}
		if item.o == nil || item.o.ID != item.s.ID || !offers(item.o, item.s.Value) {
			return nil, false // a stale mode must not silently fall back to the agent default
		}
		settings = append(settings, item.s)
	}
	return settings, true
}

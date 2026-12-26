package config

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
)

// DAP describes this host's debugger resources. Only the global document can
// supply commands or permissions. Features.DAP selects whether to use them.
type DAP struct {
	Discover        *bool        `json:"discover,omitempty"`
	MaxSessions     int          `json:"maxSessions,omitempty"`
	LifetimeSeconds int          `json:"lifetimeSeconds,omitempty"`
	AllowAttach     bool         `json:"allowAttach,omitempty"`
	AllowEvaluate   *bool        `json:"allowEvaluate,omitempty"`
	Adapters        []DAPAdapter `json:"adapters,omitzero"`
}

// DAPAdapter is the configurable part of a debugger adapter; discovery status
// is never taken from configuration. Launch and Attach are host-owned templates.
type DAPAdapter struct {
	ID             string         `json:"id"`
	Language       string         `json:"language,omitempty"`
	Command        string         `json:"command,omitempty"`
	Args           []string       `json:"args,omitzero"`
	ReadPaths      []string       `json:"readPaths,omitzero"`
	Launch         map[string]any `json:"launch,omitzero"`
	Loopback       bool           `json:"loopback,omitempty"`
	Transport      string         `json:"transport,omitempty"`
	Attach         map[string]any `json:"attach,omitzero"`
	AttachPIDField string         `json:"attachPidField,omitempty"`
	MCPServer      string         `json:"mcpServer,omitempty"`
}

func (d *DAP) limits(trusted bool) DAP {
	var out DAP
	if d != nil {
		out = *d
	}
	if out.Discover == nil {
		discover := true
		out.Discover = &discover
	}
	out.MaxSessions = cmp.Or(out.MaxSessions, 4)
	if out.AllowEvaluate == nil {
		out.AllowEvaluate = &trusted
	}
	if trusted {
		out.LifetimeSeconds = cmp.Or(out.LifetimeSeconds, 3600)
	} else {
		out.LifetimeSeconds = cmp.Or(out.LifetimeSeconds, 900)
	}
	return out
}

// Mirror the manager's size and identity bounds without probing the filesystem
// or starting any processes during a config read.
func validateDAP(d *DAP) error {
	if d == nil {
		return nil
	}
	seen := map[string]bool{}
	for i, a := range d.Adapters {
		if seen[a.ID] {
			return invalid("dap.adapters[%d]: duplicate adapter id", i)
		}
		seen[a.ID] = true
		for _, options := range []map[string]any{a.Launch, a.Attach} {
			if options == nil {
				continue
			}
			if raw, err := json.Marshal(options); err != nil || len(raw) > 64<<10 {
				return invalid("dap.adapters[%d]: launch and attach options must each fit in 64 KiB", i)
			}
		}
	}
	return nil
}

func (d DAP) clone() DAP {
	d.Discover = cloneFlag(d.Discover)
	d.AllowEvaluate = cloneFlag(d.AllowEvaluate)
	d.Adapters = slices.Clone(d.Adapters)
	for i := range d.Adapters {
		a := &d.Adapters[i]
		a.Args = slices.Clone(a.Args)
		a.ReadPaths = slices.Clone(a.ReadPaths)
		a.Launch = cloneDAPOptions(a.Launch)
		a.Attach = cloneDAPOptions(a.Attach)
	}
	return d
}

func cloneDAPOptions(options map[string]any) map[string]any {
	out := maps.Clone(options)
	for k, v := range out {
		out[k] = cloneDAPValue(v)
	}
	return out
}

func cloneDAPValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return cloneDAPOptions(v)
	case []any:
		out := slices.Clone(v)
		for i, item := range out {
			out[i] = cloneDAPValue(item)
		}
		return out
	default:
		return value
	}
}

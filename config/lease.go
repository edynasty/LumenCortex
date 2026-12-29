package config

import (
	"fmt"
	"slices"
	"strings"
)

const (
	DefaultSoftTimeoutSeconds     = 60
	DefaultLeaseSeconds           = 3600
	DefaultMaxRenewals            = 4
	DefaultWatchdogTimeoutSeconds = 15
)

// Watchdog bounds local lease assessments and idle-owner probes. Model is
// retained for configuration compatibility; no model request is sent.
type Watchdog struct {
	Enabled        *bool  `json:"enabled,omitempty"`
	Model          string `json:"model,omitempty"`
	MaxRenewals    *int   `json:"maxRenewals,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
}

func (w *Watchdog) clone() *Watchdog {
	if w == nil {
		return nil
	}
	out := *w
	out.Enabled = cloneFlag(w.Enabled)
	if out.MaxRenewals != nil {
		v := *w.MaxRenewals
		out.MaxRenewals = &v
	}
	return &out
}

func (e *Execution) leaseSettings() (soft, lease int, w *Watchdog) {
	soft, lease = DefaultSoftTimeoutSeconds, DefaultLeaseSeconds
	if e != nil {
		if e.SoftTimeoutSeconds > 0 {
			soft = e.SoftTimeoutSeconds
		}
		if e.LeaseSeconds > 0 {
			lease = e.LeaseSeconds
		} else {
			if e.ShellTimeoutSeconds > 0 {
				lease = e.ShellTimeoutSeconds
			}
			if e.ShellMaxTimeoutSeconds > 0 {
				lease = min(lease, e.ShellMaxTimeoutSeconds)
			}
		}
		w = e.Watchdog.clone()
	}
	if w == nil {
		w = &Watchdog{}
	}
	if w.Model == "" {
		w.Model = "@smol"
	}
	if w.MaxRenewals == nil {
		v := DefaultMaxRenewals
		w.MaxRenewals = &v
	}
	if w.TimeoutSeconds == 0 {
		w.TimeoutSeconds = DefaultWatchdogTimeoutSeconds
	}
	return
}

// AuxiliaryModel selects the first usable role member, or one explicit catalog
// reference. It does not resolve credentials or construct a provider.
func (e Effective) AuxiliaryModel(selector string) (ModelRef, error) {
	candidate, err := e.AuxiliaryRoute(selector)
	return candidate.Model, err
}

// HasAuxiliaryRole reports an explicit trusted route, not a default fallback.
func (e Effective) HasAuxiliaryRole(name string) bool {
	if e.auxiliaryRoles != nil {
		return len(e.auxiliaryRoles[name]) > 0
	}
	return len(e.Roles[name]) > 0
}

// AuxiliaryCandidates returns only routes authorized for a paid maintenance
// call. Read the validated role declaration, not the normalized foreground
// chain: even @default must not acquire a legacy or source profile failover.
// A missing role authorizes no call. The caller owns the returned slice.
func (c *Config) AuxiliaryCandidates(selector string) []AgentModel {
	name, role := strings.CutPrefix(selector, "@")
	if !role {
		candidate, err := c.eff.AuxiliaryRoute(selector)
		if err != nil {
			return nil
		}
		return []AgentModel{candidate}
	}
	chain := c.global.File.Roles[name]
	if c.eff.Trusted && c.workspace.File.Roles[name] != nil {
		chain = c.workspace.File.Roles[name]
	}
	if len(chain) == 0 {
		return nil
	}
	candidates := make([]AgentModel, len(chain))
	for i, raw := range chain {
		candidates[i] = roleCandidate(raw, c.providers)
	}
	return candidates
}

// AuxiliaryRoute keeps the candidate's effort and excludes untrusted routing
// from off-transcript operations, including inherited default selections.
func (e Effective) AuxiliaryRoute(selector string) (AgentModel, error) {
	if role, ok := strings.CutPrefix(selector, "@"); ok {
		if e.auxiliaryRoles != nil {
			e.Roles = e.auxiliaryRoles
		}
		if role != "default" && role != "smol" && role != "task" && role != "slow" && role != "plan" && len(e.Roles[role]) == 0 {
			return AgentModel{}, invalid("unknown role @%s", role)
		}
		if models := e.role(role); len(models) > 0 {
			return models[0], nil
		}
		return AgentModel{}, nil
	}
	ref := ModelRef(selector)
	if !slices.ContainsFunc(e.Catalog, func(m ModelInfo) bool { return m.Ref == ref }) {
		return AgentModel{}, fmt.Errorf("%w: auxiliary model %q: %w", ErrInvalidConfig, selector, ErrUnknownModel)
	}
	return AgentModel{Model: ref}, nil
}

func (e *Effective) resolveAuxiliaries() error {
	w := e.Execution.Watchdog
	ref, err := e.AuxiliaryModel(w.Model)
	if err != nil {
		return err
	}
	if w.Enabled == nil {
		available := ref != ""
		w.Enabled = &available
	}
	return nil
}

// NotebookMode accepts booleans for explicit on/off and auto for the gateway.
type NotebookMode string

func (m *NotebookMode) UnmarshalJSON(raw []byte) error {
	switch string(raw) {
	case "true":
		*m = "on"
	case "false":
		*m = "off"
	case `"auto"`:
		*m = "auto"
	default:
		return invalid("notebooks: expected true, false or auto")
	}
	return nil
}
func (m NotebookMode) MarshalJSON() ([]byte, error) {
	switch m {
	case "on":
		return []byte("true"), nil
	case "off":
		return []byte("false"), nil
	case "auto":
		return []byte(`"auto"`), nil
	default:
		return nil, invalid("notebooks: expected true, false or auto")
	}
}

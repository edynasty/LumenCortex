package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/configfile"
)

// RoleChain is an ordered list of provider/model[:effort] candidates. An agent
// may instead select a named role with a single "@role" string.
type RoleChain []string

func (c RoleChain) MarshalJSON() ([]byte, error) {
	if len(c) == 1 {
		return json.Marshal(c[0])
	}
	return json.Marshal([]string(c))
}

func (c *RoleChain) UnmarshalJSON(raw []byte) error {
	if len(raw) > 0 && raw[0] == '"' {
		var single string
		if err := json.Unmarshal(raw, &single); err != nil {
			return err
		}
		*c = RoleChain{single}
		return nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	if len(list) == 0 {
		return invalid("a model chain must contain at least one candidate")
	}
	for i, entry := range list {
		if !strings.Contains(entry, "/") {
			return invalid("candidate [%d] must be provider/model[:effort]; use a single string for @role", i)
		}
	}
	*c = list
	return nil
}

func cloneRoles(in map[string]RoleChain) map[string]RoleChain {
	out := maps.Clone(in)
	for name, chain := range out {
		out[name] = slices.Clone(chain)
	}
	return out
}

var roleName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (c RoleChain) role() string {
	if len(c) == 1 && strings.HasPrefix(c[0], "@") && !strings.Contains(c[0], "/") {
		return c[0][1:]
	}
	return ""
}

func defaultAgentRole(id string) string {
	switch id {
	case AgentAsk:
		return "plan"
	case AgentExplore, AgentSonic, AgentThreadHistorian:
		return "smol"
	case AgentWorker:
		return "task"
	case AgentReviewer, AgentSecurityReviewer:
		return "slow"
	default:
		return "default"
	}
}

// Prefer an exact catalog key, even when its last component looks like an
// effort (e.g. an Ollama tag). Colons in the provider id are never suffixes.
func roleCandidate(raw string, providers map[string]Provider) AgentModel {
	m := AgentModel{Model: ModelRef(raw)}
	i := strings.LastIndexByte(raw, ':')
	if i < 0 || i <= strings.IndexByte(raw, '/') || hasModel(providers, m.Model) {
		return m
	}
	if effort := Effort(raw[i+1:]); effort == EffortAuto || effort.IsLevel() {
		m.Model, m.Effort = ModelRef(raw[:i]), effort
	}
	return m
}

// A standalone document can depend on another layer for its providers. Check
// shape and byte bounds here; bind references against the merged catalog later.
func validateRoles(f File) error {
	check := func(path string, chain RoleChain) error {
		if len(chain) == 0 {
			return invalid("%s: empty model chain", path)
		}
		for i, raw := range chain {
			ref := roleCandidate(raw, f.Providers).Model
			pid, key, ok := ref.Split()
			if !ok || !utf8.ValidString(raw) || strings.ContainsFunc(raw, unicode.IsSpace) {
				return invalid("%s[%d] must be provider/model[:effort]", path, i)
			}
			if len(pid) > MaxProviderIDBytes || len(key) > MaxModelKeyBytes {
				return invalid("%s[%d] exceeds %d provider or %d model UTF-8 bytes", path, i, MaxProviderIDBytes, MaxModelKeyBytes)
			}
		}
		return nil
	}
	for _, name := range sortedKeys(f.Roles) {
		if !roleName.MatchString(name) {
			return invalid("roles.%s: invalid role name", name)
		}
		if err := check("roles."+name, f.Roles[name]); err != nil {
			return err
		}
	}
	for _, id := range sortedKeys(f.Agents) {
		a := f.Agents[id]
		path := "agents." + id
		if a.Model != nil && a.Models != nil {
			return invalid("%s: set only one of model and models", path)
		}
		chain := a.Model
		if role := chain.role(); role != "" {
			if !roleName.MatchString(role) {
				return invalid("%s.model: invalid role name", path)
			}
			chain = f.Roles[role]
		} else if chain != nil {
			if err := check(path+".model", chain); err != nil {
				return err
			}
		} else if a.Models == nil {
			chain = f.Roles[defaultAgentRole(id)]
		}
		if a.ServiceTier != "" {
			models := a.Models
			if len(chain) != 0 {
				models = []AgentModel{roleCandidate(chain[0], f.Providers)}
			}
			if len(models) != 0 && f.Providers[models[0].Model.Provider()].Package != "" {
				if err := validateAgentTier(path, a.ServiceTier, models, f.Providers); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Check optional input before admitting it. The catalog and role chains are
// already resolved, so even a valid model can conflict with an inherited tier.
func (c *Config) validateAgentChoice(id string, a Agent, roles map[string][]AgentModel) error {
	path := "agents." + id
	models := a.Models
	switch {
	case models != nil:
		if err := validateAgentModels(path+".models", models, c.providers); err != nil {
			return err
		}
	case a.Model != nil && a.Model.role() == "":
		var err error
		models, err = resolveChain(path+".model", a.Model, c.providers)
		if err != nil {
			return err
		}
	default:
		name := a.Model.role()
		if name == "" {
			name = defaultAgentRole(id)
		}
		models = Effective{Roles: roles}.role(name)
	}
	return validateAgentTier(path, a.ServiceTier, models, c.providers)
}

func resolveChain(path string, chain RoleChain, providers map[string]Provider) ([]AgentModel, error) {
	models := make([]AgentModel, len(chain))
	seen := make(map[ModelRef]bool, len(chain))
	for i, raw := range chain {
		m := roleCandidate(raw, providers)
		if m.Effort == "" && !hasModel(providers, m.Model) {
			if j := strings.LastIndexByte(raw, ':'); j > strings.IndexByte(raw, '/') && hasModel(providers, ModelRef(raw[:j])) {
				return nil, invalid("%s[%d]: unknown effort %q", path, i, raw[j+1:])
			}
		}
		if seen[m.Model] {
			return nil, invalid("%s lists %s twice", path, m.Model)
		}
		seen[m.Model] = true
		models[i] = m
	}
	if err := validateAgentModels(path, models, providers); err != nil {
		return nil, err
	}
	return models, nil
}

// An incompatible static primary is a configuration error. A cross-protocol
// fallback instead drops the unsupported tier at send time.
func validateAgentTier(path, tier string, models []AgentModel, providers map[string]Provider) error {
	if tier != "" && len(models) != 0 {
		ref := models[0].Model
		if err := ValidateServiceTier(providers[ref.Provider()].Package, tier); err != nil {
			return fmt.Errorf("%s.serviceTier for %s: %w", path, ref, err)
		}
	}
	return nil
}

// Role returns the selected route, inheriting default for any unspecified role.
// The caller owns the returned slice.
func (e Effective) Role(name string) []AgentModel {
	return slices.Clone(e.role(strings.TrimPrefix(name, "@")))
}

func (e Effective) role(name string) []AgentModel {
	if chain := e.Roles[name]; len(chain) != 0 {
		return chain
	}
	return e.Roles["default"]
}

// Resolve the catalog before reading optional Markdown and agent overrides.
// Legacy child inheritance remains in force unless role routing was requested.
func (c *Config) mergeRoles(drop func(string, string)) (bool, error) {
	e := &c.eff
	g, w := c.global.File, c.workspace.File
	e.Roles = make(map[string][]AgentModel, len(g.Roles)+1)
	for _, name := range sortedKeys(g.Roles) {
		if e.Trusted && w.Roles[name] != nil {
			continue
		}
		models, err := resolveChain("roles."+name, g.Roles[name], c.providers)
		if err != nil {
			return false, err
		}
		e.Roles[name] = models
	}
	s := e.Sources[e.ActiveSource]
	modelOverride, failoverOverride := s.Model != "", s.Failover != nil
	if !e.Trusted && e.Workspace != "" {
		// An untrusted foreground selection must not influence an automatic
		// request, even through legacy model/failover or a missing role.
		trusted := Effective{Roles: maps.Clone(e.Roles), Catalog: e.Catalog, Model: g.Model, Failover: g.Failover}
		if chain := trusted.Roles["default"]; chain != nil {
			trusted.Roles["default"] = slices.Clone(chain) // normalization may replace the primary
		}
		if modelOverride {
			trusted.Model = s.Model
		}
		if failoverOverride {
			trusted.Failover = s.Failover
		}
		trusted.normalizeDefaultRole(modelOverride, failoverOverride)
		if err := validateAgentModels("model", trusted.Roles["default"], c.providers); err != nil {
			delete(trusted.Roles, "default")
		}
		e.auxiliaryRoles = trusted.Roles
	}
	workspaceDefault := false
	for _, name := range sortedKeys(w.Roles) {
		models, err := resolveChain("roles."+name, w.Roles[name], c.providers)
		if err != nil {
			if e.Trusted {
				return false, err
			}
			drop("roles."+name, "role "+name)
			continue
		}
		e.Roles[name] = models
		workspaceDefault = workspaceDefault || name == "default"
	}
	explicit := len(e.Roles) != 0 || configfile.IsYAML(c.global.Path) || configfile.IsYAML(c.workspace.Path)
	// A legacy workspace file may overlay a global YAML default. Reuse only
	// fields accepted by the trust checks, beneath the selected source.
	if !workspaceDefault && e.Roles["default"] != nil {
		modelOverride = modelOverride || w.Model != "" && e.Model == w.Model
		failoverOverride = failoverOverride || w.Failover != nil && e.Failover != nil && slices.Equal(e.Failover, w.Failover)
	}
	e.normalizeDefaultRole(modelOverride, failoverOverride)
	return explicit, nil
}

// An allowed role may still conflict with the service tier of a global
// definition. Restore only the offending route before binding any consumers.
func (c *Config) guardUntrustedRoles(defs map[string]agentDefinition, drop func(string, string)) {
	e := &c.eff
	source := e.Sources[e.ActiveSource]
	for _, id := range sortedKeys(defs) {
		a := defs[id]
		if a.ServiceTier == "" {
			continue
		}
		name := a.Model.role()
		if models, selected := source.agentRoute(id); selected && a.enabled(id) {
			if len(models) > 0 {
				continue // A concrete profile route is independent of workspace roles.
			}
			name = "default"
		} else if a.Models != nil || a.Model != nil && name == "" {
			continue
		} else if name == "" {
			name = defaultAgentRole(id)
		}
		if name != "default" && c.workspace.File.Roles[name] != nil && validateAgentTier(id, a.ServiceTier, e.Roles[name], c.providers) != nil {
			drop("roles."+name, "role "+name)
			if chain := e.auxiliaryRoles[name]; chain != nil {
				e.Roles[name] = chain
			} else {
				delete(e.Roles, name)
			}
		}
		if name != "default" && e.Roles[name] != nil {
			continue
		}
		chain := e.auxiliaryRoles["default"]
		if slices.Equal(e.Roles["default"], chain) || validateAgentTier(id, a.ServiceTier, e.Roles["default"], c.providers) == nil {
			continue
		}
		if c.workspace.File.Roles["default"] != nil {
			drop("roles.default", "default role")
		} else {
			drop("model", "model selection")
		}
		if len(chain) == 0 {
			delete(e.Roles, "default")
			e.Model, e.Failover = "", nil
			continue
		}
		e.Roles["default"] = chain
		e.normalizeDefaultRole(false, false)
	}
}

func (c *Config) bindAgentRoles(agents []AgentInfo, explicit bool) error {
	e := &c.eff
	for i := range agents {
		a := &agents[i]
		if len(a.Models) != 0 {
			continue // concrete candidates already checked by agentCatalog or validateSource
		}
		models := e.Roles["default"]
		if a.Models == nil && (explicit || a.role != "") {
			name := a.role
			if name == "" {
				name = defaultAgentRole(a.ID)
			}
			models = e.role(name)
			a.Models = models
			a.Digest = agentDigest(*a)
		}
		if err := validateAgentTier("agents."+a.ID, a.ServiceTier, models, c.providers); err != nil {
			return err
		}
	}
	return nil
}

// Mirror the default chain to legacy readers, or synthesize it from the
// selected legacy fields. A source overrides only the fields it actually sets.
func (e *Effective) normalizeDefaultRole(modelOverride, failoverOverride bool) {
	chain := e.Roles["default"]
	if len(chain) != 0 {
		if modelOverride {
			chain[0] = AgentModel{Model: e.Model}
		} else {
			e.Model = chain[0].Model
		}
		if !failoverOverride {
			e.Failover = make([]ModelRef, len(chain)-1)
			for i, m := range chain[1:] {
				e.Failover[i] = m.Model
			}
			return
		}
		chain = chain[:1]
	} else {
		if e.Model == "" {
			for _, m := range e.Catalog {
				if m.ToolCalling {
					e.Model = m.Ref
					break
				}
			}
		}
		if e.Model == "" {
			return
		}
		chain = make([]AgentModel, 1, 1+len(e.Failover))
		chain[0].Model = e.Model
	}
	for _, ref := range e.Failover {
		chain = append(chain, AgentModel{Model: ref})
	}
	e.Roles["default"] = chain
}

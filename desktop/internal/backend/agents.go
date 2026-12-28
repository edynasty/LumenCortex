package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
)

// Core owns agent discovery, validation and merging. The settings page edits the global
// document through config.patch; disabled definitions are visible here but never runnable.

const (
	agentIDPattern        = `^[a-z][a-z0-9-]{0,39}$`
	agentIDSuffixAttempts = 200
)

var agentIDRegexp = regexp.MustCompile(agentIDPattern)

// Refusals the bridge can distinguish. Core's own errors (invalid configuration, conflict) travel
// through unchanged so the UI maps them the way it maps every Core refusal.
var (
	ErrBuiltinAgent   = errors.New("built-in and Markdown agents keep their definition; only overrides can be edited")
	ErrAgentLimit     = errors.New("agent limit reached")
	ErrInvalidAgent   = errors.New("invalid agent")
	ErrAgentNotFound  = errors.New("agent is not in the catalog")
	ErrWorkspaceAgent = errors.New("agent is defined by this workspace's configuration; edit the workspace file instead")
)

// AgentModelItem is one candidate of an agent's ordered model list. Effort is that candidate's own
// level; empty falls back to the agent's effort, then effort.default.
type AgentModelItem struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

// AgentEntry is one catalog agent as the page reads and edits it. Models nil means the agent
// inherits a list (the default list for conversations, the parent's list for children).
type AgentEntry struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	Use          string `json:"use"`
	Policy       string `json:"policy"`
	Delegation   string `json:"delegation"`
	Instructions string `json:"instructions"`
	Effort       string `json:"effort,omitempty"`
	Role         string `json:"role,omitempty"`
	ServiceTier  string `json:"serviceTier,omitempty"`
	// FirstModel is resolved by Core. Models is the editable list, never a flattened @role.
	FirstModel      string           `json:"firstModel,omitempty"`
	Models          []AgentModelItem `json:"models"`
	Builtin         bool             `json:"builtin"`
	Markdown        bool             `json:"markdown,omitempty"`
	Disabled        bool             `json:"disabled,omitempty"` // Effective state, including definition defaults.
	Enabled         *bool            `json:"enabled,omitempty"`  // Global override; omitted to inherit.
	Source          string           `json:"source"`
	Digest          string           `json:"digest"`
	ForConversation bool             `json:"forConversation"`
	// Editable is false when the entry comes from the workspace file: the page edits the global
	// file, so a workspace definition is shown but changed where it lives.
	Editable bool `json:"editable"`
	// Origin and OMPRole are set on a preset only: the oh-my-pi agent it derives from and the
	// modelRoles key its model list came from ("" when it has none). A saved agent has neither.
	Origin  string `json:"origin,omitempty"`
	OMPRole string `json:"ompRole,omitempty"`
}

// AgentLimits mirrors Core's catalog bounds so the page can explain a refusal while typing; Core
// validates again on save.
type AgentLimits struct {
	MaxCustom    int    `json:"maxCustom"`
	Name         int    `json:"name"`
	Description  int    `json:"description"`
	Instructions int    `json:"instructions"`
	Models       int    `json:"models"`
	IDPattern    string `json:"idPattern"`
}

func agentLimits() AgentLimits {
	return AgentLimits{
		MaxCustom:    config.MaxCustomAgents,
		Name:         config.MaxAgentNameChars,
		Description:  config.MaxAgentDescriptionSize,
		Instructions: config.MaxAgentInstructions,
		Models:       config.MaxAgentModels,
		IDPattern:    agentIDPattern,
	}
}

// AgentCatalog is the merged catalog the page reads, with the digest a save must send back.
type AgentCatalog struct {
	Agents       []AgentEntry `json:"agents"`
	Limits       AgentLimits  `json:"limits"`
	GlobalPath   string       `json:"globalPath"`
	GlobalDigest string       `json:"globalDigest"`
	Roles        []string     `json:"roles,omitempty"`
}

// Agents returns the daemon's merged catalog (config.get).
func (r *Runtime) Agents() (AgentCatalog, error) {
	eff, view, err := r.daemonEffective(context.Background())
	if err != nil {
		return AgentCatalog{}, err
	}
	var file config.File
	if err := json.Unmarshal(view.GlobalDocument, &file); err != nil {
		return AgentCatalog{}, err
	}
	catalog := agentCatalogFromEffective(eff, file, daemonGlobalPath(eff), view.GlobalDigest)
	for name := range file.Roles {
		catalog.Roles = append(catalog.Roles, name)
	}
	return catalog, nil
}

func yamlPath(path string) bool {
	return strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")
}

// AgentPresets lists the compiled-in specialists (ADR-0009 A4) for the Agents page. They are not
// catalog entries: the page opens an unsaved draft from one, the user edits it, and SaveAgent writes
// the ordinary entry. Models come from the oh-my-pi model role when that role converts to models of
// this catalog; otherwise Models stays nil and the agent inherits the default list.
func (r *Runtime) AgentPresets() ([]AgentEntry, error) {
	eff, _, err := r.daemonEffective(context.Background())
	if err != nil {
		return nil, err
	}
	presets, _ := config.ResolveAgentPresets(&eff, config.OMPConfigPath())
	out := make([]AgentEntry, 0, len(presets))
	for _, preset := range presets {
		entry := AgentEntry{
			ID: preset.ID, Name: preset.Agent.Name, Description: preset.Agent.Description,
			Use: string(preset.Agent.Use), Policy: preset.Agent.Policy, Delegation: string(preset.Agent.Delegation),
			Instructions: preset.Agent.Instructions, Effort: string(preset.Agent.Effort),
			Builtin: false, Source: "preset", Editable: true,
			ForConversation: preset.Agent.Use != config.AgentUseDelegation,
			Origin:          preset.Origin, OMPRole: preset.OMPRole,
		}
		if entry.Delegation == "" {
			entry.Delegation = string(config.DelegationNone)
		}
		if preset.Agent.Models != nil {
			entry.Models = make([]AgentModelItem, len(preset.Agent.Models))
			for i, m := range preset.Agent.Models {
				entry.Models[i] = AgentModelItem{Model: string(m.Model), Effort: string(m.Effort)}
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func agentCatalogFromEffective(eff config.Effective, file config.File, globalPath, globalDigest string) AgentCatalog {
	catalog := AgentCatalog{
		Agents:       make([]AgentEntry, 0, len(eff.Agents)+len(eff.DisabledAgents)),
		Limits:       agentLimits(),
		GlobalPath:   globalPath,
		GlobalDigest: globalDigest,
	}
	yaml := yamlPath(globalPath)
	add := func(info config.AgentInfo, disabled bool) {
		entry := AgentEntry{
			ID: info.ID, Name: info.Name, Description: info.Description, Use: string(info.Use),
			Policy: info.Policy, Delegation: info.Delegation, Instructions: info.Instructions,
			Effort: string(info.Effort), ServiceTier: info.ServiceTier, Builtin: info.Builtin, Source: info.Source, Digest: info.Digest,
			Markdown: info.Markdown, Disabled: disabled, ForConversation: !disabled && info.ForConversation(),
			Editable: info.Source != "workspace",
		}
		if len(info.Models) > 0 {
			entry.FirstModel = string(info.Models[0].Model)
		}
		// Show only the global overrides as editable values. An unrelated edit must not
		// pin expanded role candidates or copy a Markdown or embedded definition.
		if entry.Editable {
			override := file.Agents[info.ID]
			entry.Enabled = override.Enabled
			entry.Effort = string(override.Effort)
			entry.ServiceTier = override.ServiceTier
			if info.Builtin && !yaml && !info.Markdown {
				entry.Instructions = override.Instructions
			}
			// Workspace overrides and legacy activeSource can replace even an explicit
			// list. FirstModel is for the composer; never write that route back.
			info.Models = override.Models
			if len(override.Model) == 1 && strings.HasPrefix(override.Model[0], "@") && !strings.Contains(override.Model[0], "/") {
				entry.Role = override.Model[0]
			} else if len(override.Model) > 0 {
				entry.Models = globalAgentCandidates(override.Model, file.Providers)
			}
		}
		if len(info.Models) > 0 {
			entry.Models = make([]AgentModelItem, len(info.Models))
			for i, m := range info.Models {
				entry.Models[i] = AgentModelItem{Model: string(m.Model), Effort: string(m.Effort)}
			}
		}
		catalog.Agents = append(catalog.Agents, entry)
	}
	for _, info := range eff.Agents {
		add(info, false)
	}
	for _, info := range eff.DisabledAgents {
		add(info, true)
	}
	return catalog
}

// Unpack the global document's provider/model[:effort] spelling, not the resolved
// route. Core accepts literal colons in IDs and prefers an exact model key.
func globalAgentCandidates(chain config.RoleChain, providers map[string]config.Provider) []AgentModelItem {
	items := make([]AgentModelItem, len(chain))
	for i, candidate := range chain {
		items[i].Model = candidate
		provider, key, _ := strings.Cut(candidate, "/")
		models := providers[provider].Models
		if _, exact := models[key]; exact {
			continue
		}
		if suffix := strings.LastIndexByte(key, ':'); suffix > 0 {
			if _, known := models[key[:suffix]]; known {
				items[i] = AgentModelItem{Model: provider + "/" + key[:suffix], Effort: key[suffix+1:]}
			}
		}
	}
	return items
}

// Unlike the runtime lookup, the editor must find disabled definitions for re-enabling and reset.
func agentForEdit(eff config.Effective, id string) (config.AgentInfo, bool) {
	if info, ok := eff.Agent(id); ok {
		return info, true
	}
	for _, info := range eff.DisabledAgents {
		if info.ID == id {
			return info, true
		}
	}
	return config.AgentInfo{}, false
}

// SaveAgent edits a global override or a legacy inline definition.
// globalDigest is the GlobalDigest the page last saw: a changed file is config.ErrConflict and
// nothing is written.
func (r *Runtime) SaveAgent(globalDigest string, entry AgentEntry) (AgentCatalog, error) {
	r.agentsMu.Lock()
	defer r.agentsMu.Unlock()
	eff, next, workspace, err := r.agentGlobalFile(globalDigest)
	if err != nil {
		return AgentCatalog{}, err
	}
	entry.ID = strings.TrimSpace(entry.ID)
	entry.Name = strings.TrimSpace(entry.Name)
	entry.Description = strings.TrimSpace(entry.Description)
	entry.Effort = strings.TrimSpace(entry.Effort)
	entry.Use = strings.TrimSpace(entry.Use)
	entry.Policy = strings.TrimSpace(entry.Policy)
	entry.Delegation = strings.TrimSpace(entry.Delegation)

	merged, known := agentForEdit(eff, entry.ID)
	if entry.ID != "" && !known {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrAgentNotFound, entry.ID)
	}
	if merged.Source == "workspace" {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrWorkspaceAgent, entry.ID)
	}
	var agent config.Agent
	id := entry.ID
	overridesOnly := yamlPath(eff.GlobalPath) || merged.Markdown
	if overridesOnly {
		// YAML and Markdown agents are overrides, not inline definitions. Never copy prompt text or
		// authority ceilings out of the effective view into the user's configuration.
		if !known {
			return AgentCatalog{}, ErrAgentNotFound
		}
		if err := builtinFixedFieldsUnchanged(entry, merged); err != nil {
			return AgentCatalog{}, err
		}
		if entry.Instructions != "" && entry.Instructions != merged.Instructions {
			return AgentCatalog{}, fmt.Errorf("%w: instructions belong in the agent definition", ErrInvalidAgent)
		}
		agent.Effort = config.Effort(entry.Effort)
		agent.Models, err = agentModels(entry.Models)
	} else {
		entry.Instructions = strings.ReplaceAll(entry.Instructions, "\r\n", "\n")
		agent, id, err = agentForSave(eff, entry, merged)
	}
	if err != nil {
		return AgentCatalog{}, err
	}
	previous := next.Agents[id]
	agent.Enabled = entry.Enabled
	agent.ServiceTier = entry.ServiceTier
	if entry.Role != "" {
		if !strings.HasPrefix(entry.Role, "@") || strings.Contains(entry.Role, "/") || len(agent.Models) != 0 {
			return AgentCatalog{}, fmt.Errorf("%w: choose a role or an ordered model list", ErrInvalidAgent)
		}
		agent.Model = config.RoleChain{entry.Role}
	} else if overridesOnly || len(previous.Model) != 0 {
		for _, item := range agent.Models {
			candidate := string(item.Model)
			if item.Effort != "" {
				candidate += ":" + string(item.Effort)
			}
			agent.Model = append(agent.Model, candidate)
		}
		agent.Models = nil
	}
	// An unmarked JSON entry with only legacy fields used to be a custom
	// conversation agent. Keep the new built-in's identity across a reload.
	if merged.Builtin && !overridesOnly && agent.Enabled == nil && agent.ServiceTier == "" && len(agent.Model) == 0 && !agentIsEmpty(agent) {
		switch id {
		case config.AgentReviewer, config.AgentSonic, config.AgentSecurityReviewer, config.AgentThreadHistorian:
			enabled := id == config.AgentReviewer || id == config.AgentSonic
			agent.Enabled = &enabled
		}
	}
	if next.Agents == nil {
		next.Agents = map[string]config.Agent{}
	}
	if agentIsEmpty(agent) && (merged.Builtin || overridesOnly) {
		// Deleting an empty override restores the definition's defaults, including enabled.
		delete(next.Agents, id)
	} else {
		next.Agents[id] = agent
	}
	if err := checkReferences(next, workspace, "global", eff.Trusted, eff.Warnings); err != nil {
		return AgentCatalog{}, err
	}
	return r.patchAgentGlobalFile(eff.Workspace, globalDigest, next)
}

// agentGlobalFile reads the merged catalog, the global file and the workspace file through one
// config.get. The digest the page saw must still be the global file's: a changed file is
// config.ErrConflict and nothing is sent. A missing global file is an empty one (the patch creates it).
func (r *Runtime) agentGlobalFile(globalDigest string) (config.Effective, config.File, config.File, error) {
	eff, view, err := r.daemonEffective(context.Background())
	if err != nil {
		return config.Effective{}, config.File{}, config.File{}, err
	}
	if view.GlobalDigest != globalDigest {
		return config.Effective{}, config.File{}, config.File{}, fmt.Errorf("%w: %s", config.ErrConflict, daemonGlobalPath(eff))
	}
	var file config.File
	if len(view.GlobalDocument) > 0 {
		if err := json.Unmarshal(view.GlobalDocument, &file); err != nil {
			return config.Effective{}, config.File{}, config.File{}, err
		}
	}
	workspace, err := otherScopeFile(view, "global")
	if err != nil {
		return config.Effective{}, config.File{}, config.File{}, err
	}
	return eff, file, workspace, nil
}

// patchAgentGlobalFile writes the global file through config.patch at the digest it was read at (Core
// refuses a file that changed since) and returns the catalog the daemon now merges. Provider header
// values the read showed as "[redacted]" go back unchanged and Core restores them.
func (r *Runtime) patchAgentGlobalFile(workspace, globalDigest string, next config.File) (AgentCatalog, error) {
	if next.Schema == "" {
		next.Schema = ProviderConfigSchema
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return AgentCatalog{}, err
	}
	if _, err := r.daemonPatchDocument(context.Background(), workspace, "global", globalDigest, encoded); err != nil {
		return AgentCatalog{}, err
	}
	return r.Agents()
}

// DeleteAgent removes a custom agent from the global file. A built-in cannot be deleted, and a
// workspace definition is not the global file's to remove.
func (r *Runtime) DeleteAgent(globalDigest, id string) (AgentCatalog, error) {
	r.agentsMu.Lock()
	defer r.agentsMu.Unlock()
	id = strings.TrimSpace(id)
	eff, next, _, err := r.agentGlobalFile(globalDigest)
	if err != nil {
		return AgentCatalog{}, err
	}
	merged, known := agentForEdit(eff, id)
	// A legacy specialist copy can own a now-reserved ID. Only that custom definition
	// can be deleted, never a built-in override or the underlying Markdown file.
	if merged.Markdown || config.IsBuiltinAgent(id) && (!known || merged.Builtin) {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrBuiltinAgent, id)
	}
	if !known {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrAgentNotFound, id)
	}
	if merged.Source == "workspace" {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrWorkspaceAgent, id)
	}
	if _, ok := next.Agents[id]; !ok {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrAgentNotFound, id)
	}
	delete(next.Agents, id)
	if len(next.Agents) == 0 {
		next.Agents = nil
	}
	return r.patchAgentGlobalFile(eff.Workspace, globalDigest, next)
}

// agentForSave validates one save and returns the file entry it becomes. Built-ins may only set
// instructions, effort and models; custom agents are written whole.
func agentForSave(eff config.Effective, entry AgentEntry, merged config.AgentInfo) (config.Agent, string, error) {
	// Only the legacy models array has a fixed count. YAML model chains use role routing.
	if len(entry.Models) > config.MaxAgentModels {
		return config.Agent{}, "", fmt.Errorf("%w: at most %d models", ErrInvalidAgent, config.MaxAgentModels)
	}
	models, err := agentModels(entry.Models)
	if err != nil {
		return config.Agent{}, "", err
	}
	if entry.Effort != "" && !validEffort(entry.Effort) {
		return config.Agent{}, "", fmt.Errorf("%w: unknown effort %q", ErrInvalidAgent, entry.Effort)
	}
	if len(entry.Instructions) > config.MaxAgentInstructions {
		return config.Agent{}, "", fmt.Errorf("%w: instructions are longer than %d bytes", ErrInvalidAgent, config.MaxAgentInstructions)
	}

	if merged.Builtin {
		if err := builtinFixedFieldsUnchanged(entry, merged); err != nil {
			return config.Agent{}, "", err
		}
		return config.Agent{Instructions: entry.Instructions, Effort: config.Effort(entry.Effort), Models: models}, entry.ID, nil
	}

	if entry.Name == "" {
		return config.Agent{}, "", fmt.Errorf("%w: a name is required", ErrInvalidAgent)
	}
	if utf8.RuneCountInString(entry.Name) > config.MaxAgentNameChars {
		return config.Agent{}, "", fmt.Errorf("%w: name must be 1-%d characters", ErrInvalidAgent, config.MaxAgentNameChars)
	}
	if len(entry.Description) > config.MaxAgentDescriptionSize {
		return config.Agent{}, "", fmt.Errorf("%w: description is longer than %d bytes", ErrInvalidAgent, config.MaxAgentDescriptionSize)
	}
	use := entry.Use
	if use == "" {
		use = string(config.AgentUseConversation)
	}
	switch config.AgentUse(use) {
	case config.AgentUseConversation, config.AgentUseDelegation, config.AgentUseBoth:
	default:
		return config.Agent{}, "", fmt.Errorf("%w: unknown use %q", ErrInvalidAgent, use)
	}
	policy := entry.Policy
	if policy != "" && !validPolicy(policy) {
		return config.Agent{}, "", fmt.Errorf("%w: unknown policy %q", ErrInvalidAgent, policy)
	}
	delegation := entry.Delegation
	switch delegation {
	case "", config.DelegationNone, config.DelegationPropose, config.DelegationIsolated:
	default:
		return config.Agent{}, "", fmt.Errorf("%w: unknown delegation %q", ErrInvalidAgent, delegation)
	}
	if use != string(config.AgentUseConversation) {
		// Core treats every non-conversation use as delegation: the agent never delegates further
		// (the field must be empty) and it caps its policy at read-only or workspace (ADR-0009 §2).
		delegation = ""
		if policy != config.PolicyReadOnly && policy != config.PolicyWorkspace {
			return config.Agent{}, "", fmt.Errorf("%w: an agent used for delegation must cap its policy at read-only or workspace", ErrInvalidAgent)
		}
		if entry.Description == "" {
			return config.Agent{}, "", fmt.Errorf("%w: an agent used for delegation needs a description: the model selects it by that text", ErrInvalidAgent)
		}
	}

	id := entry.ID
	if id == "" {
		// Count definitions, including disabled agents and user-owned legacy specialists.
		taken := make(map[string]bool, len(eff.Agents)+len(eff.DisabledAgents))
		for _, group := range [][]config.AgentInfo{eff.Agents, eff.DisabledAgents} {
			for _, info := range group {
				if !info.Builtin {
					taken[info.ID] = true
				}
			}
		}
		if len(taken) >= config.MaxCustomAgents {
			return config.Agent{}, "", ErrAgentLimit
		}
		id = newAgentID(entry.Name, taken)
	}
	return config.Agent{
		Name: entry.Name, Description: entry.Description, Use: config.AgentUse(use),
		Policy: policy, Delegation: delegation, Instructions: entry.Instructions,
		Effort: config.Effort(entry.Effort), Models: models,
	}, id, nil
}

// builtinFixedFieldsUnchanged refuses a built-in edit that touches a field a built-in may not
// change. Empty fields mean "unchanged", which is how a partial editor saves.
func builtinFixedFieldsUnchanged(entry AgentEntry, merged config.AgentInfo) error {
	differs := func(sent, fixed string) bool { return sent != "" && sent != fixed }
	if differs(entry.Name, merged.Name) || differs(entry.Description, merged.Description) ||
		differs(entry.Use, string(merged.Use)) || differs(entry.Policy, merged.Policy) ||
		differs(entry.Delegation, merged.Delegation) {
		return fmt.Errorf("%w: %s", ErrBuiltinAgent, entry.ID)
	}
	return nil
}

func agentModels(items []AgentModelItem) ([]config.AgentModel, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]config.AgentModel, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		ref := strings.TrimSpace(item.Model)
		effort := strings.TrimSpace(item.Effort)
		if ref == "" {
			return nil, fmt.Errorf("%w: a model entry needs a model", ErrInvalidAgent)
		}
		if _, _, ok := config.ModelRef(ref).Split(); !ok {
			return nil, fmt.Errorf("%w: model %q must be provider/model", ErrInvalidAgent, ref)
		}
		if seen[ref] {
			return nil, fmt.Errorf("%w: %s is listed twice", ErrInvalidAgent, ref)
		}
		seen[ref] = true
		if effort != "" && !validEffort(effort) {
			return nil, fmt.Errorf("%w: unknown effort %q", ErrInvalidAgent, effort)
		}
		out = append(out, config.AgentModel{Model: config.ModelRef(ref), Effort: config.Effort(effort)})
	}
	return out, nil
}

func agentIsEmpty(agent config.Agent) bool {
	return agent.Name == "" && agent.Description == "" && agent.Use == "" && agent.Policy == "" &&
		agent.Delegation == "" && agent.Instructions == "" && agent.Effort == "" && len(agent.Models) == 0 &&
		agent.Enabled == nil && agent.ServiceTier == "" && len(agent.Model) == 0
}

// newAgentID derives a catalog id from the name: lower-case ASCII, digits and single dashes,
// starting with a letter, at most 40 characters. A taken id gets a numeric suffix.
func newAgentID(name string, taken map[string]bool) string {
	base := slugifyAgentID(name)
	if base == "" {
		base = "agent"
	}
	for i := range agentIDSuffixAttempts {
		candidate := base
		if i > 0 {
			suffix := fmt.Sprintf("-%d", i+1)
			candidate = strings.TrimRight(base[:min(len(base), 40-len(suffix))], "-") + suffix
		}
		if taken[candidate] || config.IsBuiltinAgent(candidate) {
			continue
		}
		return candidate
	}
	return base
}

func slugifyAgentID(name string) string {
	var out strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			out.WriteRune(r)
			lastDash = false
		default:
			if out.Len() > 0 && !lastDash {
				out.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(out.String(), "-")
	if slug == "" {
		return ""
	}
	if slug[0] < 'a' || slug[0] > 'z' {
		slug = "agent-" + slug
	}
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	if !agentIDRegexp.MatchString(slug) {
		return ""
	}
	return slug
}

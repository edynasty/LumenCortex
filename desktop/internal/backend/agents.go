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

// This file is the Desktop adapter over Core's agent catalog (ADR-0009). Core owns the catalog:
// the four built-ins and the custom agents of lumencortex.json, the merge with the workspace file,
// validation and the digest a save is checked against. Desktop only translates between Core's
// types and the DTO the Agents page edits, and writes the global file through config.Save.
//
// The retired Desktop profile store (agents.json) is imported once into that catalog; see
// importLegacyAgents.

// The legacy profile file and the record of what its import did. Both live next to the global
// lumencortex.json; the legacy file is renamed, never deleted, so nothing the import could not map
// is lost.
const (
	legacyAgentProfilesFileName = "agents.json"
	legacyAgentProfilesImported = "agents.json.imported"
	agentImportRecordFileName   = "agents.import.json"
	maxLegacyProfilesFileBytes  = 512 << 10
	agentIDPattern              = `^[a-z][a-z0-9-]{0,39}$`
	agentIDSuffixAttempts       = 200
)

var agentIDRegexp = regexp.MustCompile(agentIDPattern)

// Refusals the bridge can distinguish. Core's own errors (invalid configuration, conflict) travel
// through unchanged so the UI maps them the way it maps every Core refusal.
var (
	ErrBuiltinAgent     = errors.New("built-in agents keep their name, use and ceilings; only instructions, effort and models are editable")
	ErrAgentLimit       = errors.New("agent limit reached")
	ErrInvalidAgent     = errors.New("invalid agent")
	ErrAgentNotFound    = errors.New("agent is not in the catalog")
	ErrWorkspaceAgent   = errors.New("agent is defined by this workspace's configuration; edit the workspace file instead")
	ErrAgentImportOrder = errors.New("migrate the retired subagentModel before importing agent profiles")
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
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Description     string           `json:"description,omitempty"`
	Use             string           `json:"use"`
	Policy          string           `json:"policy"`
	Delegation      string           `json:"delegation"`
	Instructions    string           `json:"instructions"`
	Effort          string           `json:"effort,omitempty"`
	Models          []AgentModelItem `json:"models"`
	Builtin         bool             `json:"builtin"`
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

// AgentImportResult is what the one-time import of the retired agents.json did (or, on later reads,
// what it did the first time). The Agents page shows it so nothing was dropped silently.
type AgentImportResult struct {
	// Imported reports that this read performed the import; AlreadyImported that it ran earlier.
	Imported         bool     `json:"imported"`
	AlreadyImported  bool     `json:"alreadyImported"`
	RenamedTo        string   `json:"renamedTo,omitempty"`
	Custom           int      `json:"custom"`
	BuiltinOverrides []string `json:"builtinOverrides"`
	Skipped          int      `json:"skipped"`
	Warnings         []string `json:"warnings"`
	// DismissedAt is when the user closed the notice. A record written before this field existed
	// reads as not dismissed, so an upgrade does not hide a notice the user never saw.
	DismissedAt string `json:"dismissedAt,omitempty"`
}

// AgentCatalog is the merged catalog the page reads, with the digest a save must send back.
type AgentCatalog struct {
	Agents       []AgentEntry       `json:"agents"`
	Limits       AgentLimits        `json:"limits"`
	GlobalPath   string             `json:"globalPath"`
	GlobalDigest string             `json:"globalDigest"`
	Warning      string             `json:"warning,omitempty"`
	Import       *AgentImportResult `json:"import,omitempty"`
}

// Agents returns the merged catalog. The retired agents.json is imported the first time it is read;
// the result rides along so the page can report what the import skipped.
func (r *Runtime) Agents() (AgentCatalog, error) {
	// The daemon's merged catalog (config.get); the legacy agents.json import is Embedded-only.
	eff, view, err := r.daemonEffective(context.Background())
	if err != nil {
		return AgentCatalog{}, err
	}
	return agentCatalogFromEffective(eff, daemonGlobalPath(), view.GlobalDigest, nil), nil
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

func agentCatalogFromEffective(eff config.Effective, globalPath, globalDigest string, record *AgentImportResult) AgentCatalog {
	catalog := AgentCatalog{
		Agents:       make([]AgentEntry, 0, len(eff.Agents)),
		Limits:       agentLimits(),
		GlobalPath:   globalPath,
		GlobalDigest: globalDigest,
		Import:       record,
	}
	for _, info := range eff.Agents {
		entry := AgentEntry{
			ID: info.ID, Name: info.Name, Description: info.Description, Use: string(info.Use),
			Policy: info.Policy, Delegation: info.Delegation, Instructions: info.Instructions,
			Effort: string(info.Effort), Builtin: info.Builtin, Source: info.Source, Digest: info.Digest,
			ForConversation: info.ForConversation(), Editable: info.Source != "workspace",
		}
		if info.Models != nil {
			entry.Models = make([]AgentModelItem, len(info.Models))
			for i, m := range info.Models {
				entry.Models[i] = AgentModelItem{Model: string(m.Model), Effort: string(m.Effort)}
			}
		}
		catalog.Agents = append(catalog.Agents, entry)
	}
	switch {
	case record == nil:
	case record.Imported || record.AlreadyImported:
		// The warning is the same one-time notice: once the user dismissed it, the page stops
		// repeating it. The record itself keeps the warnings for whoever inspects the file.
		if len(record.Warnings) > 0 && record.DismissedAt == "" {
			catalog.Warning = fmt.Sprintf("agents.json was imported with %d warning(s).", len(record.Warnings))
		}
	default:
		// The import did not run (unreadable or corrupt file): the warning says what happened.
		catalog.Warning = strings.Join(record.Warnings, " ")
	}
	return catalog
}

// SaveAgent creates a custom agent (empty ID) or updates one, in the global file. A built-in keeps
// its name, description, use and ceilings; only its instructions, effort and models are written.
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
	entry.Instructions = strings.ReplaceAll(entry.Instructions, "\r\n", "\n")
	entry.Effort = strings.TrimSpace(entry.Effort)
	entry.Use = strings.TrimSpace(entry.Use)
	entry.Policy = strings.TrimSpace(entry.Policy)
	entry.Delegation = strings.TrimSpace(entry.Delegation)

	merged, known := eff.Agent(entry.ID)
	if entry.ID != "" && known && merged.Source == "workspace" {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrWorkspaceAgent, entry.ID)
	}
	agent, id, err := agentForSave(next.Agents, entry, merged)
	if err != nil {
		return AgentCatalog{}, err
	}
	if next.Agents == nil {
		next.Agents = map[string]config.Agent{}
	}
	if agentIsEmpty(agent) && known && merged.Builtin {
		// A built-in with nothing overridden is no entry at all: the catalog already has its defaults.
		delete(next.Agents, id)
	} else {
		next.Agents[id] = agent
	}
	if err := checkReferences(next, workspace); err != nil {
		return AgentCatalog{}, err
	}
	return r.patchAgentGlobalFile(globalDigest, next)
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
		return config.Effective{}, config.File{}, config.File{}, fmt.Errorf("%w: %s", config.ErrConflict, daemonGlobalPath())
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
func (r *Runtime) patchAgentGlobalFile(globalDigest string, next config.File) (AgentCatalog, error) {
	if next.Schema == "" {
		next.Schema = ProviderConfigSchema
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return AgentCatalog{}, err
	}
	if _, err := r.daemonPatchDocument(context.Background(), "global", globalDigest, encoded); err != nil {
		return AgentCatalog{}, err
	}
	return r.Agents()
}

// DismissAgentImport closes the one-time agents.json notice: the record keeps everything it says
// about the import (so the file still explains what happened) and only gains dismissedAt, which the
// Agents page reads to stop showing the notice. Without a record there is nothing to dismiss and no
// file is created.
func (r *Runtime) DismissAgentImport() (AgentCatalog, error) {
	return AgentCatalog{}, errDaemonUnsupported()
}

// DeleteAgent removes a custom agent from the global file. A built-in cannot be deleted, and a
// workspace definition is not the global file's to remove.
func (r *Runtime) DeleteAgent(globalDigest, id string) (AgentCatalog, error) {
	r.agentsMu.Lock()
	defer r.agentsMu.Unlock()
	id = strings.TrimSpace(id)
	if config.IsBuiltinAgent(id) {
		return AgentCatalog{}, fmt.Errorf("%w: %s", ErrBuiltinAgent, id)
	}
	eff, next, _, err := r.agentGlobalFile(globalDigest)
	if err != nil {
		return AgentCatalog{}, err
	}
	merged, known := eff.Agent(id)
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
	return r.patchAgentGlobalFile(globalDigest, next)
}

// agentForSave validates one save and returns the file entry it becomes. Built-ins may only set
// instructions, effort and models; custom agents are written whole.
func agentForSave(agents map[string]config.Agent, entry AgentEntry, merged config.AgentInfo) (config.Agent, string, error) {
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

	if entry.ID != "" && config.IsBuiltinAgent(entry.ID) {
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
		custom := 0
		for otherID := range agents {
			if !config.IsBuiltinAgent(otherID) {
				custom++
			}
		}
		if custom >= config.MaxCustomAgents {
			return config.Agent{}, "", ErrAgentLimit
		}
		id = newAgentID(entry.Name, agents)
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
	if len(items) > config.MaxAgentModels {
		return nil, fmt.Errorf("%w: at most %d models", ErrInvalidAgent, config.MaxAgentModels)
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
		agent.Delegation == "" && agent.Instructions == "" && agent.Effort == "" && len(agent.Models) == 0
}

// newAgentID derives a catalog id from the name: lower-case ASCII, digits and single dashes,
// starting with a letter, at most 40 characters. A taken id gets a numeric suffix.
func newAgentID(name string, agents map[string]config.Agent) string {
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
		if _, taken := agents[candidate]; taken || config.IsBuiltinAgent(candidate) {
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

// MigrateSubagentModel rewrites the retired subagentModel key in the global file and, when a
// workspace is open, in its lumencortex.json. It is the one-click repair behind the load error
// config.ErrSubagentModelRetired; a file without the key is left alone.
func (r *Runtime) MigrateSubagentModel() (SubagentModelMigration, error) {
	// It rewrites lumencortex.json in place; the daemon session writes configuration only through config.patch.
	return SubagentModelMigration{}, errDaemonUnsupported()
}

// SubagentModelMigration reports which files the one-click migration rewrote.
type SubagentModelMigration struct {
	GlobalChanged    bool `json:"globalChanged"`
	WorkspaceChanged bool `json:"workspaceChanged"`
}

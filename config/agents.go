package config

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/configfile"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

// An agent is a named run preset (ADR-0009): instructions, an ordered list of model candidates
// with their reasoning effort, and an authority ceiling. Core merges built-ins, Markdown definitions
// and configuration overrides. A session pins the agent it runs; the launch kind
// (conversation, read-only subagent, execution task) still fixes what a child may do.

// AgentUse says where an agent runs.
type AgentUse string

const (
	// AgentUseConversation agents run threads the user starts.
	AgentUseConversation AgentUse = "conversation"
	// AgentUseDelegation agents run only as children: spawn_subagent (read-only ceiling) or
	// start_task (workspace ceiling).
	AgentUseDelegation AgentUse = "delegation"
	// AgentUseBoth agents run in either role.
	AgentUseBoth AgentUse = "both"
)

// Authority values an agent may cap. They are the runtime's policy and delegation values; config
// names them so it never imports the runtime.
const (
	PolicyReadOnly     = "read-only"
	PolicyWorkspace    = "workspace"
	PolicyFull         = "full"
	DelegationNone     = "none"
	DelegationPropose  = "propose"
	DelegationIsolated = "isolated"
)

// Built-in agent ids. AgentDefault runs a session that names no agent.
const (
	AgentAsk              = "ask"
	AgentDefault          = "agent"
	AgentExplore          = "explore"
	AgentWorker           = "worker"
	AgentReviewer         = "reviewer"
	AgentSonic            = "sonic"
	AgentSecurityReviewer = "security-reviewer"
	AgentThreadHistorian  = "thread-historian"
)

// Agent catalog bounds.
const (
	MaxCustomAgents         = 128
	MaxAgentNameChars       = 40
	MaxAgentDescriptionSize = 4096
	MaxAgentInstructions    = 128 << 10
	MaxAgentModels          = 8
)

// ErrSubagentModelRetired reports a file that still sets subagentModel. Children now run the
// explore or worker agent, whose models list replaces it (ADR-0009).
var ErrSubagentModelRetired = errors.New(`subagentModel is retired: set "agents": {"explore": {"models": [{"model": "<ref>"}]}, "worker": {"models": [{"model": "<ref>"}]}} instead`)

// MigrateSubagentModel rewrites a file that still sets the retired subagentModel: the key is removed
// and its model becomes the one-entry models list of explore and worker, unless the file already
// gives that agent a list. It reports whether it changed the file; a file without the key, or a
// missing file, is left alone. The rewrite goes through Save with the read digest, so a concurrent
// edit is ErrConflict and nothing is written.
func MigrateSubagentModel(path string) (bool, error) { return migrateSubagentModel(path, saveConfig) }
func migrateSubagentModel(path string, saveMigration func(string, File, string, bool) (string, error)) (bool, error) {
	raw, err := readBounded(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("config %s: %w", path, err)
	}
	generic, err := decodeGeneric(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	if err != nil {
		return false, fmt.Errorf("config %s: %w", path, err)
	}
	obj, ok := generic.(map[string]any)
	if !ok {
		return false, nil
	}
	// An earlier supported migration may have landed the target but lost its
	// final metadata acknowledgement. Reconcile the enrolled, pinned Global
	// participant before declaring an idempotent no-op or retrying a prearm.
	abs, er := filepath.Abs(path)
	if er != nil {
		return false, er
	}
	parent, er := safefs.CanonicalCatalogDirectory(filepath.Dir(abs))
	if er != nil {
		return false, er
	}
	p, present, er := participatingGlobal(filepath.Join(parent, filepath.Base(abs)))
	if er != nil {
		return false, er
	}
	if present {
		defer p.Close()
		if er = p.reconcileMigration(context.Background()); er != nil {
			return false, er
		}
	}
	value, ok := obj["subagentModel"]
	if !ok {
		return false, nil
	}
	ref, ok := value.(string)
	if !ok {
		return false, fmt.Errorf("config %s: %w: subagentModel is not a string", path, ErrInvalidConfig)
	}
	delete(obj, "subagentModel")
	agents, _ := obj["agents"].(map[string]any)
	if agents == nil {
		agents = map[string]any{}
	}
	for _, id := range []string{AgentExplore, AgentWorker} {
		entry, _ := agents[id].(map[string]any)
		if entry == nil {
			entry = map[string]any{}
		}
		_, hasModel := entry["model"]
		if _, set := entry["models"]; !set && !hasModel {
			entry["models"] = []any{map[string]any{"model": ref}}
		}
		agents[id] = entry
	}
	obj["agents"] = agents
	rewritten, err := json.Marshal(obj)
	if err != nil {
		return false, err
	}
	f, err := Parse(rewritten)
	if err != nil {
		return false, fmt.Errorf("config %s: %w", path, err)
	}
	if _, err := saveMigration(path, f, Digest(raw), true); err != nil {
		return false, err
	}
	return true, nil
}

// Agent is one entry of a file's agents object. Absent fields mean "not set": a built-in keeps its
// fixed value, a custom agent its default. A built-in's authority cannot be overridden.
type Agent struct {
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	Use         AgentUse `json:"use,omitempty"`
	// Policy is the ceiling of the run's tool policy: read-only, workspace or full. Absent is full
	// (no cap) for conversation agents; delegation agents must set read-only or workspace.
	Policy string `json:"policy,omitempty"`
	// Delegation is the ceiling of the start_task grant of a conversation: none, propose or
	// isolated. Absent is isolated (no cap). Delegation-only agents never hold the grant.
	Delegation   string `json:"delegation,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	// Effort is the default effort of every candidate without its own, "auto" included.
	Effort      Effort `json:"effort,omitempty"`
	ServiceTier string `json:"serviceTier,omitempty"`
	Enabled     *bool  `json:"enabled,omitempty"`
	// Model selects @role or an ordered chain. Models is the legacy JSON spelling.
	Model  RoleChain    `json:"model,omitempty"`
	Models []AgentModel `json:"models,omitempty"`
}

// AgentModel is one candidate of an agent's list.
type AgentModel struct {
	Model  ModelRef `json:"model"`
	Effort Effort   `json:"effort,omitempty"`
}

// UnmarshalJSON also accepts the model-ref shorthand allowed in source agentModels.
// The schema still requires an object in the agents catalog.
func (m *AgentModel) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var ref ModelRef
		if err := json.Unmarshal(data, &ref); err != nil {
			return err
		}
		*m = AgentModel{Model: ref}
		return nil
	}
	type candidate AgentModel
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode((*candidate)(m))
}

// AgentInfo is one agent of the merged catalog with its fixed and default values applied.
type AgentInfo struct {
	ID           string
	Name         string
	Description  string
	Use          AgentUse
	Policy       string
	Delegation   string
	Instructions string
	Effort       Effort
	ServiceTier  string
	role         string // explicit role, resolved after source selection
	// Models is the agent's own list, nil when it inherits one.
	Models  []AgentModel
	Builtin bool
	// Markdown identifies a file-backed definition even after lightweight overrides.
	Markdown bool
	// Source identifies the definition (builtin, global, workspace). A routing
	// override does not make a built-in or Markdown file project-owned.
	Source string
	// Digest identifies the effective instructions, authority and routing, not provenance.
	Digest string
}

// ForConversation reports whether the agent may run a thread the user starts.
func (a AgentInfo) ForConversation() bool { return a.Use != AgentUseDelegation }

// ForDelegation reports whether the agent may run as a child.
func (a AgentInfo) ForDelegation() bool { return a.Use != AgentUseConversation }

// SpawnEligible reports whether spawn_subagent may run the agent: a delegation agent whose ceiling
// is read-only, as every read-only child is.
func (a AgentInfo) SpawnEligible() bool { return a.ForDelegation() && a.Policy == PolicyReadOnly }

// TaskEligible reports whether start_task may run the agent: a delegation agent whose ceiling is
// workspace, the authority every execution task gets.
func (a AgentInfo) TaskEligible() bool { return a.ForDelegation() && a.Policy == PolicyWorkspace }

// The original four IDs were always reserved. Specialist IDs were previously
// user-owned preset copies, so legacy JSON may still define those in full.
var coreAgents = []AgentInfo{
	{ID: AgentAsk, Name: "Ask", Use: AgentUseConversation, Policy: PolicyReadOnly, Delegation: DelegationNone,
		Description: "Answers questions and helps plan: reads, searches and inspects the workspace, reads Skills, uses read-only MCP tools, and records notes and work units. It cannot change project files or run commands."},
	{ID: AgentDefault, Name: "Agent", Use: AgentUseConversation, Policy: PolicyFull, Delegation: DelegationIsolated,
		Description: "Works on the task with the access the thread grants."},
	{ID: AgentExplore, Name: "Explore", Use: AgentUseDelegation, Policy: PolicyReadOnly, Delegation: DelegationNone,
		Description: "Read-only research: searches and reads the workspace and reports what it found."},
	{ID: AgentWorker, Name: "Worker", Use: AgentUseDelegation, Policy: PolicyWorkspace, Delegation: DelegationNone,
		Description: "Changes files in its own isolated worktree to finish one bounded objective; the user applies the result."},
}

var builtinAgents = append(coreAgents, builtinSpecialists()...)

// IsBuiltinAgent reports whether Core supplies an agent with this ID, even if disabled.
func IsBuiltinAgent(id string) bool {
	return slices.ContainsFunc(builtinAgents, func(a AgentInfo) bool { return a.ID == id })
}

func isCoreAgent(id string) bool {
	return slices.ContainsFunc(coreAgents, func(a AgentInfo) bool { return a.ID == id })
}

func (a Agent) hasIdentity() bool {
	return a.Name != "" || a.Description != "" || a.Use != "" || a.Policy != "" || a.Delegation != ""
}

// validateAgents checks what the schema cannot say about one file's agents: the fixed fields of the
// built-ins, the rules between use, policy and delegation, byte bounds and duplicate candidates.
func validateAgents(agents map[string]Agent) error {
	return validateAgentDefinitions(agents, false)
}

func validateAgentDefinitions(agents map[string]Agent, markdown bool) error {
	custom := 0
	for _, id := range sortedKeys(agents) {
		a := agents[id]
		at := func(field string) string { return "agents." + id + "." + field }
		if !markdown && isCoreAgent(id) {
			for field, set := range map[string]bool{"name": a.Name != "", "description": a.Description != "",
				"use": a.Use != "", "policy": a.Policy != "", "delegation": a.Delegation != ""} {
				if set {
					return invalid("%s: this field is fixed for built-in agent %q", at(field), id)
				}
			}
		} else {
			if !IsBuiltinAgent(id) || a.hasIdentity() {
				custom++
			}
			if a.Use != AgentUseConversation && a.Use != "" {
				if a.Policy != PolicyReadOnly && a.Policy != PolicyWorkspace {
					return invalid("%s: an agent used for delegation must cap its policy at read-only or workspace", at("policy"))
				}
				if a.Delegation != "" {
					return invalid("%s: an agent used for delegation never delegates further", at("delegation"))
				}
				if strings.TrimSpace(a.Description) == "" {
					return invalid("%s: an agent used for delegation needs a description: the model selects it by that text", at("description"))
				}
			}
			if a.Name != "" && strings.TrimSpace(a.Name) == "" {
				return invalid("%s must not be blank", at("name"))
			}
		}
		if len(a.Description) > MaxAgentDescriptionSize {
			return invalid("%s is longer than %d bytes", at("description"), MaxAgentDescriptionSize)
		}
		if len(a.Instructions) > MaxAgentInstructions {
			return invalid("%s is longer than %d bytes", at("instructions"), MaxAgentInstructions)
		}
		if !utf8.ValidString(a.Instructions) {
			return invalid("%s is not valid UTF-8", at("instructions"))
		}
		seen := map[ModelRef]bool{}
		for _, m := range a.Models {
			if seen[m.Model] {
				return invalid("%s lists %s twice", at("models"), m.Model)
			}
			seen[m.Model] = true
		}
	}
	if custom > MaxCustomAgents {
		return invalid("agents defines %d custom agents; at most %d", custom, MaxCustomAgents)
	}
	return nil
}

// WarnAgentNotFound marks a global override whose definition is not available in this workspace.
const WarnAgentNotFound = "agent_not_found"

// custom distinguishes a legacy, user-owned specialist from a built-in with
// the same ID. This distinction must survive a later lightweight override.
type agentDefinition struct {
	Agent
	custom   bool
	markdown bool
	source   string
}

// Before specialist IDs became built-ins, even a JSON entry containing just
// instructions, models or effort defined a conversation agent. New overrides
// use the singular model, serviceTier or enabled to disambiguate that shape.
func (a Agent) legacySpecialist(id string) bool {
	return !isCoreAgent(id) && a.Model == nil && a.Enabled == nil && a.ServiceTier == "" &&
		(a.Instructions != "" || a.Models != nil || a.Effort != "")
}

// A legacy inline identity or body declares an agent. A routing-only entry
// is an override when there is already a definition it can apply to.
func (a Agent) definesAgent(id string, builtin, exists, global bool) bool {
	if a.hasIdentity() || !builtin && a.Instructions != "" {
		return true
	}
	if exists {
		return false
	}
	if builtin {
		return a.legacySpecialist(id) && (global || a.Instructions != "")
	}
	return a.Enabled == nil && a.ServiceTier == ""
}

func (a *Agent) override(o Agent) {
	a.Instructions = cmp.Or(o.Instructions, a.Instructions)
	a.Effort = cmp.Or(o.Effort, a.Effort)
	a.ServiceTier = cmp.Or(o.ServiceTier, a.ServiceTier)
	if o.Enabled != nil {
		a.Enabled = o.Enabled
	}
	if o.Model != nil || o.Models != nil {
		a.Model, a.Models = o.Model, o.Models
	}
}

// A project definition shadows global identity and instructions. Lightweight
// global settings supply only defaults missing from its frontmatter.
func (a *Agent) globalDefaults(o Agent) {
	if !o.hasIdentity() && o.Instructions == "" {
		frontmatter := *a
		a.override(o)
		a.override(frontmatter)
	}
}

func (c *Config) mergeAgents(drop func(key, what string)) (map[string]agentDefinition, error) {
	defs, err := c.markdownAgents()
	if err != nil {
		return nil, err
	}
	for _, layer := range []struct {
		doc    Document
		source string
	}{{c.global, "global"}, {c.workspace, "workspace"}} {
		yaml := configfile.IsYAML(layer.doc.Path)
		untrusted := layer.source == "workspace" && !c.eff.Trusted
		for _, id := range sortedKeys(layer.doc.File.Agents) {
			a := layer.doc.File.Agents[id]
			base, exists := defs[id]
			builtin := IsBuiltinAgent(id)
			switch {
			case untrusted:
				// A workspace may select globally authorized candidates, but
				// never create, enable or change the authority of an agent.
				if (!exists && !builtin) || a.hasIdentity() || a.Instructions != "" || a.ServiceTier != "" || a.Enabled != nil {
					drop("agents."+id, "agent "+id)
					continue
				}
				base.override(a)
				if a.Model != nil || a.Models != nil {
					if err := c.validateAgentChoice(id, base.Agent, c.eff.Roles); err != nil {
						drop("agents."+id, "agent "+id)
						continue
					}
				}
			case layer.source == "global" && base.source == "workspace":
				base.globalDefaults(a)
				defs[id] = base
				continue
			case !yaml && a.definesAgent(id, builtin, exists, layer.source == "global"):
				// Legacy JSON also allowed anonymous model/effort-only
				// conversation agents. They cannot be distinguished from a
				// deleted Markdown agent's routing override. Never infer a
				// write or delegation grant from a route alone.
				if !a.hasIdentity() && a.Instructions == "" {
					a.Policy, a.Delegation = PolicyReadOnly, DelegationNone
				}
				base = agentDefinition{Agent: a, custom: true}
			case !exists && !builtin:
				if yaml && layer.source == "workspace" {
					return nil, invalid("agents.%s: no built-in or Markdown definition", id)
				}
				// Missing definitions stay dormant, including JSON overrides
				// left behind when a Markdown file is removed.
				c.eff.Warnings = append(c.eff.Warnings, Warning{Code: WarnAgentNotFound, Path: layer.doc.Path, Key: "agents." + id,
					Message: fmt.Sprintf("ignored agents.%s: no built-in or Markdown definition in this workspace", id)})
				continue
			default:
				base.override(a)
			}
			if layer.source == "global" || a.Instructions != "" || base.custom && !base.markdown {
				base.source = layer.source
			}
			defs[id] = base
		}
		// An accepted agent selection can remove a dependency on an
		// otherwise incompatible role. Check only the remaining consumers.
		if untrusted && (len(layer.doc.File.Roles) != 0 || layer.doc.File.Model != "") {
			c.guardUntrustedRoles(defs, drop)
		}
	}
	return defs, nil
}

func (d agentDefinition) enabled(id string) bool {
	if d.Enabled != nil {
		return *d.Enabled
	}
	return d.custom || id != AgentSecurityReviewer && id != AgentThreadHistorian
}

// agentCatalog emits only enabled agents: built-ins first, then custom IDs.
// Keep disabled entries separately for editors, never for launch or prompts.
func (c *Config) agentCatalog(defs map[string]agentDefinition, providers map[string]Provider) ([]AgentInfo, error) {
	out := make([]AgentInfo, 0, len(builtinAgents)+len(defs))
	for _, b := range builtinAgents {
		a := defs[b.ID]
		if a.custom {
			continue
		}
		b.Builtin, b.Source = true, cmp.Or(a.source, "builtin")
		b.Name, b.Description = cmp.Or(a.Name, b.Name), cmp.Or(a.Description, b.Description)
		b.Instructions, b.Effort, b.Models = cmp.Or(a.Instructions, b.Instructions), cmp.Or(a.Effort, b.Effort), a.Models
		out = append(out, b)
	}
	custom := 0
	for _, id := range sortedKeys(defs) {
		a := defs[id]
		if !a.custom {
			continue
		}
		custom++
		if custom > MaxCustomAgents {
			return nil, invalid("agents: at most %d custom agents across all layers", MaxCustomAgents)
		}
		info := AgentInfo{ID: id, Name: cmp.Or(a.Name, id), Description: a.Description, Use: cmp.Or(a.Use, AgentUseConversation),
			Policy: cmp.Or(a.Policy, PolicyFull), Delegation: cmp.Or(a.Delegation, DelegationIsolated),
			Instructions: a.Instructions, Effort: a.Effort, Models: a.Models, Source: a.source}
		if info.ForDelegation() {
			info.Delegation = DelegationNone
		}
		out = append(out, info)
	}
	names := map[string]string{}
	active := out[:0]
	for i := range out {
		a := &out[i]
		def := defs[a.ID]
		a.Markdown = def.markdown
		a.ServiceTier = def.ServiceTier
		a.role = def.Model.role()
		// Newly introduced specialists and lightweight overrides follow
		// @default even in a legacy file with no explicit roles block.
		if def.Model == nil && def.Models == nil && (def.markdown || a.Builtin && !isCoreAgent(a.ID) || def.Enabled != nil || def.ServiceTier != "") {
			a.role = defaultAgentRole(a.ID)
		}
		path := "agents." + a.ID
		if def.Model != nil && a.role == "" {
			models, err := resolveChain(path+".model", def.Model, providers)
			if err != nil {
				return nil, err
			}
			a.Models = models
		} else if err := validateAgentModels(path+".models", a.Models, providers); err != nil {
			return nil, err
		}
		if err := validateAgentTier(path, a.ServiceTier, a.Models, providers); err != nil {
			return nil, err
		}
		a.Digest = agentDigest(*a)
		if !def.enabled(a.ID) {
			c.eff.DisabledAgents = append(c.eff.DisabledAgents, *a)
			continue
		}
		key := strings.ToLower(strings.TrimSpace(a.Name))
		if other, dup := names[key]; dup {
			return nil, invalid("agents %q and %q have the same name %q", other, a.ID, a.Name)
		}
		names[key] = a.ID
		active = append(active, *a)
	}
	clear(out[len(active):])
	return active, nil
}

func validateAgentModels(path string, models []AgentModel, providers map[string]Provider) error {
	for j, m := range models {
		if !hasModel(providers, m.Model) {
			return fmt.Errorf("%w: %s[%d] %q: %w", ErrInvalidConfig, path, j, m.Model, ErrUnknownModel)
		}
	}
	if len(models) > 0 {
		pid, key, _ := models[0].Model.Split()
		if tc := providers[pid].Models[key].ToolCalling; tc != nil && !*tc {
			return invalid("%s[0] %q does not call tools; an agent's first model must", path, models[0].Model)
		}
	}
	return nil
}

func agentDigest(a AgentInfo) string {
	raw, err := json.Marshal(struct {
		ID, Name, Description, Policy, Delegation, Instructions string
		Use                                                     AgentUse
		Effort                                                  Effort
		Models                                                  []AgentModel
		ServiceTier                                             string `json:",omitempty"`
		Role                                                    string `json:",omitempty"`
	}{a.ID, a.Name, a.Description, a.Policy, a.Delegation, a.Instructions, a.Use, a.Effort, a.Models, a.ServiceTier, a.role})
	if err != nil {
		panic(err) // plain strings and slices always encode
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func cloneAgent(a Agent) Agent {
	if a.Enabled != nil {
		enabled := *a.Enabled
		a.Enabled = &enabled
	}
	a.Model = slices.Clone(a.Model)
	a.Models = slices.Clone(a.Models)
	return a
}

func cloneAgents(in map[string]Agent) map[string]Agent {
	if in == nil {
		return nil
	}
	out := make(map[string]Agent, len(in))
	for id, a := range in {
		out[id] = cloneAgent(a)
	}
	return out
}

func cloneAgentInfos(in []AgentInfo) []AgentInfo {
	out := slices.Clone(in)
	for i := range out {
		out[i].Models = slices.Clone(out[i].Models)
	}
	return out
}

// DelegationAgents are the catalog agents eligible says a launch kind may run, in catalog order:
// SpawnEligible for spawn_subagent, TaskEligible for start_task (ADR-0009 A3).
// A non-nil empty slice tells tool assembly the catalog explicitly has no eligible agents.
func (e Effective) DelegationAgents(eligible func(AgentInfo) bool) []AgentInfo {
	out := []AgentInfo{}
	for _, a := range e.Agents {
		if eligible(a) {
			out = append(out, a)
		}
	}
	return out
}

// Agent returns the catalog agent with id.
func (e Effective) Agent(id string) (AgentInfo, bool) {
	i := slices.IndexFunc(e.Agents, func(a AgentInfo) bool { return a.ID == id })
	if i < 0 {
		return AgentInfo{}, false
	}
	a := e.Agents[i]
	a.Models = slices.Clone(a.Models)
	return a, true
}

package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	coredocs "github.com/edynasty/LumenCortex/docs"
	"github.com/edynasty/LumenCortex/hostapi"
)

// The daemon owns the on-disk format, merge, validation and CAS. Its config.get/config.patch
// documents are JSON even when the selected file is YAML.

// ProviderConfigFilename is the default for a new document. Only the daemon
// selects an existing file; its GlobalPath or WorkspacePath may be YAML.
const ProviderConfigFilename = config.FileName

// ProviderConfigSchema is the $id of Core's canonical schema (docs/lumencortex.schema.json), the
// value a new file carries in $schema.
var ProviderConfigSchema = schemaID()

func schemaID() string {
	var doc struct {
		ID string `json:"$id"`
	}
	_ = json.Unmarshal(coredocs.ConfigSchema, &doc)
	return doc.ID
}

// ModelInfo is Core's picker row: it carries no credential and no header.
type ModelInfo = config.ModelInfo

// ConfigWarning is Core's structured configuration warning.
type ConfigWarning = config.Warning

// ConfigState is what the UI needs to pick a model and to explain what Core ignored.
type ConfigState struct {
	Workspace       string          `json:"workspace"`
	Trusted         bool            `json:"trusted"`
	Model           string          `json:"model"`
	Failover        []string        `json:"failover"`
	Models          []ModelInfo     `json:"models"`
	Warnings        []ConfigWarning `json:"warnings"`
	GlobalPath      string          `json:"globalPath"`
	WorkspacePath   string          `json:"workspacePath,omitempty"`
	GlobalDigest    string          `json:"globalDigest"`
	WorkspaceDigest string          `json:"workspaceDigest,omitempty"`
	Concurrency     Concurrency     `json:"concurrency"`
}

// AgentConcurrency is Core's concurrency object (ADR-0008): global only, read at every run start.
type AgentConcurrency = config.Concurrency

// Concurrency is the effective agent concurrency with Core's defaults and schema bounds, so the
// Settings page never hard-codes them.
type Concurrency struct {
	Current AgentConcurrency `json:"current"`
	Default AgentConcurrency `json:"default"`
	Max     AgentConcurrency `json:"max"`
}

// ProviderCatalogDocument is one configuration file as the provider panel edits it. Digest is the
// identity the file had when it was read; saving sends it back so a concurrent change is a conflict.
type ProviderCatalogDocument struct {
	Scope   string          `json:"scope"`
	Path    string          `json:"path"`
	Digest  string          `json:"digest"`
	Catalog ProviderCatalog `json:"catalog"`
}

// ProviderCatalog is the editable subset of a configuration file. Fields outside it (failover,
// agents, effort, checks, trustedWorkspaces, headers, timeouts, toolCalling, modalities and
// reasoning.echo) survive every save. Providers is always sent, as {} for a file without
// providers: the panel indexes it directly.
type ProviderCatalog struct {
	Schema    string                        `json:"$schema,omitempty"`
	Model     string                        `json:"model,omitempty"`
	Roles     map[string]config.RoleChain   `json:"roles,omitempty"`
	Providers map[string]ProviderDefinition `json:"providers"`
}

// RenamedFrom, set only by a rename, names the provider id this entry had in the file that was
// read; the fields outside the DTO are then carried over from that entry instead of dropped.
type ProviderDefinition struct {
	Name        string                   `json:"name,omitempty"`
	Package     string                   `json:"package,omitempty"`
	Settings    ProviderSettings         `json:"settings,omitempty"`
	Models      map[string]ProviderModel `json:"models,omitempty"`
	RenamedFrom string                   `json:"renamedFrom,omitempty"`
}

// ProviderSettings holds the editable connection fields. APIKey is an {env:NAME} reference, never a key.
type ProviderSettings struct {
	BaseURL     string `json:"baseURL,omitempty"`
	Endpoint    string `json:"endpoint,omitempty"`
	APIKey      string `json:"apiKey,omitempty"`
	ServiceTier string `json:"serviceTier,omitempty"`
	PromptCache string `json:"promptCache,omitempty"`
}

// RenamedFrom, set only by a rename, names the model key this entry had in the file that was read.
type ProviderModel struct {
	Name        string          `json:"name,omitempty"`
	ModelID     string          `json:"modelID,omitempty"`
	ServiceTier string          `json:"serviceTier,omitempty"`
	PromptCache string          `json:"promptCache,omitempty"`
	Limit       *ModelLimit     `json:"limit,omitempty"`
	Reasoning   *ModelReasoning `json:"reasoning,omitempty"`
	RenamedFrom string          `json:"renamedFrom,omitempty"`
}

// ModelReasoning is the editable part of a model's reasoning object: how effort is encoded for
// this model and which levels it accepts. reasoning.echo stays in the file untouched.
type ModelReasoning struct {
	// Format is one of the provider package's values ("" is the package default); the panel asks
	// Core for the list instead of hard-coding it.
	Format string `json:"format,omitempty"`
	// Efforts lists the levels the model accepts, lowest first.
	Efforts []string `json:"efforts,omitzero"`
}

type ModelLimit struct {
	Context int `json:"context,omitempty"`
	Output  int `json:"output,omitempty"`
}

// The daemon's provider probe answers as the page reads them: a provider that refused or could not be
// reached is a typed failure, without upstream text.
type (
	ProviderConnectionResult = hostapi.ProvidersTestConnectionView
	ProviderModelsResult     = hostapi.ProvidersDiscoverModelsView
)

// ConfigState loads the effective configuration of the open workspace ("" when none is open).
func (r *Runtime) ConfigState() (ConfigState, error) {
	state, _, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
	return state, err
}

// TrustWorkspace lists the open workspace in the global trustedWorkspaces. globalDigest is the
// GlobalDigest the UI last saw; a changed file is config.ErrConflict and nothing is written.
func (r *Runtime) TrustWorkspace(globalDigest string, generation uint64) (ConfigState, error) {
	pin, err := r.pinWorkspace()
	if err != nil {
		return ConfigState{}, err
	}
	// A digest belongs to the global file, so it cannot identify the project the user saw.
	if pin.generation != generation {
		return ConfigState{}, ErrWorkspaceChanged
	}
	ctx := context.Background()
	c := pin.host.client
	if _, err := c.ConfigTrustSet(ctx, hostapi.ConfigTrustSetRequest{Scope: c.Workspace(), Trusted: true, ExpectedGlobalDigest: globalDigest}); err != nil {
		return ConfigState{}, err
	}
	state, _, err := r.daemonConfigView(ctx, pin.workspace)
	if err != nil {
		return ConfigState{}, err
	}
	if state.Workspace != pin.workspace || r.Generation() != pin.generation {
		return ConfigState{}, ErrWorkspaceChanged
	}
	return state, nil
}

// SaveConcurrency writes concurrency to the global file; Core validates the bounds and reads the
// limits at the next run start. globalDigest is the GlobalDigest the UI last saw: a changed file is
// config.ErrConflict and nothing is written. Every other key of the file is kept.
func (r *Runtime) SaveConcurrency(globalDigest string, limits AgentConcurrency) (ConfigState, error) {
	return r.daemonPatchConfig(globalDigest, "global", func(f *config.File) { f.Concurrency = &limits })
}

func (r *Runtime) currentWorkspace() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.workspace
}

// ProviderCatalogScope reads one file raw, without the merge, for editing.
func (r *Runtime) ProviderCatalogScope(scope string) (ProviderCatalogDocument, error) {
	kind := normalizedScope(scope)
	if kind == "" {
		return ProviderCatalogDocument{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid provider scope")
	}
	state, view, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	raw, digest := view.GlobalDocument, view.GlobalDigest
	if kind == "workspace" {
		raw, digest = view.WorkspaceDocument, view.WorkspaceDigest
	}
	if len(raw) == 0 {
		return ProviderCatalogDocument{}, ErrNoWorkspace
	}
	var f config.File
	if err := json.Unmarshal(raw, &f); err != nil {
		return ProviderCatalogDocument{}, err
	}
	return ProviderCatalogDocument{Scope: kind, Path: state.scopePath(kind), Digest: digest, Catalog: catalogFromFile(f)}, nil
}

func (state ConfigState) scopePath(kind string) string {
	if kind == "workspace" {
		return state.WorkspacePath
	}
	return state.GlobalPath
}

func normalizedScope(scope string) string {
	switch strings.TrimSpace(scope) {
	case "workspace", "project":
		return hostapi.ConfigScopeWorkspace
	case "", "global":
		return hostapi.ConfigScopeGlobal
	default:
		return ""
	}
}

// SaveProviderCatalogScope applies the DTO to the file it was read from and saves it through Core.
// Providers and models absent from the DTO are deleted; every other field is kept. A file that
// changed since doc.Digest was read is config.ErrConflict and stays as it is.
func (r *Runtime) SaveProviderCatalogScope(scope string, doc ProviderCatalogDocument) (ProviderCatalogDocument, error) {
	kind := normalizedScope(scope)
	if kind == "" {
		return ProviderCatalogDocument{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid provider scope")
	}
	state, view, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	raw, digest := view.GlobalDocument, view.GlobalDigest
	if kind == "workspace" {
		raw, digest = view.WorkspaceDocument, view.WorkspaceDigest
	}
	if len(raw) == 0 {
		return ProviderCatalogDocument{}, ErrNoWorkspace
	}
	if digest != doc.Digest || (doc.Path != "" && doc.Path != state.scopePath(kind)) || (doc.Scope != "" && doc.Scope != kind) {
		return ProviderCatalogDocument{}, hostapi.NewError(hostapi.CodePreconditionFailed, config.ErrConflict.Error())
	}
	var f config.File
	if err := json.Unmarshal(raw, &f); err != nil {
		return ProviderCatalogDocument{}, err
	}
	next, err := applyCatalog(f, doc.Catalog)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	other, err := otherScopeFile(view, kind)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	if err := checkReasoning(next, other, kind); err != nil {
		return ProviderCatalogDocument{}, err
	}
	if err := checkReferences(next, other, kind, state.Trusted, state.Warnings); err != nil {
		return ProviderCatalogDocument{}, err
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	_, err = r.daemonPatchDocument(context.Background(), state.Workspace, kind, digest, encoded)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	return r.ProviderCatalogScope(kind)
}

func catalogFromFile(f config.File) ProviderCatalog {
	catalog := ProviderCatalog{Schema: f.Schema, Model: string(f.Model), Roles: f.Roles, Providers: map[string]ProviderDefinition{}}
	if catalog.Schema == "" {
		catalog.Schema = ProviderConfigSchema
	}
	for id, p := range f.Providers {
		def := ProviderDefinition{Name: p.Name, Package: p.Package}
		if p.Settings != nil {
			def.Settings = ProviderSettings{
				BaseURL: p.Settings.BaseURL, Endpoint: p.Settings.Endpoint, APIKey: p.Settings.APIKey,
				ServiceTier: p.Settings.ServiceTier, PromptCache: p.Settings.PromptCache,
			}
		}
		if len(p.Models) > 0 {
			def.Models = make(map[string]ProviderModel, len(p.Models))
		}
		for key, m := range p.Models {
			model := ProviderModel{Name: m.Name, ModelID: m.ModelID, ServiceTier: m.ServiceTier, PromptCache: m.PromptCache}
			if m.Limit != nil && (m.Limit.Context > 0 || m.Limit.Output > 0) {
				model.Limit = &ModelLimit{Context: m.Limit.Context, Output: m.Limit.Output}
			}
			if m.Reasoning != nil && (m.Reasoning.Format != "" || m.Reasoning.Efforts != nil) {
				model.Reasoning = &ModelReasoning{Format: m.Reasoning.Format, Efforts: effortStrings(m.Reasoning.Efforts)}
			}
			def.Models[key] = model
		}
		catalog.Providers[id] = def
	}
	return catalog
}

// applyCatalog overlays the DTO on the file it was read from. Only the DTO's fields change: the
// model, each provider's name, package, baseURL, endpoint and apiKey, and each model's name,
// modelID, limit, reasoning.format and reasoning.efforts, plus serviceTier and promptCache at
// both levels. Providers and models the DTO omits are removed. A renamed provider or model
// starts from the entry it was renamed from, so its other fields move with it. A package
// the dispatcher does not support is refused here, not at run time.
func applyCatalog(existing config.File, dto ProviderCatalog) (config.File, error) {
	out := existing
	out.Model = config.ModelRef(strings.TrimSpace(dto.Model))
	out.Roles = dto.Roles
	if out.Schema == "" {
		out.Schema = ProviderConfigSchema
	}
	var providers map[string]config.Provider
	if len(dto.Providers) > 0 {
		providers = make(map[string]config.Provider, len(dto.Providers))
	}
	for id, def := range dto.Providers {
		next, ok := existing.Providers[id]
		if !ok && def.RenamedFrom != "" {
			next = existing.Providers[def.RenamedFrom]
		}
		next.Name = def.Name
		pkg, err := providerPackageForSave(next.Package, def.Package)
		if err != nil {
			return config.File{}, fmt.Errorf("provider %s: %w", id, err)
		}
		next.Package = pkg
		next.Settings = overlaySettings(next.Settings, def.Settings)
		var models map[string]config.Model
		if len(def.Models) > 0 {
			models = make(map[string]config.Model, len(def.Models))
		}
		for key, dm := range def.Models {
			model, ok := next.Models[key]
			if !ok && dm.RenamedFrom != "" {
				model = next.Models[dm.RenamedFrom]
			}
			model.Name = dm.Name
			model.ModelID = dm.ModelID
			model.ServiceTier = dm.ServiceTier
			model.PromptCache = dm.PromptCache
			model.Limit = nil
			if dm.Limit != nil && (dm.Limit.Context > 0 || dm.Limit.Output > 0) {
				model.Limit = &config.Limit{Context: dm.Limit.Context, Output: dm.Limit.Output}
			}
			model.Reasoning = overlayReasoning(model.Reasoning, dm.Reasoning)
			models[key] = model
		}
		next.Models = models
		providers[id] = next
	}
	out.Providers = providers
	return out, nil
}

// providerPackageForSave keeps the file's package when the DTO sends none, and normalizes a sent
// one through Core: legacy ids collapse to openai-compatible and unknown protocols are refused.
func providerPackageForSave(existing, dto string) (string, error) {
	dto = strings.TrimSpace(dto)
	if dto == "" {
		return existing, nil
	}
	return config.NormalizePackage(dto)
}

func overlaySettings(existing *config.ProviderSettings, dto ProviderSettings) *config.ProviderSettings {
	var s config.ProviderSettings
	if existing != nil {
		s = *existing
	}
	if existing == nil && dto == (ProviderSettings{}) {
		return nil
	}
	s.BaseURL, s.Endpoint, s.APIKey = dto.BaseURL, dto.Endpoint, dto.APIKey
	s.ServiceTier = dto.ServiceTier
	s.PromptCache = dto.PromptCache
	return &s
}

// overlayReasoning keeps the reasoning fields the panel does not edit (echo, and whatever a later
// Core adds) and replaces the format and the efforts list. An empty format and list leave no
// reasoning object behind, unless echo still needs one.
func overlayReasoning(existing *config.Reasoning, dto *ModelReasoning) *config.Reasoning {
	var r config.Reasoning
	if existing != nil {
		r = *existing
	}
	r.Format, r.Efforts = "", nil
	if dto != nil {
		r.Format = strings.ToLower(strings.TrimSpace(dto.Format))
		if dto.Efforts != nil {
			r.Efforts = make([]config.Effort, 0, len(dto.Efforts))
		}
		for _, level := range dto.Efforts {
			if level = strings.TrimSpace(level); level != "" {
				r.Efforts = append(r.Efforts, config.Effort(level))
			}
		}
	}
	if r.Format == "" && r.Efforts == nil && r.Echo == "" {
		return nil
	}
	return &r
}

// effortStrings renders a model's effort levels for the DTO; nil when it declares none.
func effortStrings(efforts []config.Effort) []string {
	if efforts == nil {
		return nil
	}
	out := make([]string, len(efforts))
	for i, level := range efforts {
		out[i] = string(level)
	}
	return out
}

// ReasoningFormats returns the reasoning.format values a provider package accepts, the package
// default ("") first. Core owns the list, so the panel never hard-codes one.
func ReasoningFormats(pkg string) []string {
	formats := config.ReasoningFormats(pkg)
	if formats == nil {
		return []string{}
	}
	return formats
}

// ReasoningEffortChoices is what a model's efforts list may hold: Core's whole ladder, lowest
// first, and per reasoning.format of the package the levels that format accepts.
type ReasoningEffortChoices struct {
	Levels   []string            `json:"levels"`
	Accepted map[string][]string `json:"accepted"`
}

// ReasoningEfforts returns Core's effort ladder and, for each format the package implements, the
// levels it accepts (config.ReasoningEfforts). Core owns both, so the panel restates no rule.
func ReasoningEfforts(pkg string) ReasoningEffortChoices {
	choices := ReasoningEffortChoices{Levels: effortStrings(config.EffortLevels()), Accepted: map[string][]string{}}
	for _, format := range config.ReasoningFormats(pkg) {
		choices.Accepted[format] = effortStrings(config.ReasoningEfforts(pkg, format))
	}
	return choices
}

// checkReasoning refuses a save Core's loader would refuse (a format the provider's package does
// not implement, or a level the format does not accept), so the panel reports the problem instead
// of leaving a file Core can no longer read. It is Core's own check.
func checkReasoning(file, other config.File, kind string) error {
	providers := file.Providers
	if kind == "workspace" && len(other.Providers) > 0 {
		// Validate workspace models under the inherited protocol without pinning it in the file.
		providers = make(map[string]config.Provider, len(file.Providers))
		for id, p := range file.Providers {
			if p.Package == "" {
				p.Package = other.Providers[id].Package
			}
			providers[id] = p
		}
	}
	return config.ValidateProviderReasoning(providers)
}

// Report orphaned references before sending the patch. Always check the draft itself. For a
// global save, protect workspace selections Core accepted, not overrides it explicitly dropped.
func checkReferences(edited, other config.File, kind string, trusted bool, warnings []ConfigWarning) error {
	var ignored map[string]bool
	if kind == "global" && !trusted {
		// Untrusted projects may select global models but cannot supply any of their own.
		other.Providers = nil
		ignored = make(map[string]bool, len(warnings))
		for _, warning := range warnings {
			if warning.Code == config.WarnUntrustedOverride {
				ignored[warning.Key] = true
			}
		}
		if ignored["model"] {
			other.Model = ""
		}
		if ignored["failover"] {
			other.Failover = nil
		}
	}
	defined := map[config.ModelRef]bool{}
	for _, f := range []config.File{edited, other} {
		for id, p := range f.Providers {
			for key := range p.Models {
				defined[config.ModelRef(id+"/"+key)] = true
			}
		}
	}
	checkChain := func(key string, chain config.RoleChain) error {
		for i, candidate := range chain {
			if defined[config.ModelRef(candidate)] {
				continue
			}
			if j := strings.LastIndexByte(candidate, ':'); j >= 0 && defined[config.ModelRef(candidate[:j])] {
				continue
			}
			return fmt.Errorf("%w: model %s is still listed by %s[%d]", config.ErrInvalidConfig, candidate, key, i)
		}
		return nil
	}
	checkFile := func(f config.File, skip map[string]bool) error {
		for name, chain := range f.Roles {
			key := "roles." + name
			if skip[key] {
				continue
			}
			if err := checkChain(key, chain); err != nil {
				return err
			}
		}
		refs := append([]config.ModelRef{f.Model}, f.Failover...)
		for _, ref := range refs {
			if ref != "" && !defined[ref] {
				return fmt.Errorf("%w: model %s is still used as the default or failover model", config.ErrInvalidConfig, ref)
			}
		}
		// An agent's list is a reference too (ADR-0009): Core refuses to load a file that names a
		// model the merged catalog no longer has, so a provider edit must not orphan one.
		for id, agent := range f.Agents {
			if skip["agents."+id] {
				continue
			}
			if len(agent.Model) != 1 || !strings.HasPrefix(agent.Model[0], "@") || strings.Contains(agent.Model[0], "/") {
				if err := checkChain("agents."+id+".model", agent.Model); err != nil {
					return err
				}
			}
			for i, candidate := range agent.Models {
				if !defined[candidate.Model] {
					return fmt.Errorf("%w: model %s is still listed by agent %s (models[%d])", config.ErrInvalidConfig, candidate.Model, id, i)
				}
			}
		}
		return nil
	}
	if err := checkFile(edited, nil); err != nil {
		return err
	}
	return checkFile(other, ignored)
}

// otherScopeFile is the file of the scope that is not being saved, from the same config.get view, so
// a save cannot orphan a model reference that file holds. Without a workspace it is empty.
func otherScopeFile(view hostapi.ConfigView, kind string) (config.File, error) {
	raw := view.WorkspaceDocument
	if kind == "workspace" {
		raw = view.GlobalDocument
	}
	var f config.File
	if len(raw) == 0 {
		return f, nil
	}
	err := json.Unmarshal(raw, &f)
	return f, err
}

// probeScope is the Host scope of the settings page's scope. The global page probes the global
// configuration alone: an open project may send the same provider to another address.
func (r *Runtime) probeScope(scope string) (*hostapi.Scope, error) {
	switch normalizedScope(scope) {
	case "":
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid provider scope")
	case hostapi.ConfigScopeGlobal:
		return nil, nil
	}
	attached := r.attachedScope()
	if attached == nil {
		return nil, ErrNoWorkspace
	}
	return attached, nil
}

// DiscoverProviderModels asks the daemon for the models a provider saved in scope offers.
func (r *Runtime) DiscoverProviderModels(ctx context.Context, scope, providerID string) (ProviderModelsResult, error) {
	hostScope, err := r.probeScope(scope)
	if err != nil {
		return ProviderModelsResult{}, err
	}
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return ProviderModelsResult{}, err
	}
	return c.ProvidersDiscoverModels(ctx, hostapi.ProvidersDiscoverModelsRequest{Scope: hostScope, ProviderID: providerID})
}

// TestProviderConnection asks the daemon to reach a provider saved in scope. A non-empty draftAPIKey,
// typed but not saved, is tried instead of the saved credential; it goes to the daemon once and is not
// stored.
func (r *Runtime) TestProviderConnection(ctx context.Context, scope, providerID, draftAPIKey string) (ProviderConnectionResult, error) {
	hostScope, err := r.probeScope(scope)
	if err != nil {
		return ProviderConnectionResult{}, err
	}
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return ProviderConnectionResult{}, err
	}
	req := hostapi.ProvidersTestConnectionRequest{Scope: hostScope, ProviderID: providerID}
	if key := strings.TrimSpace(draftAPIKey); key != "" {
		req.Draft = &hostapi.ProviderProbeDraft{APIKey: key}
	}
	return c.ProvidersTestConnection(ctx, req)
}

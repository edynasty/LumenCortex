package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	coredocs "github.com/edynasty/LumenCortex/docs"
	"github.com/edynasty/LumenCortex/hostapi"
)

// This file is the Desktop adapter over Core's config package. Core is the one reader, merger and
// writer of lumencortex.json; nothing here parses, merges or validates configuration on its own
// beyond translating between Core's File and the v1-shaped editing DTO the provider panel uses.

// ProviderConfigFilename is the name of the global and the workspace configuration file.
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
	Workspace    string          `json:"workspace"`
	Trusted      bool            `json:"trusted"`
	Model        string          `json:"model"`
	Failover     []string        `json:"failover"`
	Models       []ModelInfo     `json:"models"`
	Warnings     []ConfigWarning `json:"warnings"`
	GlobalPath   string          `json:"globalPath"`
	GlobalDigest string          `json:"globalDigest"`
	Concurrency  Concurrency     `json:"concurrency"`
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
// agents, effort, checks, trustedWorkspaces, headers, timeouts, toolCalling, modalities, and a
// model's reasoning.echo) are never part of the DTO and survive every save. Providers is always
// sent, as {} for a file without providers: the panel indexes it directly.
type ProviderCatalog struct {
	Schema    string                        `json:"$schema,omitempty"`
	Model     string                        `json:"model,omitempty"`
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
	BaseURL  string `json:"baseURL,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
}

// RenamedFrom, set only by a rename, names the model key this entry had in the file that was read.
type ProviderModel struct {
	Name        string          `json:"name,omitempty"`
	ModelID     string          `json:"modelID,omitempty"`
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
	Efforts []string `json:"efforts,omitempty"`
}

type ModelLimit struct {
	Context int `json:"context,omitempty"`
	Output  int `json:"output,omitempty"`
}

type DiscoveredModel struct {
	ID string `json:"id"`
}

type ProviderConnectionResult struct {
	OK      bool   `json:"ok"`
	Models  int    `json:"models"`
	Message string `json:"message"`
}

// ConfigState loads the effective configuration of the open workspace ("" when none is open).
func (r *Runtime) ConfigState() (ConfigState, error) {
	if r.daemonRequested {
		state, _, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
		return state, err
	}
	cfg, err := config.Load(r.currentWorkspace())
	if err != nil {
		return ConfigState{}, err
	}
	state := configState(cfg)
	r.applyCredentialAvailability(cfg, state.Models)
	return state, nil
}

// applyCredentialAvailability re-reports each model's apiKeySet with the Desktop's credential
// resolver: a {secret:NAME} reference counts as set exactly when the platform store holds it.
// Core's Catalog() alone knows only the environment, so it reports secret references as unset.
func (r *Runtime) applyCredentialAvailability(cfg *config.Config, models []ModelInfo) {
	resolver := r.credentialResolver()
	for i := range models {
		m, err := cfg.Resolve(models[i].Ref)
		if err != nil {
			continue
		}
		models[i].APIKeySet = m.APIKeySet(resolver)
	}
}

func configState(cfg *config.Config) ConfigState {
	eff := cfg.Effective()
	global := cfg.Global()
	state := ConfigState{
		Workspace:    eff.Workspace,
		Trusted:      eff.Trusted,
		Model:        string(eff.Model),
		Failover:     make([]string, 0, len(eff.Failover)),
		Models:       cfg.Catalog(),
		Warnings:     append([]ConfigWarning{}, eff.Warnings...),
		GlobalPath:   global.Path,
		GlobalDigest: global.Digest,
		Concurrency: Concurrency{
			Current: eff.Concurrency,
			Default: (*config.Concurrency)(nil).Limits(),
			Max:     AgentConcurrency{MaxAgents: config.MaxMaxAgents, MaxChildrenPerParent: config.MaxMaxChildrenPerParent},
		},
	}
	for _, ref := range eff.Failover {
		state.Failover = append(state.Failover, string(ref))
	}
	if state.Models == nil {
		state.Models = []ModelInfo{}
	}
	// default_limit is reported per resolved model, not on the merged view.
	for _, info := range state.Models {
		if resolved, err := cfg.Resolve(info.Ref); err == nil {
			state.Warnings = append(state.Warnings, resolved.Warnings...)
		}
	}
	return state
}

// TrustWorkspace lists the open workspace in the global trustedWorkspaces. globalDigest is the
// GlobalDigest the UI last saw; a changed file is config.ErrConflict and nothing is written.
func (r *Runtime) TrustWorkspace(globalDigest string) (ConfigState, error) {
	if r.daemonRequested {
		workspace := r.currentWorkspace()
		if workspace == "" {
			return ConfigState{}, ErrNoWorkspace
		}
		c, _, err := r.daemon.client(context.Background())
		if err != nil {
			return ConfigState{}, err
		}
		r.mu.RLock()
		workspaceScope := hostapi.Scope{WorkspaceID: r.attachment.WorkspaceID}
		r.mu.RUnlock()
		view, err := c.ConfigTrustSet(context.Background(), hostapi.ConfigTrustSetRequest{Scope: workspaceScope, Trusted: true, ExpectedGlobalDigest: globalDigest})
		if err != nil {
			return ConfigState{}, err
		}
		state, _, err := r.daemonConfigView(context.Background(), workspace)
		if err == nil {
			state.Trusted = view.Trusted
			state.GlobalDigest = view.GlobalDigest
		}
		return state, err
	}
	workspace := r.currentWorkspace()
	if workspace == "" {
		return ConfigState{}, ErrNoWorkspace
	}
	cfg, err := config.Load(workspace)
	if err != nil {
		return ConfigState{}, err
	}
	eff := cfg.Effective()
	global := cfg.Global()
	if global.Digest != globalDigest {
		return ConfigState{}, fmt.Errorf("%w: %s", config.ErrConflict, global.Path)
	}
	if !eff.Trusted {
		file := global.File
		file.TrustedWorkspaces = append(slices.Clone(file.TrustedWorkspaces), eff.Workspace)
		if file.Schema == "" {
			file.Schema = ProviderConfigSchema
		}
		if _, err := config.Save(global.Path, file, globalDigest); err != nil {
			return ConfigState{}, err
		}
	}
	return r.ConfigState()
}

// SaveConcurrency writes concurrency to the global file; Core validates the bounds and reads the
// limits at the next run start. globalDigest is the GlobalDigest the UI last saw: a changed file is
// config.ErrConflict and nothing is written. Every other key of the file is kept.
func (r *Runtime) SaveConcurrency(globalDigest string, limits AgentConcurrency) (ConfigState, error) {
	if r.daemonRequested {
		return r.daemonPatchConfig(globalDigest, "global", func(f *config.File) { f.Concurrency = &limits })
	}
	cfg, err := config.Load(r.currentWorkspace())
	if err != nil {
		return ConfigState{}, err
	}
	global := cfg.Global()
	if global.Digest != globalDigest {
		return ConfigState{}, fmt.Errorf("%w: %s", config.ErrConflict, global.Path)
	}
	file := global.File
	file.Concurrency = &limits
	if file.Schema == "" {
		file.Schema = ProviderConfigSchema
	}
	if _, err := config.Save(global.Path, file, globalDigest); err != nil {
		return ConfigState{}, err
	}
	return r.ConfigState()
}

func (r *Runtime) currentWorkspace() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.workspace
}

func (r *Runtime) scopePath(scope string) (string, error) {
	switch strings.TrimSpace(scope) {
	case "", "global":
		dir, err := config.GlobalDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, config.FileName), nil
	case "workspace":
		workspace := r.currentWorkspace()
		if workspace == "" {
			return "", ErrNoWorkspace
		}
		return filepath.Join(workspace, config.FileName), nil
	default:
		return "", fmt.Errorf("invalid provider config scope %q", scope)
	}
}

// ProviderCatalogScope reads one file raw, without the merge, for editing.
func (r *Runtime) ProviderCatalogScope(scope string) (ProviderCatalogDocument, error) {
	if r.daemonRequested {
		_, view, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
		if err != nil {
			return ProviderCatalogDocument{}, err
		}
		kind := normalizedScope(scope)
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
		return ProviderCatalogDocument{Scope: kind, Digest: digest, Catalog: catalogFromFile(f)}, nil
	}
	path, err := r.scopePath(scope)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	return readCatalogDocument(normalizedScope(scope), path)
}

func normalizedScope(scope string) string {
	if strings.TrimSpace(scope) == "workspace" {
		return "workspace"
	}
	return "global"
}

func readCatalogDocument(scope, path string) (ProviderCatalogDocument, error) {
	doc, err := config.ReadDocument(path)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	return ProviderCatalogDocument{Scope: scope, Path: doc.Path, Digest: doc.Digest, Catalog: catalogFromFile(doc.File)}, nil
}

// SaveProviderCatalogScope applies the DTO to the file it was read from and saves it through Core.
// Providers and models absent from the DTO are deleted; every other field is kept. A file that
// changed since doc.Digest was read is config.ErrConflict and stays as it is.
func (r *Runtime) SaveProviderCatalogScope(scope string, doc ProviderCatalogDocument) (ProviderCatalogDocument, error) {
	if r.daemonRequested {
		kind := normalizedScope(scope)
		_, view, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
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
		if digest != doc.Digest {
			return ProviderCatalogDocument{}, hostapi.NewError(hostapi.CodePreconditionFailed, "configuration digest changed")
		}
		var f config.File
		if err := json.Unmarshal(raw, &f); err != nil {
			return ProviderCatalogDocument{}, err
		}
		next, err := applyCatalog(f, doc.Catalog)
		if err != nil {
			return ProviderCatalogDocument{}, err
		}
		if err := checkReasoning(next); err != nil {
			return ProviderCatalogDocument{}, err
		}
		encoded, err := json.Marshal(next)
		if err != nil {
			return ProviderCatalogDocument{}, err
		}
		_, err = r.daemonPatchDocument(context.Background(), kind, digest, encoded)
		if err != nil {
			return ProviderCatalogDocument{}, err
		}
		return r.ProviderCatalogScope(kind)
	}
	path, err := r.scopePath(scope)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	current, err := config.ReadDocument(path)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	if current.Digest != doc.Digest {
		return ProviderCatalogDocument{}, fmt.Errorf("%w: %s", config.ErrConflict, path)
	}
	next, err := applyCatalog(current.File, doc.Catalog)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	other, err := r.otherScopeFile(scope)
	if err != nil {
		return ProviderCatalogDocument{}, err
	}
	if err := checkReasoning(next); err != nil {
		return ProviderCatalogDocument{}, err
	}
	if err := checkReferences(next, other); err != nil {
		return ProviderCatalogDocument{}, err
	}
	if _, err := config.Save(path, next, doc.Digest); err != nil {
		return ProviderCatalogDocument{}, err
	}
	return readCatalogDocument(normalizedScope(scope), path)
}

// otherScopeFile reads the file of the scope that is not being saved, so a deletion cannot orphan
// a model reference that file holds.
func (r *Runtime) otherScopeFile(scope string) (config.File, error) {
	other := "workspace"
	if normalizedScope(scope) == "workspace" {
		other = "global"
	}
	path, err := r.scopePath(other)
	if errors.Is(err, ErrNoWorkspace) {
		return config.File{}, nil
	}
	if err != nil {
		return config.File{}, err
	}
	doc, err := config.ReadDocument(path)
	if err != nil {
		return config.File{}, err
	}
	return doc.File, nil
}

func catalogFromFile(f config.File) ProviderCatalog {
	catalog := ProviderCatalog{Schema: f.Schema, Model: string(f.Model), Providers: map[string]ProviderDefinition{}}
	if catalog.Schema == "" {
		catalog.Schema = ProviderConfigSchema
	}
	for id, p := range f.Providers {
		def := ProviderDefinition{Name: p.Name, Package: p.Package}
		if p.Settings != nil {
			def.Settings = ProviderSettings{BaseURL: p.Settings.BaseURL, Endpoint: p.Settings.Endpoint, APIKey: p.Settings.APIKey}
		}
		if len(p.Models) > 0 {
			def.Models = make(map[string]ProviderModel, len(p.Models))
		}
		for key, m := range p.Models {
			model := ProviderModel{Name: m.Name, ModelID: m.ModelID}
			if m.Limit != nil && (m.Limit.Context > 0 || m.Limit.Output > 0) {
				model.Limit = &ModelLimit{Context: m.Limit.Context, Output: m.Limit.Output}
			}
			if m.Reasoning != nil && (m.Reasoning.Format != "" || len(m.Reasoning.Efforts) > 0) {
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
// modelID, limit, reasoning.format and reasoning.efforts. Providers and models the DTO omits are
// removed. A renamed provider or model starts from the entry it was renamed from, so its other
// fields move with it. A package the dispatcher does not support is refused here, not at run time.
func applyCatalog(existing config.File, dto ProviderCatalog) (config.File, error) {
	out := existing
	out.Model = config.ModelRef(strings.TrimSpace(dto.Model))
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
// one through Core: the legacy ids collapse to openai-compatible, and any other value is refused
// with a clear error, because the dispatcher supports only those two protocols.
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
		for _, level := range dto.Efforts {
			if level = strings.TrimSpace(level); level != "" {
				r.Efforts = append(r.Efforts, config.Effort(level))
			}
		}
	}
	if r.Format == "" && len(r.Efforts) == 0 && r.Echo == "" {
		return nil
	}
	return &r
}

// effortStrings renders a model's effort levels for the DTO; nil when it declares none.
func effortStrings(efforts []config.Effort) []string {
	if len(efforts) == 0 {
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
func checkReasoning(file config.File) error {
	return config.ValidateProviderReasoning(file.Providers)
}

// checkReferences refuses a save that would leave a model reference, in either file, pointing at a
// model no file defines any more: Core would then refuse to load the configuration at all.
func checkReferences(edited, other config.File) error {
	defined := map[config.ModelRef]bool{}
	for _, f := range []config.File{edited, other} {
		for id, p := range f.Providers {
			for key := range p.Models {
				defined[config.ModelRef(id+"/"+key)] = true
			}
		}
	}
	for _, f := range []config.File{edited, other} {
		refs := append([]config.ModelRef{f.Model}, f.Failover...)
		for _, ref := range refs {
			if ref != "" && !defined[ref] {
				return fmt.Errorf("%w: model %s is still used as the default or failover model", config.ErrInvalidConfig, ref)
			}
		}
		// An agent's list is a reference too (ADR-0009): Core refuses to load a file that names a
		// model the merged catalog no longer has, so a provider edit must not orphan one.
		for id, agent := range f.Agents {
			for i, candidate := range agent.Models {
				if !defined[candidate.Model] {
					return fmt.Errorf("%w: model %s is still listed by agent %s (models[%d])", config.ErrInvalidConfig, candidate.Model, id, i)
				}
			}
		}
	}
	return nil
}

func (r *Runtime) DiscoverProviderModels(providerID string) ([]DiscoveredModel, error) {
	if r.daemonRequested {
		// It reads the local file and credential store and has no Host RPC yet.
		return nil, errDaemonUnsupported()
	}
	cfg, err := config.Load(r.currentWorkspace())
	if err != nil {
		return nil, err
	}
	provider, err := cfg.Provider(providerID)
	if err != nil {
		return nil, err
	}
	return discoverProviderModels(provider, r.credentialResolver())
}

func (r *Runtime) TestProviderConnection(providerID string) (ProviderConnectionResult, error) {
	models, err := r.DiscoverProviderModels(providerID)
	if err != nil {
		return ProviderConnectionResult{}, err
	}
	return ProviderConnectionResult{
		OK:      true,
		Models:  len(models),
		Message: fmt.Sprintf("provider reachable; discovered %d models", len(models)),
	}, nil
}

func providerModelsURL(provider config.ResolvedProvider) (string, error) {
	chatPath, modelsPath := "/chat/completions", "/models"
	if provider.Package == config.PackageAnthropicMessages {
		chatPath, modelsPath = "/v1/messages", "/v1/models"
	}
	base := strings.TrimSpace(provider.BaseURL)
	if base == "" {
		if endpoint := strings.TrimSpace(provider.Endpoint); endpoint != "" {
			base = strings.TrimSuffix(endpoint, chatPath)
		}
	}
	if base == "" {
		return "", errors.New("provider baseURL is required for model discovery")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("provider baseURL is invalid")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + modelsPath
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

const discoveryTimeout = 12 * time.Second

// discoverProviderModels lists the provider's models with the settings Core resolved, speaking
// the provider's own wire protocol: openai-compatible models authorize with a Bearer token,
// anthropic-messages models with x-api-key plus anthropic-version. The provider's configured
// headers win over both defaults. Redirects are refused, because Go would forward custom
// credential headers to the redirect target. Errors never carry the key, not even when the
// upstream echoes it in its error body: every error text passes the redactor.
func discoverProviderModels(provider config.ResolvedProvider, resolver config.CredentialResolver) ([]DiscoveredModel, error) {
	modelsURL, err := providerModelsURL(provider)
	if err != nil {
		return nil, err
	}
	key, err := provider.ResolveAPIKey(resolver)
	if err != nil {
		return nil, err
	}
	redact := secretRedactor(key)
	ctx, cancel := context.WithTimeout(context.Background(), discoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, redact(err)
	}
	for name, value := range provider.Headers {
		req.Header.Set(name, value)
	}
	req.Header.Set("Accept", "application/json")
	switch provider.Package {
	case config.PackageAnthropicMessages:
		if key != "" && req.Header.Get("x-api-key") == "" {
			req.Header.Set("x-api-key", key)
		}
		if req.Header.Get("anthropic-version") == "" {
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	default:
		if key != "" && req.Header.Get("Authorization") == "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}

	client := &http.Client{
		Timeout:       discoveryTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, redact(redactTransportError(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, redact(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, redact(fmt.Errorf("provider models request failed: status=%d%s", resp.StatusCode, errorExcerpt(body)))
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, redact(fmt.Errorf("parse provider models response: %w", err))
	}
	out := make([]DiscoveredModel, 0, len(payload.Data))
	seen := map[string]bool{}
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, DiscoveredModel{ID: id})
		if len(out) >= 500 {
			break
		}
	}
	return out, nil
}

// errorExcerpt is a one-line, bounded excerpt of an upstream error body so a failed request can
// explain itself; secretRedactor strips the key from the assembled message before it is returned.
func errorExcerpt(body []byte) string {
	const max = 256
	excerpt := strings.TrimSpace(string(body))
	if len(excerpt) > max {
		excerpt = excerpt[:max]
	}
	if i := strings.IndexAny(excerpt, "\r\n"); i >= 0 {
		excerpt = excerpt[:i]
	}
	if excerpt == "" {
		return ""
	}
	return ": " + excerpt
}

// secretRedactor returns a function that strips every occurrence of the secret from an error's
// text; with an empty secret it is the identity. The wrapped error loses its identity, which is
// acceptable only on this path: an error that carries the key cannot be shown at all.
func secretRedactor(secret string) func(error) error {
	if secret == "" {
		return func(err error) error { return err }
	}
	return func(err error) error {
		if err == nil || !strings.Contains(err.Error(), secret) {
			return err
		}
		return errors.New(strings.ReplaceAll(err.Error(), secret, "[redacted]"))
	}
}

// redactTransportError keeps the failure reason of a request error but not the request URL, which
// a provider may have configured with a token in its query.
func redactTransportError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("provider request failed: %w", urlErr.Err)
	}
	return err
}

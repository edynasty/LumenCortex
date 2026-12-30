package config

import (
	"fmt"
	"slices"
	"time"
)

// Fallbacks for models with neither configured limits nor known family metadata.
const (
	DefaultContext     = 128000
	DefaultOutput      = 16384
	DefaultIdleTimeout = 120 * time.Second
)

// ResolvedModel is the settings for one catalog model with every default applied. It holds the
// apiKey reference, never the key: ResolveAPIKey reads the environment or the CredentialResolver
// when a provider client is built.
type ResolvedModel struct {
	Ref          ModelRef
	ProviderID   string
	ProviderName string
	ModelKey     string
	ModelName    string
	// ModelID is the upstream id sent in the request's model field.
	ModelID string
	// PromptCache is the effective policy: model, then provider, then the protocol default.
	PromptCache string
	// ServiceTier is the model override or the provider tier. "none" explicitly disables it.
	ServiceTier string
	// Package is the provider's wire protocol, normalized (NormalizePackage): it selects the
	// adapter the provider package dispatcher builds.
	Package  string
	BaseURL  string
	Endpoint string
	// APIKeyRef is the configured {env:NAME} or {secret:NAME} reference, "" when the provider needs no key.
	APIKeyRef string
	// Headers are sent with every request. They are configuration, not a secret store, but may
	// carry tokens, so they are kept out of JSON.
	Headers         map[string]string `json:"-"`
	Context, Output int
	// ReasoningFormat is the model's reasoning.format, inferred from family and package if absent.
	ReasoningFormat string
	ReasoningEcho   string
	Efforts         []Effort
	ToolCalling     bool
	InputModalities []string
	// RequestTimeout is 0 for no whole-request cap.
	RequestTimeout time.Duration
	IdleTimeout    time.Duration
	Warnings       []Warning
	// OutputSet reports an explicit limit.output. An inferred output is a reservation,
	// not a request to send max_tokens (D4).
	OutputSet bool
	// Cost is the model's price; nil when none is configured (its cost is unknown).
	Cost *Cost
	// Profile is the model's execution profile; nil uses the default presentation and limits.
	Profile *ModelProfile
	// ContextSet reports an explicit or catalog window. Only the unknown-model fallback
	// uses the replayable window.default_context rule.
	ContextSet bool
}

// ResolvedProvider is the connection settings of one catalog provider after merge and trust. Like
// ResolvedModel it holds the apiKey reference, never the key.
type ResolvedProvider struct {
	ID, Name string
	// Package is the provider's wire protocol, normalized (NormalizePackage): it selects the
	// adapter the provider package dispatcher builds.
	Package  string
	BaseURL  string
	Endpoint string
	// APIKeyRef is the configured {env:NAME} or {secret:NAME} reference, "" when the provider needs no key.
	APIKeyRef string
	// PromptCache applies to models that do not override the provider policy.
	PromptCache string
	// ServiceTier applies to models that do not override the provider tier.
	ServiceTier string
	// Headers are sent with every request; they may carry tokens and stay out of JSON.
	Headers        map[string]string `json:"-"`
	RequestTimeout time.Duration
	IdleTimeout    time.Duration
}

// APIKeyEnv returns the environment variable that holds the key, "" when there is none.
func (p ResolvedProvider) APIKeyEnv() string {
	name, _ := EnvName(p.APIKeyRef)
	return name
}

// APIKeySet reports whether the key is available: the variable of an {env:NAME} reference is set,
// or the CredentialResolver can resolve a {secret:NAME} reference. A nil resolver knows only the
// environment, so a secret reference reports false.
func (p ResolvedProvider) APIKeySet(r CredentialResolver) bool {
	v, err := p.ResolveAPIKey(r)
	return err == nil && v != ""
}

// ResolveAPIKey reads the key from the environment or the resolver, with the semantics of
// ResolvedModel.ResolveAPIKey.
func (p ResolvedProvider) ResolveAPIKey(r CredentialResolver) (string, error) {
	return resolveAPIKey(p.ID, "provider "+p.ID, p.APIKeyRef, r)
}

// APIKeyEnv returns the environment variable that holds the key, "" when there is none.
func (m ResolvedModel) APIKeyEnv() string {
	name, _ := EnvName(m.APIKeyRef)
	return name
}

// APIKeySet reports whether the key is available; it is what hosts may show. With a nil resolver
// only environment references can be confirmed.
func (m ResolvedModel) APIKeySet(r CredentialResolver) bool {
	v, err := m.ResolveAPIKey(r)
	return err == nil && v != ""
}

// ResolveAPIKey reads the key from the environment or the resolver. Call it only while building a
// provider client and keep the result out of logs, errors and events. It returns "" without error
// when the provider has no apiKey, and errors that name only the reference when it cannot be
// resolved. Each reference picks exactly one source: {env:NAME} reads the environment, {secret:NAME}
// reads r, and a nil r with a secret reference is an error naming only the reference.
func (m ResolvedModel) ResolveAPIKey(r CredentialResolver) (string, error) {
	return resolveAPIKey(m.ProviderID, string(m.Ref), m.APIKeyRef, r)
}

// ModelInfo describes a catalog model for pickers. It carries no credential and no header.
type ModelInfo struct {
	Package         string   `json:"-"`
	Ref             ModelRef `json:"ref"`
	ProviderName    string   `json:"providerName"`
	ModelName       string   `json:"modelName"`
	ModelID         string   `json:"modelID"`
	Context         int      `json:"context"`
	Output          int      `json:"output"`
	ToolCalling     bool     `json:"toolCalling"`
	InputModalities []string `json:"inputModalities"`
	ReasoningFormat string   `json:"reasoningFormat"`
	Efforts         []Effort `json:"efforts,omitempty"`
	ServiceTier     string   `json:"serviceTier,omitempty"`
	SupportsFast    bool     `json:"supportsFast,omitempty"`
	// APIKeyEnv names the variable; APIKeySet tells whether it is set. Never its value.
	APIKeyEnv string `json:"apiKeyEnv,omitempty"`
	APIKeySet bool   `json:"apiKeySet"`
}

// Catalog lists every model of the merged provider catalog, sorted by reference.
func (c *Config) Catalog() []ModelInfo {
	var out []ModelInfo
	// Nonstandard tiers have no guaranteed tariff under a hard dollar ceiling.
	unpricedAllowed := c.eff.Execution.Budget == nil || c.eff.Execution.Budget.CostLimitUSD == 0
	for _, pid := range sortedKeys(c.providers) {
		for _, key := range sortedKeys(c.providers[pid].Models) {
			m, err := c.Resolve(ModelRef(pid + "/" + key))
			if err != nil {
				continue
			}
			out = append(out, ModelInfo{
				Package: m.Package,
				Ref:     m.Ref, ProviderName: m.ProviderName, ModelName: m.ModelName, ModelID: m.ModelID,
				Context: m.Context, Output: m.Output, ToolCalling: m.ToolCalling,
				InputModalities: m.InputModalities, ReasoningFormat: m.ReasoningFormat, Efforts: m.Efforts,
				ServiceTier: m.ServiceTier, APIKeyEnv: m.APIKeyEnv(), APIKeySet: m.APIKeySet(nil),
				SupportsFast: unpricedAllowed && m.ToolCalling && ValidateServiceTier(m.Package, "priority") == nil &&
					(m.Profile == nil || m.Profile.Budget == nil || m.Profile.Budget.CostLimitUSD == 0),
			})
		}
	}
	return out
}

// Provider returns the settings of one catalog provider, or ErrUnknownProvider. It reads the merged
// catalog, so a workspace override that the trust rules dropped is not visible here.
func (c *Config) Provider(id string) (ResolvedProvider, error) {
	p, ok := c.providers[id]
	if !ok {
		return ResolvedProvider{}, fmt.Errorf("%w: %s", ErrUnknownProvider, id)
	}
	pkg, err := NormalizePackage(p.Package)
	if err != nil {
		return ResolvedProvider{}, fmt.Errorf("provider %s: %w", id, err)
	}
	out := ResolvedProvider{ID: id, Name: orDefault(p.Name, id), Package: pkg, IdleTimeout: DefaultIdleTimeout}
	if s := p.Settings; s != nil {
		out.BaseURL, out.Endpoint, out.APIKeyRef = s.BaseURL, s.Endpoint, s.APIKey
		if err := validateModelPolicies(id, "", pkg, s.PromptCache, s.ServiceTier); err != nil {
			return ResolvedProvider{}, err
		}
		out.PromptCache, out.ServiceTier = s.PromptCache, s.ServiceTier
		out.Headers = cloneSettings(*s).Headers
		if s.TimeoutSeconds > 0 {
			out.RequestTimeout = time.Duration(s.TimeoutSeconds) * time.Second
		}
		if s.IdleTimeoutSeconds > 0 {
			out.IdleTimeout = time.Duration(s.IdleTimeoutSeconds) * time.Second
		}
	}
	if out.PromptCache == "" && pkg == PackageAnthropicMessages {
		out.PromptCache = "5m"
	}
	return out, nil
}

// A standalone workspace override may inherit the package. Check explicit packages on
// parse/save and check every provider after trust and merge, including unused defaults.
func validatePromptCaches(providers map[string]Provider, merged bool) error {
	for _, pid := range sortedKeys(providers) {
		p := providers[pid]
		if !merged && p.Package == "" {
			continue
		}
		pkg, err := NormalizePackage(p.Package)
		if err != nil {
			return fmt.Errorf("provider %s: %w", pid, err)
		}
		if s := p.Settings; s != nil {
			if err := validateModelPolicies(pid, "", pkg, s.PromptCache, s.ServiceTier); err != nil {
				return err
			}
		}
		for _, key := range sortedKeys(p.Models) {
			m := p.Models[key]
			if err := validateModelPolicies(pid, key, pkg, m.PromptCache, m.ServiceTier); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateModelPolicies(pid, key, pkg, policy, tier string) error {
	extended := "24h"
	if pkg == PackageAnthropicMessages {
		extended = "1h"
	}
	where := func() string {
		if key == "" {
			return "settings"
		}
		return "models." + key
	}
	switch policy {
	case "", "off", "5m", extended:
	default:
		return fmt.Errorf("%w: providers.%s.%s.promptCache: %q is not accepted by package %s (accepted: off, 5m, %s)",
			ErrInvalidConfig, pid, where(), policy, pkg, extended)
	}
	if tier != "" {
		if err := ValidateServiceTier(pkg, tier); err != nil {
			return fmt.Errorf("providers.%s.%s.serviceTier: %w", pid, where(), err)
		}
	}
	return nil
}

// Resolve returns the settings of one catalog model, or ErrUnknownModel.
func (c *Config) Resolve(ref ModelRef) (ResolvedModel, error) {
	pid, key, ok := ref.Split()
	if !ok {
		return ResolvedModel{}, fmt.Errorf("%w: %q is not provider/model", ErrUnknownModel, ref)
	}
	p, ok := c.providers[pid]
	if !ok {
		return ResolvedModel{}, fmt.Errorf("%w: %s", ErrUnknownModel, ref)
	}
	m, ok := p.Models[key]
	if !ok {
		return ResolvedModel{}, fmt.Errorf("%w: %s", ErrUnknownModel, ref)
	}
	prov, err := c.Provider(pid)
	if err != nil {
		return ResolvedModel{}, err
	}
	if err := validateModelPolicies(pid, key, prov.Package, m.PromptCache, m.ServiceTier); err != nil {
		return ResolvedModel{}, err
	}

	modelID := orDefault(m.ModelID, key)
	family := lookupModelFamily(modelID)
	out := ResolvedModel{
		Ref: ref, ProviderID: pid, ProviderName: prov.Name,
		ModelKey: key, ModelName: orDefault(m.Name, key), ModelID: modelID,
		PromptCache: orDefault(m.PromptCache, prov.PromptCache),
		ServiceTier: orDefault(m.ServiceTier, prov.ServiceTier),
		Context:     DefaultContext, Output: DefaultOutput,
		ReasoningFormat: defaultReasoningFormat(prov.Package, family, m.Reasoning), ToolCalling: true,
		Package: prov.Package,
		BaseURL: prov.BaseURL, Endpoint: prov.Endpoint, APIKeyRef: prov.APIKeyRef,
		Headers: prov.Headers, RequestTimeout: prov.RequestTimeout, IdleTimeout: prov.IdleTimeout,
	}
	if family != nil {
		out.Context, out.Output, out.ContextSet = family.context, family.output, true
	}
	if m.Limit != nil && m.Limit.Context > 0 {
		out.Context, out.ContextSet = m.Limit.Context, true
	} else if family == nil {
		out.Warnings = append(out.Warnings, limitWarning(ref, "limit.context", out.Context))
	}
	if m.Reasoning != nil {
		out.Efforts = slices.Clone(m.Reasoning.Efforts)
		out.ReasoningEcho = m.Reasoning.Echo
	}
	if family != nil && out.Efforts == nil {
		out.Efforts = family.defaultEfforts(out.ReasoningFormat)
	}
	if m.Limit != nil && m.Limit.Output > 0 {
		out.Output, out.OutputSet = m.Limit.Output, true
	} else {
		// A gateway can expose only a fraction of a family's native window.
		// Scale its inferred reserve, not an explicit wire output limit.
		out.Output = min(out.Output, max(1, out.Context/2))
		if family != nil && out.Context < family.context {
			cap := max(1, out.Context/8)
			if out.Package == PackageAnthropicMessages && out.ReasoningFormat == "" {
				for _, level := range out.Efforts {
					_, need := LegacyThinkingBudget(level)
					cap = max(cap, need)
				}
			}
			out.Output = min(out.Output, cap)
		}
		if family == nil {
			out.Warnings = append(out.Warnings, limitWarning(ref, "limit.output", out.Output))
		}
	}
	if out.ReasoningEcho == "" {
		out.ReasoningEcho = ReasoningEchoNone
		if out.ReasoningFormat == ReasoningDeepSeek {
			out.ReasoningEcho = ReasoningEchoContent
		}
	}
	if m.ToolCalling != nil {
		out.ToolCalling = *m.ToolCalling
	}
	if m.Modalities != nil && len(m.Modalities.Input) > 0 {
		out.InputModalities = slices.Clone(m.Modalities.Input)
	} else if family != nil && family.image {
		out.InputModalities = []string{"text", "image"}
	} else {
		out.InputModalities = []string{"text"}
	}
	out.Cost = m.Cost.clone()
	if m.Profile != nil {
		profile := *m.Profile
		if profile.Budget != nil {
			budget := *profile.Budget
			profile.Budget = &budget
		}
		out.Profile = &profile
	}
	return out, nil
}

func cloneModelInfos(in []ModelInfo) []ModelInfo {
	out := make([]ModelInfo, len(in))
	for i, m := range in {
		m.Efforts = slices.Clone(m.Efforts)
		m.InputModalities = slices.Clone(m.InputModalities)
		out[i] = m
	}
	return out
}

func limitWarning(ref ModelRef, key string, def int) Warning {
	return Warning{
		Code: WarnDefaultLimit, Key: string(ref) + "." + key,
		Message: fmt.Sprintf("model %s sets no %s; using %d", ref, key, def),
	}
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

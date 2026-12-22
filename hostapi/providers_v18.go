package hostapi

// Host API 1.8 adds two daemon-only provider probes. Both are read-only queries: a request, the
// unsaved API key it may carry included, never reaches a receipt, an audit table or a log.
const (
	MethodProvidersTestConnection = "providers.testConnection"
	MethodProvidersDiscoverModels = "providers.discoverModels"

	// CapProvidersProbe lets a client make the daemon send one model-list request to a provider. It
	// reads no secret back, and a saved credential goes only to the address it was saved with.
	CapProvidersProbe = "providers.probe.v1"
)

var v18Catalog = []Method{
	{MethodProvidersTestConnection, KindQuery, CapProvidersProbe, "ProvidersTestConnectionRequest", "ProvidersTestConnectionView", true, "1.8"},
	{MethodProvidersDiscoverModels, KindQuery, CapProvidersProbe, "ProvidersDiscoverModelsRequest", "ProvidersDiscoverModelsView", true, "1.8"},
}

// IsV18AddedCapability reports whether Host API 1.8 introduced name. Older handshakes never list it.
func IsV18AddedCapability(name string) bool { return name == CapProvidersProbe }

// ProvidersTestConnectionRequest names what to probe: a saved provider, an unsaved draft, or a saved
// provider with the draft's non-empty fields on top. Scope selects the workspace whose merged
// configuration names the provider, which must be trusted; without it only the global configuration
// is read.
type ProvidersTestConnectionRequest struct {
	Scope      *Scope              `json:"scope,omitempty"`
	ProviderID string              `json:"providerId,omitempty"`
	Draft      *ProviderProbeDraft `json:"draft,omitempty"`
}

// ProvidersDiscoverModelsRequest names what to probe, exactly like ProvidersTestConnectionRequest.
type ProvidersDiscoverModelsRequest struct {
	Scope      *Scope              `json:"scope,omitempty"`
	ProviderID string              `json:"providerId,omitempty"`
	Draft      *ProviderProbeDraft `json:"draft,omitempty"`
}

// ProviderProbeDraft holds settings that are not saved yet. APIKey is the key itself, never an
// {env:NAME} or {secret:NAME} reference. A draft that changes the base URL of a provider with a saved
// credential must carry its own APIKey.
type ProviderProbeDraft struct {
	Package string `json:"package,omitempty"`
	BaseURL string `json:"baseUrl,omitempty"`
	APIKey  string `json:"apiKey,omitempty"`
}

// ProviderProbeReason classifies a probe that did not get a model list.
type ProviderProbeReason string

const (
	ProviderProbeCredentialMissing ProviderProbeReason = "credential_missing"
	ProviderProbeUnauthorized      ProviderProbeReason = "unauthorized"
	ProviderProbeUpstreamStatus    ProviderProbeReason = "upstream_status"
	ProviderProbeTimeout           ProviderProbeReason = "timeout"
	ProviderProbeUnreachable       ProviderProbeReason = "unreachable"
	ProviderProbeInvalidResponse   ProviderProbeReason = "invalid_response"
)

// ProviderProbeFailure is why the provider gave no model list. It carries no upstream text, because a
// provider may echo the credential in it.
type ProviderProbeFailure struct {
	Reason     ProviderProbeReason `json:"reason"`
	HTTPStatus int                 `json:"httpStatus,omitempty"`
}

// ProvidersTestConnectionView reports whether the provider answered with a model list.
type ProvidersTestConnectionView struct {
	OK         bool                  `json:"ok"`
	ModelCount int                   `json:"modelCount"`
	Failure    *ProviderProbeFailure `json:"failure,omitempty"`
}

// ProvidersDiscoverModelsView lists the provider's model ids; Truncated reports that it had more.
type ProvidersDiscoverModelsView struct {
	Models    []string              `json:"models"`
	Truncated bool                  `json:"truncated,omitempty"`
	Failure   *ProviderProbeFailure `json:"failure,omitempty"`
}

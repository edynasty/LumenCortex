package hostapi

type MCPConfigScopeGetRequest struct {
	Scope        *Scope `json:"scope,omitempty"`
	AttachmentID string `json:"attachmentId,omitempty"`
	ScopeKind    string `json:"scopeKind"`
}

type MCPConfigRecordUpsertRequest struct {
	Scope          *Scope               `json:"scope,omitempty"`
	AttachmentID   string               `json:"attachmentId,omitempty"`
	ScopeKind      string               `json:"scopeKind"`
	ExpectedDigest string               `json:"expectedDigest"`
	Record         MCPConfigRecordPatch `json:"record"`
}

type MCPConfigRecordDeleteRequest struct {
	Scope          *Scope `json:"scope,omitempty"`
	AttachmentID   string `json:"attachmentId,omitempty"`
	ScopeKind      string `json:"scopeKind"`
	ExpectedDigest string `json:"expectedDigest"`
	ServerID       string `json:"serverId"`
}

type MCPLiveStatusesRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type MCPLiveToolsRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	ServerID     string `json:"serverId,omitempty"`
}

type MCPLiveRefreshToolsRequest struct {
	Scope                      Scope  `json:"scope"`
	AttachmentID               string `json:"attachmentId"`
	ServerID                   string `json:"serverId"`
	ExpectedInstanceGeneration string `json:"expectedInstanceGeneration,omitempty"`
}

type MCPLiveStartRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	ServerID     string `json:"serverId"`
}

type MCPLiveStopRequest struct {
	Scope                      Scope  `json:"scope"`
	AttachmentID               string `json:"attachmentId"`
	ServerID                   string `json:"serverId"`
	ExpectedInstanceGeneration string `json:"expectedInstanceGeneration,omitempty"`
}

type MCPConfigSecretPatch struct {
	PreserveExisting bool   `json:"preserveExisting,omitempty"`
	Remove           bool   `json:"remove,omitempty"`
	Value            string `json:"value,omitempty"`
}

type MCPConfigMaskedValue struct {
	Masked bool `json:"masked"`
}

type MCPConfigTool struct {
	Permission string `json:"permission,omitempty"`
}

type MCPConfigSession struct {
	Argument       string `json:"argument"`
	StartTool      string `json:"startTool,omitempty"`
	SessionIDField string `json:"sessionIdField,omitempty"`
	StopTool       string `json:"stopTool,omitempty"`
	StopArgument   string `json:"stopArgument,omitempty"`
}

type MCPConfigRecordPatch struct {
	ServerID           string                          `json:"serverId"`
	Name               *string                         `json:"name,omitempty"`
	Transport          *string                         `json:"transport,omitempty"`
	Command            *string                         `json:"command,omitempty"`
	Args               *[]string                       `json:"args,omitempty"`
	URL                *string                         `json:"url,omitempty"`
	Headers            map[string]MCPConfigSecretPatch `json:"headers,omitempty"`
	Env                map[string]MCPConfigSecretPatch `json:"env,omitempty"`
	ProtocolMode       *string                         `json:"protocolMode,omitempty"`
	Disabled           *bool                           `json:"disabled,omitempty"`
	HostOnly           *bool                           `json:"hostOnly,omitempty"`
	Tools              *map[string]MCPConfigTool       `json:"tools,omitempty"`
	Include            *[]string                       `json:"include,omitempty"`
	CallTimeoutSeconds *int                            `json:"callTimeoutSeconds,omitempty"`
	IdleTimeoutSeconds *int                            `json:"idleTimeoutSeconds,omitempty"`
	MaxConcurrentCalls *int                            `json:"maxConcurrentCalls,omitempty"`
	MaxResultBytes     *int                            `json:"maxResultBytes,omitempty"`
	Session            *MCPConfigSession               `json:"session,omitempty"`
	RemoveSession      bool                            `json:"removeSession,omitempty"`
	Template           *string                         `json:"template,omitempty"`
}

type MCPConfigRecordView struct {
	ServerID       string                          `json:"serverId"`
	Name           string                          `json:"name,omitempty"`
	Transport      string                          `json:"transport"`
	CommandMasked  bool                            `json:"commandMasked"`
	ArgsMasked     bool                            `json:"argsMasked"`
	URLMasked      bool                            `json:"urlMasked"`
	Headers        map[string]MCPConfigMaskedValue `json:"headers"`
	Env            map[string]MCPConfigMaskedValue `json:"env"`
	ProtocolMode   string                          `json:"protocolMode"`
	Disabled       bool                            `json:"disabled"`
	HostOnly       bool                            `json:"hostOnly"`
	Tools          map[string]MCPConfigTool        `json:"tools"`
	Include        []string                        `json:"include"`
	Session        *MCPConfigSession               `json:"session,omitempty"`
	Scope          string                          `json:"scope"`
	EffectiveScope string                          `json:"effectiveScope"`
	Shadowed       bool                            `json:"shadowed"`
	BlockedByTrust bool                            `json:"blockedByTrust"`
}

type MCPConfigScopeView struct {
	ScopeKind        string                `json:"scopeKind"`
	ScopeDigest      string                `json:"scopeDigest"`
	ScopeRevision    string                `json:"scopeRevision"`
	ConfigGeneration string                `json:"configGeneration"`
	Records          []MCPConfigRecordView `json:"records"`
}

type MCPConfigPersisted struct {
	Digest           string `json:"digest"`
	ConfigGeneration string `json:"configGeneration"`
}

type MCPConfigReconciledWorkspace struct {
	WorkspaceID string `json:"workspaceId"`
	Degraded    bool   `json:"degraded"`
}

type MCPConfigReload struct {
	Required             bool                           `json:"required"`
	ReconciledWorkspaces []MCPConfigReconciledWorkspace `json:"reconciledWorkspaces"`
}

type MCPConfigRecordMutationResult struct {
	Persisted MCPConfigPersisted `json:"persisted"`
	Reload    MCPConfigReload    `json:"reload"`
}

type MCPLiveStatusView struct {
	ServerID           string `json:"serverId"`
	Scope              string `json:"scope"`
	Enabled            bool   `json:"enabled"`
	Running            bool   `json:"running"`
	BlockedByTrust     bool   `json:"blockedByTrust"`
	InstanceGeneration string `json:"instanceGeneration"`
	CatalogGeneration  string `json:"catalogGeneration"`
	Tools              int    `json:"tools"`
}

type MCPLiveStatusesView struct {
	Servers []MCPLiveStatusView `json:"servers"`
}

type MCPLiveToolView struct {
	ServerID           string `json:"serverId"`
	Scope              string `json:"scope"`
	Name               string `json:"name"`
	ReadOnly           bool   `json:"readOnly"`
	Available          bool   `json:"available"`
	InstanceGeneration string `json:"instanceGeneration"`
	CatalogGeneration  string `json:"catalogGeneration"`
}

type MCPLiveToolsView struct {
	Tools []MCPLiveToolView `json:"tools"`
}

type MCPLiveRefreshResult struct {
	Status MCPLiveStatusView `json:"status"`
	Tools  []MCPLiveToolView `json:"tools"`
}

type MCPLiveStopResult struct {
	ServerID           string `json:"serverId"`
	InstanceGeneration string `json:"instanceGeneration"`
	Stopped            bool   `json:"stopped"`
}

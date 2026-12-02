package hostapi

import "encoding/json"

// Host API 1.3 (HP-P2 P2-D): single-writer configuration, schema discovery (HB-RC3-02),
// workspace trust, write-only credential management, MCP config CAS, and multi-Engine plugin desired state.
const (
	MethodConfigSchema         = "config.schema"
	MethodConfigGet            = "config.get"
	MethodConfigPatch          = "config.patch"
	MethodConfigTrustSet       = "config.trust.set"
	MethodCredentialsStatus    = "credentials.status"
	MethodCredentialsSet       = "credentials.set"
	MethodCredentialsDelete    = "credentials.delete"
	MethodMCPConfigGet         = "mcp.config.get"
	MethodMCPConfigUpdate      = "mcp.config.update"
	MethodPluginsDesiredUpdate = "plugins.desired.update"

	CapCredentialsRead    = "credentials.read.v1"
	CapCredentialsWrite   = "credentials.write.v1"
	CapConfigTrustWrite   = "config.trust.write.v1"
	CapConfigMCPWrite     = "config.mcp.write.v1"
	CapConfigPluginsWrite = "config.plugins.write.v1"
)

// Configuration scopes for single-writer CAS endpoints.
const (
	ConfigScopeGlobal    = "global"
	ConfigScopeWorkspace = "workspace"
)

var v13ConfigCatalog = []Method{
	{MethodConfigSchema, KindQuery, CapConfiguration, "ConfigSchemaRequest", "ConfigSchemaView", true, "1.3"},
	{MethodConfigGet, KindQuery, CapConfiguration, "ConfigGetRequest", "ConfigView", true, "1.3"},
	{MethodConfigPatch, KindCommand, CapConfiguration, "ConfigPatchRequest", "ConfigPatchResult", false, "1.3"},
	{MethodConfigTrustSet, KindCommand, CapConfigTrustWrite, "ConfigTrustSetRequest", "ConfigTrustSetResult", false, "1.3"},
	{MethodCredentialsStatus, KindQuery, CapCredentialsRead, "CredentialsStatusRequest", "CredentialsStatusView", true, "1.3"},
	{MethodCredentialsSet, KindCommand, CapCredentialsWrite, "CredentialsSetRequest", "CredentialsMutationResult", false, "1.3"},
	{MethodCredentialsDelete, KindCommand, CapCredentialsWrite, "CredentialsDeleteRequest", "CredentialsMutationResult", false, "1.3"},
	{MethodMCPConfigGet, KindQuery, CapConfiguration, "MCPConfigGetRequest", "MCPConfigView", true, "1.3"},
	{MethodMCPConfigUpdate, KindCommand, CapConfigMCPWrite, "MCPConfigUpdateRequest", "MCPConfigView", false, "1.3"},
	{MethodPluginsDesiredUpdate, KindCommand, CapConfigPluginsWrite, "PluginsDesiredUpdateRequest", "PluginsDesiredUpdateResult", false, "1.3"},
}

// ConfigSchemaRequest reads Core's authoritative lumencortex.schema.json and digest (HB-RC3-02).
type ConfigSchemaRequest struct{}

// ConfigSchemaView returns the canonical JSON Schema bytes and SHA-256 digest.
type ConfigSchemaView struct {
	Digest string          `json:"digest"`
	Schema json.RawMessage `json:"schema"`
}

// ConfigGetRequest reads redacted effective and document-level configuration for a workspace or global scope.
type ConfigGetRequest struct {
	Scope *Scope `json:"scope,omitempty"`
}

// ConfigView reports configuration digests, monotonic generation, and redacted documents (references only, never secret values).
type ConfigView struct {
	SchemaDigest      string          `json:"schemaDigest"`
	GlobalDigest      string          `json:"globalDigest"`
	WorkspaceDigest   string          `json:"workspaceDigest,omitempty"`
	ConfigGeneration  uint64          `json:"configGeneration"`
	Trusted           bool            `json:"trusted"`
	GlobalDocument    json.RawMessage `json:"globalDocument"`
	WorkspaceDocument json.RawMessage `json:"workspaceDocument,omitempty"`
	Effective         json.RawMessage `json:"effective"`
}

// ConfigPatchRequest writes a validated lumencortex.json document under optimistic CAS digest check.
// ScopeKind must be "global" or "workspace". Workspace scope rejects global-only keys such as trustedWorkspaces.
type ConfigPatchRequest struct {
	Scope          *Scope          `json:"scope,omitempty"`
	ScopeKind      string          `json:"scopeKind"`
	ExpectedDigest string          `json:"expectedDigest"`
	Document       json.RawMessage `json:"document"`
}

// ConfigPatchResult reports the committed digest and updated generation.
type ConfigPatchResult struct {
	ScopeKind        string `json:"scopeKind"`
	Digest           string `json:"digest"`
	ConfigGeneration uint64 `json:"configGeneration"`
}

// ConfigTrustSetRequest sets or removes workspace trust in global lumencortex.json under CAS.
type ConfigTrustSetRequest struct {
	Scope                Scope  `json:"scope"`
	Trusted              bool   `json:"trusted"`
	ExpectedGlobalDigest string `json:"expectedGlobalDigest"`
}

// ConfigTrustSetResult reports the committed trust state and global digest.
type ConfigTrustSetResult struct {
	WorkspaceID      string `json:"workspaceId"`
	Trusted          bool   `json:"trusted"`
	GlobalDigest     string `json:"globalDigest"`
	ConfigGeneration uint64 `json:"configGeneration"`
}

// CredentialsStatusRequest reads stored secret names and provider credential availability (never values).
type CredentialsStatusRequest struct {
	Scope *Scope `json:"scope,omitempty"`
}

// CredentialRefStatus reports whether one secret name is stored.
type CredentialRefStatus struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
}

// CredentialsStatusView lists stored credential names without revealing secret values.
type CredentialsStatusView struct {
	StoreAvailable bool                  `json:"storeAvailable"`
	Credentials    []CredentialRefStatus `json:"credentials"`
}

// CredentialsSetRequest writes one named secret into Core's private credential store.
// Value is write-only and must never be logged, returned, emitted, or stored in SQLite receipts.
type CredentialsSetRequest struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// CredentialsDeleteRequest deletes one named secret from Core's private credential store.
type CredentialsDeleteRequest struct {
	Name string `json:"name"`
}

// CredentialsMutationResult confirms a write-only credential update.
type CredentialsMutationResult struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
}

// MCPConfigGetRequest reads one scope's MCP server definitions and CAS digest.
type MCPConfigGetRequest struct {
	Scope     *Scope `json:"scope,omitempty"`
	ScopeKind string `json:"scopeKind"`
}

// MCPConfigUpdateRequest replaces one scope's MCP server definitions under optimistic CAS.
type MCPConfigUpdateRequest struct {
	Scope          *Scope          `json:"scope,omitempty"`
	ScopeKind      string          `json:"scopeKind"`
	ExpectedDigest string          `json:"expectedDigest"`
	Servers        json.RawMessage `json:"servers"`
}

// MCPConfigView returns the scope's MCP servers JSON and current CAS digest.
type MCPConfigView struct {
	ScopeKind        string          `json:"scopeKind"`
	Digest           string          `json:"digest"`
	ConfigGeneration uint64          `json:"configGeneration"`
	Servers          json.RawMessage `json:"servers"`
}

// PluginsDesiredUpdateRequest toggles one plugin's desired enabled state under CAS and reconciles open Engines.
type PluginsDesiredUpdateRequest struct {
	PluginID       string `json:"pluginId"`
	Enabled        bool   `json:"enabled"`
	ExpectedDigest string `json:"expectedDigest"`
}

// PluginWorkspaceReconcileView reports one open workspace Engine's observed plugin state after reconciliation.
type PluginWorkspaceReconcileView struct {
	WorkspaceID        string `json:"workspaceId"`
	ObservedGeneration uint64 `json:"observedGeneration"`
	Degraded           bool   `json:"degraded,omitempty"`
	FailureCount       int    `json:"failureCount,omitempty"`
}

// PluginsDesiredUpdateResult reports the single persisted desired state plus per-Engine observed reconciliation.
type PluginsDesiredUpdateResult struct {
	PluginID          string                         `json:"pluginId"`
	Enabled           bool                           `json:"enabled"`
	DesiredGeneration uint64                         `json:"desiredGeneration"`
	Digest            string                         `json:"digest"`
	Workspaces        []PluginWorkspaceReconcileView `json:"workspaces"`
}

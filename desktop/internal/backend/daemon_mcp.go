package backend

import (
	"context"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

const mcpRedacted = "[redacted]"

// DaemonMCPScopeView adds the Desktop attachment of this read to Core's redacted snapshot.
// A missing file has an empty digest, so an empty digest is not interchangeable with a missing read.
type DaemonMCPScopeView struct {
	hostapi.MCPConfigScopeView
	AttachmentID string `json:"attachmentId"`
}

// DaemonMCPChange carries the scope snapshot used for one explicit edit. A nil Record deletes ServerID.
type DaemonMCPChange struct {
	Scope          string                        `json:"scope"`
	AttachmentID   string                        `json:"attachmentId"`
	ExpectedDigest string                        `json:"expectedDigest"`
	ServerID       string                        `json:"serverId"`
	Record         *hostapi.MCPConfigRecordPatch `json:"record,omitempty"`
}

func daemonMCPKind(scope string) string {
	if scope == "project" {
		return hostapi.ConfigScopeWorkspace
	}
	return scope
}

func legacyMCPScope(scope string) string {
	if scope == hostapi.ConfigScopeWorkspace {
		return "project"
	}
	return scope
}

// A global config read or edit needs no project. The control client uses the
// same daemon transport and command namespace as a workspace adapter, without
// attaching a dummy project. Live operations still require daemonHost.
func (r *Runtime) mcpConfigHost(ctx context.Context, scope string) (*hostAdapter, daemonAttachment, error) {
	if scope != hostapi.ConfigScopeGlobal {
		return r.daemonHost()
	}
	c, endpoint, err := r.daemon.client(ctx)
	if err != nil {
		return nil, daemonAttachment{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.host != nil && r.attachment.ServerInstanceID == endpoint.ServerInstanceID {
		return r.host, r.attachment, nil
	}
	if r.welcomeMCP == nil || r.welcomeMCP.client != c {
		r.welcomeMCP = &hostAdapter{client: c}
	}
	return r.welcomeMCP, daemonAttachment{}, nil
}

// MCPConfigScopeView reads one MCP configuration scope through the daemon.
func (r *Runtime) MCPConfigScopeView(ctx context.Context, scope string) (*DaemonMCPScopeView, error) {
	h, att, err := r.mcpConfigHost(ctx, scope)
	if err != nil {
		return nil, err
	}
	kind := daemonMCPKind(scope)
	var scopeRef *hostapi.Scope
	attachmentID := ""
	if kind != hostapi.ConfigScopeGlobal {
		ws := h.client.Workspace()
		scopeRef = &ws
		attachmentID = att.AttachmentID
	}
	view, err := h.client.MCPConfigScopeGet(ctx, hostapi.MCPConfigScopeGetRequest{
		Scope: scopeRef, ScopeKind: kind, AttachmentID: attachmentID,
	})
	if err != nil {
		return nil, err
	}
	if kind == hostapi.ConfigScopeWorkspace || kind == hostapi.ConfigScopeGlobal {
		h.mcpConfigReads.Store(kind, view.ScopeDigest)
	}
	return &DaemonMCPScopeView{MCPConfigScopeView: view, AttachmentID: att.AttachmentID}, nil
}

func (r *Runtime) ApplyMCPConfigChange(ctx context.Context, change DaemonMCPChange) (hostapi.MCPConfigRecordMutationResult, error) {
	h, att, err := r.mcpConfigHost(ctx, change.Scope)
	if err != nil {
		return hostapi.MCPConfigRecordMutationResult{}, err
	}
	if change.AttachmentID != att.AttachmentID {
		return hostapi.MCPConfigRecordMutationResult{}, hostapi.NewError(hostapi.CodeStaleEpoch, "Read MCP configuration again after switching workspaces")
	}
	return h.applyMCPConfigChange(ctx, change)
}

func (h *hostAdapter) applyMCPConfigChange(ctx context.Context, change DaemonMCPChange) (hostapi.MCPConfigRecordMutationResult, error) {
	kind := daemonMCPKind(change.Scope)
	var ws *hostapi.Scope
	attachmentID := ""
	if kind != hostapi.ConfigScopeGlobal {
		scope := h.client.Workspace()
		ws, attachmentID = &scope, change.AttachmentID
	}
	if change.Record == nil {
		out, _, err := h.client.MCPConfigRecordDelete(ctx, h.command("mcp-config-delete"), hostapi.MCPConfigRecordDeleteRequest{
			Scope: ws, AttachmentID: attachmentID, ScopeKind: kind, ExpectedDigest: change.ExpectedDigest, ServerID: change.ServerID,
		})
		return out, err
	}
	if mcpPatchHasRedaction(change.Record) {
		return hostapi.MCPConfigRecordMutationResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "A masked MCP value must be kept or replaced, not saved as shown")
	}
	out, _, err := h.client.MCPConfigRecordUpsert(ctx, h.command("mcp-config-upsert"), hostapi.MCPConfigRecordUpsertRequest{
		Scope: ws, AttachmentID: attachmentID, ScopeKind: kind, ExpectedDigest: change.ExpectedDigest, Record: *change.Record,
	})
	return out, err
}

func mcpPatchHasRedaction(p *hostapi.MCPConfigRecordPatch) bool {
	masked := func(s *string) bool { return s != nil && strings.TrimSpace(*s) == mcpRedacted }
	if masked(p.Command) || masked(p.URL) || (p.Args != nil && slices.Contains(*p.Args, mcpRedacted)) {
		return true
	}
	for _, fields := range []map[string]hostapi.MCPConfigSecretPatch{p.Env, p.Headers} {
		for _, op := range fields {
			if strings.TrimSpace(op.Value) == mcpRedacted {
				return true
			}
		}
	}
	return false
}

func (r *Runtime) daemonMCPLegacyChange(ctx context.Context, scope, id string, cfg *MCPConfig) error {
	h, att, err := r.mcpConfigHost(ctx, scope)
	if err != nil {
		return err
	}
	digest, ok := h.mcpConfigReads.Load(daemonMCPKind(scope))
	if !ok {
		return hostapi.NewError(hostapi.CodePreconditionFailed, "Read the writable MCP configuration scope before changing it")
	}
	change := DaemonMCPChange{Scope: scope, AttachmentID: att.AttachmentID, ExpectedDigest: digest.(string), ServerID: id}
	if cfg != nil {
		patch := legacyMCPConfigPatch(*cfg)
		change.Record = &patch
	}
	_, err = h.applyMCPConfigChange(ctx, change)
	return err
}

// The unchanged legacy wire type has no masked flags. Only this compatibility boundary uses a
// display marker; a round trip maps it to omission (endpoints) or Core's preserve operation.
func legacyMCPConfig(v hostapi.MCPConfigRecordView) MCPConfig {
	cfg := MCPConfig{ID: v.ServerID, Name: v.Name, Disabled: v.Disabled, HostOnly: v.HostOnly,
		Include: v.Include, Scope: legacyMCPScope(v.Scope), BlockedByTrust: v.BlockedByTrust}
	cfg.Transport = asMCPString(cfg.Transport, v.Transport)
	cfg.ProtocolMode = asMCPString(cfg.ProtocolMode, v.ProtocolMode)
	if v.CommandMasked {
		cfg.Command = mcpRedacted
	}
	if v.ArgsMasked {
		cfg.Args = []string{mcpRedacted}
	}
	if v.URLMasked {
		cfg.URL = mcpRedacted
	}
	cfg.Env, cfg.Headers = legacyMCPMaskedFields(v.Env), legacyMCPMaskedFields(v.Headers)
	setLegacyMCPTools(&cfg.Tools, v.Tools)
	setLegacyMCPSession(&cfg.Session, v.Session)
	return cfg
}

func asMCPString[T ~string](_ T, value string) T { return T(value) }

func legacyMCPMaskedFields(values map[string]hostapi.MCPConfigMaskedValue) map[string]string {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = ""
		if value.Masked {
			out[key] = mcpRedacted
		}
	}
	return out
}

// The legacy aliases contain named Core internal types. Infer those types from their fields.
func setLegacyMCPTools[T ~struct {
	Permission string `json:"permission,omitempty"`
}](dst *map[string]T, tools map[string]hostapi.MCPConfigTool) {
	if len(tools) == 0 {
		return
	}
	*dst = make(map[string]T, len(tools))
	for k, v := range tools {
		(*dst)[k] = T(v)
	}
}

func setLegacyMCPSession[T ~struct {
	Argument       string `json:"argument"`
	StartTool      string `json:"startTool,omitempty"`
	SessionIDField string `json:"sessionIdField,omitempty"`
	StopTool       string `json:"stopTool,omitempty"`
	StopArgument   string `json:"stopArgument,omitempty"`
}](dst **T, session *hostapi.MCPConfigSession) {
	if session != nil {
		v := T(*session)
		*dst = &v
	}
}

func legacyMCPConfigPatch(cfg MCPConfig) hostapi.MCPConfigRecordPatch {
	patch := hostapi.MCPConfigRecordPatch{
		ServerID: cfg.ID, Name: &cfg.Name, Disabled: &cfg.Disabled, HostOnly: &cfg.HostOnly,
		Env: legacyMCPSecretPatches(cfg.Env), Headers: legacyMCPSecretPatches(cfg.Headers),
		Session: (*hostapi.MCPConfigSession)(cfg.Session),
	}
	if cfg.Command != "" && cfg.Command != mcpRedacted {
		patch.Command = &cfg.Command
	}
	if cfg.URL != "" && cfg.URL != mcpRedacted {
		patch.URL = &cfg.URL
	}
	if cfg.Args != nil && !slices.Equal(cfg.Args, []string{mcpRedacted}) {
		patch.Args = &cfg.Args
	}
	if cfg.Transport != "" {
		v := string(cfg.Transport)
		patch.Transport = &v
	}
	if cfg.ProtocolMode != "" {
		v := string(cfg.ProtocolMode)
		patch.ProtocolMode = &v
	}
	if cfg.Tools != nil {
		tools := make(map[string]hostapi.MCPConfigTool, len(cfg.Tools))
		for k, v := range cfg.Tools {
			tools[k] = hostapi.MCPConfigTool(v)
		}
		patch.Tools = &tools
	}
	if cfg.Include != nil {
		patch.Include = &cfg.Include
	}
	if cfg.CallTimeoutSeconds != 0 {
		patch.CallTimeoutSeconds = &cfg.CallTimeoutSeconds
	}
	if cfg.IdleTimeoutSeconds != 0 {
		patch.IdleTimeoutSeconds = &cfg.IdleTimeoutSeconds
	}
	if cfg.MaxConcurrentCalls != 0 {
		patch.MaxConcurrentCalls = &cfg.MaxConcurrentCalls
	}
	if cfg.MaxResultBytes != 0 {
		patch.MaxResultBytes = &cfg.MaxResultBytes
	}
	if cfg.Template != "" {
		patch.Template = &cfg.Template
	}
	return patch
}

func legacyMCPSecretPatches(values map[string]string) map[string]hostapi.MCPConfigSecretPatch {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]hostapi.MCPConfigSecretPatch, len(values))
	for key, value := range values {
		if value == "" || value == mcpRedacted {
			out[key] = hostapi.MCPConfigSecretPatch{PreserveExisting: true}
		} else {
			out[key] = hostapi.MCPConfigSecretPatch{Value: value}
		}
	}
	return out
}

func mcpLiveScope(ws hostapi.Scope, sessionID string) hostapi.Scope {
	ws.SessionID = sessionID
	return ws
}

func legacyMCPLiveStatus(v hostapi.MCPLiveStatusView) MCPStatus {
	return MCPStatus{ID: v.ServerID, Scope: legacyMCPScope(v.Scope), Running: v.Running,
		BlockedByTrust: v.BlockedByTrust, Tools: v.Tools}
}

func (r *Runtime) daemonMCPStart(ctx context.Context, sessionID, serverID string) (MCPStatus, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return MCPStatus{}, err
	}
	v, _, err := h.client.MCPLiveStart(ctx, h.command("mcp-start"), hostapi.MCPLiveStartRequest{
		Scope: mcpLiveScope(h.client.Workspace(), sessionID), AttachmentID: att.AttachmentID, ServerID: serverID,
	})
	return legacyMCPLiveStatus(v), err
}

func (r *Runtime) daemonMCPStop(ctx context.Context, sessionID, serverID string) error {
	h, att, err := r.daemonHost()
	if err != nil {
		return err
	}
	_, _, err = h.client.MCPLiveStop(ctx, h.command("mcp-stop"), hostapi.MCPLiveStopRequest{
		Scope: mcpLiveScope(h.client.Workspace(), sessionID), AttachmentID: att.AttachmentID, ServerID: serverID,
	})
	return err
}

func (r *Runtime) daemonMCPStatuses(ctx context.Context, sessionID string) ([]MCPStatus, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.MCPLiveStatuses(ctx, hostapi.MCPLiveStatusesRequest{
		Scope: mcpLiveScope(h.client.Workspace(), sessionID), AttachmentID: att.AttachmentID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]MCPStatus, 0, len(view.Servers))
	for _, status := range view.Servers {
		out = append(out, legacyMCPLiveStatus(status))
	}
	return out, nil
}

func (r *Runtime) daemonMCPTools(ctx context.Context, sessionID string) ([]MCPAgentTool, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.MCPLiveTools(ctx, hostapi.MCPLiveToolsRequest{
		Scope: mcpLiveScope(h.client.Workspace(), sessionID), AttachmentID: att.AttachmentID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]MCPAgentTool, 0, len(view.Tools))
	for _, tool := range view.Tools {
		permission, source := "", "cache"
		if tool.ReadOnly {
			permission = "read"
		}
		if tool.Available {
			source = "live"
		}
		out = append(out, MCPAgentTool{ServerID: tool.ServerID, ToolName: tool.Name,
			Name:     "mcp__" + mcpModelToolPart(tool.ServerID, 16) + "__" + mcpModelToolPart(tool.Name, 40),
			ReadOnly: tool.ReadOnly, Permission: permission, ToolSource: source, Scope: legacyMCPScope(tool.Scope)})
	}
	return out, nil
}

// The compatibility tool list needs the Core model-facing ID for the permission pane, but the
// 1.6 tool view exposes only the two raw names. They are ASCII identifiers on this read surface.
func mcpModelToolPart(name string, limit int) string {
	return strings.ReplaceAll(name[:min(len(name), limit)], ".", "_")
}

func (r *Runtime) daemonMCPRefreshTools(ctx context.Context, sessionID, serverID string) error {
	h, att, err := r.daemonHost()
	if err != nil {
		return err
	}
	_, _, err = h.client.MCPLiveRefreshTools(ctx, h.command("mcp-refresh-tools"), hostapi.MCPLiveRefreshToolsRequest{
		Scope: mcpLiveScope(h.client.Workspace(), sessionID), AttachmentID: att.AttachmentID, ServerID: serverID,
	})
	return err
}

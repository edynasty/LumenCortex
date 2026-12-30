package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// WP8SubagentsTreeDetail queries subagents.tree.detail without creating a command or receipt.
func (c *Client) WP8SubagentsTreeDetail(ctx context.Context, req hostapi.WP8SubagentsTreeDetailRequest) (hostapi.WP8SubagentsTreeDetailResponse, error) {
	caps := []string{hostapi.CapWP8SubagentsTreeDetail}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8SubagentsTreeDetail, req.Scope, "")...)
	return callV15[hostapi.WP8SubagentsTreeDetailResponse](ctx, c, hostapi.MethodWP8SubagentsTreeDetail, req, caps...)
}

// WP8PluginsCatalogInspect queries plugins.catalog.inspect without creating a command or receipt.
func (c *Client) WP8PluginsCatalogInspect(ctx context.Context, req hostapi.WP8PluginsCatalogInspectRequest) (hostapi.WP8PluginsCatalogInspectResponse, error) {
	caps := []string{hostapi.CapWP8PluginsCatalogInspect}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8PluginsCatalogInspect, req.Scope, "")...)
	return callV15[hostapi.WP8PluginsCatalogInspectResponse](ctx, c, hostapi.MethodWP8PluginsCatalogInspect, req, caps...)
}

// WP8ReadScoped queries files.readScoped without creating a command or receipt.
func (c *Client) WP8ReadScoped(ctx context.Context, req hostapi.WP8ReadScopedRequest) (hostapi.WP8ReadScopedResponse, error) {
	caps := []string{hostapi.CapWP8ReadScoped}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8ReadScoped, req.Scope, "")...)
	return callV15[hostapi.WP8ReadScopedResponse](ctx, c, hostapi.MethodWP8ReadScoped, req, caps...)
}

// WP8ChecksSessionDetail queries checks.sessionDetail without creating a command or receipt.
func (c *Client) WP8ChecksSessionDetail(ctx context.Context, req hostapi.WP8ChecksSessionDetailRequest) (hostapi.WP8ChecksSessionDetailResponse, error) {
	caps := []string{hostapi.CapWP8ChecksSessionDetail}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8ChecksSessionDetail, req.Scope, "")...)
	return callV15[hostapi.WP8ChecksSessionDetailResponse](ctx, c, hostapi.MethodWP8ChecksSessionDetail, req, caps...)
}

// WP8TaskContextView queries task.contextView without creating a command or receipt.
func (c *Client) WP8TaskContextView(ctx context.Context, req hostapi.WP8TaskContextViewRequest) (hostapi.WP8TaskContextViewResponse, error) {
	caps := []string{hostapi.CapWP8TaskContextView}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8TaskContextView, req.Scope, "")...)
	return callV15[hostapi.WP8TaskContextViewResponse](ctx, c, hostapi.MethodWP8TaskContextView, req, caps...)
}

// WP8EventsHistorySearch queries events.history.search without creating a command or receipt.
func (c *Client) WP8EventsHistorySearch(ctx context.Context, req hostapi.WP8EventsHistorySearchRequest) (hostapi.WP8EventsHistorySearchResponse, error) {
	caps := []string{hostapi.CapWP8EventsHistorySearch}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8EventsHistorySearch, req.Scope, "")...)
	return callV15[hostapi.WP8EventsHistorySearchResponse](ctx, c, hostapi.MethodWP8EventsHistorySearch, req, caps...)
}

// WP8WorkspaceStorageHealth queries workspace.storageHealth without creating a command or receipt.
func (c *Client) WP8WorkspaceStorageHealth(ctx context.Context, req hostapi.WP8WorkspaceStorageHealthRequest) (hostapi.WP8WorkspaceStorageHealthResponse, error) {
	caps := []string{hostapi.CapWP8WorkspaceStorageHealth}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8WorkspaceStorageHealth, req.Scope, "")...)
	return callV15[hostapi.WP8WorkspaceStorageHealthResponse](ctx, c, hostapi.MethodWP8WorkspaceStorageHealth, req, caps...)
}

// WP8HubView queries hub.view without creating a command or receipt.
func (c *Client) WP8HubView(ctx context.Context, req hostapi.WP8HubViewRequest) (hostapi.WP8HubViewResponse, error) {
	caps := []string{hostapi.CapWP8HubView}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8HubView, req.Scope, "")...)
	return callV15[hostapi.WP8HubViewResponse](ctx, c, hostapi.MethodWP8HubView, req, caps...)
}

// WP8HubMessages queries hub.messages without creating a command or receipt.
func (c *Client) WP8HubMessages(ctx context.Context, req hostapi.WP8HubMessagesRequest) (hostapi.WP8HubMessagesResponse, error) {
	caps := []string{hostapi.CapWP8HubMessages}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8HubMessages, req.Scope, "")...)
	return callV15[hostapi.WP8HubMessagesResponse](ctx, c, hostapi.MethodWP8HubMessages, req, caps...)
}

// WP8FilesInventory queries files.inventory without creating a command or receipt.
func (c *Client) WP8FilesInventory(ctx context.Context, req hostapi.WP8FilesInventoryRequest) (hostapi.WP8FilesInventoryResponse, error) {
	caps := []string{hostapi.CapWP8FilesInventory}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8FilesInventory, req.Scope, req.Operation)...)
	return callV15[hostapi.WP8FilesInventoryResponse](ctx, c, hostapi.MethodWP8FilesInventory, req, caps...)
}

// WP8FilesRevision queries files.revision without creating a command or receipt.
func (c *Client) WP8FilesRevision(ctx context.Context, req hostapi.WP8FilesRevisionRequest) (hostapi.WP8FilesRevisionResponse, error) {
	caps := []string{hostapi.CapWP8FilesRevision}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8FilesRevision, req.Scope, "")...)
	return callV15[hostapi.WP8FilesRevisionResponse](ctx, c, hostapi.MethodWP8FilesRevision, req, caps...)
}

// WP8FilesEditDiff queries files.editDiff without creating a command or receipt.
func (c *Client) WP8FilesEditDiff(ctx context.Context, req hostapi.WP8FilesEditDiffRequest) (hostapi.WP8FilesEditDiffResponse, error) {
	caps := []string{hostapi.CapWP8FilesEditDiff}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8FilesEditDiff, req.Scope, "")...)
	return callV15[hostapi.WP8FilesEditDiffResponse](ctx, c, hostapi.MethodWP8FilesEditDiff, req, caps...)
}

func callGitRead[T any](ctx context.Context, c *Client, method string, scope hostapi.Scope, req any) (T, error) {
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	m, known := hostapi.LookupMethod(method)
	if err != nil || major != hostapi.APIMajor || !known || !hostapi.MethodAvailableAt(m, minor) {
		var zero T
		return zero, hostapi.NewError(hostapi.CodeNotSupported, "Git history requires Host API 1.14")
	}
	caps := append([]string{m.Capability}, hostapi.WP8BaseCapabilities(method, scope, "")...)
	return callV15[T](ctx, c, method, req, caps...)
}

func (c *Client) GitHistory(ctx context.Context, req hostapi.GitHistoryRequest) (hostapi.GitHistory, error) {
	return callGitRead[hostapi.GitHistory](ctx, c, hostapi.MethodGitHistory, req.Scope, req)
}

func (c *Client) GitCommitDetail(ctx context.Context, req hostapi.GitCommitDetailRequest) (hostapi.GitCommitDetail, error) {
	return callGitRead[hostapi.GitCommitDetail](ctx, c, hostapi.MethodGitCommitDetail, req.Scope, req)
}

// WP8GitStatus queries git.status without creating a command or receipt.
func (c *Client) WP8GitStatus(ctx context.Context, req hostapi.WP8GitStatusRequest) (hostapi.WP8GitStatusResponse, error) {
	caps := []string{hostapi.CapWP8GitStatus}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8GitStatus, req.Scope, "")...)
	return callV15[hostapi.WP8GitStatusResponse](ctx, c, hostapi.MethodWP8GitStatus, req, caps...)
}

// WP8GitPatch queries git.patch without creating a command or receipt.
func (c *Client) WP8GitPatch(ctx context.Context, req hostapi.WP8GitPatchRequest) (hostapi.WP8GitPatchResponse, error) {
	caps := []string{hostapi.CapWP8GitPatch}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8GitPatch, req.Scope, "")...)
	return callV15[hostapi.WP8GitPatchResponse](ctx, c, hostapi.MethodWP8GitPatch, req, caps...)
}

// WP8WorktreesInspect queries worktrees.inspect without creating a command or receipt.
func (c *Client) WP8WorktreesInspect(ctx context.Context, req hostapi.WP8WorktreesInspectRequest) (hostapi.WP8WorktreesInspectResponse, error) {
	caps := []string{hostapi.CapWP8WorktreesInspect}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8WorktreesInspect, req.Scope, "")...)
	return callV15[hostapi.WP8WorktreesInspectResponse](ctx, c, hostapi.MethodWP8WorktreesInspect, req, caps...)
}

// WP8SkillsList queries skills.list without creating a command or receipt.
func (c *Client) WP8SkillsList(ctx context.Context, req hostapi.WP8SkillsListRequest) (hostapi.WP8SkillsListResponse, error) {
	caps := []string{hostapi.CapWP8SkillsList}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8SkillsList, req.Scope, "")...)
	return callV15[hostapi.WP8SkillsListResponse](ctx, c, hostapi.MethodWP8SkillsList, req, caps...)
}

// WP8SkillsContent queries skills.content without creating a command or receipt.
func (c *Client) WP8SkillsContent(ctx context.Context, req hostapi.WP8SkillsContentRequest) (hostapi.WP8SkillsContentResponse, error) {
	caps := []string{hostapi.CapWP8SkillsContent}
	caps = append(caps, hostapi.WP8BaseCapabilities(hostapi.MethodWP8SkillsContent, req.Scope, "")...)
	return callV15[hostapi.WP8SkillsContentResponse](ctx, c, hostapi.MethodWP8SkillsContent, req, caps...)
}

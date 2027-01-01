package hostclient

import (
	"context"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireV17(method string, scope hostapi.Scope, verb string) error {
	if c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires a local daemon")
	}
	if _, err := negotiatedDaemonMethod(c.handshake.HostAPI, method); err != nil {
		return err
	}
	if method == hostapi.MethodHubRespawnDriftedTask && scope.SessionID == "" {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "parent session required")
	}
	if (method == hostapi.MethodWorktreesDispatchHolds || method == hostapi.MethodWorktreesResolveDispatchHold || method == hostapi.MethodWorktreesVerifyAndApply || method == hostapi.MethodWorktreesResolveApply) && scope.SessionID != "" {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "checkout application requires workspace scope")
	}
	for _, cap := range hostapi.V17RequiredCapabilities(method, scope.SessionID != "", verb) {
		if err := c.require(cap); err != nil {
			return err
		}
	}
	return nil
}
func queryV17[T any](ctx context.Context, c *Client, method string, req any, scope hostapi.Scope) (T, error) {
	var zero T
	if err := c.requireV17(method, scope, ""); err != nil {
		return zero, err
	}
	if _, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok {
		return zero, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	return callAs[T](ctx, c, method, req)
}
func commandV17[T any](ctx context.Context, c *Client, method string, ref hostapi.IPCCommandMeta, req any, scope hostapi.Scope, verb string) (T, *hostapi.CommandReceipt, error) {
	if err := c.requireV17(method, scope, verb); err != nil {
		var zero T
		return zero, nil, err
	}
	return durableP4Command[T](ctx, c, method, ref, req)
}

func (c *Client) GitStage(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.GitStageRequest) (hostapi.GitActionView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.GitActionView](ctx, c, hostapi.MethodGitStage, ref, req, req.Scope, "")
}

func (c *Client) GitUnstage(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.GitUnstageRequest) (hostapi.GitActionView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.GitActionView](ctx, c, hostapi.MethodGitUnstage, ref, req, req.Scope, "")
}

func (c *Client) GitRevert(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.GitRevertRequest) (hostapi.GitActionView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.GitActionView](ctx, c, hostapi.MethodGitRevert, ref, req, req.Scope, "")
}

func (c *Client) GitCommit(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.GitCommitRequest) (hostapi.GitActionView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.GitActionView](ctx, c, hostapi.MethodGitCommit, ref, req, req.Scope, "")
}

func (c *Client) GitPush(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.GitPushRequest) (hostapi.GitActionView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.GitActionView](ctx, c, hostapi.MethodGitPush, ref, req, req.Scope, "")
}

func (c *Client) WorktreesPreflight(ctx context.Context, req hostapi.WorktreesPreflightRequest) (hostapi.WorktreesPreflightView, error) {
	return queryV17[hostapi.WorktreesPreflightView](ctx, c, hostapi.MethodWorktreesPreflight, req, req.Scope)
}

func (c *Client) SessionCreateWithContext(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.SessionCreateWithContextRequest) (hostapi.SessionView, *hostapi.CommandReceipt, error) {
	if req.Harness != "" {
		if err := c.requireHarnessVersion(req.Harness); err != nil {
			return hostapi.SessionView{}, nil, err
		}
		if req.Harness != "lcx" {
			if err := c.require(hostapi.CapExternalHarness); err != nil {
				return hostapi.SessionView{}, nil, err
			}
		}
	}
	return commandV17[hostapi.SessionView](ctx, c, hostapi.MethodSessionCreateWithContext, ref, req, req.Scope, "")
}

func (c *Client) WorktreesAttach(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.WorktreesAttachRequest) (hostapi.WP8WorktreeRuntime, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.WP8WorktreeRuntime](ctx, c, hostapi.MethodWorktreesAttach, ref, req, req.Scope, "")
}

func (c *Client) WorktreesApply(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.WorktreesApplyRequest) (hostapi.WorktreesApplyView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.WorktreesApplyView](ctx, c, hostapi.MethodWorktreesApply, ref, req, req.Scope, "")
}

func (c *Client) WorktreesRemove(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.WorktreesRemoveRequest) (hostapi.WorktreesRemoveView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.WorktreesRemoveView](ctx, c, hostapi.MethodWorktreesRemove, ref, req, req.Scope, "")
}

func (c *Client) FilesLocalTarget(ctx context.Context, req hostapi.FilesLocalTargetRequest) (hostapi.FilesLocalTargetView, error) {
	return queryV17[hostapi.FilesLocalTargetView](ctx, c, hostapi.MethodFilesLocalTarget, req, req.Scope)
}

func (c *Client) TaskStateEdit(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TaskStateEditRequest) (hostapi.TaskStateEditView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.TaskStateEditView](ctx, c, hostapi.MethodTaskStateEdit, ref, req, req.Scope, "")
}

func (c *Client) TaskThreadNotes(ctx context.Context, req hostapi.TaskThreadNotesRequest) (hostapi.TaskThreadNotesView, error) {
	return queryV17[hostapi.TaskThreadNotesView](ctx, c, hostapi.MethodTaskThreadNotes, req, req.Scope)
}

func (c *Client) TaskThreadResolve(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TaskThreadResolveRequest) (hostapi.TaskStateEditView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.TaskStateEditView](ctx, c, hostapi.MethodTaskThreadResolve, ref, req, req.Scope, "")
}

func (c *Client) TaskContextReset(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TaskContextResetRequest) (hostapi.TaskStateEditView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.TaskStateEditView](ctx, c, hostapi.MethodTaskContextReset, ref, req, req.Scope, "")
}

func (c *Client) ChecksResultsList(ctx context.Context, req hostapi.ChecksResultsListRequest) (hostapi.ChecksResultsListView, error) {
	return queryV17[hostapi.ChecksResultsListView](ctx, c, hostapi.MethodChecksResultsList, req, req.Scope)
}

func (c *Client) ChecksArtifactGet(ctx context.Context, req hostapi.ChecksArtifactGetRequest) (hostapi.ChecksArtifactGetView, error) {
	return queryV17[hostapi.ChecksArtifactGetView](ctx, c, hostapi.MethodChecksArtifactGet, req, req.Scope)
}

func (c *Client) SessionCheckpointsList(ctx context.Context, req hostapi.SessionCheckpointsListRequest) (hostapi.SessionCheckpointsListView, error) {
	return queryV17[hostapi.SessionCheckpointsListView](ctx, c, hostapi.MethodSessionCheckpointsList, req, req.Scope)
}

func (c *Client) AgentEffectivePrompt(ctx context.Context, req hostapi.AgentEffectivePromptRequest) (hostapi.AgentEffectivePromptView, error) {
	return queryV17[hostapi.AgentEffectivePromptView](ctx, c, hostapi.MethodAgentEffectivePrompt, req, req.Scope)
}

func (c *Client) HubConfigure(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.HubConfigureRequest) (hostapi.HubConfigureView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.HubConfigureView](ctx, c, hostapi.MethodHubConfigure, ref, req, req.Scope, "")
}

func (c *Client) HubControl(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.HubControlRequest) (hostapi.HubCommandOutcomeView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.HubCommandOutcomeView](ctx, c, hostapi.MethodHubControl, ref, req, req.Scope, req.Verb)
}

func (c *Client) HubMessagesSend(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.HubMessagesSendRequest) (hostapi.HubMessagesSendView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.HubMessagesSendView](ctx, c, hostapi.MethodHubMessagesSend, ref, req, req.Scope, "")
}

func (c *Client) TaskProposedStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TaskProposedStartRequest) (hostapi.ExecutionTaskView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.ExecutionTaskView](ctx, c, hostapi.MethodTaskProposedStart, ref, req, req.Scope, "")
}

func (c *Client) ExecutionRunShell(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.ExecutionRunShellRequest) (hostapi.ExecutionRunShellView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.ExecutionRunShellView](ctx, c, hostapi.MethodExecutionRunShell, ref, req, req.Scope, "")
}

func (c *Client) FilesWriteLeasesList(ctx context.Context, req hostapi.FilesWriteLeasesListRequest) (hostapi.FilesWriteLeasesListView, error) {
	return queryV17[hostapi.FilesWriteLeasesListView](ctx, c, hostapi.MethodFilesWriteLeasesList, req, req.Scope)
}

func (c *Client) SessionToolOutputs(ctx context.Context, req hostapi.SessionToolOutputsRequest) (hostapi.SessionToolOutputsView, error) {
	return queryV17[hostapi.SessionToolOutputsView](ctx, c, hostapi.MethodSessionToolOutputs, req, req.Scope)
}

func (c *Client) SkillsSave(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.SkillsSaveRequest) (hostapi.SkillMutationView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.SkillMutationView](ctx, c, hostapi.MethodSkillsSave, ref, req, req.Scope, "")
}

func (c *Client) SkillsDelete(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.SkillsDeleteRequest) (hostapi.SkillMutationView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.SkillMutationView](ctx, c, hostapi.MethodSkillsDelete, ref, req, req.Scope, "")
}

func (c *Client) SkillsSetEnabled(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.SkillsSetEnabledRequest) (hostapi.SkillMutationView, *hostapi.CommandReceipt, error) {
	return commandV17[hostapi.SkillMutationView](ctx, c, hostapi.MethodSkillsSetEnabled, ref, req, req.Scope, "")
}

package hostapi

// 1.7 adds daemon methods, not an alternate transport for the frozen 1.0 endpoints.
const (
	CapGitWrite                = "git.write.v1"
	CapGitPush                 = "git.push.v1"
	CapWorktreesManage         = "worktrees.manage.v1"
	CapFilesLocalTarget        = "files.local.target.v1"
	CapAgentsPromptRead        = "agents.prompt.read.v1"
	CapHubControl              = "hub.control.v1"
	CapExecutionShell          = "execution.shell.v1"
	CapSessionsToolOutputsRead = "sessions.tool.outputs.read.v1"
	CapSkillsWrite             = "skills.write.v1"
)

const (
	MethodGitStage                 = "git.stage"
	MethodGitUnstage               = "git.unstage"
	MethodGitRevert                = "git.revert"
	MethodGitCommit                = "git.commit"
	MethodGitPush                  = "git.push"
	MethodWorktreesPreflight       = "worktrees.preflight"
	MethodSessionCreateWithContext = "session.createWithContext"
	MethodWorktreesAttach          = "worktrees.attach"
	MethodWorktreesApply           = "worktrees.apply"
	MethodWorktreesRemove          = "worktrees.remove"
	MethodFilesLocalTarget         = "files.localTarget"
	MethodTaskStateEdit            = "task.state.edit"
	MethodTaskThreadNotes          = "task.thread.notes"
	MethodTaskThreadResolve        = "task.thread.resolve"
	MethodTaskContextReset         = "task.context.reset"
	MethodChecksResultsList        = "checks.results.list"
	MethodChecksArtifactGet        = "checks.artifact.get"
	MethodSessionCheckpointsList   = "session.checkpoints.list"
	MethodAgentEffectivePrompt     = "agent.effectivePrompt"
	MethodHubConfigure             = "hub.configure"
	MethodHubControl               = "hub.control"
	MethodHubMessagesSend          = "hub.messages.send"
	MethodTaskProposedStart        = "task.proposed.start"
	MethodExecutionRunShell        = "execution.runShell"
	MethodFilesWriteLeasesList     = "files.write.leases.list"
	MethodSessionToolOutputs       = "session.toolOutputs"
	MethodSkillsSave               = "skills.save"
	MethodSkillsDelete             = "skills.delete"
	MethodSkillsSetEnabled         = "skills.setEnabled"
)

var v17Catalog = []Method{
	{MethodGitStage, KindCommand, CapGitWrite, "GitStageRequest", "GitActionView", true, "1.7"},
	{MethodGitUnstage, KindCommand, CapGitWrite, "GitUnstageRequest", "GitActionView", true, "1.7"},
	{MethodGitRevert, KindCommand, CapGitWrite, "GitRevertRequest", "GitActionView", true, "1.7"},
	{MethodGitCommit, KindCommand, CapGitWrite, "GitCommitRequest", "GitActionView", true, "1.7"},
	{MethodGitPush, KindCommand, CapGitPush, "GitPushRequest", "GitActionView", true, "1.7"},
	{MethodWorktreesPreflight, KindQuery, CapWorktreesManage, "WorktreesPreflightRequest", "WorktreesPreflightView", true, "1.7"},
	{MethodSessionCreateWithContext, KindCommand, CapSessionsWrite, "SessionCreateWithContextRequest", "SessionView", true, "1.7"},
	{MethodWorktreesAttach, KindCommand, CapWorktreesManage, "WorktreesAttachRequest", "WP8WorktreeRuntime", true, "1.7"},
	{MethodWorktreesApply, KindCommand, CapWorktreesManage, "WorktreesApplyRequest", "WorktreesApplyView", true, "1.7"},
	{MethodWorktreesRemove, KindCommand, CapWorktreesManage, "WorktreesRemoveRequest", "WorktreesRemoveView", true, "1.7"},
	{MethodFilesLocalTarget, KindQuery, CapFilesLocalTarget, "FilesLocalTargetRequest", "FilesLocalTargetView", true, "1.7"},
	{MethodTaskStateEdit, KindCommand, CapTaskStateEdit, "TaskStateEditRequest", "TaskStateEditView", true, "1.7"},
	{MethodTaskThreadNotes, KindQuery, CapWP8TaskContextView, "TaskThreadNotesRequest", "TaskThreadNotesView", true, "1.7"},
	{MethodTaskThreadResolve, KindCommand, CapTaskStateEdit, "TaskThreadResolveRequest", "TaskStateEditView", true, "1.7"},
	{MethodTaskContextReset, KindCommand, CapTaskStateEdit, "TaskContextResetRequest", "TaskStateEditView", true, "1.7"},
	{MethodChecksResultsList, KindQuery, CapWP8ChecksSessionDetail, "ChecksResultsListRequest", "ChecksResultsListView", true, "1.7"},
	{MethodChecksArtifactGet, KindQuery, CapWP8ChecksSessionDetail, "ChecksArtifactGetRequest", "ChecksArtifactGetView", true, "1.7"},
	{MethodSessionCheckpointsList, KindQuery, CapSessionsRead, "SessionCheckpointsListRequest", "SessionCheckpointsListView", true, "1.7"},
	{MethodAgentEffectivePrompt, KindQuery, CapAgentsPromptRead, "AgentEffectivePromptRequest", "AgentEffectivePromptView", true, "1.7"},
	{MethodHubConfigure, KindCommand, CapHubControl, "HubConfigureRequest", "HubConfigureView", true, "1.7"},
	{MethodHubControl, KindCommand, CapHubControl, "HubControlRequest", "HubCommandOutcomeView", true, "1.7"},
	{MethodHubMessagesSend, KindCommand, CapHubControl, "HubMessagesSendRequest", "HubMessagesSendView", true, "1.7"},
	{MethodTaskProposedStart, KindCommand, CapHubControl, "TaskProposedStartRequest", "ExecutionTaskView", true, "1.7"},
	{MethodExecutionRunShell, KindCommand, CapExecutionShell, "ExecutionRunShellRequest", "ExecutionRunShellView", true, "1.7"},
	{MethodFilesWriteLeasesList, KindQuery, CapFilesWriteCAS, "FilesWriteLeasesListRequest", "FilesWriteLeasesListView", true, "1.7"},
	{MethodSessionToolOutputs, KindQuery, CapSessionsToolOutputsRead, "SessionToolOutputsRequest", "SessionToolOutputsView", true, "1.7"},
	{MethodSkillsSave, KindCommand, CapSkillsWrite, "SkillsSaveRequest", "SkillMutationView", true, "1.7"},
	{MethodSkillsDelete, KindCommand, CapSkillsWrite, "SkillsDeleteRequest", "SkillMutationView", true, "1.7"},
	{MethodSkillsSetEnabled, KindCommand, CapSkillsWrite, "SkillsSetEnabledRequest", "SkillMutationView", true, "1.7"},
}

var v17Methods = func() map[string]Method {
	out := make(map[string]Method, len(v17Catalog)+len(v122AttachedCatalog)+len(v123AttachedCatalog))
	for _, methods := range [][]Method{v17Catalog, v122AttachedCatalog, v123AttachedCatalog} {
		for _, m := range methods {
			out[m.Name] = m
		}
	}
	return out
}()

func IsV17Method(name string) bool { _, ok := v17Methods[name]; return ok }
func IsP4Method(name string) bool  { return IsV16Method(name) || IsV17Method(name) }

func IsV17ExplicitCapability(name string) bool {
	switch name {
	case CapTaskStateEdit, CapGitWrite, CapGitPush, CapWorktreesManage, CapFilesLocalTarget, CapAgentsPromptRead, CapHubControl, CapExecutionShell, CapSessionsToolOutputsRead, CapSkillsWrite:
		return true
	}
	return false
}

func LegacyV17Reason(name string) string {
	if name == CapTaskStateEdit {
		return "not in Host API v1; planned with the Task domain extension"
	}
	return ""
}

// Two legacy embedded capabilities become explicitly grantable prerequisites only.
// Their original methods stay embedded-only even for a client holding both.
func EmbeddedOnlyAt(name string, minor int) bool {
	return IsEmbeddedOnlyCapability(name) || minor < 7 && (name == CapTaskStateRead || name == CapExecutionStart)
}

func IsV17Skill(method string) bool {
	return method == MethodSkillsSave || method == MethodSkillsDelete || method == MethodSkillsSetEnabled
}

// V17RequiredCapabilities is shared by SDK, admission and the durable proof. A caller
// may narrow this set but cannot drop a verb-dependent or scope-dependent grant.
func V17RequiredCapabilities(method string, session bool, verb string) []string {
	m, ok := v17Methods[method]
	if !ok {
		return nil
	}
	caps := []string{m.Capability, CapWorkspace, CapDaemonDetach}
	if session && m.Capability != CapSessionsRead {
		caps = append(caps, CapSessionsRead)
	}
	if m.Kind == KindCommand {
		caps = append(caps, CapReceiptsDurable, CapExecutionRead)
	}
	switch method {
	case MethodWorktreesDispatchHolds:
		caps = append(caps, CapExecutionRead)
	case MethodWorktreesResolveDispatchHold:
		caps = append(caps, CapWorktreesManage)
	case MethodHubRespawnDriftedTask:
		caps = append(caps, CapExecutionIntent, CapWP8HubView, CapSessionsWrite, CapExecutionStart)
	case MethodWorktreesPendingApply:
		caps = append(caps, CapReceiptsDurable, CapExecutionRead, CapGitWrite, CapExecutionIntent)
	case MethodWorktreesVerifyAndApply, MethodWorktreesResolveApply:
		caps = append(caps, CapGitWrite, CapExecutionIntent)
	case MethodGitPush, MethodWorktreesApply:
		caps = append(caps, CapGitWrite)
	case MethodWorktreesAttach:
		caps = append(caps, CapSessionsWrite)
	case MethodWorktreesRemove:
		caps = append(caps, CapSessionsDelete, CapSessionDeleteConfirm)
	case MethodFilesLocalTarget, MethodFilesWriteLeasesList:
		caps = append(caps, CapFilesRead)
	case MethodTaskStateEdit, MethodTaskThreadNotes, MethodTaskThreadResolve, MethodTaskContextReset:
		caps = append(caps, CapTaskStateRead)
	case MethodChecksResultsList, MethodChecksArtifactGet:
		caps = append(caps, CapChecksRead)
	case MethodHubConfigure, MethodHubControl:
		caps = append(caps, CapWP8HubView)
		if method == MethodHubControl && (verb == "start" || verb == "retry" || verb == "handoff") {
			caps = append(caps, CapExecutionStart)
		}
	case MethodHubMessagesSend:
		caps = append(caps, CapWP8HubMessages)
	case MethodTaskProposedStart, MethodExecutionRunShell:
		caps = append(caps, CapExecutionStart)
	case MethodSkillsSave, MethodSkillsDelete, MethodSkillsSetEnabled:
		caps = append(caps, CapWP8SkillsList)
	}
	return caps
}

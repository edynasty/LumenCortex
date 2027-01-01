package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/diag"
)

// A route can be reached only with the typed body that passed PreflightP4.
// No workspace, principal, grant or receipt is inspected by the decoder.
type v17Scope uint8

const (
	workspaceOnly v17Scope = iota
	sessionOptional
	sessionRequired
)

type v17Route struct {
	session v17Scope
	alloc   func() any
	valid   func(any) bool
	handle  func(context.Context, *callEnv, any) (any, error)
}

func v17RouteFor[T any](s v17Scope, valid func(any) bool, call func(context.Context, *callEnv, any) (any, error)) v17Route {
	return v17Route{s, func() any { return new(T) }, valid, call}
}

var v17Routes = map[string]v17Route{
	hostapi.MethodGitStage:                     v17RouteFor[hostapi.GitStageRequest](sessionOptional, validV17A, handleV17A),
	hostapi.MethodGitUnstage:                   v17RouteFor[hostapi.GitUnstageRequest](sessionOptional, validV17A, handleV17A),
	hostapi.MethodGitRevert:                    v17RouteFor[hostapi.GitRevertRequest](sessionOptional, validV17A, handleV17A),
	hostapi.MethodGitCommit:                    v17RouteFor[hostapi.GitCommitRequest](sessionOptional, validV17A, handleV17A),
	hostapi.MethodGitPush:                      v17RouteFor[hostapi.GitPushRequest](sessionOptional, validV17A, handleV17A),
	hostapi.MethodWorktreesPreflight:           v17RouteFor[hostapi.WorktreesPreflightRequest](workspaceOnly, validV17B, handleV17B),
	hostapi.MethodWorktreesDispatchHolds:       v17RouteFor[hostapi.DispatchHoldQuery](workspaceOnly, validDelegation, handleDelegation),
	hostapi.MethodWorktreesResolveDispatchHold: v17RouteFor[hostapi.DispatchHoldResolution](workspaceOnly, validDelegation, handleDelegation),
	hostapi.MethodHubRespawnDriftedTask:        v17RouteFor[hostapi.HubRespawnDriftedRequest](sessionRequired, validDelegation, handleDelegation),
	hostapi.MethodWorktreesPendingApply:        v17RouteFor[hostapi.WorktreesPendingApplyRequest](workspaceOnly, validApply, handleApply),
	hostapi.MethodWorktreesVerifyAndApply:      v17RouteFor[hostapi.WorktreesVerifyApplyRequest](workspaceOnly, validApply, handleApply),
	hostapi.MethodWorktreesResolveApply:        v17RouteFor[hostapi.ApplyResolution](workspaceOnly, validApply, handleApply),
	hostapi.MethodSessionCreateWithContext:     v17RouteFor[hostapi.SessionCreateWithContextRequest](workspaceOnly, validV17B, handleV17B),
	hostapi.MethodWorktreesAttach:              v17RouteFor[hostapi.WorktreesAttachRequest](sessionRequired, validV17B, handleV17B),
	hostapi.MethodWorktreesApply:               v17RouteFor[hostapi.WorktreesApplyRequest](sessionRequired, validV17B, handleV17B),
	hostapi.MethodWorktreesRemove:              v17RouteFor[hostapi.WorktreesRemoveRequest](sessionRequired, validV17B, handleV17B),
	hostapi.MethodFilesLocalTarget:             v17RouteFor[hostapi.FilesLocalTargetRequest](sessionOptional, validV17B, handleV17B),
	hostapi.MethodTaskStateEdit:                v17RouteFor[hostapi.TaskStateEditRequest](sessionRequired, validV17C, handleV17C),
	hostapi.MethodTaskThreadNotes:              v17RouteFor[hostapi.TaskThreadNotesRequest](sessionRequired, validV17C, handleV17C),
	hostapi.MethodTaskThreadResolve:            v17RouteFor[hostapi.TaskThreadResolveRequest](sessionRequired, validV17C, handleV17C),
	hostapi.MethodTaskContextReset:             v17RouteFor[hostapi.TaskContextResetRequest](sessionRequired, validV17C, handleV17C),
	hostapi.MethodChecksResultsList:            v17RouteFor[hostapi.ChecksResultsListRequest](sessionRequired, validV17C, handleV17C),
	hostapi.MethodChecksArtifactGet:            v17RouteFor[hostapi.ChecksArtifactGetRequest](sessionRequired, validV17C, handleV17C),
	hostapi.MethodSessionCheckpointsList:       v17RouteFor[hostapi.SessionCheckpointsListRequest](sessionRequired, validV17C, handleV17C),
	hostapi.MethodAgentEffectivePrompt:         v17RouteFor[hostapi.AgentEffectivePromptRequest](sessionOptional, validV17C, handleV17C),
	hostapi.MethodHubConfigure:                 v17RouteFor[hostapi.HubConfigureRequest](sessionRequired, validV17D, handleV17D),
	hostapi.MethodHubControl:                   v17RouteFor[hostapi.HubControlRequest](sessionRequired, validV17D, handleV17D),
	hostapi.MethodHubMessagesSend:              v17RouteFor[hostapi.HubMessagesSendRequest](sessionRequired, validV17D, handleV17D),
	hostapi.MethodTaskProposedStart:            v17RouteFor[hostapi.TaskProposedStartRequest](sessionRequired, validV17D, handleV17D),
	hostapi.MethodExecutionRunShell:            v17RouteFor[hostapi.ExecutionRunShellRequest](sessionRequired, validV17E, handleV17E),
	hostapi.MethodFilesWriteLeasesList:         v17RouteFor[hostapi.FilesWriteLeasesListRequest](workspaceOnly, validV17E, handleV17E),
	hostapi.MethodSessionToolOutputs:           v17RouteFor[hostapi.SessionToolOutputsRequest](sessionRequired, validV17E, handleV17E),
	hostapi.MethodSkillsSave:                   v17RouteFor[hostapi.SkillsSaveRequest](workspaceOnly, validV17E, handleV17E),
	hostapi.MethodSkillsDelete:                 v17RouteFor[hostapi.SkillsDeleteRequest](workspaceOnly, validV17E, handleV17E),
	hostapi.MethodSkillsSetEnabled:             v17RouteFor[hostapi.SkillsSetEnabledRequest](workspaceOnly, validV17E, handleV17E),
}

type v17Admission struct {
	body        any
	scope       hostapi.Scope
	attachment  string
	verb        string
	globalSkill bool
}

func decodeV17(method string, raw json.RawMessage) (*v17Admission, error) {
	route, ok := v17Routes[method]
	if !ok {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	body := route.alloc()
	if err := decode(raw, body); err != nil {
		return nil, err
	}
	if r, ok := body.(*hostapi.SessionCreateWithContextRequest); ok {
		// Reject an oversized composer envelope before any path lookup. Canonical
		// symlink targets are charged again after authorization by the handler.
		estimated := ""
		if len(r.ContextPaths) > 0 {
			estimated = strings.TrimSpace(r.Goal) + "\n\nWorkspace context attachments:\n- @" + strings.Join(r.ContextPaths, "\n- @")
		}
		encoded, _ := json.Marshal([2]string{r.Goal, estimated})
		if len(encoded)+(64<<10) > hostapi.MaxRequestBytes {
			return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
		}
	}
	var base struct {
		Scope      hostapi.Scope `json:"scope"`
		Attachment string        `json:"attachmentId"`
		Verb       string        `json:"verb"`
		SkillScope string        `json:"skillScope"`
	}
	// Strict decoding above has rejected duplicate, null and unknown fields.
	if json.Unmarshal(raw, &base) != nil || !hostapi.ValidP4ID(base.Scope.WorkspaceID) || !hostapi.ValidP4ID(base.Attachment) {
		return nil, p3Invalid()
	}
	sid := base.Scope.SessionID
	if (sid != "" && (!p3ID.MatchString(sid) || route.session == workspaceOnly)) || (sid == "" && route.session == sessionRequired) || !route.valid(body) {
		return nil, p3Invalid()
	}
	return &v17Admission{body: body, scope: base.Scope, attachment: base.Attachment, verb: base.Verb, globalSkill: base.SkillScope == "global"}, nil
}

// GlobalSkillRequest is only true after a successful typed 1.7 preflight.
func GlobalSkillRequest(ctx context.Context) bool {
	pf, _ := ctx.Value(p4PreflightKey{}).(*p4Preflight)
	return pf != nil && pf.v17 != nil && pf.v17.globalSkill
}
func requiresV17Trust(method string) bool {
	switch method {
	case hostapi.MethodGitStage, hostapi.MethodGitUnstage, hostapi.MethodGitRevert, hostapi.MethodGitCommit, hostapi.MethodGitPush, hostapi.MethodWorktreesAttach, hostapi.MethodWorktreesApply, hostapi.MethodWorktreesVerifyAndApply, hostapi.MethodHubConfigure, hostapi.MethodHubControl, hostapi.MethodTaskProposedStart, hostapi.MethodHubRespawnDriftedTask, hostapi.MethodExecutionRunShell:
		return true
	}
	return false
}

// LocalTarget is the sole response that deliberately returns a physical path.
// Other projections retain relative paths and ordinary prose and strip local paths,
// including quoted paths and drive letters, after masking credentials.
var v17Absolute = regexp.MustCompile(`(^|[[:space:]"'=(,:<>\[{])(?:[a-zA-Z]:[\\/]|/|\\\\)[^[:space:]"'<>]*`)

func v17Sanitize(s string) string {
	s = diag.MaskSecrets(s)
	if !strings.ContainsAny(s, "/\\") {
		return s
	}
	return v17Absolute.ReplaceAllString(s, "$1[local]")
}

func handleV17(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	method := h.p4.method.Name
	out, err := v17Routes[method].handle(ctx, h, h.p4.v17.body)
	if err != nil {
		if he, ok := hostapi.AsError(err); ok {
			if he.Code == hostapi.CodeNotFound {
				return nil, hostapi.NewError(hostapi.CodeNotFound, "")
			}
			return nil, he
		}
		return nil, hostapi.NewError(hostapi.CodeOf(h.p3Error(err)), "")
	}
	// Attach and successful unbind intentionally change the checkout. Read and
	// seal its new identity; a refusal or error cannot authorize a rebind.
	removal, _ := out.(hostapi.WorktreesRemoveView)
	if method == hostapi.MethodWorktreesAttach || removal.Result != nil {
		h.markEffectCommitted(h.p4.sessionID, "")
		digest, e := h.p4Checkout(context.WithoutCancel(ctx), h.p4.scope)
		if e != nil {
			return nil, e
		}
		h.p4.checkoutDigest = digest
	}
	return out, nil
}

// Only the guarded cleanup path may address a missing, borrowed or uncertain
// binding. Never substitute a main checkout for a missing session worktree.
func (h *callEnv) removalBinding(ctx context.Context, scope hostapi.Scope) (string, error) {
	if h.engine.WP8SessionAccess(ctx, scope.SessionID) != nil {
		return "", hostapi.NewError(hostapi.CodeNotFound, "")
	}
	in, err := h.engine.InspectSessionWorktree(ctx, scope.SessionID)
	if err != nil || (in.Owner != "" && h.engine.WP8SessionAccess(ctx, in.Owner) != nil) {
		return "", hostapi.NewError(hostapi.CodeNotFound, "")
	}
	key, _ := json.Marshal([]string{h.engine.StateInfo().DBIncarnation, scope.WorkspaceID, scope.SessionID, in.RuntimeKind, in.Role, in.Owner, in.Path, in.Branch, in.CheckoutIdentity})
	digest := sha256.Sum256(key)
	return "removal:" + hex.EncodeToString(digest[:]), nil
}

func (h *callEnv) p4BoundCheckout(ctx context.Context, scope hostapi.Scope, expected string) (string, error) {
	if strings.HasPrefix(expected, "removal:") {
		return h.removalBinding(ctx, scope)
	}
	return h.p4Checkout(ctx, scope)
}

// The daemon calls this only under its coordinator and global receipt flight.
// Re-use the workspace skill implementation and its exact effect marker; there is
// no second workspace receipt for a global mutation.
func (c *P4Coordinator) ExecuteGlobalSkill(ctx context.Context) (any, bool, error) {
	h := c.env
	if h.p4.v17 == nil || !h.p4.v17.globalSkill {
		return nil, false, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	if err := h.beginMutation(); err != nil {
		return nil, false, err
	}
	defer h.mutations.Add(-1)
	h.effect = &mutationEffect{}
	out, err := h.executeTracked(ctx, nil, handleV17)
	return out, h.effect.committed || (h.effect.inProgress && !isProvablyPreEffectError(ctx, err)), err
}

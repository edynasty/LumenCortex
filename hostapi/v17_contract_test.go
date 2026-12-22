package hostapi_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v17DTOs = map[string]bool{}
var v17NestedRequests = []string{"TaskReferenceEdit", "TaskNoteEdit", "HubTaskSpec", "HubControlArgs", "HubTaskLeaseRef"}

func init() {
	for _, value := range []any{
		hostapi.GitStageRequest{},
		hostapi.GitUnstageRequest{},
		hostapi.GitRevertRequest{},
		hostapi.GitCommitRequest{},
		hostapi.GitPushRequest{},
		hostapi.GitActionView{},
		hostapi.WorktreesPreflightRequest{},
		hostapi.WorktreesPreflightView{},
		hostapi.SessionCreateWithContextRequest{},
		hostapi.WorktreesAttachRequest{},
		hostapi.WP8WorktreeRuntime{}, // Previously nested in the 1.5 inspection; now also a top-level reply.
		hostapi.WorktreesApplyRequest{},
		hostapi.WorktreesApplyView{},
		hostapi.WorktreesRemoveRequest{},
		hostapi.WorktreesRemoveView{},
		hostapi.WorktreesCleanupView{},
		hostapi.WorktreesRemoveRefusal{},
		hostapi.FilesLocalTargetRequest{},
		hostapi.FilesLocalTargetView{},
		hostapi.TaskStateEditRequest{},
		hostapi.TaskReferenceEdit{},
		hostapi.TaskNoteEdit{},
		hostapi.TaskThreadResolveRequest{},
		hostapi.TaskContextResetRequest{},
		hostapi.TaskStateEditView{},
		hostapi.TaskEditState{},
		hostapi.TaskEditResolution{},
		hostapi.TaskThreadNotesRequest{},
		hostapi.TaskThreadNotesView{},
		hostapi.TaskThreadNote{},
		hostapi.TaskThreadCite{},
		hostapi.ChecksResultsListRequest{},
		hostapi.ChecksResultsListView{},
		hostapi.ChecksArtifactGetRequest{},
		hostapi.ChecksArtifactGetView{},
		hostapi.SessionCheckpointsListRequest{},
		hostapi.SessionCheckpointsListView{},
		hostapi.SessionCheckpointView{},
		hostapi.SessionCheckpointDetail{},
		hostapi.AgentEffectivePromptRequest{},
		hostapi.AgentEffectivePromptView{},
		hostapi.AgentPromptProjection{},
		hostapi.AgentPromptLayer{},
		hostapi.AgentPromptTool{},
		hostapi.HubTaskSpec{},
		hostapi.HubConfigureRequest{},
		hostapi.HubConfigureView{},
		hostapi.HubTaskLeaseRef{},
		hostapi.HubControlArgs{},
		hostapi.HubControlRequest{},
		hostapi.HubCommandOutcomeView{},
		hostapi.HubMessagesSendRequest{},
		hostapi.HubMessagesSendView{},
		hostapi.TaskProposedStartRequest{},
		hostapi.ExecutionTaskView{},
		hostapi.ExecutionRunShellRequest{},
		hostapi.ExecutionRunShellView{},
		hostapi.ExecutionShellStreamView{},
		hostapi.FilesWriteLeasesListRequest{},
		hostapi.FilesWriteLeasesListView{},
		hostapi.FilesWriteLeaseView{},
		hostapi.SessionToolOutputsRequest{},
		hostapi.SessionToolOutputsView{},
		hostapi.SessionToolOutputView{},
		hostapi.SessionToolOutputSummary{},
		hostapi.SkillsSaveRequest{},
		hostapi.SkillsDeleteRequest{},
		hostapi.SkillsSetEnabledRequest{},
		hostapi.SkillMutationView{},
	} {
		register(value)
		v17DTOs[reflect.TypeOf(value).Name()] = true
	}
}

// Every field, including optional projection fields. Admission uses separate valid cases.
var v17WireSamples = map[string]string{
	"GitStageRequest":                 `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","path":"example"}`,
	"GitUnstageRequest":               `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","path":"example"}`,
	"GitRevertRequest":                `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","path":"example"}`,
	"GitCommitRequest":                `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","message":"example"}`,
	"GitPushRequest":                  `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example"}`,
	"GitActionView":                   `{"completed":true}`,
	"WorktreesPreflightRequest":       `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","base":"example"}`,
	"WorktreesPreflightView":          `{"commit":"example"}`,
	"SessionCreateWithContextRequest": `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","goal":"example","contextPaths":["example"]}`,
	"WorktreesAttachRequest":          `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","base":"example"}`,
	"WP8WorktreeRuntime":              `{"kind":"worktree","branch":"b1","base":"main","head":"h1","owner":"s1","provisioning":true}`,
	"WorktreesApplyRequest":           `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example"}`,
	"WorktreesApplyView":              `{"applied":true,"targetHead":"example","conflicts":["example"],"blockedReason":"example","incomplete":true}`,
	"WorktreesRemoveRequest":          `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","expect":{"branch":"example","checkoutIdentity":"example","hasIgnored":true,"head":"example","role":"example","runtimeKind":"example","statusDigest":"example"},"keepBranch":true,"discard":{"expectHead":"example","expectStatusDigest":"example"}}`,
	"WorktreesRemoveView":             `{"result":{"action":"example","branch":"example","directoryRemoved":true,"branchDeleted":true,"branchKept":true,"discarded":true,"commits":["example"]},"refusal":{"reason":"example","inspection":{"branch":"example","branchExists":true,"checkoutIdentity":"example","dirtyFiles":["example"],"exists":true,"head":"example","ignoredFiles":["example"],"owner":"example","registered":true,"role":"example","runtimeKind":"example","statusDigest":"example","targetHead":"example","treeWitness":"example","unappliedCommits":["example"],"uncertain":true}}}`,
	"WorktreesCleanupView":            `{"action":"example","branch":"example","directoryRemoved":true,"branchDeleted":true,"branchKept":true,"discarded":true,"commits":["example"]}`,
	"WorktreesRemoveRefusal":          `{"reason":"example","inspection":{"branch":"example","branchExists":true,"checkoutIdentity":"example","dirtyFiles":["example"],"exists":true,"head":"example","ignoredFiles":["example"],"owner":"example","registered":true,"role":"example","runtimeKind":"example","statusDigest":"example","targetHead":"example","treeWitness":"example","unappliedCommits":["example"],"uncertain":true}}`,
	"FilesLocalTargetRequest":         `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","path":"example"}`,
	"FilesLocalTargetView":            `{"path":"example"}`,
	"TaskStateEditRequest":            `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","brief":"example","reference":{"kind":"example","target":"example","state":"example","note":"example"},"note":{"id":"example","text":"example","remove":true}}`,
	"TaskReferenceEdit":               `{"kind":"example","target":"example","state":"example","note":"example"}`,
	"TaskNoteEdit":                    `{"id":"example","text":"example","remove":true}`,
	"TaskThreadResolveRequest":        `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","state":"example"}`,
	"TaskContextResetRequest":         `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example"}`,
	"TaskStateEditView":               `{"sessionId":"example","version":1,"pendingEdits":1,"state":{"brief":"example","references":[{"at":"2026-12-20T00:00:00Z","by":"example","from":"example","id":"example","kind":"example","note":"example","noteOmitted":true,"state":"example","target":"example","targetWithheld":true}],"tasks":[{"agentId":"example","objective":"example","objectiveBytes":2,"objectiveOmitted":true,"proposedAt":"2026-12-20T00:00:00Z","sessionId":"example","startedAt":"2026-12-20T00:00:00Z","state":"example","taskId":"example","workUnitId":"example"}],"notes":[{"at":"2026-12-20T00:00:00Z","by":"example","cites":["example"],"id":"example","needsReview":true,"text":"example"}],"resolution":{"state":"example","by":"example","actor":"example"},"windowStartSeq":1},"notifications":[{"acknowledged":true,"delivered":true,"disposition":"example","generation":2,"noticeSeq":2,"notificationId":"example","seq":2,"source":"example","sourceId":"example","sourceRunId":"example","status":"example","terminalClass":"example","withdrawn":true}],"notificationsHasMore":true,"notificationsOmitted":1,"obligations":["example"],"readyForReview":true,"evidenceUnavailable":true,"stateUnavailable":true,"briefOmitted":true,"tasksTruncated":true,"notesTruncated":true,"referencesTruncated":true}`,
	"TaskEditState":                   `{"brief":"example","references":[{"at":"2026-12-20T00:00:00Z","by":"example","from":"example","id":"example","kind":"example","note":"example","noteOmitted":true,"state":"example","target":"example","targetWithheld":true}],"tasks":[{"agentId":"example","objective":"example","objectiveBytes":2,"objectiveOmitted":true,"proposedAt":"2026-12-20T00:00:00Z","sessionId":"example","startedAt":"2026-12-20T00:00:00Z","state":"example","taskId":"example","workUnitId":"example"}],"notes":[{"at":"2026-12-20T00:00:00Z","by":"example","cites":["example"],"id":"example","needsReview":true,"text":"example"}],"resolution":{"state":"example","by":"example","actor":"example"},"windowStartSeq":1}`,
	"TaskEditResolution":              `{"state":"example","by":"example","actor":"example"}`,
	"TaskThreadNotesRequest":          `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example"}`,
	"TaskThreadNotesView":             `{"sessionId":"example","notes":[{"id":"example","by":"example","text":"example","needsReview":true,"cites":[{"path":"example","stale":true,"withheld":true}],"stale":true,"applicability":"example","origin":"example","lineageIncomplete":true}]}`,
	"TaskThreadNote":                  `{"id":"example","by":"example","text":"example","needsReview":true,"cites":[{"path":"example","stale":true,"withheld":true}],"stale":true,"applicability":"example","origin":"example","lineageIncomplete":true}`,
	"TaskThreadCite":                  `{"path":"example","stale":true,"withheld":true}`,
	"ChecksResultsListRequest":        `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","beforeSeq":1,"limit":1}`,
	"ChecksResultsListView":           `{"sessionId":"example","results":[{"approvalEpoch":2,"artifactHashes":["example"],"at":"2026-12-20T00:00:00Z","checkId":"example","episodeId":"example","episodeStatus":"example","fingerprint":"example","kind":"example","provenance":"example","seq":2,"specDigest":"example","status":"example","workUnitId":"example"}]}`,
	"ChecksArtifactGetRequest":        `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","hash":"example"}`,
	"ChecksArtifactGetView":           `{"hash":"example","kind":"example","size":1,"truncated":true,"text":"example"}`,
	"SessionCheckpointsListRequest":   `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","limit":1}`,
	"SessionCheckpointsListView":      `{"checkpoints":[{"sessionId":"example","seq":1,"at":"2026-12-20T00:00:00Z","reason":"example","detail":{"runId":"example","phase":"example","step":1,"nextStep":1,"toolCallId":"example","tool":"example","messageSeq":1,"ok":true,"denied":true,"childSessionId":"example","status":"example","agent":"example","taskId":"example","retryOf":"example","mode":"example","target":"example","leases":1,"writeLeases":1}}]}`,
	"SessionCheckpointView":           `{"sessionId":"example","seq":1,"at":"2026-12-20T00:00:00Z","reason":"example","detail":{"runId":"example","phase":"example","step":1,"nextStep":1,"toolCallId":"example","tool":"example","messageSeq":1,"ok":true,"denied":true,"childSessionId":"example","status":"example","agent":"example","taskId":"example","retryOf":"example","mode":"example","target":"example","leases":1,"writeLeases":1}}`,
	"SessionCheckpointDetail":         `{"runId":"example","phase":"example","step":1,"nextStep":1,"toolCallId":"example","tool":"example","messageSeq":1,"ok":true,"denied":true,"childSessionId":"example","status":"example","agent":"example","taskId":"example","retryOf":"example","mode":"example","target":"example","leases":1,"writeLeases":1}`,
	"AgentEffectivePromptRequest":     `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","agent":"example","policy":"read-only","delegation":"example","interactive":true}`,
	"AgentEffectivePromptView":        `{"workspaceId":"example","trusted":true,"agent":"example","policy":"example","delegation":"example","layers":[{"kind":"example","source":"example","scope":"example","included":true,"reason":"example","bytes":1,"text":"example","truncated":true,"warning":"example"}],"tools":[{"name":"example","permission":"example","source":"example","included":true,"reason":"example"}],"lastProjection":{"requestId":"example","mode":"example","receiptNotes":true,"floorRelaxed":true,"prefixDigests":["example"],"toolsDigest":"example"},"warnings":["example"]}`,
	"AgentPromptProjection":           `{"requestId":"example","mode":"example","receiptNotes":true,"floorRelaxed":true,"prefixDigests":["example"],"toolsDigest":"example"}`,
	"AgentPromptLayer":                `{"kind":"example","source":"example","scope":"example","included":true,"reason":"example","bytes":1,"text":"example","truncated":true,"warning":"example"}`,
	"AgentPromptTool":                 `{"name":"example","permission":"example","source":"example","included":true,"reason":"example"}`,
	"HubTaskSpec":                     `{"id":"example","goal":"example","dependsOn":["example"],"agent":"example"}`,
	"HubConfigureRequest":             `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","specs":[{"id":"example","goal":"example","dependsOn":["example"],"agent":"example"}]}`,
	"HubConfigureView":                `{"configured":true}`,
	"HubTaskLeaseRef":                 `{"rootId":"example","unitId":"example","holder":"example","leaseId":"example","expiresAt":"2026-12-20T00:00:00Z","updatedAt":"2026-12-20T00:00:00Z"}`,
	"HubControlArgs":                  `{"input":"example","agent":"example","policy":"read-only","maxSteps":1,"text":"example","unit":"example","target":"example","note":"example","mode":"example","leases":[{"rootId":"example","unitId":"example","holder":"example","leaseId":"example","expiresAt":"2026-12-20T00:00:00Z","updatedAt":"2026-12-20T00:00:00Z"}]}`,
	"HubControlRequest":               `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","verb":"example","runId":"example","expectedRevision":1,"args":{"input":"example","agent":"example","policy":"read-only","maxSteps":1,"text":"example","unit":"example","target":"example","note":"example","mode":"example","leases":[{"rootId":"example","unitId":"example","holder":"example","leaseId":"example","expiresAt":"2026-12-20T00:00:00Z","updatedAt":"2026-12-20T00:00:00Z"}]}}`,
	"HubCommandOutcomeView":           `{"status":"example","verb":"example","commandId":"example","code":"example","error":"example","note":"example","target":"example","duplicate":true,"agent":{"active":true,"agent":"example","boundary":"example","debugState":"example","evalState":"example","jobs":[{"jobId":"example","runId":"example","state":"example"}],"jobsState":"example","model":"example","parentSessionId":"example","pausedAt":"2026-12-20T00:00:00Z","revision":"example","role":"example","runId":"example","sessionId":"example","state":"example","usage":{"completionTokens":2,"promptTokens":2,"requests":2,"totalTokens":2}},"expectedRevision":1,"revision":1}`,
	"HubMessagesSendRequest":          `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","recipient":"example","id":"example","body":"example"}`,
	"HubMessagesSendView":             `{"message":{"ackedAt":"2026-12-20T00:00:00Z","attempts":2,"body":"example","createdAt":"2026-12-20T00:00:00Z","deliveredAt":"2026-12-20T00:00:00Z","deliveredRun":"example","deliveredSeq":2,"delivery":"example","id":"example","receivedAt":"2026-12-20T00:00:00Z","recipientId":"example","senderId":"example","seq":2,"withdrawn":true}}`,
	"TaskProposedStartRequest":        `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","taskId":"example"}`,
	"ExecutionTaskView":               `{"sessionId":"example","parentSessionId":"example","taskId":"example","base":"example","runtime":{"branch":"example","kind":"example"},"status":"example"}`,
	"ExecutionRunShellRequest":        `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","command":"example"}`,
	"ExecutionRunShellView":           `{"exitCode":1,"startedAt":"2026-12-20T00:00:00Z","durationMs":1,"stdout":{"text":"example","total":1,"truncated":true},"stderr":{"text":"example","total":1,"truncated":true},"cancelled":true}`,
	"ExecutionShellStreamView":        `{"text":"example","total":1,"truncated":true}`,
	"FilesWriteLeasesListRequest":     `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example"}`,
	"FilesWriteLeasesListView":        `{"leases":[{"id":"example","target":"example","holder":"example","prefix":true,"acquiredAt":"2026-12-20T00:00:00Z","expires":"2026-12-20T00:00:00Z"}]}`,
	"FilesWriteLeaseView":             `{"id":"example","target":"example","holder":"example","prefix":true,"acquiredAt":"2026-12-20T00:00:00Z","expires":"2026-12-20T00:00:00Z"}`,
	"SessionToolOutputsRequest":       `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","limit":1}`,
	"SessionToolOutputsView":          `{"outputs":[{"role":"example","json":{"name":"example","content":"example","bytes":1}}]}`,
	"SessionToolOutputView":           `{"role":"example","json":{"name":"example","content":"example","bytes":1}}`,
	"SessionToolOutputSummary":        `{"name":"example","content":"example","bytes":1}`,
	"SkillsSaveRequest":               `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","skillScope":"example","id":"example","content":"example"}`,
	"SkillsDeleteRequest":             `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","skillScope":"example","id":"example"}`,
	"SkillsSetEnabledRequest":         `{"scope":{"sessionId":"example","workspaceId":"example"},"attachmentId":"example","skillScope":"example","id":"example","enabled":true}`,
	"SkillMutationView":               `{"status":"example"}`,
}

func v17Constraints(name, key string, p map[string]any) {
	if key == "attachmentId" {
		p["minLength"], p["x-max-utf8-bytes"] = 1, 128
	}
	if key == "skillScope" {
		p["enum"] = []string{"workspace", "global"}
	}
	switch name + "." + key {
	case "TaskThreadResolveRequest.state":
		p["enum"] = []string{"open", "done", "dropped"}
	case "TaskReferenceEdit.kind":
		p["enum"] = []string{"thread", "path"}
	case "SessionCreateWithContextRequest.contextPaths":
		p["maxItems"] = 32
		p["items"] = map[string]any{"type": "string", "x-max-utf8-bytes": 4096}
	case "ChecksResultsListRequest.limit", "SessionCheckpointsListRequest.limit":
		p["minimum"], p["maximum"] = 1, 200
	case "ChecksResultsListRequest.beforeSeq":
		p["minimum"] = -1
	case "ChecksArtifactGetRequest.hash":
		p["pattern"] = "^sha256:[0-9a-f]{64}$"
	case "SessionToolOutputsRequest.limit":
		p["minimum"], p["maximum"] = 1, 100
	case "HubControlRequest.expectedRevision":
		p["minimum"] = 0
	case "HubControlRequest.verb":
		p["enum"] = []string{"start", "pause", "resume", "cancel", "step", "retry", "steer", "handoff", "attach", "detach"}
	case "HubConfigureRequest.specs":
		p["minItems"], p["maxItems"] = 1, 100
	case "HubControlArgs.leases":
		p["maxItems"] = 100
	case "HubMessagesSendRequest.body":
		p["x-max-utf8-bytes"] = 8192
	case "ExecutionRunShellRequest.command":
		p["x-max-utf8-bytes"] = 32 << 10
	case "GitCommitRequest.message":
		p["x-max-utf8-bytes"] = 64 << 10
	case "GitStageRequest.path", "GitUnstageRequest.path", "GitRevertRequest.path", "WorktreesPreflightRequest.base", "WorktreesAttachRequest.base", "FilesLocalTargetRequest.path":
		p["x-max-utf8-bytes"] = 4096
	case "SkillsSaveRequest.content":
		p["x-max-utf8-bytes"] = 128 << 10
	case "SkillsSaveRequest.id", "SkillsDeleteRequest.id", "SkillsSetEnabledRequest.id":
		p["pattern"] = "^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}$"
	}
}

func TestV17FrozenCatalog(t *testing.T) {
	all := hostapi.Catalog()
	if len(all) != 208 {
		t.Fatalf("catalog size %d", len(all))
	}
	all = all[:206]
	prefix, err := json.Marshal(all[:177])
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(prefix)) != "bcc9fe7df442ac04cdedf87316df862266a0454e64726fd6b29abf52d30e6079" {
		t.Fatal("1.6 catalog prefix changed")
	}
	for i, m := range all {
		if hostapi.IsV17Method(m.Name) != (i >= 177) || (i >= 177 && (m.Since != "1.7" || hostapi.MethodAvailableAt(m, 6) || !hostapi.MethodAvailableAt(m, 7))) {
			t.Fatalf("bad negotiation for %s", m.Name)
		}
	}
	if hostapi.LegacyV17Reason(hostapi.CapTaskStateEdit) != "not in Host API v1; planned with the Task domain extension" {
		t.Fatal("legacy task capability reason")
	}
}

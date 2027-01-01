package hostapi_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// addFixtures writes the wire fixture of a contract type that has none. It never rewrites an existing
// fixture: fixtures are the wire a released v1 client or server already speaks, so they are
// append-only. A fixture that no longer decodes is a breaking change, not a fixture to regenerate.
var addFixtures = flag.Bool("add-fixtures", false, "write missing Host API 1.4 fixtures (never overwrites)")

const fixtureDir = "testdata/v1"
const fixtureV11Dir = "testdata/v1.1"
const fixtureV12Dir = "testdata/v1.2"
const fixtureV13Dir = "testdata/v1.3"
const fixtureV14Dir = "testdata/v1.4"

// Field-preservation wire samples of the 1.6 CORE-P4-SubWP1 contract.
var v16WireSamples = map[string]string{
	"TerminalRef":            `{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"}`,
	"LSPRef":                 `{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"}`,
	"TerminalListRequest":    `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"}}`,
	"TerminalStartRequest":   `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","cols":1,"rows":1}`,
	"TerminalControlRequest": `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"observerId":"observerid_1","action":"acquire","expectedControllerGeneration":"1"}`,
	"TerminalWriteRequest":   `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"observerId":"observerid_1","controllerGeneration":"1","inputSequence":"1","dataBase64":"AAE="}`,
	"TerminalResizeRequest":  `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"observerId":"observerid_1","controllerGeneration":"1","cols":1,"rows":1}`,
	"TerminalCloseRequest":   `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"observerId":"observerid_1","controllerGeneration":"1"}`,
	"TerminalOutputRequest":  `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"offset":"0"}`,
	"TerminalView":           `{"target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"state":"state_1","cwdKind":"workspace","cols":1,"rows":1,"controllerGeneration":"1","controlled":true,"firstOffset":"0","nextOffset":"1","exitKnown":true,"exitCode":1}`,
	"TerminalListView":       `{"items":[{"target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"state":"state_1","cwdKind":"workspace","cols":1,"rows":1,"controllerGeneration":"1","controlled":true,"firstOffset":"0","nextOffset":"1","exitKnown":true,"exitCode":1}]}`,
	"TerminalControlResult":  `{"target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"controllerGeneration":"1","held":true,"nextInputSequence":"1"}`,
	"TerminalWriteResult":    `{"target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"controllerGeneration":"1","inputSequence":"1","acceptedBytes":1}`,
	"TerminalSizeResult":     `{"target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"cols":1,"rows":1}`,
	"TerminalCloseResult":    `{"target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"state":"state_1","reaped":true,"exitKnown":true,"exitCode":1}`,
	"TerminalOutputItem":     `{"kind":"data","target":{"serverInstanceId":"serverinstanceid_1","terminalId":"terminalid_1","generation":"1"},"offset":"0","nextOffset":"1","observerId":"observerid_1","dataBase64":"AAE=","state":"state_1","exitKnown":true,"exitCode":1}`,
	"LSPStatusRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1"}`,
	"LSPStartRequest":        `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","language":"language_1"}`,
	"LSPStopRequest":         `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"}}`,
	"LSPSyncDiskRequest":     `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"path":"path_1","expectedRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`,
	"LSPDiagnosticsRequest":  `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","language":"language_1","path":"path_1","expectedRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","cursor":"cursor_1","limit":1}`,
	"LSPWatchRequest":        `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"attachmentId":"attachmentid_1","target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"}}`,
	"LSPServerView":          `{"language":"language_1","name":"name_1","state":"state_1","ready":true,"target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"startedAt":"2030-01-01T00:00:00Z","lastUsedAt":"2030-01-01T00:00:00Z","reason":"reason_1"}`,
	"LSPStatusView":          `{"items":[{"language":"language_1","name":"name_1","state":"state_1","ready":true,"target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"startedAt":"2030-01-01T00:00:00Z","lastUsedAt":"2030-01-01T00:00:00Z","reason":"reason_1"}],"complete":true}`,
	"LSPStopResult":          `{"target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"stopped":true}`,
	"LSPSyncDiskResult":      `{"target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"revision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","documentVersion":"1"}`,
	"LSPDiagnosticView":      `{"startLine":1,"startCharacter":1,"endLine":1,"endCharacter":1,"severity":1,"code":"code_1","source":"source_1","message":"message_1","omitted":true}`,
	"LSPDiagnosticsView":     `{"state":"published","target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"revision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","publishedRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","stale":true,"diagnostics":[{"startLine":1,"startCharacter":1,"endLine":1,"endCharacter":1,"severity":1,"code":"code_1","source":"source_1","message":"message_1","omitted":true}],"omitted":true,"complete":true,"nextCursor":"nextcursor_1"}`,
	"LSPWatchItem":           `{"kind":"status","target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"sequence":"1","server":{"language":"language_1","name":"name_1","state":"state_1","ready":true,"target":{"serverInstanceId":"serverinstanceid_1","language":"language_1","generation":"1"},"startedAt":"2030-01-01T00:00:00Z","lastUsedAt":"2030-01-01T00:00:00Z","reason":"reason_1"}}`,
}

// Field-preservation wire samples (not business-state assertions).
var v15WireSamples = map[string]string{
	"ContextWindowRequest":                `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"}}`,
	"ContextWindowView":                   `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"capturedAt":"2030-01-01T00:00:00Z","observationId":"observationid_1","sampleStatus":"samplestatus_1","step":"1","answeredSeq":"1","answeredAt":"2030-01-01T00:00:00Z","projectionMode":"projectionmode_1","modelContextLimit":{"quality":"quality_1","tokens":1},"limitSource":"limitsource_1","outputReserve":{"quality":"quality_1","tokens":1},"effectiveMargin":{"quality":"quality_1","tokens":1},"usableLimit":{"quality":"quality_1","tokens":1},"used":{"quality":"quality_1","tokens":1},"segments":[{"kind":"kind_1","quality":"quality_1","tokens":1}],"occupancy":1,"droppedGroups":"droppedgroups_1","firstIncludedSeq":"1","windowStartSeq":"1","lastReset":{"sequence":"1","at":"2030-01-01T00:00:00Z"},"lastCompaction":{"sequence":"1","at":"2030-01-01T00:00:00Z"},"sampleRelation":"samplerelation_1"}`,
	"ContextGraphRequest":                 `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"includeExperience":true}`,
	"ContextGraphView":                    `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"capturedAt":"2030-01-01T00:00:00Z","observationId":"observationid_1","stateVersion":"stateversion_1","nodes":[{"id":"id_1","kind":"kind_1","source":{"kind":"kind_1","ref":"ref_1","revision":"sha256:0000000000000000000000000000000000000000000000000000000000000000"},"status":"status_1","validation":"validation_1","freshness":"freshness_1","labelCode":"labelcode_1"}],"links":[{"from":"from_1","to":"to_1","kind":"kind_1"}],"attention":[{"nodeId":"nodeid_1","reason":"reason_1","validation":"validation_1","freshness":"freshness_1"}],"experienceStatus":"experiencestatus_1","truncated":true,"partialReasons":["partialreasons_1"],"prunedThrough":"prunedthrough_1","alertCoverage":"alertcoverage_1"}`,
	"VerificationGetRequest":              `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"}}`,
	"VerificationView":                    `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"recordStatus":"recordstatus_1","updatedAt":"2030-01-01T00:00:00Z","freshness":"freshness_1","claims":{"required":1,"confirmed":1,"stale":1,"unsettled":1,"rejected":1,"complete":true},"verifiedNow":true}`,
	"RecoveryChildPlanRequest":            `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"cursor":"cursor_1"}`,
	"RecoveryChildPlanResult":             `{"entries":[{"childId":"childid_1","kind":"kind_1","status":"status_1","subject":{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000"},"reason":"reason_1","faultRecoveriesRemaining":1,"withdrawn":true,"worktreeDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}],"next":"next_1"}`,
	"RecoveryChildEffectsRequest":         `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","cursor":"cursor_1","limit":1}`,
	"RecoveryChildEffectsResult":          `{"effects":[{"executionId":"executionid_1","sourceRunId":"sourcerunid_1","tool":"tool_1","argsDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","hasPreState":true,"current":{"executionId":"executionid_1","latestInspectionId":"latestinspectionid_1","latestReviewId":"latestreviewid_1","latestDisposition":"latestdisposition_1","reviewSatisfied":true}}],"next":"next_1"}`,
	"RecoveryChildInspectionsRequest":     `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","cursor":"cursor_1","limit":1}`,
	"RecoveryChildInspectionsResult":      `{"records":[{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"}],"next":"next_1"}`,
	"RecoveryChildInspectionRequest":      `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","recordId":"recordid_1"}`,
	"RecoveryChildInspectionResult":       `{"record":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"},"current":{"executionId":"executionid_1","latestInspectionId":"latestinspectionid_1","latestReviewId":"latestreviewid_1","latestDisposition":"latestdisposition_1","reviewSatisfied":true}}`,
	"RecoveryChildReadObservationRequest": `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","requestId":"requestid_1","toolCallId":"toolcallid_1"}`,
	"RecoveryChildReadObservationResult":  `{"requestId":"requestid_1","toolCallDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","observation":"observation_1","reason":"reason_1"}`,
	"RecoveryChildDecisionRequest":        `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","command":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"}}`,
	"RecoveryChildDecisionResult":         `{"state":"state_1","inspection":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"},"grant":{"authorization":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"},"state":"state_1"},"recovery":{"action":"resume","resultSessionId":"resultsessionid_1","resultRunId":"resultrunid_1","resultEpoch":"1","faultDebit":true,"stage":"stage_1"}}`,
	"RecoveryChildInspectRequest":         `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","executionId":"executionid_1"}`,
	"RecoveryChildInspectResult":          `{"stored":true,"record":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"},"observation":"observation_1","decision":"decision_1","reason":"reason_1"}`,
	"RecoveryChildReviewRequest":          `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","executionId":"executionid_1","inspectionId":"inspectionid_1","expectedEvidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","expectedReviewId":"expectedreviewid_1","disposition":"acknowledge"}`,
	"RecoveryChildReviewResult":           `{"record":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"}}`,
	"RecoveryChildReconcileRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`,
	"RecoveryChildReconcileResult":        `{"sessionId":"sessionid_1","runId":"runid_1","runEpoch":"1","status":"status_1","decision":"decision_1","appendedToolRows":1,"unknownRequests":1,"unknownExecutions":1}`,
	"RecoveryChildAuthorizeRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","action":"resume","confirmWorktreeDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`,
	"RecoveryChildAuthorizeResult":        `{"authorization":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"},"decision":"decision_1","action":"resume"}`,
	"RecoveryChildRecoverRequest":         `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","action":"resume","authorization":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"},"confirmWorktreeDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`,
	"RecoveryChildRecoverResult":          `{"result":{"action":"resume","resultSessionId":"resultsessionid_1","resultRunId":"resultrunid_1","resultEpoch":"1","faultDebit":true,"stage":"stage_1"}}`,
	"SessionMembershipConfirmRequest":     `{"scope":{"workspaceId":"ws_alpha"},"sessionIds":["s1"]}`,
	"SessionMembershipConfirmResponse":    `{"workspaceId":"ws_alpha","entries":[{"sessionId":"s1","status":"present","resourceRevision":"r1"}]}`,
	"WP8SubagentsTreeDetailRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"}}`,
	"WP8SubagentsTreeDetailResponse":      `{"nodes":[{"sessionId":"s_child","parentSessionId":"s1","kind":"subagent","mode":"non_interactive","agentId":"agent_1","goal":"goal_1","status":"completed","runId":"run_1","modelRef":"model_1","active":true,"withdrawn":true,"verification":"verified","completion":"completed","createdAt":"2030-01-01T00:00:00Z","updatedAt":"2030-01-01T00:00:00Z","runtime":{"kind":"worktree","branch":"b1","base":"main","head":"h1","role":"worker","provisioning":true},"delivery":{"status":"clean","runId":"run_1","files":[{"path":"a.txt","change":"modified"}],"missing":["b.txt"],"issueClasses":["none"],"omitted":true},"review":{"passed":true,"source":"reviewer","at":"2030-01-01T00:00:00Z","findings":["ok"],"findingsOmitted":true},"usage":{"requests":1,"promptTokens":2,"completionTokens":3,"totalTokens":5},"children":[{"sessionId":"s_grand","parentSessionId":"s_child","kind":"subagent"}]}],"incomplete":true}`,
	"WP8PluginsCatalogInspectRequest":     `{"scope":{"workspaceId":"ws_alpha"}}`,
	"WP8PluginsCatalogInspectResponse":    `{"pluginApiVersion":1,"plugins":[{"manifest":{"id":"p1","name":"Plugin","version":"1.0.0","description":"desc","icon":"icon","apiVersion":1,"capabilities":["tools"]},"builtin":true,"enabled":true,"state":"ready","failures":1,"error":"PLUGIN_FAILURE_RECORDED","lastFailureAt":"2030-01-01T00:00:00Z","importSource":{"id":"src1","name":"Source","converter":1}}],"stateReadable":true,"statePath":{"kind":"global_plugins_file"},"stateError":"PLUGIN_STATE_UNREADABLE"}`,
	"WP8ReadScopedRequest":                `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"path":"README.md"}`,
	"WP8ReadScopedResponse":               `{"checkoutRef":"co_1","file":{"path":"README.md","revision":"rev_1","size":5,"binary":true,"content":"hello","bom":true,"eol":"lf"}}`,
	"WP8ChecksSessionDetailRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"}}`,
	"WP8ChecksSessionDetailResponse":      `{"sessionId":"s1","setDigest":"sha256:1","approved":true,"epoch":1,"approvalRevision":2,"env":{"head":"h1","dirtyHash":"d1","ignoredHash":"i1","truncated":true},"checks":[{"id":"c1","kind":"test","required":true,"source":"config","files":["a.go"],"specDigest":"sd1","approved":true,"satisfied":true,"commandSummary":"configured command","deciding":{"seq":1,"checkId":"c1","kind":"test","status":"passed","provenance":"agent","fingerprint":"fp1","specDigest":"sd1","approvalEpoch":1,"episodeId":"ep1","episodeStatus":"closed","at":"2030-01-01T00:00:00Z","workUnitId":"wu1","artifactHashes":["ah1"]},"newest":{"seq":2,"checkId":"c1","kind":"test","status":"passed","provenance":"agent","at":"2030-01-01T00:00:00Z","artifactHashes":["ah2"]},"acceptance":{"specDigest":"sd1","approvalEpoch":1,"fingerprint":"fp1"},"refused":"spec_unapproved"}],"warningCodes":["WARN_1"],"trustActionAllowed":true}`,
	"WP8TaskContextViewRequest":           `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"referenceAfter":"ra_1","referenceLimit":10,"notificationAfter":1,"notificationLimit":10}`,
	"WP8TaskContextViewResponse":          `{"sessionId":"s1","revision":"tv1","revisionBasis":"stored_version","storedVersion":1,"pendingEdits":1,"pendingEditState":"applied_in_view","resolution":"open","resolutionBy":"user","brief":"brief_1","briefBytes":7,"briefOmitted":true,"tasks":[{"taskId":"t1","state":"running","sessionId":"s2","agentId":"a1","workUnitId":"w1","objective":"obj","objectiveBytes":3,"objectiveOmitted":true,"proposedAt":"2030-01-01T00:00:00Z","startedAt":"2030-01-01T00:00:00Z"}],"tasksTruncated":true,"notes":[{"id":"n1","text":"note","by":"user","at":"2030-01-01T00:00:00Z","cites":["c1"],"needsReview":true}],"notesTruncated":true,"obligations":["ob1"],"readyForReview":true,"evidenceUnavailable":true,"withdrawn":true,"stateUnavailable":true,"notifications":[{"seq":1,"notificationId":"notif1","source":"subagent","sourceId":"s2","status":"completed","terminalClass":"completed","generation":1,"sourceRunId":"r1","noticeSeq":1,"delivered":true,"acknowledged":true,"disposition":"accepted","withdrawn":true}],"notificationsHasMore":true,"notificationsNextSeq":2,"notificationsOmitted":1,"resourceRevision":"rr1","windowStartSeq":4,"references":[{"id":"ref1","kind":"path","target":"README.md","state":"active","by":"user","from":"host","note":"n","at":"2030-01-01T00:00:00Z","targetWithheld":true,"noteOmitted":true}],"referenceHasMore":true,"referenceNext":"rn1","evidenceWarning":"evidence_unavailable"}`,
	"WP8EventsHistorySearchRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"search":"needle","type":"tool.completed","after":"cur_1","limit":20}`,
	"WP8EventsHistorySearchResponse":      `{"events":[{"cursor":"cur_1","id":"e1","type":"tool.completed","schemaVersion":1,"reliability":"durable","sessionId":"s1","runId":"r1","workerId":"w1","taskId":"t1","phase":"done","at":"2030-01-01T00:00:00Z","data":{"k":1},"dataBytes":7,"dataOmitted":true,"resourceRevision":"er1"}],"nextCursor":"cur_2","prunedThrough":"cur_0","highWatermark":"cur_9","hasMore":true,"cursorSchema":1,"filter":"flt_1","instance":"inst_1"}`,
	"WP8WorkspaceStorageHealthRequest":    `{"scope":{"workspaceId":"ws_alpha"}}`,
	"WP8WorkspaceStorageHealthResponse":   `{"database":{"kind":"workspace_store"},"budget":{"softBytes":100,"hardBytes":200,"maxAgents":4},"usedBytes":50,"activeAgents":1,"pressure":true}`,
	"WP8HubViewRequest":                   `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"}}`,
	"WP8HubViewResponse":                  `{"root":"s1","generatedAt":"2030-01-01T00:00:00Z","agents":[{"sessionId":"s1","parentSessionId":"p0","role":"root","runId":"r1","agent":"a1","model":"m1","state":"running","active":true,"boundary":"step","revision":"rev1","pausedAt":"2030-01-01T00:00:00Z","usage":{"requests":1,"promptTokens":2,"completionTokens":3,"totalTokens":5},"jobsState":"available","jobs":[{"jobId":"j1","runId":"r1","state":"running"}],"debugState":"available","evalState":"available"}],"tasks":[{"id":"u1","taskId":"t1","goal":"g1","dependsOn":["u0"],"state":"running","workerId":"w1","agent":"a1","verification":"verified","lease":{"unitId":"u1","holder":"w1","leaseId":"l1","expiresAt":"2030-01-01T00:00:00Z","updatedAt":"2030-01-01T00:00:00Z"},"withheld":true}],"leases":[{"unitId":"u1","holder":"w1","leaseId":"l1","expiresAt":"2030-01-01T00:00:00Z","updatedAt":"2030-01-01T00:00:00Z"}],"leasesState":"available","eventCursor":{"state":"available","cursor":"cur_1"},"incomplete":true}`,
	"WP8HubMessagesRequest":               `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"after":"1","limit":20}`,
	"WP8HubMessagesResponse":              `{"root":"s1","messages":[{"seq":1,"senderId":"w1","recipientId":"s1","id":"m1","body":"hello","createdAt":"2030-01-01T00:00:00Z","receivedAt":"2030-01-01T00:00:00Z","withdrawn":true,"delivery":"queued","deliveredSeq":2,"deliveredRun":"r1","deliveredAt":"2030-01-01T00:00:00Z","ackedAt":"2030-01-01T00:00:00Z","attempts":1}],"hasMore":true,"next":"2"}`,
	"WP8FilesInventoryRequest":            `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"operation":"searchText","path":"src","query":"todo","cursor":"cur_1","limit":20}`,
	"WP8FilesInventoryResponse":           `{"checkoutRef":"co_1","items":[{"path":"src/a.go","name":"a.go","kind":"file","size":12,"line":3,"column":4,"text":"todo"}],"hasMore":true,"next":"cur_2","incompleteReason":"limit","engine":"builtin"}`,
	"WP8FilesRevisionRequest":             `{"scope":{"workspaceId":"ws_alpha"},"path":"README.md"}`,
	"WP8FilesRevisionResponse":            `{"path":"README.md","exists":true,"revision":"rev_1"}`,
	"WP8FilesEditDiffRequest":             `{"scope":{"workspaceId":"ws_alpha"},"path":"README.md","beforeRev":"rev_0","afterRev":"rev_1"}`,
	"WP8FilesEditDiffResponse":            `{"path":"README.md","beforeRev":"rev_0","afterRev":"rev_1","patch":"@@ -1 +1 @@","bytes":11}`,
	"WP8GitStatusRequest":                 `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"cursor":"cur_1","limit":20}`,
	"WP8GitStatusResponse":                `{"checkoutRef":"co_1","files":[{"path":"README.md","index":"M","worktree":" "}],"hasMore":true,"next":"cur_2","complete":true}`,
	"WP8GitPatchRequest":                  `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"path":"README.md","staged":true}`,
	"WP8GitPatchResponse":                 `{"checkoutRef":"co_1","path":"README.md","staged":true,"content":"diff","bytes":4,"truncated":true}`,
	"WP8WorktreesInspectRequest":          `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"kind":"conflicts","cursor":"cur_1","limit":20}`,
	"WP8WorktreesInspectResponse":         `{"kind":"conflicts","runtime":{"kind":"worktree","branch":"b1","base":"main","head":"h1","owner":"s1","provisioning":true},"inspection":{"runtimeKind":"worktree","role":"worker","owner":"s1","branch":"b1","checkoutIdentity":"cid1","exists":true,"registered":true,"branchExists":true,"head":"h1","targetHead":"th1","dirtyFiles":["a.txt"],"ignoredFiles":["b.tmp"],"statusDigest":"sd1","treeWitness":"tw1","unappliedCommits":["c1"],"uncertain":true},"plan":{"runtime":{"kind":"worktree","branch":"b1","base":"main","head":"h1","owner":"s1","provisioning":true},"targetBranch":"main","targetHead":"th1","sourceHead":"h1","commits":["c1"],"sourceFiles":["a.txt"],"targetFiles":["b.txt"],"overlappingFiles":["a.txt"],"sourceDirty":true,"targetDirty":true,"canApply":true,"blockedReason":"dirty"},"conflicts":[{"path":"a.txt","owners":[{"sessionId":"s1","kind":"worktree","branch":"b1"}]}],"incomplete":true,"hasMore":true,"next":"cur_2"}`,
	"WP8SkillsListRequest":                `{"scope":{"workspaceId":"ws_alpha"},"catalogScope":"effective","cursor":"cur_1","limit":20}`,
	"WP8SkillsListResponse":               `{"items":[{"id":"demo","scope":"project","source":"lumencortex","name":"Demo","description":"desc","enabled":true,"readOnly":true,"linked":true,"overridden":true,"shadowedBy":"project:lumencortex","bytes":42,"error":"SKILL_INVALID"}],"basis":"0000000000000000000000000000000000000000000000000000000000000000","hasMore":true,"next":"cur_2","incompleteReason":"limit"}`,
	"WP8SkillsContentRequest":             `{"scope":{"workspaceId":"ws_alpha"},"catalogScope":"effective","skillScope":"project","source":"lumencortex","id":"demo","basis":"0000000000000000000000000000000000000000000000000000000000000000"}`,
	"WP8SkillsContentResponse":            `{"identity":{"id":"demo","scope":"project","source":"lumencortex"},"revision":"rev_1","bytes":6,"content":"# Demo"}`,
}

func fixtureDirectory(name string) string {
	switch {
	case v14DTOs[name]:
		return fixtureV14Dir
	case v13DTOs[name]:
		return fixtureV13Dir
	case v12DTOs[name]:
		return fixtureV12Dir
	case v11DTOs[name]:
		return fixtureV11Dir
	default:
		return fixtureDir
	}
}

// HP-G02/HP-G05: every contract type has a committed v1 wire fixture with every field set. The current
// DTO must decode it strictly (no field renamed, removed or retyped) and encode it back to the same
// JSON (no field silently dropped or reshaped). A response fixture with an added unknown field must
// still decode, as a newer server's response does for an older client.
func TestV1WireFixturesStillDecode(t *testing.T) {
	names := make([]string, 0, len(dtos))
	for name := range dtos {
		names = append(names, name)
	}
	sort.Strings(names)
	requests := map[string]bool{}
	for _, m := range hostapi.Catalog() {
		requests[m.Request] = true
	}
	for _, name := range names {
		typ := dtos[name]
		dir := fixtureDirectory(name)
		path := filepath.Join(dir, name+".json")
		// Sub-WP1 has a bounded file whitelist. The new fixtures are
		// inline; legacy files remain the compatibility authority.
		var want []byte
		var err error
		if v15DTOs[name] {
			want = []byte(v15WireSamples[name])
		} else if v125DTOs[name] {
			want = []byte(v125WireSamples[name])
		} else if v124DTOs[name] {
			want = []byte(v124WireSamples[name])
		} else if v123DTOs[name] {
			want = []byte(v123WireSamples[name])
		} else if v122DTOs[name] {
			want = []byte(v122WireSamples[name])
		} else if v121DTOs[name] {
			want = []byte(v121WireSamples[name])
		} else if v120DTOs[name] {
			want = []byte(v120WireSamples[name])
		} else if v119DTOs[name] {
			want = []byte(v119WireSamples[name])
		} else if v118DTOs[name] {
			want = []byte(v118WireSamples[name])
		} else if v117DTOs[name] {
			want = []byte(v117WireSamples[name])
		} else if v116DTOs[name] {
			want = []byte(v116WireSamples[name])
		} else if v115DTOs[name] {
			want = []byte(v115WireSamples[name])
		} else if v114DTOs[name] {
			want = []byte(v114WireSamples[name])
		} else if v112DTOs[name] {
			want = []byte(v112WireSamples[name])
		} else if v111DTOs[name] {
			want = []byte(v111WireSamples[name])
		} else if v110DTOs[name] {
			want = []byte(v110WireSamples[name])
		} else if v18DTOs[name] {
			want = []byte(v18WireSamples[name])
		} else if v17DTOs[name] {
			want = []byte(v17WireSamples[name])
		} else if v16DTOs[name] {
			want = []byte(v16WireSamples[name])
		} else {
			want, err = os.ReadFile(path)
		}
		if os.IsNotExist(err) && *addFixtures && dir == fixtureV14Dir {
			v := reflect.New(typ)
			fill(v.Elem(), 0)
			raw, err := json.MarshalIndent(v.Interface(), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v (add with -add-fixtures)", name, err)
		}
		v := reflect.New(typ)
		dec := json.NewDecoder(bytes.NewReader(want))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v.Interface()); err != nil {
			t.Fatalf("%s: the v1 fixture no longer decodes strictly: %v", name, err)
		}
		got, err := json.Marshal(v.Interface())
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := json.Unmarshal(want, &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("%s: the v1 fixture does not round-trip:\nfixture %s\ncurrent %s", name, want, got)
		}
		if !requests[name] {
			obj, ok := a.(map[string]any)
			if !ok {
				t.Fatalf("%s: fixture is not an object", name)
			}
			obj["fieldFromANewerServer"] = map[string]any{"x": 1}
			newer, _ := json.Marshal(obj)
			if err := json.Unmarshal(newer, reflect.New(typ).Interface()); err != nil {
				t.Fatalf("%s: a response with an added field does not decode: %v", name, err)
			}
		}
	}
	for _, dir := range []string{fixtureDir, fixtureV11Dir, fixtureV12Dir, fixtureV13Dir, fixtureV14Dir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()[:len(e.Name())-len(filepath.Ext(e.Name()))]
			if _, ok := dtos[name]; !ok || fixtureDirectory(name) != dir {
				t.Fatalf("unexpected fixture %s/%s", dir, e.Name())
			}
		}
	}
}

// fill sets every field of v to a deterministic non-zero value, one element per slice and map, so a
// fixture exercises every field the type has.
func fill(v reflect.Value, depth int) {
	if depth > 8 {
		return
	}
	switch v.Type() {
	case timeType:
		v.Set(reflect.ValueOf(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)))
		return
	case rawType:
		v.Set(reflect.ValueOf(json.RawMessage(`{"k":1}`)))
		return
	}
	switch v.Kind() {
	case reflect.String:
		if values, ok := openEnums[v.Type()]; ok && len(values) > 0 {
			v.SetString(values[0])
			return
		}
		v.SetString(fmt.Sprintf("%s-%d", v.Type().Name(), depth))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(depth + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(depth + 1))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fill(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(k, depth+1)
		fill(e, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(v.Field(i), depth+1)
		}
	}
}

func TestWP8R316StorageSymbol(t *testing.T) {
	var v hostapi.WP8WorkspaceStorageHealthResponse
	if err := json.Unmarshal([]byte(v15WireSamples["WP8WorkspaceStorageHealthResponse"]), &v); err != nil || v.Database.Kind != "workspace_store" {
		t.Fatal(err, v.Database)
	}
}

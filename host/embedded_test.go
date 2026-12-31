package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/runtime"
)

// HP-G01/HP-G04: discovery separates supported, available and permitted; unsupported capabilities are
// reported with the phase that delivers them, never as usable.
func TestHandshakeReportsSupportAvailabilityAndPermissionSeparately(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{grants: []string{hostapi.CapSessionsRead, hostapi.CapWorkspace}})
	hs := h.client.Handshake()
	if hs.HostAPI != hostapi.APIVersion || hs.Transport != hostapi.TransportEmbedded || hs.ServerInstanceID == "" || hs.CommandNamespace == "" {
		t.Fatalf("handshake identity: %+v", hs)
	}
	if hs.Workspace.WorkspaceID != h.server.WorkspaceID() || hs.Workspace.Path == "" {
		t.Fatalf("workspace: %+v", hs.Workspace)
	}
	read := h.client.Capability(hostapi.CapSessionsRead)
	if !read.Supported || !read.Available || !read.Permitted || !read.Usable() {
		t.Fatalf("granted capability: %+v", read)
	}
	start := h.client.Capability(hostapi.CapExecutionStart)
	if !start.Supported || !start.Available || start.Permitted || start.Usable() || start.Reason == "" {
		t.Fatalf("supported but ungranted capability: %+v", start)
	}
	for name := range hostapi.UnsupportedCapabilities() {
		c := h.client.Capability(name)
		if c.Supported || c.Available || c.Permitted || c.Usable() || c.Reason == "" {
			t.Fatalf("unsupported capability %s reported as %+v", name, c)
		}
	}
	if c := h.client.Capability("future.capability.v9"); c.Supported || c.Usable() {
		t.Fatalf("an unreported capability is usable: %+v", c)
	}
	// An ungranted method is refused before Core is reached.
	_, err := h.client.CreateSession(context.Background(), hostapi.CreateSessionRequest{Scope: h.client.Workspace(), Goal: "g"})
	if codeOf(t, err) != hostapi.CodePermissionDenied {
		t.Fatalf("ungranted create: %v", err)
	}
	if sessions, _ := h.engine.ListSessions(context.Background(), 10, 0); len(sessions) != 0 {
		t.Fatalf("a refused command reached Core: %d sessions", len(sessions))
	}
}

func TestHandshakeRefusesWhatTheServerCannotHonour(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{grants: []string{hostapi.CapSessionsRead, hostapi.CapGoalInspect, hostapi.CapGoalManage, hostapi.CapGoalAuthorize, hostapi.CapCardAnswer, hostapi.CapRoutineApprove, hostapi.CapNotificationTest, hostapi.CapBotMemoryRead, hostapi.CapBotMemoryWrite, hostapi.CapBotInteract}})
	ctx := context.Background()
	cases := []struct {
		name string
		req  hostapi.HandshakeRequest
		want hostapi.Code
	}{
		{"newer major", hostapi.HandshakeRequest{HostAPI: "2.0"}, hostapi.CodeVersionIncompatible},
		{"malformed version", hostapi.HandshakeRequest{HostAPI: "one"}, hostapi.CodeInvalidArgument},
		{"required unsupported", hostapi.HandshakeRequest{HostAPI: hostapi.APIVersion, RequiredCapabilities: []string{hostapi.CapDaemonDetach}}, hostapi.CodeNotSupported},
		{"private chat even with explicit grant", hostapi.HandshakeRequest{HostAPI: hostapi.APIVersion, RequiredCapabilities: []string{hostapi.CapBotInteract, hostapi.CapBotMemoryRead}}, hostapi.CodeNotSupported},
		{"goal even with explicit grant", hostapi.HandshakeRequest{HostAPI: hostapi.APIVersion, RequiredCapabilities: []string{hostapi.CapGoalManage}}, hostapi.CodeNotSupported},
		{"sentinel even with explicit grant", hostapi.HandshakeRequest{HostAPI: hostapi.APIVersion, RequiredCapabilities: []string{hostapi.CapCardAnswer}}, hostapi.CodeNotSupported},
		{"required unknown", hostapi.HandshakeRequest{HostAPI: hostapi.APIVersion, RequiredCapabilities: []string{"future.capability.v9"}}, hostapi.CodeNotSupported},
		{"required ungranted", hostapi.HandshakeRequest{HostAPI: hostapi.APIVersion, RequiredCapabilities: []string{hostapi.CapExecutionStart}}, hostapi.CodePermissionDenied},
	}
	for _, c := range cases {
		raw, _ := json.Marshal(c.req)
		_, err := h.server.Call(ctx, hostapi.MethodHandshake, raw)
		if got := codeOf(t, err); got != c.want {
			t.Fatalf("%s: got %s want %s", c.name, got, c.want)
		}
	}
	for _, method := range hostapi.Catalog() {
		if !hostapi.IsBotMethod(method.Name) {
			continue
		}
		if status := h.client.Capability(method.Capability); status.Supported || status.Available || status.Permitted {
			t.Errorf("embedded advertised daemon-only capability: %+v", status)
		}
		if _, err := h.server.Call(ctx, method.Name, json.RawMessage(`{}`)); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Errorf("embedded did not refuse %s before body validation: %v", method.Name, err)
		}
	}
	// A newer minor of the same major is accepted.
	raw, _ := json.Marshal(hostapi.HandshakeRequest{HostAPI: fmt.Sprintf("%d.%d", hostapi.APIMajor, hostapi.APIMinor+1)})
	if _, err := h.server.Call(ctx, hostapi.MethodHandshake, raw); err != nil {
		t.Fatalf("newer minor refused: %v", err)
	}
	if _, err := hostclient.Dial(ctx, h.server, "c", "0", hostapi.CapReceiptsDurable); codeOf(t, err) != hostapi.CodeNotSupported {
		t.Fatalf("client required an HP-P2 capability: %v", err)
	}
}

func TestEmbeddedPinsFirstSuccessfulHandshake(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	server := h.newTransport(t)
	ctx := context.Background()
	handshake := func(offer string, required ...string) (hostapi.HandshakeResponse, error) {
		t.Helper()
		raw, _ := json.Marshal(hostapi.HandshakeRequest{HostAPI: offer, RequiredCapabilities: required})
		out, err := server.Call(ctx, hostapi.MethodHandshake, raw)
		if err != nil {
			return hostapi.HandshakeResponse{}, err
		}
		var response hostapi.HandshakeResponse
		if err := json.Unmarshal(out, &response); err != nil {
			t.Fatal(err)
		}
		return response, nil
	}
	if _, err := handshake("1.3", hostapi.CapQuarantineRestore); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("failed handshake: %v", err)
	}
	initial, err := handshake("1.0")
	if err != nil || initial.HostAPI != "1.1" {
		t.Fatalf("historical offer after failure: %+v %v", initial, err)
	}
	if _, err := handshake("1.3"); hostapi.CodeOf(err) != hostapi.CodeVersionIncompatible {
		t.Fatalf("upgrade of pinned transport: %v", err)
	}
	if _, err := server.Call(ctx, hostapi.MethodQuarantineList, json.RawMessage(`{}`)); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("newer call on pinned transport: %v", err)
	}
	again, err := handshake("1.1")
	if err != nil || again.HostAPI != "1.1" || again.CommandNamespace != initial.CommandNamespace {
		t.Fatalf("equivalent effective version: %+v %v", again, err)
	}
	if _, err := h.server.Call(ctx, hostapi.MethodHandshake, json.RawMessage(`{"clientName":"unified","hostApi":"1.2"}`)); hostapi.CodeOf(err) != hostapi.CodeVersionIncompatible {
		t.Fatalf("downgrade of pinned transport: %v", err)
	}
}

// A revoked grant is refused from the next call, and an open stream of it ends at its next item.
func TestRevokedGrantTakesEffectImmediately(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	s := h.session("revocation")
	ctx := context.Background()
	sub, err := h.client.SubscribeEvents(ctx, hostapi.SubscribeEventsRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	h.server.SetGrants([]string{hostapi.CapSessionsRead})
	if _, err := h.client.TaskState(ctx, s.SessionID); codeOf(t, err) != hostapi.CodePermissionDenied {
		t.Fatalf("revoked task state read: %v", err)
	}
	if _, err := h.client.GetSession(ctx, s.SessionID); err != nil {
		t.Fatalf("kept grant refused: %v", err)
	}
	// Produce events on the open stream (a run the host started directly): the stream refuses to
	// deliver them.
	if _, err := h.supervisor.Start(ctx, s.SessionID, runtime.AgentOptions{Policy: "read-only"}); err != nil {
		t.Fatal(err)
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		_, err := sub.Next(rctx)
		if err == nil {
			continue
		}
		if c := codeOf(t, err); c != hostapi.CodePermissionDenied {
			t.Fatalf("revoked stream ended with %s", c)
		}
		break
	}
}

// HP-G02/HP-G05: requests decode strictly. Unknown fields may carry a constraint the server would
// ignore, so they are refused; so are trailing data, oversize bodies and wrong method kinds.
func TestRequestsDecodeStrictly(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ws := wsScope(h)
	cases := []struct {
		name, method, body string
		want               hostapi.Code
	}{
		{"unknown field", hostapi.MethodListSessions, `{"scope":` + ws + `,"includeDeleted":true}`, hostapi.CodeInvalidArgument},
		{"unknown nested field", hostapi.MethodListSessions, `{"scope":{"workspaceId":"x","tenant":"y"}}`, hostapi.CodeInvalidArgument},
		{"trailing data", hostapi.MethodListSessions, `{"scope":` + ws + `}{}`, hostapi.CodeInvalidArgument},
		{"duplicate field", hostapi.MethodListSessions, `{"scope":` + ws + `,"limit":1,"limit":2}`, hostapi.CodeInvalidArgument},
		{"noncanonical field", hostapi.MethodListSessions, `{"Scope":` + ws + `}`, hostapi.CodeInvalidArgument},
		{"null object", hostapi.MethodListSessions, `null`, hostapi.CodeInvalidArgument},
		{"null field", hostapi.MethodListSessions, `{"scope":` + ws + `,"limit":null}`, hostapi.CodeInvalidArgument},
		{"required missing", hostapi.MethodListSessions, `{}`, hostapi.CodeInvalidArgument},
		{"wrong type", hostapi.MethodListSessions, `{"scope":` + ws + `,"limit":"ten"}`, hostapi.CodeInvalidArgument},
		{"not json", hostapi.MethodListSessions, `{"scope":`, hostapi.CodeInvalidArgument},
		{"client-claimed approver", hostapi.MethodApproveChecks, `{"scope":` + ws + `,"setDigest":"d","approvedBy":"team-decision"}`, hostapi.CodeInvalidArgument},
		{"client-claimed actor", hostapi.MethodApproveChecks, `{"scope":` + ws + `,"setDigest":"d","actor":"admin"}`, hostapi.CodeInvalidArgument},
		{"client-claimed trust", hostapi.MethodDescribeWorkspace, `{"scope":` + ws + `,"trusted":true}`, hostapi.CodeInvalidArgument},
		{"client-claimed metadata", hostapi.MethodCreateSession, `{"scope":` + ws + `,"goal":"g","metadata":{"subagent":{}}}`, hostapi.CodeInvalidArgument},
		{"client-claimed delegation", hostapi.MethodUpdateSessionUI, `{"scope":{"workspaceId":"x","sessionId":"s"},"delegation":"isolated"}`, hostapi.CodeInvalidArgument},
		{"stream via call", hostapi.MethodSubscribeEvents, `{}`, hostapi.CodeInvalidArgument},
		{"unknown method", "session.fork", `{}`, hostapi.CodeNotSupported},
		{"oversize", hostapi.MethodCreateSession, `{"scope":` + ws + `,"goal":"` + strings.Repeat("a", hostapi.MaxRequestBytes) + `"}`, hostapi.CodePayloadTooLarge},
	}
	for _, c := range cases {
		_, e := h.raw(c.method, c.body)
		if e == nil || e.Code != c.want {
			t.Fatalf("%s: got %v want %s", c.name, e, c.want)
		}
		if e.Code == hostapi.CodeInvalidArgument && strings.Contains(e.Message, "team-decision") {
			t.Fatalf("%s: the refusal echoes request content: %q", c.name, e.Message)
		}
	}
	if sessions, _ := h.engine.ListSessions(context.Background(), 10, 0); len(sessions) != 0 {
		t.Fatalf("a refused request reached Core: %d sessions", len(sessions))
	}
	if _, err := h.server.Stream(context.Background(), hostapi.MethodListSessions, json.RawMessage(`{}`)); codeOf(t, err) != hostapi.CodeInvalidArgument {
		t.Fatalf("query via stream: %v", err)
	}
}

// A scope names one workspace. Another workspace's id is NOT_FOUND for every scoped method: the server
// neither redirects nor reveals whether the session exists.
func TestScopeIsBoundToTheServedWorkspace(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	s := h.session("isolation")
	// Grant the new queries explicitly: the default Embedded grant set remains pre-1.5.
	h.server.SetGrants(hostapi.SupportedCapabilities())
	foreignWS := `{"workspaceId":"ws_00000000000000000000000000000000"}`
	foreignSess := `{"workspaceId":"ws_00000000000000000000000000000000","sessionId":"` + s.SessionID + `"}`
	foreignSubject := `{"scope":` + foreignSess + `,"parentId":"p","runId":"r","runEpoch":"1","subjectRevision":"sha256:` + strings.Repeat("b", 64) + `"`
	bodies := map[string]string{
		hostapi.MethodSessionConfirmMembership:     `{"scope":` + foreignWS + `,"sessionIds":["s"]}`,
		hostapi.MethodSessionContextWindow:         `{"scope":` + foreignSess + `}`,
		hostapi.MethodSessionContextGraph:          `{"scope":` + foreignSess + `,"includeExperience":false}`,
		hostapi.MethodVerificationGet:              `{"scope":` + foreignSess + `}`,
		hostapi.MethodRecoveryChildPlan:            `{"scope":` + foreignSess + `}`,
		hostapi.MethodRecoveryChildEffects:         foreignSubject + `}`,
		hostapi.MethodRecoveryChildInspections:     foreignSubject + `}`,
		hostapi.MethodRecoveryChildInspection:      foreignSubject + `,"recordId":"i"}`,
		hostapi.MethodRecoveryChildReadObservation: foreignSubject + `,"requestId":"q","toolCallId":"t"}`,
		hostapi.MethodRecoveryChildDecision:        `{"scope":` + foreignSess + `,"parentId":"p","command":{"commandNamespace":"ns","commandId":"c"}}`,
		hostapi.MethodDescribeWorkspace:            `{"scope":` + foreignWS + `}`,
		hostapi.MethodCreateSession:                `{"scope":` + foreignWS + `,"goal":"g"}`,
		hostapi.MethodListSessions:                 `{"scope":` + foreignWS + `}`,
		hostapi.MethodGetSession:                   `{"scope":` + foreignSess + `}`,
		hostapi.MethodSessionMessages:              `{"scope":` + foreignSess + `}`,
		hostapi.MethodUpdateSessionUI:              `{"scope":` + foreignSess + `,"title":"x"}`,
		hostapi.MethodListSessionRows:              `{"scope":` + foreignWS + `}`,
		hostapi.MethodGetSessionRow:                `{"scope":` + foreignSess + `}`,
		hostapi.MethodPatchPresentation:            `{"scope":` + foreignSess + `,"title":"x"}`,
		hostapi.MethodDeleteSession:                `{"scope":` + foreignSess + `}`,
		hostapi.MethodStartExecution:               `{"scope":` + foreignSess + `,"commandNamespace":"n","commandId":"c"}`,
		hostapi.MethodCancelExecution:              `{"scope":` + foreignSess + `}`,
		hostapi.MethodGetExecution:                 `{"scope":` + foreignSess + `}`,
		hostapi.MethodCommandReceipt:               `{"scope":` + foreignWS + `,"commandNamespace":"n","commandId":"c"}`,
		hostapi.MethodListJobs:                     `{"scope":` + foreignWS + `}`,
		hostapi.MethodGetJob:                       `{"scope":` + foreignWS + `,"jobId":"j"}`,
		hostapi.MethodJobOutput:                    `{"scope":` + foreignWS + `,"jobId":"j"}`,
		hostapi.MethodCancelJob:                    `{"scope":` + foreignWS + `,"jobId":"j"}`,
		hostapi.MethodTaskState:                    `{"scope":` + foreignSess + `}`,
		hostapi.MethodQueryEvents:                  `{"scope":` + foreignSess + `}`,
		hostapi.MethodToolCapabilities:             `{"scope":` + foreignWS + `}`,
		hostapi.MethodReadFile:                     `{"scope":` + foreignWS + `,"path":"README.md"}`,
		hostapi.MethodCheckApproval:                `{"scope":` + foreignWS + `}`,
		hostapi.MethodApproveChecks:                `{"scope":` + foreignWS + `,"setDigest":"d"}`,
		hostapi.MethodPlugins:                      `{"scope":` + foreignWS + `}`,
		hostapi.MethodSubagentTree:                 `{"scope":` + foreignSess + `}`,
		hostapi.MethodStopRun:                      `{"scope":` + foreignSess + `,"runId":"r"}`,
		hostapi.MethodPreviewStopSubtree:           `{"scope":` + foreignSess + `}`,
		hostapi.MethodStopSubtree:                  `{"scope":` + foreignSess + `,"targets":[{"sessionId":"s","runId":"r","sessionEpoch":"1"}]}`,
		hostapi.MethodStartIntent:                  `{"scope":` + foreignSess + `,"commandNamespace":"n","commandId":"c","mode":"non_interactive"}`,
		hostapi.MethodActiveRuns:                   `{"scope":` + foreignWS + `}`,
		hostapi.MethodEventsHistory:                `{"scope":` + foreignSess + `}`,
		hostapi.MethodEventsDetail:                 `{"scope":` + foreignSess + `,"eventId":"e"}`,
		hostapi.MethodApproveCurrentChecks:         `{"scope":` + foreignWS + `,"setDigest":"d","expectedEpoch":0,"expectedState":""}`,
		hostapi.MethodSessionChecks:                `{"scope":` + foreignSess + `}`,
		hostapi.MethodAcceptCheckResult:            `{"scope":` + foreignSess + `,"checkId":"c","expectedSpecDigest":"d","expectedApprovalEpoch":1,"expectedFingerprint":"t"}`,
		hostapi.MethodWorkflowSummary:              `{"scope":` + foreignSess + `}`,
		hostapi.MethodApproveWorkflowGate:          `{"scope":` + foreignSess + `,"workflowId":"w","actionId":"a","gateId":"g","expectedRevision":"tv0","expectedRunId":"","expectedRunEpoch":"0"}`,
		hostapi.MethodMessageViews:                 `{"scope":` + foreignSess + `}`,
		hostapi.MethodTaskView:                     `{"scope":` + foreignSess + `}`,
		hostapi.MethodTaskResult:                   `{"scope":` + foreignSess + `,"notificationId":"n"}`,
		hostapi.MethodToolPolicyGet:                `{"scope":` + foreignWS + `}`,
		hostapi.MethodToolPolicyUpdate:             `{"scope":` + foreignWS + `,"expectedRevision":0,"disabledToolIds":[]}`,
		hostapi.MethodQuarantineList:               `{"scope":` + foreignWS + `}`,
		hostapi.MethodQuarantineInspect:            `{"scope":` + foreignWS + `,"quarantineId":"qv-x"}`,
		hostapi.MethodQuarantineRestore:            `{"scope":` + foreignWS + `,"quarantineId":"qv-x"}`,
		hostapi.MethodWriteFileLeaseAcquire:        `{"scope":` + foreignWS + `,"path":"README.md"}`,
		hostapi.MethodWriteFileLeaseRenew:          `{"scope":` + foreignWS + `,"leaseId":"wlease_x"}`,
		hostapi.MethodWriteFileLeaseRelease:        `{"scope":` + foreignWS + `,"leaseId":"wlease_x"}`,
		hostapi.MethodWriteFileCAS:                 `{"scope":` + foreignWS + `,"path":"README.md","content":"x","createIfMissing":true}`,
		hostapi.MethodGitDiffPair:                  `{"scope":` + foreignWS + `,"path":"README.md","mode":"unstaged"}`,
		hostapi.MethodWP8SubagentsTreeDetail:       `{"scope":` + foreignSess + `}`,
		hostapi.MethodWP8PluginsCatalogInspect:     `{"scope":` + foreignWS + `}`,
		hostapi.MethodWP8ReadScoped:                `{"scope":` + foreignSess + `,"path":"README.md"}`,
		hostapi.MethodWP8ChecksSessionDetail:       `{"scope":` + foreignSess + `}`,
		hostapi.MethodWP8TaskContextView:           `{"scope":` + foreignSess + `}`,
		hostapi.MethodWP8EventsHistorySearch:       `{"scope":` + foreignSess + `,"search":"q"}`,
		hostapi.MethodWP8WorkspaceStorageHealth:    `{"scope":` + foreignWS + `}`,
		hostapi.MethodWP8HubView:                   `{"scope":` + foreignSess + `}`,
		hostapi.MethodWP8HubMessages:               `{"scope":` + foreignSess + `}`,
		hostapi.MethodWP8FilesInventory:            `{"scope":` + foreignWS + `,"operation":"list"}`,
		hostapi.MethodWP8FilesRevision:             `{"scope":` + foreignWS + `,"path":"README.md"}`,
		hostapi.MethodWP8FilesEditDiff:             `{"scope":` + foreignWS + `,"path":"README.md"}`,
		hostapi.MethodWP8GitStatus:                 `{"scope":` + foreignWS + `}`,
		hostapi.MethodGitHistory:                   `{"scope":` + foreignWS + `,"limit":10}`,
		hostapi.MethodGitCommitDetail:              `{"scope":` + foreignWS + `,"hash":"` + strings.Repeat("a", 40) + `"}`,
		hostapi.MethodWP8GitPatch:                  `{"scope":` + foreignWS + `,"staged":false}`,
		hostapi.MethodWP8WorktreesInspect:          `{"scope":` + foreignSess + `,"kind":"runtime"}`,
		hostapi.MethodWP8SkillsList:                `{"scope":` + foreignWS + `}`,
		hostapi.MethodWP8SkillsContent:             `{"scope":` + foreignWS + `,"catalogScope":"effective","skillScope":"project","source":"lumencortex","id":"demo","basis":"` + strings.Repeat("a", 64) + `"}`,
	}
	for _, m := range hostapi.Catalog() {
		if m.Kind == hostapi.KindStream || m.Name == hostapi.MethodHandshake {
			continue
		}
		// All 1.7 methods are daemon-only, even those that reuse a legacy Embedded grant.
		if m.Since == "1.7" || hostapi.IsDaemonOnlyCapability(m.Capability) {
			if _, e := h.raw(m.Name, `{}`); e == nil || e.Code != hostapi.CodeNotSupported {
				t.Fatalf("daemon-only %s on Embedded: %v, want NOT_SUPPORTED", m.Name, e)
			}
			continue
		}
		body, ok := bodies[m.Name]
		if !ok {
			t.Fatalf("catalog method %s has no isolation case", m.Name)
		}
		if _, e := h.raw(m.Name, body); e == nil || e.Code != hostapi.CodeNotFound {
			t.Fatalf("%s across workspaces: %v", m.Name, e)
		}
	}
	if _, err := h.server.Stream(context.Background(), hostapi.MethodSubscribeEvents, json.RawMessage(`{"scope":`+foreignSess+`}`)); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("subscribe across workspaces: %v", err)
	}
	// Still there, untouched.
	if v := must[hostapi.SessionView](t)(h.client.GetSession(context.Background(), s.SessionID)); v.Title != "" {
		t.Fatalf("a foreign-scoped update reached the session: %+v", v)
	}
}

// HP-G03: Core's typed errors map to stable codes by identity, and a refusal carries the code's fixed
// text, not Core's message (which can hold paths or provider content).
func TestCoreErrorsMapToStableCodesWithoutLeakingText(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := context.Background()
	if _, err := h.client.GetSession(ctx, "sess-missing"); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("missing session: %v", err)
	}
	for _, path := range []string{"../outside.txt", "/etc/hosts"} {
		_, err := h.client.ReadFile(ctx, hostapi.ReadFileRequest{Scope: h.client.Workspace(), Path: path})
		if codeOf(t, err) != hostapi.CodePermissionDenied {
			t.Fatalf("escape %s: %v", path, err)
		}
		if strings.Contains(err.Error(), "outside") || strings.Contains(err.Error(), "hosts") || strings.Contains(err.Error(), h.workspace) {
			t.Fatalf("the refusal leaks the path: %v", err)
		}
	}
	// The same refusal from Core directly is a path escape: the host did not invent a decision.
	if _, err := h.engine.ReadWorkspaceFile(ctx, "../outside.txt"); err == nil {
		t.Fatal("Core read a path outside the workspace")
	}
	if _, err := h.client.ReadFile(ctx, hostapi.ReadFileRequest{Scope: h.client.Workspace(), Path: "missing.txt"}); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := h.client.GetJob(ctx, hostapi.JobRequest{Scope: h.client.Workspace(), JobID: "job-missing"}); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("missing job: %v", err)
	}
	// Every code a client can receive is in the frozen table, with its retry class.
	for _, c := range hostapi.Codes() {
		if !c.Known() || c.DefaultRetry() == "" {
			t.Fatalf("code %s has no frozen retry class", c)
		}
	}
}

func TestSessionsThroughTheHostAreCoreSessions(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := context.Background()
	var ids []string
	for _, goal := range []string{"one", "two", "three"} {
		v := h.session(goal)
		_, info, err := h.engine.Session(ctx, v.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		if info.Goal != goal || string(v.Status) != info.Status || v.Kind != "thread" || !v.CreatedAt.Equal(info.CreatedAt) {
			t.Fatalf("view %+v differs from Core %+v", v, info)
		}
		ids = append(ids, v.SessionID)
	}
	// Paging covers every session exactly once, newest first, as Core lists them.
	direct, err := h.engine.ListSessions(ctx, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	var paged []string
	token := ""
	for {
		page := must[hostapi.SessionPage](t)(h.client.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 1, PageToken: token}))
		for _, s := range page.Sessions {
			paged = append(paged, s.SessionID)
		}
		if page.NextPageToken == "" {
			break
		}
		token = page.NextPageToken
	}
	if len(paged) != len(direct) {
		t.Fatalf("paged %v, Core %d", paged, len(direct))
	}
	for i := range direct {
		if paged[i] != direct[i].ID {
			t.Fatalf("page order %v differs from Core at %d", paged, i)
		}
	}
	if _, err := h.client.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), PageToken: "not-a-token"}); codeOf(t, err) != hostapi.CodeInvalidArgument {
		t.Fatalf("forged page token: %v", err)
	}
	// Presentation state goes through Core's UI patch.
	title, pinned := "Renamed", true
	v := must[hostapi.SessionView](t)(h.client.UpdateSessionUI(ctx, hostapi.UpdateSessionUIRequest{Scope: h.client.Session(ids[0]), Title: &title, Pinned: &pinned}))
	if v.Title != title || !v.Pinned {
		t.Fatalf("ui patch: %+v", v)
	}
	_, info, _ := h.engine.Session(ctx, ids[0])
	if !strings.Contains(string(info.Metadata), `"Renamed"`) {
		t.Fatalf("Core does not hold the patched title: %s", info.Metadata)
	}
	// The transcript is Core's page (a run writes it).
	h.settle(must[hostapi.CommandReceipt](t)(h.start(ids[0], "cmd-transcript")))
	page := must[hostapi.MessagePage](t)(h.client.Messages(ctx, hostapi.MessagesRequest{Scope: h.client.Session(ids[0])}))
	core, err := h.engine.MessagePage(ctx, ids[0], -1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != len(core.Messages) || len(page.Messages) == 0 {
		t.Fatalf("messages %d, Core %d", len(page.Messages), len(core.Messages))
	}
	for i, m := range page.Messages {
		if m.Seq != core.Messages[i].Seq || string(m.Content) != string(core.Messages[i].JSON) {
			t.Fatalf("message %d differs from Core", i)
		}
	}
	// Paging one row at a time walks the whole transcript backwards, every row once.
	var walked []int64
	before := int64(0)
	for {
		p := must[hostapi.MessagePage](t)(h.client.Messages(ctx, hostapi.MessagesRequest{Scope: h.client.Session(ids[0]), Before: before, Limit: 1}))
		for i := len(p.Messages) - 1; i >= 0; i-- {
			walked = append(walked, p.Messages[i].Seq)
		}
		if !p.HasMore {
			if p.NextBefore != 0 {
				t.Fatalf("last page NextBefore = %d", p.NextBefore)
			}
			break
		}
		if p.NextBefore < 1 {
			t.Fatalf("a page with more rows has NextBefore %d", p.NextBefore)
		}
		before = p.NextBefore
	}
	if len(walked) != len(core.Messages) || walked[0] != core.Messages[len(core.Messages)-1].Seq || walked[len(walked)-1] != core.Messages[0].Seq {
		t.Fatalf("walked %v, Core has %d rows", walked, len(core.Messages))
	}
	// Deletion is Core's deletion.
	res := must[hostapi.DeleteSessionResult](t)(h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(ids[1])}))
	if res.SessionID != ids[1] || res.WorktreeAction == "" {
		t.Fatalf("delete: %+v", res)
	}
	if _, _, err := h.engine.Session(ctx, ids[1]); err == nil {
		t.Fatal("Core still has the deleted session")
	}
	if _, err := h.client.GetSession(ctx, ids[1]); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("deleted session: %v", err)
	}
}

// HP-G23 at HP-P1: a command id admits at most one run in its namespace; the receipt reports the run
// Core's Start transaction committed and settles from the durable session row.
func TestStartExecutionIsAdmittedOnceAndSettlesFromCoreState(t *testing.T) {
	h := newHarness(t, answer("all done"), harnessOptions{})
	ctx := context.Background()
	s := h.session("run once")
	r, err := h.start(s.SessionID, "cmd-1")
	if err != nil {
		t.Fatal(err)
	}
	if r.Phase == hostapi.PhaseRejected || r.RunID == "" || r.SessionID != s.SessionID || r.Durability != hostapi.ReceiptDurabilityProcess {
		t.Fatalf("receipt: %+v", r)
	}
	settled := h.settle(r)
	if settled.Outcome != hostapi.OutcomeSucceeded || settled.RunID != r.RunID {
		t.Fatalf("settled: %+v", settled)
	}
	id, err := h.engine.RunIdentity(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if id.RunID != r.RunID || id.Status != "completed" {
		t.Fatalf("Core run identity %+v, receipt %+v", id, r)
	}
	v := must[hostapi.SessionView](t)(h.client.GetSession(ctx, s.SessionID))
	if v.Final == nil || *v.Final != "all done" || v.Status != hostapi.SessionCompleted {
		t.Fatalf("session after run: %+v", v)
	}
	calls := h.provider.calls.Load()

	// The same command again: the same receipt, no second run.
	again, err := h.start(s.SessionID, "cmd-1")
	if err != nil || again.RunID != r.RunID || again.Phase != hostapi.PhaseSettled {
		t.Fatalf("duplicate: %+v %v", again, err)
	}
	if h.provider.calls.Load() != calls {
		t.Fatal("a duplicate command reached the model")
	}
	// The same id with another intent conflicts; a namespace this server does not hold is never
	// executed, whatever its id.
	_, err = h.client.StartExecution(ctx, hostapi.StartExecutionRequest{CommandNamespace: r.CommandNamespace, CommandID: "cmd-1", Scope: h.client.Session(s.SessionID), Input: "different"})
	if codeOf(t, err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("conflicting intent: %v", err)
	}
	_, err = h.client.StartExecution(ctx, hostapi.StartExecutionRequest{CommandNamespace: "cmd_other_1", CommandID: "cmd-9", Scope: h.client.Session(s.SessionID)})
	var he *hostapi.Error
	if !errors.As(err, &he) || he.Code != hostapi.CodeReconciliationRequired || he.Retry != hostapi.CodeReconciliationRequired.DefaultRetry() {
		t.Fatalf("foreign namespace: %v", err)
	}
	if _, err := h.client.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: h.client.Workspace(), CommandNamespace: r.CommandNamespace, CommandID: "never-sent"}); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("unknown command: %v", err)
	}
	if h.provider.calls.Load() != calls {
		t.Fatal("a refused command reached the model")
	}
	if id2, _ := h.engine.RunIdentity(ctx, s.SessionID); id2.Epoch != id.Epoch {
		t.Fatalf("a refused command advanced the run epoch: %d -> %d", id.Epoch, id2.Epoch)
	}
}

func TestConcurrentDuplicateStartsAdmitOneRun(t *testing.T) {
	h := newHarness(t, answer("once"), harnessOptions{})
	s := h.session("concurrent duplicates")
	var wg sync.WaitGroup
	receipts := make([]hostapi.CommandReceipt, 8)
	errs := make([]error, 8)
	for i := range receipts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			receipts[i], errs[i] = h.start(s.SessionID, "cmd-dup")
		}(i)
	}
	wg.Wait()
	for i := range receipts {
		if errs[i] != nil || receipts[i].RunID != receipts[0].RunID || receipts[i].RunID == "" {
			t.Fatalf("receipt %d: %+v %v (first %+v)", i, receipts[i], errs[i], receipts[0])
		}
	}
	h.settle(receipts[0])
	if n := h.provider.calls.Load(); n != 1 {
		t.Fatalf("model calls = %d, want one run of one step", n)
	}
	id, _ := h.engine.RunIdentity(context.Background(), s.SessionID)
	if id.Epoch != 1 {
		t.Fatalf("run epoch = %d, want exactly one Start", id.Epoch)
	}
}

// A rejected start admitted nothing; its receipt records the refusal and the command is not retried
// under the same id.
func TestRejectedStartIsReceiptedAndNeverRetried(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := context.Background()
	s := h.session("rejected")
	req := hostapi.StartExecutionRequest{CommandNamespace: h.client.Handshake().CommandNamespace, CommandID: "cmd-bad", Scope: h.client.Session(s.SessionID), AgentID: "no-such-agent"}
	_, err := h.client.StartExecution(ctx, req)
	first := codeOf(t, err)
	if first != hostapi.CodeInvalidArgument {
		t.Fatalf("unknown agent: %v", err)
	}
	r := must[hostapi.CommandReceipt](t)(h.client.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: h.client.Session(s.SessionID), CommandNamespace: req.CommandNamespace, CommandID: req.CommandID}))
	if r.Phase != hostapi.PhaseRejected || r.Error == nil || r.Error.Code != first || r.RunID != "" {
		t.Fatalf("rejected receipt: %+v", r)
	}
	if _, err := h.client.StartExecution(ctx, req); codeOf(t, err) != first {
		t.Fatalf("repeat of a rejected command: %v", err)
	}
	if id, _ := h.engine.RunIdentity(ctx, s.SessionID); id.RunID != "" || h.provider.calls.Load() != 0 {
		t.Fatalf("a rejected start ran: %+v", id)
	}
	// Direct Core refuses the same start the same way: the host did not add a rule.
	if _, err := h.supervisor.Start(ctx, s.SessionID, runtime.AgentOptions{Agent: "no-such-agent"}); !errors.Is(err, runtime.ErrUnknownAgent) {
		t.Fatalf("Core accepted the agent the host refused: %v", err)
	}
}

// A cancel names the run the client saw: a different current run is STALE_EPOCH and keeps running.
// The run ends as Core ends a host cancel, and the receipt settles cancelled from the durable row.
func TestCancelIsBoundToTheRunAndSettlesCancelled(t *testing.T) {
	p, started, release := blocking()
	defer close(release)
	h := newHarness(t, p, harnessOptions{})
	ctx := context.Background()
	s := h.session("cancel me")
	r, err := h.start(s.SessionID, "cmd-c")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	run := must[hostapi.RunView](t)(h.client.GetExecution(ctx, s.SessionID))
	if !run.ActiveHere || run.RunID != r.RunID || run.Status != hostapi.SessionRunning || run.SessionEpoch != "1" {
		t.Fatalf("running view: %+v", run)
	}
	_, err = h.client.CancelExecution(ctx, hostapi.CancelExecutionRequest{Scope: h.client.Session(s.SessionID), Preconditions: hostapi.Preconditions{RunID: "run-earlier"}})
	if codeOf(t, err) != hostapi.CodeStaleEpoch {
		t.Fatalf("stale cancel: %v", err)
	}
	if !h.supervisor.Active(s.SessionID) {
		t.Fatal("a stale cancel stopped the current run")
	}
	res := must[hostapi.CancelExecutionResult](t)(h.client.CancelExecution(ctx, hostapi.CancelExecutionRequest{Scope: h.client.Session(s.SessionID), Preconditions: hostapi.Preconditions{RunID: r.RunID}}))
	if !res.Requested || res.RunID != r.RunID {
		t.Fatalf("cancel: %+v", res)
	}
	settled := h.settle(r)
	if settled.Outcome != hostapi.OutcomeCancelled {
		t.Fatalf("cancelled run settled as %+v", settled)
	}
	id, _ := h.engine.RunIdentity(ctx, s.SessionID)
	if id.Status != "interrupted" || id.RunID != r.RunID {
		t.Fatalf("Core state after cancel: %+v", id)
	}
	// Cancelling an ended run asks nothing and is not stale.
	res = must[hostapi.CancelExecutionResult](t)(h.client.CancelExecution(ctx, hostapi.CancelExecutionRequest{Scope: h.client.Session(s.SessionID), Preconditions: hostapi.Preconditions{RunID: r.RunID}}))
	if res.Requested {
		t.Fatalf("cancel of an ended run: %+v", res)
	}
}

// Closing the Embedded server ends its calls and streams but not the runs: they belong to the
// supervisor, and end when the host process closes it. The adapter promises no detached execution.
func TestClosingTheAdapterDrainsCallsButRunsEndWithTheirSupervisor(t *testing.T) {
	p, started, release := blocking()
	defer close(release)
	h := newHarness(t, p, harnessOptions{})
	ctx := context.Background()
	s := h.session("drain")
	sub, err := h.client.SubscribeEvents(ctx, hostapi.SubscribeEventsRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	r, err := h.start(s.SessionID, "cmd-d")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	h.server.Close()
	if _, err := h.client.GetSession(ctx, s.SessionID); codeOf(t, err) != hostapi.CodeServerDraining {
		t.Fatalf("call after close: %v", err)
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		if _, err := sub.Next(rctx); err != nil {
			if c := codeOf(t, err); c != hostapi.CodeServerDraining && c != hostapi.CodeCancelled {
				t.Fatalf("stream after close: %s", c)
			}
			break
		}
	}
	if !h.supervisor.Active(s.SessionID) {
		t.Fatal("closing the adapter stopped a run")
	}
	h.supervisor.Close()
	id, _ := h.engine.RunIdentity(ctx, s.SessionID)
	if id.RunID != r.RunID || id.Status == "running" || id.Status == "completed" {
		t.Fatalf("the run outlived its supervisor or claims success: %+v", id)
	}
}

func TestJobsThroughTheHostAreCoreJobs(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := context.Background()
	a, b := h.session("jobs a"), h.session("jobs b")
	job, err := h.engine.SubmitJob(ctx, runtime.JobRequest{SessionID: a.SessionID, Command: "printf hello; sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	page := must[hostapi.JobPage](t)(h.client.ListJobs(ctx, hostapi.ListJobsRequest{Scope: h.client.Session(a.SessionID)}))
	if len(page.Jobs) != 1 || page.Jobs[0].JobID != job.ID || page.Jobs[0].Source != job.Source {
		t.Fatalf("jobs of a: %+v", page)
	}
	if other := must[hostapi.JobPage](t)(h.client.ListJobs(ctx, hostapi.ListJobsRequest{Scope: h.client.Session(b.SessionID)})); len(other.Jobs) != 0 {
		t.Fatalf("jobs of b list a's job: %+v", other)
	}
	if _, err := h.client.GetJob(ctx, hostapi.JobRequest{Scope: h.client.Session(b.SessionID), JobID: job.ID}); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("a's job through b's scope: %v", err)
	}
	if _, err := h.client.ListJobs(ctx, hostapi.ListJobsRequest{Scope: h.client.Workspace(), States: []hostapi.JobState{"paused"}}); codeOf(t, err) != hostapi.CodeInvalidArgument {
		t.Fatalf("unknown state filter: %v", err)
	}
	// Wait until it runs, so cancellation stops a live process.
	deadline := time.Now().Add(10 * time.Second)
	for {
		v := must[hostapi.JobView](t)(h.client.GetJob(ctx, hostapi.JobRequest{Scope: h.client.Workspace(), JobID: job.ID}))
		if v.State == hostapi.JobRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job never ran: %+v", v)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancelled := must[hostapi.JobView](t)(h.client.CancelJob(ctx, hostapi.JobRequest{Scope: h.client.Session(a.SessionID), JobID: job.ID}))
	for !hostapi.JobState(cancelled.State).Known() || cancelled.State.Active() {
		if time.Now().After(deadline) {
			t.Fatalf("job never ended: %+v", cancelled)
		}
		time.Sleep(10 * time.Millisecond)
		cancelled = must[hostapi.JobView](t)(h.client.GetJob(ctx, hostapi.JobRequest{Scope: h.client.Workspace(), JobID: job.ID}))
	}
	direct, err := h.engine.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(cancelled.State) != direct.State || cancelled.State != hostapi.JobCancelled {
		t.Fatalf("host %s, Core %s", cancelled.State, direct.State)
	}
	out := must[hostapi.JobOutputView](t)(h.client.JobOutput(ctx, hostapi.JobRequest{Scope: h.client.Workspace(), JobID: job.ID}))
	core, err := h.engine.JobOutput(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if out.Stdout.Head != core.Stdout.Head || out.Stdout.Total != core.Stdout.Total {
		t.Fatalf("output %+v, Core %+v", out.Stdout, core.Stdout)
	}
}

func TestTaskStateAndReadOnlyViewsMatchCore(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := context.Background()
	s := h.session("views")
	ts := must[hostapi.TaskStateView](t)(h.client.TaskState(ctx, s.SessionID))
	core, err := h.engine.TaskState(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := json.Marshal(core.State)
	if string(ts.State) != string(state) || ts.PendingEdits != core.PendingEdits || ts.Revision == "" {
		t.Fatalf("task state %+v, Core %+v", ts, core)
	}
	f := must[hostapi.FileView](t)(h.client.ReadFile(ctx, hostapi.ReadFileRequest{Scope: h.client.Session(s.SessionID), Path: "README.md"}))
	cf, err := h.engine.ReadWorkspaceFile(ctx, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	if f.Content != cf.Content || f.Revision != cf.Revision || f.Content != "hello host\n" {
		t.Fatalf("file %+v, Core %+v", f, cf)
	}
	tools := must[hostapi.ToolCapabilityList](t)(h.client.ToolCapabilities(ctx, hostapi.ToolCapabilitiesRequest{Scope: h.client.Workspace()}))
	coreTools, err := h.engine.Capabilities(ctx, runtime.CapabilityQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != len(coreTools) || len(tools.Tools) == 0 {
		t.Fatalf("tools %d, Core %d", len(tools.Tools), len(coreTools))
	}
	for i, tc := range tools.Tools {
		c := coreTools[i]
		if tc.ToolID != c.ToolID || tc.Permitted != c.Enabled || tc.Available != (c.Availability.State == runtime.AvailabilityAvailable) {
			t.Fatalf("tool %d %+v, Core %+v", i, tc, c)
		}
	}
	plugins := must[hostapi.PluginCatalogView](t)(h.client.Plugins(ctx))
	if len(plugins.Plugins) != len(h.engine.Plugins().Plugins) {
		t.Fatalf("plugins %d, Core %d", len(plugins.Plugins), len(h.engine.Plugins().Plugins))
	}
	tree := must[hostapi.SubagentTree](t)(h.client.SubagentTree(ctx, s.SessionID))
	if tree.Nodes == nil || len(tree.Nodes) != 0 {
		t.Fatalf("subagent tree of a fresh session: %+v", tree)
	}
}

func TestDescribeActivityDoesNotChangeWorkspaceAuthority(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{grants: []string{hostapi.CapWorkspace, hostapi.CapSessionsRead, hostapi.CapSessionsWrite, hostapi.CapActiveRuns}})
	ctx := t.Context()
	before := must[hostapi.WorkspaceView](t)(h.client.DescribeWorkspace(ctx))
	must[hostapi.SessionView](t)(h.client.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: h.client.Workspace(), Goal: "changed"}))
	after := must[hostapi.WorkspaceView](t)(h.client.DescribeWorkspace(ctx))
	if before.ResourceRevision == "" || before.ResourceRevision != after.ResourceRevision || before.StateRevision == "" || after.StateRevision == "" || before.StateRevision == after.StateRevision {
		t.Fatalf("authority and polling tokens not independent: %+v -> %+v", before, after)
	}
	limited := newHarness(t, nil, harnessOptions{grants: []string{hostapi.CapWorkspace}})
	if view := must[hostapi.WorkspaceView](t)(limited.client.DescribeWorkspace(ctx)); view.StateRevision != "" {
		t.Fatal("activity leaked to a workspace-only principal")
	}
}

// Trust is Core's reading of the configuration; the adapter only reports it, and an untrusted
// workspace stays untrusted whatever a client sends (strict decoding has no trust field).
func TestWorkspaceTrustIsReportedNotGranted(t *testing.T) {
	untrusted := newHarness(t, nil, harnessOptions{})
	if ws := must[hostapi.WorkspaceView](t)(untrusted.client.DescribeWorkspace(context.Background())); ws.Trusted {
		t.Fatalf("untrusted workspace reported trusted: %+v", ws)
	}
	trusted := newHarness(t, nil, harnessOptions{trusted: true})
	if ws := must[hostapi.WorkspaceView](t)(trusted.client.DescribeWorkspace(context.Background())); !ws.Trusted {
		t.Fatalf("trusted workspace reported untrusted: %+v", ws)
	}
}

// An approval through the host is the user's, recorded with the configured principal as actor, and
// bound to the set digest Core computes now.
func TestApprovalRecordsThePrincipalAndCoreRechecksTheDigest(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{trusted: true, git: true, checks: `{"gate": {"kind": "test", "command": "true"}}`})
	ctx := context.Background()
	st := must[hostapi.CheckApprovalView](t)(h.client.CheckApproval(ctx))
	if st.Approved || st.SetDigest == "" || len(st.Checks) != 1 || st.Checks[0].ID != "gate" {
		t.Fatalf("before approval: %+v", st)
	}
	if _, err := h.client.ApproveChecks(ctx, hostapi.ApproveChecksRequest{Scope: h.client.Workspace(), SetDigest: "stale-digest"}); codeOf(t, err) != hostapi.CodePreconditionFailed {
		t.Fatalf("stale digest: %v", err)
	}
	after := must[hostapi.CheckApprovalView](t)(h.client.ApproveChecks(ctx, hostapi.ApproveChecksRequest{Scope: h.client.Workspace(), SetDigest: st.SetDigest, DecisionRef: "ticket-1"}))
	if !after.Approved {
		t.Fatalf("after approval: %+v", after)
	}
	core, err := h.engine.CheckApprovalState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !core.Approved || core.Previous == nil || core.Previous.Actor != "desktop-test" || core.Previous.ApprovedBy != "user" || core.Previous.DecisionRef != "ticket-1" {
		t.Fatalf("Core approval record: %+v", core.Previous)
	}
}

func TestNewEmbeddedRefusesAnIncompleteConfiguration(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	for _, cfg := range []host.Config{
		{Supervisor: h.supervisor, Principal: host.Principal{Name: "p"}},
		{Engine: h.engine, Principal: host.Principal{Name: "p"}},
		{Engine: h.engine, Supervisor: h.supervisor},
		{Engine: h.engine, Supervisor: h.supervisor, Principal: host.Principal{Name: strings.Repeat("p", 41)}},
	} {
		if _, err := host.NewEmbedded(cfg); err == nil {
			t.Fatalf("accepted %+v", cfg)
		}
	}
}

func ptr[T any](v T) *T { return &v }

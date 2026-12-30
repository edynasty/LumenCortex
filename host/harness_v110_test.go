package host

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestHarnessPreflightRejectsForgedAndLegacyRequests(t *testing.T) {
	ctx := t.Context()
	grants := hostapi.SupportedCapabilities()
	gate := NewGrantGate(grants, nil)
	meta := &hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "p"}
	const answer = `{"scope":{"workspaceId":"ws","sessionId":"s"},"runId":"r","permissionId":"p","optionId":"once"}`
	for _, tc := range []struct {
		method, body string
		meta         *hostapi.IPCCommandMeta
		minor        int
		code         hostapi.Code
	}{
		{hostapi.MethodProbeHarness, `{"scope":{"workspaceId":"ws"},"harness":"agy","args":["acp"]}`, nil, 10, hostapi.CodeInvalidArgument},
		{hostapi.MethodProbeHarness, `{"scope":{"workspaceId":"ws"},"harness":"/bin/sh"}`, nil, 10, hostapi.CodeInvalidArgument},
		{hostapi.MethodProbeHarness, `{"scope":{"workspaceId":"ws"},"harness":"agy","settings":[{"id":"model","value":"x","env":"bad"}]}`, nil, 10, hostapi.CodeInvalidArgument},
		{hostapi.MethodListHarnesses, `{"scope":{"workspaceId":"ws"}}`, nil, 11, hostapi.CodeNotSupported},
		{hostapi.MethodListHarnesses, `{"scope":{"workspaceId":"ws"}}`, meta, 12, hostapi.CodeInvalidArgument},
		{hostapi.MethodListHarnesses, `{"scope":{"workspaceId":"ws","sessionId":"s"}}`, nil, 12, hostapi.CodeInvalidArgument},
		{hostapi.MethodListHarnesses, `{"scope":{"workspaceId":"ws"},"path":"other"}`, nil, 12, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":"ws"},"refresh":"all"}`, nil, 18, hostapi.CodeNotSupported},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":"ws"}}`, meta, 19, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":""}}`, nil, 19, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":"ws","sessionId":"s"}}`, nil, 19, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":"ws"},"refresh":"ALL"}`, nil, 19, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":"ws"},"refresh":null}`, nil, 19, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":"ws"},"refresh":"","refresh":"all"}`, nil, 19, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessCatalog, `{"scope":{"workspaceId":"ws"},"path":"other"}`, nil, 19, hostapi.CodeInvalidArgument},
		{hostapi.MethodProbeHarness, `{"scope":{"workspaceId":"ws"},"harness":"opencode"}`, nil, 11, hostapi.CodeNotSupported},
		{hostapi.MethodProbeHarness, `{"scope":{"workspaceId":"ws"},"harness":"lcx"}`, nil, 12, hostapi.CodeInvalidArgument},
		{hostapi.MethodSessionCreateWithContext, `{"scope":{"workspaceId":"ws"},"goal":"review","attachmentId":"a","harness":"custom"}`, meta, 10, hostapi.CodeNotSupported},
		{hostapi.MethodHarnessState, `{"scope":{"workspaceId":"ws"}}`, nil, 10, hostapi.CodeInvalidArgument},
		{hostapi.MethodHarnessState, `{"scope":{"workspaceId":"ws","sessionId":"s"}}`, meta, 10, hostapi.CodeInvalidArgument},
		{hostapi.MethodAnswerHarnessPermission, answer, nil, 10, hostapi.CodeInvalidArgument},
		{hostapi.MethodAnswerHarnessPermission, answer, &hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "q"}, 10, hostapi.CodeInvalidArgument},
		{hostapi.MethodAnswerHarnessPermission, answer, meta, 9, hostapi.CodeNotSupported},
		{hostapi.MethodSessionCreateWithContext, `{"scope":{"workspaceId":"ws"},"goal":"review","attachmentId":"a","harness":""}`, meta, 9, hostapi.CodeNotSupported},
	} {
		if _, err := PreflightP4(ctx, tc.minor, gate, tc.method, json.RawMessage(tc.body), tc.meta); hostapi.CodeOf(err) != tc.code {
			t.Errorf("1.%d %s: %s, got %v", tc.minor, tc.method, tc.body, err)
		}
	}
	for _, missing := range []string{hostapi.CapExternalHarness, hostapi.CapWorkspace, hostapi.CapDaemonDetach} {
		gate.SetGrants(slices.DeleteFunc(slices.Clone(grants), func(name string) bool { return name == missing }))
		if _, err := PreflightP4(ctx, 12, gate, hostapi.MethodListHarnesses, json.RawMessage(`{"scope":{"workspaceId":"ws"}}`), nil); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("registry without %s: %v", missing, err)
		}
		if _, err := PreflightP4(ctx, 19, gate, hostapi.MethodHarnessCatalog, json.RawMessage(`{"scope":{"workspaceId":"ws"}}`), nil); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("cache without %s: %v", missing, err)
		}
	}
	for _, missing := range []string{hostapi.CapExternalHarness, hostapi.CapMessageViews, hostapi.CapExecutionIntent, hostapi.CapSessionsRead} {
		reduced := slices.DeleteFunc(slices.Clone(grants), func(name string) bool { return name == missing })
		gate.SetGrants(reduced)
		if _, err := PreflightP4(ctx, 10, gate, hostapi.MethodAnswerHarnessPermission, json.RawMessage(answer), meta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("permission without %s: %v", missing, err)
		}
	}
}

func TestHarnessCatalogQuiesceOnlyBlocksDiscovery(t *testing.T) {
	f := newP4Fixture(t, false)
	cc := f.cc("")
	cc.HostAPIMinor = 19
	f.facade.SetQuiescing(true)
	for _, refresh := range []string{"stale", "all", ""} {
		request := hostapi.HarnessCatalogRequest{Scope: f.scope(), Refresh: refresh}
		raw, err := f.facade.Call(t.Context(), cc, hostapi.MethodHarnessCatalog, mustJSON(t, request))
		if refresh == "" {
			if err != nil || string(raw) != `{"entries":[]}` {
				t.Fatalf("untrusted passive catalog during quiesce: %s, %v", raw, err)
			}
		} else if hostapi.CodeOf(err) != hostapi.CodeServerDraining || f.facade.Mutating() {
			t.Fatalf("quiesce admitted %s discovery or retained a launch: %v", refresh, err)
		}
	}
}

func TestHarnessRowPreservesOnlyExternalFailureCategories(t *testing.T) {
	for _, kind := range []string{"auth_required", "setup_required", "untrusted", "missing", "protocol_error", "refusal", "resume_unsupported", "output_limit"} {
		info := runtime.SessionInfo{Harness: "sample-agent", Status: "failed", Error: json.RawMessage(`{"kind":"` + kind + `","message":"private diagnostic"}`)}
		if row := sessionRow(info); row.Cause == nil || row.Cause.Kind != kind || row.Session.ErrorKind != kind {
			t.Fatalf("lost %q on reconnect: %+v", kind, row)
		}
		if kind == "output_limit" { // Also a native run failure.
			continue
		}
		info.Harness = "lcx"
		if row := sessionRow(info); row.Cause != nil || row.Session.ErrorKind != "" {
			t.Fatalf("external-only diagnosis on native row: %+v", row)
		}
	}
}

func TestHarnessRowDoesNotClaimNativeSettingsOrUsage(t *testing.T) {
	info := runtime.SessionInfo{Harness: "other-agent", Provider: "provider", Model: "model", ModelRef: "provider/model", Agent: "agent", Usage: json.RawMessage(`{"requests":1}`)}
	row := sessionRow(info)
	if row.Session.Harness != info.Harness || row.Session.AgentID != "" || row.Session.ModelRef != "" || row.Delegation != "" || row.Provider != "" || row.Model != "" || row.Usage != nil {
		t.Fatalf("external session claims native controls: %+v", row)
	}
}

func TestHarnessProjectionClearsLiveDataAndNegotiatesPersistentPermissions(t *testing.T) {
	v := runtime.HarnessView{Harness: "agy", Status: "running", RunID: "r", Thought: "summary", Text: "partial", Settings: []runtime.HarnessSetting{{ID: "model", Value: "b"}}, Permission: &runtime.HarnessPermission{ID: "p", Options: []runtime.HarnessPermissionOption{{Kind: "allow_always", OptionID: "persist"}, {Kind: "allow_once", OptionID: "once"}, {Kind: "reject_always", OptionID: "never"}, {Kind: "unknown", OptionID: "future"}}}}
	live := publicHarnessView(v)
	if live.Text != "partial" || live.Thought != "summary" || live.Permission == nil || len(live.Permission.Options) != 3 || live.Permission.Options[0].OptionID != "persist" || live.Permission.Options[2].OptionID != "never" || len(live.Settings) != 1 || live.Settings[0].Value != "b" {
		t.Fatalf("live projection: %+v", live)
	}
	for _, minor := range []int{10, 11} {
		raw, err := ProjectResponse(minor, hostapi.MethodHarnessState, mustJSON(t, live))
		var old hostapi.HarnessView
		if err != nil || json.Unmarshal(raw, &old) != nil || old.Settings != nil || old.Permission == nil || len(old.Permission.Options) != 1 || old.Permission.Options[0].OptionID != "once" {
			t.Fatalf("1.%d live projection: %s %v", minor, raw, err)
		}
	}
	for _, status := range []string{"completed", "failed", "interrupted", "idle", "unknown"} {
		v.Status = status
		if got := publicHarnessView(v); got.Text != "" || got.Thought != "" || got.Permission != nil || !slices.Equal(got.Settings, live.Settings) {
			t.Fatalf("leaked ephemeral data: %+v", got)
		}
	}
}

func TestLegacyExecutorDeletionAndWorktreeAccess(t *testing.T) {
	ctx := t.Context()
	f := newP4Fixture(t, true)
	s, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "protected", Harness: "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = s.ID
	for method, req := range map[string]any{
		hostapi.MethodWorktreesAttach: hostapi.WorktreesAttachRequest{Scope: scope, AttachmentID: f.attachment},
		hostapi.MethodWorktreesApply:  hostapi.WorktreesApplyRequest{Scope: scope, AttachmentID: f.attachment},
		hostapi.MethodWorktreesRemove: hostapi.WorktreesRemoveRequest{Scope: scope, AttachmentID: f.attachment, Expect: hostapi.WorktreeExpectation{RuntimeKind: runtime.RuntimeLocal}},
	} {
		cc := f.cc(method)
		cc.HostAPIMinor = 11
		if _, err := f.facade.Call(ctx, cc, method, mustJSON(t, req)); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("1.11 %s: %v", method, err)
		}
	}
	cc := &CallContext{Gate: f.gate, TransportKind: hostapi.TransportEmbedded, AllowEmbeddedLegacy: true, HostAPIMinor: 11}
	request := mustJSON(t, hostapi.DeleteSessionRequest{Scope: scope})
	if _, err := f.facade.Call(ctx, cc, hostapi.MethodDeleteSession, request); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.11 embedded delete: %v", err)
	}
	cc.HostAPIMinor = 12
	if _, err := f.facade.Call(ctx, cc, hostapi.MethodDeleteSession, request); err != nil {
		t.Fatalf("1.12 embedded delete: %v", err)
	}
}

func TestHarnessOversizedCatalogNeverStrandsPermission(t *testing.T) {
	view := hostapi.HarnessView{Harness: "custom", Status: "running", RunID: "r", Settings: []hostapi.HarnessSetting{{ID: "model", Value: "b"}}, Permission: &hostapi.HarnessPermission{ID: "p", Options: []hostapi.HarnessPermissionOption{{Kind: "allow_once", OptionID: "ok"}}}}
	choices := make([]hostapi.HarnessChoice, 1024)
	name := strings.Repeat("<", 700) // expands sixfold under encoding/json
	for i := range choices {
		choices[i] = hostapi.HarnessChoice{Value: string(rune(1024 + i)), Name: name}
	}
	view.ConfigOptions = []hostapi.HarnessOption{{ID: "model", Options: choices}}
	f := &WorkspaceFacade{}
	for _, method := range []string{hostapi.MethodHarnessState, hostapi.MethodAnswerHarnessPermission} {
		raw, err := f.encodeChecked(method, view)
		var got hostapi.HarnessView
		if err != nil || json.Unmarshal(raw, &got) != nil || len(got.ConfigOptions) != 0 || got.Permission == nil || got.Permission.ID != "p" || len(got.Permission.Options) != 1 || !slices.Equal(got.Settings, view.Settings) {
			t.Fatalf("%s lost live data: %v", method, err)
		}
	}
	if _, err := f.encodeChecked(hostapi.MethodProbeHarness, view); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("oversized discovery must not return a partial catalog: %v", err)
	}
}

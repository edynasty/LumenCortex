package host

import (
	"encoding/json"
	"slices"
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
	for _, missing := range []string{hostapi.CapExternalHarness, hostapi.CapMessageViews, hostapi.CapExecutionIntent, hostapi.CapSessionsRead} {
		reduced := slices.DeleteFunc(slices.Clone(grants), func(name string) bool { return name == missing })
		gate.SetGrants(reduced)
		if _, err := PreflightP4(ctx, 10, gate, hostapi.MethodAnswerHarnessPermission, json.RawMessage(answer), meta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("permission without %s: %v", missing, err)
		}
	}
}

func TestHarnessRowPreservesOnlyExternalFailureCategories(t *testing.T) {
	for _, kind := range []string{"auth_required", "setup_required", "untrusted", "missing", "protocol_error"} {
		info := runtime.SessionInfo{Harness: "omp", Status: "failed", Error: json.RawMessage(`{"kind":"` + kind + `","message":"private diagnostic"}`)}
		if row := sessionRow(info); row.Cause == nil || row.Cause.Kind != kind || row.Session.ErrorKind != kind {
			t.Fatalf("lost %q on reconnect: %+v", kind, row)
		}
		info.Harness = "lcx"
		if row := sessionRow(info); row.Cause != nil || row.Session.ErrorKind != "" {
			t.Fatalf("external-only diagnosis on native row: %+v", row)
		}
	}
}

func TestHarnessProjectionClearsLiveDataAndPersistentPermissions(t *testing.T) {
	v := runtime.HarnessView{Harness: "agy", Status: "running", RunID: "r", Thought: "summary", Text: "partial", Permission: &runtime.HarnessPermission{ID: "p", Options: []runtime.HarnessPermissionOption{{Kind: "allow_always", OptionID: "persist"}, {Kind: "allow_once", OptionID: "once"}}}}
	live := publicHarnessView(v)
	if live.Text != "partial" || live.Thought != "summary" || live.Permission == nil || len(live.Permission.Options) != 1 || live.Permission.Options[0].OptionID != "once" {
		t.Fatalf("live projection: %+v", live)
	}
	for _, status := range []string{"completed", "failed", "interrupted", "idle", "unknown"} {
		v.Status = status
		if got := publicHarnessView(v); got.Text != "" || got.Thought != "" || got.Permission != nil {
			t.Fatalf("leaked ephemeral data: %+v", got)
		}
	}
}

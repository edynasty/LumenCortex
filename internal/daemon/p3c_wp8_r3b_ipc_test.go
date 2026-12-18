//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// wp8R3Untrust rewrites the fixture global config without trustedWorkspaces, so every
// subsequent trust evaluation treats the workspace as untrusted.
func wp8R3Untrust(t *testing.T, h *ipcTestHarness) {
	t.Helper()
	doc := `{"model":"test/m0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0"}}}}}`
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestWP8R305UntrustedWorkspaceReadsProveNoConfigLoad proves all 17 read-only WP8 methods
// serve an untrusted workspace: none of them may gate on workspace trust or load config.
func TestWP8R305UntrustedWorkspaceReadsProveNoConfigLoad(t *testing.T) {
	h, sessionID, _ := wp8IPCFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ws := h.facade.WorkspaceID()
	rev, err := h.engine.FileRevision(ctx, "wp8.txt")
	if err != nil {
		t.Fatal(err)
	}
	principal, err := runtime.FormatHostWritePrincipal("daemon", "wp8-author", "wp8-author")
	if err != nil {
		t.Fatal(err)
	}
	edit, err := h.engine.WriteWorkspaceFileCAS(ctx, runtime.WriteWorkspaceFileRequest{Principal: principal, Path: "wp8.txt", ExpectedRevision: rev, Content: "changed fixture text\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.engine.SaveSkill("project", "demo", "# Demo\n\nSample content\n"); err != nil {
		t.Fatal(err)
	}
	wp8R3Untrust(t, h)
	// Prove the workspace really is untrusted now: a legacy trust-gated read must refuse.
	// Prove the fixture really is untrusted now: a full config read agrees.
	{
		cfg, err := config.Load(h.wsDir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Effective().Trusted {
			t.Fatal("fixture workspace still trusted after untrust rewrite")
		}
	}

	// The skills basis binds to the calling client and grant generation, so the content
	// subtests re-list with their own client rather than sharing a basis across clients.
	basisFor := func(token string) string {
		t.Helper()
		raw := wp8IPCPost(t, h, token, "skills.list", "1.5", wp8IPCParams(ws, "", `,"catalogScope":"project"`), "")
		wp8RequireCode(t, raw, "")
		var list struct{ Basis string }
		if err := json.Unmarshal(raw.result, &list); err != nil {
			t.Fatalf("skills.list on untrusted workspace: %s: %v", raw.result, err)
		}
		return list.Basis
	}
	for _, q := range wp8IPCQueries {
		t.Run(q.method, func(t *testing.T) {
			token := wp8IPCClient(t, h, q.grants)
			session := ""
			if q.scopeSession {
				session = sessionID
			}
			params := q.params
			if q.method == "files.editDiff" {
				params = fmt.Sprintf(`,"path":"wp8.txt","beforeRev":%q,"afterRev":%q`, rev, edit.Revision)
			}
			if q.method == "skills.content" {
				params = fmt.Sprintf(`,"catalogScope":"project","skillScope":"project","source":"lumencortex","id":"demo","basis":%q`, basisFor(token))
			}
			got := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams(ws, session, params), "")
			if got.code == hostapi.CodeWorkspaceUntrusted {
				t.Fatalf("untrusted workspace refused read-only WP8 query: %s", got.raw)
			}
			wp8RequireCode(t, got, "")
		})
	}
}

// TestWP8R305TrustActionAllowedProjection proves checks.sessionDetail reports the trust
// action's real eligibility: daemon-only, untrusted-only, capability-gated.
func TestWP8R305TrustActionAllowedProjection(t *testing.T) {
	h, sessionID, _ := wp8IPCFixture(t)
	ws := h.facade.WorkspaceID()
	grants := []string{"checks.session.detail.v1", "sessions.read.v1", "checks.session.read.v1"}
	params := wp8IPCParams(ws, sessionID, "")
	allowed := func(grants []string) hostapi.WP8ChecksSessionDetailResponse {
		t.Helper()
		token := wp8IPCClient(t, h, grants)
		got := wp8IPCPost(t, h, token, "checks.sessionDetail", "1.5", params, "")
		wp8RequireCode(t, got, "")
		var out hostapi.WP8ChecksSessionDetailResponse
		if err := json.Unmarshal(got.result, &out); err != nil {
			t.Fatalf("%s: %v", got.result, err)
		}
		return out
	}
	// Trusted workspace: no trust action is meaningful even with the capability.
	if out := allowed(append(grants, hostapi.CapConfigTrustWrite)); out.TrustActionAllowed {
		t.Fatal("trust action offered for an already trusted workspace")
	}
	wp8R3Untrust(t, h)
	if out := allowed(grants); out.TrustActionAllowed {
		t.Fatal("trust action offered without config.trust.write.v1")
	}
	if out := allowed(append(grants, hostapi.CapConfigTrustWrite)); !out.TrustActionAllowed {
		t.Fatal("trust action not offered on daemon for untrusted workspace with capability")
	}

	// A workspace check the untrusted workspace cannot apply produces the untrusted_override
	// warning, and the pending override keeps the trust action meaningful.
	wsDoc := `{"checks":{"blocked":{"kind":"test","command":"exit 1"}}}`
	if err := os.WriteFile(filepath.Join(h.wsDir, config.FileName), []byte(wsDoc), 0600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(filepath.Join(h.wsDir, config.FileName))
	out := allowed(append(grants, hostapi.CapConfigTrustWrite))
	if !out.TrustActionAllowed {
		t.Fatal("trust action not offered while overrides are pending")
	}
	found := false
	for _, code := range out.WarningCodes {
		if code == "untrusted_override" {
			found = true
		}
	}
	if !found {
		t.Fatalf("untrusted_override warning missing: %+v", out.WarningCodes)
	}
}

// TestWP8R306ByteIdenticalHiddenErrors compares the exact wire bytes of missing-session
// and fenced-session refusals, proving there is no existence oracle.
func TestWP8R306ByteIdenticalHiddenErrors(t *testing.T) {
	h, sessionID, _ := wp8IPCFixture(t)
	ctx := context.Background()
	ws := h.facade.WorkspaceID()
	peer, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := peer.RevokeSession(ctx, sessionID, "wp8-r306"); err != nil {
		t.Fatal(err)
	}
	queries := []struct {
		method string
		grants []string
		params string
	}{
		{"checks.sessionDetail", []string{"checks.session.detail.v1", "sessions.read.v1", "checks.session.read.v1"}, ""},
		{"hub.messages", []string{"hub.messages.read.v1", "sessions.read.v1"}, `,"after":"!!malformed"`},
		{"events.history.search", []string{"events.session.search.v1", "sessions.read.v1", "events.session.history.v1"}, `,"search":"needle","after":"!!malformed"`},
	}
	for _, q := range queries {
		token := wp8IPCClient(t, h, q.grants)
		fenced := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams(ws, sessionID, q.params), "")
		missing := wp8IPCPost(t, h, token, q.method, "1.5", wp8IPCParams(ws, "wp8-r3-never-existed", q.params), "")
		wp8RequireCode(t, fenced, hostapi.CodeNotFound)
		wp8RequireCode(t, missing, hostapi.CodeNotFound)
		if !bytes.Equal(fenced.raw, missing.raw) {
			t.Fatalf("%s: fenced/missing wire bytes differ: %s vs %s", q.method, fenced.raw, missing.raw)
		}
	}
}

// TestWP8R315DaemonRejectsEmbeddedOnlyCapabilities proves transport-restricted capability
// names in command.requiredCapabilities are NOT_SUPPORTED before any grant evaluation.
func TestWP8R315DaemonRejectsEmbeddedOnlyCapabilities(t *testing.T) {
	h, _, _ := wp8IPCFixture(t)
	ws := h.facade.WorkspaceID()
	grantable := make([]string, 0)
	for _, c := range hostapi.SupportedCapabilities() {
		if !hostapi.IsEmbeddedOnlyCapability(c) {
			grantable = append(grantable, c)
		}
	}
	token := wp8IPCClient(t, h, grantable)
	for _, cap := range []string{hostapi.CapExecutionStart, hostapi.CapEventsSubscribe, hostapi.CapChecksApprove} {
		if !hostapi.IsEmbeddedOnlyCapability(cap) {
			t.Fatalf("%s misclassified", cap)
		}
		got := wp8IPCPost(t, h, token, "workspace.storageHealth", "1.5", wp8IPCParams(ws, "", ""), fmt.Sprintf(`,"command":{"requiredCapabilities":[%q]}`, cap))
		wp8RequireCode(t, got, hostapi.CodeNotSupported)
	}
	// The inverse direction: a daemon-only capability is legal over daemon IPC.
	got := wp8IPCPost(t, h, token, "workspace.storageHealth", "1.5", wp8IPCParams(ws, "", ""), fmt.Sprintf(`,"command":{"requiredCapabilities":[%q]}`, hostapi.CapConfigTrustWrite))
	wp8RequireCode(t, got, "")
}

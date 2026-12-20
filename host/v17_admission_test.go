package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func v17Call(t *testing.T, f *p4Fixture, method, id string, req any) (json.RawMessage, error) {
	t.Helper()
	cc := f.cc(id)
	cc.HostAPIMinor = 7
	cc.LocalPeerVerified = true
	return f.facade.Call(context.Background(), cc, method, p4MustJSON(t, req))
}

// The case table is independent of the capability calculator. Exercise optional
// session operations against a fenced checkout, not just the root checkout.
func TestV17Admission(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	scope := v17CTaskScope(t, f)
	peer := v17CTaskStore(t, f)
	if _, err := peer.RevokeSession(ctx, scope.SessionID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(f.engine.HostSessionAccess(ctx, scope.SessionID), session.ErrFenced) {
		t.Fatal("missing fence")
	}
	cases := []struct {
		name             string
		command, session bool
		caps             []string
		fields           string
	}{
		{hostapi.MethodGitStage, true, true, []string{hostapi.CapGitWrite}, `,"path":"file.txt"`},
		{hostapi.MethodGitUnstage, true, true, []string{hostapi.CapGitWrite}, `,"path":"file.txt"`},
		{hostapi.MethodGitRevert, true, true, []string{hostapi.CapGitWrite}, `,"path":"file.txt"`},
		{hostapi.MethodGitCommit, true, true, []string{hostapi.CapGitWrite}, `,"message":"Update file"`},
		{hostapi.MethodGitPush, true, true, []string{hostapi.CapGitPush, hostapi.CapGitWrite}, ``},
		{hostapi.MethodWorktreesPreflight, false, false, []string{hostapi.CapWorktreesManage}, `,"base":"HEAD"`},
		{hostapi.MethodSessionCreateWithContext, true, false, []string{hostapi.CapSessionsWrite}, `,"goal":"review","contextPaths":["main.go"]`},
		{hostapi.MethodWorktreesAttach, true, true, []string{hostapi.CapWorktreesManage, hostapi.CapSessionsWrite}, `,"base":"HEAD"`},
		{hostapi.MethodWorktreesApply, true, true, []string{hostapi.CapWorktreesManage, hostapi.CapGitWrite}, ``},
		{hostapi.MethodWorktreesRemove, true, true, []string{hostapi.CapWorktreesManage, hostapi.CapSessionsDelete, hostapi.CapSessionDeleteConfirm}, `,"expect":{"runtimeKind":"local"}`},
		{hostapi.MethodFilesLocalTarget, false, true, []string{hostapi.CapFilesLocalTarget, hostapi.CapFilesRead}, `,"path":"main.go"`},
		{hostapi.MethodTaskStateEdit, true, true, []string{hostapi.CapTaskStateEdit, hostapi.CapTaskStateRead}, `,"brief":"next task"`},
		{hostapi.MethodTaskThreadNotes, false, true, []string{hostapi.CapWP8TaskContextView, hostapi.CapTaskStateRead}, ``},
		{hostapi.MethodTaskThreadResolve, true, true, []string{hostapi.CapTaskStateEdit, hostapi.CapTaskStateRead}, `,"state":"done"`},
		{hostapi.MethodTaskContextReset, true, true, []string{hostapi.CapTaskStateEdit, hostapi.CapTaskStateRead}, ``},
		{hostapi.MethodChecksResultsList, false, true, []string{hostapi.CapWP8ChecksSessionDetail, hostapi.CapChecksRead}, `,"beforeSeq":-1,"limit":20`},
		{hostapi.MethodChecksArtifactGet, false, true, []string{hostapi.CapWP8ChecksSessionDetail, hostapi.CapChecksRead}, `,"hash":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`},
		{hostapi.MethodSessionCheckpointsList, false, true, []string{hostapi.CapSessionsRead}, `,"limit":20`},
		{hostapi.MethodAgentEffectivePrompt, false, true, []string{hostapi.CapAgentsPromptRead, hostapi.CapWorkspace}, `,"agent":"agent","policy":"read-only","delegation":"none","interactive":true`},
		{hostapi.MethodHubConfigure, true, true, []string{hostapi.CapHubControl, hostapi.CapWP8HubView}, `,"specs":[{"id":"unit1","goal":"Review code"}]`},
		{hostapi.MethodHubControl, true, true, []string{hostapi.CapHubControl, hostapi.CapWP8HubView}, `,"verb":"attach","expectedRevision":0`},
		{hostapi.MethodHubMessagesSend, true, true, []string{hostapi.CapHubControl, hostapi.CapWP8HubMessages}, `,"recipient":"worker1","id":"message1","body":"Review code"`},
		{hostapi.MethodTaskProposedStart, true, true, []string{hostapi.CapHubControl, hostapi.CapExecutionStart}, `,"taskId":"task1"`},
		{hostapi.MethodExecutionRunShell, true, true, []string{hostapi.CapExecutionShell, hostapi.CapExecutionStart}, `,"command":"printf fixture"`},
		{hostapi.MethodFilesWriteLeasesList, false, false, []string{hostapi.CapFilesWriteCAS, hostapi.CapFilesRead}, ``},
		{hostapi.MethodSessionToolOutputs, false, true, []string{hostapi.CapSessionsToolOutputsRead, hostapi.CapSessionsRead}, `,"limit":40`},
		{hostapi.MethodSkillsSave, true, false, []string{hostapi.CapSkillsWrite, hostapi.CapWP8SkillsList}, `,"skillScope":"workspace","id":"sample","content":"---\ndescription: Example\n---\nExample"`},
		{hostapi.MethodSkillsDelete, true, false, []string{hostapi.CapSkillsWrite, hostapi.CapWP8SkillsList}, `,"skillScope":"workspace","id":"sample"`},
		{hostapi.MethodSkillsSetEnabled, true, false, []string{hostapi.CapSkillsWrite, hostapi.CapWP8SkillsList}, `,"skillScope":"workspace","id":"sample","enabled":false`},
	}
	for i, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			sid := ""
			caps := append(slices.Clone(row.caps), hostapi.CapDaemonDetach, hostapi.CapWorkspace)
			if row.session {
				sid = scope.SessionID
				caps = append(caps, hostapi.CapSessionsRead)
			}
			cmd := ""
			if row.command {
				cmd = fmt.Sprintf("admission-%d", i)
				caps = append(caps, hostapi.CapExecutionRead, hostapi.CapReceiptsDurable)
			}
			slices.Sort(caps)
			caps = slices.Compact(caps)
			payload := func(id string) json.RawMessage {
				s := f.scope()
				s.SessionID = id
				return json.RawMessage(fmt.Sprintf(`{"scope":%s,"attachmentId":%q%s}`, p4MustJSON(t, s), f.attachment, row.fields))
			}
			cc := f.cc(cmd)
			cc.HostAPIMinor = 7
			cc.LocalPeerVerified = true
			body := payload(sid)
			gate := NewGrantGate(caps, nil)
			pre, err := PreflightP4(ctx, 7, gate, row.name, body, cc.CommandMeta)
			if err != nil {
				t.Fatalf("valid: %v", err)
			}
			for j, cap := range caps {
				fewer := slices.Delete(slices.Clone(caps), j, j+1)
				if _, err := PreflightP4(ctx, 7, NewGrantGate(fewer, nil), row.name, body, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Errorf("missing %s: %v", cap, err)
				}
			}
			gate.SetGrants([]string{})
			gate.SetGrants(caps)
			if _, err := PreflightP4(pre, 7, gate, row.name, body, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
				t.Errorf("generation reused: %v", err)
			}
			if _, err := PreflightP4(ctx, 6, gate, row.name, body, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Errorf("1.6: %v", err)
			}
			embedded := *cc
			embedded.TransportKind = hostapi.TransportEmbedded
			if _, err := f.facade.Call(ctx, &embedded, row.name, body); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Errorf("embedded: %v", err)
			}
			before := *f.continuity.ns[f.ns]
			wrong := f.cc("wrong").CommandMeta
			if row.command {
				wrong = nil
			}
			if _, err := PreflightP4(ctx, 7, NewGrantGate([]string{}, nil), row.name, body, wrong); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Errorf("wrong identity shape: %v", err)
			}
			for _, bad := range []json.RawMessage{payload("bad/session"), bytes.Replace(body, []byte(f.attachment), []byte("bad/attachment"), 1), bytes.Replace(body, []byte(`"scope"`), []byte(`"actor":"forged","scope"`), 1), bytes.Replace(body, []byte(`"scope"`), []byte(`"scope":{},"scope"`), 1)} {
				if _, err := PreflightP4(ctx, 7, NewGrantGate([]string{}, nil), row.name, bad, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
					t.Errorf("wire before authorization: %v", err)
				}
				if _, err := f.facade.Call(ctx, cc, row.name, bad); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
					t.Errorf("wire before lookup: %v", err)
				}
			}
			if row.session {
				var want []byte
				for _, id := range []string{"absent", scope.SessionID} {
					out, err := f.facade.Call(ctx, cc, row.name, payload(id))
					if hostapi.CodeOf(err) != hostapi.CodeNotFound || len(out) > 0 {
						t.Fatalf("visibility %s %v", id, err)
					}
					got := p4MustJSON(t, err)
					if want != nil && !bytes.Equal(got, want) {
						t.Errorf("missing %s fenced %s", want, got)
					}
					want = got
				}
			}
			if row.command {
				f.facade.SetQuiescing(true)
				_, err := f.facade.Call(ctx, cc, row.name, body)
				f.facade.SetQuiescing(false)
				if hostapi.CodeOf(err) != hostapi.CodeServerDraining {
					t.Errorf("quiescing: %v", err)
				}
			}
			if *f.continuity.ns[f.ns] != before {
				t.Error("rejected preflight advanced receipt slot")
			}
		})
	}
}

func TestV17Negotiation(t *testing.T) {
	f := newP4Fixture(t, true)
	for _, transport := range []string{hostapi.TransportDaemon, hostapi.TransportEmbedded} {
		for minor := 0; minor <= 7; minor++ {
			cc := f.cc("")
			cc.HostAPIMinor = minor
			cc.TransportKind = transport
			if transport == hostapi.TransportEmbedded {
				cc.Gate = NewGrantGate(embeddedGrants(nil), nil)
			}
			out, err := f.facade.Call(context.Background(), cc, hostapi.MethodHandshake, p4MustJSON(t, hostapi.HandshakeRequest{HostAPI: fmt.Sprintf("1.%d", minor), ClientName: "contract"}))
			var hs hostapi.HandshakeResponse
			if err != nil || json.Unmarshal(out, &hs) != nil || hs.HostAPI != fmt.Sprintf("1.%d", max(1, minor)) {
				t.Fatalf("1.%d: %v %s", minor, err, hs.HostAPI)
			}
			for _, name := range []string{hostapi.CapTaskStateEdit, hostapi.CapGitWrite, hostapi.CapGitPush, hostapi.CapWorktreesManage, hostapi.CapFilesLocalTarget, hostapi.CapAgentsPromptRead, hostapi.CapHubControl, hostapi.CapExecutionShell, hostapi.CapSessionsToolOutputsRead, hostapi.CapSkillsWrite} {
				i := slices.IndexFunc(hs.Capabilities, func(s hostapi.CapabilityStatus) bool { return s.Name == name })
				if minor < 7 && name != hostapi.CapTaskStateEdit {
					if i >= 0 {
						t.Errorf("1.%d leaked %s", minor, name)
					}
					continue
				}
				if i < 0 {
					t.Errorf("1.%d missing %s", minor, name)
					continue
				}
				c := hs.Capabilities[i]
				if minor < 7 {
					if c.Supported || c.Permitted || c.Reason != "not in Host API v1; planned with the Task domain extension" {
						t.Errorf("legacy: %+v", c)
					}
					continue
				}
				if transport == hostapi.TransportDaemon && !c.Usable() || transport == hostapi.TransportEmbedded && (c.Supported || c.Permitted || cc.Gate.Permitted(name)) {
					t.Errorf("%s: %+v", transport, c)
				}
			}
		}
	}
}

func TestV17ContextReceiptBoundaries(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	req := hostapi.SessionCreateWithContextRequest{Scope: f.scope(), AttachmentID: f.attachment, Goal: "private-context-goal", ContextPaths: []string{"main.go"}}
	cc := f.cc("effect")
	cc.HostAPIMinor = 7
	call := func() (json.RawMessage, error) {
		return f.facade.Call(ctx, cc, hostapi.MethodSessionCreateWithContext, p4MustJSON(t, req))
	}
	mac := cc.SensitiveDigest
	cc.SensitiveDigest = nil
	if _, err := call(); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("missing HMAC: %v", err)
	}
	cc.SensitiveDigest = mac
	f.facade.testPostEffectHook = func(string) error { f.gate.SetGrants([]string{}); return hostapi.NewError(hostapi.CodeNotFound, "") }
	if raw, err := call(); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(raw) != 0 {
		t.Fatalf("revoked response: %v", err)
	}
	f.facade.testPostEffectHook = nil
	rec, err := f.engine.GetHostReceipt(ctx, f.ns, "effect", cc.ClientID, req.Scope.WorkspaceID)
	if err != nil || rec.SessionID == "" || rec.Phase != session.HostReceiptSettled || rec.Outcome != "outcome_unknown" || rec.Disposition != session.HostDispositionOutcomeUnknown || rec.IntentDigest == "" || strings.Contains(rec.ResultJSON, req.Goal) || strings.Contains(rec.ResultJSON, "main.go") {
		t.Fatalf("post effect %s/%s: %v", rec.Phase, rec.Outcome, err)
	}
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	if _, err := call(); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Errorf("replayed as fresh: %v", err)
	}
	if rows, err := f.engine.ListSessions(ctx, 10, 0); err != nil || len(rows) != 1 {
		t.Fatalf("session count %d: %v", len(rows), err)
	}
	peer := v17CTaskStore(t, f)
	if _, err := peer.RevokeSession(ctx, rec.SessionID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	if raw, err := call(); hostapi.CodeOf(err) != hostapi.CodeNotFound || len(raw) != 0 {
		t.Errorf("fenced replay: %v", err)
	}
}

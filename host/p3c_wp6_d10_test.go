package host

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func p3Handshake(t *testing.T, h *Embedded, version string) hostapi.HandshakeResponse {
	t.Helper()
	raw, e := h.Call(context.Background(), hostapi.MethodHandshake, mustJSON(t, hostapi.HandshakeRequest{HostAPI: version, ClientName: "p3-fixture"}))
	var hs hostapi.HandshakeResponse
	if e != nil || json.Unmarshal(raw, &hs) != nil {
		t.Fatalf("%s handshake: %s %v", version, raw, e)
	}
	return hs
}

func TestP3CVersionPinAndExplicitGrants(t *testing.T) {
	for minor := 0; minor <= 5; minor++ {
		v := fmt.Sprintf("1.%d", minor)
		t.Run(v, func(t *testing.T) {
			f := newLinearFixture(t)
			hs := p3Handshake(t, f.h, v)
			want := v
			if minor == 0 {
				want = "1.1"
			}
			if hs.HostAPI != want || hs.WireProtocol != "" {
				t.Fatalf("negotiated %q/%q, want Embedded %s", hs.HostAPI, hs.WireProtocol, want)
			}
			placeholder := false
			for _, c := range hs.Capabilities {
				if c.Name == hostapi.CapRecoveryChild {
					placeholder = true
					if c.Supported || c.Permitted || minor < 5 && c.Reason != hostapi.LegacyRecoveryChildReason {
						t.Errorf("bad legacy recovery: %+v", c)
					}
				}
				if hostapi.IsV15AddedCapability(c.Name) && (minor < 5 || c.Permitted) {
					t.Errorf("legacy/default grant drift: %+v", c)
				}
			}
			if !placeholder {
				t.Fatal("missing recovery placeholder")
			}
			f.h.SetGrants(hostapi.SupportedCapabilities())
			rejected := 0
			for _, m := range hostapi.Catalog() {
				if m.Since != "1.5" || minor == 5 && m.Kind != hostapi.KindCommand {
					continue
				}
				out, err := f.h.Call(context.Background(), m.Name, json.RawMessage("{}"))
				if hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(out) != 0 {
					t.Errorf("%s was not refused before decoding: %s %v", m.Name, out, err)
				}
				rejected++
			}
			if minor < 5 && rejected != 32 || minor == 5 && rejected != 5 {
				t.Fatalf("checked %d refusals", rejected)
			}
		})
	}
}

func TestP3CConjunctionFirstAndQuiesce(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	cc := f.h.callContext()
	cc.HostAPIMinor = 5
	cc.TransportKind = hostapi.TransportDaemon
	cc.AllowEmbeddedLegacy = false
	cc.WorkspaceContinuity = &d10ReceiptContinuity{}
	wp8ScopeWS := hostapi.Scope{WorkspaceID: "ws_00000000000000000000000000000000"}
	wp8ScopeSess := hostapi.Scope{WorkspaceID: "ws_00000000000000000000000000000000", SessionID: "s_0"}
	wp8ValidPayloads := map[string]struct {
		raw   json.RawMessage
		scope hostapi.Scope
		op    string
	}{
		hostapi.MethodWP8SubagentsTreeDetail:    {mustJSON(t, hostapi.WP8SubagentsTreeDetailRequest{Scope: wp8ScopeSess}), wp8ScopeSess, ""},
		hostapi.MethodWP8PluginsCatalogInspect:  {mustJSON(t, hostapi.WP8PluginsCatalogInspectRequest{Scope: wp8ScopeWS}), wp8ScopeWS, ""},
		hostapi.MethodWP8ReadScoped:             {mustJSON(t, hostapi.WP8ReadScopedRequest{Scope: wp8ScopeSess, Path: "README.md"}), wp8ScopeSess, ""},
		hostapi.MethodWP8ChecksSessionDetail:    {mustJSON(t, hostapi.WP8ChecksSessionDetailRequest{Scope: wp8ScopeSess}), wp8ScopeSess, ""},
		hostapi.MethodWP8TaskContextView:        {mustJSON(t, hostapi.WP8TaskContextViewRequest{Scope: wp8ScopeSess}), wp8ScopeSess, ""},
		hostapi.MethodWP8EventsHistorySearch:    {mustJSON(t, hostapi.WP8EventsHistorySearchRequest{Scope: wp8ScopeSess, Search: "q"}), wp8ScopeSess, ""},
		hostapi.MethodWP8WorkspaceStorageHealth: {mustJSON(t, hostapi.WP8WorkspaceStorageHealthRequest{Scope: wp8ScopeWS}), wp8ScopeWS, ""},
		hostapi.MethodWP8HubView:                {mustJSON(t, hostapi.WP8HubViewRequest{Scope: wp8ScopeSess}), wp8ScopeSess, ""},
		hostapi.MethodWP8HubMessages:            {mustJSON(t, hostapi.WP8HubMessagesRequest{Scope: wp8ScopeSess}), wp8ScopeSess, ""},
		hostapi.MethodWP8FilesInventory:         {mustJSON(t, hostapi.WP8FilesInventoryRequest{Scope: wp8ScopeSess, Operation: "searchText", Query: "q"}), wp8ScopeSess, "searchText"},
		hostapi.MethodWP8FilesRevision:          {mustJSON(t, hostapi.WP8FilesRevisionRequest{Scope: wp8ScopeWS, Path: "README.md"}), wp8ScopeWS, ""},
		hostapi.MethodWP8FilesEditDiff:          {mustJSON(t, hostapi.WP8FilesEditDiffRequest{Scope: wp8ScopeWS, Path: "README.md"}), wp8ScopeWS, ""},
		hostapi.MethodWP8GitStatus:              {mustJSON(t, hostapi.WP8GitStatusRequest{Scope: wp8ScopeSess}), wp8ScopeSess, ""},
		hostapi.MethodWP8GitPatch:               {mustJSON(t, hostapi.WP8GitPatchRequest{Scope: wp8ScopeSess, Staged: true}), wp8ScopeSess, ""},
		hostapi.MethodWP8WorktreesInspect:       {mustJSON(t, hostapi.WP8WorktreesInspectRequest{Scope: wp8ScopeSess, Kind: "runtime"}), wp8ScopeSess, ""},
		hostapi.MethodWP8SkillsList:             {mustJSON(t, hostapi.WP8SkillsListRequest{Scope: wp8ScopeWS}), wp8ScopeWS, ""},
		hostapi.MethodWP8SkillsContent:          {mustJSON(t, hostapi.WP8SkillsContentRequest{Scope: wp8ScopeWS, CatalogScope: "effective", SkillScope: "project", Source: "lumencortex", ID: "demo", Basis: strings.Repeat("a", 64)}), wp8ScopeWS, ""},
	}
	for _, m := range hostapi.Catalog() {
		if m.Since != "1.5" {
			continue
		}
		if sample, ok := wp8ValidPayloads[m.Name]; ok {
			// Locked Spec §3b: WP8 methods decode DTOs strictly before grant checks, then check conjunctive grants before workspace/session routing.
			cc.Gate = NewGrantGate(nil, nil)
			if out, e := f.h.facade.Call(ctx, &cc, m.Name, json.RawMessage("{}")); hostapi.CodeOf(e) != hostapi.CodeInvalidArgument || len(out) != 0 {
				t.Errorf("%s malformed DTO did not fail INVALID_ARGUMENT before grant check: %s %v", m.Name, out, e)
			}
			required := append([]string{m.Capability}, hostapi.WP8BaseCapabilities(m.Name, sample.scope, sample.op)...)
			for _, drop := range required {
				grants := slices.DeleteFunc(hostapi.SupportedCapabilities(), func(s string) bool { return s == drop })
				cc.Gate = NewGrantGate(grants, nil)
				if out, e := f.h.facade.Call(ctx, &cc, m.Name, sample.raw); hostapi.CodeOf(e) != hostapi.CodePermissionDenied || len(out) != 0 {
					t.Errorf("%s without %s: %s %v", m.Name, drop, out, e)
				}
			}
			continue
		}
		required := []string{m.Capability, hostapi.CapSessionsRead}
		if strings.HasPrefix(m.Name, "recovery.child.") {
			required = append(required, hostapi.CapSubagentsRead)
		}
		if m.Name == hostapi.MethodRecoveryChildDecision {
			required = append(required, hostapi.CapExecutionRead)
		}
		if m.Kind == hostapi.KindCommand {
			required = append(required, hostapi.CapRecoveryChild, hostapi.CapRecoveryChildRead, hostapi.CapExecutionRead, hostapi.CapReceiptsDurable)
		}
		for _, drop := range required {
			grants := slices.DeleteFunc(hostapi.SupportedCapabilities(), func(s string) bool { return s == drop })
			cc.Gate = NewGrantGate(grants, nil)
			// No client-declared command.requiredCapabilities. Malformed bytes would be INVALID_ARGUMENT if decoded.
			if out, e := f.h.facade.Call(ctx, &cc, m.Name, json.RawMessage("{}")); hostapi.CodeOf(e) != hostapi.CodePermissionDenied || len(out) != 0 {
				t.Errorf("%s without %s: %s %v", m.Name, drop, out, e)
			}
		}
	}
	cc.Gate = NewGrantGate(hostapi.SupportedCapabilities(), nil)
	f.h.facade.SetQuiescing(true)
	if _, e := f.h.facade.Call(ctx, &cc, hostapi.MethodRecoveryChildRecover, json.RawMessage("{}")); hostapi.CodeOf(e) != hostapi.CodeServerDraining {
		t.Fatalf("recover in drain: %v", e)
	}
	if _, e := f.h.facade.Call(ctx, &cc, hostapi.MethodRecoveryChildPlan, json.RawMessage("{}")); hostapi.CodeOf(e) != hostapi.CodeInvalidArgument {
		t.Fatalf("unexpected drain of query: %v", e)
	}
}

func TestP3CEpochAndReviewPresence(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	req := hostapi.RecoveryChildReviewRequest{Scope: hostapi.Scope{WorkspaceID: "workspace", SessionID: "s"}, ParentID: "parent", RunID: "r", RunEpoch: "9007199254740993", SubjectRevision: digest, InspectionID: "i", ExecutionID: "e", Disposition: runtime.InspectDisposeAck, ExpectedEvidenceDigest: digest}
	b := string(mustJSON(t, req))
	var got hostapi.RecoveryChildReviewRequest
	if decode(json.RawMessage(b), &got) != nil || got.RunEpoch != req.RunEpoch || got.ExpectedReviewID != nil {
		t.Fatalf("lost precision or null CAS: %s", b)
	}
	for _, bad := range []string{
		strings.Replace(b, `"expectedReviewId":null,`, "", 1),
		strings.Replace(b, `"expectedReviewId":null`, `"expectedReviewId":false`, 1),
		strings.Replace(b, `"expectedReviewId":null`, `"expectedReviewId":null,"expectedReviewId":"i"`, 1),
		strings.Replace(b, `"9007199254740993"`, "9007199254740993", 1),
	} {
		if hostapi.CodeOf(decode(json.RawMessage(bad), &got)) != hostapi.CodeInvalidArgument {
			t.Errorf("not refused: %s", bad)
		}
	}
}

func TestP3CReadOnlyProjectionCutAndFences(t *testing.T) {
	ctx := context.Background()
	f := newLinearFixture(t)
	ws := f.h.facade.WorkspacePath()
	doc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"model":"test/m0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0"}}}}}`, ws)
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	f.h.SetGrants(hostapi.SupportedCapabilities())
	hs := p3Handshake(t, f.h, "1.5")
	if !hs.Workspace.Trusted {
		t.Fatal("fixture workspace untrusted")
	}
	marker := "private-goal-marker"
	peer, err := session.Open(f.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for _, id := range []string{"p", "s"} {
		if err := peer.Create(ctx, session.Session{ID: id, Status: "created", Goal: marker + ws}); err != nil {
			t.Fatal(err)
		}
	}
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: "s"}
	digest := "sha256:" + strings.Repeat("a", 64)
	// The two independent top-level sessions do not constitute a native parent-child relation.
	queries := map[string]any{
		hostapi.MethodSessionConfirmMembership:     hostapi.SessionMembershipConfirmRequest{Scope: hostapi.Scope{WorkspaceID: scope.WorkspaceID}, SessionIDs: []string{"s"}},
		hostapi.MethodSessionContextWindow:         hostapi.ContextWindowRequest{Scope: scope},
		hostapi.MethodSessionContextGraph:          hostapi.ContextGraphRequest{Scope: scope},
		hostapi.MethodVerificationGet:              hostapi.VerificationGetRequest{Scope: scope},
		hostapi.MethodRecoveryChildPlan:            hostapi.RecoveryChildPlanRequest{Scope: scope},
		hostapi.MethodRecoveryChildEffects:         hostapi.RecoveryChildEffectsRequest{Scope: scope, ParentID: "p", RunID: "r", RunEpoch: "1", SubjectRevision: digest},
		hostapi.MethodRecoveryChildInspections:     hostapi.RecoveryChildInspectionsRequest{Scope: scope, ParentID: "p", RunID: "r", RunEpoch: "1", SubjectRevision: digest},
		hostapi.MethodRecoveryChildInspection:      hostapi.RecoveryChildInspectionRequest{Scope: scope, ParentID: "p", RunID: "r", RunEpoch: "1", SubjectRevision: digest, RecordID: "i"},
		hostapi.MethodRecoveryChildReadObservation: hostapi.RecoveryChildReadObservationRequest{Scope: scope, ParentID: "p", RunID: "r", RunEpoch: "1", SubjectRevision: digest, RequestID: "q", ToolCallID: "t"},
		hostapi.MethodRecoveryChildDecision:        hostapi.RecoveryChildDecisionRequest{Scope: scope, ParentID: "p", Command: hostapi.RecoveryCommandRef{CommandNamespace: "ns", CommandID: "c"}},
	}
	db := openRawSQLite(t, f.engine.StateInfo().Path)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cut := func() [2]int64 {
		t.Helper()
		var v [2]int64
		if err := conn.QueryRowContext(ctx, "PRAGMA data_version").Scan(&v[0]); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM host_command_receipts").Scan(&v[1]); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := cut()
	for name, req := range queries {
		out, err := f.h.Call(ctx, name, mustJSON(t, req))
		var detail []byte
		if err != nil {
			detail, _ = json.Marshal(err)
		}
		all := string(out) + string(detail)
		if strings.Contains(all, marker) || strings.Contains(all, ws) || strings.Contains(all, f.engine.StateInfo().Path) {
			t.Fatalf("private data in %s", name)
		}
		switch name {
		case hostapi.MethodRecoveryChildEffects, hostapi.MethodRecoveryChildInspections, hostapi.MethodRecoveryChildInspection, hostapi.MethodRecoveryChildReadObservation:
			if len(out) != 0 || hostapi.CodeOf(err) != hostapi.CodeNotFound {
				t.Errorf("foreign relation %s: %s %v", name, out, err)
			}
		default:
			if err != nil || !json.Valid(out) {
				t.Errorf("%s: %s %v", name, out, err)
			}
		}
	}
	if after := cut(); before != after {
		t.Fatalf("read side effect: %v -> %v", before, after)
	}
	for _, e := range []string{"", "0", "01", "-1", "+1", "9223372036854775808"} {
		bad := hostapi.RecoveryChildEffectsRequest{Scope: scope, ParentID: "p", RunID: "r", RunEpoch: e, SubjectRevision: digest}
		if _, e2 := f.h.Call(ctx, hostapi.MethodRecoveryChildEffects, mustJSON(t, bad)); hostapi.CodeOf(e2) != hostapi.CodeInvalidArgument {
			t.Errorf("bad epoch %q: %v", e, e2)
		}
	}
	f.h.SetGrants([]string{hostapi.CapSessionsRead, hostapi.CapSessionContextGraph})
	xp := hostapi.ContextGraphRequest{Scope: scope, IncludeExperience: true}
	if _, err := f.h.Call(ctx, hostapi.MethodSessionContextGraph, mustJSON(t, xp)); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Errorf("missing experience grant: %v", err)
	}
	f.h.SetGrants(hostapi.SupportedCapabilities())
	if _, err := peer.RevokeSession(ctx, "s", "user_revoked"); err != nil {
		t.Fatal(err)
	}
	for name, req := range queries {
		if name == hostapi.MethodSessionConfirmMembership {
			continue
		}
		if out, err := f.h.Call(ctx, name, mustJSON(t, req)); hostapi.CodeOf(err) != hostapi.CodeNotFound || len(out) > 0 {
			t.Errorf("fence %s: %s %v", name, out, err)
		}
	}
}

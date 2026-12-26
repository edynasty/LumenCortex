//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/session"
)

type p4MCPConfigFixture struct {
	ctx       context.Context
	d         *Daemon
	c         *hostclient.Client
	raw       *hostclient.IPCTransport
	principal string
	global    string
	local     string
	scope     *hostapi.Scope
	att       string
}

func newP4MCPConfigFixture(t *testing.T, global, local string) *p4MCPConfigFixture {
	t.Helper()
	t.Setenv("LCX_COGNITION", "0")
	e, root := p4WP2TrustedDaemon(t)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(e.base, "cache"))
	id, token := e.register(t, "wp2-mcp-config", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: e.d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	client, err := hostclient.Dial(ctx, tr, "wp2-mcp-config", "test")
	if err != nil {
		t.Fatal(err)
	}
	f := &p4MCPConfigFixture{
		ctx: ctx, d: e.d, c: client, raw: tr, principal: id,
		global: filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.MCPFileName),
		local:  filepath.Join(root, ".lumencortex", config.MCPFileName),
	}
	for path, content := range map[string]string{f.global: global, f.local: local} {
		if content == "" {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := f.c.WorkspaceOpen(hostclient.WithCommand(ctx, f.cmd("open")), hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil || !ws.Workspace.Trusted || ws.AttachmentID == "" {
		t.Fatalf("trusted workspace fixture: %v", err)
	}
	f.scope, f.att = &hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}, ws.AttachmentID
	return f
}

func (f *p4MCPConfigFixture) cmd(id string) hostapi.IPCCommandMeta {
	return hostapi.IPCCommandMeta{CommandNamespace: f.c.Handshake().CommandNamespace, CommandID: id}
}

func (f *p4MCPConfigFixture) read(t *testing.T, kind string) hostapi.MCPConfigScopeView {
	t.Helper()
	req := hostapi.MCPConfigScopeGetRequest{ScopeKind: kind}
	if kind != "global" {
		req.Scope, req.AttachmentID = f.scope, f.att
	}
	v, err := f.c.MCPConfigScopeGet(f.ctx, req)
	if err != nil || v.Records == nil || v.ScopeKind != kind || v.ScopeRevision == "" || !hostapi.ValidP4Dec(v.ConfigGeneration) {
		t.Fatalf("read %s scope: %v", kind, err)
	}
	return v
}

func p4MCPDisk(t *testing.T, path string) (map[string]mcp.Config, string) {
	t.Helper()
	servers, digest, err := mcp.ReadConfigDocument(path)
	if err != nil || !hostapi.ValidP4Digest(digest) {
		t.Fatal("expected a readable MCP file with a CAS digest")
	}
	return servers, digest
}

func TestP4WP2MCPConfigAndLiveConfigPatch(t *testing.T) {
	f := newP4MCPConfigFixture(t, `{"servers":{
		"runner":{"name":"Runner","command":"/private/fixture-command","args":["fixture-arg"],
			"headers":{"Authorization":"fixture-header","X-Empty":"","X-Drop":"fixture-old"},
			"env":{"KEEP":"fixture-env","BLANK":"","OLD":"fixture-removed","REF":"{env:FIXTURE_REF}"},
			"include":["read","finish"],"tools":{"read":{"permission":"read"}},
			"session":{"argument":"sid","stopTool":"finish","stopArgument":"id"},
			"protocolMode":"modern","disabled":true,"hostOnly":true,"template":"demo",
			"callTimeoutSeconds":8,"idleTimeoutSeconds":10,"maxConcurrentCalls":2,"maxResultBytes":512},
		"web":{"transport":"streamable-http","url":"https://fixture-url.invalid","headers":{"X-Ref":"{secret:FIXTURE_NAME}"}}
	}}`, "")
	before, digest := p4MCPDisk(t, f.global)
	v := f.read(t, "global")
	if v.ScopeDigest != digest || len(v.Records) != 2 || v.Records[0].ServerID != "runner" || v.Records[1].ServerID != "web" {
		t.Fatal("wrong global disk snapshot")
	}
	r, web := v.Records[0], v.Records[1]
	if !r.CommandMasked || !r.ArgsMasked || r.URLMasked || !web.URLMasked || web.CommandMasked || web.ArgsMasked ||
		!r.Headers["Authorization"].Masked || !r.Env["KEEP"].Masked || !r.Env["REF"].Masked || !web.Headers["X-Ref"].Masked ||
		r.Headers["X-Empty"].Masked || r.Env["BLANK"].Masked || len(r.Headers) != 3 || len(r.Env) != 4 ||
		web.Env == nil || web.Include == nil || web.Tools == nil || !slices.Equal(r.Include, []string{"read", "finish"}) ||
		r.Tools["read"].Permission != "read" || r.Session == nil || r.Session.StopTool != "finish" ||
		r.ProtocolMode != "modern" || !r.Disabled || !r.HostOnly {
		t.Fatal("scope projection lost masked vs empty, include or binding metadata")
	}
	// Inspect actual bytes, including any unexpected fields a typed SDK
	// decoder would ignore.
	raw, err := f.raw.Call(f.ctx, hostapi.MethodMCPConfigScopeGet, mustRawJSON(t, hostapi.MCPConfigScopeGetRequest{ScopeKind: "global"}))
	wire := string(raw)
	if err != nil || strings.Contains(wire, "fixture-") || strings.Contains(wire, "FIXTURE_") || strings.Contains(wire, "[redacted]") {
		t.Fatal("scope projection disclosed a command, endpoint, value or reference")
	}

	disabled, timeout := false, 0
	patch := hostapi.MCPConfigRecordPatch{
		ServerID: "runner", Disabled: &disabled, CallTimeoutSeconds: &timeout,
		Headers: map[string]hostapi.MCPConfigSecretPatch{
			"authorization": {PreserveExisting: true}, "X-Drop": {Remove: true}, "X-New": {Value: "{secret:NEW_REF}"},
		},
		Env: map[string]hostapi.MCPConfigSecretPatch{
			"REF": {Value: "{env:NEW_ENV}"}, "OLD": {Remove: true}, "BLANK": {PreserveExisting: true},
		},
	}
	cmd := f.cmd("patch")
	result, receipt, err := f.c.MCPConfigRecordUpsert(f.ctx, cmd, hostapi.MCPConfigRecordUpsertRequest{
		ScopeKind: "global", ExpectedDigest: v.ScopeDigest, Record: patch,
	})
	if err != nil || receipt == nil || receipt.DispositionRef != "" || result.Reload.Required ||
		!slices.Equal(result.Reload.ReconciledWorkspaces, []hostapi.MCPConfigReconciledWorkspace{{WorkspaceID: f.scope.WorkspaceID}}) {
		t.Fatalf("global patch did not reconcile: %v", err)
	}
	after, updated := p4MCPDisk(t, f.global)
	current := f.read(t, "global")
	if updated == digest || updated != result.Persisted.Digest || current.ScopeDigest != updated || current.ScopeRevision == v.ScopeRevision ||
		!hostapi.ValidP4Pos(result.Persisted.ConfigGeneration) || current.ConfigGeneration != result.Persisted.ConfigGeneration {
		t.Fatal("persisted digest, scope revision or generation did not advance")
	}
	want := before["runner"]
	want.Disabled, want.CallTimeoutSeconds = false, 0
	want.Headers = map[string]string{"Authorization": "fixture-header", "X-Empty": "", "X-New": "{secret:NEW_REF}"}
	want.Env = map[string]string{"KEEP": "fixture-env", "BLANK": "", "REF": "{env:NEW_ENV}"}
	if len(after) != 2 || !reflect.DeepEqual(after["runner"], want) || !reflect.DeepEqual(after["web"], before["web"]) {
		t.Fatal("partial save replaced a masked value, unmentioned field or sibling")
	}
	live := f.d.Workspaces().Engines()[f.scope.WorkspaceID].MCPConfigs()
	if len(live) != 2 || live[0].Disabled || live[0].Env["REF"] != "{env:NEW_ENV}" || live[0].Headers["Authorization"] != "fixture-header" {
		t.Fatal("Engine did not receive the committed unmasked patch")
	}
	stored := p2flGlobal(t, f.d, cmd.CommandNamespace, cmd.CommandID, f.principal)
	if !strings.HasPrefix(stored.IntentDigest, "hmac-sha256:") || strings.Contains(stored.ResultJSON+stored.ErrorJSON, "NEW_") ||
		strings.Contains(stored.ResultJSON+stored.ErrorJSON, "fixture-") || len(p2flObligations(t, f.d)) != 0 {
		t.Fatal("receipt retained patch material or unresolved cleanup")
	}
}

func TestP4WP2MCPConfigAndLiveConfigInheritance(t *testing.T) {
	f := newP4MCPConfigFixture(t,
		`{"servers":{"same":{"command":"base","include":["base-tool"]}}}`,
		`{"servers":{"same":{"command":"local","include":["local-tool"],"env":{"KEY":"fixture-hidden"}},"other":{"command":"other"}}}`)
	_, base := p4MCPDisk(t, f.global)
	local, digest := p4MCPDisk(t, f.local)
	v := f.read(t, "workspace")
	effective := f.read(t, "effective")
	global, err := f.c.MCPConfigScopeGet(f.ctx, hostapi.MCPConfigScopeGetRequest{ScopeKind: "global", Scope: f.scope, AttachmentID: f.att})
	if err != nil || len(global.Records) != 1 || !global.Records[0].Shadowed || global.Records[0].EffectiveScope != "workspace" ||
		v.ScopeDigest != digest || len(effective.Records) != 2 || effective.Records[1].Scope != "workspace" ||
		!slices.Equal(effective.Records[1].Include, []string{"local-tool"}) || effective.Records[1].BlockedByTrust {
		t.Fatal("trusted project did not shadow the global entry")
	}
	empty := []string{}
	out, _, err := f.c.MCPConfigRecordUpsert(f.ctx, f.cmd("clear-include"), hostapi.MCPConfigRecordUpsertRequest{
		ScopeKind: "workspace", Scope: f.scope, AttachmentID: f.att, ExpectedDigest: digest,
		Record: hostapi.MCPConfigRecordPatch{ServerID: "same", Include: &empty},
	})
	if err != nil || out.Persisted.Digest == digest {
		t.Fatalf("workspace patch: %v", err)
	}
	next := f.read(t, "workspace")
	if len(next.Records) != 2 || next.Records[1].Include == nil || len(next.Records[1].Include) != 0 || !next.Records[1].Env["KEY"].Masked {
		t.Fatal("explicit empty include did not clear the tool filter independently")
	}
	remove := hostapi.MCPConfigRecordDeleteRequest{ScopeKind: "workspace", Scope: f.scope, AttachmentID: f.att, ExpectedDigest: next.ScopeDigest, ServerID: "same"}
	cmd := f.cmd("remove")
	result, _, err := f.c.MCPConfigRecordDelete(f.ctx, cmd, remove)
	if err != nil || result.Reload.Required || len(result.Reload.ReconciledWorkspaces) != 1 || result.Reload.ReconciledWorkspaces[0].WorkspaceID != f.scope.WorkspaceID {
		t.Fatalf("delete: %v", err)
	}
	replayed, _, err := f.c.MCPConfigRecordDelete(f.ctx, cmd, remove)
	if err != nil || !reflect.DeepEqual(replayed, result) || strconv.FormatUint(f.d.ConfigGeneration(), 10) != result.Persisted.ConfigGeneration {
		t.Fatalf("lost-ack replay reran delete: %v", err)
	}
	left, current := p4MCPDisk(t, f.local)
	_, globalDigest := p4MCPDisk(t, f.global)
	if len(left) != 1 || !reflect.DeepEqual(left["other"], local["other"]) || current != result.Persisted.Digest || base != globalDigest {
		t.Fatal("delete touched a sibling or the inherited file")
	}
	revealed := f.read(t, "effective")
	live := f.d.Workspaces().Engines()[f.scope.WorkspaceID].MCPConfigs()
	if revealed.ScopeRevision == effective.ScopeRevision || len(revealed.Records) != 2 || revealed.Records[1].ServerID != "same" ||
		revealed.Records[1].EffectiveScope != "global" || !slices.Equal(revealed.Records[1].Include, []string{"base-tool"}) ||
		len(live) != 2 || live[1].Scope != mcp.ScopeGlobal || live[1].Command != "base" {
		t.Fatal("local delete did not reveal the global definition on disk and in the Engine")
	}
}

func TestP4WP2MCPConfigAndLiveConfigTrust(t *testing.T) {
	f := newP4MCPConfigFixture(t, `{"servers":{"same":{"command":"base"}}}`,
		`{"servers":{"same":{"command":"local"},"other":{"command":"other"}}}`)
	trusted := f.read(t, "effective")
	cfg, err := f.c.ConfigGet(f.ctx, hostapi.ConfigGetRequest{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.c.ConfigTrustSet(hostclient.WithCommand(f.ctx, f.cmd("untrust")), hostapi.ConfigTrustSetRequest{
		Scope: *f.scope, ExpectedGlobalDigest: cfg.GlobalDigest, Trusted: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	local := f.read(t, "workspace")
	effective := f.read(t, "effective")
	if len(local.Records) != 2 || !local.Records[1].BlockedByTrust || !local.Records[1].Shadowed || local.Records[1].EffectiveScope != "global" ||
		len(effective.Records) != 2 || effective.ScopeRevision == trusted.ScopeRevision || !effective.Records[0].BlockedByTrust ||
		effective.Records[1].Scope != "global" || effective.Records[1].BlockedByTrust {
		t.Fatal("untrusted project entries displaced global or lost their blocked provenance")
	}
}

func TestP4WP2MCPConfigAndLiveConfigConflict(t *testing.T) {
	f := newP4MCPConfigFixture(t, `{"servers":{"old":{"command":"first"}}}`, "")
	stale := f.read(t, "global")
	// A manual edit replaces the originally addressed record entirely. The
	// stale revision must win over target lookup and must never be written.
	if err := os.WriteFile(f.global, []byte(`{"servers":{"edited":{"command":"second","env":{"KEEP":"fixture-edit"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, edited := p4MCPDisk(t, f.global)
	_, _, err := f.c.MCPConfigRecordDelete(f.ctx, f.cmd("stale"), hostapi.MCPConfigRecordDeleteRequest{
		ScopeKind: "global", ExpectedDigest: stale.ScopeDigest, ServerID: "old",
	})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("external editor did not supersede delete: %v", err)
	}
	refreshed := f.read(t, "global")
	if refreshed.ScopeDigest != edited || refreshed.ScopeRevision == stale.ScopeRevision || refreshed.ConfigGeneration != stale.ConfigGeneration ||
		len(refreshed.Records) != 1 || refreshed.Records[0].ServerID != "edited" {
		t.Fatal("refresh returned stale Engine state or changed the external edit")
	}

	// Insert a second cooperative writer precisely after the reread, inside
	// the existing publication seam, then execute the real CAS.
	cmd := f.cmd("race")
	engine := f.d.Workspaces().Engines()[f.scope.WorkspaceID]
	f.d.coordMu.Lock()
	f.d.testMCPSave = func(path string, servers map[string]mcp.Config, expected string) (string, error) {
		obligations, err := f.d.GlobalReceipts().CleanupObligations(f.ctx)
		if err != nil || len(obligations) != 1 || obligations[0].CommandID != cmd.CommandID || obligations[0].StateDir != engine.StateInfo().Path {
			return "", errors.New("cleanup not armed before publication")
		}
		if _, err := mcp.SaveConfigCAS(path, map[string]mcp.Config{"latest": {Command: "third"}}, edited); err != nil {
			return "", err
		}
		return mcp.SaveConfigCAS(path, servers, expected)
	}
	f.d.coordMu.Unlock()
	name := "updated"
	_, _, err = f.c.MCPConfigRecordUpsert(f.ctx, cmd, hostapi.MCPConfigRecordUpsertRequest{
		ScopeKind: "global", ExpectedDigest: refreshed.ScopeDigest, Record: hostapi.MCPConfigRecordPatch{ServerID: "edited", Name: &name},
	})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("late CAS did not conflict: %v", err)
	}
	after, _ := p4MCPDisk(t, f.global)
	stored := p2flGlobal(t, f.d, cmd.CommandNamespace, cmd.CommandID, f.principal)
	if len(after) != 1 || after["latest"].Command != "third" || stored.Phase != session.HostReceiptRejected ||
		len(p2flObligations(t, f.d)) != 0 || f.read(t, "global").ConfigGeneration != stale.ConfigGeneration {
		t.Fatal("late CAS lost an update, bumped generation, or left cleanup debt")
	}
}

func TestP4WP2MCPConfigAndLiveConfigInvalid(t *testing.T) {
	f := newP4MCPConfigFixture(t, `{"servers":{"runner":{"command":"runner","env":{"KEY":"fixture-hidden"}}}}`, "")
	start := f.read(t, "global")
	for id, op := range map[string]hostapi.MCPConfigSecretPatch{
		"empty": {}, "literal": {Value: "fixture-literal"}, "masked": {Value: "[redacted]"},
		"broken": {Value: "{env:NAME}fixture-invalid}"}, "bad-name": {Value: "{secret:/private/fixture-name}"},
		"both": {PreserveExisting: true, Remove: true}, "mixed": {Value: "{env:NAME}", Remove: true},
	} {
		cmd := f.cmd(id)
		_, _, err := f.c.MCPConfigRecordUpsert(f.ctx, cmd, hostapi.MCPConfigRecordUpsertRequest{
			ScopeKind: "global", ExpectedDigest: start.ScopeDigest,
			Record: hostapi.MCPConfigRecordPatch{ServerID: "runner", Env: map[string]hostapi.MCPConfigSecretPatch{"KEY": op}},
		})
		if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || strings.Contains(err.Error(), "fixture-") {
			t.Fatalf("%s: ambiguous, literal or malformed patch accepted or disclosed", id)
		}
	}
	if now := f.read(t, "global"); now.ScopeDigest != start.ScopeDigest || now.ConfigGeneration != start.ConfigGeneration {
		t.Fatal("invalid patches published a document")
	}
	if err := os.WriteFile(f.global, []byte(`{"servers":{"runner":{"command":"runner"},"other":{"command":"fixture-other "}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, digest := p4MCPDisk(t, f.global)
	_, _, err := f.c.MCPConfigRecordDelete(f.ctx, f.cmd("lossy"), hostapi.MCPConfigRecordDeleteRequest{
		ScopeKind: "global", ExpectedDigest: digest, ServerID: "runner",
	})
	if _, after := p4MCPDisk(t, f.global); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || after != digest {
		t.Fatal("record edit silently normalized a hand-written sibling")
	}
	if err := os.WriteFile(f.global, []byte(`{"servers":{"bad":{"command":"tool","protocolMode":"fixture-unknown"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = f.c.MCPConfigScopeGet(f.ctx, hostapi.MCPConfigScopeGetRequest{ScopeKind: "global"})
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || strings.Contains(err.Error(), "fixture-") {
		t.Fatal("invalid on-disk enum was exposed")
	}
}

func TestP4WP2MCPConfigAndLiveConfigDegraded(t *testing.T) {
	f := newP4MCPConfigFixture(t, "", "")
	if v := f.read(t, "global"); v.ScopeDigest != "" || len(v.Records) != 0 {
		t.Fatal("missing file did not yield an empty initial CAS")
	}
	// As in the 1.3 cleanup regression, open a real Engine with no global
	// MCP layer. It cannot reload, but has no detached clients to discharge.
	other := t.TempDir()
	home, xdg := os.Getenv("HOME"), os.Getenv("XDG_CONFIG_HOME")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	ws, err := f.c.WorkspaceOpen(hostclient.WithCommand(f.ctx, f.cmd("other")), hostapi.WorkspaceOpenRequest{Path: other, KeepOpen: true})
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if err != nil {
		t.Fatal(err)
	}
	unavailable := f.d.Workspaces().Engines()[ws.Workspace.WorkspaceID]
	if err := unavailable.ReloadMCPConfig(mcp.ScopeGlobal, nil); !errors.Is(err, mcp.ErrScopeUnavailable) {
		t.Fatal("fixture has a global MCP layer")
	}
	command := "fixture-command"
	cmd := f.cmd("create")
	result, receipt, err := f.c.MCPConfigRecordUpsert(f.ctx, cmd, hostapi.MCPConfigRecordUpsertRequest{
		ScopeKind: "global", ExpectedDigest: "", Record: hostapi.MCPConfigRecordPatch{ServerID: "new", Command: &command},
	})
	if err != nil || receipt == nil || receipt.DispositionRef != "" || !result.Reload.Required || len(result.Reload.ReconciledWorkspaces) != 2 {
		t.Fatalf("persisted and degraded outcomes were not separated: %v", err)
	}
	status := make(map[string]bool)
	for _, w := range result.Reload.ReconciledWorkspaces {
		status[w.WorkspaceID] = w.Degraded
	}
	if healthy, ok := status[f.scope.WorkspaceID]; !ok || healthy || !status[ws.Workspace.WorkspaceID] {
		t.Fatal("wrong per-Engine degradation")
	}
	onDisk, digest := p4MCPDisk(t, f.global)
	live := f.d.Workspaces().Engines()[f.scope.WorkspaceID].MCPConfigs()
	if onDisk["new"].Command != command || result.Persisted.Digest != digest || result.Persisted.ConfigGeneration != f.read(t, "global").ConfigGeneration ||
		len(live) != 1 || live[0].ID != "new" || len(unavailable.MCPConfigs()) != 0 || len(p2flObligations(t, f.d)) != 0 {
		t.Fatal("reload failure rolled back disk, skipped the healthy Engine, or left false cleanup debt")
	}
}

func TestP4WP2MCPConfigAndLiveConfigPublication(t *testing.T) {
	for _, proof := range []bool{true, false} {
		t.Run("participant-"+strconv.FormatBool(proof), func(t *testing.T) {
			f := newP4MCPConfigFixture(t, `{"servers":{"old":{"command":"runner"}}}`, "")
			f.d.coordMu.Lock()
			f.d.testMCPSave = func(path string, servers map[string]mcp.Config, expected string) (string, error) {
				digest, err := mcp.SaveConfigCAS(path, servers, expected)
				if err != nil {
					return "", err
				}
				if !proof {
					path = f.local
				}
				return "", &safefs.PublicationError{Evidence: safefs.Publication{
					Document: path, Expected: expected, Target: digest, Transaction: "fixture", Outcome: safefs.PostcommitFinalizeUnknown,
				}, Cause: errors.New("fixture-finalization")}
			}
			f.d.coordMu.Unlock()
			start := f.read(t, "global")
			cmd := f.cmd("publication")
			_, _, err := f.c.MCPConfigRecordDelete(f.ctx, cmd, hostapi.MCPConfigRecordDeleteRequest{
				ScopeKind: "global", ExpectedDigest: start.ScopeDigest, ServerID: "old",
			})
			if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
				t.Fatalf("publication ambiguity: %v", err)
			}
			stored := p2flGlobal(t, f.d, cmd.CommandNamespace, cmd.CommandID, f.principal)
			obs := p2flObligations(t, f.d)
			eng := f.d.Workspaces().Engines()[f.scope.WorkspaceID]
			onDisk, _ := p4MCPDisk(t, f.global)
			if len(onDisk) != 0 || stored.Phase != session.HostReceiptSettled {
				t.Fatal("post-publication error reverted disk or became a rejection")
			}
			if proof {
				if stored.Disposition != session.HostDispositionOutcomeUnknown || len(obs) != 0 || len(eng.MCPConfigs()) != 0 {
					t.Fatal("proven publication failed to reconcile and discharge")
				}
			} else if stored.Disposition != session.HostDispositionCleanupPending || len(obs) != 1 || obs[0].StateDir != eng.StateInfo().Path || len(eng.MCPConfigs()) != 1 {
				t.Fatal("foreign publication proof discharged this Engine")
			}
		})
	}
}

// NEON-WP2-04: static errors precede grants, workspace lookup and receipt reservation.
func TestP4WP2R2MCPStaticAdmission(t *testing.T) {
	f := newP4MCPConfigFixture(t, "", "")
	missing := &hostapi.Scope{WorkspaceID: "wp2-r2-missing"}
	none := host.NewGrantGate([]string{}, nil)
	all := host.NewGrantGate(p4IPCGrants(), nil)
	type patch = hostapi.MCPConfigRecordPatch
	type secrets = map[string]hostapi.MCPConfigSecretPatch
	type binding = hostapi.MCPConfigSession
	const (
		upsert    = hostapi.MethodMCPConfigRecordUpsert
		remove    = hostapi.MethodMCPConfigRecordDelete
		canary    = "r2canary"
		envRef    = "{env:_R2CANARY}"
		secretRef = "{secret:9R2CANARY.a-b}"
	)
	run := func(method, name string, record patch, valid bool) {
		t.Run(method+"/"+name, func(t *testing.T) {
			check := func(stage string, err error, want hostapi.Code) {
				t.Helper()
				if err != nil {
					e, _ := hostapi.AsError(err)
					if strings.Contains(strings.ToLower(err.Error()+string(mustRawJSON(t, e))), canary) {
						t.Errorf("%s: error disclosed MCP input", stage)
						return
					}
				}
				if got := hostapi.CodeOf(err); got != want || want == "" && err != nil {
					t.Errorf("%s: got code %q, want %q", stage, got, want)
				}
			}
			put := hostapi.MCPConfigRecordUpsertRequest{ScopeKind: "workspace", Scope: missing, AttachmentID: f.att, Record: record}
			del := hostapi.MCPConfigRecordDeleteRequest{ScopeKind: "workspace", Scope: missing, AttachmentID: f.att, ServerID: record.ServerID}
			var req any = put
			if method == remove {
				req = del
			}
			raw := mustRawJSON(t, req)
			meta := f.cmd(method + "-" + name)
			_, err := host.PreflightP4(f.ctx, 6, none, method, raw, &meta)
			if valid {
				check("no grants", err, hostapi.CodePermissionDenied)
				_, err = host.PreflightP4(f.ctx, 6, all, method, raw, &meta)
				check("granted", err, "")
				return
			}
			check("no grants", err, hostapi.CodeInvalidArgument)
			for target, scope := range map[string]*hostapi.Scope{"missing": missing, "open": f.scope} {
				meta := f.cmd(method + "-" + name + "-" + target)
				var receipt *hostapi.CommandReceipt
				if method == remove {
					del.Scope = scope
					_, receipt, err = f.c.MCPConfigRecordDelete(f.ctx, meta, del)
				} else {
					put.Scope = scope
					_, receipt, err = f.c.MCPConfigRecordUpsert(f.ctx, meta, put)
				}
				check(target, err, hostapi.CodeInvalidArgument)
				_, lookupErr := f.d.GlobalReceipts().Get(f.ctx, meta.CommandNamespace, meta.CommandID, f.principal)
				if receipt != nil || !errors.Is(lookupErr, session.ErrHostReceiptNotFound) {
					t.Errorf("%s: expected no returned or stored receipt", target)
				}
			}
		})
	}

	maxID := canary + strings.Repeat("x", 64-len(canary))
	for _, method := range []string{upsert, remove} {
		run(method, "id-at", patch{ServerID: canary + "@x"}, false)
		run(method, "id-65", patch{ServerID: maxID + "x"}, false)
		run(method, "id-64", patch{ServerID: maxID}, true)
	}
	intPtr := func(n int) *int { return &n }
	call, idle := int(mcp.MaxCallTimeout/time.Second), int(mcp.MaxIdleTimeout/time.Second)
	command, url := strPtr("r2canary-command"), strPtr("https://r2canary.invalid")
	for name, p := range map[string]patch{
		"remove-session":   {RemoveSession: true, Session: &binding{Argument: "sid"}},
		"header-key":       {Headers: secrets{"X:Bad": {Remove: true}}},
		"env-key":          {Env: secrets{"BAD-KEY": {Remove: true}}},
		"header-case":      {Headers: secrets{"X-Key": {Value: envRef}, "x-key": {Remove: true}}},
		"preserve-remove":  {Env: secrets{"KEY": {PreserveExisting: true, Remove: true}}},
		"preserve-value":   {Headers: secrets{"X-Key": {PreserveExisting: true, Value: secretRef}}},
		"remove-value":     {Env: secrets{"KEY": {Remove: true, Value: envRef}}},
		"empty":            {Env: secrets{"KEY": {}}},
		"redacted":         {Headers: secrets{"X-Key": {Value: "[redacted]"}}},
		"literal":          {Env: secrets{"KEY": {Value: "r2canary-plaintext"}}},
		"bad-env-ref":      {Env: secrets{"KEY": {Value: "{env:9R2CANARY}"}}},
		"bad-secret-ref":   {Headers: secrets{"X-Key": {Value: "{secret:_R2CANARY}"}}},
		"trailing-ref":     {Env: secrets{"KEY": {Value: envRef + "extra"}}},
		"transport":        {Transport: strPtr(canary)},
		"protocol":         {ProtocolMode: strPtr(canary)},
		"http-command":     {Transport: strPtr(mcp.TransportHTTP), Command: command},
		"sse-command":      {Transport: strPtr(mcp.TransportSSE), Command: command},
		"http-bad-url":     {Transport: strPtr(mcp.TransportHTTP), URL: strPtr("not-an-endpoint")},
		"sse-empty-url":    {Transport: strPtr(mcp.TransportSSE), URL: strPtr("")},
		"stdio-url":        {Transport: strPtr(mcp.TransportStdio), URL: url},
		"command-url":      {Command: command, URL: url},
		"call-negative":    {CallTimeoutSeconds: intPtr(-1)},
		"call-high":        {CallTimeoutSeconds: intPtr(call + 1)},
		"idle-negative":    {IdleTimeoutSeconds: intPtr(-1)},
		"idle-high":        {IdleTimeoutSeconds: intPtr(idle + 1)},
		"calls-negative":   {MaxConcurrentCalls: intPtr(-1)},
		"calls-high":       {MaxConcurrentCalls: intPtr(mcp.MaxConcurrentCallsCap + 1)},
		"bytes-negative":   {MaxResultBytes: intPtr(-1)},
		"bytes-high":       {MaxResultBytes: intPtr(mcp.MaxToolResultBytes + 1)},
		"session-argument": {Session: &binding{Argument: " "}},
		"session-start":    {Session: &binding{Argument: "sid", StartTool: "start"}},
		"session-stop":     {Session: &binding{Argument: "sid", StopTool: "stop"}},
		"session-stop-arg": {Session: &binding{Argument: "sid", StopArgument: "id"}},
		"session-include":  {Session: &binding{Argument: "sid", StopTool: "stop", StopArgument: "id"}, Include: &[]string{"read"}},
		"include-blank":    {Include: &[]string{" "}},
		"tool-blank":       {Tools: &map[string]hostapi.MCPConfigTool{" ": {Permission: "read"}}},
		"tool-permission":  {Tools: &map[string]hostapi.MCPConfigTool{"read": {Permission: canary}}},
		"name-path":        {Name: strPtr("r2canary/path")},
		"arg-redacted":     {Args: &[]string{"[redacted]"}},
	} {
		p.ServerID = canary
		run(upsert, name, p, false)
	}

	// Omitted fields and preserved values can come from the existing document.
	for name, p := range map[string]patch{
		"name-only":     {Name: strPtr("Runner")},
		"http-only":     {Transport: strPtr(mcp.TransportHTTP)},
		"http-alias":    {Transport: strPtr("http")},
		"sse-only":      {Transport: strPtr(mcp.TransportSSE)},
		"url-only":      {URL: url},
		"env-only":      {Env: secrets{"KEY": {Value: envRef}}},
		"secret-only":   {Headers: secrets{"X-Key": {Value: secretRef}}},
		"preserve-only": {Env: secrets{"KEY": {PreserveExisting: true}}},
		"session-only":  {Session: &binding{Argument: "sid", StopTool: "stop", StopArgument: "id"}},
		"limits-zero":   {CallTimeoutSeconds: intPtr(0), IdleTimeoutSeconds: intPtr(0), MaxConcurrentCalls: intPtr(0), MaxResultBytes: intPtr(0)},
		"limits-max":    {CallTimeoutSeconds: &call, IdleTimeoutSeconds: &idle, MaxConcurrentCalls: intPtr(mcp.MaxConcurrentCallsCap), MaxResultBytes: intPtr(mcp.MaxToolResultBytes)},
	} {
		p.ServerID = canary
		run(upsert, name, p, true)
	}
}

//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/runtime"
)

type toggleTestPlugin struct {
	id          string
	failOnStart *atomic.Bool
	starts      atomic.Int32
	stops       atomic.Int32
}

func (p *toggleTestPlugin) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{
		ID:          p.id,
		Name:        "Toggle Test Plugin",
		Version:     "1.0.0",
		APIVersion:  pluginapi.APIVersion,
		Description: "C7 multi-Engine reconcile test plugin",
	}
}

func (p *toggleTestPlugin) Start(_ context.Context, _ pluginapi.Host) error {
	p.starts.Add(1)
	if p.failOnStart != nil && p.failOnStart.Load() {
		return errors.New("injected plugin start failure")
	}
	return nil
}

func (p *toggleTestPlugin) Stop(_ context.Context) error {
	p.stops.Add(1)
	return nil
}

func TestC7_ConfigTrustCredentialsMCPAndMultiEnginePlugins(t *testing.T) {
	base, err := os.MkdirTemp("/tmp", "lc-c7-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	home := filepath.Join(base, "home")
	xdg := filepath.Join(home, "xdg")
	xdgState := filepath.Join(home, "xdg-state")
	rtDir := filepath.Join(base, "run")
	stDir := filepath.Join(base, "state")
	ws1Dir := filepath.Join(base, "ws1")
	ws2Dir := filepath.Join(base, "ws2")
	for _, dir := range []string{filepath.Join(xdg, "lumencortex"), xdgState, ws1Dir, ws2Dir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_STATE_HOME", xdgState)
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}

	ws1Canon, err := runtime.CanonicalWorkspacePath(ws1Dir)
	if err != nil {
		t.Fatal(err)
	}
	ws2Canon, err := runtime.CanonicalWorkspacePath(ws2Dir)
	if err != nil {
		t.Fatal(err)
	}

	var failWS2Start atomic.Bool
	plugWS1 := &toggleTestPlugin{id: "test.toggle"}
	plugWS2 := &toggleTestPlugin{id: "test.toggle", failOnStart: &failWS2Start}

	d, err := Start(Config{
		Profile:    "c7-test",
		RuntimeDir: rtDir,
		StateDir:   stDir,
		OpenEngine: func(_ context.Context, canonicalPath string) (*runtime.Engine, error) {
			var p pluginapi.Plugin = plugWS1
			if canonicalPath == ws2Canon {
				p = plugWS2
			}
			return runtime.Open(runtime.Options{
				Workspace: canonicalPath,
				Plugins:   []pluginapi.Plugin{p},
			})
		},
	})
	if err != nil {
		t.Fatalf("Start daemon: %v", err)
	}
	t.Cleanup(func() { _ = d.Shutdown(context.Background()) })

	_, tokAdmin, err := d.Clients().Register(RegisterOptions{
		PrincipalName:   "admin",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
		IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Restricted client: only ws1, NO credentials.write.v1.
	_, tokWS1Only, err := d.Clients().Register(RegisterOptions{
		PrincipalName:   "ws1-reader",
		Grants:          []string{hostapi.CapConfiguration, hostapi.CapCredentialsRead, hostapi.CapDaemonDetach},
		WorkspaceScopes: []string{ws1Canon},
	})
	if err != nil {
		t.Fatal(err)
	}

	cli := newDurableUnixClient(d.Endpoint().SocketPath)
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tokAdmin, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "admin-cli", HostAPI: "1.3"}, nil)
	if he != nil || hs.CommandNamespace == "" {
		t.Fatalf("handshake: %+v err=%v", hs, he)
	}
	ns := hs.CommandNamespace
	cmd := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
	}

	// Open ws1 and ws2.
	open1, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tokAdmin, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws1Dir}, cmd("open-ws1"))
	if he != nil {
		t.Fatalf("open ws1: %v", he)
	}
	open2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tokAdmin, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws2Dir}, cmd("open-ws2"))
	if he != nil {
		t.Fatalf("open ws2: %v", he)
	}
	ws1Scope := hostapi.Scope{WorkspaceID: open1.Workspace.WorkspaceID}
	ws2Scope := hostapi.Scope{WorkspaceID: open2.Workspace.WorkspaceID}

	// ---- 1. config.schema ----
	schemaView, he, _ := callDaemonRPC[hostapi.ConfigSchemaView](t, cli, tokAdmin, hostapi.MethodConfigSchema,
		hostapi.ConfigSchemaRequest{}, nil)
	if he != nil || schemaView.Digest != config.SchemaDigest() || len(schemaView.Schema) == 0 {
		t.Fatalf("config.schema: digest=%q want=%q len=%d err=%v", schemaView.Digest, config.SchemaDigest(), len(schemaView.Schema), he)
	}

	// ---- 2. config.get & config.patch (global + CAS + literal-key rejection + workspace global-only rejection + header redaction) ----
	cfg0, he, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tokAdmin, hostapi.MethodConfigGet,
		hostapi.ConfigGetRequest{Scope: &ws1Scope}, nil)
	if he != nil || cfg0.GlobalDigest != "" || cfg0.Trusted {
		t.Fatalf("initial config.get: %+v err=%v", cfg0, he)
	}

	// Literal API key MUST be rejected with INVALID_ARGUMENT and NEVER echoed back.
	literalSecret := "sk-literal-must-never-be-saved-or-echoed"
	badDoc := json.RawMessage(`{"providers":{"p":{"settings":{"baseURL":"https://example.test/v1","apiKey":"` + literalSecret + `"},"models":{"m":{"modelID":"m"}}}}}`)
	_, litErr, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tokAdmin, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: "", Document: badDoc},
		cmd("patch-bad-literal"))
	if litErr == nil || litErr.Code != hostapi.CodeInvalidArgument || strings.Contains(litErr.Message, literalSecret) {
		t.Fatalf("literal apiKey config.patch: got %v, want INVALID_ARGUMENT without echoing secret", litErr)
	}

	// Valid global config with {secret:MY_KEY} ref and a literal header (to prove config.get redacts literal headers while keeping {secret:...} refs).
	globalDoc := json.RawMessage(`{
		"model": "test/m0",
		"providers": {
			"test": {
				"settings": {
					"baseURL": "https://api.example.test/v1",
					"apiKey": "{secret:MY_KEY}",
					"headers": {
						"X-Secret-Ref": "{secret:HDR_REF}",
						"X-Literal-Token": "literal-header-should-be-redacted"
					}
				},
				"models": {
					"m0": {"modelID": "m0"}
				}
			}
		}
	}`)
	patch1, he, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tokAdmin, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: "", Document: globalDoc},
		cmd("patch-global-1"))
	if he != nil || patch1.Digest == "" || patch1.ConfigGeneration == 0 {
		t.Fatalf("global config.patch: %+v err=%v", patch1, he)
	}

	// Stale expectedDigest -> CONFLICT!
	_, conflictErr, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tokAdmin, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: "", Document: globalDoc},
		cmd("patch-global-stale"))
	if conflictErr == nil || conflictErr.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale global config.patch: got %v, want PRECONDITION_FAILED", conflictErr)
	}

	// config.get redacts literal header while preserving {secret:HDR_REF}.
	cfg1, he, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tokAdmin, hostapi.MethodConfigGet,
		hostapi.ConfigGetRequest{Scope: &ws1Scope}, nil)
	if he != nil || cfg1.GlobalDigest != patch1.Digest || cfg1.ConfigGeneration != patch1.ConfigGeneration {
		t.Fatalf("config.get after patch: %+v err=%v", cfg1, he)
	}
	if strings.Contains(string(cfg1.GlobalDocument), "literal-header-should-be-redacted") {
		t.Fatalf("config.get leaked literal header value: %s", string(cfg1.GlobalDocument))
	}
	if !strings.Contains(string(cfg1.GlobalDocument), "{secret:HDR_REF}") || !strings.Contains(string(cfg1.GlobalDocument), "[redacted]") {
		t.Fatalf("config.get header redaction mismatch: %s", string(cfg1.GlobalDocument))
	}

	// Workspace config.patch MUST reject global-only keys (trustedWorkspaces, concurrency, execution, lsp).
	_, globalOnlyErr, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tokAdmin, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{
			Scope:          &ws1Scope,
			ScopeKind:      hostapi.ConfigScopeWorkspace,
			ExpectedDigest: "",
			Document:       json.RawMessage(`{"trustedWorkspaces":["` + ws1Canon + `"]}`),
		},
		cmd("patch-ws-global-only"))
	if globalOnlyErr == nil || globalOnlyErr.Code != hostapi.CodeInvalidArgument {
		t.Fatalf("workspace config.patch with trustedWorkspaces: got %v, want INVALID_ARGUMENT", globalOnlyErr)
	}

	// Valid workspace config.patch succeeds.
	wsPatch, he, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tokAdmin, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{
			Scope:          &ws1Scope,
			ScopeKind:      hostapi.ConfigScopeWorkspace,
			ExpectedDigest: "",
			Document:       json.RawMessage(`{"model":"test/m0"}`),
		},
		cmd("patch-ws-ok"))
	if he != nil || wsPatch.Digest == "" || wsPatch.ConfigGeneration <= patch1.ConfigGeneration {
		t.Fatalf("workspace config.patch: %+v err=%v", wsPatch, he)
	}

	// Unauthorized client (ws1-only) cannot read ws2 config -> PERMISSION_DENIED.
	_, crossWSErr, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tokWS1Only, hostapi.MethodConfigGet,
		hostapi.ConfigGetRequest{Scope: &ws2Scope}, nil)
	if crossWSErr == nil || crossWSErr.Code != hostapi.CodePermissionDenied {
		t.Fatalf("cross-workspace config.get: got %v, want PERMISSION_DENIED", crossWSErr)
	}

	// ---- 3. config.trust.set ----
	trustRes, he, _ := callDaemonRPC[hostapi.ConfigTrustSetResult](t, cli, tokAdmin, hostapi.MethodConfigTrustSet,
		hostapi.ConfigTrustSetRequest{Scope: ws1Scope, Trusted: true, ExpectedGlobalDigest: patch1.Digest},
		cmd("trust-ws1-on"))
	if he != nil || !trustRes.Trusted || trustRes.GlobalDigest == patch1.Digest || trustRes.ConfigGeneration <= wsPatch.ConfigGeneration {
		t.Fatalf("config.trust.set true: %+v err=%v", trustRes, he)
	}
	cfgTrusted, he, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tokAdmin, hostapi.MethodConfigGet,
		hostapi.ConfigGetRequest{Scope: &ws1Scope}, nil)
	if he != nil || !cfgTrusted.Trusted {
		t.Fatalf("config.get after trust: trusted=%v err=%v", cfgTrusted.Trusted, he)
	}
	// Stale expectedGlobalDigest fails with CONFLICT.
	_, trustConflict, _ := callDaemonRPC[hostapi.ConfigTrustSetResult](t, cli, tokAdmin, hostapi.MethodConfigTrustSet,
		hostapi.ConfigTrustSetRequest{Scope: ws1Scope, Trusted: false, ExpectedGlobalDigest: patch1.Digest},
		cmd("trust-ws1-stale"))
	if trustConflict == nil || trustConflict.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale config.trust.set: got %v, want PRECONDITION_FAILED", trustConflict)
	}

	// ---- 4. credentials.status, credentials.set, credentials.delete (ZERO SECRET LEAKAGE) ----
	secretVal := "SUPER_SECRET_TOKEN_C7_987654321"
	credSet, he, _ := callDaemonRPC[hostapi.CredentialsMutationResult](t, cli, tokAdmin, hostapi.MethodCredentialsSet,
		hostapi.CredentialsSetRequest{Name: "MY_KEY", Value: secretVal},
		cmd("cred-set-1"))
	if he != nil || credSet.Name != "MY_KEY" || !credSet.Configured {
		t.Fatalf("credentials.set: %+v err=%v", credSet, he)
	}
	// Replay with identical secret -> identical result.
	credReplay, he, _ := callDaemonRPC[hostapi.CredentialsMutationResult](t, cli, tokAdmin, hostapi.MethodCredentialsSet,
		hostapi.CredentialsSetRequest{Name: "MY_KEY", Value: secretVal},
		cmd("cred-set-1"))
	if he != nil || credReplay.Name != "MY_KEY" || !credReplay.Configured {
		t.Fatalf("credentials.set replay: %+v err=%v", credReplay, he)
	}
	// Reuse same commandId with a DIFFERENT secret -> IDEMPOTENCY_CONFLICT (HMAC-bound!).
	_, credConflict, _ := callDaemonRPC[hostapi.CredentialsMutationResult](t, cli, tokAdmin, hostapi.MethodCredentialsSet,
		hostapi.CredentialsSetRequest{Name: "MY_KEY", Value: "DIFFERENT_SECRET_VALUE"},
		cmd("cred-set-1"))
	if credConflict == nil || credConflict.Code != hostapi.CodeIdempotencyConflict {
		t.Fatalf("credentials.set conflicting secret: got %v, want IDEMPOTENCY_CONFLICT", credConflict)
	}

	// Client without credentials.write.v1 -> PERMISSION_DENIED.
	hsReader, _, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tokWS1Only, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "reader", HostAPI: "1.3"}, nil)
	_, credDenied, _ := callDaemonRPC[hostapi.CredentialsMutationResult](t, cli, tokWS1Only, hostapi.MethodCredentialsSet,
		hostapi.CredentialsSetRequest{Name: "NOPE", Value: "secret"},
		&hostapi.IPCCommandMeta{CommandNamespace: hsReader.CommandNamespace, CommandID: "cred-denied"})
	if credDenied == nil || credDenied.Code != hostapi.CodePermissionDenied {
		t.Fatalf("unauthorized credentials.set: got %v, want PERMISSION_DENIED", credDenied)
	}

	// credentials.status returns names ONLY (never secret values).
	credStatus, he, _ := callDaemonRPC[hostapi.CredentialsStatusView](t, cli, tokAdmin, hostapi.MethodCredentialsStatus,
		hostapi.CredentialsStatusRequest{}, nil)
	if he != nil || !credStatus.StoreAvailable || len(credStatus.Credentials) != 1 || credStatus.Credentials[0].Name != "MY_KEY" {
		t.Fatalf("credentials.status: %+v err=%v", credStatus, he)
	}
	statusBytes, _ := json.Marshal(credStatus)
	if bytes.Contains(statusBytes, []byte(secretVal)) {
		t.Fatalf("credentials.status leaked secret value!")
	}

	// Inspect raw global_receipts.db (+ wal) and receipt record: ZERO plaintext secret, HMAC digest!
	adminRec, err := d.Clients().Authenticate(tokAdmin)
	if err != nil {
		t.Fatal(err)
	}
	gRec, err := d.GlobalReceipts().Get(context.Background(), ns, "cred-set-1", adminRec.ClientID)
	if err != nil {
		t.Fatalf("GlobalReceipts.Get(cred-set-1): %v", err)
	}
	if !strings.HasPrefix(gRec.IntentDigest, "hmac-sha256:") {
		t.Fatalf("credentials.set intent digest = %q, want hmac-sha256: prefix", gRec.IntentDigest)
	}
	for _, fn := range []string{"global_receipts.db", "global_receipts.db-wal"} {
		raw, rerr := os.ReadFile(filepath.Join(stDir, fn))
		if rerr == nil && bytes.Contains(raw, []byte(secretVal)) {
			t.Fatalf("SECRET LEAKED into %s!", fn)
		}
	}

	// credentials.delete removes MY_KEY cleanly.
	credDel, he, _ := callDaemonRPC[hostapi.CredentialsMutationResult](t, cli, tokAdmin, hostapi.MethodCredentialsDelete,
		hostapi.CredentialsDeleteRequest{Name: "MY_KEY"}, cmd("cred-del-1"))
	if he != nil || credDel.Configured {
		t.Fatalf("credentials.delete: %+v err=%v", credDel, he)
	}
	credStatusAfter, he, _ := callDaemonRPC[hostapi.CredentialsStatusView](t, cli, tokAdmin, hostapi.MethodCredentialsStatus,
		hostapi.CredentialsStatusRequest{}, nil)
	if he != nil || len(credStatusAfter.Credentials) != 0 {
		t.Fatalf("credentials.status after delete: %+v err=%v", credStatusAfter, he)
	}

	// ---- 5. mcp.config.get & mcp.config.update (CAS + live Engine reload + redaction) ----
	mcp0, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, cli, tokAdmin, hostapi.MethodMCPConfigGet,
		hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal}, nil)
	if he != nil || mcp0.Digest != "" {
		t.Fatalf("initial mcp.config.get: %+v err=%v", mcp0, he)
	}
	mcpUpdate1, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, cli, tokAdmin, hostapi.MethodMCPConfigUpdate,
		hostapi.MCPConfigUpdateRequest{
			ScopeKind:      hostapi.ConfigScopeGlobal,
			ExpectedDigest: "",
			Servers: json.RawMessage(`{
				"demo": {
					"id": "demo",
					"transport": "stdio",
					"command": "echo",
					"env": {"KEEP_REF": "{env:MY_ENV}", "LITERAL_TOK": "literal-mcp-secret"}
				}
			}`),
		},
		cmd("mcp-global-1"))
	if he != nil || mcpUpdate1.Digest == "" || mcpUpdate1.ConfigGeneration <= trustRes.ConfigGeneration {
		t.Fatalf("mcp.config.update: %+v err=%v", mcpUpdate1, he)
	}
	if strings.Contains(string(mcpUpdate1.Servers), "literal-mcp-secret") || !strings.Contains(string(mcpUpdate1.Servers), "{env:MY_ENV}") {
		t.Fatalf("mcp.config.update redaction failed: %s", string(mcpUpdate1.Servers))
	}
	// Stale digest fails with CONFLICT.
	_, mcpConflict, _ := callDaemonRPC[hostapi.MCPConfigView](t, cli, tokAdmin, hostapi.MethodMCPConfigUpdate,
		hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: "", Servers: json.RawMessage(`{}`)},
		cmd("mcp-global-stale"))
	if mcpConflict == nil || mcpConflict.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale mcp.config.update: got %v, want PRECONDITION_FAILED", mcpConflict)
	}
	// Verify live workspace Engine picked up the global MCP server via ReloadMCPConfig!
	statesWS1, err := d.Workspaces().Engines()[open1.Workspace.WorkspaceID].MCPServerStates(context.Background(), "")
	if err != nil || len(statesWS1) != 1 || statesWS1[0].ID != "demo" {
		t.Fatalf("ws1 live MCP states after global update = %+v err=%v, want [demo]", statesWS1, err)
	}

	// ---- 6. plugins.desired.update (single-writer plugins.json CAS + multi-Engine reconcile + honest degraded reporting) ----
	// Disable test.toggle across BOTH open workspaces (ws1 & ws2).
	plugOff, he, _ := callDaemonRPC[hostapi.PluginsDesiredUpdateResult](t, cli, tokAdmin, hostapi.MethodPluginsDesiredUpdate,
		hostapi.PluginsDesiredUpdateRequest{PluginID: "test.toggle", Enabled: false, ExpectedDigest: ""},
		cmd("plug-off-1"))
	if he != nil || plugOff.Enabled || plugOff.Digest == "" || len(plugOff.Workspaces) != 2 {
		t.Fatalf("plugins.desired.update disable: %+v err=%v", plugOff, he)
	}
	for _, w := range plugOff.Workspaces {
		if w.ObservedGeneration != plugOff.DesiredGeneration || w.Degraded || w.FailureCount != 0 {
			t.Fatalf("disable reconcile view unexpected: %+v", w)
		}
	}
	if plugWS1.stops.Load() != 1 || plugWS2.stops.Load() != 1 {
		t.Fatalf("expected Stop called once per open Engine, got ws1=%d ws2=%d", plugWS1.stops.Load(), plugWS2.stops.Load())
	}

	// Stale expectedDigest -> CONFLICT!
	_, plugConflict, _ := callDaemonRPC[hostapi.PluginsDesiredUpdateResult](t, cli, tokAdmin, hostapi.MethodPluginsDesiredUpdate,
		hostapi.PluginsDesiredUpdateRequest{PluginID: "test.toggle", Enabled: true, ExpectedDigest: ""},
		cmd("plug-on-stale"))
	if plugConflict == nil || plugConflict.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale plugins.desired.update: got %v, want PRECONDITION_FAILED", plugConflict)
	}

	// Inject start failure ONLY on ws2, then re-enable test.toggle -> ws1 healthy, ws2 honestly degraded!
	failWS2Start.Store(true)
	plugOn, he, _ := callDaemonRPC[hostapi.PluginsDesiredUpdateResult](t, cli, tokAdmin, hostapi.MethodPluginsDesiredUpdate,
		hostapi.PluginsDesiredUpdateRequest{PluginID: "test.toggle", Enabled: true, ExpectedDigest: plugOff.Digest},
		cmd("plug-on-partial"))
	if he != nil || !plugOn.Enabled || plugOn.DesiredGeneration <= plugOff.DesiredGeneration || len(plugOn.Workspaces) != 2 {
		t.Fatalf("plugins.desired.update re-enable: %+v err=%v", plugOn, he)
	}
	var sawWS1Healthy, sawWS2Degraded bool
	for _, w := range plugOn.Workspaces {
		if w.WorkspaceID == open1.Workspace.WorkspaceID {
			if w.Degraded || w.FailureCount != 0 {
				t.Fatalf("ws1 should stay healthy, got %+v", w)
			}
			sawWS1Healthy = true
		}
		if w.WorkspaceID == open2.Workspace.WorkspaceID {
			if !w.Degraded || w.FailureCount == 0 {
				t.Fatalf("ws2 should report degraded with failureCount>0, got %+v", w)
			}
			sawWS2Degraded = true
		}
	}
	if !sawWS1Healthy || !sawWS2Degraded {
		t.Fatalf("missing workspace reconcile views: %+v", plugOn.Workspaces)
	}

	// daemon.health reflects bumped configGeneration.
	health, he, _ := callDaemonRPC[hostapi.DaemonHealthView](t, cli, tokAdmin, hostapi.MethodDaemonHealth,
		hostapi.DaemonHealthRequest{}, nil)
	if he != nil || health.ConfigGeneration != plugOn.DesiredGeneration {
		t.Fatalf("daemon.health configGeneration = %d, want %d (err=%v)", health.ConfigGeneration, plugOn.DesiredGeneration, he)
	}
}

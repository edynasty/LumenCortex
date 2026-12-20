package backend

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// writeJSONFile writes v as the configuration file at path.
func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// credentialConfigured reports whether the daemon's credential store holds name.
func (f *daemonFixture) credentialConfigured(t *testing.T, name string) bool {
	t.Helper()
	view, err := f.control(t).CredentialsStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range view.Credentials {
		if item.Name == name && item.Configured {
			return true
		}
	}
	return false
}

// testProvider is one provider entry with settings pointing at an unreachable local base URL.
func testProvider(name string, settings map[string]any) map[string]any {
	if settings == nil {
		settings = map[string]any{}
	}
	settings["baseURL"] = "http://127.0.0.1:9/v1"
	return map[string]any{
		"name": name, "package": config.PackageOpenAICompatible, "settings": settings,
		"models": map[string]any{"m": map[string]any{"name": "M", "modelID": "m"}},
	}
}

// NEON-W3S1-01: workspace configuration and credential writes go to the attached workspace and
// succeed; the secret value never reaches the file.
func TestDaemonWorkspaceScopeConfigAndCredentialWrites(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	path := filepath.Join(f.ws, config.FileName)
	writeJSONFile(t, path, map[string]any{"$schema": ProviderConfigSchema, "providers": map[string]any{"wsprov": testProvider("Workspace Provider", nil)}})

	doc, err := f.r.ProviderCatalogScope("workspace")
	if err != nil {
		t.Fatal(err)
	}
	p := doc.Catalog.Providers["wsprov"]
	p.Name = "Renamed Workspace Provider"
	doc.Catalog.Providers["wsprov"] = p
	if _, err := f.r.SaveProviderCatalogScope("workspace", doc); err != nil {
		t.Fatalf("SaveProviderCatalogScope(workspace): %v", err)
	}
	if !strings.Contains(readFileString(t, path), "Renamed Workspace Provider") {
		t.Fatal("the workspace file was not written")
	}

	const secret = "ws-secret-value-r2"
	name := credentialName("workspace", "wsprov")
	status, err := f.r.SaveProviderCredential("workspace", "wsprov", secret)
	if err != nil || !status.Set || status.Source != credentialSourceStored {
		t.Fatalf("SaveProviderCredential(workspace) = %+v, %v", status, err)
	}
	disk := readFileString(t, path)
	if !strings.Contains(disk, credentialRefPrefix+name+"}") || strings.Contains(disk, secret) {
		t.Fatalf("workspace file after save: %s", disk)
	}
	if !f.credentialConfigured(t, name) {
		t.Fatal("the key was not stored")
	}

	status, err = f.r.RemoveProviderCredential("workspace", "wsprov")
	if err != nil || status.Set || status.Source != credentialSourceNone {
		t.Fatalf("RemoveProviderCredential(workspace) = %+v, %v", status, err)
	}
	if f.credentialConfigured(t, name) || strings.Contains(readFileString(t, path), name) {
		t.Fatal("the reference or the stored key survived the removal")
	}
}

// NEON-W3S1-01: a refused config.patch leaves the store as it was. A key stored into an empty slot
// is removed again, an existing slot is never deleted, and a removal deletes nothing.
func TestDaemonCredentialWritesOnRefusedPatchLeaveNoOrphanOrLoss(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	path := filepath.Join(f.ws, config.FileName)
	name := credentialName("workspace", "wsprov")
	// concurrency is global-only: Core refuses any workspace config.patch carrying it.
	refused := map[string]any{"$schema": ProviderConfigSchema, "concurrency": map[string]any{"maxAgents": 2},
		"providers": map[string]any{"wsprov": testProvider("Workspace Provider", nil)}}
	writeJSONFile(t, path, refused)

	if _, err := f.r.SaveProviderCredential("workspace", "wsprov", "fresh-key"); err == nil {
		t.Fatal("the refused config.patch was not reported")
	}
	if f.credentialConfigured(t, name) {
		t.Fatal("a key stored for a refused patch was left orphaned")
	}

	control := f.control(t)
	if _, err := control.CredentialsSet(t.Context(), hostapi.CredentialsSetRequest{Name: name, Value: "existing-key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.SaveProviderCredential("workspace", "wsprov", "replacement-key"); err == nil {
		t.Fatal("the refused config.patch was not reported")
	}
	if !f.credentialConfigured(t, name) {
		t.Fatal("an existing key was deleted after a refused patch")
	}

	refused["providers"] = map[string]any{"wsprov": testProvider("Workspace Provider", map[string]any{"apiKey": credentialRefPrefix + name + "}"})}
	writeJSONFile(t, path, refused)
	before := readFileString(t, path)
	if _, err := f.r.RemoveProviderCredential("workspace", "wsprov"); err == nil {
		t.Fatal("the refused config.patch was not reported")
	}
	if !f.credentialConfigured(t, name) || readFileString(t, path) != before {
		t.Fatal("a refused removal deleted the key or changed the file")
	}
}

// NEON-W3S1-02 against the Core 1.7 daemon: a configuration with a literal provider header (shown as
// "[redacted]") is written back through every Desktop save and the stored literal survives on disk;
// a "[redacted]" marker for a header with no stored value is refused and changes nothing.
func TestDaemonRedactedHeadersRoundTripAndForgedMarkerRefused(t *testing.T) {
	const marker = "[redacted]"
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	gdir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	gpath := filepath.Join(gdir, config.FileName)
	var file map[string]any
	if err := json.Unmarshal([]byte(readFileString(t, gpath)), &file); err != nil {
		t.Fatal(err)
	}
	const headerSecret = "real-header-secret-r2"
	file["providers"] = map[string]any{"hdrprov": testProvider("Header Provider", map[string]any{"headers": map[string]any{"X-Custom-Auth": headerSecret, "X-Empty": ""}})}
	writeJSONFile(t, gpath, file)
	literalKept := func(step string) {
		t.Helper()
		var disk config.File
		if err := json.Unmarshal([]byte(readFileString(t, gpath)), &disk); err != nil {
			t.Fatal(err)
		}
		headers := disk.Providers["hdrprov"].Settings.Headers
		if headers["X-Custom-Auth"] != headerSecret || headers["X-Empty"] != "" || len(headers) != 2 {
			t.Fatalf("%s: headers on disk %v", step, headers)
		}
	}

	state, err := f.r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.SaveConcurrency(state.GlobalDigest, AgentConcurrency{MaxAgents: 3, MaxChildrenPerParent: 2}); err != nil {
		t.Fatalf("SaveConcurrency with a literal header: %v", err)
	}
	literalKept("SaveConcurrency")
	if limits := readFileString(t, gpath); !strings.Contains(limits, `"maxAgents": 3`) && !strings.Contains(limits, `"maxAgents":3`) {
		t.Fatalf("concurrency not saved: %s", limits)
	}
	doc, err := f.r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.SaveProviderCatalogScope("global", doc); err != nil {
		t.Fatalf("SaveProviderCatalogScope with a literal header: %v", err)
	}
	literalKept("SaveProviderCatalogScope")
	if _, err := f.r.SaveProviderCredential("global", "hdrprov", "stored-key"); err != nil {
		t.Fatalf("SaveProviderCredential with a literal header: %v", err)
	}
	literalKept("SaveProviderCredential")
	if !f.credentialConfigured(t, credentialName("global", "hdrprov")) {
		t.Fatal("the stored key is missing")
	}

	// A marker the daemon did not issue: X-Forged has no stored value in this scope.
	_, view, err := f.r.daemonConfigView(t.Context(), f.r.currentWorkspace())
	if err != nil {
		t.Fatal(err)
	}
	var forged config.File
	if err := json.Unmarshal(view.GlobalDocument, &forged); err != nil {
		t.Fatal(err)
	}
	if got := forged.Providers["hdrprov"].Settings.Headers["X-Custom-Auth"]; got != marker {
		t.Fatalf("config.get shows the literal header as %q", got)
	}
	forged.Providers["hdrprov"].Settings.Headers["X-Forged"] = marker
	raw, err := json.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	before := readFileString(t, gpath)
	if _, err := f.r.daemonPatchDocument(t.Context(), "global", view.GlobalDigest, raw); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("forged marker = %v, want INVALID_ARGUMENT", err)
	}
	if readFileString(t, gpath) != before {
		t.Fatal("a refused forged marker changed the global file")
	}
	if strings.Contains(before, marker) {
		t.Fatalf("a marker reached the file: %s", before)
	}
}

// CORE-GAP-W3-01 against the Core 1.7 daemon: config.get answers for a provider without settings,
// and the daemon keeps serving afterwards.
func TestDaemonConfigGetProviderWithoutSettings(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t) // writes the global file this test then edits
	gdir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	gpath := filepath.Join(gdir, config.FileName)
	var file map[string]any
	if err := json.Unmarshal([]byte(readFileString(t, gpath)), &file); err != nil {
		t.Fatal(err)
	}
	file["providers"] = map[string]any{"bare": map[string]any{
		"name": "Bare", "package": config.PackageOpenAICompatible,
		"models": map[string]any{"m": map[string]any{"name": "M", "modelID": "m"}},
	}}
	writeJSONFile(t, gpath, file)
	doc, err := f.r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatalf("config.get with a provider without settings: %v", err)
	}
	if _, ok := doc.Catalog.Providers["bare"]; !ok {
		t.Fatalf("provider missing from the catalog: %+v", doc.Catalog)
	}
	if _, err := f.control(t).DaemonHealth(t.Context()); err != nil {
		t.Fatalf("daemon after config.get: %v", err)
	}
	if _, err := f.r.ConfigState(); err != nil {
		t.Fatalf("second config.get: %v", err)
	}
}

// NEON-W3S1-03: the panel's namespace is the one the handshake issued, and the daemon accepts it
// (it refuses a namespace it did not issue with RECONCILIATION_REQUIRED).
func TestDaemonRecoveryCapabilitiesCarryHandshakeNamespace(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	caps, err := f.r.RecoveryChildCapabilityStatus(f.r.Generation())
	if err != nil {
		t.Fatal(err)
	}
	if caps.CommandNamespace == "" {
		t.Fatal("no command namespace")
	}
	parent, err := f.r.CreateSession(ctx, "parent session")
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.r.CreateSession(ctx, "child session")
	if err != nil {
		t.Fatal(err)
	}
	req := hostapi.RecoveryChildInspectRequest{
		Scope: hostapi.Scope{SessionID: child.ID}, ParentID: parent.ID, RunID: "run-1", RunEpoch: "1",
		SubjectRevision: "sha256:" + strings.Repeat("0", 64), ExecutionID: "exec-1",
	}
	_, _, minted := f.r.RecoveryChildInspectCommand(ctx, f.r.Generation(),
		hostapi.RecoveryCommandRef{CommandNamespace: "desktop-550e8400-e29b-41d4-a716-446655440000", CommandID: "recovery-inspect-1"}, req)
	if !isHostCode(minted, hostapi.CodeReconciliationRequired) {
		t.Fatalf("a namespace the daemon did not issue = %v, want RECONCILIATION_REQUIRED", minted)
	}
	_, _, issued := f.r.RecoveryChildInspectCommand(ctx, f.r.Generation(),
		hostapi.RecoveryCommandRef{CommandNamespace: caps.CommandNamespace, CommandID: "recovery-inspect-2"}, req)
	if issued == nil || isHostCode(issued, hostapi.CodeReconciliationRequired) {
		// The subject is fabricated, so the command still refuses, but on the subject, not the namespace.
		t.Fatalf("the handshake namespace was refused as foreign: %v", issued)
	}
}

// NEON-W3S1-04: a daemon session without its executable refuses every global and workspace binding
// with the setup error and writes nothing locally; the status reads the mode fixed at New.
func TestDaemonSessionWithoutExecutableNeverFallsBack(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "user-state"))
	t.Setenv(DesktopHostEnv, "daemon")
	t.Setenv(DaemonBinaryEnv, "")
	t.Setenv("PATH", t.TempDir())
	gdir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	gpath := filepath.Join(gdir, config.FileName)
	seed := `{"providers":{"localprov":{"name":"Local","package":"openai-compatible","settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m":{"name":"M","modelID":"m"}}}}}`
	if err := os.WriteFile(gpath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	listing := func() []string {
		var out []string
		_ = filepath.Walk(root, func(p string, _ os.FileInfo, _ error) error { out = append(out, p); return nil })
		return out
	}
	before := listing()

	r := New()
	if !r.InDaemonSession() || r.daemonInitErr == nil || !isHostCode(r.daemonInitErr, hostapi.CodeUnavailable) {
		t.Fatalf("session=%v err=%v", r.InDaemonSession(), r.daemonInitErr)
	}
	ctx := context.Background()
	refusals := map[string]error{}
	_, refusals["ConfigState"] = r.ConfigState()
	_, refusals["ProviderCatalogScope"] = r.ProviderCatalogScope("global")
	_, refusals["SaveConcurrency"] = r.SaveConcurrency("", AgentConcurrency{MaxAgents: 2, MaxChildrenPerParent: 2})
	_, refusals["GetProviderCredentialStatus"] = r.GetProviderCredentialStatus("global", "localprov")
	_, refusals["SaveProviderCredential"] = r.SaveProviderCredential("global", "localprov", "secret-written-locally")
	_, refusals["RemoveProviderCredential"] = r.RemoveProviderCredential("global", "localprov")
	_, refusals["ReadProgramDebugHost"] = r.ReadProgramDebugHost(ctx)
	_, refusals["Agents"] = r.Agents()
	_, refusals["AgentPresets"] = r.AgentPresets()
	_, refusals["OpenWorkspace"] = r.OpenWorkspace(ctx, t.TempDir())
	for name, err := range refusals {
		if err == nil {
			t.Errorf("%s answered without the daemon", name)
		}
	}
	if got := readFileString(t, gpath); got != seed {
		t.Fatalf("the global file changed: %s", got)
	}
	if after := listing(); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatalf("files were written locally:\nbefore %v\nafter  %v", before, after)
	}
	st, err := r.DaemonStatus(ctx)
	if err != nil || st.Mode != "daemon" || st.Connected || st.Error == "" {
		t.Fatalf("DaemonStatus = %+v, %v", st, err)
	}

	// The mode is the one New fixed: an Embedded Runtime stays Embedded, without a panic.
	t.Setenv(DesktopHostEnv, "")
	embedded := New()
	t.Setenv(DesktopHostEnv, "daemon")
	if st, err := embedded.DaemonStatus(ctx); err != nil || st.Mode != "embedded" {
		t.Fatalf("Embedded DaemonStatus = %+v, %v", st, err)
	}
}

// NEON-W3S1-07: a failed workspace.release is shown in the status; the next successful one clears it.
func TestDaemonStatusShowsReleaseFailureUntilNextRelease(t *testing.T) {
	ctx := context.Background()
	r := &Runtime{daemonRequested: true, daemon: &daemonConn{}}
	r.releaseAttachment(ctx, daemonAttachment{AttachmentID: "att", ServerInstanceID: "srv"}, "srv")
	if st, err := r.DaemonStatus(ctx); err != nil || st.LastReleaseError == "" {
		t.Fatalf("release failure not shown: %+v, %v", st, err)
	}

	f := newDaemonFixture(t)
	f.open(t)
	f.r.daemonStatusMu.Lock()
	f.r.lastReleaseError = "an earlier release failed"
	f.r.daemonStatusMu.Unlock()
	other := filepath.Join(f.root, "project2")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.OpenWorkspace(ctx, other); err != nil {
		t.Fatal(err)
	}
	st, err := f.r.DaemonStatus(ctx)
	if err != nil || st.LastReleaseError != "" {
		t.Fatalf("a successful release did not clear the failure: %+v, %v", st, err)
	}
}

// lspSyncDaemon is a daemon whose session checkout holds a revision of the file the main checkout
// does not have. It records the LSP requests it is sent.
type lspSyncDaemon struct {
	mu        sync.Mutex
	revision  string
	published bool
	synced    bool
	diagnose  []hostapi.LSPDiagnosticsRequest
	syncs     []hostapi.LSPSyncDiskRequest
}

var lspTarget = hostapi.LSPRef{ServerInstanceID: "srv-1", Language: "go", Generation: "1"}

func (d *lspSyncDaemon) serve(t *testing.T) *hostclient.Client {
	t.Helper()
	supported := hostapi.SupportedCapabilities()
	caps := make([]hostapi.CapabilityStatus, len(supported))
	for i, name := range supported {
		caps[i] = hostapi.CapabilityStatus{Name: name, Supported: true, Available: true, Permitted: true}
	}
	handshake := hostapi.HandshakeResponse{HostAPI: hostapi.APIVersion, Transport: hostapi.TransportDaemon, ServerInstanceID: "srv-1",
		CommandNamespace: "gns_test", Workspace: hostapi.WorkspaceView{WorkspaceID: "ws-1"}, Capabilities: caps}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		answer := func(payload any, receipt *hostapi.CommandReceipt) {
			raw, _ := json.Marshal(payload)
			_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: raw, Receipt: receipt})
		}
		if req.URL.Path == "/host/handshake" {
			answer(handshake, nil)
			return
		}
		var wire hostapi.IPCRequest
		if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		target := lspTarget
		switch method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]; method {
		case hostapi.MethodLSPStatus:
			answer(hostapi.LSPStatusView{Complete: true, Items: []hostapi.LSPServerView{{Language: "go", Name: "gopls", State: "idle", Ready: true, Target: &target}}}, nil)
		case hostapi.MethodLSPDiagnostics:
			var r hostapi.LSPDiagnosticsRequest
			_ = json.Unmarshal(wire.Params, &r)
			d.diagnose = append(d.diagnose, r)
			view := hostapi.LSPDiagnosticsView{State: "not-published", Target: &target, Revision: d.revision, Complete: true, Diagnostics: []hostapi.LSPDiagnosticView{}}
			if d.synced || d.published {
				view.State, view.PublishedRevision = "published", d.revision
				view.Diagnostics = []hostapi.LSPDiagnosticView{{Message: "from the worktree", Severity: 1}}
			}
			answer(view, nil)
		case hostapi.MethodLSPSyncDisk:
			var r hostapi.LSPSyncDiskRequest
			_ = json.Unmarshal(wire.Params, &r)
			d.syncs = append(d.syncs, r)
			receipt := &hostapi.CommandReceipt{CommandNamespace: wire.Command.CommandNamespace, CommandID: wire.Command.CommandID,
				Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded}
			if r.ExpectedRevision != d.revision {
				receipt.Phase, receipt.Outcome, receipt.Error = hostapi.PhaseRejected, "", hostapi.NewError(hostapi.CodePreconditionFailed, "")
				answer(nil, receipt)
				return
			}
			d.synced = true
			answer(hostapi.LSPSyncDiskResult{Target: r.Target, Revision: d.revision, DocumentVersion: "2"}, receipt)
		default:
			t.Errorf("unexpected RPC %s", method)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{Token: "fixture", DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dial net.Dialer
		return dial.DialContext(ctx, "tcp", server.Listener.Addr().String())
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	client, err := hostclient.Dial(t.Context(), tr, "lsp-test", "0")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// NEON-W3S1-05: a worktree session's syncDisk pins Core's revision of the session checkout. Nothing
// is read from the main checkout (it does not even exist here), and a published view is not synced.
func TestDaemonLSPSyncDiskUsesSessionCheckoutRevision(t *testing.T) {
	for _, published := range []bool{false, true} {
		tr := &lspSyncDaemon{revision: "sha256:" + strings.Repeat("a", 64), published: published}
		client := tr.serve(t)
		r := &Runtime{daemonRequested: true, daemon: &daemonConn{}, host: &hostAdapter{client: client, daemon: true},
			attachment: daemonAttachment{WorkspaceID: "ws-1", AttachmentID: "att-1"}, workspace: filepath.Join(t.TempDir(), "missing-main-checkout")}
		res, err := r.LSPDiagnosticsStatus(t.Context(), "sess-wt", "pkg/main.go", "", true)
		if err != nil {
			t.Fatalf("published=%v: %v", published, err)
		}
		if res.State != LSPDiagPublished || len(res.Diagnostics) != 1 || res.Revision != tr.revision {
			t.Fatalf("published=%v: result %+v", published, res)
		}
		if published {
			if len(tr.syncs) != 0 || len(tr.diagnose) != 1 {
				t.Fatalf("a published view was synced: syncs=%d reads=%d", len(tr.syncs), len(tr.diagnose))
			}
			continue
		}
		if len(tr.syncs) != 1 {
			t.Fatalf("syncs = %d, want 1", len(tr.syncs))
		}
		s := tr.syncs[0]
		if s.Scope.SessionID != "sess-wt" || s.ExpectedRevision != tr.revision || s.Path != "pkg/main.go" || s.Target != lspTarget {
			t.Fatalf("sync request = %+v", s)
		}
		if len(tr.diagnose) != 2 || tr.diagnose[0].ExpectedRevision != "" || tr.diagnose[1].ExpectedRevision != tr.revision || tr.diagnose[1].Scope.SessionID != "sess-wt" {
			t.Fatalf("diagnostics reads = %+v", tr.diagnose)
		}
	}
}

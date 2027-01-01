package backend

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDaemonConfigCredentialsWithoutWorkspaceAndTrust(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := t.Context()
	if _, err := f.r.ConfigState(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.GetProviderCredentialStatus("global", "fixture"); err == nil {
		t.Fatal("missing provider status unexpectedly succeeded")
	}
	c := f.control(t)
	if _, err := c.ConfigSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigGet(ctx, hostapi.ConfigGetRequest{}); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	f.trust(t)
	state, err := f.r.ConfigState()
	if err != nil || !state.Trusted {
		t.Fatalf("trusted config state: trusted=%v err=%v", state.Trusted, err)
	}
}

func TestDaemonConfigYAMLTrustAndClosedWorkspace(t *testing.T) {
	f := newDaemonFixture(t)
	path := filepath.Join(f.root, "config", "lumencortex", "lumencortex.yml")
	writeFile(t, path, `# user catalog
providers:
  p:
    settings: {baseURL: 'http://127.0.0.1:1/v1'}
    models: {a: {}}
roles: {default: p/a}
`)
	f.open(t)
	state, err := f.r.ConfigState()
	if err != nil || state.GlobalPath != path || state.Model != "p/a" {
		t.Fatalf("selected settings: path=%q, model=%q, error=%v", state.GlobalPath, state.Model, err)
	}
	trusted, err := f.r.TrustWorkspace(state.GlobalDigest, f.r.Generation())
	if err != nil || !trusted.Trusted || trusted.GlobalPath != path || trusted.GlobalDigest == state.GlobalDigest {
		t.Fatalf("trust did not update the selected file: %v", err)
	}
	// Close at Core without clearing Desktop's attachment. The optional
	// workspace is now absent; only global editing remains valid.
	closed, err := f.control(t).WorkspaceClose(t.Context(), hostapi.WorkspaceCloseRequest{Scope: *f.r.attachedScope(), Confirm: true})
	if err != nil || !closed.Closed {
		t.Fatalf("close fixture workspace: %+v, %v", closed, err)
	}
	state, err = f.r.SaveConcurrency(trusted.GlobalDigest, AgentConcurrency{MaxAgents: 5, MaxChildrenPerParent: 2})
	if err != nil || state.Workspace != "" || state.WorkspacePath != "" || state.Trusted || state.Concurrency.Current.MaxAgents != 5 {
		t.Fatalf("global settings after close: workspace=%q, limits=%+v, error=%v", state.Workspace, state.Concurrency, err)
	}
	doc, err := f.r.ProviderCatalogScope("global")
	if err != nil || doc.Path != path {
		t.Fatalf("global catalog after close: %v", err)
	}
	provider := doc.Catalog.Providers["p"]
	provider.Name = "Updated"
	doc.Catalog.Providers["p"] = provider
	if saved, err := f.r.SaveProviderCatalogScope("global", doc); err != nil || saved.Catalog.Providers["p"].Name != "Updated" {
		t.Fatalf("save global catalog after close: %v", err)
	}
	catalog, err := f.r.Agents()
	if err != nil {
		t.Fatal(err)
	}
	ask := findAgent(t, catalog, "ask")
	ask.Effort = "medium"
	if catalog, err = f.r.SaveAgent(catalog.GlobalDigest, ask); err != nil || findAgent(t, catalog, "ask").Effort != "medium" {
		t.Fatalf("save global agent after close: %v", err)
	}
	policy, err := f.r.ToolPermissions()
	if err != nil || policy.Scope != "global" {
		t.Fatalf("read policy after close: %+v, %v", policy, err)
	}
	policy.Disabled = []string{"bash"}
	if saved, err := f.r.SaveToolPermissions(policy); err != nil || len(saved.Disabled) != 1 || saved.Disabled[0] != "bash" {
		t.Fatalf("save global policy after close: %+v, %v", saved, err)
	}
	before := readFile(t, path)
	if _, err := f.r.SaveProviderCatalogScope("workspace", ProviderCatalogDocument{}); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("saved a workspace catalog without a workspace: %v", err)
	}
	if _, err := f.r.SaveToolPermissions(ToolPermissions{Scope: "workspace"}); err == nil {
		t.Fatal("saved a policy for a closed workspace")
	}
	if _, err := f.r.TrustWorkspace(policy.GlobalDigest, f.r.Generation()); err == nil {
		t.Fatal("trusted a closed workspace")
	}
	if !strings.Contains(before, "# user catalog") || readFile(t, path) != before {
		t.Fatal("global comment lost or workspace write redirected to global")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), config.FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected JSON sibling: %v", err)
	}
}

func TestDaemonConfigDiagnosticsKeepPathsNotValues(t *testing.T) {
	f := newDaemonFixture(t)
	f.control(t)
	dir := filepath.Join(f.root, "config", "lumencortex")
	yaml := filepath.Join(dir, "lumencortex.yaml")
	jsonPath := filepath.Join(dir, config.FileName)
	for _, contents := range []string{"providers: [PRIVATE", "providers: {p: {settings: {apiKey: PRIVATE}}}"} {
		writeFile(t, yaml, contents)
		_, err := f.r.ConfigState()
		if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || !strings.Contains(err.Error(), yaml) || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatal("missing path or unsafe diagnostic for invalid YAML")
		}
	}
	writeFile(t, jsonPath, `{}`)
	_, err := f.r.ConfigState()
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || !strings.Contains(err.Error(), "ambiguous configuration") || !strings.Contains(err.Error(), yaml) || !strings.Contains(err.Error(), jsonPath) || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatal("config.get did not return both conflicting paths safely")
	}
}

func TestDaemonResourceLimitsSurviveConcurrencyEdit(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	state, err := f.r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	limits := state.Concurrency
	if limits.Current != limits.Default || limits.Default != (AgentConcurrency{MaxAgents: 16, MaxChildrenPerParent: 8}) ||
		limits.Max != (AgentConcurrency{MaxAgents: 64, MaxChildrenPerParent: 32}) {
		t.Fatalf("unexpected concurrency limits: %+v", limits)
	}
	if _, err := f.r.SaveConcurrency(state.GlobalDigest, limits.Max); err != nil {
		t.Fatal(err)
	}
	eff, _, err := f.r.daemonEffective(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if eff.Concurrency != limits.Max || eff.Execution.MaxConcurrentJobs != 16 || eff.Execution.JobOutputBytes != 16<<20 ||
		eff.LSP.MaxServers != 16 || eff.LSP.IdleTimeoutSeconds != 1800 || eff.LSP.StartTimeoutSeconds != 45 || eff.LSP.RequestTimeoutSeconds != 30 ||
		eff.DAP.LifetimeSeconds != 3600 || eff.DAP.AllowEvaluate == nil || !*eff.DAP.AllowEvaluate {
		t.Fatalf("unexpected resource limits after save: concurrency=%+v execution=%+v lsp=%+v dap=%+v", eff.Concurrency, eff.Execution, eff.LSP, eff.DAP)
	}
}

func TestDaemonCredentialSetIsWriteOnly(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	const secret = "never-echo-fixture-secret"
	// A malformed/missing provider must fail without storing the value.
	if _, err := f.r.SaveProviderCredential("global", "missing", secret); err == nil {
		t.Fatal("missing provider accepted")
	}
	view, err := f.control(t).CredentialsStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), secret) {
		t.Fatal("credential value leaked in status response")
	}
}

func TestDaemonGlobalCatalogPatchAndCredentialValueStaysOutOfResponses(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	c := f.control(t)
	initial, err := c.ConfigGet(t.Context(), hostapi.ConfigGetRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(initial.GlobalDocument, &file); err != nil {
		t.Fatal(err)
	}
	// The provider carries settings: the pinned daemon's config.get dereferences Provider.Settings
	// (internal/daemon redactConfigFile) and drops the connection for a provider without them
	// (recorded as a Core gap in the DESK-W3-SubWP1 report).
	file["providers"] = map[string]any{"fixture": map[string]any{"name": "Fixture", "package": config.PackageOpenAICompatible,
		"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
		"models":   map[string]any{"m": map[string]any{"name": "Model", "modelID": "fixture-model"}}}}
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigPatch(t.Context(), hostapi.ConfigPatchRequest{ScopeKind: "global", ExpectedDigest: initial.GlobalDigest, Document: raw}); err != nil {
		t.Fatal(err)
	}
	const secret = "super-secret-fixture-value"
	status, err := f.r.SaveProviderCredential("global", "fixture", secret)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Set || status.Source != credentialSourceStored {
		t.Fatalf("stored status = %#v", status)
	}
	status, err = f.r.GetProviderCredentialStatus("global", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !status.Set || status.Source != credentialSourceStored {
		t.Fatalf("read status = %#v", status)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), secret) {
		t.Fatal("credential value leaked in status")
	}
	if _, err := f.r.RemoveProviderCredential("global", "fixture"); err != nil {
		t.Fatal(err)
	}
}

func TestDaemonConfigPatchRefusesStaleDigest(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	state, err := f.r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.r.SaveConcurrency("definitely-stale", AgentConcurrency{MaxAgents: 1, MaxChildrenPerParent: 1})
	if err == nil || hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("stale patch error = %v", err)
	}
	_ = state
}

func TestDaemonRecoveryUnknownChildRefusal(t *testing.T) {
	f := newDaemonFixture(t)
	ws := f.open(t)
	_ = ws
	f.trust(t)
	c := f.control(t)
	ref := hostapi.RecoveryCommandRef{CommandNamespace: c.Handshake().CommandNamespace, CommandID: "unknown-child-inspect"}
	_, _, err := f.r.RecoveryChildInspectCommand(t.Context(), f.r.generation, ref, hostapi.RecoveryChildInspectRequest{ParentID: "parent-unknown", RunID: "run", RunEpoch: "epoch", SubjectRevision: "revision", ExecutionID: "execution"})
	if err == nil || hostapi.CodeOf(err) == hostapi.CodeInternal {
		t.Fatalf("unknown child refusal = %v", err)
	}
}

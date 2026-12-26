package backend

import (
	"encoding/json"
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

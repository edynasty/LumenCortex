//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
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

func TestV17ConfigRedactionPreservesSource(t *testing.T) {
	settings := &config.ProviderSettings{Headers: map[string]string{
		"X-Literal": "fixture-value", "X-Empty": "",
		"X-Env": "{env:TEST_HEADER}", "X-Ref": "{secret:TEST_HEADER}",
		"X-Trailing": "{env:A} fixture-secret}", "X-Bad-Env": "{env:9INVALID}", "X-Bad-Secret": "{secret:_invalid}",
	}}
	file := config.File{Providers: map[string]config.Provider{"p": {Settings: settings}}}
	view := redactConfigFile(file, hostapi.APIMinor).Providers["p"].Settings
	if view == nil || view == settings || view.Headers["X-Literal"] != "[redacted]" ||
		view.Headers["X-Env"] != "{env:TEST_HEADER}" || view.Headers["X-Ref"] != "{secret:TEST_HEADER}" {
		t.Fatal("expected independent settings with only literal headers masked")
	}
	for _, key := range []string{"X-Trailing", "X-Bad-Env", "X-Bad-Secret"} {
		if view.Headers[key] != "[redacted]" {
			t.Fatalf("invalid reference in %s was not masked", key)
		}
	}
	if value, ok := view.Headers["X-Empty"]; !ok || value != "" {
		t.Fatal("explicit empty header missing or masked")
	}
	view.Headers["X-Literal"] = "edited"
	if settings.Headers["X-Literal"] != "fixture-value" {
		t.Fatal("redacted projection changed the source document")
	}
}

func TestMCPConfigRejectsLiteralPassphrases(t *testing.T) {
	const marker = "private-passphrase-marker"
	const endpoint = "https://example.invalid/mcp"
	for _, ext := range []string{"json", "yaml"} {
		t.Run(ext, func(t *testing.T) {
			e := p2oNewEnv(t, nil)
			principal, token := e.register(t, "mcp-editor", nil)
			ns := e.handshake(t, token)
			dir, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "mcp."+ext)
			for id, server := range map[string]mcp.Config{
				"query":  {Transport: mcp.TransportHTTP, URL: endpoint + "?passphrase=" + marker},
				"header": {Transport: mcp.TransportHTTP, URL: endpoint, Headers: map[string]string{"X-Passphrase": marker}},
			} {
				servers := mustRawJSON(t, map[string]mcp.Config{"web": server})
				initial := []byte(`{"servers":{}}`)
				invalid := []byte(`{"servers":` + string(servers) + `}`)
				if ext == "yaml" {
					initial = []byte("servers: {}\n")
					invalid = []byte("servers: " + string(servers) + "\n")
				}
				if err := os.WriteFile(path, initial, 0600); err != nil {
					t.Fatal(err)
				}
				raw, he, _ := callDaemonRPCRawVersion(t, e.cli, token, hostapi.APIVersion, hostapi.MethodMCPConfigUpdate,
					hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: p4MCPDigest(initial), Servers: servers},
					&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
				receipt := p2flGlobal(t, e.d, ns, id, principal)
				if he == nil || he.Code != hostapi.CodeInvalidArgument || bytes.Contains(raw, []byte(marker)) ||
					strings.Contains(receipt.ResultJSON, marker) || strings.Contains(receipt.ErrorJSON, marker) {
					t.Fatalf("update accepted or disclosed a literal %s passphrase", id)
				}
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, initial) {
					t.Fatalf("rejected %s changed the document", id)
				}
				if err := os.WriteFile(path, invalid, 0600); err != nil {
					t.Fatal(err)
				}
				raw, he, _ = callDaemonRPCRawVersion(t, e.cli, token, hostapi.APIVersion, hostapi.MethodMCPConfigGet,
					hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal}, nil)
				if he == nil || he.Code != hostapi.CodeInvalidArgument || bytes.Contains(raw, []byte(marker)) {
					t.Fatalf("get accepted or disclosed a stored %s passphrase", id)
				}
			}
		})
	}
}

func TestMCPConfigMaskedDocumentRoundTrip(t *testing.T) {
	for _, ext := range []string{"json", "yaml"} {
		for _, kind := range []string{hostapi.ConfigScopeGlobal, hostapi.ConfigScopeWorkspace} {
			t.Run(kind+"/"+ext, func(t *testing.T) {
				e := p2oNewEnv(t, nil)
				principal, token := e.register(t, "mcp-editor", nil)
				ns := e.handshake(t, token)
				dir, err := config.GlobalDir()
				if err != nil {
					t.Fatal(err)
				}
				if kind == hostapi.ConfigScopeWorkspace {
					dir = e.wsDir
				}
				path := filepath.Join(dir, "mcp."+ext)
				const endpoint = "https://example.invalid/mcp?monkey=banana"
				initial := `{"servers":{"runner":{"command":"helper","args":["serve"],"env":{"MODE":"fixture-mode","BLANK":"","REF":"{env:FOO}","SUFFIX":"{env:A} fixture-secret}"}},"web":{"type":"http","url":"` + endpoint + `","headers":{"Authorization":"Bearer {secret:fixture.service}","X-Author":"fixture-author","X-Custom":"{env:A} fixture-value}"}}}}`
				if ext == "yaml" {
					initial = `servers:
  runner:
    command: helper
    args: [serve]
    env: {MODE: fixture-mode, BLANK: '', REF: '{env:FOO}', SUFFIX: '{env:A} fixture-secret}'}
  web:
    type: http
    url: ` + endpoint + `
    headers:
      Authorization: 'Bearer {secret:fixture.service}' # keep rotation
      X-Author: fixture-author
      X-Custom: '{env:A} fixture-value}'
`
				}
				if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
					t.Fatal(err)
				}
				ws := e.mustOpen(t, token, ns, "open")
				var scope *hostapi.Scope
				if kind == hostapi.ConfigScopeWorkspace {
					scope = &hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
				}
				view, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, token, hostapi.MethodMCPConfigGet,
					hostapi.MCPConfigGetRequest{ScopeKind: kind, Scope: scope}, nil)
				if he != nil || view.Digest == "" || bytes.Contains(view.Servers, []byte("fixture")) {
					t.Fatalf("masked get failed or exposed a value: %v", he)
				}
				var servers map[string]mcp.Config
				if err := json.Unmarshal(view.Servers, &servers); err != nil {
					t.Fatal(err)
				}
				runner, web := servers["runner"], servers["web"]
				if runner.Env["MODE"] != "[redacted]" || runner.Env["REF"] != "{env:FOO}" || web.Headers["Authorization"] != "[redacted]" {
					t.Fatal("unexpected masking of template or literal")
				}
				update := func(id, expected string) (hostapi.MCPConfigView, *hostapi.Error) {
					t.Helper()
					v, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, token, hostapi.MethodMCPConfigUpdate,
						hostapi.MCPConfigUpdateRequest{ScopeKind: kind, Scope: scope, ExpectedDigest: expected, Servers: mustRawJSON(t, servers)},
						&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
					return v, he
				}
				runner.Name = "renamed"
				servers["runner"] = runner
				saved, he := update("edit", view.Digest)
				if he != nil || saved.Digest == view.Digest || bytes.Contains(saved.Servers, []byte("fixture")) ||
					strings.Contains(p2flGlobal(t, e.d, ns, "edit", principal).ResultJSON, "fixture") {
					t.Fatalf("masked save failed or leaked in response/receipt: %v", he)
				}
				disk, digest := p4MCPDisk(t, path)
				env, headers := disk["runner"].Env, disk["web"].Headers
				if blank, present := env["BLANK"]; !present || blank != "" || digest != saved.Digest || disk["runner"].Name != runner.Name ||
					env["MODE"] != "fixture-mode" || env["SUFFIX"] != "{env:A} fixture-secret}" || env["REF"] != "{env:FOO}" ||
					headers["Authorization"] != "Bearer {secret:fixture.service}" || headers["X-Author"] != "fixture-author" || headers["X-Custom"] != "{env:A} fixture-value}" {
					t.Fatal("MCP round trip changed an untouched env or header slot")
				}
				if _, he := update("stale", view.Digest); he == nil || he.Code != hostapi.CodePreconditionFailed {
					t.Fatal("stale masked document passed CAS")
				}
				web.URL = "https://other.invalid"
				servers["web"] = web
				if _, he := update("rebind", digest); he == nil || he.Code != hostapi.CodeInvalidArgument {
					t.Fatal("masked credentials rebound to a different server")
				}
				web.URL = endpoint
				servers["web"] = web
				runner.Env["UNKNOWN"] = "[redacted]"
				if _, he := update("unknown", digest); he == nil || he.Code != hostapi.CodeInvalidArgument {
					t.Fatal("masked nonexistent env key accepted")
				}
				delete(runner.Env, "UNKNOWN")
				previous, err := os.ReadFile(path)
				if err != nil || bytes.Contains(previous, []byte("[redacted]")) || (ext == "yaml" && !bytes.Contains(previous, []byte("# keep rotation"))) {
					t.Fatal("marker saved or YAML comment lost")
				}
				// Slip a disk edit between the private restore and publication.
				external := bytes.ReplaceAll(previous, []byte("fixture-mode"), []byte("other-mode"))
				e.d.coordMu.Lock()
				e.d.testMCPSave = func(path string, configs map[string]mcp.Config, expected string) (string, error) {
					if err := os.WriteFile(path, external, 0600); err != nil {
						return "", err
					}
					if kind == hostapi.ConfigScopeGlobal {
						return mcp.SaveConfigCAS(path, configs, expected)
					}
					return mcp.SaveProjectConfigCAS(path, configs, expected)
				}
				e.d.coordMu.Unlock()
				if _, he := update("race", digest); he == nil || he.Code != hostapi.CodePreconditionFailed {
					t.Fatalf("publication lost the final CAS: %v", he)
				}
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, external) {
					t.Fatal("masked edit overwrote a concurrent writer")
				}
			})
		}
	}
}

func TestConfigPatchNegotiatedVersion(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, token := e.register(t, "config-editor", nil)
	ns := e.handshake(t, token)
	ws := e.mustOpen(t, token, ns, "open")
	scope := &hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.FileName)
	// callDaemonRPC sends the latest version regardless of handshake. Use
	// separate, explicitly versioned sockets for the same principal instead.
	patch := func(version, id, kind, digest, document string) *hostapi.Error {
		t.Helper()
		_, he, _ := callDaemonRPCRawVersion(t, e.cli, token, version, hostapi.MethodConfigPatch,
			hostapi.ConfigPatchRequest{Scope: scope, ScopeKind: kind, ExpectedDigest: digest, Document: json.RawMessage(document)},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
		return he
	}
	const next = `{"concurrency":{"maxAgents":6}}`
	for _, tc := range []struct{ name, document string }{
		{"agent-enabled", `{"agents":{"ask":{"enabled":false}}}`},
		{"agent-model", `{"agents":{"worker":{"model":"@task"}}}`},
		{"agent-tier", `{"agents":{"ask":{"serviceTier":"none"}}}`},
		{"model-tier", `{"providers":{"p":{"models":{"m":{"serviceTier":"priority"}}}}}`},
		{"provider-tier", `{"providers":{"p":{"settings":{"serviceTier":"none"}}}}`},
		{"model-efforts", `{"providers":{"p":{"models":{"m":{"reasoning":{"efforts":[]}}}}}}`},
		{"dap", `{"dap":{"allowEvaluate":false}}`},
		{"execution", `{"execution":{"watchdog":{"enabled":false}}}`},
		{"notebooks", `{"features":{"notebooks":"auto"}}`},
		{"reasoning", `{"reasoning":{"persist":false}}`},
		{"title", `{"title":{"enabled":false}}`},
		{"storage", `{"storage":{"mode":"central"}}`},
		{"compaction", `{"compaction":{"enabled":false}}`},
		{"skills", `{"skills":{"disabled":["review"]}}`},
		{"disabled-tools", `{"disabledTools":["bash"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.document)
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			gen := e.d.ConfigGeneration()
			he := patch("1.8", tc.name, hostapi.ConfigScopeGlobal, config.Digest(raw), next)
			after, err := os.ReadFile(path)
			if he == nil || he.Code != hostapi.CodeVersionIncompatible || err != nil || !bytes.Equal(after, raw) || e.d.ConfigGeneration() != gen {
				t.Fatalf("lossy 1.8 replacement: error=%v, read=%v, unchanged=%v", he, err, bytes.Equal(after, raw))
			}
		})
	}

	// A workspace using 1.9 fields must not lock an unrelated legacy global
	// document. The old client can still read the effective default and save.
	project := filepath.Join(e.wsDir, "lumencortex.yaml")
	yaml := []byte("roles:\n  smol: test/b0\n")
	if err := os.WriteFile(project, yaml, 0o600); err != nil {
		t.Fatal(err)
	}
	const legacy = `{"providers":{"test":{"models":{"b0":{}},"settings":{"headers":{"X-Test":"fixture-value"}}}}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, he, _ := callDaemonRPCRawVersion(t, e.cli, token, "1.8", hostapi.MethodConfigGet, hostapi.ConfigGetRequest{Scope: scope}, nil)
	var reply struct{ Result hostapi.ConfigView }
	if err := json.Unmarshal(raw, &reply); he != nil || err != nil || reply.Result.WorkspaceDigest != config.Digest(yaml) {
		t.Fatalf("1.8 config.get: %v, %v", he, err)
	}
	var oldView struct {
		Features struct{ Notebooks *bool }
	}
	if err := json.Unmarshal(reply.Result.Effective, &oldView); err != nil {
		t.Fatalf("old editor cannot decode effective configuration: %v", err)
	}
	if he := patch("1.8", "legacy", hostapi.ConfigScopeGlobal, reply.Result.GlobalDigest,
		`{"concurrency":{"maxAgents":6},"providers":{"test":{"models":{"b0":{}},"settings":{"headers":{"X-Test":"[redacted]"}}}}}`); he != nil {
		t.Fatal(he)
	}
	doc, err := config.ReadDocument(path)
	if err != nil || doc.File.Concurrency.Limits().MaxAgents != 6 || doc.File.Providers["test"].Settings == nil || doc.File.Providers["test"].Settings.Headers["X-Test"] != "fixture-value" {
		t.Fatalf("legacy edit lost an update or redacted header: %v", err)
	}
	if he := patch("1.8", "lossy-yaml", hostapi.ConfigScopeWorkspace, reply.Result.WorkspaceDigest, "{}"); he == nil || he.Code != hostapi.CodeVersionIncompatible {
		t.Fatalf("legacy workspace replacement: %v", he)
	}
	if he := patch("1.9", "reset-yaml", hostapi.ConfigScopeWorkspace, reply.Result.WorkspaceDigest, "{}"); he != nil {
		t.Fatalf("current editor cannot intentionally remove roles: %v", he)
	}
	if doc, err := config.ReadDocument(project); err != nil || doc.File.Roles != nil {
		t.Fatalf("workspace roles not removed: %v", err)
	}
}

func TestNativeFastNegotiationAndAdmission(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, token := e.register(t, "fast", nil)
	_, reader := e.register(t, "reader", []string{hostapi.CapHandshake, hostapi.CapDaemonDetach, hostapi.CapConfiguration})
	for _, tc := range []struct {
		token, version string
		available      bool
	}{{token, "1.12", false}, {reader, "1.13", false}, {token, "1.13", true}} {
		raw, he, _ := callDaemonRPCRawVersion(t, e.cli, tc.token, tc.version, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
		var view struct{ Result hostapi.ConfigView }
		var eff config.Effective
		if he != nil || json.Unmarshal(raw, &view) != nil || json.Unmarshal(view.Result.Effective, &eff) != nil || len(eff.Catalog) != 1 || eff.Catalog[0].SupportsFast != tc.available {
			t.Fatalf("%s: want Fast availability %v, got %+v: %v", tc.version, tc.available, eff.Catalog, he)
		}
	}
	ns := e.handshake(t, token)
	ws := e.mustOpen(t, token, ns, "open")
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	s, he := e.create(t, token, scope.WorkspaceID, ns, "create")
	if he != nil {
		t.Fatal(he)
	}
	scope.SessionID = s.SessionID
	meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "start"}
	req := hostapi.StartIntentRequest{CommandNamespace: ns, CommandID: meta.CommandID, Scope: scope, Mode: hostapi.ModeInteractive, ServiceTier: "priority"}
	start := func(version string) *hostapi.Error {
		_, he, _ := callDaemonRPCRawVersion(t, e.cli, token, version, hostapi.MethodStartIntent, req, meta)
		return he
	}
	if he := start("1.12"); p2oCode(he) != hostapi.CodeNotSupported {
		t.Fatalf("legacy Start accepted priority: %v", he)
	}
	debug := hostapi.DebugAgentStartRequest{Scope: scope, AttachmentID: ws.AttachmentID, Intent: hostapi.AgentDebugStartIntent{Mode: hostapi.ModeInteractive, ServiceTier: "none"}}
	if _, he, _ := callDaemonRPCRawVersion(t, e.cli, token, "1.12", hostapi.MethodDebugAgentStart, debug, meta); p2oCode(he) != hostapi.CodeNotSupported {
		t.Fatalf("legacy debug accepted explicit off: %v", he)
	}
	req.Harness = "agy"
	if he := start("1.13"); p2oCode(he) != hostapi.CodeNotSupported {
		t.Fatalf("external Start accepted a native tier: %v", he)
	}
	req.Harness, req.ServiceTier = "", "scale"
	if he := start("1.13"); p2oCode(he) != hostapi.CodeInvalidArgument {
		t.Fatalf("non-switch tier: %v", he)
	}
	cost := int64(500_000)
	req.Limits = &hostapi.ExecutionLimits{CostLimit: &cost}
	req.ServiceTier = "priority"
	if he := start("1.13"); p2oCode(he) != hostapi.CodeNotSupported || e.qp.calls.Load() != 0 {
		t.Fatalf("priority with a hard cost ceiling: %v, calls=%d", he, e.qp.calls.Load())
	}
	req.Limits = nil
	meta.CommandID, req.CommandID = "accepted", "accepted"
	if he := start("1.13"); he != nil {
		t.Fatal(he)
	}
	e.settle(t, token, scope, ns, meta.CommandID)
	req.ServiceTier = "none"
	if he := start("1.13"); p2oCode(he) != hostapi.CodeIdempotencyConflict || e.qp.calls.Load() != 1 {
		t.Fatalf("changed tier replay: %v, calls=%d", he, e.qp.calls.Load())
	}
}

func TestConfigPatchPreservesPrivateHarnessLaunchSettings(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, token := e.register(t, "launch-editor", nil)
	ns := e.handshake(t, token)
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.FileName)
	const original = `{"harnesses":{"agy":{"path":"/local/private-executable","args":["acp","private-argument"]},"private-agent":{"path":"/local/private-agent","label":"private-name","args":[],"loginCommand":"private-agent login","authMethod":"private-method","envPassthrough":["PRIVATE_ZONE"]}},"execution":{"pathPrepend":["/local/private-tools"],"env":{"LCX_FIXTURE":"private-value"}}}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"1.9", "1.10", "1.12"} {
		raw, he, _ := callDaemonRPCRawVersion(t, e.cli, token, version, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
		if he != nil || bytes.Contains(raw, []byte("private-")) || bytes.Contains(raw, []byte("PRIVATE_ZONE")) {
			t.Fatalf("%s: config read failed or disclosed launch authority: %v", version, he)
		}
		var view struct{ Result hostapi.ConfigView }
		if err := json.Unmarshal(raw, &view); err != nil {
			t.Fatal(err)
		}
		patch := func(id, document string) *hostapi.Error {
			_, he, _ := callDaemonRPCRawVersion(t, e.cli, token, version, hostapi.MethodConfigPatch, hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: view.Result.GlobalDigest, Document: json.RawMessage(document)}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id + version})
			return he
		}
		for id, document := range map[string]string{
			"replace":     `{"harnesses":{"omp":{"path":"/other/agent"}}}`,
			"register":    `{"harnesses":{"custom":{"path":"/other/agent","loginCommand":"other login"}}}`,
			"redirect":    `{"execution":{"pathPrepend":["/other/tools"]}}`,
			"environment": `{"execution":{"env":{"LCX_FIXTURE":"changed"}}}`,
		} {
			if he := patch(id, document); he == nil || he.Code != hostapi.CodePermissionDenied {
				t.Errorf("%s %s: %v", version, id, he)
			}
		}
		if he := patch("unrelated", `{"execution":{"maxConcurrentJobs":2}}`); he != nil {
			t.Fatal(he)
		}
		doc, err := config.ReadDocument(path)
		launch := doc.File.Harnesses["agy"]
		custom := doc.File.Harnesses["private-agent"]
		if custom.Path != "/local/private-agent" || custom.Label != "private-name" || custom.Args == nil || len(custom.Args) != 0 || custom.LoginCommand != "private-agent login" || custom.AuthMethod != "private-method" || len(custom.EnvPassthrough) != 1 || custom.EnvPassthrough[0] != "PRIVATE_ZONE" {
			t.Fatalf("%s: custom registry settings lost on unrelated edit: %v", version, err)
		}
		exec := doc.File.Execution
		if err != nil || launch.Path != "/local/private-executable" || len(launch.Args) != 2 || launch.Args[1] != "private-argument" || exec == nil || exec.MaxConcurrentJobs != 2 || len(exec.PathPrepend) != 1 || exec.PathPrepend[0] != "/local/private-tools" || exec.Env["LCX_FIXTURE"] != "private-value" {
			t.Fatalf("%s: lost local settings or failed to save edit: %v", version, err)
		}
	}
}

func TestConfigPatchPreservesLocalACPExposure(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, token := e.register(t, "acp-editor", nil)
	ns := e.handshake(t, token)
	ws := e.mustOpen(t, token, ns, "open")
	scope := &hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	global, project := filepath.Join(dir, config.FileName), filepath.Join(e.wsDir, "lumencortex.yaml")
	for _, tc := range []struct{ kind, path, original string }{
		{hostapi.ConfigScopeGlobal, global, `{"acp":{"exposeHarnesses":false}}`},
		{hostapi.ConfigScopeWorkspace, project, "acp:\n  exposeHarnesses: false\n"},
	} {
		if tc.kind == hostapi.ConfigScopeWorkspace {
			// Restore from the exact target, not the other scope or an
			// untrusted project's merged effective view.
			if err := os.WriteFile(global, []byte(`{"acp":{"exposeHarnesses":true}}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, version := range []string{"1.8", "1.18", "1.19"} {
			if err := os.WriteFile(tc.path, []byte(tc.original), 0600); err != nil {
				t.Fatal(err)
			}
			raw, he, _ := callDaemonRPCRawVersion(t, e.cli, token, version, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{Scope: scope}, nil)
			var view struct{ Result hostapi.ConfigView }
			if he != nil || json.Unmarshal(raw, &view) != nil || bytes.Contains(raw, []byte("exposeHarnesses")) {
				t.Fatalf("%s %s: config.get failed or exposed local ACP policy: %v", tc.kind, version, he)
			}
			digest := view.Result.GlobalDigest
			if tc.kind == hostapi.ConfigScopeWorkspace {
				digest = view.Result.WorkspaceDigest
			}
			patch := func(id, document string) *hostapi.Error {
				_, he, _ := callDaemonRPCRawVersion(t, e.cli, token, version, hostapi.MethodConfigPatch,
					hostapi.ConfigPatchRequest{Scope: scope, ScopeKind: tc.kind, ExpectedDigest: digest, Document: json.RawMessage(document)},
					&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id + tc.kind + version})
				return he
			}
			if he := patch("enable", `{"acp":{"exposeHarnesses":true}}`); he == nil || he.Code != hostapi.CodePermissionDenied {
				t.Fatalf("%s %s: ACP override accepted: %v", tc.kind, version, he)
			}
			if he := patch("edit", `{"features":{"notebooks":false}}`); he != nil {
				t.Fatalf("%s %s: unrelated edit: %v", tc.kind, version, he)
			}
			if he := patch("stale", `{}`); he == nil || he.Code != hostapi.CodePreconditionFailed {
				t.Fatalf("%s %s: stale revision accepted: %v", tc.kind, version, he)
			}
			doc, err := config.ReadDocument(tc.path)
			if err != nil || doc.File.ACP == nil || doc.File.ACP.ExposeHarnesses == nil || *doc.File.ACP.ExposeHarnesses || doc.File.Features == nil {
				t.Fatalf("%s %s: unrelated edit lost the opt-out: %+v, %v", tc.kind, version, doc.File.ACP, err)
			}
		}
	}
}

func TestConfigPatchProtectsGlobalDisabledTools(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, admin := e.register(t, "policy-admin", nil)
	_, editor := e.register(t, "config-only", []string{hostapi.CapHandshake, hostapi.CapDaemonDetach, hostapi.CapConfiguration})
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.FileName)
	const original = `{"disabledTools":["bash"]}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	patch := func(token, id, body string) *hostapi.Error {
		t.Helper()
		_, he, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, e.cli, token, hostapi.MethodConfigPatch,
			hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: config.Digest([]byte(original)), Document: json.RawMessage(body)},
			&hostapi.IPCCommandMeta{CommandNamespace: e.handshake(t, token), CommandID: id})
		return he
	}
	if he := patch(admin, "omitted", `{}`); he == nil || he.Code != hostapi.CodeVersionIncompatible {
		t.Fatalf("old editor silently cleared global policy: %v", he)
	}
	if he := patch(editor, "unauthorized", `{"disabledTools":[]}`); he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("config-only client changed tool policy: %v", he)
	}
	if he := patch(admin, "explicit", `{"disabledTools":[]}`); he != nil {
		t.Fatal(he)
	}
	if doc, err := config.ReadDocument(path); err != nil || doc.File.DisabledTools == nil || len(doc.File.DisabledTools) != 0 {
		t.Fatalf("global policy was not explicitly cleared: %v, %v", doc.File.DisabledTools, err)
	}
}

func TestConfigGetMarkdownCatalogFitsIPC(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, token := e.register(t, "config-reader", nil)
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	const document = `{"providers":{"test":{"models":{"b0":{}}}},"agents":{"ask":{"instructions":"Editable inline prompt"},"helper-0":{"effort":"high","model":"test/b0"}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	agents := filepath.Join(dir, "agents")
	if err := os.MkdirAll(agents, 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("x", hostapi.MaxPageBytes/config.MaxCustomAgents)
	for i := range config.MaxCustomAgents {
		md := fmt.Sprintf("---\ndescription: Help with a task.\nenabled: %t\n---\n%s", i%2 == 0, body)
		if err := os.WriteFile(filepath.Join(agents, fmt.Sprintf("helper-%d.md", i)), []byte(md), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	view, he, _ := callDaemonRPC[hostapi.ConfigView](t, e.cli, token, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
	if he != nil {
		t.Fatal(he)
	}
	var eff config.Effective
	if err := json.Unmarshal(view.Effective, &eff); err != nil {
		t.Fatal(err)
	}
	file, err := config.Parse(view.GlobalDocument)
	if err != nil || file.Agents["helper-0"].Effort != "high" || file.Agents["ask"].Instructions != "Editable inline prompt" {
		t.Fatalf("lost editable fields: %v", err)
	}
	if ask, ok := eff.Agent("ask"); !ok || ask.Instructions != "Editable inline prompt" {
		t.Fatal("inline instructions missing from effective view")
	}
	for _, group := range [][]config.AgentInfo{eff.Agents, eff.DisabledAgents} {
		count := 0
		for _, a := range group {
			if !a.Markdown {
				continue
			}
			count++
			if a.Instructions != "" || a.Digest == "" || a.Description != "Help with a task." || len(a.Models) != 1 || a.Models[0].Model != "test/b0" {
				t.Fatalf("bad Markdown projection for %s", a.ID)
			}
		}
		if count != config.MaxCustomAgents/2 {
			t.Fatalf("got %d Markdown entries, want %d", count, config.MaxCustomAgents/2)
		}
	}
}

func TestConfigRefusesIncompatibleInheritedCacheBeforeCommit(t *testing.T) {
	for _, grant := range []bool{false, true} {
		name := "switch-global"
		if grant {
			name = "grant-trust"
		}
		t.Run(name, func(t *testing.T) {
			e := p2oNewEnv(t, nil)
			_, token := e.register(t, "editor", nil)
			ns := e.handshake(t, token)
			ws := e.mustOpen(t, token, ns, "open")
			scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
			dir, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, config.FileName)
			doc, err := config.ReadDocument(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = config.ApplyWorkspaceTrust(&doc.File, e.wsDir, !grant); err != nil {
				t.Fatal(err)
			}
			if doc.File.Providers == nil {
				doc.File.Providers = make(map[string]config.Provider)
			}
			pkg := config.PackageAnthropicMessages
			if grant {
				pkg = config.PackageOpenAIResponses
			}
			doc.File.Providers["cache"] = config.Provider{Package: pkg}
			digest, err := config.Save(path, doc.File, doc.Digest)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(e.wsDir, config.FileName), []byte(`{"providers":{"cache":{"settings":{"promptCache":"1h"}}}}`), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = config.Load(e.wsDir); err != nil {
				t.Fatal(err)
			}
			meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "invalid-edit"}
			var he *hostapi.Error
			if grant {
				_, he, _ = callDaemonRPC[hostapi.ConfigTrustSetResult](t, e.cli, token, hostapi.MethodConfigTrustSet, hostapi.ConfigTrustSetRequest{Scope: scope, Trusted: true, ExpectedGlobalDigest: digest}, meta)
			} else {
				doc.File.Providers["cache"] = config.Provider{Package: config.PackageOpenAIResponses}
				body, err := json.Marshal(doc.File)
				if err != nil {
					t.Fatal(err)
				}
				_, he, _ = callDaemonRPC[hostapi.ConfigPatchResult](t, e.cli, token, hostapi.MethodConfigPatch, hostapi.ConfigPatchRequest{Scope: &scope, ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: digest, Document: body}, meta)
			}
			after, err := config.ReadDocument(path)
			if err != nil || he == nil || he.Code != hostapi.CodeInvalidArgument || after.Digest != digest {
				t.Fatalf("invalid merge was not rejected before publication: %v, %v, unchanged=%v", he, err, after.Digest == digest)
			}
		})
	}
}

func TestV17ConfigProviderRoundTrip(t *testing.T) {
	for _, kind := range []string{hostapi.ConfigScopeGlobal, hostapi.ConfigScopeWorkspace} {
		t.Run(kind, func(t *testing.T) {
			e := p2oNewEnv(t, nil)
			_, token := e.register(t, "config-editor", nil)
			ns := e.handshake(t, token)
			var scope *hostapi.Scope
			dir, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			if kind == hostapi.ConfigScopeWorkspace {
				ws := e.mustOpen(t, token, ns, "open")
				scope = &hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
				dir = e.wsDir
			}
			disk := func(t *testing.T) config.Document {
				t.Helper()
				doc, err := config.ReadDocument(filepath.Join(dir, config.FileName))
				if err != nil {
					t.Fatal(err)
				}
				return doc
			}
			patch := func(t *testing.T, id, digest string, file config.File) (hostapi.ConfigPatchResult, *hostapi.Error) {
				t.Helper()
				raw, err := json.Marshal(file)
				if err != nil {
					t.Fatal(err)
				}
				result, he, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, e.cli, token, hostapi.MethodConfigPatch,
					hostapi.ConfigPatchRequest{Scope: scope, ScopeKind: kind, ExpectedDigest: digest, Document: raw},
					&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
				return result, he
			}
			get := func(t *testing.T, digest string) config.File {
				t.Helper()
				view, he, status := callDaemonRPC[hostapi.ConfigView](t, e.cli, token, hostapi.MethodConfigGet,
					hostapi.ConfigGetRequest{Scope: scope}, nil)
				if status != 200 || he != nil {
					t.Fatalf("config.get: HTTP %d, err=%v", status, he)
				}
				raw, got := view.GlobalDocument, view.GlobalDigest
				if scope != nil {
					raw, got = view.WorkspaceDocument, view.WorkspaceDigest
				}
				if got != digest || bytes.Contains(raw, []byte("fixture-value")) {
					t.Fatal("config.get returned the wrong revision or exposed a literal header")
				}
				file, err := config.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				return file
			}

			t.Run("no-settings", func(t *testing.T) {
				p := config.Provider{Name: "Example", Package: config.PackageOpenAICompatible, Models: map[string]config.Model{"m": {ModelID: "m"}}}
				saved, he := patch(t, "no-settings", disk(t).Digest, config.File{Providers: map[string]config.Provider{"p": p}})
				if he != nil {
					t.Fatal(he)
				}
				got := get(t, saved.Digest).Providers["p"]
				if got.Settings != nil || got.Name != p.Name || got.Package != p.Package || got.Models["m"].ModelID != "m" {
					t.Fatal("provider without settings did not round-trip")
				}
			})

			t.Run("headers", func(t *testing.T) {
				p := config.Provider{Settings: &config.ProviderSettings{Headers: map[string]string{
					"X-Literal": "fixture-value", "X-Empty": "", "X-Ref": "{secret:TEST_HEADER}",
				}}}
				saved, he := patch(t, "seed", disk(t).Digest, config.File{Providers: map[string]config.Provider{"p": p}})
				if he != nil {
					t.Fatal(he)
				}
				file := get(t, saved.Digest)
				provider := file.Providers["p"]
				if provider.Settings == nil || provider.Settings.Headers["X-Literal"] != "[redacted]" {
					t.Fatal("missing redaction marker")
				}
				if value, ok := provider.Settings.Headers["X-Empty"]; !ok || value != "" {
					t.Error("config.get dropped or masked an explicit empty header")
				}
				provider.Name = "Renamed"
				file.Providers["p"] = provider
				if scope == nil {
					file.Concurrency = &config.Concurrency{MaxAgents: 6}
				}
				updated, he := patch(t, "edit", saved.Digest, file)
				if he != nil {
					t.Fatal(he)
				}
				current := disk(t)
				stored := current.File.Providers["p"]
				if stored.Settings == nil {
					t.Fatal("provider settings lost during update")
				}
				if value, ok := stored.Settings.Headers["X-Empty"]; !ok || value != "" {
					t.Error("unrelated edit changed or removed the empty header on disk")
				}
				if current.Digest != updated.Digest || stored.Name != "Renamed" ||
					stored.Settings.Headers["X-Literal"] != "fixture-value" || stored.Settings.Headers["X-Ref"] != "{secret:TEST_HEADER}" ||
					(scope == nil && current.File.Concurrency.Limits().MaxAgents != 6) {
					t.Error("unrelated edit lost the real header, reference or requested change")
				}
				if _, he := patch(t, "stale", saved.Digest, file); he == nil || he.Code != hostapi.CodePreconditionFailed {
					t.Error("stale redacted document did not fail CAS")
				}
				provider.Settings.Headers["X-Empty"] = "[redacted]"
				if _, he := patch(t, "empty-source", updated.Digest, file); he == nil || he.Code != hostapi.CodeInvalidArgument {
					t.Error("marker for an empty stored value not rejected")
				}
				provider.Settings.Headers["X-Empty"] = ""
				provider.Settings.Headers["X-New"] = "[redacted]"
				if _, he := patch(t, "unknown", updated.Digest, file); he == nil || he.Code != hostapi.CodeInvalidArgument {
					t.Error("unknown redacted header not rejected")
				}
				if disk(t).Digest != current.Digest || e.d.ConfigGeneration() != updated.ConfigGeneration {
					t.Fatal("rejected patch changed disk or advanced generation")
				}
			})
		})
	}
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

	_, storageErr, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tokAdmin, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{Scope: &ws1Scope, ScopeKind: hostapi.ConfigScopeWorkspace, Document: json.RawMessage(`{"storage":{"dir":"~/private-state"}}`)}, cmd("patch-ws-storage-dir"))
	if storageErr == nil || storageErr.Code != hostapi.CodeInvalidArgument || !strings.Contains(storageErr.Message, "storage.dir") {
		t.Fatalf("project state redirect: %v", storageErr)
	}
	_, policyErr, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tokAdmin, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{Scope: &ws1Scope, ScopeKind: hostapi.ConfigScopeWorkspace, Document: json.RawMessage(`{"disabledTools":[]}`)}, cmd("patch-ws-tool-policy"))
	if policyErr == nil || policyErr.Code != hostapi.CodeInvalidArgument || !strings.Contains(policyErr.Message, "disabledTools") {
		t.Fatalf("workspace edited global tool policy: %v", policyErr)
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

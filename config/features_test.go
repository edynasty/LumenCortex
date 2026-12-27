package config

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestFeaturesTrustAndGlobalDebugger(t *testing.T) {
	const global = `{
		"features":{"lsp":true,"dap":"on-demand","mcpDirect":true,"subagents":false,"cognition":true,"notebooks":false,"workUnits":true,"bashPipeProbe":true,"reasoningStream":false,"firstExitAudit":true},
		"dap":{"discover":false,"maxSessions":2,"lifetimeSeconds":60,"adapters":[{"id":"safe","command":"/opt/dap"}]}
	}`
	const ws = `{
		"features":{"lsp":false,"dap":"always","mcpDirect":false,"subagents":true,"workUnits":false,"bashPipeProbe":false,"firstExitAudit":false},
		"dap":{"allowAttach":true,"allowEvaluate":true,"adapters":[{"id":"other","command":"/tmp/other"}]}
	}`
	for _, tc := range []struct {
		name  string
		trust func(string) []string
		mode  string
	}{
		{"trusted", trustSelf, "always"},
		{"untrusted", nil, "on-demand"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := loadedGlobal(t, global, tc.trust, ws)
			if err != nil {
				t.Fatal(err)
			}
			trusted := tc.trust != nil
			f := e.Features
			if f.DAP != tc.mode || Enabled(f.LSP, trusted) == trusted || Enabled(f.MCPDirect, trusted) == trusted ||
				Enabled(f.Subagents, !trusted) != trusted ||
				Enabled(f.WorkUnits, trusted) == trusted || Enabled(f.BashPipeProbe, trusted) == trusted || Enabled(f.FirstExitAudit, trusted) == trusted ||
				!Enabled(f.Cognition, false) || f.Notebooks != "off" || Enabled(f.ReasoningStream, true) {
				t.Fatalf("features did not respect overrides: %+v", f)
			}
			d := e.DAP
			if Enabled(d.Discover, true) || d.MaxSessions != 2 || d.LifetimeSeconds != 60 || d.AllowAttach || Enabled(d.AllowEvaluate, !trusted) != trusted || len(d.Adapters) != 1 || d.Adapters[0].ID != "safe" {
				t.Fatalf("workspace modified debugger policy: %+v", d)
			}
			if len(e.Warnings) == 0 || e.Warnings[0].Key != "dap" || e.Warnings[0].Code != WarnGlobalOnly {
				t.Fatalf("missing global-only warning: %+v", e.Warnings)
			}
			if trusted && len(e.Warnings) != 1 || !trusted && (len(e.Warnings) != 2 || e.Warnings[1].Key != "features" || !errors.Is(e.Warnings[1].Err, ErrUntrustedOverride)) {
				t.Fatalf("unexpected trust warnings: %+v", e.Warnings)
			}
		})
	}
}

func TestMCPDirectYAMLTrustAndIsolation(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(ws, "lumencortex.yaml"), "features: {mcpDirect: true}\n")
	cfg, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Effective().Features.MCPDirect != nil {
		t.Fatal("untrusted workspace enabled direct MCP tools")
	}

	writeFile(t, filepath.Join(dir, "lumencortex.yaml"), "trustedWorkspaces: ['"+strings.ReplaceAll(ws, "'", "''")+"']\n")
	cfg, err = Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	flag := cfg.Effective().Features.MCPDirect
	if !Enabled(flag, false) {
		t.Fatal("trusted workspace did not enable direct MCP tools")
	}
	*flag = false
	*cfg.Workspace().File.Features.MCPDirect = false
	if !Enabled(cfg.Effective().Features.MCPDirect, false) || !Enabled(cfg.Workspace().File.Features.MCPDirect, false) {
		t.Fatal("mutating a configuration copy changed the loaded mcpDirect setting")
	}
}

func TestMoveLightYAMLTrustAndOverrides(t *testing.T) {
	_, dir := env(t)
	ws := canon(t, t.TempDir())
	global := filepath.Join(dir, "lumencortex.yaml")
	project := filepath.Join(ws, "lumencortex.yaml")
	check := func(want bool) {
		t.Helper()
		cfg, err := Load(ws)
		if err != nil {
			t.Fatal(err)
		}
		flag := cfg.Effective().Features.MoveLight
		if Enabled(flag, !want) != want {
			t.Fatalf("expected explicit moveLight=%t", want)
		}
		*flag = !want
		if Enabled(cfg.Effective().Features.MoveLight, !want) != want {
			t.Fatal("mutating the effective copy changed the loaded feature")
		}
	}
	writeFile(t, global, "features: {moveLight: false}\n")
	writeFile(t, project, "features: {moveLight: true}\n")
	check(false) // An untrusted project cannot opt in.
	trust := "trustedWorkspaces: ['" + strings.ReplaceAll(ws, "'", "''") + "']\n"
	writeFile(t, global, trust+"features: {moveLight: false}\n")
	check(true)
	writeFile(t, global, trust+"features: {moveLight: true}\n")
	writeFile(t, project, "features: {lsp: false}\n")
	check(true) // An unrelated project override inherits the global opt-in.
	writeFile(t, project, "features: {moveLight: false}\n")
	check(false)
}

func TestAbsentFeaturesPreserveHostDefaults(t *testing.T) {
	env(t)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Effective()
	if e.Features.DAP != "off" || Enabled(e.Features.Subagents, false) || !Enabled(e.Features.Subagents, true) || !Enabled(e.DAP.Discover, false) || e.DAP.MaxSessions != 4 || e.DAP.LifetimeSeconds != 900 {
		t.Fatalf("defaults: features=%+v dap=%+v", e.Features, e.DAP)
	}
	if e.Features.MCPDirect != nil {
		t.Fatal("absent mcpDirect must remain unset")
	}
	if e.Features.MoveLight != nil {
		t.Fatal("absent moveLight must remain unset")
	}
	if f := c.Global().File; f.Features != nil || f.DAP != nil {
		t.Fatalf("defaults were applied to the document")
	}
}

func TestDAPAdapterRoundTripAndIsolation(t *testing.T) {
	_, dir := env(t)
	const raw = `{"features":{"lsp":false},"dap":{"discover":false,"allowAttach":true,"allowEvaluate":true,"adapters":[
		{"id":"custom","language":"go","command":"/opt/dlv","args":["dap","--listen=unix:{socket}"],"readPaths":["/opt/lib"],"transport":"unix","loopback":true,
		"launch":{"mode":"exec","nested":[{"arg":"ok"}]},"attach":{"mode":"local"},"attachPidField":"processId"},
		{"id":"ide","mcpServer":"intellij"}
	]}}`
	writeFile(t, filepath.Join(dir, FileName), raw)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(f Features, d DAP) {
		*f.LSP = true
		*d.Discover = true
		a := &d.Adapters[0]
		a.Command = "changed"
		a.Args[0] = "changed"
		a.ReadPaths[0] = "changed"
		a.Launch["nested"].([]any)[0].(map[string]any)["arg"] = "changed"
		a.Attach["mode"] = "changed"
	}
	f := c.Global().File
	mutate(*f.Features, *f.DAP)
	e := c.Effective()
	mutate(e.Features, e.DAP)
	got, err := json.Marshal(c.Global().File)
	if err != nil || !jsonEqual(t, got, []byte(raw)) {
		t.Fatalf("document changed: %s, %v", got, err)
	}
	e = c.Effective()
	a := e.DAP.Adapters[0]
	if *e.Features.LSP || *e.DAP.Discover || a.Command != "/opt/dlv" || a.Args[0] != "dap" || a.ReadPaths[0] != "/opt/lib" || a.Attach["mode"] != "local" || a.Launch["nested"].([]any)[0].(map[string]any)["arg"] != "ok" {
		t.Fatalf("effective debugger configuration was mutated: %+v", e.DAP)
	}
}

func TestFeatureAndDAPSchemaRejectUnsafeSettings(t *testing.T) {
	for _, raw := range []string{
		`{"features":{"unknown":true}}`, `{"features":{"dap":"automatic"}}`, `{"features":{"lsp":"false"}}`, `{"features":{"workUnits":null}}`,
		`{"features":{"moveLight":1}}`, `{"features":{"moveLight":null}}`,
		`{"features":{"mcpDirect":"true"}}`, `{"features":{"mcpDirect":1}}`, `{"features":{"mcpDirect":null}}`,
		`{"dap":{"enabled":true}}`, `{"dap":{"discover":0}}`, `{"dap":{"maxSessions":17}}`, `{"dap":{"lifetimeSeconds":3601}}`,
		`{"dap":{"adapters":[{"id":"bad","command":"./adapter"}]}}`,
		`{"dap":{"adapters":[{"id":"bad","command":"/a","readPaths":["."]}]}}`,
		`{"dap":{"adapters":[{"id":"bad","command":"/a","transport":"tcp"}]}}`,
		`{"dap":{"adapters":[{"id":"bad","command":"/a","attachPidField":"other"}]}}`,
		`{"dap":{"adapters":[{"id":"bad","command":"/a","available":true}]}}`,
		`{"dap":{"adapters":[{"id":"bad","mcpServer":"ide","command":"/a"}]}}`,
		`{"dap":{"adapters":[{"id":"bad","mcpServer":"ide","launch":{"mode":"exec"}}]}}`,
		`{"dap":{"adapters":[{"id":"bad"}]}}`,
		`{"dap":{"adapters":[{"id":"bad","command":"/a"},{"id":"bad","command":"/b"}]}}`,
	} {
		if _, err := Parse([]byte(raw)); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("accepted %s: %v", raw, err)
		}
	}
	a := DAPAdapter{ID: "debug", Command: "/adapter", Launch: map[string]any{"arg": strings.Repeat("a", 64<<10)}}
	if err := Validate(File{DAP: &DAP{Adapters: []DAPAdapter{a}}}); !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("accepted oversized adapter template: %v", err)
	}
}

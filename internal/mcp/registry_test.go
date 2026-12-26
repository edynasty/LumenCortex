package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// trustedProject installs a project trust check and returns the switch that flips it, so a test can
// withdraw trust from a registry that already started a server.
func trustedProject(registry *Registry, want bool) *atomic.Bool {
	trusted := &atomic.Bool{}
	trusted.Store(want)
	registry.SetProjectTrust(trusted.Load)
	return trusted
}

func TestRegistryPersistsConfigWithoutAutostart(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, ".lumencortex", "mcp.json")
	registry, err := NewRegistry(root, configPath)
	if err != nil {
		t.Fatal(err)
	}
	trustedProject(registry, true)
	if err := registry.Upsert(Config{
		ID:           "helper",
		Name:         "Helper",
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestHelperMCPServer"},
		ProtocolMode: ModeLegacy,
	}); err != nil {
		t.Fatal(err)
	}
	if statuses, err := registry.Statuses(root); err != nil || len(statuses) != 0 {
		t.Fatalf("unexpected auto-start statuses=%#v err=%v", statuses, err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewRegistry(root, configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	trustedProject(reloaded, true)
	configs := reloaded.Configs()
	if len(configs) != 1 || configs[0].ID != "helper" || configs[0].Workspace != "" {
		t.Fatalf("configs=%#v", configs)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\"helper\"") {
		t.Fatalf("config=%s", raw)
	}
}

func TestRegistryRuntimeIsolationAndAgentTools(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	registry, err := NewRegistry(root, filepath.Join(root, ".lumencortex", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trustedProject(registry, true)
	if err := registry.Upsert(Config{
		ID:           "helper_server_with_a_long_name",
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestHelperMCPServer"},
		ProtocolMode: ModeLegacy,
	}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")
	status, err := registry.Start(context.Background(), "helper_server_with_a_long_name", root)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Running || status.Workspace != root {
		t.Fatalf("status=%#v", status)
	}
	otherStatuses, err := registry.Statuses(other)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherStatuses) != 0 {
		t.Fatalf("other runtime statuses=%#v", otherStatuses)
	}

	tools, err := registry.AgentTools(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 {
		t.Fatalf("tools=%#v", tools)
	}
	if len(tools[0].Name) > 64 || !strings.HasPrefix(tools[0].Name, "mcp__") {
		t.Fatalf("tool name=%q len=%d", tools[0].Name, len(tools[0].Name))
	}
	if tools[0].ReadOnly {
		t.Fatalf("helper tool should default to side-effect capable: %#v", tools[0])
	}
}

func TestRegistryRejectsInvalidServerID(t *testing.T) {
	registry, err := NewRegistry(t.TempDir(), filepath.Join(t.TempDir(), "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	if err := registry.Upsert(Config{ID: "bad id with spaces", Command: "server"}); err == nil {
		t.Fatal("expected invalid server id rejection")
	}
}

func TestAgentToolNameIsBoundedAndDeterministic(t *testing.T) {
	nameA := agentToolName(strings.Repeat("server!", 20), strings.Repeat("tool/name", 20))
	nameB := agentToolName(strings.Repeat("server!", 20), strings.Repeat("tool/name", 20))
	if nameA != nameB {
		t.Fatalf("names differ: %q %q", nameA, nameB)
	}
	if len(nameA) > 64 {
		t.Fatalf("tool name too long: %d %q", len(nameA), nameA)
	}
}

func TestRegistryDisabledServerCannotStartAndStopsRunningInstances(t *testing.T) {
	root := t.TempDir()
	registry, err := NewRegistry(root, filepath.Join(root, ".lumencortex", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trustedProject(registry, true)

	cfg := Config{
		ID:           "helper",
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestHelperMCPServer"},
		ProtocolMode: ModeLegacy,
	}
	if err := registry.Upsert(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")
	if _, err := registry.Start(context.Background(), "helper", root); err != nil {
		t.Fatal(err)
	}
	statuses, err := registry.Statuses(root)
	if err != nil || len(statuses) != 1 || !statuses[0].Running {
		t.Fatalf("statuses=%#v err=%v", statuses, err)
	}

	cfg.Disabled = true
	if err := registry.Upsert(cfg); err != nil {
		t.Fatal(err)
	}
	statuses, err = registry.Statuses(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 0 {
		t.Fatalf("disabled server should be stopped: %#v", statuses)
	}
	if _, err := registry.Start(context.Background(), "helper", root); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled start rejection, got %v", err)
	}

	configs := registry.Configs()
	if len(configs) != 1 || !configs[0].Disabled {
		t.Fatalf("configs=%#v", configs)
	}
}

func TestLayeredRegistryProjectOverridesGlobalAndFallsBack(t *testing.T) {
	root := t.TempDir()
	globalPath := filepath.Join(t.TempDir(), "global", "mcp.json")
	projectPath := filepath.Join(root, ".lumencortex", "mcp.json")

	registry, err := NewLayeredRegistry(root, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trustedProject(registry, true)

	global := Config{
		ID:           "shared",
		Name:         "Global helper",
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestHelperMCPServer"},
		ProtocolMode: ModeLegacy,
	}
	if err := registry.UpsertScope(ScopeGlobal, global); err != nil {
		t.Fatal(err)
	}
	effective := registry.Configs()
	if len(effective) != 1 || effective[0].Name != "Global helper" {
		t.Fatalf("effective after global=%#v", effective)
	}

	project := global
	project.Name = "Project helper"
	if err := registry.UpsertScope(ScopeProject, project); err != nil {
		t.Fatal(err)
	}
	effective = registry.Configs()
	if len(effective) != 1 || effective[0].Name != "Project helper" {
		t.Fatalf("project override not effective: %#v", effective)
	}
	globals, err := registry.ConfigsScope(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	projects, err := registry.ConfigsScope(ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	if len(globals) != 1 || globals[0].Name != "Global helper" {
		t.Fatalf("globals=%#v", globals)
	}
	if len(projects) != 1 || projects[0].Name != "Project helper" {
		t.Fatalf("projects=%#v", projects)
	}

	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")
	status, err := registry.Start(context.Background(), "shared", root)
	if err != nil {
		t.Fatal(err)
	}
	if status.Name != "Project helper" {
		t.Fatalf("start did not use project override: %#v", status)
	}
	if err := registry.Stop("shared", root); err != nil {
		t.Fatal(err)
	}

	if err := registry.DeleteScope(ScopeProject, "shared"); err != nil {
		t.Fatal(err)
	}
	effective = registry.Configs()
	if len(effective) != 1 || effective[0].Name != "Global helper" {
		t.Fatalf("global fallback not restored: %#v", effective)
	}

	reloaded, err := NewLayeredRegistry(root, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	trustedProject(reloaded, true)
	globals, err = reloaded.ConfigsScope(ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	projects, err = reloaded.ConfigsScope(ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	if len(globals) != 1 || len(projects) != 0 {
		t.Fatalf("reloaded scopes globals=%#v projects=%#v", globals, projects)
	}
}

// helperConfig is the in-process test MCP server (TestHelperMCPServer) as a server entry.
func helperConfig(id, name string) Config {
	return Config{
		ID:           id,
		Name:         name,
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestHelperMCPServer"},
		ProtocolMode: ModeLegacy,
	}
}

func writeConfigFile(t *testing.T, path string, configs ...Config) {
	t.Helper()
	servers := make(map[string]Config, len(configs))
	for _, cfg := range configs {
		servers[cfg.ID] = cfg
	}
	if _, err := SaveConfigCAS(path, servers, ""); err != nil {
		t.Fatal(err)
	}
}

// ADR-0013: a server defined by the project file of an untrusted workspace is refused before any
// process exists, and the listing says why instead of hiding it.
func TestUntrustedProjectServerIsRefusedWithoutSpawning(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(t.TempDir(), "spawned")
	projectPath := filepath.Join(root, ".lumencortex", "mcp.json")
	writeConfigFile(t, projectPath, Config{
		ID:      "project",
		Command: "/bin/sh",
		Args:    []string{"-c", "touch " + marker},
	})

	registry, err := NewLayeredRegistry(root, filepath.Join(t.TempDir(), "mcp.json"), projectPath)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trustedProject(registry, false)

	if _, err := registry.Start(context.Background(), "project", root); !errors.Is(err, ErrUntrustedProject) {
		t.Fatalf("start error = %v, want ErrUntrustedProject", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("project server was spawned: %v", err)
	}
	statuses, err := registry.Statuses(root)
	if err != nil || len(statuses) != 0 {
		t.Fatalf("statuses=%#v err=%v", statuses, err)
	}
	configs := registry.Configs()
	if len(configs) != 1 || configs[0].Scope != ScopeProject || !configs[0].BlockedByTrust {
		t.Fatalf("effective listing = %#v", configs)
	}
	projects, err := registry.ConfigsScope(ScopeProject)
	if err != nil || len(projects) != 1 || !projects[0].BlockedByTrust || projects[0].Scope != ScopeProject {
		t.Fatalf("project listing = %#v err=%v", projects, err)
	}
}

func TestGlobalServerStartsWhileProjectIsUntrusted(t *testing.T) {
	root := t.TempDir()
	globalPath := filepath.Join(t.TempDir(), "mcp.json")
	projectPath := filepath.Join(root, ".lumencortex", "mcp.json")
	writeConfigFile(t, projectPath, Config{ID: "project", Command: "/nonexistent/mcp-server"})

	registry, err := NewLayeredRegistry(root, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trustedProject(registry, false)
	if err := registry.UpsertScope(ScopeGlobal, helperConfig("global", "Global helper")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")

	status, err := registry.Start(context.Background(), "global", root)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Running || status.Scope != ScopeGlobal || status.BlockedByTrust {
		t.Fatalf("status = %#v", status)
	}
	tools, err := registry.AgentTools(root)
	if err != nil || len(tools) != 1 || tools[0].Scope != ScopeGlobal {
		t.Fatalf("tools = %#v err=%v", tools, err)
	}
	if _, err := registry.Start(context.Background(), "project", root); !errors.Is(err, ErrUntrustedProject) {
		t.Fatalf("project start error = %v", err)
	}
}

// While the project file is ignored, an id it shadows resolves to the global entry, and the listing
// shows that global entry, so the start is not silent. Trusting the workspace switches the same id
// to the project entry.
func TestUntrustedProjectShadowResolvesToGlobalEntry(t *testing.T) {
	root := t.TempDir()
	globalPath := filepath.Join(t.TempDir(), "mcp.json")
	projectPath := filepath.Join(root, ".lumencortex", "mcp.json")
	writeConfigFile(t, projectPath, helperConfig("shared", "Project helper"))

	registry, err := NewLayeredRegistry(root, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trusted := trustedProject(registry, false)
	if err := registry.UpsertScope(ScopeGlobal, helperConfig("shared", "Global helper")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")

	status, err := registry.Start(context.Background(), "shared", root)
	if err != nil {
		t.Fatal(err)
	}
	if status.Name != "Global helper" || status.Scope != ScopeGlobal || status.BlockedByTrust {
		t.Fatalf("untrusted status = %#v", status)
	}
	configs := registry.Configs()
	if len(configs) != 1 || configs[0].Scope != ScopeGlobal || configs[0].Name != "Global helper" || configs[0].BlockedByTrust {
		t.Fatalf("untrusted listing = %#v", configs)
	}

	trusted.Store(true)
	status, err = registry.Start(context.Background(), "shared", root)
	if err != nil {
		t.Fatal(err)
	}
	if status.Name != "Project helper" || status.Scope != ScopeProject || status.BlockedByTrust {
		t.Fatalf("trusted status = %#v", status)
	}
	configs = registry.Configs()
	if len(configs) != 1 || configs[0].Scope != ScopeProject || configs[0].Name != "Project helper" {
		t.Fatalf("trusted listing = %#v", configs)
	}
}

// Withdrawing trust stops the tools of a running project server from reaching a run, without
// killing the process, and trusting again restores them.
func TestAgentToolsDropProjectServerWhenTrustIsWithdrawn(t *testing.T) {
	root := t.TempDir()
	registry, err := NewRegistry(root, filepath.Join(root, ".lumencortex", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trusted := trustedProject(registry, true)
	if err := registry.Upsert(helperConfig("helper", "Helper")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")
	if _, err := registry.Start(context.Background(), "helper", root); err != nil {
		t.Fatal(err)
	}
	if tools, err := registry.AgentTools(root); err != nil || len(tools) != 1 {
		t.Fatalf("trusted tools = %#v err=%v", tools, err)
	}

	trusted.Store(false)
	tools, err := registry.AgentTools(root)
	if err != nil || len(tools) != 0 {
		t.Fatalf("untrusted tools = %#v err=%v", tools, err)
	}
	statuses, err := registry.Statuses(root)
	if err != nil || len(statuses) != 1 || !statuses[0].Running || !statuses[0].BlockedByTrust || statuses[0].Scope != ScopeProject {
		t.Fatalf("untrusted statuses = %#v err=%v", statuses, err)
	}
	if _, err := registry.CallTool(context.Background(), root, "helper", "echo", map[string]any{"text": "x"}); !errors.Is(err, ErrUntrustedProject) {
		t.Fatalf("call error = %v, want ErrUntrustedProject", err)
	}

	trusted.Store(true)
	if tools, err := registry.AgentTools(root); err != nil || len(tools) != 1 {
		t.Fatalf("restored tools = %#v err=%v", tools, err)
	}
}

// effectivePermission: the annotation decides the default; an override applies only from the global
// file or a trusted project.
func TestEffectivePermissionPrecedence(t *testing.T) {
	plain := Tool{Name: "echo"}
	annotated := Tool{Name: "echo", Annotations: map[string]any{"readOnlyHint": true}}
	readOverride := Config{ID: "s", Tools: map[string]ToolConfig{"echo": {Permission: PermissionRead}}}
	execOverride := Config{ID: "s", Tools: map[string]ToolConfig{"echo": {Permission: PermissionExec}}}

	cases := []struct {
		name    string
		cfg     Config
		scope   string
		trusted bool
		tool    Tool
		want    string
		source  string
	}{
		{"unannotated is exec", Config{ID: "s"}, ScopeGlobal, true, plain, PermissionExec, PermissionSourceAnnotation},
		{"readOnlyHint is read", Config{ID: "s"}, ScopeGlobal, true, annotated, PermissionRead, PermissionSourceAnnotation},
		{"global override", readOverride, ScopeGlobal, false, plain, PermissionRead, PermissionSourceOverride},
		{"trusted project override", readOverride, ScopeProject, true, plain, PermissionRead, PermissionSourceOverride},
		{"untrusted project override is ignored", readOverride, ScopeProject, false, plain, PermissionExec, PermissionSourceAnnotation},
		{"override can tighten", execOverride, ScopeGlobal, true, annotated, PermissionExec, PermissionSourceOverride},
	}
	for _, tc := range cases {
		permission, source := effectivePermission(tc.cfg, tc.scope, tc.trusted, tc.tool)
		if permission != tc.want || source != tc.source {
			t.Errorf("%s: got %s/%s, want %s/%s", tc.name, permission, source, tc.want, tc.source)
		}
	}
}

func TestToolPermissionOverrideReachesAgentTools(t *testing.T) {
	root := t.TempDir()
	globalPath := filepath.Join(t.TempDir(), "mcp.json")
	projectPath := filepath.Join(root, ".lumencortex", "mcp.json")
	writeConfigFile(t, projectPath, Config{ID: "project", Command: "/nonexistent/mcp-server"})

	registry, err := NewLayeredRegistry(root, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trustedProject(registry, false)

	cfg := helperConfig("global", "Global helper")
	cfg.Tools = map[string]ToolConfig{"echo": {Permission: PermissionRead}}
	if err := registry.UpsertScope(ScopeGlobal, cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")
	if _, err := registry.Start(context.Background(), "global", root); err != nil {
		t.Fatal(err)
	}
	tools, err := registry.AgentTools(root)
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools = %#v err=%v", tools, err)
	}
	if tools[0].Permission != PermissionRead || !tools[0].ReadOnly || tools[0].PermissionSource != PermissionSourceOverride {
		t.Fatalf("tool = %#v", tools[0])
	}
}

func TestInvalidToolPermissionIsRejected(t *testing.T) {
	registry, err := NewRegistry(t.TempDir(), filepath.Join(t.TempDir(), "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	err = registry.Upsert(Config{ID: "helper", Command: "/bin/true", Tools: map[string]ToolConfig{"echo": {Permission: "root"}}})
	if err == nil || !strings.Contains(err.Error(), `tools["echo"].permission`) {
		t.Fatalf("upsert error = %v", err)
	}
	if err := registry.Upsert(Config{ID: "helper", Command: "/bin/true", Tools: map[string]ToolConfig{"echo": {}}}); err == nil || !strings.Contains(err.Error(), `tools["echo"].permission`) {
		t.Fatalf("empty permission error = %v", err)
	}

	path := filepath.Join(t.TempDir(), "mcp.json")
	raw := `{"servers":{"helper":{"command":"/bin/true","tools":{"echo":{"permission":"root"}}}}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadConfigDocument(path); err == nil || !strings.Contains(err.Error(), `tools["echo"].permission`) {
		t.Fatalf("load error = %v", err)
	}
	root := t.TempDir()
	loaded, err := NewRegistry(root, path)
	if err != nil {
		t.Fatal(err)
	}
	defer loaded.Close()
	trustedProject(loaded, true)
	if states, err := loaded.States(root); err != nil || len(states) != 1 || states[0].ID != "helper" || states[0].Running || states[0].LastError == "" {
		t.Fatalf("invalid permission not quarantined: %+v, %v", states, err)
	}
	if _, err := loaded.Start(t.Context(), "helper", root); !errors.Is(err, ErrServerDisabled) {
		t.Fatalf("invalid permission admitted: %v", err)
	}
}

// The listing fields describe the listing; they never reach the file.
func TestListingFieldsAreNotPersisted(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".lumencortex", "mcp.json")
	registry, err := NewRegistry(root, path)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trustedProject(registry, false)
	cfg := helperConfig("helper", "Helper")
	cfg.Scope = ScopeProject
	cfg.BlockedByTrust = true
	if err := registry.Upsert(cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "blockedByTrust") || strings.Contains(string(raw), `"scope"`) {
		t.Fatalf("listing fields persisted: %s", raw)
	}
}

// The trust check describes the Engine workspace, not the runtime workspace a run uses: a session
// worktree changes only the working directory.
func TestProjectTrustIsIndependentOfTheRuntimeWorkspace(t *testing.T) {
	root := t.TempDir()
	worktree := t.TempDir()
	registry, err := NewRegistry(root, filepath.Join(root, ".lumencortex", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	trusted := trustedProject(registry, false)
	if err := registry.Upsert(helperConfig("helper", "Helper")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_MCP_HELPER", "1")
	t.Setenv("LCX_MCP_MODERN", "0")

	if _, err := registry.Start(context.Background(), "helper", worktree); !errors.Is(err, ErrUntrustedProject) {
		t.Fatalf("start error = %v, want ErrUntrustedProject", err)
	}
	trusted.Store(true)
	status, err := registry.Start(context.Background(), "helper", worktree)
	if err != nil {
		t.Fatal(err)
	}
	if status.Workspace != worktree || status.Scope != ScopeProject {
		t.Fatalf("status = %#v", status)
	}
	if tools, err := registry.AgentTools(worktree); err != nil || len(tools) != 1 {
		t.Fatalf("tools = %#v err=%v", tools, err)
	}
}

// The catalog fingerprint covers every field that decides which process or endpoint answers, so an
// edit of env or headers alone never reuses a catalog recorded for the previous definition. It hashes
// the configured references, never the values they resolve to. A project entry's fingerprint also
// covers its exposure (include, tools overrides, disabled, the session binding), in any order of the
// include list; a global entry's does not.
func TestCatalogFingerprintCoversEnvAndHeaders(t *testing.T) {
	base := Config{
		ID: "server", Command: "server", Args: []string{"--stdio"},
		Env:     map[string]string{"MODE": "safe", "TOKEN": "{env:LCX_TEST_FINGERPRINT}"},
		Headers: map[string]string{"X-Mode": "read"},
		Include: []string{"read", "list"},
	}
	edited := func(edit func(*Config)) Config {
		cfg := base
		cfg.Env = maps.Clone(base.Env)
		cfg.Headers = maps.Clone(base.Headers)
		cfg.Include = append([]string(nil), base.Include...)
		edit(&cfg)
		return cfg
	}
	t.Setenv("LCX_TEST_FINGERPRINT", "first")
	recorded := map[string]string{ScopeGlobal: catalogFingerprint(base, ScopeGlobal), ScopeProject: catalogFingerprint(base, ScopeProject)}
	for range 16 {
		for scope, want := range recorded {
			if again := catalogFingerprint(base, scope); again != want {
				t.Fatalf("%s fingerprint is not stable: %s then %s", scope, want, again)
			}
		}
	}
	for name, cfg := range map[string]Config{
		"env value":    edited(func(c *Config) { c.Env["MODE"] = "unsafe" }),
		"env added":    edited(func(c *Config) { c.Env["NODE_OPTIONS"] = "--require ./inject.js" }),
		"header value": edited(func(c *Config) { c.Headers["X-Mode"] = "write" }),
		"header added": edited(func(c *Config) { c.Headers["X-Extra"] = "1" }),
		"env moved to a header": edited(func(c *Config) {
			delete(c.Env, "MODE")
			c.Headers["MODE"] = "safe"
		}),
	} {
		for scope, want := range recorded {
			if catalogFingerprint(cfg, scope) == want {
				t.Fatalf("%s %s: an edited definition keeps the recorded fingerprint", scope, name)
			}
		}
	}
	exposure := map[string]Config{
		"include added":       edited(func(c *Config) { c.Include = append(c.Include, "write") }),
		"permission override": edited(func(c *Config) { c.Tools = map[string]ToolConfig{"write": {Permission: PermissionRead}} }),
		"disabled":            edited(func(c *Config) { c.Disabled = true }),
		"host only":           edited(func(c *Config) { c.HostOnly = true }),
		"session binding": edited(func(c *Config) {
			c.Session = &SessionBinding{Argument: "session_id", StopTool: "write", StopArgument: "value"}
		}),
	}
	for name, cfg := range exposure {
		if catalogFingerprint(cfg, ScopeProject) == recorded[ScopeProject] {
			t.Fatalf("project %s: an exposure edit keeps the recorded fingerprint", name)
		}
		if catalogFingerprint(cfg, ScopeGlobal) != recorded[ScopeGlobal] {
			t.Fatalf("global %s: an exposure edit changed the fingerprint", name)
		}
	}
	reordered := edited(func(c *Config) { c.Include = []string{"list", "read"} })
	if catalogFingerprint(reordered, ScopeProject) != recorded[ScopeProject] {
		t.Fatal("the order of the include list changed the project fingerprint")
	}
	t.Setenv("LCX_TEST_FINGERPRINT", "second")
	for scope, want := range recorded {
		if catalogFingerprint(base, scope) != want {
			t.Fatalf("the %s fingerprint depends on a resolved environment value", scope)
		}
	}
}

func TestAgentAliasesFailClosedAcrossCatalogs(t *testing.T) {
	long := strings.Repeat("x", agentToolPartLimit)
	for _, tc := range []struct{ label, leftID, rightID, left, right string }{
		{"punctuation", "sample", "sample", "page.read", "page_read"},
		{"truncated tool", "sample", "sample", long + "A", long + "B"},
		{"duplicate hints", "sample", "sample", "ping", "ping"},
		{"truncated server", "abcdefghijklmnopA", "abcdefghijklmnopB", "ping", "ping"},
		{"server punctuation", "a.b", "a_b", "ping", "ping"},
		{"separator", "a", "a__b", "b__ping", "ping"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var calls atomic.Int32
			var reverse atomic.Bool
			left := Tool{Name: tc.left, Annotations: map[string]any{"readOnlyHint": true}}
			right := Tool{Name: tc.right}
			config := func(id string, tools []Tool) Config {
				cfg, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
					switch msg.Method {
					case "tools/list":
						if reverse.Load() && id == tc.leftID && id == tc.rightID {
							return map[string]any{"tools": []Tool{right, left, {Name: "unique"}}}
						}
						return map[string]any{"tools": tools}
					case "tools/call":
						calls.Add(1)
					}
					return remoteMCPDefault(msg)
				})
				cfg.ID = id
				return cfg
			}
			var servers []Config
			if tc.leftID == tc.rightID {
				servers = []Config{config(tc.leftID, []Tool{left, right, {Name: "unique"}})}
			} else {
				servers = []Config{config(tc.leftID, []Tool{left, {Name: "unique"}}), config(tc.rightID, []Tool{right})}
			}
			ws := t.TempDir()
			ctx, reg, err := WithClientServers(t.Context(), ws, "run", servers)
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			for _, cfg := range servers {
				if _, err := reg.Start(ctx, cfg.ID, ws); err != nil {
					t.Fatal(err)
				}
			}
			alias := AgentToolName(tc.leftID, tc.left)
			check := func() {
				t.Helper()
				visible, err := reg.AgentTools(ws)
				if err != nil || len(visible) != 1 || visible[0].ToolName != "unique" {
					t.Fatal("ambiguous entries escaped or unique tool disappeared")
				}
				if _, ok, err := reg.ResolveAgentTool(ws, alias); err != nil || ok {
					t.Fatal("ambiguous alias resolved for replay")
				}
				for _, req := range []AgentCallRequest{
					{Workspace: ws, AgentToolName: alias, ServerID: tc.leftID, ToolName: tc.left},
					{Workspace: ws, AgentToolName: alias, ServerID: tc.rightID, ToolName: tc.right, VerifyCatalogFresh: true},
				} {
					if _, err := reg.CallAgentTool(ctx, req); !errors.Is(err, ErrAgentToolDenied) || calls.Load() != 0 {
						t.Fatal("ambiguous tool reached the server")
					}
				}
			}
			check()
			reverse.Store(true)
			if _, err := reg.RefreshTools(ctx, tc.leftID, ws); err != nil {
				t.Fatal(err)
			}
			check()
			if err := reg.Stop(tc.rightID, ws); err != nil {
				t.Fatal(err)
			}
			check()
			if _, err := reg.CallAgentTool(ctx, AgentCallRequest{Workspace: ws, AgentToolName: AgentToolName(tc.leftID, "unique"), ServerID: tc.leftID, ToolName: "unique"}); err != nil || calls.Load() != 1 {
				t.Fatalf("unique tool failed: %v", err)
			}
		})
	}
}

func TestExplicitIncludeDisambiguatesOnlyTheNamedTool(t *testing.T) {
	var calls atomic.Int32
	cfg, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
		switch msg.Method {
		case "tools/list":
			return map[string]any{"tools": []Tool{{Name: "page_read"}, {Name: "page.read"}}}
		case "tools/call":
			calls.Add(1)
		}
		return remoteMCPDefault(msg)
	})
	cfg.Include = []string{"page.read"}
	ws := t.TempDir()
	ctx, reg, err := WithClientServers(t.Context(), ws, "run", []Config{cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if _, err := reg.Start(ctx, cfg.ID, ws); err != nil {
		t.Fatal(err)
	}
	alias := AgentToolName(cfg.ID, "page.read")
	binding, found, err := reg.ResolveAgentTool(ws, alias)
	if err != nil || !found || binding.ToolName != "page.read" {
		t.Fatal("the explicitly authorized raw tool was not exposed")
	}
	req := AgentCallRequest{Workspace: ws, ServerID: cfg.ID, AgentToolName: alias, ToolName: "page_read"}
	if _, err := reg.CallAgentTool(ctx, req); !errors.Is(err, ErrAgentToolDenied) || calls.Load() != 0 {
		t.Fatal("an excluded raw name inherited its peer's authorization")
	}
	req.ToolName = binding.ToolName
	if _, err := reg.CallAgentTool(ctx, req); err != nil || calls.Load() != 1 {
		t.Fatal("the explicitly authorized tool failed")
	}
}

func TestAgentAliasCheckedAgainAfterAdmission(t *testing.T) {
	var calls atomic.Int32
	makeServer := func(id string) Config {
		cfg, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
			if msg.Method == "tools/call" {
				calls.Add(1)
			}
			return remoteMCPDefault(msg)
		})
		cfg.ID = id
		return cfg
	}
	ws := t.TempDir()
	ctx, reg, err := WithClientServers(t.Context(), ws, "run", []Config{makeServer("a.b"), makeServer("a_b")})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if _, err := reg.Start(ctx, "a.b", ws); err != nil {
		t.Fatal(err)
	}
	var admitted bool
	_, err = reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace: ws, ServerID: "a.b", ToolName: "echo", AgentToolName: AgentToolName("a.b", "echo"),
		AllowTool: func(AgentTool) error {
			if !admitted {
				admitted = true
				if _, err := reg.Start(ctx, "a_b", ws); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		},
	})
	if !admitted || !errors.Is(err, ErrAgentToolDenied) || calls.Load() != 0 {
		t.Fatalf("collision introduced during admission reached tools/call: %v", err)
	}
}

func TestDiscoveryNeverStartsNewlyTrustedProjectShadow(t *testing.T) {
	var projectStarts atomic.Int32
	project, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
		if msg.Method == "initialize" {
			projectStarts.Add(1)
		}
		return remoteMCPDefault(msg)
	})
	global, _ := remoteMCPFixture(t, TransportHTTP, nil)
	global.Headers, project.Headers = nil, nil
	ws := t.TempDir()
	r, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	trust := trustedProject(r, false)
	if err := r.UpsertScope(ScopeGlobal, global); err != nil {
		t.Fatal(err)
	}
	if err := r.UpsertScope(ScopeProject, project); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AgentTools(ws); err != nil { // a filtered run left a cold global entry
		t.Fatal(err)
	}
	pending, _, ok := r.PlanDiscovery(global.ID)
	if !ok {
		t.Fatal("missing global discovery")
	}
	if missing := r.MissingCatalogs(ws); len(missing) != 1 || missing[0] != global.ID {
		t.Fatalf("missing global catalog: %v", missing)
	}
	trust.Store(true)
	if missing := r.MissingCatalogs(ws); len(missing) != 0 {
		t.Fatalf("cold project inherited global discovery: %v", missing)
	}
	if err := pending.Start(t.Context(), ws); !errors.Is(err, ErrAgentToolDenied) || projectStarts.Load() != 0 {
		t.Fatalf("stale discovery admitted a project: %v", err)
	}
	if _, err := r.Start(t.Context(), project.ID, ws); err != nil || projectStarts.Load() != 1 {
		t.Fatalf("explicit host start failed: %v", err)
	}
}

func TestDiscoveryPinsPrivateClientDefinition(t *testing.T) {
	ws := t.TempDir()
	var starts [2]atomic.Int32
	var plans [2]Discovery
	for i := range plans {
		cfg, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, r *http.Request, msg envelope) any {
			if msg.Method == "initialize" {
				starts[i].Add(1)
				if r.Header.Get("Authorization") != "Bearer "+remoteFixtureToken {
					t.Error("authorized client lost its header")
				}
			}
			return remoteMCPDefault(msg)
		})
		_, client, err := WithClientServers(t.Context(), ws, "turn", []Config{cfg})
		if err != nil {
			t.Fatal(err)
		}
		plan, filter, ok := client.PlanDiscovery(cfg.ID)
		if !ok || filter.ID != cfg.ID || filter.URL != "" || len(filter.Headers) != 0 {
			t.Fatal("missing or unredacted discovery filter")
		}
		plans[i] = plan
		if i == 0 {
			client.Close()
		} else {
			defer client.Close()
		}
	}
	if err := plans[0].Start(t.Context(), ws); !errors.Is(err, ErrAgentToolDenied) || starts[0].Load()+starts[1].Load() != 0 {
		t.Fatalf("closed binding started a server: %v", err)
	}
	if err := plans[1].Start(t.Context(), ws); err != nil || starts[1].Load() != 1 {
		t.Fatalf("new binding could not start its server: %v", err)
	}
}

func TestClientGrantIsForOneRootAndSession(t *testing.T) {
	root := t.TempDir()
	ctx, client, err := WithClientServers(t.Context(), root, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if ClientRegistry(ctx, root, "parent") != client || !client.BoundToClient(ctx, "parent") {
		t.Fatal("lost grant for the workspace owning the worktree")
	}
	if ClientRegistry(ctx, t.TempDir(), "parent") != nil || client.BoundToClient(ctx, "child") || client.BoundToClient(t.Context(), "parent") {
		t.Fatal("client grant escaped its workspace, session or turn")
	}
}

func TestClientAliasRecheckedAfterEngineCatalogAppears(t *testing.T) {
	var calls atomic.Int32
	clientCfg, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
		if msg.Method == "tools/call" {
			calls.Add(1)
		}
		return remoteMCPDefault(msg)
	})
	clientCfg.ID = "a_b"
	engineCfg, _ := remoteMCPFixture(t, TransportHTTP, nil)
	engineCfg.ID = "a.b"
	engineCfg.Headers = nil
	ws := t.TempDir()
	engine, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := engine.UpsertScope(ScopeGlobal, engineCfg); err != nil {
		t.Fatal(err)
	}
	ctx, client, err := WithClientServers(t.Context(), ws, "turn", []Config{clientCfg})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Start(ctx, clientCfg.ID, ws); err != nil {
		t.Fatal(err)
	}
	tools, conflict, err := engine.AgentToolsWithClient(ws, client)
	if err != nil || conflict || len(tools) != 1 || !tools[0].FromClient {
		t.Fatalf("unknown engine catalog suppressed a distinct client ID: %v", err)
	}
	var admitted bool
	_, err = client.CallAgentTool(ctx, AgentCallRequest{
		Workspace: ws, ServerID: clientCfg.ID, ToolName: "echo", AgentToolName: tools[0].Name,
		PreferredRegistry: engine, ExpectedBindingSerial: tools[0].BindingSerial,
		AllowTool: func(AgentTool) error {
			if !admitted {
				admitted = true
				if _, err := engine.Start(ctx, engineCfg.ID, ws); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		},
	})
	if !admitted || !errors.Is(err, ErrAgentToolDenied) || calls.Load() != 0 {
		t.Fatalf("new engine alias did not fence a waiting client call: %v", err)
	}
	tools, conflict, err = engine.AgentToolsWithClient(ws, client)
	if err != nil || !conflict || len(tools) != 1 || tools[0].FromClient || tools[0].ServerID != engineCfg.ID {
		t.Fatalf("engine alias did not win after collision: %v", err)
	}
}

func TestRegistryCallAgentToolExecutionBoundary(t *testing.T) {
	t.Setenv("LCX_MCP_HELPER", "1")
	ctx := context.Background()
	ws := t.TempDir()
	reg, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), filepath.Join(ws, ".lumencortex", "mcp.json"))
	if err != nil {
		t.Fatalf("NewLayeredRegistry: %v", err)
	}
	defer reg.Close()
	reg.SetProjectTrust(func() bool { return true })

	cfg := helperConfig("srv", "Helper")
	cfg.Tools = map[string]ToolConfig{"echo": {Permission: PermissionRead}}
	if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
		t.Fatalf("UpsertScope: %v", err)
	}
	if _, err := reg.RefreshTools(ctx, "srv", ws); err != nil {
		t.Fatalf("RefreshTools: %v", err)
	}
	binding, ok, err := reg.ResolveAgentTool(ws, "mcp__srv__echo")
	if err != nil || !ok {
		t.Fatalf("ResolveAgentTool: binding=%+v ok=%v err=%v", binding, ok, err)
	}
	if binding.Permission != PermissionRead || binding.ServerInstanceID == 0 {
		t.Fatalf("unexpected resolved binding: %+v", binding)
	}

	// 1. Valid read call succeeds when live permission and pinned binding match.
	res, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    binding.Name,
		ServerID:         binding.ServerID,
		ToolName:         binding.ToolName,
		Args:             map[string]any{"text": "ok"},
		ExpectedScope:    binding.Scope,
		ExpectedInstance: binding.ServerInstanceID,
		ExpectedGen:      binding.ServerGen,
		AllowTool: func(live AgentTool) error {
			if live.Permission != PermissionRead && live.Permission != PermissionWrite {
				return errors.New("exec disallowed")
			}
			return nil
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("expected valid CallAgentTool to succeed, got res=%+v err=%v", res, err)
	}

	// 2. Permission escalation (read -> exec) is refused at execution boundary with ErrAgentToolDenied.
	esc := cfg
	esc.Tools = map[string]ToolConfig{"echo": {Permission: PermissionExec}}
	if err := reg.UpsertScope(ScopeProject, esc); err != nil {
		t.Fatalf("UpsertScope escalate: %v", err)
	}
	_, err = reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    binding.Name,
		ServerID:         binding.ServerID,
		ToolName:         binding.ToolName,
		Args:             map[string]any{"text": "escalated"},
		ExpectedScope:    binding.Scope,
		ExpectedInstance: binding.ServerInstanceID,
		ExpectedGen:      binding.ServerGen,
		AllowTool: func(live AgentTool) error {
			if live.Permission != PermissionRead && live.Permission != PermissionWrite {
				return errors.New("exec disallowed")
			}
			return nil
		},
	})
	if !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied after permission escalation, got: %v", err)
	}

	// 3. Reconfigure (generation bump) with restored read permission still rejects stale ServerGen pin.
	reloaded := cfg
	reloaded.CallTimeoutSeconds = 45
	if err := reg.ReloadScope(ScopeProject, map[string]Config{"srv": reloaded}); err != nil {
		t.Fatalf("ReloadScope: %v", err)
	}
	_, err = reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    binding.Name,
		ServerID:         binding.ServerID,
		ToolName:         binding.ToolName,
		Args:             map[string]any{"text": "stale-gen"},
		ExpectedScope:    binding.Scope,
		ExpectedInstance: binding.ServerInstanceID,
		ExpectedGen:      binding.ServerGen,
	})
	if !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied on stale ServerGen, got: %v", err)
	}

	// 4. Delete + re-add same server name creates a new ServerInstanceID, rejecting stale instance pin.
	if err := reg.DeleteScope(ScopeProject, "srv"); err != nil {
		t.Fatalf("DeleteScope: %v", err)
	}
	if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
		t.Fatalf("UpsertScope recreate: %v", err)
	}
	if _, err := reg.RefreshTools(ctx, "srv", ws); err != nil {
		t.Fatalf("RefreshTools recreate: %v", err)
	}
	rebound, ok, err := reg.ResolveAgentTool(ws, "mcp__srv__echo")
	if err != nil || !ok || rebound.ServerInstanceID == binding.ServerInstanceID {
		t.Fatalf("expected new ServerInstanceID after recreate: old=%+v new=%+v ok=%v err=%v", binding, rebound, ok, err)
	}
	_, err = reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    binding.Name,
		ServerID:         binding.ServerID,
		ToolName:         binding.ToolName,
		Args:             map[string]any{"text": "stale-instance"},
		ExpectedScope:    binding.Scope,
		ExpectedInstance: binding.ServerInstanceID,
	})
	if !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied on stale ServerInstanceID, got: %v", err)
	}

	// 5. HostOnly / closed registry fail closed with ErrAgentToolDenied.
	hostOnly := cfg
	hostOnly.HostOnly = true
	if err := reg.UpsertScope(ScopeProject, hostOnly); err != nil {
		t.Fatalf("UpsertScope hostOnly: %v", err)
	}
	_, err = reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:     ws,
		AgentToolName: binding.Name,
		ServerID:      binding.ServerID,
		ToolName:      binding.ToolName,
		Args:          map[string]any{"text": "host-only"},
	})
	if !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied for HostOnly server, got: %v", err)
	}
	if err := reg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_, err = reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:     ws,
		AgentToolName: binding.Name,
		ServerID:      binding.ServerID,
		ToolName:      binding.ToolName,
		Args:          map[string]any{"text": "closed"},
	})
	if !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied on closed registry, got: %v", err)
	}
}

// TestSolResidualD5Catalog01AuthoritativeRefreshDispatch verifies that refreshing a still-running
// MCP server atomically updates the single authoritative (client, generation) catalog used by
// AgentTools, ResolveAgentTool, and CallAgentTool — covering tool removal, annotation escalation,
// annotation narrowing, empty catalog (no fallback to stale cache), and stale-generation rejection.
func TestSolResidualD5Catalog01AuthoritativeRefreshDispatch(t *testing.T) {
	var mu sync.RWMutex
	exposedTools := []map[string]any{
		{
			"name":        "echo",
			"description": "Echo text.",
			"inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "probe",
			"description": "Probe text.",
			"inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "promote",
			"description": "Initially exec.",
			"inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": false},
		},
	}
	var calls atomic.Int32
	var listBlockCh chan struct{}
	var listEnteredCh chan struct{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if msg.Method == "" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-d5-catalog")
			result = map[string]any{
				"protocolVersion": ProtocolLegacy,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "catalog-helper", "version": "1"},
			}
		case "tools/list":
			mu.RLock()
			enter := listEnteredCh
			block := listBlockCh
			mu.RUnlock()
			if enter != nil {
				select {
				case enter <- struct{}{}:
				default:
				}
			}
			if block != nil {
				<-block
			}
			mu.RLock()
			cp := make([]map[string]any, len(exposedTools))
			copy(cp, exposedTools)
			mu.RUnlock()
			result = map[string]any{"tools": cp}
		case "tools/call":
			calls.Add(1)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(msg.ID),
			"result":  result,
		})
	}))
	defer srv.Close()

	ws := t.TempDir()
	reg, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), filepath.Join(t.TempDir(), "project.json"))
	if err != nil {
		t.Fatalf("NewLayeredRegistry: %v", err)
	}
	defer reg.Close()
	reg.SetProjectTrust(func() bool { return true })
	cfg := Config{
		ID:           "dyn",
		Transport:    TransportHTTP,
		URL:          srv.URL + "/mcp",
		ProtocolMode: ModeLegacy,
	}
	if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
		t.Fatalf("UpsertScope: %v", err)
	}
	ctx := context.Background()
	if _, err := reg.RefreshTools(ctx, "dyn", ws); err != nil {
		t.Fatalf("initial RefreshTools: %v", err)
	}
	initialEcho, ok, err := reg.ResolveAgentTool(ws, "mcp__dyn__echo")
	if err != nil || !ok || initialEcho.Permission != PermissionRead {
		t.Fatalf("initial echo = %+v ok=%v err=%v", initialEcho, ok, err)
	}

	// 1. Live refresh removes "probe", escalates "echo" (read->exec), narrows "promote" (exec->read).
	mu.Lock()
	exposedTools = []map[string]any{
		{
			"name":        "echo",
			"description": "Now mutates.",
			"inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": false},
		},
		{
			"name":        "promote",
			"description": "Now read-only.",
			"inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": true},
		},
	}
	mu.Unlock()
	if _, err := reg.RefreshTools(ctx, "dyn", ws); err != nil {
		t.Fatalf("second RefreshTools: %v", err)
	}

	if b, ok, err := reg.ResolveAgentTool(ws, "mcp__dyn__probe"); err == nil && ok {
		t.Fatalf("removed tool still resolved: %+v", b)
	}
	refreshedEcho, ok, err := reg.ResolveAgentTool(ws, "mcp__dyn__echo")
	if err != nil || !ok || refreshedEcho.Permission != PermissionExec {
		t.Fatalf("refreshed echo = %+v ok=%v err=%v; want exec", refreshedEcho, ok, err)
	}
	refreshedPromote, ok, err := reg.ResolveAgentTool(ws, "mcp__dyn__promote")
	if err != nil || !ok || refreshedPromote.Permission != PermissionRead {
		t.Fatalf("refreshed promote = %+v ok=%v err=%v; want read", refreshedPromote, ok, err)
	}
	// Dispatch must deny removed "probe" and escalated "echo" (under read-only gate), and allow narrowed "promote".
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    "mcp__dyn__probe",
		ServerID:         "dyn",
		ToolName:         "probe",
		ExpectedInstance: initialEcho.ServerInstanceID,
		ExpectedGen:      initialEcho.ServerGen,
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied for removed probe, got %v", err)
	}
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    "mcp__dyn__echo",
		ServerID:         "dyn",
		ToolName:         "echo",
		ExpectedInstance: initialEcho.ServerInstanceID,
		ExpectedGen:      initialEcho.ServerGen,
		AllowTool: func(live AgentTool) error {
			if live.Permission != PermissionRead {
				return ErrAgentToolDenied
			}
			return nil
		},
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied for escalated echo, got %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 server calls after denials, got %d", calls.Load())
	}
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    refreshedPromote.Name,
		ServerID:         "dyn",
		ToolName:         "promote",
		ExpectedInstance: refreshedPromote.ServerInstanceID,
		ExpectedGen:      refreshedPromote.ServerGen,
		AllowTool: func(live AgentTool) error {
			if live.Permission != PermissionRead {
				return ErrAgentToolDenied
			}
			return nil
		},
	}); err != nil {
		t.Fatalf("expected narrowed promote to succeed, got %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 server call for promote, got %d", calls.Load())
	}

	// 2. Empty live catalog after refresh MUST NOT fall back to initial startup or disk cache.
	mu.Lock()
	exposedTools = nil
	mu.Unlock()
	if _, err := reg.RefreshTools(ctx, "dyn", ws); err != nil {
		t.Fatalf("empty RefreshTools: %v", err)
	}
	toolsAfterEmpty, err := reg.AgentTools(ws)
	if err != nil {
		t.Fatalf("AgentTools after empty refresh: %v", err)
	}
	if len(toolsAfterEmpty) != 0 {
		t.Fatalf("expected 0 tools after empty refresh, got %+v", toolsAfterEmpty)
	}
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:        ws,
		AgentToolName:    refreshedPromote.Name,
		ServerID:         "dyn",
		ToolName:         "promote",
		ExpectedInstance: refreshedPromote.ServerInstanceID,
		ExpectedGen:      refreshedPromote.ServerGen,
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("expected ErrAgentToolDenied after empty refresh, got %v", err)
	}

	// 3. Stale-generation RefreshTools racing with ReloadScope must NOT overwrite the new generation's catalog.
	mu.Lock()
	exposedTools = []map[string]any{
		{
			"name":        "stale_only",
			"description": "From old gen.",
			"inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{"readOnlyHint": true},
		},
	}
	entered := make(chan struct{}, 1)
	block := make(chan struct{})
	listEnteredCh = entered
	listBlockCh = block
	mu.Unlock()

	refreshErrCh := make(chan error, 1)
	go func() {
		_, err := reg.RefreshTools(ctx, "dyn", ws)
		refreshErrCh <- err
	}()
	<-entered

	// ReloadScope bumps generation while the old RefreshTools is blocked in ListTools.
	reloaded := cfg
	reloaded.CallTimeoutSeconds = 42
	if err := reg.ReloadScope(ScopeProject, map[string]Config{"dyn": reloaded}); err != nil {
		close(block)
		t.Fatalf("ReloadScope: %v", err)
	}
	mu.Lock()
	listEnteredCh = nil
	listBlockCh = nil
	mu.Unlock()
	close(block)

	if err := <-refreshErrCh; !errors.Is(err, ErrNotConnected) {
		t.Fatalf("expected stale-generation RefreshTools to return ErrNotConnected, got %v", err)
	}
	if b, ok, err := reg.ResolveAgentTool(ws, "mcp__dyn__stale_only"); err == nil && ok {
		t.Fatalf("stale-generation refresh leaked tool into new generation: %+v", b)
	}
}

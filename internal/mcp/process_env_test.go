package mcp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestStdioProviderEnvRequiresExplicitForwarding(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(`{"providers":{
		"p":{"settings":{"apiKey":"{env:LCX_MCP_TEST_HOST_ONLY}"}},
		"q":{"settings":{"apiKey":"{env:TERM}"}}
	}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_MCP_TEST_HOST_ONLY", "provider-marker")
	settings := cfg.Effective().Execution
	var sensitive credentials
	server := Config{Env: map[string]string{"ALIAS": "{env:LCX_MCP_TEST_HOST_ONLY}"}}
	env, err := resolvedEnv(server, &sensitive, settings)
	if err != nil || slices.Contains(env, "LCX_MCP_TEST_HOST_ONLY=provider-marker") || !slices.Contains(env, "ALIAS=provider-marker") || !sensitive.contains("provider-marker") {
		t.Fatal("stdio server inherited a provider key or lost its explicit reference")
	}
	server.Env = map[string]string{"LCX_MCP_TEST_HOST_ONLY": "{env:LCX_MCP_TEST_HOST_ONLY}"}
	env, err = resolvedEnv(server, &sensitive, settings)
	if err != nil || !slices.Contains(env, "LCX_MCP_TEST_HOST_ONLY=provider-marker") {
		t.Fatal("explicit same-name forwarding was filtered as inheritance")
	}
	t.Setenv("TERM", "provider-marker")
	workspace := t.TempDir()
	client := helperConfig("probe", "environment probe")
	client.Args = []string{"-test.run=^TestClientAllowlistHelper$"}
	client.Env = map[string]string{"LCX_MCP_HELPER": "1"}
	ctx, registry, err := WithClientServers(t.Context(), workspace, "session", []Config{client})
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	registry.SetExecution(func() config.Execution { return settings })
	result, err := registry.CallTool(ctx, workspace, client.ID, "host_environment", nil)
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "value=" {
		t.Fatalf("client-owned stdio environment isolation failed: %v", err)
	}
}

func TestClientAllowlistHelper(t *testing.T) {
	if os.Getenv("LCX_MCP_HELPER") != "1" {
		return
	}
	// The existing host_environment tool reports the value of this variable.
	if term, ok := os.LookupEnv("TERM"); ok {
		t.Setenv("LCX_MCP_TEST_HOST_ONLY", term)
	}
	TestHelperMCPServer(t)
}

func TestStdioExecutionEnvironmentDiscoveryAndLaunch(t *testing.T) {
	workspace := t.TempDir()
	global := filepath.Join(t.TempDir(), "mcp.json")
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LCX_MCP_TEST_HOST_ONLY", "host")
	cfg := helperConfig("probe", "environment probe")
	cfg.Command = filepath.Base(helper)
	cfg.Env = map[string]string{"LCX_MCP_HELPER": "1"}
	writeConfigFile(t, global, cfg)
	registry, err := NewLayeredRegistry(workspace, global, "")
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	settings := func() config.Execution {
		return config.Execution{
			PathPrepend: []string{filepath.Dir(helper)},
			Env:         map[string]string{"LCX_MCP_TEST_HOST_ONLY": "configured", "LCX_MCP_HELPER": "0"},
		}
	}
	registry.SetExecution(settings)
	assertAvailable := func() {
		t.Helper()
		states, err := registry.States(workspace)
		if err != nil || len(states) != 1 || states[0].Requirements.MissingBinary != "" {
			t.Fatalf("stdio server unavailable: %+v, %v", states, err)
		}
	}
	assertAvailable()
	result, err := registry.CallTool(t.Context(), workspace, cfg.ID, "host_environment", nil)
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "value=configured" {
		t.Fatalf("stdio environment or server-local precedence lost: %v", err)
	}
	assertAvailable()
	if os.Getenv("LCX_MCP_TEST_HOST_ONLY") != "host" {
		t.Fatal("server launch modified the parent environment")
	}

	cfg.Command = helper
	ctx, client, err := WithClientServers(t.Context(), workspace, "session", []Config{cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.SetExecution(settings)
	result, err = client.CallTool(ctx, workspace, cfg.ID, "host_environment", nil)
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "value=" {
		t.Fatal("client-owned server inherited private host or global settings")
	}
}

package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestStdioServerEnvironmentPrecedenceByPlatform(t *testing.T) {
	base := map[string]string{"TOOL_MODE": "global", "KEEP": "1"}
	override := map[string]string{"Tool_Mode": "local"}
	windows := serverDefaults(base, override, true)
	unix := serverDefaults(base, override, false)
	if len(windows) != 1 || windows["KEEP"] != "1" || unix["TOOL_MODE"] != "global" || len(base) != 2 {
		t.Fatalf("windows=%v unix=%v base=%v", windows, unix, base)
	}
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

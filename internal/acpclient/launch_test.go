package acpclient

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func launchFixture(t *testing.T) (home, global, workspace string) {
	t.Helper()
	home, workspace = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("PATH", "")
	return home, filepath.Join(home, "xdg", "lumencortex"), workspace
}

func launchFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
}

func launchConfig(t *testing.T, global string, f config.File) {
	t.Helper()
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	launchFile(t, filepath.Join(global, config.FileName), string(data))
}

func TestResolveChecksProjectTrustAndPinsGlobalExecutable(t *testing.T) {
	_, global, ws := launchFixture(t)
	checkout := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"acp", "--agent", "literal $(touch nothing)"}
	launchConfig(t, ws, config.File{TrustedWorkspaces: []string{ws}, Harnesses: map[string]config.Harness{"agy": {Path: filepath.Join(ws, "other")}}})
	f := config.File{Harnesses: map[string]config.Harness{"agy": {Path: bin, Args: args}}}
	launchConfig(t, global, f)
	if _, err := Resolve(ws, checkout, "agy"); !errors.Is(err, ErrUntrusted) {
		t.Fatalf("project granted its own trust: %v", err)
	}
	f.TrustedWorkspaces = []string{ws}
	launchConfig(t, global, f)
	got, err := Resolve(ws, checkout, "agy")
	if err != nil || got.Dir != checkout || got.Path != bin || !slices.Equal(got.Args, args) {
		t.Fatalf("global launch or leased checkout was replaced: %v", err)
	}
	if _, err := Resolve(ws, checkout, bin); !errors.Is(err, ErrProtocol) {
		t.Fatalf("arbitrary caller executable: %v", err)
	}
	if _, err := Resolve(ws, ".", "agy"); !errors.Is(err, ErrSetup) {
		t.Fatalf("accepted a relative checkout: %v", err)
	}
	f.Execution = &config.Execution{Budget: &config.Budget{MaxToolCalls: 1}}
	launchConfig(t, global, f)
	if _, err := Resolve(ws, checkout, "agy"); err != ErrSetup {
		t.Fatalf("external agent would bypass the global tool budget: %v", err)
	}
	f.Execution.Budget = &config.Budget{}
	launchConfig(t, global, f)
	if _, err := Resolve(ws, checkout, "agy"); err != nil {
		t.Fatalf("empty budget incorrectly blocked external agent: %v", err)
	}
	f.Harnesses["agy"] = config.Harness{Path: filepath.Join(ws, "missing-private-marker")}
	launchConfig(t, global, f)
	if _, err := Resolve(ws, ws, "agy"); err != ErrMissing {
		t.Fatalf("invalid override fell back or exposed its path: %v", err)
	}
}

func TestResolveSafeSearchAndAuthEnvironment(t *testing.T) {
	home, global, ws := launchFixture(t)
	t.Chdir(ws)
	name := "omp"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	preferred, inherited := filepath.Join(home, "my tools"), t.TempDir()
	for _, dir := range []string{ws, preferred, inherited} {
		launchFile(t, filepath.Join(dir, name), "")
	}
	sep := string(filepath.ListSeparator)
	rawPath := "." + sep + sep + "relative" + sep + inherited
	t.Setenv("PATH", rawPath)
	t.Setenv("LANG", "provider-value")
	t.Setenv("OPENAI_API_KEY", "not-for-child")
	t.Setenv("NODE_OPTIONS", "--require=unsafe")
	t.Setenv("UNRELATED", "private")
	f := config.File{
		TrustedWorkspaces: []string{ws},
		Execution:         &config.Execution{PathPrepend: []string{"~/my tools"}, Env: map[string]string{"NATIVE_TOOL_SETTING": "yes"}},
		Providers:         map[string]config.Provider{"p": {Settings: &config.ProviderSettings{APIKey: "{env:LANG}"}}},
	}
	launchConfig(t, global, f)
	got, err := Resolve(ws, ws, "omp")
	if err != nil || got.Path != filepath.Join(preferred, name) || !slices.Equal(got.Args, []string{"acp"}) || os.Getenv("PATH") != rawPath {
		t.Fatalf("pathPrepend did not win without modifying the host: %v", err)
	}
	if !slices.Contains(got.Env, "HOME="+home) || !slices.Contains(got.Env, "XDG_CONFIG_HOME="+os.Getenv("XDG_CONFIG_HOME")) {
		t.Fatal("agent lost its own login directories")
	}
	var path []string
	for _, entry := range got.Env {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "LANG", "OPENAI_API_KEY", "NODE_OPTIONS", "UNRELATED", "NATIVE_TOOL_SETTING":
			t.Fatalf("leaked %s to external agent", key)
		case "PATH":
			path = filepath.SplitList(value)
		}
	}
	if len(path) < 2 || path[0] != preferred || path[1] != inherited || slices.ContainsFunc(path, func(d string) bool { return !filepath.IsAbs(d) }) {
		t.Fatal("child PATH differs from safe executable search")
	}
	f.Execution = nil
	launchConfig(t, global, f)
	if got, err := Resolve(ws, ws, "omp"); err != nil || got.Path != filepath.Join(inherited, name) {
		t.Fatalf("searched the daemon cwd ahead of absolute PATH: %v", err)
	}
}

func TestResolveGUIInstallDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix GUI install paths")
	}
	home, global, ws := launchFixture(t)
	launchConfig(t, global, config.File{TrustedWorkspaces: []string{ws}})
	for tool, location := range map[string]string{"omp": ".bun", "agy": ".local"} {
		dir := filepath.Join(home, location, "bin")
		bin := filepath.Join(dir, tool)
		launchFile(t, bin, "")
		got, err := Resolve(ws, ws, tool)
		if err != nil || got.Path != bin || !slices.ContainsFunc(got.Env, func(entry string) bool {
			value, ok := strings.CutPrefix(entry, "PATH=")
			return ok && slices.Contains(filepath.SplitList(value), dir)
		}) {
			t.Fatalf("%s not usable from a GUI environment: %v", tool, err)
		}
	}
}

func TestResolveDelegatesOnlyOptedInLiteralMCPTransports(t *testing.T) {
	_, global, ws := launchFixture(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MCP_PRIVATE", "never-delegate")
	launchFile(t, filepath.Join(global, "mcp.yaml"), `servers:
  local: {command: shadowed}
  blocked: {command: shadowed}
  ignored: {command: not-approved}
  host: {command: privileged, hostOnly: true}
  restricted: {command: restricted, include: [read]}
  secret: {type: http, url: https://example.test/mcp, headers: {Authorization: 'Bearer {secret:svc.key}'}}
  remote: {type: http, url: https://example.test/mcp, headers: {X-Region: east}}
  stream: {transport: sse, url: https://example.test/sse}
  unsafe: {command: hidden, args: ['--api-key', 'never-delegate']}
  env: {command: hidden, env: {VAR: '{env:MCP_PRIVATE}'}}
  url: {type: http, url: 'https://example.test/{env:MCP_PRIVATE}'}
  startup: {command: hidden, env: {NODE_OPTIONS: '--require=unsafe'}}
`)
	launchFile(t, filepath.Join(ws, "mcp.yml"), `servers:
  blocked: {command: disabled, disabled: true}
  local: {command: helper, args: [--stdio], env: {ZONE: east, MODE: read}}
  bare: {command: other}
`)
	f := config.File{TrustedWorkspaces: []string{ws}, Harnesses: map[string]config.Harness{"omp": {Path: bin}}}
	launchConfig(t, global, f)
	if got, err := Resolve(ws, ws, "omp"); err != nil || len(got.MCPServers) != 0 {
		t.Fatalf("MCP must be opt-in: %v", err)
	}
	f.Harnesses["omp"] = config.Harness{Path: bin, Args: []string{}, MCPServers: []string{
		"remote", "local", "blocked", "stream", "host", "restricted", "unsafe", "secret", "env", "url", "startup", "bare",
	}}
	launchConfig(t, global, f)
	got, err := Resolve(ws, ws, "omp")
	if err != nil || len(got.Args) != 0 {
		t.Fatalf("wrapper argv or server setup: %v", err)
	}
	want := []map[string]any{
		{"name": "bare", "command": "other", "args": []string{}, "env": []map[string]string{}},
		{"name": "local", "command": "helper", "args": []string{"--stdio"}, "env": []map[string]string{{"name": "MODE", "value": "read"}, {"name": "ZONE", "value": "east"}}},
		{"name": "remote", "type": "http", "url": "https://example.test/mcp", "headers": []map[string]string{{"name": "X-Region", "value": "east"}}},
		{"name": "stream", "type": "sse", "url": "https://example.test/sse", "headers": []map[string]string{}},
	}
	if !reflect.DeepEqual(got.MCPServers, want) {
		t.Fatal("incorrect ACP transport, layer precedence or credential delegation")
	}
	// Select treats .yaml and .yml as one format; JSON alongside YAML is ambiguous.
	launchFile(t, filepath.Join(ws, "mcp.json"), `{"servers":{}}`)
	if _, err := Resolve(ws, ws, "omp"); err != ErrSetup {
		t.Fatalf("ambiguous MCP layer failed open or exposed configuration: %v", err)
	}
}

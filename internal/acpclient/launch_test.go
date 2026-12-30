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

func TestResolveCustomHarnessRequiresGlobalRegistration(t *testing.T) {
	home, global, ws := launchFixture(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const id = "custom-1"
	shadow := filepath.Join(home, id)
	if runtime.GOOS == "windows" {
		shadow += ".exe"
	}
	launchFile(t, shadow, "")
	t.Setenv("PATH", home)
	t.Setenv("PROJECT_SETTING", "project-only")
	launchConfig(t, ws, config.File{Harnesses: map[string]config.Harness{id: {
		Path: shadow, AuthMethod: "project", EnvPassthrough: []string{"PROJECT_SETTING"},
	}}})
	f := config.File{TrustedWorkspaces: []string{ws}}
	launchConfig(t, global, f)
	if _, err := Resolve(ws, ws, id); err != ErrMissing {
		t.Fatalf("unregistered executable on PATH or project override was eligible: %v", err)
	}
	f.Harnesses = map[string]config.Harness{id: {Path: bin, AuthMethod: "oauth-device"}}
	launchConfig(t, global, f)
	got, err := Resolve(ws, ws, id)
	if err != nil || got.Harness != id || got.Path != bin || got.AuthMethod != "oauth-device" || !slices.Equal(got.Args, []string{"acp"}) || slices.Contains(got.Env, "PROJECT_SETTING=project-only") {
		t.Fatalf("global registration or defaults lost: %v", err)
	}
	f.Harnesses[id] = config.Harness{Path: bin, Args: []string{}}
	launchConfig(t, global, f)
	if got, err := Resolve(ws, ws, id); err != nil || len(got.Args) != 0 || got.AuthMethod != "" {
		t.Fatalf("custom wrapper received unexpected defaults: %v", err)
	}
	f.TrustedWorkspaces = nil
	launchConfig(t, global, f)
	if _, err := Resolve(ws, ws, id); err != ErrUntrusted {
		t.Fatalf("custom harness bypassed trust revocation: %v", err)
	}
}

func TestRecursiveHarnessCannotLaunch(t *testing.T) {
	home, global, ws := launchFixture(t)
	bin := filepath.Join(home, "lcx")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	launchFile(t, bin, "")
	alias := filepath.Join(home, "other")
	if runtime.GOOS == "windows" {
		alias += ".exe"
	}
	if err := os.Symlink(bin, alias); err != nil {
		t.Skip(err)
	}
	f := config.File{TrustedWorkspaces: []string{ws}, Harnesses: map[string]config.Harness{"omp": {Path: alias}}}
	launchConfig(t, global, f)
	if _, err := Resolve(ws, ws, "omp"); !errors.Is(err, ErrMissing) {
		t.Fatalf("resolved alias of lcx: %v", err)
	}
	if _, err := ResolveDispatch(ws, ws); !errors.Is(err, ErrMissing) {
		t.Fatalf("dispatch resolved alias: %v", err)
	}
	t.Setenv("LCX_ACP_DEPTH", "1")
	if _, err := Resolve(ws, ws, "omp"); !errors.Is(err, ErrSetup) {
		t.Fatalf("nested setup: %v", err)
	}
	if _, err := Open(t.Context(), fakeLaunch(t, "ok"), ""); !errors.Is(err, ErrSetup) {
		t.Fatalf("nested transport launched: %v", err)
	}
}

func TestHarnessSelectorsRejectEmbeddedExecutablePaths(t *testing.T) {
	launch := Launch{Path: "/opt/agent", spec: config.Harness{Path: "/opt/alias"}}
	version, options := launch.Selectors("1.0+/opt/agent", []Option{
		{ID: "model", Options: []Choice{{"lab/m", "Model+/opt/alias"}, {"other+/opt/agent", "Private"}}},
	})
	if version != "" || len(options) != 1 || !slices.Equal(options[0].Options, []Choice{{"lab/m", "lab/m"}}) {
		t.Fatalf("executable path leaked or public model lost: %q %+v", version, options)
	}
}

func TestHarnessSelectorPrivacyAndIdentity(t *testing.T) {
	l := Launch{Harness: "agent", Path: "/private/bin/tool", Args: []string{"--profile", "my-profile"}, Env: []string{"MyRegion=private-region"}, spec: config.Harness{Label: "/private/bin/tool", EnvPassthrough: []string{"MyRegion"}}}
	if l.CatalogKey("inode1") == l.CatalogKey("inode2") || l.CatalogLabel() != "agent" {
		t.Fatal("installation identity or label isolation lost")
	}
	choices := []Choice{{"lab/model:v2", "Sample"}, {"bad-label", "default: /private/bin/tool"}, {"lab/model:v2", "duplicate"}}
	for _, v := range []string{"/private/bin/tool", `C:\\private\\tool.exe`, "--profile", "my-profile", "MyRegion", "region private-region", "PATH", "PROVIDER_API_KEY", "{env:ACCESS}", "token=private", "sk-not-a-real-key", "$HOME", "unsafe\ntext"} {
		choices = append(choices, Choice{Value: v, Name: "private"})
	}
	version, options := l.Selectors("/private/bin/tool", []Option{
		{ID: "other", Name: "Private", Options: choices},
		{ID: "service_tier", CurrentValue: "scale", Options: []Choice{{"scale", "Scale"}}},
		{ID: "speed", Category: "model_config", CurrentValue: "fast", Options: []Choice{{"fast", "Fast"}}},
		{ID: "route", Category: "model", Name: "--profile", CurrentValue: "lab/model:v2", Options: choices},
		{ID: "thinking", CurrentValue: "sk-not-a-real-key", Options: []Choice{{"high", "High"}}},
		{ID: "mode", CurrentValue: "plan", Options: []Choice{{"plan", "Plan"}}},
	})
	if version != "" || len(options) != 3 || options[0].ID != "route" || options[0].Name != "model" || options[0].CurrentValue != "lab/model:v2" ||
		!slices.Equal(options[0].Options, []Choice{{"lab/model:v2", "Sample"}, {"bad-label", "bad-label"}}) || options[1].CurrentValue != "" || options[1].Category != "thought_level" || options[2].Category != "mode" {
		t.Fatalf("unsafe or misrouted selector: %q %+v", version, options)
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
	t.Setenv("LCX_INTERNAL", "private")
	t.Setenv("CUSTOM_REGION", "east")
	t.Setenv("VENDOR_ROUTE", "provider-only")
	t.Setenv("AGENT_MODE", "{secret:private}")
	t.Setenv("AGENT_HOST", "test\nBASH_ENV=unsafe")
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:1234")
	t.Setenv("HTTPS_PROXY", "user:private@proxy.invalid")
	t.Setenv("ALL_PROXY", "socks5://proxy.invalid")
	t.Setenv("NO_PROXY", "localhost,.example.org")
	if runtime.GOOS != "windows" {
		t.Setenv("https_proxy", "http://lowercase.invalid")
	}
	t.Setenv("SSL_CERT_FILE", filepath.Join(home, "cert.pem"))
	t.Setenv("NODE_EXTRA_CA_CERTS", filepath.Join(home, "extra.pem"))
	f := config.File{
		TrustedWorkspaces: []string{ws},
		Execution:         &config.Execution{PathPrepend: []string{"~/my tools"}, Env: map[string]string{"NATIVE_TOOL_SETTING": "yes"}},
		Harnesses:         map[string]config.Harness{"omp": {EnvPassthrough: []string{"CUSTOM_REGION", "VENDOR_ROUTE", "AGENT_MODE", "AGENT_HOST", "HTTP_PROXY"}}},
		Providers: map[string]config.Provider{
			"p": {Settings: &config.ProviderSettings{APIKey: "{env:LANG}"}},
			"q": {Settings: &config.ProviderSettings{APIKey: "{env:VENDOR_ROUTE}"}},
		},
	}
	launchConfig(t, global, f)
	got, err := Resolve(ws, ws, "omp")
	if err != nil || got.Path != filepath.Join(preferred, name) || !slices.Equal(got.Args, []string{"acp"}) || os.Getenv("PATH") != rawPath {
		t.Fatalf("pathPrepend did not win without modifying the host: %v", err)
	}
	if !slices.Contains(got.Env, "LCX_ACP_DEPTH=1") {
		t.Fatal("an external wrapper can recurse into lcx acp")
	}
	if !slices.Contains(got.Env, "HOME="+home) || !slices.Contains(got.Env, "XDG_CONFIG_HOME="+os.Getenv("XDG_CONFIG_HOME")) {
		t.Fatal("agent lost its own login directories")
	}
	for _, key := range []string{"CUSTOM_REGION", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"} {
		if !slices.Contains(got.Env, key+"="+os.Getenv(key)) {
			t.Errorf("safe default or configured %s was not inherited", key)
		}
	}
	if runtime.GOOS != "windows" && !slices.Contains(got.Env, "https_proxy=http://lowercase.invalid") {
		t.Fatal("lowercase proxy missing")
	}
	var path []string
	seen := make(map[string]bool)
	for _, entry := range got.Env {
		key, value, _ := strings.Cut(entry, "=")
		if seen[key] {
			t.Errorf("duplicate inherited variable %s", key)
		}
		seen[key] = true
		switch key {
		case "LANG", "OPENAI_API_KEY", "NODE_OPTIONS", "UNRELATED", "NATIVE_TOOL_SETTING", "LCX_INTERNAL", "VENDOR_ROUTE", "AGENT_MODE", "AGENT_HOST", "HTTPS_PROXY":
			t.Fatalf("leaked %s to external agent", key)
		case "PATH":
			path = filepath.SplitList(value)
		}
	}
	if len(path) < 2 || path[0] != preferred || path[1] != inherited || slices.ContainsFunc(path, func(d string) bool { return !filepath.IsAbs(d) }) {
		t.Fatal("child PATH differs from safe executable search")
	}
	f.Execution = nil
	f.Harnesses = nil
	launchConfig(t, global, f)
	if got, err := Resolve(ws, ws, "omp"); err != nil || got.Path != filepath.Join(inherited, name) || slices.Contains(got.Env, "CUSTOM_REGION=east") {
		t.Fatalf("searched the daemon cwd ahead of absolute PATH or retained a revoked environment grant: %v", err)
	}
}

func TestResolveGUIInstallDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix GUI install paths")
	}
	for _, tc := range []struct{ tool, location string }{
		{"omp", ".bun/bin"}, {"agy", ".local/bin"}, {"opencode", ".opencode/bin"},
		{"opencode", ".cargo/bin"}, {"opencode", ".local/share/mise/shims"}, {"opencode", ".volta/bin"},
		{"opencode", ".local/share/fnm/aliases/default/bin"}, {"opencode", "Library/Application Support/fnm/aliases/default/bin"},
	} {
		t.Run(tc.location, func(t *testing.T) {
			home, global, ws := launchFixture(t)
			launchConfig(t, global, config.File{TrustedWorkspaces: []string{ws}})
			dir := filepath.Join(home, tc.location)
			bin := filepath.Join(dir, tc.tool)
			launchFile(t, bin, "")
			got, err := Resolve(ws, ws, tc.tool)
			if err != nil || got.Path != bin || !slices.ContainsFunc(got.Env, func(entry string) bool {
				value, ok := strings.CutPrefix(entry, "PATH=")
				return ok && slices.Contains(filepath.SplitList(value), dir)
			}) {
				t.Fatalf("%s not usable from a GUI environment: %v", tc.tool, err)
			}
		})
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

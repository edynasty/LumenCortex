package acpclient

import (
	"debug/buildinfo"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
)

var ErrUntrusted = errors.New("external harness requires a trusted workspace")

const depthKey = "LCX_ACP_DEPTH"

// Nested is checked in both directions. A wrapper may exec a different copy
// of lcx even when the executable we resolved was not lcx itself.
func Nested() bool {
	return os.Getenv(depthKey) != "" && os.Getenv(depthKey) != "0"
}

// NativeExecutable also covers symlinks, hard links and renamed copies of a
// release binary. Go's build identity survives -trimpath and stripped symbols.
func NativeExecutable(path string) bool {
	if path == "" {
		return false
	}
	if config.NativeHarnessPath(path) {
		return true
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	if config.NativeHarnessPath(real) {
		return true
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if self, err := os.Executable(); err == nil && config.NativeHarnessPath(self) {
		if current, err := os.Stat(self); err == nil && os.SameFile(info, current) {
			return true
		}
	}
	meta, err := buildinfo.ReadFile(real)
	return err == nil && meta.Path == "github.com/edynasty/LumenCortex/cmd/lcx"
}

// Resolve is used for probes and turns alike. The engine supplies the original
// project for trust and config, and the independently leased checkout for cwd.
func Resolve(workspace, dir, harness string) (Launch, error) {
	return resolve(workspace, dir, harness, true)
}

// ResolveDispatch never reads or forwards the interactive user's MCP grants.
// There are no transferable MCP or skill grants in this contract revision.
func ResolveDispatch(workspace, dir string) (Launch, error) {
	return resolve(workspace, dir, "omp", false)
}

func resolve(workspace, dir, harness string, delegate bool) (Launch, error) {
	if !config.ValidExternalHarnessID(harness) {
		return Launch{}, ErrProtocol
	}
	cfg, err := config.Load(workspace)
	if err != nil {
		return Launch{}, ErrSetup
	}
	eff := cfg.Effective()
	if !eff.Trusted {
		return Launch{}, ErrUntrusted
	}
	if !filepath.IsAbs(dir) {
		return Launch{}, ErrSetup
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return Launch{}, ErrSetup
	}
	spec, ok := eff.HarnessRegistry()[harness]
	if !ok {
		return Launch{}, ErrMissing
	}
	launch, err := CatalogLaunch(eff, harness, spec)
	if err != nil {
		return Launch{}, err
	}
	launch.Dir = dir
	if delegate {
		launch.MCPServers, err = delegatedServers(eff, spec.MCPServers)
		if err != nil {
			return Launch{}, err
		}
	}
	return launch, nil
}

// CatalogLaunch resolves a single entry of eff.HarnessRegistry without
// opening MCP configuration, launching a process or acquiring any leases.
func CatalogLaunch(eff config.Effective, harness string, spec config.Harness) (Launch, error) {
	if !eff.Trusted {
		return Launch{}, ErrUntrusted
	}
	// An independent executor cannot enforce Core's per-request and tool budgets.
	if budget := eff.Execution.Budget; budget != nil && *budget != (config.Budget{}) {
		return Launch{}, ErrSetup
	}
	if Nested() || !config.ValidExternalHarnessID(harness) {
		return Launch{}, ErrSetup
	}
	dirs, env := launchEnvironment(eff.Execution, spec.EnvPassthrough)
	path := executablePath(harness, spec.Path, dirs)
	if path == "" || NativeExecutable(path) {
		return Launch{}, ErrMissing
	}
	return Launch{Harness: harness, Path: path, Args: spec.Args, Dir: eff.Workspace, Env: env, AuthMethod: spec.AuthMethod, spec: spec}, nil
}

// Keep the agent's own login/config directories, not the daemon's providers,
// shell hooks or native tool overrides. ChildEnv removes even allowlisted names
// bound to a provider, and applies the global pathPrepend before absolute PATH.
func launchEnvironment(execution config.Execution, passthrough []string) (dirs, env []string) {
	keys := []string{
		"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "TMPDIR", "TMP", "TEMP",
		"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR",
		"USERPROFILE", "APPDATA", "LOCALAPPDATA", "SystemRoot",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS",
		"http_proxy", "https_proxy", "no_proxy", "all_proxy",
	}
	base := make([]string, 0, len(keys)+len(passthrough))
	seen := make(map[string]bool, len(keys)+len(passthrough))
	for _, names := range [][]string{keys, passthrough} {
		for _, key := range names {
			name := key
			if runtime.GOOS == "windows" {
				name = strings.ToUpper(key)
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			value := os.Getenv(key)
			if value == "" || strings.ContainsFunc(value, unicode.IsControl) || !config.SafeProcessArgument(value) {
				continue
			}
			// Proxy variables can contain userinfo even without a URL scheme.
			if strings.Contains(value, "@") && strings.HasSuffix(strings.ToUpper(key), "_PROXY") {
				continue
			}
			base = append(base, key+"="+value)
		}
	}
	execution.Env = nil
	env = execution.ChildEnv(base)
	var home string
	pathIndex := -1
	for i, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "PATH":
			dirs, pathIndex = filepath.SplitList(value), i
		case "HOME":
			home = value
		}
	}
	// GUI daemons often inherit only the system PATH. A Bun shebang and
	// tools launched by the agent must see the same directories as lookup.
	if runtime.GOOS != "windows" {
		if filepath.IsAbs(home) && !strings.ContainsRune(home, filepath.ListSeparator) {
			for _, suffix := range []string{
				".bun/bin", ".local/bin", ".opencode/bin", ".cargo/bin", ".local/share/mise/shims", ".volta/bin",
				".local/share/fnm/aliases/default/bin", "Library/Application Support/fnm/aliases/default/bin", ".fnm/aliases/default/bin",
			} {
				dirs = append(dirs, filepath.Join(home, suffix))
			}
		}
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin")
	}
	path := "PATH=" + strings.Join(dirs, string(filepath.ListSeparator))
	if pathIndex < 0 {
		env = append(env, path)
	} else {
		env[pathIndex] = path
	}
	return dirs, append(env, depthKey+"=1")
}

func executablePath(harness, override string, dirs []string) string {
	if override != "" {
		// Validated absolute override: never fall back to another installation.
		if path, err := exec.LookPath(override); err == nil {
			return path
		}
		return ""
	}
	for _, dir := range dirs {
		if path, err := exec.LookPath(filepath.Join(dir, harness)); err == nil {
			return path
		}
	}
	return ""
}

func delegatedServers(eff config.Effective, ids []string) ([]map[string]any, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// Use the native layer selection, quarantine and shadowing rules. Configs
	// reads a snapshot only: no discovery, connection or credential resolver.
	registry, err := mcp.NewLayeredRegistry(eff.Workspace, filepath.Join(eff.GlobalDir, config.MCPFileName), "")
	if err != nil {
		return nil, ErrSetup
	}
	defer registry.Close()
	registry.SetProjectTrust(func() bool { return eff.Trusted })
	var servers []map[string]any
	for _, cfg := range registry.Configs() {
		if !slices.Contains(ids, cfg.ID) || cfg.BlockedByTrust || cfg.Disabled || cfg.HostOnly {
			continue
		}
		// ACP cannot preserve LCX tool restrictions or session ownership.
		// Omit the whole server rather than silently granting broader access.
		if len(cfg.Include) != 0 || len(cfg.Tools) != 0 || cfg.Session != nil {
			continue
		}
		if server := delegatedServer(cfg); server != nil {
			servers = append(servers, server)
		}
	}
	return servers, nil
}

// Never resolve a reference for another application or forward a partial
// configuration: a dropped authorization header could change the principal.
func delegatedServer(cfg mcp.Config) map[string]any {
	switch cfg.Transport {
	case "", mcp.TransportStdio:
		cmd := cfg.Command
		if !filepath.IsAbs(cmd) && (cmd == "." || cmd == ".." || strings.ContainsAny(cmd, "/\\: \t")) {
			return nil
		}
		if !config.SafeProcessArgument(cmd) || !config.SafeProcessEnv(cfg.Env) {
			return nil
		}
		for _, arg := range cfg.Args {
			if !config.SafeProcessArgument(arg) {
				return nil
			}
		}
		if cfg.Args == nil {
			cfg.Args = []string{}
		}
		return map[string]any{"name": cfg.ID, "command": cmd, "args": cfg.Args, "env": literalPairs(cfg.Env)}
	case "http", mcp.TransportHTTP, mcp.TransportSSE:
		if !config.SafeProcessArgument(cfg.URL) || !(strings.HasPrefix(cfg.URL, "https://") || strings.HasPrefix(cfg.URL, "http://")) {
			return nil
		}
		for _, value := range cfg.Headers {
			if !config.SafeProcessArgument(value) {
				return nil
			}
		}
		kind := "http"
		if cfg.Transport == mcp.TransportSSE {
			kind = "sse"
		}
		return map[string]any{"name": cfg.ID, "type": kind, "url": cfg.URL, "headers": literalPairs(cfg.Headers)}
	}
	return nil
}

func literalPairs(values map[string]string) []map[string]string {
	pairs := make([]map[string]string, 0, len(values))
	for _, key := range slices.Sorted(maps.Keys(values)) {
		pairs = append(pairs, map[string]string{"name": key, "value": values[key]})
	}
	return pairs
}

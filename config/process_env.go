package config

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/internal/diag"
)

// Execution settings are plain configuration, not a credential store or a
// second way to override PATH. Reject startup hooks and loader overrides too.
var (
	processEnvName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	harnessLoginCommand = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*( [A-Za-z0-9._-]+)*$`)
	processSecretName   = regexp.MustCompile(`AUTH$|AUTHORIZATION|APIKEY|TOKEN|BEARER|CREDENTIAL|COOKIE|PASSWD|PASSWORD|PASSPHRASE|SECRET|PRIVATEKEY|ACCESSKEY`)
	processSecretFlag   = regexp.MustCompile(`(?i)^--?(?:[a-z0-9]+[-_])*(?:api[-_]?key|access[-_]?key|private[-_]?key|secret|password|passwd|token|authorization|credential|cookie)(?:$|[=:\s])`)
	processSecretValue  = regexp.MustCompile(`(?i)\{\s*(?:env|secret)\s*:|\b(?:basic|bearer)\s+|` +
		`\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[a-z0-9._-]{6,}|\b(?:AKIA|ASIA)[0-9a-z]{16}\b|\b(?:AIza|eyJ)[a-z0-9._-]{16,}|` +
		`-----BEGIN .*PRIVATE KEY|(?:api[_-]?key|access[_-]?key|secret|password|passwd|token|authorization|credential|cookie|[?&]key)\s*[:=]|://[^/\s]+@`)
)

func unsafeProcessName(name string) bool {
	if !processEnvName.MatchString(name) || diag.IsSecretKey(name) {
		return true
	}
	upper := strings.ToUpper(name)
	switch upper {
	case "PATH", "PATHEXT", "HOME", "USERPROFILE", "SYSTEMROOT", "COMSPEC", "PWD", "CDPATH", "IFS",
		"ENV", "BASH_ENV", "SHELLOPTS", "BASHOPTS", "PROMPT_COMMAND", "PS4", "NODE_OPTIONS", "PYTHONSTARTUP",
		"GODEBUG", "__LCX_PROCESS_PATH", "KEY", "PASS":
		return true
	}
	return strings.HasPrefix(upper, "DYLD_") || strings.HasPrefix(upper, "LD_") ||
		strings.HasPrefix(upper, "AUTH_") || strings.Contains(upper, "_AUTH_") ||
		processSecretName.MatchString(strings.ReplaceAll(upper, "_", ""))
}

func unsafeProcessValue(value string) bool {
	return strings.ContainsAny(value, "\x00\r\n") || processSecretValue.MatchString(value) || diag.MaskSecrets(value) != value
}

// SafeProcessArgument rejects credential references, sensitive flags (including
// a flag followed by its value in the next argument), and control characters.
func SafeProcessArgument(value string) bool {
	return !unsafeProcessValue(value) && !processSecretFlag.MatchString(value)
}

// SafeProcessEnv checks a proposed delegation against the same literal-only
// environment policy as execution.env, without reading or expanding values.
func SafeProcessEnv(env map[string]string) bool {
	return validateProcessEnv(&Execution{Env: env}) == nil
}

// An external agent inherits only selected host variables, never LCX internals,
// credential names, loader hooks or shell/interpreter startup instructions.
func unsafeHarnessEnv(name string) bool {
	if unsafeProcessName(name) {
		return true
	}
	upper := strings.ToUpper(name)
	switch upper {
	case "SHELL", "PS1", "PS2", "PS3", "ZDOTDIR", "FPATH", "NODE_PATH", "NODE_REPL_EXTERNAL_MODULE", "PYTHONPATH", "PYTHONHOME",
		"RUBYOPT", "RUBYLIB", "PERL5OPT", "PERL5LIB", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS",
		"SSLKEYLOGFILE", "SSH_ASKPASS", "GIT_ASKPASS", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_EXEC_PATH", "GIT_EDITOR", "GIT_PAGER":
		return true
	}
	return strings.HasPrefix(strings.TrimLeft(upper, "_"), "LCX_") || strings.HasPrefix(upper, "GIT_CONFIG") ||
		strings.HasSuffix(upper, "_KEY") || strings.HasSuffix(upper, "_PAT")
}

// NativeHarnessPath reserves the CLI name even for an alias in the registry.
// Launch also checks the resolved file identity; registry reads do no I/O.
func NativeHarnessPath(path string) bool {
	name := filepath.Base(path)
	return strings.EqualFold(name, "lcx") || strings.EqualFold(name, "lcx.exe")
}

func validateHarnesses(harnesses map[string]Harness) error {
	for id, h := range harnesses {
		if !ValidExternalHarnessID(id) || unsafeProcessValue(id) {
			return invalid("invalid external harness id")
		}
		if _, builtin := builtinHarnesses[id]; !builtin && h.Path == "" {
			return invalid("custom harnesses require an absolute executable path")
		}
		if h.Path != "" && (!filepath.IsAbs(h.Path) || strings.TrimSpace(h.Path) != h.Path || strings.ContainsFunc(h.Path, unicode.IsControl) || unsafeProcessValue(h.Path)) {
			return invalid("harness path must be an absolute executable path without credentials")
		}
		for _, text := range []string{h.Label, h.AuthMethod} {
			if strings.TrimSpace(text) != text || strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) || unsafeProcessValue(text) {
				return invalid("harness label and authMethod must be printable text without credentials")
			}
		}
		// Unlike argv this text reaches an interactive terminal. Validate the
		// exact decoded command, including flags with a separate value word.
		if cmd := h.LoginCommand; cmd != "" {
			if len(cmd) > 256 || !harnessLoginCommand.MatchString(cmd) || unsafeProcessValue(cmd) {
				return invalid("harness loginCommand must be literal command words without credentials")
			}
			for word := range strings.SplitSeq(cmd, " ") {
				if processSecretFlag.MatchString(word) {
					return invalid("harness loginCommand cannot contain credential flags")
				}
			}
		}
		for _, arg := range h.Args {
			if !SafeProcessArgument(arg) || strings.ContainsFunc(arg, unicode.IsControl) {
				return invalid("harness args must be literal arguments without credentials")
			}
		}
		for _, name := range h.EnvPassthrough {
			if unsafeHarnessEnv(name) {
				return invalid("harness envPassthrough requires safe, non-sensitive environment variable names")
			}
		}
	}
	return nil
}

// processDir accepts exactly one absolute directory, never a list or a
// cwd-relative element. Check the expanded home as well as the written value.
func processDir(dir string) (string, bool) {
	if strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", false
		}
		dir = filepath.Join(home, dir[2:])
	}
	if !filepath.IsAbs(dir) || strings.ContainsRune(dir, filepath.ListSeparator) || strings.ContainsAny(dir, "\x00\r\n") ||
		runtime.GOOS == "windows" && strings.ContainsRune(dir, '"') {
		return "", false
	}
	return dir, true
}

func validateProcessEnv(e *Execution) error {
	if e == nil {
		return nil
	}
	for i, dir := range e.PathPrepend {
		if _, ok := processDir(dir); !ok || dir != strings.TrimSpace(dir) || unsafeProcessValue(dir) || strings.ContainsRune(dir, filepath.ListSeparator) {
			return invalid("execution.pathPrepend[%d] must be a single absolute or ~/ directory without credentials", i)
		}
	}
	var seen map[string]bool
	if runtime.GOOS == "windows" {
		seen = make(map[string]bool, len(e.Env))
	}
	for key, value := range e.Env {
		if unsafeProcessName(key) || unsafeProcessValue(value) {
			return invalid("execution.env must contain only non-sensitive variable names and literal values; use execution.pathPrepend for PATH")
		}
		if seen != nil {
			if seen[processKey(key)] {
				return invalid("execution.env contains duplicate variable names ignoring case")
			}
			seen[processKey(key)] = true
		}
	}
	return nil
}

func processKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// Neither a shadowed global binding nor its trusted replacement is an
// implicit grant to subprocesses. Never resolve or retain credential values.
func (e *Execution) bindProviderEnv(catalogs ...map[string]Provider) {
	var bound map[string]bool
	for _, catalog := range catalogs {
		for _, provider := range catalog {
			if provider.Settings == nil {
				continue
			}
			if name, ok := EnvName(provider.Settings.APIKey); ok {
				if bound == nil {
					bound = make(map[string]bool)
				}
				bound[processKey(name)] = true
			}
		}
	}
	e.providerEnv = bound
}

// RestrictedExecution supplies default limits when the provider catalog could
// not be loaded. Unknown credential bindings must not mean full inheritance.
func RestrictedExecution() Execution {
	e := (*Execution)(nil).Limits()
	e.restricted = true
	return e
}

func systemPath() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	return "/usr/bin:/bin"
}

func (e Execution) hostPath() string {
	if e.restricted || e.providerEnv["PATH"] {
		return systemPath()
	}
	return os.Getenv("PATH")
}

// SandboxEnv shares the host search directories, but no other inherited
// variables, with a sandboxed tool. Use system tools when no directory is usable.
func (e Execution) SandboxEnv(local map[string]string) []string {
	path := e.hostPath()
	if !slices.ContainsFunc(filepath.SplitList(path), filepath.IsAbs) {
		path = systemPath()
	}
	return e.ChildEnvWithOverrides([]string{"PATH=" + path}, local)
}

// SameProcessEnv determines whether a running process can be reused after
// reload, including when an inherited variable becomes a provider credential.
func (e Execution) SameProcessEnv(other Execution) bool {
	return e.restricted == other.restricted && maps.Equal(e.providerEnv, other.providerEnv) &&
		slices.Equal(e.PathPrepend, other.PathPrepend) && maps.Equal(e.Env, other.Env)
}

// PathPrefix expands the configured directories without any inherited PATH.
func (e Execution) PathPrefix() string {
	return strings.Join(e.childPath(""), string(filepath.ListSeparator))
}

// childPath drops every empty or relative inherited entry: neither a child
// process nor our own executable lookup should search the workspace implicitly.
func (e Execution) childPath(base string) []string {
	dirs := filepath.SplitList(base)
	out := dirs[:0]
	if len(e.PathPrepend) > 0 {
		out = make([]string, 0, len(e.PathPrepend)+len(dirs))
		for _, dir := range e.PathPrepend {
			if path, ok := processDir(dir); ok {
				out = append(out, path)
			}
		}
	}
	for _, dir := range dirs {
		if filepath.IsAbs(dir) {
			out = append(out, dir)
		}
	}
	return out
}

// ChildEnv overlays validated global settings on a caller-selected environment.
// In particular, nil means no inherited variables, not os.Environ. Return a
// non-nil slice even then, since exec.Cmd treats a nil Env as host inheritance.
func (e Execution) ChildEnv(base []string) []string {
	return e.ChildEnvWithOverrides(base, nil)
}

// ChildEnvWithOverrides excludes provider bindings from inheritance, not from
// explicit server-local grants. Local settings outrank global defaults; even
// an explicit PATH is restricted to absolute directories.
func (e Execution) ChildEnvWithOverrides(base []string, local map[string]string) []string {
	if e.restricted {
		base = nil
	}
	overrides := processOverrides(e.Env, local, runtime.GOOS == "windows")
	out := make([]string, 0, len(base)+len(overrides)+1)
	var path string
	if e.restricted || e.providerEnv["PATH"] {
		path = systemPath()
	}
	for _, entry := range base {
		name, value, _ := strings.Cut(entry, "=")
		key := processKey(name)
		if e.providerEnv[key] {
			continue
		}
		if key == "PATH" {
			path = value
		} else if _, replaced := overrides[key]; !replaced {
			out = append(out, entry)
		}
	}
	if explicit, ok := overrides["PATH"]; ok {
		path = explicit
	}
	if dirs := e.childPath(path); len(dirs) > 0 {
		out = append(out, "PATH="+strings.Join(dirs, string(filepath.ListSeparator)))
	}
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		if name != "PATH" {
			out = append(out, name+"="+overrides[name])
		}
	}
	return out
}

func processOverrides(defaults, local map[string]string, fold bool) map[string]string {
	if !fold {
		if len(local) == 0 {
			return defaults
		}
		if len(defaults) == 0 {
			return local
		}
		out := maps.Clone(defaults)
		maps.Copy(out, local)
		return out
	}
	// Global names are unique ignoring case. Preserve the stdio server's
	// deterministic sorted-last precedence for case variants on Windows.
	out := make(map[string]string, len(defaults)+len(local))
	for name, value := range defaults {
		out[strings.ToUpper(name)] = value
	}
	for _, name := range slices.Sorted(maps.Keys(local)) {
		out[strings.ToUpper(name)] = local[name]
	}
	return out
}

// LookPath resolves a bare executable on the same absolute PATH used when
// inheriting the host environment. exec.Command otherwise searches the host
// PATH before it sees Cmd.Env. Never change the process-wide environment.
func (e Execution) LookPath(file string) (string, error) {
	if filepath.IsAbs(file) {
		return exec.LookPath(file)
	}
	if file == "" || file == "." || file == ".." || filepath.Base(file) != file || filepath.VolumeName(file) != "" {
		return "", &exec.Error{Name: file, Err: exec.ErrDot}
	}
	for _, dir := range e.childPath(e.hostPath()) {
		if path, err := exec.LookPath(filepath.Join(dir, file)); err == nil {
			return path, nil
		}
	}
	return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
}

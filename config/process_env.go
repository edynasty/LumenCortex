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

	"github.com/edynasty/LumenCortex/internal/diag"
)

// Execution settings are plain configuration, not a credential store or a
// second way to override PATH. Reject startup hooks and loader overrides too.
var (
	processEnvName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	processSecretName  = regexp.MustCompile(`AUTH$|AUTHORIZATION|APIKEY|TOKEN|BEARER|CREDENTIAL|COOKIE|PASSWD|PASSWORD|PASSPHRASE|SECRET|PRIVATEKEY|ACCESSKEY`)
	processSecretValue = regexp.MustCompile(`(?i)\{\s*(?:env|secret)\s*:|\b(?:basic|bearer)\s+|` +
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
	out := make([]string, 0, len(base)+len(e.Env)+1)
	overrides := e.Env
	if runtime.GOOS == "windows" && len(e.Env) != 0 {
		overrides = make(map[string]string, len(e.Env))
		for name, value := range e.Env {
			overrides[processKey(name)] = value
		}
	}
	var path string
	for _, entry := range base {
		name, value, _ := strings.Cut(entry, "=")
		key := processKey(name)
		if key == "PATH" {
			path = value
		} else if _, replaced := overrides[key]; !replaced {
			out = append(out, entry)
		}
	}
	if dirs := e.childPath(path); len(dirs) > 0 {
		out = append(out, "PATH="+strings.Join(dirs, string(filepath.ListSeparator)))
	}
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		out = append(out, name+"="+overrides[name])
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
	for _, dir := range e.childPath(os.Getenv("PATH")) {
		if path, err := exec.LookPath(filepath.Join(dir, file)); err == nil {
			return path, nil
		}
	}
	return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
}

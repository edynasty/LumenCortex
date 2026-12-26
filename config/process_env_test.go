package config

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStdioServerEnvironmentPrecedenceByPlatform(t *testing.T) {
	base := map[string]string{"TOOL_MODE": "global", "KEEP": "1"}
	override := map[string]string{"Tool_Mode": "local"}
	windows := processOverrides(base, override, true)
	unix := processOverrides(base, override, false)
	if len(windows) != 2 || windows["KEEP"] != "1" || windows["TOOL_MODE"] != "local" || unix["TOOL_MODE"] != "global" || unix["Tool_Mode"] != "local" || len(base) != 2 || base["TOOL_MODE"] != "global" {
		t.Fatalf("windows=%v unix=%v base=%v", windows, unix, base)
	}
}

func TestExecutionExcludesOnlyTrustedProviderBindings(t *testing.T) {
	_, global := env(t)
	ws := canon(t, t.TempDir())
	writeFile(t, filepath.Join(ws, FileName), `{"providers":{"p":{"settings":{"apiKey":"{env:LCX_OTHER}"}}}}`)
	base := []string{"LCX_ROUTE=original", "LCX_OTHER=replacement", "KEEP=normal"}
	for _, trusted := range []bool{false, true} {
		workspaces := "[]"
		if trusted {
			workspaces = "[" + quote(ws) + "]"
		}
		writeFile(t, filepath.Join(global, FileName), `{"trustedWorkspaces":`+workspaces+`,"providers":{"p":{"settings":{"apiKey":"{env:LCX_ROUTE}"}}}}`)
		cfg, err := Load(ws)
		if err != nil {
			t.Fatal(err)
		}
		limits := cfg.Effective().Execution
		want := base[1:]
		if trusted {
			want = base[2:]
		}
		if !slices.Equal(limits.ChildEnv(base), want) || !slices.Equal(limits.Limits().ChildEnv(base), want) {
			t.Fatalf("wrong provider inheritance policy (trusted=%t)", trusted)
		}
	}
}

func TestRestrictedExecutionDisablesHostInheritanceAndLookup(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(filepath.Join(bin, "lcx-private-tool.exe"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	e := RestrictedExecution()
	if _, err := e.LookPath("lcx-private-tool.exe"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("restricted execution used host lookup: %v", err)
	}
	got := e.Limits().ChildEnv([]string{"PATH=" + bin, "LCX_ROUTE=private"})
	var want []string
	if filepath.ListSeparator == ':' {
		want = []string{"PATH=/usr/bin:/bin"}
	}
	if got == nil || !slices.Equal(got, want) {
		t.Fatal("restricted child inherited host variables or lost system PATH")
	}
}

func TestExecutionChildEnvUsesOnlySelectedBase(t *testing.T) {
	home, _ := env(t)
	t.Setenv("LCX_HOST_ONLY", "not-for-child")
	file, err := ParseDocument("lumencortex.yaml", []byte(`execution:
  pathPrepend: ["~/my tools"]
  env: {LCX_TOOL_MODE: "a=b $(echo literal)"}
`))
	if err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.ListSeparator)
	inherited := t.TempDir()
	path := "PATH=." + sep + sep + "bin" + sep + inherited
	base := []string{"KEEP=1", path, "LCX_TOOL_MODE=old"}
	got := file.Execution.ChildEnv(base)
	want := []string{"KEEP=1", "PATH=" + filepath.Join(home, "my tools") + sep + inherited, "LCX_TOOL_MODE=a=b $(echo literal)"}
	if !slices.Equal(got, want) || base[1] != path || base[2] != "LCX_TOOL_MODE=old" {
		t.Fatalf("child environment = %q, base = %q", got, base)
	}
	withoutBase := file.Execution.ChildEnv(nil)
	if !slices.Equal(withoutBase, []string{"PATH=" + filepath.Join(home, "my tools"), want[2]}) {
		t.Fatal("nil base inherited host variables")
	}
	if (Execution{}).ChildEnv(nil) == nil {
		t.Fatal("a nil Cmd.Env would inherit the entire host environment")
	}
}

func TestExecutionLookPathPrecedenceAndNoWorkingDirectory(t *testing.T) {
	home, _ := env(t)
	t.Chdir(t.TempDir())
	tool := "lcx-tool.exe"
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	fallback := t.TempDir()
	for _, dir := range []string{".", bin, fallback} {
		if err := os.WriteFile(filepath.Join(dir, tool), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sep := string(filepath.ListSeparator)
	path := "." + sep + sep + fallback
	t.Setenv("PATH", path)
	t.Setenv("GODEBUG", "execerrdot=0")
	e := Execution{PathPrepend: []string{"~/bin"}}
	if found, err := e.LookPath(tool); err != nil || found != filepath.Join(bin, tool) || os.Getenv("PATH") != path {
		t.Fatalf("configured lookup = %q, %v", found, err)
	}
	if found, err := (Execution{}).LookPath(tool); err != nil || found != filepath.Join(fallback, tool) {
		t.Fatalf("absolute fallback = %q, %v", found, err)
	}
	t.Setenv("PATH", "."+sep)
	if _, err := (Execution{}).LookPath(tool); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("lookup searched current directory: %v", err)
	}
	if _, err := e.LookPath("./" + tool); !errors.Is(err, exec.ErrDot) {
		t.Fatalf("relative command resolved against the host: %v", err)
	}
}

func TestExecutionRejectsUnsafeProcessSettingsWithoutEcho(t *testing.T) {
	home, _ := env(t)
	for _, key := range []string{"pAtH", "bad=name", "BAD\x00", "BASH_ENV", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "OPENAI_API_KEY", "gitHub_t_oKeN_file", "PASSWORD", "AUTHORIZATION"} {
		err := ValidateYAML(File{Execution: &Execution{Env: map[string]string{key: "private-marker"}}})
		if !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "private-marker") || strings.Contains(err.Error(), key) {
			t.Errorf("invalid name accepted or echoed: %q: %v", key, err)
		}
	}
	for _, value := range []string{"sk-proj-private-marker", "Bearer private-marker", "{env:PRIVATE}", "{secret:PRIVATE}", "https://user:private-marker@example.org", "https://example.org?a=1&token=private-marker", "private-marker\x00", "private-marker\nPATH=."} {
		err := ValidateYAML(File{Execution: &Execution{Env: map[string]string{"MODE": value}}})
		if !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "private-marker") || strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("unsafe value accepted or echoed: %v", err)
		}
	}
	for _, dir := range []string{".", "private-marker/bin", "~someone/private-marker", home + string(filepath.ListSeparator) + ".", home + "\x00private-marker"} {
		err := ValidateYAML(File{Execution: &Execution{PathPrepend: []string{dir}}})
		if !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "private-marker") {
			t.Errorf("invalid path accepted or echoed: %v", err)
		}
	}
}

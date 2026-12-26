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

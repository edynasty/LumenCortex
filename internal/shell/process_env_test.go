//go:build !windows

package shell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestBashPathPrependPreservesLoginPathAndHidesProviderEnv(t *testing.T) {
	interp := Bash()
	if interp.Name != "bash" {
		t.Skip("requires bash login initialization")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(`{"providers":{"p":{"settings":{"apiKey":"{env:LCX_ROUTE}"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	// Bash sources BASH_ENV for a non-interactive login after /etc/profile,
	// even on hosts where /etc/profile resets HOME or the entire PATH.
	init := filepath.Join(home, "login.bash")
	if err := os.WriteFile(init, []byte(`shopt -q login_shell || exit 90
[[ -z ${LCX_ROUTE+x} ]] || exit 91
export PATH='/login tools:/usr/bin:/bin'
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BASH_ENV", init)
	t.Setenv("LCX_ROUTE", "provider-marker")
	ws := t.TempDir()
	prefix := filepath.Join(home, `tool '"$(touch injected)`)
	settings := cfg.Effective().Execution
	settings.PathPrepend = []string{prefix, "~/second"}
	cmd, err := interp.Command(ws, `printf '%s\n' "$PATH" "${__LCX_PROCESS_PATH-unset}" "${LCX_ROUTE-unset}" "$#"`, settings)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.Output()
	if err != nil || string(out) != prefix+":"+filepath.Join(home, "second")+":/login tools:/usr/bin:/bin\nunset\nunset\n0\n" {
		t.Fatalf("login environment mismatch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "injected")); !os.IsNotExist(err) || os.Getenv("LCX_ROUTE") != "provider-marker" {
		t.Fatal("login interpreted a directory as code or changed the host environment")
	}
}

func TestForegroundExecutionEnvironmentSurvivesLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LCX_TEST_MODE", "host")
	ws := t.TempDir()
	bin := filepath.Join(t.TempDir(), `tools '$(touch injected)'`)
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "lcx-env-probe"), []byte("#!/bin/sh\nprintf '%s' \"$LCX_TEST_MODE\""), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, interp := range []Interpreter{System(), Bash()} {
		runner := New(ws)
		runner.Interpreter = interp
		runner.Execution = config.Execution{PathPrepend: []string{bin}, Env: map[string]string{"LCX_TEST_MODE": "$(touch injected)"}}
		result, err := runner.Run(t.Context(), `lcx-env-probe`, nil)
		if err != nil || result.ExitCode != 0 || string(result.Stdout.Head) != "$(touch injected)" || result.Command != "lcx-env-probe" {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q, err %v", interp.Name, result.ExitCode, result.Stdout.Head, result.Stderr.Head, err)
		}
		if _, err := os.Stat(filepath.Join(ws, "injected")); !os.IsNotExist(err) || os.Getenv("LCX_TEST_MODE") != "host" {
			t.Fatal("environment was interpreted as shell code or leaked to the host")
		}
	}
}

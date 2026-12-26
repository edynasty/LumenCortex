//go:build !windows

package shell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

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

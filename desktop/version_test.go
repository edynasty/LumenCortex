package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func decodeSelfCheck(t *testing.T, raw []byte) selfCheckResult {
	t.Helper()
	var result selfCheckResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("--self-check printed no JSON object: %v\n%s", err, raw)
	}
	return result
}

// --self-check opens no Engine: it starts the lcx-go daemon (DT-08), requires a ready daemon.health
// and stops it, leaving no process behind. TestMain provides LCX_WAVE0_DAEMON.
func TestSelfCheckStartsHealthChecksAndStopsDaemon(t *testing.T) {
	bin := os.Getenv(selfCheckDaemonEnv)
	if bin == "" {
		t.Fatal("TestMain did not provide LCX_WAVE0_DAEMON")
	}
	var out, errOut bytes.Buffer
	handled, code := handleDiagnosticArgs([]string{"--self-check"}, &out, &errOut)
	if !handled || code != 0 {
		t.Fatalf("handled=%v code=%d stderr=%s stdout=%s", handled, code, errOut.String(), out.String())
	}
	result := decodeSelfCheck(t, out.Bytes())
	d := result.Daemon
	if !result.OK || result.Error != "" || d == nil {
		t.Fatalf("self-check result: %s", out.String())
	}
	if d.Executable != bin || d.Source != "env" || d.State != "ready" || !d.Stopped || d.PID <= 0 || d.ServerInstanceID == "" || d.HostAPI == "" {
		t.Fatalf("daemon report: %+v", *d)
	}
	if err := syscall.Kill(d.PID, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("daemon pid %d still exists after the self-check (kill 0: %v)", d.PID, err)
	}
	if result.Version.AppVersion == "" || result.Version.CoreRuntimeVersion == "" {
		t.Fatalf("self-check carries no build identity: %+v", result.Version)
	}
}

// Without a usable lcx-go the self-check fails with a parseable report instead of opening anything else.
func TestSelfCheckFailsWithoutDaemonExecutable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-lcx-go")
	t.Setenv(selfCheckDaemonEnv, missing)
	var out bytes.Buffer
	handled, code := handleDiagnosticArgs([]string{"--self-check"}, &out, io.Discard)
	if !handled || code != 1 {
		t.Fatalf("handled=%v code=%d stdout=%s", handled, code, out.String())
	}
	result := decodeSelfCheck(t, out.Bytes())
	if result.OK || result.Error == "" || result.Daemon == nil || result.Daemon.Executable != missing || result.Daemon.State != "" {
		t.Fatalf("self-check result: %s", out.String())
	}
}

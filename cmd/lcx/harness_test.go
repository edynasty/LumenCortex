package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func cliHarnessPeer(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "peer.exe")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, "./testdata/harness").CombinedOutput(); err != nil {
		t.Fatalf("build external peer: %v %s", err, out)
	}
	return bin
}

func TestCLIModelsCatalogAndRecursion(t *testing.T) {
	bin := cliHarnessPeer(t)
	file, ws := isolatedCLIEnv(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(ws, "not-installed")
	registry := fmt.Sprintf(`,"harnesses":{"omp":{"path":%q},"agy":{"path":%q},"opencode":{"path":%q},"custom":{"path":%q,"args":["models-peer"],"label":"Custom"}}`, self, missing, missing, bin)
	query := func(want int, args ...string) {
		t.Helper()
		out, stderr, err := runCLISubprocess(t, ws, nil, append([]string{"models"}, args...)...)
		var r struct {
			Models    []struct{ Harness, Label, ModelID, Name string }
			Harnesses []struct{ Harness, Status string }
		}
		if err != nil || json.Unmarshal([]byte(out), &r) != nil || len(r.Models) != want || r.Models[0].ModelID != "local/m" || r.Models[0].Harness != "lcx" || strings.Contains(out, "LOCAL_TEST_KEY") || strings.Contains(out, "models-peer") || strings.Contains(out, bin) {
			t.Fatalf("model query: %v %s %s", err, stderr, out)
		}
		if want == 2 && (r.Models[1].Harness != "custom" || r.Models[1].Name != "External" || r.Models[1].ModelID != "vendor/m") {
			t.Fatal("lost external model route")
		}
		if want == 2 && (len(r.Harnesses) != 4 || r.Harnesses[2].Harness != "omp" || r.Harnesses[2].Status != "missing") {
			t.Fatal("a renamed lcx build was admitted as an external peer")
		}
		if want == 1 && len(args) != 0 && len(r.Harnesses) != 0 {
			t.Fatal("untrusted registry disclosed")
		}
	}
	writeConfig(t, file, globalFor("http://127.0.0.1:1", registry+fmt.Sprintf(`,"trustedWorkspaces":[%q]`, ws)))
	query(1)
	query(2, "--probe")
	query(2)
	writeConfig(t, file, globalFor("http://127.0.0.1:1", registry))
	query(1, "--probe")
	if _, stderr, err := runCLISubprocess(t, ws, map[string]string{"LCX_ACP_DEPTH": "1"}, "acp"); err == nil || !strings.Contains(stderr, "nested lcx acp") {
		t.Fatalf("recursive lcx acp: %v %s", err, stderr)
	}
}

func TestCLIExternalHarnessProbeCannotSetBoundSession(t *testing.T) {
	file, ws := isolatedCLIEnv(t)
	writeConfig(t, file, fmt.Sprintf(`{"trustedWorkspaces":[%q]}`, ws))
	_, stderr, err := runCLISubprocess(t, ws, nil, "harness", "omp", "--probe", "--session", "bound", "--set", "mode=plan")
	if err == nil || !strings.Contains(stderr, "--probe with --session is read-only") {
		t.Fatalf("bound probe: %v %s", err, stderr)
	}
}

func TestCLIExternalHarnessCannotFallBackToNative(t *testing.T) {
	file, ws := isolatedCLIEnv(t)
	missing := filepath.Join(t.TempDir(), "missing-agent")
	writeConfig(t, file, fmt.Sprintf(`{"trustedWorkspaces":[%q],"harnesses":{"agy":{"path":%q}}}`, ws, missing))
	for _, action := range []string{"--probe", "attempt"} {
		out, stderr, err := runCLISubprocess(t, ws, nil, "harness", "agy", action)
		var v map[string]any
		if err == nil || json.Unmarshal([]byte(out), &v) != nil || v["harness"] != "agy" || strings.Contains(out+stderr, missing) {
			t.Fatalf("%s diagnosis: %q %q %v", action, out, stderr, err)
		}
		if action == "--probe" {
			if v["status"] != "missing" || v["sessionId"] != nil {
				t.Fatalf("probe: %v", v)
			}
			continue
		}
		if v["status"] != "failed" || v["exitKind"] != "missing" || v["sessionId"] == nil || v["usage"] != nil || v["spend"] != nil {
			t.Fatalf("unexpected terminal: %v", v)
		}
	}
}

package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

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

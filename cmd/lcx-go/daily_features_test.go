package main

import (
	"slices"
	"strings"
	"testing"
)

func TestAgentOptionsMoveLightFromEnv(t *testing.T) {
	for _, key := range []string{"LCX_WORKFLOW", "LCX_WORK_UNITS", "LCX_DELIVERY", "LCX_DEADLINE", "LCX_DEADLINE_RESERVE",
		"LCX_TOKEN_BUDGET", "LCX_MAX_TOOL_CALLS", "LCX_MAX_MODEL_REQUESTS", "LCX_COST_WARNING_USD", "LCX_COST_LIMIT_USD"} {
		t.Setenv(key, "")
	}
	for _, raw := range []string{"", "0", "1"} {
		t.Setenv("LCX_MOVE_LIGHT", raw)
		opts, err := agentOptionsFromEnv()
		if err != nil {
			t.Fatal(err)
		}
		if (opts.MoveLight == nil) != (raw == "") || opts.MoveLight != nil && *opts.MoveLight != (raw == "1") {
			t.Fatalf("LCX_MOVE_LIGHT=%q did not preserve the CLI override", raw)
		}
	}
	t.Setenv("LCX_MOVE_LIGHT", "2")
	if _, err := agentOptionsFromEnv(); err == nil || !strings.Contains(err.Error(), "LCX_MOVE_LIGHT") {
		t.Fatalf("invalid MoveLight override: %v", err)
	}
}

func TestDailyCLIFeaturesAndOverrides(t *testing.T) {
	global, ws := isolatedCLIEnv(t)
	t.Setenv("LOCAL_TEST_KEY", "fixture")
	t.Setenv("LCX_COGNITION", "")
	t.Setenv("LCX_POLICY", "full")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	srv := newScriptedSSEServer(t, func(int, map[string]any) sseReply { return sseReply{Text: "finished"} })
	file := strings.Replace(globalFor32K(srv.URL), `{`, `{"features":{"subagents":true,"firstExitAudit":true,"cognition":false,"notebooks":false,"workUnits":false,"lsp":false},`, 1)
	writeConfig(t, global, file)
	for i, env := range []map[string]string{nil, {"LCX_SUBAGENTS": "0", "LCX_FIRST_EXIT_AUDIT": "0"}} {
		if _, stderr, err := runCLISubprocess(t, ws, env, "agent", "inspect"); err != nil {
			t.Fatalf("%v: %s", err, stderr)
		}
		reqs := srv.requests()
		if len(reqs) != i+2 {
			t.Fatalf("expected one audit only on first invocation; got %d requests", len(reqs))
		}
		names := wireToolNames(t, reqs[len(reqs)-1].Body)
		if slices.Contains(names, "spawn_subagent") != (i == 0) || !slices.Contains(names, "read_file") {
			t.Fatalf("subagent override: %v", names)
		}
		for _, name := range names {
			for _, prefix := range []string{"notebook_", "work_unit_", "lsp_", "knowledge_"} {
				if strings.HasPrefix(name, prefix) {
					t.Fatalf("disabled tool: %q", name)
				}
			}
		}
	}
}

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The CLI's delivery hook refuses a completion only when the host asked for it and the contract is
// provably unmet; the settlement after the run stays the only delivery verdict.
func TestCLIDeliveryStopHook(t *testing.T) {
	for name, tc := range map[string]struct {
		hook, contract, deadline string
		writeAt                  int
		requests                 int
		delivery                 string
	}{
		"written after the refusal": {"1", `{"files":[{"path":"out.txt","changed":true}]}`, "", 1, 3, "verified"},
		"never written":             {"1", `{"files":[{"path":"out.txt"}]}`, "", -1, 4, "failed"},
		"already written":           {"1", `{"files":[{"path":"out.txt"}]}`, "", 0, 2, "verified"},
		"not asked for":             {"", `{"files":[{"path":"out.txt"}]}`, "", -1, 1, "failed"},
		"no contract":               {"1", "", "", -1, 1, ""},
		"not observable":            {"1", `{"commit":true}`, "", -1, 1, "verification_unavailable"},
		"near the deadline":         {"1", `{"files":[{"path":"out.txt"}]}`, "100s", -1, 1, "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			reqs, got, errOut := cliStopRun{delivery: tc.hook, contract: tc.contract, deadline: tc.deadline, writeAt: tc.writeAt}.run(t)
			if n := len(reqs); n != tc.requests || got != tc.delivery {
				t.Fatalf("requests=%d delivery=%q, want %d and %q\n%s", n, got, tc.requests, tc.delivery, errOut)
			}
			if tc.requests > 1 && tc.writeAt != 0 && !strings.Contains(errOut, "cli.delivery") {
				t.Fatalf("no audit of the refusal: %s", errOut)
			}
		})
	}
}

type cliStopRun struct {
	delivery, audit, contract, deadline string
	writeAt                             int
}

func (run cliStopRun) run(t *testing.T) (requests []recordedWireReq, delivery, events string) {
	t.Helper()
	globalFile, ws := isolatedCLIEnv(t)
	t.Setenv("LOCAL_TEST_KEY", "k")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_POLICY", "full")
	t.Setenv("LCX_COGNITION", "0")
	t.Setenv("LCX_DELIVERY_STOP_HOOK", run.delivery)
	t.Setenv("LCX_FIRST_EXIT_AUDIT", run.audit)
	t.Setenv("LCX_DEADLINE", run.deadline)
	t.Setenv("LCX_EVENTS", "1")
	t.Setenv("LCX_DELIVERY", "")
	if run.contract != "" {
		path := filepath.Join(t.TempDir(), "delivery.json")
		if err := os.WriteFile(path, []byte(run.contract), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("LCX_DELIVERY", path)
	}
	srv := newScriptedSSEServer(t, func(step int, _ map[string]any) sseReply {
		if step == run.writeAt {
			return sseReply{ToolCalls: []sseToolCall{{ID: "w", Name: "write_file", Args: map[string]any{"path": "out.txt", "content": "x"}}}}
		}
		return sseReply{Text: "done"}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))
	out, events, err := runCLISubprocess(t, ws, nil, "agent", "write out.txt")
	if err != nil {
		t.Fatalf("%v\n%s\n%s", err, out, events)
	}
	var res struct {
		Status   string
		Delivery *struct{ Status string }
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if res.Status != "completed" {
		t.Fatalf("status=%s, want completed\n%s", res.Status, events)
	}
	if res.Delivery != nil {
		delivery = res.Delivery.Status
	}
	return srv.requests(), delivery, events
}

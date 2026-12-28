package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIFirstExitAudit(t *testing.T) {
	for name, tc := range map[string]struct {
		flag, deadline string
		delivery       bool
		wantAudit      bool
	}{
		"default":            {},
		"disabled":           {flag: "0"},
		"boolean":            {flag: "true"},
		"padded":             {flag: " 1 "},
		"under twice margin": {flag: "1", deadline: "210s"},
		"ample time":         {flag: "1", deadline: "5m", wantAudit: true},
		"no deadline":        {flag: "1", wantAudit: true},
		"delivery first":     {flag: "1", delivery: true, wantAudit: true},
	} {
		t.Run(name, func(t *testing.T) {
			run := cliStopRun{audit: tc.flag, deadline: tc.deadline, writeAt: -1}
			wantRequests := 1
			if tc.delivery {
				run.delivery = "1"
				run.contract = `{"files":[{"path":"out.txt","changed":true}]}`
				run.writeAt = 1
				wantRequests += 2 // delivery denial, then write_file
			}
			if tc.wantAudit {
				wantRequests++
			}
			reqs, delivery, events := run.run(t)
			if len(reqs) != wantRequests {
				t.Fatalf("requests=%d, want %d", len(reqs), wantRequests)
			}
			if tc.flag != "1" && strings.Contains(events, "cli.first_exit_audit") {
				t.Fatal("unexpected audit hook registration")
			}
			if tc.delivery {
				if delivery != "verified" || !strings.Contains(events, "cli.delivery") {
					t.Fatalf("delivery=%q, want verified and a delivery event", delivery)
				}
				first := lastUserFeedback(reqs[1])
				if !strings.Contains(first, "delivery contract") || !strings.Contains(first, "out.txt") {
					t.Fatalf("first refusal was not for missing delivery: %q", first)
				}
			}
			if tc.wantAudit {
				if !strings.Contains(events, "cli.first_exit_audit") {
					t.Fatal("missing audit hook event")
				}
				feedback := strings.ToLower(lastUserFeedback(reqs[len(reqs)-1]))
				if strings.Contains(feedback, "read-only") {
					t.Fatalf("audit must allow repairs: %q", feedback)
				}
				for _, part := range []string{
					"assumptions", "independent tool evidence", "does not rely on the same assumptions",
					"only if evidence is missing", "1–2 minimal independent probes in total",
					"disproves", "defect or omission", "fix the deliverable", "verify the fix",
					"concise final answer", "without speculative edits or an audit report",
				} {
					if !strings.Contains(feedback, part) {
						t.Fatalf("missing %q in audit: %q", part, feedback)
					}
				}
			}
		})
	}
}

// An optional audit must not sacrifice a checked deliverable to a known cap.
func TestCLIFirstExitAuditKeepsRoomForProbeAndReply(t *testing.T) {
	for _, tc := range []struct {
		name, steps, requests, tools string
		wantAudit                    bool
	}{
		{"last step", "2", "", "", false},
		{"one more step", "3", "", "", false},
		{"last request", "", "2", "", false},
		{"one tool left", "", "", "2", false},
		{"room for both", "4", "4", "3", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LCX_MAX_STEPS", tc.steps)
			t.Setenv("LCX_MAX_MODEL_REQUESTS", tc.requests)
			t.Setenv("LCX_MAX_TOOL_CALLS", tc.tools)
			run := cliStopRun{audit: "1", delivery: "1", contract: `{"files":[{"path":"out.txt","changed":true}]}`, writeAt: 0}
			reqs, delivery, events := run.run(t)
			want := 2 // write, then propose completion
			if tc.wantAudit {
				want++
			}
			if delivery != "verified" || len(reqs) != want || (tc.wantAudit && !strings.Contains(lastUserFeedback(reqs[2]), "independent tool evidence")) {
				t.Fatalf("delivery=%q requests=%d want=%d\n%s", delivery, len(reqs), want, events)
			}
		})
	}
}

func TestCLIFirstExitAuditSkipsReportOnlyWorkflow(t *testing.T) {
	clearAgentOptionsEnv(t)
	path := filepath.Join(t.TempDir(), "workflow.json")
	writeConfig(t, path, `{"id":"deliver","entry":"write","actions":{
		"write":{"allowedTools":["write_file"],"outcomes":[{"when":{"tool":"write_file","ok":true,"mutatesWorkspace":true},"set":{"written":true}}],
		"routes":[{"to":"report","when":{"fact":"written"}}]},"report":{"terminal":true,"allowedTools":[]}}}`)
	t.Setenv("LCX_WORKFLOW", path)
	run := cliStopRun{audit: "1", delivery: "1", contract: `{"files":[{"path":"out.txt","changed":true}]}`, writeAt: 0}
	reqs, delivery, events := run.run(t)
	if len(reqs) != 2 || delivery != "verified" || !strings.Contains(events, "cli.first_exit_audit") {
		t.Fatalf("write and report should suffice: requests=%d delivery=%q\n%s", len(reqs), delivery, events)
	}
	if tools, _ := reqs[1].Body["tools"].([]any); len(tools) != 0 {
		t.Fatalf("report ran with tools: %v", tools)
	}
}

// Opting into an audit must not turn a fourth Stop refusal into a new
// completion gate, even if delivery succeeds after the third refusal.
func TestCLIFirstExitAuditHonorsStopLimit(t *testing.T) {
	for _, tc := range []struct {
		writeAt, requests int
		status            string
	}{{-1, 4, "failed"}, {3, 5, "verified"}} {
		run := cliStopRun{audit: "1", delivery: "1", contract: `{"files":[{"path":"out.txt"}]}`, writeAt: tc.writeAt}
		reqs, status, _ := run.run(t)
		if status != tc.status || len(reqs) != tc.requests {
			t.Fatalf("after three delivery refusals got %d requests, delivery %q", len(reqs), status)
		}
		for _, req := range reqs[1:4] {
			if !strings.Contains(lastUserFeedback(req), "delivery contract") {
				t.Fatal("audit displaced a delivery refusal")
			}
		}
	}
}

func lastUserFeedback(req recordedWireReq) string {
	msgs, _ := req.Body["messages"].([]any)
	for i := len(msgs) - 1; i >= 0; i-- {
		m, _ := msgs[i].(map[string]any)
		if m["role"] == "user" {
			text, _ := m["content"].(string)
			return text
		}
	}
	return ""
}

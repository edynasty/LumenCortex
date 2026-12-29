package runtime

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestToolTargetNamesWhatACallActsOn(t *testing.T) {
	long := strings.Repeat("界", MaxHostToolTarget)
	for name, tt := range map[string]struct {
		args string
		want string
		more int
	}{
		"command":             {`{"command":"go test ./host","timeout_sec":60}`, "go test ./host", 0},
		"script":              {`{"command":"\n  set -e\nmake"}`, "set -e…", 0},
		"search over its dir": {`{"path":"internal","query":"func Open"}`, "func Open", 0},
		"file":                {`{"path":"a/b.go","content":"package b"}`, "a/b.go", 0},
		"read batch":          {`{"files":[{"path":"a.go"},{"path":"b.go"},{"path":"c.go"}]}`, "a.go", 2},
		"patch batch":         {`{"patches":[{"path":"a.go","operation":"delete"}]}`, "a.go", 0},
		"empty batch":         {`{"files":[],"path":"a.go"}`, "a.go", 0},
		"task":                {`{"objective":"fix the race"}`, "fix the race", 0},
		"blank first key":     {`{"command":"  ","path":"a.go"}`, "a.go", 0},
		"not a string":        {`{"path":{"nested":"a.go"},"name":"n"}`, "n", 0},
		"nothing telling":     {`{"limit":3}`, "", 0},
		"not an object":       {`"text"`, "", 0},
		"invalid":             {`{"path":`, "", 0},
		"control characters":  {`{"path":"a\u202e\tb\u0007.go"}`, "a  b .go", 0},
		// The assignment is on a later line, so the visible line alone would not look secret.
		"secret on a later line": {`{"command":"curl https://example.com \\\n -H 'x-api-key: abcdef123456'"}`, diag.Redacted, 0},
		"credential option":      {`{"command":"curl -u alice:example-password https://example.org"}`, diag.Redacted, 0},
	} {
		if got, more := toolTarget(json.RawMessage(tt.args)); got != tt.want || more != tt.more {
			t.Errorf("%s: %q +%d, want %q +%d", name, got, more, tt.want, tt.more)
		}
	}
	raw, _ := json.Marshal(map[string]string{"query": long})
	if got, _ := toolTarget(raw); len(got) > MaxHostToolTarget || !utf8.ValidString(got) || !strings.HasSuffix(got, "界…") {
		t.Errorf("long target: %d bytes, valid=%t", len(got), utf8.ValidString(got))
	}
}

func TestToolOutcomeReadsTheStoredResult(t *testing.T) {
	code := func(n int) *int { return &n }
	for _, tt := range []struct {
		origin, content string
		outcome         string
		exit            *int
		ms              int64
	}{
		{"", `{"exitCode":0,"durationNanos":1500000}`, hostToolOK, code(0), 1},
		{"", `{"exitCode":2,"stderr":"x"}` + "\n\n[hook] advice", hostToolFailed, code(2), 0},
		{"", `{"error":"no such file"}`, hostToolFailed, nil, 0},
		{"", `{"error":null,"path":"a.go"}`, hostToolOK, nil, 0},
		{"", "package main\n", hostToolOK, nil, 0},
		{"", `{"truncated`, hostToolOK, nil, 0},
		{"", "", hostToolOK, nil, 0},
		{"", `{"exitCode":"x"}`, hostToolOK, nil, 0},
		// bash, asked to run in the background and moved there after yield_sec; a job tool names the job
		// without a mode.
		{"", `{"jobId":"j","mode":"background","state":"queued"}`, hostToolBackground, nil, 0},
		{"", `{"jobId":"j","backgrounded":true,"mode":"background","state":"running","durationNanos":2000000}`, hostToolBackground, nil, 2},
		{"", `{"jobId":"j","mode":"background","error":"lost it"}`, hostToolFailed, nil, 0},
		{"", `{"jobId":"j","state":"running"}`, hostToolOK, nil, 0},
		// MCP, whole and cut.
		{"", `{"content":[{"type":"text","text":"no access"}],"isError":true}`, hostToolFailed, nil, 0},
		{"", `{"isError":true,"kept":0,"total":70000,"truncated":true}`, hostToolFailed, nil, 0},
		{"", `{"content":[{"type":"text","text":"fine"}]}`, hostToolOK, nil, 0},
		// The loop refused the call, or the run ended while it ran.
		{protocol.OriginToolNotStarted, "tool is not allowed in the current working set", hostToolFailed, nil, 0},
		{protocol.OriginToolInterrupted, session.InterruptedToolResult, hostToolFailed, nil, 0},
		{protocol.OriginToolInterrupted, `{"exitCode":0,"durationNanos":3000000}`, hostToolFailed, code(0), 3},
	} {
		outcome, exit, ms := toolOutcome(tt.origin, tt.content)
		if outcome != tt.outcome || (exit == nil) != (tt.exit == nil) || exit != nil && *exit != *tt.exit || ms != tt.ms {
			t.Errorf("%s %s: %s %v %d", tt.origin, tt.content, outcome, exit, ms)
		}
	}
}

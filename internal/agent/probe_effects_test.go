package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
)

func TestH02ProbeCertificateUnrecordedEffects(t *testing.T) {
	repo, _ := probeAnchorWorkspace(t)
	l := Loop{Snapshots: repo}
	for _, tc := range []struct {
		name    string
		tools   []string
		unknown int
	}{
		{"local reads", []string{"read_file", "list_dir", "find_files", "search_text", "read_thread", "notebook_read", "lsp_hover"}, 0},
		{"background settlement", []string{"job_wait"}, 1},
		{"unit checks", []string{"work_unit_update"}, 1},
		{"kernel", []string{"eval"}, 1},
		{"replay", []string{"apply_experience"}, 1},
		{"unrecognized", []string{"future_tool"}, 1},
		{"mixed", []string{"eval", "read_file", "job_wait", "future_tool"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var groups [][]window.Entry
			for i, name := range tc.tools {
				groups = append(groups, probeAnchorGroup(int64(1+2*i), fmt.Sprintf("call-%d", i), name))
			}
			mark := session.ContextMark{From: 1, Through: int64(2 * len(groups)), Outcome: "refuted", Goal: "inspect"}
			anchor, raw, ok := l.freezeProbe(t.Context(), mark, groups, nil)
			var c probeCertificate
			if !ok || json.Unmarshal(raw, &c) != nil || c.Unknown != tc.unknown || c.ResidueAtClose.Partial != (tc.unknown > 0) ||
				!strings.Contains(anchor, fmt.Sprintf("partial=%t", tc.unknown > 0)) || !strings.Contains(anchor, fmt.Sprintf("unknown=%d:", tc.unknown)) {
				t.Fatalf("wrong close evidence: %q %s", anchor, raw)
			}
		})
	}
	for _, tool := range []string{"probe", "write_file", "bash", "mcp__server__read_file"} {
		c := probeCertificate{From: 1}
		if c.bindExecutions([][]window.Entry{probeAnchorGroup(1, "call", tool)}, nil) {
			t.Errorf("accepted missing required %s execution", tool)
		}
	}
}

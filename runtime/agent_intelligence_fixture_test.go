package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A scripted analyst collects a paged input, replaces a value under a revision
// precondition, and verifies the resulting file. A second writer lands between the
// read and the edit. The independent oracle checks the numerical result AND that
// writer's provenance label. This tests the runtime, not a model's choice of tools.
func TestIntelligenceFixtureMedianWithConcurrentLabel(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine := openTestEngine(t)
	dst := filepath.Join(engine.workspace, "result.txt")
	writeFile(t, filepath.Join(engine.workspace, "series.txt"), "signed readings, unit=ticks\n9\n-3\n5\n1\nend\n")
	writeFile(t, dst, "label=day\nmedian=?\n")
	goal := "Report the median of the four signed readings in ticks in result.txt. Preserve the operator's label."
	handle := newTestSession(t, engine, goal)
	var median int
	output := func(req protocol.ProviderRequest, id string) (string, string, error) {
		var doc struct{ Content, Rev string }
		err := json.Unmarshal([]byte(lastToolResult(req, id)), &doc)
		return doc.Content, doc.Rev, err
	}
	replace := func(id, revision string) protocol.ProviderResponse {
		args, _ := json.Marshal(map[string]string{"path": "result.txt", "old_text": "median=?",
			"new_text": fmt.Sprintf("median=%d", median), "base_rev": revision})
		return toolCalls(tc(id, "replace_in_file", string(args)))
	}
	p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		fail := func(reason string) (protocol.ProviderResponse, error) {
			return protocol.ProviderResponse{}, fmt.Errorf("fixture step %d: %s", n, reason)
		}
		switch n {
		case 1:
			return toolCalls(tc("series", "read_file", `{"path":"series.txt","start_line":2,"end_line":5}`),
				tc("before", "read_file", `{"path":"result.txt"}`)), nil
		case 2:
			var samples []int
			for _, line := range strings.Split(lastToolResult(req, "series"), "\n") {
				if _, v, ok := strings.Cut(line, "|"); ok {
					value, err := strconv.Atoi(v)
					if err != nil {
						return fail("range included a non-data row")
					}
					samples = append(samples, value)
				}
			}
			if len(samples) != 4 {
				return fail("wrong number of samples")
			}
			slices.Sort(samples)
			median = (samples[1] + samples[2]) / 2
			content, rev, err := output(req, "before")
			if err != nil || content != "label=day\nmedian=?\n" || rev == "" {
				return fail("initial file or revision missing")
			}
			if err := os.WriteFile(dst, []byte("label=night\nmedian=?\n"), 0600); err != nil {
				return protocol.ProviderResponse{}, err
			}
			return replace("stale", rev), nil
		case 3:
			b, err := os.ReadFile(dst)
			if err != nil || string(b) != "label=night\nmedian=?\n" || lastToolResult(req, "stale") == "" {
				return fail("stale edit was applied or failure not observable")
			}
			return toolCalls(tc("updated", "read_file", `{"path":"result.txt"}`)), nil
		case 4:
			content, rev, err := output(req, "updated")
			if err != nil || rev == "" || !strings.Contains(content, "label=night") {
				return fail("missing updated view")
			}
			return replace("repair", rev), nil
		case 5:
			return toolCalls(tc("verify", "read_file", `{"path":"result.txt"}`)), nil
		case 6:
			content, _, err := output(req, "verify")
			if err != nil || content != fmt.Sprintf("label=night\nmedian=%d\n", median) {
				return fail("readback disagrees")
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "Verified the saved median and label."}}, nil
		default:
			return fail("unexpected request")
		}
	}}
	opts := AgentOptions{ModelRef: bindRef(engine, "a", p), Policy: "workspace", MaxSteps: 7,
		ToolAllowlist: []string{"read_file", "replace_in_file"}}
	result, err := engine.RunAgent(context.Background(), handle.ID, opts)
	actual, readErr := os.ReadFile(dst)
	if err != nil || result.Status != "completed" || p.n != 6 || readErr != nil || string(actual) != "label=night\nmedian=3\n" {
		t.Fatalf("status=%s requests=%d artifact=%q error=%v read=%v", result.Status, p.n, actual, err, readErr)
	}
}

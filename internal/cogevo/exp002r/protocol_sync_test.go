package exp002r

import (
	"strings"
	"testing"
)

// TestProtocolSync_EXP002R_REG_OBS_01_SingleProcessBashDescription verifies that the model-visible
// bash tool description explicitly discloses Stage 1's single-process restriction identically for
// all arms and is cryptographically bound into ToolSchemasSHA256.
func TestProtocolSync_EXP002R_REG_OBS_01_SingleProcessBashDescription(t *testing.T) {
	tools := StandardOpenAITools(StandardToolNames())
	var bashDef *OpenAIToolDefinition
	for i := range tools {
		if tools[i].Function.Name == "bash" {
			bashDef = &tools[i]
			break
		}
	}
	if bashDef == nil {
		t.Fatal("missing bash tool definition")
	}
	desc := bashDef.Function.Description
	for _, want := range []string{
		"single-process",
		"EXP002R-LIMIT-SINGLEPROC",
		"threads are allowed",
		"pipes",
		"background jobs",
		"child subprocesses",
		"compound chains",
		"cd /workspace &&",
	} {
		if !strings.Contains(desc, want) {
			t.Fatalf("bash tool description missing required disclosure %q: %q", want, desc)
		}
	}
	h1, err := computeToolSchemasSHA256(StandardToolNames())
	if err != nil || len(h1) != 64 {
		t.Fatalf("computeToolSchemasSHA256 failed: %q %v", h1, err)
	}
	h2, err := computeToolSchemasSHA256([]string{"bash"})
	if err != nil || h1 == h2 {
		t.Fatalf("computeToolSchemasSHA256 must vary when enabled tool schemas change: %s vs %s", h1, h2)
	}
}

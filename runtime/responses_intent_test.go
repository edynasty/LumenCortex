package runtime

import (
	"errors"
	"github.com/edynasty/LumenCortex/config"
	"testing"
)

func TestHostTokenCeilingRecognizesNativeResponses(t *testing.T) {
	limits := HostIntentLimits{MaxTokens: 3072}
	plan := modelPlan{candidates: []config.ResolvedModel{
		{Package: config.PackageOpenAIResponses, ToolCalling: true, Output: 4096, OutputSet: true},
		{Package: config.PackageAnthropicMessages, ToolCalling: true, Output: 2048, OutputSet: true},
	}}
	var opts AgentOptions
	if err := limits.constrainModel(&plan, &opts); err != nil || opts.MaxTokens != 2048 {
		t.Fatalf("native with a narrower fallback: %d %v", opts.MaxTokens, err)
	}
	plan.candidates = plan.candidates[:1]
	opts = AgentOptions{}
	if err := limits.constrainModel(&plan, &opts); err != nil || opts.MaxTokens != 3072 {
		t.Fatalf("host intent: %d %v", opts.MaxTokens, err)
	}
	plan.candidates[0].Package = "unregistered"
	if !errors.Is(limits.constrainModel(&plan, &opts), ErrHostIntentUnsupported) {
		t.Fatal("unknown protocol was trusted to enforce max tokens")
	}
}

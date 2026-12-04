package exp002r

import (
	"errors"
	"testing"
)

// The Stage 1 builder has no implicit defaults: an unset thinking mode or
// output bound must not silently become "vendor default" (thinking ON) or 2048.
func TestBuildOpenAIChatRequestRequiresExplicitDisabledThinkingAndBound(t *testing.T) {
	msgs := []ObservableMessage{{Role: "user", Content: "hi"}}
	for name, cfg := range map[string]ModelConfig{
		"thinking_unset":   {Model: FixedModelID, MaxOutputTokens: 2048},
		"thinking_enabled": {Model: FixedModelID, Thinking: "enabled", MaxOutputTokens: 2048},
		"max_tokens_unset": {Model: FixedModelID, Thinking: ThinkingDisabled},
		"model_unset":      {Thinking: ThinkingDisabled, MaxOutputTokens: 2048},
	} {
		if _, err := BuildOpenAIChatRequest(cfg, msgs, nil); !errors.Is(err, ErrUnsupportedModelConfig) {
			t.Errorf("%s: accepted: %v", name, err)
		}
	}
	req, err := BuildOpenAIChatRequest(Stage1ModelConfig(), msgs, nil)
	if err != nil || req.Thinking.Type != ThinkingDisabled || req.MaxTokens != 2048 || req.Stream {
		t.Fatalf("frozen Stage 1 config: %+v %v", req, err)
	}
}

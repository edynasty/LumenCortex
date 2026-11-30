package toolset

import (
	"fmt"
	"github.com/edynasty/LumenCortex/config"
)

func ChildEffortParameter() map[string]any {
	levels := config.EffortLevels()
	names := make([]string, len(levels))
	for i, v := range levels {
		names[i] = string(v)
	}
	return map[string]any{"type": "string", "enum": names, "description": "Suggested reasoning effort. The host lock, the parent request and configured ceilings still apply."}
}

func ChildEffortSuggestion(args map[string]any) (config.Effort, error) {
	raw, ok := args["effort"]
	if !ok {
		return "", nil
	}
	s, _ := raw.(string)
	e := config.Effort(s)
	if !e.IsLevel() {
		return "", fmt.Errorf("effort suggestion must be a concrete reasoning level")
	}
	return e, nil
}

package provider

import (
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/provider/anthropic"
	"github.com/edynasty/LumenCortex/provider/openai"
	"slices"
)

// EffortEncoding checks the catalog and the selected adapter without reading credentials or building a client.
func EffortEncoding(m config.ResolvedModel, e config.Effort) string {
	if !slices.Contains(m.Efforts, e) {
		return ""
	}
	switch m.Package {
	case "", config.PackageOpenAICompatible:
		return openai.EffortEncoding(m.ReasoningFormat, string(e))
	case config.PackageOpenAIResponses:
		return openai.EffortEncoding(config.ReasoningObject, string(e))
	case config.PackageAnthropicMessages:
		return anthropic.EffortEncoding(m.ReasoningFormat, string(e))
	default:
		return ""
	}
}

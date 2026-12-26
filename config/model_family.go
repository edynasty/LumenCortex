package config

import "strings"

// These are reference capabilities, not overrides: gateways may expose a smaller
// window or a different feature set. Match the upstream ID, not its local alias.
type modelFamily struct {
	prefix          string
	context, output int
	image           bool
	efforts         []Effort
}

var (
	standardEfforts = []Effort{EffortLow, EffortMedium, EffortHigh}
	deepSeekEfforts = []Effort{EffortNone, EffortLow, EffortHigh, EffortMax}
	geminiEfforts   = []Effort{EffortLow, EffortMedium, EffortHigh, EffortXHigh}

	// More specific variants precede the base family. Only advertise vision
	// where it is supported; in particular a text-only Qwen is not a VL model.
	modelFamilies = [...]modelFamily{
		{"gpt-6", 1_000_000, 128_000, true, adaptiveEfforts},
		{"gpt-5", 400_000, 128_000, true, []Effort{EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh}},
		{"claude-opus-5", 1_000_000, 128_000, true, adaptiveEfforts},
		{"claude-sonnet-5", 1_000_000, 64_000, true, adaptiveEfforts},
		{"claude-haiku-5", 200_000, 64_000, true, adaptiveEfforts},
		{"gemini-4", 1_048_576, 65_536, true, geminiEfforts},
		{"gemini-helium", 1_048_576, 65_536, true, geminiEfforts},
		{"deepseek-v4.1", 1_000_000, 128_000, true, deepSeekEfforts},
		{"deepseek-v4", 1_000_000, 128_000, false, deepSeekEfforts},
		{"deepseek-r1", 128_000, 64_000, false, deepSeekEfforts},
		{"glm-5", 202_752, 65_536, false, standardEfforts},
		{"kimi-k3", 262_144, 65_536, true, standardEfforts},
		{"qwen-3-vl", 262_144, 32_768, true, standardEfforts},
		{"qwen3-vl", 262_144, 32_768, true, standardEfforts},
		{"qwen-3", 262_144, 32_768, false, standardEfforts},
		{"qwen3", 262_144, 32_768, false, standardEfforts},
	}
)

func lookupModelFamily(id string) *modelFamily {
	// A gateway can stack routes (e.g. combo/openai/...). Keep the wire ID intact.
	name := strings.ToLower(id[strings.LastIndexByte(id, '/')+1:])
	for i := range modelFamilies {
		family := &modelFamilies[i]
		suffix, ok := strings.CutPrefix(name, family.prefix)
		if ok && (suffix == "" || strings.IndexByte("-.:@_", suffix[0]) >= 0) {
			return family
		}
	}
	return nil
}

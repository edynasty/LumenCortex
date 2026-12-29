package config

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestModelFamilyRoutedCatalog(t *testing.T) {
	for _, tc := range []struct {
		id, pkg, format string
		image           bool
		effort          Effort
	}{
		{"combo/openai/GPT-6.3-astra", PackageOpenAIResponses, ReasoningObject, true, EffortXHigh},
		{"openai/gpt-5-codex", PackageOpenAICompatible, ReasoningEffortField, true, EffortHigh},
		{"anthropic/claude-opus-5-6", PackageAnthropicMessages, ReasoningAdaptive, true, EffortMax},
		{"claude-sonnet-5", PackageAnthropicMessages, ReasoningAdaptive, true, EffortXHigh},
		{"combo/claude-haiku-5-5", PackageAnthropicMessages, ReasoningAdaptive, true, EffortLow},
		{"google/gemini-4-neon", PackageOpenAICompatible, ReasoningEffortField, true, EffortHigh},
		{"gemini-helium", PackageOpenAIResponses, ReasoningObject, true, EffortMedium},
		{"deepseek/deepseek-v4-pro", PackageOpenAICompatible, ReasoningDeepSeek, false, EffortHigh},
		{"combo/deepseek-v4.1-flash", PackageOpenAICompatible, ReasoningDeepSeek, true, EffortLow},
		{"deepseek-ai/DeepSeek-R1-0528", PackageOpenAICompatible, ReasoningDeepSeek, false, EffortHigh},
		{"z-ai/glm-5.2", PackageOpenAICompatible, ReasoningEffortField, false, EffortLow},
		{"moonshotai/kimi-k3", PackageOpenAICompatible, ReasoningEffortField, true, EffortMedium},
		{"qwen/qwen-3-coder", PackageOpenAICompatible, ReasoningEffortField, false, EffortHigh},
		{"Qwen/Qwen3-VL-32B", PackageOpenAICompatible, ReasoningEffortField, true, EffortHigh},
	} {
		t.Run(tc.id, func(t *testing.T) {
			c := &Config{providers: map[string]Provider{"p": {
				Package: tc.pkg, Models: map[string]Model{"local": {ModelID: tc.id}},
			}}}
			m, err := c.Resolve("p/local")
			if err != nil {
				t.Fatal(err)
			}
			if m.ModelID != tc.id || m.Context < 128000 || m.Output <= DefaultOutput || m.Output >= m.Context ||
				!m.ContextSet || m.OutputSet || len(m.Warnings) != 0 || m.ReasoningFormat != tc.format ||
				!slices.Contains(m.Efforts, tc.effort) || slices.Contains(m.InputModalities, "image") != tc.image {
				t.Fatalf("unexpected family defaults: %+v", m)
			}
			catalog := c.Catalog()
			if len(catalog) != 1 || catalog[0].ModelID != tc.id || catalog[0].Context != m.Context ||
				catalog[0].Output != m.Output || catalog[0].ReasoningFormat != m.ReasoningFormat ||
				!slices.Equal(catalog[0].InputModalities, m.InputModalities) || !slices.Equal(catalog[0].Efforts, m.Efforts) {
				t.Fatalf("catalog disagrees with resolution: %+v vs %+v", catalog, m)
			}
		})
	}
}

func TestGatewayReservationScalesOnlyInferredShrunkenWindows(t *testing.T) {
	_, dir := env(t)
	writeFile(t, filepath.Join(dir, "lumencortex.yaml"), `providers:
  p:
    package: openai-compatible
    models:
      reduced: {modelID: combo/gpt-6, limit: {context: 320000}}
      explicit: {modelID: combo/gpt-6, limit: {context: 320000, output: 96000}}
      native: {modelID: glm-5.3, limit: {context: 202752}}
      enlarged: {modelID: kimi-k3, limit: {context: 320000}}
      smaller: {modelID: gemini-4, limit: {context: 800000}}
`)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[ModelRef]int{"p/reduced": 40000, "p/explicit": 96000, "p/native": 65536, "p/enlarged": 65536, "p/smaller": 65536} {
		m, err := c.Resolve(ref)
		if err != nil || m.Output != want || m.OutputSet != (ref == "p/explicit") {
			t.Errorf("%s: output=%d explicit=%t err=%v", ref, m.Output, m.OutputSet, err)
		}
	}
}

func TestModelFamilyExplicitLimitsAndCapabilities(t *testing.T) {
	_, dir := env(t)
	writeFile(t, filepath.Join(dir, "lumencortex.yaml"), `providers:
  p:
    package: openai-compatible
    models:
      gpt-6:
        limit: {context: 8192}
        reasoning: {efforts: [low]}
        modalities: {input: [text]}
      optout:
        modelID: openai/gpt-6
        reasoning: {efforts: []}
      explicit:
        modelID: combo/deepseek-v4.1-flash
        limit: {context: 5000, output: 3750}
        reasoning: {format: none, echo: none}
        modalities: {input: [text]}
      gpt-5:
        modelID: private/not-gpt-5
      custom:
        limit: {context: 2048}
`)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(ref ModelRef) ResolvedModel {
		t.Helper()
		m, err := c.Resolve(ref)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := resolve("p/gpt-6"); m.Context != 8192 || m.Output <= 0 || m.Output >= m.Context ||
		!slices.Equal(m.Efforts, []Effort{EffortLow}) || !slices.Equal(m.InputModalities, []string{"text"}) {
		t.Fatalf("overrides or smaller gateway window ignored: %+v", m)
	}
	if m := resolve("p/explicit"); m.Output != 3750 || !m.OutputSet || m.ReasoningFormat != ReasoningNone ||
		m.ReasoningEcho != ReasoningEchoNone || len(m.Efforts) != 0 || slices.Contains(m.InputModalities, "image") {
		t.Fatalf("disabled reasoning or explicit output was overridden: %+v", m)
	}
	if m := resolve("p/gpt-5"); m.Context != 128000 || m.Output != 16384 || m.ContextSet || m.OutputSet ||
		len(m.Warnings) != 2 || len(m.Efforts) != 0 || slices.Contains(m.InputModalities, "image") {
		t.Fatalf("local alias must not activate family settings: %+v", m)
	}
	if m := resolve("p/custom"); m.Output <= 0 || m.Output >= m.Context || m.OutputSet {
		t.Fatalf("unknown model reserved its entire input window: %+v", m)
	}
	if m := resolve("p/optout"); len(m.Efforts) != 0 {
		t.Fatalf("explicit empty efforts were replaced: %+v", m)
	}
	doc := c.Global()
	if _, err := Save(doc.Path, doc.File, doc.Digest); err != nil {
		t.Fatal(err)
	}
	c, err = Load("")
	if err != nil {
		t.Fatal(err)
	}
	if m := resolve("p/optout"); len(m.Efforts) != 0 || c.Global().File.Providers["p"].Models["optout"].Limit != nil {
		t.Fatalf("save lost opt-out or materialized family defaults: %+v", m)
	}
}

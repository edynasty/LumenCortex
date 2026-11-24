package config

import (
	"errors"
	"testing"
)

func TestCachePolicyOptInRequiresAnthropicPackage(t *testing.T) {
	cfg := &Config{providers: map[string]Provider{
		"ant": {
			Package: PackageAnthropicMessages,
			Models:  map[string]Model{"m": {PromptCache: "1h"}},
		},
		"open": {
			Package: PackageOpenAICompatible,
			Models:  map[string]Model{"m": {PromptCache: "5m"}},
		},
	}}
	resolved, err := cfg.Resolve("ant/m")
	if err != nil || resolved.PromptCache != "1h" {
		t.Fatalf("Anthropic cache policy=%+v err=%v", resolved, err)
	}
	if _, err := cfg.Resolve("open/m"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("non-Anthropic cache policy error=%v", err)
	}
	cfg.providers["open"] = Provider{
		Package: PackageOpenAICompatible,
		Models:  map[string]Model{"m": {PromptCache: "off"}},
	}
	resolved, err = cfg.Resolve("open/m")
	if err != nil || resolved.PromptCache != "off" {
		t.Fatalf("explicit off policy=%+v err=%v", resolved, err)
	}
}

func TestCachePolicyWorkspaceOffClearsInheritedValue(t *testing.T) {
	inherited := mergeModel(Model{PromptCache: "1h"}, Model{})
	disabled := mergeModel(inherited, Model{PromptCache: "off"})
	if inherited.PromptCache != "1h" || disabled.PromptCache != "off" {
		t.Fatalf("inherited/disabled prompt cache=%q/%q", inherited.PromptCache, disabled.PromptCache)
	}
}

package config

import (
	"errors"
	"strings"
	"testing"
)

func TestCachePolicyOneHourRequiresAnthropicPackage(t *testing.T) {
	cfg := &Config{providers: map[string]Provider{
		"ant": {
			Package: PackageAnthropicMessages,
			Models:  map[string]Model{"m": {PromptCache: "1h"}},
		},
		"open": {
			Package: PackageOpenAICompatible,
			Models:  map[string]Model{"m": {PromptCache: "1h"}},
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

func TestCachePolicyDefaultsInheritanceAndRoundTrip(t *testing.T) {
	const global = `{"providers":{
		"ant":{"package":"anthropic-messages","models":{"auto":{},"long":{"promptCache":"1h"},"no":{"promptCache":"off"}}},
		"chat":{"package":"@ai-sdk/openai-compatible","models":{"auto":{"promptCache":""},"short":{"promptCache":"5m"}}},
		"resp":{"package":"openai-responses","settings":{"promptCache":""},"models":{"auto":{}}},
		"cached":{"package":"openai-responses","settings":{"promptCache":"24h","headers":{}},"models":{"auto":{},"short":{"promptCache":"5m"},"no":{"promptCache":"off"}}},
		"disabled":{"settings":{"promptCache":"off"},"models":{"auto":{},"long":{"promptCache":"24h"}}}
	}}`
	c, err := loadedDoc(t, nil, global, "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[ModelRef]string{
		"ant/auto": "5m", "ant/long": "1h", "ant/no": "off",
		"chat/auto": "", "chat/short": "5m", "resp/auto": "",
		"cached/auto": "24h", "cached/short": "5m", "cached/no": "off",
		"disabled/auto": "off", "disabled/long": "24h",
	}
	if catalog := c.Effective().Catalog; len(catalog) != len(want) {
		t.Fatalf("merged catalog has %d models, want %d", len(catalog), len(want))
	}
	for ref, policy := range want {
		m, err := c.Resolve(ref)
		if err != nil || m.PromptCache != policy {
			t.Errorf("%s promptCache=%q, want %q: %v", ref, m.PromptCache, policy, err)
		}
	}
	// Load must not materialize defaults into the editable document. Saving unrelated edits
	// must keep both levels and an explicit empty headers set.
	doc := c.Global()
	p := doc.File.Providers["cached"]
	p.Name = "renamed"
	doc.File.Providers["cached"] = p
	if _, err := Save(doc.Path, doc.File, doc.Digest); err != nil {
		t.Fatal(err)
	}
	fresh, err := ReadDocument(doc.Path)
	if err != nil {
		t.Fatal(err)
	}
	p = fresh.File.Providers["cached"]
	if p.Settings == nil || p.Settings.PromptCache != "24h" || p.Settings.Headers == nil || p.Models["no"].PromptCache != "off" || p.Models["auto"].PromptCache != "" {
		t.Fatal("save lost provider/model policy or materialized an inherited value")
	}
	if a := fresh.File.Providers["ant"]; a.Settings != nil || a.Models["auto"].PromptCache != "" {
		t.Fatal("save materialized the default Anthropic policy")
	}
}

func TestCachePolicyWorkspaceOverridesRespectTrustAndSpecificity(t *testing.T) {
	const global = `{"providers":{"p":{"package":"anthropic-messages","settings":{"baseURL":"https://example.test","promptCache":"5m"},"models":{"auto":{},"pinned":{"promptCache":"1h"},"no":{"promptCache":"1h"}}}}}`
	const overrides = `{"providers":{"p":{"settings":{"promptCache":"off"},"models":{"no":{"promptCache":"off"},"extra":{"promptCache":"1h"}}}}}`
	trusted, err := loadedDoc(t, trustSelf, global, overrides)
	if err != nil {
		t.Fatal(err)
	}
	for ref, policy := range map[ModelRef]string{"p/auto": "off", "p/pinned": "1h", "p/no": "off", "p/extra": "1h"} {
		m, err := trusted.Resolve(ref)
		if err != nil || m.PromptCache != policy || m.BaseURL != "https://example.test" {
			t.Errorf("trusted %s promptCache=%q, want %q with inherited baseURL: %v", ref, m.PromptCache, policy, err)
		}
	}
	untrusted, err := loadedDoc(t, nil, global, overrides)
	if err != nil {
		t.Fatal(err)
	}
	for ref, policy := range map[ModelRef]string{"p/auto": "5m", "p/no": "1h"} {
		m, err := untrusted.Resolve(ref)
		if err != nil || m.PromptCache != policy {
			t.Errorf("untrusted %s promptCache=%q, want %q: %v", ref, m.PromptCache, policy, err)
		}
	}
	if _, err := untrusted.Resolve("p/extra"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("untrusted workspace model: %v", err)
	}
}

func TestCachePolicyRejectsIncompatibleDeclarations(t *testing.T) {
	for _, tc := range []struct{ pkg, bad string }{
		{PackageAnthropicMessages, "24h"}, {PackageOpenAICompatible, "1h"}, {PackageOpenAIResponses, "1h"},
	} {
		for _, path := range []string{"settings", "models.m"} {
			p := Provider{Package: tc.pkg, Settings: &ProviderSettings{PromptCache: "off"}, Models: map[string]Model{"m": {PromptCache: "off"}}}
			if path == "settings" {
				p.Settings.PromptCache = tc.bad // invalid even when all models override it
			} else {
				p.Models["m"] = Model{PromptCache: tc.bad}
			}
			providers := map[string]Provider{"p": p}
			_, resolveErr := (&Config{providers: providers}).Resolve("p/m")
			for _, err := range []error{resolveErr, Validate(File{Providers: providers})} {
				if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "providers.p."+path+".promptCache") || !strings.Contains(err.Error(), tc.pkg) || !strings.Contains(err.Error(), tc.bad) {
					t.Errorf("%s %s=%q: %v", tc.pkg, path, tc.bad, err)
				}
			}
		}
	}
	for _, doc := range []string{
		`{"providers":{"p":{"settings":{"promptCache":"2h"}}}}`,
		`{"providers":{"p":{"models":{"m":{"promptCache":"2h"}}}}}`,
	} {
		if _, err := Parse([]byte(doc)); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "promptCache") {
			t.Errorf("unknown cache policy: %v", err)
		}
	}
}

func TestCachePolicyValidatesMergedPackage(t *testing.T) {
	const global = `{"providers":{"p":{"package":"anthropic-messages","settings":{"promptCache":"1h"},"models":{"m":{}}}}}`
	for doc, path := range map[string]string{
		`{"providers":{"p":{"package":"openai-responses"}}}`:         "providers.p.settings.promptCache",
		`{"providers":{"p":{"models":{"m":{"promptCache":"24h"}}}}}`: "providers.p.models.m.promptCache",
		`{"providers":{"q":{"settings":{"promptCache":"1h"}}}}`:      "providers.q.settings.promptCache",
	} {
		if _, err := loadedDoc(t, trustSelf, global, doc); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), path) {
			t.Errorf("trusted override: want error at %s, got %v", path, err)
		}
		if _, err := loadedDoc(t, nil, global, doc); err != nil {
			t.Errorf("untrusted override must not change the effective protocol: %v", err)
		}
	}
}

func TestCachePolicyWorkspaceOffClearsInheritedValue(t *testing.T) {
	inherited := mergeModel(Model{PromptCache: "1h"}, Model{})
	disabled := mergeModel(inherited, Model{PromptCache: "off"})
	if inherited.PromptCache != "1h" || disabled.PromptCache != "off" {
		t.Fatalf("inherited/disabled prompt cache=%q/%q", inherited.PromptCache, disabled.PromptCache)
	}
}

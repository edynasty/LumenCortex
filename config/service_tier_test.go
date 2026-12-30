package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestServiceTiersByProtocol(t *testing.T) {
	for _, pkg := range []string{"", "@ai-sdk/openai-compatible", PackageOpenAICompatible, PackageOpenAIResponses, PackageAnthropicMessages} {
		want := []string{"auto", "default", "flex", "scale", "priority", "ultrafast", "none"}
		if pkg == PackageAnthropicMessages {
			want = []string{"none", "priority"}
		}
		got := ServiceTiers(pkg)
		if !slices.Equal(got, want) {
			t.Fatalf("selectable tiers for %q: %v, want %v", pkg, got, want)
		}
		got[0] = "mutated"
		for _, tier := range append(want, "") {
			if err := ValidateServiceTier(pkg, tier); err != nil {
				t.Errorf("%q should accept %q: %v", pkg, tier, err)
			}
		}
		if err := ValidateServiceTier(pkg, "fast"); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%q accepted unknown tier: %v", pkg, err)
		}
	}
	if ServiceTiers("grpc") != nil || !errors.Is(ValidateServiceTier("grpc", "priority"), ErrInvalidConfig) {
		t.Fatal("unknown protocol accepted service tiers")
	}
}

func TestServiceTierTrustInheritanceAndCatalog(t *testing.T) {
	const global = `{"providers":{"p":{"package":"openai-responses","settings":{"serviceTier":"priority"},"models":{"inherited":{},"plain":{"serviceTier":"none"},"pinned":{"serviceTier":"flex"}}}}}`
	const workspace = `{"providers":{"p":{"settings":{"serviceTier":"ultrafast"},"models":{"pinned":{"serviceTier":"none"}}}}}`
	for _, trusted := range []bool{false, true} {
		var trust func(string) []string
		want := map[ModelRef]string{"p/inherited": "priority", "p/plain": "none", "p/pinned": "flex"}
		if trusted {
			trust = trustSelf
			want["p/inherited"], want["p/pinned"] = "ultrafast", "none"
		}
		c, err := loadedDoc(t, trust, global, workspace)
		if err != nil {
			t.Fatal(err)
		}
		p, err := c.Provider("p")
		if err != nil || p.ServiceTier != want["p/inherited"] {
			t.Fatalf("trusted=%t provider tier=%q, err=%v", trusted, p.ServiceTier, err)
		}
		for _, info := range c.Effective().Catalog {
			m, err := c.Resolve(info.Ref)
			if err != nil || info.ServiceTier != want[info.Ref] || m.ServiceTier != want[info.Ref] {
				t.Errorf("trusted=%t %s catalog=%q resolved=%q want=%q err=%v", trusted, info.Ref, info.ServiceTier, m.ServiceTier, want[info.Ref], err)
			}
			delete(want, info.Ref)
		}
		if len(want) != 0 {
			t.Errorf("missing catalog entries: %v", want)
		}
	}
}

func TestFastAvailabilityRespectsToolSupportAndHardCostLimits(t *testing.T) {
	const providers = `"providers":{
		"o":{"models":{"chat":{},"text":{"toolCalling":false},"capped":{"profile":{"budget":{"costLimitUsd":1}}}}},
		"r":{"package":"openai-responses","models":{"response":{}}},
		"a":{"package":"anthropic-messages","models":{"message":{"serviceTier":"none"}}}}`
	for _, execution := range []string{``, `"execution":{"budget":{"costLimitUsd":1}},`} {
		cfg, err := loadedDoc(t, nil, `{`+execution+providers+`}`, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		models := cfg.Effective().Catalog
		if len(models) != 5 {
			t.Fatalf("catalog: %+v", models)
		}
		for _, m := range models {
			want := execution == "" && m.Ref != "o/capped" && m.Ref != "o/text"
			if m.SupportsFast != want {
				t.Errorf("%s: supportsFast=%v with %s", m.Ref, m.SupportsFast, execution)
			}
		}
	}
}

func TestServiceTierRejectsUnsupportedDeclarationsAndMergedProtocol(t *testing.T) {
	for _, slot := range []string{"settings", "models.m"} {
		p := Provider{Package: PackageAnthropicMessages, Settings: &ProviderSettings{ServiceTier: "priority"}, Models: map[string]Model{"m": {ServiceTier: "none"}}}
		if slot == "settings" {
			p.Settings.ServiceTier = "flex" // still invalid when no model inherits it
		} else {
			p.Models["m"] = Model{ServiceTier: "flex"}
		}
		providers := map[string]Provider{"p": p}
		_, resolveErr := (&Config{providers: providers}).Resolve("p/m")
		for _, err := range []error{resolveErr, Validate(File{Providers: providers})} {
			if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "providers.p."+slot+".serviceTier") || !strings.Contains(err.Error(), "flex") {
				t.Errorf("invalid %s tier: %v", slot, err)
			}
		}
	}
	const global = `{"providers":{"p":{"package":"openai-compatible","models":{"m":{"serviceTier":"scale"}}}}}`
	const override = `{"providers":{"p":{"package":"anthropic-messages"}}}`
	if _, err := loadedDoc(t, trustSelf, global, override); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "providers.p.models.m.serviceTier") {
		t.Fatalf("protocol change did not revalidate inherited model tier: %v", err)
	}
}

package config

import (
	"fmt"
	"slices"
	"strings"
)

var (
	openAIServiceTiers    = []string{"auto", "default", "flex", "scale", "priority", "ultrafast", "none"}
	anthropicServiceTiers = []string{"none", "priority"}
)

func serviceTiers(pkg string) []string {
	switch pkg {
	case PackageOpenAICompatible, PackageOpenAIResponses:
		return openAIServiceTiers
	case PackageAnthropicMessages:
		return anthropicServiceTiers
	default:
		return nil
	}
}

// ServiceTiers returns the protocol's selectable service levels, excluding the
// empty inheritance marker. An unknown package has no selectable levels.
func ServiceTiers(pkg string) []string {
	normalized, err := NormalizePackage(pkg)
	if err != nil {
		return nil
	}
	return slices.Clone(serviceTiers(normalized))
}

// ValidateServiceTier accepts an inherited tier or a tier supported by pkg.
// "none" is an explicit override, not inheritance.
func ValidateServiceTier(pkg, tier string) error {
	normalized, err := NormalizePackage(pkg)
	if err != nil {
		return err
	}
	accepted := serviceTiers(normalized)
	if tier == "" || slices.Contains(accepted, tier) {
		return nil
	}
	return fmt.Errorf("%w: serviceTier %q is not accepted by package %s (accepted: %s)",
		ErrInvalidConfig, tier, normalized, strings.Join(accepted, ", "))
}

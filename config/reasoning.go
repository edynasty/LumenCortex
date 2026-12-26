package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ValidEffortEncoding accepts only comparable semantic keys, never adapter-supplied prose.
func ValidEffortEncoding(level Effort, key string) bool {
	if !level.IsLevel() {
		return false
	}
	if level == EffortNone {
		return key == "off"
	}
	if key == "named:"+string(level) {
		return true
	}
	raw, ok := strings.CutPrefix(key, "budget:")
	if !ok {
		return false
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	return err == nil && n > 0 && raw == strconv.FormatInt(n, 10)
}

// reasoningFormats lists the reasoning.format values each normalized provider package accepts, the
// package default first (""). A format names the wire encoding of effort, so it is a property of
// the package: a value an adapter does not implement would otherwise be silently ignored, which is
// how a model that requires adaptive thinking got a budget request and answered HTTP 400.
var reasoningFormats = map[string][]string{
	PackageOpenAICompatible: {
		"", ReasoningNone, ReasoningObject, ReasoningEffortField, ReasoningDeepSeek,
	},
	PackageOpenAIResponses:   {"", ReasoningObject, ReasoningEffortField},
	PackageAnthropicMessages: {"", ReasoningAdaptive},
}

// ReasoningFormats returns the reasoning.format values the provider package accepts, the package
// default first ("" meaning: do not set format). pkg is a package id as configured: "" and the
// legacy ids mean openai-compatible. The caller owns the copy; a package this build does not know
// has no accepted values.
func ReasoningFormats(pkg string) []string {
	normalized, err := NormalizePackage(pkg)
	if err != nil {
		return nil
	}
	return slices.Clone(reasoningFormats[normalized])
}

// defaultReasoningFormat is the resolved reasoning.format of a model that declares none: the
// package default. Responses encodes requested efforts as an object; selecting the encoding
// does not by itself request an effort. Anthropic's empty format selects budget encoding.
func defaultReasoningFormat(pkg string) string {
	switch pkg {
	case PackageAnthropicMessages:
		return ""
	case PackageOpenAIResponses:
		return ReasoningObject
	default:
		return ReasoningNone
	}
}

// adaptiveEfforts are the levels adaptive thinking's output_config.effort accepts: it has no "off"
// (none) and no minimal.
var adaptiveEfforts = []Effort{EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}

// ReasoningEfforts returns the effort levels a model of the provider package may list under the
// given reasoning.format, lowest first: adaptive thinking accepts low … max, every other format
// permits the full ladder in the catalog. Declaration does not guarantee that a particular
// adapter encodes a level. Unknown packages and formats return nil. The caller owns the copy.
func ReasoningEfforts(pkg, format string) []Effort {
	normalized, err := NormalizePackage(pkg)
	if err != nil {
		return nil
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if !slices.Contains(reasoningFormats[normalized], format) {
		return nil
	}
	if format == ReasoningAdaptive {
		return slices.Clone(adaptiveEfforts)
	}
	return EffortLevels()
}

// ValidateProviderReasoning checks every model's reasoning.format against its provider's package
// and its reasoning.efforts against what that format accepts (ReasoningEfforts). Load runs it on
// the merged catalog; a host that edits providers runs it before saving, so it never writes a
// file Load would refuse.
//
// On load it runs after a trusted workspace's providers are applied: the package a model's
// format is checked against may come from the global file while the model entry, the format or
// the package itself comes from the workspace file.
func ValidateProviderReasoning(providers map[string]Provider) error {
	for _, pid := range sortedKeys(providers) {
		p := providers[pid]
		pkg, err := NormalizePackage(p.Package)
		if err != nil {
			// An unknown package is reported when a model of the provider is resolved; its models'
			// formats cannot be checked against a package this build does not know.
			continue
		}
		for _, key := range sortedKeys(p.Models) {
			r := p.Models[key].Reasoning
			if r == nil {
				continue
			}
			format := strings.ToLower(strings.TrimSpace(r.Format))
			if !slices.Contains(ReasoningFormats(pkg), format) {
				return fmt.Errorf("%w: providers.%s.models.%s.reasoning.format: %q is not accepted by package %s (accepted: %s)",
					ErrInvalidConfig, pid, key, r.Format, pkg, reasoningFormatList(pkg))
			}
			accepted := ReasoningEfforts(pkg, format)
			for i, e := range r.Efforts {
				if slices.Contains(accepted, e) {
					continue
				}
				if format == ReasoningAdaptive && e == EffortNone {
					return fmt.Errorf("%w: providers.%s.models.%s.reasoning.efforts[%d]: %q is not accepted with reasoning.format %q, "+
						"because adaptive thinking cannot be turned off; remove the level (a model with no efforts list sends no thinking "+
						"parameter when the run asks for none)",
						ErrInvalidConfig, pid, key, i, EffortNone, ReasoningAdaptive)
				}
				return fmt.Errorf("%w: providers.%s.models.%s.reasoning.efforts[%d]: %q is not accepted with reasoning.format %q (accepted: %s)",
					ErrInvalidConfig, pid, key, i, e, r.Format, effortList(accepted))
			}
		}
	}
	return nil
}

func effortList(levels []Effort) string {
	parts := make([]string, len(levels))
	for i, e := range levels {
		parts[i] = string(e)
	}
	return strings.Join(parts, ", ")
}

// reasoningFormatList renders a package's accepted formats for an error or a doc: the default is
// named, the rest are quoted.
func reasoningFormatList(pkg string) string {
	formats := ReasoningFormats(pkg)
	parts := make([]string, len(formats))
	for i, f := range formats {
		if f == "" {
			parts[i] = `"" (the package default)`
			continue
		}
		parts[i] = strconv.Quote(f)
	}
	return strings.Join(parts, ", ")
}

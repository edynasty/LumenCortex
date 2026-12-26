// Package wireerror recognizes explicit HTTP 400 rejections of optional request fields.
package wireerror

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

const FastModeBeta = "fast-mode-2026-02-01"

// Sent describes what was actually on the wire, not the configured defaults.
type Sent struct {
	CacheKey, CacheRetention bool
	ServiceTier              string
	FastMode                 bool
}

func (s Sent) reason(param string) protocol.Reason {
	switch strings.ToLower(param) {
	case "prompt_cache_key":
		if s.CacheKey {
			return protocol.ReasonCacheUnsupported
		}
	case "prompt_cache_retention":
		if s.CacheRetention {
			return protocol.ReasonRetentionUnsupported
		}
	case "service_tier":
		if s.ServiceTier != "" {
			return protocol.ReasonServiceTierUnsupported
		}
	case "speed", FastModeBeta:
		if s.FastMode {
			return protocol.ReasonServiceTierUnsupported
		}
	}
	return ""
}

// A value-only rejection must identify the option sent on this attempt.
func (s Sent) rejectedValue(field, value string) protocol.Reason {
	switch strings.ToLower(field) {
	case "service_tier":
		if !strings.EqualFold(value, s.ServiceTier) {
			return ""
		}
	case "prompt_cache_retention":
		if !strings.EqualFold(value, "24h") {
			return ""
		}
	case "speed":
		if !strings.EqualFold(value, "fast") {
			return ""
		}
	}
	return s.reason(field)
}

// Anchor the diagnostic to avoid matching snippets of a rejected prompt, a
// nested tool field, or a similarly named parameter such as service_tier_id.
const (
	quote          = `["'\x60]?`
	field          = quote + `(prompt_cache_key|prompt_cache_retention|service_tier|speed|` + FastModeBeta + `)` + quote
	prefix         = `(?i)^(?:(?:error|invalid request|invalid_request_error|bad request): +)?`
	bad            = `(?:unknown|unrecognized|unrecognised|unsupported|unexpected|invalid|extra|not supported)`
	kind           = `(?:parameter|argument|field|property|key|inputs?|beta(?: header| flag| feature)?|header|value(?: for(?: parameter)?)?)`
	extra          = `extra (?:inputs|fields) (?:are )?not permitted`
	reason         = `(?:` + extra + `|` + bad + ` (?:request )?` + kind + `|(?:is |are )?(?:not supported|unsupported|not allowed|not permitted|not recognized|not implemented|not a valid (?:beta|parameter|field)|not available|not enabled|invalid)|cannot be used|does not support|is only supported|input should be)`
	betaHeaderName = quote + `anthropic-beta` + quote + `(?: header)?`
	betaToken      = quote + FastModeBeta + quote + `(?:$|[.,; ])`
)

var (
	// Match a named rejected value before the less specific field-only forms.
	unsupportedValue = regexp.MustCompile(prefix + `(?:(?:invalid|unsupported) value[: ]+)?` + field + ` does not support ` + quote + `(\w+)` + quote + `(?:$|[.,; ])`)
	reasonFirst      = regexp.MustCompile(prefix + `(?:` + bad + `(?: request)?(?: ` + kind + `)?(?: supplied)?|` +
		`(?:this )?model does not support(?: the)?(?: parameter)?|` + extra + `)[: =]+` + field + `(?:$|[.](?:$| )|[: ,;])`)
	// Prefer the rejection itself ("is not supported") to parsing "is" as an option value.
	fieldFirst = regexp.MustCompile(prefix + `(?:the )?(?:` + kind + ` )?` + field + `[: =]+(?:(?:parameter|field|argument|` + quote + `(\w+)` + quote + `) )??` + reason + `\b`)
	valueOnly  = regexp.MustCompile(prefix + `(?:invalid|unsupported|unexpected) value[: =]+` + quote + `(\w+)` + quote + `(?:$|[.,;](?:$| ))`)
	// A structured param may be the only place the field is named. Never
	// accept a rejection of another field buried in an unrelated message.
	reasonOnly      = regexp.MustCompile(prefix + `(?:` + quote + `(\w+)` + quote + ` )??(?:` + reason + `|` + bad + `)(?: (?:for|by|with|on) this (?:model|endpoint|provider|api))?\.?$`)
	betaValue       = regexp.MustCompile(prefix + bad + ` (?:value(?:s|\(s\))? for (?:the )?)?` + betaHeaderName + `(?: value)?:? +` + betaToken)
	betaFirst       = regexp.MustCompile(prefix + `(?:` + betaHeaderName + `: +)?` + bad + ` (?:value(?:s|\(s\))?|beta(?: flag| header| feature)?):? +` + betaToken)
	betaHeaderFirst = regexp.MustCompile(prefix + betaHeaderName + `: +` + quote + FastModeBeta + quote + `[: ]+` + reason + `\b`)
	fastMode        = regexp.MustCompile(prefix + `fast mode (?:is )?(?:not (?:supported|enabled|available|allowed)|unsupported|disabled|only supported)\b`)
)

// Rejected accepts native error envelopes, common gateway validation errors,
// and plain text diagnostics. The caller checks HTTP status before calling.
func (s Sent) Rejected(raw []byte) protocol.Reason {
	if s == (Sent{}) {
		return ""
	}
	type problem struct {
		Param, Type, Message string
		Code                 json.RawMessage // some gateways use a numeric status instead
	}
	var envelope struct {
		problem
		Error, Detail json.RawMessage
	}
	var p problem
	if json.Unmarshal(raw, &envelope) != nil {
		p.Message = string(raw)
	} else {
		p = envelope.problem
		if len(envelope.Error) > 0 && json.Unmarshal(envelope.Error, &p) != nil {
			_ = json.Unmarshal(envelope.Error, &p.Message)
		}
		if len(envelope.Detail) != 0 {
			var details []struct {
				Loc  []any
				Type string
			}
			if json.Unmarshal(envelope.Detail, &details) == nil {
				for _, d := range details {
					if len(d.Loc) != 2 || d.Loc[0] != "body" {
						continue
					}
					name, ok := d.Loc[1].(string)
					if !ok || p.Param != "" && !strings.EqualFold(p.Param, name) {
						continue
					}
					switch d.Type {
					case "extra_forbidden", "value_error.extra", "literal_error", "type_error.enum", "value_error.const":
						if r := s.reason(name); r != "" {
							return r
						}
					}
				}
			} else if p.Message == "" {
				_ = json.Unmarshal(envelope.Detail, &p.Message)
			}
		}
	}
	// A beta header can carry unrelated opt-ins. A generic rejection of the
	// header is not proof that the fast-mode beta was refused.
	betaHeader := strings.EqualFold(p.Param, "anthropic-beta")
	msg := strings.TrimSpace(p.Message)
	if s.FastMode {
		if (p.Param == "" || betaHeader || strings.EqualFold(p.Param, FastModeBeta)) &&
			(betaValue.MatchString(msg) || betaFirst.MatchString(msg) || betaHeaderFirst.MatchString(msg)) {
			return protocol.ReasonServiceTierUnsupported
		}
		if (p.Param == "" || strings.EqualFold(p.Param, "speed")) && fastMode.MatchString(msg) {
			return protocol.ReasonServiceTierUnsupported
		}
	}
	for _, pattern := range []*regexp.Regexp{unsupportedValue, reasonFirst, fieldFirst} {
		if match := pattern.FindStringSubmatch(msg); match != nil {
			if p.Param != "" && !strings.EqualFold(match[1], p.Param) && !(betaHeader && strings.EqualFold(match[1], FastModeBeta)) {
				return ""
			}
			if len(match) > 2 && match[2] != "" {
				return s.rejectedValue(match[1], match[2])
			}
			return s.reason(match[1])
		}
	}
	if p.Param != "" && !betaHeader {
		if match := valueOnly.FindStringSubmatch(msg); match != nil {
			return s.rejectedValue(p.Param, match[1])
		}
		if match := reasonOnly.FindStringSubmatch(msg); match != nil {
			if match[1] != "" {
				return s.rejectedValue(p.Param, match[1])
			}
			return s.reason(p.Param)
		}
		var code string
		_ = json.Unmarshal(p.Code, &code)
		if code == "" {
			code = p.Type
		}
		switch strings.ToLower(code) {
		case "unknown_parameter", "unsupported_parameter", "unsupported_value", "invalid_value", "invalid_parameter", "extra_forbidden", "unknown_field", "unsupported_field":
			return s.reason(p.Param)
		}
	}
	return ""
}

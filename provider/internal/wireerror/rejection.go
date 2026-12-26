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
	ServiceTier, FastMode    bool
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
		if s.ServiceTier {
			return protocol.ReasonServiceTierUnsupported
		}
	case "speed", FastModeBeta:
		if s.FastMode {
			return protocol.ReasonServiceTierUnsupported
		}
	}
	return ""
}

// Anchor the diagnostic to avoid matching snippets of a rejected prompt, a
// nested tool field, or a similarly named parameter such as service_tier_id.
const (
	quote  = `["'\x60]?`
	field  = quote + `(prompt_cache_key|prompt_cache_retention|service_tier|speed|` + FastModeBeta + `)` + quote
	prefix = `(?i)^(?:error: |invalid request: )?(?:anthropic-beta: )?`
	bad    = `(?:unknown|unrecognized|unrecognised|unsupported|unexpected|invalid|extra|not supported)`
	kind   = `(?:parameter|argument|field|property|key|inputs?|beta(?: header| flag)?|header|value for(?: parameter)?)`
)

var (
	reasonFirst = regexp.MustCompile(prefix + `(?:` + bad + `(?: request)?(?: ` + kind + `)?(?: supplied)?|` +
		`(?:this )?model does not support(?: the)?(?: parameter)?|extra inputs are not permitted)[: =]+` + field + `(?:$|[.](?:$| )|[: ,;])`)
	fieldFirst = regexp.MustCompile(prefix + `(?:the )?(?:` + kind + ` )?` + field + `[: =]+(?:["'\x60]\w+["'\x60] )?` +
		`(?:(?:is |are )?(?:not supported|unsupported|not allowed|not permitted|not recognized|not a valid beta|invalid)|` +
		`extra inputs are not permitted|cannot be used|does not support)\b`)
	betaValue = regexp.MustCompile(prefix + bad + ` (?:value(?:s|\(s\))? for (?:the )?)?` + quote + `anthropic-beta` + quote +
		` header(?: value)?:? +` + quote + FastModeBeta + quote + `(?:$|[.,; ])`)
)

// Rejected accepts native error envelopes, common gateway validation errors,
// and plain text diagnostics. The caller checks HTTP status before calling.
func (s Sent) Rejected(raw []byte) protocol.Reason {
	if s == (Sent{}) {
		return ""
	}
	type problem struct{ Param, Code, Type, Message string }
	var envelope struct {
		problem
		Error  json.RawMessage
		Detail []struct {
			Loc  []any
			Type string
		}
	}
	var p problem
	if json.Unmarshal(raw, &envelope) != nil {
		p.Message = string(raw)
	} else {
		p = envelope.problem
		if len(envelope.Error) > 0 && json.Unmarshal(envelope.Error, &p) != nil {
			_ = json.Unmarshal(envelope.Error, &p.Message)
		}
		for _, d := range envelope.Detail {
			if len(d.Loc) == 2 && d.Loc[0] == "body" && (d.Type == "extra_forbidden" || d.Type == "value_error.extra") {
				if name, ok := d.Loc[1].(string); ok {
					if r := s.reason(name); r != "" {
						return r
					}
				}
			}
		}
	}
	// A beta header can carry unrelated opt-ins. A generic rejection of the
	// header is not proof that the fast-mode beta was refused.
	betaHeader := strings.EqualFold(p.Param, "anthropic-beta")
	msg := strings.TrimSpace(p.Message)
	if s.FastMode && (p.Param == "" || betaHeader || strings.EqualFold(p.Param, FastModeBeta)) && betaValue.MatchString(msg) {
		return protocol.ReasonServiceTierUnsupported
	}
	for _, pattern := range []*regexp.Regexp{reasonFirst, fieldFirst} {
		if match := pattern.FindStringSubmatch(msg); match != nil {
			if p.Param != "" && !strings.EqualFold(match[1], p.Param) && !(betaHeader && strings.EqualFold(match[1], FastModeBeta)) {
				return ""
			}
			return s.reason(match[1])
		}
	}
	if p.Param != "" && !betaHeader {
		switch strings.ToLower(p.Code) {
		case "unknown_parameter", "unsupported_parameter", "unsupported_value", "invalid_value", "invalid_parameter", "extra_forbidden":
			return s.reason(p.Param)
		}
		msg := strings.ToLower(p.Message)
		for _, phrase := range []string{"unrecognized", "unsupported", "not supported", "not permitted", "unknown parameter", "invalid value", "not allowed", "does not support"} {
			if strings.Contains(msg, phrase) {
				return s.reason(p.Param)
			}
		}
		return ""
	}
	return ""
}

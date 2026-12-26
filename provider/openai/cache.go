package openai

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

// cacheFields are part of the native Responses API but opt-in for Chat:
// compatible gateways often reject unknown body fields before dispatch.
type cacheFields struct {
	PromptCacheKey       string `json:"prompt_cache_key,omitempty"`
	PromptCacheRetention string `json:"prompt_cache_retention,omitempty"`
}

func (c *Client) cacheFields(req protocol.ProviderRequest) cacheFields {
	if req.DisablePromptCache || req.CacheAffinity == "" || c.promptCache == "off" || !c.responses && c.promptCache == "" {
		return cacheFields{}
	}
	key := req.CacheAffinity
	if len(key) > 61 || strings.IndexFunc(key, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-')
	}) >= 0 {
		sum := sha256.Sum256([]byte(key))
		key = hex.EncodeToString(sum[:16])
	}
	fields := cacheFields{PromptCacheKey: "pc_" + key}
	if c.promptCache == "24h" && !req.OmitCacheRetention {
		fields.PromptCacheRetention = "24h"
	}
	return fields
}

// Match the parameter in the actual rejection, not an echoed request, an
// unrelated validation error or a substring of another field name.
var rejectedCacheField = regexp.MustCompile(`(?i)^(?:error: |invalid request: )?(?:(?:unknown|unrecognized|unsupported|unexpected|invalid|extra|not supported)(?: request)?(?: parameter| argument| field| property| key| inputs?)?(?: supplied)?[: =]+['"]?(prompt_cache_key|prompt_cache_retention)['"]?(?:$|[.](?:$| )|[: ,;])|(?:the )?(?:parameter |field |argument )?['"]?(prompt_cache_key|prompt_cache_retention)['"]?[: ]+(?:(?:is |are )?(?:not supported|unsupported|not allowed|not permitted|not recognized|invalid)|extra inputs are not permitted|cannot be used|does not support))`)

func (f cacheFields) rejected(body string) protocol.Reason {
	if f.PromptCacheKey == "" {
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
	reason := func(param string) protocol.Reason {
		switch strings.ToLower(param) {
		case "prompt_cache_key":
			return protocol.ReasonCacheUnsupported
		case "prompt_cache_retention":
			if f.PromptCacheRetention != "" {
				return protocol.ReasonRetentionUnsupported
			}
		}
		return ""
	}
	p := problem{Message: body}
	if json.Unmarshal([]byte(body), &envelope) == nil {
		p = envelope.problem
		if len(envelope.Error) > 0 && json.Unmarshal(envelope.Error, &p) != nil {
			_ = json.Unmarshal(envelope.Error, &p.Message)
		}
		for _, d := range envelope.Detail {
			if len(d.Loc) == 2 && d.Loc[0] == "body" && (d.Type == "extra_forbidden" || d.Type == "value_error.extra") {
				if name, ok := d.Loc[1].(string); ok {
					if r := reason(name); r != "" {
						return r
					}
				}
			}
		}
	}
	if p.Param != "" {
		switch strings.ToLower(p.Code) {
		case "unknown_parameter", "unsupported_parameter", "unsupported_value", "invalid_value", "invalid_parameter", "extra_forbidden":
			return reason(p.Param)
		}
		msg := strings.ToLower(p.Message)
		if containsAny(msg, []string{"unrecognized", "unsupported", "not supported", "not permitted", "unknown parameter", "invalid value", "not allowed"}) {
			return reason(p.Param)
		}
		return ""
	}
	if match := rejectedCacheField.FindStringSubmatch(strings.TrimSpace(p.Message)); match != nil {
		return reason(match[1] + match[2])
	}
	return ""
}

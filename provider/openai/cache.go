package openai

import (
	"crypto/sha256"
	"encoding/hex"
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
	if req.DisablePromptCache || req.CacheAffinityOnly || req.CacheAffinity == "" || c.promptCache == "off" || !c.responses && c.promptCache == "" {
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

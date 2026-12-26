package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

type cacheControl struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

func normalizeCacheTTL(ttl string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(ttl)) {
	case "", "off":
		return "", nil
	case "5m":
		return "5m", nil
	case "1h":
		return "1h", nil
	default:
		return "", fmt.Errorf("prompt cache TTL %q is not one of off, 5m or 1h", ttl)
	}
}

func markCache(req *messagesRequest, ttl string) bool {
	if req == nil || (ttl != "5m" && ttl != "1h") {
		return false
	}
	control := &cacheControl{Type: "ephemeral"}
	if ttl == "1h" {
		control.TTL = ttl
	}
	marked := false
	if len(req.Tools) > 0 {
		req.Tools[len(req.Tools)-1].CacheControl = control
		marked = true
	}
	if system := bytes.TrimSpace(req.System); len(system) > 0 {
		switch system[0] {
		case '"':
			var text string
			if json.Unmarshal(req.System, &text) == nil && strings.TrimSpace(text) != "" {
				req.System = mustJSON([]systemBlock{{Type: "text", Text: text, CacheControl: control}})
				marked = true
			}
		case '[':
			var blocks []systemBlock
			if json.Unmarshal(req.System, &blocks) == nil {
				for i := len(blocks) - 1; i >= 0; i-- {
					if strings.TrimSpace(blocks[i].Text) == "" {
						continue
					}
					blocks[i].CacheControl = control
					req.System = mustJSON(blocks)
					marked = true
					break
				}
			}
		}
	}
	marker := mustJSON(control)
	userMessages := 0
	for i := len(req.Messages) - 1; i >= 0 && userMessages < 2; i-- {
		message := &req.Messages[i]
		if message.Role != "user" {
			continue
		}
		userMessages++
		if len(message.Content) == 0 {
			continue
		}
		index := len(message.Content) - 1
		if content, ok := markUserBlock(message.Content[index], marker); ok {
			message.Content[index] = content
			marked = true
		}
	}
	return marked
}

func markUserBlock(raw, marker json.RawMessage) (json.RawMessage, bool) {
	var block struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &block) != nil ||
		!((block.Type == "text" && block.Text != "") || block.Type == "tool_result" || block.Type == "image") {
		return nil, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[len(trimmed)-1] != '}' {
		return nil, false
	}
	closing := len(bytes.TrimRight(raw, " \t\r\n")) - 1
	if closing < 0 || raw[closing] != '}' {
		return nil, false
	}
	out := make(json.RawMessage, 0, len(raw)+len(marker)+18)
	out = append(out, raw[:closing]...)
	out = append(out, `,"cache_control":`...)
	out = append(out, marker...)
	out = append(out, raw[closing:]...)
	return out, true
}

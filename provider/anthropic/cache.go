package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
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
	if n := len(req.Tools); n > 0 {
		// A replaceable page follows the stable tools. Keep the breakpoint
		// at the same position both before selection and after page changes.
		if req.cacheToolPrefix > 0 && req.cacheToolPrefix < n {
			n = req.cacheToolPrefix
		}
		req.Tools[n-1].CacheControl = control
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

// Match whole diagnostics, never snippets of the prompt or schema echoed by a
// gateway. Only a cache parameter or a supported Messages block path is eligible.
const (
	cachePath         = `(?:(?:(?:(?:tools|system)\.\d+|messages\.\d+\.content\.\d+)\.)?cache_control(?:\.ttl)?|ttl)`
	quotedCachePath   = `["'\x60]?(` + cachePath + `)["'\x60]?`
	unsupportedField  = `(?:unknown|unsupported|unexpected|unrecognized|unrecognised) (?:request )?(?:field|parameter|argument|property|key)`
	unsupportedReason = `(?:extra (?:inputs|fields) (?:are )?not permitted|` + unsupportedField + `|(?:field |parameter )?(?:is )?(?:unsupported|not supported|not permitted|not allowed|not recognized|not implemented))`
)

var (
	bracketIndex      = regexp.MustCompile(`\[(\d+)\]`)
	cacheFieldName    = regexp.MustCompile(`^` + cachePath + `$`)
	cacheFieldFirst   = regexp.MustCompile(`^(?:(?:the )?(?:field|parameter) |` + unsupportedField + `: )?` + quotedCachePath + `:? +` + unsupportedReason + `(?:(?: for| by| with| on) this (?:model|endpoint|provider|api))?\.?$`)
	cacheReasonFirst  = regexp.MustCompile(`^(?:` + unsupportedField + `(?: supplied)?|(?:this )?model does not support|extra inputs are not permitted):? +` + quotedCachePath + `\.?$`)
	cacheShortTTLOnly = regexp.MustCompile(`^` + quotedCachePath + `:? (?:(?:input should be|must be|only supports) ["'\x60]?5m["'\x60]?|["'\x60]?1h["'\x60]? (?:is )?(?:not supported|not allowed|unsupported))\.?$`)
	cacheReasonOnly   = regexp.MustCompile(`^` + unsupportedReason + `\.?$`)
)

func rejectedCacheField(raw []byte) string {
	var envelope struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Param   string `json:"param"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &envelope) != nil || (envelope.Type != "" && envelope.Type != "error") || envelope.Error.Type != "invalid_request_error" {
		return ""
	}
	normalize := func(s string) string {
		return bracketIndex.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), `.$1`)
	}
	param, msg := normalize(envelope.Error.Param), normalize(envelope.Error.Message)
	msg = strings.Replace(msg, "cache_control: ttl ", "cache_control.ttl ", 1)
	if param != "" && !cacheFieldName.MatchString(param) {
		return ""
	}
	if param != "" && (cacheReasonOnly.MatchString(msg) || (msg == "" && (envelope.Error.Code == "unsupported_parameter" || envelope.Error.Code == "unknown_parameter"))) {
		return param
	}
	for _, pattern := range []*regexp.Regexp{cacheFieldFirst, cacheReasonFirst, cacheShortTTLOnly} {
		if match := pattern.FindStringSubmatch(msg); match != nil {
			field := match[1]
			if pattern == cacheShortTTLOnly && field != "ttl" && !strings.HasSuffix(field, ".ttl") {
				return ""
			}
			if param == "" || param == field || strings.HasSuffix(field, "."+param) {
				return field
			}
			if strings.HasSuffix(param, "."+field) {
				return param
			}
		}
	}
	return ""
}

// Called only for a marked HTTP 400. Check the actual wire positions, not an
// occurrence of "cache_control" in a tool's input_schema or a user payload.
func (req *messagesRequest) sentCacheField(field, ttl string) bool {
	if field == "" {
		return false
	}
	if field == "ttl" {
		return ttl == "1h"
	}
	if path, hasTTL := strings.CutSuffix(field, ".ttl"); hasTTL {
		if ttl != "1h" {
			return false
		}
		field = path
	}
	if field == "cache_control" {
		return true
	}
	parts := strings.Split(field, ".") // already constrained by cachePath
	i, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}
	type markedBlock struct {
		Control *cacheControl `json:"cache_control"`
	}
	switch parts[0] {
	case "tools":
		return i < len(req.Tools) && req.Tools[i].CacheControl != nil
	case "system":
		var blocks []markedBlock
		return json.Unmarshal(req.System, &blocks) == nil && i < len(blocks) && blocks[i].Control != nil
	case "messages":
		j, err := strconv.Atoi(parts[3])
		if err != nil || i >= len(req.Messages) || req.Messages[i].Role != "user" || j >= len(req.Messages[i].Content) {
			return false
		}
		var block markedBlock
		return json.Unmarshal(req.Messages[i].Content[j], &block) == nil && block.Control != nil
	}
	return false
}

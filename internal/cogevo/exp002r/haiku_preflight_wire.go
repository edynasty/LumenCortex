package exp002r

// Native Anthropic Messages wire for the independent EXP-002-R Haiku
// preflight. It builds at most two frozen synthetic bodies and projects only
// the public, observable response surface. It never performs I/O: no tool
// access, no credential use, no dial. The request name is the approved alias;
// the canonical first-party ID is the only alternative spelling a response may
// be authenticated against, and it must be chosen before the dial.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

const (
	// haikuPreflightModel is the approved request alias. The canonical
	// first-party model ID is haikuCanonicalModel; neither is derived at runtime.
	haikuPreflightModel = "combo/claude-haiku-5-5"
	haikuCanonicalModel = "claude-haiku-5-5"

	// haikuPreflightRoute is the native Messages entry point.
	haikuPreflightRoute = "/v1/messages"

	haikuPreflightMaxOutput = 256
	haikuRequest1MaxBytes   = 1024
	haikuRequest2MaxBytes   = 8192

	haikuPreflightToolPath = "PREFLIGHT.txt"

	haikuCheckOK                = ""
	haikuCheckRequestIndex      = "REQUEST_INDEX_INVALID"
	haikuCheckJSON              = "JSON_INVALID"
	haikuCheckErrorEnvelope     = "ERROR_ENVELOPE"
	haikuCheckType              = "TYPE_NOT_MESSAGE"
	haikuCheckRole              = "ROLE_NOT_ASSISTANT"
	haikuCheckExpectedModel     = "EXPECTED_MODEL_NOT_APPROVED"
	haikuCheckModel             = "MODEL_MISMATCH"
	haikuCheckUsage             = "USAGE_MISSING_OR_INVALID"
	haikuCheckStop              = "STOP_REASON_UNEXPECTED"
	haikuCheckContent           = "CONTENT_PROTOCOL_INVALID"
	haikuCheckPrivate           = "PRIVATE_CONTENT_PRESENT"
	haikuCheckThinkingActive    = "THINKING_NOT_DISABLED"
	haikuCheckTextNotBlank      = "TEXT_NOT_BLANK"
	haikuCheckToolCount         = "TOOL_CALL_NOT_EXACTLY_ONE"
	haikuCheckToolName          = "TOOL_NAME_NOT_READ_FILE"
	haikuCheckToolInput         = "TOOL_INPUT_NOT_CANONICAL"
	haikuCheckToolID            = "TOOL_CALL_ID_UNSAFE"
	haikuCheckUnexpectedToolUse = "UNEXPECTED_TOOL_CALL"
	haikuCheckFinalText         = "FINAL_TEXT_MISSING"
)

// haikuApprovedModels is the closed identifier allowlist. A response model is
// projected only when it equals the approved spelling chosen before the dial;
// arbitrary model text is never returned.
var haikuApprovedModels = []string{haikuPreflightModel, haikuCanonicalModel}

// HaikuPreflightUsage is the numeric Messages usage projection. All four
// buckets are mandatory on a successful response (the strict view), so a
// preflight PASS proves the same metering Stage 1 requires. In the lenient
// error view a missing bucket is nil (unknown), never zero. Thinking is the optional
// output_tokens_details.thinking_tokens breakdown: a subset of Output, never
// added to it.
type HaikuPreflightUsage struct {
	Input      *int64 `json:"input_tokens,omitempty"`
	Output     *int64 `json:"output_tokens,omitempty"`
	CacheRead  *int64 `json:"cache_read_input_tokens,omitempty"`
	CacheWrite *int64 `json:"cache_creation_input_tokens,omitempty"`
	Thinking   *int64 `json:"thinking_tokens,omitempty"`
}

type haikuThinking struct {
	Type string `json:"type"`
}

type haikuWireTool struct {
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	InputSchema  map[string]any     `json:"input_schema"`
	CacheControl *haikuCacheControl `json:"cache_control,omitempty"`
}

type haikuSystemBlock struct {
	Type         string             `json:"type"`
	Text         string             `json:"text"`
	CacheControl *haikuCacheControl `json:"cache_control,omitempty"`
}

type haikuWireMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// haikuMessagesRequest is the single canonical native Messages body shared by
// both preflight and Stage 1. The struct fixes the field set: no temperature,
// top_p, top_k, effort or metadata (Sub2API rejects non-default temperature for
// claude-haiku-5-5; both entry points omit temperature and use model defaults).
type haikuMessagesRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	Stream    bool               `json:"stream"`
	Thinking  haikuThinking      `json:"thinking"`
	System    any                `json:"system"`
	Messages  []haikuWireMessage `json:"messages"`
	Tools     []haikuWireTool    `json:"tools"`
}

// marshalHaikuMessagesRequest is the unified request serializer shared by
// Haiku preflight and Haiku Stage 1 so both entry points emit an identical
// parameter envelope and tool definition structure without temperature.
func marshalHaikuMessagesRequest(model string, maxTokens int, system string, messages []haikuWireMessage, defs []OpenAIToolDefinition, maxBytes int) ([]byte, error) {
	return marshalHaikuMessagesRequestWithCache(model, maxTokens, system, messages, defs, maxBytes, false)
}

// marshalHaikuMessagesRequestWithCache optionally places static ephemeral prompt
// cache breakpoints on tools[last] and system (mirroring Core provider/anthropic/cache.go),
// while keeping legacy preflight wire bytes unchanged when staticCache is false.
func marshalHaikuMessagesRequestWithCache(model string, maxTokens int, system string, messages []haikuWireMessage, defs []OpenAIToolDefinition, maxBytes int, staticCache bool) ([]byte, error) {
	if model != haikuPreflightModel || maxTokens < 1 || maxTokens > haikuFixtureMaxOutput || len(messages) == 0 || len(defs) == 0 {
		return nil, errors.New("INVALID_HAIKU_NATIVE_REQUEST")
	}
	tools := make([]haikuWireTool, 0, len(defs))
	for _, def := range defs {
		d := def.Function
		tools = append(tools, haikuWireTool{
			Name:        d.Name,
			Description: d.Description,
			InputSchema: d.Parameters,
		})
	}
	var sys any = system
	if staticCache {
		tools[len(tools)-1].CacheControl = &haikuCacheControl{Type: "ephemeral"}
		sys = []haikuSystemBlock{{
			Type:         "text",
			Text:         system,
			CacheControl: &haikuCacheControl{Type: "ephemeral"},
		}}
	}
	body, err := json.Marshal(haikuMessagesRequest{
		Model:     model,
		MaxTokens: maxTokens,
		Stream:    false,
		Thinking:  haikuThinking{Type: ThinkingDisabled},
		System:    sys,
		Messages:  messages,
		Tools:     tools,
	})
	if err != nil {
		return nil, fmt.Errorf("haiku messages: marshal request: %w", err)
	}
	if len(body) > maxBytes {
		return nil, fmt.Errorf("haiku messages: request is %d bytes, cap %d", len(body), maxBytes)
	}
	return body, nil
}

type haikuToolUseBlock struct {
	Type  string            `json:"type"`
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Input map[string]string `json:"input"`
}

type haikuToolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
}

// haikuRequest returns request 1 when callID is empty, otherwise request 2:
// request 1 plus the normalized public assistant tool use and one fixed tool
// result. The call ID is validated as control-safe before it is emitted and is
// never persisted here.
func haikuRequest(callID string) ([]byte, error) {
	defs := StandardOpenAITools([]string{preflightTool})
	if len(defs) != 1 || defs[0].Function.Name != preflightTool {
		return nil, errors.New("haiku preflight: read_file tool definition unavailable")
	}

	messages := []haikuWireMessage{{Role: "user", Content: preflightUserPrompt}}
	limit := haikuRequest1MaxBytes
	if callID != "" {
		if !toolCallIDPattern.MatchString(callID) {
			return nil, errors.New("haiku preflight: tool call id is not control-safe")
		}
		messages = append(messages,
			haikuWireMessage{Role: "assistant", Content: []haikuToolUseBlock{{
				Type: "tool_use", ID: callID, Name: preflightTool,
				Input: map[string]string{"path": haikuPreflightToolPath},
			}}},
			haikuWireMessage{Role: "user", Content: []haikuToolResultBlock{{
				Type: "tool_result", ToolUseID: callID, Content: preflightToolResult,
			}}},
		)
		limit = haikuRequest2MaxBytes
	}

	return marshalHaikuMessagesRequest(haikuPreflightModel, haikuPreflightMaxOutput, preflightSystemPrompt, messages, defs, limit)
}

func haikuModelApproved(model string) bool {
	for _, approved := range haikuApprovedModels {
		if model == approved {
			return true
		}
	}
	return false
}

// haikuUsage projects only well-formed non-negative integer counters. It is
// the error/non-2xx view: malformed or missing counters stay nil, and unknown
// fields are ignored because the body is not a successful message.
func haikuUsage(raw []byte) *HaikuPreflightUsage {
	top, err := parseObject(raw)
	if err != nil {
		return nil
	}
	return haikuUsageProjection(top["usage"])
}

func haikuUsageProjection(raw json.RawMessage) *HaikuPreflightUsage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	obj, err := parseObject(raw)
	if err != nil {
		return nil
	}
	usage := &HaikuPreflightUsage{}
	if n, ok := nonNegInt(obj["input_tokens"]); ok {
		usage.Input = &n
	}
	if n, ok := nonNegInt(obj["output_tokens"]); ok {
		usage.Output = &n
	}
	if n, ok := nonNegInt(obj["cache_read_input_tokens"]); ok {
		usage.CacheRead = &n
	}
	if n, ok := nonNegInt(obj["cache_creation_input_tokens"]); ok {
		usage.CacheWrite = &n
	}
	return usage
}

// haikuUsageStrict returns the valid numeric projection and fixed diagnostic
// codes. Diagnostics never contain names or values taken from the response.
//
// Billing counters are the four Messages buckets; all four must be present.
// Documented extensions are validated against them (Anthropic SDK
// types/usage.py; Sub2API apicompat.AnthropicUsage): cache_creation is a
// 5m/1h TTL breakdown that must sum to cache_creation_input_tokens, and the
// 1h bucket must be zero because no request asks for it and the local tariff
// prices cache writes at the 5m rate; output_tokens_details may carry only
// thinking_tokens, a subset of output_tokens; server_tool_use counts
// separately billed server tools that this client never offers (so any
// non-zero count is unmetered spend); service_tier/inference_geo/speed are
// labels. An unknown top-level field whose value is a string, boolean or null
// is a label and cannot carry a count; it is ignored. An unknown number,
// object or array, or any unknown key inside a known breakdown, could be an
// unmetered billing dimension and fails closed.
func haikuUsageStrict(raw json.RawMessage) (*HaikuPreflightUsage, []string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, []string{"USAGE_ABSENT"}
	}
	obj, err := parseObject(raw)
	if err != nil {
		return nil, []string{"USAGE_OBJECT_INVALID"}
	}
	usage := &HaikuPreflightUsage{}
	var faults []string
	unknownCounter := false
	for key, value := range obj {
		switch key {
		case "input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens":
		case "service_tier", "inference_geo", "speed":
			var label *string
			if json.Unmarshal(value, &label) != nil {
				faults = append(faults, strings.ToUpper(key)+"_INVALID")
			}
		case "cache_creation":
			if string(value) == "null" {
				continue
			}
			if valid, longTTL := haikuCacheBreakdown(value, obj["cache_creation_input_tokens"]); !valid {
				faults = append(faults, "CACHE_CREATION_BREAKDOWN_INVALID")
			} else if longTTL {
				faults = append(faults, "CACHE_WRITE_1H_UNPRICED")
			}
		case "output_tokens_details":
			if string(value) == "null" {
				continue
			}
			n, ok := haikuOutputDetails(value, obj["output_tokens"])
			if !ok {
				faults = append(faults, "OUTPUT_TOKENS_DETAILS_INVALID")
			} else if n != nil {
				usage.Thinking = n
			}
		case "server_tool_use":
			if string(value) != "null" && !haikuZeroCounters(value) {
				faults = append(faults, "SERVER_TOOL_USE_UNMETERED")
			}
		default:
			var label any
			if json.Unmarshal(value, &label) != nil {
				unknownCounter = true
				break
			}
			switch label.(type) {
			case nil, string, bool:
			default:
				unknownCounter = true
			}
		}
	}
	if unknownCounter {
		faults = append(faults, "UNKNOWN_USAGE_COUNTER")
	}
	if n, valid := nonNegInt(obj["input_tokens"]); valid {
		usage.Input = &n
	} else {
		faults = append(faults, "INPUT_TOKENS_MISSING_OR_INVALID")
	}
	if n, valid := nonNegInt(obj["output_tokens"]); valid {
		usage.Output = &n
	} else {
		faults = append(faults, "OUTPUT_TOKENS_MISSING_OR_INVALID")
	}
	if n, valid := nonNegInt(obj["cache_read_input_tokens"]); valid {
		usage.CacheRead = &n
	} else {
		faults = append(faults, "CACHE_READ_TOKENS_MISSING_OR_INVALID")
	}
	if n, valid := nonNegInt(obj["cache_creation_input_tokens"]); valid {
		usage.CacheWrite = &n
	} else {
		faults = append(faults, "CACHE_WRITE_TOKENS_MISSING_OR_INVALID")
	}
	return usage, faults
}

// haikuCacheBreakdown checks the TTL breakdown
// {"ephemeral_5m_input_tokens":a,"ephemeral_1h_input_tokens":b}. Only these
// two keys are known; they must sum exactly to the aggregate cache write, so
// the breakdown is never double-counted. longTTL reports b > 0.
func haikuCacheBreakdown(raw, aggregateRaw json.RawMessage) (valid, longTTL bool) {
	parts, err := parseObject(raw)
	aggregate, aggregateOK := nonNegInt(aggregateRaw)
	if err != nil || len(parts) == 0 || !aggregateOK {
		return false, false
	}
	var total int64
	for key, v := range parts {
		n, ok := nonNegInt(v)
		if !ok || (key != "ephemeral_5m_input_tokens" && key != "ephemeral_1h_input_tokens") {
			return false, false
		}
		if key == "ephemeral_1h_input_tokens" && n > 0 {
			longTTL = true
		}
		if total, ok = checkedAdd(total, n); !ok {
			return false, false
		}
	}
	return total == aggregate, longTTL
}

// haikuOutputDetails validates a breakdown of output_tokens. The only known
// entry is thinking_tokens, a non-negative count no larger than output_tokens;
// any other key could be an unmetered dimension and is rejected.
func haikuOutputDetails(raw, outputRaw json.RawMessage) (*int64, bool) {
	parts, err := parseObject(raw)
	output, outputOK := nonNegInt(outputRaw)
	if err != nil || !outputOK {
		return nil, false
	}
	var thinking *int64
	for key, v := range parts {
		n, ok := nonNegInt(v)
		if !ok || n > output || key != "thinking_tokens" {
			return nil, false
		}
		thinking = &n
	}
	return thinking, true
}

func haikuZeroCounters(raw json.RawMessage) bool {
	parts, err := parseObject(raw)
	if err != nil {
		return false
	}
	for _, v := range parts {
		if n, ok := nonNegInt(v); !ok || n != 0 {
			return false
		}
	}
	return true
}

var haikuBlockRequired = map[string][]string{
	"text":     {"type", "text"},
	"tool_use": {"type", "id", "name", "input"},
}

// haikuBlockShape checks the field set of a public text or tool_use block and
// returns "" or a fixed fault code. Documented output-only extras are accepted
// only in their inert form: text.citations null or empty array [] (no documents
// are offered), tool_use.caller null or {"type":"direct"} (no programmatic tool
// calling), and cache_control null. Any other field or non-inert value fails
// closed. Extras are never replayed: requests rebuild blocks from required
// fields only.
func haikuBlockShape(kind string, block map[string]json.RawMessage) string {
	required := haikuBlockRequired[kind]
	for _, key := range required {
		if _, present := block[key]; !present {
			return strings.ToUpper(kind) + "_FIELD_MISSING"
		}
	}
	for key, value := range block {
		trimmed := bytes.TrimSpace(value)
		switch {
		case slices.Contains(required, key):
		case key == "cache_control":
			if !bytes.Equal(trimmed, []byte("null")) {
				return strings.ToUpper(kind) + "_CACHE_CONTROL_NOT_NULL"
			}
		case kind == "text" && key == "citations":
			if bytes.Equal(trimmed, []byte("null")) {
				continue
			}
			var arr []json.RawMessage
			if json.Unmarshal(trimmed, &arr) != nil || len(arr) != 0 {
				return "TEXT_CITATIONS_NOT_NULL"
			}
		case kind == "tool_use" && key == "caller":
			if bytes.Equal(trimmed, []byte("null")) {
				continue
			}
			caller, err := parseObject(value)
			var callerType string
			if err != nil || len(caller) != 1 || json.Unmarshal(caller["type"], &callerType) != nil || callerType != "direct" {
				return "TOOL_USE_CALLER_NOT_DIRECT"
			}
		default:
			return strings.ToUpper(kind) + "_FIELD_UNKNOWN"
		}
	}
	return ""
}

// haikuJSONString decodes a required JSON string. Unlike json.Unmarshal into a
// string, it rejects JSON null (and a missing field) instead of yielding "",
// matching Stage 1's *string projection.
func haikuJSONString(raw json.RawMessage) (string, bool) {
	var value *string
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return "", false
	}
	return *value, true
}

// haikuContentStopDetails is called only for a response rejected with
// CONTENT_PROTOCOL_INVALID. It returns sorted fixed codes naming which content
// rule failed; it never records field names or values from the response.
func haikuContentStopDetails(top map[string]json.RawMessage) []string {
	var blocks []json.RawMessage
	if json.Unmarshal(top["content"], &blocks) != nil || blocks == nil {
		return []string{"CONTENT_NOT_ARRAY"}
	}
	codes := make(map[string]bool)
	for _, rawBlock := range blocks {
		block, err := parseObject(rawBlock)
		if err != nil {
			codes["BLOCK_NOT_OBJECT"] = true
			continue
		}
		blockType, ok := haikuJSONString(block["type"])
		if !ok {
			codes["BLOCK_TYPE_INVALID"] = true
			continue
		}
		switch blockType {
		case "text":
			if code := haikuBlockShape("text", block); code != "" {
				codes[code] = true
			} else if _, ok := haikuJSONString(block["text"]); !ok {
				codes["TEXT_NOT_STRING"] = true
			}
		case "tool_use":
			if code := haikuBlockShape("tool_use", block); code != "" {
				codes[code] = true
			} else if _, idOK := haikuJSONString(block["id"]); !idOK {
				codes["TOOL_USE_ID_OR_NAME_INVALID"] = true
			} else if _, nameOK := haikuJSONString(block["name"]); !nameOK {
				codes["TOOL_USE_ID_OR_NAME_INVALID"] = true
			}
		case "thinking", "redacted_thinking":
			codes["BLOCK_PRIVATE"] = true
		default:
			codes["BLOCK_TYPE_UNKNOWN"] = true
		}
	}
	out := make([]string, 0, len(codes))
	for code := range codes {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// haikuUsageStopDetails is called only for a response rejected by the Usage
// check. Use the same validator so the journal cannot disagree with admission.
func haikuUsageStopDetails(top map[string]json.RawMessage) []string {
	_, faults := haikuUsageStrict(top["usage"])
	sort.Strings(faults)
	return faults
}

// haikuResponse is the single public response rule set for both preflight
// requests. A success returns an empty check; every fault returns a stable
// non-empty check and only safe projections (approved model, control-safe ID,
// numeric usage).
func haikuResponse(raw []byte, request int, expectedModel string) (model, callID string, usage *HaikuPreflightUsage, check string) {
	if request != 1 && request != 2 {
		return "", "", nil, haikuCheckRequestIndex
	}
	top, err := parseObject(raw)
	if err != nil {
		return "", "", nil, haikuCheckJSON
	}
	usage, usageFaults := haikuUsageStrict(top["usage"])

	if envelope, present := top["error"]; present && string(envelope) != "null" {
		return "", "", usage, haikuCheckErrorEnvelope
	}
	for _, name := range preflightHiddenFieldNames {
		if _, present := top[name]; present {
			return "", "", usage, haikuCheckPrivate
		}
	}
	if _, present := top["signature"]; present {
		return "", "", usage, haikuCheckPrivate
	}
	if !haikuModelApproved(expectedModel) {
		return "", "", usage, haikuCheckExpectedModel
	}

	var messageType string
	if json.Unmarshal(top["type"], &messageType) != nil || messageType != "message" {
		return "", "", usage, haikuCheckType
	}
	var role string
	if json.Unmarshal(top["role"], &role) != nil || role != "assistant" {
		return "", "", usage, haikuCheckRole
	}
	var reportedModel string
	if json.Unmarshal(top["model"], &reportedModel) != nil || reportedModel != expectedModel {
		return "", "", usage, haikuCheckModel
	}
	if len(usageFaults) != 0 {
		return "", "", usage, haikuCheckUsage
	}
	// Both requests send thinking:{type:disabled}; billed thinking means the
	// setting did not take effect on this route.
	if usage.Thinking != nil && *usage.Thinking != 0 {
		return "", "", usage, haikuCheckThinkingActive
	}

	wantStop := "tool_use"
	if request == 2 {
		wantStop = "end_turn"
	}
	var stopReason string
	if json.Unmarshal(top["stop_reason"], &stopReason) != nil || stopReason != wantStop {
		return "", "", usage, haikuCheckStop
	}

	var blocks []json.RawMessage
	if json.Unmarshal(top["content"], &blocks) != nil || blocks == nil {
		return "", "", usage, haikuCheckContent
	}

	var text strings.Builder
	textBlocks, toolCalls := 0, 0
	var safeCallID string
	for _, rawBlock := range blocks {
		block, err := parseObject(rawBlock)
		if err != nil {
			return "", "", usage, haikuCheckContent
		}
		for _, name := range preflightHiddenFieldNames {
			if _, present := block[name]; present {
				return "", "", usage, haikuCheckPrivate
			}
		}
		if _, present := block["signature"]; present {
			return "", "", usage, haikuCheckPrivate
		}
		blockType, ok := haikuJSONString(block["type"])
		if !ok {
			return "", "", usage, haikuCheckContent
		}
		switch blockType {
		case "text":
			if haikuBlockShape("text", block) != "" {
				return "", "", usage, haikuCheckContent
			}
			textValue, ok := haikuJSONString(block["text"])
			if !ok {
				return "", "", usage, haikuCheckContent
			}
			textBlocks++
			text.WriteString(textValue)
			// Request 2 replays no assistant text, so a nonblank text block in
			// request 1 would make the round trip non-canonical.
			if request == 1 && strings.TrimSpace(textValue) != "" {
				return "", "", usage, haikuCheckTextNotBlank
			}
		case "tool_use":
			if request != 1 {
				return "", "", usage, haikuCheckUnexpectedToolUse
			}
			if haikuBlockShape("tool_use", block) != "" {
				return "", "", usage, haikuCheckContent
			}
			id, idOK := haikuJSONString(block["id"])
			name, nameOK := haikuJSONString(block["name"])
			if !idOK || !nameOK {
				return "", "", usage, haikuCheckContent
			}
			if name != preflightTool {
				return "", "", usage, haikuCheckToolName
			}
			if !toolCallIDPattern.MatchString(id) {
				return "", "", usage, haikuCheckToolID
			}
			input, err := parseObject(block["input"])
			if err != nil || len(input) != 1 {
				return "", "", usage, haikuCheckToolInput
			}
			var path string
			if json.Unmarshal(input["path"], &path) != nil || path != haikuPreflightToolPath {
				return "", "", usage, haikuCheckToolInput
			}
			toolCalls++
			safeCallID = id
		case "thinking", "redacted_thinking":
			return "", "", usage, haikuCheckPrivate
		default:
			return "", "", usage, haikuCheckContent
		}
	}

	if request == 1 {
		if toolCalls != 1 {
			return "", "", usage, haikuCheckToolCount
		}
		return reportedModel, safeCallID, usage, haikuCheckOK
	}
	if toolCalls != 0 {
		return "", "", usage, haikuCheckUnexpectedToolUse
	}
	if textBlocks == 0 || strings.TrimSpace(text.String()) == "" {
		return "", "", usage, haikuCheckFinalText
	}
	return reportedModel, "", usage, haikuCheckOK
}

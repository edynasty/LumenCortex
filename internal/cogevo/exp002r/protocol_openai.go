package exp002r

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	coreopenai "github.com/edynasty/LumenCortex/provider/openai"
)

var (
	ErrProtocolViolation                 = errors.New("provider response violated OpenAI Chat Completions protocol")
	ErrModelMismatch                     = errors.New("provider response model did not match locked model")
	ErrStreamingNotSupported             = errors.New("unexpected streaming text/event-stream response in non-streaming Stage 1 mode")
	ErrHiddenReasoningProtocolDependency = errors.New("provider returned only hidden reasoning with no observable action")
	ErrUnsupportedModelConfig            = errors.New("model config must lock the model, disable thinking explicitly, and bound max output tokens")
	errProviderErrorEnvelope             = errors.New("provider returned an error envelope")
)

// OpenAIFunctionDef is the standard OpenAI function tool schema.
type OpenAIFunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// OpenAIToolDefinition is one entry in OpenAIChatRequest.Tools.
type OpenAIToolDefinition struct {
	Type     string            `json:"type"` // "function"
	Function OpenAIFunctionDef `json:"function"`
}

// OpenAIFunctionCall is the standard OpenAI wire representation of a tool call.
type OpenAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON string per OpenAI Chat Completions spec
}

// OpenAIToolCall is one entry in OpenAIMessage.ToolCalls.
type OpenAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"` // "function"
	Function OpenAIFunctionCall `json:"function"`
}

// OpenAIMessage is one observable turn in OpenAI Chat Completions format (ZERO hidden reasoning fields).
type OpenAIMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content"`
	ToolCalls  []OpenAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
}

// OpenAIThinking is DeepSeek's thinking-mode toggle ({"type":"disabled"} for
// Gate A/legacy or {"type":"enabled"} paired with ReasoningEffort for DeepSeek Stage 1B).
type OpenAIThinking struct {
	Type string `json:"type"`
}

// OpenAIChatRequest is the standard non-streaming OpenAI Chat Completions request payload.
type OpenAIChatRequest struct {
	Model           string                 `json:"model"`
	Temperature     *float64               `json:"temperature,omitempty"`
	MaxTokens       int                    `json:"max_tokens"`
	Thinking        OpenAIThinking         `json:"thinking"`
	ReasoningEffort string                 `json:"reasoning_effort,omitempty"`
	Stream          bool                   `json:"stream"`
	Messages        []OpenAIMessage        `json:"messages"`
	Tools           []OpenAIToolDefinition `json:"tools,omitempty"`
}

// Only fields used by the public protocol are decoded. Unknown metadata at
// every response level is ignored, and an error envelope is never decoded.
type openAIResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Index        *int                  `json:"index"`
		FinishReason string                `json:"finish_reason"`
		Message      openAIResponseMessage `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		ExtraTokens         int64 `json:"extra_tokens,omitempty"`
		CachedTokens        int64 `json:"cached_tokens,omitempty"`
		PromptTokensDetails *struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details,omitempty"`
		CompletionTokensDetails *struct {
			ReasoningTokens int64 `json:"reasoning_tokens"`
		} `json:"completion_tokens_details,omitempty"`
	} `json:"usage,omitempty"`
	Error opaqueField `json:"error,omitempty"`
}

// opaqueField records non-null presence only; it does not decode or retain the value.
type opaqueField bool

func (f *opaqueField) UnmarshalJSON(raw []byte) error {
	*f = opaqueField(!bytes.Equal(raw, []byte("null")))
	return nil
}

type openAIResponseMessage struct {
	Role             string           `json:"role"`
	Content          string           `json:"content"`
	ToolCalls        []OpenAIToolCall `json:"tool_calls"`
	LegacyCall       opaqueField      `json:"function_call"`
	ReasoningContent opaqueField      `json:"reasoning_content"`
	Reasoning        opaqueField      `json:"reasoning"`
	ReasoningDetails opaqueField      `json:"reasoning_details"`
	Thinking         opaqueField      `json:"thinking"`
	RedactedThinking opaqueField      `json:"redacted_thinking"`
	ChainOfThought   opaqueField      `json:"chain_of_thought"`
	Analysis         opaqueField      `json:"analysis"`
	Scratchpad       opaqueField      `json:"scratchpad"`
	InternalNotes    opaqueField      `json:"internal_notes"`
}

func (m openAIResponseMessage) hasHiddenFields() bool {
	return bool(m.ReasoningContent || m.Reasoning || m.ReasoningDetails || m.Thinking ||
		m.RedactedThinking || m.ChainOfThought || m.Analysis || m.Scratchpad || m.InternalNotes)
}

// StandardOpenAITools returns full OpenAI Function JSON Schemas for all 6 identical arm tools.
func StandardOpenAITools(enabled []string) []OpenAIToolDefinition {
	catalog := map[string]OpenAIToolDefinition{
		"bash": {
			Type: "function",
			Function: OpenAIFunctionDef{
				Name: "bash",
				Description: "Run one shell command with /bin/bash -c. Each call starts in the task workspace root " +
					"(the repository checkout; cd does not persist between calls); use paths relative to it, e.g. tests/test_public.py. " +
					"Test tracebacks show this root as /workspace, but no /workspace directory exists: drop that prefix and use the relative path. " +
					"Files can be written only inside the workspace, $HOME and $TMPDIR; there is no network access. " +
					"Stage 1 single-process restriction EXP002R-LIMIT-SINGLEPROC: the command must run as one process (threads are allowed). " +
					"The sandbox refuses anything that needs a second process: pipes '|', background jobs '&', compound chains '&&'/';'/'||', " +
					"redirections such as '2>&1' or '> file' on a plain command, command substitution '$(...)' or backticks, subshells, " +
					"nested shells (bash -c, sh -c), xargs, and the /usr/bin developer-tool wrappers such as git and make; " +
					"child subprocesses started by a program (e.g. Python subprocess) fail with 'Operation not permitted'. " +
					"A refused command is reported as a sandbox refusal, not a task failure; it still counts toward the step budget and the task continues, " +
					"so rerun it as one simple command. To redirect output, prefix the command with exec, " +
					"e.g. 'exec python3 -m unittest discover -s tests 2>&1'.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{
							"type":        "string",
							"description": "One simple command run from the task workspace root with relative paths (no pipes, lists, substitutions, subshells, background jobs, or redirections without a leading exec)",
						},
					},
					"required":             []string{"command"},
					"additionalProperties": false,
				},
			},
		},
		"read_file": {
			Type: "function",
			Function: OpenAIFunctionDef{
				Name:        "read_file",
				Description: "Read a UTF-8 file by its path relative to the task workspace root.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Path relative to the task workspace root (no leading /workspace)"},
					},
					"required":             []string{"path"},
					"additionalProperties": false,
				},
			},
		},
		"write_file": {
			Type: "function",
			Function: OpenAIFunctionDef{
				Name:        "write_file",
				Description: "Write complete file contents to a path relative to the task workspace root.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":    map[string]any{"type": "string"},
						"content": map[string]any{"type": "string"},
					},
					"required":             []string{"path", "content"},
					"additionalProperties": false,
				},
			},
		},
		"edit_file": {
			Type: "function",
			Function: OpenAIFunctionDef{
				Name:        "edit_file",
				Description: "Replace an exact substring inside a file given by a path relative to the task workspace root.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":    map[string]any{"type": "string"},
						"old_str": map[string]any{"type": "string"},
						"new_str": map[string]any{"type": "string"},
					},
					"required":             []string{"path", "old_str", "new_str"},
					"additionalProperties": false,
				},
			},
		},
		"recall": {
			Type: "function",
			Function: OpenAIFunctionDef{
				Name:        "recall",
				Description: "Actively search authorized historical precedent summaries and obtain locator_ref tokens.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string", "description": "Error keywords or topic to search"},
					},
					"required":             []string{"query"},
					"additionalProperties": false,
				},
			},
		},
		"read_precedent": {
			Type: "function",
			Function: OpenAIFunctionDef{
				Name:        "read_precedent",
				Description: "Read an authorized historical precedent by its exact locator_ref token.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"locator_ref": map[string]any{"type": "string", "description": "Exact locator_ref from recall or cognitive_hint"},
					},
					"required":             []string{"locator_ref"},
					"additionalProperties": false,
				},
			},
		},
	}
	names := slices.Clone(enabled)
	if len(names) == 0 {
		names = StandardToolNames()
	}
	slices.Sort(names)
	out := make([]OpenAIToolDefinition, 0, len(names))
	for _, n := range names {
		if def, ok := catalog[n]; ok {
			out = append(out, def)
		}
	}
	return out
}

var toolCallIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func openAIToolSchemas(defs []OpenAIToolDefinition) map[string]map[string]any {
	schemas := make(map[string]map[string]any, len(defs))
	for _, def := range defs {
		schemas[def.Function.Name] = def.Function.Parameters
	}
	return schemas
}

func validateOpenAIToolCall(tc ToolCall, schema map[string]any) error {
	if !toolCallIDPattern.MatchString(tc.ID) || schema == nil {
		return fmt.Errorf("%w: invalid tool call ID or disabled tool", ErrProtocolViolation)
	}
	// All enabled Stage 1 functions take a closed object of scalar strings.
	// Validate property names exactly (including duplicates), reject nested values,
	// and retain the original bytes of legitimate arguments, including file text.
	properties := schema["properties"].(map[string]any)
	dec := json.NewDecoder(bytes.NewReader(tc.Args))
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') || !json.Valid(tc.Args) {
		return fmt.Errorf("%w: tool arguments must be a JSON object", ErrProtocolViolation)
	}
	seen := make(map[string]bool, len(properties))
	for dec.More() {
		key, err := dec.Token()
		name, _ := key.(string)
		if err != nil || properties[name] == nil || seen[name] {
			return fmt.Errorf("%w: unexpected or repeated tool argument", ErrProtocolViolation)
		}
		value, err := dec.Token()
		if _, ok := value.(string); err != nil || !ok {
			return fmt.Errorf("%w: tool argument must be a string", ErrProtocolViolation)
		}
		seen[name] = true
	}
	for _, name := range schema["required"].([]string) {
		if !seen[name] {
			return fmt.Errorf("%w: required tool argument missing", ErrProtocolViolation)
		}
	}
	return nil
}

// Closed fixed-enum L2 diagnostic codes for recoverable tool-argument schema
// errors handled by IsolatedToolRuntime.Execute (never include raw response
// text, unknown field names/values, hidden reasoning, or credentials).
const (
	ToolArgSchemaMissingRequired = "TOOL_ARG_MISSING_REQUIRED"
	ToolArgSchemaUnexpectedKey   = "TOOL_ARG_UNEXPECTED_KEY"
	ToolArgSchemaWrongType       = "TOOL_ARG_WRONG_TYPE"
	ToolArgSchemaInvalidObject   = "TOOL_ARG_INVALID_OBJECT"

	maxToolArgJSONDepth = 8
)

// usesLayeredToolArgValidation reports whether modelCfg uses the 3-layer
// (L1 protocol/security -> L2 tool-schema ToolResult -> L3 tool execution)
// contract. Enabled for live Haiku Messages and DeepSeek Stage 1B
// (combo/deepseek-v4.1-flash); Gate A FixedModelID callers retain strict
// validateOpenAIToolCall unchanged.
func usesLayeredToolArgValidation(modelCfg ModelConfig) bool {
	return modelCfg.Model == haikuPreflightModel || modelCfg.Model == deepseekPreflightModel
}

func isHiddenToolArgKey(key string) bool {
	lower := strings.ToLower(key)
	if lower == "signature" {
		return true
	}
	for _, hidden := range preflightHiddenFieldNames {
		if lower == hidden {
			return true
		}
	}
	return false
}

// validateToolArgsObjectL1 enforces Layer 1 protocol & security invariants on a
// tool_use/function arguments payload without enforcing Layer 2 per-tool schema
// keys or value types:
//   - Hidden/private keys at ANY nesting depth -> protocolViolation=true (global halt).
//   - Non-object JSON, malformed JSON, or trailing tokens -> HaikuFaultToolArgsNotObject.
//   - Duplicate JSON object keys at ANY nesting depth -> HaikuFaultToolArgsDuplicateKey.
//   - Nesting depth > maxToolArgJSONDepth -> HaikuFaultToolArgsUnprojectable.
//
// It scans the entire JSON value before returning any arm-local fault so an
// earlier duplicate key or excessive depth can never mask a later hidden key.
// String values are never inspected as keys, so legitimate file contents pass.
func validateToolArgsObjectL1(raw json.RawMessage) (canonical json.RawMessage, l1Fault string, protocolViolation bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return nil, HaikuFaultToolArgsNotObject, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return nil, HaikuFaultToolArgsNotObject, false
	}
	type frame struct {
		isObject  bool
		expectKey bool
		seen      map[string]bool
	}
	stack := []frame{{isObject: true, expectKey: true, seen: map[string]bool{}}}
	hasDuplicateKey := false
	tooDeep := false
	for len(stack) > 0 {
		tok, err := dec.Token()
		if err != nil {
			return nil, HaikuFaultToolArgsNotObject, false
		}
		top := &stack[len(stack)-1]
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '}':
				if !top.isObject || !top.expectKey {
					return nil, HaikuFaultToolArgsNotObject, false
				}
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].isObject {
					stack[len(stack)-1].expectKey = true
				}
				continue
			case ']':
				if top.isObject {
					return nil, HaikuFaultToolArgsNotObject, false
				}
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].isObject {
					stack[len(stack)-1].expectKey = true
				}
				continue
			case '{':
				if top.isObject && top.expectKey {
					return nil, HaikuFaultToolArgsNotObject, false
				}
				stack = append(stack, frame{isObject: true, expectKey: true, seen: map[string]bool{}})
				if len(stack) > maxToolArgJSONDepth {
					tooDeep = true
				}
				continue
			case '[':
				if top.isObject && top.expectKey {
					return nil, HaikuFaultToolArgsNotObject, false
				}
				stack = append(stack, frame{isObject: false})
				if len(stack) > maxToolArgJSONDepth {
					tooDeep = true
				}
				continue
			}
		}
		if top.isObject && top.expectKey {
			key, ok := tok.(string)
			if !ok {
				return nil, HaikuFaultToolArgsNotObject, false
			}
			if isHiddenToolArgKey(key) {
				return nil, "", true
			}
			if top.seen[key] {
				hasDuplicateKey = true
			}
			top.seen[key] = true
			top.expectKey = false
			continue
		}
		if top.isObject {
			top.expectKey = true
		}
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, HaikuFaultToolArgsNotObject, false
	}
	if hasDuplicateKey {
		return nil, HaikuFaultToolArgsDuplicateKey, false
	}
	if tooDeep {
		return nil, HaikuFaultToolArgsUnprojectable, false
	}
	return trimmed, "", false
}

// hasHiddenToolArgKey reports whether raw JSON contains any hidden/private
// object key at any depth. Used in Pass 1 fail-closed pre-scan so an earlier
// malformed block can never mask a hidden key inside a later tool_use.input.
func hasHiddenToolArgKey(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	type frame struct {
		isObject  bool
		expectKey bool
	}
	var stack []frame
	for {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{':
				stack = append(stack, frame{isObject: true, expectKey: true})
			case '[':
				stack = append(stack, frame{isObject: false})
			case '}', ']':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
					if len(stack) > 0 && stack[len(stack)-1].isObject {
						stack[len(stack)-1].expectKey = true
					}
				}
			}
			continue
		}
		if len(stack) > 0 {
			top := &stack[len(stack)-1]
			if top.isObject {
				if top.expectKey {
					if key, ok := tok.(string); ok && isHiddenToolArgKey(key) {
						return true
					}
					top.expectKey = false
				} else {
					top.expectKey = true
				}
			}
		}
	}
}

func validateToolCallL1(tc ToolCall, schema map[string]any) error {
	if !toolCallIDPattern.MatchString(tc.ID) || schema == nil {
		return fmt.Errorf("%w: invalid tool call ID or disabled tool", ErrProtocolViolation)
	}
	_, l1Fault, protoErr := validateToolArgsObjectL1(tc.Args)
	if protoErr || l1Fault != "" {
		return fmt.Errorf("%w: invalid tool arguments object", ErrProtocolViolation)
	}
	return nil
}

// validateToolArgsL2 validates a Layer-1-safe tool call's arguments against
// its exact Stage 1 closed string schema. On mismatch it returns a closed
// fixed-enum diagnostic code and a safe, schema-derived ToolResult error
// message (never echoing raw values or unknown field names).
func validateToolArgsL2(toolName string, args json.RawMessage, schema map[string]any) (string, string) {
	if schema == nil {
		return ToolArgSchemaInvalidObject, fmt.Sprintf("unknown tool %q", toolName)
	}
	properties := schema["properties"].(map[string]any)
	allowedKeys := make([]string, 0, len(properties))
	for k := range properties {
		allowedKeys = append(allowedKeys, k)
	}
	sort.Strings(allowedKeys)
	allowedList := strings.Join(allowedKeys, ", ")

	trimmed, l1Fault, protoErr := validateToolArgsObjectL1(args)
	if protoErr || l1Fault != "" {
		return ToolArgSchemaInvalidObject, fmt.Sprintf(
			"invalid %s arguments (%s): arguments must be a JSON object with unique keys and exact string key(s): %s",
			toolName, ToolArgSchemaInvalidObject, allowedList,
		)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return ToolArgSchemaInvalidObject, fmt.Sprintf(
			"invalid %s arguments (%s): arguments must be a JSON object with unique keys and exact string key(s): %s",
			toolName, ToolArgSchemaInvalidObject, allowedList,
		)
	}

	hasUnexpected := false
	var badTypeKeys []string
	seenKnown := make(map[string]bool, len(properties))
	for k, rawVal := range top {
		if properties[k] == nil {
			hasUnexpected = true
			continue
		}
		seenKnown[k] = true
		if _, ok := haikuJSONString(rawVal); !ok {
			badTypeKeys = append(badTypeKeys, k)
		}
	}
	sort.Strings(badTypeKeys)

	var missingReq []string
	for _, reqKey := range schema["required"].([]string) {
		if !seenKnown[reqKey] {
			missingReq = append(missingReq, reqKey)
		}
	}
	sort.Strings(missingReq)

	switch {
	case hasUnexpected:
		return ToolArgSchemaUnexpectedKey, fmt.Sprintf(
			"invalid %s arguments (%s): unexpected argument(s) not in tool schema; expected JSON object with only exact string key(s): %s",
			toolName, ToolArgSchemaUnexpectedKey, allowedList,
		)
	case len(badTypeKeys) > 0:
		return ToolArgSchemaWrongType, fmt.Sprintf(
			"invalid %s arguments (%s): argument(s) %s must be JSON strings; expected JSON object with exact string key(s): %s",
			toolName, ToolArgSchemaWrongType, strings.Join(badTypeKeys, ", "), allowedList,
		)
	case len(missingReq) > 0:
		return ToolArgSchemaMissingRequired, fmt.Sprintf(
			"invalid %s arguments (%s): missing required string argument(s): %s; expected JSON object with exact string key(s): %s",
			toolName, ToolArgSchemaMissingRequired, strings.Join(missingReq, ", "), allowedList,
		)
	default:
		return "", ""
	}
}

// ValidateCompleteObservableHistory verifies that each assistant tool batch is
// followed immediately by exactly one matching result per ID. An interrupted
// trace may be retained as evidence, but must not be sent or snapshotted.
func ValidateCompleteObservableHistory(messages []ObservableMessage, enabledTools []string) error {
	return validateCompleteObservableHistory(messages, openAIToolSchemas(StandardOpenAITools(enabledTools)))
}

func validateCompleteObservableHistoryForModel(messages []ObservableMessage, enabledTools []string, modelCfg ModelConfig) error {
	return validateCompleteObservableHistoryWithMode(messages, openAIToolSchemas(StandardOpenAITools(enabledTools)), usesLayeredToolArgValidation(modelCfg))
}

func validateCompleteObservableHistory(messages []ObservableMessage, schemas map[string]map[string]any) error {
	return validateCompleteObservableHistoryWithMode(messages, schemas, false)
}

func validateCompleteObservableHistoryWithMode(messages []ObservableMessage, schemas map[string]map[string]any, allowL2SchemaErrors bool) error {
	seenIDs := make(map[string]bool)
	pending := make(map[string]string)
	for _, m := range messages {
		if len(pending) > 0 && m.Role != "tool" {
			return fmt.Errorf("%w: interrupted tool result batch", ErrProtocolViolation)
		}
		if m.Origin != "" && (m.Role != "user" || m.Origin != eca.OriginCognitiveHint) {
			return fmt.Errorf("%w: unexpected message origin", ErrProtocolViolation)
		}
		if (m.Role != "assistant" && len(m.ToolCalls) > 0) || (m.Role != "tool" && (m.ToolCallID != "" || m.ToolName != "")) {
			return fmt.Errorf("%w: unexpected tool metadata", ErrProtocolViolation)
		}
		switch m.Role {
		case "system", "user":
		case "assistant":
			if len(m.ToolCalls) == 0 && strings.TrimSpace(m.Content) == "" {
				return fmt.Errorf("%w: assistant message has no observable action", ErrProtocolViolation)
			}
			for _, tc := range m.ToolCalls {
				var err error
				if allowL2SchemaErrors {
					err = validateToolCallL1(tc, schemas[tc.Name])
				} else {
					err = validateOpenAIToolCall(tc, schemas[tc.Name])
				}
				if err != nil {
					return err
				}
				if seenIDs[tc.ID] {
					return fmt.Errorf("%w: repeated tool call ID", ErrProtocolViolation)
				}
				seenIDs[tc.ID] = true
				pending[tc.ID] = tc.Name
			}
		case "tool":
			if name, ok := pending[m.ToolCallID]; !ok || name != m.ToolName {
				return fmt.Errorf("%w: unexpected or mismatched tool result", ErrProtocolViolation)
			}
			delete(pending, m.ToolCallID)
		default:
			return fmt.Errorf("%w: unexpected observable role", ErrProtocolViolation)
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("%w: incomplete tool result batch", ErrProtocolViolation)
	}
	return nil
}

func isValidDeepSeekEnabledEffort(effort string) bool {
	return effort != "" && effort != string(config.EffortNone) &&
		coreopenai.EffortEncoding(config.ReasoningDeepSeek, effort) != ""
}

// BuildOpenAIChatRequest projects only valid complete observable history onto the
// non-streaming wire. The model config is used verbatim: no implicit defaults.
func BuildOpenAIChatRequest(modelCfg ModelConfig, messages []ObservableMessage, enabledTools []string) (OpenAIChatRequest, error) {
	if modelCfg.Model == "" || modelCfg.MaxOutputTokens <= 0 ||
		(modelCfg.TemperatureOmitted && modelCfg.Temperature != 0) {
		return OpenAIChatRequest{}, ErrUnsupportedModelConfig
	}
	switch modelCfg.Thinking {
	case ThinkingDisabled:
		if modelCfg.ThinkingEffort != "" {
			return OpenAIChatRequest{}, ErrUnsupportedModelConfig
		}
	case ThinkingEnabled:
		if modelCfg.Model != deepseekPreflightModel || !modelCfg.TemperatureOmitted || !isValidDeepSeekEnabledEffort(modelCfg.ThinkingEffort) {
			return OpenAIChatRequest{}, ErrUnsupportedModelConfig
		}
	default:
		return OpenAIChatRequest{}, ErrUnsupportedModelConfig
	}
	tools := StandardOpenAITools(enabledTools)
	if err := validateCompleteObservableHistoryWithMode(messages, openAIToolSchemas(tools), usesLayeredToolArgValidation(modelCfg)); err != nil {
		return OpenAIChatRequest{}, err
	}
	wireMsgs := make([]OpenAIMessage, 0, len(messages))
	for _, m := range messages {
		om := OpenAIMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, Name: m.ToolName}
		for _, tc := range m.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, OpenAIToolCall{
				ID: tc.ID, Type: "function",
				Function: OpenAIFunctionCall{Name: tc.Name, Arguments: string(tc.Args)},
			})
		}
		wireMsgs = append(wireMsgs, om)
	}
	var temp *float64
	if !modelCfg.TemperatureOmitted {
		t := modelCfg.Temperature
		temp = &t
	}
	return OpenAIChatRequest{
		Model:           modelCfg.Model,
		Temperature:     temp,
		MaxTokens:       modelCfg.MaxOutputTokens,
		Thinking:        OpenAIThinking{Type: modelCfg.Thinking},
		ReasoningEffort: modelCfg.ThinkingEffort,
		Stream:          false,
		Messages:        wireMsgs,
		Tools:           tools,
	}, nil
}

// ParseOpenAIChatResponse projects a non-streaming response onto typed observable
// actions for the locked model. Stage 1 uses exactly one choice (index zero).
// With thinking disabled a hidden-reasoning field is unexpected; it is never
// decoded or projected, only flagged (HiddenReasoningStripped, counted per arm).
// The provider preflight treats any such field as a stop condition.
func ParseOpenAIChatResponse(contentType string, raw []byte, expectedModel string, tools []OpenAIToolDefinition) (ProviderChatResponse, error) {
	return parseOpenAIChatResponseWithToolMode(contentType, raw, expectedModel, tools, false)
}

func parseOpenAIChatResponseWithToolMode(contentType string, raw []byte, expectedModel string, tools []OpenAIToolDefinition, allowL2SchemaErrors bool) (ProviderChatResponse, error) {
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") ||
		bytes.HasPrefix(bytes.TrimSpace(raw), []byte("data:")) {
		return ProviderChatResponse{}, ErrStreamingNotSupported
	}
	var wire openAIResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return ProviderChatResponse{}, fmt.Errorf("%w: malformed response JSON", ErrProtocolViolation)
	}
	if wire.Error {
		return ProviderChatResponse{}, errProviderErrorEnvelope
	}
	if wire.Model == "" || wire.Model != expectedModel {
		return ProviderChatResponse{}, ErrModelMismatch
	}
	if len(wire.Choices) != 1 || wire.Choices[0].Index == nil || *wire.Choices[0].Index != 0 {
		return ProviderChatResponse{}, fmt.Errorf("%w: expected one indexed choice", ErrProtocolViolation)
	}
	ch := wire.Choices[0]
	if ch.Message.Role != "assistant" || ch.Message.LegacyCall {
		return ProviderChatResponse{}, fmt.Errorf("%w: expected an assistant message without legacy function_call", ErrProtocolViolation)
	}
	switch ch.FinishReason {
	case "stop", "length":
		if len(ch.Message.ToolCalls) != 0 {
			return ProviderChatResponse{}, fmt.Errorf("%w: terminal response declared tool calls", ErrProtocolViolation)
		}
	case "tool_calls":
		if len(ch.Message.ToolCalls) == 0 {
			return ProviderChatResponse{}, fmt.Errorf("%w: tool_calls response has no calls", ErrProtocolViolation)
		}
	default:
		return ProviderChatResponse{}, fmt.Errorf("%w: unsupported response finish reason", ErrProtocolViolation)
	}
	if strings.TrimSpace(ch.Message.Content) == "" && len(ch.Message.ToolCalls) == 0 {
		if ch.Message.hasHiddenFields() {
			return ProviderChatResponse{}, ErrHiddenReasoningProtocolDependency
		}
		return ProviderChatResponse{}, fmt.Errorf("%w: response has no observable action", ErrProtocolViolation)
	}
	out := ProviderChatResponse{
		Model:                   expectedModel,
		StopReason:              ch.FinishReason,
		Content:                 ch.Message.Content,
		HiddenReasoningStripped: ch.Message.hasHiddenFields(),
	}
	if len(ch.Message.ToolCalls) > 0 {
		schemas := openAIToolSchemas(tools)
		seen := make(map[string]bool, len(ch.Message.ToolCalls))
		out.ToolCalls = make([]ToolCall, 0, len(ch.Message.ToolCalls))
		for _, tc := range ch.Message.ToolCalls {
			if tc.Type != "function" || seen[tc.ID] {
				return ProviderChatResponse{}, fmt.Errorf("%w: invalid tool call type or repeated ID", ErrProtocolViolation)
			}
			call := ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(tc.Function.Arguments)}
			var err error
			if allowL2SchemaErrors {
				err = validateToolCallL1(call, schemas[call.Name])
			} else {
				err = validateOpenAIToolCall(call, schemas[call.Name])
			}
			if err != nil {
				return ProviderChatResponse{}, err
			}
			seen[call.ID] = true
			out.ToolCalls = append(out.ToolCalls, call)
		}
	}
	if wire.Usage != nil {
		out.Usage.PromptTokens = max(0, wire.Usage.PromptTokens)
		out.Usage.CompletionTokens = max(0, wire.Usage.CompletionTokens)
		out.Usage.ExtraTokens = max(0, wire.Usage.ExtraTokens)
		out.Usage.TotalTokens = out.Usage.PromptTokens + out.Usage.CompletionTokens + out.Usage.ExtraTokens
		var cached int64 = max(0, wire.Usage.CachedTokens)
		if wire.Usage.PromptTokensDetails != nil && wire.Usage.PromptTokensDetails.CachedTokens > cached {
			cached = wire.Usage.PromptTokensDetails.CachedTokens
		}
		if cached > out.Usage.PromptTokens {
			cached = out.Usage.PromptTokens
		}
		out.Usage.PromptTokensDetails.CachedTokens = cached
		if wire.Usage.CompletionTokensDetails != nil {
			rt := max(0, wire.Usage.CompletionTokensDetails.ReasoningTokens)
			if rt > out.Usage.CompletionTokens {
				rt = out.Usage.CompletionTokens
			}
			out.Usage.CompletionTokensDetails.ReasoningTokens = rt
		}
	}
	return out, nil
}

// isReadOnlyInspectionCommand identifies read-only shell commands whose normal non-zero exit codes
// (e.g. grep no-match exit 1, diff exit 1, test exit 1) MUST NOT trigger a domain failure fork t* (EXP002R-ADM-03).
var readOnlyLeadCmds = map[string]bool{
	"grep": true, "egrep": true, "fgrep": true, "rg": true,
	"diff": true, "cmp": true, "ls": true, "cat": true,
	"head": true, "tail": true, "find": true, "wc": true,
	"test": true, "[": true, "which": true, "stat": true,
	"file": true, "pwd": true, "echo": true, "env": true,
}

func isReadOnlyInspectionCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return true
	}
	// Strip leading VAR=VAL environment prefixes.
	fields := strings.Fields(trimmed)
	idx := 0
	for idx < len(fields) && strings.Contains(fields[idx], "=") && !strings.HasPrefix(fields[idx], "=") {
		idx++
	}
	if idx >= len(fields) {
		return true
	}
	lead := fields[idx]
	if slash := strings.LastIndexByte(lead, '/'); slash >= 0 {
		lead = lead[slash+1:]
	}
	if lead == "git" && idx+1 < len(fields) {
		sub := fields[idx+1]
		switch sub {
		case "status", "diff", "log", "show", "branch", "rev-parse":
			return true
		}
		return false
	}
	if lead == "find" && strings.Contains(trimmed, "-delete") {
		return false
	}
	return readOnlyLeadCmds[lead]
}

var rePythonException = regexp.MustCompile(`(?m)^([A-Z][A-Za-z0-9_]*(?:Error|Exception))\b`)

// extractObservedDiagnosticClass derives a strictly structural lowercase exception token from
// real observed tool failure output (NEVER spec.TaskID or ExpectedErrorClass; fixes EXP002R-ADM-02).
func extractObservedDiagnosticClass(output string) string {
	matches := rePythonException.FindAllStringSubmatch(output, -1)
	if len(matches) > 0 {
		return sanitizeLabelToken(strings.ToLower(matches[len(matches)-1][1]))
	}
	lower := strings.ToLower(output)
	for _, kw := range []string{"keyerror", "typeerror", "valueerror", "timeouterror", "assertionerror", "syntaxerror", "importerror", "modulenotfounderror"} {
		if strings.Contains(lower, kw) {
			return kw
		}
	}
	return "domain_failure"
}

// EstimateTokenCountApprox returns a deterministic conservative approximate token count
// for reporting byte-vs-token transparency on inject_hint and placebo_hint (Owner §5).
func EstimateTokenCountApprox(text string) int {
	if len(text) == 0 {
		return 0
	}
	// Conservative BPE approximation: ~1 token per 3.5 bytes + structural delimiter tokens.
	return (len(text)*2 + 6) / 7
}

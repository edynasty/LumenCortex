package exp002r

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	ErrProtocolViolation                 = errors.New("provider response violated OpenAI Chat Completions protocol")
	ErrModelMismatch                     = errors.New("provider response model did not match locked model")
	ErrStreamingNotSupported             = errors.New("unexpected streaming text/event-stream response in non-streaming Stage 1 mode")
	ErrHiddenReasoningProtocolDependency = errors.New("provider returned only hidden reasoning_content with zero observable output")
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
	Content    string           `json:"content,omitempty"`
	ToolCalls  []OpenAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
}

// OpenAIChatRequest is the standard non-streaming OpenAI Chat Completions request payload.
type OpenAIChatRequest struct {
	Model           string                 `json:"model"`
	Temperature     float64                `json:"temperature"`
	MaxTokens       int                    `json:"max_tokens"`
	ReasoningEffort string                 `json:"reasoning_effort,omitempty"`
	Stream          bool                   `json:"stream"`
	Messages        []OpenAIMessage        `json:"messages"`
	Tools           []OpenAIToolDefinition `json:"tools,omitempty"`
}

// OpenAIChatResponse is the standard OpenAI Chat Completions response envelope.
type OpenAIChatResponse struct {
	ID      string `json:"id"`
	Object  string `json:"object,omitempty"`
	Model   string `json:"model"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role             string           `json:"role"`
			Content          string           `json:"content"`
			ReasoningContent string           `json:"reasoning_content,omitempty"` // stripped immediately; NEVER persisted!
			ToolCalls        []OpenAIToolCall `json:"tool_calls,omitempty"`
		} `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		TotalTokens         int64 `json:"total_tokens"`
		CachedTokens        int64 `json:"cached_tokens,omitempty"`
		PromptTokensDetails *struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details,omitempty"`
	} `json:"usage,omitempty"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error,omitempty"`
}

// StandardOpenAITools returns full OpenAI Function JSON Schemas for all 6 identical arm tools.
func StandardOpenAITools(enabled []string) []OpenAIToolDefinition {
	catalog := map[string]OpenAIToolDefinition{
		"bash": {
			Type: "function",
			Function: OpenAIFunctionDef{
				Name:        "bash",
				Description: "Execute a bounded shell command inside the isolated /workspace directory.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{"type": "string", "description": "Shell command to run in /workspace"},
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
				Description: "Read a UTF-8 file relative to /workspace.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Relative file path inside /workspace"},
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
				Description: "Write complete file contents relative to /workspace.",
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
				Description: "Replace an exact substring inside a file relative to /workspace.",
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

// BuildOpenAIChatRequest builds and validates a standard OpenAI Chat Completions request.
// Rejects hidden reasoning roles and orphan tool messages lacking a prior assistant.tool_calls[].id.
func BuildOpenAIChatRequest(modelCfg ModelConfig, messages []ObservableMessage, enabledTools []string) (OpenAIChatRequest, error) {
	wireMsgs := make([]OpenAIMessage, 0, len(messages))
	declaredCallIDs := map[string]bool{}
	for _, m := range messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "reasoning" || role == "thought" || strings.Contains(role, "hidden") {
			return OpenAIChatRequest{}, fmt.Errorf("%w: forbidden hidden reasoning role %q", ErrProtocolViolation, m.Role)
		}
		om := OpenAIMessage{
			Role:    m.Role,
			Content: m.Content,
		}
		if role == "assistant" && len(m.ToolCalls) > 0 {
			om.ToolCalls = make([]OpenAIToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				if strings.TrimSpace(tc.ID) == "" || strings.TrimSpace(tc.Name) == "" {
					return OpenAIChatRequest{}, fmt.Errorf("%w: assistant tool call missing id or name", ErrProtocolViolation)
				}
				argsStr := strings.TrimSpace(string(tc.Args))
				if argsStr == "" {
					argsStr = "{}"
				}
				declaredCallIDs[tc.ID] = true
				om.ToolCalls = append(om.ToolCalls, OpenAIToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: OpenAIFunctionCall{
						Name:      tc.Name,
						Arguments: argsStr,
					},
				})
			}
		}
		if role == "tool" {
			if strings.TrimSpace(m.ToolCallID) == "" || !declaredCallIDs[m.ToolCallID] {
				return OpenAIChatRequest{}, fmt.Errorf("%w: orphan tool message without prior assistant.tool_calls id %q", ErrProtocolViolation, m.ToolCallID)
			}
			om.ToolCallID = m.ToolCallID
			om.Name = m.ToolName
		}
		wireMsgs = append(wireMsgs, om)
	}
	maxTok := modelCfg.MaxOutputTokens
	if maxTok <= 0 {
		maxTok = 2048
	}
	return OpenAIChatRequest{
		Model:           modelCfg.Model,
		Temperature:     modelCfg.Temperature,
		MaxTokens:       maxTok,
		ReasoningEffort: modelCfg.ThinkingEffort,
		Stream:          false,
		Messages:        wireMsgs,
		Tools:           StandardOpenAITools(enabledTools),
	}, nil
}

// ParseOpenAIChatResponse strictly parses a standard OpenAI Chat Completions JSON response.
// Enforces non-streaming JSON, non-empty choices[0].message, locked model match, valid tool_call JSON,
// and strips any reasoning_content (failing closed if response contains ONLY hidden reasoning).
func ParseOpenAIChatResponse(contentType string, raw []byte, expectedModel string) (ProviderChatResponse, error) {
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") ||
		strings.HasPrefix(strings.TrimSpace(string(raw)), "data:") {
		return ProviderChatResponse{}, ErrStreamingNotSupported
	}
	var wire OpenAIChatResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return ProviderChatResponse{}, fmt.Errorf("%w: invalid JSON: %v", ErrProtocolViolation, err)
	}
	if wire.Error != nil && wire.Error.Message != "" {
		return ProviderChatResponse{}, fmt.Errorf("%w: provider error (%s): %s", ErrProtocolViolation, wire.Error.Type, wire.Error.Message)
	}
	if expectedModel != "" && wire.Model != "" && wire.Model != expectedModel {
		return ProviderChatResponse{}, fmt.Errorf("%w: got %q want %q", ErrModelMismatch, wire.Model, expectedModel)
	}
	if len(wire.Choices) == 0 {
		return ProviderChatResponse{}, fmt.Errorf("%w: missing choices[0]", ErrProtocolViolation)
	}
	ch := wire.Choices[0]
	if ch.Message.Role != "" && ch.Message.Role != "assistant" {
		return ProviderChatResponse{}, fmt.Errorf("%w: unexpected message role %q", ErrProtocolViolation, ch.Message.Role)
	}
	switch ch.FinishReason {
	case "stop", "tool_calls", "length", "function_call":
	default:
		return ProviderChatResponse{}, fmt.Errorf("%w: unsupported or missing finish_reason %q", ErrProtocolViolation, ch.FinishReason)
	}

	hiddenStripped := strings.TrimSpace(ch.Message.ReasoningContent) != ""
	var parsedCalls []ToolCall
	for _, tc := range ch.Message.ToolCalls {
		if strings.TrimSpace(tc.ID) == "" || strings.TrimSpace(tc.Function.Name) == "" {
			return ProviderChatResponse{}, fmt.Errorf("%w: tool_call missing id or function.name", ErrProtocolViolation)
		}
		argBytes := []byte(strings.TrimSpace(tc.Function.Arguments))
		if len(argBytes) == 0 {
			argBytes = []byte("{}")
		}
		if !json.Valid(argBytes) {
			return ProviderChatResponse{}, fmt.Errorf("%w: invalid JSON arguments in tool_call %s", ErrProtocolViolation, tc.ID)
		}
		parsedCalls = append(parsedCalls, ToolCall{
			ID:   tc.ID,
			Name: tc.Function.Name,
			Args: json.RawMessage(argBytes),
		})
	}

	// If provider emitted ONLY hidden reasoning_content with zero observable content and zero tool_calls,
	// register explicit protocol dependency failure (Owner §5)!
	if hiddenStripped && strings.TrimSpace(ch.Message.Content) == "" && len(parsedCalls) == 0 {
		return ProviderChatResponse{}, ErrHiddenReasoningProtocolDependency
	}

	out := ProviderChatResponse{
		ID:                      wire.ID,
		Model:                   wire.Model,
		StopReason:              ch.FinishReason,
		Content:                 ch.Message.Content,
		ToolCalls:               parsedCalls,
		HiddenReasoningStripped: hiddenStripped,
	}
	if wire.Usage != nil {
		out.Usage.PromptTokens = max(0, wire.Usage.PromptTokens)
		out.Usage.CompletionTokens = max(0, wire.Usage.CompletionTokens)
		out.Usage.TotalTokens = out.Usage.PromptTokens + out.Usage.CompletionTokens
		var cached int64 = max(0, wire.Usage.CachedTokens)
		if wire.Usage.PromptTokensDetails != nil && wire.Usage.PromptTokensDetails.CachedTokens > cached {
			cached = wire.Usage.PromptTokensDetails.CachedTokens
		}
		if cached > out.Usage.PromptTokens {
			cached = out.Usage.PromptTokens
		}
		out.Usage.PromptTokensDetails.CachedTokens = cached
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

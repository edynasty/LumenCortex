package openai

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/internal/wireusage"
)

type chatRequest struct {
	cacheFields
	Model           string             `json:"model"`
	Messages        []wireMessage[any] `json:"messages"`
	Tools           []wireTool         `json:"tools,omitempty"`
	ToolChoice      any                `json:"tool_choice,omitempty"`
	Temperature     *float64           `json:"temperature,omitempty"`
	MaxTokens       int                `json:"max_tokens,omitempty"`
	Reasoning       *reasoningOptions  `json:"reasoning,omitempty"`
	ReasoningEffort string             `json:"reasoning_effort,omitempty"`
	ServiceTier     string             `json:"service_tier,omitempty"`
	Thinking        *thinkingOptions   `json:"thinking,omitempty"`
	Stream          bool               `json:"stream,omitempty"`
	StreamOptions   *streamOpts        `json:"stream_options,omitempty"`
}

type reasoningOptions struct {
	Effort string `json:"effort"`
}

type thinkingOptions struct {
	Type string `json:"type"`
}

type streamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

// Only requests can carry a content array. Keep response decoding strict.
type wireMessage[T any] struct {
	Role       string         `json:"role"`
	Content    T              `json:"content,omitempty"`
	Name       string         `json:"name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	// ReasoningContent is read from responses into the response's Echo and written back only from a
	// request's Echo; it never reaches a protocol.Message.
	ReasoningContent string `json:"reasoning_content,omitempty"`
}

type responseMessage wireMessage[string]

type contentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

type wireToolCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type wireTool struct {
	Type     string           `json:"type"`
	Function wireToolFunction `json:"function"`
}

type wireToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type chatResponse struct {
	ID      string    `json:"id"`
	Model   string    `json:"model"`
	Choices []choice  `json:"choices"`
	Usage   wireUsage `json:"usage"`
}

type choice struct {
	Message      responseMessage `json:"message"`
	FinishReason string          `json:"finish_reason"`
}

type wireUsage = wireusage.OpenAI

type streamResponse struct {
	ID      string         `json:"id"`
	Model   string         `json:"model"`
	Choices []streamChoice `json:"choices"`
	Usage   *wireUsage     `json:"usage,omitempty"`
	// Error is an error event a server sends in place of a chunk after the 200 status; the
	// response ends there.
	Error *streamErrorPayload `json:"error,omitempty"`
}

type streamErrorPayload struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Param   string `json:"param"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

// streamError is an error event received mid-stream or inside a wrong-Content-Type
// JSON error envelope. Whatever arrived before it is discarded.
type streamError struct {
	streamErrorPayload
	diagnostic string
}

func (e *streamError) Error() string {
	text := "provider stream error"
	if e.Type != "" {
		text += ": " + e.Type
	}
	var attrs []string
	if e.Code != "" {
		attrs = append(attrs, "code="+e.Code)
	}
	if e.Param != "" {
		attrs = append(attrs, "param="+e.Param)
	}
	if e.Status != 0 {
		attrs = append(attrs, fmt.Sprintf("status=%d", e.Status))
	}
	if len(attrs) > 0 {
		text += " (" + strings.Join(attrs, ", ") + ")"
	}
	if strings.TrimSpace(e.Message) != "" {
		text += ": " + e.Message
	}
	return text
}

// errStreamCut is a stream that ended without a finish_reason and without [DONE]: the connection
// closed mid-response, and the tool calls received so far may be incomplete or missing.
var errStreamCut = errors.New("provider stream ended before a finish_reason or [DONE]")

// errInterrupted is a generation the provider reported it interrupted (finishError).
var errInterrupted = errors.New("provider interrupted the generation")

// finishError reports a finish_reason after which the reply is not one: the provider interrupted the
// generation (DeepSeek: insufficient_system_resource, aborted), which is incomplete like a cut stream,
// so an availability error that is retried; or it withheld the output (content_filter: "content was
// omitted due to a flag from our content filters"), which a retry of the same request would meet
// again, so a bad request. Either way the content and tool calls are never returned.
func finishError(reason string) error {
	switch reason {
	case "insufficient_system_resource", "aborted":
		return fmt.Errorf("%w (finish_reason %s)", errInterrupted, reason)
	case "content_filter":
		return &badRequestError{err: fmt.Errorf("provider withheld the reply (finish_reason %s)", reason)}
	}
	return nil
}

type streamChoice struct {
	Delta        streamDelta `json:"delta"`
	FinishReason *string     `json:"finish_reason"`
}

type streamDelta struct {
	Role             string           `json:"role,omitempty"`
	Content          string           `json:"content,omitempty"`
	ReasoningContent string           `json:"reasoning_content,omitempty"`
	ToolCalls        []streamToolCall `json:"tool_calls,omitempty"`
}

type streamToolCall struct {
	Index    int          `json:"index"`
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function wireFunction `json:"function"`
}

// echoReasoningContent is the reasoning.echo mode, and the Echo kind, that carries reasoning_content.
const echoReasoningContent = config.ReasoningEchoContent

func hashResponseID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func observedOutputTokens(bytes int64) int {
	if bytes <= 0 {
		return 0
	}
	est := int((bytes + 3) / 4)
	if est < 1 {
		est = 1
	}
	return est
}

func appendImageParts(parts []contentPart, message protocol.Message) []contentPart {
	if message.Content != "" {
		parts = append(parts, contentPart{Type: "text", Text: message.Content})
	}
	for _, image := range message.Images {
		url := "data:" + image.MIMEType + ";base64," + image.Data
		parts = append(parts, contentPart{Type: "image_url", ImageURL: &imageURL{URL: url}})
	}
	return parts
}

func wireServiceTier(tier string) string {
	if tier == "none" {
		return ""
	}
	return tier
}

// Apply the same turn fence to both OpenAI wires, even for callers that supply
// stale Echo entries. Check the original rows, before projecting tool images.
func echoTurnStart(req *protocol.ProviderRequest) int {
	start := len(req.Messages)
	if len(req.Echo) != 0 {
		for start > 0 && !protocol.EndsEcho(req.Messages[start-1]) {
			start--
		}
	}
	return start
}

func requestFromProtocol(model string, req protocol.ProviderRequest, stream bool, reasoningFormat, echo string) (chatRequest, error) {
	messages := make([]wireMessage[any], 0, len(req.Messages))
	turnStart := echoTurnStart(&req)
	var toolImages []contentPart
	for i, message := range req.Messages {
		wire := wireMessage[any]{Role: message.Role, Name: message.Name, ToolCallID: message.ToolCallID}
		if message.Content != "" || message.Role == "tool" {
			wire.Content = message.Content
		}
		if len(message.Images) != 0 {
			if err := protocol.ValidateMessageImages(req.Messages, i); err != nil {
				return chatRequest{}, fmt.Errorf("message %d: %w", i, err)
			}
			if message.Role == "tool" {
				toolImages = appendImageParts(toolImages, protocol.ToolImageMessage(message.Name, message.ToolCallID, message.Images))
			} else {
				wire.Content = appendImageParts(make([]contentPart, 0, len(message.Images)+1), message)
			}
		}
		for _, call := range message.ToolCalls {
			args := wireArguments(call.Arguments)
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			wire.ToolCalls = append(wire.ToolCalls, wireToolCall{
				ID: call.ID, Type: "function",
				Function: wireFunction{Name: call.Name, Arguments: args},
			})
		}
		if echo == echoReasoningContent && message.Role == "assistant" && i >= turnStart && i < len(req.Echo) && req.Echo[i].Kind() == echoReasoningContent {
			wire.ReasoningContent = string(req.Echo[i].Data())
		}
		messages = append(messages, wire)
		// Chat Completions requires every result before the next user row.
		// Keep this projection wire-only so the original Echo indexes still apply.
		if len(toolImages) != 0 && (i+1 == len(req.Messages) || req.Messages[i+1].Role != "tool") {
			messages = append(messages, wireMessage[any]{Role: "user", Content: toolImages})
			toolImages = nil
		}
	}
	tools := make([]wireTool, 0, len(req.Tools))
	for _, spec := range req.Tools {
		tools = append(tools, wireTool{
			Type:     "function",
			Function: wireToolFunction{Name: spec.Name, Description: spec.Description, Parameters: spec.Parameters},
		})
	}
	var toolChoice any
	if req.ToolChoice != "" {
		toolChoice = req.ToolChoice
	}
	out := chatRequest{
		Model: model, Messages: messages, Tools: tools, ToolChoice: toolChoice,
		Temperature: req.Temperature, MaxTokens: req.MaxTokens, Stream: stream,
		ServiceTier: wireServiceTier(req.ServiceTier),
	}
	applyReasoning(&out, reasoningFormat, req.ReasoningEffort)
	if stream {
		out.StreamOptions = &streamOpts{IncludeUsage: true}
	}
	return out, nil
}

// wireArguments is the text sent as function.arguments. A stored JSON string always
// holds the model's raw text (arguments that were not valid JSON, or were a JSON
// string): the wire carries that text back unchanged instead of its quoted form.
// Any other value, null included, is sent as its JSON text.
func wireArguments(raw json.RawMessage) string {
	if trimmed := bytes.TrimLeft(raw, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return text
		}
	}
	return string(raw)
}

// responseEcho is the Echo of a response's reasoning_content under the echo mode; zero when the mode
// does not echo or the model returned none. Its token size is estimated like the window's (§5).
func responseEcho(echo, reasoning string) protocol.Echo {
	if echo != echoReasoningContent || reasoning == "" {
		return protocol.Echo{}
	}
	raw := []byte(reasoning)
	return protocol.NewEcho(echoReasoningContent, raw, window.EstimateBytes(raw))
}

func (r chatResponse) toProtocol(echo string) (protocol.ProviderResponse, error) {
	if len(r.Choices) == 0 {
		return protocol.ProviderResponse{}, errors.New("provider response contained no choices")
	}
	if err := finishError(r.Choices[0].FinishReason); err != nil {
		return protocol.ProviderResponse{}, err
	}
	message, err := r.Choices[0].Message.toProtocol(r.Choices[0].FinishReason, &r.Usage)
	if err != nil {
		return protocol.ProviderResponse{}, err
	}
	summary := r.Usage.Summary()
	meta := &protocol.ResponseMeta{
		Model:                     strings.TrimSpace(r.Model),
		ResponseIDSHA256:          hashResponseID(r.ID),
		RawFinishReason:           r.Choices[0].FinishReason,
		Termination:               protocol.TerminationNonStreaming,
		DrainStatus:               protocol.DrainStatusNotApplicable,
		ProviderInlineCostHintUSD: summary.InlineCostHintUSD,
	}
	for _, code := range summary.Diagnostics {
		meta.AppendDiagnostic(code)
	}
	return protocol.ProviderResponse{
		Message:      message,
		FinishReason: r.Choices[0].FinishReason,
		Usage:        summary.Usage,
		Meta:         meta,
		Echo:         responseEcho(echo, r.Choices[0].Message.ReasoningContent),
	}, nil
}

func (m responseMessage) toProtocol(finish string, usage *wireUsage) (protocol.Message, error) {
	out := protocol.Message{Role: m.Role, Content: m.Content, Name: m.Name, ToolCallID: m.ToolCallID}
	for _, call := range m.ToolCalls {
		if strings.TrimSpace(call.Function.Name) == "" {
			u := usage.Usage()
			return protocol.Message{}, &malformedError{
				err:               errors.New("provider returned tool call without a function name"),
				diagnostic:        protocol.DiagnosticMalformedToolCallMissingName,
				rejectedToolUsage: &u,
			}
		}
		args := json.RawMessage(strings.TrimSpace(call.Function.Arguments))
		if len(args) == 0 {
			args = protocol.MissingArguments(finish)
		}
		out.ToolCalls = append(out.ToolCalls, protocol.ToolCall{
			ID: call.ID, Name: call.Function.Name, Arguments: args,
		})
	}
	return out, nil
}

type streamBuilder struct {
	content      strings.Builder
	reasoning    strings.Builder
	toolCalls    map[int]*partialToolCall
	finishReason string
	// finished is set by the first non-empty finish_reason: the response is complete.
	finished            bool
	usage               wireUsage
	model               string
	responseID          string
	conflictingModel    bool
	conflictingID       bool
	maxBytes            int64
	usedBytes           int64
	observedOutputBytes int64
}

type partialToolCall struct {
	id        string
	name      strings.Builder
	arguments strings.Builder
}

func (b *streamBuilder) apply(event streamResponse) error {
	if event.Error != nil {
		return &streamError{streamErrorPayload: *event.Error}
	}
	if model := strings.TrimSpace(event.Model); model != "" {
		if b.model == "" {
			b.model = model
		} else if b.model != model {
			b.conflictingModel = true
			return &malformedError{
				err:        errors.New("provider stream response model changed mid-stream"),
				diagnostic: protocol.DiagnosticConflictingResponseModel,
			}
		}
	}
	if id := strings.TrimSpace(event.ID); id != "" {
		if b.responseID == "" {
			b.responseID = id
		} else if b.responseID != id {
			b.conflictingID = true
			return &malformedError{
				err:        errors.New("provider stream response id changed mid-stream"),
				diagnostic: protocol.DiagnosticConflictingResponseID,
			}
		}
	}
	if b.finished && len(event.Choices) > 0 {
		return &malformedError{
			err:        errors.New("provider streamed non-empty choices after finish_reason"),
			diagnostic: protocol.DiagnosticPostFinishNonEmptyChoices,
		}
	}
	if event.Usage != nil {
		b.usage.Update(*event.Usage)
	}
	for _, choice := range event.Choices {
		if b.finished {
			return &malformedError{
				err:        errors.New("provider streamed additional choice after finish_reason"),
				diagnostic: protocol.DiagnosticPostFinishNonEmptyChoices,
			}
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			if err := finishError(*choice.FinishReason); err != nil {
				return err
			}
			b.finishReason = *choice.FinishReason
			b.finished = true
		}
		if choice.Delta.Content != "" {
			if err := b.reserve(len(choice.Delta.Content)); err != nil {
				return err
			}
			b.content.WriteString(choice.Delta.Content)
			b.observedOutputBytes += int64(len(choice.Delta.Content))
		}
		if choice.Delta.ReasoningContent != "" {
			if err := b.reserve(len(choice.Delta.ReasoningContent)); err != nil {
				return err
			}
			b.reasoning.WriteString(choice.Delta.ReasoningContent)
			b.observedOutputBytes += int64(len(choice.Delta.ReasoningContent))
		}
		for _, call := range choice.Delta.ToolCalls {
			if call.Index < 0 {
				return &malformedError{
					err:        fmt.Errorf("provider streamed negative tool call index %d", call.Index),
					diagnostic: protocol.DiagnosticMalformedToolCallDelta,
				}
			}
			if b.toolCalls == nil {
				b.toolCalls = map[int]*partialToolCall{}
			}
			partial := b.toolCalls[call.Index]
			if partial == nil {
				partial = &partialToolCall{}
				b.toolCalls[call.Index] = partial
			}
			if call.ID != "" {
				if err := b.reserve(len(call.ID)); err != nil {
					return err
				}
				partial.id = call.ID
			}
			if call.Function.Name != "" {
				if err := b.reserve(len(call.Function.Name)); err != nil {
					return err
				}
				partial.name.WriteString(call.Function.Name)
			}
			if call.Function.Arguments != "" {
				if err := b.reserve(len(call.Function.Arguments)); err != nil {
					return err
				}
				partial.arguments.WriteString(call.Function.Arguments)
				b.observedOutputBytes += int64(len(call.Function.Arguments))
			}
		}
	}
	return nil
}

func (b *streamBuilder) reserve(size int) error {
	b.usedBytes += int64(size)
	if b.usedBytes > b.maxBytes {
		return fmt.Errorf("provider assembled response exceeded %d bytes", b.maxBytes)
	}
	return nil
}

func (b *streamBuilder) result(echo, termination, drainStatus string, extraDiags ...string) (protocol.ProviderResponse, error) {
	message := protocol.Message{Role: "assistant", Content: b.content.String()}
	if len(b.toolCalls) > 0 {
		indexes := make([]int, 0, len(b.toolCalls))
		for index := range b.toolCalls {
			indexes = append(indexes, index)
		}
		sort.Ints(indexes)
		for _, index := range indexes {
			partial := b.toolCalls[index]
			name := partial.name.String()
			if strings.TrimSpace(name) == "" {
				usage := b.usage.Usage()
				return protocol.ProviderResponse{}, &malformedError{
					err:               errors.New("provider streamed tool call without a function name"),
					diagnostic:        protocol.DiagnosticMalformedToolCallMissingName,
					rejectedToolUsage: &usage,
				}
			}
			args := json.RawMessage(partial.arguments.String())
			if len(bytes.TrimSpace(args)) == 0 {
				args = protocol.MissingArguments(b.finishReason)
			}
			message.ToolCalls = append(message.ToolCalls, protocol.ToolCall{
				ID: partial.id, Name: name, Arguments: args,
			})
		}
	}
	summary := b.usage.Summary()
	meta := &protocol.ResponseMeta{
		Model:                     b.model,
		ResponseIDSHA256:          hashResponseID(b.responseID),
		RawFinishReason:           b.finishReason,
		Termination:               termination,
		DrainStatus:               drainStatus,
		ProviderInlineCostHintUSD: summary.InlineCostHintUSD,
	}
	if b.conflictingModel {
		meta.AppendDiagnostic(protocol.DiagnosticConflictingResponseModel)
	}
	if b.conflictingID {
		meta.AppendDiagnostic(protocol.DiagnosticConflictingResponseID)
	}
	for _, code := range summary.Diagnostics {
		meta.AppendDiagnostic(code)
	}
	for _, code := range extraDiags {
		meta.AppendDiagnostic(code)
	}
	return protocol.ProviderResponse{
		Message:      message,
		FinishReason: b.finishReason,
		Usage:        summary.Usage,
		Meta:         meta,
		Echo:         responseEcho(echo, b.reasoning.String()),
	}, nil
}

// EffortEncoding reports the wire semantics of a configured format without creating a client.
func EffortEncoding(format, level string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case config.ReasoningObject:
		if config.Effort(level) == config.EffortNone {
			return "off"
		}
		if config.Effort(level).IsLevel() {
			return "named:" + level
		}
	case config.ReasoningEffortField:
		if config.Effort(level) != config.EffortNone && config.Effort(level).IsLevel() {
			return "named:" + level
		}
	case config.ReasoningDeepSeek:
		switch config.Effort(level) {
		case config.EffortNone:
			return "off"
		case config.EffortLow, config.EffortHigh, config.EffortMax:
			return "named:" + level
		}
	}
	return ""
}

// EffortEncoding reports how this client's wire carries a reasoning effort level; "" means unsupported.
func (c *Client) EffortEncoding(level string) string {
	return EffortEncoding(c.reasoningFormat, strings.ToLower(strings.TrimSpace(level)))
}

func applyReasoning(out *chatRequest, format, effort string) {
	effort = strings.ToLower(strings.TrimSpace(effort))
	if EffortEncoding(format, effort) == "" {
		return
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case config.ReasoningObject:
		out.Reasoning = &reasoningOptions{Effort: effort}
	case config.ReasoningEffortField:
		out.ReasoningEffort = effort
	case config.ReasoningDeepSeek:
		out.ReasoningEffort = effort
		if config.Effort(effort) == config.EffortNone {
			out.Thinking = &thinkingOptions{Type: "disabled"}
			return
		}
		out.Thinking = &thinkingOptions{Type: "enabled"}
	}
}

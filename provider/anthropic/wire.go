// Package anthropic is the Anthropic Messages wire adapter: it converts protocol requests to
// Messages API requests (top-level system, alternating user/assistant messages, tool_use and
// tool_result content blocks), reads streamed and non-streamed responses, and classifies failures
// into protocol error classes.
//
// Extended thinking is run memory (design §4.6): thinking and redacted_thinking blocks the model
// returned travel back as an opaque protocol.Echo and are put on the wire again, byte for byte,
// only for the assistant rows of the current turn the same model produced. They are never logged,
// summarized or persisted; see docs/go-provider.md.
//
// Mapping notes, kept honest to what the protocol carries:
//   - max_tokens is required by the API, so the adapter always sends one: the request's MaxTokens,
//     else the model's resolved output limit (config.DefaultOutput when unconfigured).
//   - reasoning is encoded by the model's reasoning.format (config.ResolvedModel.ReasoningFormat),
//     because thinking mode is a property of the model, not of a family of models.
//   - format "" (the package default, also what a model that declares no format resolves to) is the
//     budget encoding: reasoning effort maps to the thinking parameter. none or empty omits it;
//     minimal and low, medium, high, xhigh and max map to budgets of 1024, 4096, 8192, 12288 and
//     16384 tokens. The request's max_tokens must hold the budget plus 1024 output tokens: an
//     insufficient max_tokens is refused as a bad_request before anything is sent, never clamped
//     or silently run without thinking, and max_tokens is never raised. While thinking is on the
//     adapter omits temperature (the API allows only 1) and downgrades tool_choice to auto (the
//     API allows only auto or none).
//   - format "adaptive" is adaptive thinking, for models that refuse the budget encoding: low,
//     medium, high, xhigh and max become output_config.effort with thinking type adaptive; none,
//     an empty effort or an unknown level (minimal) send neither parameter, so the model decides
//     how much to think.
//     These models refuse a non-default temperature even without a level and refuse disabled
//     thinking, so temperature is always omitted and tool_choice is always downgraded to auto.
//   - any other format is refused before a request is sent: a format this adapter does not
//     implement would otherwise be silently ignored, sending a request the model rejects.
//   - a protocol tool row has no success flag, so tool_result omits is_error rather than guessing.
//     Its content is the result text or, for live MCP attachments, nested text and image blocks.
package anthropic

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

// echoThinking is the Echo kind that carries thinking blocks; its data is the JSON array of
// thinking/redacted_thinking blocks exactly as the API returned them.
const echoThinking = "anthropic-thinking"

// defaultAnthropicVersion is sent as anthropic-version unless the provider's configured headers
// override it.
const defaultAnthropicVersion = "2023-06-01"

// thinkingOutputReserve is the output a budget request keeps beyond its thinking budget.
const thinkingOutputReserve = 1024

// thinkingBudgets maps the levels the legacy budget encoding can carry faithfully to thinking budget tokens.
// minimal, xhigh and max have no budget here: they are refused rather than mapped to another level's budget.
var thinkingBudgets = map[string]int{
	"low":    1024,
	"medium": 4096,
	"high":   8192,
}

type messagesRequest struct {
	Model        string          `json:"model"`
	MaxTokens    int             `json:"max_tokens"`
	System       json.RawMessage `json:"system,omitempty"`
	Messages     []wireMessage   `json:"messages"`
	Tools        []wireTool      `json:"tools,omitempty"`
	ToolChoice   json.RawMessage `json:"tool_choice,omitempty"`
	Temperature  *float64        `json:"temperature,omitempty"`
	Thinking     *thinkingConfig `json:"thinking,omitempty"`
	OutputConfig *outputConfig   `json:"output_config,omitempty"`
	Speed        string          `json:"speed,omitempty"`
	Stream       bool            `json:"stream,omitempty"`
}

type wireMessage struct {
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}

type wireTool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description,omitempty"`
	InputSchema  map[string]any `json:"input_schema"`
	CacheControl *cacheControl  `json:"cache_control,omitempty"`
}

// thinkingConfig is the thinking parameter: budget_tokens for the budget encoding (type enabled),
// nothing else for adaptive thinking (type adaptive).
type thinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

// outputConfig carries the effort level of adaptive thinking.
type outputConfig struct {
	Effort string `json:"effort"`
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type imageBlock struct {
	Type   string      `json:"type"`
	Source imageSource `json:"source"`
}

type imageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type toolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type toolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   any    `json:"content,omitempty"`
}

type systemBlock struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

func userBlocks(message protocol.Message) []json.RawMessage {
	blocks := make([]json.RawMessage, 0, len(message.Images)+1)
	if message.Content != "" {
		blocks = append(blocks, mustJSON(textBlock{Type: "text", Text: message.Content}))
	}
	for _, image := range message.Images {
		blocks = append(blocks, mustJSON(imageBlock{
			Type: "image", Source: imageSource{Type: "base64", MediaType: image.MIMEType, Data: image.Data},
		}))
	}
	return blocks
}

// requestFromProtocol builds the Messages API request. defaultMaxTokens is the max_tokens sent
// when the request carries none; reasoningFormat is the model's reasoning.format ("" is the package
// default, the budget encoding).
func requestFromProtocol(model string, req protocol.ProviderRequest, stream bool, defaultMaxTokens int, reasoningFormat string) (messagesRequest, error) {
	if len(req.Messages) == 0 {
		return messagesRequest{}, &badRequestError{err: errors.New("request has no messages"), preSend: true}
	}
	format, err := normalizeReasoningFormat(reasoningFormat)
	if err != nil {
		return messagesRequest{}, err
	}
	if level := strings.ToLower(strings.TrimSpace(req.ReasoningEffort)); level != "" && EffortEncoding(format, level) == "" {
		return messagesRequest{}, &badRequestError{err: fmt.Errorf("reasoning effort %q is not supported by this wire encoding", level), preSend: true}
	}
	var system []string
	type merged struct {
		role   string
		blocks []json.RawMessage
	}
	var conversation []merged
	add := func(role string, blocks []json.RawMessage) {
		if len(blocks) == 0 {
			return
		}
		if n := len(conversation); n > 0 && conversation[n-1].role == role {
			conversation[n-1].blocks = append(conversation[n-1].blocks, blocks...)
			return
		}
		conversation = append(conversation, merged{role: role, blocks: blocks})
	}
	for i, message := range req.Messages {
		if len(message.Images) != 0 {
			if err := protocol.ValidateMessageImages(req.Messages, i); err != nil {
				return messagesRequest{}, &badRequestError{err: fmt.Errorf("message %d: %w", i, err), preSend: true}
			}
		}
		switch message.Role {
		case "system":
			system = append(system, message.Content)
		case "user":
			add("user", userBlocks(message))
		case "tool":
			// Keep images inside their own result, with all tool_results first in the user turn.
			result := toolResultBlock{Type: "tool_result", ToolUseID: message.ToolCallID}
			if len(message.Images) != 0 {
				result.Content = userBlocks(message)
			} else if message.Content != "" {
				result.Content = message.Content
			}
			add("user", []json.RawMessage{mustJSON(result)})
		case "assistant":
			blocks, err := assistantBlocks(message, echoAt(req.Echo, i))
			if err != nil {
				return messagesRequest{}, err
			}
			add("assistant", blocks)
		default:
			return messagesRequest{}, &badRequestError{err: fmt.Errorf("message %d has role %q, want system, user, assistant or tool", i, message.Role), preSend: true}
		}
	}
	if len(conversation) == 0 {
		return messagesRequest{}, &badRequestError{err: errors.New("request has only system messages"), preSend: true}
	}
	if conversation[0].role != "user" {
		return messagesRequest{}, &badRequestError{err: fmt.Errorf("the first message is a %s message: the API requires the conversation to start with a user message", conversation[0].role), preSend: true}
	}
	messages := make([]wireMessage, len(conversation))
	for i, m := range conversation {
		messages[i] = wireMessage{Role: m.role, Content: m.blocks}
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	if maxTokens <= 0 {
		// The documented default: a hand-built Config with no MaxTokensDefault still sends a
		// legal request.
		maxTokens = config.DefaultOutput
	}
	out := messagesRequest{
		Model:     model,
		MaxTokens: maxTokens,
		Messages:  messages,
	}
	if req.ServiceTier == "priority" {
		out.Speed = "fast"
	}
	if len(system) == 1 {
		out.System = mustJSON(system[0])
	} else if len(system) > 1 {
		blocks := make([]systemBlock, len(system))
		for i, text := range system {
			blocks[i] = systemBlock{Type: "text", Text: text}
		}
		out.System = mustJSON(blocks)
	}
	for _, spec := range req.Tools {
		schema := spec.Parameters
		if schema == nil {
			schema = map[string]any{}
		}
		out.Tools = append(out.Tools, wireTool{Name: spec.Name, Description: spec.Description, InputSchema: schema})
	}
	toolChoice, choiceName, err := wireToolChoice(req.ToolChoice)
	if err != nil {
		return messagesRequest{}, err
	}
	temperature := req.Temperature
	// A forced choice is downgraded to auto while the model thinks: the API allows only auto or
	// none then.
	downgradeChoice := func() {
		if choiceName == "any" {
			toolChoice = mustJSON(struct {
				Type string `json:"type"`
			}{Type: "auto"})
		}
	}
	switch format {
	case config.ReasoningAdaptive:
		// Adaptive thinking: the model decides how much to think, and a level the run asks for is
		// sent as output_config.effort. Every model that requires adaptive thinking refuses a
		// non-default temperature, with or without a level, so temperature is always dropped; and
		// no level (none, or no effort at all) sends neither parameter, leaving the decision to the
		// model.
		out.Thinking, out.OutputConfig = adaptiveThinking(req.ReasoningEffort)
		temperature = nil
		// An adaptive model may think on its own, so the API's restriction applies whether or not a
		// level is sent.
		downgradeChoice()
	default: // the budget encoding, the package default
		budget, err := thinkingBudget(req.ReasoningEffort, maxTokens)
		if err != nil {
			return messagesRequest{}, err
		}
		if budget > 0 {
			out.Thinking = &thinkingConfig{Type: "enabled", BudgetTokens: budget}
			// The API allows only temperature 1 while thinking; the request's temperature is
			// dropped instead of silently sending a value that would be refused.
			temperature = nil
			downgradeChoice()
		} else if strings.EqualFold(strings.TrimSpace(req.ReasoningEffort), "none") {
			out.Thinking = &thinkingConfig{Type: "disabled"}
		}
	}
	out.ToolChoice = toolChoice
	out.Temperature = temperature
	out.Stream = stream
	return out, nil
}

// assistantBlocks converts one assistant message: the turn's thinking echo first, byte for byte,
// then the text, then one tool_use block per call.
func assistantBlocks(message protocol.Message, echo protocol.Echo) ([]json.RawMessage, error) {
	var blocks []json.RawMessage
	if echo.Kind() == echoThinking {
		var echoed []json.RawMessage
		if err := json.Unmarshal(echo.Data(), &echoed); err != nil || len(echoed) == 0 {
			return nil, &badRequestError{err: errors.New("the assistant message's thinking echo is not a block array"), preSend: true}
		}
		blocks = append(blocks, echoed...)
	}
	if message.Content != "" {
		blocks = append(blocks, mustJSON(textBlock{Type: "text", Text: message.Content}))
	}
	for _, call := range message.ToolCalls {
		blocks = append(blocks, mustJSON(toolUseBlock{Type: "tool_use", ID: call.ID, Name: call.Name, Input: toolInput(call.Arguments)}))
	}
	return blocks, nil
}

// toolInput is the tool_use input object. Stored arguments that are not a JSON object (a JSON
// string holding the model's raw text, a number, null) become {}: the API requires an object, the
// following tool_result reports the rejected call, and nothing is guessed.
func toolInput(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage("{}")
	}
	var object map[string]any
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return json.RawMessage("{}")
	}
	return trimmed
}

// wireToolChoice maps the protocol tool choice. "" and "none" send no tool_choice (the API has no
// none type; the runtime only sends auto).
func wireToolChoice(choice string) (json.RawMessage, string, error) {
	switch strings.ToLower(strings.TrimSpace(choice)) {
	case "", "none":
		return nil, "", nil
	case "auto":
		return mustJSON(struct {
			Type string `json:"type"`
		}{Type: "auto"}), "auto", nil
	case "required", "any":
		return mustJSON(struct {
			Type string `json:"type"`
		}{Type: "any"}), "any", nil
	default:
		return nil, "", &badRequestError{err: fmt.Errorf("tool choice %q is not one of auto, required, none", choice), preSend: true}
	}
}

// normalizeReasoningFormat maps a model's reasoning.format to the encoding this adapter sends:
// "" (the package default) is the budget encoding, config.ReasoningAdaptive is adaptive thinking.
// Any other value is refused. A format this adapter does not implement (the openai-compatible
// ones) must not be silently ignored: that is how a model requiring adaptive thinking kept getting
// budget requests and answered HTTP 400.
func normalizeReasoningFormat(format string) (string, error) {
	switch format = strings.ToLower(strings.TrimSpace(format)); format {
	case "", config.ReasoningAdaptive:
		return format, nil
	default:
		return "", &badRequestError{
			err: fmt.Errorf("reasoning format %q is not one the anthropic-messages adapter implements (accepted: \"\" and %q)",
				format, config.ReasoningAdaptive),
			preSend: true,
		}
	}
}

// EffortEncoding reports the wire semantics of a configured format without creating a client.
func EffortEncoding(format, level string) string {
	if format == config.ReasoningAdaptive {
		switch level {
		case "low", "medium", "high", "xhigh", "max":
			return "named:" + level
		}
		return ""
	}
	if level == "none" {
		return "off"
	}
	if n, ok := thinkingBudgets[level]; ok {
		return fmt.Sprintf("budget:%d", n)
	}
	return ""
}

// EffortEncoding is the semantic key this adapter's format carries for a reasoning level; "" means unsupported.
func (c *Client) EffortEncoding(level string) string {
	format, err := normalizeReasoningFormat(c.reasoningFormat)
	if err != nil {
		return ""
	}
	return EffortEncoding(format, strings.ToLower(strings.TrimSpace(level)))
}

// adaptiveThinking maps a reasoning effort to the adaptive thinking parameters: low, medium, high,
// xhigh and max become output_config.effort. Only an empty effort sends neither parameter, leaving the
// model's native default; an explicit level the adapter does not carry is refused before this point.
func adaptiveThinking(effort string) (*thinkingConfig, *outputConfig) {
	switch effort = strings.ToLower(strings.TrimSpace(effort)); effort {
	case "low", "medium", "high", "xhigh", "max":
		return &thinkingConfig{Type: "adaptive"}, &outputConfig{Effort: effort}
	default:
		return nil, nil
	}
}

// MinimumOutputForEffort is the max_tokens a budget request at effort needs: the budget plus the output
// reserve, or one token when no thinking is sent. An adaptive model and an unknown level need none that
// can be stated, so they are not known.
func (c *Client) MinimumOutputForEffort(effort string) (int, bool) {
	if format, err := normalizeReasoningFormat(c.reasoningFormat); err != nil || format != "" {
		return 0, false
	}
	level := strings.ToLower(strings.TrimSpace(effort))
	if level == "" || level == "none" {
		return 1, true
	}
	budget, ok := thinkingBudgets[level]
	if !ok {
		return 0, false
	}
	return budget + thinkingOutputReserve, true
}

// thinkingBudget maps a reasoning effort to a thinking budget within maxTokens. An effort that asks for
// no thinking gives 0. An unknown effort, or a max_tokens that cannot hold the budget plus 1024 output
// tokens, is a bad request: the budget is never clamped and max_tokens is never raised.
func thinkingBudget(effort string, maxTokens int) (int, error) {
	level := strings.ToLower(strings.TrimSpace(effort))
	if level == "" || level == "none" {
		return 0, nil
	}
	budget, ok := thinkingBudgets[level]
	if !ok {
		return 0, &badRequestError{err: fmt.Errorf("unsupported budget thinking effort %q", level), preSend: true}
	}
	if maxTokens < budget+thinkingOutputReserve {
		return 0, &badRequestError{err: fmt.Errorf("effort %s needs %d thinking tokens plus %d output tokens; max_tokens is %d: lower effort or configure sufficient output capacity", level, budget, thinkingOutputReserve, maxTokens), preSend: true}
	}
	return budget, nil
}

func echoAt(echo []protocol.Echo, i int) protocol.Echo {
	if i < len(echo) {
		return echo[i]
	}
	return protocol.Echo{}
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic("anthropic wire: marshal: " + err.Error())
	}
	return raw
}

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

// messagesResponse is one non-streamed response. Content stays raw so thinking blocks can be
// echoed back byte for byte.
type messagesResponse struct {
	ID         string            `json:"id"`
	Model      string            `json:"model"`
	Content    []json.RawMessage `json:"content"`
	StopReason string            `json:"stop_reason"`
	Usage      responseUsage     `json:"usage"`
}

type responseUsage wireusage.Anthropic

func (u responseUsage) toProtocol() protocol.Usage {
	return wireusage.Anthropic(u).Usage()
}

func (u responseUsage) summary() wireusage.Result {
	return wireusage.Anthropic(u).Summary()
}

func (u *responseUsage) update(v responseUsage) {
	(*wireusage.Anthropic)(u).Update(wireusage.Anthropic(v))
}

// responseToProtocol converts one response: text blocks concatenate, tool_use blocks become tool
// calls, thinking blocks become the response's Echo.
func responseToProtocol(resp messagesResponse) (protocol.ProviderResponse, error) {
	if err := stopError(resp.StopReason); err != nil {
		return protocol.ProviderResponse{}, err
	}
	finish := mapStopReason(resp.StopReason)
	message := protocol.Message{Role: "assistant"}
	var text strings.Builder
	var thinking []json.RawMessage
	for _, raw := range resp.Content {
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return protocol.ProviderResponse{}, err
		}
		switch head.Type {
		case "text":
			var block textBlock
			if err := json.Unmarshal(raw, &block); err != nil {
				return protocol.ProviderResponse{}, err
			}
			text.WriteString(block.Text)
		case "tool_use":
			var block toolUseBlock
			if err := json.Unmarshal(raw, &block); err != nil {
				return protocol.ProviderResponse{}, err
			}
			if strings.TrimSpace(block.Name) == "" {
				usage := resp.Usage.toProtocol()
				return protocol.ProviderResponse{}, &malformedError{
					err:               errors.New("provider returned a tool_use block without a name"),
					diagnostic:        protocol.DiagnosticMalformedToolCallMissingName,
					rejectedToolUsage: &usage,
				}
			}
			input := bytes.TrimSpace(block.Input)
			if len(input) == 0 {
				input = protocol.MissingArguments(finish)
			}
			message.ToolCalls = append(message.ToolCalls, protocol.ToolCall{ID: block.ID, Name: block.Name, Arguments: input})
		case "thinking", "redacted_thinking":
			thinking = append(thinking, raw)
		}
	}
	message.Content = text.String()
	summary := resp.Usage.summary()
	meta := &protocol.ResponseMeta{
		Model:                     strings.TrimSpace(resp.Model),
		ResponseIDSHA256:          hashResponseID(resp.ID),
		RawFinishReason:           resp.StopReason,
		Termination:               protocol.TerminationNonStreaming,
		DrainStatus:               protocol.DrainStatusNotApplicable,
		ProviderInlineCostHintUSD: summary.InlineCostHintUSD,
	}
	for _, code := range summary.Diagnostics {
		meta.AppendDiagnostic(code)
	}
	return protocol.ProviderResponse{
		Message:      message,
		FinishReason: finish,
		Usage:        summary.Usage,
		Meta:         meta,
		Echo:         thinkingEcho(thinking),
	}, nil
}

// stopError reports a stop reason after which the reply is not one: "refusal" is a safety classifier
// that declined the reply, possibly after part of it streamed. A retry of the same request would meet
// it again, so it is a bad request; the content and tool calls are never returned.
func stopError(reason string) error {
	if reason == "refusal" {
		return &badRequestError{err: fmt.Errorf("provider withheld the reply (stop_reason %s)", reason)}
	}
	return nil
}

// mapStopReason maps an API stop reason onto the finish reasons the runtime records.
// model_context_window_exceeded is a reply cut at the context window ("treat the response as
// truncated"), so it is a length finish like max_tokens.
func mapStopReason(reason string) string {
	switch reason {
	case "end_turn", "stop_sequence":
		return "stop"
	case "tool_use":
		return "tool_calls"
	case "max_tokens", "model_context_window_exceeded":
		return protocol.FinishLength
	case "":
		return ""
	default:
		return strings.ToLower(reason)
	}
}

// thinkingEcho wraps the raw thinking blocks as the response's Echo. The token size is estimated
// like the openai adapter's, from the bytes on the wire.
func thinkingEcho(blocks []json.RawMessage) protocol.Echo {
	if len(blocks) == 0 {
		return protocol.Echo{}
	}
	raw := mustJSON(blocks)
	return protocol.NewEcho(echoThinking, raw, window.EstimateBytes(raw))
}

// streamEvent is one decoded SSE event. Delta stays raw: it is a content delta for
// content_block_delta and a stop-reason delta for message_delta.
type streamEvent struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Model string `json:"model"`
	// Message carries the metadata and usage of message_start.
	Message *struct {
		ID    string        `json:"id"`
		Model string        `json:"model"`
		Usage responseUsage `json:"usage"`
	} `json:"message"`
	Index        int             `json:"index"`
	ContentBlock json.RawMessage `json:"content_block"`
	Delta        json.RawMessage `json:"delta"`
	// Gateways may send the last cumulative usage separately from the stop reason.
	Usage *responseUsage `json:"usage"`
	// Error is the payload of an error event.
	Error *wireError `json:"error"`
}

type wireError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type deltaEvent struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	Thinking  string `json:"thinking"`
	Signature string `json:"signature"`
	// PartialJSON is the fragment of a tool_use input.
	PartialJSON string `json:"partial_json"`
}

type streamBlock struct {
	kind string // text, tool_use, thinking, redacted_thinking
	id   string
	name string
	data string

	text         strings.Builder
	input        strings.Builder
	thinking     strings.Builder
	signature    strings.Builder
	hasSigned    bool
	initialInput bool
	stopped      bool
	emitted      int
}

type streamBuilder struct {
	onDelta             func(protocol.StreamDelta)
	nextBlock           int
	blocks              map[int]*streamBlock
	stopReason          string
	usage               responseUsage
	model               string
	responseID          string
	conflictingModel    bool
	conflictingID       bool
	maxBytes            int64
	usedBytes           int64
	observedOutputBytes int64
}

func (b *streamBuilder) block(index int) *streamBlock {
	if b.blocks == nil {
		b.blocks = map[int]*streamBlock{}
	}
	block := b.blocks[index]
	if block == nil {
		block = &streamBlock{}
		b.blocks[index] = block
	}
	return block
}

func (b *streamBuilder) reserve(size int) error {
	b.usedBytes += int64(size)
	if b.usedBytes > b.maxBytes {
		return fmt.Errorf("provider assembled response exceeded %d bytes", b.maxBytes)
	}
	return nil
}

func (b *streamBuilder) recordIdentity(model, id string) error {
	if m := strings.TrimSpace(model); m != "" {
		if b.model == "" {
			b.model = m
		} else if b.model != m {
			b.conflictingModel = true
			return &malformedError{
				err:        errors.New("provider stream response model changed mid-stream"),
				diagnostic: protocol.DiagnosticConflictingResponseModel,
			}
		}
	}
	if rid := strings.TrimSpace(id); rid != "" {
		if b.responseID == "" {
			b.responseID = rid
		} else if b.responseID != rid {
			b.conflictingID = true
			return &malformedError{
				err:        errors.New("provider stream response id changed mid-stream"),
				diagnostic: protocol.DiagnosticConflictingResponseID,
			}
		}
	}
	return nil
}

// apply folds one event into the response under construction.
func (b *streamBuilder) apply(event streamEvent) error {
	if event.Type == "error" {
		if event.Error == nil {
			return &streamError{errType: "invalid_request_error", message: "the stream failed without an error payload"}
		}
		return &streamError{errType: event.Error.Type, message: event.Error.Message}
	}
	if event.Message != nil {
		if err := b.recordIdentity(event.Message.Model, event.Message.ID); err != nil {
			return err
		}
	}
	if err := b.recordIdentity(event.Model, event.ID); err != nil {
		return err
	}
	switch event.Type {
	case "message_start":
		if event.Message != nil {
			b.usage.update(event.Message.Usage)
		}
	case "content_block_start":
		if event.Index < 0 {
			return &malformedError{
				err:        fmt.Errorf("provider streamed negative content block index %d", event.Index),
				diagnostic: protocol.DiagnosticMalformedToolCallDelta,
			}
		}
		block := b.block(event.Index)
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(event.ContentBlock, &head); err != nil {
			return err
		}
		// Some streams repeat an empty text start as a heartbeat. It may
		// neither replace a different block type nor restart consumed text.
		if block.kind != "" && (block.kind != "text" || head.Type != "text" || block.stopped || block.text.Len() != 0) {
			return fmt.Errorf("provider restarted content block index %d", event.Index)
		}
		block.kind = head.Type
		switch head.Type {
		case "text", "thinking":
			// Usually empty, but some gateways include the first fragment in the start.
			var start deltaEvent
			if err := json.Unmarshal(event.ContentBlock, &start); err != nil {
				return err
			}
			if head.Type == "text" {
				if err := b.appendOutput(&block.text, start.Text); err != nil {
					return err
				}
			} else {
				if err := b.appendOutput(&block.thinking, start.Thinking); err != nil {
					return err
				}
				if err := b.reserve(len(start.Signature)); err != nil {
					return err
				}
				block.signature.WriteString(start.Signature)
			}
		case "tool_use":
			var start toolUseBlock
			if err := json.Unmarshal(event.ContentBlock, &start); err != nil {
				return err
			}
			block.id, block.name = start.ID, start.Name
			if err := b.reserve(len(start.ID) + len(start.Name)); err != nil {
				return err
			}
			// The standard start carries {} as a placeholder. Some gateways send
			// the entire input here instead of subsequent input_json_delta events.
			input := bytes.TrimSpace(start.Input)
			if len(input) != 0 && !bytes.Equal(input, []byte("null")) && !(input[0] == '{' && len(bytes.TrimSpace(input[1:len(input)-1])) == 0) {
				if err := b.appendOutput(&block.input, string(input)); err != nil {
					return err
				}
				block.initialInput = true
			}
		case "redacted_thinking":
			var start struct {
				Data string `json:"data"`
			}
			if err := json.Unmarshal(event.ContentBlock, &start); err != nil {
				return err
			}
			block.data = start.Data
			if err := b.reserve(len(start.Data)); err != nil {
				return err
			}
		}
	case "content_block_delta":
		if event.Index < 0 {
			return &malformedError{
				err:        fmt.Errorf("provider streamed negative content block delta index %d", event.Index),
				diagnostic: protocol.DiagnosticMalformedToolCallDelta,
			}
		}
		var delta deltaEvent
		if len(event.Delta) != 0 {
			if err := json.Unmarshal(event.Delta, &delta); err != nil {
				return err
			}
		}
		if delta.Type == "" {
			break
		}
		if delta.Type == "input_json_delta" {
			existing := b.blocks[event.Index]
			if existing == nil || existing.kind != "tool_use" {
				return &malformedError{
					err:        fmt.Errorf("provider streamed input_json_delta for non-tool_use block index %d", event.Index),
					diagnostic: protocol.DiagnosticMalformedToolCallDelta,
				}
			}
		}
		block := b.block(event.Index)
		if block.stopped {
			return fmt.Errorf("provider streamed delta after content block stop at index %d", event.Index)
		}
		switch delta.Type {
		case "text_delta":
			if err := b.appendOutput(&block.text, delta.Text); err != nil {
				return err
			}
		case "input_json_delta":
			if block.initialInput && delta.PartialJSON != "" {
				return &malformedError{err: errors.New("provider streamed both a complete tool input and input deltas"), diagnostic: protocol.DiagnosticMalformedToolCallDelta}
			}
			if err := b.appendOutput(&block.input, delta.PartialJSON); err != nil {
				return err
			}
		case "thinking_delta":
			if err := b.appendOutput(&block.thinking, delta.Thinking); err != nil {
				return err
			}
		case "signature_delta":
			if err := b.reserve(len(delta.Signature)); err != nil {
				return err
			}
			block.signature.WriteString(delta.Signature)
			block.hasSigned = true
		}
	case "content_block_stop":
		if block := b.blocks[event.Index]; block != nil {
			block.stopped = true
		}
	case "message_delta":
		if len(event.Delta) > 0 {
			var delta struct {
				StopReason string `json:"stop_reason"`
			}
			if err := json.Unmarshal(event.Delta, &delta); err != nil {
				return err
			}
			if delta.StopReason != "" {
				b.stopReason = delta.StopReason
			}
		}
	case "message_stop", "ping":
		// message_stop ends the stream (the reader stops on it); ping is a keepalive.
	default:
		// Unknown event types are ignored: the API adds keepalives and annotations without notice.
	}
	if event.Usage != nil {
		b.usage.update(*event.Usage)
	}
	if b.onDelta != nil && (event.Type == "content_block_start" || event.Type == "content_block_delta") {
		if block := b.blocks[event.Index]; block != nil && block.kind == "tool_use" {
			b.onDelta(protocol.StreamDelta{Tool: block.name, ToolBytes: block.input.Len()})
		}
	}
	if b.onDelta != nil && event.Index == b.nextBlock {
		// A later block may arrive first. Never expose it ahead of a missing or
		// still-growing predecessor, even if the transport interleaves deltas.
		for {
			block := b.blocks[b.nextBlock]
			if block == nil || block.kind == "" {
				break
			}
			block.emit(b.onDelta)
			if !block.stopped && (block.kind == "text" || block.kind == "thinking") {
				break
			}
			b.nextBlock++
		}
	}
	return nil
}

func (b *streamBuilder) appendOutput(dst *strings.Builder, fragment string) error {
	if err := b.reserve(len(fragment)); err != nil {
		return err
	}
	dst.WriteString(fragment)
	b.observedOutputBytes += int64(len(fragment))
	return nil
}

// Only the payload selected by the block type is observable. Signatures,
// redacted blocks and tool input belong exclusively to response assembly.
func (b *streamBlock) emit(send func(protocol.StreamDelta)) {
	switch b.kind {
	case "text":
		if b.emitted < b.text.Len() {
			send(protocol.StreamDelta{Text: b.text.String()[b.emitted:]})
			b.emitted = b.text.Len()
		}
	case "thinking":
		if b.emitted < b.thinking.Len() {
			send(protocol.StreamDelta{Thought: b.thinking.String()[b.emitted:]})
			b.emitted = b.thinking.Len()
		}
	}
}

// result assembles the protocol response from the folded events.
func (b *streamBuilder) result() (protocol.ProviderResponse, error) {
	return b.resultWithMeta(protocol.DrainStatusNotApplicable)
}

func (b *streamBuilder) resultWithMeta(drainStatus string, extraDiags ...string) (protocol.ProviderResponse, error) {
	if err := stopError(b.stopReason); err != nil {
		return protocol.ProviderResponse{}, err
	}
	finish := mapStopReason(b.stopReason)
	indexes := make([]int, 0, len(b.blocks))
	for index := range b.blocks {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	message := protocol.Message{Role: "assistant"}
	var text strings.Builder
	var thinking []json.RawMessage
	for _, index := range indexes {
		block := b.blocks[index]
		switch block.kind {
		case "text":
			text.WriteString(block.text.String())
		case "tool_use":
			if strings.TrimSpace(block.name) == "" {
				usage := b.usage.toProtocol()
				return protocol.ProviderResponse{}, &malformedError{
					err:               errors.New("provider streamed a tool_use block without a name"),
					diagnostic:        protocol.DiagnosticMalformedToolCallMissingName,
					rejectedToolUsage: &usage,
				}
			}
			input := json.RawMessage(strings.TrimSpace(block.input.String()))
			if len(input) == 0 {
				input = protocol.MissingArguments(finish)
			}
			message.ToolCalls = append(message.ToolCalls, protocol.ToolCall{ID: block.id, Name: block.name, Arguments: input})
		case "thinking":
			// Reassembled to the non-streamed shape: the same fields the API sends in one block.
			thinking = append(thinking, mustJSON(struct {
				Type      string `json:"type"`
				Thinking  string `json:"thinking"`
				Signature string `json:"signature,omitempty"`
			}{Type: "thinking", Thinking: block.thinking.String(), Signature: block.signature.String()}))
		case "redacted_thinking":
			thinking = append(thinking, mustJSON(struct {
				Type string `json:"type"`
				Data string `json:"data"`
			}{Type: "redacted_thinking", Data: block.data}))
		}
	}
	message.Content = text.String()
	if b.onDelta != nil {
		// Some gateways omit stop events or use sparse indexes. Only the
		// terminal message makes their remaining block order definitive.
		for _, index := range indexes {
			if index >= b.nextBlock {
				b.blocks[index].emit(b.onDelta)
			}
		}
	}
	summary := b.usage.summary()
	meta := &protocol.ResponseMeta{
		Model:                     b.model,
		ResponseIDSHA256:          hashResponseID(b.responseID),
		RawFinishReason:           b.stopReason,
		Termination:               protocol.TerminationMessageStop,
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
		FinishReason: finish,
		Usage:        summary.Usage,
		Meta:         meta,
		Echo:         thinkingEcho(thinking),
	}, nil
}

// errStreamCut is a stream that ended without message_stop: the connection closed mid-response.
var errStreamCut = errors.New("provider stream ended before message_stop")

// streamError is an error event the API sent mid-stream.
type streamError struct {
	errType    string
	message    string
	diagnostic string
}

func (e *streamError) Error() string {
	if strings.TrimSpace(e.message) == "" {
		return "provider stream error: " + e.errType
	}
	return "provider stream error: " + e.errType + ": " + e.message
}

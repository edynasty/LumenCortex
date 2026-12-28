package openai

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

type responsesRequest struct {
	cacheFields
	Model           string            `json:"model"`
	Store           bool              `json:"store"`
	Stream          bool              `json:"stream"`
	Input           []any             `json:"input"`
	Tools           []responsesTool   `json:"tools,omitempty"`
	ToolChoice      string            `json:"tool_choice,omitempty"`
	Temperature     *float64          `json:"temperature,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
	ServiceTier     string            `json:"service_tier,omitempty"`
	Reasoning       *reasoningOptions `json:"reasoning,omitempty"`
	Include         []string          `json:"include,omitempty"`
}

type responsesTool struct {
	Type string `json:"type"`
	wireToolFunction
	Strict bool `json:"strict"`
}

type responsesMessage struct {
	Type    string          `json:"type"`
	Role    string          `json:"role"`
	Content []responsesPart `json:"content"`
}

type responsesPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type responsesCall struct {
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type responsesResult struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

func (c *Client) marshalResponses(req protocol.ProviderRequest, cache cacheFields) ([]byte, error) {
	out := responsesRequest{
		cacheFields: cache, Model: c.model, Stream: c.stream, Store: false,
		Input: make([]any, 0, len(req.Messages)), ToolChoice: req.ToolChoice,
		Temperature: req.Temperature, MaxOutputTokens: req.MaxTokens,
		ServiceTier: wireServiceTier(req.ServiceTier),
	}
	for _, spec := range req.Tools {
		out.Tools = append(out.Tools, responsesTool{Type: "function", Strict: false,
			wireToolFunction: wireToolFunction{Name: spec.Name, Description: spec.Description, Parameters: spec.Parameters}})
	}
	effort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	if effort != "" {
		out.Reasoning = &reasoningOptions{Effort: effort}
	}
	// A reasoning model can choose its own effort even when none was requested.
	// With store:false an ensuing tool turn needs the opaque state on the wire.
	if effort != "none" && (effort != "" || len(out.Tools) != 0) {
		out.Include = []string{"reasoning.encrypted_content"}
	}
	turnStart := len(req.Messages)
	for turnStart > 0 && !protocol.EndsEcho(req.Messages[turnStart-1]) {
		turnStart--
	}
	var toolImages []responsesPart
	for i, m := range req.Messages {
		if len(m.Images) > 0 {
			if err := protocol.ValidateMessageImages(req.Messages, i); err != nil {
				return nil, fmt.Errorf("message %d: %w", i, err)
			}
		}
		switch m.Role {
		case "system", "developer", "user":
			role := m.Role
			if role == "system" {
				role = "developer" // Do not hoist a later system row over earlier inputs.
			}
			out.Input = append(out.Input, responsesMessage{Type: "message", Role: role, Content: responsesParts(nil, m)})
		case "assistant":
			var echo protocol.Echo
			if i >= turnStart && i < len(req.Echo) {
				echo = req.Echo[i]
			}
			if err := out.assistant(m, echo); err != nil {
				return nil, err
			}
		case "tool":
			out.Input = append(out.Input, responsesResult{Type: "function_call_output", CallID: m.ToolCallID, Output: m.Content})
			if len(m.Images) != 0 {
				toolImages = responsesParts(toolImages, protocol.ToolImageMessage(m.Name, m.ToolCallID, m.Images))
			}
			// Insert one labelled user item after the entire result group, without
			// introducing a turn boundary in the actual transcript or Echo indexes.
			if len(toolImages) > 0 && (i+1 == len(req.Messages) || req.Messages[i+1].Role != "tool") {
				out.Input = append(out.Input, responsesMessage{Type: "message", Role: "user", Content: toolImages})
				toolImages = nil
			}
		default:
			return nil, fmt.Errorf("message %d: unsupported Responses role", i)
		}
	}
	return json.Marshal(out)
}

func responsesParts(parts []responsesPart, m protocol.Message) []responsesPart {
	if m.Content != "" {
		parts = append(parts, responsesPart{Type: "input_text", Text: m.Content})
	}
	for _, image := range m.Images {
		parts = append(parts, responsesPart{Type: "input_image", Detail: "auto", ImageURL: "data:" + image.MIMEType + ";base64," + image.Data})
	}
	return parts
}

const responsesEchoKind = "openai-responses"

// The protocol flattens several output items into ONE assistant row. Replay
// only the private reasoning items verbatim; the other entries are positions,
// never copies of text or arguments that the runtime might have normalized.
type responsesEcho struct {
	Model string                `json:"model"`
	Items []responsesReplayItem `json:"items"`
}

type responsesReplayItem struct {
	Reasoning json.RawMessage `json:"reasoning,omitempty"`
	TextBytes int             `json:"textBytes,omitempty"`
	Call      bool            `json:"call,omitempty"`
}

func (r *responsesRequest) assistant(m protocol.Message, echo protocol.Echo) error {
	if echo.Kind() == responsesEchoKind {
		var replay responsesEcho
		if json.Unmarshal(echo.Data(), &replay) != nil {
			return errors.New("invalid Responses reasoning echo")
		}
		if replay.Model == r.Model {
			for _, item := range replay.Items {
				switch {
				case len(item.Reasoning) > 0:
					var head struct{ Type string }
					if json.Unmarshal(item.Reasoning, &head) != nil || head.Type != "reasoning" {
						return errors.New("invalid Responses reasoning item")
					}
					r.Input = append(r.Input, item.Reasoning)
				case item.Call:
					// The loop can defer a suffix of the calls under its step limit.
					if len(m.ToolCalls) > 0 {
						r.call(m.ToolCalls[0])
						m.ToolCalls = m.ToolCalls[1:]
					}
				case item.TextBytes > 0 && item.TextBytes <= len(m.Content):
					r.assistantText(m.Content[:item.TextBytes])
					m.Content = m.Content[item.TextBytes:]
				default:
					return errors.New("Responses reasoning echo does not match assistant row")
				}
			}
		}
	}
	if m.Content != "" {
		r.assistantText(m.Content)
	}
	for _, call := range m.ToolCalls {
		r.call(call)
	}
	return nil
}

func (r *responsesRequest) assistantText(text string) {
	r.Input = append(r.Input, responsesMessage{Type: "message", Role: "assistant", Content: []responsesPart{{Type: "output_text", Text: text}}})
}

func (r *responsesRequest) call(call protocol.ToolCall) {
	args := wireArguments(call.Arguments)
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	r.Input = append(r.Input, responsesCall{Type: "function_call", CallID: call.ID, Name: call.Name, Arguments: args})
}

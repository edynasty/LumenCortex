package openai

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/internal/wireusage"
)

type responsesEnvelope struct {
	ID                string              `json:"id"`
	Model             string              `json:"model"`
	Status            string              `json:"status"`
	Output            []json.RawMessage   `json:"output"`
	Usage             wireusage.Responses `json:"usage"`
	Error             *streamErrorPayload `json:"error"`
	IncompleteDetails struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
}

type responsesItem struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Status    string          `json:"status"`
	Role      string          `json:"role"`
	Content   []responsesPart `json:"content"`
	Name      string          `json:"name"`
	CallID    string          `json:"call_id"`
	Arguments string          `json:"arguments"`
	reasoning json.RawMessage
}

func decodeResponsesItem(raw json.RawMessage) (responsesItem, error) {
	var item responsesItem
	if json.Unmarshal(raw, &item) != nil || item.Type == "" {
		return responsesItem{}, malformed(errors.New("invalid Responses output item"))
	}
	if item.Type == "reasoning" {
		item.reasoning = raw
	}
	return item, nil
}

type responsesBuilder struct {
	meta     protocol.ResponseMeta
	usage    wireUsage
	output   streamOutput
	streamed strings.Builder
	observed int64
	slots    map[int]*responsesSlot
}

func (c *Client) readResponses(body io.Reader, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	b := responsesBuilder{output: streamOutput{send: req.OnDelta}}
	b.meta.DrainStatus = protocol.DrainStatusNotApplicable
	reader := &countingReader{r: body, maxBytes: c.maxResponseBytes}
	var doc responsesEnvelope
	if c.stream {
		b.meta.Termination = protocol.TerminationMessageStop
		var err error
		doc, err = b.readStream(reader)
		if err != nil {
			return protocol.ProviderResponse{}, wrapObservedOutput(err, b.observed)
		}
	} else {
		b.meta.Termination = protocol.TerminationNonStreaming
		raw, err := io.ReadAll(reader)
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		if json.Unmarshal(raw, &doc) != nil {
			return protocol.ProviderResponse{}, malformed(errors.New("invalid Responses JSON"))
		}
	}
	out, err := b.finish(doc, c.model)
	if err != nil {
		return protocol.ProviderResponse{}, wrapObservedOutput(err, b.observed)
	}
	out.Meta.Model = c.redact(out.Meta.Model)
	return out, nil
}

// Classify while the private payload is in scope, but never wrap it: upstream
// messages, codes and params can all echo the stateless input, including Echo.
func responsesFailure(p *streamErrorPayload) error {
	if p == nil {
		return errInterrupted
	}
	class, reason := classifyStreamError(&streamError{streamErrorPayload: *p})
	return &bodyClassError{class: class, reason: reason, err: errors.New("provider reported a Responses error")}
}

func (b *responsesBuilder) observe(doc *responsesEnvelope) error {
	if doc.Error != nil || doc.Status == "failed" {
		return responsesFailure(doc.Error)
	}
	if model := strings.TrimSpace(doc.Model); model != "" {
		if b.meta.Model != "" && b.meta.Model != model {
			return &malformedError{err: errors.New("Responses model changed"), diagnostic: protocol.DiagnosticConflictingResponseModel}
		}
		b.meta.Model = model
	}
	if hash := hashResponseID(doc.ID); hash != "" {
		if b.meta.ResponseIDSHA256 != "" && b.meta.ResponseIDSHA256 != hash {
			return &malformedError{err: errors.New("Responses ID changed"), diagnostic: protocol.DiagnosticConflictingResponseID}
		}
		b.meta.ResponseIDSHA256 = hash
	}
	b.usage.Update(doc.Usage.OpenAI())
	return nil
}

func (b *responsesBuilder) finish(doc responsesEnvelope, model string) (protocol.ProviderResponse, error) {
	if err := b.observe(&doc); err != nil {
		return protocol.ProviderResponse{}, err
	}
	finish := "stop"
	switch {
	case doc.Status == "cancelled" || doc.Status == "canceled":
		return protocol.ProviderResponse{}, errInterrupted
	case doc.Status == "incomplete" || doc.IncompleteDetails.Reason != "":
		switch doc.IncompleteDetails.Reason {
		case "max_output_tokens":
			finish = protocol.FinishLength
			b.meta.RawFinishReason = "max_output_tokens"
		case "content_filter":
			return protocol.ProviderResponse{}, finishError("content_filter")
		default:
			return protocol.ProviderResponse{}, errInterrupted
		}
	case doc.Status == "completed" || doc.Status == "":
		b.meta.RawFinishReason = "completed"
	default:
		return protocol.ProviderResponse{}, malformed(errors.New("Responses did not reach a terminal status"))
	}
	// The terminal output, when supplied, is a complete snapshot, NOT another
	// delta. Some gateways instead send only output item events plus usage.
	items := make([]responsesItem, 0, max(len(doc.Output), len(b.slots)))
	if len(doc.Output) > 0 {
		for _, raw := range doc.Output {
			item, err := decodeResponsesItem(raw)
			if err != nil {
				return protocol.ProviderResponse{}, err
			}
			items = append(items, item)
		}
	} else {
		for _, index := range slices.Sorted(maps.Keys(b.slots)) {
			items = append(items, b.slots[index].result())
		}
	}
	if len(items) == 0 && finish != protocol.FinishLength {
		return protocol.ProviderResponse{}, malformed(errors.New("Responses contained no output"))
	}
	message := protocol.Message{Role: "assistant"}
	var text strings.Builder
	var callIDs map[string]bool
	var replay responsesEcho
	if slices.ContainsFunc(items, func(item responsesItem) bool { return item.Type == "reasoning" }) {
		replay = responsesEcho{Model: model, Items: make([]responsesReplayItem, 0, len(items))}
	}
	for _, item := range items {
		var pos responsesReplayItem
		switch item.Type {
		case "reasoning":
			pos.Reasoning = item.reasoning
		case "message":
			if item.Role != "" && item.Role != "assistant" {
				return protocol.ProviderResponse{}, malformed(errors.New("invalid Responses message role"))
			}
			start := text.Len()
			for _, part := range item.Content {
				switch part.Type {
				case "output_text":
					text.WriteString(part.Text)
				case "refusal":
					return protocol.ProviderResponse{}, finishError("content_filter")
				}
			}
			pos.TextBytes = text.Len() - start
			if pos.TextBytes == 0 {
				continue
			}
		case "function_call":
			// A parallel batch can have *several* unfinished calls. The generic
			// loop can mark only the last call cut; never dispatch a partial batch.
			if finish == protocol.FinishLength {
				continue
			}
			if item.Status != "" && item.Status != "completed" {
				return protocol.ProviderResponse{}, errInterrupted
			}
			if strings.TrimSpace(item.Name) == "" {
				return protocol.ProviderResponse{}, &malformedError{err: errors.New("Responses function call missing name"), diagnostic: protocol.DiagnosticMalformedToolCallMissingName}
			}
			if strings.TrimSpace(item.CallID) == "" || callIDs[item.CallID] {
				return protocol.ProviderResponse{}, malformed(errors.New("missing or duplicate Responses call ID"))
			}
			if callIDs == nil {
				callIDs = make(map[string]bool)
			}
			callIDs[item.CallID] = true
			finish = "tool_calls"
			args := json.RawMessage(strings.TrimSpace(item.Arguments))
			if len(args) == 0 {
				args = protocol.MissingArguments(finish)
			}
			message.ToolCalls = append(message.ToolCalls, protocol.ToolCall{ID: item.CallID, Name: item.Name, Arguments: args})
			pos.Call = true
		default:
			continue
		}
		if replay.Items != nil {
			replay.Items = append(replay.Items, pos)
		}
	}
	message.Content = text.String()
	if !strings.HasPrefix(message.Content, b.streamed.String()) {
		return protocol.ProviderResponse{}, malformed(errors.New("Responses text disagreed with streamed deltas"))
	}
	summary := b.usage.Summary()
	b.meta.ProviderInlineCostHintUSD = summary.InlineCostHintUSD
	for _, code := range summary.Diagnostics {
		b.meta.AppendDiagnostic(code)
	}
	// A pointer into the builder would keep the entire private event stream
	// and the run-local callback reachable through the public metadata.
	meta := b.meta
	out := protocol.ProviderResponse{Message: message, FinishReason: finish, Usage: summary.Usage, Meta: &meta}
	// Reuse Chat's split-tag guard, but never turn leaked tags into a raw
	// Responses item. Only structured reasoning items may enter this Echo.
	b.output.settle(&out, "")
	if b.observed > 0 && summary.Usage.CompletionTokens == 0 {
		// Count private deltas and discarded partial calls for the local
		// fallback only. They are not extra tokens on top of provider usage.
		out.ObservedOutputTokensEstimate = max(window.Estimate(message), observedOutputTokens(b.observed))
	}
	if replay.Items != nil {
		if out.Message.Content != message.Content {
			replay.filterText(len(out.Message.Content))
		}
		raw, err := json.Marshal(replay)
		if err != nil {
			return protocol.ProviderResponse{}, malformed(errors.New("invalid Responses reasoning output"))
		}
		out.Echo = protocol.NewEcho(responsesEchoKind, raw, window.EstimateBytes(raw))
	}
	return out, nil
}

// When filtering a gateway's tagged prose changed the text boundaries, replay
// only the resulting visible text at the first message position.
func (r *responsesEcho) filterText(size int) {
	visible := r.Items[:0]
	for _, item := range r.Items {
		if item.TextBytes != 0 {
			if size == 0 {
				continue
			}
			item.TextBytes, size = size, 0
		}
		visible = append(visible, item)
	}
	r.Items = visible
}

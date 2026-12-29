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
	index     int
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
	meta      protocol.ResponseMeta
	usage     wireUsage
	send      func(protocol.StreamDelta)
	live      *responsesText
	liveCount int
	observed  int64
	slots     map[int]*responsesSlot
}

func (c *Client) readResponses(body io.Reader, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	b := responsesBuilder{send: req.OnDelta}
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
		for index, raw := range doc.Output {
			item, err := decodeResponsesItem(raw)
			if err != nil {
				return protocol.ProviderResponse{}, err
			}
			item.index = index
			items = append(items, item)
		}
	} else {
		for _, index := range slices.Sorted(maps.Keys(b.slots)) {
			slot := b.slots[index]
			item := slot.result()
			if item.Type == "function_call" && !slot.done && !slot.argsDone && finish != protocol.FinishLength {
				return protocol.ProviderResponse{}, errInterrupted
			}
			item.index = index
			items = append(items, item)
		}
	}
	if len(items) == 0 && finish != protocol.FinishLength {
		return protocol.ProviderResponse{}, malformed(errors.New("Responses contained no output"))
	}
	message := protocol.Message{Role: "assistant"}
	var text strings.Builder
	var callIDs map[string]bool
	var replay responsesEcho
	// A plain assistant row represents text followed by calls. Preserve other
	// layouts in the same-turn positional echo, even without reasoning items.
	if slices.ContainsFunc(items, func(item responsesItem) bool {
		return item.Type == "reasoning" || item.Type == "message" && item.index != items[0].index
	}) {
		replay = responsesEcho{Model: model, Items: make([]responsesReplayItem, 0, len(items))}
	}
	var snapshotBytes int64
	matched := 0
	for _, item := range items {
		var pos responsesReplayItem
		snapshotBytes += int64(len(item.reasoning) + len(item.Arguments) + len(item.Name))
		switch item.Type {
		case "reasoning":
			pos.Reasoning = item.reasoning
		case "message":
			if item.Role != "" && item.Role != "assistant" {
				return protocol.ProviderResponse{}, malformed(errors.New("invalid Responses message role"))
			}
			start := text.Len()
			for i, part := range item.Content {
				switch part.Type {
				case "output_text":
					snapshotBytes += int64(len(part.Text))
					// Every output block can start with a private tagged prefix.
					// Never reuse the preceding block's plain-text decision.
					filter := &streamOutput{send: b.send}
					if slot := b.slots[item.index]; slot != nil {
						if slot.partIndices != nil {
							i = slot.partIndices[i]
						}
						if live := slot.parts[i]; live != nil && live.order > 0 {
							matched++
							if matched != live.order || !strings.HasPrefix(part.Text, live.delta.String()) {
								return protocol.ProviderResponse{}, malformed(errors.New("Responses text disagreed with streamed deltas"))
							}
							filter = &live.filter
						}
					}
					block := protocol.ProviderResponse{Message: protocol.Message{Content: part.Text}, Meta: &b.meta}
					filter.settle(&block)
					text.WriteString(block.Message.Content)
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
				usage := b.usage.Usage()
				return protocol.ProviderResponse{}, &malformedError{err: errors.New("Responses function call missing name"),
					diagnostic: protocol.DiagnosticMalformedToolCallMissingName, rejectedToolUsage: &usage}
			}
			if strings.TrimSpace(item.CallID) == "" || callIDs[item.CallID] {
				usage := b.usage.Usage()
				return protocol.ProviderResponse{}, &malformedError{err: errors.New("missing or duplicate Responses call ID"), rejectedToolUsage: &usage}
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
	if matched != b.liveCount {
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
	b.observed = max(b.observed, snapshotBytes)
	if b.observed > 0 && summary.Usage.CompletionTokens == 0 {
		// Count private deltas and discarded partial calls for the local
		// fallback only. They are not extra tokens on top of provider usage.
		out.ObservedOutputTokensEstimate = max(window.Estimate(message), observedOutputTokens(b.observed))
	}
	if replay.Items != nil {
		raw, err := json.Marshal(replay)
		if err != nil {
			return protocol.ProviderResponse{}, malformed(errors.New("invalid Responses reasoning output"))
		}
		out.Echo = protocol.NewEcho(responsesEchoKind, raw, window.EstimateBytes(raw))
	}
	return out, nil
}

package openai

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/internal/sse"
)

type responsesEvent struct {
	Type         string              `json:"type"`
	Response     *responsesEnvelope  `json:"response"`
	Error        *streamErrorPayload `json:"error"`
	Code         string              `json:"code"`
	Message      string              `json:"message"`
	OutputIndex  int                 `json:"output_index"`
	ContentIndex int                 `json:"content_index"`
	ItemID       string              `json:"item_id"`
	Item         json.RawMessage     `json:"item"`
	Part         responsesPart       `json:"part"`
	Name         string              `json:"name"`
	CallID       string              `json:"call_id"`
	Delta        json.RawMessage     `json:"delta"`
	Text         string              `json:"text"`
	Arguments    string              `json:"arguments"`
}

func (b *responsesBuilder) readStream(body io.Reader) (responsesEnvelope, error) {
	r := sse.NewReader(body, sse.Config{})
	for {
		frame, err := r.Next()
		if err != nil {
			switch {
			case errors.Is(err, io.EOF):
				if !r.SawSSEField() && strings.TrimSpace(r.NonSSEBody()) != "" {
					return responsesEnvelope{}, &malformedError{err: errors.New("expected Responses event stream"), diagnostic: protocol.DiagnosticMislabeledSSEBodyError}
				}
				err = errInterrupted
			case errors.Is(err, sse.ErrLineTooLong), errors.Is(err, sse.ErrEventTooLarge):
				err = malformed(err)
			}
			return responsesEnvelope{}, err
		}
		data := strings.TrimSpace(frame.Data)
		if data == "" {
			continue
		}
		// A transport sentinel is not an assertion that generation completed;
		// without the Responses terminal event it could mask a truncated call.
		if data == "[DONE]" {
			return responsesEnvelope{}, errInterrupted
		}
		var event responsesEvent
		if json.Unmarshal([]byte(data), &event) != nil {
			if !frame.HadTerminatingBlankLine {
				return responsesEnvelope{}, errInterrupted
			}
			return responsesEnvelope{}, malformed(errors.New("invalid Responses event"))
		}
		if event.Type == "" {
			event.Type = frame.Type
		}
		if event.Error != nil {
			return responsesEnvelope{}, responsesFailure(event.Error)
		}
		if frame.Type == "error" || event.Type == "error" {
			return responsesEnvelope{}, responsesFailure(&streamErrorPayload{Type: event.Type, Code: event.Code, Message: event.Message})
		}
		switch event.Type {
		case "response.failed", "response.cancelled", "response.completed", "response.incomplete", "response.done":
			doc := event.Response
			if doc == nil {
				// A few gateways place the terminal fields alongside type.
				doc = new(responsesEnvelope)
				if json.Unmarshal([]byte(data), doc) != nil {
					return responsesEnvelope{}, malformed(errors.New("invalid Responses terminal event"))
				}
			}
			switch event.Type {
			case "response.failed", "response.cancelled":
				return responsesEnvelope{}, responsesFailure(doc.Error)
			case "response.incomplete":
				doc.Status = "incomplete"
			}
			if !frame.HadTerminatingBlankLine {
				b.meta.AppendDiagnostic(protocol.DiagnosticEOFWithoutTrailingBlankLine)
			}
			return *doc, nil
		case "response.created", "response.in_progress", "response.queued":
			if event.Response != nil {
				if err := b.observe(event.Response); err != nil {
					return responsesEnvelope{}, err
				}
			}
		default:
			if err := b.apply(event); err != nil {
				return responsesEnvelope{}, err
			}
		}
	}
}

// Keep sparse indexes sparse: output_index and content_index are untrusted.
// Builders are never copied. A done snapshot replaces its deltas, not appends.
type responsesSlot struct {
	item  responsesItem
	parts map[int]*strings.Builder
	args  strings.Builder
	done  bool
}

func (b *responsesBuilder) apply(event responsesEvent) error {
	var delta string
	switch event.Type {
	case "response.output_text.delta", "response.function_call_arguments.delta", "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		if json.Unmarshal(event.Delta, &delta) != nil {
			return malformed(errors.New("invalid Responses delta"))
		}
		if delta == "" {
			return nil
		}
		b.observed += int64(len(delta))
		if event.Type == "response.reasoning_summary_text.delta" || event.Type == "response.reasoning_text.delta" {
			if b.output.send != nil {
				b.output.send(protocol.StreamDelta{Thought: delta})
			}
			return nil
		}
	case "response.content_part.done":
		if event.Part.Type != "output_text" {
			return nil
		}
		event.Type, event.Text = "response.output_text.done", event.Part.Text
	case "response.output_item.added", "response.output_item.done", "response.output_text.done", "response.function_call_arguments.done":
	case "response.refusal.delta", "response.refusal.done":
		return finishError("content_filter")
	default:
		return nil
	}
	if event.OutputIndex < 0 || event.ContentIndex < 0 {
		return malformed(errors.New("invalid Responses item index"))
	}
	if b.slots == nil {
		b.slots = make(map[int]*responsesSlot)
	}
	slot := b.slots[event.OutputIndex]
	if slot == nil {
		slot = &responsesSlot{}
		b.slots[event.OutputIndex] = slot
	}
	if slot.done {
		return malformed(errors.New("Responses item changed after completion"))
	}
	if event.ItemID != "" && !responsesField(&slot.item.ID, event.ItemID) {
		return malformed(errors.New("Responses item ID changed"))
	}
	switch event.Type {
	case "response.output_item.added", "response.output_item.done":
		item, err := decodeResponsesItem(event.Item)
		if err != nil {
			return err
		}
		if !responsesField(&slot.item.ID, item.ID) || !responsesField(&slot.item.Type, item.Type) ||
			!responsesField(&slot.item.CallID, item.CallID) || !responsesField(&slot.item.Name, item.Name) {
			return malformed(errors.New("Responses item identity changed"))
		}
		slot.done = event.Type == "response.output_item.done"
		slot.item.Status, slot.item.Role = item.Status, item.Role
		slot.item.reasoning = item.reasoning
		if len(item.Content) != 0 {
			slot.item.Content = item.Content
		}
		if item.Arguments != "" {
			slot.item.Arguments = item.Arguments
		}
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		if !responsesField(&slot.item.Type, "function_call") || !responsesField(&slot.item.Name, event.Name) || !responsesField(&slot.item.CallID, event.CallID) {
			return malformed(errors.New("unexpected Responses function arguments"))
		}
		if event.Type == "response.function_call_arguments.done" {
			slot.item.Arguments = event.Arguments
			slot.item.Status = "completed"
		} else {
			slot.args.WriteString(delta)
		}
	case "response.output_text.delta", "response.output_text.done":
		if !responsesField(&slot.item.Type, "message") {
			return malformed(errors.New("unexpected Responses output text"))
		}
		if slot.parts == nil {
			slot.parts = make(map[int]*strings.Builder)
		}
		part := slot.parts[event.ContentIndex]
		if part == nil {
			part = &strings.Builder{}
			slot.parts[event.ContentIndex] = part
		}
		if event.Type == "response.output_text.done" {
			part.Reset()
			part.WriteString(event.Text)
		} else {
			part.WriteString(delta)
			if b.output.send != nil {
				b.streamed.WriteString(delta)
				b.output.consume(b.streamed.String(), false)
			}
		}
	}
	return nil
}

func responsesField(field *string, value string) bool {
	if value == "" {
		return true
	}
	if *field != "" && *field != value {
		return false
	}
	*field = value
	return true
}

func (s *responsesSlot) result() responsesItem {
	item := s.item
	if item.Arguments == "" {
		item.Arguments = s.args.String()
	}
	if len(item.Content) == 0 {
		for _, index := range slices.Sorted(maps.Keys(s.parts)) {
			item.Content = append(item.Content, responsesPart{Type: "output_text", Text: s.parts[index].String()})
		}
	}
	return item
}

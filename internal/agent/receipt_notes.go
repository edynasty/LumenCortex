package agent

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

const maxNoteReceiptBytes = 64 << 10

func receiptNotesProjectionEligible(
	r *run,
	opts Options,
	mode ProjectionMode,
	repair repairContext,
	canonical canonicalStepInput,
	sentState protocol.Message,
	built window.Result,
	groups [][]window.Entry,
) bool {
	if r == nil || opts.Interactive || opts.Resumed || opts.Budget.TokenBudget > 0 || opts.Budget.CostLimitUSD > 0 ||
		mode != ModeFull || repair.Active ||
		r.wf != nil || r.trimmed != 0 || r.ts.WindowStartSeq != 0 ||
		built.FirstSeq != 0 || built.Dropped != 0 ||
		canonical.ReceiptBase == "" || sentState.Role != "user" ||
		sentState.Content != canonical.State.Content ||
		len(canonical.State.Content) > taskstate.MaxBlockBytes ||
		!strings.HasPrefix(canonical.State.Content, canonical.ReceiptBase) ||
		r.ts.NoteSeq != int64(len(r.ts.Notes)) ||
		!hasTaskNoteWriteTool(canonical.IncludedTools) ||
		!allNotesRendered(canonical.StateRefs, len(r.ts.Notes)) {
		return false
	}
	return receiptsMatchNotes(groups, r.ts.Notes)
}

func hasTaskNoteWriteTool(tools []StepTool) bool {
	for _, entry := range tools {
		if entry.Source == "task" && entry.Spec.Name == toolNoteWrite {
			return true
		}
	}
	return false
}

func allNotesRendered(refs []string, want int) bool {
	count := 0
	for _, ref := range refs {
		if strings.HasPrefix(ref, "ts:note:") {
			count++
		}
	}
	return count == want
}

func receiptsMatchNotes(groups [][]window.Entry, notes []taskstate.Note) bool {
	if len(notes) > taskstate.MaxNotes {
		return false
	}
	durable := make(map[string]taskstate.Note, len(notes))
	for _, note := range notes {
		if !validAgentNote(note) {
			return false
		}
		if _, exists := durable[note.ID]; exists {
			return false
		}
		durable[note.ID] = note
	}

	receipts := make(map[string]taskstate.Note, len(notes))
	for _, group := range groups {
		if len(group) == 0 {
			return false
		}
		for _, entry := range group {
			if receiptBoundaryOrigin(entry.Msg.Origin) {
				return false
			}
		}
		if group[0].Msg.Role != "assistant" {
			continue
		}

		calls := make(map[string]string, len(group[0].Msg.ToolCalls))
		for _, call := range group[0].Msg.ToolCalls {
			if call.Name == toolNoteRemove {
				return false
			}
			calls[call.ID] = call.Name
		}
		for _, entry := range group[1:] {
			result := entry.Msg
			callName, hasCall := calls[result.ToolCallID]
			if !hasCall {
				return false
			}
			if callName != result.Name && (isNoteTool(callName) || isNoteTool(result.Name)) {
				return false
			}
			if callName != toolNoteWrite {
				continue
			}
			if result.Origin != "" {
				return false
			}
			note, succeeded, valid := decodeNoteWriteResult(result.Content)
			if !valid {
				return false
			}
			if !succeeded {
				continue
			}
			if _, exists := durable[note.ID]; !exists {
				return false
			}
			if _, exists := receipts[note.ID]; !exists && len(receipts) >= taskstate.MaxNotes {
				return false
			}
			receipts[note.ID] = note
		}
	}

	if len(receipts) != len(durable) {
		return false
	}
	for id, note := range durable {
		receipt, ok := receipts[id]
		if !ok || !sameTypedNote(receipt, note) {
			return false
		}
	}
	return true
}

func isNoteTool(name string) bool {
	return name == toolNoteWrite || name == toolNoteRemove
}

func receiptBoundaryOrigin(origin string) bool {
	return strings.HasPrefix(origin, "imported") || origin == protocol.OriginResume || origin == protocol.OriginTurn || origin == protocol.OriginRuntimeNotice
}

func validAgentNote(note taskstate.Note) bool {
	text, err := taskstate.NormalizeNoteText(note.Text)
	return note.ID != "" && note.By == taskstate.ByAgent && note.From == "" && len(note.Review) == 0 &&
		len(note.Cites) <= taskstate.MaxNoteCites && err == nil && text == note.Text && !note.At.IsZero()
}

func sameTypedNote(a, b taskstate.Note) bool {
	a.At = a.At.UTC()
	b.At = b.At.UTC()
	return reflect.DeepEqual(a, b)
}

func decodeNoteWriteResult(content string) (taskstate.Note, bool, bool) {
	if len(content) > maxNoteReceiptBytes {
		return taskstate.Note{}, false, false
	}
	var result struct {
		Note     *taskstate.Note `json:"note"`
		Notes    *int            `json:"notes"`
		Max      *int            `json:"max"`
		Error    *string         `json:"error"`
		Deadline json.RawMessage `json:"deadline"`
	}
	if !decodeStrictJSON([]byte(content), &result) {
		return taskstate.Note{}, false, false
	}
	if result.Error != nil {
		if result.Note != nil || result.Notes != nil || result.Max != nil || *result.Error == "" {
			return taskstate.Note{}, false, false
		}
		return taskstate.Note{}, false, true
	}
	if result.Note == nil || result.Notes == nil || result.Max == nil ||
		*result.Notes < 1 || *result.Notes > taskstate.MaxNotes || *result.Max != taskstate.MaxNotes ||
		!validAgentNote(*result.Note) {
		return taskstate.Note{}, false, false
	}
	return *result.Note, true, true
}

func decodeStrictJSON(raw []byte, out any) bool {
	if !json.Valid(raw) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(out) == nil
}

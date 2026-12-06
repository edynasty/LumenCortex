package belief

import (
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

// The LumenCortex note tools (internal/agent/tasktools.go).
const (
	NoteWrite  = "note_write"
	NoteRemove = "note_remove"
)

// WriteOutcome classifies one note_write call (EXP-005 measure 0).
type WriteOutcome uint8

const (
	Accepted WriteOutcome = iota
	RefusedLength
	RefusedCite
	RefusedOther
)

// WriteOutcomeNames names the outcomes in order.
var WriteOutcomeNames = [...]string{"accepted", "refused-length", "refused-cite", "refused-other"}

// WriteCall is one note_write call of a session.
type WriteCall struct {
	Call       int
	Outcome    WriteOutcome
	CitesGiven bool
	// CitesKept counts the cites the stored note holds.
	CitesKept int
}

// How a note version ended.
const (
	EndReplaced   = "replaced"
	EndRemoved    = "removed"
	EndSessionEnd = "session-end"
)

// NoteVersion is one accepted note_write call: the note as it stood from that call until it was
// replaced, removed, or the session ended (EXP-005 §3.2).
type NoteVersion struct {
	// Call is the index of the note_write call in the session's calls.
	Call int
	ID   string
	Text string
	// Cites are the paths of the stored note's cites.
	Cites []string
	// End is the index of the call that ended this version, or len(calls).
	End   int
	EndBy string
}

// RawArgs maps a session's tool call ids to their raw arguments.
func RawArgs(s *corpus.Session) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, m := range s.Msgs {
		for _, c := range m.ToolCalls {
			out[c.ID] = c.Arguments
		}
	}
	return out
}

type storedNote struct {
	Note *struct {
		ID    string `json:"id"`
		Text  string `json:"text"`
		Cites []struct {
			Path string `json:"path"`
		} `json:"cites"`
	} `json:"note"`
}

// Notes classifies the note_write calls of a session and returns its note versions. Calls marked
// inherited were copied from a parent session by a fork: they belong to the parent's notes and are
// skipped.
func Notes(calls []monitor.Call, raw map[string]json.RawMessage, inherited []bool) ([]WriteCall, []NoteVersion) {
	var writes []WriteCall
	var versions []NoteVersion
	open := map[string]int{} // note id -> index in versions of its open version
	end := func(id string, at int, by string) {
		if v, ok := open[id]; ok {
			versions[v].End, versions[v].EndBy = at, by
			delete(open, id)
		}
	}
	for i, c := range calls {
		if inherited[i] {
			continue
		}
		var args struct {
			ID    string   `json:"id"`
			Text  string   `json:"text"`
			Cites []string `json:"cites"`
		}
		_ = json.Unmarshal(raw[c.ID], &args)
		switch c.Tool {
		case NoteWrite:
			w := WriteCall{Call: i, CitesGiven: len(args.Cites) > 0}
			var st storedNote
			if c.Outcome != monitor.Failed && c.Outcome != monitor.Denied && json.Unmarshal([]byte(strings.TrimSpace(c.Result)), &st) == nil &&
				st.Note != nil && st.Note.ID != "" {
				w.Outcome, w.CitesKept = Accepted, len(st.Note.Cites)
				end(st.Note.ID, i, EndReplaced)
				v := NoteVersion{Call: i, ID: st.Note.ID, Text: st.Note.Text, End: len(calls), EndBy: EndSessionEnd}
				for _, ct := range st.Note.Cites {
					v.Cites = append(v.Cites, ct.Path)
				}
				open[v.ID] = len(versions)
				versions = append(versions, v)
			} else {
				w.Outcome = refusal(c.Result)
			}
			writes = append(writes, w)
		case NoteRemove:
			if c.Outcome == monitor.OK {
				end(strings.TrimSpace(args.ID), i, EndRemoved)
			}
		}
	}
	return writes, versions
}

// refusal classifies a refused note_write by its error text: the note text bound, a cite that could not
// be recorded, or anything else.
func refusal(result string) WriteOutcome {
	var e struct {
		Error string `json:"error"`
	}
	msg := result
	if json.Unmarshal([]byte(strings.TrimSpace(result)), &e) == nil && e.Error != "" {
		msg = e.Error
	}
	switch {
	case strings.Contains(msg, "bytes of text"):
		return RefusedLength
	case strings.Contains(msg, "cite"):
		return RefusedCite
	}
	return RefusedOther
}

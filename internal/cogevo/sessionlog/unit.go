package sessionlog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

// OriginCognitiveHint marks typed advisory messages that MUST NEVER be indexed as raw episodic
// evidence (Astra P4-08 index_origin_control, G4, DF-6).
const OriginCognitiveHint = "cognitive_hint"

// Kind is what a unit holds.
type Kind string

const (
	KindUser      Kind = "user"
	KindAssistant Kind = "assistant"
	KindCall      Kind = "call"   // one tool call: tool name and arguments
	KindResult    Kind = "result" // one tool result
	KindAction    Kind = "action" // a tool call and its result together (GranularityExchange)
	KindSession   Kind = "session"
)

// Granularity is the retrieval unit (EXP-001 H3).
type Granularity string

const (
	// GranularityMessage: every user text, assistant text, tool call and tool result is a unit.
	GranularityMessage Granularity = "message"
	// GranularityExchange: a tool call and its result form one unit; texts stay separate units.
	GranularityExchange Granularity = "exchange"
	// GranularitySession: the whole visible transcript of a session is one unit.
	GranularitySession Granularity = "session"
)

// Row is one stored session message as the store keeps it (session_messages).
type Row struct {
	Seq  int64
	Role string
	JSON string
}

// Unit is one retrievable piece of a session's visible history with its exact locator.
type Unit struct {
	SessionID string
	FirstSeq  int64
	LastSeq   int64
	// CallID and Ordinal disambiguate parallel tool calls issued on the same assistant row (CE-03).
	CallID     string
	Ordinal    int
	ResultSeqs []int64
	Kind       Kind
	Tool       string
	Text       string
}

// Locator names the stored rows a unit came from. For backwards compatibility with single-call
// rows it preserves session#seq and session#first-last; use ExactLocator when parallel call
// disambiguation is required.
func (u Unit) Locator() string {
	if u.FirstSeq == u.LastSeq {
		return u.SessionID + "#" + strconv.FormatInt(u.FirstSeq, 10)
	}
	return u.SessionID + "#" + strconv.FormatInt(u.FirstSeq, 10) + "-" + strconv.FormatInt(u.LastSeq, 10)
}

// ExactLocator uniquely identifies a unit including parallel call ordinal and call ID (CE-03).
func (u Unit) ExactLocator() string {
	base := u.Locator()
	if u.Ordinal > 0 {
		base += "@" + strconv.Itoa(u.Ordinal)
	}
	if u.CallID != "" {
		base += "[" + u.CallID + "]"
	}
	return base
}

// MaxUnitTextBytes bounds the text one unit indexes; longer text is cut (EXP-001 records the cut
// rate). The bound keeps one huge tool output from dominating build cost.
const MaxUnitTextBytes = 64 << 10

// DecodeRows decodes stored rows into visible protocol messages. Decoding into protocol.Message is
// the reasoning boundary: fields that are not part of the visible protocol never reach the index.
// A row that does not decode is skipped and counted.
func DecodeRows(rows []Row) (msgs []protocol.Message, seqs []int64, skipped int) {
	for _, r := range rows {
		var m protocol.Message
		if err := json.Unmarshal([]byte(r.JSON), &m); err != nil {
			skipped++
			continue
		}
		if m.Role == "" {
			m.Role = r.Role
		}
		msgs = append(msgs, m)
		seqs = append(seqs, r.Seq)
	}
	return msgs, seqs, skipped
}

// Extract cuts one session's visible messages into units at granularity g. seqs[i] is the stored seq
// of msgs[i].
func Extract(sessionID string, msgs []protocol.Message, seqs []int64, g Granularity) []Unit {
	var units []Unit
	// pending maps a tool call id to the index of its action unit (GranularityExchange).
	pending := map[string]int{}
	for i, m := range msgs {
		// Never index typed cognitive advisory rows as raw episodic observations (Astra P4-08, G4).
		if m.Origin == OriginCognitiveHint {
			continue
		}
		seq := seqs[i]
		switch m.Role {
		case "user", "system":
			if strings.TrimSpace(m.Content) != "" && m.Role == "user" {
				units = append(units, Unit{SessionID: sessionID, FirstSeq: seq, LastSeq: seq, Kind: KindUser, Text: cut(m.Content)})
			}
		case "assistant":
			if strings.TrimSpace(m.Content) != "" {
				units = append(units, Unit{SessionID: sessionID, FirstSeq: seq, LastSeq: seq, Kind: KindAssistant, Text: cut(m.Content)})
			}
			for ci, c := range m.ToolCalls {
				text := c.Name + " " + ArgsText(c.Arguments)
				kind := KindCall
				ord := 0
				if len(m.ToolCalls) > 1 {
					ord = ci + 1
				}
				if g == GranularityExchange || g == GranularitySession {
					kind = KindAction
					pending[c.ID] = len(units)
				}
				units = append(units, Unit{SessionID: sessionID, FirstSeq: seq, LastSeq: seq, CallID: c.ID, Ordinal: ord, Kind: kind, Tool: c.Name, Text: cut(text)})
			}
		case "tool":
			text := ResultText(m.Content)
			if j, ok := pending[m.ToolCallID]; ok {
				u := &units[j]
				u.Text = cut(u.Text + "\n" + text)
				if seq > u.LastSeq {
					u.LastSeq = seq
				}
				u.ResultSeqs = append(u.ResultSeqs, seq)
				delete(pending, m.ToolCallID)
				continue
			}
			units = append(units, Unit{SessionID: sessionID, FirstSeq: seq, LastSeq: seq, CallID: m.ToolCallID, ResultSeqs: []int64{seq}, Kind: KindResult, Tool: m.Name, Text: cut(text)})
		}
	}
	if g != GranularitySession || len(units) == 0 {
		return units
	}
	var b strings.Builder
	firstSeq := units[0].FirstSeq
	maxSeq := units[0].LastSeq
	for i, u := range units {
		if u.FirstSeq < firstSeq {
			firstSeq = u.FirstSeq
		}
		if u.LastSeq > maxSeq {
			maxSeq = u.LastSeq
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(u.Text)
	}
	// A session unit is not cut: it is the whole-document baseline.
	return []Unit{{SessionID: sessionID, FirstSeq: firstSeq, LastSeq: maxSeq, Kind: KindSession, Text: b.String()}}
}

func cut(s string) string {
	if len(s) <= MaxUnitTextBytes {
		return s
	}
	// Dropping invalid bytes removes only a rune split by the cut.
	return strings.ToValidUTF8(s[:MaxUnitTextBytes], "")
}

func decodeJSONLossless(raw []byte, out any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return err
	}
	var trailing any
	// Require io.EOF strictly: trailing non-JSON prose (e.g. appended text ending with '}')
	// returns a syntax error on the second Decode and must NOT silently drop the suffix (Astra P4-15).
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing json tokens or non-json suffix")
	}
	return nil
}

// ArgsText renders tool call arguments as plain text: every string, number and boolean value of the
// decoded JSON, each after its key, one per line. Uses json.Number to preserve exact >53-bit
// integer identifiers without float64 rounding (CE-15).
func ArgsText(raw json.RawMessage) string {
	var v any
	if err := decodeJSONLossless(raw, &v); err != nil {
		return string(raw)
	}
	return valueText(v, "")
}

// runtimeDeadlineKey and runtimeDeadlineLine are the two forms of the time report the runtime appends
// to every tool result of a run with a deadline (internal/agent/deadline.go annotate): a member of a
// JSON object result, or a trailing line of any other result.
const (
	runtimeDeadlineKey  = "deadline"
	runtimeDeadlineLine = "\n[runtime] deadline: "
)

// ResultText renders a tool result as plain text: a JSON object as ArgsText renders arguments, any
// other content as it is. The runtime's deadline report is left out in both of its forms: it is run
// bookkeeping, not tool output, and its numbers differ on every call, so indexing them makes a result
// findable by a number nobody searches for (EXP-001 revision 1).
func ResultText(content string) string {
	trimmed := strings.TrimSpace(content)
	if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' {
		var v map[string]any
		if decodeJSONLossless([]byte(trimmed), &v) == nil {
			return valueText(v, runtimeDeadlineKey)
		}
	}
	if i := strings.LastIndex(content, runtimeDeadlineLine); i >= 0 && !strings.Contains(content[i+len(runtimeDeadlineLine):], "\n") {
		return content[:i]
	}
	return content
}

// valueText renders every scalar of decoded JSON v after its key, one per line, with keys in order;
// a top-level member named skip is left out.
func valueText(v any, skip string) string {
	var b strings.Builder
	walkScalars(v, skip, func(key string, x any) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		writeScalar(&b, key, x)
	})
	return b.String()
}

// ArgsLines calls emit with each scalar's line as ArgsText renders it, in ArgsText's order, with the
// key it is rendered after (an array element's key is its array's). ArgsText(raw) is these lines
// joined by '\n', except that ArgsText adds no separator while its text is still empty (an empty line
// before any non-empty one leaves no trace there). It returns false, emitting nothing, when raw is
// not a single valid JSON value. Absorbed from review/cognitive-eca-opus-76845f9@ee085ad5 & 848a86aa
// (OPUS-ECA-39/40).
func ArgsLines(raw json.RawMessage, emit func(key, line string)) bool {
	return ArgsLinesWithDepth(raw, func(key, line string, _ bool) {
		emit(key, line)
	})
}

// ArgsLinesWithDepth is like ArgsLines and additionally reports whether each scalar sits directly at
// the top level of the JSON arguments object (depth == 1, P5-MEM-07).
func ArgsLinesWithDepth(raw json.RawMessage, emit func(key, line string, topLevel bool)) bool {
	var v any
	if err := decodeJSONLossless(raw, &v); err != nil {
		return false
	}
	var b strings.Builder
	walkScalarsDepth(v, "", func(key string, x any, topLevel bool) {
		b.Reset()
		writeScalar(&b, key, x)
		emit(key, b.String(), topLevel)
	})
	return true
}

// walkScalars calls emit with every scalar of decoded JSON v and its key, object members in key
// order and array elements in order; a top-level member named skip is left out.
func walkScalars(v any, skip string, emit func(key string, x any)) {
	walkScalarsDepth(v, skip, func(key string, x any, _ bool) {
		emit(key, x)
	})
}

func walkScalarsDepth(v any, skip string, emit func(key string, x any, topLevel bool)) {
	var walk func(key string, v any, depth int)
	walk = func(key string, v any, depth int) {
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				if depth == 0 && skip != "" && k == skip {
					continue
				}
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(k, x[k], depth+1)
			}
		case []any:
			for _, e := range x {
				walk(key, e, depth+1)
			}
		case nil:
		default:
			emit(key, x, depth == 1)
		}
	}
	walk("", v, 0)
}

// writeScalar writes one rendered scalar: its key and ": " unless the key is empty, then the value.
func writeScalar(b *strings.Builder, key string, x any) {
	if key != "" {
		b.WriteString(key)
		b.WriteString(": ")
	}
	fmt.Fprint(b, x)
}

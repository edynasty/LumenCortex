package sessionlog

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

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
	Kind      Kind
	Tool      string
	Text      string
}

// Locator names the stored rows a unit came from.
func (u Unit) Locator() string {
	if u.FirstSeq == u.LastSeq {
		return u.SessionID + "#" + strconv.FormatInt(u.FirstSeq, 10)
	}
	return u.SessionID + "#" + strconv.FormatInt(u.FirstSeq, 10) + "-" + strconv.FormatInt(u.LastSeq, 10)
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
			for _, c := range m.ToolCalls {
				text := c.Name + " " + ArgsText(c.Arguments)
				kind := KindCall
				if g == GranularityExchange || g == GranularitySession {
					kind = KindAction
					pending[c.ID] = len(units)
				}
				units = append(units, Unit{SessionID: sessionID, FirstSeq: seq, LastSeq: seq, Kind: kind, Tool: c.Name, Text: cut(text)})
			}
		case "tool":
			text := ResultText(m.Content)
			if j, ok := pending[m.ToolCallID]; ok {
				u := &units[j]
				u.Text = cut(u.Text + "\n" + text)
				u.LastSeq = seq
				delete(pending, m.ToolCallID)
				continue
			}
			units = append(units, Unit{SessionID: sessionID, FirstSeq: seq, LastSeq: seq, Kind: KindResult, Tool: m.Name, Text: cut(text)})
		}
	}
	if g != GranularitySession || len(units) == 0 {
		return units
	}
	var b strings.Builder
	for i, u := range units {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(u.Text)
	}
	// A session unit is not cut: it is the whole-document baseline.
	return []Unit{{SessionID: sessionID, FirstSeq: units[0].FirstSeq, LastSeq: units[len(units)-1].LastSeq, Kind: KindSession, Text: b.String()}}
}

func cut(s string) string {
	if len(s) <= MaxUnitTextBytes {
		return s
	}
	// Dropping invalid bytes removes only a rune split by the cut.
	return strings.ToValidUTF8(s[:MaxUnitTextBytes], "")
}

// ArgsText renders tool call arguments as plain text: every string, number and boolean value of the
// decoded JSON, each after its key, one per line. Indexing the raw JSON would glue escape sequences to
// words ("\nfoo" becomes "nfoo"). Arguments that do not decode are returned as they are.
func ArgsText(raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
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
		if json.Unmarshal([]byte(trimmed), &v) == nil {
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
	var walk func(key string, v any, top bool)
	walk = func(key string, v any, top bool) {
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				if top && skip != "" && k == skip {
					continue
				}
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(k, x[k], false)
			}
		case []any:
			for _, e := range x {
				walk(key, e, false)
			}
		case nil:
		default:
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			if key != "" {
				b.WriteString(key)
				b.WriteString(": ")
			}
			fmt.Fprint(&b, x)
		}
	}
	walk("", v, true)
	return b.String()
}

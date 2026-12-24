package rawrecall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// OriginCognitiveHint marks typed advisory messages that must never be indexed as raw episodic
// evidence.
const OriginCognitiveHint = "cognitive_hint"

// excludedTools lists tools skipped during raw historical message indexing:
//   - note_write: notes are governed by per-note freshness/withdrawal withholding (threadctx.Apply)
//     and indexed by summary recall; indexing note_write rows could bypass withholding.
//   - recall, read_thread, read_knowledge: derivative read-back views of other threads/knowledge.
//     Skipping them prevents recursive recall-of-recall echo pollution across sessions and prevents
//     re-surfacing cached snapshots of later-withdrawn notes or knowledge candidates.
//   - read_output: pages of a command's output, read any number of times. The bash result is indexed
//     and names the kept copy.
var excludedTools = map[string]bool{
	"note_write":     true,
	"recall":         true,
	"read_thread":    true,
	"read_knowledge": true,
	"read_output":    true,
}

// Kind identifies the visible message/tool unit kind.
type Kind string

const (
	KindUser      Kind = "user"
	KindAssistant Kind = "assistant"
	KindCall      Kind = "call"   // one tool call: name + arguments
	KindResult    Kind = "result" // one tool result
	KindAction    Kind = "action" // paired tool call + result (GranularityExchange)
)

// Granularity selects the indexing unit granularity.
type Granularity string

const (
	// GranularityMessage indexes each visible user message, assistant message, tool call, and
	// tool result as an independent unit.
	GranularityMessage Granularity = "message"
	// GranularityExchange pairs each tool call with its matching tool result into one action unit.
	GranularityExchange Granularity = "exchange"
)

// MaxUnitTextBytes bounds one indexed unit's text so huge tool outputs cannot dominate indexing.
const MaxUnitTextBytes = 64 << 10

// MaxExactWireSeq is the largest message seq whose ReadBefore() = seq+1 remains an exact integer
// across IEEE-754 float64 JSON tool argument decoding (2^53 - 1 so ReadBefore <= 2^53).
const MaxExactWireSeq int64 = (1 << 53) - 1

// Row is one stored session_messages row.
type Row struct {
	Seq  int64
	Role string
	JSON []byte
}

// Unit is one retrievable visible historical unit with exact session + seq source binding.
type Unit struct {
	SessionID  string
	FirstSeq   int64
	LastSeq    int64
	CallID     string
	Ordinal    int
	ResultSeqs []int64
	Kind       Kind
	Tool       string
	Text       string
}

// Locator returns session#seq or session#first-last.
func (u Unit) Locator() string {
	if u.FirstSeq == u.LastSeq {
		return u.SessionID + "#" + strconv.FormatInt(u.FirstSeq, 10)
	}
	return u.SessionID + "#" + strconv.FormatInt(u.FirstSeq, 10) + "-" + strconv.FormatInt(u.LastSeq, 10)
}

// ExactLocator disambiguates parallel tool calls emitted on the same assistant seq.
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

// ReadBefore returns the exact `before` cursor to pass to read_thread(id=SessionID,
// transcript=true, before=ReadBefore) so the returned page includes LastSeq.
// Returns -1 when LastSeq < 0 or LastSeq > MaxExactWireSeq (so ReadBefore would overflow or lose
// unit precision on float64 JSON tool decoding).
func (u Unit) ReadBefore() int64 {
	if u.LastSeq < 0 || u.LastSeq > MaxExactWireSeq {
		return -1
	}
	return u.LastSeq + 1
}

// RoleBoundarySentinel, RoleToolMismatchSentinel, and RoleToolCorruptSentinel mark stored rows
// whose SQL role and JSON role disagreed or whose JSON payload failed strict decoding so both
// runtime and standalone extraction preserve tool-group boundaries and taint affected IDs/groups
// while never indexing or disclosing rejected content (CORE-SEC-UNRESOLVED-TOOL-RESULT-PROVENANCE).
const (
	RoleBoundarySentinel     = "__rawrecall_role_boundary__"
	RoleToolMismatchSentinel = "__rawrecall_tool_role_mismatch__"
	RoleToolCorruptSentinel  = "__rawrecall_tool_corrupt__"
)

// CanonicalRoleMatch returns true only when sqlRole and jsonRole are both non-empty, already
// lowercase with no surrounding whitespace or ASCII control characters (including NUL and U+000B),
// and strictly equal.
func CanonicalRoleMatch(sqlRole, jsonRole string) bool {
	if sqlRole == "" || jsonRole == "" || sqlRole != jsonRole {
		return false
	}
	if sqlRole != strings.ToLower(strings.TrimSpace(sqlRole)) {
		return false
	}
	for i := 0; i < len(sqlRole); i++ {
		if sqlRole[i] < 0x20 || sqlRole[i] == 0x7f {
			return false
		}
	}
	return true
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// trimJSONSpace trims only RFC 8259 JSON whitespace (SP, HTAB, LF, CR), refusing non-JSON
// whitespace such as U+000B (\v), U+000C (\f), NBSP, BOM, or NUL.
func trimJSONSpace(b []byte) []byte {
	start := 0
	for start < len(b) && isJSONSpace(b[start]) {
		start++
	}
	end := len(b)
	for end > start && isJSONSpace(b[end-1]) {
		end--
	}
	return b[start:end]
}

func parseHex4(b []byte) (uint16, bool) {
	if len(b) != 4 {
		return 0, false
	}
	var v uint16
	for _, c := range b {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= uint16(c - '0')
		case c >= 'a' && c <= 'f':
			v |= uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= uint16(c-'A') + 10
		default:
			return 0, false
		}
	}
	return v, true
}

// validateStrictJSONString verifies that trimmed is a single RFC 8259 JSON string literal whose
// bytes are valid UTF-8 and whose \uXXXX surrogate escapes are strictly paired, preventing lossy
// decoding from synthesizing U+FFFD while still allowing legitimate literal U+FFFD (raw UTF-8 or
// \uFFFD) and valid surrogate pairs.
func validateStrictJSONString(trimmed []byte) error {
	if len(trimmed) < 2 || trimmed[0] != '"' || trimmed[len(trimmed)-1] != '"' {
		return errors.New("expected JSON string")
	}
	if !utf8.Valid(trimmed) {
		return errors.New("invalid UTF-8 in JSON string")
	}
	i := 1
	end := len(trimmed) - 1
	for i < end {
		b := trimmed[i]
		if b == '"' {
			return errors.New("unescaped quote or trailing tokens in JSON string")
		}
		if b < 0x20 {
			return errors.New("unescaped control character in JSON string")
		}
		if b != '\\' {
			if b < utf8.RuneSelf {
				i++
				continue
			}
			_, size := utf8.DecodeRune(trimmed[i:end])
			i += size
			continue
		}
		if i+1 >= end {
			return errors.New("truncated escape in JSON string")
		}
		switch trimmed[i+1] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i += 2
		case 'u':
			if i+6 > end {
				return errors.New("truncated unicode escape in JSON string")
			}
			u1, ok := parseHex4(trimmed[i+2 : i+6])
			if !ok {
				return errors.New("invalid hex in unicode escape")
			}
			if u1 >= 0xDC00 && u1 <= 0xDFFF {
				return errors.New("unpaired low UTF-16 surrogate in JSON string")
			}
			if u1 >= 0xD800 && u1 <= 0xDBFF {
				if i+12 > end || trimmed[i+6] != '\\' || trimmed[i+7] != 'u' {
					return errors.New("unpaired high UTF-16 surrogate in JSON string")
				}
				u2, ok := parseHex4(trimmed[i+8 : i+12])
				if !ok || u2 < 0xDC00 || u2 > 0xDFFF {
					return errors.New("invalid low UTF-16 surrogate pair in JSON string")
				}
				i += 12
			} else {
				i += 6
			}
		default:
			return errors.New("invalid escape character in JSON string")
		}
	}
	return nil
}

func matchProtectedKey(key string, canonical []string) (string, bool) {
	for _, canon := range canonical {
		if strings.EqualFold(key, canon) {
			return canon, true
		}
	}
	return "", false
}

var (
	protectedMessageKeys  = []string{"role", "content", "name", "tool_call_id", "tool_calls", "origin"}
	protectedToolCallKeys = []string{"id", "name", "arguments"}
)

func isToolGroupMemberRole(role string) bool {
	return role == "tool" || role == RoleToolMismatchSentinel || role == RoleToolCorruptSentinel
}

func stripCallArgs(calls []protocol.ToolCall) []protocol.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]protocol.ToolCall, len(calls))
	for i, c := range calls {
		out[i] = protocol.ToolCall{ID: c.ID, Name: c.Name}
	}
	return out
}

func decodeStrictJSONString(raw json.RawMessage) (string, error) {
	trimmed := trimJSONSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' || trimmed[len(trimmed)-1] != '"' {
		return "", errors.New("expected JSON string")
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", err
	}
	return s, nil
}

func decodeStrictIdentityJSONString(raw json.RawMessage) (string, error) {
	trimmed := trimJSONSpace(raw)
	if err := validateStrictJSONString(trimmed); err != nil {
		return "", err
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", err
	}
	return s, nil
}

func decodeStrictToolCalls(raw json.RawMessage) ([]protocol.ToolCall, error) {
	trimmed := trimJSONSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, errors.New("expected JSON array for tool_calls")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, errors.New("expected array open")
	}
	var calls []protocol.ToolCall
	for dec.More() {
		var elemRaw json.RawMessage
		if err := dec.Decode(&elemRaw); err != nil {
			return nil, err
		}
		tc, err := decodeStrictToolCall(elemRaw)
		if err != nil {
			return nil, err
		}
		calls = append(calls, tc)
	}
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if d, ok := tok.(json.Delim); !ok || d != ']' {
		return nil, errors.New("expected array close")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing tokens in tool_calls")
	}
	return calls, nil
}

func decodeStrictToolCall(raw json.RawMessage) (protocol.ToolCall, error) {
	var tc protocol.ToolCall
	trimmed := trimJSONSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return tc, errors.New("expected JSON object for tool_call")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return tc, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return tc, errors.New("expected object open")
	}
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return tc, err
		}
		key, ok := kt.(string)
		if !ok {
			return tc, errors.New("expected string key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return tc, err
		}
		if canon, protected := matchProtectedKey(key, protectedToolCallKeys); protected {
			if key != canon || seen[canon] {
				return tc, errors.New("non-canonical or duplicate tool_call key")
			}
			seen[canon] = true
			switch canon {
			case "id":
				s, err := decodeStrictIdentityJSONString(val)
				if err != nil {
					return tc, err
				}
				tc.ID = s
			case "name":
				s, err := decodeStrictIdentityJSONString(val)
				if err != nil {
					return tc, err
				}
				tc.Name = s
			case "arguments":
				tc.Arguments = append(json.RawMessage(nil), val...)
			}
		}
	}
	if tok, err := dec.Token(); err != nil {
		return tc, err
	} else if d, ok := tok.(json.Delim); !ok || d != '}' {
		return tc, errors.New("expected object close")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return tc, errors.New("trailing tokens in tool_call")
	}
	return tc, nil
}

func decodeStrictMessageJSON(raw []byte) (protocol.Message, error) {
	var m protocol.Message
	trimmed := trimJSONSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return m, errors.New("expected JSON object for message")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return m, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return m, errors.New("expected object open")
	}
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return m, err
		}
		key, ok := kt.(string)
		if !ok {
			return m, errors.New("expected string key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return m, err
		}
		if canon, protected := matchProtectedKey(key, protectedMessageKeys); protected {
			if key != canon || seen[canon] {
				return m, errors.New("non-canonical or duplicate message key")
			}
			seen[canon] = true
			switch canon {
			case "role":
				s, err := decodeStrictIdentityJSONString(val)
				if err != nil {
					return m, err
				}
				m.Role = s
			case "content":
				s, err := decodeStrictJSONString(val)
				if err != nil {
					return m, err
				}
				m.Content = s
			case "name":
				s, err := decodeStrictIdentityJSONString(val)
				if err != nil {
					return m, err
				}
				m.Name = s
			case "tool_call_id":
				s, err := decodeStrictIdentityJSONString(val)
				if err != nil {
					return m, err
				}
				m.ToolCallID = s
			case "origin":
				s, err := decodeStrictIdentityJSONString(val)
				if err != nil {
					return m, err
				}
				m.Origin = s
			case "tool_calls":
				calls, err := decodeStrictToolCalls(val)
				if err != nil {
					return m, err
				}
				m.ToolCalls = calls
			}
		}
	}
	if tok, err := dec.Token(); err != nil {
		return m, err
	} else if d, ok := tok.(json.Delim); !ok || d != '}' {
		return m, errors.New("expected object close")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return m, errors.New("trailing tokens in message")
	}
	return m, nil
}

// DecodeRow decodes one stored row under the strict canonical role contract. Accepted rows return
// (msg, true) with hidden fields (such as reasoning or echo) discarded by projection. Rejected rows
// (malformed JSON, duplicate/non-canonical or Unicode-folded protected keys, invalid UTF-8/unpaired
// surrogate identity strings, non-string identity fields, SQL/JSON role disagreement, or tool rows
// carrying tool_calls) return a body-free sentinel message and false so both runtime and standalone
// paths preserve tool-group boundaries and taint affected call IDs or groups identically.
func DecodeRow(r Row) (protocol.Message, bool) {
	m, err := decodeStrictMessageJSON(r.JSON)
	if err != nil {
		if r.Role == "tool" {
			return protocol.Message{Role: RoleToolCorruptSentinel}, false
		}
		return protocol.Message{Role: RoleBoundarySentinel}, false
	}
	if !CanonicalRoleMatch(r.Role, m.Role) {
		if r.Role == "tool" {
			return protocol.Message{
				Role:       RoleToolMismatchSentinel,
				Name:       m.Name,
				ToolCallID: m.ToolCallID,
				ToolCalls:  stripCallArgs(m.ToolCalls),
			}, false
		}
		return protocol.Message{
			Role:       RoleBoundarySentinel,
			ToolCallID: m.ToolCallID,
			ToolCalls:  stripCallArgs(m.ToolCalls),
		}, false
	}
	if r.Role == "tool" && len(m.ToolCalls) > 0 {
		return protocol.Message{
			Role:       RoleToolCorruptSentinel,
			Name:       m.Name,
			ToolCallID: m.ToolCallID,
			ToolCalls:  stripCallArgs(m.ToolCalls),
		}, false
	}
	return m, true
}

// DecodeRows decodes stored rows strictly into visible protocol.Message values.
// Hidden fields (such as reasoning or echo) are discarded by struct projection; malformed rows and
// rows with SQL/JSON role disagreements are counted in skipped and preserved as body-free boundary
// or taint sentinels so Extract/ExtractWithLimits never bridges unrelated tool groups across a
// rejected row.
func DecodeRows(rows []Row) (msgs []protocol.Message, seqs []int64, skipped int) {
	msgs = make([]protocol.Message, 0, len(rows))
	seqs = make([]int64, 0, len(rows))
	for _, r := range rows {
		m, ok := DecodeRow(r)
		if !ok {
			skipped++
		}
		msgs = append(msgs, m)
		seqs = append(seqs, r.Seq)
	}
	return msgs, seqs, skipped
}

// Extract converts chronologically ordered visible messages of one session into retrievable units.
func Extract(sessionID string, msgs []protocol.Message, seqs []int64, g Granularity) []Unit {
	return ExtractWithLimits(sessionID, msgs, seqs, g, nil, 0)
}

type callIdentity struct {
	name       string
	governed   bool
	conflicted bool
}

func isExcludedToolName(name string) bool {
	return excludedTools[strings.ToLower(strings.TrimSpace(name))]
}

func markDuplicateRawGroupToolResults(msgs []protocol.Message, startIdx int, callIdentities map[string]callIdentity) bool {
	seenResult := map[string]int{}
	groupUnprovable := false
	for j := startIdx; j < len(msgs); j++ {
		r := msgs[j].Role
		if !isToolGroupMemberRole(r) {
			break
		}
		if r == RoleToolCorruptSentinel || r == RoleToolMismatchSentinel {
			groupUnprovable = true
			taintRawCalls(callIdentities, nil, msgs[j].ToolCalls)
			if tid := msgs[j].ToolCallID; tid != "" {
				prev := callIdentities[tid]
				prev.conflicted = true
				if isExcludedToolName(msgs[j].Name) {
					prev.governed = true
				}
				callIdentities[tid] = prev
			}
			continue
		}
		// Order-independent group preflight (SOL02-03): a tool row cannot issue tool_calls; even
		// when Extract/ExtractWithLimits is called directly without DecodeRows, taint all claimed
		// IDs and mark the group unprovable before any tool result in the group is emitted.
		if len(msgs[j].ToolCalls) > 0 {
			groupUnprovable = true
			taintRawCalls(callIdentities, nil, msgs[j].ToolCalls)
		}
		tid := msgs[j].ToolCallID
		if tid == "" {
			continue
		}
		if isExcludedToolName(msgs[j].Name) {
			prev := callIdentities[tid]
			prev.conflicted = true
			prev.governed = true
			callIdentities[tid] = prev
			continue
		}
		seenResult[tid]++
		if seenResult[tid] > 1 {
			prev := callIdentities[tid]
			prev.conflicted = true
			callIdentities[tid] = prev
		}
	}
	return groupUnprovable
}

func taintRawCalls(callIdentities map[string]callIdentity, pending map[string]int, toolCalls []protocol.ToolCall) {
	for _, c := range toolCalls {
		if c.ID == "" {
			continue
		}
		prev := callIdentities[c.ID]
		prev.conflicted = true
		if isExcludedToolName(c.Name) {
			prev.governed = true
		}
		callIdentities[c.ID] = prev
		if pending != nil {
			delete(pending, c.ID)
		}
	}
}

// ExtractWithLimits converts chronologically ordered visible messages into retrievable units while
// optionally capping each row's visible content (rowMsgLimits[i], <= 0 skips the row when
// rowMsgLimits != nil) and tool call arguments (maxArgsBytes, 0 means MaxUnitTextBytes) so only
// deliverable transcript prefixes are indexed.
func ExtractWithLimits(sessionID string, msgs []protocol.Message, seqs []int64, g Granularity, rowMsgLimits []int, maxArgsBytes int) []Unit {
	var units []Unit
	pending := map[string]int{}
	callIdentities := map[string]callIdentity{}
	groupUnprovable := false

	for i, m := range msgs {
		role := m.Role
		// Group-local call provenance (matching runtime/transcript.go groupRows): every non-tool
		// row starts a fresh tool group so a tool result can only be authorized by its own group's
		// assistant call (WP2-R2-SOL-02).
		if !isToolGroupMemberRole(role) {
			pending = map[string]int{}
			callIdentities = map[string]callIdentity{}
			groupUnprovable = markDuplicateRawGroupToolResults(msgs, i+1, callIdentities)
		}
		if role == RoleBoundarySentinel {
			taintRawCalls(callIdentities, pending, m.ToolCalls)
			continue
		}
		if role == RoleToolCorruptSentinel {
			groupUnprovable = true
			continue
		}
		if role == RoleToolMismatchSentinel {
			groupUnprovable = true
			taintRawCalls(callIdentities, pending, m.ToolCalls)
			if m.ToolCallID != "" {
				prev := callIdentities[m.ToolCallID]
				prev.conflicted = true
				callIdentities[m.ToolCallID] = prev
				delete(pending, m.ToolCallID)
			}
			continue
		}
		if m.Origin == OriginCognitiveHint || session.IsContextDelta(m) {
			continue
		}
		if m.Content == session.RemovedContent {
			continue
		}
		rowLimit := MaxUnitTextBytes
		rowDropped := false
		if rowMsgLimits != nil && i < len(rowMsgLimits) {
			if rowMsgLimits[i] <= 0 {
				rowDropped = true
			} else if rowMsgLimits[i] < rowLimit {
				rowLimit = rowMsgLimits[i]
			}
		}
		argsLimit := MaxUnitTextBytes
		if maxArgsBytes > 0 && maxArgsBytes < argsLimit {
			argsLimit = maxArgsBytes
		}
		seq := seqs[i]
		switch {
		case role == "user":
			taintRawCalls(callIdentities, pending, m.ToolCalls)
			if rowDropped {
				continue
			}
			content := cutUTF8(m.Content, rowLimit)
			if strings.TrimSpace(content) != "" {
				units = append(units, Unit{
					SessionID: sessionID,
					FirstSeq:  seq,
					LastSeq:   seq,
					Kind:      KindUser,
					Text:      content,
				})
			}
		case role == "assistant":
			if !rowDropped {
				content := cutUTF8(m.Content, rowLimit)
				if strings.TrimSpace(content) != "" {
					units = append(units, Unit{
						SessionID: sessionID,
						FirstSeq:  seq,
						LastSeq:   seq,
						Kind:      KindAssistant,
						Text:      content,
					})
				}
			}
			// Pre-register all tool call identities on this assistant row so duplicate IDs within
			// the same turn are detected as conflicted before indexing any call/result pair.
			for _, c := range m.ToolCalls {
				cname := strings.TrimSpace(c.Name)
				gov := isExcludedToolName(cname)
				if c.ID != "" {
					if prev, seen := callIdentities[c.ID]; seen {
						prev.conflicted = true
						if gov {
							prev.governed = true
						}
						callIdentities[c.ID] = prev
					} else {
						callIdentities[c.ID] = callIdentity{name: cname, governed: gov}
					}
				}
			}
			for ci, c := range m.ToolCalls {
				cname := strings.TrimSpace(c.Name)
				gov := isExcludedToolName(cname)
				if gov {
					continue
				}
				if c.ID != "" && callIdentities[c.ID].conflicted {
					continue
				}
				if rowDropped {
					continue
				}
				rawArgs := c.Arguments
				if len(rawArgs) > argsLimit {
					rawArgs = json.RawMessage(cutUTF8(string(rawArgs), argsLimit))
				}
				text := strings.TrimSpace(cname + " " + ArgsTextBounded(rawArgs, argsLimit))
				if text == "" {
					continue
				}
				kind := KindCall
				ord := 0
				if len(m.ToolCalls) > 1 {
					ord = ci + 1
				}
				if g == GranularityExchange {
					kind = KindAction
					if c.ID != "" {
						pending[c.ID] = len(units)
					}
				}
				units = append(units, Unit{
					SessionID: sessionID,
					FirstSeq:  seq,
					LastSeq:   seq,
					CallID:    c.ID,
					Ordinal:   ord,
					Kind:      kind,
					Tool:      cname,
					Text:      cutUTF8(text, MaxUnitTextBytes),
				})
			}
		case role == "tool":
			taintRawCalls(callIdentities, pending, m.ToolCalls)
			if groupUnprovable {
				continue
			}
			resName := strings.TrimSpace(m.Name)
			if isExcludedToolName(resName) {
				continue
			}
			// Strict positive identification matching runtime/transcript.go (WP2-R2-SOL-02):
			// never trust m.Name alone; require a non-empty ToolCallID paired to a non-governed,
			// non-conflicted assistant call within the current tool group.
			if strings.TrimSpace(m.ToolCallID) == "" {
				continue
			}
			cid, hasCall := callIdentities[m.ToolCallID]
			if !hasCall || cid.governed || cid.conflicted || cid.name == "" || isExcludedToolName(cid.name) {
				continue
			}
			if resName != "" && resName != cid.name {
				continue
			}
			toolName := cid.name
			if rowDropped {
				continue
			}
			content := cutUTF8(m.Content, rowLimit)
			text := ResultTextBounded(content, rowLimit)
			if strings.TrimSpace(text) == "" {
				continue
			}
			if g == GranularityExchange && m.ToolCallID != "" {
				if j, ok := pending[m.ToolCallID]; ok {
					u := &units[j]
					u.Text = cutUTF8(u.Text+"\n"+text, MaxUnitTextBytes)
					if seq > u.LastSeq {
						u.LastSeq = seq
					}
					u.ResultSeqs = append(u.ResultSeqs, seq)
					delete(pending, m.ToolCallID)
					continue
				}
			}
			units = append(units, Unit{
				SessionID:  sessionID,
				FirstSeq:   seq,
				LastSeq:    seq,
				CallID:     m.ToolCallID,
				ResultSeqs: []int64{seq},
				Kind:       KindResult,
				Tool:       toolName,
				Text:       cutUTF8(text, rowLimit),
			})
		}
	}
	return units
}

func cutUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func decodeJSONLossless(raw []byte, out any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing json tokens or non-json suffix")
	}
	return nil
}

// ArgsText renders JSON tool arguments as sorted key-value scalar lines while preserving exact
// >53-bit integers via json.Number and bounding flattened text during writing.
func ArgsText(raw json.RawMessage) string {
	return ArgsTextBounded(raw, MaxUnitTextBytes)
}

// ArgsTextBounded renders JSON tool arguments bounded to maxBytes during flattening.
func ArgsTextBounded(raw json.RawMessage, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = MaxUnitTextBytes
	}
	var v any
	if err := decodeJSONLossless(raw, &v); err != nil {
		return cutUTF8(string(raw), maxBytes)
	}
	return valueTextBounded(v, "", maxBytes)
}

const (
	runtimeDeadlineKey  = "deadline"
	runtimeDeadlineLine = "\n[runtime] deadline: "
)

// ResultText renders a tool result as plain text while stripping runtime deadline bookkeeping and
// bounding flattened text during writing.
func ResultText(content string) string {
	return ResultTextBounded(content, MaxUnitTextBytes)
}

// ResultTextBounded renders a tool result bounded to maxBytes during flattening.
func ResultTextBounded(content string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = MaxUnitTextBytes
	}
	trimmed := strings.TrimSpace(content)
	if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' {
		var v map[string]any
		if decodeJSONLossless([]byte(trimmed), &v) == nil {
			return valueTextBounded(v, runtimeDeadlineKey, maxBytes)
		}
	}
	if i := strings.LastIndex(content, runtimeDeadlineLine); i >= 0 && !strings.Contains(content[i+len(runtimeDeadlineLine):], "\n") {
		return cutUTF8(content[:i], maxBytes)
	}
	return cutUTF8(content, maxBytes)
}

func valueTextBounded(v any, skip string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	var b strings.Builder
	walkScalarsBounded(v, skip, func(key string, x any) bool {
		if b.Len() >= maxBytes {
			return false
		}
		if b.Len() > 0 {
			if b.Len()+1 > maxBytes {
				return false
			}
			b.WriteByte('\n')
		}
		writeScalarBounded(&b, key, x, maxBytes)
		return b.Len() < maxBytes
	})
	return cutUTF8(b.String(), maxBytes)
}

func walkScalarsBounded(v any, skip string, emit func(key string, x any) bool) {
	stopped := false
	var walk func(key string, v any, depth int)
	walk = func(key string, v any, depth int) {
		if stopped {
			return
		}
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
				if stopped {
					return
				}
			}
		case []any:
			for _, e := range x {
				walk(key, e, depth+1)
				if stopped {
					return
				}
			}
		case nil:
		default:
			if !emit(key, x) {
				stopped = true
			}
		}
	}
	walk("", v, 0)
}

func writeScalarBounded(b *strings.Builder, key string, x any, maxBytes int) {
	rem := maxBytes - b.Len()
	if rem <= 0 {
		return
	}
	if key != "" {
		prefix := key + ": "
		if len(prefix) >= rem {
			b.WriteString(cutUTF8(prefix, rem))
			return
		}
		b.WriteString(prefix)
		rem -= len(prefix)
	}
	val := fmt.Sprint(x)
	if len(val) > rem {
		val = cutUTF8(val, rem)
	}
	b.WriteString(val)
}

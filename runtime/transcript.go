package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/edynasty/LumenCortex/internal/rawrecall"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

// Bounds of one transcript page read_thread returns (plan T2-S1, DATA_AND_FAILURES §4: a page never
// splits a tool group; one group over the bound is returned as oversize and incomplete). Initial
// mechanism bounds, not tuned values.
const (
	transcriptMaxMessages  = 40
	transcriptMaxBytes     = 32 << 10
	transcriptMessageBytes = 4 << 10
	transcriptArgsBytes    = 1 << 10
	// transcriptGroupScan bounds the rows read further back to find where a group larger than a page
	// starts.
	transcriptGroupScan = 500
	// transcriptOverhead is what one message costs on a page besides its text.
	transcriptOverhead = 64
)

// transcriptRequest is what read_thread asked for: a page (want) of the messages before seq before,
// the newest page when before is negative.
type transcriptRequest struct {
	want   bool
	before int64
}

// threadTranscript is one page of a session's visible messages, oldest first. Only what the provider
// was shown is projected: role, text, tool calls and the tool call a result answers. Nothing else a
// stored row may hold (an echo, reasoning) is read into it.
type threadTranscript struct {
	Messages []transcriptMessage `json:"messages"`
	// NextBefore is the seq to pass as before for the next older page, -1 when there is none.
	NextBefore int64 `json:"nextBefore"`
	HasMore    bool  `json:"hasMore"`
	// Complete is false when a message on the page is cut or the page is part of an oversize group.
	Complete bool `json:"complete"`
	// Oversize marks a page that is one tool group larger than a page: GroupFirst..GroupLast locate the
	// whole group; the page holds its first messages, cut.
	Oversize   bool  `json:"oversize,omitempty"`
	GroupFirst int64 `json:"groupFirst,omitempty"`
	GroupLast  int64 `json:"groupLast,omitempty"`
}

type transcriptMessage struct {
	Seq        int64            `json:"seq"`
	Role       string           `json:"role"`
	Content    string           `json:"content,omitempty"`
	ToolCalls  []transcriptCall `json:"toolCalls,omitempty"`
	ToolCallID string           `json:"toolCallId,omitempty"`
	Origin     string           `json:"origin,omitempty"`
	// Cut marks a message whose text or arguments were shortened on this page.
	Cut bool `json:"cut,omitempty"`
}

type transcriptCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args,omitempty"`
}

// governedTranscriptTools lists tools whose raw arguments and results are withheld on Agent
// read_thread transcript pages so governed note withholding (source_missing / withdrawn) and
// cached derivative read-back snapshots cannot bypass structured applicability rules (WP2-SOL-04).
// read_output is here because only the session that ran a command reads what its result cut.
var governedTranscriptTools = map[string]bool{
	"note_write":     true,
	"recall":         true,
	"read_thread":    true,
	"read_knowledge": true,
	"read_output":    true,
}

// maintenanceTranscriptTools are the governed tools whose results copy note text, and read_output. A
// maintenance projection withholds their arguments and results, except that a note_write which made a note
// the projection shows is rendered from that note (keepShown). It keeps read_knowledge history
// (WP2-R2-SOL-01).
var maintenanceTranscriptTools = map[string]bool{
	"note_write":  true,
	"recall":      true,
	"read_thread": true,
	"read_output": true,
}

// transcriptGovernance is what one reader of a transcript page may not see; nil withholds nothing.
type transcriptGovernance struct {
	tools map[string]bool
	// keepShown keeps the note_write that made one of notes, the notes the reader is shown now by id.
	keepShown bool
	notes     map[string]taskstate.Note
	// shown are the note_write calls of the tool group being projected that made one of notes, by call id.
	shown map[string]shownNoteWrite
}

// shownNoteWrite is what a reader sees of a note_write: both texts come from the note it is shown, none
// from the stored row, which may hold more than the decoded call (a repeated field, a cite before it was
// cleaned, hook feedback).
type shownNoteWrite struct{ args, result string }

var (
	agentTranscriptGovernance       = &transcriptGovernance{tools: governedTranscriptTools}
	maintenanceTranscriptGovernance = &transcriptGovernance{tools: maintenanceTranscriptTools, keepShown: true}
)

// governs reports whether the call callID to the tool name, and its result, are withheld.
func (g *transcriptGovernance) governs(name, callID string) bool {
	if _, ok := g.shown[callID]; ok && name == "note_write" {
		return false
	}
	return g.tools[strings.ToLower(strings.TrimSpace(name))]
}

// forThread is g for a thread whose notes the reader is shown as views (threadctx.Apply).
func (g *transcriptGovernance) forThread(notes []taskstate.Note, views []ThreadNote) *transcriptGovernance {
	if g == nil || !g.keepShown {
		return g
	}
	visible := map[string]taskstate.Note{}
	for i, n := range notes {
		if views[i].Text == n.Text {
			visible[n.ID] = n
		}
	}
	return &transcriptGovernance{tools: g.tools, notes: visible}
}

// forGroup is g for one tool group. A note_write is shown when it is the only call and has the only result
// of its id, and that result holds the version of a note the reader is shown.
func (g *transcriptGovernance) forGroup(rows []session.Message) *transcriptGovernance {
	if len(g.notes) == 0 {
		return g
	}
	calls, results := map[string]int{}, map[string]int{}
	made := map[string]taskstate.Note{}
	for _, r := range rows {
		m, _ := rawrecall.DecodeRow(rawrecall.Row{Seq: r.Seq, Role: r.Role, JSON: r.JSON})
		for _, c := range m.ToolCalls {
			calls[c.ID]++
			if c.Name != "note_write" {
				calls[c.ID]++ // the id is not that of a note_write alone
			}
		}
		if m.ToolCallID == "" {
			continue
		}
		results[m.ToolCallID]++
		var out struct {
			Note taskstate.Note `json:"note"`
		}
		// The result object may be followed by hook feedback.
		if m.Name != "note_write" || json.NewDecoder(strings.NewReader(m.Content)).Decode(&out) != nil {
			continue
		}
		n, ok := g.notes[out.Note.ID]
		if ok && taskstate.EntryRef(taskstate.EntryNote, n.ID, n) == taskstate.EntryRef(taskstate.EntryNote, n.ID, out.Note) {
			made[m.ToolCallID] = n
		}
	}
	shown := map[string]shownNoteWrite{}
	for id, n := range made {
		if calls[id] == 1 && results[id] == 1 {
			shown[id] = showNoteWrite(n)
		}
	}
	return &transcriptGovernance{tools: g.tools, notes: g.notes, shown: shown}
}

func showNoteWrite(n taskstate.Note) shownNoteWrite {
	in := map[string]any{"text": n.Text}
	if len(n.Cites) > 0 {
		paths := make([]string, len(n.Cites))
		for i, c := range n.Cites {
			paths[i] = c.Path
		}
		in["cites"] = paths
	}
	args, _ := json.Marshal(in)
	result, _ := json.Marshal(map[string]any{"note": n})
	return shownNoteWrite{args: string(args), result: string(result)}
}

type transcriptCallIdentity struct {
	name       string
	governed   bool
	conflicted bool
}

// onTranscriptSuffixBytesRead is an unexported test-only observer hook (nil in production)
// notified with the exact raw JSON bytes transferred by Store.ReadToolSuffixWithinBudget so tests
// can directly observe SQLite-to-Go suffix transfers on over-cap and non-tool stop rows (SOL02-04).
var onTranscriptSuffixBytesRead atomic.Pointer[func(int)]

func recordTranscriptSuffixBytesRead(n int) {
	if fn := onTranscriptSuffixBytesRead.Load(); fn != nil && *fn != nil {
		(*fn)(n)
	}
}

// groupSuffixFetcher fetches consecutive stored SQL role="tool" rows at seq >= before that belong
// to the page's newest tool group, strictly bounded by transcriptGroupScan total group rows and
// maxRawRecallTotalBytes cumulative JSON bytes. Returning complete=false means group-wide
// uniqueness could not be proved within the frozen caps (fail closed). Suffix rows are used for
// provenance metadata only and are never returned to the caller.
type groupSuffixFetcher func(prefixLen, prefixBytes int) (suffix []session.Message, complete bool, err error)

// transcriptPage reads the page of sessionID's messages before before (the newest when negative):
// the newest whole tool groups that fit the bounds. A group starts at any row that is not a tool
// result; the results that follow belong to it.
func (e *Engine) transcriptPage(ctx context.Context, sessionID string, before int64) (threadTranscript, error) {
	return e.transcriptPageForReader(ctx, sessionID, before, nil)
}

func (e *Engine) transcriptPageForReader(ctx context.Context, sessionID string, before int64, gov *transcriptGovernance) (threadTranscript, error) {
	rows, err := e.store.MessagesBefore(ctx, sessionID, before, transcriptMaxMessages)
	if err != nil {
		return threadTranscript{}, err
	}
	var fetchSuffix groupSuffixFetcher
	if gov != nil && before >= 0 {
		fetchSuffix = func(prefixLen, prefixBytes int) ([]session.Message, bool, error) {
			maxRows := transcriptGroupScan - prefixLen
			maxBytes := maxRawRecallTotalBytes - prefixBytes
			suffix, rawBytes, complete, err := e.store.ReadToolSuffixWithinBudget(ctx, sessionID, before, maxRows, maxBytes)
			recordTranscriptSuffixBytesRead(rawBytes)
			if err != nil {
				return nil, false, err
			}
			return suffix, complete, nil
		}
	}
	page, _, err := assembleTranscriptPage(rows, func() ([]session.Message, bool, error) {
		backRows, err := e.store.MessagesBefore(ctx, sessionID, before, transcriptGroupScan)
		return backRows, true, err
	}, fetchSuffix, gov)
	if err != nil {
		return threadTranscript{}, err
	}
	if len(page.Messages) == 0 {
		return page, nil
	}
	return e.finishPage(ctx, sessionID, page)
}

// assembleTranscriptPage groups and projects a transcript page from rows using the exact same
// grouping, oversize share sizing, and governed-tool redaction rules for both direct read_thread
// and budgeted recall deliverability verification. When the newest group requires a backscan,
// fetchOversize supplies the wider window and reports whether it completed within bounds. When
// gov is set and the newest group may continue at seq >= before, fetchSuffix performs
// a bounded metadata-only suffix check to prove group-wide tool-result uniqueness.
func assembleTranscriptPage(
	rows []session.Message,
	fetchOversize func() ([]session.Message, bool, error),
	fetchSuffix groupSuffixFetcher,
	gov *transcriptGovernance,
) (threadTranscript, bool, error) {
	page := threadTranscript{NextBefore: -1, Complete: true, Messages: []transcriptMessage{}}
	if len(rows) == 0 {
		return page, true, nil
	}
	groups := groupRows(rows)
	// Take whole groups, newest first, while they fit; a leading partial group (its start is older
	// than the rows read) is never taken: the next page starts with it.
	count, size, first := 0, 0, len(groups)
	for i := len(groups) - 1; i >= 0; i-- {
		g := groups[i]
		if !g.started {
			break
		}
		n, b := len(g.rows), g.bytes(transcriptMessageBytes)
		if count+n > transcriptMaxMessages || size+b > transcriptMaxBytes {
			break
		}
		count, size, first = count+n, size+b, i
	}
	if first == len(groups) {
		// The newest group alone does not fit, or its start is older than a page: return it oversize.
		g := groups[len(groups)-1]
		if !g.started {
			if fetchOversize == nil {
				return threadTranscript{}, false, nil
			}
			backRows, complete, err := fetchOversize()
			if err != nil {
				return threadTranscript{}, false, err
			}
			if !complete || len(backRows) == 0 {
				return threadTranscript{}, false, nil
			}
			backGroups := groupRows(backRows)
			g = backGroups[len(backGroups)-1]
		}
		oversize := threadTranscript{
			Oversize:   true,
			Complete:   false,
			GroupFirst: g.rows[0].Seq,
			GroupLast:  g.rows[len(g.rows)-1].Seq,
		}
		shown := g.rows[:min(len(g.rows), transcriptMaxMessages)]
		share := max(256, transcriptMaxBytes/len(shown)-transcriptOverhead)
		var calls map[string]transcriptCallIdentity
		unprovable := false
		groupGov := gov
		if gov != nil {
			var err error
			groupGov = gov.forGroup(g.rows)
			calls, unprovable, err = prepareGroupProvenance(g, true, fetchSuffix, groupGov)
			if err != nil {
				return threadTranscript{}, false, err
			}
		}
		for _, r := range shown {
			oversize.Messages = append(oversize.Messages, projectMessageForReader(r, share, groupGov, calls, unprovable))
		}
		oversize.NextBefore = oversize.GroupFirst
		return oversize, true, nil
	}
	for gi := first; gi < len(groups); gi++ {
		g := groups[gi]
		// Scope call identities strictly per tool group so a tool result can only be positively
		// authorized by its own group's assistant call and can never borrow an older group's ID.
		var calls map[string]transcriptCallIdentity
		unprovable := false
		groupGov := gov
		if gov != nil {
			var err error
			groupGov = gov.forGroup(g.rows)
			calls, unprovable, err = prepareGroupProvenance(g, gi == len(groups)-1, fetchSuffix, groupGov)
			if err != nil {
				return threadTranscript{}, false, err
			}
		}
		for _, r := range g.rows {
			m := projectMessageForReader(r, transcriptMessageBytes, groupGov, calls, unprovable)
			page.Complete = page.Complete && !m.Cut
			page.Messages = append(page.Messages, m)
		}
	}
	page.NextBefore = page.Messages[0].Seq
	return page, true, nil
}

// finishPage sets HasMore via a zero-body existence probe, and NextBefore to -1 when nothing is
// older than the page (WP2-R2-SOL-03).
func (e *Engine) finishPage(ctx context.Context, sessionID string, page threadTranscript) (threadTranscript, error) {
	hasMore, err := e.store.HasMessageBefore(ctx, sessionID, page.NextBefore)
	if err != nil {
		return threadTranscript{}, err
	}
	page.HasMore = hasMore
	if !page.HasMore {
		page.NextBefore = -1
	}
	return page, nil
}

// rowGroup is one assistant or user row and the tool results after it. started is false for the
// tool results at the head of the rows read, whose own start is older.
type rowGroup struct {
	rows    []session.Message
	started bool
}

func (g rowGroup) bytes(perMessage int) int {
	n := 0
	for _, r := range g.rows {
		n += min(len(r.JSON), perMessage+transcriptArgsBytes) + transcriptOverhead
	}
	return n
}

func groupRows(rows []session.Message) []rowGroup {
	var groups []rowGroup
	for _, r := range rows {
		if r.Role == "tool" && len(groups) > 0 {
			groups[len(groups)-1].rows = append(groups[len(groups)-1].rows, r)
			continue
		}
		groups = append(groups, rowGroup{rows: []session.Message{r}, started: r.Role != "tool"})
	}
	return groups
}

// projectMessage is the visible part of one stored row, its text cut to maxBytes and each call's
// arguments to transcriptArgsBytes. A row that does not decode is shown by role and seq only, cut.
func projectMessage(r session.Message, maxBytes int) transcriptMessage {
	return projectMessageForReader(r, maxBytes, nil, nil, false)
}

func groupHasToolRow(rows []session.Message) bool {
	for _, r := range rows {
		if r.Role == "tool" {
			return true
		}
	}
	return false
}

func groupNeedsSuffixPreflight(rows []session.Message) bool {
	if groupHasToolRow(rows) {
		return true
	}
	if len(rows) == 0 {
		return false
	}
	// A cursor-adjacent prefix ending on an assistant (or non-tool) row carrying tool_calls can
	// still have conflicting, governed, corrupt, or over-budget tool rows past the exclusive
	// before cursor (CORE-WP2-RR-01).
	m, ok := rawrecall.DecodeRow(rawrecall.Row{Seq: rows[0].Seq, Role: rows[0].Role, JSON: rows[0].JSON})
	return ok && len(m.ToolCalls) > 0
}

func groupRawBytes(rows []session.Message) int {
	total := 0
	for _, r := range rows {
		total += len(r.JSON)
	}
	return total
}

func prepareGroupProvenance(
	g rowGroup,
	isCursorAdjacent bool,
	fetchSuffix groupSuffixFetcher,
	gov *transcriptGovernance,
) (map[string]transcriptCallIdentity, bool, error) {
	calls := map[string]transcriptCallIdentity{}
	unprovable := false
	var suffix []session.Message
	if isCursorAdjacent && fetchSuffix != nil && g.started && groupNeedsSuffixPreflight(g.rows) {
		var complete bool
		var err error
		suffix, complete, err = fetchSuffix(len(g.rows), groupRawBytes(g.rows))
		if err != nil {
			return nil, false, err
		}
		if !complete {
			unprovable = true
		}
	}
	if markDuplicateGroupToolResults(g.rows, suffix, calls, gov) {
		unprovable = true
	}
	return calls, unprovable, nil
}

// markDuplicateGroupToolResults pre-scans a single tool group (plus any bounded stored suffix rows
// belonging to the same group past an exclusive before cursor) and marks any ToolCallID claimed by
// more than one tool row or by any role-mismatched/governed-named tool row as conflicted. Returns
// true if any SQL role="tool" row failed strict decoding, making group-wide uniqueness unprovable
// (CORE-SEC-UNRESOLVED-TOOL-RESULT-PROVENANCE).
func markDuplicateGroupToolResults(rows, suffix []session.Message, calls map[string]transcriptCallIdentity, gov *transcriptGovernance) bool {
	seenResult := make(map[string]int, len(rows)+len(suffix))
	groupUnprovable := false
	scan := func(r session.Message) {
		m, ok := rawrecall.DecodeRow(rawrecall.Row{Seq: r.Seq, Role: r.Role, JSON: r.JSON})
		if m.Role == rawrecall.RoleToolCorruptSentinel || m.Role == rawrecall.RoleToolMismatchSentinel {
			groupUnprovable = true
			taintTranscriptCalls(calls, m.ToolCalls, gov)
			if m.ToolCallID != "" {
				prev := calls[m.ToolCallID]
				prev.conflicted = true
				if gov.governs(m.Name, m.ToolCallID) {
					prev.governed = true
				}
				calls[m.ToolCallID] = prev
			}
			return
		}
		if !ok {
			taintTranscriptCalls(calls, m.ToolCalls, gov)
			if m.ToolCallID != "" {
				prev := calls[m.ToolCallID]
				prev.conflicted = true
				calls[m.ToolCallID] = prev
			}
			return
		}
		// Order-independent group preflight (SOL02-03): taint non-assistant tool_calls across
		// prefix and bounded suffix before emitting any tool result in the group.
		if m.Role != "assistant" && len(m.ToolCalls) > 0 {
			taintTranscriptCalls(calls, m.ToolCalls, gov)
			if m.Role == "tool" {
				groupUnprovable = true
			}
		}
		if m.Role != "tool" {
			return
		}
		if m.ToolCallID == "" {
			return
		}
		if gov.governs(m.Name, m.ToolCallID) {
			prev := calls[m.ToolCallID]
			prev.conflicted = true
			prev.governed = true
			calls[m.ToolCallID] = prev
			return
		}
		seenResult[m.ToolCallID]++
		if seenResult[m.ToolCallID] > 1 {
			prev := calls[m.ToolCallID]
			prev.conflicted = true
			calls[m.ToolCallID] = prev
		}
	}
	for _, r := range rows {
		scan(r)
	}
	for _, r := range suffix {
		scan(r)
	}
	return groupUnprovable
}

func taintTranscriptCalls(calls map[string]transcriptCallIdentity, toolCalls []protocol.ToolCall, gov *transcriptGovernance) {
	if calls == nil {
		return
	}
	for _, c := range toolCalls {
		if c.ID == "" {
			continue
		}
		prev := calls[c.ID]
		prev.conflicted = true
		if gov.governs(c.Name, c.ID) {
			prev.governed = true
		}
		calls[c.ID] = prev
	}
}

func projectMessageForReader(r session.Message, maxBytes int, gov *transcriptGovernance, calls map[string]transcriptCallIdentity, unprovable bool) transcriptMessage {
	out := transcriptMessage{Seq: r.Seq, Role: r.Role}
	var m protocol.Message
	var isAssistantRow bool
	if gov != nil {
		decoded, ok := rawrecall.DecodeRow(rawrecall.Row{Seq: r.Seq, Role: r.Role, JSON: r.JSON})
		if !ok {
			// Conservative handling of malformed JSON, non-canonical keys, or SQL/JSON role
			// disagreement (CORE-SEC-UNRESOLVED-TOOL-RESULT-PROVENANCE): withhold content and taint
			// any embedded ToolCalls/ToolCallID so they can never authorize downstream tool results.
			taintTranscriptCalls(calls, decoded.ToolCalls, gov)
			if calls != nil && decoded.ToolCallID != "" {
				prev := calls[decoded.ToolCallID]
				prev.conflicted = true
				calls[decoded.ToolCallID] = prev
			}
			out.Cut = true
			return out
		}
		m = decoded
		out.ToolCallID, out.Origin = m.ToolCallID, m.Origin
		isAssistantRow = m.Role == "assistant"
		if m.Role == "tool" {
			// Positive identification for tool results: never trust a tool result's self-declared
			// Name alone. Unresolved ToolCallID, empty ToolCallID, unprovable group suffix/corrupt
			// sibling, governed/conflicted paired call, or any result/call name mismatch fails
			// closed by withholding the body.
			taintTranscriptCalls(calls, m.ToolCalls, gov)
			resName := strings.TrimSpace(m.Name)
			if unprovable || gov.governs(resName, m.ToolCallID) || strings.TrimSpace(m.ToolCallID) == "" || calls == nil {
				out.Cut = true
				return out
			}
			cid, hasCall := calls[m.ToolCallID]
			if !hasCall || cid.governed || cid.conflicted || cid.name == "" || gov.governs(cid.name, m.ToolCallID) {
				out.Cut = true
				return out
			}
			if resName != "" && resName != cid.name {
				out.Cut = true
				return out
			}
			if w, ok := gov.shown[m.ToolCallID]; ok {
				m.Content = w.result
			}
		}
	} else {
		if err := json.Unmarshal(r.JSON, &m); err != nil {
			out.Cut = true
			return out
		}
		out.ToolCallID, out.Origin = m.ToolCallID, m.Origin
		isAssistantRow = r.Role == "assistant"
	}
	// Every reader takes notes from the thread's Task State, where their applicability is decided.
	if session.IsContextDelta(m) {
		out.Cut = true
		return out
	}
	out.Content = threadctx.Cut(m.Content, maxBytes)
	out.Cut = len(out.Content) != len(m.Content)
	// Pre-register all call identities on this row before projecting any call so duplicate
	// call IDs within an assistant turn are detected independently of call ordering (SOL02-03).
	if calls != nil {
		for _, c := range m.ToolCalls {
			if c.ID == "" {
				continue
			}
			cname := strings.TrimSpace(c.Name)
			governed := gov.governs(cname, c.ID)
			if !isAssistantRow {
				prev := calls[c.ID]
				prev.conflicted = true
				if governed {
					prev.governed = true
				}
				calls[c.ID] = prev
			} else if prev, seen := calls[c.ID]; seen {
				// Any duplicate call ID within the same tool group is ambiguous (WP2-R2-SOL-02).
				prev.conflicted = true
				if governed {
					prev.governed = true
				}
				calls[c.ID] = prev
			} else {
				calls[c.ID] = transcriptCallIdentity{name: cname, governed: governed}
			}
		}
	}
	for _, c := range m.ToolCalls {
		if gov != nil && (gov.governs(c.Name, c.ID) || unprovable || !isAssistantRow || (calls != nil && c.ID != "" && (calls[c.ID].governed || calls[c.ID].conflicted))) {
			out.Cut = true
			out.ToolCalls = append(out.ToolCalls, transcriptCall{ID: c.ID, Name: c.Name})
			continue
		}
		raw := string(c.Arguments)
		if gov != nil {
			if w, ok := gov.shown[c.ID]; ok {
				raw = w.args
			}
		}
		args := threadctx.Cut(raw, transcriptArgsBytes)
		out.Cut = out.Cut || len(args) != len(raw)
		out.ToolCalls = append(out.ToolCalls, transcriptCall{ID: c.ID, Name: c.Name, Args: args})
	}
	return out
}

package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// Public projection constants of Host API 1.1 (see hostapi/projection.go). Core names the kinds, so a
// host maps them without re-deriving them from stored rows.
const (
	HostMessageUserInput     = "user_input"
	HostMessageAssistant     = "assistant"
	HostMessageToolCall      = "tool_call"
	HostMessageToolResult    = "tool_result"
	HostMessageRuntimeNotice = "runtime_notice"
	HostMessageTaskResult    = "task_result"
	HostMessageUnknown       = "unknown"

	HostContentVisible     = "visible"
	HostContentWithheld    = "withheld"
	HostContentOmitted     = "omitted"
	HostContentUnavailable = "unavailable"
)

// Bounds of the host projections. A caller may request less per item or page; these are the maxima.
const (
	MaxHostProjectionItems = 200
	MaxHostMessageText     = 64 << 10
	MaxHostDisplayThought  = 16 << 10
	MaxHostTaskText        = 16 << 10
	MaxHostProjectionPage  = 512 << 10
	MaxHostTaskNotices     = 200
	MaxHostTaskStateBytes  = 4 << 20
	MaxHostTaskResultFinal = 16 << 10
	// maxHostProjectionOverhead is the room one projected entry may take besides its stored content.
	maxHostProjectionOverhead = 160
	// maxHostIdentityBytes bounds the rows of one page read only for the calls they name.
	maxHostIdentityBytes = 4 << 20
)

// HostMessageQuery bounds one typed transcript page. Before is the exclusive seq cursor (negative:
// newest). MaxContentBytes bounds one row's stored JSON that is materialized; MaxPageBytes bounds the
// stored content of the page.
type HostMessageQuery struct {
	Before          int64
	Limit           int
	MaxContentBytes int
	MaxPageBytes    int
	// Only clients with a separate display slot may request public thought text.
	IncludeDisplayThoughts bool
	// IncludeCallDetails adds what each call acts on and how it ended (host_tool_calls.go), and names the
	// calls of a row whose arguments or output pass MaxContentBytes. Only for callers that may read them.
	IncludeCallDetails bool
}

// HostMessage is one typed, bounded projection of a stored row.
type HostMessage struct {
	Seq             int64
	Kind            string
	Origin          string
	ContentState    string
	ContentType     string
	Text            string
	TextBytes       int
	DisplayThought  string `json:"-"`
	RowBytes        int
	ToolCalls       []HostToolCall
	ToolCallID      string
	ToolName        string
	ToolOutputBytes int
	ToolOutcome     string
	ToolExitCode    *int
	ToolDurationMS  int64
	Notice          *HostNoticeMarker
	TaskResult      *HostTaskResultMarker
	Omitted         string
}

// HostToolCall is a tool call's public identity: id and name, never arguments. Target and MoreTargets are
// set only with IncludeCallDetails.
type HostToolCall struct {
	ID          string
	Name        string
	ArgsBytes   int
	Target      string
	MoreTargets int
}

// HostNoticeMarker is the typed marker of a runtime notice row.
type HostNoticeMarker struct {
	NotificationID string
	Source         string
	SourceID       string
	Status         string
	Generation     int64
	Pull           string
}

// HostTaskResultMarker is the typed reference of a task_result row; the child's answer is read with
// task.result.get.
type HostTaskResultMarker struct {
	TaskID         string
	SessionID      string
	Status         string
	Withdrawn      bool
	ErrorKind      string
	NotificationID string
}

// HostMessagePage is one bounded typed transcript page (oldest first within the page).
type HostMessagePage struct {
	Messages   []HostMessage
	HasMore    bool
	NextBefore int64
	// Withheld is the session's isolation code when the whole thread cannot be projected; every entry
	// then has ContentState unavailable.
	Withheld string
}

// HostMessagePage projects a session's transcript without loading a row the page will not carry and
// without exposing stored rows. It only reads.
func (e *Engine) HostMessagePage(ctx context.Context, sessionID string, q HostMessageQuery) (HostMessagePage, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return HostMessagePage{}, err
	}
	limit := q.Limit
	if limit <= 0 || limit > MaxHostProjectionItems {
		limit = 100
	}
	maxContent := q.MaxContentBytes
	if maxContent <= 0 || maxContent > MaxHostMessageText {
		maxContent = MaxHostMessageText
	}
	maxPage := q.MaxPageBytes
	if maxPage <= 0 || maxPage > MaxHostProjectionPage {
		maxPage = MaxHostProjectionPage
	}
	refs, hasMore, err := e.store.HostMessageRefsBefore(ctx, sessionID, q.Before, limit)
	if err != nil {
		return HostMessagePage{}, err
	}
	// Choose the newest contiguous window whose stored content fits the page bound. A row over the
	// per-row bound carries no content, so it costs only its identity.
	keep, total := 0, 0
	for _, ref := range refs {
		size := maxHostProjectionOverhead
		if int64(maxContent) >= ref.Bytes {
			size += int(ref.Bytes)
		}
		if keep > 0 && total+size > maxPage {
			hasMore = true
			break
		}
		total += size
		keep++
	}
	if keep < len(refs) {
		hasMore = true
	}
	refs = refs[:keep]
	seqs := make([]int64, 0, len(refs))
	identity := int64(maxHostIdentityBytes)
	for _, ref := range refs {
		if ref.Bytes > int64(maxContent) {
			// What fills such a row is an argument or an output, which no entry carries: it costs the page
			// nothing more, and without it a large edit would be a nameless gap.
			if !q.IncludeCallDetails || ref.Role == "user" || ref.Bytes > identity {
				continue
			}
			identity -= ref.Bytes
		}
		seqs = append(seqs, ref.Seq)
	}
	rows, err := e.store.HostMessageRows(ctx, sessionID, seqs)
	if err != nil {
		return HostMessagePage{}, err
	}
	bySeq := make(map[int64]session.Message, len(rows))
	for _, row := range rows {
		bySeq[row.Seq] = row
	}
	projection, err := e.store.Projection(ctx, sessionID)
	if err != nil {
		return HostMessagePage{}, err
	}
	var slots []session.HostDisplaySlot
	if q.IncludeDisplayThoughts && len(seqs) > 0 && projection.Isolated == "" && !projection.Open {
		slots = make([]session.HostDisplaySlot, 0, len(refs))
	}
	page := HostMessagePage{Withheld: projection.Isolated, Messages: make([]HostMessage, 0, len(refs))}
	for _, ref := range refs {
		row, loaded := bySeq[ref.Seq]
		var (
			entry    HostMessage
			withheld = projection.Isolated != ""
		)
		if !withheld {
			_, withheld = slices.BinarySearch(projection.Withheld, ref.Seq)
		}
		if loaded {
			entry = projectHostRow(row, maxContent, q.IncludeCallDetails)
		} else {
			entry = HostMessage{Seq: ref.Seq, RowBytes: int(ref.Bytes), ContentState: HostContentOmitted, Omitted: "size", Kind: kindOfRole(ref.Role)}
		}
		entry.RowBytes = int(ref.Bytes)
		if projection.Isolated != "" {
			entry = HostMessage{Seq: ref.Seq, Kind: entry.Kind, Origin: entry.Origin, RowBytes: entry.RowBytes,
				ContentState: HostContentUnavailable, Omitted: projection.Isolated}
		} else if withheld {
			entry = HostMessage{Seq: ref.Seq, Kind: entry.Kind, Origin: entry.Origin, RowBytes: entry.RowBytes,
				ContentState: HostContentWithheld}
		}
		if slots != nil {
			size := maxHostProjectionOverhead
			if len(row.JSON) <= maxContent {
				size += len(row.JSON)
			}
			slots = append(slots, session.HostDisplaySlot{Seq: ref.Seq, Bytes: size,
				Eligible: entry.ContentState == HostContentVisible && (entry.Kind == HostMessageAssistant || entry.Kind == HostMessageToolCall)})
		}
		page.Messages = append(page.Messages, entry)
	}
	if len(slots) > 0 {
		thoughts, keep, err := e.store.HostDisplayThoughts(ctx, sessionID, slots, min(maxContent, MaxHostDisplayThought), maxPage)
		if err != nil {
			return HostMessagePage{}, err
		}
		if keep < len(page.Messages) {
			hasMore = true
			page.Messages = page.Messages[:keep]
		}
		for i := range page.Messages {
			page.Messages[i].DisplayThought = thoughts[page.Messages[i].Seq]
		}
	}
	slices.Reverse(page.Messages)
	if len(page.Messages) > 0 {
		page.NextBefore = page.Messages[0].Seq
	} else {
		page.NextBefore = -1
	}
	page.HasMore = hasMore
	return page, nil
}

// kindOfRole is the conservative kind of a row whose stored JSON was not loaded. A user row's origin
// is unknown here, so it is never claimed as user input.
func kindOfRole(role string) string {
	switch role {
	case "assistant":
		return HostMessageAssistant
	case "tool":
		return HostMessageToolResult
	}
	return HostMessageUnknown
}

// knownOrigins are the runtime-written origins this projection classifies. An origin outside this set
// makes the row unknown: a client never treats it as a user instruction.
var knownOrigins = map[string]bool{
	protocol.OriginToolInterrupted:   true,
	protocol.OriginToolNotStarted:    true,
	protocol.OriginCompletionBlocked: true,
	protocol.OriginRepeatedSteps:     true,
	protocol.OriginResume:            true,
	protocol.OriginTurn:              true,
	protocol.OriginTaskResult:        true,
	protocol.OriginRuntimeNotice:     true,
	protocol.OriginImported:          true,
	protocol.OriginImportedNotice:    true,
	protocol.OriginImportedMarker:    true,
	protocol.OriginDeadline:          true,
	protocol.OriginNotebook:          true,
	protocol.OriginJobs:              true,
	protocol.OriginKnowledge:         true,
	protocol.OriginSteer:             true,
	protocol.OriginWorkerMessage:     true,
}

// storedMessage is the public part of a stored row: no provider or internal field is read.
type storedMessage struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	Name       string `json:"name"`
	ToolCallID string `json:"tool_call_id"`
	OK         *bool  `json:"ok"`
	ToolCalls  []struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"tool_calls"`
	Origin string `json:"origin"`
}

func projectHostRow(row session.Message, maxText int, details bool) HostMessage {
	var m storedMessage
	if err := json.Unmarshal(row.JSON, &m); err != nil {
		return HostMessage{Seq: row.Seq, Kind: HostMessageUnknown, ContentState: HostContentUnavailable, Omitted: "invalid_row", RowBytes: len(row.JSON)}
	}
	entry := HostMessage{Seq: row.Seq, Origin: m.Origin, RowBytes: len(row.JSON)}
	if m.Origin != "" && !knownOrigins[m.Origin] {
		entry.Kind, entry.ContentState, entry.Omitted = HostMessageUnknown, HostContentUnavailable, "unknown_origin"
		return entry
	}
	switch {
	case m.Origin == protocol.OriginTaskResult || (m.Origin == protocol.OriginRuntimeNotice && strings.HasPrefix(m.Content, protocol.TaskResultHeader+"\n")):
		entry.Kind, entry.ContentType, entry.ContentState = HostMessageTaskResult, "application/json", HostContentVisible
		body := m.Content
		if i := strings.IndexByte(m.Content, '\n'); i >= 0 {
			body = m.Content[i+1:]
		}
		var result struct {
			TaskID         string `json:"taskId"`
			SessionID      string `json:"sessionId"`
			Status         string `json:"status"`
			Withdrawn      bool   `json:"withdrawn"`
			ErrorKind      string `json:"errorKind"`
			NotificationID string `json:"notificationId"`
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			entry.ContentState, entry.Omitted = HostContentUnavailable, "invalid_task_result"
			return entry
		}
		entry.TaskResult = &HostTaskResultMarker{TaskID: result.TaskID, SessionID: result.SessionID, Status: result.Status,
			Withdrawn: result.Withdrawn, ErrorKind: result.ErrorKind, NotificationID: result.NotificationID}
	case m.Origin == protocol.OriginRuntimeNotice:
		entry.Kind, entry.ContentType, entry.ContentState = HostMessageRuntimeNotice, "application/json", HostContentVisible
		var body struct {
			NotificationID string `json:"notificationId"`
			Source         string `json:"source"`
			SourceID       string `json:"sourceId"`
			Status         string `json:"status"`
			Generation     int64  `json:"generation"`
			Pull           string `json:"pull"`
		}
		// The body of a Task State update is Task State text, never a notice.
		if i := strings.IndexByte(m.Content, '\n'); i >= 0 && !session.IsContextDelta(protocol.Message{Origin: m.Origin, Content: m.Content}) {
			if err := json.Unmarshal([]byte(m.Content[i+1:]), &body); err != nil || body.NotificationID == "" {
				entry.ContentState, entry.Omitted = HostContentOmitted, "not_public_text"
				return entry
			}
		} else {
			entry.ContentState, entry.Omitted = HostContentOmitted, "not_public_text"
			return entry
		}
		entry.Notice = &HostNoticeMarker{NotificationID: body.NotificationID, Source: body.Source, SourceID: body.SourceID,
			Status: body.Status, Generation: body.Generation, Pull: body.Pull}
	case m.Role == "tool":
		entry.Kind, entry.ContentState, entry.Omitted = HostMessageToolResult, HostContentOmitted, "detail_required"
		entry.ToolCallID, entry.ToolName, entry.ToolOutputBytes = m.ToolCallID, m.Name, len(m.Content)
		if details {
			entry.ToolOutcome, entry.ToolExitCode, entry.ToolDurationMS = toolOutcome(m.Origin, m.Content, m.OK)
		}
	case m.Origin != "":
		// Any other runtime-authored row is a notice, never user input. Its raw text is not public.
		entry.Kind, entry.ContentState, entry.Omitted = HostMessageRuntimeNotice, HostContentOmitted, "not_public_text"
	case m.Role == "user" || m.Role == "assistant":
		entry.Kind = HostMessageUserInput
		if m.Role == "assistant" {
			entry.Kind = HostMessageAssistant
			if len(m.ToolCalls) > 0 {
				entry.Kind = HostMessageToolCall
			}
		}
		// A tool preamble is subject to the same all-or-nothing text bound as a reply.
		entry.ContentType, entry.TextBytes = "text/plain", len(m.Content)
		if entry.TextBytes > maxText {
			entry.ContentState, entry.Omitted = HostContentOmitted, "size"
			return entry
		}
		entry.Text, entry.ContentState = m.Content, HostContentVisible
		if entry.Kind == HostMessageToolCall {
			entry.ToolCalls = make([]HostToolCall, 0, len(m.ToolCalls))
			for _, call := range m.ToolCalls {
				view := HostToolCall{ID: call.ID, Name: call.Name, ArgsBytes: len(call.Arguments)}
				if details {
					view.Target, view.MoreTargets = toolTarget(call.Arguments)
				}
				entry.ToolCalls = append(entry.ToolCalls, view)
			}
		}
	default:
		entry.Kind, entry.ContentState, entry.Omitted = HostMessageUnknown, HostContentUnavailable, "unknown_role"
	}
	return entry
}

// HostTaskItem is one execution task summary.
type HostTaskItem struct {
	TaskID           string
	State            string
	SessionID        string
	AgentID          string
	WorkUnitID       string
	Objective        string
	ObjectiveBytes   int
	ObjectiveOmitted bool
	ProposedAt       *time.Time
	StartedAt        *time.Time
}

// HostTaskNote is one note summary.
type HostTaskNote struct {
	ID          string
	Text        string
	By          string
	At          time.Time
	Cites       []string
	NeedsReview bool
}

// HostTaskNotice is one typed runtime mark.
type HostTaskNotice struct {
	Seq            int64
	NotificationID string
	Source         string
	SourceID       string
	Status         string
	TerminalClass  string
	Generation     int64
	SourceRunID    string
	NoticeSeq      int64
	Delivered      bool
	Acknowledged   bool
	Disposition    string
	Withdrawn      bool
}

// HostTaskViewQuery bounds one typed Task view: the marks page and the per-item text bound.
type HostTaskViewQuery struct {
	NotificationAfter int64
	NotificationLimit int
	MaxTextBytes      int
}

// HostTaskView is a read-only typed Task State summary; it carries no stored state document.
type HostTaskView struct {
	SessionID            string
	Version              int64
	PendingEdits         int
	Resolution           string
	ResolutionBy         string
	Brief                string
	BriefBytes           int
	BriefOmitted         bool
	Tasks                []HostTaskItem
	Notes                []HostTaskNote
	Obligations          []string
	ReadyForReview       bool
	EvidenceUnavailable  bool
	Withdrawn            bool
	StateUnavailable     bool
	Notifications        []HostTaskNotice
	NotificationsHasMore bool
	NotificationsNextSeq int64
	NotificationsOmitted int
}

// HostTaskView reads Task State's typed summary within bounds. It only reads; the stored state JSON is
// bounded before it is decoded, marks are paged at the query, and a fence on the session withholds the
// content.
func (e *Engine) HostTaskView(ctx context.Context, sessionID string, q HostTaskViewQuery) (HostTaskView, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return HostTaskView{}, err
	}
	maxText := q.MaxTextBytes
	if maxText <= 0 || maxText > MaxHostTaskText {
		maxText = 4096
	}
	view := HostTaskView{SessionID: sessionID}
	withdrawn, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return HostTaskView{}, err
	}
	view.Withdrawn = withdrawn
	row, tooLarge, err := e.store.LatestTaskStateBounded(ctx, sessionID, MaxHostTaskStateBytes)
	if err != nil {
		return HostTaskView{}, err
	}
	view.Version = row.Version
	edits, pending, err := e.store.HostInboxEdits(ctx, sessionID, MaxHostTaskStateBytes)
	if err != nil {
		return HostTaskView{}, err
	}
	view.PendingEdits = pending
	view.StateUnavailable = tooLarge || len(edits) != pending
	state := taskstate.State{Resolution: taskstate.Resolution{State: taskstate.ResolutionOpen}}
	if !view.StateUnavailable && !withdrawn {
		if state, err = taskstate.Decode(row.Version, row.JSON); err != nil {
			return HostTaskView{}, err
		}
		state.Apply(queuedEdits(edits))
		ev, evidenceErr := e.taskEvidence(ctx, sessionID, state)
		view.EvidenceUnavailable = evidenceErr != nil
		view.Obligations = state.Obligations(ev)
		view.ReadyForReview = evidenceErr == nil && state.ReadyForReview(ev)
	}
	if view.Obligations == nil {
		view.Obligations = []string{}
	}
	view.Resolution = state.Resolution.State
	if view.Resolution == "" {
		view.Resolution = taskstate.ResolutionOpen
	}
	view.ResolutionBy = state.Resolution.By
	if withdrawn {
		// A fence names the session: its Task content is withheld. Identity and counts stay.
		view.Notes = nil
	} else {
		if state.Brief != "" {
			if len(state.Brief) > maxText {
				view.BriefBytes, view.BriefOmitted = len(state.Brief), true
			} else {
				view.Brief = state.Brief
				view.BriefBytes = len(state.Brief)
			}
		}
		view.Tasks = make([]HostTaskItem, 0, len(state.Tasks))
		for _, t := range state.Tasks {
			item := HostTaskItem{TaskID: t.ID, State: t.State, SessionID: t.SessionID, AgentID: t.Agent,
				WorkUnitID: t.WorkUnitID, ObjectiveBytes: len(t.Objective), ProposedAt: t.ProposedAt, StartedAt: t.StartedAt}
			if len(t.Objective) > maxText {
				item.ObjectiveOmitted = true
			} else {
				item.Objective = t.Objective
			}
			view.Tasks = append(view.Tasks, item)
		}
		view.Notes = make([]HostTaskNote, 0, len(state.Notes))
		for _, n := range state.Notes {
			note := HostTaskNote{ID: n.ID, Text: n.Text, By: n.By, At: n.At, NeedsReview: n.NeedsReview()}
			for _, c := range n.Cites {
				note.Cites = append(note.Cites, c.Path)
			}
			view.Notes = append(view.Notes, note)
		}
	}
	limit := q.NotificationLimit
	if limit <= 0 || limit > MaxHostTaskNotices {
		limit = 50
	}
	refs, more, err := e.store.HostNoticeRows(ctx, sessionID, q.NotificationAfter, limit)
	if err != nil {
		return HostTaskView{}, err
	}
	notices, err := e.store.HostNoticePage(ctx, sessionID, refs)
	if err != nil {
		return HostTaskView{}, err
	}
	view.Notifications = make([]HostTaskNotice, 0, len(notices))
	for _, n := range notices {
		mark := n.Mark
		notice := HostTaskNotice{Seq: n.Seq, NotificationID: mark.NotificationID, Source: mark.Source, SourceID: mark.SourceID,
			Status: mark.Status, TerminalClass: session.TaskResultTerminal(mark.Source, mark.Status), Generation: mark.Generation,
			SourceRunID: mark.SourceRunID, NoticeSeq: mark.NoticeSeq,
			Delivered: mark.Attempts > 0 || mark.NoticeSeq > 0, Acknowledged: mark.AckRequestID != "", Disposition: mark.Disposition}
		if withdrawn {
			notice.Withdrawn = true
		} else if (mark.Source == RelationExecution || mark.Source == RelationSubagent) && mark.SourceID != "" {
			if w, err := e.store.SessionWithdrawn(ctx, mark.SourceID); err != nil {
				return HostTaskView{}, err
			} else if w {
				notice.Withdrawn = true
			}
		}
		view.Notifications = append(view.Notifications, notice)
	}
	if len(refs) > 0 {
		view.NotificationsNextSeq = refs[len(refs)-1].Seq
	}
	view.NotificationsHasMore = more
	return view, nil
}

// HostTaskResult is the read-only typed projection of one delivery mark.
type HostTaskResult struct {
	NotificationID string
	Source         string
	SourceID       string
	TaskID         string
	SessionID      string
	Status         string
	TerminalClass  string
	Generation     int64
	Seq            int64
	Final          string
	FinalBytes     int
	FinalOmitted   bool
	Withdrawn      bool
	Acknowledged   bool
	Disposition    string
}

// HostTaskResultProjection reads one mark without recording a disposition or an acknowledgement.
func (e *Engine) HostTaskResultProjection(ctx context.Context, parentID, notificationID string) (HostTaskResult, error) {
	read, err := e.store.HostTaskResultProjection(ctx, parentID, notificationID, MaxHostTaskResultFinal)
	if err != nil {
		return HostTaskResult{}, err
	}
	out := HostTaskResult{NotificationID: read.NotificationID, Source: read.Source, SourceID: read.SourceID, TaskID: read.TaskID,
		SessionID: read.SourceID, Status: read.Status, TerminalClass: session.TaskResultTerminal(read.Source, read.Status),
		Generation: read.Generation, Seq: read.Seq, Final: read.Final, FinalBytes: int(read.FinalBytes), FinalOmitted: read.FinalOmitted,
		Withdrawn: read.Withdrawn, Acknowledged: read.Acknowledged, Disposition: read.Disposition}
	if out.TaskID == "" && !out.Withdrawn {
		row, unavailable, err := e.store.LatestTaskStateBounded(ctx, parentID, MaxHostTaskStateBytes)
		if err != nil {
			return HostTaskResult{}, err
		}
		if !unavailable {
			state, err := taskstate.Decode(row.Version, row.JSON)
			if err != nil {
				return HostTaskResult{}, err
			}
			for _, t := range state.Tasks {
				if t.SessionID == read.SourceID {
					out.TaskID = t.ID
					break
				}
			}
		}
	}
	return out, nil
}

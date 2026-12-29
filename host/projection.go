package host

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func encodedSize[T any](value T) int {
	// These projections have no custom encoders. Legacy messages contain validated stored JSON.
	b, err := json.Marshal(value)
	if err != nil {
		return hostapi.MaxPageBytes + 1
	}
	return len(b)
}

// newestWithin preserves the newest contiguous suffix and leaves the oldest kept row as a cursor.
func newestWithin[T any](entries []T, bytes int) []T {
	i := len(entries)
	for i > 0 {
		bytes -= encodedSize(entries[i-1]) + 1
		if bytes < 0 {
			break
		}
		i--
	}
	return entries[i:]
}

func (f *WorkspaceFacade) boundedLegacyMessages(ctx context.Context, id string, before int64, limit int) (hostapi.MessagePage, error) {
	rows, more, err := f.engine.HostLegacyMessages(ctx, id, before, limit, hostapi.MaxMessageContentBytes, hostapi.MaxPageBytes)
	if err != nil {
		return hostapi.MessagePage{}, err
	}
	out := hostapi.MessagePage{Messages: make([]hostapi.MessageView, 0, len(rows)), HasMore: more}
	for _, r := range rows {
		out.Messages = append(out.Messages, hostapi.MessageView{Seq: r.Seq, Role: r.Role, Content: r.Content, ContentBytes: r.Bytes, Withheld: r.Withheld, ContentOmitted: len(r.Content) == 0})
	}
	n := len(out.Messages)
	out.Messages = newestWithin(out.Messages, hostapi.MaxPageBytes-128)
	out.HasMore = more || len(out.Messages) != n
	if out.HasMore {
		out.NextBefore = out.Messages[0].Seq
	}
	return out, nil
}

func handleMessageViews(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.MessageViewsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if req.Before < 0 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "before must not be negative")
	}
	before := req.Before
	if before == 0 {
		before = -1
	}
	query := runtime.HostMessageQuery{
		Before: before, Limit: hostapi.ClampLimit(req.Limit, 50), IncludeDisplayThoughts: h.cc.HostAPIMinor >= 9,
		MaxContentBytes: hostapi.MaxProjectionTextBytes, MaxPageBytes: hostapi.MaxProjectionPageBytes,
	}
	if h.cc.HostAPIMinor >= 11 {
		query.MaxContentBytes = hostapi.MaxProjectionTextBytesV111
		// Reading message views grants no arguments and no results. The answer is written under the grant
		// generation of this call, so a detail grant revoked meanwhile refuses it.
		query.IncludeCallDetails = h.cc.Gate.Permitted(hostapi.CapEventsDetail)
	}
	page, err := h.engine.HostMessagePage(ctx, req.Scope.SessionID, query)
	if err != nil {
		return nil, err
	}
	out := hostapi.MessageViewsPage{Messages: make([]hostapi.MessageViewEntry, 0, len(page.Messages)), HasMore: page.HasMore}
	if page.Withheld != "" {
		out.ContentState = hostapi.ContentUnavailable
	}
	for _, m := range page.Messages {
		v := hostapi.MessageViewEntry{Seq: m.Seq, Kind: m.Kind, Origin: m.Origin, ContentState: m.ContentState, ContentType: m.ContentType, Text: m.Text, TextBytes: m.TextBytes, RowBytes: m.RowBytes, ToolCallID: m.ToolCallID, ToolName: m.ToolName, ToolOutputBytes: m.ToolOutputBytes, Omitted: m.Omitted}
		v.ToolOutcome, v.ToolExitCode, v.ToolDurationMS = m.ToolOutcome, m.ToolExitCode, m.ToolDurationMS
		v.DisplayThought = m.DisplayThought
		for _, c := range m.ToolCalls {
			v.ToolCalls = append(v.ToolCalls, hostapi.MessageToolCallView(c))
		}
		if m.Notice != nil {
			v.Notice = &hostapi.MessageNoticeView{NotificationID: m.Notice.NotificationID, Source: m.Notice.Source, SourceID: m.Notice.SourceID, Status: m.Notice.Status, Generation: m.Notice.Generation, Pull: m.Notice.Pull}
		}
		if m.TaskResult != nil {
			v.TaskResult = &hostapi.MessageTaskResultView{TaskID: m.TaskResult.TaskID, SessionID: m.TaskResult.SessionID, Status: m.TaskResult.Status, Withdrawn: m.TaskResult.Withdrawn, ErrorKind: m.TaskResult.ErrorKind, NotificationID: m.TaskResult.NotificationID}
		}
		out.Messages = append(out.Messages, v)
	}
	if n := len(out.Messages); n > 0 && encodedSize(out.Messages[n-1]) > hostapi.MaxProjectionPageBytes-256 {
		// Escaping can grow one text past a whole page. The row is named then, never skipped.
		v := &out.Messages[n-1]
		*v = hostapi.MessageViewEntry{Seq: v.Seq, Kind: v.Kind, Origin: v.Origin, ContentState: hostapi.ContentOmitted, Omitted: "size", TextBytes: v.TextBytes, RowBytes: v.RowBytes}
	}
	out.Messages = newestWithin(out.Messages, hostapi.MaxProjectionPageBytes-128)
	out.HasMore = out.HasMore || len(out.Messages) != len(page.Messages)
	if out.HasMore {
		out.NextBefore = out.Messages[0].Seq
	}
	return out, nil
}

func handleTaskView(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TaskViewRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if req.NotificationAfter < 0 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "notificationAfter must not be negative")
	}
	limit := req.NotificationLimit
	if limit <= 0 {
		limit = 50
	}
	view, err := h.engine.HostTaskView(ctx, req.Scope.SessionID, runtime.HostTaskViewQuery{NotificationAfter: req.NotificationAfter, NotificationLimit: min(limit, hostapi.MaxTaskViewNotifications), MaxTextBytes: hostapi.MaxTaskSummaryBytes})
	if err != nil {
		return nil, err
	}
	editState := "none"
	if view.PendingEdits > 0 {
		editState = "queued"
		if !view.StateUnavailable && !view.Withdrawn {
			editState = "applied_in_view"
		}
	}
	out := hostapi.TaskView{SessionID: view.SessionID, Revision: "tv" + strconv.FormatInt(view.Version, 10), RevisionBasis: "stored_version", StoredVersion: view.Version, PendingEdits: view.PendingEdits, PendingEditState: editState, Resolution: view.Resolution, ResolutionBy: view.ResolutionBy, Brief: view.Brief, BriefBytes: view.BriefBytes, BriefOmitted: view.BriefOmitted, Obligations: view.Obligations, ReadyForReview: view.ReadyForReview, EvidenceUnavailable: view.EvidenceUnavailable, Withdrawn: view.Withdrawn, StateUnavailable: view.StateUnavailable, Tasks: []hostapi.TaskViewItem{}, Notes: []hostapi.TaskViewNote{}, Notifications: []hostapi.TaskNotificationView{}, NotificationsHasMore: view.NotificationsHasMore}
	// Include the fixed-width revision in the response byte budget.
	out.ResourceRevision = resourceRevisionPrefix + "000000000000000000000000"
	// Keep the summary from starving a paged mark chronicle, even if every summary row is large.
	summaryBudget := hostapi.MaxProjectionPageBytes/2 - encodedSize(out) - 128
	for _, item := range view.Tasks {
		v := hostapi.TaskViewItem{TaskID: item.TaskID, State: item.State, SessionID: item.SessionID, AgentID: item.AgentID, WorkUnitID: item.WorkUnitID, Objective: item.Objective, ObjectiveBytes: item.ObjectiveBytes, ObjectiveOmitted: item.ObjectiveOmitted, ProposedAt: item.ProposedAt, StartedAt: item.StartedAt}
		summaryBudget -= encodedSize(v) + 1
		if summaryBudget < 0 {
			out.TasksTruncated = true
			break
		}
		out.Tasks = append(out.Tasks, v)
	}
	for _, n := range view.Notes {
		v := hostapi.TaskViewNote{ID: n.ID, Text: n.Text, By: n.By, At: n.At, Cites: n.Cites, NeedsReview: n.NeedsReview}
		summaryBudget -= encodedSize(v) + 1
		if summaryBudget < 0 {
			out.NotesTruncated = true
			break
		}
		out.Notes = append(out.Notes, v)
	}
	budget := hostapi.MaxProjectionPageBytes - encodedSize(out) - 128
	for _, n := range view.Notifications {
		v := hostapi.TaskNotificationView{Seq: n.Seq, NotificationID: n.NotificationID, Source: n.Source, SourceID: n.SourceID, Status: n.Status, TerminalClass: n.TerminalClass, Generation: n.Generation, SourceRunID: n.SourceRunID, NoticeSeq: n.NoticeSeq, Delivered: n.Delivered, Acknowledged: n.Acknowledged, Disposition: n.Disposition, Withdrawn: n.Withdrawn}
		budget -= encodedSize(v) + 1
		if budget < 0 {
			out.NotificationsHasMore = true
			break
		}
		if n.Status == "" {
			out.NotificationsOmitted++
		}
		out.Notifications = append(out.Notifications, v)
		out.NotificationsNextSeq = n.Seq
	}
	out.ResourceRevision, err = taskViewRevision(out)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func handleTaskResult(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TaskResultRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if req.NotificationID == "" || len(req.NotificationID) > 256 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid notification identity")
	}
	v, err := h.engine.HostTaskResultProjection(ctx, req.Scope.SessionID, req.NotificationID)
	if err != nil {
		return nil, err
	}
	return hostapi.TaskResultView{NotificationID: v.NotificationID, Source: v.Source, SourceID: v.SourceID, TaskID: v.TaskID, SessionID: v.SessionID, Status: v.Status, TerminalClass: v.TerminalClass, Generation: v.Generation, Seq: v.Seq, Final: v.Final, FinalBytes: v.FinalBytes, FinalOmitted: v.FinalOmitted, Withdrawn: v.Withdrawn, Acknowledged: v.Acknowledged, Disposition: v.Disposition}, nil
}

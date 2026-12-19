package backend

import (
	"context"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TaskContextView preserves the Desktop task-state layout without reconstructing withheld fields.
type TaskContextView struct {
	SessionID            string                         `json:"sessionId"`
	Version              int64                          `json:"version"`
	PendingEdits         int                            `json:"pendingEdits"`
	State                TaskContextState               `json:"state"`
	Notifications        []hostapi.TaskNotificationView `json:"notifications,omitempty"`
	NotificationsHasMore bool                           `json:"notificationsHasMore,omitempty"`
	NotificationsOmitted int                            `json:"notificationsOmitted,omitempty"`
	Obligations          []string                       `json:"obligations"`
	ReadyForReview       bool                           `json:"readyForReview"`
	EvidenceUnavailable  bool                           `json:"evidenceUnavailable,omitempty"`
	StateUnavailable     bool                           `json:"stateUnavailable,omitempty"`
	Withdrawn            bool                           `json:"withdrawn,omitempty"`
	BriefOmitted         bool                           `json:"briefOmitted,omitempty"`
	TasksTruncated       bool                           `json:"tasksTruncated,omitempty"`
	NotesTruncated       bool                           `json:"notesTruncated,omitempty"`
}

type TaskContextState struct {
	Brief          string                     `json:"brief,omitempty"`
	References     []hostapi.WP8TaskReference `json:"references,omitempty"`
	Tasks          []TaskContextItem          `json:"tasks,omitempty"`
	Notes          []TaskContextNote          `json:"notes,omitempty"`
	Resolution     *TaskContextResolution     `json:"resolution,omitempty"`
	WindowStartSeq *int64                     `json:"windowStartSeq,omitempty"`
}

type TaskContextResolution struct {
	State string `json:"state"`
	By    string `json:"by,omitempty"`
}

type TaskContextItem struct {
	ID               string     `json:"id"`
	State            string     `json:"state"`
	SessionID        string     `json:"sessionId,omitempty"`
	Agent            string     `json:"agent,omitempty"`
	WorkUnitID       string     `json:"workUnitId,omitempty"`
	Objective        string     `json:"objective"`
	ObjectiveOmitted bool       `json:"objectiveOmitted,omitempty"`
	ProposedAt       *time.Time `json:"proposedAt,omitempty"`
	StartedAt        *time.Time `json:"startedAt,omitempty"`
}

type TaskContextNote struct {
	ID          string                `json:"id"`
	Text        string                `json:"text"`
	By          string                `json:"by"`
	At          time.Time             `json:"at"`
	Cites       []TaskContextNoteCite `json:"cites,omitempty"`
	NeedsReview bool                  `json:"needsReview,omitempty"`
}

type TaskContextNoteCite struct {
	Path string `json:"path"`
}

// TaskState stitches only the references, against the same Host client and session throughout.
// The Host cursor binds the pages to one authorized reference projection; a stale cursor is an error,
// not a partial result. The first page supplies the rest of the task view.
func (r *Runtime) TaskState(ctx context.Context, sessionID string) (TaskContextView, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return TaskContextView{}, err
	}
	req := hostapi.WP8TaskContextViewRequest{Scope: h.client.Session(sessionID)}
	first, err := h.client.WP8TaskContextView(ctx, req)
	if err != nil {
		return TaskContextView{}, err
	}
	out := taskContextFromHost(first)
	for page := first; page.ReferenceHasMore; {
		req.ReferenceAfter = page.ReferenceNext
		page, err = h.client.WP8TaskContextView(ctx, req)
		if err != nil {
			return TaskContextView{}, err
		}
		if page.References != nil {
			out.State.References = append(out.State.References, (*page.References)...)
		}
	}
	return out, nil
}

func taskContextFromHost(v hostapi.WP8TaskContextViewResponse) TaskContextView {
	out := TaskContextView{SessionID: v.SessionID, Version: v.StoredVersion, PendingEdits: v.PendingEdits,
		State:       TaskContextState{Brief: v.Brief, WindowStartSeq: v.WindowStartSeq},
		Obligations: v.Obligations, Notifications: v.Notifications, NotificationsHasMore: v.NotificationsHasMore,
		NotificationsOmitted: v.NotificationsOmitted, EvidenceUnavailable: v.EvidenceUnavailable,
		StateUnavailable: v.StateUnavailable, Withdrawn: v.Withdrawn,
		BriefOmitted: v.BriefOmitted, TasksTruncated: v.TasksTruncated, NotesTruncated: v.NotesTruncated}
	if v.ReadyForReview != nil {
		out.ReadyForReview = *v.ReadyForReview
	}
	if v.Resolution != "" {
		out.State.Resolution = &TaskContextResolution{State: v.Resolution, By: v.ResolutionBy}
	}
	if v.References != nil {
		out.State.References = *v.References
	}
	if len(v.Tasks) != 0 {
		out.State.Tasks = make([]TaskContextItem, 0, len(v.Tasks))
		for _, t := range v.Tasks {
			out.State.Tasks = append(out.State.Tasks, TaskContextItem{ID: t.TaskID, State: t.State, SessionID: t.SessionID,
				Agent: t.AgentID, WorkUnitID: t.WorkUnitID, Objective: t.Objective, ObjectiveOmitted: t.ObjectiveOmitted,
				ProposedAt: t.ProposedAt, StartedAt: t.StartedAt})
		}
	}
	if len(v.Notes) != 0 {
		out.State.Notes = make([]TaskContextNote, 0, len(v.Notes))
		for _, n := range v.Notes {
			note := TaskContextNote{ID: n.ID, Text: n.Text, By: n.By, At: n.At, NeedsReview: n.NeedsReview}
			if len(n.Cites) != 0 {
				note.Cites = make([]TaskContextNoteCite, 0, len(n.Cites))
				for _, path := range n.Cites {
					note.Cites = append(note.Cites, TaskContextNoteCite{Path: path})
				}
			}
			out.State.Notes = append(out.State.Notes, note)
		}
	}
	return out
}

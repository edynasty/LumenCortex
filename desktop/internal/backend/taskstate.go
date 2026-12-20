package backend

import (
	"github.com/edynasty/LumenCortex/hostapi"
)

// TaskReferenceEdit includes, excludes or removes one context reference of the thread (kind "path"
// or "thread"). Note replaces the stored note when non-nil.
type TaskReferenceEdit struct {
	Kind   string  `json:"kind"`
	Target string  `json:"target"`
	Note   *string `json:"note,omitempty"`
	State  string  `json:"state"`
}

// TaskNoteEdit adds (no id), rewrites or removes one note of the thread as the user (ADR-0010 D1).
// A run cannot change or remove the user's notes.
type TaskNoteEdit struct {
	ID     string `json:"id,omitempty"`
	Text   string `json:"text,omitempty"`
	Remove bool   `json:"remove,omitempty"`
}

// taskContextFromEdit maps the sanitized state a task.state.edit, task.thread.resolve or
// task.context.reset answers with onto the same layout TaskState returns. A withheld state stays
// withheld (StateUnavailable): nothing is reconstructed.
func taskContextFromEdit(v hostapi.TaskStateEditView) TaskContextView {
	out := TaskContextView{SessionID: v.SessionID, Version: v.Version, PendingEdits: v.PendingEdits,
		Obligations: v.Obligations, Notifications: v.Notifications, NotificationsHasMore: v.NotificationsHasMore,
		NotificationsOmitted: v.NotificationsOmitted, EvidenceUnavailable: v.EvidenceUnavailable,
		StateUnavailable: v.StateUnavailable, BriefOmitted: v.BriefOmitted, TasksTruncated: v.TasksTruncated,
		NotesTruncated: v.NotesTruncated}
	if v.ReadyForReview != nil {
		out.ReadyForReview = *v.ReadyForReview
	}
	if s := v.State; s != nil {
		windowStart := s.WindowStartSeq
		out.State = TaskContextState{Brief: s.Brief, References: s.References, WindowStartSeq: &windowStart,
			Tasks: taskContextItems(s.Tasks), Notes: taskContextNotes(s.Notes)}
		if s.Resolution.State != "" {
			out.State.Resolution = &TaskContextResolution{State: s.Resolution.State, By: s.Resolution.By}
		}
	}
	return out
}

func taskContextItems(tasks []hostapi.TaskViewItem) []TaskContextItem {
	if len(tasks) == 0 {
		return nil
	}
	out := make([]TaskContextItem, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, TaskContextItem{ID: t.TaskID, State: t.State, SessionID: t.SessionID,
			Agent: t.AgentID, WorkUnitID: t.WorkUnitID, Objective: t.Objective, ObjectiveOmitted: t.ObjectiveOmitted,
			ProposedAt: t.ProposedAt, StartedAt: t.StartedAt})
	}
	return out
}

func taskContextNotes(notes []hostapi.TaskViewNote) []TaskContextNote {
	if len(notes) == 0 {
		return nil
	}
	out := make([]TaskContextNote, 0, len(notes))
	for _, n := range notes {
		note := TaskContextNote{ID: n.ID, Text: n.Text, By: n.By, At: n.At, NeedsReview: n.NeedsReview}
		if len(n.Cites) != 0 {
			note.Cites = make([]TaskContextNoteCite, 0, len(n.Cites))
			for _, path := range n.Cites {
				note.Cites = append(note.Cites, TaskContextNoteCite{Path: path})
			}
		}
		out = append(out, note)
	}
	return out
}

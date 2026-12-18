package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

type HostTaskReferenceWP8 struct {
	ID, Kind, Target, State, By, From, Note string
	At                                      *time.Time
	TargetWithheld, NoteOmitted             bool
}
type HostTaskContextWP8 struct {
	HostTaskView
	WindowStart *int64
	References  []HostTaskReferenceWP8
	StateCut    [32]byte
}

// HostTaskContextWP8 shares the existing bounded state inputs and derives the summary
// and references from the same in-memory effective state, including pending edits.
func (e *Engine) HostTaskContextWP8(ctx context.Context, sessionID string, q HostTaskViewQuery) (HostTaskContextWP8, error) {
	ctx, _ = withWP8Read(ctx)
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return HostTaskContextWP8{}, err
	}
	maxText := q.MaxTextBytes
	if maxText <= 0 || maxText > MaxHostMessageText {
		maxText = 4096
	}
	view := HostTaskContextWP8{HostTaskView: HostTaskView{SessionID: sessionID}}
	withdrawn, err := e.store.SessionWithdrawn(ctx, sessionID)
	if err != nil {
		return HostTaskContextWP8{}, err
	}
	view.Withdrawn = withdrawn
	row, tooLarge, err := e.store.LatestTaskStateBounded(ctx, sessionID, MaxHostTaskStateBytes)
	if err != nil {
		return HostTaskContextWP8{}, err
	}
	view.Version = row.Version
	edits, pending, err := e.store.HostInboxEdits(ctx, sessionID, MaxHostTaskStateBytes)
	if err != nil {
		return HostTaskContextWP8{}, err
	}
	view.PendingEdits = pending
	view.StateUnavailable = tooLarge || len(edits) != pending
	state := taskstate.State{Resolution: taskstate.Resolution{State: taskstate.ResolutionOpen}}
	if !view.StateUnavailable && !withdrawn {
		if !wp8IsJSONObjectOrEmpty(row.JSON) || (row.Version >= 1 && len(bytes.TrimSpace(row.JSON)) == 0) {
			// A stored versioned row is never blank: version 0 may have no state yet, but
			// anything at version 1 or beyond that reads back empty is corrupt, not absent.
			view.StateUnavailable = true
		} else if state, err = taskstate.Decode(row.Version, row.JSON); err != nil {
			view.StateUnavailable = true
			state = taskstate.State{Resolution: taskstate.Resolution{State: taskstate.ResolutionOpen}}
		} else {
			state.Apply(queuedEdits(edits))
			window := state.WindowStartSeq
			view.WindowStart = &window
			view.References = e.wp8TaskReferences(ctx, sessionID, state.References)
			if err := ctx.Err(); err != nil {
				return HostTaskContextWP8{}, err
			}
			cut, err := json.Marshal(state)
			if err != nil {
				return HostTaskContextWP8{}, err
			}
			view.StateCut = sha256.Sum256(cut)
			ev, evidenceErr := e.taskEvidence(ctx, sessionID, state)
			view.EvidenceUnavailable = evidenceErr != nil
			view.Obligations = state.Obligations(ev)
			view.ReadyForReview = evidenceErr == nil && state.ReadyForReview(ev)
		}
	}
	if view.Obligations == nil {
		view.Obligations = []string{}
	}
	view.Resolution = state.Resolution.State
	if view.Resolution == "" {
		view.Resolution = taskstate.ResolutionOpen
	}
	view.ResolutionBy = state.Resolution.By
	if withdrawn || view.StateUnavailable {
		// A fence or unreadable state withholds Task content. Identity, counts and notifications stay.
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
		return HostTaskContextWP8{}, err
	}
	notices, err := e.store.HostNoticePage(ctx, sessionID, refs)
	if err != nil {
		return HostTaskContextWP8{}, err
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
				return HostTaskContextWP8{}, err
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
func (e *Engine) wp8TaskReferences(ctx context.Context, id string, refs []taskstate.Reference) []HostTaskReferenceWP8 {
	out := make([]HostTaskReferenceWP8, 0, len(refs))
	checkout, checkoutErr := e.agentWorkspace(ctx, id)
	for _, r := range refs {
		if ctx.Err() != nil {
			break
		}
		kind, target := r.Kind, r.Target
		safe := false
		switch kind {
		case taskstate.RefPath:
			if checkoutErr == nil && !strings.ContainsAny(target, "\\:") && !strings.HasPrefix(target, "/") && !strings.HasPrefix(target, "../") && target != ".." {
				_, rel, err := toolset.ResolveHostPath(checkout, e.protected, target, true)
				safe = err == nil && rel == target
			}
		case taskstate.RefThread:
			if wp8RefSafe(target, 128) {
				_, err := e.store.Get(ctx, target)
				safe = err == nil && e.HostSessionAccess(ctx, target) == nil
			}
		}
		if !safe || !wp8RefSafe(r.ID, 128) || !wp8RefSafe(r.By, 32) || (r.From != "" && !wp8RefSafe(r.From, 256)) {
			out = append(out, HostTaskReferenceWP8{TargetWithheld: true, NoteOmitted: r.Note != ""})
			continue
		}
		if r.State != taskstate.RefIncluded && r.State != taskstate.RefExcluded && r.State != taskstate.RefSuggested {
			out = append(out, HostTaskReferenceWP8{TargetWithheld: true, NoteOmitted: r.Note != ""})
			continue
		}
		row := HostTaskReferenceWP8{ID: r.ID, Kind: kind, Target: target, State: r.State, By: r.By, From: r.From}
		if !r.At.IsZero() {
			at := r.At.UTC()
			row.At = &at
		}
		if r.Note != "" {
			// Preserve bounded plain text; withhold uncertain path-shaped or control text.
			if len(r.Note) <= 512 && utf8.ValidString(r.Note) && !strings.ContainsAny(r.Note, "/\\") && strings.IndexFunc(r.Note, unicode.IsControl) < 0 {
				row.Note = r.Note
			} else {
				row.NoteOmitted = true
			}
		}
		out = append(out, row)
	}
	return out
}
func wp8IsJSONObjectOrEmpty(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return true
	}
	return trimmed[0] == '{' && json.Valid(trimmed)
}

func wp8RefSafe(s string, n int) bool {
	return len(s) > 0 && len(s) <= n && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == ':')
	}) < 0
}

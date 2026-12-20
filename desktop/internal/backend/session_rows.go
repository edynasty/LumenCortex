package backend

import (
	"context"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Session is the page's row of a session, read from Core's Host session row (session.rows.list /
// session.rows.get, Host API 1.2, sessions.read.v1; DT-04 CR-01). It is the Wails shape of
// hostapi.SessionRow and carries nothing the row does not: no raw metadata, error text or usage blob.
//
//   - Provider and Model are the provider id and upstream model id Core recorded for the session's last
//     Start, for display. They are not the route of any one request.
//   - Cause is a known Core category and its time; Core never sends the error text.
//   - Runtime is the recorded binding (kind and branch). Absent means unknown: it is not local, it proves
//     no checkout exists, and it names no path. A worktree's checkout path is read separately through
//     GetSessionRuntime (DEFERRED_P3), never assembled from the branch or the title.
//   - Usage holds Core's stored tallies. A nil field is not observed; a zero is a recorded zero. None of
//     it is a cost or the current context window.
//   - Delegation is the thread's stored start_task preference, not a grant; a child's is "none".
type Session struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Status    string    `json:"status"`
	// Kind is "thread" for a top-level session and "child" for a subagent or execution child.
	Kind            string                `json:"kind"`
	Goal            string                `json:"goal"`
	Final           *string               `json:"final,omitempty"`
	Provider        string                `json:"provider,omitempty"`
	Model           string                `json:"model,omitempty"`
	ModelRef        string                `json:"modelRef,omitempty"`
	Agent           string                `json:"agent,omitempty"`
	Title           string                `json:"title,omitempty"`
	Pinned          bool                  `json:"pinned,omitempty"`
	Archived        bool                  `json:"archived,omitempty"`
	Delegation      string                `json:"delegation,omitempty"`
	ParentSessionID string                `json:"parentSessionId,omitempty"`
	ChildMode       string                `json:"childMode,omitempty"`
	Cause           *SessionCause         `json:"cause,omitempty"`
	Runtime         *SessionRuntimeRecord `json:"runtime,omitempty"`
	Usage           *SessionUsage         `json:"usage,omitempty"`
	// WorktreeError is populated only on the direct answer to CreateSessionWithRuntime when Core
	// already persisted the session but AttachWorktree subsequently failed (SR-06): the session exists
	// as local without an attached worktree, so callers keep its identity without creating duplicates
	// and do not silently treat it as worktree-ready.
	WorktreeError string `json:"worktreeError,omitempty"`
}

// SessionCause is the category Core recorded for how the session's last run ended, and when.
type SessionCause struct {
	Kind string     `json:"kind"`
	At   *time.Time `json:"at,omitempty"`
}

// SessionRuntimeRecord is the recorded runtime binding of a session: "local" or "worktree" and the
// worktree's branch. It is a description, not a checkout.
type SessionRuntimeRecord struct {
	Kind   string `json:"kind"`
	Branch string `json:"branch,omitempty"`
}

// SessionUsage is Core's stored usage tally of a session. Each field is known only when present.
type SessionUsage struct {
	Requests         *int64 `json:"requests,omitempty"`
	PromptTokens     *int64 `json:"promptTokens,omitempty"`
	CompletionTokens *int64 `json:"completionTokens,omitempty"`
	TotalTokens      *int64 `json:"totalTokens,omitempty"`
	CompleteInputs   *int64 `json:"completeInputs,omitempty"`
	CompleteOutputs  *int64 `json:"completeOutputs,omitempty"`
	ReportedTotals   *int64 `json:"reportedTotals,omitempty"`
}

// SessionPage is one page of session rows, newest first. NextPageToken continues the listing; empty
// means the listing reached its end.
type SessionPage struct {
	Sessions      []Session `json:"sessions"`
	NextPageToken string    `json:"nextPageToken,omitempty"`
}

func sessionFromRow(row hostapi.SessionRow) Session {
	v := row.Session
	s := Session{
		ID: v.SessionID, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Status: string(v.Status), Kind: v.Kind,
		Goal: v.Goal, Final: v.Final, Provider: row.Provider, Model: row.Model, ModelRef: v.ModelRef, Agent: v.AgentID,
		Title: v.Title, Pinned: v.Pinned, Archived: v.Archived,
		Delegation: row.Delegation, ParentSessionID: row.ParentID, ChildMode: row.ChildMode,
	}
	if c := row.Cause; c != nil {
		s.Cause = &SessionCause{Kind: c.Kind, At: c.At}
	}
	if rt := row.Runtime; rt != nil {
		s.Runtime = &SessionRuntimeRecord{Kind: rt.Kind, Branch: rt.Branch}
	}
	if u := row.Usage; u != nil {
		s.Usage = &SessionUsage{
			Requests: u.Requests, PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens,
			CompleteInputs: u.CompleteInputs, CompleteOutputs: u.CompleteOutputs, ReportedTotals: u.ReportedTotals,
		}
	}
	return s
}

func sessionsFromRows(rows []hostapi.SessionRow) []Session {
	out := make([]Session, 0, len(rows))
	for _, row := range rows {
		out = append(out, sessionFromRow(row))
	}
	return out
}

// ListSessions reads one page of session rows through the Host (MIGRATED_HOST). pageToken is the
// previous page's NextPageToken ("" for the first page). A refused or failed page is an error: the
// caller never receives a shorter list presented as complete.
func (r *Runtime) ListSessions(ctx context.Context, limit int, pageToken string) (SessionPage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return SessionPage{}, err
	}
	return h.sessionPage(ctx, limit, pageToken)
}

func (h *hostAdapter) sessionPage(ctx context.Context, limit int, pageToken string) (SessionPage, error) {
	if err := h.supported(hostapi.CapSessionsRead); err != nil {
		return SessionPage{}, err
	}
	page, err := h.client.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: limit, PageToken: pageToken})
	if err != nil {
		return SessionPage{}, err
	}
	return SessionPage{Sessions: sessionsFromRows(page.Sessions), NextPageToken: page.NextPageToken}, nil
}

// GetSession reads one session row through the Host (MIGRATED_HOST).
func (r *Runtime) GetSession(ctx context.Context, sessionID string) (Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return Session{}, err
	}
	return h.sessionRow(ctx, sessionID)
}

func (h *hostAdapter) sessionRow(ctx context.Context, sessionID string) (Session, error) {
	if err := h.supported(hostapi.CapSessionsRead); err != nil {
		return Session{}, err
	}
	if h.rowReadHook != nil {
		if err := h.rowReadHook(sessionID); err != nil {
			return Session{}, err
		}
	}
	row, err := h.client.GetSessionRow(ctx, sessionID)
	if err != nil {
		return Session{}, err
	}
	return sessionFromRow(row), nil
}

// SessionPresentationResult is the answer to a presentation write. Written is true once Core
// accepted the write. Session is the authorized read of the row after it; when that read fails,
// Session is nil and ReadError says why. The write stands either way and is never sent again to
// obtain the row.
type SessionPresentationResult struct {
	SessionID string   `json:"sessionId"`
	Written   bool     `json:"written"`
	Session   *Session `json:"session,omitempty"`
	ReadError string   `json:"readError,omitempty"`
}

// UpdateSessionUI writes a session's title, pin, archive or delegation preference (DT-04 CR-02).
//
//   - Without a delegation the patch is session.presentation.patch (MIGRATED_HOST, sessions.write.v1):
//     an omitted field is unchanged, archiving a session with an active run is RUN_HELD, and a refused
//     patch writes nothing. The refusal is the answer.
//   - A patch carrying a delegation is not a presentation patch and the Host has no write for it yet:
//     before any Host call it goes whole to the Engine's UpdateSessionUI (the registered Embedded
//     pre-dispatch, retired with the delegation write), never stripped and never retried there after a
//     Host refusal.
//
// Both paths take presentationMu, so this process's presentation writers never interleave with the
// Engine's whole-object read-modify-write (V12-01). That serializes Desktop's own writers only; another
// process writing the same session through the Engine can still overwrite a field (Core V12-01, P2).
func (r *Runtime) UpdateSessionUI(ctx context.Context, sessionID string, patch SessionUIPatch) (SessionPresentationResult, error) {
	r.presentationMu.Lock()
	defer r.presentationMu.Unlock()
	if r.presentationWriteHook != nil {
		r.presentationWriteHook(patch)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return SessionPresentationResult{}, err
	}
	if patch.Delegation != nil {
		if err := r.updateDelegationLocked(ctx, sessionID, patch); err != nil {
			return SessionPresentationResult{}, err
		}
	} else {
		if err := h.supported(hostapi.CapSessionsWrite); err != nil {
			return SessionPresentationResult{}, err
		}
		if _, err := h.client.PatchPresentation(ctx, hostapi.UpdateSessionUIRequest{
			Scope: h.client.Session(sessionID), Title: patch.Title, Pinned: patch.Pinned, Archived: patch.Archived,
		}); err != nil {
			// A run holds the session: archiving it is the refusal the page already words (the Embedded
			// path's ErrArchiveActive), any other patch the run-held one (HBS08-NEON-F05). Nothing was written.
			if isHostCode(err, hostapi.CodeRunHeld) {
				if patch.Archived != nil && *patch.Archived {
					return SessionPresentationResult{}, fmt.Errorf("%w (%w)", ErrArchiveActive, err)
				}
				return SessionPresentationResult{}, fmt.Errorf("%w (%w)", ErrRunHeld, err)
			}
			return SessionPresentationResult{}, err
		}
	}
	result := SessionPresentationResult{SessionID: sessionID, Written: true}
	row, err := h.sessionRow(ctx, sessionID)
	if err != nil {
		result.ReadError = err.Error()
		return result, nil
	}
	result.Session = &row
	return result, nil
}

// updateDelegationLocked is the Embedded pre-dispatch of a patch carrying a delegation. The caller
// holds presentationMu and r.mu (read).
func (r *Runtime) updateDelegationLocked(ctx context.Context, sessionID string, patch SessionUIPatch) error {
	if r.engine == nil {
		return r.noEngineLocked()
	}
	if patch.Archived != nil && *patch.Archived && r.supervisor != nil && r.supervisor.Active(sessionID) {
		return ErrArchiveActive
	}
	_, err := r.engine.UpdateSessionUI(ctx, sessionID, patch)
	return err
}

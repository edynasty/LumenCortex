package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
)

// ThreadNoteEdit is the Note part of a TaskStateEdit: the user adds (no ID), rewrites or removes a
// note of the thread (ADR-0010 D1).
type ThreadNoteEdit = taskstate.NoteEdit

// MaxThreadNotes and MaxThreadNoteBytes bound a thread's notes and one note's text, so a host can
// explain a refusal while the user types; Core validates again.
const (
	MaxThreadNotes     = taskstate.MaxNotes
	MaxThreadNoteBytes = taskstate.MaxNoteTextBytes
)

// ErrTooManyNotes: the thread already holds MaxThreadNotes notes written by the user.
var ErrTooManyNotes = taskstate.ErrTooManyNotes

// RecallHit is one recall result; ThreadNote is a note with its freshness (ADR-0010 D3, D4).
type (
	RecallHit  = threadctx.Hit
	ThreadNote = threadctx.NoteHit
)

// Thread overview classifications reported in ThreadView.OverviewStatus on explicit reads.
// ThreadView.Status continues to carry the session lifecycle state unchanged.
const (
	OverviewSummary  = "summary"
	OverviewWithheld = "withheld"
	OverviewUnknown  = "unknown"
)

// unknownOverviewNextHint is fixed, non-interpolated guidance emitted only to agent callers on
// explicit overview reads (transcript not requested) whose OverviewStatus is OverviewUnknown.
const unknownOverviewNextHint = "Use transcript=true with the same id to read a page."

// cr1bBeforeExitFenceCheck is an unexported deterministic test hook (nil in production) invoked
// immediately before the fresh exit-path source-fence check in readThreadOverview.
var cr1bBeforeExitFenceCheck atomic.Pointer[func()]

// ThreadView is what read_thread returns about one session of this workspace.
type ThreadView struct {
	Context  string `json:"context"`
	ID       string `json:"id"`
	Kind     string `json:"kind,omitempty"`
	ParentID string `json:"parentId,omitempty"`
	Status   string `json:"status"`
	// OverviewStatus classifies an explicit read_thread view independently of the session lifecycle
	// Status: "summary" when already-authorized structured overview content is present, "withheld"
	// when the target is fenced, and "unknown" when no structured overview is present (without
	// probing historical transcript messages). Omitted on internal maintenance projections.
	OverviewStatus string `json:"overviewStatus,omitempty"`
	// NextHint provides fixed follow-up reading guidance only for agent callers when OverviewStatus
	// is "unknown" and transcript content was not requested; omitted for host callers and otherwise.
	NextHint string `json:"nextHint,omitempty"`
	// Withdrawn is true when a revocation or privacy fence names the session: nothing of its content
	// is returned.
	Withdrawn  bool          `json:"withdrawn,omitempty"`
	Agent      string        `json:"agent,omitempty"`
	Goal       string        `json:"goal,omitempty"`
	Brief      string        `json:"brief,omitempty"`
	Resolution string        `json:"resolution,omitempty"`
	UpdatedAt  time.Time     `json:"updatedAt"`
	Notes      []ThreadNote  `json:"notes,omitempty"`
	OpenUnits  []threadUnit  `json:"openUnits,omitempty"`
	Tasks      []threadTask  `json:"tasks,omitempty"`
	Children   []threadChild `json:"children,omitempty"`
	Final      string        `json:"final,omitempty"`
	// Transcript is one page of the session's visible messages, when the reader asked for it.
	Transcript *threadTranscript `json:"transcript,omitempty"`
	// Evidence is bounded explicit retrieval, never automatic event-log injection.
	Evidence *ThreadEvidence `json:"evidence,omitempty"`
}

type ThreadEvidence struct {
	Items     []AttentionItem `json:"items"`
	Sources   []string        `json:"sources,omitempty"`
	Truncated bool            `json:"truncated"`
}

type threadUnit struct {
	ID     string `json:"id"`
	Goal   string `json:"goal"`
	Status string `json:"status"`
}

type threadTask struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Objective string `json:"objective"`
	SessionID string `json:"sessionId,omitempty"`
}

type threadChild struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Withdrawn bool   `json:"withdrawn,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Goal      string `json:"goal,omitempty"`
}

// maxThreadChildren bounds the children read_thread lists.
const maxThreadChildren = 20

// ReadThread returns one session of this workspace as a host shows it, with note freshness and
// applicability checked against the main checkout (ADR-0010 D3, D4). The text of a note whose cited
// file is gone is kept, labelled source_missing; a fenced session or note shows nothing.
func (e *Engine) ReadThread(ctx context.Context, id string) (ThreadView, error) {
	return e.readThreadOverview(ctx, id, e.workspace, false, transcriptRequest{})
}

// Recall ranks this workspace's sessions against query (ADR-0010 D3), with note freshness checked
// against the main checkout, as a host shows it (see ReadThread). exclude names a session whose own
// subtree is left out ("" for none).
func (e *Engine) Recall(ctx context.Context, query string, limit int, exclude string) ([]RecallHit, error) {
	return e.recall(ctx, query, limit, exclude, e.workspace, false)
}

// SourceStatus is the store's provenance of one derived target of a session (plan T2-S1).
type SourceStatus = session.SourceStatus

// SourceStatus reports where a derived target of a session (a Task State entry ref such as
// "ts:note:<id>@sha256:<hex>", a file ref "path@blob", a child session ref) came from: its origin
// class, the root its edges lead to, whether that lineage is complete, and whether the session or a
// source on the way is fenced. It only reads (plan T2-S1, for hosts).
func (e *Engine) SourceStatus(ctx context.Context, sessionID, ref string) (SourceStatus, error) {
	return e.store.SourceStatus(ctx, sessionID, ref)
}

// readThread reads one session for a host or, when agent is true, for cognitive maintenance
// (sourceProjection): with agent note-applicability withholding (threadctx.Apply) and
// maintenance-session refusal. Of the transcript, maintenance loses only the tool copies of notes it is
// not shown and the pages of kept command output (maintenanceTranscriptTools); other governed history, read_knowledge included, stays as WP-1
// accepted it (WP2-R2-SOL-01).
func (e *Engine) readThread(ctx context.Context, id, workspace string, agent bool, page transcriptRequest) (ThreadView, error) {
	var gov *transcriptGovernance
	if agent {
		gov = maintenanceTranscriptGovernance
	}
	view, _, err := e.readThreadView(ctx, id, workspace, agent, gov, page)
	return view, err
}

func (e *Engine) readThreadView(ctx context.Context, id, workspace string, agent bool, gov *transcriptGovernance, page transcriptRequest) (ThreadView, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ThreadView{}, false, errors.New("thread id is required")
	}
	row, err := e.store.ContextRow(ctx, id, threadctx.MaxFinalBytes)
	if errors.Is(err, session.ErrNotFound) {
		return ThreadView{}, false, fmt.Errorf("no thread %q in this workspace", id)
	}
	if err != nil {
		return ThreadView{}, false, err
	}
	thread, err := threadOf(row)
	if err != nil {
		return ThreadView{}, false, err
	}
	// A maintenance session holds a batch of other sessions' projections as they were when it ran, and
	// the maintainer's untrusted answer: an agent reads cognition through read_knowledge, which decides
	// applicability now, never through the maintainer's transcript.
	if agent && row.Purpose == session.PurposeMaintenance {
		return ThreadView{}, false, fmt.Errorf("thread %q is a cognitive maintenance session; read its candidates with read_knowledge", id)
	}
	if row.Fenced {
		return bareWithdrawnThreadView(thread), false, nil
	}
	state, err := e.loadTaskState(ctx, id)
	if err != nil {
		return ThreadView{}, false, err
	}
	finalCut := len(thread.Final) > threadctx.MaxFinalBytes
	view := ThreadView{
		Context: threadctx.Framing, ID: thread.ID, Kind: thread.Kind, ParentID: thread.ParentID, Status: thread.Status,
		Agent: thread.Agent, Goal: threadctx.Cut(thread.Goal, taskstate.MaxBriefBytes), Brief: thread.Brief,
		Resolution: thread.Resolution, UpdatedAt: thread.UpdatedAt, Final: threadctx.Cut(thread.Final, threadctx.MaxFinalBytes),
	}
	for _, u := range state.Units().List() {
		if u.Status != "completed" && u.Status != "cancelled" {
			view.OpenUnits = append(view.OpenUnits, threadUnit{ID: u.ID, Goal: threadctx.Cut(u.Goal, 256), Status: string(u.Status)})
		}
	}
	for _, t := range state.Tasks {
		view.Tasks = append(view.Tasks, threadTask{ID: t.ID, State: t.State, Objective: threadctx.Cut(t.Objective, 256), SessionID: t.SessionID})
	}
	relations, err := e.store.ChildRelations(ctx, id, maxThreadChildren)
	if err != nil {
		return ThreadView{}, false, err
	}
	for _, rel := range relations {
		child, err := e.store.ContextRow(ctx, rel.ChildSessionID, 0)
		if err != nil {
			continue
		}
		if child.Fenced {
			view.Children = append(view.Children, threadChild{ID: child.ID, Kind: rel.Kind, Status: child.Status, Withdrawn: true})
			continue
		}
		view.Children = append(view.Children, threadChild{ID: child.ID, Kind: rel.Kind, Status: child.Status, Agent: child.AgentID, Goal: threadctx.Cut(child.Goal, 256)})
	}
	view.Notes = make([]ThreadNote, 0, len(thread.Notes))
	for _, n := range thread.Notes {
		view.Notes = append(view.Notes, threadctx.NoteView(n))
	}
	if err := e.applyNotes(ctx, workspace, id, agent, thread.Notes, view.Notes); err != nil {
		return ThreadView{}, false, err
	}
	if page.want {
		tr, err := e.transcriptPageForReader(ctx, id, page.before, gov.forThread(thread.Notes, view.Notes))
		if errors.Is(err, session.ErrFenced) {
			return bareWithdrawnThreadView(thread), false, nil
		}
		if err != nil {
			return ThreadView{}, false, err
		}
		view.Transcript = &tr
	}
	graph, err := e.contextGraph(ctx, id, state, view.Notes)
	if err != nil {
		if errors.Is(err, session.ErrFenced) {
			withdrawn, werr := e.store.SessionWithdrawn(ctx, id)
			if werr != nil {
				return ThreadView{}, false, werr
			}
			if withdrawn {
				return bareWithdrawnThreadView(thread), false, nil
			}
		}
		return ThreadView{}, false, err
	}
	view.Evidence = &ThreadEvidence{Items: graph.Attention, Sources: graph.Sources, Truncated: graph.Truncated || graph.PrunedThrough > 0}
	return view, finalCut, nil
}

// readThreadOverview wraps readThreadView for explicit host and agent entry points, attaching the
// three-state CR-1B OverviewStatus purely from the already-authorized ThreadView, whether its Final
// carries a generated Cut marker, and a fresh target source-fence check (zero historical transcript
// reads by the classifier).
func (e *Engine) readThreadOverview(ctx context.Context, id, workspace string, agent bool, page transcriptRequest) (ThreadView, error) {
	var gov *transcriptGovernance
	if agent {
		gov = agentTranscriptGovernance
	}
	view, finalCut, err := e.readThreadView(ctx, id, workspace, agent, gov, page)
	if err != nil {
		return ThreadView{}, err
	}
	if view.Withdrawn {
		view.OverviewStatus = OverviewWithheld
		view.NextHint = ""
		return view, nil
	}
	status := OverviewUnknown
	if hasOverviewSummary(view, finalCut) {
		status = OverviewSummary
	}
	if hook := cr1bBeforeExitFenceCheck.Load(); hook != nil && *hook != nil {
		(*hook)()
	}
	withdrawn, err := e.store.SessionWithdrawn(ctx, view.ID)
	if err != nil {
		return ThreadView{}, err
	}
	if withdrawn {
		return withdrawnThreadView(view), nil
	}
	view.OverviewStatus = status
	if agent && status == OverviewUnknown && !page.want {
		view.NextHint = unknownOverviewNextHint
	} else {
		view.NextHint = ""
	}
	return view, nil
}

func bareWithdrawnThreadView(thread threadctx.Thread) ThreadView {
	return ThreadView{
		Context:   threadctx.Framing,
		ID:        thread.ID,
		Kind:      thread.Kind,
		ParentID:  thread.ParentID,
		Status:    thread.Status,
		Withdrawn: true,
		UpdatedAt: thread.UpdatedAt,
	}
}

func withdrawnThreadView(view ThreadView) ThreadView {
	return ThreadView{
		Context:        threadctx.Framing,
		ID:             view.ID,
		Kind:           view.Kind,
		ParentID:       view.ParentID,
		Status:         view.Status,
		OverviewStatus: OverviewWithheld,
		Withdrawn:      true,
		UpdatedAt:      view.UpdatedAt,
	}
}

func hasOverviewSummary(view ThreadView, finalCut bool) bool {
	visibleFinal := view.Final
	if finalCut {
		visibleFinal = strings.TrimSuffix(visibleFinal, "…")
	}
	if strings.TrimSpace(view.Brief) != "" ||
		strings.TrimSpace(visibleFinal) != "" ||
		len(view.OpenUnits) > 0 ||
		len(view.Tasks) > 0 {
		return true
	}
	for _, n := range view.Notes {
		if strings.TrimSpace(n.Text) != "" {
			return true
		}
	}
	for _, c := range view.Children {
		if !c.Withdrawn {
			return true
		}
	}
	return false
}

func (e *Engine) recall(ctx context.Context, query string, limit int, exclude, workspace string, agent bool) ([]RecallHit, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > threadctx.MaxQueryBytes {
		return nil, fmt.Errorf("recall query must be 1-%d bytes", threadctx.MaxQueryBytes)
	}
	limit = clampRecallLimit(limit)

	// Shared raw SQLite JSON payload byte budget across the entire recall call (including scan,
	// verification backscan, and any single concurrent-revocation retry) so one Engine.Recall call
	// never transfers more than maxRawRecallTotalBytes (8 MiB) of raw message JSON (WP2-R2-SOL-03).
	remainingRawBytes := maxRawRecallTotalBytes

	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		threads, byID, err := e.authorizedRecallThreads(ctx, query, exclude)
		if err != nil {
			return nil, err
		}
		summaryHits := threadctx.Recall(query, threads, time.Now().UTC(), limit)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rawHits, err := e.rawRecallAuthorized(ctx, query, limit, threads, summaryHits, &remainingRawBytes)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		hits := mergeRecallLanes(query, limit, summaryHits, rawHits, byID)
		for i := range hits {
			t := byID[hits[i].ID]
			notes := make([]taskstate.Note, 0, len(hits[i].Notes))
			for _, hn := range hits[i].Notes {
				for _, n := range t.Notes {
					if n.ID == hn.ID {
						notes = append(notes, n)
					}
				}
			}
			if err := e.applyNotes(ctx, workspace, hits[i].ID, agent, notes, hits[i].Notes); err != nil {
				return nil, err
			}
		}
		if attempt == 0 {
			if hook := wp2BeforeRecallExitFenceCheck.Load(); hook != nil && *hook != nil {
				(*hook)()
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Coherent final snapshot validation across ALL participating candidate sessions (not only
		// returned hits) so mid-flight revocation of any corpus contributor cannot leak stale
		// IDF/coverage/ranking into surviving hits.
		participating := make([]string, 0, len(threads))
		for _, t := range threads {
			participating = append(participating, t.ID)
		}
		withdrawn, err := e.store.AnySessionWithdrawn(ctx, participating)
		if err != nil {
			return nil, err
		}
		if !withdrawn {
			return hits, nil
		}
		// Participating corpus changed concurrently; retry once cleanly on attempt 0 so the newly
		// fenced session is excluded pre-retrieval and surviving stats match the post-revocation DB.
	}
	return nil, session.ErrFenced
}

// rankThreads ranks this workspace's sessions against query by summary fields only (used by
// LocatorCatalog so catalog construction stays free-text-free).
func (e *Engine) rankThreads(ctx context.Context, query string, limit int, exclude string) ([]RecallHit, map[string]threadctx.Thread, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > threadctx.MaxQueryBytes {
		return nil, nil, fmt.Errorf("recall query must be 1-%d bytes", threadctx.MaxQueryBytes)
	}
	threads, byID, err := e.authorizedRecallThreads(ctx, query, exclude)
	if err != nil {
		return nil, nil, err
	}
	return threadctx.Recall(query, threads, time.Now().UTC(), limit), byID, nil
}

// authorizedRecallThreads loads this workspace's recallable sessions: the newest MaxCandidates
// authorized sessions, then older authorized ones whose stored summary text holds a query term
// (plan T2-S1). Fenced sessions, Core maintenance sessions, and exclude's full transitive
// descendant subtree are filtered inside SQL BEFORE LIMIT/skip so newer fenced/maintenance/excluded
// sessions cannot displace authorized candidates (WP2-SOL-01).
func (e *Engine) authorizedRecallThreads(ctx context.Context, query, exclude string) ([]threadctx.Thread, map[string]threadctx.Thread, error) {
	rows, err := e.store.AuthorizedContextRows(ctx, exclude, threadctx.MaxCandidates, threadctx.MaxFinalBytes)
	if err != nil {
		return nil, nil, err
	}
	if len(rows) == threadctx.MaxCandidates {
		older, err := e.store.AuthorizedContextRowsMatching(ctx, exclude, threadctx.Tokens(query), threadctx.MaxCandidates, threadctx.MaxCandidates, threadctx.MaxFinalBytes)
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, older...)
	}
	threads := make([]threadctx.Thread, 0, len(rows))
	byID := map[string]threadctx.Thread{}
	for _, row := range rows {
		// Defensive re-check in Go (SQL already filtered fenced, maintenance, and excluded subtree).
		if row.Fenced || row.Purpose == session.PurposeMaintenance {
			continue
		}
		// A notes value that does not decode (a foreign writer) leaves the thread recallable by its goal.
		t, _ := threadOf(row)
		threads = append(threads, t)
		byID[t.ID] = t
	}
	return threads, byID, nil
}

// applyNotes sets each view's freshness from the files in workspace and its applicability from the
// store's provenance of the note's version in sessionID (threadctx.Apply, for an agent reader when
// agent is true). One git process hashes every cited path; nothing is hashed when no note cites one.
func (e *Engine) applyNotes(ctx context.Context, workspace, sessionID string, agent bool, notes []taskstate.Note, views []ThreadNote) error {
	var paths []string
	for _, n := range notes {
		for _, c := range n.Sources() {
			paths = append(paths, c.Path)
		}
	}
	current := map[string]string{}
	if len(paths) > 0 {
		repo, err := repository.New(workspace)
		if err != nil {
			return err
		}
		if current, err = repo.FileBlobs(ctx, paths); err != nil {
			return err
		}
	}
	for i, n := range notes {
		st, err := e.store.SourceStatus(ctx, sessionID, taskstate.EntryRef(taskstate.EntryNote, n.ID, n))
		if err != nil {
			return err
		}
		threadctx.Apply(&views[i], n, current, threadctx.SourceFacts{Origin: st.Origin, LineageComplete: st.LineageComplete, Withdrawn: st.Withdrawn}, agent)
	}
	return nil
}

func threadOf(row session.ContextRow) (threadctx.Thread, error) {
	t := threadctx.Thread{
		ID: row.ID, ParentID: row.ParentID, Kind: row.Kind, Status: row.Status, Agent: row.AgentID, Goal: row.Goal,
		Brief: row.Brief, Resolution: row.Resolution, Final: row.Final, UpdatedAt: row.UpdatedAt,
	}
	if len(row.Notes) > 0 {
		if err := json.Unmarshal(row.Notes, &t.Notes); err != nil {
			return threadctx.Thread{ID: row.ID, Goal: row.Goal}, fmt.Errorf("decode notes of %s: %w", row.ID, err)
		}
	}
	return t, nil
}

// threadReader is the read_thread/recall back end of one run: freshness is checked in the run's own
// workspace (its worktree when it owns one), and recall leaves out the run's session and children.
type threadReader struct {
	engine    *Engine
	sessionID string
	workspace string
}

func (r threadReader) ReadThread(ctx context.Context, id string, transcript bool, before int64) (any, error) {
	r.engine.events.publish("context.retrieval.started", r.sessionID, map[string]any{"targetSessionId": id})
	view, err := r.engine.readThreadOverview(ctx, id, r.workspace, true, transcriptRequest{want: transcript, before: before})
	status := "completed"
	if err != nil {
		status = "failed"
	}
	r.engine.events.publish("context.retrieval."+status, r.sessionID, map[string]any{"targetSessionId": id, "status": status})
	if err == nil && view.Evidence != nil {
		r.engine.events.publish("attention.updated", r.sessionID, map[string]any{"targetSessionId": id, "count": len(view.Evidence.Items), "truncated": view.Evidence.Truncated})
	}
	return view, err
}

func (r threadReader) Recall(ctx context.Context, query string, limit int) (any, error) {
	hits, err := r.engine.recall(ctx, query, limit, r.sessionID, r.workspace, true)
	if err != nil {
		return nil, err
	}
	return map[string]any{"context": threadctx.Framing, "hits": hits}, nil
}

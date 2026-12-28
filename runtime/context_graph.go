package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	MaxContextNodes   = 128
	MaxContextEvents  = 64
	MaxAttentionItems = 8
	MaxAttentionBytes = 4096
)

// ContextNode is a reference to existing state, not a second fact store. Validation
// describes the source check; even record_checked does not mean semantic truth.
type ContextNode struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Summary    string `json:"summary,omitempty"`
	SourceRef  string `json:"sourceRef"`
	EventID    string `json:"eventId,omitempty"`
	Status     string `json:"status"`
	Validation string `json:"validation"`
	Freshness  string `json:"freshness"`
}
type ContextLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}
type AttentionItem struct {
	NodeID     string `json:"nodeId"`
	Reason     string `json:"reason"`
	Summary    string `json:"summary"`
	SourceRef  string `json:"sourceRef"`
	Validation string `json:"validation"`
	Freshness  string `json:"freshness"`
}
type ContextGraphView struct {
	SessionID          string          `json:"sessionId"`
	StateVersion       int64           `json:"stateVersion"`
	CapturedAt         time.Time       `json:"capturedAt"`
	Nodes              []ContextNode   `json:"nodes"`
	Links              []ContextLink   `json:"links"`
	Attention          []AttentionItem `json:"attention"`
	Truncated          bool            `json:"truncated"`
	PrunedThrough      uint64          `json:"prunedThrough"`
	RejectedCandidates int             `json:"rejectedCandidates"`
	Sources            []string        `json:"sources,omitempty"`
}

var (
	ErrContextObservationDrift      = errors.New("context changed during projection; refresh")
	ErrContextExperienceUnavailable = errors.New("context experience unavailable")
	ErrContextProjectionTooLarge    = errors.New("context projection exceeds its size budget")
)

type ContextTransition struct {
	Sequence string     `json:"sequence"`
	At       *time.Time `json:"at,omitempty"`
}

type ContextTokens struct {
	Quality string `json:"quality"`
	Tokens  *int   `json:"tokens"`
}

type ContextSegment struct {
	Kind string `json:"kind"`
	ContextTokens
}

// ContextWindowObservation is already scrubbed. Cut is private equality evidence for Host delivery,
// not a public identifier, cursor or credential.
type ContextWindowObservation struct {
	Cut               string             `json:"-"`
	SampleStatus      string             `json:"sampleStatus"`
	ProjectionMode    string             `json:"projectionMode"`
	LimitSource       string             `json:"limitSource"`
	SampleRelation    string             `json:"sampleRelation"`
	Step              string             `json:"step,omitempty"`
	AnsweredSeq       string             `json:"answeredSeq,omitempty"`
	AnsweredAt        *time.Time         `json:"answeredAt,omitempty"`
	DroppedGroups     string             `json:"droppedGroups,omitempty"`
	FirstIncludedSeq  string             `json:"firstIncludedSeq,omitempty"`
	WindowStartSeq    string             `json:"windowStartSeq,omitempty"`
	LastReset         *ContextTransition `json:"lastReset"`
	LastCompaction    *ContextTransition `json:"lastCompaction"`
	ModelContextLimit ContextTokens      `json:"modelContextLimit"`
	OutputReserve     ContextTokens      `json:"outputReserve"`
	EffectiveMargin   ContextTokens      `json:"effectiveMargin"`
	UsableLimit       ContextTokens      `json:"usableLimit"`
	Used              ContextTokens      `json:"used"`
	Segments          []ContextSegment   `json:"segments"`
	Occupancy         *float64           `json:"occupancy,omitempty"`
}

type ProjectedContextSource struct {
	Kind     string `json:"kind"`
	Ref      string `json:"ref"`
	Revision string `json:"revision,omitempty"`
}

type ProjectedContextNode struct {
	ID         string                 `json:"id"`
	Kind       string                 `json:"kind"`
	Source     ProjectedContextSource `json:"source"`
	Status     string                 `json:"status"`
	Validation string                 `json:"validation"`
	Freshness  string                 `json:"freshness"`
	LabelCode  string                 `json:"labelCode"`
}

type ProjectedContextAttention struct {
	NodeID     string `json:"nodeId"`
	Reason     string `json:"reason"`
	Validation string `json:"validation"`
	Freshness  string `json:"freshness"`
}

type ContextGraphObservation struct {
	Cut              string                      `json:"-"`
	StateVersion     string                      `json:"stateVersion"`
	Nodes            []ProjectedContextNode      `json:"nodes"`
	Links            []ContextLink               `json:"links"`
	Attention        []ProjectedContextAttention `json:"attention"`
	ExperienceStatus string                      `json:"experienceStatus"`
	Truncated        bool                        `json:"truncated"`
	PartialReasons   []string                    `json:"partialReasons"`
	PrunedThrough    string                      `json:"prunedThrough"`
	AlertCoverage    string                      `json:"alertCoverage"`
}

func contextDigest(v any) string {
	// Call sites hash only concrete, JSON-safe private descriptions of a materialized cut.
	data, _ := json.Marshal(v)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func contextPoint(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	at = at.UTC()
	return &at
}

func contextQuantity(n int, quality string) ContextTokens {
	if n < 0 || n > 1<<31-1 {
		return ContextTokens{Quality: "unknown"}
	}
	return ContextTokens{Quality: quality, Tokens: &n}
}

func projectContextWindow(s session.ContextWindowSample, live bool) ContextWindowObservation {
	unknown := ContextTokens{Quality: "unknown"}
	out := ContextWindowObservation{
		SampleStatus: "unknown", ProjectionMode: "unknown", LimitSource: "unknown", SampleRelation: "unknown",
		ModelContextLimit: unknown, OutputReserve: unknown, EffectiveMargin: unknown, UsableLimit: unknown, Used: unknown,
		Segments: []ContextSegment{{"system", unknown}, {"state", unknown}, {"tools", unknown}, {"history", unknown}},
		Cut: contextDigest(struct {
			Sample session.ContextWindowSample
			Live   bool
		}{s, live}),
	}
	if s.WindowFloor >= 0 && s.StateVersion > 0 {
		out.WindowStartSeq = strconv.FormatInt(s.WindowFloor, 10)
	}
	if s.ResetFloor.Valid && s.ResetFloor.Int64 > 0 && s.ResetFloor.Int64 <= s.WindowFloor {
		out.LastReset = &ContextTransition{Sequence: strconv.FormatInt(s.ResetFloor.Int64, 10), At: contextPoint(s.ResetAt)}
	}
	if s.CompactFloor.Valid && s.CompactFloor.Int64 > 0 && s.CompactFloor.Int64 <= s.WindowFloor {
		out.LastCompaction = &ContextTransition{Sequence: strconv.FormatInt(s.CompactFloor.Int64, 10), At: contextPoint(s.CompactAt)}
	}
	if s.RequestID == "" {
		if !s.AssistantExists {
			out.SampleStatus = "no_answer"
		}
		return out
	}
	if !s.AnswerRetained || !s.AnsweredSeq.Valid || s.AnsweredSeq.Int64 < 0 {
		return out
	}
	out.AnsweredSeq = strconv.FormatInt(s.AnsweredSeq.Int64, 10)
	out.AnsweredAt = contextPoint(s.AnsweredAt)
	knownFloor := s.StateVersion > 0 && s.WindowFloor >= 0
	if knownFloor && s.AnsweredSeq.Int64 < s.WindowFloor {
		out.SampleRelation = "prior_window"
	}
	if !s.Step.Valid || s.Step.Int64 < 0 {
		return out
	}
	out.Step = strconv.FormatInt(s.Step.Int64, 10)
	if s.RunID == "" || s.LinkedRequestID != s.RequestID {
		if !s.StepRowExists && live && s.Status == "running" && s.RunID != "" && s.RunID == s.CurrentRunID {
			out.SampleStatus = "pending_record"
		}
		return out
	}
	out.SampleStatus = "partial"
	switch s.Mode {
	case "full", "compact":
		out.ProjectionMode = s.Mode
	}
	if s.FirstSeq.Valid && s.FirstSeq.Int64 >= 0 {
		out.FirstIncludedSeq = strconv.FormatInt(s.FirstSeq.Int64, 10)
	}
	if s.DroppedGroups.Valid && s.DroppedGroups.Int64 >= 0 {
		out.DroppedGroups = strconv.FormatInt(s.DroppedGroups.Int64, 10)
	}
	if s.Used.Valid && s.Used.Int64 >= 0 && s.Used.Int64 <= 1<<31-1 {
		out.Used = contextQuantity(int(s.Used.Int64), "estimated")
	}
	// Decode nullable scalar fields: absent and JSON null are not zero budgets. Reject any
	// unproved decomposition or range before computing ratios.
	var budget struct {
		Version                                                   int
		ContextLimit, OutputReserve, EffectiveMargin, UsableLimit *int
		WindowStartSeq                                            *int64
		ShakeBeforeSeq                                            int64 // absent in older budgets and unshaken windows
		LimitSource                                               string
		System, State, Tools, History                             *int
	}
	if out.Used.Tokens == nil || json.Unmarshal([]byte(s.Budget), &budget) != nil || budget.Version != 1 ||
		out.ProjectionMode == "unknown" || (budget.LimitSource != "configured" && budget.LimitSource != "default") {
		return out
	}
	for _, n := range []*int{budget.ContextLimit, budget.OutputReserve, budget.EffectiveMargin, budget.UsableLimit, budget.System, budget.State, budget.Tools, budget.History} {
		if n == nil || *n < 0 || *n > 1<<31-1 {
			return out
		}
	}
	usable := int64(*budget.ContextLimit) - int64(*budget.OutputReserve) - int64(*budget.EffectiveMargin)
	total := int64(*budget.System) + int64(*budget.State) + int64(*budget.Tools) + int64(*budget.History)
	// ContextLimit stays physical. The admitted margin already includes any
	// session aperture; never substitute a later policy for this observation.
	if usable <= 0 || usable != int64(*budget.UsableLimit) || total != s.Used.Int64 || total > usable ||
		budget.WindowStartSeq == nil || *budget.WindowStartSeq < 0 || budget.ShakeBeforeSeq < 0 || s.AnsweredSeq.Int64 < *budget.WindowStartSeq ||
		(s.FirstSeq.Valid && s.FirstSeq.Int64 < *budget.WindowStartSeq) {
		return out
	}
	out.LimitSource = budget.LimitSource
	out.ModelContextLimit = contextQuantity(*budget.ContextLimit, "exact")
	out.OutputReserve = contextQuantity(*budget.OutputReserve, "exact")
	out.EffectiveMargin = contextQuantity(*budget.EffectiveMargin, "exact")
	out.UsableLimit = contextQuantity(*budget.UsableLimit, "exact")
	for i, n := range []*int{budget.System, budget.State, budget.Tools, budget.History} {
		out.Segments[i].ContextTokens = contextQuantity(*n, "estimated")
	}
	out.SampleStatus = "available"
	// A manual shake changes the durable projection without moving the floor.
	// Keep the old breakdown for estimation, but not its occupancy on resume.
	if knownFloor && (*budget.WindowStartSeq < s.WindowFloor ||
		(*budget.WindowStartSeq == s.WindowFloor && budget.ShakeBeforeSeq < s.ShakeBeforeSeq)) {
		out.SampleRelation = "prior_window"
	}
	if knownFloor && out.SampleRelation != "prior_window" && *budget.WindowStartSeq == s.WindowFloor &&
		budget.ShakeBeforeSeq == s.ShakeBeforeSeq && (!s.LastSeq.Valid || s.LastSeq.Int64 >= s.WindowFloor) {
		out.SampleRelation = "current_window"
		ratio := float64(total) / float64(usable)
		out.Occupancy = &ratio
	}
	return out
}

func (e *Engine) ObserveContextWindow(ctx context.Context, id string) (ContextWindowObservation, error) {
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return ContextWindowObservation{}, err
	}
	if err := e.requireNativeContext(ctx, id); err != nil {
		return ContextWindowObservation{}, err
	}
	sample, err := e.store.ReadContextWindowSample(ctx, id)
	if err != nil {
		return ContextWindowObservation{}, err
	}
	e.runsMu.Lock()
	live := e.runs[id] != nil
	e.runsMu.Unlock()
	out := projectContextWindow(sample, live)
	return out, ctx.Err()
}

// GetContextGraph reads a bounded neighborhood of the selected session. It never
// writes Workflow facts or changes references, verification, or delivery status.
func (e *Engine) GetContextGraph(ctx context.Context, id string) (ContextGraphView, error) {
	return e.getContextGraph(ctx, id, nil)
}

type contextProjectionOptions struct {
	includeExperience             bool
	experienceMore                bool
	locators                      []knowledge.Node
	highWatermark                 uint64
	eventTruncated, nodeTruncated bool
	taskVersion, runEpoch         int64
	runID                         string
}

func (e *Engine) getContextGraph(ctx context.Context, id string, projection *contextProjectionOptions) (ContextGraphView, error) {
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return ContextGraphView{}, err
	}
	if err := e.requireNativeContext(ctx, id); err != nil {
		return ContextGraphView{}, err
	}
	var state taskstate.State
	var err error
	if projection == nil {
		state, err = e.loadTaskState(ctx, id)
	} else {
		basis, readErr := e.store.ReadContextVerificationBasis(ctx, id)
		if readErr != nil {
			return ContextGraphView{}, readErr
		}
		projection.taskVersion, projection.runEpoch, projection.runID = basis.Task.Version, basis.RunEpoch, basis.RunID
		state, err = taskstate.Decode(basis.Task.Version, basis.Task.JSON)
	}
	if err != nil {
		return ContextGraphView{}, err
	}
	workspace, err := e.agentWorkspace(ctx, id)
	if err != nil {
		return ContextGraphView{}, err
	}
	notes := make([]ThreadNote, len(state.Notes))
	for i, n := range state.Notes {
		notes[i] = threadctx.NoteView(n)
	}
	if err := e.applyNotes(ctx, workspace, id, true, state.Notes, notes); err != nil {
		return ContextGraphView{}, err
	}
	return e.contextGraphSelected(ctx, id, state, notes, projection)
}

func (e *Engine) contextGraph(ctx context.Context, id string, state taskstate.State, notes []ThreadNote) (ContextGraphView, error) {
	return e.contextGraphSelected(ctx, id, state, notes, nil)
}

func (e *Engine) contextGraphSelected(ctx context.Context, id string, state taskstate.State, notes []ThreadNote, projection *contextProjectionOptions) (ContextGraphView, error) {
	view := ContextGraphView{SessionID: id, StateVersion: state.Version, CapturedAt: time.Now().UTC(), Nodes: []ContextNode{}, Links: []ContextLink{}, Attention: []AttentionItem{}}
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return view, err
	}
	page, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: id, Limit: 1})
	if err != nil {
		return view, err
	}
	view.PrunedThrough = page.PrunedThrough
	if projection != nil {
		projection.highWatermark = page.HighWatermark
	}
	events, truncated, err := e.store.ContextEvents(ctx, id, MaxContextEvents)
	if err != nil {
		return view, err
	}
	view.Truncated = truncated
	if projection != nil {
		projection.eventTruncated = truncated
	}
	root := "session:" + id
	view.Nodes = append(view.Nodes, ContextNode{ID: root, Kind: "session", SourceRef: root, Status: "context", Validation: "record_checked", Freshness: "current"})
	seen := map[string]bool{root: true}
	add := func(n ContextNode, relation string) {
		if seen[n.ID] {
			return
		}
		if len(view.Nodes) >= MaxContextNodes {
			view.Truncated = true
			if projection != nil {
				projection.nodeTruncated = true
			}
			return
		}
		seen[n.ID] = true
		n.Summary = threadctx.Cut(diag.MaskSecrets(n.Summary), 300)
		n.SourceRef = diag.MaskSecrets(n.SourceRef)
		view.Nodes = append(view.Nodes, n)
		view.Links = append(view.Links, ContextLink{From: root, To: n.ID, Kind: relation})
	}
	addExperience := func(n knowledge.Node) error {
		x := n.Experience
		add(ContextNode{ID: "experience:" + n.ID, Kind: "experience", Summary: x.Definition.ProblemPattern,
			SourceRef: fmt.Sprintf("cognition:%s@%d", n.ID, n.Version), Status: x.State, Validation: x.Confidence, Freshness: "requires_condition_check"}, "experience")
		if !seen["experience:"+n.ID] {
			return nil
		}
		// The locator carries the origin's definition, not the aggregate owner's private Uses.
		// Keep the owner's withdrawal check without making this reader derive from co-consumers.
		if err := e.runtimeEventAccess(ctx, n.SessionID); err != nil {
			return err
		}
		if origin := x.Origin.Source.SessionID; !slices.Contains(view.Sources, origin) {
			view.Sources = append(view.Sources, origin)
		}
		// A current counterexample warning does convey consumer-derived information. Its readers
		// must remain reachable by withdrawal, unlike readers of the origin-only validated locator.
		if x.State == knowledge.ExperienceNeedsRevision && !slices.Contains(view.Sources, n.SessionID) {
			view.Sources = append(view.Sources, n.SessionID)
		}
		return nil
	}
	// Public 16b reserves its bounded node space for represented counterexamples
	// before ordinary nodes can consume it. The legacy native order is unchanged.
	if projection != nil && projection.includeExperience {
		for _, n := range projection.locators {
			if n.Experience.State == knowledge.ExperienceNeedsRevision {
				if err := addExperience(n); err != nil {
					return view, err
				}
			}
		}
	}
	// Verification is taken from the authoritative Task State, never event payload.
	// Historical delivery is not a fresh filesystem verification and cannot be reused.
	if v := state.Verification; v != nil {
		freshness := "unknown"
		fingerprint, err := e.workspaceFingerprint(ctx, id)
		if err != nil {
			return view, err
		}
		if fingerprint != "" && v.Fingerprint != "" {
			freshness = "stale"
			if fingerprint == v.Fingerprint {
				freshness = "current"
			}
		}
		add(ContextNode{ID: "verification", Kind: "verification", Summary: "Verification: " + v.Status, SourceRef: fmt.Sprintf("task_state:%d:verification", state.Version), Status: v.Status, Validation: "record_checked", Freshness: freshness}, "records")
	}
	if d := state.DeliveryResult; d != nil {
		add(ContextNode{ID: "delivery", Kind: "delivery", Summary: "Last delivery verification: " + d.Status, SourceRef: fmt.Sprintf("task_state:%d:delivery", state.Version), Status: d.Status, Validation: "record_checked", Freshness: "historical"}, "records")
	}
	for _, c := range state.Claims {
		if c.CountsAsRequired() && string(c.Status) != "confirmed" && string(c.Status) != "revalidated" {
			add(ContextNode{ID: "claim:" + c.ID, Kind: "verification", Summary: "Unresolved required claim: " + c.Statement, SourceRef: fmt.Sprintf("task_state:%d:claim:%s", state.Version, c.ID), Status: string(c.Status), Validation: "record_checked", Freshness: "current"}, "requires")
		}
	}
	if wf := state.Workflow; wf != nil {
		add(ContextNode{ID: "workflow", Kind: "workflow", Summary: "Workflow action: " + wf.CurrentAction + "; status: " + wf.Status, SourceRef: fmt.Sprintf("task_state:%d:workflow", state.Version), Status: wf.Status, Validation: "record_checked", Freshness: "current"}, "constrains")
	}
	workers, err := e.hubTasks(ctx, id, state)
	if err != nil {
		return view, err
	}
	workerByID := make(map[string]HubTask, len(workers))
	for _, worker := range workers {
		if worker.WorkerID != "" {
			workerByID[worker.WorkerID] = worker
		}
	}
	for _, event := range events {
		if event.Type == "tool.end" || event.Type == "eval.callback" {
			node, ok, err := e.contextExecution(ctx, id, event)
			if err != nil {
				return view, err
			}
			if !ok {
				view.RejectedCandidates++
				continue
			}
			add(node, "observed")
		} else if event.Type == "worker.result.ready" {
			worker, ok := workerByID[event.WorkerID]
			if !ok || worker.Error != "" {
				view.RejectedCandidates++
				continue
			}
			add(ContextNode{ID: "worker:" + worker.WorkerID, Kind: "worker", Summary: "Worker result: " + worker.State + "; verification: " + worker.Verification, SourceRef: "session:" + worker.WorkerID, EventID: event.ID, Status: worker.State, Validation: "record_checked", Freshness: "current"}, "delegates")
			if seen["worker:"+worker.WorkerID] && !slices.Contains(view.Sources, worker.WorkerID) {
				view.Sources = append(view.Sources, worker.WorkerID)
			}
		} else {
			// State records above are authoritative. An event is only a discovery cue.
			// Do not infer facts or successful verification from a caller-supplied event.
			view.RejectedCandidates++
		}
	}
	for _, ref := range state.References {
		if ref.State == taskstate.RefExcluded || ref.State == taskstate.RefSuggested {
			continue
		}
		if ref.Kind == taskstate.RefThread {
			if err := e.runtimeEventAccess(ctx, ref.Target); err != nil {
				continue
			}
		}
		provenance, err := e.SourceStatus(ctx, id, taskstate.EntryRef(taskstate.EntryReference, ref.ID, ref))
		if err != nil {
			return view, err
		}
		if provenance.Withdrawn {
			continue
		}
		validation := "unverified"
		if provenance.Recorded && provenance.LineageComplete {
			validation = "record_checked"
		}
		add(ContextNode{ID: "reference:" + ref.ID, Kind: "reference", Summary: ref.Kind + ": " + ref.Target, SourceRef: ref.Target, Status: ref.State, Validation: validation, Freshness: "unknown"}, "includes")
		if ref.Kind == taskstate.RefThread && seen["reference:"+ref.ID] && !slices.Contains(view.Sources, ref.Target) {
			view.Sources = append(view.Sources, ref.Target)
		}
	}
	for _, note := range notes {
		if note.Applicability == threadctx.ApplicabilityWithdrawn || note.Applicability == threadctx.ApplicabilityMissing {
			continue
		}
		validation := "unverified"
		if !note.LineageIncomplete && note.Origin != "" {
			validation = "record_checked"
		}
		add(ContextNode{ID: "note:" + note.ID, Kind: "note", Summary: note.Text, SourceRef: "note:" + note.ID, Status: "context", Validation: validation, Freshness: note.Applicability}, "cites")
	}
	if (projection == nil && cognitionReadAllowed(ctx)) || (projection != nil && projection.includeExperience) {
		var cognitive []knowledge.Node
		if projection == nil {
			reader, err := e.cognitiveReader(ctx, id)
			if err != nil {
				return ContextGraphView{}, err
			}
			cognitive, err = e.store.ExperienceContext(ctx, reader)
			if err != nil {
				return ContextGraphView{}, err
			}
		} else {
			cognitive = projection.locators
		}
		for _, n := range cognitive {
			if projection != nil && n.Experience.State == knowledge.ExperienceNeedsRevision {
				continue // already considered in the reserved public pass
			}
			if err := addExperience(n); err != nil {
				return view, err
			}
		}
	}
	view.Attention = contextAttention(view.Nodes)
	// Revalidate cross-session sources before returning a cached projection.
	for _, source := range view.Sources {
		if err := e.runtimeEventAccess(ctx, source); err != nil {
			return ContextGraphView{}, err
		}
	}
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return ContextGraphView{}, err
	}
	latest, err := e.loadTaskState(ctx, id)
	if err != nil {
		return ContextGraphView{}, err
	}
	if latest.Version != state.Version {
		return ContextGraphView{}, ErrContextObservationDrift
	}
	if projection != nil {
		after, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: id, Limit: 1})
		if err != nil {
			return ContextGraphView{}, err
		}
		if after.HighWatermark != page.HighWatermark || after.PrunedThrough != page.PrunedThrough {
			return ContextGraphView{}, ErrContextObservationDrift
		}
	}
	return view, nil
}

func (e *Engine) contextExecution(ctx context.Context, id string, event Event) (ContextNode, bool, error) {
	var fields struct {
		ExecutionID string `json:"executionId"`
		Name        string `json:"name"`
		Tool        string `json:"tool"`
		OK          bool   `json:"ok"`
	}
	if err := json.Unmarshal(event.Data, &fields); err != nil {
		return ContextNode{}, false, err
	}
	tool := fields.Name
	if tool == "" {
		tool = fields.Tool
	}
	node := ContextNode{ID: "event:" + event.ID, Kind: "tool", SourceRef: "event:" + event.ID, EventID: event.ID, Validation: "record_checked", Freshness: "historical"}
	if fields.ExecutionID != "" {
		x, err := e.store.Execution(ctx, fields.ExecutionID)
		if errors.Is(err, session.ErrExecutionNotFound) {
			return node, false, nil
		}
		if err != nil {
			return node, false, err
		}
		if x.SessionID != id || x.RunID != event.RunID || x.ToolName != tool || !x.LineageComplete || x.Outcome == session.OutcomeAdmitted {
			return node, false, nil
		}
		request, err := e.store.Request(ctx, x.RequestID)
		if err != nil {
			return node, false, err
		}
		if request.SessionID != id || request.RunID != event.RunID || !request.LineageComplete || request.AnsweredSeq == nil {
			return node, false, nil
		}
		projection, err := e.store.Projection(ctx, id)
		if err != nil {
			return node, false, err
		}
		if projection.Isolated != "" || slices.Contains(projection.Withheld, *request.AnsweredSeq) {
			return node, false, nil
		}
		node.SourceRef = "execution:" + x.ExecutionID
		node.Status = string(x.Outcome)
	} else {
		// Read-only/denied calls have no side-effect execution row. Require the
		// matching committed tool message before accepting the host outcome metadata.
		if event.RunID == "" || event.CorrelationID == "" {
			return node, false, nil
		}
		rows, err := e.store.RuntimeToolMessages(ctx, id, event.RunID, event.CorrelationID)
		if err != nil {
			return node, false, err
		}
		messages, err := e.hostMessages(ctx, id, rows)
		if err != nil {
			return node, false, err
		}
		foundCall, foundResult := false, false
		for _, row := range messages {
			if row.Withheld {
				return node, false, nil
			}
			var m protocol.Message
			if err := json.Unmarshal(row.JSON, &m); err != nil {
				return node, false, err
			}
			for _, call := range m.ToolCalls {
				if call.ID == event.CorrelationID && agent.ExecutionName(call) == tool {
					foundCall = true
				}
			}
			if m.ToolCallID == event.CorrelationID {
				foundResult = true
				node.Status = "failed"
				if fields.OK {
					node.Status = "completed"
				}
				node.SourceRef = fmt.Sprintf("message:%s:%d", id, row.Seq)
			}
		}
		if !foundCall || !foundResult {
			return node, false, nil
		}
	}
	node.Summary = tool + ": " + node.Status + " (execution outcome, not semantic verification)"
	return node, true, nil
}

func scopedContextHandle(scopeKey, domain, sessionID, value string) string {
	h := hmac.New(sha256.New, []byte(scopeKey))
	for _, v := range []string{domain, sessionID, value} {
		_, _ = fmt.Fprintf(h, "%d:%s", len(v), v)
	}
	return "ref_" + hex.EncodeToString(h.Sum(nil)[:24])
}

func contextCode(input string, allowed ...string) string {
	if slices.Contains(allowed, input) {
		return input
	}
	return "unknown"
}

func publicContextStatus(kind, input string) string {
	switch kind {
	case "session", "note":
		return contextCode(input, "context")
	case "verification":
		return contextCode(input, "passed", "failed", "unknown", "error", "spec_unapproved", "confirmed", "revalidated", "rejected", "stale", "unsettled", "needs_evidence", "pending", "refuted", "open", "proposed", "invalidated")
	case "delivery":
		if input == DeliveryUnavailable {
			return "unavailable"
		}
		return contextCode(input, "verified", "unverified", "pending", "failed", "unknown", "stale", "blocked", "unavailable")
	case "workflow", "worker":
		return contextCode(input, "open", "queued", "proposed", "running", "completed", "failed", "interrupted", "waiting", "waiting_gate", "ready_to_finish", "blocked", "done", "resolved", "dropped", "pending", "active", "cancelled", "ready", "assigned", "verifying")
	case "tool":
		return contextCode(input, "completed", "failed", "unknown", "denied", "abandoned", "cancelled", "outcome_unknown")
	case "reference":
		return contextCode(input, "selected", "active", "included", "proven", "pending")
	case "experience":
		return contextCode(input, knowledge.ExperienceCandidate, knowledge.ExperienceValidated, knowledge.ExperienceNeedsEvidence, knowledge.ExperienceRejected, knowledge.ExperienceNeedsRevision)
	}
	return "unknown"
}

func (e *Engine) contextExperienceSnapshot(ctx context.Context, id string) ([]knowledge.Node, bool, error) {
	reader, err := e.cognitiveReader(ctx, id)
	if err != nil {
		return nil, false, err
	}
	locators, more, err := e.store.ExperienceContextBounded(ctx, reader)
	if errors.Is(err, ErrCognitionDisabled) {
		return nil, false, ErrContextExperienceUnavailable
	}
	return locators, more, err
}

type experienceContextVersion struct {
	ID      string
	Version int64
}

func contextExperienceRevisions(nodes []knowledge.Node) []experienceContextVersion {
	out := make([]experienceContextVersion, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, experienceContextVersion{n.ID, n.Version})
	}
	return out
}

// ObserveContextGraph uses the bounded native authority, but constructs a separate allowlisted
// projection. scopeKey is supplied only by the authenticated Host; it is never an input field.
func (e *Engine) ObserveContextGraph(ctx context.Context, id string, includeExperience bool, scopeKey string) (ContextGraphObservation, error) {
	if scopeKey == "" {
		return ContextGraphObservation{}, session.ErrInvalid
	}
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return ContextGraphObservation{}, err
	}
	projection := contextProjectionOptions{includeExperience: includeExperience}
	var xp []experienceContextVersion
	if includeExperience {
		if !cognitionReadAllowed(ctx) {
			return ContextGraphObservation{}, ErrRunCognitionDisabled
		}
		var err error
		projection.locators, projection.experienceMore, err = e.contextExperienceSnapshot(ctx, id)
		if err != nil {
			return ContextGraphObservation{}, err
		}
		xp = contextExperienceRevisions(projection.locators)
	}
	graph, err := e.getContextGraph(ctx, id, &projection)
	if err != nil {
		return ContextGraphObservation{}, err
	}
	if includeExperience {
		current, more, err := e.contextExperienceSnapshot(ctx, id)
		if err != nil {
			return ContextGraphObservation{}, err
		}
		if more != projection.experienceMore || !slices.Equal(xp, contextExperienceRevisions(current)) {
			return ContextGraphObservation{}, ErrContextObservationDrift
		}
	}
	basis, err := e.store.ReadContextVerificationBasis(ctx, id)
	if err != nil {
		return ContextGraphObservation{}, err
	}
	if basis.Task.Version != projection.taskVersion || basis.RunEpoch != projection.runEpoch || basis.RunID != projection.runID {
		return ContextGraphObservation{}, ErrContextObservationDrift
	}
	return projectContextGraph(graph, projection, scopeKey)
}

func projectContextGraph(graph ContextGraphView, projection contextProjectionOptions, scopeKey string) (ContextGraphObservation, error) {
	out := ContextGraphObservation{
		StateVersion: strconv.FormatInt(graph.StateVersion, 10), PrunedThrough: strconv.FormatUint(graph.PrunedThrough, 10),
		Nodes: []ProjectedContextNode{}, Links: []ContextLink{}, Attention: []ProjectedContextAttention{}, PartialReasons: []string{},
		ExperienceStatus: "not_requested", AlertCoverage: "complete_for_snapshot",
	}
	if projection.includeExperience {
		out.ExperienceStatus = "included"
	}
	if projection.eventTruncated {
		out.PartialReasons = append(out.PartialReasons, "event_limit")
	}
	if projection.nodeTruncated {
		out.PartialReasons = append(out.PartialReasons, "node_limit")
	}
	if projection.experienceMore {
		out.PartialReasons = append(out.PartialReasons, "experience_source_limit")
		out.ExperienceStatus = "partial"
	}
	if graph.PrunedThrough > 0 {
		out.PartialReasons = append(out.PartialReasons, "history_pruned")
	}
	if len(out.PartialReasons) > 0 {
		out.AlertCoverage = "partial"
		if projection.includeExperience && projection.nodeTruncated {
			out.ExperienceStatus = "partial"
		}
	}
	key := func(domain, value string) string {
		return scopedContextHandle(scopeKey, domain, graph.SessionID, value)
	}
	nodeMap := make(map[string]ProjectedContextNode, len(graph.Nodes))
	revisions := make(map[string]string, len(projection.locators))
	for _, n := range projection.locators {
		revisions["experience:"+n.ID] = strconv.FormatInt(n.Version, 10)
	}
	for _, node := range graph.Nodes {
		if node.Kind == "experience" && !projection.includeExperience {
			continue
		}
		kind := contextCode(node.Kind, "session", "verification", "delivery", "workflow", "worker", "tool", "reference", "note", "experience")
		validation := contextCode(node.Validation, "record_checked", "unverified", "conditional", "contested", "unknown")
		freshness := contextCode(node.Freshness, "current", "stale", "historical", "requires_condition_check", "unknown", "source_checked", "unverified")
		label := kind
		if node.Kind == "experience" && node.Status == knowledge.ExperienceNeedsRevision {
			label = "experience_counterexample"
		}
		safe := ProjectedContextNode{ID: key("node", node.ID), Kind: kind, Status: publicContextStatus(kind, node.Status), Validation: validation, Freshness: freshness, LabelCode: label,
			Source: ProjectedContextSource{Kind: kind, Ref: key("source", node.SourceRef), Revision: revisions[node.ID]}}
		out.Nodes = append(out.Nodes, safe)
		nodeMap[node.ID] = safe
	}
	for _, link := range graph.Links {
		from, fok := nodeMap[link.From]
		to, tok := nodeMap[link.To]
		if fok && tok {
			out.Links = append(out.Links, ContextLink{From: from.ID, To: to.ID,
				Kind: contextCode(link.Kind, "records", "requires", "constrains", "observed", "delegates", "includes", "cites", "experience")})
		}
	}
	// Reuse the native attention rank before imposing the separate byte/count limit on
	// the encoded public items. A condition-check alert is not a substitute for a counterexample.
	for _, alert := range contextAttentionCandidates(graph.Nodes, true) {
		node, ok := nodeMap[alert.NodeID]
		if !ok {
			continue
		}
		item := ProjectedContextAttention{NodeID: node.ID, Reason: alert.Reason, Validation: node.Validation, Freshness: node.Freshness}
		next := append(out.Attention, item)
		raw, err := json.Marshal(next)
		if err != nil {
			return ContextGraphObservation{}, err
		}
		if len(next) > MaxAttentionItems || len(raw) > MaxAttentionBytes {
			out.PartialReasons = append(out.PartialReasons, "attention_limit")
			out.AlertCoverage = "partial"
			break
		}
		out.Attention = next
	}
	out.Truncated = len(out.PartialReasons) > 0
	data, err := json.Marshal(out)
	if err != nil {
		return ContextGraphObservation{}, err
	}
	if len(data) > 128<<10 {
		return ContextGraphObservation{}, ErrContextProjectionTooLarge
	}
	out.Cut = contextDigest(struct {
		Graph      json.RawMessage
		Watermark  uint64
		Sources    []string
		Experience []experienceContextVersion
		RunEpoch   int64
		RunID      string
	}{data, projection.highWatermark, graph.Sources, contextExperienceRevisions(projection.locators), projection.runEpoch, projection.runID})
	return out, nil
}

func contextAttentionCandidates(nodes []ContextNode, allExperienceReasons bool) []AttentionItem {
	type candidate struct {
		node     ContextNode
		priority int
		reason   string
	}
	candidates := make([]candidate, 0, len(nodes))
	for _, node := range nodes {
		if node.Kind != "experience" && node.Validation != "record_checked" {
			continue
		}
		priority, reason := 0, ""
		switch node.Kind {
		case "experience":
			priority, reason = 1, "experience_condition_check"
			if node.Status == knowledge.ExperienceNeedsRevision {
				priority, reason = 5, "experience_counterexample"
				if allExperienceReasons {
					priority = 6
				}
			}
		case "verification":
			if node.Status != "passed" || node.Freshness != "current" {
				priority, reason = 5, "unresolved_verification"
			}
		case "delivery":
			if node.Status != DeliveryVerified {
				priority, reason = 5, "unresolved_delivery"
			}
		case "tool":
			if node.Status != "completed" {
				priority, reason = 4, "recent_tool_failure"
			}
		case "reference":
			priority, reason = 3, "selected_reference"
		case "worker":
			priority, reason = 2, "worker_result"
		case "workflow":
			priority, reason = 1, "workflow_constraint"
		}
		if priority > 0 {
			candidates = append(candidates, candidate{node, priority, reason})
		}
		if allExperienceReasons && reason == "experience_counterexample" {
			candidates = append(candidates, candidate{node, 1, "experience_condition_check"})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].priority > candidates[j].priority })
	out := make([]AttentionItem, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, AttentionItem{NodeID: c.node.ID, Reason: c.reason, Summary: c.node.Summary, SourceRef: c.node.SourceRef, Validation: c.node.Validation, Freshness: c.node.Freshness})
	}
	return out
}

func contextAttention(nodes []ContextNode) []AttentionItem {
	out := []AttentionItem{}
	bytes := 2
	for _, item := range contextAttentionCandidates(nodes, false) {
		raw, _ := json.Marshal(item)
		if len(out) == MaxAttentionItems || bytes+len(raw)+1 > MaxAttentionBytes {
			break
		}
		out = append(out, item)
		bytes += len(raw) + 1
	}
	return out
}

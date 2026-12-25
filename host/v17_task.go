package host

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/runtime"
)

func v17TaskEdit(r *hostapi.TaskStateEditRequest) runtime.TaskStateEdit {
	e := runtime.TaskStateEdit{Brief: r.Brief}
	if ref := r.Reference; ref != nil {
		e.Reference = &runtime.TaskReferenceEdit{Kind: ref.Kind, Target: ref.Target, Note: ref.Note, State: ref.State}
	}
	if n := r.Note; n != nil {
		e.Note = &runtime.ThreadNoteEdit{ID: n.ID, Text: n.Text, Remove: n.Remove}
	}
	return e
}

func validV17C(req any) bool {
	switch r := req.(type) {
	case *hostapi.TaskStateEditRequest:
		if r.Brief != nil && strings.ContainsRune(*r.Brief, 0) {
			return false
		}
		if n := r.Note; n != nil && ((n.ID != "" && !p3ID.MatchString(n.ID)) || len(n.Text) > runtime.MaxThreadNoteBytes) {
			return false
		}
		if ref := r.Reference; ref != nil {
			if ref.Note != nil && (len(*ref.Note) > 512 || strings.ContainsRune(*ref.Note, 0)) {
				return false
			}
			if strings.TrimSpace(ref.Target) != ref.Target || strings.IndexFunc(ref.Target, unicode.IsControl) >= 0 {
				return false
			}
			switch ref.Kind {
			case "path":
				if !p4DebugPath(ref.Target) || strings.ContainsRune(ref.Target, ':') {
					return false
				}
			case "thread":
				if !hostapi.ValidP4ID(ref.Target) {
					return false
				}
			default:
				return false
			}
		}
		return v17TaskEdit(r).Validate() == nil
	case *hostapi.TaskThreadResolveRequest:
		return r.State == "open" || r.State == "done" || r.State == "dropped"
	case *hostapi.TaskThreadNotesRequest, *hostapi.TaskContextResetRequest:
		return true
	case *hostapi.ChecksResultsListRequest:
		return r.BeforeSeq >= -1 && r.Limit >= 1 && r.Limit <= 200
	case *hostapi.ChecksArtifactGetRequest:
		return p3Digest.MatchString(r.Hash)
	case *hostapi.SessionCheckpointsListRequest:
		return r.Limit >= 1 && r.Limit <= 200
	case *hostapi.AgentEffectivePromptRequest:
		switch r.Policy {
		case "", hostapi.PolicyReadOnly, hostapi.PolicyWorkspace, hostapi.PolicyFull:
		default:
			return false
		}
		return (r.Agent == "" || p3ID.MatchString(r.Agent)) && agent.ValidDelegation(r.Delegation)
	}
	return false
}

func handleV17C(ctx context.Context, h *callEnv, req any) (any, error) {
	switch r := req.(type) {
	case *hostapi.TaskStateEditRequest:
		if ref := r.Reference; ref != nil && ref.State != "removed" {
			switch ref.Kind {
			case "thread":
				if _, _, err := h.engine.Session(ctx, ref.Target); err != nil {
					return nil, err
				}
				if err := h.engine.HostSessionAccess(ctx, ref.Target); err != nil {
					return nil, p3Hidden()
				}
			case "path":
				checkout, err := h.engine.WP8OpenCheckout(ctx, r.Scope.SessionID)
				if err != nil {
					return nil, err
				}
				if rel, err := checkout.Authorize(ref.Target, true); err != nil || rel != ref.Target {
					return nil, p3Hidden()
				}
			}
		}
		info, err := h.engine.EditTaskState(ctx, r.Scope.SessionID, v17TaskEdit(r))
		if errors.Is(err, runtime.ErrTooManyNotes) {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "the thread has reached its user note limit")
		}
		if err != nil {
			return nil, err
		}
		return v17TaskProjection(ctx, h, info.SessionID, "")
	case *hostapi.TaskThreadResolveRequest:
		actor := h.cc.Principal.Name
		edit := runtime.TaskStateEdit{Resolve: &runtime.TaskResolveEdit{State: r.State, Actor: actor}}
		if edit.Validate() != nil {
			return nil, hostapi.NewError(hostapi.CodeNotAuthenticated, "")
		}
		info, err := h.engine.ResolveThread(ctx, r.Scope.SessionID, r.State, actor)
		if err != nil {
			return nil, err
		}
		return v17TaskProjection(ctx, h, info.SessionID, actor)
	case *hostapi.TaskContextResetRequest:
		info, err := h.engine.ResetContext(ctx, r.Scope.SessionID)
		if err != nil {
			return nil, err
		}
		return v17TaskProjection(ctx, h, info.SessionID, "")
	case *hostapi.TaskThreadNotesRequest:
		return v17ThreadNotes(ctx, h, r.Scope.SessionID)
	case *hostapi.ChecksResultsListRequest:
		rows, err := h.engine.CheckResults(ctx, r.Scope.SessionID, r.BeforeSeq, r.Limit)
		if err != nil {
			return nil, err
		}
		out := hostapi.ChecksResultsListView{SessionID: r.Scope.SessionID, Results: make([]hostapi.WP8CheckResult, 0, len(rows))}
		for i := range rows {
			v, err := wp8CheckResult(&rows[i], rows[i].Check)
			if err != nil {
				return nil, err
			}
			v.CheckID, v.Kind, v.Status, v.Provenance = v17Sanitize(v.CheckID), v17Sanitize(v.Kind), v17Sanitize(v.Status), v17Sanitize(v.Provenance)
			v.EpisodeID, v.EpisodeStatus, v.WorkUnitID, v.SpecDigest = v17Sanitize(v.EpisodeID), v17Sanitize(v.EpisodeStatus), v17Sanitize(v.WorkUnitID), v17Sanitize(v.SpecDigest)
			out.Results = append(out.Results, *v)
		}
		return out, nil
	case *hostapi.ChecksArtifactGetRequest:
		a, err := h.engine.CheckArtifact(ctx, r.Scope.SessionID, r.Hash)
		if err != nil {
			return nil, err
		}
		return v17CheckArtifact(a), nil
	case *hostapi.SessionCheckpointsListRequest:
		return v17Checkpoints(ctx, h, r)
	case *hostapi.AgentEffectivePromptRequest:
		return v17EffectivePrompt(ctx, h, r)
	}
	return nil, p3Invalid()
}

// Use the same bounded, reference-authorized projection as task.contextView, never the
// runtime state document (which includes workflow internals, provenance and raw errors).
func v17TaskProjection(ctx context.Context, h *callEnv, sid, actor string) (hostapi.TaskStateEditView, error) {
	h.markEffectCommitted(sid, "")
	view, err := h.engine.HostTaskContextWP8(ctx, sid, runtime.HostTaskViewQuery{NotificationLimit: hostapi.MaxTaskViewNotifications, MaxTextBytes: hostapi.MaxTaskSummaryBytes})
	if err != nil {
		return hostapi.TaskStateEditView{}, err
	}
	if view.Withdrawn {
		return hostapi.TaskStateEditView{}, p3Hidden()
	}
	v, _, err := wp8ProjectTaskContext(view, 0, len(view.References))
	if err != nil {
		return hostapi.TaskStateEditView{}, err
	}
	out := hostapi.TaskStateEditView{SessionID: sid, Version: v.StoredVersion, PendingEdits: v.PendingEdits, Notifications: v.Notifications, NotificationsHasMore: v.NotificationsHasMore, NotificationsOmitted: v.NotificationsOmitted, Obligations: v.Obligations, ReadyForReview: v.ReadyForReview, EvidenceUnavailable: v.EvidenceUnavailable, StateUnavailable: v.StateUnavailable, BriefOmitted: v.BriefOmitted, TasksTruncated: v.TasksTruncated, NotesTruncated: v.NotesTruncated, ReferencesTruncated: v.ReferenceHasMore}
	if v.StateUnavailable {
		out.Notifications = nil
		out.NotificationsHasMore = out.NotificationsHasMore || len(v.Notifications) > 0
		return out, nil
	}
	state := &hostapi.TaskEditState{Brief: v17Sanitize(v.Brief), Tasks: v.Tasks, Notes: v.Notes, Resolution: hostapi.TaskEditResolution{State: v.Resolution, By: v.ResolutionBy, Actor: v17Sanitize(actor)}}
	if v.WindowStartSeq != nil {
		state.WindowStartSeq = *v.WindowStartSeq
	}
	if v.References != nil {
		state.References = *v.References
	}
	for i := range state.References {
		ref := &state.References[i]
		ref.Note = v17Sanitize(ref.Note)
		if v17Sanitize(ref.Target) != ref.Target {
			*ref = hostapi.WP8TaskReference{TargetWithheld: true, NoteOmitted: ref.Note != ""}
		}
	}
	for i := range state.Tasks {
		item := &state.Tasks[i]
		item.Objective = v17Sanitize(item.Objective)
		item.TaskID, item.AgentID, item.WorkUnitID, item.State = v17Sanitize(item.TaskID), v17Sanitize(item.AgentID), v17Sanitize(item.WorkUnitID), v17Sanitize(item.State)
		if item.SessionID != "" && (!hostapi.ValidP4ID(item.SessionID) || v17Sanitize(item.SessionID) != item.SessionID || h.engine.HostSessionAccess(ctx, item.SessionID) != nil) {
			item.SessionID = ""
			item.Objective = ""
			item.ObjectiveOmitted = true
		}
	}
	for i := range state.Notes {
		note := &state.Notes[i]
		note.Text = v17Sanitize(note.Text)
		note.ID = v17Sanitize(note.ID)
		note.By = v17Sanitize(note.By)
		paths := note.Cites[:0]
		for _, path := range note.Cites {
			if wp8SafeRelative(path) && v17Sanitize(path) == path {
				paths = append(paths, path)
			}
		}
		note.Cites = paths
	}
	state.Resolution.State = v17Sanitize(state.Resolution.State)
	state.Resolution.By = v17Sanitize(state.Resolution.By)
	for i := range out.Notifications {
		n := &out.Notifications[i]
		n.NotificationID, n.Source, n.SourceID, n.SourceRunID = v17Sanitize(n.NotificationID), v17Sanitize(n.Source), v17Sanitize(n.SourceID), v17Sanitize(n.SourceRunID)
		n.Status, n.Disposition = v17Sanitize(n.Status), v17Sanitize(n.Disposition)
	}
	out.State = state
	return out, nil
}

// Like ReadThread, cite freshness is relative to the main checkout, not a session worktree.
func v17ThreadNotes(ctx context.Context, h *callEnv, sid string) (hostapi.TaskThreadNotesView, error) {
	view, err := h.engine.ReadThread(ctx, sid)
	if err != nil {
		return hostapi.TaskThreadNotesView{}, err
	}
	if view.Withdrawn {
		return hostapi.TaskThreadNotesView{}, p3Hidden()
	}
	out := hostapi.TaskThreadNotesView{SessionID: sid, Notes: make([]hostapi.TaskThreadNote, 0, len(view.Notes))}
	var checkout runtime.WP8Checkout
	opened := false
	for _, n := range view.Notes {
		row := hostapi.TaskThreadNote{ID: v17Sanitize(n.ID), By: v17Sanitize(n.By), Text: v17Sanitize(n.Text), NeedsReview: n.NeedsReview, Stale: n.Stale, Applicability: n.Applicability, Origin: v17Sanitize(n.Origin), LineageIncomplete: n.LineageIncomplete}
		for _, c := range n.Cites {
			if !opened {
				checkout, err = h.engine.WP8OpenCheckout(ctx, "")
				if err != nil {
					return hostapi.TaskThreadNotesView{}, err
				}
				opened = true
			}
			cite := hostapi.TaskThreadCite{Withheld: true}
			if wp8SafeRelative(c.Path) && v17Sanitize(c.Path) == c.Path {
				if rel, err := checkout.Authorize(c.Path, true); err == nil && rel == c.Path {
					cite = hostapi.TaskThreadCite{Path: c.Path, Stale: c.Stale}
				}
			}
			row.Cites = append(row.Cites, cite)
		}
		out.Notes = append(out.Notes, row)
	}
	return out, nil
}

func v17CheckArtifact(a runtime.CheckArtifactData) hostapi.ChecksArtifactGetView {
	out := hostapi.ChecksArtifactGetView{Hash: a.Hash, Kind: v17Sanitize(a.Kind), Size: a.Size, Truncated: a.Truncated}
	text := v17Sanitize(strings.ToValidUTF8(string(a.Data), "\uFFFD"))
	// The JSON encoder escapes HTML, controls, quotes and line separators. Count the
	// escaped prefix once, including all metadata, without splitting a rune or escape.
	remaining := hostapi.MaxProjectionPageBytes - encodedSize(out)
	for i, r := range text {
		switch r {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			remaining -= 2
		case '<', '>', '&', '\u2028', '\u2029':
			remaining -= 6
		default:
			if r < 0x20 {
				remaining -= 6
			} else {
				remaining -= utf8.RuneLen(r)
			}
		}
		if remaining < 0 {
			// Changing false to true frees one byte, but only when another rune follows.
			if !out.Truncated && remaining == -1 && i+utf8.RuneLen(r) < len(text) {
				i += utf8.RuneLen(r)
			}
			out.Truncated = true
			text = text[:i]
			break
		}
	}
	out.Text = text
	return out
}

func v17Checkpoints(ctx context.Context, h *callEnv, r *hostapi.SessionCheckpointsListRequest) (hostapi.SessionCheckpointsListView, error) {
	rows, err := h.engine.SessionCheckpoints(ctx, r.Scope.SessionID, r.Limit)
	if err != nil {
		return hostapi.SessionCheckpointsListView{}, err
	}
	out := hostapi.SessionCheckpointsListView{Checkpoints: make([]hostapi.SessionCheckpointView, 0, len(rows))}
	for _, row := range rows {
		v := hostapi.SessionCheckpointView{SessionID: r.Scope.SessionID, Seq: row.Seq, At: row.At, Reason: v17Sanitize(row.Reason)}
		var d hostapi.SessionCheckpointDetail
		if json.Unmarshal(row.JSON, &d) == nil {
			// Never forward the raw checkpoint. Historical payloads may include a journal,
			// child goal, tool arguments, private error or answer beside the progress fields.
			for _, id := range []*string{&d.RunID, &d.Phase, &d.ToolCallID, &d.Tool, &d.Status, &d.Agent, &d.TaskID, &d.RetryOf, &d.Mode, &d.Target, &d.ChildSessionID} {
				if !hostapi.ValidP4ID(*id) {
					*id = ""
				} else {
					*id = v17Sanitize(*id)
				}
			}
			if (d.ChildSessionID == "" || h.engine.HostSessionAccess(ctx, d.ChildSessionID) == nil) && (d.Target == "" || h.engine.HostSessionAccess(ctx, d.Target) == nil) {
				v.Detail = d
			}
		}
		out.Checkpoints = append(out.Checkpoints, v)
	}
	return out, nil
}

func v17EffectivePrompt(ctx context.Context, h *callEnv, r *hostapi.AgentEffectivePromptRequest) (hostapi.AgentEffectivePromptView, error) {
	ceiling, err := NormalizeIntentAuthority(&h.cc.IntentAuthority)
	if err != nil {
		return hostapi.AgentEffectivePromptView{}, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	// This is a description, not admission. EffectivePrompt neither acquires the run
	// lock nor starts a provider, and applies the catalog agent's own ceilings.
	preview, err := h.engine.EffectivePrompt(ctx, runtime.EffectivePromptRequest{
		SessionID: r.Scope.SessionID, Agent: r.Agent, Interactive: r.Interactive,
		Policy: agent.CapPolicy(string(r.Policy), string(ceiling.Policy)), Delegation: agent.CapDelegation(r.Delegation, ceiling.Delegation),
		Subagents: h.supervisor != nil,
	})
	if errors.Is(err, agent.ErrAgentNotInCatalog) {
		return hostapi.AgentEffectivePromptView{}, p3Invalid()
	}
	if err != nil {
		return hostapi.AgentEffectivePromptView{}, err
	}
	out := hostapi.AgentEffectivePromptView{WorkspaceID: r.Scope.WorkspaceID, Trusted: preview.Trusted, Agent: v17Sanitize(preview.Agent), Policy: preview.Policy, Delegation: preview.Delegation, Layers: make([]hostapi.AgentPromptLayer, 0, len(preview.Layers)), Tools: make([]hostapi.AgentPromptTool, 0, len(preview.Tools))}
	for _, layer := range preview.Layers {
		out.Layers = append(out.Layers, hostapi.AgentPromptLayer{Kind: layer.Kind, Source: v17Sanitize(layer.Source), Scope: layer.Scope, Included: layer.Included, Reason: v17Sanitize(layer.Reason), Bytes: layer.Bytes, Text: v17Sanitize(layer.Text), Truncated: layer.Truncated, Warning: v17Sanitize(layer.Warning)})
	}
	for _, tool := range preview.Tools {
		out.Tools = append(out.Tools, hostapi.AgentPromptTool{Name: v17Sanitize(tool.Name), Permission: tool.Permission, Source: v17Sanitize(tool.Source), Included: tool.Included, Reason: v17Sanitize(tool.Reason)})
	}
	for _, s := range preview.Warnings {
		out.Warnings = append(out.Warnings, v17Sanitize(s))
	}
	if p := preview.LastProjection; p != nil {
		proj := &hostapi.AgentPromptProjection{RequestID: v17Sanitize(p.RequestID), Mode: v17Sanitize(string(p.Mode)), ReceiptNotes: p.ReceiptNotes, FloorRelaxed: p.FloorRelaxed, ToolsDigest: v17Sanitize(p.ToolsDigest), PrefixDigests: make([]string, 0, len(p.PrefixDigests))}
		for _, d := range p.PrefixDigests {
			proj.PrefixDigests = append(proj.PrefixDigests, v17Sanitize(d))
		}
		out.LastProjection = proj
	}
	return out, nil
}

package host

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func p4ImportError(err error) error {
	switch {
	case errors.Is(err, runtime.ErrImportSourceNotFound), errors.Is(err, session.ErrFenced), errors.Is(err, session.ErrNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, runtime.ErrHostImportChanged), errors.Is(err, runtime.ErrInvalidImportBundle),
		errors.Is(err, session.ErrSessionExists), errors.Is(err, session.ErrCleanupPending):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.Is(err, runtime.ErrHostImportDenied):
		return hostapi.NewError(hostapi.CodePermissionDenied, "")
	case errors.Is(err, runtime.ErrHostImportUnsupported):
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	case errors.Is(err, safefs.ErrLimit):
		return hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	case errors.Is(err, context.Canceled):
		return hostapi.NewError(hostapi.CodeCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	default:
		// API1 errors can include paths or fragments of a source transcript.
		return hostapi.NewError(hostapi.CodeUnavailable, "")
	}
}

func p4ImportText(value string) string {
	if len(value) > 256 || strings.ContainsAny(value, "/\\") || !runtime.ValidWP8PluginText(value) {
		return ""
	}
	return value
}

func handleP4SessionImportSources(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.SessionImportSourcesRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	view := hostapi.SessionImportSourcesView{Sources: []hostapi.SessionImportSourceView{}}
	generations := make(map[string]uint64)
	for _, src := range h.engine.ImportSources() {
		if err := ctx.Err(); err != nil {
			return nil, p4ImportError(err)
		}
		gen, ok := h.engine.HostImportGeneration(src.ID)
		if !ok {
			continue
		}
		generations[src.ID] = gen
		name := p4ImportText(src.Name)
		if name == "" {
			name = src.ID
		}
		view.Sources = append(view.Sources, hostapi.SessionImportSourceView{
			ID: src.ID, Name: name, Converter: src.Converter, Available: h.engine.HostImportAvailable(src.ID),
		})
	}
	h.p4.revalidate = func(context.Context) error {
		for source, gen := range generations {
			if current, ok := h.engine.HostImportGeneration(source); !ok || current != gen {
				return hostapi.NewError(hostapi.CodeNotFound, "")
			}
		}
		return nil
	}
	return p4Bounded(h.p4.method.Name, view)
}

// The same selection may be used for preview and commit. The revision MAC
// authenticates the observed metadata separately so a genuine stale selection
// can be distinguished from a made-up or cross-caller handle, without a cache.
func p4ImportBinding(h *callEnv, source string, generation uint64) string {
	return p4CursorMac(h, "wp2-import", string(mustMarshalP4([]string{
		h.cc.ClientID, h.cc.Principal.Name, h.workspaceID, h.p4.incarnation, h.p4.checkoutDigest,
		source, strconv.FormatUint(generation, 10),
	})))
}

func p4ImportRevision(h *callEnv, binding string, entry runtime.HostImportEntry) string {
	return p4CursorMac(h, "wp2-import-revision", binding, entry.Identity, entry.Revision)[:32]
}

func p4ImportHandle(h *callEnv, binding, identity, revision string) string {
	return revision + "." + p4CursorMac(h, "wp2-import-entry", binding, identity, revision)
}

func p4PinImport(h *callEnv, source string, generation uint64, continuation bool) {
	h.p4.revalidate = func(context.Context) error {
		if current, ok := h.engine.HostImportGeneration(source); !ok || current != generation {
			if continuation {
				return hostapi.NewError(hostapi.CodeCursorExpired, "")
			}
			return hostapi.NewError(hostapi.CodeNotFound, "")
		}
		return nil
	}
}

func handleP4SessionImportList(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.SessionImportListRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	scope := p4PageScope(h, req.Source, req.Query, strconv.FormatBool(req.All))
	if req.Cursor != "" {
		// Reject foreign continuations even when the other source is absent.
		if _, err := p4PageIndex(h, req.Cursor, scope, ""); hostapi.CodeOf(err) == hostapi.CodeCursorScopeMismatch {
			return nil, err
		}
	}
	catalog, err := h.engine.HostImportEntries(ctx, req.Source, req.All, req.Query)
	if err != nil {
		if req.Cursor != "" && ctx.Err() == nil {
			return nil, hostapi.NewError(hostapi.CodeCursorExpired, "")
		}
		return nil, p4ImportError(err)
	}
	p4PinImport(h, req.Source, catalog.Generation, req.Cursor != "")
	binding := p4ImportBinding(h, req.Source, catalog.Generation)
	parts := []string{"wp2-import-page", binding, strconv.FormatBool(catalog.Omitted)}
	for _, entry := range catalog.Entries {
		parts = append(parts, entry.Identity, entry.Revision, strconv.FormatBool(entry.WorkspaceMatch),
			strconv.FormatBool(entry.AlreadyImported), strconv.FormatBool(entry.SourceChanged))
	}
	snapshot := p4CursorMac(h, parts...)
	index, err := p4PageIndex(h, req.Cursor, scope, snapshot)
	if err != nil {
		return nil, err
	}
	if index > len(catalog.Entries) {
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "")
	}
	limit := req.Limit
	if limit == 0 {
		limit = 100
	}
	end := min(index+limit, len(catalog.Entries))
	view := hostapi.SessionImportListView{Entries: []hostapi.SessionImportEntryView{}, Omitted: catalog.Omitted}
	for _, entry := range catalog.Entries[index:end] {
		changed, err := h.engine.HostImportChanged(ctx, entry)
		if err != nil {
			return nil, p4ImportError(err)
		}
		revision := p4ImportRevision(h, binding, entry)
		view.Entries = append(view.Entries, hostapi.SessionImportEntryView{
			EntryID: p4ImportHandle(h, binding, entry.Identity, revision), Title: p4ImportText(entry.Title),
			Children: entry.Children, WorkspaceMatch: entry.WorkspaceMatch,
			AlreadyImported: entry.AlreadyImported, SourceChanged: changed,
		})
	}
	if end < len(catalog.Entries) {
		view.NextCursor = p4PageCursor(h, scope, snapshot, end)
	} else {
		view.Complete = !view.Omitted
	}
	return p4Bounded(h.p4.method.Name, view)
}

func p4ResolveImport(ctx context.Context, h *callEnv, source, handle string) (runtime.HostImportEntry, error) {
	var empty runtime.HostImportEntry
	revision, proof, ok := strings.Cut(handle, ".")
	if !ok || len(revision) != 32 || len(proof) != 64 {
		return empty, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	catalog, err := h.engine.HostImportEntries(ctx, source, true, "")
	if err != nil {
		return empty, p4ImportError(err)
	}
	binding := p4ImportBinding(h, source, catalog.Generation)
	for _, entry := range catalog.Entries {
		want := p4ImportHandle(h, binding, entry.Identity, revision)
		if !hmac.Equal([]byte(handle), []byte(want)) {
			continue
		}
		if !hmac.Equal([]byte(revision), []byte(p4ImportRevision(h, binding, entry))) {
			return empty, hostapi.NewError(hostapi.CodePreconditionFailed, "")
		}
		p4PinImport(h, source, catalog.Generation, false)
		return entry, nil
	}
	return empty, hostapi.NewError(hostapi.CodeNotFound, "")
}

func handleP4SessionImportPreview(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.SessionImportPreviewRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	entry, err := p4ResolveImport(ctx, h, req.Source, req.EntryID)
	if err != nil {
		return nil, err
	}
	preview, err := h.engine.HostPreviewImport(ctx, entry)
	if err != nil {
		return nil, p4ImportError(err)
	}
	s := preview.Stats
	view := hostapi.SessionImportPreviewView{
		SessionID: preview.SessionID, SHA256: "sha256:" + preview.SHA256,
		Stats: hostapi.SessionImportStats{
			Rows: s.Rows, UserMessages: s.UserMessages, AssistantMessages: s.AssistantMessages,
			ToolCalls: s.ToolCalls, ToolResults: s.ToolResults, Notices: s.Notices, Markers: s.Markers,
		},
		Children: []hostapi.SessionImportChildView{}, ChildrenSkipped: preview.ChildrenSkipped, Warnings: []string{},
	}
	if ref := preview.Source.Imported; ref != nil {
		view.AlreadyImported, view.SourceChanged = true, ref.SourceChanged
	}
	for _, child := range preview.Children {
		view.Children = append(view.Children, hostapi.SessionImportChildView{
			SessionID: child.SessionID, Rows: child.Rows, Aborted: child.Aborted,
		})
	}
	for _, warning := range preview.Warnings {
		view.Warnings = append(view.Warnings, warning.Code)
	}
	return p4Bounded(h.p4.method.Name, view)
}

func handleP4SessionImportCommit(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.SessionImportCommitRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	entry, err := p4ResolveImport(ctx, h, req.Source, req.EntryID)
	if err != nil {
		return nil, err
	}
	plan, err := h.engine.HostPrepareImport(ctx, entry, strings.TrimPrefix(req.ExpectedSHA256, "sha256:"))
	if err != nil {
		return nil, p4ImportError(err)
	}
	release, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	result, err := plan.Commit(ctx)
	release()
	if err != nil {
		mapped := p4ImportError(err)
		if !isProvablyPreEffectError(ctx, mapped) {
			h.markEffectInProgress()
		}
		return nil, mapped
	}
	h.markEffectCommitted(h.p4.sessionID, "")
	if err := h.checkPostEffectHook(h.p4.method.Name); err != nil {
		return nil, err
	}
	return p4Bounded(h.p4.method.Name, hostapi.SessionImportCommitResult{
		SessionID: result.SessionID, AlreadyImported: result.AlreadyImported,
		SourceChanged: result.SourceChanged, Sessions: result.Sessions,
	})
}

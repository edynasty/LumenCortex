package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// daemonImportCommitHook is a test seam for observing/injecting SessionImportCommit failures.
var daemonImportCommitHook func(ctx context.Context, h *hostAdapter, meta hostapi.IPCCommandMeta, req hostapi.SessionImportCommitRequest) (hostapi.SessionImportCommitResult, *hostapi.CommandReceipt, error)

// ImportOutcomeUnknown reports that a SessionImportCommit command returned an outcome that could
// not be confirmed via its durable receipt or an idempotent preview read. The command is never
// resent automatically; the caller decides what to do next.
type ImportOutcomeUnknown struct {
	Cause error
}

func (e *ImportOutcomeUnknown) Error() string {
	if e.Cause == nil {
		return "session import outcome is unknown"
	}
	return fmt.Sprintf("session import outcome is unknown: %v", e.Cause)
}

func (e *ImportOutcomeUnknown) Unwrap() error { return e.Cause }

func (r *Runtime) daemonImportSources(ctx context.Context) ([]ImportSource, error) {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	view, err := h.client.SessionImportSources(ctx, hostapi.SessionImportSourcesRequest{
		Scope:        h.client.Workspace(),
		AttachmentID: attachment.AttachmentID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]ImportSource, 0, len(view.Sources))
	for _, src := range view.Sources {
		if !src.Available {
			continue
		}
		out = append(out, ImportSource{
			ID:        src.ID,
			Name:      src.Name,
			Converter: src.Converter,
		})
	}
	return out, nil
}

func (r *Runtime) daemonListImportSessions(ctx context.Context, source string, opts ImportListOptions) ([]ImportSessionSummary, error) {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	// Never pass a client-chosen root directory in daemon mode; the Host owns the source directory.
	req := hostapi.SessionImportListRequest{
		Scope:        h.client.Workspace(),
		AttachmentID: attachment.AttachmentID,
		Source:       source,
		All:          opts.All,
		Query:        opts.Query,
		Limit:        opts.Limit,
	}
	view, err := h.client.SessionImportList(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make([]ImportSessionSummary, 0, len(view.Entries))
	for _, entry := range view.Entries {
		summary := ImportSessionSummary{
			ImportSessionSummary: lcx.ImportSessionSummary{
				Source:         source,
				Path:           entry.EntryID,
				ID:             entry.EntryID,
				Title:          entry.Title,
				Children:       entry.Children,
				WorkspaceMatch: entry.WorkspaceMatch,
			},
			Redacted: true,
			Complete: view.Complete,
			Omitted:  view.Omitted,
		}
		if entry.AlreadyImported {
			summary.Imported = &ImportRef{
				SourceChanged: entry.SourceChanged,
			}
		}
		out = append(out, summary)
	}
	return out, nil
}

func (r *Runtime) daemonPreviewImport(ctx context.Context, source, entryID string) (ImportPreview, error) {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return ImportPreview{}, err
	}
	view, err := h.client.SessionImportPreview(ctx, hostapi.SessionImportPreviewRequest{
		Scope:        h.client.Workspace(),
		AttachmentID: attachment.AttachmentID,
		Source:       source,
		EntryID:      entryID,
	})
	if err != nil {
		return ImportPreview{}, err
	}
	daemonImportSHAs.record(h, source, entryID, view.SHA256)
	return daemonPreviewFromView(source, entryID, view), nil
}

func daemonPreviewFromView(source, entryID string, view hostapi.SessionImportPreviewView) ImportPreview {
	summary := ImportSessionSummary{
		ImportSessionSummary: lcx.ImportSessionSummary{
			Source: source,
			Path:   entryID,
			ID:     entryID,
		},
		Redacted: true,
	}
	if view.AlreadyImported {
		summary.Imported = &ImportRef{
			SessionID:     view.SessionID,
			SourceChanged: view.SourceChanged,
		}
	}
	children := make([]ImportChildPreview, 0, len(view.Children))
	for _, child := range view.Children {
		children = append(children, ImportChildPreview{
			Key:       child.SessionID,
			SessionID: child.SessionID,
			Rows:      child.Rows,
			Aborted:   child.Aborted,
		})
	}
	warnings := make([]ImportWarning, 0, len(view.Warnings))
	for _, code := range view.Warnings {
		warnings = append(warnings, ImportWarning{Code: code, Message: code})
	}
	return ImportPreview{
		Source:    summary,
		SessionID: view.SessionID,
		Stats: ImportStats{
			Rows:              view.Stats.Rows,
			UserMessages:      view.Stats.UserMessages,
			AssistantMessages: view.Stats.AssistantMessages,
			ToolCalls:         view.Stats.ToolCalls,
			ToolResults:       view.Stats.ToolResults,
			Notices:           view.Stats.Notices,
			Markers:           view.Stats.Markers,
		},
		Children:        children,
		ChildrenSkipped: view.ChildrenSkipped,
		SHA256:          view.SHA256,
		Warnings:        warnings,
		Redacted:        true,
	}
}

func (r *Runtime) daemonImportSession(ctx context.Context, source, entryID string) (ImportResult, error) {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return ImportResult{}, err
	}
	expectedSHA := daemonImportSHAs.take(h, source, entryID)
	meta := h.command("session-import-commit")
	req := hostapi.SessionImportCommitRequest{
		Scope:          h.client.Workspace(),
		AttachmentID:   attachment.AttachmentID,
		Source:         source,
		EntryID:        entryID,
		ExpectedSHA256: expectedSHA,
	}
	result, receipt, commitErr := h.sendImportCommit(ctx, meta, req)
	if commitErr != nil {
		if !needsReconcile(commitErr) {
			return ImportResult{}, commitErr
		}
		return reconcileImportCommit(ctx, h, meta, req, commitErr)
	}
	if receipt != nil && receipt.Phase == hostapi.PhaseRejected {
		if receipt.Error == nil {
			return ImportResult{}, &ImportOutcomeUnknown{Cause: errors.New("a rejected receipt carries no error")}
		}
		return ImportResult{}, receipt.Error
	}
	preview := ImportPreview{
		Source: ImportSessionSummary{
			ImportSessionSummary: lcx.ImportSessionSummary{
				Source: source,
				Path:   entryID,
				ID:     entryID,
			},
			Redacted: true,
		},
		SessionID: result.SessionID,
		SHA256:    expectedSHA,
		Redacted:  true,
	}
	if result.AlreadyImported {
		preview.Source.Imported = &ImportRef{
			SessionID:     result.SessionID,
			SourceChanged: result.SourceChanged,
		}
	}
	return ImportResult{
		SessionID:       result.SessionID,
		AlreadyImported: result.AlreadyImported,
		SourceChanged:   result.SourceChanged,
		Sessions:        result.Sessions,
		Preview:         preview,
	}, nil
}

// reconcileImportCommit resolves an ambiguous SessionImportCommit outcome via the durable receipt
// and an idempotent preview read. It NEVER resends SessionImportCommit.
func reconcileImportCommit(ctx context.Context, h *hostAdapter, meta hostapi.IPCCommandMeta, req hostapi.SessionImportCommitRequest, commitErr error) (ImportResult, error) {
	rec, recErr := h.client.CommandReceipt(ctx, hostapi.ReceiptRequest{
		Scope:            req.Scope,
		CommandNamespace: meta.CommandNamespace,
		CommandID:        meta.CommandID,
	})
	if recErr != nil {
		if view, pErr := h.client.SessionImportPreview(ctx, hostapi.SessionImportPreviewRequest{
			Scope:        req.Scope,
			AttachmentID: req.AttachmentID,
			Source:       req.Source,
			EntryID:      req.EntryID,
		}); pErr == nil && view.AlreadyImported && view.SessionID != "" {
			return ImportResult{
				SessionID:       view.SessionID,
				AlreadyImported: true,
				SourceChanged:   view.SourceChanged,
				Sessions:        1 + len(view.Children),
				Preview:         daemonPreviewFromView(req.Source, req.EntryID, view),
			}, nil
		}
		return ImportResult{}, &ImportOutcomeUnknown{Cause: recErr}
	}
	if rec.Phase == hostapi.PhaseRejected {
		if rec.Error == nil {
			return ImportResult{}, &ImportOutcomeUnknown{Cause: errors.New("a rejected receipt carries no error")}
		}
		return ImportResult{}, rejection(rec.Error, commitErr)
	}
	if rec.Phase != hostapi.PhaseAdmitted && rec.Phase != hostapi.PhaseSettled {
		return ImportResult{}, &ImportOutcomeUnknown{Cause: fmt.Errorf("receipt phase %q", rec.Phase)}
	}
	if rec.Outcome == hostapi.OutcomeUnknown {
		return ImportResult{}, &ImportOutcomeUnknown{Cause: hostapi.NewError(hostapi.CodeOutcomeUnknown, "")}
	}
	if rec.SessionID == "" {
		if view, pErr := h.client.SessionImportPreview(ctx, hostapi.SessionImportPreviewRequest{
			Scope:        req.Scope,
			AttachmentID: req.AttachmentID,
			Source:       req.Source,
			EntryID:      req.EntryID,
		}); pErr == nil && view.SessionID != "" {
			return ImportResult{
				SessionID:       view.SessionID,
				AlreadyImported: view.AlreadyImported,
				SourceChanged:   view.SourceChanged,
				Sessions:        1 + len(view.Children),
				Preview:         daemonPreviewFromView(req.Source, req.EntryID, view),
			}, nil
		}
		return ImportResult{}, &ImportOutcomeUnknown{Cause: errors.New("import receipt carries no sessionId")}
	}
	return ImportResult{
		SessionID: rec.SessionID,
		Sessions:  1,
		Preview: ImportPreview{
			Source: ImportSessionSummary{
				ImportSessionSummary: lcx.ImportSessionSummary{
					Source: req.Source,
					Path:   req.EntryID,
					ID:     req.EntryID,
				},
				Redacted: true,
			},
			SessionID: rec.SessionID,
			Redacted:  true,
		},
	}, nil
}

func (h *hostAdapter) sendImportCommit(ctx context.Context, meta hostapi.IPCCommandMeta, req hostapi.SessionImportCommitRequest) (hostapi.SessionImportCommitResult, *hostapi.CommandReceipt, error) {
	if daemonImportCommitHook != nil {
		return daemonImportCommitHook(ctx, h, meta, req)
	}
	return h.client.SessionImportCommit(ctx, meta, req)
}

var daemonImportSHAs = &daemonImportSHATable{entries: make(map[*hostAdapter]map[string]string)}

type daemonImportSHATable struct {
	mu      sync.Mutex
	entries map[*hostAdapter]map[string]string
}

func daemonImportSHAKey(source, entryID string) string {
	return source + "\x00" + entryID
}

func (t *daemonImportSHATable) record(h *hostAdapter, source, entryID, sha string) {
	if sha == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	m, ok := t.entries[h]
	if !ok {
		m = make(map[string]string)
		t.entries[h] = m
	}
	m[daemonImportSHAKey(source, entryID)] = sha
}

func (t *daemonImportSHATable) take(h *hostAdapter, source, entryID string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	m, ok := t.entries[h]
	if !ok {
		return ""
	}
	key := daemonImportSHAKey(source, entryID)
	sha := m[key]
	delete(m, key)
	if len(m) == 0 {
		delete(t.entries, h)
	}
	return sha
}

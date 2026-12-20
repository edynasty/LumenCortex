package backend

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// LSPDiagnosticsState classifies a workspace file's shared-disk LSP diagnostics answer.
// Status and diagnostics calls never start a language server:
//   - "not-running": the mapped language server has no live process.
//   - "not-published": the server is live, but has not published confirmed diagnostics for the current disk revision.
//   - "stale": a prior publication exists, but it no longer matches the current disk revision or document version.
//   - "clean": a confirmed publication matches the current disk revision and contains zero diagnostics.
//   - "published": a confirmed publication matches the current disk revision and contains one or more diagnostics.
type LSPDiagnosticsState string

const (
	LSPDiagNotRunning   LSPDiagnosticsState = "not-running"
	LSPDiagNotPublished LSPDiagnosticsState = "not-published"
	LSPDiagStale        LSPDiagnosticsState = "stale"
	LSPDiagClean        LSPDiagnosticsState = "clean"
	LSPDiagPublished    LSPDiagnosticsState = "published"
)

// LSPDiagnosticsResult is the rich daemon-backed answer for a file's shared-disk diagnostics.
// The Embedded session adapts Core's plain []LSPDiagnostic slice into it.
type LSPDiagnosticsResult struct {
	State             LSPDiagnosticsState `json:"state"`
	Language          string              `json:"language,omitempty"`
	Revision          string              `json:"revision,omitempty"`
	PublishedRevision string              `json:"publishedRevision,omitempty"`
	Stale             bool                `json:"stale,omitempty"`
	Omitted           bool                `json:"omitted,omitempty"`
	Complete          bool                `json:"complete"`
	NextCursor        string              `json:"nextCursor,omitempty"`
	Diagnostics       []LSPDiagnostic     `json:"diagnostics"`
}

// classifyLSPDiagnostics maps a Host 1.6 LSPDiagnosticsView into an explicit UI state so
// not-running, not-published, stale, clean, and published are never conflated.
func classifyLSPDiagnostics(view hostapi.LSPDiagnosticsView) LSPDiagnosticsState {
	if view.State == string(LSPDiagNotRunning) {
		return LSPDiagNotRunning
	}
	if view.Stale {
		return LSPDiagStale
	}
	if view.State != string(LSPDiagPublished) {
		return LSPDiagNotPublished
	}
	if len(view.Diagnostics) == 0 && !view.Omitted && view.Complete {
		return LSPDiagClean
	}
	return LSPDiagPublished
}

func daemonLSPServerStatuses(items []hostapi.LSPServerView) []LSPServerStatus {
	out := make([]LSPServerStatus, 0, len(items))
	for _, item := range items {
		state := item.State
		if state == "" {
			if item.Ready {
				state = "idle"
			} else {
				state = "stopped"
			}
		}
		out = append(out, LSPServerStatus{
			Language:   item.Language,
			Name:       item.Name,
			State:      state,
			StartedAt:  lspTime(item.StartedAt),
			LastUsedAt: lspTime(item.LastUsedAt),
			LastError:  item.Reason,
		})
	}
	return out
}

func daemonLSPDiagnosticsToRuntime(items []hostapi.LSPDiagnosticView) []LSPDiagnostic {
	out := make([]LSPDiagnostic, 0, len(items))
	for _, d := range items {
		var item LSPDiagnostic
		item.Range.Start.Line = d.StartLine
		item.Range.Start.Character = d.StartCharacter
		item.Range.End.Line = d.EndLine
		item.Range.End.Character = d.EndCharacter
		item.Severity = d.Severity
		item.Source = d.Source
		item.Message = d.Message
		if d.Code != "" {
			if raw, err := json.Marshal(d.Code); err == nil {
				item.Code = raw
			}
		}
		out = append(out, item)
	}
	return out
}

func daemonLSPScope(h *hostAdapter, sessionID string) hostapi.Scope {
	scope := h.client.Workspace()
	scope.SessionID = sessionID
	return scope
}

func (r *Runtime) daemonLSPStatus(ctx context.Context, sessionID string) ([]LSPServerStatus, error) {
	r.mu.RLock()
	h, a, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	view, err := h.client.LSPStatus(ctx, hostapi.LSPStatusRequest{
		Scope:        daemonLSPScope(h, sessionID),
		AttachmentID: a.AttachmentID,
	})
	if err != nil {
		return nil, err
	}
	return daemonLSPServerStatuses(view.Items), nil
}

func (r *Runtime) daemonLSPStart(ctx context.Context, sessionID string, cfg LSPConfig) (LSPStatus, error) {
	lang := strings.TrimSpace(cfg.LanguageID)
	if lang == "" {
		return LSPStatus{}, hostapi.NewError(hostapi.CodeInvalidArgument, "languageId is required in daemon session mode")
	}
	if !hostapi.ValidP4ID(lang) {
		return LSPStatus{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid languageId")
	}
	r.mu.RLock()
	h, a, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return LSPStatus{}, err
	}
	view, _, err := h.client.LSPStart(ctx, h.command("lsp-start"), hostapi.LSPStartRequest{
		Scope:        daemonLSPScope(h, sessionID),
		AttachmentID: a.AttachmentID,
		Language:     lang,
	})
	if err != nil {
		return LSPStatus{}, err
	}
	return LSPStatus{
		Running: view.State == "running" || view.State == "idle" || view.Ready,
		Name:    view.Name,
		Command: cfg.Command,
	}, nil
}

// daemonLSPStop stops every live language server for the session's workspace.
// Observer release never stops a server; this method is the only explicit stop path.
func (r *Runtime) daemonLSPStop(ctx context.Context, sessionID string) error {
	r.mu.RLock()
	h, a, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return err
	}
	status, err := h.client.LSPStatus(ctx, hostapi.LSPStatusRequest{
		Scope:        daemonLSPScope(h, sessionID),
		AttachmentID: a.AttachmentID,
	})
	if err != nil {
		return err
	}
	var firstErr error
	for _, item := range status.Items {
		if item.Target == nil {
			continue
		}
		if _, _, err := h.client.LSPStop(ctx, h.command("lsp-stop"), hostapi.LSPStopRequest{
			Scope:        daemonLSPScope(h, sessionID),
			AttachmentID: a.AttachmentID,
			Target:       *item.Target,
		}); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// daemonLSPLanguageForPath finds the language key to query for path. It never starts a server.
func daemonLSPLanguageForPath(root, rel string, items []hostapi.LSPServerView) (string, error) {
	if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(rel)), "."); ext != "" {
		mapped := map[string]string{
			"go":   "go",
			"ts":   "typescript",
			"tsx":  "typescript",
			"js":   "javascript",
			"jsx":  "javascript",
			"py":   "python",
			"rs":   "rust",
			"c":    "c",
			"h":    "c",
			"cc":   "cpp",
			"cpp":  "cpp",
			"cxx":  "cpp",
			"hpp":  "cpp",
			"hh":   "cpp",
			"java": "java",
			"rb":   "ruby",
			"sh":   "shell",
			"json": "json",
			"yaml": "yaml",
			"yml":  "yaml",
			"toml": "toml",
		}
		if want, ok := mapped[ext]; ok {
			for _, item := range items {
				if item.Language == want {
					return item.Language, nil
				}
			}
			// Prefer exact extension if the server catalogue uses a different key.
			for _, item := range items {
				if item.Language == ext {
					return item.Language, nil
				}
			}
		}
	}
	// If only one server is listed and no extension matched, try it.
	if len(items) == 1 && items[0].Language != "" {
		return items[0].Language, nil
	}
	// Fall back to the first live server, then first listed server.
	for _, item := range items {
		if item.Target != nil {
			return item.Language, nil
		}
	}
	if len(items) > 0 {
		return items[0].Language, nil
	}
	_ = root
	return "", hostapi.NewError(hostapi.CodeNotFound, "no language server is configured for this workspace")
}

// normalizeLSPPath converts path into a canonical forward-slash workspace-relative path.
func normalizeLSPPath(root, path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", hostapi.NewError(hostapi.CodeInvalidArgument, "path is required")
	}
	if filepath.IsAbs(p) {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return "", hostapi.NewError(hostapi.CodeInvalidArgument, "path must be inside workspace")
		}
		p = filepath.ToSlash(rel)
	} else {
		p = filepath.ToSlash(filepath.Clean(filepath.FromSlash(p)))
	}
	if !hostapi.ValidP4RelativePath(p) {
		return "", hostapi.NewError(hostapi.CodeInvalidArgument, "invalid relative path")
	}
	return p, nil
}

// daemonLSPSyncDisk syncs rel into target's live, ready server at revision, the digest Core itself
// computed of the file in the scope's checkout (the session's worktree for a worktree session). The
// file is never read here. It never starts a server.
func (r *Runtime) daemonLSPSyncDisk(ctx context.Context, h *hostAdapter, a daemonAttachment, sessionID string, target hostapi.LSPRef, rel, revision string) error {
	_, _, err := h.client.LSPSyncDisk(ctx, h.command("lsp-sync-disk"), hostapi.LSPSyncDiskRequest{
		Scope:            daemonLSPScope(h, sessionID),
		AttachmentID:     a.AttachmentID,
		Target:           target,
		Path:             rel,
		ExpectedRevision: revision,
	})
	return err
}

func (r *Runtime) daemonLSPDiagnostics(ctx context.Context, sessionID, path string) ([]LSPDiagnostic, error) {
	res, err := r.daemonLSPDiagnosticsRich(ctx, sessionID, path, "", false)
	if err != nil {
		return nil, err
	}
	return res.Diagnostics, nil
}

// daemonLSPDiagnosticsRich queries shared-disk LSP diagnostics in daemon session mode.
// It never starts a language server. When syncDisk is true and the mapped server is already live
// and ready, it explicitly calls lsp.syncDisk first so stale publications can refresh.
func (r *Runtime) daemonLSPDiagnosticsRich(ctx context.Context, sessionID, path, language string, syncDisk bool) (LSPDiagnosticsResult, error) {
	r.mu.RLock()
	h, a, err := r.daemonHostLocked()
	root := r.workspace
	r.mu.RUnlock()
	if err != nil {
		return LSPDiagnosticsResult{}, err
	}
	rel, err := normalizeLSPPath(root, path)
	if err != nil {
		return LSPDiagnosticsResult{}, err
	}
	status, err := h.client.LSPStatus(ctx, hostapi.LSPStatusRequest{
		Scope:        daemonLSPScope(h, sessionID),
		AttachmentID: a.AttachmentID,
	})
	if err != nil {
		return LSPDiagnosticsResult{}, err
	}
	lang := strings.TrimSpace(language)
	if lang == "" {
		lang, err = daemonLSPLanguageForPath(root, rel, status.Items)
		if err != nil {
			return LSPDiagnosticsResult{}, err
		}
	}
	if !hostapi.ValidP4ID(lang) {
		return LSPDiagnosticsResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid language")
	}
	var item hostapi.LSPServerView
	found := false
	for _, it := range status.Items {
		if it.Language == lang {
			item = it
			found = true
			break
		}
	}
	if !found {
		return LSPDiagnosticsResult{}, hostapi.NewError(hostapi.CodeNotFound, "language server is not configured for "+lang)
	}
	// Query diagnostics (never starts a server). Follow cursors up to a safe bound, pinned to the
	// revision of the first page.
	read := func(revision string) (hostapi.LSPDiagnosticsView, []hostapi.LSPDiagnosticView, bool, error) {
		var (
			all     []hostapi.LSPDiagnosticView
			cursor  string
			view    hostapi.LSPDiagnosticsView
			omitted bool
		)
		view.Revision = revision
		for range 20 {
			next, err := h.client.LSPDiagnostics(ctx, hostapi.LSPDiagnosticsRequest{
				Scope:            daemonLSPScope(h, sessionID),
				AttachmentID:     a.AttachmentID,
				Language:         lang,
				Path:             rel,
				ExpectedRevision: view.Revision,
				Cursor:           cursor,
			})
			if err != nil {
				return hostapi.LSPDiagnosticsView{}, nil, false, err
			}
			view = next
			all = append(all, view.Diagnostics...)
			omitted = omitted || view.Omitted
			if view.Complete || view.NextCursor == "" {
				break
			}
			cursor = view.NextCursor
		}
		return view, all, omitted, nil
	}
	view, all, omitted, err := read("")
	if err != nil {
		return LSPDiagnosticsResult{}, err
	}
	// Core's revision is the file as the scope's checkout holds it; a live, ready server that has not
	// published for it is synced to exactly that revision, then the diagnostics are read again.
	if syncDisk && item.Target != nil && item.Ready && view.Revision != "" && (view.Stale || view.State != "published") {
		if err := r.daemonLSPSyncDisk(ctx, h, a, sessionID, *item.Target, rel, view.Revision); err != nil {
			return LSPDiagnosticsResult{}, err
		}
		if view, all, omitted, err = read(view.Revision); err != nil {
			return LSPDiagnosticsResult{}, err
		}
	}
	view.Diagnostics = all
	view.Omitted = omitted
	return LSPDiagnosticsResult{
		State:             classifyLSPDiagnostics(view),
		Language:          lang,
		Revision:          view.Revision,
		PublishedRevision: view.PublishedRevision,
		Stale:             view.Stale,
		Omitted:           view.Omitted,
		Complete:          view.Complete,
		NextCursor:        view.NextCursor,
		Diagnostics:       daemonLSPDiagnosticsToRuntime(all),
	}, nil
}

// LSPDiagnosticsStatus returns the classified shared-disk diagnostics view for a workspace file.
// In Embedded mode it adapts the plain []LSPDiagnostic answer; in daemon mode it preserves the
// explicit not-running, not-published, stale, clean, and published states without starting a server.
func (r *Runtime) LSPDiagnosticsStatus(ctx context.Context, sessionID, path, language string, syncDisk bool) (LSPDiagnosticsResult, error) {
	if r.daemonRequested {
		return r.daemonLSPDiagnosticsRich(ctx, sessionID, path, language, syncDisk)
	}
	items, err := r.LSPDiagnostics(ctx, sessionID, path)
	if err != nil {
		return LSPDiagnosticsResult{}, err
	}
	state := LSPDiagClean
	if len(items) > 0 {
		state = LSPDiagPublished
	}
	if items == nil {
		items = []LSPDiagnostic{}
	}
	return LSPDiagnosticsResult{
		State:       state,
		Language:    language,
		Complete:    true,
		Diagnostics: items,
	}, nil
}

// errLSPWatchUnavailable reports that no live target exists to watch.
var errLSPWatchUnavailable = errors.New("language server is not running")

// LSPWatch opens a typed Host 1.6 LSPWatchStream for a live language server target.
// It never starts a server; closing the stream only releases the observer.
func (r *Runtime) LSPWatch(ctx context.Context, sessionID, language string) (*hostclient.LSPWatchStream, error) {
	r.mu.RLock()
	h, a, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	lang := strings.TrimSpace(language)
	if !hostapi.ValidP4ID(lang) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid language")
	}
	status, err := h.client.LSPStatus(ctx, hostapi.LSPStatusRequest{
		Scope:        daemonLSPScope(h, sessionID),
		AttachmentID: a.AttachmentID,
	})
	if err != nil {
		return nil, err
	}
	for _, item := range status.Items {
		if item.Language == lang && item.Target != nil {
			return h.client.LSPWatch(ctx, hostapi.LSPWatchRequest{
				Scope:        daemonLSPScope(h, sessionID),
				AttachmentID: a.AttachmentID,
				Target:       *item.Target,
			})
		}
	}
	return nil, errLSPWatchUnavailable
}

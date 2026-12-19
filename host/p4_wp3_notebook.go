package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Static errors never reach these handlers. Keep store details, private paths,
// kernel errors and the actual conflicting version off the wire.
func notebookError(h *callEnv, err error) error {
	var busy *runtime.ExecutionNotebookBusyError
	var apiErr *hostapi.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &apiErr):
		return hostapi.NewError(apiErr.Code, "")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return h.p3Error(err)
	case errors.Is(err, session.ErrFenced), errors.Is(err, session.ErrNotFound), errors.Is(err, runtime.ErrNotebookWithdrawn), errors.Is(err, runtime.ErrNotebookNotFound), errors.Is(err, runtime.ErrExecutionNotebookNotFound), errors.Is(err, evalapi.ErrNotFound), errors.Is(err, evalapi.ErrDenied):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, runtime.ErrNotebookConflict):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.As(err, &busy):
		return hostapi.NewError(hostapi.CodeRunHeld, "")
	case errors.Is(err, runtime.ErrEvalDisabled):
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	case errors.Is(err, runtime.ErrExecutionArtifactTooLarge):
		return hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	default:
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
}

func notebookTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func notebookGeneration(n uint64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatUint(n, 10)
}

func notebookInput(c hostapi.NotebookCellInput) runtime.ExecutionCell {
	cell := runtime.ExecutionCell{ID: c.CellID, CellType: c.CellType, Source: ipynb.Source(c.Source)}
	ipynb.SetCellLanguage(&cell, c.Language)
	return cell
}

func notebookView(n runtime.ExecutionNotebook) hostapi.NotebookView {
	view := hostapi.NotebookView{
		NotebookID: n.ID, SessionID: n.SessionID, Title: n.Title, Version: n.Version, UpdatedBy: n.UpdatedBy, UpdatedAt: notebookTime(n.UpdatedAt), DefaultLanguage: n.Document.DefaultLanguage(), Cells: make([]hostapi.NotebookCellView, len(n.Document.Cells)),
	}
	for i, c := range n.Document.Cells {
		v := hostapi.NotebookCellView{CellID: c.ID, CellType: c.CellType, Source: string(c.Source), Language: n.Document.CellLanguage(c), ExecutionCount: c.ExecutionCount, Outputs: []hostapi.NotebookOutputRef{}}
		if lc := c.Metadata.LC; lc != nil {
			v.Status, v.KernelID, v.Generation, v.RequestID = lc.Status, lc.Kernel, notebookGeneration(lc.Generation), lc.RequestID
			v.StateStatus, v.PartialEffects, v.Truncated = lc.StateStatus, lc.PartialEffects, lc.Truncated
		}
		for _, o := range c.Outputs {
			ref := o.LC
			if ref == nil {
				continue
			}
			v.Truncated = v.Truncated || ref.Truncated
			if ref.ArtifactID == "" {
				continue
			}
			out := hostapi.NotebookOutputRef{ArtifactID: ref.ArtifactID, MIME: ref.MIME, Size: ref.Size, SHA256: ref.SHA256, NotDurable: ref.NotDurable}
			// A durable reference carries the LC owner, not an Eval kernel ID.
			if ref.NotDurable {
				out.EvalSessionID = ref.SessionID
			}
			v.Outputs = append(v.Outputs, out)
		}
		view.Cells[i] = v
	}
	return view
}

func notebookReply(h *callEnv, n runtime.ExecutionNotebook, err error) (any, error) {
	if err != nil {
		return nil, notebookError(h, err)
	}
	return notebookView(n), nil
}

func handleP4NotebooksRuntimes(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	config := P4EvalConfig(h.engine.EvalConfiguration())
	if !config.Enabled {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	return hostapi.NotebookRuntimesView{Runtimes: config.Runtimes}, nil
}

func handleP4NotebooksList(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	items, err := h.engine.ExecutionNotebooks(ctx, h.p4.sessionID)
	if err != nil {
		return nil, notebookError(h, err)
	}
	out := hostapi.NotebooksListView{Notebooks: make([]hostapi.NotebookInfo, len(items))}
	for i, n := range items {
		if n.Withdrawn {
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		out.Notebooks[i] = hostapi.NotebookInfo{NotebookID: n.ID, SessionID: n.SessionID, Title: n.Title, Version: n.Version, Bytes: n.Bytes, UpdatedBy: n.UpdatedBy, UpdatedAt: notebookTime(n.UpdatedAt)}
	}
	return out, nil
}

func handleP4NotebooksGet(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksGetRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	n, err := h.engine.ExecutionNotebook(ctx, h.p4.sessionID, req.NotebookID)
	if err != nil {
		return nil, notebookError(h, err)
	}
	// A blank title is the legacy withdrawn-session projection, never a Host reply.
	if n.Title == "" {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	view := notebookView(n)
	view.Document, err = ipynb.Marshal(n.Document)
	if err != nil {
		return nil, notebookError(h, err)
	}
	// Document duplicates the structured cells and needs another layer of
	// JSON escaping. Drop only this optional copy, never cells or references.
	if full, err := p4Bounded(hostapi.MethodNotebooksGet, view); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		return full, err
	}
	view.Document = ""
	return p4Bounded(hostapi.MethodNotebooksGet, view)
}

func handleP4NotebooksCreate(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksCreateRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	n, err := h.engine.HostCreateExecutionNotebook(ctx, h.p4.sessionID, req.Title, req.Language)
	return notebookReply(h, n, err)
}

func handleP4NotebooksDelete(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksDeleteRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.engine.DeleteExecutionNotebook(ctx, h.p4.sessionID, req.NotebookID); err != nil {
		return nil, notebookError(h, err)
	}
	return hostapi.NotebookDeleteResult{NotebookID: req.NotebookID, Deleted: true}, nil
}

func handleP4NotebooksImport(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksImportRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	n, err := h.engine.ImportExecutionNotebook(ctx, h.p4.sessionID, req.Title, req.Data)
	return notebookReply(h, n, err)
}

func handleP4NotebooksExport(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksExportRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	data, name, err := h.engine.ExportExecutionNotebook(ctx, h.p4.sessionID, req.NotebookID)
	if err != nil {
		return nil, notebookError(h, err)
	}
	view := hostapi.NotebookExportView{Filename: name, Data: data}
	if full, err := p4Bounded(hostapi.MethodNotebooksExport, view); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		return full, err
	}
	// Preserve inline artifacts and metadata. Remove indentation only when
	// the pretty-printed export would not fit the encoded response.
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(data)); err != nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	view.Data = compact.String()
	return p4Bounded(hostapi.MethodNotebooksExport, view)
}

func handleP4NotebooksCellAdd(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksCellAddRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	n, err := h.engine.AddExecutionCell(ctx, h.p4.sessionID, req.NotebookID, notebookInput(req.Cell), req.Index, req.ExpectedVersion)
	return notebookReply(h, n, err)
}

func handleP4NotebooksCellUpdate(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksCellUpdateRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	n, err := h.engine.UpdateExecutionCell(ctx, h.p4.sessionID, req.NotebookID, notebookInput(req.Cell), req.ExpectedVersion)
	return notebookReply(h, n, err)
}

func handleP4NotebooksCellDelete(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksCellDeleteRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	n, err := h.engine.DeleteExecutionCell(ctx, h.p4.sessionID, req.NotebookID, req.CellID, req.ExpectedVersion)
	return notebookReply(h, n, err)
}

func handleP4NotebooksCellMove(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.NotebooksCellMoveRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	n, err := h.engine.MoveExecutionCell(ctx, h.p4.sessionID, req.NotebookID, req.CellID, req.Index, req.ExpectedVersion)
	return notebookReply(h, n, err)
}

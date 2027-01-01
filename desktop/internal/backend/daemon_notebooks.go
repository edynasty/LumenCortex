package backend

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Execution notebooks in the daemon session (Host API 1.6 notebooks.*). Every call is scoped to the
// authorized session of the open attachment; the daemon decides visibility (a fenced or withdrawn
// session answers NOT_FOUND), and nothing here reads the local Engine, SQLite or environment.
// Notebook edits carry the caller's expectedVersion as a single compare-and-set step: a conflict is
// Core's refusal, returned as is, and the Desktop never saves a whole document over a concurrent edit.
// Each command carries a fresh durable identity; a reconnect never re-sends one, so a lost answer is
// reconciled by reading the notebook again, never by repeating the effect.

// parseGeneration reads a Host decimal generation; "" is no generation.
func parseGeneration(s string) (uint64, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("daemon answered generation %q: %w", s, err)
	}
	return n, nil
}

// hostTime reads a Host RFC 3339 timestamp; "" is the zero time.
func hostTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("daemon answered time %q: %w", s, err)
	}
	return t, nil
}

func notebookCellInput(cell ExecutionCell) hostapi.NotebookCellInput {
	in := hostapi.NotebookCellInput{CellID: cell.ID, CellType: cell.CellType, Source: string(cell.Source)}
	if cell.Metadata.LC != nil {
		in.Language = cell.Metadata.LC.Language
	}
	return in
}

func (r *Runtime) daemonExecutionNotebooks(ctx context.Context, sessionID string) ([]ExecutionNotebookInfo, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.NotebooksList(ctx, hostapi.NotebooksListRequest{Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID})
	if err != nil {
		return nil, err
	}
	out := make([]ExecutionNotebookInfo, 0, len(view.Notebooks))
	for _, n := range view.Notebooks {
		at, err := hostTime(n.UpdatedAt)
		if err != nil {
			return nil, err
		}
		out = append(out, ExecutionNotebookInfo{ID: n.NotebookID, SessionID: n.SessionID, Title: n.Title, Version: n.Version, Bytes: n.Bytes, UpdatedAt: at, UpdatedBy: n.UpdatedBy})
	}
	return out, nil
}

// daemonExecutionNotebook reads one notebook with its document. notebooks.get drops its optional
// document copy when the reply would exceed the response bound; the full document is then read
// through notebooks.export, which carries the same canonical ipynb.
func (r *Runtime) daemonExecutionNotebook(ctx context.Context, sessionID, ref string) (ExecutionNotebook, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	scope := h.client.Session(sessionID)
	view, err := h.client.NotebooksGet(ctx, hostapi.NotebooksGetRequest{Scope: scope, AttachmentID: att.AttachmentID, NotebookID: ref})
	if err != nil {
		return ExecutionNotebook{}, err
	}
	document := view.Document
	if document == "" {
		exported, err := h.client.NotebooksExport(ctx, hostapi.NotebooksExportRequest{Scope: scope, AttachmentID: att.AttachmentID, NotebookID: view.NotebookID})
		if err != nil {
			return ExecutionNotebook{}, err
		}
		document = exported.Data
	}
	return notebookFromView(view, document)
}

func notebookFromView(view hostapi.NotebookView, document string) (ExecutionNotebook, error) {
	at, err := hostTime(view.UpdatedAt)
	if err != nil {
		return ExecutionNotebook{}, err
	}
	out := ExecutionNotebook{ID: view.NotebookID, SessionID: view.SessionID, Title: view.Title, Version: view.Version, UpdatedAt: at, UpdatedBy: view.UpdatedBy}
	if err := json.Unmarshal([]byte(document), &out.Document); err != nil {
		return ExecutionNotebook{}, fmt.Errorf("daemon answered a notebook document that does not parse: %w", err)
	}
	return out, nil
}

// afterNotebookCommand turns an accepted command's notebook view into the document the page shows.
// The command reply never carries the document, so it is read again; the read must not be older than
// the version the command produced.
func (r *Runtime) afterNotebookCommand(ctx context.Context, sessionID string, view hostapi.NotebookView) (ExecutionNotebook, error) {
	n, err := r.daemonExecutionNotebook(ctx, sessionID, view.NotebookID)
	if err != nil {
		return ExecutionNotebook{}, err
	}
	if n.Version < view.Version {
		return ExecutionNotebook{}, fmt.Errorf("daemon read notebook %s at version %d after the command produced version %d", view.NotebookID, n.Version, view.Version)
	}
	return n, nil
}

func (r *Runtime) daemonCreateExecutionNotebook(ctx context.Context, sessionID, title, language string) (ExecutionNotebook, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	view, _, err := h.client.NotebooksCreate(ctx, h.command("notebook-create"), hostapi.NotebooksCreateRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, Title: title, Language: language,
	})
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return r.afterNotebookCommand(ctx, sessionID, view)
}

func (r *Runtime) daemonDeleteExecutionNotebook(ctx context.Context, sessionID, ref string) error {
	h, att, err := r.daemonHost()
	if err != nil {
		return err
	}
	_, _, err = h.client.NotebooksDelete(ctx, h.command("notebook-delete"), hostapi.NotebooksDeleteRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref,
	})
	return err
}

// daemonNotebookEdit sends one notebook command with a fresh durable identity and reads the notebook
// the accepted command produced.
func (r *Runtime) daemonNotebookEdit(ctx context.Context, sessionID, op string, send func(*hostAdapter, daemonAttachment, hostapi.IPCCommandMeta) (hostapi.NotebookView, error)) (ExecutionNotebook, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	view, err := send(h, att, h.command(op))
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return r.afterNotebookCommand(ctx, sessionID, view)
}

// daemonAddExecutionCell inserts at index; a negative index appends, as in the Embedded session. The
// Host takes only an explicit index, so an append names the end of the notebook read now: when that
// read is of another version, the command's expectedVersion is refused exactly as it would be anyway.
func (r *Runtime) daemonAddExecutionCell(ctx context.Context, sessionID, ref string, cell ExecutionCell, index int, expectedVersion int64) (ExecutionNotebook, error) {
	if index < 0 {
		current, err := r.daemonExecutionNotebook(ctx, sessionID, ref)
		if err != nil {
			return ExecutionNotebook{}, err
		}
		index = len(current.Document.Cells)
	}
	return r.daemonNotebookEdit(ctx, sessionID, "notebook-cell-add", func(h *hostAdapter, att daemonAttachment, meta hostapi.IPCCommandMeta) (hostapi.NotebookView, error) {
		view, _, err := h.client.NotebooksCellAdd(ctx, meta, hostapi.NotebooksCellAddRequest{
			Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref,
			ExpectedVersion: expectedVersion, Cell: notebookCellInput(cell), Index: index,
		})
		return view, err
	})
}

func (r *Runtime) daemonUpdateExecutionCell(ctx context.Context, sessionID, ref string, cell ExecutionCell, expectedVersion int64) (ExecutionNotebook, error) {
	return r.daemonNotebookEdit(ctx, sessionID, "notebook-cell-update", func(h *hostAdapter, att daemonAttachment, meta hostapi.IPCCommandMeta) (hostapi.NotebookView, error) {
		view, _, err := h.client.NotebooksCellUpdate(ctx, meta, hostapi.NotebooksCellUpdateRequest{
			Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref,
			ExpectedVersion: expectedVersion, Cell: notebookCellInput(cell),
		})
		return view, err
	})
}

func (r *Runtime) daemonDeleteExecutionCell(ctx context.Context, sessionID, ref, cellID string, expectedVersion int64) (ExecutionNotebook, error) {
	return r.daemonNotebookEdit(ctx, sessionID, "notebook-cell-delete", func(h *hostAdapter, att daemonAttachment, meta hostapi.IPCCommandMeta) (hostapi.NotebookView, error) {
		view, _, err := h.client.NotebooksCellDelete(ctx, meta, hostapi.NotebooksCellDeleteRequest{
			Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref,
			ExpectedVersion: expectedVersion, CellID: cellID,
		})
		return view, err
	})
}

func (r *Runtime) daemonMoveExecutionCell(ctx context.Context, sessionID, ref, cellID string, index int, expectedVersion int64) (ExecutionNotebook, error) {
	return r.daemonNotebookEdit(ctx, sessionID, "notebook-cell-move", func(h *hostAdapter, att daemonAttachment, meta hostapi.IPCCommandMeta) (hostapi.NotebookView, error) {
		view, _, err := h.client.NotebooksCellMove(ctx, meta, hostapi.NotebooksCellMoveRequest{
			Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref,
			ExpectedVersion: expectedVersion, CellID: cellID, Index: index,
		})
		return view, err
	})
}

// daemonRunExecutionCell runs exactly the named cell (notebooks.cell.run); nothing runs on a read.
func (r *Runtime) daemonRunExecutionCell(ctx context.Context, sessionID, ref, cellID string) (ExecutionNotebook, error) {
	return r.daemonNotebookEdit(ctx, sessionID, "notebook-cell-run", func(h *hostAdapter, att daemonAttachment, meta hostapi.IPCCommandMeta) (hostapi.NotebookView, error) {
		res, _, err := h.client.NotebooksCellRun(ctx, meta, hostapi.NotebooksCellRunRequest{
			Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref, CellID: cellID,
		})
		return res.Notebook, err
	})
}

// daemonRunExecutionNotebook is a normal run, or an explicit replay only when replay is set; the
// per-cell disposition stays in the notebook's recorded cell status.
func (r *Runtime) daemonRunExecutionNotebook(ctx context.Context, sessionID, ref string, replay bool) (ExecutionNotebook, error) {
	op := "notebook-run"
	if replay {
		op = "notebook-replay"
	}
	return r.daemonNotebookEdit(ctx, sessionID, op, func(h *hostAdapter, att daemonAttachment, meta hostapi.IPCCommandMeta) (hostapi.NotebookView, error) {
		res, _, err := h.client.NotebooksRun(ctx, meta, hostapi.NotebooksRunRequest{
			Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref, Replay: replay,
		})
		return res.Notebook, err
	})
}

func (r *Runtime) daemonInterruptExecutionNotebook(ctx context.Context, sessionID, ref string) error {
	h, att, err := r.daemonHost()
	if err != nil {
		return err
	}
	_, _, err = h.client.NotebooksInterrupt(ctx, h.command("notebook-interrupt"), hostapi.NotebooksInterruptRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref,
	})
	return err
}

func (r *Runtime) daemonExecutionRuntimes(ctx context.Context) ([]ExecutionRuntime, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.NotebooksRuntimes(ctx, hostapi.NotebooksRuntimesRequest{Scope: h.client.Workspace(), AttachmentID: att.AttachmentID})
	if err != nil {
		return nil, err
	}
	return executionRuntimes(view.Runtimes), nil
}

func executionRuntimes(in []hostapi.ExecutionRuntimeView) []ExecutionRuntime {
	out := make([]ExecutionRuntime, 0, len(in))
	for _, rt := range in {
		out = append(out, ExecutionRuntime{ID: rt.RuntimeID, Language: rt.Language, Version: rt.Version, RuntimeVersion: rt.RuntimeVersion})
	}
	return out
}

func (r *Runtime) daemonExecutionKernels(ctx context.Context, sessionID string) ([]ExecutionKernel, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.NotebooksKernels(ctx, hostapi.NotebooksKernelsRequest{Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID})
	if err != nil {
		return nil, err
	}
	out := make([]ExecutionKernel, 0, len(view.Kernels))
	for _, k := range view.Kernels {
		gen, err := parseGeneration(k.Generation)
		if err != nil {
			return nil, err
		}
		at, err := hostTime(k.CreatedAt)
		if err != nil {
			return nil, err
		}
		out = append(out, ExecutionKernel{Language: k.Language, RuntimeID: k.RuntimeID, SessionID: k.KernelID, State: k.State, Generation: gen, Alive: k.Alive, CreatedAt: at})
	}
	return out, nil
}

func (r *Runtime) daemonExecutionNotebookRuns(ctx context.Context, sessionID string) ([]ExecutionNotebookRun, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.NotebooksRuns(ctx, hostapi.NotebooksRunsRequest{Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID})
	if err != nil {
		return nil, err
	}
	out := make([]ExecutionNotebookRun, 0, len(view.Runs))
	for _, run := range view.Runs {
		at, err := hostTime(run.StartedAt)
		if err != nil {
			return nil, err
		}
		out = append(out, ExecutionNotebookRun{NotebookID: run.NotebookID, CellID: run.CellID, Replay: run.Replay, StartedAt: at})
	}
	return out, nil
}

// daemonExecutionKernelControl resets or closes one language's kernel. It is never called for closing a
// view: only the explicit kernel action reaches it.
func (r *Runtime) daemonExecutionKernelControl(ctx context.Context, sessionID, language string, action hostapi.KernelAction) error {
	h, att, err := r.daemonHost()
	if err != nil {
		return err
	}
	_, _, err = h.client.NotebooksKernelControl(ctx, h.command("notebook-kernel-"+string(action)), hostapi.NotebooksKernelControlRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, Language: language, Action: action,
	})
	return err
}

// daemonExecutionResources is the session's kernel resource view (notebooks.resources). The daemon
// reports no configured budget, so Limits stays absent rather than zero (the kernel panel shows the
// enforcement the daemon reports); CheckedAt is when the daemon answered.
func (r *Runtime) daemonExecutionResources(ctx context.Context, sessionID string) ([]ExecutionResource, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, err
	}
	view, err := h.client.NotebooksResources(ctx, hostapi.NotebooksResourcesRequest{Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID})
	if err != nil {
		return nil, err
	}
	checked := time.Now().UTC()
	out := make([]ExecutionResource, 0, len(view.Kernels))
	for _, k := range view.Kernels {
		gen, err := parseGeneration(k.Generation)
		if err != nil {
			return nil, err
		}
		resource := ExecutionResource{
			Kernel: ExecutionKernel{Language: k.Language, RuntimeID: k.RuntimeID, SessionID: k.KernelID, State: k.State, Generation: gen, Alive: k.Alive},
			Health: KernelHealth{SessionID: k.KernelID, RuntimeID: k.RuntimeID, State: k.State, Generation: gen, WorkerAlive: k.Alive, CheckedAt: checked},
		}
		// The last result of the current generation is the usage shown, as in the Embedded view.
		if n := len(k.Results); n > 0 && k.Results[n-1].Generation == k.Generation {
			usage := evalUsage(k.Results[n-1].Usage)
			resource.LastUsage = &usage
		}
		out = append(out, resource)
	}
	return out, nil
}

func evalUsage(u hostapi.EvalUsage) evalapi.Usage {
	return evalapi.Usage{
		WallMS: u.WallMS, CPUMs: u.CPUMS, MemoryPeakBytes: u.MemoryPeakBytes, OutputBytes: u.OutputBytes,
		OutputTruncated: u.OutputTruncated, ArtifactBytes: u.ArtifactBytes, Callbacks: u.Callbacks, ToolCalls: u.ToolCalls, Depth: u.Depth,
	}
}

// daemonArtifact decodes one artifact view and checks its bytes against the digest and size Core
// recorded: an artifact that does not match is refused, never shown.
func daemonArtifact(v hostapi.NotebookArtifactView) (ExecutionArtifact, error) {
	data, err := base64.StdEncoding.DecodeString(v.DataBase64)
	if err != nil {
		return ExecutionArtifact{}, fmt.Errorf("daemon artifact %s is not base64: %w", v.ArtifactID, err)
	}
	sum := sha256.Sum256(data)
	if int64(len(data)) != v.Size || !strings.EqualFold(hex.EncodeToString(sum[:]), v.SHA256) {
		return ExecutionArtifact{}, fmt.Errorf("daemon artifact %s does not match its recorded size and digest", v.ArtifactID)
	}
	return ExecutionArtifact{ArtifactID: v.ArtifactID, SessionID: v.SessionID, CellID: v.CellID, MIME: v.MIME, Size: v.Size, SHA256: v.SHA256, CreatedAt: v.CreatedAt, Data: data}, nil
}

// daemonExecutionArtifact reads a live kernel's artifact (notebooks.artifact.live).
func (r *Runtime) daemonExecutionArtifact(ctx context.Context, sessionID, evalSessionID, artifactID string) (ExecutionArtifact, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return ExecutionArtifact{}, err
	}
	view, err := h.client.NotebooksArtifactLive(ctx, hostapi.NotebooksArtifactLiveRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, EvalSessionID: evalSessionID, ArtifactID: artifactID,
	})
	if err != nil {
		return ExecutionArtifact{}, err
	}
	return daemonArtifact(view)
}

// daemonStoredExecutionArtifact reads a durably stored artifact (notebooks.artifact.stored); it needs
// no live kernel.
func (r *Runtime) daemonStoredExecutionArtifact(ctx context.Context, sessionID, artifactID string) (ExecutionArtifact, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return ExecutionArtifact{}, err
	}
	view, err := h.client.NotebooksArtifactStored(ctx, hostapi.NotebooksArtifactStoredRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, ArtifactID: artifactID,
	})
	if err != nil {
		return ExecutionArtifact{}, err
	}
	return daemonArtifact(view)
}

// daemonImportExecutionNotebook stores already-read .ipynb text as a new notebook; the import never
// runs a cell.
func (r *Runtime) daemonImportExecutionNotebook(ctx context.Context, sessionID, title, data string) (ExecutionNotebook, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return ExecutionNotebook{}, err
	}
	view, _, err := h.client.NotebooksImport(ctx, h.command("notebook-import"), hostapi.NotebooksImportRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, Title: title, Data: data,
	})
	if err != nil {
		return ExecutionNotebook{}, err
	}
	return r.afterNotebookCommand(ctx, sessionID, view)
}

func (r *Runtime) daemonExportExecutionNotebook(ctx context.Context, sessionID, ref string) (string, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return "", err
	}
	view, err := h.client.NotebooksExport(ctx, hostapi.NotebooksExportRequest{Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, NotebookID: ref})
	if err != nil {
		return "", err
	}
	return view.Data, nil
}

// Check the opened object, not a path that can change between Stat and Open.
func readNotebookFile(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|notebookOpenFlags, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", os.ErrInvalid
	}
	if info.Size() > lcx.ExecutionNotebookMaxImportBytes {
		return "", fmt.Errorf("%s is %d bytes, more than the %d byte notebook limit", path, info.Size(), lcx.ExecutionNotebookMaxImportBytes)
	}
	return readNotebookData(f, path)
}

func readNotebookData(r io.Reader, path string) (string, error) {
	// Even a regular file can grow after f.Stat. One extra byte distinguishes
	// a complete document at the limit from a truncated, oversized import.
	const limit = lcx.ExecutionNotebookMaxImportBytes
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", fmt.Errorf("%s exceeds the %d byte notebook limit", path, limit)
	}
	return string(data), nil
}

// writeNotebookFile writes an exported document, adding the .ipynb suffix when the chosen name has none.
func writeNotebookFile(path, document string) (string, error) {
	if !strings.HasSuffix(strings.ToLower(path), ".ipynb") {
		path += ".ipynb"
	}
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

package runtime

import (
	"bytes"
	"context"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

// ErrFileTooLarge is returned by ReadWorkspaceFile for a file over the 4 MiB limit the file tools and
// the editing engine share.
var ErrFileTooLarge = toolset.ErrFileTooLarge

// ErrNotRegularFile is returned by ReadWorkspaceFile for a directory, FIFO, socket or device.
var ErrNotRegularFile = toolset.ErrNotRegularFile

// ErrProtectedPath is returned when a path leads to LumenCortex's own state, which no file tool and no
// host read reaches (ADR-0016).
var ErrProtectedPath = toolset.ErrProtectedPath

// WorkspaceFile is one whole file of a checkout as the host reads it to show it (CORE-REQ-02).
type WorkspaceFile struct {
	// Path is checkout-relative with forward slashes.
	Path string `json:"path"`
	// Revision names the exact bytes on disk: the rev read_file reports and the oldRev / newRev of an
	// edit.committed event, so a host can tell whether a commit replaced what it shows.
	Revision string `json:"revision"`
	// Size is the file's length in bytes, BOM included.
	Size int64 `json:"size"`
	// Binary reports bytes that are not UTF-8 text (a NUL byte or an invalid sequence). Content, BOM
	// and EOL are then empty.
	Binary bool `json:"binary"`
	// Content is the text without a leading UTF-8 byte order mark; line endings are as on disk.
	Content string `json:"content"`
	// BOM reports a leading UTF-8 byte order mark.
	BOM bool `json:"bom"`
	// EOL is the dominant terminator the edit engine uses: "crlf" when any line ends with CRLF, else "lf".
	EOL string `json:"eol"`
}

// ReadWorkspaceFile reads one file of the workspace for the host, under the file tools' guard: the
// path stays inside the workspace, symlinks included, and LumenCortex state is refused. A missing file
// is fs.ErrNotExist. It is read-only and is not an agent read: no snapshot, event or lease.
func (e *Engine) ReadWorkspaceFile(ctx context.Context, path string) (WorkspaceFile, error) {
	return e.readWorkspaceFile(ctx, e.workspace, path)
}

// SessionReadWorkspaceFile is ReadWorkspaceFile on the session's checkout: the workspace for a local
// session, the session's worktree for an isolated one.
func (e *Engine) SessionReadWorkspaceFile(ctx context.Context, sessionID, path string) (WorkspaceFile, error) {
	workspace, err := e.agentWorkspace(ctx, sessionID)
	if err != nil {
		return WorkspaceFile{}, err
	}
	return e.readWorkspaceFile(ctx, workspace, path)
}

func (e *Engine) readWorkspaceFile(ctx context.Context, workspace, path string) (WorkspaceFile, error) {
	raw, rel, err := toolset.ReadHostFile(ctx, workspace, e.protected, path)
	if err != nil {
		return WorkspaceFile{}, err
	}
	file := WorkspaceFile{Path: rel, Revision: editing.RevOf(raw), Size: int64(len(raw))}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		file.Binary = true
		return file, nil
	}
	file.BOM, file.EOL = editing.Shape(raw)
	text := raw
	if file.BOM {
		text = raw[len("\uFEFF"):]
	}
	file.Content = string(text)
	return file, nil
}

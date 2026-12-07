package toolset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/edynasty/LumenCortex/internal/editing"
)

// ErrFileTooLarge reports a file over the 4 MiB limit the file tools and the editing engine share.
var ErrFileTooLarge = errors.New("file is over the 4 MiB file limit")

// ErrNotRegularFile reports a directory, FIFO, socket or device where a file was expected.
var ErrNotRegularFile = errors.New("not a regular file")

// ReadHostFile reads one whole file of workspace for the host, the user's own editor (CORE-REQ-02).
// It is guarded exactly as read_file is: the path stays inside the workspace, lexically and through
// symlinks; protected state is refused by name, by directory identity and on the open descriptor;
// and the descriptor must still be the file the path resolves to. A non-regular file is refused before
// it is opened, so a FIFO cannot block the read, and a file over editing.MaxFileBytes is refused
// rather than cut. rel is the workspace-relative path with forward slashes.
//
// It is not an agent read: it records no read snapshot, publishes no event and does not depend on the
// tool policy.
func ReadHostFile(ctx context.Context, workspace string, protected Protected, path string) (raw []byte, rel string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	root, err := filepath.Abs(workspace)
	if err != nil {
		return nil, "", err
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", err
	}
	// Only the guard's fields: resolve, openRead and verifyOpenedDescriptor read nothing else.
	guard := &Set{workspace: root, realWorkspace: real, protected: protected}
	file, rel, err := guard.resolve(path, false)
	if err != nil {
		return nil, "", err
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil, rel, err
	}
	if !info.Mode().IsRegular() {
		return nil, rel, fmt.Errorf("%w: %s", ErrNotRegularFile, rel)
	}
	if info.Size() > editing.MaxFileBytes {
		return nil, rel, fmt.Errorf("%w: %s is %d bytes", ErrFileTooLarge, rel, info.Size())
	}
	f, opened, err := guard.openRead(file)
	if err != nil {
		return nil, rel, err
	}
	defer f.Close()
	if !opened.Mode().IsRegular() {
		return nil, rel, fmt.Errorf("%w: %s", ErrNotRegularFile, rel)
	}
	if err := guard.verifyOpenedDescriptor(file, opened); err != nil {
		return nil, rel, err
	}
	raw, err = io.ReadAll(io.LimitReader(f, editing.MaxFileBytes+1))
	if err != nil {
		return nil, rel, err
	}
	if len(raw) > editing.MaxFileBytes {
		return nil, rel, fmt.Errorf("%w: %s grew past the limit while it was read", ErrFileTooLarge, rel)
	}
	return raw, rel, nil
}

// NewHostWriteGuard constructs an editing.Host (and editing.AtomicFileStager) backed by the exact
// workspace confinement, symlink-escape, and descriptor-level protected-state guards used by the
// file tools (CORE-REQ-02).
func NewHostWriteGuard(workspace string, protected Protected, events func(kind, sessionID string, payload map[string]any)) (editing.Host, error) {
	root, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	return &Set{workspace: root, realWorkspace: real, protected: protected, events: events}, nil
}

// ResolveHostPath resolves path under the exact same workspace confinement, symlink-escape, and
// protected-state guard used by ReadHostFile and NewHostWriteGuard.
func ResolveHostPath(workspace string, protected Protected, path string, allowMissing bool) (abs, rel string, err error) {
	root, err := filepath.Abs(workspace)
	if err != nil {
		return "", "", err
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	guard := &Set{workspace: root, realWorkspace: real, protected: protected}
	return guard.resolve(path, allowMissing)
}

// ReadHostFileBounded reads one regular file of workspace under the exact same workspace confinement,
// symlink-escape, and descriptor-level protected-state guard as ReadHostFile, enforcing maxBytes
// without reading oversized files into memory. When the file exceeds maxBytes, tooLarge is true and
// size reports its observed size (or maxBytes+1 if it grew during read) with err == nil.
func ReadHostFileBounded(ctx context.Context, workspace string, protected Protected, path string, maxBytes int) (raw []byte, rel string, size int64, tooLarge bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, "", 0, false, err
	}
	if maxBytes <= 0 || maxBytes > editing.MaxFileBytes {
		maxBytes = editing.MaxFileBytes
	}
	root, err := filepath.Abs(workspace)
	if err != nil {
		return nil, "", 0, false, err
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", 0, false, err
	}
	guard := &Set{workspace: root, realWorkspace: real, protected: protected}
	file, rel, err := guard.resolve(path, false)
	if err != nil {
		return nil, "", 0, false, err
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil, rel, 0, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, rel, 0, false, fmt.Errorf("%w: %s", ErrNotRegularFile, rel)
	}
	if info.Size() > int64(maxBytes) {
		return nil, rel, info.Size(), true, nil
	}
	f, opened, err := guard.openRead(file)
	if err != nil {
		return nil, rel, 0, false, err
	}
	defer f.Close()
	if !opened.Mode().IsRegular() {
		return nil, rel, 0, false, fmt.Errorf("%w: %s", ErrNotRegularFile, rel)
	}
	if err := guard.verifyOpenedDescriptor(file, opened); err != nil {
		return nil, rel, 0, false, err
	}
	if opened.Size() > int64(maxBytes) {
		return nil, rel, opened.Size(), true, nil
	}
	raw, err = io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, rel, 0, false, err
	}
	if len(raw) > maxBytes {
		return nil, rel, int64(len(raw)), true, nil
	}
	return raw, rel, int64(len(raw)), false, nil
}

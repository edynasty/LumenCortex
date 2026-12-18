package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

// ErrFileTooLarge is returned by ReadWorkspaceFile and WriteWorkspaceFileCAS for a file over the
// 4 MiB limit the file tools and the editing engine share.
var ErrFileTooLarge = toolset.ErrFileTooLarge

// ErrNotRegularFile is returned by ReadWorkspaceFile and WriteWorkspaceFileCAS for a directory,
// FIFO, socket or device.
var ErrNotRegularFile = toolset.ErrNotRegularFile

// ErrProtectedPath is returned when a path leads to LumenCortex's own state, which no file tool and no
// host read or write reaches (ADR-0016).
var ErrProtectedPath = toolset.ErrProtectedPath

// ErrInvalidHostWriteRequest reports malformed host file-write or write-lease parameters.
var ErrInvalidHostWriteRequest = errors.New("invalid host file write request")

// ErrFileBinary reports a binary or non-UTF-8 file that the bounded text save contract refuses.
var ErrFileBinary = errors.New("binary or non-UTF-8 file is not supported by text CAS write")

// ErrFileWriteOutcomeUnknown reports that a write entered the disk publication window and failed
// with an uncertain or post-publication outcome; callers must reconcile rather than blindly retry.
var ErrFileWriteOutcomeUnknown = errors.New("file write outcome is unknown after entering publication window")

// FileWriteOutcomeError wraps an uncertain or post-publication write failure with its CommitState.
type FileWriteOutcomeError struct {
	State editing.CommitState
	Cause error
}

func (e *FileWriteOutcomeError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s (%s): %v", ErrFileWriteOutcomeUnknown.Error(), e.State, e.Cause)
	}
	return fmt.Sprintf("%s (%s)", ErrFileWriteOutcomeUnknown.Error(), e.State)
}

func (e *FileWriteOutcomeError) Unwrap() error { return ErrFileWriteOutcomeUnknown }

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
	return readWorkspaceFileProtected(ctx, workspace, e.protected, path)
}

func readWorkspaceFileProtected(ctx context.Context, workspace string, protected toolset.Protected, path string) (WorkspaceFile, error) {
	raw, rel, err := toolset.ReadHostFile(ctx, workspace, protected, path)
	if err != nil {
		return WorkspaceFile{}, err
	}
	return workspaceFileFromBytes(raw, rel), nil
}

func workspaceFileFromBytes(raw []byte, rel string) WorkspaceFile {
	file := WorkspaceFile{Path: rel, Revision: editing.RevOf(raw), Size: int64(len(raw))}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		file.Binary = true
		return file
	}
	file.BOM, file.EOL = editing.Shape(raw)
	text := raw
	if file.BOM {
		text = raw[len("\uFEFF"):]
	}
	file.Content = string(text)
	return file
}

// HostWriteLease is the checkout-relative host projection of an active editing write lease.
// It never exposes absolute filesystem paths.
type HostWriteLease struct {
	ID         string    `json:"id"`
	Path       string    `json:"path"`
	SessionID  string    `json:"sessionId,omitempty"`
	Prefix     bool      `json:"prefix"`
	AcquiredAt time.Time `json:"acquiredAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// HostWriteLeaseAcquireRequest acquires or renews a host write lease for the authenticated principal.
type HostWriteLeaseAcquireRequest struct {
	Principal  string
	SessionID  string
	Path       string
	Prefix     bool
	TTLSeconds int
}

// HostWriteLeaseRenewRequest extends an existing host write lease by ID for the authenticated principal.
type HostWriteLeaseRenewRequest struct {
	Principal  string
	SessionID  string
	LeaseID    string
	TTLSeconds int
}

// HostWriteLeaseReleaseRequest releases an existing host write lease by ID for the authenticated principal.
type HostWriteLeaseReleaseRequest struct {
	Principal string
	SessionID string
	LeaseID   string
}

// WriteWorkspaceFileRequest performs one bounded single-file UTF-8 CAS write through internal/editing.
type WriteWorkspaceFileRequest struct {
	Principal        string
	SessionID        string
	Path             string
	Content          string
	ExpectedRevision string
	CreateIfMissing  bool
	LeaseID          string
	BOM              *bool
	EOL              string
}

// WriteWorkspaceFileResult reports the exact committed bytes and revision of a host CAS write.
type WriteWorkspaceFileResult struct {
	Path             string `json:"path"`
	PreviousRevision string `json:"previousRevision,omitempty"`
	Revision         string `json:"revision"`
	Size             int64  `json:"size"`
	Created          bool   `json:"created"`
	Changed          bool   `json:"changed"`
	BOM              bool   `json:"bom"`
	EOL              string `json:"eol"`
}

// FormatHostWritePrincipal encodes an authenticated transport-scoped host identity into an
// injective principal authority string suitable for HostWriteLeaseHolder.
//
// For daemon IPC, authority depends exclusively on (transportDomain="daemon", clientID), keeping
// non-unique display labels out of lease authority. For embedded hosts, authority is scoped to a
// distinct "embedded" transport domain over (clientID, principalName).
func FormatHostWritePrincipal(transportDomain, clientID, principalName string) (string, error) {
	domain := strings.TrimSpace(transportDomain)
	cid := strings.TrimSpace(clientID)
	name := strings.TrimSpace(principalName)
	switch domain {
	case "daemon":
		if cid == "" {
			return "", fmt.Errorf("%w: authenticated daemon clientId is required", ErrInvalidHostWriteRequest)
		}
		return fmt.Sprintf("v1:%d:%s:%d:%s", len(domain), domain, len(cid), cid), nil
	case "embedded":
		if name == "" {
			return "", fmt.Errorf("%w: authenticated embedded principal is required", ErrInvalidHostWriteRequest)
		}
		return fmt.Sprintf("v1:%d:%s:%d:%s:%d:%s", len(domain), domain, len(cid), cid, len(name), name), nil
	default:
		return "", fmt.Errorf("%w: unsupported host transport domain %q", ErrInvalidHostWriteRequest, domain)
	}
}

// HostWriteLeaseHolder derives the authoritative server-side lease holder identity from the
// authenticated host principal and optional session checkout scope using length-prefixed encoding
// so distinct (principal, sessionID) tuples can never collide.
func HostWriteLeaseHolder(principal, sessionID string) (string, error) {
	p := strings.TrimSpace(principal)
	if p == "" {
		return "", fmt.Errorf("%w: authenticated principal is required", ErrInvalidHostWriteRequest)
	}
	sid := strings.TrimSpace(sessionID)
	return fmt.Sprintf("host:v1:%d:%s:s:%d:%s", len(p), p, len(sid), sid), nil
}

func validateCheckoutRelativePath(path string, allowRootDir bool) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", fmt.Errorf("%w: path is required", ErrInvalidHostWriteRequest)
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("%w: path contains NUL byte", ErrInvalidHostWriteRequest)
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return "", fmt.Errorf("%w: path must be checkout-relative", ErrInvalidHostWriteRequest)
	}
	if !allowRootDir && (trimmed == "." || strings.HasSuffix(trimmed, "/") || strings.HasSuffix(trimmed, `\`)) {
		return "", fmt.Errorf("%w: path must name a file", ErrInvalidHostWriteRequest)
	}
	return trimmed, nil
}

func (e *Engine) hostCheckoutWorkspace(ctx context.Context, sessionID string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return e.workspace, nil
	}
	return e.agentWorkspace(ctx, sessionID)
}

func leaseRelPath(workspace string, lease editing.Lease) string {
	canonicalRoot := editing.CanonicalPath(workspace)
	if rel, err := filepath.Rel(canonicalRoot, lease.Target); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	if rel, err := filepath.Rel(workspace, lease.Target); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(filepath.Base(lease.Target))
}

// AcquireHostWriteLease acquires or renews a guarded write lease on a checkout-relative path
// using a server-derived principal/session holder identity (CORE-REQ-02).
func (e *Engine) AcquireHostWriteLease(ctx context.Context, req HostWriteLeaseAcquireRequest) (HostWriteLease, error) {
	if err := ctx.Err(); err != nil {
		return HostWriteLease{}, err
	}
	holder, err := HostWriteLeaseHolder(req.Principal, req.SessionID)
	if err != nil {
		return HostWriteLease{}, err
	}
	if req.TTLSeconds < 0 {
		return HostWriteLease{}, fmt.Errorf("%w: ttlSeconds must not be negative", ErrInvalidHostWriteRequest)
	}
	path, err := validateCheckoutRelativePath(req.Path, req.Prefix)
	if err != nil {
		return HostWriteLease{}, err
	}
	workspace, err := e.hostCheckoutWorkspace(ctx, req.SessionID)
	if err != nil {
		return HostWriteLease{}, err
	}
	abs, rel, err := toolset.ResolveHostPath(workspace, e.protected, path, true)
	if err != nil {
		return HostWriteLease{}, err
	}
	prefix := req.Prefix || strings.HasSuffix(req.Path, "/") || strings.HasSuffix(req.Path, string(filepath.Separator))
	if !prefix {
		if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
			prefix = true
		}
	}
	if !prefix && rel == "." {
		return HostWriteLease{}, fmt.Errorf("%w: path must name a file unless prefix is true", ErrInvalidHostWriteRequest)
	}
	var ttl time.Duration
	if req.TTLSeconds > 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
	}
	lease, err := e.editing.Leases().Acquire(workspace, editing.CanonicalPath(abs), holder, prefix, ttl)
	if err != nil {
		return HostWriteLease{}, err
	}
	return HostWriteLease{
		ID:         lease.ID,
		Path:       rel,
		SessionID:  strings.TrimSpace(req.SessionID),
		Prefix:     lease.Prefix,
		AcquiredAt: lease.AcquiredAt,
		ExpiresAt:  lease.Expires,
	}, nil
}

// RenewHostWriteLease extends an active write lease owned by the authenticated principal/session scope.
func (e *Engine) RenewHostWriteLease(ctx context.Context, req HostWriteLeaseRenewRequest) (HostWriteLease, error) {
	if err := ctx.Err(); err != nil {
		return HostWriteLease{}, err
	}
	holder, err := HostWriteLeaseHolder(req.Principal, req.SessionID)
	if err != nil {
		return HostWriteLease{}, err
	}
	leaseID := strings.TrimSpace(req.LeaseID)
	if leaseID == "" {
		return HostWriteLease{}, fmt.Errorf("%w: leaseId is required", ErrInvalidHostWriteRequest)
	}
	if req.TTLSeconds < 0 {
		return HostWriteLease{}, fmt.Errorf("%w: ttlSeconds must not be negative", ErrInvalidHostWriteRequest)
	}
	workspace, err := e.hostCheckoutWorkspace(ctx, req.SessionID)
	if err != nil {
		return HostWriteLease{}, err
	}
	var ttl time.Duration
	if req.TTLSeconds > 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
	}
	lease, err := e.editing.Leases().RenewByID(leaseID, holder, ttl)
	if err != nil {
		return HostWriteLease{}, err
	}
	return HostWriteLease{
		ID:         lease.ID,
		Path:       leaseRelPath(workspace, lease),
		SessionID:  strings.TrimSpace(req.SessionID),
		Prefix:     lease.Prefix,
		AcquiredAt: lease.AcquiredAt,
		ExpiresAt:  lease.Expires,
	}, nil
}

// ReleaseHostWriteLease drops an active write lease owned by the authenticated principal/session scope.
// Releasing another holder's lease fails with *editing.LeaseConflict. Releasing an already-missing
// or expired lease returns released=false, err=nil.
func (e *Engine) ReleaseHostWriteLease(ctx context.Context, req HostWriteLeaseReleaseRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	holder, err := HostWriteLeaseHolder(req.Principal, req.SessionID)
	if err != nil {
		return false, err
	}
	leaseID := strings.TrimSpace(req.LeaseID)
	if leaseID == "" {
		return false, fmt.Errorf("%w: leaseId is required", ErrInvalidHostWriteRequest)
	}
	if strings.TrimSpace(req.SessionID) != "" {
		if _, err := e.hostCheckoutWorkspace(ctx, req.SessionID); err != nil {
			return false, err
		}
	}
	return e.editing.Leases().ReleaseByID(leaseID, holder)
}

func encodeHostWriteBytes(content string, bom bool, eol string) ([]byte, error) {
	if strings.IndexByte(content, 0) >= 0 || !utf8.ValidString(content) {
		return nil, ErrFileBinary
	}
	normalized := content
	switch eol {
	case "":
		// Preserve caller line endings as provided.
	case "lf":
		normalized = strings.ReplaceAll(normalized, "\r\n", "\n")
	case "crlf":
		normalized = strings.ReplaceAll(normalized, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\n", "\r\n")
	default:
		return nil, fmt.Errorf("%w: unsupported eol %q (expected \"lf\", \"crlf\", or empty)", ErrInvalidHostWriteRequest, eol)
	}
	var buf []byte
	if bom {
		buf = make([]byte, 0, len("\xef\xbb\xbf")+len(normalized))
		buf = append(buf, '\xef', '\xbb', '\xbf')
		buf = append(buf, normalized...)
	} else {
		buf = []byte(normalized)
	}
	if len(buf) > editing.MaxFileBytes {
		return nil, fmt.Errorf("%w: planned content is %d bytes", ErrFileTooLarge, len(buf))
	}
	return buf, nil
}

// WriteWorkspaceFileCAS performs one guarded, bounded single-file UTF-8 compare-and-swap write
// through Core's single editing.Engine write path (CORE-REQ-02).
func (e *Engine) WriteWorkspaceFileCAS(ctx context.Context, req WriteWorkspaceFileRequest) (WriteWorkspaceFileResult, error) {
	if err := ctx.Err(); err != nil {
		return WriteWorkspaceFileResult{}, err
	}
	holder, err := HostWriteLeaseHolder(req.Principal, req.SessionID)
	if err != nil {
		return WriteWorkspaceFileResult{}, err
	}
	path, err := validateCheckoutRelativePath(req.Path, false)
	if err != nil {
		return WriteWorkspaceFileResult{}, err
	}
	expectedRev := strings.TrimSpace(req.ExpectedRevision)
	if req.CreateIfMissing {
		if expectedRev != "" {
			return WriteWorkspaceFileResult{}, fmt.Errorf("%w: createIfMissing cannot be combined with expectedRevision", ErrInvalidHostWriteRequest)
		}
	} else if expectedRev == "" {
		return WriteWorkspaceFileResult{}, fmt.Errorf("%w: expectedRevision is required unless createIfMissing is true", ErrInvalidHostWriteRequest)
	}
	if req.EOL != "" && req.EOL != "lf" && req.EOL != "crlf" {
		return WriteWorkspaceFileResult{}, fmt.Errorf("%w: unsupported eol %q", ErrInvalidHostWriteRequest, req.EOL)
	}

	workspace := e.workspace
	if sid := strings.TrimSpace(req.SessionID); sid != "" {
		ws, wtLease, err := e.leaseWorkspace(ctx, sid)
		if err != nil {
			return WriteWorkspaceFileResult{}, err
		}
		defer wtLease.Release()
		workspace = ws
	}

	wantBOM := false
	if req.BOM != nil {
		wantBOM = *req.BOM
	}
	if !req.CreateIfMissing {
		existingRaw, rel, err := toolset.ReadHostFile(ctx, workspace, e.protected, path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				if rel == "" {
					rel = filepath.ToSlash(filepath.Clean(path))
				}
				return WriteWorkspaceFileResult{}, &editing.Error{
					Code:   editing.CodeNotFound,
					Path:   rel,
					Detail: "file does not exist",
				}
			}
			return WriteWorkspaceFileResult{}, err
		}
		if bytes.IndexByte(existingRaw, 0) >= 0 || !utf8.Valid(existingRaw) {
			return WriteWorkspaceFileResult{}, ErrFileBinary
		}
		if req.BOM == nil {
			wantBOM, _ = editing.Shape(existingRaw)
		}
	}

	raw, err := encodeHostWriteBytes(req.Content, wantBOM, req.EOL)
	if err != nil {
		return WriteWorkspaceFileResult{}, err
	}

	guard, err := toolset.NewHostWriteGuard(workspace, e.protected, func(kind, sid string, payload map[string]any) {
		if e.events != nil {
			e.events.publish(kind, sid, payload)
		}
	})
	if err != nil {
		return WriteWorkspaceFileResult{}, err
	}

	contentBytes := raw
	change := editing.FileChange{
		Path:    path,
		BaseRev: expectedRev,
		Content: &contentBytes,
		Create:  req.CreateIfMissing,
	}
	plan := editing.Plan{
		Actor:           editing.Actor{Session: holder},
		Tool:            "host.files.writeCas",
		Host:            guard,
		Changes:         []editing.FileChange{change},
		RequiredLeaseID: strings.TrimSpace(req.LeaseID),
	}

	var (
		commitReceipt editing.CommitReceipt
		haveReceipt   bool
	)
	recCtx := editing.WithCommitRecorder(ctx, func(r editing.CommitReceipt) {
		commitReceipt = r
		haveReceipt = true
	})
	res, err := e.editing.Commit(recCtx, plan)
	if err != nil {
		if res.CommitState == editing.CommitStatePublicationUncertain ||
			res.CommitState == editing.CommitStatePublishedWithPostError ||
			res.CommitState == editing.CommitStatePartiallyPublished ||
			(haveReceipt && commitReceipt.DirtyFailure) {
			return WriteWorkspaceFileResult{}, &FileWriteOutcomeError{State: res.CommitState, Cause: err}
		}
		return WriteWorkspaceFileResult{}, err
	}

	var fr editing.FileResult
	if len(res.Files) > 0 {
		fr = res.Files[0]
	}
	newRev := fr.NewRev
	if newRev == "" {
		newRev = editing.RevOf(raw)
	}
	outBOM, outEOL := editing.Shape(raw)
	return WriteWorkspaceFileResult{
		Path:             fr.Path,
		PreviousRevision: fr.OldRev,
		Revision:         newRev,
		Size:             int64(len(raw)),
		Created:          fr.Created,
		Changed:          fr.Changed,
		BOM:              outBOM,
		EOL:              outEOL,
	}, nil
}

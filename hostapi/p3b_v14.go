package hostapi

import "time"

// Host API 1.4 method names for P3-B: CORE-REQ-02 safe file write/lease and CORE-REQ-18 read-only Git diff pair.
const (
	MethodWriteFileLeaseAcquire = "files.write.lease.acquire"
	MethodWriteFileLeaseRenew   = "files.write.lease.renew"
	MethodWriteFileLeaseRelease = "files.write.lease.release"
	MethodWriteFileCAS          = "files.writeCas"
	MethodGitDiffPair           = "git.diff.pair"
)

// Host API 1.4 capability names added by P3-B. CapFilesWriteCAS is already declared in methods.go
// and promoted from unsupported to supported in Host API 1.4.
const (
	CapFilesWriteLease = "files.write.lease.v1"
	CapGitDiffPair     = "git.diff.pair.v1"
)

var v14P3BCatalog = []Method{
	{MethodWriteFileLeaseAcquire, KindCommand, CapFilesWriteLease, "WriteFileLeaseAcquireRequest", "WriteFileLeaseView", false, "1.4"},
	{MethodWriteFileLeaseRenew, KindCommand, CapFilesWriteLease, "WriteFileLeaseRenewRequest", "WriteFileLeaseView", true, "1.4"},
	{MethodWriteFileLeaseRelease, KindCommand, CapFilesWriteLease, "WriteFileLeaseReleaseRequest", "WriteFileLeaseReleaseResult", true, "1.4"},
	{MethodWriteFileCAS, KindCommand, CapFilesWriteCAS, "WriteFileCASRequest", "WriteFileCASResult", false, "1.4"},
	{MethodGitDiffPair, KindQuery, CapGitDiffPair, "GitDiffPairRequest", "GitDiffPairView", true, "1.4"},
}

// FileWriteConflictReason classifies structured refusal details for CORE-REQ-02 file write and lease commands.
type FileWriteConflictReason string

const (
	FileWriteConflictStaleRevision         FileWriteConflictReason = "stale_revision"
	FileWriteConflictAlreadyExists         FileWriteConflictReason = "already_exists"
	FileWriteConflictExternalModification  FileWriteConflictReason = "external_modification"
	FileWriteConflictLeaseConflict         FileWriteConflictReason = "lease_conflict"
	FileWriteConflictLeaseExpired          FileWriteConflictReason = "lease_expired"
	FileWriteConflictLeaseScopeMismatch    FileWriteConflictReason = "lease_scope_mismatch"
	FileWriteConflictBinaryFile            FileWriteConflictReason = "binary_file"
	FileWriteConflictNotUTF8               FileWriteConflictReason = "not_utf8"
	FileWriteConflictUnsupportedFilesystem FileWriteConflictReason = "unsupported_filesystem"
	FileWriteConflictOutcomeUnknown        FileWriteConflictReason = "outcome_unknown"
)

// FileWriteConflictDetails is the structured Error.Details payload attached to CORE-REQ-02 write and lease refusals.
type FileWriteConflictDetails struct {
	Reason           FileWriteConflictReason `json:"reason"`
	Path             string                  `json:"path,omitempty"`
	ExpectedRevision string                  `json:"expectedRevision,omitempty"`
	CurrentRevision  string                  `json:"currentRevision,omitempty"`
	Holder           string                  `json:"holder,omitempty"`
	ExpiresAt        *time.Time              `json:"expiresAt,omitempty"`
	CommitState      string                  `json:"commitState,omitempty"`
}

// WriteFileLeaseAcquireRequest acquires or renews a guarded write lease on a checkout-relative path.
// The lease holder is derived server-side from the authenticated principal and Scope.SessionID.
type WriteFileLeaseAcquireRequest struct {
	Scope      Scope  `json:"scope"`
	Path       string `json:"path"`
	Prefix     bool   `json:"prefix,omitempty"`
	TTLSeconds int    `json:"ttlSeconds,omitempty"`
}

// WriteFileLeaseRenewRequest extends an active write lease owned by the authenticated principal/session scope.
type WriteFileLeaseRenewRequest struct {
	Scope      Scope  `json:"scope"`
	LeaseID    string `json:"leaseId"`
	TTLSeconds int    `json:"ttlSeconds,omitempty"`
}

// WriteFileLeaseReleaseRequest drops an active write lease owned by the authenticated principal/session scope.
type WriteFileLeaseReleaseRequest struct {
	Scope   Scope  `json:"scope"`
	LeaseID string `json:"leaseId"`
}

// WriteFileLeaseView is the checkout-relative view of an active write lease.
type WriteFileLeaseView struct {
	LeaseID    string    `json:"leaseId"`
	Path       string    `json:"path"`
	SessionID  string    `json:"sessionId,omitempty"`
	Prefix     bool      `json:"prefix"`
	AcquiredAt time.Time `json:"acquiredAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// WriteFileLeaseReleaseResult reports whether the named lease was actively held and released.
type WriteFileLeaseReleaseResult struct {
	LeaseID  string `json:"leaseId"`
	Released bool   `json:"released"`
}

// WriteFileCASRequest writes one bounded UTF-8 text file through Core's single editing engine using
// strict compare-and-swap (ExpectedRevision) or explicit new-file creation (CreateIfMissing).
type WriteFileCASRequest struct {
	Scope            Scope  `json:"scope"`
	Path             string `json:"path"`
	Content          string `json:"content"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	CreateIfMissing  bool   `json:"createIfMissing,omitempty"`
	LeaseID          string `json:"leaseId,omitempty"`
	BOM              *bool  `json:"bom,omitempty"`
	EOL              string `json:"eol,omitempty"`
}

// WriteFileCASResult reports the exact committed revision and encoding shape of a successful CAS write.
type WriteFileCASResult struct {
	Path             string `json:"path"`
	PreviousRevision string `json:"previousRevision,omitempty"`
	Revision         string `json:"revision"`
	Size             int64  `json:"size"`
	Created          bool   `json:"created"`
	Changed          bool   `json:"changed"`
	BOM              bool   `json:"bom"`
	EOL              string `json:"eol"`
}

// GitDiffPairMode names the comparison endpoints of a two-sided read-only Git diff pair (CORE-REQ-18).
type GitDiffPairMode string

const (
	GitDiffPairStaged         GitDiffPairMode = "staged"
	GitDiffPairUnstaged       GitDiffPairMode = "unstaged"
	GitDiffPairHeadToWorktree GitDiffPairMode = "head_to_worktree"
)

// GitDiffPairSideKind identifies the Git or filesystem source of one side of a diff pair.
type GitDiffPairSideKind string

const (
	GitDiffSideHead     GitDiffPairSideKind = "head"
	GitDiffSideIndex    GitDiffPairSideKind = "index"
	GitDiffSideWorktree GitDiffPairSideKind = "worktree"
)

// GitDiffPairSideState classifies whether a side carries complete UTF-8 text or why it is absent/omitted.
type GitDiffPairSideState string

const (
	GitDiffSideComplete GitDiffPairSideState = "complete"
	GitDiffSideMissing  GitDiffPairSideState = "missing"
	GitDiffSideBinary   GitDiffPairSideState = "binary"
	GitDiffSideTooLarge GitDiffPairSideState = "too_large"
	GitDiffSideOmitted  GitDiffPairSideState = "omitted"
	GitDiffSideUnmerged GitDiffPairSideState = "unmerged"
)

// GitDiffPairRequest asks Core for one bounded, read-only two-sided Git diff pair.
type GitDiffPairRequest struct {
	Scope         Scope           `json:"scope"`
	Path          string          `json:"path"`
	OldPath       string          `json:"oldPath,omitempty"`
	Mode          GitDiffPairMode `json:"mode"`
	MaxSideBytes  int             `json:"maxSideBytes,omitempty"`
	MaxTotalBytes int             `json:"maxTotalBytes,omitempty"`
}

// GitDiffPairSideView is one captured side (left or right) of a Git diff pair.
type GitDiffPairSideView struct {
	Kind          GitDiffPairSideKind  `json:"kind"`
	Path          string               `json:"path"`
	State         GitDiffPairSideState `json:"state"`
	Revision      string               `json:"revision,omitempty"`
	ObjectOID     string               `json:"objectOid,omitempty"`
	Mode          string               `json:"mode,omitempty"`
	Size          int64                `json:"size"`
	Binary        bool                 `json:"binary,omitempty"`
	BOM           bool                 `json:"bom,omitempty"`
	EOL           string               `json:"eol,omitempty"`
	Content       string               `json:"content,omitempty"`
	OmittedReason string               `json:"omittedReason,omitempty"`
}

// GitDiffPairView is one complete, bounded two-sided comparison snapshot (CORE-REQ-18).
type GitDiffPairView struct {
	Mode             GitDiffPairMode     `json:"mode"`
	Status           string              `json:"status"`
	OldPath          string              `json:"oldPath"`
	NewPath          string              `json:"newPath"`
	HeadOID          string              `json:"headOid,omitempty"`
	UnbornHead       bool                `json:"unbornHead,omitempty"`
	SnapshotRevision string              `json:"snapshotRevision"`
	Left             GitDiffPairSideView `json:"left"`
	Right            GitDiffPairSideView `json:"right"`
}

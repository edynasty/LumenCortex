package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Worktree ownership, leases and cleanup (ADR-0005).

var (
	ErrWorktreeBusy         = errors.New("session worktree is in use")
	ErrWorktreeDirty        = errors.New("session worktree has uncommitted changes")
	ErrWorktreeUnapplied    = errors.New("session worktree has commits that are not applied")
	ErrWorktreeOwnership    = errors.New("session worktree ownership is uncertain")
	ErrWorktreeBorrowed     = errors.New("session borrows its worktree from another session")
	ErrWorktreeMissing      = errors.New("session worktree directory is missing")
	ErrDiscardStale         = errors.New("session worktree changed since the discard was authorized")
	ErrSessionHasDependents = errors.New("session has descendant sessions that need explicit handling")
	ErrWorktreeIgnored      = errors.New("session worktree has ignored files that removal would delete")
	// ErrWorktreeChanged: the checkout no longer has the inspected or confirmed HEAD and status digest.
	ErrWorktreeChanged = errors.New("session worktree changed since it was inspected")
	// ErrWorktreeUnbindable: the inspection is incomplete (ignored listing truncated, or a tree past the witness
	// bounds), so no confirmation can be bound to what a destructive cleanup would delete.
	ErrWorktreeUnbindable = errors.New("session worktree state cannot be bound to a confirmation")
	// ErrInvalidCleanupOptions: the caller passed contradictory, empty, or malformed WorktreeCleanup options.
	ErrInvalidCleanupOptions = errors.New("invalid worktree cleanup options")
	// ErrQuarantineVaultFull: the recoverable quarantine vault reached its hard capacity limit
	// and has no expired, witness-verified entries safe to reclaim. Cleanup fails closed rather than
	// dropping recoverability or evicting drifted checkouts.
	ErrQuarantineVaultFull = errors.New("worktree quarantine vault capacity exceeded")
)

// Worktree roles of a bound session.
const (
	WorktreeOwner     = "owner"
	WorktreeBorrower  = "borrower"
	WorktreeUncertain = "uncertain"
)

// WorktreeMissingError reports a binding whose directory does not exist. The host
// can detach the session with RemoveSessionWorktree, whose cleanup matrix protects a
// branch that still holds unapplied commits.
type WorktreeMissingError struct {
	SessionID    string `json:"sessionId"`
	Path         string `json:"path"`
	Branch       string `json:"branch,omitempty"`
	BranchExists bool   `json:"branchExists"`
}

func (e *WorktreeMissingError) Error() string {
	return fmt.Sprintf("%v: %s (branch %q exists: %v); detach it with RemoveSessionWorktree", ErrWorktreeMissing, e.Path, e.Branch, e.BranchExists)
}

func (e *WorktreeMissingError) Unwrap() error { return ErrWorktreeMissing }

// WorktreeInspection is what a cleanup would act on. Hosts show it before asking for
// KeepBranch or Discard; a Discard repeats its Head and StatusDigest.
type WorktreeInspection struct {
	SessionID string `json:"sessionId"`
	// RuntimeKind is "local" for a session without a worktree or "worktree" for a worktree binding.
	RuntimeKind string `json:"runtimeKind,omitempty"`
	// Role is "" for a session without a worktree.
	Role   string `json:"role,omitempty"`
	Owner  string `json:"owner,omitempty"`
	Path   string `json:"path,omitempty"`
	Branch string `json:"branch,omitempty"`
	// CheckoutIdentity is an opaque digest of the checkout root directory's OS identity (dev:ino on Unix),
	// safe to carry across Host API boundaries without exposing raw filesystem paths.
	CheckoutIdentity string `json:"checkoutIdentity,omitempty"`
	// Exists: the directory exists. Registered: git lists it (with the bound branch
	// when it exists).
	Exists       bool `json:"exists"`
	Registered   bool `json:"registered"`
	BranchExists bool `json:"branchExists"`
	// Head is the worktree's HEAD, or the branch tip when the directory is missing.
	Head string `json:"head,omitempty"`
	// TargetHead is the main checkout's HEAD that UnappliedCommits is measured against.
	TargetHead string   `json:"targetHead,omitempty"`
	DirtyFiles []string `json:"dirtyFiles,omitempty"`
	// IgnoredFiles are ignored entries ("dir/" for a fully ignored directory) that git
	// reports clean but removing the directory deletes: build output, dependencies,
	// local configuration such as .env. IgnoredTruncated: the list is a prefix.
	IgnoredFiles     []string `json:"ignoredFiles,omitempty"`
	IgnoredTruncated bool     `json:"ignoredTruncated,omitempty"`
	// StatusDigest covers the dirty and ignored listings and the size, mode and mtime
	// of every listed path.
	StatusDigest string `json:"statusDigest,omitempty"`
	// TreeWitness is the standalone tree-witness digest of the checkout directory,
	// independent of git registration (used to verify vaulted checkouts after detachment).
	TreeWitness string `json:"treeWitness,omitempty"`
	// Unverifiable says why StatusDigest cannot bind a destructive confirmation; such a
	// checkout is refused rather than discarded on a partial witness.
	Unverifiable     string   `json:"unverifiable,omitempty"`
	UnappliedCommits []string `json:"unappliedCommits,omitempty"`
	// Uncertain says why ownership could not be established.
	Uncertain string `json:"uncertain,omitempty"`
}

func (in WorktreeInspection) effectiveRuntimeKind() string {
	if in.RuntimeKind != "" {
		return in.RuntimeKind
	}
	if in.Role == "" && in.Path == "" && in.Branch == "" {
		return string(RuntimeLocal)
	}
	return string(RuntimeWorktree)
}

// Expectation builds a WorktreeExpectation capturing the inspected session target so Default, KeepBranch,
// and Discard cleanups can all require the target to remain unchanged since user confirmation (DT04-CR-19).
func (in WorktreeInspection) Expectation() *WorktreeExpectation {
	exp := &WorktreeExpectation{
		RuntimeKind:      in.effectiveRuntimeKind(),
		Role:             in.Role,
		Path:             in.Path,
		Branch:           in.Branch,
		CheckoutIdentity: in.CheckoutIdentity,
		Head:             in.Head,
		StatusDigest:     in.StatusDigest,
	}
	if in.Role == WorktreeOwner && in.Exists {
		hasIgnored := len(in.IgnoredFiles) > 0 || in.IgnoredTruncated
		exp.HasIgnored = &hasIgnored
	}
	return exp
}

// WorktreeCleanup selects what a removal may do beyond the safe default.
type WorktreeCleanup struct {
	// KeepBranch removes the worktree directory when it has no uncommitted changes, and
	// keeps its branch; for an uncertain binding it leaves the disk untouched. Ignored
	// entries are deleted only under a complete Expect confirmation (Head and StatusDigest)
	// bound to the inspected checkout (DT04-CR-19); without it ignored entries refuse the
	// cleanup like the default.
	KeepBranch bool `json:"keepBranch,omitempty"`
	// Expect binds Default, KeepBranch, or Discard cleanup to user-confirmed target
	// preconditions from a prior inspection (DT04-CR-19). It never widens mode authority:
	// Default+Expect still refuses dirty files, unapplied commits, and ignored files.
	Expect *WorktreeExpectation `json:"expect,omitempty"`
	// Discard authorizes destroying uncommitted changes, ignored files and unapplied
	// commits. It is honoured only while the worktree still has the inspected HEAD and
	// status digest (plus any non-conflicting Expect preconditions).
	Discard *WorktreeDiscard `json:"discard,omitempty"`
}

type WorktreeDiscard struct {
	ExpectHead         string `json:"expectHead"`
	ExpectStatusDigest string `json:"expectStatusDigest"`
}

// WorktreeExpectation carries user-confirmed target preconditions for Default, KeepBranch, or Discard cleanup.
// Every non-empty field is checked against the current inspection under the exclusive worktree lease.
// Deleting ignored entries under KeepBranch requires a complete checkout witness (Head and StatusDigest)
// on a bindable inspection.
type WorktreeExpectation struct {
	RuntimeKind      string `json:"runtimeKind,omitempty"`
	Role             string `json:"role,omitempty"`
	Path             string `json:"path,omitempty"`
	Branch           string `json:"branch,omitempty"`
	CheckoutIdentity string `json:"checkoutIdentity,omitempty"`
	Head             string `json:"head,omitempty"`
	StatusDigest     string `json:"statusDigest,omitempty"`
	HasIgnored       *bool  `json:"hasIgnored,omitempty"`
}

// WorktreeCleanupResult reports what a cleanup did.
type WorktreeCleanupResult struct {
	// Action: "none" (no worktree), "unbound" (borrower), "retained" (uncertain
	// binding, disk untouched) or "removed".
	Action           string `json:"action"`
	Path             string `json:"path,omitempty"`
	Branch           string `json:"branch,omitempty"`
	DirectoryRemoved bool   `json:"directoryRemoved,omitempty"`
	BranchDeleted    bool   `json:"branchDeleted,omitempty"`
	BranchKept       bool   `json:"branchKept,omitempty"`
	Discarded        bool   `json:"discarded,omitempty"`
	// Commits are the unapplied commits that were kept on the branch or discarded.
	Commits []string `json:"commits,omitempty"`
	// IgnoredFiles are the ignored entries deleted with the directory.
	IgnoredFiles []string `json:"ignoredFiles,omitempty"`
	// Quarantined reports that the detached checkout was retained in Core's recoverable
	// quarantine vault rather than immediately unlinked (DT04-CR-19).
	Quarantined  bool   `json:"quarantined,omitempty"`
	QuarantineID string `json:"quarantineId,omitempty"`
}

// WorktreeRefusal is a cleanup the safe default refused. Err is one of the
// ErrWorktree* sentinels; Inspection says what would have been lost.
type WorktreeRefusal struct {
	Err        error
	Inspection WorktreeInspection
}

func (r *WorktreeRefusal) Error() string {
	in := r.Inspection
	switch {
	case errors.Is(r.Err, ErrWorktreeDirty):
		return fmt.Sprintf("%v: %d file(s) in %s, e.g. %s", r.Err, len(in.DirtyFiles), in.Path, strings.Join(firstN(in.DirtyFiles, 5), ", "))
	case errors.Is(r.Err, ErrWorktreeUnapplied):
		return fmt.Sprintf("%v: %d commit(s) on %s; keep the branch or discard explicitly", r.Err, len(in.UnappliedCommits), in.Branch)
	case errors.Is(r.Err, ErrWorktreeIgnored):
		return fmt.Sprintf("%v: %d entr(ies) in %s, e.g. %s; confirm the inspected checkout (KeepBranch with Expect) or discard explicitly", r.Err, len(in.IgnoredFiles), in.Path, strings.Join(firstN(in.IgnoredFiles, 5), ", "))
	case errors.Is(r.Err, ErrWorktreeOwnership):
		return fmt.Sprintf("%v: %s (%s)", r.Err, in.Uncertain, in.Path)
	default:
		return fmt.Sprintf("%v: %s", r.Err, in.Path)
	}
}

func (r *WorktreeRefusal) Unwrap() error { return r.Err }

// DeleteStage identifies the execution stage reached before a session delete or worktree
// cleanup failed, allowing callers and durable receipt ledgers (HP-P2) to classify outcomes
// strictly by actual stage and side effects rather than error type alone (DT04-CR-19).
type DeleteStage string

const (
	DeleteStagePreflight      DeleteStage = "preflight"
	DeleteStageJobDrain       DeleteStage = "job_drain"
	DeleteStageReplan         DeleteStage = "replan"
	DeleteStageExecuteCleanup DeleteStage = "execute_cleanup"
	DeleteStagePrivacyFence   DeleteStage = "privacy_fence"
	DeleteStagePurge          DeleteStage = "purge"
)

// CleanupEffectError wraps a cleanup or delete failure with the exact execution stage and
// observable side effects reached before the failure. Unwrap preserves errors.Is / errors.As
// matching against the underlying domain error.
type CleanupEffectError struct {
	Stage             DeleteStage
	SideEffectStarted bool
	DirectoryRemoved  bool
	Quarantined       bool
	QuarantineKept    bool
	PrivacyFenced     bool
	Err               error
}

func (e *CleanupEffectError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *CleanupEffectError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// CleanupErrorClassification summarizes the stage and side-effect facts of a failed cleanup
// or session deletion. ProvablyPreEffect is true ONLY when Core proves no mutation occurred
// (preflight or zero-side-effect replan), so durable receipt ledgers record `rejected`;
// every other failure MUST be treated as `outcome_unknown` or `cleanup_pending`.
type CleanupErrorClassification struct {
	Stage             DeleteStage
	SideEffectStarted bool
	DirectoryRemoved  bool
	Quarantined       bool
	QuarantineKept    bool
	PrivacyFenced     bool
	ProvablyPreEffect bool
}

// ClassifyCleanupError classifies an error from DeleteSession, DeleteHostSession, or
// RemoveSessionWorktree strictly by recorded execution stage and side effects. Unknown or
// unwrapped errors fail closed (SideEffectStarted=true, ProvablyPreEffect=false).
func ClassifyCleanupError(err error) CleanupErrorClassification {
	if err == nil {
		return CleanupErrorClassification{}
	}
	var ce *CleanupEffectError
	if errors.As(err, &ce) && ce != nil {
		pre := !ce.SideEffectStarted && !ce.DirectoryRemoved && !ce.Quarantined && !ce.QuarantineKept && !ce.PrivacyFenced &&
			(ce.Stage == DeleteStagePreflight || ce.Stage == DeleteStageReplan)
		return CleanupErrorClassification{
			Stage:             ce.Stage,
			SideEffectStarted: ce.SideEffectStarted,
			DirectoryRemoved:  ce.DirectoryRemoved,
			Quarantined:       ce.Quarantined,
			QuarantineKept:    ce.QuarantineKept,
			PrivacyFenced:     ce.PrivacyFenced,
			ProvablyPreEffect: pre,
		}
	}
	return CleanupErrorClassification{
		SideEffectStarted: true,
		ProvablyPreEffect: false,
	}
}

func wrapPreflightError(err error) error {
	if err == nil {
		return nil
	}
	var ce *CleanupEffectError
	if errors.As(err, &ce) {
		return err
	}
	return &CleanupEffectError{Stage: DeleteStagePreflight, SideEffectStarted: false, Err: err}
}

// markCleanupSideEffect monotonically sets SideEffectStarted=true on any non-nil cleanup error so
// downstream wrappers can never classify a request that already mutated disk, jobs, or DB as
// ProvablyPreEffect.
func markCleanupSideEffect(err error, stage DeleteStage) error {
	if err == nil {
		return nil
	}
	var ce *CleanupEffectError
	if errors.As(err, &ce) && ce != nil {
		ce.SideEffectStarted = true
		return err
	}
	return &CleanupEffectError{Stage: stage, SideEffectStarted: true, Err: err}
}

// SessionDependent is a descendant that blocks deleting its ancestor.
type SessionDependent struct {
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	// Reason: "running", "owns_worktree", "uncertain_worktree" or "independent".
	Reason string `json:"reason"`
}

type DependentsError struct {
	SessionID  string
	Dependents []SessionDependent
}

func (e *DependentsError) Error() string {
	parts := make([]string, 0, len(e.Dependents))
	for _, d := range e.Dependents {
		parts = append(parts, d.SessionID+" ("+d.Reason+")")
	}
	return fmt.Sprintf("%v: %s", ErrSessionHasDependents, strings.Join(parts, ", "))
}

func (e *DependentsError) Unwrap() error { return ErrSessionHasDependents }

// DeleteSessionResult reports a deletion: the worktree cleanup and the temporary
// descendants deleted with the session.
type DeleteSessionResult struct {
	SessionID       string                `json:"sessionId"`
	Worktree        WorktreeCleanupResult `json:"worktree"`
	DeletedChildren []string              `json:"deletedChildren,omitempty"`
}

// worktreeRole classifies a session's worktree binding (ADR-0005 §1). Every
// worktree core creates is <worktreeRoot>/<owner id>.
func (e *Engine) worktreeRole(ctx context.Context, sessionID string, identity SessionRuntime) (role, owner, reason string, err error) {
	dir := filepath.Base(identity.Path)
	if !sameDirectory(filepath.Dir(identity.Path), e.worktreeRoot) {
		return WorktreeUncertain, "", "worktree is not directly under the managed root", nil
	}
	if identity.Provisioning {
		return WorktreeUncertain, "", "child worktree provisioning not confirmed", nil
	}
	owner = identity.Owner
	if owner == "" {
		owner = dir
		if owner != sessionID {
			other, err := e.recordedRuntime(ctx, owner)
			if errors.Is(err, session.ErrNotFound) {
				return WorktreeUncertain, "", "no session owns the directory", nil
			}
			if err != nil {
				return "", "", "", err
			}
			if other.Kind != RuntimeWorktree || !sameDirectory(other.Path, identity.Path) {
				return WorktreeUncertain, "", "the directory's session is not bound to it", nil
			}
		}
	}
	if owner != dir {
		return WorktreeUncertain, "", "the recorded owner does not match the directory", nil
	}
	if owner == sessionID {
		return WorktreeOwner, owner, "", nil
	}
	return WorktreeBorrower, owner, "", nil
}

// InspectSessionWorktree reads, without locks, what removing the session's worktree
// would affect.
func (e *Engine) InspectSessionWorktree(ctx context.Context, sessionID string) (WorktreeInspection, error) {
	identity, err := e.recordedRuntime(ctx, sessionID)
	if err != nil {
		return WorktreeInspection{}, err
	}
	return e.inspectWorktree(ctx, sessionID, identity)
}

func (e *Engine) inspectWorktree(ctx context.Context, sessionID string, identity SessionRuntime) (WorktreeInspection, error) {
	out := WorktreeInspection{SessionID: sessionID, RuntimeKind: string(RuntimeLocal)}
	if identity.Kind != RuntimeWorktree {
		return out, nil
	}
	out.RuntimeKind = string(RuntimeWorktree)
	out.Path, out.Branch = identity.Path, identity.Branch
	if identity.Provisioning {
		// A planned path and branch are not proof that they belong to this launch: nothing conventional may act on them.
		return markUncertain(out, "child worktree provisioning not confirmed"), nil
	}
	role, owner, reason, err := e.worktreeRole(ctx, sessionID, identity)
	if err != nil {
		return out, err
	}
	out.Role, out.Owner, out.Uncertain = role, owner, reason
	if role == WorktreeBorrower {
		return out, nil // a borrower never touches the disk
	}

	path := e.worktreeResourcePath(identity.Path)
	info, statErr := os.Lstat(path) // a link at the bound path is not the checkout (DT04-CR-19)
	switch {
	case statErr == nil && info.IsDir():
		out.Exists = true
	case statErr == nil:
		return markUncertain(out, "the bound path is not a directory"), nil
	case !errors.Is(statErr, os.ErrNotExist):
		return out, statErr
	}
	worktrees, err := e.repo.GitWorktrees(ctx)
	if err != nil {
		return out, err
	}
	var registered *repository.GitWorktree
	for i := range worktrees {
		if sameDirectory(worktrees[i].Path, path) {
			registered = &worktrees[i]
			break
		}
	}
	branchHead := ""
	if identity.Branch != "" {
		if branchHead, err = e.repo.GitBranchHead(ctx, identity.Branch); err != nil {
			return out, err
		}
	}
	out.BranchExists = branchHead != ""
	if out.TargetHead, err = e.repo.GitHead(ctx); err != nil {
		return out, err
	}

	if out.Exists {
		switch {
		case registered == nil:
			return markUncertain(out, "the directory is not a registered git worktree"), nil
		case registered.Detached || registered.Branch != identity.Branch:
			return markUncertain(out, fmt.Sprintf("the worktree is on %q, the binding names %q", describeBranch(*registered), identity.Branch)), nil
		}
		out.Registered = true
		out.Head = registered.Head
		worktreeRepo, err := repository.New(path)
		if err != nil {
			return out, err
		}
		status, err := worktreeRepo.GitWorktreeStatus(ctx)
		if err != nil {
			return out, err
		}
		out.DirtyFiles, out.StatusDigest = status.Files, status.Digest
		out.CheckoutIdentity, out.TreeWitness = status.RootIdentity, status.TreeWitness
		out.Unverifiable = status.Unverifiable
		out.IgnoredFiles, out.IgnoredTruncated = status.Ignored, status.IgnoredTruncated
	} else {
		out.Registered = registered != nil
		out.Head = branchHead
	}
	if role == WorktreeUncertain {
		return out, nil
	}
	if out.Head != "" {
		if out.UnappliedCommits, err = e.repo.GitUnappliedCommits(ctx, out.TargetHead, out.Head, ""); err != nil {
			return out, err
		}
	}
	return out, nil
}

func markUncertain(in WorktreeInspection, reason string) WorktreeInspection {
	in.Role, in.Owner, in.Uncertain = WorktreeUncertain, "", reason
	return in
}

func describeBranch(w repository.GitWorktree) string {
	if w.Detached || w.Branch == "" {
		return "detached HEAD"
	}
	return w.Branch
}

// cleanupPlan is the disk work a cleanup will do; it is decided before anything is
// written.
type cleanupPlan struct {
	remove, force, prune, deleteBranch bool
	recovered                          bool
	// expectBranchHead, when set, deletes the branch only while it still points at this commit.
	expectBranchHead string
	result           WorktreeCleanupResult
	// inspected is the state the plan was decided on; the quarantined checkout must still match it.
	inspected WorktreeInspection
}

func (p cleanupPlan) touchesDisk() bool { return p.remove || p.prune || p.deleteBranch }

func validateCleanupOptions(opts WorktreeCleanup) error {
	if opts.KeepBranch && opts.Discard != nil {
		return fmt.Errorf("%w: KeepBranch and Discard are mutually exclusive", ErrInvalidCleanupOptions)
	}
	if opts.Expect == nil {
		return nil
	}
	exp := opts.Expect
	if exp.RuntimeKind == "" && exp.Role == "" && exp.Path == "" && exp.Branch == "" &&
		exp.CheckoutIdentity == "" && exp.Head == "" && exp.StatusDigest == "" && exp.HasIgnored == nil {
		return fmt.Errorf("%w: Expect must specify at least one target precondition", ErrInvalidCleanupOptions)
	}
	if exp.RuntimeKind != "" && exp.RuntimeKind != string(RuntimeLocal) && exp.RuntimeKind != string(RuntimeWorktree) {
		return fmt.Errorf("%w: unsupported runtimeKind %q", ErrInvalidCleanupOptions, exp.RuntimeKind)
	}
	if exp.Role != "" && exp.Role != WorktreeOwner && exp.Role != WorktreeBorrower && exp.Role != WorktreeUncertain && exp.Role != "none" {
		return fmt.Errorf("%w: unsupported role %q", ErrInvalidCleanupOptions, exp.Role)
	}
	if opts.Discard != nil {
		if exp.Head != "" && exp.Head != opts.Discard.ExpectHead {
			return fmt.Errorf("%w: Expect.Head conflicts with Discard.ExpectHead", ErrInvalidCleanupOptions)
		}
		if exp.StatusDigest != "" && exp.StatusDigest != opts.Discard.ExpectStatusDigest {
			return fmt.Errorf("%w: Expect.StatusDigest conflicts with Discard.ExpectStatusDigest", ErrInvalidCleanupOptions)
		}
		if exp.RuntimeKind != "" && exp.RuntimeKind != string(RuntimeWorktree) {
			return fmt.Errorf("%w: Discard requires worktree runtimeKind", ErrInvalidCleanupOptions)
		}
		if exp.Role != "" && exp.Role != WorktreeOwner {
			return fmt.Errorf("%w: Discard requires owner role", ErrInvalidCleanupOptions)
		}
	}
	return nil
}

func expectNeedsBindable(exp *WorktreeExpectation) bool {
	if exp == nil {
		return false
	}
	return exp.Head != "" || exp.StatusDigest != "" || exp.CheckoutIdentity != "" || exp.HasIgnored != nil
}

func expectHasCompleteCheckoutWitness(in WorktreeInspection, exp *WorktreeExpectation) bool {
	if exp == nil {
		return false
	}
	if !in.Exists {
		return true
	}
	return exp.Head != "" && exp.StatusDigest != ""
}

func localExpectMatches(in WorktreeInspection, exp *WorktreeExpectation) bool {
	if exp.RuntimeKind != "" && exp.RuntimeKind != string(RuntimeLocal) {
		return false
	}
	if exp.Role != "" && exp.Role != "none" {
		return false
	}
	if exp.Path != "" || exp.Branch != "" || exp.CheckoutIdentity != "" || exp.Head != "" || exp.StatusDigest != "" || exp.HasIgnored != nil {
		return false
	}
	return exp.RuntimeKind == string(RuntimeLocal) || exp.Role == "none"
}

func borrowerExpectMatches(in WorktreeInspection, exp *WorktreeExpectation) bool {
	if exp.Role != WorktreeBorrower {
		return false
	}
	if exp.RuntimeKind != "" && exp.RuntimeKind != string(RuntimeWorktree) {
		return false
	}
	if exp.Path != "" && (in.Path == "" || !sameDirectory(exp.Path, in.Path)) {
		return false
	}
	if exp.Branch != "" && exp.Branch != in.Branch {
		return false
	}
	if exp.CheckoutIdentity != "" || exp.Head != "" || exp.StatusDigest != "" || exp.HasIgnored != nil {
		return false
	}
	return true
}

func uncertainExpectMatches(in WorktreeInspection, exp *WorktreeExpectation) bool {
	if exp.Role != WorktreeUncertain {
		return false
	}
	if exp.RuntimeKind != "" && exp.RuntimeKind != string(RuntimeWorktree) {
		return false
	}
	if exp.Path != "" && (in.Path == "" || !sameDirectory(exp.Path, in.Path)) {
		return false
	}
	if exp.Branch != "" && exp.Branch != in.Branch {
		return false
	}
	if exp.CheckoutIdentity != "" && (in.CheckoutIdentity == "" || exp.CheckoutIdentity != in.CheckoutIdentity) {
		return false
	}
	if exp.Head != "" && exp.Head != in.Head {
		return false
	}
	if exp.StatusDigest != "" && exp.StatusDigest != in.StatusDigest {
		return false
	}
	if exp.HasIgnored != nil {
		if !in.Exists {
			return false
		}
		if (len(in.IgnoredFiles) > 0 || in.IgnoredTruncated) != *exp.HasIgnored {
			return false
		}
	}
	return true
}

func ownerExpectMatches(in WorktreeInspection, exp *WorktreeExpectation) bool {
	if exp.RuntimeKind != "" && exp.RuntimeKind != in.effectiveRuntimeKind() {
		return false
	}
	if exp.Role != "" && exp.Role != WorktreeOwner {
		return false
	}
	if exp.Path != "" && (in.Path == "" || !sameDirectory(exp.Path, in.Path)) {
		return false
	}
	if exp.Branch != "" && exp.Branch != in.Branch {
		return false
	}
	if exp.CheckoutIdentity != "" && (in.CheckoutIdentity == "" || exp.CheckoutIdentity != in.CheckoutIdentity) {
		return false
	}
	if exp.Head != "" && exp.Head != in.Head {
		return false
	}
	if exp.StatusDigest != "" && exp.StatusDigest != in.StatusDigest {
		return false
	}
	if exp.HasIgnored != nil {
		hasIgnored := len(in.IgnoredFiles) > 0 || in.IgnoredTruncated
		if !in.Exists {
			if *exp.HasIgnored {
				return false
			}
		} else if hasIgnored != *exp.HasIgnored {
			return false
		}
	}
	return true
}

func inspectionDrifted(before, after WorktreeInspection) bool {
	return before.effectiveRuntimeKind() != after.effectiveRuntimeKind() ||
		before.Role != after.Role ||
		before.Path != after.Path ||
		before.Branch != after.Branch ||
		before.Exists != after.Exists ||
		before.BranchExists != after.BranchExists ||
		before.CheckoutIdentity != after.CheckoutIdentity ||
		before.Head != after.Head ||
		before.StatusDigest != after.StatusDigest ||
		before.Unverifiable != after.Unverifiable ||
		before.IgnoredTruncated != after.IgnoredTruncated
}

// planCleanup applies the ADR-0005 §5 matrix to an inspection taken under the
// exclusive lease.
func planCleanup(in WorktreeInspection, opts WorktreeCleanup) (cleanupPlan, error) {
	if err := validateCleanupOptions(opts); err != nil {
		return cleanupPlan{}, err
	}
	plan := cleanupPlan{inspected: in, result: WorktreeCleanupResult{Path: in.Path, Branch: in.Branch}}
	refuse := func(err error) (cleanupPlan, error) {
		return cleanupPlan{}, &WorktreeRefusal{Err: err, Inspection: in}
	}
	switch in.Role {
	case "":
		if opts.Discard != nil {
			// A confirmation was given for an owner checkout this session no longer has; it completes nothing.
			return refuse(ErrWorktreeChanged)
		}
		if opts.Expect != nil && !localExpectMatches(in, opts.Expect) {
			return refuse(ErrWorktreeChanged)
		}
		plan.result.Action = "none"
		return plan, nil
	case WorktreeBorrower:
		if opts.Discard != nil {
			return refuse(ErrWorktreeBorrowed)
		}
		if opts.Expect != nil && !borrowerExpectMatches(in, opts.Expect) {
			return refuse(ErrWorktreeChanged)
		}
		plan.result.Action = "unbound"
		return plan, nil
	case WorktreeUncertain:
		if opts.Expect != nil && !uncertainExpectMatches(in, opts.Expect) {
			return refuse(ErrWorktreeChanged)
		}
		if !opts.KeepBranch {
			return refuse(ErrWorktreeOwnership)
		}
		plan.result.Action = "retained"
		plan.result.BranchKept = in.BranchExists
		return plan, nil
	}

	plan.result.Action = "removed"
	plan.remove, plan.prune = in.Exists, !in.Exists
	// A confirmation binds a checkout only through a complete inspection of it.
	bindable := !in.Exists || (in.Unverifiable == "" && !in.IgnoredTruncated)
	hasIgnored := len(in.IgnoredFiles) > 0 || in.IgnoredTruncated
	switch {
	case opts.Discard != nil:
		if !bindable {
			return refuse(ErrWorktreeUnbindable)
		}
		if opts.Discard.ExpectHead != in.Head || opts.Discard.ExpectStatusDigest != in.StatusDigest {
			return refuse(ErrDiscardStale)
		}
		if opts.Expect != nil && !ownerExpectMatches(in, opts.Expect) {
			return refuse(ErrDiscardStale)
		}
		plan.force = in.Exists
		plan.deleteBranch = in.BranchExists
		plan.result.Discarded = true
		plan.result.Commits = in.UnappliedCommits
	default:
		if opts.Expect != nil {
			if in.Exists && expectNeedsBindable(opts.Expect) && !bindable {
				return refuse(ErrWorktreeUnbindable)
			}
			if !ownerExpectMatches(in, opts.Expect) {
				return refuse(ErrWorktreeChanged)
			}
		}
		switch {
		case len(in.DirtyFiles) > 0:
			return refuse(ErrWorktreeDirty)
		case len(in.UnappliedCommits) > 0 && !opts.KeepBranch:
			return refuse(ErrWorktreeUnapplied)
		case hasIgnored && (!opts.KeepBranch || !expectHasCompleteCheckoutWitness(in, opts.Expect)):
			// git worktree remove deletes ignored files although git reports the tree clean. Only a confirmation bound
			// to the inspected entries (KeepBranch with complete Expect, or Discard) deletes them (DT04-CR-19).
			return refuse(ErrWorktreeIgnored)
		case opts.KeepBranch:
			plan.result.BranchKept = in.BranchExists
			plan.result.Commits = in.UnappliedCommits
		default:
			plan.deleteBranch = in.BranchExists
		}
	}
	if plan.deleteBranch {
		// Only the inspected tip is deleted; a commit that lands later keeps the branch.
		plan.expectBranchHead = in.Head
	}
	if plan.remove {
		plan.result.IgnoredFiles = in.IgnoredFiles
	}
	return plan, nil
}

// executeCleanup does a plan's disk work. Each step is safe to repeat: a failure
// leaves the binding in place, and a retry inspects the directory as missing.
func (e *Engine) executeCleanup(ctx context.Context, plan *cleanupPlan) error {
	if !plan.touchesDisk() {
		return nil
	}
	if err := e.validateManagedWorktreePath(plan.result.Path); err != nil {
		return wrapPreflightError(err)
	}
	path := e.worktreeResourcePath(plan.result.Path)
	if plan.remove {
		if err := e.checkVaultNoReplaceSupport(path); err != nil {
			if errors.Is(err, ErrQuarantineRestoreUnsupported) || errors.Is(err, ErrQuarantineRestoreConflict) {
				return wrapPreflightError(&WorktreeRefusal{Err: err, Inspection: plan.inspected})
			}
			return wrapPreflightError(err)
		}
	}
	e.stopLSPWorkspace(ctx, path)
	if e.mcpRegistry != nil {
		e.mcpRegistry.StopWorkspace(ctx, path)
	}
	if e.testHookAfterStopServices != nil {
		e.testHookAfterStopServices(path)
	}
	if err := ctx.Err(); err != nil {
		return &CleanupEffectError{Stage: DeleteStageExecuteCleanup, SideEffectStarted: true, Err: err}
	}
	if plan.remove {
		ignored, quarantineID, err := e.removeQuarantined(ctx, path, plan)
		if err != nil {
			if quarantineID != "" {
				plan.result.DirectoryRemoved = true
				plan.result.IgnoredFiles = ignored
				plan.result.Quarantined = true
				plan.result.QuarantineID = quarantineID
				return &CleanupEffectError{
					Stage:             DeleteStageExecuteCleanup,
					SideEffectStarted: true,
					DirectoryRemoved:  true,
					Quarantined:       true,
					Err:               err,
				}
			}
			return &CleanupEffectError{
				Stage:             DeleteStageExecuteCleanup,
				SideEffectStarted: true,
				QuarantineKept:    errors.Is(err, ErrWorktreeOwnership),
				Err:               err,
			}
		}
		plan.result.DirectoryRemoved = true
		plan.result.IgnoredFiles = ignored
		plan.result.Quarantined = quarantineID != ""
		plan.result.QuarantineID = quarantineID
	}
	if plan.prune {
		if err := e.repo.GitPruneWorktreesNow(ctx); err != nil {
			return &CleanupEffectError{
				Stage:             DeleteStageExecuteCleanup,
				SideEffectStarted: true,
				DirectoryRemoved:  plan.result.DirectoryRemoved,
				Quarantined:       plan.result.Quarantined,
				Err:               err,
			}
		}
	}
	if plan.deleteBranch {
		if err := e.checkBranchNotCheckedOut(ctx, plan.result.Branch); err != nil {
			return &CleanupEffectError{
				Stage:             DeleteStageExecuteCleanup,
				SideEffectStarted: true,
				DirectoryRemoved:  plan.result.DirectoryRemoved,
				Quarantined:       plan.result.Quarantined,
				Err:               err,
			}
		}
		if err := e.repo.GitDeleteBranchAt(ctx, plan.result.Branch, plan.expectBranchHead); err != nil {
			return &CleanupEffectError{
				Stage:             DeleteStageExecuteCleanup,
				SideEffectStarted: true,
				DirectoryRemoved:  plan.result.DirectoryRemoved,
				Quarantined:       plan.result.Quarantined,
				Err:               err,
			}
		}
		plan.result.BranchDeleted = true
	}
	return nil
}

// worktreeLeaseID names the lease of the worktree at path: one lock file per
// worktree directory, beside the run locks.
func worktreeLeaseID(path string) string { return "wt_" + filepath.Base(path) }

// acquireWorktreeLease takes the worktree's lease without blocking: shared for a
// run or a host operation that writes in the worktree, exclusive for remove,
// discard and apply. A held lease → ErrWorktreeBusy.
func (e *Engine) acquireWorktreeLease(path string, exclusive bool) (*runlock.Lock, error) {
	acquire := runlock.TryAcquireShared
	if exclusive {
		acquire = runlock.TryAcquire
	}
	lease, err := acquire(e.runDir(), worktreeLeaseID(path))
	if errors.Is(err, runlock.ErrHeld) {
		return nil, ErrWorktreeBusy
	}
	return lease, err
}

// leaseWorkspace returns the session's workspace held for use. For a worktree that
// is a shared lease, taken before the binding and directory are checked, so the
// directory cannot be removed while the caller uses it. The caller releases the
// lease (nil for the main workspace).
func (e *Engine) leaseWorkspace(ctx context.Context, sessionID string) (string, *runlock.Lock, error) {
	return e.leaseWorkspaceMode(ctx, sessionID, false)
}

func (e *Engine) leaseWorkspaceMode(ctx context.Context, sessionID string, exclusive bool) (string, *runlock.Lock, error) {
	identity, err := e.SessionRuntime(ctx, sessionID)
	if err != nil {
		return "", nil, err
	}
	if identity.Kind != RuntimeWorktree {
		return e.workspace, nil, nil
	}
	lease, err := e.acquireWorktreeLease(identity.Path, exclusive)
	if err != nil {
		return "", nil, err
	}
	workspace, err := e.agentWorkspace(ctx, sessionID)
	if err == nil && !sameDirectory(workspace, identity.Path) {
		err = fmt.Errorf("%w: the binding changed while the lease was taken", ErrWorktreeBusy)
	}
	if err != nil {
		_ = lease.Release()
		return "", nil, err
	}
	return workspace, lease, nil
}

// cleanupOwnedWorktree inspects and plans under the owner's exclusive lease. A delete wraps the disk
// step so it can authorize under the final Host guard before any request-triggered recovery move,
// drain jobs, and commit the privacy fence after it, without dropping the lease.
// The caller holds the session's run lock and releases the returned lease after its database work.
func (e *Engine) cleanupOwnedWorktree(ctx context.Context, sessionID string, opts WorktreeCleanup, apply func(prepare func(context.Context) error, worktree func(context.Context) error) error, receipt *provisionReceipt) (cleanupPlan, *runlock.Lock, error) {
	identity, err := e.recordedRuntime(ctx, sessionID)
	if err != nil {
		return cleanupPlan{}, nil, wrapPreflightError(err)
	}
	if receipt != nil {
		identity, err = receipt.rollbackBinding(sessionID, identity)
		if err != nil {
			return cleanupPlan{}, nil, wrapPreflightError(err)
		}
	}
	var lease *runlock.Lock
	if identity.Kind == RuntimeWorktree {
		role, _, _, err := e.worktreeRole(ctx, sessionID, identity)
		if err != nil {
			return cleanupPlan{}, nil, wrapPreflightError(err)
		}
		if role == WorktreeOwner {
			if lease, err = e.acquireWorktreeLease(identity.Path, true); err != nil {
				return cleanupPlan{}, nil, wrapPreflightError(err)
			}
		}
	}
	// recovered: this request itself moved (or attempted to move) an interrupted cleanup's checkout back to its
	// bound path. That is a filesystem effect, so no later refusal of the same request can ever be classified
	// as provably pre-effect.
	recovered := false
	preflight := func(err error) error {
		if !recovered {
			return wrapPreflightError(err)
		}
		return markCleanupSideEffect(err, DeleteStagePreflight)
	}
	fail := func(err error) (cleanupPlan, *runlock.Lock, error) {
		_ = lease.Release()
		return cleanupPlan{}, nil, err
	}

	// Read-only check under the exclusive lease for any interrupted quarantine recovery owed to this worktree.
	// Principle D5: never execute request-triggered recovery moves before the final Host authorization guard.
	pendingRecovery := false
	if lease != nil {
		pendingRecovery, err = e.hasPendingQuarantineRecovery(ctx, identity.Path)
		if err != nil {
			return fail(wrapPreflightError(err))
		}
	}

	// With a receipt, an inspection must still show the checkout this invocation created: the same registration, branch
	// and head, clean and unignored, or the compensation is refused.
	inspect := func(ctx context.Context) (WorktreeInspection, error) {
		in, err := e.inspectWorktree(ctx, sessionID, identity)
		if err != nil || receipt == nil || !receipt.attempted {
			return in, err
		}
		if in.Role != WorktreeOwner || !in.Exists || !in.Registered || !in.BranchExists || in.Head != receipt.created.Head || in.IgnoredTruncated {
			return in, ErrWorktreeOwnership
		}
		head, err := e.repo.GitBranchHead(ctx, identity.Branch)
		if err != nil {
			return in, err
		}
		if head != in.Head {
			return in, ErrWorktreeOwnership
		}
		return in, nil
	}

	var inspection WorktreeInspection
	var plan cleanupPlan
	if !pendingRecovery {
		inspection, err = inspect(ctx)
		if err != nil {
			return fail(wrapPreflightError(err))
		}
		plan, err = planCleanup(inspection, opts)
		if err != nil {
			return fail(wrapPreflightError(err))
		}
	}

	// prepare runs strictly inside the final Host authorization boundary (when apply != nil). If an interrupted
	// cleanup left this worktree quarantined, recovery, inspection, and planning happen only after authorization.
	prepare := func(ctx context.Context) error {
		if !pendingRecovery {
			return nil
		}
		moved, err := e.recoverQuarantine(ctx, identity.Path)
		if moved {
			recovered = true
		}
		if err != nil {
			recovered = true
			return &CleanupEffectError{
				Stage:             DeleteStagePreflight,
				SideEffectStarted: true,
				QuarantineKept:    errors.Is(err, ErrWorktreeOwnership),
				Err:               err,
			}
		}
		inspection, err = inspect(ctx)
		if err != nil {
			return preflight(err)
		}
		plan, err = planCleanup(inspection, opts)
		if err != nil {
			return preflight(err)
		}
		return nil
	}

	worktree := func(ctx context.Context) error {
		if lease != nil && plan.touchesDisk() {
			if err := e.checkWorkspaceJobs(ctx, identity.Path); err != nil {
				return &CleanupEffectError{Stage: DeleteStageReplan, SideEffectStarted: recovered, Err: err}
			}
			if apply != nil {
				// A job's last write can land during the drain. Replan under the same lease so a
				// cleanup authorized against the old state cannot destroy that write.
				reinspected, err := inspect(ctx)
				if err != nil {
					return &CleanupEffectError{Stage: DeleteStageReplan, SideEffectStarted: recovered, Err: err}
				}
				replan, err := planCleanup(reinspected, opts)
				if err != nil {
					return &CleanupEffectError{Stage: DeleteStageReplan, SideEffectStarted: recovered, Err: err}
				}
				if inspectionDrifted(inspection, reinspected) {
					stale := ErrWorktreeChanged
					if opts.Discard != nil {
						stale = ErrDiscardStale
					}
					return &CleanupEffectError{
						Stage:             DeleteStageReplan,
						SideEffectStarted: recovered,
						Err:               &WorktreeRefusal{Err: stale, Inspection: reinspected},
					}
				}
				plan = replan
			}
		}
		if receipt != nil && receipt.attempted {
			plan.expectBranchHead = receipt.created.Head
		}
		err := e.executeCleanup(ctx, &plan)
		if err != nil && recovered {
			return markCleanupSideEffect(err, DeleteStageExecuteCleanup)
		}
		return err
	}
	if apply != nil {
		err = apply(prepare, worktree)
	} else {
		if err = prepare(ctx); err == nil {
			err = worktree(ctx)
		}
	}
	if err != nil {
		// Unidirectional side-effect retention: once recovery or disk work occurred in this request, no error
		// path (including preflight, replan, or privacy fence wrappers) may ever report SideEffectStarted=false.
		var ce *CleanupEffectError
		if errors.As(err, &ce) && ce != nil {
			if recovered {
				ce.SideEffectStarted = true
			}
			if ce.Stage == DeleteStagePrivacyFence && (recovered || plan.touchesDisk() || plan.result.DirectoryRemoved || plan.result.BranchDeleted) {
				ce.SideEffectStarted = true
				ce.DirectoryRemoved = ce.DirectoryRemoved || plan.result.DirectoryRemoved
				ce.Quarantined = ce.Quarantined || plan.result.Quarantined
			}
		} else if recovered {
			err = markCleanupSideEffect(err, DeleteStagePreflight)
		}
		return fail(err)
	}
	plan.recovered = recovered
	return plan, lease, nil
}

// checkWorkspaceJobs refuses a worktree that a queued or running job uses: its files are in use by a process.
func (e *Engine) checkWorkspaceJobs(ctx context.Context, path string) error {
	name := filepath.Base(path)
	busy, err := e.store.WorkspaceHasActiveJob(ctx, func(workspace string) bool {
		return filepath.Base(workspace) == name && sameDirectory(filepath.Dir(workspace), e.worktreeRoot)
	})
	if err != nil {
		return err
	}
	if busy {
		return fmt.Errorf("%w: queued or running job uses this worktree", ErrWorktreeBusy)
	}
	return nil
}

// RemoveSessionWorktree unbinds the session from its worktree and, for the owner,
// removes it under the ADR-0005 §5 matrix. It takes the session's run lock
// (ErrRunHeld) and, for an owner, the worktree's exclusive lease (ErrWorktreeBusy).
func (e *Engine) RemoveSessionWorktree(ctx context.Context, sessionID string, opts WorktreeCleanup) (WorktreeCleanupResult, error) {
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		return WorktreeCleanupResult{}, wrapPreflightError(err)
	}
	defer lock.Release()
	// A pending reservation is not a worktree the caller can unbind: it is refused whatever the cleanup options say.
	if _, err := e.SessionRuntime(ctx, sessionID); err != nil {
		return WorktreeCleanupResult{}, wrapPreflightError(err)
	}
	plan, lease, err := e.cleanupOwnedWorktree(ctx, sessionID, opts, nil, nil)
	if err != nil {
		return WorktreeCleanupResult{}, err
	}
	defer lease.Release()
	if plan.result.Action == "none" {
		return plan.result, nil
	}
	if err := e.store.RemoveCoreMetadataKey(ctx, sessionID, session.MetadataKeyRuntime); err != nil {
		return plan.result, &CleanupEffectError{
			Stage:             DeleteStageExecuteCleanup,
			SideEffectStarted: plan.recovered || plan.touchesDisk(),
			DirectoryRemoved:  plan.result.DirectoryRemoved,
			Quarantined:       plan.result.Quarantined,
			Err:               err,
		}
	}
	e.events.publish("worktree.removed", sessionID, cleanupEventData(plan.result))
	_ = e.store.Journal(ctx, "worktree.removed", map[string]any{"sessionId": sessionID, "result": plan.result})
	return plan.result, nil
}

// DeleteSession deletes a session and its temporary descendants as a privacy deletion (DATA_AND_FAILURES
// §6 N7, plan T3-S4), and cleans up its worktree under the ADR-0005 §5 matrix. Locks, then preflight,
// then the worktree: a failure there leaves the session in place and a retry converges (ADR-0005 §7).
// Then one transaction commits the deletion's fences - from then on no run, read or edge uses the
// session's content, and every session that read it is fenced as by RevokeSource - and short batches
// remove every local copy of the content (session.PurgeStep). A deletion interrupted after its fences
// (a crash, a cancelled ctx, an error) is cleanup_pending: the next DeleteSession of the session, or
// the next Open, resumes it; the content is never used again in between. While another caller holds
// one of its sessions the call fails with ErrRunHeld, and while another reader keeps the WAL from
// being truncated it fails with ErrDeletionPending; either way the deletion stays pending. A nil error
// means every local copy in the database files is gone.
func (e *Engine) DeleteSession(ctx context.Context, sessionID string, opts WorktreeCleanup) (DeleteSessionResult, error) {
	return e.deleteSession(ctx, sessionID, opts, false, nil, nil)
}

// DeleteHostSession keeps the job stops, worktree cleanup and privacy fence in flight under the
// captured grant. Once the fence commits, erasing the fenced content is Core's durable responsibility.
func (e *Engine) DeleteHostSession(ctx context.Context, sessionID string, opts WorktreeCleanup, guard func(context.Context, func() error) error) (DeleteSessionResult, error) {
	return e.deleteSession(ctx, sessionID, opts, false, nil, guard)
}

// Limit one admitted Host attempt, not the lifetime of a pending deletion. In-flight admission does
// not hold the grant mutex while waiting for jobs, Git, or SQLite. Core's own deletion is unchanged.
func runDeleteEffect(ctx context.Context, guard func(context.Context, func() error) error, effect func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if guard == nil {
		return effect(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return guard(ctx, func() error { return effect(ctx) })
}

func (e *Engine) deleteSession(ctx context.Context, sessionID string, opts WorktreeCleanup, unstartedOnly bool, receipt *provisionReceipt, guard func(context.Context, func() error) error) (DeleteSessionResult, error) {
	if receipt != nil && !unstartedOnly {
		return DeleteSessionResult{}, wrapPreflightError(ErrWorktreeOwnership)
	}
	// A pending deletion is resumed first: its last batches remove the session rows, so the root may
	// be gone while the file still owes its rebuild.
	pending, err := e.store.PendingPrivacyDeletion(ctx, sessionID)
	if err != nil {
		return DeleteSessionResult{}, wrapPreflightError(err)
	}
	if pending != nil {
		if err := e.resumeDeletion(ctx, *pending, guard); err != nil {
			return DeleteSessionResult{}, &CleanupEffectError{
				Stage:             DeleteStagePurge,
				SideEffectStarted: true,
				PrivacyFenced:     true,
				Err:               err,
			}
		}
		result := DeleteSessionResult{SessionID: sessionID, Worktree: WorktreeCleanupResult{Action: "none"}, DeletedChildren: pending.IDs[1:]}
		_ = e.store.Journal(ctx, "session.delete", map[string]any{"sessionId": sessionID, "deletedChildren": result.DeletedChildren})
		return result, nil
	}
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		return DeleteSessionResult{}, wrapPreflightError(err)
	}
	locks := []*runlock.Lock{lock}
	releaseAll := func() error {
		var errs []error
		for _, held := range locks {
			errs = append(errs, held.Release())
		}
		return errors.Join(errs...)
	}
	if unstartedOnly {
		if err := e.store.CheckUnstartedSession(ctx, sessionID); err != nil {
			return DeleteSessionResult{}, errors.Join(wrapPreflightError(err), releaseAll())
		}
	}
	children, childLocks, dependents, err := e.temporaryDescendants(ctx, sessionID)
	locks = append(locks, childLocks...)
	if err != nil {
		return DeleteSessionResult{}, errors.Join(wrapPreflightError(err), releaseAll())
	}
	if len(dependents) > 0 {
		return DeleteSessionResult{}, errors.Join(wrapPreflightError(&DependentsError{SessionID: sessionID, Dependents: dependents}), releaseAll())
	}
	ids := append([]string{sessionID}, children...)
	var deletion session.PrivacyDeletion
	plan, lease, err := e.cleanupOwnedWorktree(ctx, sessionID, opts, func(prepare func(context.Context) error, worktree func(context.Context) error) error {
		effectEntered := false
		err := runDeleteEffect(ctx, guard, func(ctx context.Context) error {
			effectEntered = true
			// Principle D5: request-triggered quarantine recovery (and any deferred inspection/planning)
			// runs strictly inside the final Host authorization boundary before job drain or removal.
			if err := prepare(ctx); err != nil {
				return err
			}
			// The session's background jobs end before its worktree or content goes (ADR-0019 §3).
			var stopErr error
			cancelledJobs := 0
			if e.jobs != nil {
				for _, id := range ids {
					n, err := e.jobs.CancelSession(ctx, id)
					cancelledJobs += n
					if err != nil {
						stopErr = errors.Join(stopErr, err)
					}
				}
			}
			if stopErr != nil {
				return &CleanupEffectError{Stage: DeleteStageJobDrain, SideEffectStarted: true, Err: stopErr}
			}
			if err := worktree(ctx); err != nil {
				if cancelledJobs > 0 {
					return markCleanupSideEffect(err, DeleteStageReplan)
				}
				return err
			}
			var err error
			deletion, _, err = e.store.BeginPrivacyDeletion(ctx, ids)
			if err != nil {
				return &CleanupEffectError{
					Stage:             DeleteStagePrivacyFence,
					SideEffectStarted: cancelledJobs > 0,
					Err:               err,
				}
			}
			return nil
		})
		if err != nil && !effectEntered {
			return wrapPreflightError(err)
		}
		return err
	}, receipt)
	if err != nil {
		return DeleteSessionResult{}, errors.Join(err, releaseAll())
	}
	// The committed cleanup_pending fence owns the rest. A cancellation or failure must leave it
	// recoverable by Core Open regardless of the Host grant that originally admitted the delete.
	err = e.purgeDeletion(ctx, deletion)
	if err != nil {
		err = &CleanupEffectError{
			Stage:             DeleteStagePurge,
			SideEffectStarted: true,
			DirectoryRemoved:  plan.result.DirectoryRemoved,
			Quarantined:       plan.result.Quarantined,
			PrivacyFenced:     true,
			Err:               err,
		}
	}
	err = errors.Join(err, lease.Release(), releaseAll())
	if err != nil {
		return DeleteSessionResult{}, err
	}
	// Finalizing a settled purge is Core bookkeeping, not a new Host-authorized deletion.
	e.removeRunLocks(ids)
	if plan.result.DirectoryRemoved || (plan.prune && plan.result.Action == "removed") {
		_ = runlock.Remove(e.runDir(), worktreeLeaseID(plan.result.Path))
	}
	result := DeleteSessionResult{SessionID: sessionID, Worktree: plan.result, DeletedChildren: children}
	_ = e.store.Journal(ctx, "session.delete", map[string]any{"sessionId": sessionID, "worktree": plan.result, "deletedChildren": children})
	return result, nil
}

// Removal goes through a two-phase recoverable quarantine vault (DT04-CR-19).
//  1. The checkout is moved to a fresh quarantine name beside it; from then on a writer resolving
//     the bound path no longer reaches it.
//  2. verifyQuarantine proves the checkout still matches the plan's HEAD, StatusDigest, and identity.
//  3. Instead of unlinking immediately (which would destroy late writes from an external process
//     already holding an open FD or cwd inside the checkout), the checkout is atomically renamed
//     into the bounded recoverable quarantine vault (.lc-quarantine-vault) and its standalone tree
//     witness is verified after the move. Any late write before commit rolls back to the bound path;
//     any late write after detach lands intact in the vault, marks the entry drifted, and is never
//     auto-deleted by safe GC.
const quarantinePrefix = ".lc-quarantine-"

// testHookQuarantined, when set, runs after the checkout moved to its quarantine and before it is verified.
var testHookQuarantined func(path, quarantine string)

func quarantinePath(path string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), quarantinePrefix+filepath.Base(path)+"-"+hex.EncodeToString(b[:])), nil
}

// isQuarantineOf reports whether name is a quarantine name quarantinePath gives path.
func isQuarantineOf(name, path string) bool {
	suffix, ok := strings.CutPrefix(name, quarantinePrefix+filepath.Base(path)+"-")
	if !ok || len(suffix) != 16 {
		return false
	}
	_, err := hex.DecodeString(suffix)
	return err == nil
}

// removeQuarantined detaches the checkout at path into the recoverable quarantine vault as plan
// decided and returns the ignored entries removed with the checkout plus the vault entry ID.
func (e *Engine) removeQuarantined(ctx context.Context, path string, plan *cleanupPlan) ([]string, string, error) {
	quarantine, err := quarantinePath(path)
	if err != nil {
		return nil, "", err
	}
	if err := e.repo.GitMoveWorktree(ctx, path, quarantine); err != nil {
		return nil, "", fmt.Errorf("quarantine the worktree before removal: %w", err)
	}
	if testHookQuarantined != nil {
		testHookQuarantined(path, quarantine)
	}
	restore := func(cause error) error {
		if _, statErr := os.Lstat(quarantine); errors.Is(statErr, os.ErrNotExist) {
			return cause
		}
		if err := e.moveBack(context.WithoutCancel(ctx), quarantine, path); err != nil {
			return errors.Join(cause, err)
		}
		return cause
	}
	status, err := e.verifyQuarantine(ctx, quarantine, plan)
	if err != nil {
		return nil, "", restore(err)
	}
	entryID, err := e.stageAndCommitToVault(ctx, path, quarantine, plan, status)
	if err != nil {
		return nil, "", restore(err)
	}
	if err := e.repo.GitPruneWorktreesNow(ctx); err != nil {
		return status.Ignored, entryID, err
	}
	return status.Ignored, entryID, nil
}

// verifyQuarantine proves the quarantined checkout is the one the plan was decided on.
func (e *Engine) verifyQuarantine(ctx context.Context, quarantine string, plan *cleanupPlan) (repository.WorktreeStatus, error) {
	repo, err := repository.New(quarantine)
	if err != nil {
		return repository.WorktreeStatus{}, err
	}
	status, err := repo.GitWorktreeStatus(ctx)
	if err != nil {
		return status, err
	}
	head, err := repo.GitHead(ctx)
	if err != nil {
		return status, err
	}
	in := plan.inspected
	if head == in.Head && status.Digest == in.StatusDigest && status.Unverifiable == in.Unverifiable &&
		status.IgnoredTruncated == in.IgnoredTruncated && status.RootIdentity == in.CheckoutIdentity {
		return status, nil
	}
	changed := in
	changed.Head, changed.StatusDigest, changed.Unverifiable = head, status.Digest, status.Unverifiable
	changed.CheckoutIdentity, changed.TreeWitness = status.RootIdentity, status.TreeWitness
	changed.DirtyFiles, changed.IgnoredFiles, changed.IgnoredTruncated = status.Files, status.Ignored, status.IgnoredTruncated
	stale := ErrWorktreeChanged
	if plan.result.Discarded {
		stale = ErrDiscardStale
	}
	return status, &WorktreeRefusal{Err: stale, Inspection: changed}
}

// moveBack returns a quarantined checkout to its bound path. A path that was recreated meanwhile is never replaced or
// nested into (GitMoveWorktree refuses an existing destination): the checkout stays in quarantine, and the binding then
// inspects as uncertain until someone resolves it.
func (e *Engine) moveBack(ctx context.Context, quarantine, path string) error {
	if err := e.repo.GitMoveWorktree(ctx, quarantine, path); err != nil {
		return fmt.Errorf("%w: the checkout was kept at %s: %v", ErrWorktreeOwnership, quarantine, err)
	}
	return nil
}

// hasPendingQuarantineRecovery reports read-only whether an interrupted removal left a checkout for bound in
// vault staging or a sibling quarantine directory. It performs zero filesystem mutations.
func (e *Engine) hasPendingQuarantineRecovery(ctx context.Context, bound string) (bool, error) {
	path := e.worktreeResourcePath(bound)
	staged, err := e.hasPendingStagedVaultEntry(ctx, path)
	if err != nil || staged {
		return staged, err
	}
	worktrees, err := e.repo.GitWorktrees(ctx)
	if err != nil {
		return false, err
	}
	for _, w := range worktrees {
		if !isQuarantineOf(filepath.Base(w.Path), path) || !sameDirectory(filepath.Dir(w.Path), e.worktreeRoot) {
			continue
		}
		if info, err := os.Lstat(w.Path); err == nil && info.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

// recoverQuarantine returns a checkout an interrupted removal left in quarantine and reports whether it moved one.
// The caller holds the worktree's exclusive lease, so no cleanup of this checkout is in flight.
func (e *Engine) recoverQuarantine(ctx context.Context, bound string) (bool, error) {
	path := e.worktreeResourcePath(bound)
	moved, err := e.recoverStagedVaultEntries(ctx, path)
	if err != nil {
		return moved, err
	}
	worktrees, err := e.repo.GitWorktrees(ctx)
	if err != nil {
		return moved, err
	}
	for _, w := range worktrees {
		if !isQuarantineOf(filepath.Base(w.Path), path) || !sameDirectory(filepath.Dir(w.Path), e.worktreeRoot) {
			continue
		}
		if info, err := os.Lstat(w.Path); err != nil || !info.IsDir() {
			continue // a removed quarantine's registration; prune drops it
		}
		if err := e.moveBack(ctx, w.Path, path); err != nil {
			return moved, err
		}
		moved = true
	}
	return moved, nil
}

// checkBranchNotCheckedOut refuses to delete a branch another registered worktree has checked out: deleting the ref
// under it would leave that checkout on a dangling HEAD.
func (e *Engine) checkBranchNotCheckedOut(ctx context.Context, branch string) error {
	worktrees, err := e.repo.GitWorktrees(ctx)
	if err != nil {
		return err
	}
	for _, w := range worktrees {
		if !w.Detached && w.Branch == branch {
			return fmt.Errorf("%w: branch %q is checked out in %s", ErrWorktreeBusy, branch, w.Path)
		}
	}
	return nil
}

// testHookPurgeStep, when set, runs after each committed PurgeStep (tests kill the process there).
var testHookPurgeStep func()

// ErrDeletionPending is returned by DeleteSession when the deletion is committed and its rows are gone
// but the cleanup could not finish - another reader keeps the WAL from being truncated, so the content
// may still be at rest in the database files. The session is fenced and never used again; the next
// DeleteSession of the session or the next Open finishes the cleanup. It is not a success.
var ErrDeletionPending = session.ErrCleanupPending

// purgeDeletion runs the cleanup of a committed deletion to its end: every batch, the rebuild and the
// WAL truncation (session.PurgeStep). The checkpoint marker is owed before the first batch, so an Open
// after a crash also retries the truncation. A reader that blocks the truncation ends it with
// ErrDeletionPending and the deletion stays cleanup_pending. The caller holds the run locks of d.IDs;
// this function also stops and locks every derived maintainer before erasing its content.
// The output files of the jobs whose rows it purged are removed when it returns, however it ends; a
// failure there is logged and leaves them to the next resume or sweep, never undoes the deletion.
func (e *Engine) purgeDeletion(ctx context.Context, d session.PrivacyDeletion) (err error) {
	for _, id := range d.IDs {
		if err := e.cancelRuns(ctx, func(owner string) bool { return owner == id }); err != nil {
			return err
		}
		if err := e.forgetEvalOwner(ctx, id); err != nil {
			return err
		}
	}
	// A fenced run can still be finishing its last step. Cancellation alone is
	// insufficient across Engines: hold the same on-disk lock as RunAgent until
	// both the rows and WAL have been cleaned. A remote owner leaves this pending.
	for _, id := range d.Derived {
		if err := e.cancelRuns(ctx, func(owner string) bool { return owner == id }); err != nil {
			return err
		}
	}
	locks, err := e.acquireDeleted(ctx, d.Derived)
	defer func() {
		for _, lock := range locks {
			err = errors.Join(err, lock.Release())
		}
	}()
	if err != nil {
		return err
	}
	if err := e.store.OweCheckpoint(); err != nil {
		return err
	}
	if e.jobs != nil {
		defer func() {
			if err := e.jobs.RemoveOrphanOutput(ctx); err != nil {
				e.jobs.Logger().Warn("remove the job output of a deletion", "error", err)
			}
		}()
	}
	for {
		done, err := e.store.PurgeStep(ctx, d)
		if err != nil {
			return err
		}
		if testHookPurgeStep != nil {
			testHookPurgeStep()
		}
		if done {
			return nil
		}
	}
}

// acquireDeleted takes the run locks of the descendants a pending deletion deletes. A descendant
// already gone needs none.
func (e *Engine) acquireDeleted(ctx context.Context, ids []string) ([]*runlock.Lock, error) {
	var locks []*runlock.Lock
	for _, id := range ids {
		lock, err := e.acquireRun(ctx, id)
		if errors.Is(err, session.ErrNotFound) {
			continue
		}
		if err != nil {
			return locks, err
		}
		locks = append(locks, lock)
	}
	return locks, nil
}

// removeRunLocks removes the lock files of deleted sessions.
func (e *Engine) removeRunLocks(ids []string) {
	for _, id := range ids {
		_ = runlock.Remove(e.runDir(), id)
		e.store.RemoveChildSlots(id)
	}
}

// resumeDeletion finishes a committed deletion under the run locks of its sessions that still exist.
// A fresh Host request must still be admitted for the purge it triggers; automatic recovery at Open
// owns the same persisted obligation without borrowing the original request's grant.
func (e *Engine) resumeDeletion(ctx context.Context, d session.PrivacyDeletion, guard func(context.Context, func() error) error) error {
	locks, err := e.acquireDeleted(ctx, d.IDs)
	if err == nil {
		err = runDeleteEffect(ctx, guard, func(ctx context.Context) error { return e.purgeDeletion(ctx, d) })
	}
	for _, lock := range locks {
		err = errors.Join(err, lock.Release())
	}
	if err != nil {
		return err
	}
	e.removeRunLocks(d.IDs)
	return nil
}

// resumeDeletions finishes, at Open, the privacy deletions an earlier process left cleanup_pending. A
// deletion whose sessions another process holds stays pending; the fences keep its content unused.
// An error leaves it pending too and does not fail Open.
func (e *Engine) resumeDeletions(ctx context.Context) {
	pending, err := e.store.PendingPrivacyDeletions(ctx)
	if err != nil {
		return
	}
	for _, d := range pending {
		_ = e.resumeDeletion(ctx, d, nil)
	}
}

// temporaryDescendants walks the session's descendants (ADR-0005 §6). Read-only
// subagents that are not running and own no worktree are temporary: their run
// locks are returned held, for deletion with the session. Every other descendant is
// a dependent that blocks the deletion.
func (e *Engine) temporaryDescendants(ctx context.Context, sessionID string) ([]string, []*runlock.Lock, []SessionDependent, error) {
	var temporary []string
	var locks []*runlock.Lock
	var dependents []SessionDependent
	queue := []string{sessionID}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		relations, err := e.store.AllChildRelations(ctx, parent)
		if err != nil {
			return temporary, locks, dependents, err
		}
		for _, relation := range relations {
			child := relation.ChildSessionID
			if relation.Kind != RelationSubagent {
				dependents = append(dependents, SessionDependent{SessionID: child, Kind: relation.Kind, Reason: "independent"})
				continue
			}
			childLock, err := e.acquireRun(ctx, child)
			if errors.Is(err, ErrRunHeld) {
				dependents = append(dependents, SessionDependent{SessionID: child, Kind: relation.Kind, Reason: "running"})
				continue
			}
			if err != nil {
				return temporary, locks, dependents, err
			}
			reason, err := e.descendantWorktreeReason(ctx, child)
			if err != nil || reason != "" {
				_ = childLock.Release()
				if err != nil {
					return temporary, locks, dependents, err
				}
				dependents = append(dependents, SessionDependent{SessionID: child, Kind: relation.Kind, Reason: reason})
				continue
			}
			locks = append(locks, childLock)
			temporary = append(temporary, child)
			queue = append(queue, child)
		}
	}
	return temporary, locks, dependents, nil
}

// descendantWorktreeReason is "" when the descendant has no worktree or borrows one.
func (e *Engine) descendantWorktreeReason(ctx context.Context, sessionID string) (string, error) {
	identity, err := e.recordedRuntime(ctx, sessionID)
	if err != nil || identity.Kind != RuntimeWorktree {
		return "", err
	}
	role, _, _, err := e.worktreeRole(ctx, sessionID, identity)
	switch {
	case err != nil:
		return "", err
	case role == WorktreeOwner:
		return "owns_worktree", nil
	case role == WorktreeUncertain:
		return "uncertain_worktree", nil
	}
	return "", nil
}

func cleanupEventData(result WorktreeCleanupResult) map[string]any {
	raw, _ := json.Marshal(result)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func firstN(items []string, n int) []string {
	if len(items) > n {
		return items[:n]
	}
	return items
}

// rollbackBinding proves that recorded is the planned reservation of this invocation, and returns the identity whose
// compensation may be attempted. A reservation this invocation never gave to Git is compensated in the database only.
func (r *provisionReceipt) rollbackBinding(id string, recorded SessionRuntime) (SessionRuntime, error) {
	p, c := r.planned, r.created
	if !recorded.Provisioning || recorded.Kind != RuntimeWorktree || p.Kind != runtimeWorktreeProvisioning ||
		recorded.Owner != id || p.Owner != id || recorded.Path != p.Path || recorded.Branch != p.Branch || recorded.Base != p.Base {
		return SessionRuntime{}, fmt.Errorf("%w: reservation changed", ErrWorktreeOwnership)
	}
	if !r.attempted {
		return SessionRuntime{Kind: RuntimeLocal}, nil
	}
	if c.Kind != RuntimeWorktree || c.Provisioning || c.Owner != id || c.Path != p.Path || c.Branch != p.Branch || c.Base != p.Base || c.Head == "" || c.Head != p.Base {
		return SessionRuntime{}, fmt.Errorf("%w: created checkout cannot be proven", ErrWorktreeOwnership)
	}
	return c, nil
}

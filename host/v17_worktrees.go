package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/runtime"
)

func (a *v17Admission) requiredCapabilities(method string) []string {
	caps := hostapi.V17RequiredCapabilities(method, a.scope.SessionID != "", a.verb)
	if r, ok := a.body.(*hostapi.SessionCreateWithContextRequest); ok && externalHarness(r.Harness) {
		caps = append(caps, hostapi.CapExternalHarness)
	}
	return caps
}

func validV17B(req any) bool {
	switch r := req.(type) {
	case *hostapi.WorktreesPreflightRequest:
		return v17ValidBase(r.Base)
	case *hostapi.SessionCreateWithContextRequest:
		if r.Harness != "" && r.Harness != "lcx" && !externalHarness(r.Harness) {
			return false
		}
		return strings.TrimSpace(r.Goal) != "" && !strings.ContainsRune(r.Goal, 0) && validContextPaths(r.ContextPaths)
	case *hostapi.WorktreesAttachRequest:
		return v17ValidBase(r.Base)
	case *hostapi.WorktreesApplyRequest:
		return true
	case *hostapi.WorktreesRemoveRequest:
		return v17ValidCleanup(r)
	case *hostapi.FilesLocalTargetRequest:
		return r.Path == "" || r.Path == "." || (len(r.Path) <= 4096 && strings.TrimSpace(r.Path) != "" && filepath.IsLocal(r.Path) && path.Clean(r.Path) == r.Path && !strings.ContainsAny(r.Path, ":\\\x00\r\n"))
	}
	return false
}

func validContextPaths(paths []string) bool {
	if len(paths) > 32 {
		return false
	}
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if len(p) > 4096 || strings.IndexFunc(p, unicode.IsControl) >= 0 || (trimmed != "" && (!filepath.IsLocal(trimmed) || strings.ContainsAny(trimmed, `:\`) || path.Clean(trimmed) != trimmed)) {
			return false
		}
	}
	return true
}

func v17ValidBase(base string) bool {
	ref := strings.TrimSpace(base)
	return len(base) <= 4096 && strings.IndexFunc(base, unicode.IsControl) < 0 && (ref == "-" || !strings.HasPrefix(ref, "-"))
}

func v17CommitID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

func v17ValidCleanup(r *hostapi.WorktreesRemoveRequest) bool {
	e := r.Expect
	witness := e.CheckoutIdentity != "" || e.StatusDigest != "" || e.HasIgnored != nil
	if e.RuntimeKind == runtime.RuntimeLocal {
		return (e.Role == "" || e.Role == "none") && e.Branch == "" && e.Head == "" && !witness && r.Discard == nil
	}
	if e.RuntimeKind != runtime.RuntimeWorktree || strings.TrimSpace(e.Branch) == "" || len(e.Branch) > 4096 || strings.IndexFunc(e.Branch, unicode.IsControl) >= 0 {
		return false
	}
	if r.Discard != nil && (r.KeepBranch || e.Role != runtime.WorktreeOwner || !witness || r.Discard.ExpectHead != e.Head || r.Discard.ExpectStatusDigest != e.StatusDigest) {
		return false
	}
	switch e.Role {
	case runtime.WorktreeBorrower:
		return !witness && e.Head == ""
	case runtime.WorktreeUncertain:
		return !witness && (e.Head == "" || v17CommitID(e.Head))
	case runtime.WorktreeOwner:
		if !witness { // Missing checkout: there is no filesystem digest. Bind any branch deletion to its tip.
			return v17CommitID(e.Head) || (e.Head == "" && r.KeepBranch)
		}
		return v17CommitID(e.Head) && p3Digest.MatchString(e.CheckoutIdentity) && p3Digest.MatchString(e.StatusDigest) && e.HasIgnored != nil
	}
	return false
}

func handleV17B(ctx context.Context, h *callEnv, req any) (any, error) {
	switch r := req.(type) {
	case *hostapi.WorktreesPreflightRequest:
		return v17VerifyCommit(ctx, h, r.Base)
	case *hostapi.SessionCreateWithContextRequest:
		return v17CreateWithContext(ctx, h, r)
	case *hostapi.WorktreesAttachRequest:
		// The caller can invoke attach independently. Resolve again and pass only a
		// verified object ID to git worktree add, never an option or moving ref.
		base, err := v17VerifyCommit(ctx, h, r.Base)
		if err != nil {
			return nil, err
		}
		identity, err := h.engine.AttachWorktree(ctx, r.Scope.SessionID, base.Commit)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		h.markEffectCommitted(r.Scope.SessionID, "")
		v, hidden := wp8WorktreeRuntime(h, ctx, identity)
		if hidden {
			return nil, p3Hidden()
		}
		v.Base, v.Branch = v17Sanitize(v.Base), v17Sanitize(v.Branch)
		return v, nil
	case *hostapi.WorktreesApplyRequest:
		return v17Apply(ctx, h, r.Scope.SessionID)
	case *hostapi.WorktreesRemoveRequest:
		return v17Remove(ctx, h, r)
	case *hostapi.FilesLocalTargetRequest:
		return v17LocalTarget(ctx, h, r)
	}
	return nil, p3Invalid()
}

func v17VerifyCommit(ctx context.Context, h *callEnv, base string) (hostapi.WorktreesPreflightView, error) {
	ref := strings.TrimSpace(base)
	switch ref {
	case "":
		ref = "HEAD"
	case "-":
		ref = "@{-1}"
	}
	root := h.WorkspacePath()
	// Prevent discovery above the authorized workspace, environmental repository
	// overrides, optional writes and network fetches. Bare repositories are valid.
	cmd := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CEILING_DIRECTORIES=" + filepath.Dir(root), "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	raw, err := cmd.Output()
	if ctx.Err() != nil {
		return hostapi.WorktreesPreflightView{}, h.p3Error(ctx.Err())
	}
	commit := strings.TrimSpace(string(raw))
	if err != nil || !v17CommitID(commit) {
		return hostapi.WorktreesPreflightView{}, hostapi.NewError(hostapi.CodePreconditionFailed, "worktree base is not a verified commit")
	}
	return hostapi.WorktreesPreflightView{Commit: commit}, nil
}

// Resolve the physical spelling, then authorize that spelling too. Authorize
// itself deliberately returns the input's lexical checkout-relative path.
func v17CanonicalPath(c runtime.WP8Checkout, root, input string) (string, error) {
	rel, err := c.Authorize(input, false)
	if err != nil {
		return "", err
	}
	full, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return "", err
	}
	real, err := filepath.Rel(root, full)
	if err != nil || !filepath.IsLocal(real) || !utf8.ValidString(real) || strings.IndexFunc(real, unicode.IsControl) >= 0 {
		return "", hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	return c.Authorize(filepath.ToSlash(real), false)
}

func v17CreateWithContext(ctx context.Context, h *callEnv, r *hostapi.SessionCreateWithContextRequest) (any, error) {
	opts := runtime.SessionOptions{Goal: r.Goal, Harness: r.Harness}
	if len(r.ContextPaths) > 0 {
		c, err := h.engine.WP8OpenCheckout(ctx, "")
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		paths := make([]string, 0, len(r.ContextPaths))
		for _, input := range r.ContextPaths {
			input = strings.TrimSpace(input)
			if input == "" {
				continue
			}
			p, err := v17CanonicalPath(c, h.WorkspacePath(), input)
			if err != nil {
				return nil, wp8FileError(h, err)
			}
			if p != "." && !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
		if len(paths) > 0 {
			opts.Metadata = map[string]any{"contextPaths": paths}
			if externalHarness(r.Harness) {
				opts.HarnessPaths = paths
			}
			opts.Input = strings.TrimSpace(r.Goal) + "\n\nWorkspace context attachments:\n- @" + strings.Join(paths, "\n- @")
		}
	}
	encoded, err := json.Marshal([2]string{opts.Goal, opts.Input})
	if err != nil || len(encoded)+(64<<10) > hostapi.MaxRequestBytes {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	h.markEffectInProgress()
	handle, err := h.engine.NewSession(ctx, opts)
	if err != nil {
		return nil, h.p3Error(err)
	}
	h.markEffectCommitted(handle.ID, "")
	_, info, err := h.engine.Session(ctx, handle.ID)
	if err != nil {
		return nil, h.p3Error(err)
	}
	view, _, err := omitOversizedSessionFields(sessionView(info), func(v hostapi.SessionView) ([]byte, error) { return json.Marshal(v) }, 512<<10)
	return view, err
}

func v17LocalTarget(ctx context.Context, h *callEnv, r *hostapi.FilesLocalTargetRequest) (hostapi.FilesLocalTargetView, error) {
	var out hostapi.FilesLocalTargetView
	sid := r.Scope.SessionID
	c, err := h.engine.WP8OpenCheckout(ctx, sid)
	if err != nil {
		return out, wp8FileError(h, err)
	}
	root := h.WorkspacePath()
	if sid != "" {
		binding, err := h.engine.SessionRuntime(ctx, sid)
		if err != nil {
			return out, wp8FileError(h, err)
		}
		root = binding.Path
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil || repository.CheckoutRootIdentity(root) != c.Identity() {
		return out, wp8FileReason("worktree_unavailable")
	}
	// The root, too, requires a successful inventory. Never authorize a target
	// withheld by the listing or beyond its source cap just because it exists.
	rows, _, _, err := c.Inventory(ctx, "list", path.Dir(r.Path), "")
	if err != nil {
		return out, wp8FileError(h, err)
	}
	if r.Path != "" && r.Path != "." && !slices.ContainsFunc(rows, func(row runtime.WP8InventoryRow) bool { return row.Path == r.Path }) {
		return out, p3Hidden()
	}
	rel, err := v17CanonicalPath(c, root, r.Path)
	if err != nil {
		return out, wp8FileError(h, err)
	}
	out.Path = filepath.Join(root, filepath.FromSlash(rel))
	prior := h.p4.revalidate
	h.p4.revalidate = func(ctx context.Context) error {
		if prior != nil {
			if err := prior(ctx); err != nil {
				return err
			}
		}
		current, err := v17CanonicalPath(c, root, r.Path)
		if err != nil || current != rel || repository.CheckoutRootIdentity(root) != c.Identity() {
			return p3Hidden()
		}
		return nil
	}
	return out, nil
}

func v17Apply(ctx context.Context, h *callEnv, sid string) (any, error) {
	binding, err := h.engine.SessionRuntime(ctx, sid)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	if binding.Kind != runtime.RuntimeWorktree {
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "session has no worktree")
	}
	if err := h.engine.WP8RequireWorktreeRoot(ctx); err != nil {
		return nil, wp8FileError(h, err)
	}
	target, err := h.engine.WP8OpenCheckout(ctx, "")
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	prior := h.p4.revalidate
	h.p4.revalidate = func(ctx context.Context) error {
		if prior != nil {
			if err := prior(ctx); err != nil {
				return err
			}
		}
		next, err := h.engine.WP8OpenCheckout(ctx, "")
		if err != nil || next.Identity() != target.Identity() {
			return wp8FileReason("worktree_unavailable")
		}
		return nil
	}
	result, err := h.engine.ApplySessionWorktree(ctx, sid)
	if err == nil {
		return hostapi.WorktreesApplyView{Applied: true, TargetHead: result.TargetHead}, nil
	}
	plan := result.Plan
	if plan.SessionID == "" || plan.CanApply {
		return nil, wp8FileError(h, err)
	}
	// The plan was refused under the leases before any pick. No git output or
	// unguarded file lists cross the Host boundary.
	out := hostapi.WorktreesApplyView{TargetHead: plan.TargetHead}
	switch {
	case plan.SourceDirty:
		out.BlockedReason = "source_dirty"
	case plan.TargetDirty:
		out.BlockedReason = "target_dirty"
	case len(plan.Commits) == 0:
		out.BlockedReason = "no_commits"
	default:
		out.BlockedReason = "conflicts"
	}
	if len(plan.OverlappingFiles) > 0 {
		source, err := h.engine.WP8OpenCheckout(ctx, sid)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		for _, p := range plan.OverlappingFiles {
			if !wp8SafeRelative(p) {
				out.Incomplete = true
				continue
			}
			if _, err := source.Authorize(p, true); err != nil {
				out.Incomplete = true
				continue
			}
			if _, err := target.Authorize(p, true); err != nil || v17Sanitize(p) != p {
				out.Incomplete = true
				continue
			}
			out.Conflicts = append(out.Conflicts, p)
		}
	}
	return out, nil
}

func v17RemovalReason(err error) string {
	switch {
	case errors.Is(err, runtime.ErrWorktreeDirty):
		return "dirty"
	case errors.Is(err, runtime.ErrWorktreeUnapplied):
		return "unapplied"
	case errors.Is(err, runtime.ErrWorktreeIgnored):
		return "ignored"
	case errors.Is(err, runtime.ErrWorktreeOwnership):
		return "ownership"
	case errors.Is(err, runtime.ErrWorktreeBorrowed):
		return "borrowed"
	case errors.Is(err, runtime.ErrDiscardStale), errors.Is(err, runtime.ErrWorktreeChanged), errors.Is(err, runtime.ErrWorktreeUnbindable):
		return "stale"
	case errors.Is(err, runtime.ErrWorktreeBusy):
		return "busy"
	case errors.Is(err, runtime.ErrRunHeld):
		return "runHeld"
	case errors.Is(err, runtime.ErrSessionHasDependents):
		return "dependents"
	case errors.Is(err, runtime.ErrWorktreeRegistrationPending):
		return "registration_pending"
	case errors.Is(err, runtime.ErrWorktreeAutoMoveUnsupported):
		return "auto_move_unsupported"
	}
	return ""
}

func v17Remove(ctx context.Context, h *callEnv, r *hostapi.WorktreesRemoveRequest) (any, error) {
	sid, e := r.Scope.SessionID, r.Expect
	opts := runtime.WorktreeCleanup{KeepBranch: r.KeepBranch, Expect: &runtime.WorktreeExpectation{RuntimeKind: e.RuntimeKind, Role: e.Role, Branch: e.Branch, Head: e.Head, StatusDigest: e.StatusDigest, CheckoutIdentity: e.CheckoutIdentity, HasIgnored: e.HasIgnored}}
	if r.Discard != nil {
		opts.Discard = &runtime.WorktreeDiscard{ExpectHead: r.Discard.ExpectHead, ExpectStatusDigest: r.Discard.ExpectStatusDigest}
	}
	// An owner witness without an identity describes an absent directory only.
	// Never let the engine interpret it as partial confirmation for a live checkout.
	if e.Role == runtime.WorktreeOwner && e.CheckoutIdentity == "" {
		in, err := h.engine.InspectSessionWorktree(ctx, sid)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		if in.Exists || in.Head != e.Head {
			return v17RemovalRefusal(ctx, h, sid, "stale", in)
		}
	}
	result, err := h.engine.RemoveSessionWorktree(ctx, sid, opts)
	if err == nil {
		h.markEffectCommitted(sid, "")
		return hostapi.WorktreesRemoveView{Result: &hostapi.WorktreesCleanupView{Action: result.Action, Branch: v17Sanitize(result.Branch), DirectoryRemoved: result.DirectoryRemoved, BranchDeleted: result.BranchDeleted, BranchKept: result.BranchKept, Discarded: result.Discarded, Commits: result.Commits}}, nil
	}
	if !runtime.ClassifyCleanupError(err).ProvablyPreEffect {
		h.markEffectInProgress()
		return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	reason := v17RemovalReason(err)
	if reason == "" {
		return nil, wp8FileError(h, err)
	}
	in, inspectErr := h.engine.InspectSessionWorktree(ctx, sid)
	if inspectErr != nil {
		return nil, wp8FileError(h, inspectErr)
	}
	return v17RemovalRefusal(ctx, h, sid, reason, in)
}

func v17RemovalRefusal(ctx context.Context, h *callEnv, sid, reason string, in runtime.WorktreeInspection) (any, error) {
	v := hostapi.WP8WorktreeInspection{RuntimeKind: in.RuntimeKind, Role: in.Role, Branch: v17Sanitize(in.Branch), Head: in.Head, TargetHead: in.TargetHead, CheckoutIdentity: in.CheckoutIdentity, UnappliedCommits: in.UnappliedCommits, Uncertain: in.Uncertain != "" || in.Unverifiable != "" || in.IgnoredTruncated || in.Role == runtime.WorktreeBorrower}
	if in.Owner != "" && in.Owner != sid && h.engine.HostSessionAccess(ctx, in.Owner) != nil {
		v = hostapi.WP8WorktreeInspection{RuntimeKind: in.RuntimeKind, Uncertain: true}
	} else if in.RuntimeKind == runtime.RuntimeWorktree {
		if in.Owner == sid {
			v.Owner = sid
		}
		if v.Branch != in.Branch {
			v.Uncertain = true
		}
		if in.Exists && !v.Uncertain {
			c, err := h.engine.WP8OpenCheckout(ctx, sid)
			if err != nil || c.Identity() != in.CheckoutIdentity {
				return nil, wp8FileReason("worktree_unavailable")
			}
			project := func(paths []string) []string {
				kept := make([]string, 0, len(paths))
				for _, p := range paths {
					if !wp8SafeRelative(strings.TrimSuffix(p, "/")) {
						v.Uncertain = true
						continue
					}
					if _, err := c.Authorize(p, true); err != nil || v17Sanitize(p) != p {
						v.Uncertain = true
						continue
					}
					kept = append(kept, p)
				}
				return kept
			}
			v.DirtyFiles, v.IgnoredFiles = project(in.DirtyFiles), project(in.IgnoredFiles)
		}
		if !v.Uncertain {
			v.Exists, v.Registered, v.BranchExists = &in.Exists, &in.Registered, &in.BranchExists
			v.StatusDigest, v.TreeWitness = in.StatusDigest, in.TreeWitness
		}
	}
	return hostapi.WorktreesRemoveView{Refusal: &hostapi.WorktreesRemoveRefusal{Reason: reason, Inspection: &v}}, nil
}

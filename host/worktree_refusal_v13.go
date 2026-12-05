package host

import (
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func isV13OnlyAddedCapability(name string) bool {
	switch name {
	case hostapi.CapSessionDeleteConfirm, hostapi.CapQuarantineRead, hostapi.CapQuarantineRestore:
		return true
	}
	return false
}

// negotiatedMinor is the minor of the version a handshake answered.
func negotiatedMinor(version string) int {
	_, minor, err := hostapi.ParseVersion(version)
	if err != nil {
		return 0
	}
	return minor
}

// worktreeRefusalDetails refines an already-sanitized session.delete error into structured
// Host API 1.3 refusal details without exposing raw host paths or internal error strings.
func worktreeRefusalDetails(err error, code hostapi.Code) (hostapi.WorktreeRefusalDetails, bool) {
	var reason hostapi.WorktreeRefusalReason
	switch code {
	case hostapi.CodePreconditionFailed:
		switch {
		case errors.Is(err, runtime.ErrDiscardStale):
			reason = hostapi.WorktreeRefusalDiscardStale
		case errors.Is(err, runtime.ErrWorktreeChanged):
			reason = hostapi.WorktreeRefusalChanged
		case errors.Is(err, runtime.ErrWorktreeDirty):
			reason = hostapi.WorktreeRefusalDirty
		case errors.Is(err, runtime.ErrWorktreeUnapplied):
			reason = hostapi.WorktreeRefusalUnapplied
		case errors.Is(err, runtime.ErrWorktreeIgnored):
			reason = hostapi.WorktreeRefusalIgnored
		case errors.Is(err, runtime.ErrWorktreeOwnership):
			reason = hostapi.WorktreeRefusalOwnership
		case errors.Is(err, runtime.ErrWorktreeBorrowed):
			reason = hostapi.WorktreeRefusalBorrowed
		case errors.Is(err, runtime.ErrWorktreeUnbindable):
			reason = hostapi.WorktreeRefusalUnbindable
		case errors.Is(err, runtime.ErrWorktreeRegistrationPending):
			reason = hostapi.WorktreeRefusalRegistrationPending
		case errors.Is(err, runtime.ErrSessionHasDependents):
			reason = hostapi.WorktreeRefusalDependents
		}
	case hostapi.CodeCapacityExceeded:
		switch {
		case errors.Is(err, runtime.ErrQuarantineVaultUnaccountable):
			reason = hostapi.WorktreeRefusalVaultUnaccountable
		case errors.Is(err, runtime.ErrQuarantineVaultFull):
			reason = hostapi.WorktreeRefusalVaultFull
		}
	case hostapi.CodeNotSupported:
		if errors.Is(err, runtime.ErrWorktreeAutoMoveUnsupported) {
			reason = hostapi.WorktreeRefusalAutoMoveUnsupported
		}
	}
	if reason == "" {
		return hostapi.WorktreeRefusalDetails{}, false
	}
	details := hostapi.WorktreeRefusalDetails{Reason: reason}
	var refusal *runtime.WorktreeRefusal
	if errors.As(err, &refusal) {
		in := refusal.Inspection
		details.RuntimeKind = in.RuntimeKind
		details.Role = in.Role
		details.Branch = in.Branch
		details.CheckoutIdentity = in.CheckoutIdentity
		details.Head = in.Head
		details.StatusDigest = in.StatusDigest
		details.DirtyCount = len(in.DirtyFiles)
		details.IgnoredCount = len(in.IgnoredFiles)
		details.IgnoredTruncated = in.IgnoredTruncated
		details.UnappliedCount = len(in.UnappliedCommits)
		details.Unbindable = in.Unverifiable != "" || in.IgnoredTruncated
	}
	return details, true
}

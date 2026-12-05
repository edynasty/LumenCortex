package hostapi

import "encoding/json"

const (
	// CapSessionDeleteConfirm is the Host API 1.3 opt-in capability for user-confirmed
	// session.delete target preconditions (Expect), actual deleted IgnoredFiles reporting,
	// recoverable quarantine reporting, and structured WorktreeRefusalDetails.
	CapSessionDeleteConfirm = "sessions.delete.confirm.v1"
)

// WorktreeExpectation binds a Host API 1.3 session.delete request to user-confirmed target
// preconditions from a prior inspection. It carries only safe domain and opaque identifiers,
// never raw filesystem paths.
type WorktreeExpectation struct {
	RuntimeKind      string `json:"runtimeKind,omitempty"`
	Role             string `json:"role,omitempty"`
	Branch           string `json:"branch,omitempty"`
	CheckoutIdentity string `json:"checkoutIdentity,omitempty"`
	Head             string `json:"head,omitempty"`
	StatusDigest     string `json:"statusDigest,omitempty"`
	HasIgnored       *bool  `json:"hasIgnored,omitempty"`
}

// WorktreeRefusalReason is an open string enum refining a session.delete refusal when the
// caller opts into CapSessionDeleteConfirm. Unknown values must be treated conservatively.
type WorktreeRefusalReason string

const (
	WorktreeRefusalDirty        WorktreeRefusalReason = "worktree_dirty"
	WorktreeRefusalUnapplied    WorktreeRefusalReason = "worktree_unapplied"
	WorktreeRefusalIgnored      WorktreeRefusalReason = "worktree_ignored"
	WorktreeRefusalOwnership    WorktreeRefusalReason = "worktree_ownership"
	WorktreeRefusalBorrowed     WorktreeRefusalReason = "worktree_borrowed"
	WorktreeRefusalChanged      WorktreeRefusalReason = "worktree_changed"
	WorktreeRefusalDiscardStale WorktreeRefusalReason = "discard_stale"
	WorktreeRefusalUnbindable   WorktreeRefusalReason = "worktree_unbindable"
	WorktreeRefusalDependents   WorktreeRefusalReason = "session_has_dependents"
	WorktreeRefusalVaultFull    WorktreeRefusalReason = "quarantine_vault_full"
	// WorktreeRefusalVaultUnaccountable: some vault data cannot be measured, so no new admission is granted.
	WorktreeRefusalVaultUnaccountable WorktreeRefusalReason = "quarantine_vault_unaccountable"
	// WorktreeRefusalAutoMoveUnsupported: automated worktree directory move/removal or interrupted-cleanup
	// recovery is refused before any filesystem move because POSIX rename cannot prove atomic source-identity
	// authorization under same-UID concurrency (DT04-CR-19 Sol Option A).
	WorktreeRefusalAutoMoveUnsupported WorktreeRefusalReason = "worktree_auto_move_unsupported"
	// WorktreeRefusalRegistrationPending: the target checkout directory is absent, but its Git worktree
	// registration still exists. Per-session cleanup never executes repository-wide `git worktree prune`;
	// resolve the registration locally after inspecting `git worktree list` and retry (DT04-CR-19
	// SOL-CR19-SCOPE-01 / OPUS-SCOPE-01, coordinated with COND-01 within existing Host API 1.3).
	WorktreeRefusalRegistrationPending WorktreeRefusalReason = "worktree_registration_pending"
)

// WorktreeRefusalDetails refines a session.delete refusal when the caller expressly opts into
// CapSessionDeleteConfirm (or sends Expect). It carries only sanitized domain state — never
// raw host filesystem paths or internal error strings.
type WorktreeRefusalDetails struct {
	Reason           WorktreeRefusalReason `json:"reason"`
	RuntimeKind      string                `json:"runtimeKind,omitempty"`
	Role             string                `json:"role,omitempty"`
	Branch           string                `json:"branch,omitempty"`
	CheckoutIdentity string                `json:"checkoutIdentity,omitempty"`
	Head             string                `json:"head,omitempty"`
	StatusDigest     string                `json:"statusDigest,omitempty"`
	DirtyCount       int                   `json:"dirtyCount,omitempty"`
	IgnoredCount     int                   `json:"ignoredCount,omitempty"`
	IgnoredTruncated bool                  `json:"ignoredTruncated,omitempty"`
	UnappliedCount   int                   `json:"unappliedCount,omitempty"`
	Unbindable       bool                  `json:"unbindable,omitempty"`
}

// DecodeWorktreeRefusalDetails extracts WorktreeRefusalDetails from a *hostapi.Error if present.
func DecodeWorktreeRefusalDetails(err error) (WorktreeRefusalDetails, bool) {
	he, ok := AsError(err)
	if !ok || len(he.Details) == 0 {
		return WorktreeRefusalDetails{}, false
	}
	var details WorktreeRefusalDetails
	if json.Unmarshal(he.Details, &details) != nil || details.Reason == "" {
		return WorktreeRefusalDetails{}, false
	}
	return details, true
}

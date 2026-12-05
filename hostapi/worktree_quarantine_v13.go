package hostapi

import "time"

// Host API 1.3 read-only visibility over Core's recoverable worktree quarantine vault (ADR-0005, DT04-CR-19
// Sol Option A). Existing and historical vaulted checkouts remain retained and inspectable read-only; Core
// never deletes vaulted data and does not support automated POSIX directory restore through the Host API
// (worktrees.quarantine.restore.v1 is explicitly advertised as unsupported). These methods are served only
// to a consumer that negotiated 1.3.
const (
	MethodQuarantineList    = "worktree.quarantine.list"
	MethodQuarantineInspect = "worktree.quarantine.inspect"
	// MethodQuarantineRestore is reserved for a future atomic source-identity restore capability; it is not
	// registered in the Host API 1.3 catalog under DT04-CR-19 Sol Option A.
	MethodQuarantineRestore = "worktree.quarantine.restore"

	// CapQuarantineRead lists and inspects this workspace's vault items and the vault's usage.
	CapQuarantineRead = "worktrees.quarantine.read.v1"
	// CapQuarantineRestore is advertised as unsupported under DT04-CR-19 Sol Option A because POSIX rename
	// cannot prove atomic source-identity authorization under same-UID concurrency.
	CapQuarantineRestore = "worktrees.quarantine.restore.v1"
)

// Vault item states. The enum is open: a client treats an unknown state as retained data it cannot interpret.
const (
	QuarantineStateQuarantined          = "quarantined"
	QuarantineStateDrifted              = "drifted"
	QuarantineStateInterruptedAdmission = "interrupted_admission"
	QuarantineStateInterruptedDisposal  = "interrupted_disposal"
	QuarantineStateUnrecognized         = "unrecognized"
)

// QuarantineListRequest names the workspace whose vault items are listed.
type QuarantineListRequest struct {
	Scope Scope `json:"scope"`
}

// QuarantineItemRequest names one vault item of the workspace.
type QuarantineItemRequest struct {
	Scope        Scope  `json:"scope"`
	QuarantineID string `json:"quarantineId"`
}

// QuarantineItemView describes one vault item. It carries no raw filesystem path.
type QuarantineItemView struct {
	QuarantineID      string     `json:"quarantineId"`
	State             string     `json:"state"`
	SessionID         string     `json:"sessionId,omitempty"`
	Branch            string     `json:"branch,omitempty"`
	Head              string     `json:"head,omitempty"`
	Mode              string     `json:"mode,omitempty"`
	StatusDigest      string     `json:"statusDigest,omitempty"`
	TreeWitnessDigest string     `json:"treeWitnessDigest,omitempty"`
	CheckoutIdentity  string     `json:"checkoutIdentity,omitempty"`
	IgnoredCount      int        `json:"ignoredCount,omitempty"`
	AdmittedEntries   int        `json:"admittedEntries"`
	AdmittedBytes     int64      `json:"admittedBytes"`
	CurrentEntries    int64      `json:"currentEntries"`
	CurrentBytes      int64      `json:"currentBytes"`
	Unaccountable     bool       `json:"unaccountable,omitempty"`
	QuarantinedAt     time.Time  `json:"quarantinedAt"`
	DriftedAt         *time.Time `json:"driftedAt,omitempty"`
	DispositionDue    bool       `json:"dispositionDue,omitempty"`
}

// QuarantineUsageView is the measured usage of the whole vault (every workspace that shares it) against its admission
// limits. Usage can exceed the limits: they bound what Core admits, not what a process still writing inside a vaulted
// checkout adds later. Unaccountable means some vault data could not be measured; new admissions are refused.
type QuarantineUsageView struct {
	Entries        int   `json:"entries"`
	Bytes          int64 `json:"bytes"`
	MaxEntries     int   `json:"maxEntries"`
	MaxBytes       int64 `json:"maxBytes"`
	ReminderDays   int   `json:"reminderDays"`
	Unaccountable  bool  `json:"unaccountable,omitempty"`
	DispositionDue int   `json:"dispositionDue,omitempty"`
}

// QuarantineVaultView lists this workspace's vault items, newest first, at most MaxPageItems of them.
type QuarantineVaultView struct {
	Items     []QuarantineItemView `json:"items"`
	Truncated bool                 `json:"truncated,omitempty"`
	Usage     QuarantineUsageView  `json:"usage"`
}

// QuarantineRestoreResult reports a restore. It moved files only: the Git worktree registration, the session and a
// deleted branch are not recreated. RestoredPath is under this workspace's Core-managed worktree directory; it is the
// item's original location when that was free, otherwise a recovery directory (Recovery=true).
type QuarantineRestoreResult struct {
	QuarantineID string `json:"quarantineId"`
	RestoredPath string `json:"restoredPath"`
	Recovery     bool   `json:"recovery,omitempty"`
	FilesOnly    bool   `json:"filesOnly"`
}

// V13QuarantineCatalog is the Host API 1.3 read-only vault visibility surface.
// MethodQuarantineRestore is intentionally omitted under DT04-CR-19 Sol Option A.
func V13QuarantineCatalog() []Method {
	return []Method{
		{MethodQuarantineList, KindQuery, CapQuarantineRead, "QuarantineListRequest", "QuarantineVaultView", true, "1.3"},
		{MethodQuarantineInspect, KindQuery, CapQuarantineRead, "QuarantineItemRequest", "QuarantineItemView", true, "1.3"},
	}
}

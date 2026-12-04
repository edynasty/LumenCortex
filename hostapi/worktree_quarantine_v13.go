package hostapi

import "time"

// Host API 1.3 management of Core's recoverable worktree quarantine vault (ADR-0005, DT04-CR-19). A removed checkout
// is retained in the vault until the user takes it back out; Core never deletes vaulted data on its own and offers no
// permanent deletion through the Host API. These methods are served only to a consumer that negotiated 1.3.
const (
	MethodQuarantineList    = "worktree.quarantine.list"
	MethodQuarantineInspect = "worktree.quarantine.inspect"
	MethodQuarantineRestore = "worktree.quarantine.restore"

	// CapQuarantineRead lists and inspects this workspace's vault items and the vault's usage.
	CapQuarantineRead = "worktrees.quarantine.read.v1"
	// CapQuarantineRestore moves one of this workspace's vault items back out, to a destination Core chooses.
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

// V13QuarantineCatalog is the Host API 1.3 vault management surface.
func V13QuarantineCatalog() []Method {
	return []Method{
		{MethodQuarantineList, KindQuery, CapQuarantineRead, "QuarantineListRequest", "QuarantineVaultView", true, "1.3"},
		{MethodQuarantineInspect, KindQuery, CapQuarantineRead, "QuarantineItemRequest", "QuarantineItemView", true, "1.3"},
		{MethodQuarantineRestore, KindCommand, CapQuarantineRestore, "QuarantineItemRequest", "QuarantineRestoreResult", false, "1.3"},
	}
}

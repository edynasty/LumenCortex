package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
)

// The recoverable worktree quarantine vault (ADR-0005, DT04-CR-19) is a pure data retention area, never a deferred
// deletion queue. A removed checkout is atomically renamed (no-replace) directly into .lc-quarantine-vault/<id>
// without wrapper directories or in-vault metadata files; Core's authoritative metadata lives separately in Core's
// private control-state directory (<repoDir>/quarantine-meta/<id>.json), written once via O_CREAT|O_EXCL|O_NOFOLLOW
// and atomic no-replace publish. Core never unlinks, truncates, or overwrites any file inside .lc-quarantine-vault:
// an external process may still hold a file descriptor or working directory inside a checkout, and filename, type,
// prefix, or parseable JSON inside the vault never grants deletion or overwrite authority (Principle D4).
//
// The only way data leaves the vault is an atomic dirfd-pinned no-replace rename out (restore or interrupted-admission
// recovery) of the object the control record and identity check authorized (moveVerifiedEntry). Legacy wrapper items
// written by earlier builds (<vault>/<id>/{checkout/, meta.json} or .purging-<id>) remain discoverable read-only,
// counted in usage, untouched by maintenance, and restorable as whole items.
//
// Control records are trusted only inside a control directory Core's user owns and nobody else can write
// (openPrivateDir). A record is created once per admission and ends only when the Core operation that fulfilled it
// completes: the admission's own rollback, a staged recovery, or a restore of the verified checkout. An item that is
// merely not visible (vault or item moved aside, unmounted volume) never ends its record, and nothing in the control
// directory is removed by maintenance.
const (
	quarantineVaultDirName    = ".lc-quarantine-vault"
	quarantineMetaDirName     = "quarantine-meta"
	quarantineVaultLockID     = "wt_quarantine_vault"
	quarantineStagingPrefix   = ".staging-"
	quarantinePurgingPrefix   = ".purging-" // written only by earlier candidates; recognised read-only, never created
	quarantineEntryPrefix     = "qv-"
	quarantineRecoveredPrefix = "recovered-"
	quarantineMetaName        = "meta.json"     // legacy in-vault metadata name; read-only compatibility only
	quarantineMetaTmpName     = "meta.json.tmp" // legacy temp name; never written or deleted by Core
	quarantineCheckoutName    = "checkout"      // legacy wrapper checkout subdir; read-only compatibility only
	// noReplaceProbeDirName is Core's private capability-probe directory in the worktree root. It holds only the two
	// empty directories noReplaceProbeFrom/To, which the probe renames onto each other; Core never removes anything
	// from it.
	noReplaceProbeDirName = ".lc-noreplace-probe"
	noReplaceProbeFrom    = "a"
	noReplaceProbeTo      = "b"

	quarantineMetaMaxBytes = 1 << 20 // 1 MiB upper bound on reading any metadata JSON file

	QuarantineStateStaging     = "staging"
	QuarantineStateQuarantined = "quarantined"
	QuarantineStateDrifted     = "drifted"
	// QuarantineStateInterruptedAdmission is a `.staging-` item: a crash or failure between the move into the vault
	// and its publish. The owner's next authorized cleanup returns it to its bound path; a restore takes it out at
	// any time.
	QuarantineStateInterruptedAdmission = "interrupted_admission"
	// QuarantineStateInterruptedDisposal is a `.purging-` item an earlier candidate's Purge or GC left behind.
	QuarantineStateInterruptedDisposal = "interrupted_disposal"
	// QuarantineStateUnrecognized is an item whose control metadata is missing, unreadable, mismatched in directory
	// identity, or a vault entry Core did not create. It is retained, counted and restorable to a recovery path only.
	QuarantineStateUnrecognized = "unrecognized"

	// QuarantinePayloadCheckout: the vault item itself is a control-verified checkout directory that restores cleanly
	// in one atomic no-replace move with zero leftover residue in the vault.
	QuarantinePayloadCheckout = "checkout"
	// QuarantinePayloadItem: a restore moves the whole vault entry as it is (legacy wrapper or unrecognized entry).
	QuarantinePayloadItem = "item"

	quarantineVaultLockWait = 30 * time.Second
	// quarantineAccountingEntryLimit bounds one measurement walk over the whole vault. A vault holding more
	// filesystem entries than this cannot be measured within one admission and is treated as unaccountable.
	quarantineAccountingEntryLimit = 1_000_000
)

var (
	// ErrQuarantineVaultUnaccountable: some vault data cannot be measured (an unreadable directory, or more entries
	// than one walk may visit). Admission is refused rather than granted on a usage Core cannot prove.
	ErrQuarantineVaultUnaccountable = fmt.Errorf("%w: the vault holds data whose size cannot be measured", ErrQuarantineVaultFull)
	// ErrQuarantinePurgeRefused: Core does not permanently delete vaulted data (DT04-CR-19 D3).
	ErrQuarantinePurgeRefused = errors.New("permanent deletion of quarantined data is refused: Core cannot exclude a process that still holds a file or directory open inside it; restore the item and delete it yourself")
	// ErrQuarantineItemNotFound: no vault item has that id.
	ErrQuarantineItemNotFound = fmt.Errorf("quarantine vault item: %w", fs.ErrNotExist)
	// ErrQuarantineRestoreConflict: the restore destination exists, appeared during the restore, is on another
	// filesystem, is inside the vault or has no existing parent, or the object at the source is not the verified one.
	// Nothing was moved unless the message says an object was moved back or left at a named path.
	ErrQuarantineRestoreConflict = errors.New("quarantine restore destination is unusable")
	// ErrQuarantineRestoreUnsupported: the platform or filesystem has no atomic no-replace rename, so a move could
	// replace a destination created concurrently. Nothing was moved.
	ErrQuarantineRestoreUnsupported = errors.New("quarantine restore needs an atomic no-replace rename, which this platform or filesystem does not provide")

	// errVaultSourceReplaced: the entry at a move's source name is not the object Core verified.
	errVaultSourceReplaced = fmt.Errorf("%w: the entry at the source name is not the verified object", ErrQuarantineRestoreConflict)
	// errVaultPrivateDirUntrusted: a Core-private directory (control records, capability probe) is a symlink, not a
	// directory, or writable by someone other than Core's user. Core neither trusts nor changes anything in it.
	errVaultPrivateDirUntrusted = errors.New("not a private Core directory")
)

// QuarantineVaultConfig overrides the global file's worktreeQuarantine limits for one Engine (tests and embedders).
// A zero field keeps the configured value; Now defaults to time.Now. Retention is the reminder age: it never deletes.
type QuarantineVaultConfig struct {
	MaxEntries int
	MaxBytes   int64
	Retention  time.Duration
	Now        func() time.Time
}

func (e *Engine) vaultLimits() (maxEntries int, maxBytes int64, reminder time.Duration, now func() time.Time) {
	limits := (*config.WorktreeQuarantine)(nil).Limits()
	if cfg, err := config.Load(e.workspace); err == nil {
		limits = cfg.Effective().WorktreeQuarantine
	}
	maxEntries, maxBytes = limits.MaxEntries, limits.MaxBytes
	reminder = time.Duration(limits.ReminderDays) * 24 * time.Hour
	o := e.quarantineVault
	if o.MaxEntries > 0 {
		maxEntries = o.MaxEntries
	}
	if o.MaxBytes > 0 {
		maxBytes = o.MaxBytes
	}
	if o.Retention > 0 {
		reminder = o.Retention
	}
	now = o.Now
	if now == nil {
		now = time.Now
	}
	return maxEntries, maxBytes, reminder, now
}

// QuarantinedWorktree describes one vault item. The persisted metadata fields live in Core's trusted control-state
// directory (<repoDir>/quarantine-meta/<id>.json); drift, current size/entries, reminder, payload, and restore target
// are computed read-only each time the vault is read.
type QuarantinedWorktree struct {
	ID                string     `json:"id"`
	State             string     `json:"state"`
	Workspace         string     `json:"workspace,omitempty"`
	SessionID         string     `json:"sessionId,omitempty"`
	Owner             string     `json:"owner,omitempty"`
	OriginalPath      string     `json:"originalPath,omitempty"`
	QuarantineSource  string     `json:"quarantineSource,omitempty"`
	Branch            string     `json:"branch,omitempty"`
	Head              string     `json:"head,omitempty"`
	Mode              string     `json:"mode,omitempty"`
	StatusDigest      string     `json:"statusDigest,omitempty"`
	TreeWitnessDigest string     `json:"treeWitnessDigest,omitempty"`
	CheckoutIdentity  string     `json:"checkoutIdentity,omitempty"`
	IgnoredFiles      []string   `json:"ignoredFiles,omitempty"`
	EntryCount        int        `json:"entryCount"`
	SizeBytes         int64      `json:"sizeBytes"`
	QuarantinedAt     time.Time  `json:"quarantinedAt"`
	DriftedAt         *time.Time `json:"driftedAt,omitempty"`
	CurrentWitness    string     `json:"currentWitness,omitempty"`

	// CurrentEntries and CurrentBytes are measured on disk now: they include what a writer added after admission.
	CurrentEntries int64 `json:"currentEntries,omitempty"`
	CurrentBytes   int64 `json:"currentBytes,omitempty"`
	// Unaccountable says why the item could not be measured; such an item blocks new admissions.
	Unaccountable string `json:"unaccountable,omitempty"`
	// MetadataError says why an unrecognized item's metadata could not be used.
	MetadataError string `json:"metadataError,omitempty"`
	// DispositionDue reports an item older than the reminder age. It is a reminder only.
	DispositionDue bool `json:"dispositionDue,omitempty"`
	// Payload is what a restore moves: QuarantinePayloadCheckout or QuarantinePayloadItem.
	Payload string `json:"payload,omitempty"`
	// RestoreTarget is where a restore without an explicit destination moves the payload.
	RestoreTarget string `json:"restoreTarget,omitempty"`

	// controlVerified is true only when authoritative metadata came from Core's trusted control-state directory
	// AND matched the vault item's live OS root directory identity. Never serialized.
	controlVerified bool
	// entryIdentity is the opaque identity of the vault entry as described; a move out must transfer that object.
	entryIdentity string
	// recordIdentity is the identity of the control record file read for this item; only that file may end it.
	recordIdentity string
}

// QuarantineVaultUsage is the vault's measured usage against its configured admission limits. Usage can exceed the
// limits: the limits bound what Core admits, while a process still writing inside a vaulted checkout can add more.
type QuarantineVaultUsage struct {
	Entries        int   `json:"entries"`
	Bytes          int64 `json:"bytes"`
	MaxEntries     int   `json:"maxEntries"`
	MaxBytes       int64 `json:"maxBytes"`
	ReminderDays   int   `json:"reminderDays"`
	Unaccountable  bool  `json:"unaccountable,omitempty"`
	DispositionDue int   `json:"dispositionDue,omitempty"`
}

// QuarantineVaultReport is every vault item and the vault's usage.
type QuarantineVaultReport struct {
	Items []QuarantinedWorktree `json:"items"`
	Usage QuarantineVaultUsage  `json:"usage"`
}

// QuarantinePruneResult summarizes one maintenance pass. Maintenance never deletes any file or directory inside the
// user-data quarantine vault; it reports items due for disposition, drifted items, and all kept items while sweeping
// only orphaned control-state metadata files outside the vault.
type QuarantinePruneResult struct {
	Reclaimed []string `json:"reclaimed,omitempty"`
	Due       []string `json:"due,omitempty"`
	Drifted   []string `json:"drifted,omitempty"`
	Kept      []string `json:"kept,omitempty"`
}

func (e *Engine) quarantineVaultDir() string {
	return filepath.Join(e.worktreeRoot, quarantineVaultDirName)
}

func (e *Engine) quarantineMetaDir() string {
	return filepath.Join(e.repoDir, quarantineMetaDirName)
}

// validVaultItemName accepts any single path element: an item is addressed by its directory name, whatever its state.
func validVaultItemName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 &&
		!strings.ContainsAny(name, "/\\\x00") && filepath.Base(name) == name
}

func newQuarantineEntryID(now time.Time) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s-%s", quarantineEntryPrefix, now.UTC().Format("20060102T150405Z"), hex.EncodeToString(b[:])), nil
}

func (e *Engine) acquireQuarantineVaultLock(ctx context.Context) (*runlock.Lock, error) {
	deadline := time.Now().Add(quarantineVaultLockWait)
	for {
		lock, err := runlock.TryAcquire(e.runDir(), quarantineVaultLockID)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, runlock.ErrHeld) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: quarantine vault lock busy", ErrWorktreeBusy)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// persistedMeta drops the measured/projection fields so they are never persisted.
func persistedMeta(m QuarantinedWorktree) QuarantinedWorktree {
	m.CurrentEntries, m.CurrentBytes, m.Unaccountable, m.MetadataError = 0, 0, "", ""
	m.DispositionDue, m.Payload, m.RestoreTarget = false, "", ""
	m.DriftedAt, m.CurrentWitness = nil, ""
	m.controlVerified = false
	return m
}

func controlMetaFileName(metaID string) (string, bool) {
	if !strings.HasPrefix(metaID, quarantineEntryPrefix) || len(metaID) <= len(quarantineEntryPrefix) || !validVaultItemName(metaID) {
		return "", false
	}
	return metaID + ".json", true
}

// writeControlMetaLocked writes one authoritative control-state metadata file into <repoDir>/quarantine-meta/ using
// dirfd-pinned O_CREAT|O_EXCL|O_NOFOLLOW temp creation and atomic no-replace publish. It never writes inside the
// user-data vault, never overwrites an existing control file, and refuses a control directory that is not private to
// Core's user. It returns the record's file identity for deleteControlMetaLocked.
func (e *Engine) writeControlMetaLocked(meta QuarantinedWorktree) (string, error) {
	fileName, ok := controlMetaFileName(meta.ID)
	if !ok {
		return "", fmt.Errorf("invalid quarantine control metadata id %q", meta.ID)
	}
	raw, err := json.MarshalIndent(persistedMeta(meta), "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')
	metaDir := e.quarantineMetaDir()
	dirFD, err := openPrivateDir(metaDir, true)
	if err != nil {
		return "", err
	}
	defer closeDirFD(dirFD)
	return writeFileExclusiveNoReplaceAt(dirFD, fileName, raw, e.renameAtNoReplace, metaDir)
}

// readControlMetaLocked reads one authoritative control-state metadata file without following symlinks.
// found==false && err==nil means no control-state record exists for metaID (e.g., a legacy or unknown vault entry).
// found==false && err!=nil means a control-state record exists (or the control directory itself is untrusted) and
// failed validation — callers must fail closed to unrecognized rather than falling back to untrusted in-vault data.
func (e *Engine) readControlMetaLocked(metaID string) (QuarantinedWorktree, bool, error) {
	fileName, ok := controlMetaFileName(metaID)
	if !ok {
		return QuarantinedWorktree{}, false, nil
	}
	dirFD, err := openPrivateDir(e.quarantineMetaDir(), false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return QuarantinedWorktree{}, false, nil
		}
		return QuarantinedWorktree{}, false, err
	}
	defer closeDirFD(dirFD)

	raw, ident, err := readRegularFileAtNoFollow(dirFD, fileName, quarantineMetaMaxBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return QuarantinedWorktree{}, false, nil
		}
		return QuarantinedWorktree{}, false, err
	}
	var meta QuarantinedWorktree
	if err := json.Unmarshal(raw, &meta); err != nil {
		return QuarantinedWorktree{}, false, err
	}
	if meta.ID != metaID {
		return QuarantinedWorktree{}, false, errors.New("control metadata names another item")
	}
	meta.recordIdentity = ident
	return meta, true, nil
}

// deleteControlMetaLocked ends one control record: it removes <repoDir>/quarantine-meta/<metaID>.json only while that
// name still is the record file with identity recordIdentity (the one Core wrote or read for the completed
// operation). A replaced, redirected or unverifiable record is kept. It never touches .lc-quarantine-vault.
func (e *Engine) deleteControlMetaLocked(metaID, recordIdentity string) {
	fileName, ok := controlMetaFileName(metaID)
	if !ok || recordIdentity == "" {
		return
	}
	dirFD, err := openPrivateDir(e.quarantineMetaDir(), false)
	if err != nil {
		return
	}
	defer closeDirFD(dirFD)
	_ = unlinkRegularAtIfSame(dirFD, fileName, recordIdentity)
}

// readLegacyVaultMetaReadOnly attempts a strictly read-only, no-symlink, non-blocking read of a legacy meta.json
// inside dir for backward compatibility with items written by earlier builds. Returned metadata is never trusted for
// deletion, Host workspace ownership, or OriginalPath restoration.
func readLegacyVaultMetaReadOnly(dir string) (QuarantinedWorktree, error) {
	dirFD, err := openDirNoFollow(dir)
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	defer closeDirFD(dirFD)
	raw, _, err := readRegularFileAtNoFollow(dirFD, quarantineMetaName, quarantineMetaMaxBytes)
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	var meta QuarantinedWorktree
	if err := json.Unmarshal(raw, &meta); err != nil {
		return QuarantinedWorktree{}, err
	}
	return meta, nil
}

func cleanupModeLabel(plan *cleanupPlan) string {
	switch {
	case plan.result.Discarded:
		return "discard"
	case plan.result.BranchKept:
		return "keep_branch"
	default:
		return "default"
	}
}

// vaultItemMetaID is the entry id an item's metadata must name, "" for a name Core never creates.
func vaultItemMetaID(name string) string {
	for _, prefix := range []string{quarantineStagingPrefix, quarantinePurgingPrefix} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			name = rest
			break
		}
	}
	if !strings.HasPrefix(name, quarantineEntryPrefix) || len(name) == len(quarantineEntryPrefix) {
		return ""
	}
	return name
}

var errVaultAccountingLimit = errors.New("vault accounting limit")

// measureVaultPath walks path without following links and counts its entries and the apparent size of its regular
// files. Any unreadable directory or an exhausted budget makes the measurement unaccountable.
func measureVaultPath(path string, budget *int) (entries, bytes int64, unaccountable string) {
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if *budget <= 0 {
			return errVaultAccountingLimit
		}
		*budget--
		entries++
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			bytes += info.Size()
		}
		return nil
	})
	switch {
	case errors.Is(err, errVaultAccountingLimit):
		return entries, bytes, fmt.Sprintf("the vault holds more than %d filesystem entries", quarantineAccountingEntryLimit)
	case err != nil:
		var pe *fs.PathError
		if errors.As(err, &pe) {
			rel, rerr := filepath.Rel(path, pe.Path)
			if rerr != nil {
				rel = "."
			}
			return entries, bytes, fmt.Sprintf("cannot read %s: %v", filepath.ToSlash(rel), pe.Err)
		}
		return entries, bytes, err.Error()
	}
	return entries, bytes, ""
}

// refreshEntryWitnessReadOnly computes the live witness of checkoutDir and projects drift purely in memory.
// It never writes or mutates any file in the vault or control state.
func refreshEntryWitnessReadOnly(checkoutDir string, meta *QuarantinedWorktree, now time.Time) {
	live, err := repository.ComputeWorktreeTreeWitness(checkoutDir)
	if err != nil || live.Unverifiable != "" || live.Digest != meta.TreeWitnessDigest {
		meta.State = QuarantineStateDrifted
		meta.CurrentWitness = live.Digest
		if meta.DriftedAt == nil {
			t := now.UTC()
			meta.DriftedAt = &t
		}
		return
	}
	meta.CurrentWitness = live.Digest
}

// describeVaultItemLocked reads one vault item whatever its state without writing to disk. budget nil skips the
// disk usage measurement. refresh re-verifies a committed checkout's tree witness as a read-only projection.
func (e *Engine) describeVaultItemLocked(name string, now time.Time, reminder time.Duration, budget *int, refresh bool) (QuarantinedWorktree, error) {
	path := filepath.Join(e.quarantineVaultDir(), name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return QuarantinedWorktree{}, ErrQuarantineItemNotFound
	}
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	liveID := repository.CheckoutRootIdentity(path)
	item := QuarantinedWorktree{
		ID:            name,
		State:         QuarantineStateUnrecognized,
		Payload:       QuarantinePayloadItem,
		QuarantinedAt: info.ModTime().UTC(),
	}
	metaID := vaultItemMetaID(name)
	switch {
	case !info.IsDir():
		item.MetadataError = "not a quarantine directory"
	case metaID == "":
		item.MetadataError = "not a name Core creates"
	default:
		ctrlMeta, found, ctrlErr := e.readControlMetaLocked(metaID)
		switch {
		case ctrlErr != nil:
			item.MetadataError = "control metadata unreadable: " + ctrlErr.Error()
		case found:
			if ctrlMeta.CheckoutIdentity == "" || liveID == "" || liveID != ctrlMeta.CheckoutIdentity {
				item.MetadataError = "checkout identity does not match control metadata"
			} else {
				switch {
				case strings.HasPrefix(name, quarantineStagingPrefix):
					ctrlMeta.State = QuarantineStateInterruptedAdmission
				case strings.HasPrefix(name, quarantinePurgingPrefix):
					ctrlMeta.State = QuarantineStateInterruptedDisposal
				case refresh && (ctrlMeta.State == QuarantineStateQuarantined || ctrlMeta.State == QuarantineStateDrifted):
					refreshEntryWitnessReadOnly(path, &ctrlMeta, now)
				}
				item = ctrlMeta
				item.ID = name
				item.Payload = QuarantinePayloadCheckout
				item.controlVerified = true
			}
		default:
			// Legacy compatibility: read-only inspection of an older wrapper item (<vault>/<name>/meta.json).
			// Legacy items are never trusted for deletion, OriginalPath, or Host workspace authority; they are
			// always restored whole-item to a recovery path or explicit CLI destination.
			legacyMeta, lerr := readLegacyVaultMetaReadOnly(path)
			switch {
			case errors.Is(lerr, os.ErrNotExist):
				item.MetadataError = "metadata missing"
			case lerr != nil:
				item.MetadataError = "metadata unreadable: " + lerr.Error()
			case legacyMeta.ID != metaID:
				item.MetadataError = "metadata names another item"
			default:
				switch {
				case strings.HasPrefix(name, quarantineStagingPrefix):
					legacyMeta.State = QuarantineStateInterruptedAdmission
				case strings.HasPrefix(name, quarantinePurgingPrefix):
					legacyMeta.State = QuarantineStateInterruptedDisposal
				case refresh && (legacyMeta.State == QuarantineStateQuarantined || legacyMeta.State == QuarantineStateDrifted):
					legacyCheckout := filepath.Join(path, quarantineCheckoutName)
					if cInfo, cErr := os.Lstat(legacyCheckout); cErr == nil && cInfo.IsDir() {
						refreshEntryWitnessReadOnly(legacyCheckout, &legacyMeta, now)
					} else {
						legacyMeta.State = QuarantineStateDrifted
						t := now.UTC()
						legacyMeta.DriftedAt = &t
					}
				}
				item = legacyMeta
				item.ID = name
				item.Payload = QuarantinePayloadItem
				item.controlVerified = false
			}
		}
	}
	item.entryIdentity = liveID
	if budget != nil {
		item.CurrentEntries, item.CurrentBytes, item.Unaccountable = measureVaultPath(path, budget)
	}
	item.DispositionDue = reminder > 0 && now.Sub(item.QuarantinedAt) >= reminder
	item.RestoreTarget = e.defaultRestoreTarget(item)
	return item, nil
}

// defaultRestoreTarget is the item's original bound path only when control-verified metadata proves ownership of a
// flat checkout under Core's worktree root; otherwise a recovery path under the worktree root. It never names a path
// outside Core's worktree root.
func (e *Engine) defaultRestoreTarget(item QuarantinedWorktree) string {
	if item.controlVerified && item.Payload == QuarantinePayloadCheckout && item.OriginalPath != "" {
		orig := filepath.Clean(item.OriginalPath)
		if filepath.IsAbs(orig) && !strings.HasPrefix(filepath.Base(orig), ".") && sameDirectory(filepath.Dir(orig), e.worktreeRoot) {
			return orig
		}
	}
	return filepath.Join(e.worktreeRoot, quarantineRecoveredPrefix+strings.TrimLeft(item.ID, "."))
}

// scanVaultLocked describes and measures every vault item under one accounting budget without modifying the vault.
func (e *Engine) scanVaultLocked(refresh bool) (QuarantineVaultReport, error) {
	maxEntries, maxBytes, reminder, nowFn := e.vaultLimits()
	now := nowFn().UTC()
	rep := QuarantineVaultReport{Items: []QuarantinedWorktree{}, Usage: QuarantineVaultUsage{
		MaxEntries: maxEntries, MaxBytes: maxBytes, ReminderDays: int(reminder / (24 * time.Hour)),
	}}
	entries, err := os.ReadDir(e.quarantineVaultDir())
	if errors.Is(err, os.ErrNotExist) {
		return rep, nil
	}
	if err != nil {
		return rep, err
	}
	budget := quarantineAccountingEntryLimit
	for _, ent := range entries {
		item, err := e.describeVaultItemLocked(ent.Name(), now, reminder, &budget, refresh)
		if errors.Is(err, ErrQuarantineItemNotFound) {
			continue
		}
		if err != nil {
			return rep, err
		}
		rep.Items = append(rep.Items, item)
		rep.Usage.Entries++
		rep.Usage.Bytes += item.CurrentBytes
		if item.Unaccountable != "" {
			rep.Usage.Unaccountable = true
		}
		if item.DispositionDue {
			rep.Usage.DispositionDue++
		}
	}
	sort.Slice(rep.Items, func(i, j int) bool {
		if !rep.Items[i].QuarantinedAt.Equal(rep.Items[j].QuarantinedAt) {
			return rep.Items[i].QuarantinedAt.After(rep.Items[j].QuarantinedAt)
		}
		return rep.Items[i].ID < rep.Items[j].ID
	})
	return rep, nil
}

// vaultUsageLocked counts every vault item and its measured bytes. An unaccountable vault returns
// ErrQuarantineVaultUnaccountable with the partial counts.
func (e *Engine) vaultUsageLocked() (entries int, totalBytes int64, err error) {
	rep, err := e.scanVaultLocked(false)
	if err != nil {
		return 0, 0, err
	}
	if rep.Usage.Unaccountable {
		err = ErrQuarantineVaultUnaccountable
	}
	return rep.Usage.Entries, rep.Usage.Bytes, err
}

// openPinnedVaultDirs opens e.worktreeRoot and its direct child .lc-quarantine-vault without following symlinks and
// verifies both reside on the same filesystem device.
func (e *Engine) openPinnedVaultDirs(createVault bool) (worktreeRootFD, vaultFD int, err error) {
	vaultDir := e.quarantineVaultDir()
	if createVault {
		if err := os.MkdirAll(vaultDir, 0o700); err != nil {
			return -1, -1, fmt.Errorf("create quarantine vault: %w", err)
		}
	}
	worktreeRootFD, err = openDirNoFollow(e.worktreeRoot)
	if err != nil {
		return -1, -1, err
	}
	vaultFD, err = openDirAtNoFollow(worktreeRootFD, quarantineVaultDirName)
	if err != nil {
		closeDirFD(worktreeRootFD)
		return -1, -1, err
	}
	sameDev, err := sameDeviceFD(worktreeRootFD, vaultFD)
	if err != nil {
		closeDirFD(vaultFD)
		closeDirFD(worktreeRootFD)
		return -1, -1, err
	}
	if !sameDev {
		closeDirFD(vaultFD)
		closeDirFD(worktreeRootFD)
		return -1, -1, fmt.Errorf("%w: quarantine vault is on a different filesystem from worktree root", ErrQuarantineRestoreConflict)
	}
	return worktreeRootFD, vaultFD, nil
}

// checkVaultNoReplaceSupport verifies on the worktree/vault filesystem that atomic no-replace rename is supported
// before removeQuarantined moves a checkout. Its rename source and target are only the two empty directories in Core's
// private probe directory <worktreeRoot>/.lc-noreplace-probe/: never the vault, a checkout or any other user data,
// whatever external processes do to them meanwhile. The probe directories are created once (0700, owned by Core's
// user) and never removed; a probe directory that is a symlink, not a directory, or writable by others is refused.
// A supporting kernel refuses to rename one existing directory onto the other; an unsupported platform/kernel reports
// errNoReplaceUnsupported. The probe changes no vault item, control record, checkout or usage.
func (e *Engine) checkVaultNoReplaceSupport() error {
	worktreeRootFD, vaultFD, err := e.openPinnedVaultDirs(true)
	if err != nil {
		if errors.Is(err, errNoReplaceUnsupported) {
			return ErrQuarantineRestoreUnsupported
		}
		return err
	}
	closeDirFD(vaultFD)
	defer closeDirFD(worktreeRootFD)

	probeFD, err := ensurePrivateDirAt(worktreeRootFD, noReplaceProbeDirName)
	if err != nil {
		if errors.Is(err, errNoReplaceUnsupported) {
			return ErrQuarantineRestoreUnsupported
		}
		return fmt.Errorf("%w: no-replace probe directory %s: %v", ErrQuarantineRestoreConflict, filepath.Join(e.worktreeRoot, noReplaceProbeDirName), err)
	}
	defer closeDirFD(probeFD)
	if sameDev, err := sameDeviceFD(worktreeRootFD, probeFD); err != nil || !sameDev {
		return fmt.Errorf("%w: no-replace probe directory is not on the worktree filesystem", ErrQuarantineRestoreConflict)
	}
	for _, name := range []string{noReplaceProbeFrom, noReplaceProbeTo} {
		fd, err := ensurePrivateDirAt(probeFD, name)
		if err != nil {
			return fmt.Errorf("%w: no-replace probe directory: %v", ErrQuarantineRestoreConflict, err)
		}
		closeDirFD(fd)
	}
	probeDir := filepath.Join(e.worktreeRoot, noReplaceProbeDirName)
	err = e.renameAtNoReplace(probeFD, noReplaceProbeFrom, probeFD, noReplaceProbeTo,
		filepath.Join(probeDir, noReplaceProbeFrom), filepath.Join(probeDir, noReplaceProbeTo))
	switch {
	case err == nil:
		// The target vanished between the check and the syscall (an external process); only Core's empty probe
		// directory moved. The next probe recreates it. Nothing is concluded from this attempt.
		return fmt.Errorf("%w: no-replace probe directory changed during the probe; retry", ErrQuarantineRestoreConflict)
	case errors.Is(err, errNoReplaceUnsupported):
		return ErrQuarantineRestoreUnsupported
	case isRenameConflict(err):
		return nil
	default:
		return err
	}
}

// moveVerifiedEntry renames fromName in fromFD to toName in toFD with the no-replace primitive, bound to the object
// with opaque identity wantID (a checkout identity from a control record, or the entry Core described).
//
// POSIX renameat, Linux renameat2(RENAME_NOREPLACE) and Darwin renameatx_np(RENAME_EXCL) guarantee only that the
// destination is not replaced; none offers a compare-and-rename on the source, and the kernel moves whatever the
// source name resolves to at the syscall. moveVerifiedEntry therefore checks the binding on the pinned parent right
// before the rename, and checks the object that arrived at toName right after it. When that object is not wantID it
// is moved back to fromName (no-replace) and the move fails with errVaultSourceReplaced. A non-cooperating process
// can still make another object pass through toName for that window; it can never make Core report that object as
// the verified one, end its control record, or lose or replace a byte. moved reports whether any rename took effect,
// including one that was undone.
func (e *Engine) moveVerifiedEntry(fromFD int, fromName string, toFD int, toName string, fromPath, toPath, wantID string) (moved bool, err error) {
	if wantID == "" {
		return false, fmt.Errorf("%w: %s has no verifiable identity", errVaultSourceReplaced, fromPath)
	}
	if id, err := entryIdentityAt(fromFD, fromName); err != nil {
		return false, err
	} else if id != wantID {
		return false, fmt.Errorf("%w: %s", errVaultSourceReplaced, fromPath)
	}
	if err := e.renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath); err != nil {
		return false, err
	}
	if id, ierr := entryIdentityAt(toFD, toName); ierr == nil && id == wantID {
		return true, nil
	}
	if rerr := e.renameAtNoReplace(toFD, toName, fromFD, fromName, toPath, fromPath); rerr != nil {
		return true, fmt.Errorf("%w: %s was moved to %s and could not be moved back, it is still there: %v", errVaultSourceReplaced, fromPath, toPath, rerr)
	}
	return true, fmt.Errorf("%w: %s (the object was moved back)", errVaultSourceReplaced, fromPath)
}

// stageAndCommitToVault moves a verified quarantined checkout directly into the recoverable quarantine vault using
// dirfd-pinned atomic no-replace renames at every stage (staging, rollback, publish), performs post-move witness
// verification to catch late external-process writes (open FD or cwd), and commits the entry before git prunes the
// detached registration. Authoritative metadata is written once into Core's private control-state directory.
func (e *Engine) stageAndCommitToVault(ctx context.Context, boundPath, quarantine string, plan *cleanupPlan, status repository.WorktreeStatus) (string, error) {
	if status.TreeWitness == "" || status.Unverifiable != "" || status.RootIdentity == "" {
		return "", &WorktreeRefusal{Err: ErrWorktreeUnbindable, Inspection: plan.inspected}
	}
	if !sameDirectory(filepath.Dir(quarantine), e.worktreeRoot) {
		return "", fmt.Errorf("%w: quarantine path is outside worktree root", ErrWorktreeOwnership)
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Release()

	worktreeRootFD, vaultFD, err := e.openPinnedVaultDirs(true)
	if err != nil {
		if errors.Is(err, errNoReplaceUnsupported) {
			return "", &WorktreeRefusal{Err: ErrQuarantineRestoreUnsupported, Inspection: plan.inspected}
		}
		return "", err
	}
	defer closeDirFD(vaultFD)
	defer closeDirFD(worktreeRootFD)

	rep, err := e.scanVaultLocked(false)
	if err != nil {
		return "", err
	}
	switch u := rep.Usage; {
	case u.Unaccountable:
		return "", &WorktreeRefusal{Err: ErrQuarantineVaultUnaccountable, Inspection: plan.inspected}
	case u.Entries+1 > u.MaxEntries || u.Bytes+status.TotalBytes > u.MaxBytes:
		return "", &WorktreeRefusal{Err: ErrQuarantineVaultFull, Inspection: plan.inspected}
	}

	_, _, _, nowFn := e.vaultLimits()
	now := nowFn().UTC()
	entryID, err := newQuarantineEntryID(now)
	if err != nil {
		return "", err
	}
	vaultDir := e.quarantineVaultDir()
	stagingName := quarantineStagingPrefix + entryID
	stagingPath := filepath.Join(vaultDir, stagingName)
	quarantineBase := filepath.Base(quarantine)

	// Persist authoritative control-state metadata once in <repoDir>/quarantine-meta/<entryID>.json. While the
	// directory on disk is named .staging-<entryID>, readers project QuarantineStateInterruptedAdmission; once the
	// atomic publish rename succeeds, the same immutable record reflects QuarantineStateQuarantined without overwrite.
	meta := QuarantinedWorktree{
		ID:                entryID,
		State:             QuarantineStateQuarantined,
		Workspace:         e.workspace,
		SessionID:         plan.inspected.SessionID,
		Owner:             plan.inspected.Owner,
		OriginalPath:      boundPath,
		QuarantineSource:  quarantine,
		Branch:            plan.inspected.Branch,
		Head:              plan.inspected.Head,
		Mode:              cleanupModeLabel(plan),
		StatusDigest:      status.Digest,
		TreeWitnessDigest: status.TreeWitness,
		CheckoutIdentity:  status.RootIdentity,
		IgnoredFiles:      append([]string(nil), status.Ignored...),
		EntryCount:        status.EntryCount,
		SizeBytes:         status.TotalBytes,
		QuarantinedAt:     now,
	}
	recordID, err := e.writeControlMetaLocked(meta)
	if err != nil {
		if errors.Is(err, errNoReplaceUnsupported) {
			return "", &WorktreeRefusal{Err: ErrQuarantineRestoreUnsupported, Inspection: plan.inspected}
		}
		return "", fmt.Errorf("write quarantine control metadata: %w", err)
	}
	if e.testHookBeforeVaultMove != nil {
		e.testHookBeforeVaultMove(quarantine, stagingPath)
	}
	if moved, err := e.moveVerifiedEntry(worktreeRootFD, quarantineBase, vaultFD, stagingName, quarantine, stagingPath, status.RootIdentity); err != nil {
		if !moved {
			e.deleteControlMetaLocked(entryID, recordID)
		}
		if errors.Is(err, errNoReplaceUnsupported) {
			return "", &WorktreeRefusal{Err: ErrQuarantineRestoreUnsupported, Inspection: plan.inspected}
		}
		return "", fmt.Errorf("move checkout into quarantine vault: %w", err)
	}
	if e.testHookAfterVaultMove != nil {
		e.testHookAfterVaultMove(stagingPath)
	}

	// rollback returns the checkout to its quarantine name for moveBack using atomic dirfd no-replace rename. It
	// never replaces a path that appeared there meanwhile: the checkout then stays in the vault as an interrupted
	// admission, listed, counted, and restorable.
	rollback := func(cause error) error {
		if e.testHookBeforeVaultRollback != nil {
			e.testHookBeforeVaultRollback(quarantine)
		}
		if _, rerr := e.moveVerifiedEntry(vaultFD, stagingName, worktreeRootFD, quarantineBase, stagingPath, quarantine, status.RootIdentity); rerr != nil {
			return fmt.Errorf("%w: %v; the checkout stays in the quarantine vault as %s: %v", ErrWorktreeOwnership, cause, stagingName, rerr)
		}
		e.deleteControlMetaLocked(entryID, recordID)
		return nil
	}

	afterWitness, werr := repository.ComputeWorktreeTreeWitness(stagingPath)
	if werr != nil || afterWitness.Unverifiable != "" || afterWitness.Digest != status.TreeWitness || afterWitness.RootIdentity != status.RootIdentity {
		// An external writer (open FD or cwd) modified the checkout after verifyQuarantine.
		changed := plan.inspected
		if afterWitness.Unverifiable != "" {
			changed.Unverifiable = afterWitness.Unverifiable
		}
		stale := ErrWorktreeChanged
		if plan.result.Discarded {
			stale = ErrDiscardStale
		}
		refusal := error(&WorktreeRefusal{Err: stale, Inspection: changed})
		if werr != nil {
			refusal = errors.Join(refusal, werr)
		}
		if err := rollback(refusal); err != nil {
			return "", err
		}
		return "", refusal
	}

	finalPath := filepath.Join(vaultDir, entryID)
	if _, err := e.moveVerifiedEntry(vaultFD, stagingName, vaultFD, entryID, stagingPath, finalPath, status.RootIdentity); err != nil {
		cause := fmt.Errorf("publish quarantine entry: %w", err)
		if errors.Is(err, errNoReplaceUnsupported) {
			cause = &WorktreeRefusal{Err: ErrQuarantineRestoreUnsupported, Inspection: plan.inspected}
		}
		if rerr := rollback(cause); rerr != nil {
			return "", rerr
		}
		return "", cause
	}
	return entryID, nil
}

// hasPendingStagedVaultEntry reports read-only whether any control-verified interrupted `.staging-` admission exists
// for boundPath, without performing any filesystem mutation.
func (e *Engine) hasPendingStagedVaultEntry(ctx context.Context, boundPath string) (bool, error) {
	vaultDir := e.quarantineVaultDir()
	if _, err := os.Lstat(vaultDir); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return false, err
	}
	defer lock.Release()

	items, err := os.ReadDir(vaultDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	for _, item := range items {
		if !item.IsDir() || !strings.HasPrefix(item.Name(), quarantineStagingPrefix) {
			continue
		}
		metaID := vaultItemMetaID(item.Name())
		meta, found, err := e.readControlMetaLocked(metaID)
		if err != nil || !found {
			continue
		}
		if meta.OriginalPath == "" || !sameDirectory(meta.OriginalPath, boundPath) {
			continue
		}
		stagingPath := filepath.Join(vaultDir, item.Name())
		if meta.CheckoutIdentity == "" || repository.CheckoutRootIdentity(stagingPath) != meta.CheckoutIdentity {
			continue
		}
		return true, nil
	}
	return false, nil
}

// recoverStagedVaultEntries returns the checkout of every control-verified interrupted `.staging-` admission for
// boundPath to its validated quarantine name under e.worktreeRoot via atomic dirfd no-replace rename, so
// recoverQuarantine can move it back to boundPath without deleting a byte. It reports whether it moved anything:
// that is a filesystem effect of the authorized request that triggered recovery.
func (e *Engine) recoverStagedVaultEntries(ctx context.Context, boundPath string) (bool, error) {
	vaultDir := e.quarantineVaultDir()
	if _, err := os.Lstat(vaultDir); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return false, err
	}
	defer lock.Release()

	worktreeRootFD, vaultFD, err := e.openPinnedVaultDirs(false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer closeDirFD(vaultFD)
	defer closeDirFD(worktreeRootFD)

	names, err := readDirNamesFromFD(vaultFD)
	if err != nil {
		return false, err
	}
	sort.Strings(names)
	moved := false
	for _, name := range names {
		if !strings.HasPrefix(name, quarantineStagingPrefix) {
			continue
		}
		stagingPath := filepath.Join(vaultDir, name)
		info, statErr := os.Lstat(stagingPath)
		if statErr != nil || !info.IsDir() {
			continue
		}
		metaID := vaultItemMetaID(name)
		meta, found, err := e.readControlMetaLocked(metaID)
		if err != nil || !found {
			continue // listed as unrecognized/legacy; a restore takes it out
		}
		if meta.OriginalPath == "" || !sameDirectory(meta.OriginalPath, boundPath) {
			continue
		}
		if meta.CheckoutIdentity == "" || repository.CheckoutRootIdentity(stagingPath) != meta.CheckoutIdentity {
			continue // directory identity mismatch; stays unrecognized and restorable
		}
		if meta.QuarantineSource == "" || !isQuarantineOf(filepath.Base(meta.QuarantineSource), boundPath) || !sameDirectory(filepath.Dir(meta.QuarantineSource), e.worktreeRoot) {
			return moved, fmt.Errorf("%w: staged checkout %s has an invalid quarantine source", ErrWorktreeOwnership, name)
		}
		m, err := e.moveVerifiedEntry(vaultFD, name, worktreeRootFD, filepath.Base(meta.QuarantineSource), stagingPath, meta.QuarantineSource, meta.CheckoutIdentity)
		moved = moved || m
		if err != nil {
			return moved, fmt.Errorf("%w: recover staged checkout %s: %w", ErrWorktreeOwnership, name, err)
		}
		e.deleteControlMetaLocked(metaID, meta.recordIdentity)
	}
	return moved, nil
}

// QuarantineVault reports every vault item in any state and the vault's measured usage. Committed checkouts are
// re-verified read-only, so late external-process writes show as drifted without mutating any file on disk.
func (e *Engine) QuarantineVault(ctx context.Context) (QuarantineVaultReport, error) {
	if _, err := os.Lstat(e.quarantineVaultDir()); errors.Is(err, os.ErrNotExist) {
		rep, err := e.scanVaultLocked(false)
		return rep, err
	} else if err != nil {
		return QuarantineVaultReport{}, err
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return QuarantineVaultReport{}, err
	}
	defer lock.Release()
	return e.scanVaultLocked(true)
}

// ListQuarantinedWorktrees returns every vault item in any state, newest first.
func (e *Engine) ListQuarantinedWorktrees(ctx context.Context) ([]QuarantinedWorktree, error) {
	rep, err := e.QuarantineVault(ctx)
	if err != nil {
		return nil, err
	}
	return rep.Items, nil
}

// WorkspaceQuarantineVault reports the control-verified vault items this workspace's Engine admitted, and the usage
// of the whole vault (its limits are shared across the vault). Items another workspace admitted, legacy items without
// control-state verification, and unrecognized items are left out: the local CLI lists and restores those.
func (e *Engine) WorkspaceQuarantineVault(ctx context.Context) (QuarantineVaultReport, error) {
	rep, err := e.QuarantineVault(ctx)
	if err != nil {
		return rep, err
	}
	own := rep.Items[:0]
	for _, item := range rep.Items {
		if item.controlVerified && item.Workspace == e.workspace {
			own = append(own, item)
		}
	}
	rep.Items = own
	return rep, nil
}

// InspectWorkspaceQuarantinedWorktree is InspectQuarantinedWorktree for a control-verified item this workspace's
// Engine admitted; any other id is ErrQuarantineItemNotFound.
func (e *Engine) InspectWorkspaceQuarantinedWorktree(ctx context.Context, id string) (QuarantinedWorktree, error) {
	item, err := e.InspectQuarantinedWorktree(ctx, id)
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	if !item.controlVerified || item.Workspace != e.workspace {
		return QuarantinedWorktree{}, ErrQuarantineItemNotFound
	}
	return item, nil
}

// InspectQuarantinedWorktree describes and measures one vault item in any state purely read-only.
func (e *Engine) InspectQuarantinedWorktree(ctx context.Context, id string) (QuarantinedWorktree, error) {
	if !validVaultItemName(id) {
		return QuarantinedWorktree{}, fmt.Errorf("%w: invalid quarantine id %q", ErrInvalidCleanupOptions, id)
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	defer lock.Release()
	_, _, reminder, nowFn := e.vaultLimits()
	budget := quarantineAccountingEntryLimit
	return e.describeVaultItemLocked(id, nowFn().UTC(), reminder, &budget, true)
}

// RestoreQuarantinedWorktree moves an item out of the vault: to destPath, or to the item's RestoreTarget when
// destPath is empty. The move is one dirfd-pinned atomic no-replace rename, so a destination that exists or appears
// during the restore is never replaced, a symlink parent cannot redirect the restore back into the vault, zero bytes
// are deleted in the vault, and a writer still inside the checkout keeps writing into the restored files.
// It restores files only: the Git worktree registration, the session and a deleted branch are not recreated.
func (e *Engine) RestoreQuarantinedWorktree(ctx context.Context, id, destPath string) (string, error) {
	return e.restoreQuarantined(ctx, id, destPath, "")
}

// RestoreWorkspaceQuarantinedWorktree restores a control-verified item this workspace's Engine admitted. It is the
// Host path: the destination is always Core's choice under its worktree root, the item's original location when it is
// free, else a recovery directory. recovery reports the latter.
func (e *Engine) RestoreWorkspaceQuarantinedWorktree(ctx context.Context, id string) (restored string, recovery bool, err error) {
	restored, err = e.restoreQuarantined(ctx, id, "", e.workspace)
	if err != nil {
		return "", false, err
	}
	return restored, strings.HasPrefix(filepath.Base(restored), quarantineRecoveredPrefix), nil
}

// restoreQuarantined moves item id out of the vault with moveVerifiedEntry, bound to the identity the item was
// described with (for a control-verified checkout, the identity its control record names).
//
// Without an explicit destination the target is the item's RestoreTarget, else a recovery directory; both are direct
// children of the worktree root, so the move goes through the pinned worktree-root descriptor and creates nothing.
// An explicit destination's parent must already exist: Core pins it, verifies on that descriptor that it is outside
// the vault, and renames into it; it never creates a directory for a restore. A control record ends only when the
// moved object is its verified checkout.
func (e *Engine) restoreQuarantined(ctx context.Context, id, destPath, workspace string) (string, error) {
	if !validVaultItemName(id) {
		return "", fmt.Errorf("%w: invalid quarantine id %q", ErrInvalidCleanupOptions, id)
	}
	explicitDest := strings.TrimSpace(destPath) != ""
	var dest string
	if explicitDest {
		dest = filepath.Clean(strings.TrimSpace(destPath))
		if !filepath.IsAbs(dest) {
			return "", fmt.Errorf("%w: restore destination must be an absolute path", ErrInvalidCleanupOptions)
		}
		if dest == filepath.Dir(dest) || !validVaultItemName(filepath.Base(dest)) {
			return "", fmt.Errorf("%w: restore destination must name a child path", ErrInvalidCleanupOptions)
		}
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Release()
	worktreeRootFD, vaultFD, err := e.openPinnedVaultDirs(false)
	if err != nil {
		if errors.Is(err, errNoReplaceUnsupported) {
			return "", ErrQuarantineRestoreUnsupported
		}
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrQuarantineItemNotFound
		}
		return "", err
	}
	defer closeDirFD(vaultFD)
	defer closeDirFD(worktreeRootFD)
	_, _, reminder, nowFn := e.vaultLimits()
	item, err := e.describeVaultItemLocked(id, nowFn().UTC(), reminder, nil, false)
	if err != nil {
		return "", err
	}
	if workspace != "" && (!item.controlVerified || item.Workspace != workspace) {
		return "", ErrQuarantineItemNotFound
	}
	itemPath := filepath.Join(e.quarantineVaultDir(), id)

	type target struct {
		path     string
		parentFD int
	}
	var targets []target
	if explicitDest {
		parentFD, err := openDirResolve(filepath.Dir(dest))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("%w: the destination's parent directory %s does not exist; create it first", ErrQuarantineRestoreConflict, filepath.Dir(dest))
			}
			return "", fmt.Errorf("%w: %v", ErrQuarantineRestoreConflict, err)
		}
		defer closeDirFD(parentFD)
		if inVault, err := fdInsideDirFD(parentFD, vaultFD); err != nil || inVault {
			return "", fmt.Errorf("%w: the destination is inside the quarantine vault", ErrQuarantineRestoreConflict)
		}
		if sameRoot, err := sameDirFD(parentFD, worktreeRootFD); err != nil || sameRoot && (filepath.Base(dest) == quarantineVaultDirName || filepath.Base(dest) == noReplaceProbeDirName) {
			return "", fmt.Errorf("%w: the destination is a Core directory", ErrQuarantineRestoreConflict)
		}
		targets = []target{{dest, parentFD}}
	} else {
		// Core tries the item's restore target, then a recovery directory: a restore never fails only because the
		// original location was recreated meanwhile. Both are direct children of the pinned worktree root.
		targets = []target{{item.RestoreTarget, worktreeRootFD}}
		if recovery := filepath.Join(e.worktreeRoot, quarantineRecoveredPrefix+strings.TrimLeft(id, ".")); recovery != item.RestoreTarget {
			targets = append(targets, target{recovery, worktreeRootFD})
		}
		for _, t := range targets {
			if !sameDirectory(filepath.Dir(t.path), e.worktreeRoot) || strings.HasPrefix(filepath.Base(t.path), ".") {
				return "", fmt.Errorf("%w: implicit restore target %s is not a direct child of the worktree root", ErrQuarantineRestoreConflict, t.path)
			}
		}
	}

	var conflict error
	for _, t := range targets {
		moved, err := e.moveVerifiedEntry(vaultFD, id, t.parentFD, filepath.Base(t.path), itemPath, t.path, item.entryIdentity)
		switch {
		case err == nil:
			if item.controlVerified {
				e.deleteControlMetaLocked(vaultItemMetaID(id), item.recordIdentity)
			}
			return t.path, nil
		case moved:
			return "", fmt.Errorf("restore quarantined item: %w", err)
		case errors.Is(err, errNoReplaceUnsupported):
			return "", ErrQuarantineRestoreUnsupported
		case errors.Is(err, errVaultSourceReplaced):
			return "", err
		case isRenameConflict(err):
			conflict = fmt.Errorf("%w: %s: %v", ErrQuarantineRestoreConflict, t.path, err)
			continue
		default:
			return "", fmt.Errorf("restore quarantined item: %w", err)
		}
	}
	return "", conflict
}

// PurgeQuarantinedWorktree is refused for every item (DT04-CR-19 D3). Core cannot establish that no process still
// writes through a descriptor or working directory inside the item while it is unlinked, so a witness, however it
// was confirmed, does not authorize the destruction of data that appears after it. Restore the item and delete it
// outside Core. An unknown id reports ErrQuarantineItemNotFound.
func (e *Engine) PurgeQuarantinedWorktree(ctx context.Context, id, _ string) error {
	if !validVaultItemName(id) {
		return fmt.Errorf("%w: invalid quarantine id %q", ErrInvalidCleanupOptions, id)
	}
	if _, err := os.Lstat(filepath.Join(e.quarantineVaultDir(), id)); errors.Is(err, os.ErrNotExist) {
		return ErrQuarantineItemNotFound
	} else if err != nil {
		return err
	}
	return ErrQuarantinePurgeRefused
}

// PruneQuarantinedWorktrees runs read-only vault maintenance. It reports items due for the user's disposition and
// drifted ones and deletes nothing: no file or directory inside .lc-quarantine-vault, and no control record or
// temporary file in <repoDir>/quarantine-meta/. An item absent from the vault right now may come back (vault moved
// aside, volume unmounted), and its record is the only proof of its original location and identity.
func (e *Engine) PruneQuarantinedWorktrees(ctx context.Context) (QuarantinePruneResult, error) {
	var res QuarantinePruneResult
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return res, err
	}
	defer lock.Release()

	if _, err := os.Lstat(e.quarantineVaultDir()); errors.Is(err, os.ErrNotExist) {
		return res, nil
	} else if err != nil {
		return res, err
	}

	rep, err := e.scanVaultLocked(true)
	if err != nil {
		return res, err
	}
	for _, item := range rep.Items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		res.Kept = append(res.Kept, item.ID)
		if item.DispositionDue {
			res.Due = append(res.Due, item.ID)
		}
		if item.State == QuarantineStateDrifted {
			res.Drifted = append(res.Drifted, item.ID)
		}
	}
	return res, nil
}

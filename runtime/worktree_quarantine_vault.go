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

// The recoverable worktree quarantine vault (ADR-0005, DT04-CR-19 Sol Option A) is a read-only data retention
// and local-diagnostics area, never a deferred deletion queue and never an automated POSIX rename target.
// Core's authoritative metadata for historical items lives separately in Core's private control-state directory
// (<repoDir>/quarantine-meta/<id>.json), trusted only inside a directory owned by Core's user and writable by
// nobody else (openPrivateDir). Core never unlinks, truncates, overwrites, or automatically moves any file or
// directory inside .lc-quarantine-vault or <repoDir>/quarantine-meta/ (Principle D4 + Sol Option A):
//
// Because POSIX rename / renameat2(RENAME_NOREPLACE) / renameatx_np(RENAME_EXCL) cannot provide atomic
// compare-and-rename on the source identity under same-UID concurrent processes, Core refuses automated worktree
// directory removal, vault admission, interrupted-cleanup recovery, and automated vault restore BEFORE any
// untrusted filesystem move. All existing and historical vault items (control-verified flat checkouts,
// .staging-, legacy wrapper <vault>/<id>/{checkout/, meta.json}, .purging-, drifted, and unrecognized items)
// remain discoverable, measurable, and inspectable read-only with manual local recovery guidance, while all
// vault data and control records remain intact.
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
	// ErrQuarantineRestoreUnsupported: automated POSIX directory restore is not supported because POSIX
	// rename cannot prove atomic source-identity authorization under same-UID concurrency (DT04-CR-19 Sol
	// Option A), or the platform lacks atomic no-replace rename. Nothing was moved and all vault data and
	// control records remain intact for trusted local manual recovery.
	ErrQuarantineRestoreUnsupported = errors.New("automated quarantine restore is not supported because POSIX rename cannot prove atomic source-identity authorization; inspect the vault item and perform trusted local filesystem recovery")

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

// QuarantinePruneResult summarizes one read-only maintenance pass. Maintenance deletes nothing: no file or
// directory inside .lc-quarantine-vault, and no control record or temporary file in <repoDir>/quarantine-meta/.
// It reports items due for disposition, drifted items, and all kept items.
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

// readVaultDirNamesLocked lists direct child names of vaultDir without following a symlink or blocking on a
// FIFO/device at vaultDir (NEON-AC-OBS-01). On platforms without Unix O_NOFOLLOW|O_NONBLOCK dirfd opens, it
// validates Lstat(vaultDir) is a non-symlink directory before reading entries.
func readVaultDirNamesLocked(vaultDir string) ([]string, error) {
	vaultFD, err := openDirNoFollow(vaultDir)
	if err == nil {
		defer closeDirFD(vaultFD)
		return readDirNamesFromFD(vaultFD)
	}
	if !errors.Is(err, errNoReplaceUnsupported) {
		return nil, err
	}
	info, lerr := os.Lstat(vaultDir)
	if lerr != nil {
		return nil, lerr
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("quarantine vault path is not a directory")
	}
	entries, rerr := os.ReadDir(vaultDir)
	if rerr != nil {
		return nil, rerr
	}
	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		names = append(names, ent.Name())
	}
	return names, nil
}

// scanVaultLocked describes and measures every vault item under one accounting budget without modifying the vault.
func (e *Engine) scanVaultLocked(refresh bool) (QuarantineVaultReport, error) {
	maxEntries, maxBytes, reminder, nowFn := e.vaultLimits()
	now := nowFn().UTC()
	rep := QuarantineVaultReport{Items: []QuarantinedWorktree{}, Usage: QuarantineVaultUsage{
		MaxEntries: maxEntries, MaxBytes: maxBytes, ReminderDays: int(reminder / (24 * time.Hour)),
	}}
	names, err := readVaultDirNamesLocked(e.quarantineVaultDir())
	if errors.Is(err, os.ErrNotExist) {
		return rep, nil
	}
	if err != nil {
		return rep, err
	}
	sort.Strings(names)
	budget := quarantineAccountingEntryLimit
	for _, name := range names {
		item, err := e.describeVaultItemLocked(name, now, reminder, &budget, refresh)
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

// hasPendingStagedVaultEntry reports read-only whether any control-verified historical interrupted `.staging-`
// admission exists for boundPath, without performing any filesystem mutation or blocking on non-directories.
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

	names, err := readVaultDirNamesLocked(vaultDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	sort.Strings(names)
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
			continue
		}
		if meta.OriginalPath == "" || !sameDirectory(meta.OriginalPath, boundPath) {
			continue
		}
		if meta.CheckoutIdentity == "" || repository.CheckoutRootIdentity(stagingPath) != meta.CheckoutIdentity {
			continue
		}
		return true, nil
	}
	return false, nil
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

// RestoreQuarantinedWorktree refuses automated POSIX directory restore before any filesystem move
// (DT04-CR-19 Sol Option A). Unknown ids return ErrQuarantineItemNotFound; malformed ids or destinations
// return ErrInvalidCleanupOptions; valid items return ErrQuarantineRestoreUnsupported while preserving
// all vault data and control records intact for trusted local manual recovery.
func (e *Engine) RestoreQuarantinedWorktree(ctx context.Context, id, destPath string) (string, error) {
	return e.restoreQuarantined(ctx, id, destPath, "")
}

// RestoreWorkspaceQuarantinedWorktree refuses automated POSIX directory restore for workspace-scoped
// callers before any filesystem move (DT04-CR-19 Sol Option A). Foreign, legacy, or unverified items
// return ErrQuarantineItemNotFound so existence is never disclosed; workspace-owned control-verified items
// return ErrQuarantineRestoreUnsupported while leaving vault data and control records untouched.
func (e *Engine) RestoreWorkspaceQuarantinedWorktree(ctx context.Context, id string) (restored string, recovery bool, err error) {
	_, err = e.restoreQuarantined(ctx, id, "", e.workspace)
	return "", false, err
}

// restoreQuarantined validates input and workspace ownership purely read-only, then fails closed with
// ErrQuarantineRestoreUnsupported BEFORE any destination directory open, creation, rename, or control
// record deletion (DT04-CR-19 Sol Option A).
func (e *Engine) restoreQuarantined(ctx context.Context, id, destPath, workspace string) (string, error) {
	if !validVaultItemName(id) {
		return "", fmt.Errorf("%w: invalid quarantine id %q", ErrInvalidCleanupOptions, id)
	}
	explicitDest := strings.TrimSpace(destPath) != ""
	if explicitDest {
		dest := filepath.Clean(strings.TrimSpace(destPath))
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
	_, _, reminder, nowFn := e.vaultLimits()
	item, err := e.describeVaultItemLocked(id, nowFn().UTC(), reminder, nil, false)
	if err != nil {
		return "", err
	}
	if workspace != "" && (!item.controlVerified || item.Workspace != workspace) {
		return "", ErrQuarantineItemNotFound
	}
	return "", fmt.Errorf("%w: vault item %s remains intact at %s (suggested local recovery target: %s)", ErrQuarantineRestoreUnsupported, item.ID, filepath.Join(e.quarantineVaultDir(), item.ID), item.RestoreTarget)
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

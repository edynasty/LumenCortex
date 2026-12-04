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

// The recoverable worktree quarantine vault (ADR-0005, DT04-CR-19) is a data retention area, not a deferred
// deletion queue. A removed checkout is renamed into it, and Core never unlinks a byte of it again: an external
// process may still hold a file descriptor or a working directory inside the checkout, and no check Core can run
// (witness, rename, lock, delay) excludes such a writer from an unlink. The only ways out are a restore (the payload
// is renamed back out, never replaced over an existing path) and the reclamation of an item whose only content is
// Core's own metadata.
const (
	quarantineVaultDirName    = ".lc-quarantine-vault"
	quarantineVaultLockID     = "wt_quarantine_vault"
	quarantineStagingPrefix   = ".staging-"
	quarantinePurgingPrefix   = ".purging-" // written only by earlier candidates; recognised, never created
	quarantineEntryPrefix     = "qv-"
	quarantineRecoveredPrefix = "recovered-"
	quarantineMetaName        = "meta.json"
	quarantineMetaTmpName     = "meta.json.tmp"
	quarantineCheckoutName    = "checkout"

	QuarantineStateStaging     = "staging"
	QuarantineStateQuarantined = "quarantined"
	QuarantineStateDrifted     = "drifted"
	// QuarantineStateInterruptedAdmission is a `.staging-` item: a crash or failure between the move into the vault
	// and its commit. The owner's next cleanup returns it to its bound path; a restore takes it out at any time.
	QuarantineStateInterruptedAdmission = "interrupted_admission"
	// QuarantineStateInterruptedDisposal is a `.purging-` item an earlier candidate's Purge or GC left behind.
	QuarantineStateInterruptedDisposal = "interrupted_disposal"
	// QuarantineStateUnrecognized is an item whose metadata is missing, unreadable or names another item, or a
	// vault entry Core did not create. It is retained, counted and restorable to a recovery path only.
	QuarantineStateUnrecognized = "unrecognized"

	// QuarantinePayloadCheckout: a restore moves the item's checkout directory and drops the item's metadata.
	QuarantinePayloadCheckout = "checkout"
	// QuarantinePayloadItem: a restore moves the whole item as it is.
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
	// filesystem, or is inside the vault. Nothing was moved.
	ErrQuarantineRestoreConflict = errors.New("quarantine restore destination is unusable")
	// ErrQuarantineRestoreUnsupported: the platform or filesystem has no atomic no-replace rename, so a restore could
	// replace a destination created concurrently. Nothing was moved.
	ErrQuarantineRestoreUnsupported = errors.New("quarantine restore needs an atomic no-replace rename, which this platform or filesystem does not provide")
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

// QuarantinedWorktree describes one vault item. The fields up to CurrentWitness are the persisted metadata of an
// item Core created; the rest are measured each time the vault is read.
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

// QuarantinePruneResult summarizes one maintenance pass. Maintenance deletes no user data: it only reclaims items
// whose sole content is Core's metadata (a restore that finished moving the payload out).
type QuarantinePruneResult struct {
	Reclaimed []string `json:"reclaimed,omitempty"`
	Due       []string `json:"due,omitempty"`
	Drifted   []string `json:"drifted,omitempty"`
	Kept      []string `json:"kept,omitempty"`
}

func (e *Engine) quarantineVaultDir() string {
	return filepath.Join(e.worktreeRoot, quarantineVaultDirName)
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

func writeQuarantineMeta(dir string, meta QuarantinedWorktree) error {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := filepath.Join(dir, quarantineMetaTmpName)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, quarantineMetaName))
}

func readQuarantineMeta(dir string) (QuarantinedWorktree, error) {
	raw, err := os.ReadFile(filepath.Join(dir, quarantineMetaName))
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	var meta QuarantinedWorktree
	if err := json.Unmarshal(raw, &meta); err != nil {
		return QuarantinedWorktree{}, err
	}
	return meta, nil
}

// persistedMeta drops the measured fields so they never reach meta.json.
func persistedMeta(m QuarantinedWorktree) QuarantinedWorktree {
	m.CurrentEntries, m.CurrentBytes, m.Unaccountable, m.MetadataError = 0, 0, "", ""
	m.DispositionDue, m.Payload, m.RestoreTarget = false, "", ""
	return m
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

// removeVaultMetadataDir removes dir only when its whole content is Core's metadata files. It never removes anything
// else: rmdir fails on a directory something else appeared in, and the item is then kept.
func removeVaultMetadataDir(dir string) error {
	if !vaultMetadataOnly(dir) {
		return fmt.Errorf("%s holds more than quarantine metadata", filepath.Base(dir))
	}
	for _, name := range []string{quarantineMetaTmpName, quarantineMetaName} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Remove(dir)
}

// vaultMetadataOnly reports whether dir is a directory whose entries are only Core's regular metadata files.
func vaultMetadataOnly(dir string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if (ent.Name() != quarantineMetaName && ent.Name() != quarantineMetaTmpName) || !ent.Type().IsRegular() {
			return false
		}
	}
	return true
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

// describeVaultItemLocked reads one vault item whatever its state. budget nil skips the measurement. refresh
// re-verifies a committed checkout's tree witness and records a drift in its metadata.
func (e *Engine) describeVaultItemLocked(name string, now time.Time, reminder time.Duration, budget *int, refresh bool) (QuarantinedWorktree, error) {
	path := filepath.Join(e.quarantineVaultDir(), name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return QuarantinedWorktree{}, ErrQuarantineItemNotFound
	}
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	item := QuarantinedWorktree{ID: name, State: QuarantineStateUnrecognized, Payload: QuarantinePayloadItem, QuarantinedAt: info.ModTime().UTC()}
	metaID := vaultItemMetaID(name)
	switch {
	case !info.IsDir():
		item.MetadataError = "not a quarantine directory"
	case metaID == "":
		item.MetadataError = "not a name Core creates"
	default:
		meta, err := readQuarantineMeta(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			item.MetadataError = "metadata missing"
		case err != nil:
			item.MetadataError = "metadata unreadable: " + err.Error()
		case meta.ID != metaID:
			item.MetadataError = "metadata names another item"
		default:
			switch {
			case strings.HasPrefix(name, quarantineStagingPrefix):
				meta.State = QuarantineStateInterruptedAdmission
			case strings.HasPrefix(name, quarantinePurgingPrefix):
				meta.State = QuarantineStateInterruptedDisposal
			case refresh && (meta.State == QuarantineStateQuarantined || meta.State == QuarantineStateDrifted):
				e.refreshEntryWitnessLocked(path, &meta, now)
			}
			item = meta
			item.ID = name
			item.Payload = QuarantinePayloadItem
			if vaultCheckoutPayload(path) {
				item.Payload = QuarantinePayloadCheckout
			}
		}
	}
	if budget != nil {
		item.CurrentEntries, item.CurrentBytes, item.Unaccountable = measureVaultPath(path, budget)
	}
	item.DispositionDue = reminder > 0 && now.Sub(item.QuarantinedAt) >= reminder
	item.RestoreTarget = e.defaultRestoreTarget(item)
	return item, nil
}

// vaultCheckoutPayload reports whether the item is a checkout directory beside Core's metadata and nothing else.
func vaultCheckoutPayload(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	checkout := false
	for _, ent := range entries {
		switch {
		case ent.Name() == quarantineCheckoutName && ent.IsDir():
			checkout = true
		case (ent.Name() == quarantineMetaName || ent.Name() == quarantineMetaTmpName) && ent.Type().IsRegular():
		default:
			return false
		}
	}
	return checkout
}

// defaultRestoreTarget is the item's original bound path when its metadata names one directly under the worktree root,
// otherwise a recovery path there. It never names a path outside Core's worktree root.
func (e *Engine) defaultRestoreTarget(item QuarantinedWorktree) string {
	if item.Payload == QuarantinePayloadCheckout && item.OriginalPath != "" {
		orig := filepath.Clean(item.OriginalPath)
		if filepath.IsAbs(orig) && !strings.HasPrefix(filepath.Base(orig), ".") && sameDirectory(filepath.Dir(orig), e.worktreeRoot) {
			return orig
		}
	}
	return filepath.Join(e.worktreeRoot, quarantineRecoveredPrefix+strings.TrimLeft(item.ID, "."))
}

// scanVaultLocked describes and measures every vault item under one accounting budget.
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

func (e *Engine) markEntryDriftedLocked(entryDir string, meta *QuarantinedWorktree, liveDigest string, now time.Time) {
	changed := meta.State != QuarantineStateDrifted || meta.CurrentWitness != liveDigest
	meta.State = QuarantineStateDrifted
	meta.CurrentWitness = liveDigest
	if meta.DriftedAt == nil {
		t := now.UTC()
		meta.DriftedAt = &t
	}
	if changed {
		_ = writeQuarantineMeta(entryDir, persistedMeta(*meta))
	}
}

// stageAndCommitToVault moves a verified quarantined checkout into the recoverable quarantine vault, performs
// post-move witness verification to catch late external-process writes (open FD or cwd), and commits the entry
// before git prunes the detached registration. Admission is refused when the measured vault cannot take the
// checkout within the configured limits, or when its usage cannot be measured.
func (e *Engine) stageAndCommitToVault(ctx context.Context, boundPath, quarantine string, plan *cleanupPlan, status repository.WorktreeStatus) (string, error) {
	if status.TreeWitness == "" || status.Unverifiable != "" {
		return "", &WorktreeRefusal{Err: ErrWorktreeUnbindable, Inspection: plan.inspected}
	}
	vaultDir := e.quarantineVaultDir()
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		return "", fmt.Errorf("create quarantine vault: %w", err)
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Release()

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
	stagingDir := filepath.Join(vaultDir, quarantineStagingPrefix+entryID)
	if err := os.Mkdir(stagingDir, 0o700); err != nil {
		return "", fmt.Errorf("stage quarantine entry: %w", err)
	}
	meta := QuarantinedWorktree{
		ID:                entryID,
		State:             QuarantineStateStaging,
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
	if err := writeQuarantineMeta(stagingDir, meta); err != nil {
		_ = removeVaultMetadataDir(stagingDir)
		return "", fmt.Errorf("write staging metadata: %w", err)
	}
	if e.testHookBeforeVaultMove != nil {
		e.testHookBeforeVaultMove(quarantine, stagingDir)
	}
	stagingCheckout := filepath.Join(stagingDir, quarantineCheckoutName)
	if err := os.Rename(quarantine, stagingCheckout); err != nil {
		_ = removeVaultMetadataDir(stagingDir)
		return "", fmt.Errorf("move checkout into quarantine vault: %w", err)
	}
	if e.testHookAfterVaultMove != nil {
		e.testHookAfterVaultMove(stagingCheckout)
	}
	// rollback returns the checkout to its quarantine name for moveBack. It never replaces a path that appeared
	// there meanwhile: the checkout then stays in the vault as an interrupted admission, listed and restorable.
	rollback := func(cause error) error {
		if rerr := renameNoReplace(stagingCheckout, quarantine); rerr != nil {
			return fmt.Errorf("%w: %v; the checkout stays in the quarantine vault as %s: %v", ErrWorktreeOwnership, cause, filepath.Base(stagingDir), rerr)
		}
		_ = removeVaultMetadataDir(stagingDir)
		return nil
	}
	afterWitness, werr := repository.ComputeWorktreeTreeWitness(stagingCheckout)
	if werr != nil || afterWitness.Unverifiable != "" || afterWitness.Digest != status.TreeWitness {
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

	meta.State = QuarantineStateQuarantined
	if err := writeQuarantineMeta(stagingDir, meta); err != nil {
		cause := fmt.Errorf("commit quarantine metadata: %w", err)
		if rerr := rollback(cause); rerr != nil {
			return "", rerr
		}
		return "", cause
	}
	if err := os.Rename(stagingDir, filepath.Join(vaultDir, entryID)); err != nil {
		cause := fmt.Errorf("publish quarantine entry: %w", err)
		if rerr := rollback(cause); rerr != nil {
			return "", rerr
		}
		return "", cause
	}
	return entryID, nil
}

// recoverStagedVaultEntries returns the checkout of every interrupted `.staging-` admission for boundPath to its
// quarantine name, so recoverQuarantine can move it back to boundPath without deleting a byte. It reports whether it
// moved anything: that is a filesystem effect of the request that triggered the recovery.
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

	items, err := os.ReadDir(vaultDir)
	if err != nil {
		return false, err
	}
	moved := false
	for _, item := range items {
		if !item.IsDir() || !strings.HasPrefix(item.Name(), quarantineStagingPrefix) {
			continue
		}
		stagingDir := filepath.Join(vaultDir, item.Name())
		meta, err := readQuarantineMeta(stagingDir)
		if err != nil || meta.ID != vaultItemMetaID(item.Name()) {
			continue // listed as unrecognized; a restore takes it out
		}
		if meta.OriginalPath == "" || !sameDirectory(meta.OriginalPath, boundPath) {
			continue
		}
		stagingCheckout := filepath.Join(stagingDir, quarantineCheckoutName)
		if _, statErr := os.Lstat(stagingCheckout); statErr == nil {
			if meta.QuarantineSource == "" {
				return moved, fmt.Errorf("%w: staged checkout %s has no quarantine source", ErrWorktreeOwnership, item.Name())
			}
			if err := renameNoReplace(stagingCheckout, meta.QuarantineSource); err != nil {
				return moved, fmt.Errorf("%w: recover staged checkout %s: %v", ErrWorktreeOwnership, item.Name(), err)
			}
			moved = true
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return moved, statErr
		}
		_ = removeVaultMetadataDir(stagingDir)
	}
	return moved, nil
}

// QuarantineVault reports every vault item in any state and the vault's measured usage. Committed checkouts are
// re-verified, so late external-process writes show as drifted.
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

// WorkspaceQuarantineVault reports the vault items this workspace's Engine admitted, and the usage of the whole vault
// (its limits are shared by every workspace of the repository). Items another workspace admitted and items whose
// metadata cannot be read are left out: the local CLI lists those.
func (e *Engine) WorkspaceQuarantineVault(ctx context.Context) (QuarantineVaultReport, error) {
	rep, err := e.QuarantineVault(ctx)
	if err != nil {
		return rep, err
	}
	own := rep.Items[:0]
	for _, item := range rep.Items {
		if item.Workspace == e.workspace {
			own = append(own, item)
		}
	}
	rep.Items = own
	return rep, nil
}

// InspectWorkspaceQuarantinedWorktree is InspectQuarantinedWorktree for an item this workspace's Engine admitted; any
// other id is ErrQuarantineItemNotFound.
func (e *Engine) InspectWorkspaceQuarantinedWorktree(ctx context.Context, id string) (QuarantinedWorktree, error) {
	item, err := e.InspectQuarantinedWorktree(ctx, id)
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	if item.Workspace != e.workspace {
		return QuarantinedWorktree{}, ErrQuarantineItemNotFound
	}
	return item, nil
}

// InspectQuarantinedWorktree describes and measures one vault item in any state.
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

func (e *Engine) refreshEntryWitnessLocked(entryDir string, meta *QuarantinedWorktree, now time.Time) {
	checkout := filepath.Join(entryDir, quarantineCheckoutName)
	live, err := repository.ComputeWorktreeTreeWitness(checkout)
	if err != nil || live.Unverifiable != "" || live.Digest != meta.TreeWitnessDigest {
		e.markEntryDriftedLocked(entryDir, meta, live.Digest, now)
		return
	}
	meta.CurrentWitness = live.Digest
}

// RestoreQuarantinedWorktree moves an item's payload out of the vault: to destPath, or to the item's RestoreTarget
// when destPath is empty. The move is one atomic no-replace rename, so a destination that exists or appears during
// the restore is never replaced, and a writer still inside the checkout keeps writing into the restored files.
// It restores files only: the Git worktree registration, the session and a deleted branch are not recreated.
func (e *Engine) RestoreQuarantinedWorktree(ctx context.Context, id, destPath string) (string, error) {
	return e.restoreQuarantined(ctx, id, destPath, "")
}

// RestoreWorkspaceQuarantinedWorktree restores an item this workspace's Engine admitted. It is the Host path: the
// destination is always Core's choice under its worktree root, the item's original location when it is free, else a
// recovery directory. recovery reports the latter.
func (e *Engine) RestoreWorkspaceQuarantinedWorktree(ctx context.Context, id string) (restored string, recovery bool, err error) {
	restored, err = e.restoreQuarantined(ctx, id, "", e.workspace)
	if err != nil {
		return "", false, err
	}
	return restored, strings.HasPrefix(filepath.Base(restored), quarantineRecoveredPrefix), nil
}

func (e *Engine) restoreQuarantined(ctx context.Context, id, destPath, workspace string) (string, error) {
	if !validVaultItemName(id) {
		return "", fmt.Errorf("%w: invalid quarantine id %q", ErrInvalidCleanupOptions, id)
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
	if workspace != "" && item.Workspace != workspace {
		return "", ErrQuarantineItemNotFound
	}
	vaultDir := e.quarantineVaultDir()
	// Without an explicit destination Core tries the item's restore target, then a recovery directory: a restore
	// never fails only because the original location was recreated meanwhile.
	candidates := []string{item.RestoreTarget}
	if recovery := filepath.Join(e.worktreeRoot, quarantineRecoveredPrefix+strings.TrimLeft(id, ".")); recovery != item.RestoreTarget {
		candidates = append(candidates, recovery)
	}
	if strings.TrimSpace(destPath) != "" {
		dest := filepath.Clean(strings.TrimSpace(destPath))
		if !filepath.IsAbs(dest) {
			return "", fmt.Errorf("%w: restore destination must be an absolute path", ErrInvalidCleanupOptions)
		}
		candidates = []string{dest}
	}
	itemPath := filepath.Join(vaultDir, id)
	src := itemPath
	if item.Payload == QuarantinePayloadCheckout {
		src = filepath.Join(itemPath, quarantineCheckoutName)
	}
	var conflict error
	for _, dest := range candidates {
		if rel, err := filepath.Rel(vaultDir, dest); err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))) {
			return "", fmt.Errorf("%w: the destination is inside the quarantine vault", ErrQuarantineRestoreConflict)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", err
		}
		err := renameNoReplace(src, dest)
		switch {
		case err == nil:
			if item.Payload == QuarantinePayloadCheckout {
				// What is left is Core's metadata; if anything else appeared, the item stays and maintenance keeps it.
				_ = removeVaultMetadataDir(itemPath)
			}
			return dest, nil
		case errors.Is(err, errNoReplaceUnsupported):
			return "", ErrQuarantineRestoreUnsupported
		case isRenameConflict(err):
			conflict = fmt.Errorf("%w: %s: %v", ErrQuarantineRestoreConflict, dest, err)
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

// PruneQuarantinedWorktrees runs vault maintenance. It reports items due for the user's disposition and drifted
// ones, and reclaims items whose only content is Core's metadata. It never deletes or moves user data: age, capacity
// pressure and a matching witness are not authority to destroy a checkout.
func (e *Engine) PruneQuarantinedWorktrees(ctx context.Context) (QuarantinePruneResult, error) {
	var res QuarantinePruneResult
	if _, err := os.Lstat(e.quarantineVaultDir()); errors.Is(err, os.ErrNotExist) {
		return res, nil
	} else if err != nil {
		return res, err
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return res, err
	}
	defer lock.Release()
	rep, err := e.scanVaultLocked(true)
	if err != nil {
		return res, err
	}
	for _, item := range rep.Items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if vaultMetadataOnly(filepath.Join(e.quarantineVaultDir(), item.ID)) && removeVaultMetadataDir(filepath.Join(e.quarantineVaultDir(), item.ID)) == nil {
			res.Reclaimed = append(res.Reclaimed, item.ID)
			continue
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

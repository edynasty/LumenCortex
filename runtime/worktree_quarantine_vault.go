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
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
)

const (
	quarantineVaultDirName  = ".lc-quarantine-vault"
	quarantineVaultLockID   = "wt_quarantine_vault"
	quarantineStagingPrefix = ".staging-"
	quarantinePurgingPrefix = ".purging-"
	quarantineEntryPrefix   = "qv-"

	QuarantineStateStaging     = "staging"
	QuarantineStateQuarantined = "quarantined"
	QuarantineStateDrifted     = "drifted"

	DefaultQuarantineMaxEntries = 32
	DefaultQuarantineMaxBytes   = int64(256 << 20) // 256 MiB
	DefaultQuarantineRetention  = 7 * 24 * time.Hour

	quarantineVaultLockWait = 5 * time.Second
)

// QuarantineVaultConfig bounds the recoverable quarantine vault capacity and retention.
// Zero values use the defaults (32 entries, 256 MiB, 7 days).
type QuarantineVaultConfig struct {
	MaxEntries int
	MaxBytes   int64
	Retention  time.Duration
	Now        func() time.Time
}

func (e *Engine) vaultLimits() (maxEntries int, maxBytes int64, retention time.Duration, now func() time.Time) {
	maxEntries = e.quarantineVault.MaxEntries
	if maxEntries <= 0 {
		maxEntries = DefaultQuarantineMaxEntries
	}
	maxBytes = e.quarantineVault.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultQuarantineMaxBytes
	}
	retention = e.quarantineVault.Retention
	if retention <= 0 {
		retention = DefaultQuarantineRetention
	}
	now = e.quarantineVault.Now
	if now == nil {
		now = time.Now
	}
	return maxEntries, maxBytes, retention, now
}

// QuarantinedWorktree describes one detached checkout retained in Core's recoverable
// quarantine vault so late external-process writes (open FD or cwd) are never silently destroyed.
type QuarantinedWorktree struct {
	ID                string     `json:"id"`
	State             string     `json:"state"`
	SessionID         string     `json:"sessionId,omitempty"`
	Owner             string     `json:"owner,omitempty"`
	OriginalPath      string     `json:"originalPath"`
	QuarantineSource  string     `json:"quarantineSource,omitempty"`
	Branch            string     `json:"branch,omitempty"`
	Head              string     `json:"head,omitempty"`
	Mode              string     `json:"mode"`
	StatusDigest      string     `json:"statusDigest"`
	TreeWitnessDigest string     `json:"treeWitnessDigest"`
	CheckoutIdentity  string     `json:"checkoutIdentity,omitempty"`
	IgnoredFiles      []string   `json:"ignoredFiles,omitempty"`
	EntryCount        int        `json:"entryCount"`
	SizeBytes         int64      `json:"sizeBytes"`
	QuarantinedAt     time.Time  `json:"quarantinedAt"`
	DriftedAt         *time.Time `json:"driftedAt,omitempty"`
	CurrentWitness    string     `json:"currentWitness,omitempty"`
}

// QuarantinePruneResult summarizes one safe GC pass over the recoverable quarantine vault.
type QuarantinePruneResult struct {
	Pruned         []string `json:"pruned,omitempty"`
	Drifted        []string `json:"drifted,omitempty"`
	Kept           []string `json:"kept,omitempty"`
	ReclaimedBytes int64    `json:"reclaimedBytes,omitempty"`
}

func (e *Engine) quarantineVaultDir() string {
	return filepath.Join(e.worktreeRoot, quarantineVaultDirName)
}

func validQuarantineID(id string) bool {
	if !strings.HasPrefix(id, quarantineEntryPrefix) || len(id) <= len(quarantineEntryPrefix) {
		return false
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return false
	}
	return filepath.Base(id) == id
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
	tmp := filepath.Join(dir, "meta.json.tmp")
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
	return os.Rename(tmp, filepath.Join(dir, "meta.json"))
}

func readQuarantineMeta(dir string) (QuarantinedWorktree, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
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

func (e *Engine) vaultUsageLocked() (entries int, totalBytes int64, err error) {
	vaultDir := e.quarantineVaultDir()
	items, err := os.ReadDir(vaultDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	for _, item := range items {
		if !item.IsDir() || !strings.HasPrefix(item.Name(), quarantineEntryPrefix) {
			continue
		}
		entries++
		meta, err := readQuarantineMeta(filepath.Join(vaultDir, item.Name()))
		if err == nil && meta.SizeBytes > 0 {
			totalBytes += meta.SizeBytes
			continue
		}
		if w, werr := repository.ComputeWorktreeTreeWitness(filepath.Join(vaultDir, item.Name(), "checkout")); werr == nil && w.TotalBytes > 0 {
			totalBytes += w.TotalBytes
		}
	}
	return entries, totalBytes, nil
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
		_ = writeQuarantineMeta(entryDir, *meta)
	}
}

// stageAndCommitToVault moves a verified quarantined checkout into the recoverable quarantine vault,
// performs post-move witness verification to catch late external-process writes (open FD or cwd),
// and commits the entry before git prunes the detached registration.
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

	maxEntries, maxBytes, _, nowFn := e.vaultLimits()
	entries, usedBytes, err := e.vaultUsageLocked()
	if err != nil {
		return "", err
	}
	if entries+1 > maxEntries || usedBytes+status.TotalBytes > maxBytes {
		if _, err := e.pruneVaultLocked(ctx); err != nil {
			return "", err
		}
		entries, usedBytes, err = e.vaultUsageLocked()
		if err != nil {
			return "", err
		}
		if entries+1 > maxEntries || usedBytes+status.TotalBytes > maxBytes {
			return "", &WorktreeRefusal{Err: ErrQuarantineVaultFull, Inspection: plan.inspected}
		}
	}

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
		_ = os.RemoveAll(stagingDir)
		return "", fmt.Errorf("write staging metadata: %w", err)
	}
	if e.testHookBeforeVaultMove != nil {
		e.testHookBeforeVaultMove(quarantine, stagingDir)
	}
	stagingCheckout := filepath.Join(stagingDir, "checkout")
	if err := os.Rename(quarantine, stagingCheckout); err != nil {
		_ = os.RemoveAll(stagingDir)
		return "", fmt.Errorf("move checkout into quarantine vault: %w", err)
	}
	if e.testHookAfterVaultMove != nil {
		e.testHookAfterVaultMove(stagingCheckout)
	}
	afterWitness, werr := repository.ComputeWorktreeTreeWitness(stagingCheckout)
	if werr != nil || afterWitness.Unverifiable != "" || afterWitness.Digest != status.TreeWitness {
		// An external writer (open FD or cwd) modified the checkout after verifyQuarantine.
		// Roll back the staging rename so moveBack restores the checkout to its bound path.
		if rerr := os.Rename(stagingCheckout, quarantine); rerr != nil {
			return "", fmt.Errorf("%w: checkout drifted during vault commit and stays at %s: %v", ErrWorktreeOwnership, stagingCheckout, rerr)
		}
		_ = os.RemoveAll(stagingDir)
		changed := plan.inspected
		if afterWitness.Unverifiable != "" {
			changed.Unverifiable = afterWitness.Unverifiable
		}
		stale := ErrWorktreeChanged
		if plan.result.Discarded {
			stale = ErrDiscardStale
		}
		if werr != nil {
			return "", errors.Join(&WorktreeRefusal{Err: stale, Inspection: changed}, werr)
		}
		return "", &WorktreeRefusal{Err: stale, Inspection: changed}
	}

	meta.State = QuarantineStateQuarantined
	if err := writeQuarantineMeta(stagingDir, meta); err != nil {
		if rerr := os.Rename(stagingCheckout, quarantine); rerr != nil {
			return "", fmt.Errorf("%w: failed to commit vault metadata and checkout stays at %s: %v", ErrWorktreeOwnership, stagingCheckout, rerr)
		}
		_ = os.RemoveAll(stagingDir)
		return "", fmt.Errorf("commit quarantine metadata: %w", err)
	}
	finalDir := filepath.Join(vaultDir, entryID)
	if err := os.Rename(stagingDir, finalDir); err != nil {
		if rerr := os.Rename(stagingCheckout, quarantine); rerr != nil {
			return "", fmt.Errorf("%w: failed to publish vault entry and checkout stays at %s: %v", ErrWorktreeOwnership, stagingCheckout, rerr)
		}
		_ = os.RemoveAll(stagingDir)
		return "", fmt.Errorf("publish quarantine entry: %w", err)
	}
	return entryID, nil
}

// recoverStagedVaultEntries reverses any crashed `.staging-*` vault move for boundPath so
// recoverQuarantine can return the checkout to boundPath without deleting a single byte.
func (e *Engine) recoverStagedVaultEntries(ctx context.Context, boundPath string) error {
	vaultDir := e.quarantineVaultDir()
	if _, err := os.Lstat(vaultDir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()

	items, err := os.ReadDir(vaultDir)
	if err != nil {
		return err
	}
	for _, item := range items {
		if !item.IsDir() || !strings.HasPrefix(item.Name(), quarantineStagingPrefix) {
			continue
		}
		stagingDir := filepath.Join(vaultDir, item.Name())
		meta, err := readQuarantineMeta(stagingDir)
		if err != nil {
			continue
		}
		if meta.OriginalPath == "" || !sameDirectory(meta.OriginalPath, boundPath) {
			continue
		}
		stagingCheckout := filepath.Join(stagingDir, "checkout")
		if _, statErr := os.Lstat(stagingCheckout); statErr == nil {
			if meta.QuarantineSource == "" {
				return fmt.Errorf("%w: staged checkout at %s has no quarantine source", ErrWorktreeOwnership, stagingCheckout)
			}
			if _, srcErr := os.Lstat(meta.QuarantineSource); !errors.Is(srcErr, os.ErrNotExist) {
				return fmt.Errorf("%w: cannot recover staged checkout %s because %s exists", ErrWorktreeOwnership, stagingCheckout, meta.QuarantineSource)
			}
			if err := os.Rename(stagingCheckout, meta.QuarantineSource); err != nil {
				return fmt.Errorf("%w: recover staged checkout %s: %v", ErrWorktreeOwnership, stagingCheckout, err)
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		_ = os.RemoveAll(stagingDir)
	}
	return nil
}

// ListQuarantinedWorktrees returns all committed entries in the recoverable quarantine vault,
// refreshing live tree-witness drift status so late external-process writes are immediately visible.
func (e *Engine) ListQuarantinedWorktrees(ctx context.Context) ([]QuarantinedWorktree, error) {
	vaultDir := e.quarantineVaultDir()
	if _, err := os.Lstat(vaultDir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	_, _, _, nowFn := e.vaultLimits()
	now := nowFn().UTC()
	items, err := os.ReadDir(vaultDir)
	if err != nil {
		return nil, err
	}
	var out []QuarantinedWorktree
	for _, item := range items {
		if !item.IsDir() || !strings.HasPrefix(item.Name(), quarantineEntryPrefix) {
			continue
		}
		entryDir := filepath.Join(vaultDir, item.Name())
		meta, err := readQuarantineMeta(entryDir)
		if err != nil {
			continue
		}
		e.refreshEntryWitnessLocked(entryDir, &meta, now)
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].QuarantinedAt.Equal(out[j].QuarantinedAt) {
			return out[i].QuarantinedAt.After(out[j].QuarantinedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// InspectQuarantinedWorktree returns live witness status for one vaulted checkout.
func (e *Engine) InspectQuarantinedWorktree(ctx context.Context, id string) (QuarantinedWorktree, error) {
	if !validQuarantineID(id) {
		return QuarantinedWorktree{}, fmt.Errorf("%w: invalid quarantine id %q", ErrInvalidCleanupOptions, id)
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	defer lock.Release()

	entryDir := filepath.Join(e.quarantineVaultDir(), id)
	meta, err := readQuarantineMeta(entryDir)
	if err != nil {
		return QuarantinedWorktree{}, err
	}
	_, _, _, nowFn := e.vaultLimits()
	e.refreshEntryWitnessLocked(entryDir, &meta, nowFn().UTC())
	return meta, nil
}

func (e *Engine) refreshEntryWitnessLocked(entryDir string, meta *QuarantinedWorktree, now time.Time) {
	checkout := filepath.Join(entryDir, "checkout")
	live, err := repository.ComputeWorktreeTreeWitness(checkout)
	if err != nil || live.Unverifiable != "" || live.Digest != meta.TreeWitnessDigest {
		e.markEntryDriftedLocked(entryDir, meta, live.Digest, now)
		return
	}
	meta.CurrentWitness = live.Digest
}

// RestoreQuarantinedWorktree moves a vaulted checkout back to destPath (or its original path when
// destPath is empty). It refuses to overwrite or nest into an existing destination path.
func (e *Engine) RestoreQuarantinedWorktree(ctx context.Context, id, destPath string) (string, error) {
	if !validQuarantineID(id) {
		return "", fmt.Errorf("%w: invalid quarantine id %q", ErrInvalidCleanupOptions, id)
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Release()

	entryDir := filepath.Join(e.quarantineVaultDir(), id)
	meta, err := readQuarantineMeta(entryDir)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(destPath) == "" {
		destPath = meta.OriginalPath
	}
	destPath = filepath.Clean(strings.TrimSpace(destPath))
	if destPath == "" || destPath == "." {
		return "", fmt.Errorf("%w: restore destination path is required", ErrInvalidCleanupOptions)
	}
	if _, err := os.Lstat(destPath); !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: restore destination already exists: %s", ErrWorktreeOwnership, destPath)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", err
	}
	checkout := filepath.Join(entryDir, "checkout")
	if err := os.Rename(checkout, destPath); err != nil {
		return "", fmt.Errorf("restore quarantined checkout: %w", err)
	}
	_ = os.RemoveAll(entryDir)
	return destPath, nil
}

// PurgeQuarantinedWorktree permanently deletes a vaulted checkout only when its live tree witness
// matches expectTreeWitness both before and immediately prior to unlinking (witness CAS).
func (e *Engine) PurgeQuarantinedWorktree(ctx context.Context, id, expectTreeWitness string) error {
	if !validQuarantineID(id) || strings.TrimSpace(expectTreeWitness) == "" {
		return fmt.Errorf("%w: valid quarantine id and expectTreeWitness are required", ErrInvalidCleanupOptions)
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()

	_, _, _, nowFn := e.vaultLimits()
	now := nowFn().UTC()
	vaultDir := e.quarantineVaultDir()
	entryDir := filepath.Join(vaultDir, id)
	meta, err := readQuarantineMeta(entryDir)
	if err != nil {
		return err
	}
	checkout := filepath.Join(entryDir, "checkout")
	live, err := repository.ComputeWorktreeTreeWitness(checkout)
	if err != nil {
		return err
	}
	if live.Unverifiable != "" {
		return ErrWorktreeUnbindable
	}
	if live.Digest != expectTreeWitness {
		if live.Digest != meta.TreeWitnessDigest {
			e.markEntryDriftedLocked(entryDir, &meta, live.Digest, now)
		}
		return ErrWorktreeChanged
	}

	purgingDir := filepath.Join(vaultDir, quarantinePurgingPrefix+id)
	if err := os.Rename(entryDir, purgingDir); err != nil {
		return err
	}
	recheck, rerr := repository.ComputeWorktreeTreeWitness(filepath.Join(purgingDir, "checkout"))
	if rerr != nil || recheck.Unverifiable != "" || recheck.Digest != expectTreeWitness {
		_ = os.Rename(purgingDir, entryDir)
		e.markEntryDriftedLocked(entryDir, &meta, recheck.Digest, now)
		return ErrWorktreeChanged
	}
	return os.RemoveAll(purgingDir)
}

// PruneQuarantinedWorktrees runs witness-verified safe GC over expired vault entries.
// Entries that have not reached retention or whose live tree witness drifted from their
// quarantined witness are NEVER auto-deleted.
func (e *Engine) PruneQuarantinedWorktrees(ctx context.Context) (QuarantinePruneResult, error) {
	vaultDir := e.quarantineVaultDir()
	if _, err := os.Lstat(vaultDir); errors.Is(err, os.ErrNotExist) {
		return QuarantinePruneResult{}, nil
	} else if err != nil {
		return QuarantinePruneResult{}, err
	}
	lock, err := e.acquireQuarantineVaultLock(ctx)
	if err != nil {
		return QuarantinePruneResult{}, err
	}
	defer lock.Release()
	return e.pruneVaultLocked(ctx)
}

func (e *Engine) pruneVaultLocked(ctx context.Context) (QuarantinePruneResult, error) {
	var res QuarantinePruneResult
	vaultDir := e.quarantineVaultDir()
	items, err := os.ReadDir(vaultDir)
	if errors.Is(err, os.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	_, _, retention, nowFn := e.vaultLimits()
	now := nowFn().UTC()
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if !item.IsDir() || !strings.HasPrefix(item.Name(), quarantineEntryPrefix) {
			continue
		}
		id := item.Name()
		entryDir := filepath.Join(vaultDir, id)
		meta, err := readQuarantineMeta(entryDir)
		if err != nil {
			res.Kept = append(res.Kept, id)
			continue
		}
		if meta.State != QuarantineStateQuarantined {
			res.Drifted = append(res.Drifted, id)
			continue
		}
		if now.Sub(meta.QuarantinedAt) < retention {
			res.Kept = append(res.Kept, id)
			continue
		}
		checkout := filepath.Join(entryDir, "checkout")
		live, werr := repository.ComputeWorktreeTreeWitness(checkout)
		if werr != nil || live.Unverifiable != "" || live.Digest != meta.TreeWitnessDigest {
			e.markEntryDriftedLocked(entryDir, &meta, live.Digest, now)
			res.Drifted = append(res.Drifted, id)
			continue
		}
		purgingDir := filepath.Join(vaultDir, quarantinePurgingPrefix+id)
		if err := os.Rename(entryDir, purgingDir); err != nil {
			res.Kept = append(res.Kept, id)
			continue
		}
		recheck, rerr := repository.ComputeWorktreeTreeWitness(filepath.Join(purgingDir, "checkout"))
		if rerr != nil || recheck.Unverifiable != "" || recheck.Digest != meta.TreeWitnessDigest {
			_ = os.Rename(purgingDir, entryDir)
			e.markEntryDriftedLocked(entryDir, &meta, recheck.Digest, now)
			res.Drifted = append(res.Drifted, id)
			continue
		}
		if err := os.RemoveAll(purgingDir); err != nil {
			res.Kept = append(res.Kept, id)
			continue
		}
		res.Pruned = append(res.Pruned, id)
		res.ReclaimedBytes += meta.SizeBytes
	}
	return res, nil
}

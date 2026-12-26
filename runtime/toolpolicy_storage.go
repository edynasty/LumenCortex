package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/editing"
)

// dir is the only write target. Older versions stored the same policy next to
// the history at external or custom. A host-selected RepoDir has neither fallback.
type toolPolicyLocation struct {
	dir, external, custom string
}

func stablePolicyDir(stateRoot, key string) string {
	return filepath.Join(filepath.Dir(stateRoot), "tool-policies", key)
}

func (l toolPolicyLocation) stored() (toolPolicyFile, bool, error) {
	if l.external != "" {
		for _, path := range []string{filepath.Dir(l.dir), l.dir} {
			if err := checkStateEntry(path, true); err != nil {
				return toolPolicyFile{}, false, fmt.Errorf("%w: %v", ErrToolPolicyUnavailable, err)
			}
		}
	}
	current, found, err := readStoredToolPolicy(l.dir)
	if err != nil || l.external == "" {
		return current, found, err
	}
	if !found {
		current, found, err = readStoredToolPolicy(l.external)
		if err != nil {
			return toolPolicyFile{}, false, err
		}
	}
	if l.custom == "" {
		return current, found, nil
	}
	old, exists, err := readStoredToolPolicy(l.custom)
	if err != nil || !exists {
		return current, found, err
	}
	if found {
		if current.CustomDigest != old.Digest && current.Digest != old.Digest {
			return toolPolicyFile{}, false, fmt.Errorf("%w: conflicting tool policies at the configured and fixed locations", ErrToolPolicyUnavailable)
		}
		return current, true, nil
	}
	return old, true, nil
}

// Only a write-capable Open can carry an older custom record. Unlike the
// default and project-local fallbacks it would become undiscoverable after a
// storage.dir change. Preserve its revision and Desktop migration evidence.
func (l toolPolicyLocation) carryCustom() error {
	if l.custom == "" {
		return nil
	}
	toolPolicyMu.Lock()
	defer toolPolicyMu.Unlock()
	old, found, err := readStoredToolPolicy(l.custom)
	if err != nil || !found {
		return err
	}
	current, _, err := l.stored()
	if err != nil || current.CustomDigest == old.Digest {
		return err
	}
	if current.Digest != old.Digest {
		return ErrToolPolicyUnavailable
	}
	if old.LegacyDigest != "" {
		if err := writeToolPolicyMarker(l.dir, &toolPolicyMarker{
			SourcePath: old.LegacyPath, SourceDigest: old.LegacyDigest, Revision: old.Revision, ImportedAt: old.MigratedAt,
		}); err != nil {
			return err
		}
	}
	old.CustomDigest = old.Digest
	return writeToolPolicyFile(l.dir, &old)
}

// CheckToolPolicyStorageChange is the read-only precondition for publishing a
// global configuration. Unlike the fixed default, a previous custom root may
// hold policies for workspaces this version of Core has not opened yet. Do not
// strand them. The caller serializes config changes and still checks its CAS.
func CheckToolPolicyStorageChange(ctx context.Context, oldDir, newDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if oldDir == "" || oldDir == newDir {
		return nil
	}
	oldRoot, err := config.StorageDir(oldDir)
	if err != nil {
		return err
	}
	newRoot, err := config.StorageDir(newDir)
	if err != nil {
		return err
	}
	root, err := stateRoot()
	if err != nil {
		return err
	}
	old := filepath.Join(editing.CanonicalPath(oldRoot), "workspaces")
	if sameDirectory(old, root) || newRoot != "" && sameDirectory(old, filepath.Join(editing.CanonicalPath(newRoot), "workspaces")) {
		return nil
	}
	toolPolicyMu.Lock()
	defer toolPolicyMu.Unlock()
	if err := checkStateEntry(old, true); err != nil {
		return err
	}
	dir, err := os.Open(old)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	// Inspect only immediate workspace children and two fixed filenames,
	// never their history, lock files or other state.
	const maxWorkspaceEntries = 4096
	seen := 0
	for {
		batch, readErr := dir.ReadDir(64)
		for _, child := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			seen++
			if seen > maxWorkspaceEntries || child.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: cannot verify the previous storage.dir", ErrToolPolicyUnavailable)
			}
			if !child.IsDir() {
				continue
			}
			old, exists, err := readStoredToolPolicy(filepath.Join(dir.Name(), child.Name()))
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			fixed := stablePolicyDir(root, child.Name())
			if err := checkStateEntry(filepath.Dir(fixed), true); err != nil {
				return err
			}
			if err := checkStateEntry(fixed, true); err != nil {
				return err
			}
			current, ok, err := readStoredToolPolicy(fixed)
			if err != nil || !ok || current.CustomDigest != old.Digest {
				return fmt.Errorf("%w: open workspace %q with its previous storage.dir to preserve its tool policy before changing storage", ErrToolPolicyUnavailable, child.Name())
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

// filePerm is the mode of a saved file. It holds {env:NAME}/{secret:NAME} references and headers,
// not keys, but headers may carry tokens, so it is private to the user.
const (
	filePerm = 0o600
	dirPerm  = 0o700
)

// saveLockWait bounds the wait for another Save of the same file.
const saveLockWait = 5 * time.Second

// ErrSaveUnpublished marks a Save failure that occurred strictly before the atomic rename publish
// step (the temporary file was removed and the target file on disk was not modified, Opus O03).
var ErrSaveUnpublished = safefs.ErrSaveUnpublished

// Save validates cfg against the schema and writes it to path. It is the only way core writes
// lumencortex.json.
//
// expectedDigest is the Document.Digest the caller read, or "" when the file did not exist. If the
// digest of the file now on disk differs, nothing is written and ErrConflict results, so a
// concurrent writer is never silently overwritten. Literal API keys and every other schema
// violation fail with ErrInvalidConfig before anything is touched.
//
// Savers of one file are serialized by an advisory lock outside the workspace, so the digest check
// and the rename are one step among Save callers (Desktop, the CLI). The document goes to a
// temporary file in the same directory, is flushed, then renamed over path: a crash leaves the old
// or the new file, never a mix, and a failure removes the temporary file. A writer that bypasses
// Save is caught by the digest check but can still race the rename itself.
//
// It returns the digest of the written file.
func Save(path string, cfg File, expectedDigest string) (string, error) {
	return saveConfig(path, cfg, expectedDigest, false)
}

func saveConfig(path string, cfg File, expectedDigest string, legacyMigration bool) (string, error) {
	return safefs.RetryUnpublishedCatalogSave(context.Background(), func() (string, error) { return saveConfigOnce(path, cfg, expectedDigest, legacyMigration) })
}
func saveConfigOnce(path string, cfg File, expectedDigest string, legacyMigration bool) (string, error) {
	p := safefs.NewPublication(path, expectedDigest, "")
	if err := Validate(cfg); err != nil {
		return "", p.Rejected("validate", err)
	}
	raw, err := marshalFile(cfg)
	if err != nil {
		return "", p.Rejected("marshal", err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", p.Rejected("resolve-target", err)
	}
	// Only a workspace can omit a package to inherit another protocol. A
	// global provider without a package is always Chat Completions.
	if gd, e := GlobalDir(); e == nil && path == filepath.Join(gd, FileName) {
		if err := validatePromptCaches(cfg.Providers, true); err != nil {
			return "", p.Rejected("validate", err)
		}
	}
	// Check the authorized document's fixed original entry BEFORE any legacy
	// final-component resolution. An enrolled writer must use the pinned leaf.
	original := path
	if d, e := safefs.CanonicalCatalogDirectory(filepath.Dir(path)); e == nil {
		original = filepath.Join(d, filepath.Base(path))
		path = original
	} else {
		return "", p.Rejected("configured-parent", e)
	}
	if t, exists, e := participatingGlobal(original); e != nil {
		return "", p.Rejected("trust-participant", e)
	} else if exists {
		defer t.Close()
		u, e := lockSave(original)
		if e != nil {
			return "", p.Rejected("lock", e)
		}
		defer u()
		q, e := t.saveMode(context.Background(), raw, expectedDigest, legacyMigration)
		if e != nil {
			return "", e
		}
		return q.Target, nil
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	p.Document, p.Target = path, Digest(raw)
	unlock, err := lockSave(path)
	if err != nil {
		return "", p.Rejected("lock", err)
	}
	defer unlock()
	if err := checkDigest(path, expectedDigest); err != nil {
		if errors.Is(err, ErrConflict) {
			return "", p.Conflict(err)
		}
		return "", p.Rejected("read-current", err)
	}
	if t, exists, e := participatingGlobal(path); e != nil {
		return "", p.Rejected("trust-participant", e)
	} else if exists {
		defer t.Close()
		q, e := t.saveMode(context.Background(), raw, expectedDigest, legacyMigration)
		if e != nil {
			return "", e
		}
		return q.Target, nil
	}
	p, err = safefs.PublishDocument(p, raw)
	if err != nil {
		return "", err
	}
	return p.Target, nil
}

// lockSave takes the per-file save lock. The lock file lives in the user's cache directory, named
// by the hash of the target path, so it never appears in a workspace or the config directory. It
// is not the shared temporary directory, where another local user could create the lock
// directory first and plant files or symlinks in it.
func lockSave(path string) (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("config save: lock: %w", err)
	}
	sum := sha256.Sum256([]byte(path))
	dir := filepath.Join(cache, appDirName, "config-locks")
	id := hex.EncodeToString(sum[:16])
	deadline := time.Now().Add(saveLockWait)
	for {
		l, err := runlock.TryAcquire(dir, id)
		if err == nil {
			return func() { _ = l.Release() }, nil
		}
		if !errors.Is(err, runlock.ErrHeld) {
			return nil, fmt.Errorf("config save: lock: %w", err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("config save: %s is being saved by another process", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func checkDigest(path, expected string) error {
	current := ""
	raw, err := readBounded(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return fmt.Errorf("config save: reading current %s: %w", path, err)
	default:
		current = Digest(raw)
	}
	if current != expected {
		return fmt.Errorf("%w: %s", ErrConflict, path)
	}
	return nil
}

func marshalFile(cfg File) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	return buf.Bytes(), nil
}

package config

import (
	"errors"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"runtime"
)

// SaveWorkspace binds a caller already authorized for this canonical workspace
// to its own physical parent and fixed filename, not the destination of a link.
func SaveWorkspace(path string, cfg File, expected string) (string, error) {
	q := safefs.NewPublication(path, expected, "")
	if !isConfigName(filepath.Base(path)) {
		return "", q.Rejected("workspace-entry", ErrInvalidConfig)
	}
	path, e := configSavePath(path)
	if e != nil {
		return "", q.Rejected("select-document", e)
	}
	q.Document = path
	if e := validateForPath(path, cfg); e != nil {
		return "", q.Rejected("validate", e)
	}
	if len(cfg.Providers) > 0 {
		gd, err := GlobalDir()
		if err != nil {
			return "", q.Rejected("resolve-global-identity", err)
		}
		global, err := ReadDocument(filepath.Join(gd, FileName))
		if err != nil {
			return "", q.Rejected("read-global", err)
		}
		if isTrusted(filepath.Dir(path), global.File.TrustedWorkspaces) {
			if _, err := mergedCatalog(global.File.Providers, cfg.Providers, path); err != nil {
				return "", q.Rejected("validate", err)
			}
		}
	}
	raw, e := marshalFile(cfg)
	if e != nil {
		return "", q.Rejected("marshal", e)
	}
	// The strong pinned-write path is a local Unix primitive. On other platforms
	// refuse alias-unsafe mutation rather than grant another document's authority.
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		// Managed cold persistence is unavailable on this platform. Preserve the
		// ordinary compatibility writer without giving it managed authority; refuse
		// a present linked leaf or a known Global alias, independently of enrollment.
		if st, er := os.Lstat(path); er == nil && (st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular()) {
			return "", q.Rejected("workspace-entry", ErrInvalidConfig)
		}
		if gd, er := GlobalDir(); er != nil {
			return "", q.Rejected("global-identity", er)
		} else if a, er := os.Stat(filepath.Dir(path)); er == nil {
			if b, er := os.Stat(gd); er == nil && os.SameFile(a, b) {
				return "", q.Rejected("workspace-is-global", ErrInvalidConfig)
			}
		}
		return Save(path, cfg, expected)
	}
	p, e := safefs.PinCatalogDocument(path)
	if e != nil {
		return "", q.Rejected("pin-workspace", e)
	}
	defer p.Close()
	gd, e := GlobalDir()
	if e != nil {
		return "", q.Rejected("resolve-global-identity", e)
	}
	gd, e = safefs.CanonicalCatalogDirectory(gd)
	if e != nil {
		return "", q.Rejected("global-identity", e)
	}
	if id, er := safefs.PhysicalCatalogDirectory(gd); er == nil && id == p.ParentID() {
		return "", q.Rejected("workspace-is-global", ErrInvalidConfig)
	} else if er != nil && !errors.Is(er, os.ErrNotExist) {
		return "", q.Rejected("global-identity", er)
	}
	u, e := lockSave(path)
	if e != nil {
		return "", q.Rejected("lock", e)
	}
	defer u()
	b, present, e := p.Read(maxFileBytes)
	if e != nil {
		return "", q.Rejected("physical-workspace-read", e)
	}
	d := ""
	if present {
		d = Digest(b)
	}
	if d != expected {
		return "", q.Conflict(ErrConflict)
	}
	raw, e = encodeConfig(path, b, raw)
	if e != nil {
		return "", q.Rejected("encode", e)
	}
	q.Target = Digest(raw)
	q, e = p.Publish(q, raw)
	if e != nil {
		return "", e
	}
	return q.Target, nil
}

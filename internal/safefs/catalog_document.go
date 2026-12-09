package safefs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

// CatalogDocumentAddress names only an already-enrolled machine-local participant.
// Discovering this address or the presence of a sidecar is never deployment permission.
func CatalogDocumentAddress(doc, role string) (meta, key string, err error) {
	if !filepath.IsAbs(doc) || (role != "trust" && role != "scope") {
		return "", "", ErrCatalogIdentity
	}
	parent, e := PhysicalCatalogDirectory(filepath.Dir(doc))
	if e != nil {
		return "", "", e
	}
	home := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(home) {
		u, e := os.UserHomeDir()
		if e != nil {
			return "", "", e
		}
		home = filepath.Join(u, ".local", "state")
	}
	h := sha256.Sum256([]byte("lc.catalog.document-address.v2\x00" + role + "\x00" + parent + "\x00" + filepath.Base(doc)))
	key = hex.EncodeToString(h[:])
	meta = filepath.Join(home, "lumencortex", "catalog-authorities-v2", role, key)
	return meta, key, nil
}
func CatalogParticipantExists(meta string) (bool, error) {
	st, e := os.Lstat(meta)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return false, ErrCatalogIdentity
	}
	return true, nil
}

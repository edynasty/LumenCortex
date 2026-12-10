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

// CanonicalCatalogDirectory resolves a configured application-directory spelling,
// including a missing suffix below a verified existing directory. It never follows
// a document leaf, treats a dangling alias as absent, or creates any entry.
func CanonicalCatalogDirectory(dir string) (string, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return "", ErrCatalogIdentity
	}
	p := dir
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			info, er := os.Stat(resolved)
			if er != nil {
				return "", er
			}
			if !info.IsDir() {
				return "", ErrCatalogIdentity
			}
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if _, le := os.Lstat(p); !errors.Is(le, os.ErrNotExist) {
			if le != nil {
				return "", le
			}
			return "", ErrCatalogIdentity
		}
		up := filepath.Dir(p)
		if up == p {
			return "", err
		}
		tail = append(tail, filepath.Base(p))
		p = up
	}
}

// PinCatalogAliasParticipant does not derive authority from a path alias. The caller
// already selected a document. Pin its physical parent before a publication and
// compare that same directory descriptor plus fixed entry name with the receipt.
func PinCatalogAliasParticipant(path string) (*os.File, string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, "", ErrCatalogIdentity
	}
	dir, err := CanonicalCatalogDirectory(filepath.Dir(path))
	if err != nil {
		return nil, "", err
	}
	file, err := os.Open(dir)
	if err != nil {
		return nil, "", err
	}
	info, err := file.Stat()
	if err != nil || !info.IsDir() {
		file.Close()
		return nil, "", ErrCatalogIdentity
	}
	return file, filepath.Base(path), nil
}
func SameCatalogParticipant(held *os.File, name, path string) bool {
	if held == nil || name == "" || name != filepath.Base(path) {
		return false
	}
	other, otherName, e := PinCatalogAliasParticipant(path)
	if e != nil {
		return false
	}
	defer other.Close()
	a, e := held.Stat()
	b, f := other.Stat()
	return otherName == name && e == nil && f == nil && os.SameFile(a, b)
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

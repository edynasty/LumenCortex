//go:build !darwin && !linux

package safefs

import (
	"os"
	"path/filepath"
)

// Compatibility document writes do not enable v2 managed Catalog persistence.
// Never convert unsupported directory synchronization into a false success.
func openPublicationDirectory(path string) (*os.File, error) { return os.Open(path) }
func createPublicationTemp(parent *os.File, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(parent.Name(), name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}
func renamePublicationTemp(parent *os.File, from, to string) error {
	return os.Rename(filepath.Join(parent.Name(), from), filepath.Join(parent.Name(), to))
}
func discardPublicationTemp(parent *os.File, name string) error {
	return os.Remove(filepath.Join(parent.Name(), name))
}
func syncPublicationDirectory(parent *os.File) error { return parent.Sync() }

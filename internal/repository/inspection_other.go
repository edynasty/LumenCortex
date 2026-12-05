//go:build !darwin && !linux

package repository

// rootIdentity is unavailable without an openat-based confined reader on this platform.
func rootIdentity(string) (uint64, uint64, error) {
	return 0, 0, refuse("platform_unsupported")
}

// readObservedFile is unavailable on this platform: an inspection is refused rather than read without confinement.
func readObservedFile(string, witnessRoot, string, *int64) (observedFile, error) {
	return observedFile{}, refuse("platform_unsupported")
}

// entryIdentity has no portable device, inode or ctime here; the witness keeps path, mode, size and mtime.
func entryIdentity(string) string { return "" }

// rootEntryIdentity has no portable directory identity here.
func rootEntryIdentity(string) string { return "" }

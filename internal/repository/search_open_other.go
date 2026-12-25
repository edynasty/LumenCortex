//go:build !darwin && !linux

package repository

import "os"

const searchOpenFlags = 0

// Protected identities are still checked with os.SameFile on these platforms.
func searchHardLink(os.FileInfo) bool { return false }

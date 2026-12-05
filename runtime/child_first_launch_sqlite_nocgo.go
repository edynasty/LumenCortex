//go:build !cgo

package runtime

// The non-CGO SQLite driver cannot execute transactions or return SQLite result codes.
func isSQLiteTriggerConstraint(error) bool { return false }

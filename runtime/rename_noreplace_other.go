//go:build !darwin && !linux

package runtime

// renameNoReplace has no atomic no-replace primitive wired on this platform; callers fail closed.
func renameNoReplace(string, string) error { return errNoReplaceUnsupported }

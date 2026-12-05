//go:build !darwin && !linux

package runtime

// renameAtNoReplace has no atomic no-replace primitive wired on this platform; callers fail closed.
func renameAtNoReplace(int, string, int, string, string, string) error {
	return errNoReplaceUnsupported
}

// renameNoReplace has no atomic no-replace primitive wired on this platform; callers fail closed.
func renameNoReplace(string, string) error { return errNoReplaceUnsupported }

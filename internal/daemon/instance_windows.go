//go:build windows

package daemon

func ensurePrivateDirOwned(string) error { return ErrWindowsIPCNotAuthorized }

func removeStaleSocketSafe(string) error { return ErrWindowsIPCNotAuthorized }

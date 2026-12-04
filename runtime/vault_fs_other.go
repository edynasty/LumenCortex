//go:build !unix

package runtime

func closeDirFD(int) {}

func openDirNoFollow(string) (int, error) { return -1, errNoReplaceUnsupported }

func openDirAtNoFollow(int, string) (int, error) { return -1, errNoReplaceUnsupported }

func openDirResolve(string) (int, error) { return -1, errNoReplaceUnsupported }

func sameDirFD(int, int) (bool, error) { return false, errNoReplaceUnsupported }

func sameDeviceFD(int, int) (bool, error) { return false, errNoReplaceUnsupported }

func fdInsideDirFD(int, int) (bool, error) { return true, errNoReplaceUnsupported }

func entryIdentityAt(int, string) (string, error) { return "", errNoReplaceUnsupported }

func readRegularFileAtNoFollow(int, string, int64) ([]byte, string, error) {
	return nil, "", errNoReplaceUnsupported
}

func writeFileExclusiveNoReplaceAt(int, string, []byte, func(int, string, int, string, string, string) error, string) (string, error) {
	return "", errNoReplaceUnsupported
}

func unlinkRegularAtIfSame(int, string, string) error { return errNoReplaceUnsupported }

func ensurePrivateDirAt(int, string) (int, error) { return -1, errNoReplaceUnsupported }

func openPrivateDir(string, bool) (int, error) { return -1, errNoReplaceUnsupported }

func readDirNamesFromFD(int) ([]string, error) { return nil, errNoReplaceUnsupported }

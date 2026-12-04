//go:build !unix

package runtime

func closeDirFD(int) {}

func openDirNoFollow(string) (int, error) { return -1, errNoReplaceUnsupported }

func openDirAtNoFollow(int, string) (int, error) { return -1, errNoReplaceUnsupported }

func openDirResolve(string) (int, error) { return -1, errNoReplaceUnsupported }

func sameDirFD(int, int) (bool, error) { return false, errNoReplaceUnsupported }

func sameDeviceFD(int, int) (bool, error) { return false, errNoReplaceUnsupported }

func fdInsideDirFD(int, int) (bool, error) { return true, errNoReplaceUnsupported }

func readRegularFileAtNoFollow(int, string, int64) ([]byte, error) {
	return nil, errNoReplaceUnsupported
}

func writeFileExclusiveNoReplaceAt(int, string, []byte, func(int, string, int, string, string, string) error, string) error {
	return errNoReplaceUnsupported
}

func unlinkRegularAt(int, string) error { return errNoReplaceUnsupported }

func readDirNamesFromFD(int) ([]string, error) { return nil, errNoReplaceUnsupported }

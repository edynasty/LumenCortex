package runtime

import (
	"os"

	"golang.org/x/sys/windows"
)

const stateOpenFlags = 0

// Windows FileInfo does not expose the link count. Match the handle to the
// checked entry before trusting its metadata.
func stateHardLink(path string, info os.FileInfo) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return true
	}
	var attrs windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &attrs) != nil || attrs.NumberOfLinks != 1
}

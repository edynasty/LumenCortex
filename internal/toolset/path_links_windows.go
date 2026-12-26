package toolset

import (
	"os"

	"golang.org/x/sys/windows"
)

// Windows FileInfo lacks a link count. Trust the handle only for the same file.
func mayHaveLinks(path string, info os.FileInfo) bool {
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

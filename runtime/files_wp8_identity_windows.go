//go:build windows

package runtime

import (
	"os"
	"syscall"

	"github.com/edynasty/LumenCortex/internal/repository"
)

// Read the directory identity from the live handle, not the spelled path.
func wp8CheckoutRootIdentity(root string) string {
	file, err := os.Open(root)
	if err != nil {
		return ""
	}
	defer file.Close()
	var data syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &data) != nil || data.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return ""
	}
	id := uint64(data.FileIndexHigh)<<32 | uint64(data.FileIndexLow)
	if id == 0 {
		return ""
	}
	return repository.CheckoutIdentityOf(uint64(data.VolumeSerialNumber), id)
}

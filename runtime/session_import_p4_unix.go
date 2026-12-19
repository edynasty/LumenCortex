//go:build unix

package runtime

import (
	"os"

	"github.com/edynasty/LumenCortex/internal/safefs"
	"golang.org/x/sys/unix"
)

// safefs.Open walks even the absolute root from / with openat(O_NOFOLLOW).
// OpenRegular does the same below it, nonblocking, and rejects hard links.
func openImportRoot(root string) (*safefs.Root, error) {
	return safefs.Open(root)
}

func importFileIdentity(f *os.File) (importFileStamp, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return importFileStamp{}, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size < 0 || st.Size > maxHostImportBytes {
		return importFileStamp{}, ErrImportSourceNotFound
	}
	// ctime also changes on a same-size rewrite with a restored mtime.
	return importFileStamp{
		Device: uint64(st.Dev), Inode: uint64(st.Ino), Size: st.Size,
		Modified: st.Mtim.Nano(), Changed: st.Ctim.Nano(),
	}, nil
}

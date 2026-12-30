//go:build unix

package runtime

import (
	"fmt"

	"github.com/edynasty/LumenCortex/internal/acpclient"
	"golang.org/x/sys/unix"
)

// ctime changes even for a same-size rewrite with a restored mtime. Unlike
// reading hundreds of MB on every permission, stat does not perturb atime.
func dispatchExecutableID(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", acpclient.ErrMissing
	}
	return fmt.Sprintf("%s:%d:%d:%d", statFileIdentity(&st), st.Size, st.Mtim.Nano(), st.Ctim.Nano()), nil
}

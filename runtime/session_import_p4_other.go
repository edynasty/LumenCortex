//go:build !unix

package runtime

import (
	"os"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

func openImportRoot(string) (*safefs.Root, error) {
	return nil, ErrHostImportUnsupported
}

func importFileIdentity(*os.File, int64) (importFileStamp, error) {
	return importFileStamp{}, ErrHostImportUnsupported
}

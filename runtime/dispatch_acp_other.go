//go:build !unix

package runtime

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"

	"github.com/edynasty/LumenCortex/internal/acpclient"
)

func dispatchExecutableID(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", acpclient.ErrMissing
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", acpclient.ErrMissing
	}
	h := sha256.New()
	if n, err := io.Copy(h, file); err != nil || n != info.Size() {
		return "", acpclient.ErrSetup
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

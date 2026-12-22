package hostipc

import (
	"fmt"
	"os"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/daemontest"
)

// TestMain provides the pinned lcx-go (built when LCX_WAVE0_DAEMON is unset), so the daemon tests run
// under a plain `go test ./...` instead of skipping (DT-08).
func TestMain(m *testing.M) {
	removeBinary, err := daemontest.EnsureBinary()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	removeBinary()
	os.Exit(code)
}

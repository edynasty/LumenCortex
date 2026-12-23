package evalruntime

import (
	"testing"

	"github.com/edynasty/LumenCortex/internal/streambuf"
)

// Raw output a cell or worker wrote is reported once, with a marker where the middle was cut.
func TestSnapshotTextHoldsTheOutputOnce(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"hi\n":                   "hi\n",
		"0123456789":             "0123456789",
		"0123456789abcdefghij":   "0123456789abcdefghij",
		"0123456789abcdefghijkl": "0123456789ab\n... [truncated 2 bytes] ...\nefghijkl",
	} {
		b := streambuf.New(12, 8)
		_, _ = b.Write([]byte(in))
		if got, cut := snapshotText(b); got != want || cut != (len(in) > 20) {
			t.Errorf("%q: %q cut=%v, want %q", in, got, cut, want)
		}
	}
}

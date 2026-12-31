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
		for _, chunk := range []int{max(1, len(in)), 3} {
			b := streambuf.New(12, 8)
			for pos := 0; pos < len(in); pos += chunk {
				_, _ = b.Write([]byte(in[pos:min(pos+chunk, len(in))]))
			}
			if got, cut := snapshotText(b); got != want || cut != (len(in) > 20) {
				t.Errorf("%q chunk=%d: %q cut=%v, want %q", in, chunk, got, cut, want)
			}
		}
	}
}

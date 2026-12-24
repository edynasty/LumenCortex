package shell

import (
	"bytes"
	"io"
	"math/rand/v2"
	"testing"

	"github.com/edynasty/LumenCortex/internal/streambuf"
)

// A stream reaches the spill writer only when the result must cut it, and then whole: at the limit
// nothing is asked for, one byte past it every byte arrives once, whatever the chunks and whether the
// capture is the inline one or the wider one of a command that may move to the background.
func TestSpillReceivesACutStreamWhole(t *testing.T) {
	const head, tail = 24, 16
	rng := rand.New(rand.NewPCG(1, 0))
	content := rand.NewChaCha8([32]byte{})
	for round := range 3000 {
		n := rng.IntN(4 * (head + tail))
		if round < 300 {
			n = head + tail - 1 + round%3
		}
		out := make([]byte, n)
		_, _ = content.Read(out)
		var spilled *bytes.Buffer
		s := foregroundStream{name: "stdout", inline: head + tail, buf: streambuf.New(head, tail), spill: func(name string) io.Writer {
			if spilled != nil || name != "stdout" {
				t.Fatalf("n=%d: asked again, or for %q", n, name)
			}
			spilled = &bytes.Buffer{}
			return spilled
		}}
		if round%2 == 1 {
			s.buf = streambuf.New(3*head, 2*tail)
		}
		for rest := out; len(rest) > 0; {
			k := 1 + rng.IntN(len(rest))
			_, _ = s.Write(rest[:k])
			rest = rest[k:]
		}
		if (spilled != nil) != (n > head+tail) {
			t.Fatalf("n=%d of %d inline: spilled=%v", n, head+tail, spilled != nil)
		}
		if spilled != nil && !bytes.Equal(spilled.Bytes(), out) {
			t.Fatalf("n=%d: %d bytes spilled, or in another order", n, spilled.Len())
		}
		if snap := s.buf.Snapshot(); snap.Total != int64(n) || !bytes.HasPrefix(out, snap.Head) || !bytes.HasSuffix(out, snap.Tail) {
			t.Fatalf("n=%d: the inline capture changed", n)
		}
	}
}

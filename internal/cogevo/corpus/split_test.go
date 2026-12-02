package corpus

import (
	"fmt"
	"testing"
)

// Two experiments with different salts must split the same keys independently, and each split must
// be balanced. FNV-1a's low bit fails both: it is the parity of the key's odd bytes, so a salt only
// flips every assignment or none ("exp003:" vs "exp008:" swapped dev and test exactly).
func TestSplitSaltsAreIndependentAndBalanced(t *testing.T) {
	const n = 2000
	devA, devB, agree := 0, 0, 0
	for i := range n {
		key := fmt.Sprintf("task-%d", i)
		a, b := Split("exp003:", key), Split("exp008:", key)
		if a == "dev" {
			devA++
		}
		if b == "dev" {
			devB++
		}
		if a == b {
			agree++
		}
		if a != Split("exp003:", key) {
			t.Fatalf("Split is not deterministic for %q", key)
		}
	}
	// Binomial(2000, 0.5): sd 22.4; 900..1100 is beyond 4 sd.
	for name, k := range map[string]int{"dev share exp003": devA, "dev share exp008": devB, "agreement": agree} {
		if k < 900 || k > 1100 {
			t.Errorf("%s %d of %d, want about half", name, k, n)
		}
	}
}

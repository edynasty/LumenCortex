package streambuf

import (
	"bytes"
	"testing"
)

func BenchmarkHeadTailFullWrite(b *testing.B) {
	buf := New(4<<20, 12<<20)
	_, _ = buf.Write(make([]byte, 16<<20))
	chunk := bytes.Repeat([]byte{'x'}, 4<<10)
	b.ReportAllocs()
	for b.Loop() {
		_, _ = buf.Write(chunk)
	}
}

// Compare every cut with the original stream, including when the requested
// suffix straddles the prefix or both segments of a wrapped ring.
func TestHeadTailSnapshotLimitsAndWrap(t *testing.T) {
	for _, limits := range [][2]int{{-1, -1}, {0, 7}, {7, 0}, {1, 1}, {3, 7}, {11, 4}, {9, 17}} {
		h, tl := max(0, limits[0]), max(0, limits[1])
		buf := New(limits[0], limits[1])
		var all []byte
		check := func(s Snapshot, head, tail int) {
			t.Helper()
			end := min(len(all), h, max(0, head))
			start := len(all) - min(len(all), tl, max(0, tail))
			if s.Total != int64(len(all)) || s.Truncated != (end < start) || !bytes.Equal(s.Head, all[:end]) || !bytes.Equal(s.Tail, all[start:]) {
				t.Fatalf("capture=%v export=(%d,%d) n=%d: %+v", limits, head, tail, len(all), s)
			}
			if end == 0 && s.Head != nil || start == len(all) && s.Tail != nil {
				t.Fatal("empty end would change from null to an empty base64 string")
			}
			clear(s.Head)
			clear(s.Tail)
		}
		for _, n := range []int{0, 1, 2, 1, 3, 4, 3, 1, 2, 6, 5, 7, 4, 9, 2, 0, 31, 2, 3, 17, 1} {
			start := len(all)
			for range n {
				all = append(all, byte(len(all)+1))
			}
			if written, err := buf.Write(all[start:]); written != n || err != nil {
				t.Fatalf("write %d: got %d, %v", n, written, err)
			}
			check(buf.Snapshot(), h, tl)
			for k := -1; k <= tl+1; k++ {
				check(buf.SnapshotLimit(h-k, k), h-k, k)
			}
		}
	}
}

func TestHeadTailRetainsBoundedMemory(t *testing.T) {
	b := New(8*1024, 24*1024)
	chunk := bytes.Repeat([]byte("x"), 64*1024)
	const writes = 256 // 16 MiB total
	for i := 0; i < writes; i++ {
		if _, err := b.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	s := b.Snapshot()
	if got, want := s.Total, int64(len(chunk)*writes); got != want {
		t.Fatalf("total=%d want=%d", got, want)
	}
	if len(s.Head) > 8*1024 || len(s.Tail) > 24*1024 {
		t.Fatalf("retained output exceeded bound: head=%d tail=%d", len(s.Head), len(s.Tail))
	}
	if !s.Truncated {
		t.Fatal("expected truncated snapshot")
	}
}

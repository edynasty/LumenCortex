package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/edynasty/LumenCortex/internal/streambuf"
)

func TestOutputTruncationTracksMissingBytes(t *testing.T) {
	const limit = 1024
	for _, chunks := range [][]int{{767}, {768}, {769}, {512, 512}, {1024}, {1024, 1}} {
		out, err := newJobOutput(t.TempDir(), limit)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := out.Close(); err != nil {
				t.Error(err)
			}
		})
		var written int64
		for _, n := range chunks {
			_, _ = out.stdout.Write(bytes.Repeat([]byte("x"), n))
			written += int64(n)
		}
		n, _, jobCut := out.Totals()
		stream, _ := out.Read(limit)
		gap := max(int64(0), written-limit)
		if n != written || stream.Total != written || jobCut != (gap > 0) ||
			stream.Truncated != (gap > 0) || stream.Omitted != gap {
			t.Errorf("writes %v: total=%d streamTotal=%d jobCut=%t streamCut=%t omitted=%d; want gap=%d", chunks, n, stream.Total, jobCut, stream.Truncated, stream.Omitted, gap)
		}
	}
}

func BenchmarkReadStreamLargeTailPreview(b *testing.B) {
	const retained, preview = 4 << 20, 1024
	dir := b.TempDir()
	out, err := newJobOutput(dir, retained)
	if err != nil {
		b.Fatal(err)
	}
	_, _ = out.stdout.Write(bytes.Repeat([]byte("abcdefgh"), retained/8))
	if err := out.Close(); err != nil {
		b.Fatal(err)
	}
	want, _ := out.Read(preview)
	b.ReportAllocs()
	for b.Loop() {
		got, err := readStream(dir, "stdout", preview, retained)
		if err != nil || got != want {
			b.Fatalf("read preview: got %+v, err=%v", got, err)
		}
	}
}

// Terminal publication can precede removal from Manager.active. A smaller
// reader budget must describe the same gap on either side of that handoff.
func TestOutputReadBudgetAcrossTerminalHandoff(t *testing.T) {
	dir := t.TempDir()
	out, err := newJobOutput(dir, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("retained"), 4096)
	_, _ = out.stdout.Write(data)
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	const budget = 8192
	active, _ := out.Read(budget)
	disk, err := readStream(dir, "stdout", budget, int64(len(data)))
	if err != nil || active != disk || !active.Truncated || active.Omitted != int64(len(data)-budget) {
		t.Fatalf("live gap %d (%t), disk gap %d (%t), err=%v", active.Omitted, active.Truncated, disk.Omitted, disk.Truncated, err)
	}
}

func TestOutputPreviewByteBoundaries(t *testing.T) {
	dir := t.TempDir()
	out, err := newJobOutput(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	const text = "前缀中间末尾"
	_, _ = out.stderr.Write([]byte(text))
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	// Include a zero head, cuts inside both UTF-8 boundaries, overlap and a
	// budget larger than both files. The disk view must match the live bytes.
	for _, budget := range []int{1, 6, 11, 12, 20, 1024} {
		_, live := out.Read(budget)
		got, err := readStream(dir, "stderr", budget, int64(len(text)))
		if err != nil || got != live || got.Omitted != int64(max(0, len(text)-budget)) {
			t.Fatalf("budget=%d disk=%+v live=%+v err=%v", budget, got, live, err)
		}
	}
}

func TestOutputPreviewUnavailableRetention(t *testing.T) {
	dir := t.TempDir()
	if got, err := readStream(dir, "stdout", 1, 0); err != nil || got != (Stream{}) {
		t.Fatalf("never started: %+v, %v", got, err)
	}
	if got, err := readStream(dir, "stdout", 1, 1); err == nil || got != (Stream{}) {
		t.Fatalf("missing nonempty stream: %+v, %v", got, err)
	}
	// Even a zero-byte prefix budget cannot turn a directory into a valid head.
	if err := os.Mkdir(filepath.Join(dir, "stdout.head"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := readStream(dir, "stdout", 1, 0); err == nil || got != (Stream{}) {
		t.Fatalf("unreadable head: %+v, %v", got, err)
	}
}

func TestOutputPreviewAcrossTailReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an open handle can prevent tail replacement on Windows")
	}
	dir := t.TempDir()
	out, err := newJobOutput(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	_, _ = out.stdout.Write([]byte("old"))
	if err := out.stdout.flushTail(); err != nil {
		t.Fatal(err)
	}
	// Deterministically interleave a peer's Open and Stat with a replacement
	// of a different length. A path-based size would put the read beyond EOF.
	peer, err := os.Open(out.stdout.tailPath)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	_, _ = out.stdout.Write([]byte("-new"))
	if err := out.stdout.flushTail(); err != nil {
		t.Fatal(err)
	}
	if got, err := readStreamRange(peer, 3, true); err != nil || string(got) != "old" {
		t.Fatalf("open generation: %q, %v", got, err)
	}
	got, err := readStream(dir, "stdout", 4, 7)
	if err != nil || got != (Stream{Head: "o", Tail: "new", Total: 7, Truncated: true, Omitted: 3}) {
		t.Fatalf("new generation: %+v, %v", got, err)
	}
}

func TestOutputWrappedTailAcrossPromotionAndFlush(t *testing.T) {
	const limit, pre = 4096, 4096 + 113
	dir := t.TempDir()
	out, err := newJobOutput(dir, limit)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	data := make([]byte, pre+flushEvery+119)
	for i := range data {
		data[i] = byte(i % 251)
	}
	buf := streambuf.New(limit/4, 3*limit/4)
	_, _ = buf.Write(data[:limit])
	_, _ = buf.Write(data[limit:pre])
	if err := out.stdout.seed(buf.Snapshot()); err != nil {
		t.Fatal(err)
	}
	check := func(end int) {
		t.Helper()
		for _, budget := range []int{limit, 2048, 64} {
			live, _ := out.Read(budget)
			disk, err := readStream(dir, "stdout", budget, int64(end))
			if err != nil || live != disk || live.Total != int64(end) || live.Omitted != int64(end-budget) || !live.Truncated ||
				live.Head != string(data[:budget/4]) || live.Tail != string(data[end-3*budget/4:end]) {
				t.Fatalf("wrong prefix or suffix at %d with budget %d: live=%d disk=%d err=%v", end, budget, live.Total, disk.Total, err)
			}
		}
	}
	check(pre)
	for i := pre; i < pre+flushEvery; i += 512 {
		_, _ = out.stdout.Write(data[i : i+512])
	}
	check(pre + flushEvery)
	_, _ = out.stdout.Write(data[pre+flushEvery:])
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	check(len(data))
}

func TestOutputWrappedTailReaderKeepsPublication(t *testing.T) {
	dir := t.TempDir()
	out, err := newJobOutput(dir, 4*flushEvery)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	write := func(c byte) { _, _ = out.stdout.Write(bytes.Repeat([]byte{c}, flushEvery)) }
	for _, c := range []byte("ABCD") {
		write(c)
	}
	path := filepath.Join(dir, "stdout.tail")
	// Pin the same inode as a peer reader without relying on scheduling
	// or keeping an open handle that could prevent replacement on Windows.
	old := filepath.Join(dir, "old-reader")
	if err := os.Link(path, old); err != nil {
		t.Fatal(err)
	}
	write('E') // the new tail spans two ring segments: C and DE
	for file, want := range map[string]string{old: "BCD", path: "CDE"} {
		got, err := os.ReadFile(file)
		if err != nil || len(got) != 3*flushEvery {
			t.Fatalf("tail length %d: %v", len(got), err)
		}
		for i := range want {
			chunk := got[i*flushEvery : (i+1)*flushEvery]
			if !bytes.Equal(chunk, bytes.Repeat([]byte{want[i]}, flushEvery)) {
				t.Fatalf("reader %s, block %d begins with %c, want %c", filepath.Base(file), i, chunk[0], want[i])
			}
		}
	}
}

// JobOutputBytes is per stream. Both channels may independently retain the
// configured limit; the combined bytes are not a single global quota.
func TestOutputPerStreamDiskBoundWithBothChannels(t *testing.T) {
	const limit = 64 << 10
	dir := t.TempDir()
	out, err := newJobOutput(dir, limit)
	if err != nil {
		t.Fatal(err)
	}
	huge := bytes.Repeat([]byte("x"), 1<<20)
	if _, err := out.stdout.Write(huge); err != nil {
		t.Fatal(err)
	}
	if _, err := out.stderr.Write(huge); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	for _, channel := range []string{"stdout", "stderr"} {
		retained := int64(0)
		for _, suffix := range []string{"head", "tail"} {
			info, err := os.Stat(filepath.Join(dir, channel+"."+suffix))
			if err != nil {
				t.Fatal(err)
			}
			retained += info.Size()
		}
		if retained > limit {
			t.Fatalf("%s retained %d bytes, max %d", channel, retained, limit)
		}
		if retained != limit {
			t.Fatalf("%s retained %d bytes, want full %d head+tail budget", channel, retained, limit)
		}
	}
}

package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/streambuf"
)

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
	disk, err := readStream(dir, "stdout", budget, int64(len(data)), false)
	if err != nil || active != disk || !active.Truncated || active.Omitted != int64(len(data)-budget) {
		t.Fatalf("live gap %d (%t), disk gap %d (%t), err=%v", active.Omitted, active.Truncated, disk.Omitted, disk.Truncated, err)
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
			disk, err := readStream(dir, "stdout", budget, int64(end), true)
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

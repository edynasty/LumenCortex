package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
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

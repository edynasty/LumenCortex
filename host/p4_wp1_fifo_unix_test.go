//go:build unix

package host

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestP4WP1FIFOReadReturnsQuickly proves the controlled read never blocks on a Unix FIFO: the
// openat walk rejects non-regular files immediately.
func TestP4WP1FIFOReadReturnsQuickly(t *testing.T) {
	f := newP4LSPFixture(t)
	fifo := filepath.Join(f.ws, "fifo-target")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	if info, err := os.Stat(fifo); err != nil || info.Mode().IsRegular() {
		t.Fatalf("fifo not created as fifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := p4ReadControlledFile(f.ws, "fifo-target")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO read succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("FIFO read blocked — openat must reject non-regular files without blocking")
	}
}

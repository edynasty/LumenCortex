//go:build darwin || linux

package backend

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestNotebookFileRejectsFIFOWithoutAWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stream.ipynb")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readNotebookFile(path)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("FIFO refusal: %v", err)
		}
	case <-time.After(time.Second):
		// Unblock a regressed reader before failing the test.
		if f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		t.Fatal("import waited for a writer")
	}
}

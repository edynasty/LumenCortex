//go:build unix

package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWP8R308FIFORevisionAndEditDiffRejectNonRegular(t *testing.T) {
	ctx := context.Background()
	e, root := worktreeEngine(t)
	c, openErr := e.WP8OpenCheckout(ctx, "")
	if openErr != nil {
		t.Fatal(openErr)
	}

	written, err := e.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{Principal: "operator", Path: "pipe-target", Content: "text\n", CreateIfMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "pipe-target")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "pipe-target"), 0o600); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		rev string
		err error
	}
	bounded := func(label string, call func() (string, error)) (string, error) {
		t.Helper()
		ch := make(chan outcome, 1)
		go func() {
			rev, err := call()
			ch <- outcome{rev, err}
		}()
		select {
		case got := <-ch:
			return got.rev, got.err
		case <-time.After(150 * time.Millisecond):
			// The pre-fix implementation blocks in open(2). Opening the FIFO read-write
			// releases that reader so the regression test itself cannot hang.
			if f, openErr := os.OpenFile(filepath.Join(root, "pipe-target"), os.O_RDWR, 0); openErr == nil {
				defer f.Close()
			}
			select {
			case got := <-ch:
				return got.rev, got.err
			case <-time.After(time.Second):
				t.Fatalf("%s remained blocked after FIFO unblock", label)
			}
		}
		return "", nil
	}
	rev, err := bounded("fifo revision", func() (string, error) { return c.WP8Revision(ctx, "pipe-target") })
	if !errors.Is(err, ErrNotRegularFile) || rev != "" {
		t.Fatalf("fifo revision rev=%q err=%v, want ErrNotRegularFile", rev, err)
	}
	_, err = bounded("fifo edit diff", func() (string, error) {
		_, patch, err := e.WP8EditDiff(ctx, "pipe-target", written.Revision, "")
		return patch, err
	})
	if !errors.Is(err, ErrNotRegularFile) {
		t.Fatalf("fifo live edit diff = %v, want ErrNotRegularFile", err)
	}
}

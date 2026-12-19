//go:build darwin || linux

package daemon

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/runlock"
)

func TestP4CIHotfixDaemonImmediateShutdownRace(t *testing.T) {
	_, rt, state, _ := setupFIEnv(t)
	cfg := Config{RuntimeDir: rt, StateDir: state}
	for i := range 64 {
		d, err := Start(cfg)
		if err != nil {
			t.Fatalf("start %d on the same profile: %v", i, err)
		}
		// Alternate immediate shutdown with yielding to the concurrent Serve.
		if i%2 != 0 {
			runtime.Gosched()
		}
		if err := d.Shutdown(context.Background()); err != nil {
			t.Fatalf("shutdown %d: %v", i, err)
		}
		paths := d.Paths()
		for _, path := range []string{paths.EndpointPath, paths.SocketPath} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("shutdown %d: %s not removed: %v", i, path, err)
			}
		}
		for _, lock := range []struct{ dir, id string }{{rt, daemonLockID}, {state, daemonStateLockID}} {
			if held, err := runlock.ExclusiveHeld(lock.dir, lock.id); err != nil || held {
				t.Fatalf("shutdown %d: %s held=%t err=%v", i, lock.id, held, err)
			}
		}
	}
}

func TestP4CIHotfixNilListener(t *testing.T) {
	if err := NewIPCServer(IPCServerConfig{}).Serve(nil); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Serve(nil) = %v, want net.ErrClosed", err)
	}
	for _, ln := range []*peerCredListener{nil, {}} {
		if err := ln.Close(); err != nil {
			t.Fatalf("Close on empty listener: %v", err)
		}
		if c, err := ln.Accept(); c != nil || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept on empty listener = (%v, %v), want (nil, net.ErrClosed)", c, err)
		}
	}
}

func TestP4CIHotfixShutdownClosesPendingBody(t *testing.T) {
	_, rt, state, _ := setupFIEnv(t)
	_, token := registerFIClient(t, state, "pending-body")
	d, err := Start(Config{RuntimeDir: rt, StateDir: state})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(context.Background())
	c, err := net.DialTimeout("unix", d.Endpoint().SocketPath, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// 100 Continue proves the request is active but has not reached RPC tracking.
	if _, err := fmt.Fprintf(c, "POST /host/handshake HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 2\r\nExpect: 100-continue\r\n\r\n", ExpectedIPCHost, token); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusContinue {
		t.Fatalf("expected 100 Continue, got %s", resp.Status)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadByte(); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("pending connection not closed by shutdown: %v", err)
	}
}

// Package appswap replaces the currently running macOS Desktop bundle after
// its process exits. The caller verifies the update before handing it off.
package appswap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	helperArg      = "--lcx-swap-bundle"
	startupArg     = "--lcx-update-start"
	startupTimeout = 45 * time.Second
	ready          = 'R'
)

// Handle runs before Wails. Only the internal helper exits immediately; an
// updated app connects before opening a window and commits on DOM ready.
func Handle(args []string) (handled bool, code int) {
	if len(args) == 0 {
		return false, 0
	}
	switch args[0] {
	case helperArg:
		if len(args) != 1 || runHelper() != nil {
			return true, 1
		}
		return true, 0
	case startupArg:
		if len(args) != 2 || !privateName(args[1], "lcx-ready-") {
			return true, 1
		}
		conn, err := net.DialTimeout("unix", socketPath(args[1]), 3*time.Second)
		if err != nil {
			return true, 1
		}
		startup = conn
		// A late or hung start must not keep running alongside the restored
		// version. Only this new process can exit itself; never signal a PID.
		go func() {
			defer conn.Close()
			if err := receive(conn, time.Now().Add(startupTimeout)); err != nil {
				os.Exit(1)
			}
		}()
	}
	return false, 0
}

func privateName(name, prefix string) bool {
	suffix, ok := strings.CutPrefix(name, prefix)
	return ok && len(suffix) > 0 && len(suffix) <= 10 && strings.Trim(suffix, "0123456789") == ""
}

var startup net.Conn // assigned once, before Wails starts

// Acknowledge notifies the waiting helper that Wails reached DOM ready.
func Acknowledge() {
	if startup != nil {
		if _, err := startup.Write([]byte{ready}); err != nil {
			_ = startup.Close()
		}
	}
}

func receive(conn net.Conn, deadline time.Time) error {
	if err := conn.SetReadDeadline(deadline); err != nil {
		return err
	}
	var b [1]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return err
	}
	if b[0] != ready {
		return errors.New("invalid Desktop startup acknowledgement")
	}
	return nil
}

func socketPath(name string) string {
	// Darwin sockaddr_un is too short for some $TMPDIR and app install paths.
	return filepath.Join("/tmp", name, "startup.sock")
}

func openApp(target string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/open", append([]string{"-n", target}, args...)...).Run()
}

// open returning zero means only that LaunchServices accepted the request.
// Keep the old bundle until the new process reports a live webview.
func awaitStartup(start func(name string) error, verify func(*net.UnixConn) error, deadline time.Time) error {
	dir, err := os.MkdirTemp("/tmp", "lcx-ready-")
	if err != nil {
		return err
	}
	defer os.Remove(dir) // never remove unexpected contents
	name := filepath.Base(dir)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath(name), Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := listener.SetDeadline(deadline); err != nil {
		return err
	}
	if err := start(name); err != nil {
		return fmt.Errorf("open updated Desktop: %w", err)
	}
	conn, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := receive(conn, deadline); err != nil {
		return err
	}
	if err := verify(conn); err != nil {
		return err
	}
	_, err = conn.Write([]byte{ready})
	return err
}

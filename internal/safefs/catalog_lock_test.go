//go:build darwin || linux

package safefs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestD5StagingLeaseOwnership(t *testing.T) {
	const env = "LC_D5_BENIGN_STAGE_CHILD"
	name := ".stage-0000000000000001-0000000000000002.tmp"
	if dir := os.Getenv(env); dir != "" {
		root, e := Open(dir)
		if e != nil {
			t.Fatal(e)
		}
		defer root.Close()
		l, e := root.TryCatalogLease(name, false, true)
		if !errors.Is(e, unix.EWOULDBLOCK) {
			if l != nil {
				l.Close()
			}
			t.Fatalf("unowned second process must see busy: %v", e)
		}
		// This is the same os/exec + standard pipes shape used by stdio MCP;
		// no ExtraFiles, no external executable or protocol request.
		fmt.Fprintln(os.Stdout, "parent-owns-stage")
		line, er := bufio.NewReader(os.Stdin).ReadString('\n')
		if er != nil || line != "closed\n" {
			t.Fatal(line, er)
		}
		l, e = root.TryCatalogLease(name, false, true)
		if e != nil {
			t.Fatalf("exec child inherited the parent's lease: %v", e)
		}
		defer l.Close()
		return
	}
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(base, "private")
	e = os.Mkdir(dir, 0700)
	if e != nil {
		t.Fatal(e)
	}
	r, e := Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	l, e := r.TryCatalogLease(name, true, true)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	flags, e := unix.FcntlInt(l.file.Fd(), unix.F_GETFD, 0)
	if e != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("fd flags %x %v", flags, e)
	}
	if _, e = r.TryCatalogLease(name, true, true); !errors.Is(e, unix.EEXIST) {
		t.Fatalf("exclusive create: %v", e)
	}
	if e = l.StageBytes([]byte("private fixture"), 1024); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestD5StagingLeaseOwnership$")
	cmd.Env = append(os.Environ(), env+"="+dir)
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		in.Close()
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	rd := bufio.NewReader(out)
	line, e := rd.ReadString('\n')
	if e != nil || line != "parent-owns-stage\n" {
		t.Fatal(line, e)
	}
	if e = l.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = io.WriteString(in, "closed\n"); e != nil {
		t.Fatal(e)
	}
	in.Close()
	if e = cmd.Wait(); e != nil {
		t.Fatal(e)
	}
}
func TestD5CanonicalAuthorityRejectsNoncanonical(t *testing.T) {
	h := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	r := []any{2, h, []any{0, 255}, nil}
	raw, e := SealAuthority(r, 3, CatalogTrustBytes)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = DecodeAuthority(raw, 3, CatalogTrustBytes); e != nil {
		t.Fatal(e)
	}
	for _, bad := range [][]byte{append(append([]byte{}, raw...), '\n'), append([]byte{' '}, raw...), []byte("[02,null]"), []byte("[1.0,null]"), []byte("[{},null]"), []byte("[1,\u0022\\u0061\u0022]"), make([]byte, CatalogTrustBytes+1)} {
		if _, e = DecodeAuthority(bad, 3, CatalogTrustBytes); e == nil {
			t.Fatalf("accepted malformed record")
		}
	}
}

func TestBootstrapCatalogBank(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(base, "v2", ".meta")
	if err := os.MkdirAll(meta, 0700); err != nil {
		t.Fatal(err)
	}
	r, err := Open(base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.BootstrapCatalogBank("v2/.meta", 256); err != nil {
		t.Fatalf("initial bootstrap: %v", err)
	}
	// Idempotent on re-run and leases remain usable.
	if err := r.BootstrapCatalogBank("v2/.meta", 256); err != nil {
		t.Fatalf("repeat bootstrap: %v", err)
	}
	lease, err := r.TryCatalogLease("v2/.meta/lease-ff.lock", false, false)
	if err != nil {
		t.Fatalf("lease after bootstrap: %v", err)
	}
	defer lease.Close()
	// Contended bank descriptor must fail closed rather than silently succeeding.
	if err := r.BootstrapCatalogBank("v2/.meta", 256); err == nil {
		t.Fatal("bootstrap succeeded while lease-ff.lock was held")
	}
}

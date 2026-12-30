package appswap

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDarwinExchangeBundleInodes(t *testing.T) {
	p := prepared(t)
	staged := filepath.Join(p.stage, bundle)
	original, err := os.Stat(p.target)
	if err != nil {
		t.Fatal(err)
	}
	incoming, err := os.Stat(staged)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := p.exchange(); err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]os.FileInfo{p.target: incoming, staged: original} {
			if got, err := os.Stat(path); err != nil || !os.SameFile(got, want) {
				t.Fatalf("wrong bundle inode at %s: %v", path, err)
			}
		}
		original, incoming = incoming, original
	}
	if err := os.Rename(staged, staged+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := p.exchange(); err == nil {
		t.Fatal("moved the installation into a vacant staging slot")
	}
	requireVersion(t, p.target, "old")
}

// Exercise the actual Darwin kernel process path, peer PID and exit checks
// without opening a real app or making the test binary a swap target.
func TestDarwinStartupPeer(t *testing.T) {
	exe, err := executable()
	if err != nil {
		t.Fatal(err)
	}
	if name := os.Getenv("LCX_TEST_STARTUP_SOCKET"); name != "" {
		if err := checkProcess(os.Getppid(), exe); err != nil {
			t.Fatal(err)
		}
		conn, err := net.DialTimeout("unix", socketPath(name), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		startup = conn
		defer func() { startup = nil }()
		Acknowledge()
		if err := receive(conn, time.Now().Add(3*time.Second)); err != nil {
			t.Fatal(err)
		}
		return
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestDarwinStartupPeer$")
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stderr
	err = awaitStartup(func(name string) error {
		cmd.Env = append(os.Environ(), "LCX_TEST_STARTUP_SOCKET="+name)
		return cmd.Start()
	}, func(c *net.UnixConn) error {
		if err := waitForExit(cmd.Process.Pid, time.Now()); err == nil {
			t.Fatal("live process passed exit fence")
		}
		return checkPeer(c, exe)
	}, time.Now().Add(10*time.Second))
	if cmd.Process != nil {
		if waitErr := cmd.Wait(); waitErr != nil {
			t.Fatal(waitErr)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := waitForExit(cmd.Process.Pid, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
}

package appswap

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Launch hands stage to a detached copy of this executable. Only after a
// successful return should the caller relinquish cleanup and quit Wails.
func Launch(target, stage string) error {
	exe, err := executable()
	if err != nil {
		return err
	}
	p, err := prepare(target, stage, exe)
	if err != nil {
		return err
	}
	defer p.close()
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	if err := r.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		w.Close()
		return err
	}
	cmd := exec.Command(exe, helperArg)
	cmd.Dir, cmd.Stdout, cmd.ExtraFiles = stage, w, p.files[:]
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	w.Close()
	if err != nil {
		return err
	}
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil || b[0] != ready {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return errors.Join(errors.New("Desktop swap helper did not accept the update"), err)
	}
	return cmd.Process.Release()
}

// KERN_PROCARGS2 starts with argc and the kernel's executable path, not argv[0].
// Neither a helper flag nor an inherited descriptor alone authorizes a swap.
func checkProcess(pid int, exe string) error {
	if pid <= 1 || pid == os.Getpid() {
		return errors.New("invalid Desktop process")
	}
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return err
	}
	if len(data) > 4 {
		path, _, ok := bytes.Cut(data[4:], []byte{0})
		if ok {
			real, err := filepath.EvalSymlinks(string(path))
			if err == nil && real == exe {
				return nil
			}
		}
	}
	return errors.New("not the installed Desktop executable")
}

func runHelper() error {
	pid := os.Getppid()
	exe, err := executable()
	if err != nil {
		return err
	}
	if err := checkProcess(pid, exe); err != nil {
		return err
	}
	// Check before prepare opens anything: a missing descriptor could
	// otherwise be reused for precisely the file it was meant to pin.
	for i := range (plan{}).files {
		var stat unix.Stat_t
		if err := unix.Fstat(3+i, &stat); err != nil {
			return fmt.Errorf("missing inherited update descriptor: %w", err)
		}
	}
	stage, err := unix.Getwd()
	if err != nil {
		return err
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}
	p, err := prepare(filepath.Join(filepath.Dir(stage), bundle), stage, exe)
	if err != nil {
		return err
	}
	defer p.close()
	for i, f := range p.files {
		inherited := os.NewFile(uintptr(3+i), "update")
		if inherited == nil || !matches(inherited, f.Name()) {
			return errors.New("missing or mismatched inherited update descriptor")
		}
		inherited.Close()
	}
	if _, err := os.Stdout.Write([]byte{ready}); err != nil {
		return err
	}
	os.Stdout.Close()
	if err := waitForExit(pid, time.Now().Add(time.Minute)); err != nil {
		return errors.Join(err, p.discard(false))
	}
	return p.swap(p.exchange, func() error {
		return awaitStartup(func(name string) error {
			return openApp(p.target, "--args", startupArg, name)
		}, func(c *net.UnixConn) error {
			if !p.intact(true) {
				return errors.New("Desktop changed during startup")
			}
			return checkPeer(c, exe)
		}, time.Now().Add(startupTimeout))
	}, func() error { return openApp(p.target) })
}

// A single directory-relative swap keeps the installation present even if the
// helper dies. Never fall back to two renames on an unsupported filesystem.
func (p *plan) exchange() error {
	return unix.RenameatxNp(int(p.files[parentDir].Fd()), bundle, int(p.files[stageDir].Fd()), bundle,
		unix.RENAME_SWAP|unix.RENAME_NOFOLLOW_ANY)
}

func checkPeer(c *net.UnixConn, exe string) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var peer int
	var socketErr error
	if err := raw.Control(func(fd uintptr) {
		peer, socketErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return err
	}
	if socketErr != nil {
		return socketErr
	}
	return checkProcess(peer, exe)
}

func waitForExit(pid int, deadline time.Time) error {
	for {
		err := unix.Kill(pid, 0)
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		if err != nil {
			return err
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("Desktop process %d did not exit before the update deadline", pid)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

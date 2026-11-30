//go:build windows

package shell

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The actual command inherits a kill-on-close Job Object *at creation*. Assigning
// it after cmd.Start would let an early descendant escape. os/exec supports
// specifying a parent process, but not PROC_THREAD_ATTRIBUTE_JOB_LIST. Use an
// inert system cmd.exe as that parent. Its stdin is a private, empty pipe: even
// an owner crash before assignment closes stdin and releases this helper.
type guardedGroup struct {
	job    windows.Handle
	root   windows.Handle // exact owned process, pinned until release
	parent windows.Handle
	anchor *exec.Cmd
	pipe   *os.File
}

func newGuardedGroup(cmd *exec.Cmd) (_ *guardedGroup, err error) {
	if a := cmd.SysProcAttr; a != nil && (a.ParentProcess != 0 || len(a.AdditionalInheritedHandles) != 0 || a.CreationFlags&windows.CREATE_BREAKAWAY_FROM_JOB != 0) {
		return nil, errors.New("conflicting managed command process attributes")
	}
	g := &guardedGroup{}
	g.job, err = windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, g.release(true))
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(g.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	in, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	g.pipe = out
	g.anchor = exec.Command(filepath.Join(system, "cmd.exe"), "/D", "/Q")
	g.anchor.Stdin = in
	g.anchor.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err = g.anchor.Start(); err != nil {
		return nil, err
	}
	// Open before Wait: the process object is still pinned by os/exec, so this
	// PID cannot designate a different process. Never use a persisted job PID.
	g.parent, err = windows.OpenProcess(windows.PROCESS_CREATE_PROCESS|windows.PROCESS_DUP_HANDLE|windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(g.anchor.Process.Pid))
	if err != nil {
		return nil, err
	}
	if err = windows.AssignProcessToJobObject(g.job, g.parent); err != nil {
		return nil, err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.ParentProcess = syscall.Handle(g.parent)
	return g, nil
}

// After StartProcess returns it no longer needs the anchor or its handle.
func (g *guardedGroup) started(cmd *exec.Cmd) error {
	g.retireAnchor()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return errors.Join(err, g.kill())
	}
	g.root = h
	return nil
}

func (g *guardedGroup) rootExited(*exec.Cmd) bool {
	event, err := windows.WaitForSingleObject(g.root, 0)
	return err == nil && event == windows.WAIT_OBJECT_0
}

func (g *guardedGroup) retireAnchor() {
	if g.pipe == nil {
		return
	}
	g.pipe.Close()
	g.pipe = nil
	if g.parent != 0 {
		windows.CloseHandle(g.parent)
	}
	if g.anchor.Process != nil {
		_ = g.anchor.Wait()
	}
}

func Containment() (string, error) { return "job-object", nil }

// Win32 does not define a graceful tree signal. The runner owns the grace
// period; forced cleanup targets the Job Object, not the command's PID.
func (g *guardedGroup) term() error { return nil }

func (g *guardedGroup) kill() error { return windows.TerminateJobObject(g.job, 1) }

// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION (winnt.h).
type jobAccounting struct {
	UserTime, KernelTime, PeriodUserTime, PeriodKernelTime int64
	PageFaults, Processes, Active, Terminated              uint32
}

func (g *guardedGroup) active() (uint32, error) {
	var a jobAccounting
	err := windows.QueryInformationJobObject(g.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&a)), uint32(unsafe.Sizeof(a)), nil)
	return a.Active, err
}

func (g *guardedGroup) release(reap bool) error {
	if g.root != 0 {
		windows.CloseHandle(g.root)
	}
	g.retireAnchor()
	active, err := g.active()
	if err != nil || active == 0 {
		return errors.Join(err, windows.CloseHandle(g.job))
	}
	if !reap {
		// A successful non-reaping shell can deliberately leave a server. Keep
		// its owner-death guard until the last process leaves the job.
		go func() {
			defer windows.CloseHandle(g.job)
			for {
				time.Sleep(time.Second)
				if n, err := g.active(); n == 0 || err != nil {
					return
				}
			}
		}()
		return nil
	}
	defer windows.CloseHandle(g.job)
	if err := g.kill(); err != nil {
		return err
	}
	deadline := time.Now().Add(TermGrace)
	for {
		n, err := g.active()
		if err != nil || n == 0 {
			return err
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("Windows job still has %d active processes", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

//go:build darwin && cgo

package exp002r

/*
#cgo CFLAGS: -Wno-deprecated-declarations
#include <errno.h>
#include <fcntl.h>
#include <sandbox.h>
#include <signal.h>
#include <spawn.h>
#include <stdlib.h>
#include <unistd.h>

extern int sandbox_check(pid_t, const char *, int, ...);

static int spawn_bootstrap(pid_t *pid, const char *binary, const char *dir,
                           char **argv, char **env, int in, int out, int ready) {
	const int src[] = {in, out, out, ready};
	posix_spawn_file_actions_t actions;
	posix_spawnattr_t attr;
	int err = posix_spawn_file_actions_init(&actions);
	if (err) return err;
	err = posix_spawnattr_init(&attr);
	if (err) {
		posix_spawn_file_actions_destroy(&actions);
		return err;
	}
	sigset_t empty, defaults;
	sigemptyset(&empty);
	sigfillset(&defaults);
	if (!(err = posix_spawnattr_setsigmask(&attr, &empty)) &&
	    !(err = posix_spawnattr_setsigdefault(&attr, &defaults)) &&
	    !(err = posix_spawnattr_setflags(&attr, POSIX_SPAWN_CLOEXEC_DEFAULT |
	                     POSIX_SPAWN_START_SUSPENDED | POSIX_SPAWN_SETSIGMASK |
	                     POSIX_SPAWN_SETSIGDEF)) &&
	    !(err = posix_spawn_file_actions_addchdir_np(&actions, dir))) {
		for (int dst = 0; dst < 4 && !err; dst++) {
			err = posix_spawn_file_actions_adddup2(&actions, src[dst], dst);
		}
		if (!err) err = posix_spawn(pid, binary, &actions, &attr, argv, env);
	}
	posix_spawnattr_destroy(&attr);
	posix_spawn_file_actions_destroy(&actions);
	return err;
}

// Successful SETEXEC replaces the bootstrap, not a second process. Repeat the
// kernel allowlist here so not even a runtime-internal FD can reach the payload.
static int replace_bootstrap(const char *binary, char **argv, char **env) {
	posix_spawn_file_actions_t actions;
	posix_spawnattr_t attr;
	int err = posix_spawn_file_actions_init(&actions);
	if (err) return err;
	err = posix_spawnattr_init(&attr);
	if (err) {
		posix_spawn_file_actions_destroy(&actions);
		return err;
	}
	sigset_t empty, defaults;
	sigemptyset(&empty);
	sigfillset(&defaults);
	if (!(err = posix_spawnattr_setsigmask(&attr, &empty)) &&
	    !(err = posix_spawnattr_setsigdefault(&attr, &defaults)) &&
	    !(err = posix_spawnattr_setflags(&attr, POSIX_SPAWN_CLOEXEC_DEFAULT |
	                     POSIX_SPAWN_SETEXEC | POSIX_SPAWN_SETSIGMASK |
	                     POSIX_SPAWN_SETSIGDEF))) {
		for (int fd = 0; fd < 3 && !err; fd++) {
			err = posix_spawn_file_actions_addinherit_np(&actions, fd);
		}
		if (!err) err = posix_spawn(NULL, binary, &actions, &attr, argv, env);
	}
	posix_spawnattr_destroy(&attr);
	posix_spawn_file_actions_destroy(&actions);
	return err;
}

static int confine_bootstrap(const char *profile) {
	char *error = NULL;
	int rc = sandbox_init(profile, 0, &error);
	if (error) sandbox_free_error(error);
	// Check the policy on this process rather than trusting a substring of the
	// profile. A failed/unknown lookup does not establish a singleton domain.
	if (rc || sandbox_check(getpid(), "process-fork", 0) != 1) return -1;
	return 0;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const bootstrapArg = "--internal-exp002r-seatbelt-bootstrap-v1"
const bootstrapStatusFD = 3
const launchBackend = "macos_seatbelt_singleton"
const cleanupGrace = time.Second

func init() {
	if len(os.Args) < 2 || os.Args[1] != bootstrapArg {
		return
	}
	// Only this trusted image can write the dedicated status FD; it is
	// excluded from the payload allowlist.
	if len(os.Args) < 5 {
		os.Exit(125)
	}
	envCount, err := strconv.Atoi(os.Args[3])
	if err != nil || envCount < 0 || envCount >= len(os.Args)-4 || !filepath.IsAbs(os.Args[4+envCount]) {
		os.Exit(125)
	}
	if _, err := unix.FcntlInt(bootstrapStatusFD, unix.F_SETFD, unix.FD_CLOEXEC); err != nil {
		_, _ = unix.Write(bootstrapStatusFD, []byte{'I'})
		os.Exit(125)
	}
	// Every job starts in a new session before untrusted code can run. Neither
	// completion nor cancellation relies on membership of the parent's process group.
	if _, err := unix.Setsid(); err != nil {
		_, _ = unix.Write(bootstrapStatusFD, []byte{'I'})
		os.Exit(125)
	}
	profile := C.CString(os.Args[2])
	rc := C.confine_bootstrap(profile)
	C.free(unsafe.Pointer(profile))
	if rc != 0 {
		_, _ = unix.Write(bootstrapStatusFD, []byte{'P'})
		os.Exit(125)
	}

	argv, freeArgv := cStringVector(os.Args[4+envCount:])
	defer freeArgv()
	env, freeEnv := cStringVector(os.Args[4 : 4+envCount])
	defer freeEnv()
	if n, err := unix.Write(bootstrapStatusFD, []byte{'R'}); err != nil || n != 1 {
		os.Exit(125)
	}
	errno := syscall.Errno(C.replace_bootstrap(argv[0], &argv[0], &env[0]))
	_, _ = unix.Write(bootstrapStatusFD, []byte("X"+errno.Error()))
	os.Exit(125)
}

func cStringVector(inputs []string) ([]*C.char, func()) {
	v := make([]*C.char, len(inputs)+1)
	for i, s := range inputs {
		v[i] = C.CString(s)
	}
	return v, func() {
		for _, p := range v[:len(inputs)] {
			C.free(unsafe.Pointer(p))
		}
	}
}

func sandboxLauncherPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("%w: locate trusted launcher: %v", ErrSandboxUnavailable, err)
	}
	return self, nil
}

// The first spawn remaps only four duplicated, non-overlapping source FDs.
func spawnOwnedBootstrap(dir string, env, payload []string, profile string, stdin, output, status *os.File) (int, error) {
	self, err := sandboxLauncherPath()
	if err != nil {
		return 0, err
	}
	// Only expose payload settings to the payload: give the bootstrap its
	// environment as argv data and launch it with an empty environment.
	bootstrapArgs := append([]string{self, bootstrapArg, profile, strconv.Itoa(len(env))}, env...)
	argv, freeArgv := cStringVector(append(bootstrapArgs, payload...))
	defer freeArgv()
	var emptyEnv *C.char
	cdir := C.CString(dir)
	defer C.free(unsafe.Pointer(cdir))
	var sources [3]int
	for i, f := range []*os.File{stdin, output, status} {
		fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 4)
		if err != nil {
			return 0, err
		}
		defer unix.Close(fd)
		sources[i] = fd
	}
	var pid C.pid_t
	if errno := C.spawn_bootstrap(&pid, argv[0], cdir, &argv[0], &emptyEnv, C.int(sources[0]), C.int(sources[1]), C.int(sources[2])); errno != 0 {
		return 0, syscall.Errno(errno)
	}
	return int(pid), nil
}

func runOwnedSandboxJob(ctx context.Context, dir string, env []string, profile, executable string, args []string) ProcessRunResult {
	r := ProcessRunResult{ExitCode: -1, JobEmpty: true}
	if testHookSandboxLaunch != nil {
		testHookSandboxLaunch(ctx, sandboxLaunchEvent{Phase: sandboxLaunchBeforeSpawn, Dir: dir})
	}
	if ctx.Err() != nil {
		r.TimedOut = true
		r.LaunchErr = ctx.Err()
		return r
	}
	if !filepath.IsAbs(executable) || !filepath.IsAbs(dir) {
		r.LaunchErr = errors.New("sandbox requires absolute executable and working directory")
		return r
	}
	for _, group := range [][]string{{dir, profile, executable}, env, args} {
		for _, s := range group {
			if strings.IndexByte(s, 0) >= 0 {
				r.LaunchErr = errors.New("sandbox launch input contains NUL")
				return r
			}
		}
	}
	stdin, err := os.Open(os.DevNull)
	if err != nil {
		r.LaunchErr = err
		return r
	}
	defer stdin.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		r.LaunchErr = err
		return r
	}
	defer outR.Close()
	defer outW.Close()
	statusR, statusW, err := os.Pipe()
	if err != nil {
		r.LaunchErr = err
		return r
	}
	defer statusR.Close()
	defer statusW.Close()
	outFD, statusFD := int(outR.Fd()), int(statusR.Fd())
	for _, fd := range []int{outFD, statusFD} {
		if err := unix.SetNonblock(fd, true); err != nil {
			r.LaunchErr = err
			return r
		}
	}
	kq, err := unix.Kqueue()
	if err != nil {
		r.LaunchErr = err
		return r
	}
	defer unix.Close(kq)
	// kqueue FDs are also excluded by CLOEXEC_DEFAULT, even during this set.
	unix.CloseOnExec(kq)
	pid, err := spawnOwnedBootstrap(dir, env, append([]string{executable}, args...), profile, stdin, outW, statusW)
	if err != nil {
		r.LaunchErr = fmt.Errorf("spawn sandbox bootstrap: %w", err)
		return r
	}
	r.JobEmpty = false
	_ = outW.Close()
	_ = statusW.Close()
	if testHookSandboxLaunch != nil {
		testHookSandboxLaunch(ctx, sandboxLaunchEvent{Phase: sandboxLaunchBootstrapSuspended, PID: pid})
	}
	watch := unix.Kevent_t{Ident: uint64(pid), Filter: unix.EVFILT_PROC,
		Flags: unix.EV_ADD | unix.EV_ENABLE | unix.EV_CLEAR, Fflags: unix.NOTE_EXEC | unix.NOTE_EXIT | unix.NOTE_FORK}
	if _, err := unix.Kevent(kq, []unix.Kevent_t{watch}, nil, nil); err != nil {
		r.LaunchErr = fmt.Errorf("register suspended sandbox child: %w", err)
	} else if err := unix.Kill(pid, unix.SIGCONT); err != nil {
		r.LaunchErr = fmt.Errorf("resume sandbox bootstrap: %w", err)
	}
	return monitorOwnedSandboxJob(ctx, r, pid, kq, outFD, statusFD)
}

func monitorOwnedSandboxJob(ctx context.Context, r ProcessRunResult, pid, kq, outFD, statusFD int) ProcessRunResult {
	var output, record []byte
	var events [1]unix.Kevent_t
	var execObserved, forkObserved, reaped bool
	var wait unix.WaitStatus
	var cleanupDeadline time.Time
	observe := func(delay time.Duration) {
		ts := unix.NsecToTimespec(int64(delay))
		n, err := unix.Kevent(kq, nil, events[:], &ts)
		if n == 1 {
			if events[0].Fflags&unix.NOTE_EXEC != 0 && !execObserved && testHookSandboxLaunch != nil {
				testHookSandboxLaunch(ctx, sandboxLaunchEvent{Phase: sandboxLaunchPayloadExec, PID: pid})
			}
			execObserved = execObserved || events[0].Fflags&unix.NOTE_EXEC != 0
			forkObserved = forkObserved || events[0].Fflags&unix.NOTE_FORK != 0
			if events[0].Flags&unix.EV_ERROR != 0 {
				r.InfraErr = fmt.Errorf("sandbox lifecycle event: %w", syscall.Errno(events[0].Data))
			}
		}
		if err != nil && err != unix.EINTR {
			r.InfraErr = fmt.Errorf("observe sandbox lifecycle: %w", err)
		}
	}
	for {
		var err error
		output, _, err = drainSandboxPipe(outFD, output, maxSubprocessOutputBytes, &r.OutputTruncated)
		if err != nil {
			r.InfraErr = fmt.Errorf("read sandbox output: %w", err)
		}
		wpid, err := unix.Wait4(pid, &wait, unix.WNOHANG, nil)
		if err != nil && err != unix.EINTR {
			// Never signal a numeric PID when ownership can no longer be proved.
			r.CleanupErr = fmt.Errorf("%w: wait for child: %w", errJobUnknown, err)
			break
		}
		if wpid == pid {
			reaped = true
			observe(0) // Read coalesced NOTE_EXEC/NOTE_EXIT before classifying a fast exit.
			break
		}
		if cleanupDeadline.IsZero() && (ctx.Err() != nil || r.LaunchErr != nil || r.InfraErr != nil || forkObserved) {
			r.TimedOut = ctx.Err() != nil
			cleanupDeadline = time.Now().Add(cleanupGrace)
			// Wait4 and signal have a single owner. An exited but unreaped child
			// still reserves its PID, so this kill cannot target a reused PID.
			if err := unix.Kill(pid, unix.SIGKILL); err != nil && err != unix.ESRCH {
				r.CleanupErr = fmt.Errorf("%w: kill owned child: %w", errJobUnknown, err)
			}
		} else if !cleanupDeadline.IsZero() && !time.Now().Before(cleanupDeadline) {
			r.CleanupErr = fmt.Errorf("%w: did not reap owned child before cleanup deadline", errJobUnknown)
			go reapOwnedSandboxChild(pid)
			break
		}
		observe(3 * time.Millisecond)
	}
	if reaped {
		var eof bool
		var err error
		var recordTruncated bool
		record, eof, err = drainSandboxPipe(statusFD, nil, 256, &recordTruncated)
		if err != nil || !eof || recordTruncated {
			r.CleanupErr = fmt.Errorf("%w: sandbox status channel did not close cleanly", errJobUnknown)
		}
		output, eof, err = drainSandboxPipe(outFD, output, maxSubprocessOutputBytes, &r.OutputTruncated)
		if err != nil || !eof {
			r.CleanupErr = fmt.Errorf("%w: sandbox output channel did not close cleanly", errJobUnknown)
		}
	}
	if forkObserved {
		r.CleanupErr = fmt.Errorf("%w: kernel observed a second process in a singleton job", errJobUnknown)
	}
	r.JobEmpty = reaped && r.CleanupErr == nil
	if r.LaunchErr == nil {
		r.applyLaunchEvidence(record, execObserved)
	}
	if reaped && wait.Signaled() {
		r.Signal = syscall.Signal(wait.Signal())
	} else if reaped && r.Started && wait.Exited() {
		r.ExitCode = wait.ExitStatus()
	}
	r.Output = string(output)
	return r
}

func drainSandboxPipe(fd int, dst []byte, capBytes int, truncated *bool) ([]byte, bool, error) {
	var buf [16 << 10]byte
	// Drain after the retention cap as well: a full pipe must not stop the
	// child. Bound work per iteration so endless output can't delay deadlines.
	for range 64 {
		n, err := unix.Read(fd, buf[:])
		switch err {
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			return dst, false, nil
		case nil:
			if n == 0 {
				return dst, true, nil
			}
			take := min(n, capBytes-len(dst))
			*truncated = *truncated || take < n
			dst = append(dst, buf[:take]...)
		default:
			return dst, false, err
		}
	}
	return dst, false, nil
}

func reapOwnedSandboxChild(pid int) {
	for {
		if _, err := unix.Wait4(pid, nil, 0, nil); err != unix.EINTR {
			return
		}
	}
}

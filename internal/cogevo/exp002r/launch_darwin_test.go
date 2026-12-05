//go:build darwin && cgo

package exp002r

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSandboxLaunchEvidence(t *testing.T) {
	for _, tt := range []struct {
		name    string
		record  string
		exec    bool
		started bool
		err     error
	}{
		{"empty channel", "", false, false, errLaunchUnknown},
		{"kernel event without trusted setup", "", true, false, errLaunchUnknown},
		{"setup interrupted before exec", "R", false, false, errLaunchUnknown},
		{"profile denied", "P", false, false, ErrSandboxProfile},
		{"payload text is not a record", "R\n", true, false, errLaunchUnknown},
		{"setup and exec", "R", true, true, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := ProcessRunResult{Output: "R", ExitCode: -1}
			r.applyLaunchEvidence([]byte(tt.record), tt.exec)
			if r.Started != tt.started || !errors.Is(r.LaunchErr, tt.err) || r.ExitCode != -1 {
				t.Fatalf("invalid launch evidence result: %+v", r)
			}
		})
	}
}

func TestSandboxOwnedJobLifecycle(t *testing.T) {
	dir := t.TempDir()
	profile, err := BuildAgentSeatbeltProfile(dir, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	run := func(ctx context.Context, p string, d time.Duration, exe string, args ...string) ProcessRunResult {
		return runSandboxedCommand(ctx, d, dir, nil, p, exe, args...)
	}
	ctx := context.Background()
	marker := filepath.Join(dir, "payload-ran")
	for _, badProfile := range []string{`(version 1)(no-such-operation)`, `(version 1)(allow default)`} {
		r := run(ctx, badProfile, time.Second, "/bin/bash", "-c", `printf 'ran' > "$1"`, "bash", marker)
		if r.Started || !r.JobEmpty || !errors.Is(r.LaunchErr, ErrSandboxProfile) || r.ExitCode != -1 {
			t.Fatalf("profile accepted or misclassified: %+v", r)
		}
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("denied profile did not leave marker absent: %v", err)
		}
	}
	launchFailure := run(ctx, profile, time.Second, filepath.Join(dir, "absent"))
	if launchFailure.Started || !launchFailure.JobEmpty || launchFailure.LaunchErr == nil || errors.Is(launchFailure.LaunchErr, ErrSandboxProfile) || launchFailure.ExitCode != -1 {
		t.Fatalf("exec failure not distinguished from policy rejection: %+v", launchFailure)
	}
	positive := run(ctx, profile, time.Second, "/bin/bash", "-c", `printf 'ran' > "$1"; echo READY`, "bash", marker)
	if !positive.Started || !positive.JobEmpty || positive.LaunchErr != nil || positive.CleanupErr != nil || positive.InfraErr != nil || positive.ExitCode != 0 || positive.Output != "READY\n" {
		t.Fatalf("positive sandbox launch: %+v", positive)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "ran" {
		t.Fatalf("positive launch did not write marker: data=%q err=%v", got, err)
	}
	python, err := stagePythonPath()
	if err != nil {
		t.Fatal(err)
	}
	session := run(ctx, profile, 2*time.Second, python, "-I", "-B", "-S", "-c", "import os; print(os.getsid(0) == os.getpid() == os.getpgrp())")
	if !session.Started || !session.JobEmpty || session.ExitCode != 0 || session.Output != "True\n" {
		t.Fatalf("new-session job was not verified and reaped: %+v", session)
	}
	failed := run(ctx, profile, time.Second, "/bin/bash", "-c", `exit 125`)
	if !failed.Started || !failed.JobEmpty || failed.LaunchErr != nil || failed.ExitCode != 125 {
		t.Fatalf("payload exit 125 confused with launcher failure: %+v", failed)
	}
	signaled := run(ctx, profile, time.Second, "/bin/bash", "-c", `kill -KILL "$$"`)
	if !signaled.Started || !signaled.JobEmpty || signaled.Signal != syscall.SIGKILL || signaled.ExitCode != -1 || signaled.TimedOut {
		t.Fatalf("signal confused with normal payload exit: %+v", signaled)
	}
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	beforeStart := run(canceledCtx, profile, time.Second, "/bin/echo", "not launched")
	if beforeStart.Started || !beforeStart.JobEmpty || !beforeStart.Canceled || beforeStart.Output != "" {
		t.Fatalf("canceled startup: %+v", beforeStart)
	}
	// A legitimate job that produces more output than the retention cap still
	// exits normally; the deadline also bounds any continuously producing job.
	oversize := run(ctx, profile, 2*time.Second, "/bin/bash", "-c", `printf '%*s' 524288 A | /bin/cat`)
	if !oversize.Started || !oversize.JobEmpty || oversize.TimedOut || oversize.ExitCode == 0 {
		t.Fatalf("unsupported pipeline not denied: exit=%d launch=%v cleanup=%v", oversize.ExitCode, oversize.LaunchErr, oversize.CleanupErr)
	}
	oversize = run(ctx, profile, 2*time.Second, "/bin/bash", "-c", `for i in {1..1024}; do printf '%0512d' 1; done`)
	if !oversize.Started || !oversize.JobEmpty || oversize.InfraErr != nil || oversize.ExitCode != 0 || !oversize.OutputTruncated || len(oversize.Output) != maxSubprocessOutputBytes {
		t.Fatalf("output was not drained and capped: exit=%d launch=%v cleanup=%v bytes=%d", oversize.ExitCode, oversize.LaunchErr, oversize.CleanupErr, len(oversize.Output))
	}
	late := filepath.Join(dir, "late")
	timed := run(ctx, profile, 200*time.Millisecond, "/bin/bash", "-c", `echo READY; while :; do :; done; echo late > "$1"`, "bash", late)
	if !timed.Started || !timed.JobEmpty || !timed.TimedOut || timed.Signal != syscall.SIGKILL || timed.CleanupErr != nil || timed.Output != "READY\n" || timed.DurationMs > 1500 {
		t.Fatalf("deadline did not establish owned singleton cleanup: %+v", timed)
	}
	if _, err := os.Lstat(late); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("timed job performed late work: %v", err)
	}
}

func TestSandboxOwnedJobRejectsSecondaryWork(t *testing.T) {
	dir := t.TempDir()
	profile, err := BuildAgentSeatbeltProfile(dir, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, command string }{
		{"ordinary", `/bin/echo child > ordinary; echo LAST`},
		{"background", `/bin/echo child > background & wait`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runSandboxedCommand(context.Background(), time.Second, dir, nil, profile, "/bin/bash", "-c", tc.command)
			if !r.Started || !r.JobEmpty || r.LaunchErr != nil || r.CleanupErr != nil || r.TimedOut || r.ExitCode == 0 {
				t.Fatalf("unsupported secondary work was not rejected: %+v", r)
			}
			if _, err := os.Lstat(filepath.Join(dir, tc.name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("secondary work created its marker: %v", err)
			}
		})
	}
}

func TestSandboxDescriptorIdentityAtBothEntries(t *testing.T) {
	root := t.TempDir()
	ws, home, verifiers := filepath.Join(root, "ws"), filepath.Join(root, "home"), filepath.Join(root, "verifiers")
	for _, dir := range []string{ws, home, verifiers} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	canary, err := os.CreateTemp(root, "synthetic-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer canary.Close()
	probeFD, err := unix.FcntlInt(canary.Fd(), unix.F_DUPFD, 177)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(probeFD)
	if flags, err := unix.FcntlInt(uintptr(probeFD), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC != 0 {
		t.Fatalf("canary must be genuinely inheritable: flags=%#x err=%v", flags, err)
	}
	var st, dup unix.Stat_t
	if err := unix.Fstat(int(canary.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fstat(probeFD, &dup); err != nil || dup.Dev != st.Dev || dup.Ino != st.Ino {
		t.Fatalf("wrong positive parent FD identity: %v", err)
	}
	// Never read FD data or any other descriptor. Compare only the identity
	// of the specific synthetic inode even if the child reused the number.
	probe := fmt.Sprintf(`import os, errno
def has_canary():
    try:
        s = os.fstat(%d)
    except OSError as e:
        if e.errno != errno.EBADF:
            raise
        return False
    return (s.st_dev, s.st_ino) == (%d, %d)
assert not has_canary(), 'unexpected inherited synthetic inode'
`, probeFD, st.Dev, st.Ino)
	if err := os.WriteFile(filepath.Join(ws, "fd_check.py"), []byte(probe+"print('FD_CLOSED')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := NewIsolatedToolRuntime("arm", ws, home, nil, nil, nil)
	ctx := context.Background()
	res := rt.Execute(ctx, ToolCall{Name: "bash", Args: json.RawMessage(`{"command":"exec python3 -B fd_check.py"}`)})
	if !res.OK || res.Output != "FD_CLOSED\n" {
		t.Errorf("agent entry did not pass synthetic descriptor identity check: %+v", res)
	}
	id := "S1-01"
	if err := os.WriteFile(filepath.Join(verifiers, "fd_check.py"), []byte(probe+"print('VERIFIER_PASS:S1-01')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := RunExternalVerifierDetailed(ctx, root, Stage1TaskSpec{TaskID: id, VerifierRelPath: "verifiers/fd_check.py"}, ws, 2*time.Second)
	if !v.Passed {
		t.Fatalf("verifier entry did not pass synthetic descriptor identity check: %+v", v)
	}
}

func TestSandboxFileToolsStayRooted(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspace")
	if err := os.MkdirAll(filepath.Join(ws, "real"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "real", "file"), []byte("ordinary"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "outside")
	if err := os.WriteFile(outside, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"external": outside, "inward": "real", "outdir": dir} {
		if err := os.Symlink(target, filepath.Join(ws, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(outside, filepath.Join(ws, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(ws, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := NewIsolatedToolRuntime("arm", ws, "", nil, nil, nil)
	call := func(name, path string) ToolExecutionResult {
		var payload map[string]string
		switch name {
		case "read_file":
			payload = map[string]string{"path": path}
		case "write_file":
			payload = map[string]string{"path": path, "content": "replacement"}
		case "edit_file":
			payload = map[string]string{"path": path, "old_str": "replacement", "new_str": "edited"}
		}
		args, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return rt.Execute(context.Background(), ToolCall{Name: name, Args: args})
	}
	for _, tool := range []string{"read_file", "write_file", "edit_file"} {
		for _, name := range []string{"external", "hard", "fifo", "inward/file", "outdir/outside", "real/../external"} {
			res := call(tool, name)
			if res.OK || !res.BlockedBySandbox || strings.Contains(res.Output, "synthetic") {
				t.Fatalf("%s %q did not reject an unsupported entry: %+v", tool, name, res)
			}
		}
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "synthetic" {
		t.Fatalf("outside file changed: %q, %v", b, err)
	}
	if c := call("write_file", "real/new/sub/file"); !c.OK {
		t.Fatal(c)
	}
	if c := call("edit_file", "real/new/sub/file"); !c.OK {
		t.Fatal(c)
	}
	if c := call("read_file", "real/new/sub/file"); !c.OK || c.Output != "edited" {
		t.Fatal(c)
	}
}

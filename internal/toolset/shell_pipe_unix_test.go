//go:build !windows

package toolset

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
)

func TestBashPipeFailOpenAtProcessLimits(t *testing.T) {
	s := pipeSet(t)
	dir := pipeTemp(t)
	// Linux limits one argv element to 32 pages, including the NUL. The
	// diagnostic must not turn a valid command into a failed exec.
	const start = "printf started; false | true #"
	long := start + strings.Repeat("x", (128<<10)-1-len(start))
	for _, cmd := range []string{long, "ulimit -f 0; printf started; false | true"} {
		res, err := s.Execute(t.Context(), "bash", map[string]any{"command": cmd}, nil)
		if err != nil || !res.OK || !strings.Contains(res.Content, "started") || strings.Contains(res.Content, `"pipe":`) || decode(t, res)["stderr"].(map[string]any)["total"] != float64(0) {
			t.Errorf("command length %d lost its result: %.240s %v", len(cmd), res.Content, err)
		}
		assertPipeTempEmpty(t, dir)
	}
}

func TestBashPipePrivateFile(t *testing.T) {
	if shell.Bash().Name != "bash" {
		t.Skip("bash unavailable")
	}
	dir := pipeTemp(t)
	_, probe := pipeCommand(shell.Bash(), "false | true")
	if probe == nil {
		t.Fatal("no probe")
	}
	parent := filepath.Dir(probe.path)
	info, err := os.Stat(parent)
	if err != nil || filepath.Dir(parent) != dir || info.Mode().Perm() != 0700 || probe.file.Mode().Perm() != 0600 {
		t.Fatalf("private directory/file: %v, %v: %v", info, probe.file, err)
	}
	// Even a well-formed status in a substituted file is not this probe's data.
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("42 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, probe.path); err != nil {
		t.Fatal(err)
	}
	if got := probe.finish(shell.Result{ExitCode: 0}, ""); got != nil {
		t.Fatalf("accepted replaced pipe status %v", got)
	}
	assertPipeTempEmpty(t, dir)
}

func TestBashPipeDetachedServer(t *testing.T) {
	s := pipeSet(t)
	dir := pipeTemp(t)
	// The server intentionally outlives its launching shell. Only its own PID is ours to kill.
	started := time.Now()
	res, err := s.Execute(t.Context(), "bash", map[string]any{"command": `sleep 15 >/dev/null 2>&1 & echo "$!"; (exit 23) | true`}, nil)
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(decode(t, res)["stdout"].(map[string]any)["head"].(string)))
	if err != nil || pid <= 1 {
		t.Fatalf("missing server PID: %v %+v", err, res)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if !res.OK || elapsed >= 2*time.Second || syscall.Kill(pid, 0) != nil || !strings.Contains(res.Content, `"pipe":[23,0]`) {
		t.Fatalf("return with live server after %v: %+v", elapsed, res)
	}
	assertPipeTempEmpty(t, dir)
}

func TestBashPipeJobHandoff(t *testing.T) {
	if shell.Bash().Name != "bash" {
		t.Skip("bash unavailable")
	}
	for _, mode := range []string{"foreground", "background"} {
		t.Run(mode, func(t *testing.T) {
			s, m, ws := promotionSet(t)
			dir := pipeTemp(t)
			s.foregroundWait = 150 * time.Millisecond
			const command = `while [ ! -e finish ]; do sleep .02; done; false | true`
			res, err := s.Execute(t.Context(), "bash", map[string]any{"command": command, "mode": mode}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out := decode(t, res)
			id, _ := out["jobId"].(string)
			if !res.OK || id == "" || out["pipe"] != nil || out["exitCode"] != nil {
				t.Fatalf("job receipt: %+v", res)
			}
			assertPipeTempEmpty(t, dir)
			if err := os.WriteFile(filepath.Join(ws, "finish"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			done, ok, err := m.Wait(t.Context(), []string{id}, 4*time.Second)
			if err != nil || !ok || done.State != session.JobCompleted || done.Command != command || done.ExitCode == nil || *done.ExitCode != 0 || done.StderrBytes != 0 {
				t.Fatalf("job: %+v %v", done, err)
			}
			assertPipeTempEmpty(t, dir)
		})
	}
}

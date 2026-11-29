//go:build !windows

package jobs

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// Park immediately on either side of the owner's admission read. The independent
// peer must commit its request while the worker is parked, not after an arbitrary delay.
func TestHelperE1AdmissionProcess(t *testing.T) {
	mode := os.Getenv("LCX_E1_ADMISSION_MODE")
	if mode != "before" && mode != "after" {
		t.Skip("subprocess fixture")
	}
	dir := os.Getenv("LCX_E1_ADMISSION_DIR")
	s, err := session.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var owner *Manager
	wrapped := &faultJobStore{Store: s}
	var once sync.Once
	input := bufio.NewReader(os.Stdin)
	wrapped.onGet = func(ctx context.Context, id string) (out Job, err error) {
		owner.mu.Lock()
		active := owner.active[id] != nil
		owner.mu.Unlock()
		if !active {
			return s.GetJob(ctx, id)
		}
		snapshotted := false
		once.Do(func() {
			if mode == "after" {
				out, err = s.GetJob(ctx, id)
				snapshotted = true
			}
			fmt.Printf("admission %s %d\n", id, os.Getpid())
			_, _ = input.ReadString('\n')
		})
		if snapshotted {
			return out, err
		}
		return s.GetJob(ctx, id)
	}
	owner, err = New(Options{Store: wrapped, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	job, err := owner.Submit(context.Background(), Spec{Command: "exec sleep 30", Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	// Read the store directly: the test caller must not consume the worker's barrier.
	waitTerminal(t, s, job.ID, 12*time.Second)
}

func TestE1ProcessAdmissionOrdering(t *testing.T) {
	for _, mode := range []string{"before", "after"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperE1AdmissionProcess$")
			cmd.Env = append(os.Environ(), "LCX_E1_ADMISSION_MODE="+mode, "LCX_E1_ADMISSION_DIR="+dir)
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = in.Close()
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			line, err := bufio.NewReader(out).ReadString('\n')
			var id string
			var pid int
			if err != nil {
				t.Fatal(err)
			}
			if n, err := fmt.Sscanf(strings.TrimSpace(line), "admission %s %d", &id, &pid); err != nil || n != 2 || pid != cmd.Process.Pid || pid == os.Getpid() {
				t.Fatalf("invalid owner handshake: %q", line)
			}
			s, err := session.Open(filepath.Join(dir, "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			peer, err := New(Options{Store: s, StateDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			type result struct {
				row Job
				err error
			}
			done := make(chan result, 1)
			go func() { j, e := peer.Cancel(ctx, id); done <- result{j, e} }()
			for {
				row, err := s.GetJob(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if row.State != session.JobRunning || row.PID != 0 || row.RunnerPID != pid {
					t.Fatalf("premature change at admission: %+v", row)
				}
				if row.CancelRequested {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if _, err := fmt.Fprintln(in, "release"); err != nil {
				t.Fatal(err)
			}
			r := awaitFault(t, done)
			if r.err != nil || r.row.State != session.JobCancelled || (r.row.PID == 0) != (mode == "before") {
				t.Fatalf("ordering %s: row=%+v err=%v", mode, r.row, r.err)
			}
			if r.row.PID > 0 && !groupGone(r.row.PID) {
				t.Fatalf("cancel preceded group exit: %d", r.row.PID)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

//go:build !windows

package runtime

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// e1RoleEnv selects the role of the owner child. It is set only by the parent, so TestHelperE1JobEngine is
// inert in a normal package run.
const (
	e1RoleEnv      = "LCX_E1_ROLE"
	e1WorkspaceEnv = "LCX_E1_WORKSPACE"
	e1RepoEnv      = "LCX_E1_REPO"
	e1DecoyEnv     = "LCX_E1_VERIFIED_DECOY_PGID"
	e1ReadyPrefix  = "E1READY "
)

// e1Ready is what the owner child reports after its jobs are running and queued.
type e1Ready struct {
	SessionID string   `json:"sessionId"`
	Running   []string `json:"running"`
	Queued    []string `json:"queued"`
	Pid       int      `json:"pid"`
}

// TestHelperE1JobEngine is the owner child of TestE1EngineProcess. It opens a real Engine on the parent's
// workspace and state, submits jobs, reports their ids, and then waits for the parent's release line. The
// parent kills it with cmd.Process.Kill; the child itself never kills anything.
func TestHelperE1JobEngine(t *testing.T) {
	if os.Getenv(e1RoleEnv) == "" {
		t.Skip("owner child of TestE1EngineProcess only")
	}
	e1RunOwner(t)
}

func e1RunOwner(t *testing.T) {
	// TestMain resets the child process's XDG_CONFIG_HOME. Give the owner
	// two workers so that the third job stays queued until a slot opens.
	useGlobalConfig(t, `{"execution":{"maxConcurrentJobs":2}}`)
	workspace, repo := os.Getenv(e1WorkspaceEnv), os.Getenv(e1RepoEnv)
	engine, err := Open(Options{Workspace: workspace, RepoDir: repo})
	if err != nil {
		t.Fatalf("owner open: %v", err)
	}
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "e1 owner"})
	if err != nil {
		t.Fatalf("owner session: %v", err)
	}
	var ids []string
	for i := 0; i < 3; i++ {
		cmd := fmt.Sprintf("sleep 90 & child=$!; echo $$ $child > ids-%d.tmp; mv ids-%d.tmp ids-%d; wait", i, i, i)
		info, err := engine.SubmitJob(ctx, JobRequest{SessionID: handle.ID, Command: cmd})
		if err != nil {
			t.Fatalf("owner submit %d: %v", i, err)
		}
		ids = append(ids, info.ID)
	}
	ready := e1Ready{SessionID: handle.ID, Pid: os.Getpid()}
	deadline := time.Now().Add(20 * time.Second)
	for {
		ready.Running, ready.Queued = nil, nil
		for _, id := range ids {
			row, err := engine.store.GetJob(ctx, id)
			if err != nil {
				t.Fatalf("owner read %s: %v", id, err)
			}
			switch row.State {
			case session.JobRunning:
				if row.PID > 0 {
					ready.Running = append(ready.Running, id)
				}
			case session.JobQueued:
				ready.Queued = append(ready.Queued, id)
			}
		}
		_, first := os.Stat(filepath.Join(workspace, "ids-0"))
		_, second := os.Stat(filepath.Join(workspace, "ids-1"))
		if len(ready.Running) == 2 && len(ready.Queued) == 1 && first == nil && second == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("owner never reached two running and one queued job: running=%v queued=%v", ready.Running, ready.Queued)
		}
		time.Sleep(10 * time.Millisecond)
	}
	raw, _ := json.Marshal(ready)
	fmt.Fprintln(os.Stdout, e1ReadyPrefix+string(raw))
	// Release barrier: the parent answers with one line on stdin before the owner does anything else.
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if strings.TrimSpace(line) == "close" {
		fmt.Fprintf(os.Stdout, "CLOSED %q\n", fmt.Sprint(engine.Close()))
		return
	}
	_ = engine.Close()
}

// e1Owner is a live owner child with its pipes and its ready report.
type e1Owner struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	reader *bufio.Reader
	ready  e1Ready
}

// e1StartOwner starts the owner child on workspace and repo and waits for its validated ready line.
func e1StartOwner(t *testing.T, workspace, repo string) *e1Owner {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperE1JobEngine$", "-test.v=false")
	cmd.Env = append(os.Environ(), e1RoleEnv+"=owner", e1WorkspaceEnv+"="+workspace, e1RepoEnv+"="+repo)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	o := &e1Owner{cmd: cmd, stdin: stdin, reader: bufio.NewReader(stdout)}
	t.Cleanup(func() { e1KillOwner(o) })
	line, err := e1ReadLineWithin(o.reader, 30*time.Second)
	if err != nil || !strings.HasPrefix(line, e1ReadyPrefix) {
		t.Fatalf("owner ready line %q: %v", line, err)
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, e1ReadyPrefix)), &o.ready); err != nil {
		t.Fatalf("owner ready payload: %v", err)
	}
	if o.ready.Pid != cmd.Process.Pid {
		t.Fatalf("owner reported pid %d, started pid %d", o.ready.Pid, cmd.Process.Pid)
	}
	return o
}

// e1KillOwner kills and reaps the exact owner handle the parent started. It is idempotent.
func e1KillOwner(o *e1Owner) {
	_ = o.stdin.Close()
	if o.cmd.ProcessState == nil {
		_ = o.cmd.Process.Kill()
		_ = o.cmd.Wait()
	}
}

// e1ReadLineWithin reads one line from r with a bounded wait.
func e1ReadLineWithin(r *bufio.Reader, d time.Duration) (string, error) {
	type res struct {
		line string
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		line, err := r.ReadString('\n')
		ch <- res{strings.TrimRight(line, "\n"), err}
	}()
	select {
	case r := <-ch:
		return r.line, r.err
	case <-time.After(d):
		return "", fmt.Errorf("no line within %s", d)
	}
}

// e1WaitGone waits until pid no longer exists, bounded by d.
func e1WaitGone(pid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// e1Shared is one temp workspace and state directory shared by the owner child and the parent's peers.
type e1Shared struct {
	workspace string
	repo      string
}

func e1NewShared(t *testing.T) e1Shared {
	t.Helper()
	ws := t.TempDir()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	return e1Shared{workspace: ws, repo: repo}
}

// e1Peer opens an independent Engine on the same workspace and state.
func e1Peer(t *testing.T, s e1Shared) *Engine {
	t.Helper()
	engine, err := Open(Options{Workspace: s.workspace, RepoDir: s.repo})
	if err != nil {
		t.Fatalf("peer open: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	return engine
}

// Require both real processes to belong to the job's freshly reported group before acting.
func e1Group(t *testing.T, s e1Shared, index int, job session.Job) []int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.workspace, fmt.Sprintf("ids-%d", index)))
	if err != nil {
		t.Fatal(err)
	}
	var shell, child int
	if n, err := fmt.Sscanf(string(raw), "%d %d", &shell, &child); err != nil || n != 2 || shell == child {
		t.Fatalf("invalid process handshake %q", raw)
	}
	for _, pid := range []int{shell, child} {
		group, err := syscall.Getpgid(pid)
		if err != nil || pid <= 1 || group <= 1 || group != job.PID {
			t.Fatalf("pid %d group=%d want owned group %d: %v", pid, group, job.PID, err)
		}
	}
	return []int{shell, child, -job.PID}
}

func e1Gone(t *testing.T, ids []int, timeout time.Duration) {
	t.Helper()
	for _, id := range ids {
		if !e1WaitGone(id, timeout) {
			t.Fatalf("process/group %d still present", id)
		}
	}
}

func e1SQL(t *testing.T, peer *Engine, query string) {
	t.Helper()
	db, err := sql.Open("sqlite3", peer.store.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

// e1JobState reads a job row through the peer's own store handle.
func e1JobState(t *testing.T, engine *Engine, id string) session.Job {
	t.Helper()
	row, err := engine.store.GetJob(context.Background(), id)
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	return row
}

// TestE1EngineProcess runs the owner in a separate OS process and drives it through peers that are
// independent Engines on the same SQLite database.
func TestE1EngineProcess(t *testing.T) {
	t.Run("peer_cancel", func(t *testing.T) {
		s := e1NewShared(t)
		owner := e1StartOwner(t, s.workspace, s.repo)
		peer := e1Peer(t, s)
		group := e1Group(t, s, 0, e1JobState(t, peer, owner.ready.Running[0]))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		info, err := peer.CancelJob(ctx, owner.ready.Running[0])
		if err != nil {
			t.Fatalf("peer cancel: %v", err)
		}
		if info.State != string(session.JobCancelled) {
			t.Fatalf("peer cancel state=%q, want cancelled by the owner", info.State)
		}
		e1Gone(t, group, 0)
		e1KillOwner(owner)
	})

	t.Run("delete_session", func(t *testing.T) {
		s := e1NewShared(t)
		owner := e1StartOwner(t, s.workspace, s.repo)
		peer := e1Peer(t, s)
		group := e1Group(t, s, 0, e1JobState(t, peer, owner.ready.Running[0]))
		second := e1Group(t, s, 1, e1JobState(t, peer, owner.ready.Running[1]))
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := peer.DeleteSession(ctx, owner.ready.SessionID, WorktreeCleanup{}); err != nil {
			t.Fatalf("peer delete: %v", err)
		}
		e1Gone(t, append(group, second...), 0)
		if _, err := peer.store.Get(ctx, owner.ready.SessionID); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("session survived deletion: %v", err)
		}
		for _, id := range append(owner.ready.Running, owner.ready.Queued...) {
			if _, err := peer.store.GetJob(ctx, id); !errors.Is(err, session.ErrNotFound) {
				t.Fatalf("job %s survived deletion: %v", id, err)
			}
			if _, err := os.Stat(filepath.Join(s.repo, "jobs", id)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("job %s output survived deletion: %v", id, err)
			}
		}
		e1KillOwner(owner)
	})

	t.Run("owner_crash", func(t *testing.T) {
		s := e1NewShared(t)
		owner := e1StartOwner(t, s.workspace, s.repo)
		peer := e1Peer(t, s)
		group := e1Group(t, s, 0, e1JobState(t, peer, owner.ready.Running[0]))
		// SIGKILL the actual owner process; then the database is reopened, which runs recovery.
		if err := owner.cmd.Process.Kill(); err != nil {
			t.Fatalf("kill owner: %v", err)
		}
		_ = owner.cmd.Wait()
		e1Gone(t, group, 5*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		defer cancel()
		info, err := peer.CancelJob(ctx, owner.ready.Running[0])
		if err != nil || info.State != session.JobOutcomeUnknown {
			t.Fatalf("existing peer cancel of a dead owner's job: state=%q err=%v, want outcome_unknown", info.State, err)
		}
		if row := e1JobState(t, peer, owner.ready.Running[0]); row.State != session.JobOutcomeUnknown || !row.CancelRequested {
			t.Fatalf("existing peer row after cancel: %+v", row)
		}
		reopened := e1Peer(t, s)
		running := e1JobState(t, reopened, owner.ready.Running[0])
		if running.State != session.JobOutcomeUnknown {
			t.Fatalf("running job of a dead owner after reopen: state=%q, want outcome_unknown", running.State)
		}
		second := e1JobState(t, reopened, owner.ready.Running[1])
		if second.State != session.JobOutcomeUnknown {
			t.Fatalf("second running job of a dead owner after reopen: state=%q, want outcome_unknown", second.State)
		}
		queued := e1JobState(t, reopened, owner.ready.Queued[0])
		if queued.State != session.JobCancelled {
			t.Fatalf("queued job of a dead owner after reopen: state=%q, want cancelled", queued.State)
		}
		if _, err := os.Stat(filepath.Join(s.workspace, "ids-2")); !errors.Is(err, os.ErrNotExist) || !queued.StartedAt.IsZero() {
			t.Fatalf("dead owner's queued command started: %v, %+v", err, queued)
		}
	})

	t.Run("close_failure", func(t *testing.T) {
		s := e1NewShared(t)
		owner := e1StartOwner(t, s.workspace, s.repo)
		peer := e1Peer(t, s)
		group := e1Group(t, s, 0, e1JobState(t, peer, owner.ready.Running[0]))
		e1SQL(t, peer, `CREATE TRIGGER deny_queue BEFORE UPDATE ON jobs WHEN OLD.state='queued' AND NEW.state='cancelled' BEGIN SELECT RAISE(FAIL,'fixture queue denied'); END`)
		e1SQL(t, peer, `CREATE TRIGGER deny_finish BEFORE UPDATE ON jobs WHEN OLD.state='running' AND NEW.state!='running' BEGIN SELECT RAISE(FAIL,'fixture finish denied'); END`)
		if _, err := fmt.Fprintln(owner.stdin, "close"); err != nil {
			t.Fatal(err)
		}
		response, err := e1ReadLineWithin(owner.reader, 12*time.Second)
		if err != nil || !strings.Contains(response, "fixture queue denied") || !strings.Contains(response, "fixture finish denied") {
			t.Fatalf("Engine.Close did not return both persistence errors: %s %v", response, err)
		}
		e1Gone(t, group, 0)
		if e1JobState(t, peer, owner.ready.Queued[0]).State != session.JobQueued || e1JobState(t, peer, owner.ready.Running[0]).State != session.JobRunning {
			t.Fatal("failed persistence misreported as clean")
		}
	})

	t.Run("partial_cancel", func(t *testing.T) {
		s := e1NewShared(t)
		owner := e1StartOwner(t, s.workspace, s.repo)
		peer := e1Peer(t, s)
		group := e1Group(t, s, 0, e1JobState(t, peer, owner.ready.Running[0]))
		denied := owner.ready.Running[1]
		e1SQL(t, peer, fmt.Sprintf(`CREATE TRIGGER deny_one BEFORE UPDATE OF cancel_requested ON jobs WHEN OLD.job_id='%s' BEGIN SELECT RAISE(FAIL,'fixture request denied'); END`, denied))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := peer.DeleteSession(ctx, owner.ready.SessionID, WorktreeCleanup{}); err == nil || !strings.Contains(err.Error(), "fixture request denied") {
			t.Fatalf("expected session deletion failure for %s, got %v", denied, err)
		}
		if _, err := peer.store.Get(ctx, owner.ready.SessionID); err != nil {
			t.Fatalf("partially cancelled session was deleted: %v", err)
		}
		if e1JobState(t, peer, denied).State != session.JobRunning || e1JobState(t, peer, owner.ready.Running[0]).State != session.JobCancelled {
			t.Fatal("healthy and failed sibling cancellation not distinguished")
		}
		e1Gone(t, group, 0)
	})

	t.Run("decoy", func(t *testing.T) {
		s := e1NewShared(t)
		owner := e1StartOwner(t, s.workspace, s.repo)
		// A private bidirectional pipe proves the decoy still executes, even if a
		// killed-but-unreaped leader would still answer signal 0.
		decoy := exec.Command("sh", "-c", `echo ready; while read -r line; do echo "$line"; done`)
		decoy.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		input, err := decoy.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := decoy.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := decoy.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = input.Close(); _ = decoy.Process.Kill(); _ = decoy.Wait() })
		pipe := bufio.NewReader(output)
		if msg, err := e1ReadLineWithin(pipe, 3*time.Second); err != nil || msg != "ready" {
			t.Fatalf("decoy handshake: %q %v", msg, err)
		}
		group, err := syscall.Getpgid(decoy.Process.Pid)
		if err != nil || group != decoy.Process.Pid || group <= 1 {
			t.Fatal("decoy is not our own group leader")
		}
		t.Setenv(e1DecoyEnv, strconv.Itoa(decoy.Process.Pid))
		peer := e1Peer(t, s)
		row := e1JobState(t, peer, owner.ready.Running[0])
		if row.RunnerPID != owner.cmd.Process.Pid || row.RunnerPID == os.Getpid() {
			t.Fatal("owner is not the verified foreign process")
		}
		row.ID, row.PID, row.Command = "e1_decoy_fixture", group, "true"
		if err := peer.store.InsertJob(context.Background(), row, 64, 8); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		defer cancel()
		if _, err := peer.CancelJob(ctx, row.ID); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("nonresponsive owner: %v", err)
		}
		if got := e1JobState(t, peer, row.ID); !got.CancelRequested || got.State != session.JobRunning || got.PID != group {
			t.Fatalf("bad decoy row %+v", got)
		}
		if _, err := fmt.Fprintln(input, "alive"); err != nil {
			t.Fatalf("verified decoy lost after cancel: %v", err)
		}
		if msg, err := e1ReadLineWithin(pipe, 2*time.Second); err != nil || msg != "alive" {
			t.Fatalf("verified decoy lost after cancel: %q %v", msg, err)
		}
	})
}

// Revoking a session stops its running and queued jobs in another process before the revocation returns. A job of
// another session is untouched, and a job submitted to the revoked session afterwards is refused.
func TestSessionRevokeStopsForeignJobs(t *testing.T) {
	s := e1NewShared(t)
	owner := e1StartOwner(t, s.workspace, s.repo)
	peer := e1Peer(t, s)
	ctx := context.Background()
	unrelated, err := peer.NewSession(ctx, SessionOptions{Goal: "unrelated"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := peer.SubmitJob(ctx, JobRequest{SessionID: unrelated.ID, Command: "sleep 90"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = peer.CancelJob(context.Background(), other.ID) })
	waitJobState(t, peer, other.ID, session.JobRunning, 10*time.Second)
	first := e1Group(t, s, 0, e1JobState(t, peer, owner.ready.Running[0]))
	second := e1Group(t, s, 1, e1JobState(t, peer, owner.ready.Running[1]))
	if _, err := peer.RevokeSource(ctx, SourceSession, owner.ready.SessionID, "user_revoked"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	// The groups must already be gone when the revocation returns: no grace period after the return.
	e1Gone(t, first, 0)
	e1Gone(t, second, 0)
	for _, id := range owner.ready.Running {
		if row := e1JobState(t, peer, id); row.State != session.JobCancelled || !row.CancelRequested {
			t.Fatalf("running job after revoke: %+v", row)
		}
	}
	if row := e1JobState(t, peer, owner.ready.Queued[0]); row.State != session.JobCancelled || row.PID != 0 {
		t.Fatalf("queued job after revoke: %+v", row)
	}
	if _, err := os.Stat(filepath.Join(s.workspace, "ids-2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a queued job of the revoked session ran: %v", err)
	}
	if row := e1JobState(t, peer, other.ID); row.State != session.JobRunning {
		t.Fatalf("unrelated job touched by the revocation: %+v", row)
	}
	if _, err := peer.SubmitJob(ctx, JobRequest{SessionID: owner.ready.SessionID, Command: "true"}); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("submit to the revoked session: %v, want ErrFenced", err)
	}
}

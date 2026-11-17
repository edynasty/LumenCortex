//go:build unix

package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// SOL-CR-004 across real OS processes. Each process owns its own Engine on one workspace state
// database. The parent drives both writer orders with stdin/stdout pipe barriers: a held run reports
// READY from its first provider request (so admission and BeginRun are already committed) and waits
// for a release line; an enable process reports ENABLED after EnableCognition committed and exits.
// The run is released only after the enable process is observed to have completed, so success never
// depends on a sleep, a file poll or probabilistic scheduling.

const (
	cpRoleEnv    = "LCX_CP_ROLE"
	cpWSEnv      = "LCX_CP_WS"
	cpSessionEnv = "LCX_CP_SESSION"
	cpModeEnv    = "LCX_CP_MODE"

	cpRoleHeld     = "held"
	cpRoleEnable   = "enable"
	cpRoleDisabled = "disabled"

	cpReadyLine   = "CP READY"
	cpEnabledLine = "CP ENABLED"
	cpResultLine  = "CP RESULT "

	// cpProcessIterations is the bounded repeat of both orders. Each iteration uses a fresh
	// workspace and state database.
	cpProcessIterations = 3
	cpBarrierWithin     = 30 * time.Second
)

// cpResult is what a helper process reports on its CP RESULT line.
type cpResult struct {
	Status            string   `json:"status"`
	Error             string   `json:"error,omitempty"`
	Conflict          bool     `json:"conflict,omitempty"`
	Calls             int      `json:"calls"`
	ToolCounts        []int    `json:"toolCounts,omitempty"`
	FirstTools        []string `json:"firstTools,omitempty"`
	Denied            string   `json:"denied,omitempty"`
	MessagesBefore    int      `json:"messagesBefore,omitempty"`
	MessagesAfter     int      `json:"messagesAfter,omitempty"`
	SessionStatusFrom string   `json:"sessionStatusBefore,omitempty"`
	SessionStatusTo   string   `json:"sessionStatusAfter,omitempty"`
}

// TestHelperCognitionPosture is the child process of the pipe-barrier tests. It is inert when
// LCX_CP_ROLE is unset, so a normal package run only skips it.
func TestHelperCognitionPosture(t *testing.T) {
	if role := os.Getenv(cpRoleEnv); role != "" {
		cpRunRole(t, role)
		return
	}
	t.Skip("cognition posture helper process only")
}

func cpRunRole(t *testing.T, role string) {
	workspace := os.Getenv(cpWSEnv)
	engine, err := Open(Options{Workspace: workspace})
	if err != nil {
		cpEmit(cpResult{Error: "open: " + err.Error()})
		return
	}
	defer engine.Close()
	ctx := context.Background()

	switch role {
	case cpRoleHeld:
		session := os.Getenv(cpSessionEnv)
		in := bufio.NewReader(os.Stdin)
		provider := &postureProvider{respond: func(n int, _ protocol.ProviderRequest) protocol.ProviderResponse {
			switch n {
			case 0:
				fmt.Fprintln(os.Stdout, cpReadyLine)
				if _, waitErr := in.ReadString('\n'); waitErr != nil {
					cpEmit(cpResult{Error: "release read: " + waitErr.Error()})
				}
				return toolCalls(tc("read-1", "read_file", `{"path":"posture.md"}`))
			case 1:
				return toolCalls(tc("state-1", "note_write", `{"text":"ordinary task state"}`))
			case 2:
				return toolCalls(tc("cog-1", "read_knowledge", `{"ref":""}`))
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "ordinary terminal answer"}, FinishReason: "stop"}
		}}
		_ = os.WriteFile(filepath.Join(workspace, "posture.md"), []byte("ordinary workspace evidence\n"), 0o644)
		result, err := engine.runAgentWith(ctx, session, provider, AgentOptions{Policy: "full", MaxSteps: 6, Cognition: CognitionMode(os.Getenv(cpModeEnv))})
		report := cpResult{Status: result.Status, Calls: provider.calls()}
		for i := range provider.calls() {
			report.ToolCounts = append(report.ToolCounts, len(toolNames(provider.request(t, i))))
		}
		if provider.calls() > 0 {
			report.FirstTools = toolNames(provider.request(t, 0))
			report.Denied = lastToolResult(provider.request(t, provider.calls()-1), "cog-1")
		}
		if err != nil {
			report.Error = err.Error()
		}
		cpEmit(report)
	case cpRoleEnable:
		if err := engine.EnableCognition(ctx); err != nil {
			cpEmit(cpResult{Error: "enable: " + err.Error()})
			return
		}
		fmt.Fprintln(os.Stdout, cpEnabledLine)
	case cpRoleDisabled:
		handle, err := engine.NewSession(ctx, SessionOptions{Goal: "disabled process run"})
		if err != nil {
			cpEmit(cpResult{Error: "new session: " + err.Error()})
			return
		}
		beforeStatus := cpStatus(t, engine, handle.ID)
		beforeMessages := countRows(t, engine, `SELECT count(*) FROM session_messages WHERE session_id = ?`, handle.ID)
		mode := CognitionMode(os.Getenv(cpModeEnv))
		provider := &postureProvider{respond: func(int, protocol.ProviderRequest) protocol.ProviderResponse { return cogFinal("inherit enabled") }}
		_, runErr := engine.runAgentWith(ctx, handle.ID, provider, AgentOptions{
			Policy: "full", MaxSteps: 2, Cognition: mode,
		})
		report := cpResult{
			Conflict:          errors.Is(runErr, ErrCognitionPostureConflict),
			Calls:             provider.calls(),
			MessagesBefore:    beforeMessages,
			MessagesAfter:     countRows(t, engine, `SELECT count(*) FROM session_messages WHERE session_id = ?`, handle.ID),
			SessionStatusFrom: beforeStatus,
			SessionStatusTo:   cpStatus(t, engine, handle.ID),
		}
		if provider.calls() > 0 {
			report.ToolCounts = []int{len(provider.request(t, 0).Tools)}
		}
		if runErr != nil {
			report.Error = runErr.Error()
		}
		cpEmit(report)
	default:
		t.Fatalf("unknown role %q", role)
	}
}

func cpStatus(t *testing.T, engine *Engine, id string) string {
	t.Helper()
	_, info, err := engine.Session(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return info.Status
}

func cpEmit(r cpResult) {
	raw, _ := json.Marshal(r)
	os.Stdout.WriteString(cpResultLine + string(raw) + "\n")
}

// cpProc is one helper process and its line stream. Lines are read continuously by a goroutine;
// expect takes them with a bounded failure timeout, never a sleep.
type cpProc struct {
	cmd      *exec.Cmd
	lines    chan string
	stdin    *bufio.Writer
	waitOnce sync.Once
	waitErr  error
}

func (p *cpProc) reap() error {
	p.waitOnce.Do(func() { p.waitErr = p.cmd.Wait() })
	return p.waitErr
}

func cpStart(t *testing.T, workspace, role, session string, mode CognitionMode) *cpProc {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperCognitionPosture$", "-test.count=1")
	cmd.Env = append(os.Environ(), cpRoleEnv+"="+role, cpWSEnv+"="+workspace, cpSessionEnv+"="+session, cpModeEnv+"="+string(mode))
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	proc := &cpProc{cmd: cmd, lines: make(chan string, 64), stdin: bufio.NewWriter(stdin)}
	t.Cleanup(func() {
		if proc.cmd.ProcessState == nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = proc.reap()
	})
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			proc.lines <- sc.Text()
		}
		close(proc.lines)
	}()
	return proc
}

func (p *cpProc) expect(t *testing.T, want string) string {
	t.Helper()
	timeout := time.After(cpBarrierWithin)
	for {
		select {
		case line, ok := <-p.lines:
			if !ok {
				t.Fatalf("helper %v exited before %q", p.cmd.Args, want)
			}
			if strings.HasPrefix(line, want) {
				return strings.TrimPrefix(line, want)
			}
		case <-timeout:
			t.Fatalf("helper %v did not report %q within %s", p.cmd.Args, want, cpBarrierWithin)
		}
	}
}

func (p *cpProc) release(t *testing.T) {
	t.Helper()
	if _, err := p.stdin.WriteString("release\n"); err != nil {
		t.Fatalf("release held run: %v", err)
	}
	if err := p.stdin.Flush(); err != nil {
		t.Fatalf("flush release: %v", err)
	}
}

func (p *cpProc) result(t *testing.T) cpResult {
	t.Helper()
	line := p.expect(t, cpResultLine)
	var got cpResult
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		t.Fatalf("helper result %q: %v", line, err)
	}
	if err := p.reap(); err != nil {
		t.Fatalf("helper %v: %v", p.cmd.Args, err)
	}
	return got
}

func (p *cpProc) wait(t *testing.T) {
	t.Helper()
	if err := p.reap(); err != nil {
		t.Fatalf("helper %v: %v", p.cmd.Args, err)
	}
}

// cpCreateSession creates the workspace's state database and the session a held process runs, before
// any child opens the workspace.
func cpCreateSession(t *testing.T, workspace, goal string) string {
	t.Helper()
	engine := openEngineAt(t, workspace)
	handle := newTestSession(t, engine, goal)
	return handle.ID
}

// TestCognitionPostureIndependentProcessesBothOrders runs two real processes per iteration, in both
// writer orders, on a fresh state database each time. Admit-first proves an Engine that enabled
// durable cognition in another process cannot retroactively change a run whose admission already
// committed. Enable-first proves a disabled Runtime is refused with no model request and no execution
// state change.
func TestCognitionPostureIndependentProcessesBothOrders(t *testing.T) {
	for _, mode := range []CognitionMode{CognitionInherit, CognitionDisabled} {
		for iteration := range cpProcessIterations {
			t.Run("admit-first/"+string(mode)+"/"+strconv.Itoa(iteration), func(t *testing.T) {
				workspace := t.TempDir()
				engine := openEngineAt(t, workspace)
				session := cpCreateSession(t, workspace, "held process run")

				held := cpStart(t, workspace, cpRoleHeld, session, mode)
				held.expect(t, cpReadyLine)
				// Admission and BeginRun are committed: READY is printed only when the run reached its
				// first provider request, which is after both transactions.

				enable := cpStart(t, workspace, cpRoleEnable, "", mode)
				enable.expect(t, cpEnabledLine)
				enable.wait(t)
				// Only now, with EnableCognition observed complete, is the run released.
				held.release(t)
				result := held.result(t)
				if result.Error != "" || result.Status != "completed" {
					t.Fatalf("held run = %+v", result)
				}
				if result.Calls < 4 {
					t.Fatalf("held run made %d requests, want the full script", result.Calls)
				}
				for i, count := range result.ToolCounts {
					if count != postureBaselineTools {
						t.Fatalf("held run request %d offered %d tools, want %d: %v", i, count, postureBaselineTools, result.FirstTools)
					}
				}
				for _, name := range postureCognitiveTools {
					if containsString(result.FirstTools, name) {
						t.Fatalf("held run was offered %s after a concurrent enable: %v", name, result.FirstTools)
					}
				}
				if !strings.Contains(result.Denied, "not allowed") {
					t.Fatalf("held run's read_knowledge call was not refused by the working set: %q", result.Denied)
				}
				cpAssertOffDatabase(t, engine)
			})

			t.Run("enable-first/"+string(mode)+"/"+strconv.Itoa(iteration), func(t *testing.T) {
				workspace := t.TempDir()
				engine := openEngineAt(t, workspace)

				enable := cpStart(t, workspace, cpRoleEnable, "", mode)
				enable.expect(t, cpEnabledLine)
				enable.wait(t)

				disabled := cpStart(t, workspace, cpRoleDisabled, "", mode)
				result := disabled.result(t)
				if mode == CognitionInherit {
					if result.Error != "" || result.Calls != 1 || len(result.ToolCounts) != 1 || result.ToolCounts[0] != postureEnabledTools || result.SessionStatusTo != "completed" || postureDirty(t, engine) != 1 {
						t.Fatalf("inherited activation did not apply to new Run: %+v", result)
					}
					return
				}
				if !result.Conflict {
					t.Fatalf("a disabled run after durable enablement was not refused with ErrCognitionPostureConflict: %+v", result)
				}
				if result.Calls != 0 {
					t.Fatalf("the refused process run made %d provider request(s)", result.Calls)
				}
				if result.MessagesBefore != result.MessagesAfter {
					t.Fatalf("the refused process run changed the transcript: %d -> %d", result.MessagesBefore, result.MessagesAfter)
				}
				if result.SessionStatusFrom != "created" || result.SessionStatusTo != "created" {
					t.Fatalf("the refused process run changed status %q -> %q", result.SessionStatusFrom, result.SessionStatusTo)
				}
				if postureDirty(t, engine) != 0 {
					t.Fatal("the refused process run advanced dirty_revision")
				}
				if n := countRows(t, engine, `SELECT count(*) FROM maintenance_sources`); n != 0 {
					t.Fatalf("the refused process run queued %d maintenance source(s)", n)
				}
			})
		}
	}
}

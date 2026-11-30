package jobs

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"

	"github.com/edynasty/LumenCortex/internal/shell"
)

// execCommand is one started shell command: the managed process the manager signals and the wait it
// observes. The command runs under the shell's crash guard, so its process group ends with this process.
type execCommand struct {
	cmd     *exec.Cmd
	managed *shell.ManagedProcess
	// A promoted command already has a waiter; join it instead of calling Cmd.Wait twice.
	foreground *shell.Foreground
}

// Pid is the diagnostic process id recorded on the job row: on POSIX the id of the process group that
// holds the command, on Windows the managed shell's pid. No other manager signals it: stops reach the
// command only through the owner's live managed handle, and a stored pid is not proof the process is
// still the owner's.
func (c *execCommand) Pid() int { return controlPID(c.cmd) }

// Wait waits for the command to exit and its pipes to close (bounded by the wait delay the start set).
// A shell that exited 0 while a process it started kept stdout or stderr open past the delay
// succeeded: exec reports that as ErrWaitDelay, which Wait drops, as the foreground runner does
// (shell.Runner). A failed cleanup of the command's tree is still an error.
func (c *execCommand) Wait() error {
	if c.foreground != nil {
		return c.foreground.Wait()
	}
	err := c.managed.Wait()
	if errors.Is(err, exec.ErrWaitDelay) && !errors.Is(err, shell.ErrCleanup) {
		return nil
	}
	return err
}

// ProcessState is the exit state Wait recorded, nil before it returns.
func (c *execCommand) ProcessState() *os.ProcessState { return c.cmd.ProcessState }

// startCommand starts the command in its own process group under the shell's crash guard, so a kill
// reaches everything it started and the group dies if this process does. The command runs in dir
// through the bash tool's interpreter (shell.Bash, ADR-0019 §0), so a background bash call means what a
// foreground one does.
func startCommand(dir, command string, stdout, stderr io.Writer) (*execCommand, error) {
	interp := shell.Bash()
	cmd := exec.CommandContext(context.Background(), interp.Path, append(slices.Clip(interp.Args), command)...)
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// A surviving background child must not keep the job open past the grace period.
	cmd.WaitDelay = killGrace
	managed, err := shell.StartManaged(cmd)
	if err != nil {
		return nil, err
	}
	return &execCommand{cmd: cmd, managed: managed}, nil
}

package toolset

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/internal/shell"
)

// A detached server can inherit descriptors indefinitely. Give Bash a private
// pathname instead, with no extra descriptor open when the command starts.
type pipeProbe struct {
	path string
	file os.FileInfo
}

func pipeCommand(interp shell.Interpreter, command string) (string, *pipeProbe) {
	if interp.IsZero() || interp.Name != "bash" || !strings.Contains(command, "|") {
		return command, nil
	}
	base := os.TempDir()
	if !filepath.IsAbs(base) || strings.ContainsAny(base, "\r\n") {
		return command, nil
	}
	dir, err := os.MkdirTemp(base, "lcx-pipe-")
	if err != nil {
		return command, nil
	}
	f, err := os.CreateTemp(dir, "p")
	if err != nil {
		os.Remove(dir)
		return command, nil
	}
	info, err := f.Stat()
	if f.Close() != nil || err != nil {
		os.Remove(f.Name())
		os.Remove(dir)
		return command, nil
	}
	// Both expansions must happen in the first assignment: even saving $? on
	// its own resets PIPESTATUS. Quoted [@] preserves the same stages as [*]
	// without joining them with a possibly empty or readonly user IFS.
	// Use a fresh variable and quote both shell parses
	// (trap installation and execution), never the user's script. Git Bash accepts
	// drive paths with forward slashes. The file test skips a promoted job's EXIT.
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	// A file-size limit may kill the writer with SIGXFSZ. Isolate only the
	// write, not the assignment that captures the original stages and status.
	body := fmt.Sprintf(`{ %[1]s=("$?" %[2]s "${PIPESTATUS[@]}"); `+
		`if [[ -f "${%[1]s[1]}" && ! -L "${%[1]s[1]}" ]]; then `+
		`(builtin printf '%%s\n' "${%[1]s[@]:2}" >| "${%[1]s[1]}") || :; fi; `+
		`builtin exit "${%[1]s[0]}"; } 2>/dev/null`, "__lcx_"+filepath.Base(f.Name()), quote(filepath.ToSlash(f.Name())))
	// Keep the prefix on the same line. Respect a startup trap; a later user
	// trap naturally replaces ours.
	prefix := `if [[ -z $(trap -p EXIT) ]]; then builtin trap ` + quote(body) + ` EXIT; fi; `
	// Keep the original argv when wrapping risks Linux's 32-page per-string
	// limit or the Windows command-line limit (including quoting overhead).
	n := len(prefix) + len(command)
	if n >= 128<<10 || runtime.GOOS == "windows" && n+len(interp.Path) >= 15<<10 {
		os.Remove(f.Name())
		os.Remove(dir)
		return command, nil
	}
	return prefix + command, &pipeProbe{f.Name(), info}
}

func (p *pipeProbe) finish(result shell.Result, jobID string) []int {
	if p == nil {
		return nil
	}
	dir := filepath.Dir(p.path)
	// On handoff the shell may already have tested the file but not yet opened
	// it. Retire its parent first so even that redirection cannot recreate it.
	if jobID != "" && os.Rename(dir, dir+".done") == nil {
		dir += ".done"
		p.path = filepath.Join(dir, filepath.Base(p.path))
	}
	defer os.Remove(dir)
	defer os.Remove(p.path)
	if jobID != "" || result.ExitCode != 0 || result.Cancelled || result.TimedOut {
		return nil
	}
	// A command can replace or corrupt the file. Never wait on a FIFO or read
	// arbitrary output back into the receipt.
	f, err := os.OpenFile(p.path, os.O_RDONLY|wp8Nonblock, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, p.file) || info.Size() < 4 || info.Size() > 64<<10 {
		return nil
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil || data[len(data)-1] != '\n' {
		return nil
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return nil
	}
	codes := make([]int, len(fields))
	failed := false
	for i, field := range fields {
		code, err := strconv.ParseUint(field, 10, 8)
		if err != nil {
			return nil
		}
		codes[i] = int(code)
		if i < len(fields)-1 && code != 0 && code != 141 {
			failed = true
		}
	}
	if !failed {
		return nil
	}
	return codes
}

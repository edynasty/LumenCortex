package exp002r

import "testing"

// Pre-launch EXP002R-LIMIT-SINGLEPROC prediction plus the trusted exit status
// decide the disposition reason. The dangerous direction is a fork-denied shape
// predicted as single-process: its exit 128 would then become t* evidence.
func TestSingleProcessShapeClassification(t *testing.T) {
	shim := func(w string) bool { return w == "git" || w == "/usr/bin/git" || w == "make" }
	const (
		none  = ToolDispositionReason("")
		shell = ReasonShellProcessCreationDenied
		prog  = ReasonChildProcessProgramDenied
		xcs   = ReasonXcselectShimUnavailable
	)
	for _, c := range []struct {
		cmd  string
		exit int // exit status observed under the agent profile
		want ToolDispositionReason
	}{
		// The 21 Opus SimpleCommandsExecInPlace shapes with their observed status.
		{"ls", 0, none},
		{"pwd", 0, none},
		{"python3 --version", 0, none},
		{"exec python3 --version", 0, none},
		{"cat README.md", 0, none},
		{"grep -rn def src", 0, none},
		{"python3 -m unittest discover -s tests -v", 1, none},
		{"python3 -B -m unittest discover -s tests", 1, none},
		{"exec python3 -m unittest discover -s tests 2>&1", 1, none},
		{"false || echo C", 0, none},
		{"python3 -m unittest discover -s tests 2>&1", 128, shell},
		{"python3 -m unittest discover -s tests > out.txt", 128, shell},
		{"cd tests && python3 -m unittest", 128, shell},
		{"python3 -m unittest discover -s tests | tail -n 20", 128, shell},
		{"cat README.md | head -5", 128, shell},
		{"echo A > a.txt; /bin/cat a.txt", 128, shell},
		{"echo $(pwd)", 128, shell},
		{"sleep 0 &", 128, shell},
		{"ls /workspace", 1, none},
		{"python3 /workspace/tests/test_public.py", 2, none},
		{"python -m unittest", 127, none},
		// A program's own exit 128 from a simple command stays a domain failure
		// (e.g. git "fatal:" from a real, non-shim git binary).
		{"/opt/git/bin/git rev-parse nosuchref", 128, none},
		{"exit 128", 128, none},
		// Builtin-only compound exiting 128 is indistinguishable from a fork
		// denial and is conservatively excluded from t*.
		{"true; exit 128", 128, shell},
		// A compound whose failure is not the fork status ran without denial.
		{"cd tests && exec python3 -m unittest", 1, none},
		// Quoting: operators inside quotes or escaped are literal.
		{"echo 'a|b'", 0, none},
		{"grep -n 'a|b' src/x.py", 1, none},
		{`grep -n "a;b" src/x.py`, 1, none},
		{`grep -n a\|b src/x.py`, 1, none},
		{`python3 -c "import sys; sys.exit(128)"`, 128, none},
		{`echo "$(pwd)"`, 128, shell},
		{"echo `pwd`", 128, shell},
		{`echo "it's"`, 0, none},
		{"echo 'unterminated", 2, none},
		{"python3 x.py 'unterminated", 128, shell},
		{"cat <<EOF\nhi\nEOF", 128, shell},
		{"cat <<< hi", 128, shell},
		{"cat <(echo hi)", 128, shell},
		{"exec cat <<< hi", 1, none},
		{"exec >out.txt python3 x.py", 1, none},
		{"exec python3 x.py &>/dev/null", 1, none},
		{"python3 x.py &>/dev/null", 128, shell},
		{"exec python3 x.py | tail", 128, shell},
		{"python3 x.py # note", 128, shell},
		{"python3 x.py#1", 128, none},
		{"FOO=1 python3 x.py", 128, none},
		{"time python3 x.py", 128, shell},
		{"! python3 x.py", 128, shell},
		{"command python3 x.py", 128, shell},
		{"if python3 x.py; then echo y; fi", 128, shell},
		{"(python3 x.py)", 128, shell},
		{"{ python3 x.py; }", 128, shell},
		// Programs that need a child process report it with their own status.
		{"sh -c 'python3 x.py | cat'", 128, prog},
		{"bash -c 'python3 x.py'", 1, prog},
		{"zsh -c 'a | b'", 1, prog},
		{"/usr/bin/time python3 x.py", 1, prog},
		{"xargs rm", 1, prog},
		{"eval exec git status", 71, prog},
		{"exec time python3 x.py", 1, prog},
		// xcode-select developer-tool shims.
		{"git status", 71, xcs},
		{"git apply fix.patch", 71, xcs},
		{"exec git status 2>&1", 71, xcs},
		{"env GIT_PAGER=cat git log", 71, xcs},
		{"nice -n 5 make test", 71, xcs},
		{"/usr/bin/git --version", 71, xcs},
		{"git status 2>&1", 128, shell},
		{"cd . && exec git status", 71, xcs},
		{"git status", 0, none},
	} {
		got := classifyBashProcessShape(c.cmd, shim).singleProcessDenialReason(c.exit)
		if got != c.want {
			t.Errorf("%q exit %d: reason %q, want %q (shape %+v)", c.cmd, c.exit, got, c.want, classifyBashProcessShape(c.cmd, shim))
		}
	}
}

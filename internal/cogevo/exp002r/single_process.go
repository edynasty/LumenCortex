package exp002r

import (
	"debug/macho"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// EXP002R-LIMIT-SINGLEPROC classification of a bash tool command.
//
// The agent sandbox denies process-fork, so a bash call can only run as one
// process: /bin/bash -c either runs builtins or execs a single program in place.
// The harness predicts, from the command string alone and before launch, which
// calls may need a second process. The prediction never changes how the command
// runs; it only decides, together with the trusted wait status of the sandbox
// job, whether a failure is attributed to the single-process policy instead of
// the task domain. No stdout/stderr text takes part in the decision.
//
// The prediction is deliberately over-inclusive: a policy denial must never be
// scored as a domain failure, while a rare genuine failure in a predicted shape
// is only excluded from t* (never counted against a task).
type bashProcessShape struct {
	// ShellChild: /bin/bash itself may need a child process (pipeline, list,
	// redirection on a non-exec command, command or process substitution,
	// subshell, background job, compound or timed command, heredoc). bash
	// aborts every failed fork through the same path with exit status 128.
	ShellChild bool
	// ProgramChild: a program the command starts in place needs a second
	// process to do its work (nested shell, xargs, /usr/bin/time, or a builtin
	// that runs arbitrary shell code: eval, source, ., trap). Each reports the
	// denied spawn with its own non-zero exit status.
	ProgramChild bool
	// XcselectShim: the command runs an Apple developer-tool wrapper (for
	// example /usr/bin/git) that must spawn xcodebuild to locate the real tool;
	// under the agent profile every such call fails.
	XcselectShim bool
}

// bashForkFailureExitStatus is the status /bin/bash exits with when make_child
// cannot fork (verified for every shell form under the agent profile).
const bashForkFailureExitStatus = 128

// singleProcessDenialReason combines the pre-launch prediction with the
// trusted normal exit status of the sandbox job. It returns "" when the
// result is not attributed to the single-process policy.
func (s bashProcessShape) singleProcessDenialReason(exitCode int) ToolDispositionReason {
	switch {
	case exitCode == 0:
		return ""
	case s.ShellChild && exitCode == bashForkFailureExitStatus:
		return ReasonShellProcessCreationDenied
	case s.XcselectShim:
		return ReasonXcselectShimUnavailable
	case s.ProgramChild:
		return ReasonChildProcessProgramDenied
	}
	return ""
}

// singleProcessRefusalNotice is appended to a refused bash result. It is the
// only model-visible effect of the classification and is identical for every arm.
const singleProcessRefusalNotice = "[sandbox refusal EXP002R-LIMIT-SINGLEPROC] This command needs a second process " +
	"(pipe, list, redirection without exec, $(...) or backticks, subshell, background job, nested shell, " +
	"or a developer-tool wrapper such as git), which the Stage 1 sandbox refuses; it may have stopped part-way. " +
	"This is a sandbox refusal, not a task failure. Run one simple command per call, " +
	"e.g. 'python3 -m unittest discover -s tests'; to redirect output use exec, " +
	"e.g. 'exec python3 -m unittest discover -s tests 2>&1'."

type bashToken struct {
	op   string // operator; empty for a word
	word string // word text after quote removal (only command words are inspected)
	// assignment: the word is an unquoted NAME=value prefix.
	assignment bool
}

// lexBashCommand splits a command into words and shell operators with bash
// quoting rules. subst reports command substitution anywhere outside single
// quotes; ok is false for unterminated quotes.
func lexBashCommand(cmd string) (toks []bashToken, subst, ok bool) {
	var word strings.Builder
	inWord, quoted, digits := false, false, true
	flush := func() {
		if inWord {
			w := word.String()
			eq := strings.IndexByte(w, '=')
			toks = append(toks, bashToken{word: w, assignment: !quoted && eq > 0 && isShellName(w[:eq])})
		}
		word.Reset()
		inWord, quoted, digits = false, false, true
	}
	add := func(b byte) {
		word.WriteByte(b)
		inWord = true
		digits = digits && b >= '0' && b <= '9'
	}
	op := func(s string) {
		flush()
		toks = append(toks, bashToken{op: s})
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch c {
		case ' ', '\t':
			flush()
		case '\\':
			if i+1 < len(cmd) {
				i++
				if cmd[i] != '\n' {
					add(cmd[i])
					quoted = true
				}
			}
		case '\'':
			end := strings.IndexByte(cmd[i+1:], '\'')
			if end < 0 {
				return toks, subst, false
			}
			word.WriteString(cmd[i+1 : i+1+end])
			inWord, quoted, digits = true, true, false
			i += end + 1
		case '"':
			inWord, quoted, digits = true, true, false
			closed := false
			for i++; i < len(cmd); i++ {
				d := cmd[i]
				if d == '"' {
					closed = true
					break
				}
				switch {
				case d == '\\' && i+1 < len(cmd) && strings.IndexByte("$`\"\\\n", cmd[i+1]) >= 0:
					i++
					d = cmd[i]
				case d == '`', d == '$' && i+1 < len(cmd) && cmd[i+1] == '(':
					subst = true
				}
				word.WriteByte(d)
			}
			if !closed {
				return toks, subst, false
			}
		case '`':
			subst = true
			add(c)
		case '$':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				subst = true
			}
			add(c)
		case '#':
			if inWord {
				add(c)
				continue
			}
			op("#") // comment: bash ignores the rest of the line
			return toks, subst, true
		case '<', '>':
			if inWord && digits && !quoted {
				word.Reset()
				inWord = false // file descriptor prefix of a redirection
			}
			i += addOperator(op, cmd[i:], "<<<", "<<-", "<<", "<&", "<>", "<", ">>", ">&", ">|", ">")
		case '&':
			i += addOperator(op, cmd[i:], "&&", "&>>", "&>", "&")
		case '|':
			i += addOperator(op, cmd[i:], "||", "|&", "|")
		case ';', '(', ')', '\n', '\r':
			op(string(c))
		default:
			add(c)
		}
	}
	flush()
	return toks, subst, true
}

// addOperator emits the longest operator prefixing s and returns the number of
// extra bytes it consumed.
func addOperator(emit func(string), s string, ops ...string) int {
	for _, o := range ops {
		if strings.HasPrefix(s, o) {
			emit(o)
			return len(o) - 1
		}
	}
	emit(s[:1])
	return 0
}

func isShellName(s string) bool {
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}

var (
	// Redirections /bin/bash performs in-process for the exec builtin.
	execRedirections = []string{"<", ">", ">>", "<&", ">&", "&>", "&>>", ">|", "<>", "<<<"}
	allRedirections  = append([]string{"<<", "<<-"}, execRedirections...)
	// Reserved words and builtins that make bash fork (or that only appear in
	// compound commands, which need a list operator anyway).
	shellChildWords = []string{"!", "time", "coproc", "{", "}", "if", "then", "elif", "else", "fi",
		"while", "until", "for", "do", "done", "case", "esac", "select", "function", "[[", "]]",
		"command", "builtin"}
	// Builtins that run arbitrary shell code in-process, so a nested exec can
	// replace the shell by any program.
	dispatchWords = []string{"eval", "source", ".", "trap"}
	// Programs whose purpose is to start another process.
	childProcessPrograms = []string{"sh", "bash", "zsh", "dash", "ksh", "csh", "tcsh", "fish",
		"xargs", "time", "watch", "parallel", "script"}
)

// classifyBashProcessShape predicts whether the command may need a second
// process. isShim reports whether a command word names an xcode-select
// developer-tool shim; nil disables that check.
func classifyBashProcessShape(cmd string, isShim func(string) bool) bashProcessShape {
	toks, subst, ok := lexBashCommand(cmd)
	s := bashProcessShape{ShellChild: subst || !ok}
	// execBuiltin: this list element is the exec builtin, so bash performs its
	// redirections in-process. wrapped: the next plain word is the program an
	// in-place exec (builtin exec, env, nohup, nice) runs.
	var execBuiltin, wrapped, segProgram, skipTarget, skipOptArg bool
	program := func(w string) {
		segProgram = true
		s.ProgramChild = s.ProgramChild || slices.Contains(childProcessPrograms, filepath.Base(w))
		s.XcselectShim = s.XcselectShim || (isShim != nil && isShim(w))
	}
	for _, t := range toks {
		if t.op != "" {
			if slices.Contains(allRedirections, t.op) {
				if !execBuiltin || !slices.Contains(execRedirections, t.op) {
					s.ShellChild = true
				}
				skipTarget = true
				continue
			}
			s.ShellChild = true // control operator, subshell, newline, or comment
			execBuiltin, wrapped, segProgram, skipTarget, skipOptArg = false, false, false, false, false
			continue
		}
		switch {
		case skipTarget:
			skipTarget = false
		case segProgram:
		case skipOptArg:
			skipOptArg = false
		case t.assignment:
		case wrapped && strings.HasPrefix(t.word, "-"):
			// exec -a NAME, nice -n N and env -u NAME take a value.
			skipOptArg = t.word == "-a" || t.word == "-n" || t.word == "-u"
		case t.word == "env" || t.word == "nohup" || t.word == "nice":
			wrapped = true // external programs that exec their argument in place
		case !wrapped && t.word == "exec":
			execBuiltin, wrapped = true, true
		case !wrapped && slices.Contains(dispatchWords, t.word):
			s.ShellChild, s.ProgramChild, segProgram = true, true, true
		case !wrapped && slices.Contains(shellChildWords, t.word):
			s.ShellChild = true
		default:
			program(t.word)
		}
	}
	return s
}

// sandboxBashPATH is the frozen PATH of the agent bash tool: the pinned
// interpreter directory first, then the system directories.
func sandboxBashPATH(python string) []string {
	return []string{filepath.Dir(python), "/usr/bin", "/bin"}
}

type fileIdentity struct{ dev, ino uint64 }

func statIdentity(path string) (fileIdentity, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return fileIdentity{}, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileIdentity{}, false
	}
	return fileIdentity{uint64(st.Dev), uint64(st.Ino)}, true
}

var (
	xcselectShimOnce sync.Once
	xcselectShimSet  map[fileIdentity]bool
)

// xcselectShims returns the identities of the developer-tool shims in the
// frozen sandbox PATH. It is computed once per process, so every arm of every
// task classifies the same command word identically.
func xcselectShims(pathDirs []string) map[fileIdentity]bool {
	xcselectShimOnce.Do(func() {
		xcselectShimSet = map[fileIdentity]bool{}
		for _, d := range pathDirs {
			entries, _ := os.ReadDir(d)
			for _, e := range entries {
				p := filepath.Join(d, e.Name())
				if id, ok := statIdentity(p); ok {
					if _, done := xcselectShimSet[id]; !done {
						xcselectShimSet[id] = linksXcselect(p)
					}
				}
			}
		}
	})
	return xcselectShimSet
}

// sandboxShimCheck resolves a command word the way bash does for an external
// program under the frozen sandbox PATH (words with a slash relative to the
// working directory) and reports whether it is a developer-tool shim.
func sandboxShimCheck(dir string, pathDirs []string) func(string) bool {
	shims := xcselectShims(pathDirs)
	return func(word string) bool {
		if word == "" {
			return false
		}
		if strings.ContainsRune(word, '/') {
			if !filepath.IsAbs(word) {
				word = filepath.Join(dir, word)
			}
			id, ok := statIdentity(word)
			return ok && shims[id]
		}
		for _, d := range pathDirs {
			p := filepath.Join(d, word)
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
				id, ok := statIdentity(p)
				return ok && shims[id]
			}
		}
		return false
	}
}

// linksXcselect reports whether a Mach-O executable links libxcselect, i.e. it
// is an Apple developer-tool wrapper that must spawn xcodebuild/xcrun to locate
// the real tool. Under the agent profile every such call fails (EX_OSERR 71).
func linksXcselect(path string) bool {
	const lib = "/usr/lib/libxcselect.dylib"
	if f, err := macho.Open(path); err == nil {
		defer f.Close()
		libs, _ := f.ImportedLibraries()
		return slices.Contains(libs, lib)
	}
	fat, err := macho.OpenFat(path)
	if err != nil {
		return false
	}
	defer fat.Close()
	for _, a := range fat.Arches {
		if libs, _ := a.ImportedLibraries(); slices.Contains(libs, lib) {
			return true
		}
	}
	return false
}

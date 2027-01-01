package evaluator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/streambuf"
)

var ErrSandboxUnavailable = errors.New("candidate sandbox unavailable")

const sandboxPolicy = "lcx.private-subject.v1:ro:offline:cold"

// Never resolve Git via the macOS shim inside the sandbox. xcrun writes a
// shared cache even when TMPDIR is private. Resolve the actual binary first.
func candidateGit() (string, error) {
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("/usr/bin/xcrun", "--find", "git")
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		raw, err := cmd.Output()
		git := strings.TrimSpace(string(raw))
		if err != nil || !filepath.IsAbs(git) {
			return "", ErrSandboxUnavailable
		}
		return git, nil
	}
	return exec.LookPath("git")
}
func toolchainDigest() (string, error) {
	git, err := candidateGit()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s/%s\x00%s\x00", sandboxPolicy, runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, name := range []string{git, "/bin/sh"} {
		f, err := os.Open(name)
		if err != nil {
			return "", err
		}
		fmt.Fprintln(h, name)
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

// Hash names, modes and contents in lexical order while copying. A mutable
// installation is only an input to a private, verified snapshot, never mounted.
func dependency(ctx context.Context, source, mount, dst string) (config.ReadOnlyDep, error) {
	var pin config.ReadOnlyDep
	if !fs.ValidPath(mount) || mount == "." || strings.ContainsAny(mount, "\\:") || strings.Contains("/"+mount+"/", "/.git/") {
		return pin, ErrSpecUnapproved
	}
	base, err := os.OpenRoot(source)
	if err != nil {
		return pin, err
	}
	defer base.Close()
	rel := ""
	for part := range strings.SplitSeq(mount, "/") {
		rel = filepath.Join(rel, part)
		st, err := base.Lstat(rel)
		if err != nil || !st.IsDir() {
			return pin, ErrSpecUnapproved
		}
	}
	src, err := base.OpenRoot(rel)
	if err != nil {
		return pin, err
	}
	defer src.Close()
	h := sha256.New()
	var total int64
	entries := 0
	err = fs.WalkDir(src.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		entries++
		if entries > 200000 {
			return ErrSpecUnapproved
		}
		st, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%o\x00", name, st.Mode())
		p := filepath.Join(dst, filepath.FromSlash(name))
		if entry.IsDir() {
			if dst != "" {
				return os.Mkdir(p, 0700)
			}
			return nil
		}
		if !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > 1<<30-total {
			return ErrSpecUnapproved
		}
		total += st.Size()
		fmt.Fprintf(h, "%d\x00", st.Size())
		f, err := src.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !os.SameFile(st, actual) {
			return ErrSpecUnapproved
		}
		var w io.Writer = h
		if dst != "" {
			to, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|st.Mode().Perm()&0111)
			if err != nil {
				return err
			}
			defer to.Close()
			w = io.MultiWriter(w, to)
		}
		n, err := io.Copy(w, io.LimitReader(f, st.Size()+1))
		if err != nil || n != st.Size() {
			return ErrSpecUnapproved
		}
		return nil
	})
	if err != nil {
		return pin, err
	}
	tool, err := toolchainDigest()
	if err != nil {
		return pin, err
	}
	return config.ReadOnlyDep{Mount: mount, ArtifactDigest: fmt.Sprintf("sha256:%x", h.Sum(nil)), ToolchainDigest: tool}, nil
}
func PinDependency(root, mount string) (config.ReadOnlyDep, error) {
	return dependency(context.Background(), root, mount, "")
}

type sandboxCheck struct {
	dir, scratch, oid, episode string
	args, env                  []string
}

func candidateSandbox(platform, root, scratch, oid string) (*sandboxCheck, error) {
	git, err := candidateGit()
	if err != nil {
		return nil, ErrSandboxUnavailable
	}
	s := &sandboxCheck{dir: root, scratch: scratch, oid: oid}
	path := filepath.Dir(git) + ":/usr/bin:/bin:/usr/local/go/bin:/opt/homebrew/bin"
	s.env = []string{"PATH=" + path, "HOME=" + scratch, "TMPDIR=" + scratch, "GOCACHE=" + scratch + "/go-cache", "GOPATH=" + scratch + "/go", "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GOFLAGS=-count=1", "GOTELEMETRY=off", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	switch platform {
	case "darwin":
		var profile strings.Builder
		profile.WriteString(`(version 1) (allow default) (deny network*) (deny file-write*) (deny file-read-data) (deny process-exec) (deny signal) (allow signal (target self)) (allow file-read-data `)
		for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
			fmt.Fprintf(&profile, "(literal %s) ", strconv.Quote(dir))
			if dir == filepath.Dir(dir) {
				break
			}
		}
		paths := []string{"/System", "/usr/bin", "/usr/lib", "/usr/share", "/bin", "/Library/Developer", "/Applications/Xcode.app/Contents/Developer", "/private/etc", "/opt/homebrew/Cellar", "/usr/local/go", root, scratch}
		for _, p := range paths {
			fmt.Fprintf(&profile, "(subpath %s) ", strconv.Quote(p))
		}
		profile.WriteString(`(literal "/dev/null") (literal "/dev/random") (literal "/dev/urandom")) (allow process-exec `)
		for _, p := range paths {
			fmt.Fprintf(&profile, "(subpath %s) ", strconv.Quote(p))
		}
		fmt.Fprintf(&profile, `) (allow file-write* (subpath %s) (literal "/dev/null"))`, strconv.Quote(scratch))
		s.args = []string{"/usr/bin/sandbox-exec", "-p", profile.String(), "/bin/sh", "-c"}
	case "linux":
		exe, err := exec.LookPath("bwrap")
		if err != nil {
			return nil, ErrSandboxUnavailable
		}
		s.args = []string{exe, "--unshare-all", "--die-with-parent", "--new-session", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp"}
		for _, p := range []string{"/usr", "/bin", "/lib", "/lib64", "/etc/ld.so.cache"} {
			if _, err := os.Stat(p); err == nil {
				s.args = append(s.args, "--ro-bind", p, p)
			}
		}
		s.args = append(s.args, "--ro-bind", root, root, "--bind", scratch, scratch, "--chdir", root, "--", "/bin/sh", "-c")
	default:
		return nil, ErrSandboxUnavailable
	}
	return s, nil
}

func (s *sandboxCheck) run(ctx context.Context, command string) ([]byte, []byte, int, error) {
	cmd := exec.CommandContext(ctx, s.args[0], append(s.args[1:], command)...)
	cmd.Dir = s.dir
	cmd.Env = s.env
	cmd.WaitDelay = time.Second
	out, stderr := streambuf.New(8192, 8192), streambuf.New(8192, 8192)
	cmd.Stdout, cmd.Stderr = out, stderr
	proc, err := shell.StartManaged(cmd)
	if err != nil {
		return nil, nil, -1, err
	}
	exit, err := proc.WaitOutcome()
	if ctx.Err() != nil {
		return nil, nil, -1, ctx.Err()
	}
	var status *exec.ExitError
	if !exit.CleanupConfirmed || exit.ExitCode == nil || err != nil && !errors.As(err, &status) {
		return nil, nil, -1, errors.Join(ErrSandboxUnavailable, err)
	}
	stdout, _ := join(out.Snapshot())
	diagnostics, _ := join(stderr.Snapshot())
	return stdout, diagnostics, *exit.ExitCode, nil
}
func (s *sandboxCheck) probe(ctx context.Context) error {
	out, diag, code, err := s.run(ctx, `test ! -w .git/HEAD || ! ( : > .git/lcx-write-probe ) 2>/dev/null || exit 1; : > "$TMPDIR/probe" && git rev-parse --verify HEAD`)
	if err != nil || code != 0 || len(diag) != 0 || string(bytes.TrimSpace(out)) != s.oid {
		return errors.Join(ErrSandboxUnavailable, err)
	}
	return os.Remove(filepath.Join(s.scratch, "probe"))
}
func (s *sandboxCheck) execute(ctx context.Context, spec Spec) (string, []byte, *int, error) {
	ctx, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()
	out, diag, code, err := s.run(ctx, spec.Command)
	if err != nil {
		return StatusError, nil, nil, err
	}
	if code == 126 || code == 127 || bytes.Contains(diag, []byte("xcrun_db")) {
		return StatusError, nil, nil, ErrSandboxUnavailable
	}
	status := StatusPassed
	if code != 0 {
		status = StatusFailed
	}
	// Preserve a non-NULL local log even for a silent command.
	log := make([]byte, 0, len(spec.Command)+3+len(out)+len(diag))
	log = append(log, "$ "...)
	log = append(log, spec.Command...)
	log = append(log, '\n')
	log = append(log, out...)
	log = append(log, diag...)
	return status, log, &code, nil
}

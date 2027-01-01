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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/streambuf"
)

var ErrSandboxUnavailable = errors.New("candidate sandbox unavailable")

const sandboxPolicy = "lcx.private-subject.v2:ro:offline:cold"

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
	// Walk via src.Lstat/src.Open rather than src.FS() + entry.Info(): Go 1.25's
	// Root.OpenRoot stores a relative name on the child Root, so ReadDir entries
	// fall back to an unconfined process-CWD Lstat instead of fstatat inside src.
	var walk func(name string) error
	walk = func(name string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		entries++
		if entries > 200000 {
			return ErrSpecUnapproved
		}
		relName := filepath.FromSlash(name)
		st, err := src.Lstat(relName)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%o\x00", name, st.Mode())
		p := filepath.Join(dst, relName)
		if st.IsDir() {
			if dst != "" {
				if err := os.Mkdir(p, 0700); err != nil {
					return err
				}
			}
			dir, err := src.Open(relName)
			if err != nil {
				return err
			}
			actual, err := dir.Stat()
			if err != nil || !os.SameFile(st, actual) {
				dir.Close()
				return ErrSpecUnapproved
			}
			names, err := dir.Readdirnames(-1)
			dir.Close()
			if err != nil {
				return err
			}
			slices.Sort(names)
			for _, child := range names {
				next := child
				if name != "." {
					next = name + "/" + child
				}
				if !fs.ValidPath(next) {
					return ErrSpecUnapproved
				}
				if err := walk(next); err != nil {
					return err
				}
			}
			return nil
		}
		if !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > 1<<30-total {
			return ErrSpecUnapproved
		}
		total += st.Size()
		fmt.Fprintf(h, "%d\x00", st.Size())
		f, err := src.Open(relName)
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
	}
	err = walk(".")
	if err != nil {
		return pin, err
	}
	tool, err := toolchainDigest()
	if err != nil {
		return pin, err
	}
	return config.ReadOnlyDep{Mount: mount, ArtifactDigest: fmt.Sprintf("sha256:%x", h.Sum(nil)), ToolchainDigest: tool}, nil
}

// DeliveryPolicy verifies the actual immutable dependency inputs, not just the
// declarations. A certificate is reusable only under the same sandbox and tools.
func DeliveryPolicy(ctx context.Context, root string, pins []dispatch.PinnedCheck) (string, error) {
	var seen map[config.ReadOnlyDep]bool
	for _, p := range pins {
		for _, want := range p.ReadOnlyDeps {
			if seen[want] {
				continue
			}
			got, err := dependency(ctx, root, want.Mount, "")
			if err != nil || got != want {
				return "", ErrSpecUnapproved
			}
			if seen == nil {
				seen = make(map[config.ReadOnlyDep]bool)
			}
			seen[want] = true
		}
	}
	return toolchainDigest()
}

func PinDependency(root, mount string) (config.ReadOnlyDep, error) {
	return dependency(context.Background(), root, mount, "")
}

type sandboxCheck struct {
	dir, scratch, oid, episode string
	args, env                  []string
}

// macOS evaluates symbolic links as well as their resolved destinations.
// Ancestors permit traversal, never directory listing or sibling metadata.
// No Mach bootstrap, XPC, POSIX IPC, network or host HOME grants.
func seatbeltProfile(root, scratch string) string {
	var b strings.Builder
	// macOS launches dyld via the root itself and /bin/sh consults the
	// system shell selector. These are literals, not recursive read grants.
	b.WriteString(`(version 1)
(deny default)
(deny mach-lookup mach-register ipc*)
(allow process-fork sysctl-read)
(allow signal (target self))
(allow file-read* (literal "/") (literal "/private/var/select/sh") (literal "/dev/null") (literal "/dev/random") (literal "/dev/urandom") (literal "/private/etc/localtime"))
(allow file-read* file-map-executable (subpath "/System/Library") (subpath "/usr/lib") (subpath "/usr/share"))
(allow file-read-metadata (literal "/bin") (literal "/usr/bin") `)
	roots := []string{root, scratch, "/Library/Developer/CommandLineTools", "/Applications/Xcode.app/Contents/Developer", "/usr/local/go", "/opt/homebrew/bin", "/opt/homebrew/Cellar"}
	seen := map[string]bool{}
	for _, path := range roots {
		for parent := filepath.Dir(path); !seen[parent]; parent = filepath.Dir(parent) {
			seen[parent] = true
			fmt.Fprintf(&b, "(literal %s) ", strconv.Quote(parent))
		}
	}
	b.WriteString(`) (allow file-read* process-exec file-map-executable `)
	// Some OS administration utilities can talk to an inherited launchd
	// port without a mach-lookup. Do not expose the whole system command tree.
	const utilities = `/bin/bash /bin/cat /bin/chmod /bin/cp /bin/dash /bin/date /bin/dd /bin/echo /bin/expr /bin/ln /bin/ls /bin/mkdir /bin/mv /bin/pwd /bin/rm /bin/rmdir /bin/sh /bin/sleep /bin/test /bin/uname /bin/zsh
 /usr/bin/awk /usr/bin/basename /usr/bin/cmp /usr/bin/cut /usr/bin/diff /usr/bin/dirname /usr/bin/env /usr/bin/false /usr/bin/file /usr/bin/find /usr/bin/grep /usr/bin/head /usr/bin/make /usr/bin/mktemp /usr/bin/printf /usr/bin/readlink /usr/bin/sed /usr/bin/sort /usr/bin/stat /usr/bin/tail /usr/bin/tar /usr/bin/tee /usr/bin/touch /usr/bin/tr /usr/bin/true /usr/bin/uniq /usr/bin/wc /usr/bin/xargs`
	for _, path := range strings.Fields(utilities) {
		fmt.Fprintf(&b, "(literal %s) ", strconv.Quote(path))
	}
	for _, path := range roots {
		fmt.Fprintf(&b, "(subpath %s) ", strconv.Quote(path))
	}
	fmt.Fprintf(&b, `) (allow file-write* (subpath %s) (literal "/dev/null"))`, strconv.Quote(scratch))
	return b.String()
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
		s.args = []string{"/usr/bin/sandbox-exec", "-p", seatbeltProfile(root, scratch), "/bin/sh", "-c"}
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
	if bytes.Contains(diag, []byte("xcrun_db")) {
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

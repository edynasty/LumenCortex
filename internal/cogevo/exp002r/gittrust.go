package exp002r

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// Host Git trust boundary (OPUS-FINAL-SNAPSHOT-01/02).
//
// The agent controls every byte of a workspace's .git directory. Host git, which runs outside
// Seatbelt, must therefore never read that directory as repository configuration: core.fsmonitor,
// hooks, filter/diff drivers, includes, commondir, alternates and similar surfaces would turn
// agent bytes into host commands. Every host git process in this package goes through
// runTrustedGit, and every query on an agent-writable repository goes through a gitControlView:
// a fresh harness-owned GIT_DIR holding the constant trustedGitViewConfig plus only Git data
// (HEAD, index, refs, packed-refs, objects, info/exclude) copied out of the agent's .git.

// ErrUntrustedGitMetadata is returned fail-closed when a .git directory carries a control
// surface the harness never creates (commondir, gitdir, config.worktree, alternates, split
// index, linked worktrees or submodule git dirs) or is not a real directory.
var ErrUntrustedGitMetadata = errors.New("untrusted git metadata refused")

// trustedGitArgs precede every host git subcommand. They duplicate the trusted view config so
// that no repository-level value can re-enable a command-executing feature.
var trustedGitArgs = []string{
	"--no-optional-locks",
	"-c", "core.fsmonitor=false",
	"-c", "core.hooksPath=/dev/null",
	"-c", "core.untrackedCache=false",
	"-c", "protocol.allow=never",
}

func trustedGitViewConfig(ignoreCase bool) string {
	return fmt.Sprintf(`[core]
	repositoryformatversion = 0
	filemode = true
	bare = false
	symlinks = true
	ignorecase = %t
	precomposeunicode = %t
	logallrefupdates = false
	hooksPath = /dev/null
	fsmonitor = false
	untrackedCache = false
	splitIndex = false
	sparseCheckout = false
[index]
	sparse = false
[gc]
	auto = 0
[commit]
	gpgsign = false
[submodule]
	recurse = false
[diff]
	ignoreSubmodules = all
[status]
	submoduleSummary = false
[protocol]
	allow = never
`, ignoreCase, runtime.GOOS == "darwin")
}

// runTrustedGit runs host git with the caller's fully pinned environment (never inherited) and
// the hardened global options.
func runTrustedGit(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", append(slices.Clone(trustedGitArgs), args...)...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// gitControlView is a harness-owned GIT_DIR built from the data of an agent-writable .git.
type gitControlView struct {
	root string
	env  []string
}

// openGitControlView validates workTree/.git (fail-closed on symlinks, hardlinks, special files
// and foreign control files) and copies only Git data into a fresh temporary GIT_DIR.
func openGitControlView(workTree string) (*gitControlView, error) {
	workTree, err := filepath.Abs(workTree)
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "exp002r-gitview-*")
	if err != nil {
		return nil, err
	}
	gitDir := filepath.Join(root, "git")
	home := filepath.Join(root, "home")
	err = copyGitTree(filepath.Join(workTree, ".git"), gitDir, gitDataTarget)
	if err == nil {
		err = errors.Join(os.MkdirAll(filepath.Join(gitDir, "objects"), 0o700),
			os.MkdirAll(filepath.Join(gitDir, "refs"), 0o700),
			os.Mkdir(home, 0o700),
			os.WriteFile(filepath.Join(gitDir, "config"), []byte(trustedGitViewConfig(workTreeIgnoresCase(workTree))), 0o600))
	}
	if err != nil {
		_ = os.RemoveAll(root)
		return nil, err
	}
	env := append(FixedGitEnv(home),
		"GIT_DIR="+gitDir,
		"GIT_WORK_TREE="+workTree,
		"GIT_INDEX_FILE="+filepath.Join(gitDir, "index"),
		"GIT_NO_REPLACE_OBJECTS=1",
	)
	return &gitControlView{root: root, env: env}, nil
}

func (v *gitControlView) git(args ...string) (string, error) {
	return runTrustedGit(v.root, v.env, args...)
}

func (v *gitControlView) Close() { _ = os.RemoveAll(v.root) }

// workTreeIgnoresCase mirrors the core.ignorecase probe of `git init` without trusting the
// agent's config: on a case-insensitive volume ".GIT" names the very same directory.
func workTreeIgnoresCase(workTree string) bool {
	a, err := os.Lstat(filepath.Join(workTree, ".git"))
	if err != nil {
		return false
	}
	b, err := os.Lstat(filepath.Join(workTree, ".GIT"))
	return err == nil && os.SameFile(a, b)
}

// isGitControlComponent reports whether one path component names a Git directory on any
// supported filesystem: case-insensitive (APFS/HFS+ default) and with the code points HFS+
// ignores in name comparison removed (the CVE-2014-9390 ".g\u200cit" class).
func isGitControlComponent(part string) bool {
	folded := strings.Map(func(r rune) rune {
		switch {
		case r >= 0x200c && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x206a && r <= 0x206f, r == 0xfeff:
			return -1
		}
		return r
	}, part)
	return strings.EqualFold(folded, ".git")
}

// gitDataTarget maps a slash-separated path inside an agent .git to its location in a control
// view, or "" when the entry is not Git data the harness needs. Matching is case-insensitive
// because git resolves these names through a possibly case-insensitive filesystem.
func gitDataTarget(rel string) string {
	l := strings.ToLower(rel)
	switch {
	case l == "head":
		return "HEAD"
	case l == "index", l == "packed-refs", l == "info/exclude":
		return l
	case l == "objects/info" || strings.HasPrefix(l, "objects/info/"):
		return ""
	case l == "refs" || strings.HasPrefix(l, "refs/"), l == "objects" || strings.HasPrefix(l, "objects/"):
		return rel
	}
	return ""
}

func gitVerbatimTarget(rel string) string { return rel }

// checkGitControlName refuses control files that would redirect git to other metadata.
func checkGitControlName(rel string) error {
	l := strings.ToLower(rel)
	switch {
	case l == "commondir", l == "gitdir", l == "config.worktree", strings.HasPrefix(l, "sharedindex."),
		l == "objects/info/alternates", l == "objects/info/http-alternates",
		l == "modules", l == "worktrees":
		return fmt.Errorf("%w: .git/%s", ErrUntrustedGitMetadata, rel)
	}
	return nil
}

// copyGitTree walks src without following links and copies every entry for which target returns
// a non-empty destination. The whole tree is validated, including entries that are not copied:
// only real directories and singly linked regular files are accepted (S1-F07 for .git).
func copyGitTree(src, dst string, target func(string) string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUntrustedGitMetadata, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a real directory (mode %s)", ErrUntrustedGitMetadata, src, info.Mode())
	}
	if err := mkdirNoFollow(dst); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == src {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if err := checkGitControlName(rel); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		to := target(rel)
		if info.IsDir() {
			if to == "" {
				return nil
			}
			return mkdirNoFollow(filepath.Join(dst, filepath.FromSlash(to)))
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink .git/%s", ErrUnsupportedSnapshotObject, rel)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file .git/%s (mode %s)", ErrUnsupportedSnapshotObject, rel, info.Mode())
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
			return fmt.Errorf("%w: hardlink .git/%s (nlink=%d > 1)", ErrUnsupportedSnapshotObject, rel, st.Nlink)
		}
		if to == "" {
			return nil
		}
		return copyRegularNoFollow(path, filepath.Join(dst, filepath.FromSlash(to)), info.Mode().Perm())
	})
}

func mkdirNoFollow(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	err := os.Mkdir(dir, 0o755)
	if errors.Is(err, fs.ErrExist) {
		info, lerr := os.Lstat(dir)
		if lerr != nil {
			return lerr
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: destination %s is not a real directory", ErrUnsupportedSnapshotObject, dir)
		}
		return nil
	}
	return err
}

// copyRegularNoFollow re-checks the opened source descriptor, so a swap after the walk's lstat
// cannot make the copy follow a link, and never writes through an existing destination entry.
func copyRegularNoFollow(src, dst string, perm fs.FileMode) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || st.Nlink != 1 {
		return fmt.Errorf("%w: %s changed to a non singly linked regular file", ErrUnsupportedSnapshotObject, src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Close())
}

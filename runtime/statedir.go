package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

// ErrStateBindingMismatch reports that the workspace database is bound to a different workspace, or
// that a database of a schema that always carries a binding has none (ADR-0016). Open ran the schema
// migration first and wrote nothing after it.
var ErrStateBindingMismatch = session.ErrStateBindingMismatch

// ErrRepositoryCarriedState reports that <workspace>/.lumencortex/lumencortex.db is tracked by Git,
// so it came with a clone rather than from this machine's runs and is not trusted as state
// (ADR-0016). Open wrote nothing; the file is neither read as history nor deleted.
var ErrRepositoryCarriedState = errors.New("the workspace database is tracked by Git and is not trusted as state")

// ErrStorageConfig means the state location could not be determined. Open did not write anything.
var ErrStorageConfig = errors.New("cannot determine workspace storage from configuration")

// StateMode says where an Engine's runtime state lives.
type StateMode string

const (
	// StateExternal: <state root>/lumencortex/workspaces/<key>, outside the workspace, decided by Core.
	StateExternal StateMode = "external"
	// StateLegacy: <workspace>/.lumencortex, explicitly selected or discovered in place.
	StateLegacy StateMode = "legacy"
)

// StateInfo reports which state an Engine opened.
type StateInfo struct {
	Mode StateMode `json:"mode"`
	// Path is the directory that holds lumencortex.db, db.lock and runs/.
	Path string `json:"path"`
	// Workspace is the canonical workspace path the state is bound to.
	Workspace string `json:"workspace"`
	// LegacyResidue is the legacy state directory when its lumencortex.db still exists but the
	// external state is in use. It is never read, moved or deleted by T0-S1.
	LegacyResidue string `json:"legacyResidue,omitempty"`
	// DBIncarnation is the immutable per-database identifier persisted in metadata['db_incarnation'].
	DBIncarnation string `json:"dbIncarnation,omitempty"`
}

const (
	stateDBFile   = "lumencortex.db"
	legacyDirName = ".lumencortex"
	keyNameLimit  = 40
	keyHashBytes  = 8 // 16 hex digits
)

// stateRoot is the directory that holds one state directory per workspace: $XDG_STATE_HOME/
// lumencortex/workspaces when XDG_STATE_HOME is an absolute path, else ~/.local/state/lumencortex/
// workspaces. It does not create the directory. The convention is the one config.GlobalDir uses.
func stateRoot() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "lumencortex", "workspaces"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("state root: %w", err)
	}
	return filepath.Join(home, ".local", "state", "lumencortex", "workspaces"), nil
}

// canonicalPath is the one spelling of a directory that every alias of it maps to: absolute, symlinks
// resolved, and every component spelled as the file system stores it, so case variants and Unicode
// NFC/NFD variants of one directory agree. A component whose parent cannot be listed keeps the
// spelling it was given.
func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	sep := string(filepath.Separator)
	volume := filepath.VolumeName(real)
	current := volume + sep
	for _, segment := range strings.Split(strings.TrimPrefix(real[len(volume):], sep), sep) {
		if segment == "" {
			continue
		}
		current = filepath.Join(current, onDiskName(current, segment))
	}
	return current, nil
}

// onDiskName returns the spelling of the directory dir/segment that dir stores. An exact entry wins;
// otherwise the entry that is the same directory (the file system folded case or normalization) does.
func onDiskName(dir, segment string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return segment
	}
	for _, entry := range entries {
		if entry.Name() == segment {
			return segment
		}
	}
	target, err := os.Lstat(filepath.Join(dir, segment))
	if err != nil {
		return segment
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if info, err := os.Lstat(filepath.Join(dir, entry.Name())); err == nil && os.SameFile(info, target) {
			return entry.Name()
		}
	}
	return segment
}

// workspaceKey is the state directory name of a canonical workspace path: its sanitized final
// component, "-", and the first 16 hex digits of the SHA-256 of the whole path.
func workspaceKey(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return sanitizeKeyName(filepath.Base(canonical)) + "-" + hex.EncodeToString(sum[:keyHashBytes])
}

func sanitizeKeyName(name string) string {
	var b strings.Builder
	count := 0
	for _, r := range name {
		if count == keyNameLimit {
			break
		}
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
		count++
	}
	if out := strings.Trim(b.String(), "._"); out != "" {
		return out
	}
	return "workspace"
}

// externalStateDir is where the state of the canonical workspace lives.
func externalStateDir(canonical string) (string, error) {
	root, err := stateRoot()
	if err != nil {
		return "", err
	}
	return editing.CanonicalPath(filepath.Join(root, workspaceKey(canonical))), nil
}

// stateLocation is the decision of where an Engine's state lives, made without creating anything.
type stateLocation struct {
	StateInfo
	// external is where this workspace's external state is or would be, whichever mode was chosen.
	external string
	// A workspace storage override may move history, never tool authority.
	policyDir toolPolicyLocation
	// legacy is <workspace>/.lumencortex.
	legacy string
	// Only an explicit workspace selection may bootstrap project-local state.
	createWorkspace bool
}

// databaseExists reports whether dir holds lumencortex.db. Any failure other than absence is an
// error: an unreadable directory must not be taken for an empty one.
func databaseExists(dir string) (bool, error) {
	_, err := os.Lstat(filepath.Join(dir, stateDBFile))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("check for %s in %s: %w", stateDBFile, dir, err)
	}
}

// locateState is read-only, including on first open. RepoDir takes precedence over configuration.
// With no explicit location, keep ADR-0016 discovery: existing external, existing legacy, new external.
func locateState(ctx context.Context, opts Options) (string, stateLocation, error) {
	if err := ctx.Err(); err != nil {
		return "", stateLocation{}, err
	}
	workspace := opts.Workspace
	if workspace == "" {
		var err error
		if workspace, err = os.Getwd(); err != nil {
			return "", stateLocation{}, err
		}
	}
	canonical, err := CanonicalWorkspacePath(workspace)
	if err != nil {
		return "", stateLocation{}, fmt.Errorf("workspace %s: %w", workspace, err)
	}
	external, err := externalStateDir(canonical)
	if err != nil {
		return "", stateLocation{}, err
	}
	loc := stateLocation{
		StateInfo: StateInfo{Mode: StateExternal, Path: external, Workspace: canonical},
		external:  external,
		legacy:    filepath.Join(canonical, legacyDirName),
	}

	if opts.RepoDir != "" {
		abs, err := filepath.Abs(opts.RepoDir)
		if err != nil {
			return "", stateLocation{}, err
		}
		// Pin an existing parent even when the state directory has not been created yet.
		loc.Path = editing.CanonicalPath(abs)
		loc.policyDir.dir = loc.Path
		if sameDirectory(loc.Path, loc.legacy) {
			loc.Mode = StateLegacy
		}
		return canonical, loc, loc.refuseCarried(ctx)
	}

	// Only the host's explicit RepoDir can relocate policy. Configuration
	// selects independent histories, all sharing this workspace's denials.
	root, err := stateRoot()
	if err != nil {
		return "", stateLocation{}, err
	}
	key := workspaceKey(canonical)
	loc.policyDir = toolPolicyLocation{dir: stablePolicyDir(root, key), external: external}
	storage, err := config.ReadStorage(canonical)
	if err != nil {
		return "", stateLocation{}, fmt.Errorf("%w: %w", ErrStorageConfig, err)
	}
	if storage.Dir != "" {
		root := editing.CanonicalPath(storage.Dir)
		parent := filepath.Join(root, "workspaces")
		loc.Path = filepath.Join(parent, key)
		if !sameDirectory(loc.Path, external) {
			loc.policyDir.custom = loc.Path
		}
		for _, dir := range []string{parent, loc.Path} {
			if err := checkStateEntry(dir, true); err != nil {
				return "", stateLocation{}, err
			}
		}
	}
	if storage.Mode == "workspace" {
		loc.Mode, loc.Path = StateLegacy, loc.legacy
		loc.createWorkspace = true
		return canonical, loc, loc.refuseCarried(ctx)
	}
	legacyExists, err := databaseExists(loc.legacy)
	if err != nil {
		return "", stateLocation{}, err
	}
	if legacyExists {
		if storage.Mode == "" {
			exists, err := databaseExists(external)
			if err != nil {
				return "", stateLocation{}, err
			}
			if !exists {
				loc.Mode, loc.Path = StateLegacy, loc.legacy
				return canonical, loc, loc.refuseCarried(ctx)
			}
		}
		loc.LegacyResidue = loc.legacy
	}
	if storage.Dir != "" {
		return canonical, loc, loc.refuseCarried(ctx)
	}
	return canonical, loc, nil
}

// protected is the state the file tools must not reach: this workspace's external state directory,
// the directory in use when Options.RepoDir named another one, and the state files an earlier build
// keeps in <workspace>/.lumencortex, which stay protected after the external state took over.
func (l stateLocation) protected() toolset.Protected {
	trees := []string{l.external}
	if l.Mode == StateExternal && l.Path != l.external {
		trees = append(trees, l.Path)
	}
	for _, dir := range []string{l.policyDir.dir, l.policyDir.custom} {
		if dir != "" && dir != l.external && dir != l.Path {
			trees = append(trees, dir)
		}
	}
	return toolset.Protected{Trees: trees, Legacy: l.legacy}
}

// Never follow repository-controlled links to state, including files SQLite or the lock manager
// may open before it can verify the workspace binding.
func checkStateEntry(path string, directory bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if directory && info.IsDir() || !directory && info.Mode().IsRegular() && !stateHardLink(path, info) {
		return nil
	}
	return fmt.Errorf("refusing linked or invalid state path: %s", path)
}

func (l stateLocation) refuseCarried(ctx context.Context) error {
	if l.Mode == StateLegacy {
		if err := checkStateEntry(l.legacy, true); err != nil {
			return err
		}
	}
	// A deleted working copy (even the entire state tree) can still be indexed.
	// Recreating it would expose history on the next git add -u despite .gitignore.
	file := filepath.Join(l.Path, stateDBFile)
	dir := l.Path
	if l.Mode == StateLegacy {
		dir = l.Workspace
		// A nested repository has its own index. A clean parent says nothing about it.
		if _, err := os.Lstat(filepath.Join(l.Path, ".git")); err == nil {
			if err := refuseTracked(ctx, l.Path, file, l.createWorkspace); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := refuseTracked(ctx, dir, file, l.createWorkspace || l.Mode == StateExternal); err != nil {
		return err
	}
	for _, name := range []string{stateDBFile, stateDBFile + "-wal", stateDBFile + "-shm", stateDBFile + "-journal", "db.lock", "bind.lock", "checkpoint.lock", "checkpoint.pending", "checkpoint.pending.tmp"} {
		if err := checkStateEntry(filepath.Join(l.Path, name), false); err != nil {
			return err
		}
	}
	if l.Mode == StateLegacy {
		for _, name := range []string{"backups", "runs", "titles", "outputs", "jobs", "logs", "mcp-catalog", "eval", "eval-workspaces"} {
			if err := checkStateEntry(filepath.Join(l.Path, name), true); err != nil {
				return err
			}
		}
	}
	return nil
}

// prepare creates the selected directory only on the write path. Existing databases, including
// refused bindings and legacy stores, never cause a project file to be rewritten.
func (l stateLocation) prepare() error {
	if l.Mode == StateExternal {
		return os.MkdirAll(l.Path, 0o700)
	}
	if !l.createWorkspace {
		return nil
	}
	exists, err := databaseExists(l.Path)
	if err != nil || exists {
		return err
	}
	root, err := os.OpenRoot(l.Workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(legacyDirName, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := checkStateEntry(l.Path, true); err != nil {
		return err
	}
	dir, err := root.OpenRoot(legacyDirName)
	if err != nil {
		return err
	}
	defer dir.Close()
	return ensureStateIgnored(dir)
}

// Append through the same regular, unlinked descriptor that was checked. Never truncate or
// replace a project file. A final '*' must follow any earlier negations.
func ensureStateIgnored(dir *os.Root) error {
	const name = ".gitignore"
	path := filepath.Join(dir.Name(), name)
	if err := checkStateEntry(path, false); err != nil {
		return err
	}
	f, err := dir.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_APPEND|stateOpenFlags, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	entry, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, entry) || stateHardLink(path, info) {
		return fmt.Errorf("refusing linked or changed %s", path)
	}
	// Git ignores oversized exclude files. Leave room for the separator and rule.
	if info.Size() > (100<<20)-3 {
		return fmt.Errorf("%s is too large for Git", path)
	}
	var tail [4]byte
	n, err := f.ReadAt(tail[:min(info.Size(), 4)], max(info.Size()-4, 0))
	if err != nil {
		return err
	}
	last := bytes.TrimSuffix(bytes.TrimSuffix(tail[:n], []byte("\n")), []byte("\r"))
	if bytes.Equal(last, []byte("*")) || bytes.HasSuffix(last, []byte("\n*")) {
		return nil
	}
	rule := "*\n"
	if n > 0 && tail[n-1] != '\n' {
		rule = "\n*\n"
	}
	if _, err := f.WriteString(rule); err != nil {
		return err
	}
	return f.Sync()
}

// sameDirectory reports whether a and b are one directory, by identity when both exist.
func sameDirectory(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// gitProbeTimeout bounds the one git process that checks whether a database is tracked.
const gitProbeTimeout = 10 * time.Second

// Explicit storage requires a working index probe in a Git checkout. Automatic
// legacy discovery retains ADR-0016's behavior on machines without Git.
func refuseTracked(ctx context.Context, dir, file string, requireGit bool) error {
	// Run Git at the nearest repository root, not in a possibly missing state directory.
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
	ctx, cancel := context.WithTimeout(ctx, gitProbeTimeout)
	defer cancel()
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		return err
	}
	// Sidecars can hold session data too. Use exact paths, including case variants on folding volumes.
	key := ":(icase,literal)" + filepath.ToSlash(rel)
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "-z", "--", key, key+"-wal", key+"-shm", key+"-journal")
	cmd.Env = gitProbeEnv()
	out, err := cmd.Output()
	if !requireGit && errors.Is(err, exec.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot tell whether %s is tracked by Git, so it is not opened: %w", file, err)
	}
	if len(out) != 0 {
		return fmt.Errorf("%w: %s", ErrRepositoryCarriedState, file)
	}
	return nil
}

// gitProbeEnv is the environment without variables that would point git at another repository.
func gitProbeEnv() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_CEILING_DIRECTORIES",
			"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS":
		default:
			env = append(env, kv)
		}
	}
	return append(env, "LC_ALL=C")
}

// StateInfo reports which state this Engine opened: its mode, directory, the workspace it is bound
// to, and a legacy database that still exists beside the external state.
func (e *Engine) StateInfo() StateInfo { return e.state }

// CanonicalWorkspacePath resolves path to the canonical directory spelling Core uses for workspace
// identity, state-directory keying, and trust checks.
func CanonicalWorkspacePath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("workspace path is required")
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(canonical)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("workspace %q is not a directory", path)
	}
	return canonical, nil
}

// WorkspaceIDForCanonical returns the opaque Host API workspaceId ("ws_" + first 16 bytes of
// SHA-256 of the canonical workspace path) matching host.WorkspaceFacade.WorkspaceID.
func WorkspaceIDForCanonical(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return "ws_" + hex.EncodeToString(sum[:16])
}

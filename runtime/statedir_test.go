package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// physical returns dir with symlinks resolved, as the test's reference spelling.
func physical(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func TestStorageSelectionPreservesIndependentHistories(t *testing.T) {
	isolatedState(t)
	ws, root := newWorkspace(t), newWorkspace(t)
	local := filepath.Join(ws, legacyDirName)
	central := filepath.Join(root, "workspaces", workspaceKey(ws))
	custom := fmt.Sprintf(`{"storage":{"dir":%q}}`, root)
	useGlobalConfig(t, `{"storage":{"mode":"workspace"}}`)
	if got := createdState(t, ws, "project history"); got != local {
		t.Fatalf("workspace state = %q, want %q", got, local)
	}
	if raw, err := os.ReadFile(filepath.Join(local, ".gitignore")); err != nil || string(raw) != "*\n" {
		t.Fatalf("first local open: .gitignore = %q, %v", raw, err)
	}
	useGlobalConfig(t, `{"storage":{"mode":"central"}}`)
	standard := createdState(t, ws, "default central history")
	if standard == local {
		t.Fatal("explicit central adopted the workspace database")
	}
	useGlobalConfig(t, custom)
	if got := createdState(t, ws, "custom history"); got != central {
		t.Fatalf("custom directory = %q, want %q", got, central)
	}
	for _, tc := range []struct{ doc, dir, goal string }{
		{`{}`, standard, "default central history"},
		{`{"storage":{"mode":"workspace"}}`, local, "project history"},
		{custom, central, "custom history"},
	} {
		useGlobalConfig(t, tc.doc)
		e := openWorkspace(t, ws)
		info := e.StateInfo()
		if got := sessionGoals(t, e); info.Path != tc.dir || len(got) != 1 || got[0] != tc.goal {
			t.Fatalf("%s: %+v, goals %v", tc.doc, info, got)
		}
		if tc.dir != local && info.LegacyResidue != local {
			t.Fatalf("missing residue: %+v", info)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStorageReadOnlyProbes(t *testing.T) {
	isolatedState(t)
	ws, root := newWorkspace(t), newWorkspace(t)
	t.Chdir(ws)
	useGlobalConfig(t, `{"storage":{"mode":"workspace"}}`)
	if _, err := WorkspaceToolPolicy(t.Context(), ws); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectCurrentMCPCatalogAuthority(t.Context()); err == nil || !strings.Contains(err.Error(), "inside the workspace") {
		t.Fatalf("accepted a project-local catalog: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(ws, legacyDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probe created local state: %v", err)
	}
	useGlobalConfig(t, fmt.Sprintf(`{"storage":{"dir":%q}}`, root))
	if _, err := InspectCurrentMCPCatalogAuthority(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "workspaces")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("catalog inspection created state: %v", err)
	}
	e := openWorkspace(t, ws)
	if _, err := e.UpdateToolPolicy(t.Context(), 0, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	policy, err := WorkspaceToolPolicy(t.Context(), ws)
	if err != nil || policy.Revision != 1 || len(policy.DisabledToolIDs) != 1 || policy.DisabledToolIDs[0] != "write_file" {
		t.Fatalf("probe missed custom policy: %+v, %v", policy, err)
	}
	if entries := stateEntries(t); len(entries) != 0 {
		t.Fatalf("unexpected default state: %v", entries)
	}
}

func TestStorageInvalidConfigDoesNotForkHistory(t *testing.T) {
	isolatedState(t)
	ws, root := newWorkspace(t), newWorkspace(t)
	custom := fmt.Sprintf(`{"storage":{"dir":%q}}`, root)
	useGlobalConfig(t, custom)
	path := createdState(t, ws, "original")
	for _, doc := range []string{`{"storage":`, `{"storage":{"mode":"invalid"}}`, `{"storage":{"dir":"relative"}}`} {
		useGlobalConfig(t, doc)
		if _, err := Open(Options{Workspace: ws}); !errors.Is(err, ErrStorageConfig) {
			t.Fatalf("Open with %q: %v", doc, err)
		}
		if _, err := WorkspaceToolPolicy(t.Context(), ws); !errors.Is(err, ErrStorageConfig) {
			t.Fatalf("policy with %q: %v", doc, err)
		}
	}
	if entries := stateEntries(t); len(entries) != 0 {
		t.Fatalf("config failure created default state: %v", entries)
	}
	e, err := Open(Options{Workspace: ws, RepoDir: path})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if goals := sessionGoals(t, e); len(goals) != 1 || goals[0] != "original" {
		t.Fatalf("RepoDir did not take precedence: %v", goals)
	}
}

func TestStorageWorkspaceGitIgnoreAndIndex(t *testing.T) {
	requireGit(t)
	isolatedState(t)
	useGlobalConfig(t, `{"storage":{"mode":"workspace"}}`)
	ws := newWorkspace(t)
	initGitRepo(t, ws)
	dir := filepath.Join(ws, legacyDirName)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ignore := filepath.Join(dir, ".gitignore")
	const original = "# local settings\r\n*\r\n!lumencortex.db"
	if err := os.WriteFile(ignore, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, stateDBFile)
	if err := os.WriteFile(db, []byte("repository data"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, ws, "add", "-f", "--", ".lumencortex/lumencortex.db")
	for _, deleted := range []bool{false, true} {
		if deleted {
			if err := os.Remove(db); err != nil {
				t.Fatal(err)
			}
		}
		before := fingerprint(t, dir)
		if _, err := Open(Options{Workspace: ws}); !errors.Is(err, ErrRepositoryCarriedState) {
			t.Fatalf("deleted=%t: %v", deleted, err)
		}
		if fingerprint(t, dir) != before {
			t.Fatal("a refused open changed project files")
		}
	}
	gitIn(t, ws, "rm", "-f", "--cached", "--", ".lumencortex/lumencortex.db")
	createdState(t, ws, "new local state")
	gitIn(t, ws, "check-ignore", "--", ".lumencortex/lumencortex.db")
	if raw, err := os.ReadFile(ignore); err != nil || string(raw) != original+"\n*\n" {
		t.Fatalf("ignore not safely appended: %q, %v", raw, err)
	}
	const edited = "*\n# user edit\n"
	if err := os.WriteFile(ignore, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	openWorkspace(t, ws)
	if raw, err := os.ReadFile(ignore); err != nil || string(raw) != edited {
		t.Fatalf("reopen changed .gitignore: %q, %v", raw, err)
	}
}

func TestStorageWorkspaceRefusesNestedTrackedWAL(t *testing.T) {
	requireGit(t)
	isolatedState(t)
	useGlobalConfig(t, `{"storage":{"mode":"workspace"}}`)
	ws := newWorkspace(t)
	dir := filepath.Join(ws, legacyDirName)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, dir)
	wal := stateDBFile + "-wal"
	if err := os.WriteFile(filepath.Join(dir, wal), []byte("tracked"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-f", "--", wal)
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	if _, err := Open(Options{Workspace: ws}); !errors.Is(err, ErrRepositoryCarriedState) {
		t.Fatalf("tracked sidecar in nested repository: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".gitignore")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused open wrote .gitignore: %v", err)
	}
}

func TestStorageWorkspaceRejectsLinkedState(t *testing.T) {
	isolatedState(t)
	useGlobalConfig(t, `{"storage":{"mode":"workspace"}}`)
	for _, name := range []string{"directory", ".gitignore", "hardlink", stateDBFile, "bind.lock", "lumencortex.db-wal", "logs"} {
		t.Run(name, func(t *testing.T) {
			ws, outside := newWorkspace(t), newWorkspace(t)
			dir := filepath.Join(ws, legacyDirName)
			target := filepath.Join(outside, "file")
			if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := os.Symlink
			path := filepath.Join(dir, name)
			if name == "directory" {
				path, target = dir, outside
			} else if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if name == "hardlink" {
				link, path = os.Link, filepath.Join(dir, ".gitignore")
			}
			if err := link(target, path); err != nil {
				t.Skipf("links unavailable: %v", err)
			}
			before := fingerprint(t, outside)
			if _, err := Open(Options{Workspace: ws}); err == nil {
				t.Fatal("accepted an unsafe state path")
			}
			if fingerprint(t, outside) != before {
				t.Fatal("changed data outside the workspace")
			}
			if _, err := os.Lstat(filepath.Join(dir, "db.lock")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("started opening database: %v", err)
			}
		})
	}
}

func TestStateRootFollowsXDGStateHomeOnlyWhenAbsolute(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_STATE_HOME", xdg)
	got, err := stateRoot()
	if err != nil || got != filepath.Join(xdg, "lumencortex", "workspaces") {
		t.Fatalf("absolute XDG_STATE_HOME: got %q, %v", got, err)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, bad := range []string{"", "relative/state", "."} {
		t.Setenv("XDG_STATE_HOME", bad)
		got, err := stateRoot()
		want := filepath.Join(home, ".local", "state", "lumencortex", "workspaces")
		if err != nil || got != want {
			t.Errorf("XDG_STATE_HOME=%q: got %q, %v; want %q", bad, got, err, want)
		}
	}
}

func TestWorkspaceKeyShape(t *testing.T) {
	key := workspaceKey("/work/My Project")
	if !regexp.MustCompile(`^My_Project-[0-9a-f]{16}$`).MatchString(key) {
		t.Fatalf("key %q: want <sanitized basename>-<16 hex>", key)
	}
	if workspaceKey("/work/My Project") != key {
		t.Error("key is not deterministic")
	}
	if workspaceKey("/other/My Project") == key {
		t.Error("two directories with one final name share a key")
	}
	for _, name := range []string{"/", "/work/...", "/work/__"} {
		if got := workspaceKey(name); !strings.HasPrefix(got, "workspace-") {
			t.Errorf("%q: key %q has no usable name", name, got)
		}
	}
	long := workspaceKey("/work/" + strings.Repeat("a", 300))
	if len(long) != keyNameLimit+1+16 {
		t.Errorf("long name key has %d bytes, want %d", len(long), keyNameLimit+1+16)
	}
	if strings.ContainsAny(workspaceKey("/work/a:b*c?d"), `:*?/\`) {
		t.Error("key keeps characters that are not safe in a directory name")
	}
}

func TestCanonicalPathAliasesAgree(t *testing.T) {
	root := physical(t, t.TempDir())
	real := filepath.Join(root, "proj")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	chain := filepath.Join(root, "chain")
	if err := os.Symlink(link, chain); err != nil {
		t.Fatal(err)
	}
	want, err := canonicalPath(real)
	if err != nil {
		t.Fatal(err)
	}
	if want != real {
		t.Fatalf("canonical of a physical path = %q, want %q", want, real)
	}
	aliases := map[string]string{
		"symlink":        link,
		"symlink chain":  chain,
		"dot dot":        filepath.Join(real, "sub", ".."),
		"through link":   filepath.Join(link, "sub", ".."),
		"trailing slash": real + string(filepath.Separator),
		"dot segments":   filepath.Join(root, ".", "proj", "."),
	}
	for name, alias := range aliases {
		got, err := canonicalPath(alias)
		if err != nil || got != want {
			t.Errorf("%s: canonical(%q) = %q, %v; want %q", name, alias, got, err, want)
		}
	}

	// A relative path is made absolute against the working directory.
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(previous) })
	if got, err := canonicalPath("proj"); err != nil || got != want {
		t.Errorf("relative: got %q, %v; want %q", got, err, want)
	}
}

func TestCanonicalPathFoldsCaseAndNormalization(t *testing.T) {
	root := physical(t, t.TempDir())
	// "café" stored in composed form (NFC); the alias spells it decomposed (NFD).
	composed := "caf\u00e9-Proj"
	real := filepath.Join(root, composed)
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	want, err := canonicalPath(real)
	if err != nil || want != real {
		t.Fatalf("canonical(%q) = %q, %v", real, want, err)
	}

	variants := map[string]string{
		"case":            filepath.Join(root, strings.ToUpper(composed)),
		"decomposed":      filepath.Join(root, "cafe\u0301-Proj"),
		"case+decomposed": filepath.Join(root, "CAFE\u0301-PROJ"),
	}
	exercised := 0
	for name, alias := range variants {
		if _, err := os.Stat(alias); err != nil {
			continue // this file system tells the variant apart from the directory
		}
		exercised++
		got, err := canonicalPath(alias)
		if err != nil || got != want {
			t.Errorf("%s: canonical(%q) = %q, %v; want %q", name, alias, got, err, want)
		}
		if workspaceKey(got) != workspaceKey(want) {
			t.Errorf("%s: alias gets another state key", name)
		}
	}
	if exercised == 0 {
		t.Skip("this file system distinguishes case and Unicode normalization; nothing to fold")
	}
}

func TestCanonicalPathOfMissingDirectoryFails(t *testing.T) {
	if _, err := canonicalPath(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("a workspace that does not exist got a canonical path")
	}
}

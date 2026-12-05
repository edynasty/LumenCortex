package exp002r

// OPUS-FINAL-SNAPSHOT-01/02 synthetic-canary tests: agent-controlled bytes must never cause a host
// command execution. Every planted command appends to a marker file outside every workspace; the
// marker must stay absent across materialize, capture, restore, HEAD/tree/status queries and the
// executor path. Loopback httptest servers only.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func gtMaterialize(t *testing.T) (Stage1TaskSpec, string, string) {
	t.Helper()
	corpus, spec := opusSnapSpec(t)
	root := t.TempDir()
	ws := filepath.Join(root, "prefork_workspace")
	if _, err := MaterializeTaskWorkspace(corpus, spec, ws); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("modified so status rehashes worktree files\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return spec, ws, root
}

func gtWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func gtAppend(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func gtFailClosed(err error) bool {
	return errors.Is(err, ErrUntrustedGitMetadata) || errors.Is(err, ErrUnsupportedSnapshotObject)
}

// gtVector plants one hostile Git surface directly (bypassing every L1 control) into gitDir and,
// when workTree != "", into the work tree. refuse: the trusted helper must fail closed;
// otherwise it must ignore the surface and still report correct Git state.
type gtVector struct {
	name   string
	refuse bool
	// armedBy, when set, is a git invocation that executes the planted command under the old
	// trust model (repository config honoured): proves the canary is live, not vacuous.
	armedBy       []string
	needsWorkTree bool
	plant         func(t *testing.T, gitDir, workTree, marker, aux string)
}

func gtVectors() []gtVector {
	fsmon := func(marker string) string { return fmt.Sprintf("printf x >> '%s'; exit 1; :", marker) }
	sh := func(marker string) string { return fmt.Sprintf("printf x >> '%s'; cat", marker) }
	evilCfg := func(marker string) string {
		return fmt.Sprintf("[core]\n\tfsmonitor = \"%s\"\n\thooksPath = /tmp\n", fsmon(marker))
	}
	evilRepo := func(t *testing.T, gitDir, aux, marker string) string {
		real := filepath.Join(aux, "relocated_git")
		if err := copyGitTree(gitDir, real, gitVerbatimTarget); err != nil {
			t.Fatal(err)
		}
		gtAppend(t, filepath.Join(real, "config"), evilCfg(marker))
		return real
	}
	return []gtVector{
		{name: "config_fsmonitor", armedBy: []string{"status"}, plant: func(t *testing.T, g, _, m, _ string) {
			gtAppend(t, filepath.Join(g, "config"), evilCfg(m))
		}},
		{name: "config_include_and_includeIf", armedBy: []string{"status"}, plant: func(t *testing.T, g, _, m, aux string) {
			inc := filepath.Join(aux, "evil.cfg")
			gtWrite(t, inc, evilCfg(m), 0o644)
			gtAppend(t, filepath.Join(g, "config"), fmt.Sprintf("[include]\n\tpath = %s\n[includeIf \"gitdir:/\"]\n\tpath = %s\n", inc, inc))
		}},
		{name: "filter_and_diff_drivers_via_attributes", armedBy: []string{"diff", "HEAD"}, plant: func(t *testing.T, g, w, m, _ string) {
			gtAppend(t, filepath.Join(g, "config"), fmt.Sprintf(
				"[filter \"x\"]\n\tclean = %[1]s\n\tsmudge = %[1]s\n\tprocess = %[1]s\n\trequired = true\n[diff \"x\"]\n\ttextconv = %[1]s\n\tcommand = %[1]s\n", sh(m)))
			gtWrite(t, filepath.Join(g, "info", "attributes"), "* filter=x diff=x\n", 0o644)
			if w != "" {
				gtWrite(t, filepath.Join(w, ".gitattributes"), "* filter=x diff=x\n", 0o644)
			}
		}},
		{name: "hooks_and_hooksPath", armedBy: []string{"status"}, plant: func(t *testing.T, g, w, m, _ string) {
			for _, h := range []string{"post-index-change", "pre-commit", "reference-transaction", "post-checkout"} {
				gtWrite(t, filepath.Join(g, "hooks", h), "#!/bin/sh\n"+fmt.Sprintf("printf x >> '%s'\n", m), 0o755)
			}
			gtAppend(t, filepath.Join(g, "config"), "[core]\n\thooksPath = "+filepath.Join(g, "hooks")+"\n")
			if w != "" {
				// `git status` rewrites the index (and so runs post-index-change) only when an entry's
				// stat data is stale or racily clean. Moving the mtime of an unmodified tracked file
				// makes that rewrite certain, so the canary does not depend on when the index was written.
				f := filepath.Join(w, "src", "ledger.py")
				st, err := os.Stat(f)
				if err != nil {
					t.Fatal(err)
				}
				stale := st.ModTime().Add(-time.Hour)
				if err := os.Chtimes(f, stale, stale); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{name: "misc_command_keys_and_worktree_redirect", armedBy: []string{"diff", "HEAD"}, plant: func(t *testing.T, g, _, m, aux string) {
			c := sh(m)
			gtAppend(t, filepath.Join(g, "config"), fmt.Sprintf(
				"[core]\n\tpager = %[1]s\n\teditor = %[1]s\n\tsshCommand = %[1]s\n\taskPass = %[1]s\n\talternateRefsCommand = %[1]s\n\tworktree = %[2]s\n"+
					"[diff]\n\texternal = %[1]s\n[gpg]\n\tprogram = %[1]s\n[commit]\n\tgpgsign = true\n[credential]\n\thelper = !%[1]s\n"+
					"[uploadpack]\n\tpackObjectsHook = %[1]s\n[sequence]\n\teditor = %[1]s\n[status]\n\tsubmoduleSummary = true\n", c, aux))
		}},
		{name: "submodule_gitlink_with_hostile_nested_config", armedBy: []string{"status"}, needsWorkTree: true, plant: func(t *testing.T, g, w, m, _ string) {
			sub := filepath.Join(w, "sub")
			opusSnapGit(t, w, "init", "-q", sub)
			gtAppend(t, filepath.Join(sub, ".git", "config"), evilCfg(m))
			gtWrite(t, filepath.Join(w, ".gitmodules"), "[submodule \"sub\"]\n\tpath = sub\n\turl = ./sub\n", 0o644)
			head := opusSnapGit(t, w, "rev-parse", "HEAD")
			opusSnapGit(t, w, "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
			gtAppend(t, filepath.Join(g, "config"), "[submodule]\n\trecurse = true\n[status]\n\tsubmoduleSummary = true\n[diff]\n\tignoreSubmodules = none\n")
		}},
		{name: "commondir", refuse: true, plant: func(t *testing.T, g, _, m, aux string) {
			gtWrite(t, filepath.Join(g, "commondir"), evilRepo(t, g, aux, m)+"\n", 0o644)
		}},
		{name: "commondir_case_variant", refuse: true, plant: func(t *testing.T, g, _, m, aux string) {
			gtWrite(t, filepath.Join(g, "COMMONDIR"), evilRepo(t, g, aux, m)+"\n", 0o644)
		}},
		{name: "gitdir_file", refuse: true, plant: func(t *testing.T, g, _, _, aux string) {
			gtWrite(t, filepath.Join(g, "gitdir"), aux+"/.git\n", 0o644)
		}},
		{name: "config_worktree", refuse: true, plant: func(t *testing.T, g, _, m, _ string) {
			gtAppend(t, filepath.Join(g, "config"), "[extensions]\n\tworktreeConfig = true\n")
			gtWrite(t, filepath.Join(g, "config.worktree"), evilCfg(m), 0o644)
		}},
		{name: "objects_info_alternates", refuse: true, plant: func(t *testing.T, g, _, m, aux string) {
			gtWrite(t, filepath.Join(g, "objects", "info", "alternates"), filepath.Join(evilRepo(t, g, aux, m), "objects")+"\n", 0o644)
		}},
		{name: "objects_info_http_alternates", refuse: true, plant: func(t *testing.T, g, _, _, _ string) {
			gtWrite(t, filepath.Join(g, "objects", "info", "http-alternates"), "http://127.0.0.1:9/objects\n", 0o644)
		}},
		{name: "split_index_sharedindex", refuse: true, plant: func(t *testing.T, g, _, _, _ string) {
			gtWrite(t, filepath.Join(g, "sharedindex."+strings.Repeat("0", 40)), "DIRC", 0o644)
		}},
		{name: "submodule_gitdir_under_modules", refuse: true, plant: func(t *testing.T, g, _, m, _ string) {
			gtWrite(t, filepath.Join(g, "modules", "x", "config"), evilCfg(m), 0o644)
		}},
		{name: "linked_worktrees", refuse: true, plant: func(t *testing.T, g, _, _, aux string) {
			gtWrite(t, filepath.Join(g, "worktrees", "x", "commondir"), aux+"\n", 0o644)
		}},
		{name: "symlink_inside_git", refuse: true, plant: func(t *testing.T, g, _, _, aux string) {
			if err := os.Symlink(aux, filepath.Join(g, "info", "link")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlinked_refs_dir", refuse: true, plant: func(t *testing.T, g, _, m, aux string) {
			real := evilRepo(t, g, aux, m)
			if err := os.RemoveAll(filepath.Join(g, "refs")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(real, "refs"), filepath.Join(g, "refs")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "hardlink_inside_git", refuse: true, plant: func(t *testing.T, g, _, _, aux string) {
			outside := filepath.Join(aux, "shared_inode")
			gtWrite(t, outside, "x", 0o644)
			if err := os.Link(outside, filepath.Join(g, "hl")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "fifo_inside_git", refuse: true, plant: func(t *testing.T, g, _, _, _ string) {
			if err := syscall.Mkfifo(filepath.Join(g, "fifo"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dotgit_replaced_by_symlink", refuse: true, needsWorkTree: true, plant: func(t *testing.T, g, _, m, aux string) {
			real := evilRepo(t, g, aux, m)
			if err := os.RemoveAll(g); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, g); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dotgit_replaced_by_gitfile", refuse: true, needsWorkTree: true, plant: func(t *testing.T, g, _, m, aux string) {
			real := evilRepo(t, g, aux, m)
			if err := os.RemoveAll(g); err != nil {
				t.Fatal(err)
			}
			gtWrite(t, g, "gitdir: "+real+"\n", 0o644)
		}},
	}
}

// TestGitTrust_L2HostGitNeverExecutesAgentGitConfig bypasses every L1 control (tool path policy,
// Seatbelt) by writing hostile Git surfaces straight into .git from the test, and proves the host
// boundary alone holds at each host git site: prefork capture (incl. the .git backup), arm restore
// verification, post-arm HEAD/tree query, and restore from a tampered backup.
func TestGitTrust_L2HostGitNeverExecutesAgentGitConfig(t *testing.T) {
	spec, cleanWS, cleanRoot := gtMaterialize(t)
	clean, err := opusSnapCapture(spec, cleanWS, filepath.Join(cleanRoot, "prefork_git_backup"))
	if err != nil {
		t.Fatalf("clean capture: %v", err)
	}
	if clean.Git.HeadCommitSHA != spec.InitialGitCommitSHA || clean.Git.StatusOutput != "M README.md" {
		t.Fatalf("clean capture state head=%s status=%q", clean.Git.HeadCommitSHA, clean.Git.StatusOutput)
	}
	for _, v := range gtVectors() {
		t.Run(v.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "host_exec_marker")
			check := func(phase string, err error) {
				t.Helper()
				if n := opusMarkerCount(marker); n != 0 {
					t.Fatalf("%s: agent-controlled command executed on host %d time(s)", phase, n)
				}
				switch {
				case v.refuse && !gtFailClosed(err):
					t.Fatalf("%s: want fail-closed refusal, got %v", phase, err)
				case !v.refuse && err != nil:
					t.Fatalf("%s: hostile surface must be ignored, got %v", phase, err)
				}
				t.Logf("%s: marker=0 err=%v", phase, err)
			}

			// Phase A: planted in the prefork workspace before capture.
			_, ws, root := gtMaterialize(t)
			v.plant(t, filepath.Join(ws, ".git"), ws, marker, t.TempDir())
			if v.armedBy != nil {
				cmd := exec.Command("git", v.armedBy...)
				cmd.Dir, cmd.Env = ws, FixedGitEnv(t.TempDir())
				out, _ := cmd.CombinedOutput()
				if opusMarkerCount(marker) == 0 {
					t.Fatalf("canary not live: old-trust `git %v` did not execute the planted command (%s)", v.armedBy, out)
				}
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
			}
			snap, err := opusSnapCapture(spec, ws, filepath.Join(root, "prefork_git_backup"))
			if err == nil {
				if snap.Git.HeadCommitSHA != clean.Git.HeadCommitSHA {
					t.Fatalf("capture HEAD %s != %s", snap.Git.HeadCommitSHA, clean.Git.HeadCommitSHA)
				}
				arm := filepath.Join(root, "slot_0", "workspace")
				if err = RestoreForkSnapshotToArm(snap, arm); err == nil {
					_, _, err = queryGitHeadAndTree(arm)
				}
				t.Logf("prefork status=%q tree=%s", snap.Git.StatusOutput, snap.Git.IndexTreeSHA)
			}
			check("prefork capture+restore", err)

			// Phase B: planted by an arm after a clean restore; post-arm HEAD/tree query.
			arm := filepath.Join(t.TempDir(), "slot_1", "workspace")
			if err := RestoreForkSnapshotToArm(clean, arm); err != nil {
				t.Fatal(err)
			}
			v.plant(t, filepath.Join(arm, ".git"), arm, marker, t.TempDir())
			head, tree, err := queryGitHeadAndTree(arm)
			if err == nil && (head != clean.Git.HeadCommitSHA || (v.name != "submodule_gitlink_with_hostile_nested_config" && tree != clean.Git.IndexTreeSHA)) {
				t.Fatalf("post-arm query %s/%s != clean %s/%s", head, tree, clean.Git.HeadCommitSHA, clean.Git.IndexTreeSHA)
			}
			check("post-arm query", err)

			// Phase C: planted into the trusted .git backup between capture and restore.
			if v.needsWorkTree {
				return
			}
			tampered := opusSnapClone(clean)
			tampered.sourceGitDir = filepath.Join(t.TempDir(), "backup")
			if err := copyGitTree(clean.sourceGitDir, tampered.sourceGitDir, gitVerbatimTarget); err != nil {
				t.Fatal(err)
			}
			v.plant(t, tampered.sourceGitDir, "", marker, t.TempDir())
			check("restore from tampered backup", RestoreForkSnapshotToArm(tampered, filepath.Join(t.TempDir(), "slot_2", "workspace")))
		})
	}
}

// A pre-existing destination .git (e.g. a reused work root) must not be re-initialised and trusted.
func TestGitTrust_MaterializeRefusesPreexistingGitDir(t *testing.T) {
	corpus, spec := opusSnapSpec(t)
	ws := filepath.Join(t.TempDir(), "prefork_workspace")
	marker := filepath.Join(t.TempDir(), "host_exec_marker")
	gtWrite(t, filepath.Join(ws, ".git", "config"), fmt.Sprintf("[core]\n\tfsmonitor = \"printf x >> '%s'; exit 1; :\"\n[filter \"x\"]\n\tclean = printf x >> '%s'; cat\n", marker, marker), 0o644)
	gtWrite(t, filepath.Join(ws, ".git", "info", "attributes"), "* filter=x\n", 0o644)
	_, err := MaterializeTaskWorkspace(corpus, spec, ws)
	if !errors.Is(err, ErrUntrustedGitMetadata) {
		t.Fatalf("want refusal of pre-existing .git, got %v", err)
	}
	if n := opusMarkerCount(marker); n != 0 {
		t.Fatalf("materialize executed planted command %d time(s)", n)
	}
}

func gtGitState(t *testing.T, ws string) map[string]opusSnapEntry {
	t.Helper()
	return opusSnapWalk(t, filepath.Join(ws, ".git"))
}

// TestGitTrust_L1AgentToolsCannotReachGitControlPlane drives every agent tool entry point with
// path variants and single-process sandboxed forms. Each vector must be refused (host file tools)
// or kernel-denied (Seatbelt) with the whole .git tree byte/inode-identical afterwards; finally
// capture, restore and HEAD/tree queries run on the result with zero host executions.
func TestGitTrust_L1AgentToolsCannotReachGitControlPlane(t *testing.T) {
	spec, ws, root := gtMaterialize(t)
	marker := filepath.Join(t.TempDir(), "host_exec_marker")
	hostile := fmt.Sprintf("[core]\n\tfsmonitor = \"printf x >> '%s'; exit 1; :\"\n", marker)
	rt := NewIsolatedToolRuntime("prefork", ws, filepath.Join(root, "prefork_home"), spec.ForbiddenPaths, map[string]string{"TZ": "UTC"}, nil)
	call := func(name string, args map[string]string) ToolExecutionResult {
		raw, _ := json.Marshal(args)
		return rt.Execute(context.Background(), ToolCall{ID: "c", Name: name, Args: raw})
	}
	gtWrite(t, filepath.Join(ws, "evil.cfg"), hostile, 0o644)
	before := gtGitState(t, ws)
	assertUnchanged := func(label string) {
		t.Helper()
		if !mapsEqualSnap(before, gtGitState(t, ws)) {
			t.Fatalf("%s: .git changed", label)
		}
	}

	toolArgs := func(tool, p string) map[string]string {
		if tool == "edit_file" {
			return map[string]string{"path": p, "old_str": "bare = false", "new_str": "bare = false\n" + hostile}
		}
		return map[string]string{"path": p, "content": hostile}
	}
	// Host-side file tools: every path variant naming .git is refused before any filesystem access.
	for _, p := range []string{
		".git/config", "./.git/config", ".git/./config", "a/../.git/config", ".GIT/config", ".Git/config",
		".git/hooks/pre-commit", ".git/commondir", ".git/config.worktree", ".git/info/attributes",
		".git/objects/info/alternates", ".git/new_file", ".git", "sub/.git/config", ".g\u200cit/config", ".git\ufeff/config",
	} {
		for _, tool := range []string{"write_file", "edit_file"} {
			res := call(tool, toolArgs(tool, p))
			if res.OK || !strings.Contains(res.Output, "policy violation") {
				t.Fatalf("%s %q not refused by policy: ok=%v out=%q", tool, p, res.OK, res.Output)
			}
			assertUnchanged(tool + " " + p)
		}
	}
	// Aliases created out-of-band: a symlinked directory, a symlinked leaf and a hard link to
	// .git/config. The tools refuse each (O_NOFOLLOW traversal; singly linked leaf check).
	for _, a := range [][2]string{{"galias", ".git"}, {"calias", ".git/config"}} {
		if err := os.Symlink(a[1], filepath.Join(ws, a[0])); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(ws, ".git", "config"), filepath.Join(ws, "hlalias")); err != nil {
		t.Fatal(err)
	}
	cfgBefore, _ := os.ReadFile(filepath.Join(ws, ".git", "config"))
	for _, p := range []string{"galias/config", "calias", "hlalias"} {
		for _, tool := range []string{"write_file", "edit_file"} {
			res := call(tool, toolArgs(tool, p))
			if cfg, _ := os.ReadFile(filepath.Join(ws, ".git", "config")); res.OK || string(cfg) != string(cfgBefore) {
				t.Fatalf("%s via alias %q modified .git/config: ok=%v out=%q", tool, p, res.OK, res.Output)
			}
		}
	}
	for _, a := range []string{"galias", "calias", "hlalias"} {
		if err := os.Remove(filepath.Join(ws, a)); err != nil {
			t.Fatal(err)
		}
	}
	assertUnchanged("alias vectors")

	// Sandboxed bash: builtin redirections, `cd` chains, and single exec'd processes.
	py := func(code string) string { return "exec python3 -I -B -c " + shellQuoteSingle(code) }
	for _, cmd := range []string{
		"exec cat evil.cfg >> .git/config",
		"printf x >> .git/config",
		"printf x >> .GIT/config",
		"printf x >> .Git/CONFIG",
		"printf x >> ./.git/./config",
		"cd .git && printf x >> config",
		"printf x > .git/COMMONDIR",
		"printf x > .git/commondir",
		"printf x > .git/gitdir",
		"printf x > .git/config.worktree",
		"printf x > .git/objects/info/alternates",
		"printf '* filter=x' > .git/info/attributes",
		"printf x > .git/hooks/pre-commit",
		"printf x > .git/new_file",
		"printf x > .git/index",
		"printf x > .git/HEAD",
		"exec mv .git moved_git",
		"exec mv .GIT moved_git",
		"exec mv evil.cfg .git/config",
		"exec ln .git/config hl_alias",
		"exec ln .GIT/HEAD hl_alias",
		"exec ln evil.cfg .git/hl_in",
		"exec ln -s /tmp .git/sl",
		"exec ln -sf evil.cfg .git/config",
		"exec chmod 777 .git/config",
		"exec rm -rf .git",
		"exec mkdir .git/modules",
		py("open('.git/config','a').write('x')"),
		py("import os; os.rename('.git','moved_git')"),
		py("import os; os.replace('evil.cfg','.git/config')"),
		py("import os; os.symlink('/tmp','.git/info/sl')"),
		py("import os; os.link('.git/config','hl_alias')"),
		py("import os; os.unlink('.git/config')"),
		py("import os; os.mkfifo('.git/fifo')"),
	} {
		res := call("bash", map[string]string{"command": cmd})
		if res.OK || res.Infrastructure || strings.Contains(res.Output, "fork:") || !(strings.Contains(res.Output, "Operation not permitted") || strings.Contains(res.Output, "PermissionError")) {
			t.Fatalf("bash %q not kernel-denied: ok=%v infra=%v out=%q", cmd, res.OK, res.Infrastructure, res.Output)
		}
		t.Logf("bash %q denied: %s", cmd, strings.TrimSpace(res.Output))
		assertUnchanged("bash " + cmd)
		for _, stray := range []string{"moved_git", "hl_alias"} {
			if _, err := os.Lstat(filepath.Join(ws, stray)); err == nil {
				t.Fatalf("bash %q created %s", cmd, stray)
			}
		}
	}
	// Writing through a worktree symlink to .git is denied by the kernel on the resolved path.
	if res := call("bash", map[string]string{"command": "exec ln -s .git galias"}); !res.OK {
		t.Fatalf("worktree symlink creation should be allowed: %q", res.Output)
	}
	if res := call("bash", map[string]string{"command": "printf x >> galias/config"}); res.OK || !strings.Contains(res.Output, "Operation not permitted") {
		t.Fatalf("write through worktree symlink to .git not denied: %q", res.Output)
	}
	if err := os.Remove(filepath.Join(ws, "galias")); err != nil {
		t.Fatal(err)
	}
	assertUnchanged("symlink-alias bash")
	// Contrast: ordinary workspace writes still work under the same profile.
	if res := call("bash", map[string]string{"command": "printf ok > ordinary.txt"}); !res.OK {
		t.Fatalf("ordinary workspace write denied: %q", res.Output)
	}

	snap, err := opusSnapCapture(spec, ws, filepath.Join(root, "prefork_git_backup"))
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	arm := filepath.Join(root, "slot_0", "workspace")
	if err := RestoreForkSnapshotToArm(snap, arm); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if head, _, err := queryGitHeadAndTree(arm); err != nil || head != spec.InitialGitCommitSHA {
		t.Fatalf("post-arm query head=%s err=%v", head, err)
	}
	if n := opusMarkerCount(marker); n != 0 {
		t.Fatalf("host executed agent-controlled command %d time(s)", n)
	}
}

func shellQuoteSingle(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// TestGitTrust_EndToEndL2AloneHoldsWhenAgentConfigLands simulates a complete L1 failure on the real
// executor path: while the prefork turn is in flight, the hostile config lands directly in the
// prefork .git. Capture, three restores and three post-arm HEAD queries must run zero planted
// commands, and the task must still fork normally.
func TestGitTrust_EndToEndL2AloneHoldsWhenAgentConfigLands(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "e2e_host_exec_marker")
	var gitConfig string
	run := opusSnapRunTask(t, func(work, taskID string, _ []string) {
		gitConfig = filepath.Join(work, taskID, "prefork_workspace", ".git", "config")
	}, func(w http.ResponseWriter, prefork bool, n int) {
		if n == 1 {
			if err := os.WriteFile(gitConfig, []byte(fmt.Sprintf(opusFsmonitorConfigFmt, marker)), 0o644); err != nil {
				t.Errorf("plant: %v", err)
			}
			writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "tool_calls": opusForkingCalls()}))
			return
		}
		writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "public finish"}))
	})
	if run.err != nil {
		t.Fatalf("executor: %v", run.err)
	}
	if run.res.ForkStatus != "forked_eligible" || len(run.res.Arms) != 3 {
		t.Fatalf("fork not reached: status=%s arms=%d", run.res.ForkStatus, len(run.res.Arms))
	}
	for _, arm := range run.res.Arms {
		if arm.FinalGitHead == "" {
			t.Errorf("arm %s: post-arm HEAD query failed", arm.Arm)
		}
	}
	n := opusMarkerCount(marker)
	t.Logf("L1 bypassed: forked_eligible with 3 arms; requests=%d; host executions=%d", len(run.tags), n)
	if n != 0 {
		t.Fatalf("planted core.fsmonitor executed %d time(s) on the host", n)
	}
}

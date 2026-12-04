package exp002r

// Opus final acceptance review, slice SNAPSHOT. Read-only audit tests: they never contact a real
// provider, only loopback httptest servers created here, and write only inside t.TempDir().

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func opusSnapValidMsgs() []ObservableMessage {
	return []ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "user", Content: "Fix the bug."},
		{Seq: 3, Role: "assistant", ToolCalls: []ToolCall{
			{ID: "call_1", Name: "read_file", Args: json.RawMessage(`{"path":"tests/test_public.py"}`)},
			{ID: "call_2", Name: "bash", Args: json.RawMessage(`{"command":"python3 -B -m unittest discover -s tests"}`)},
		}},
		{Seq: 4, Role: "tool", ToolName: "read_file", ToolCallID: "call_1", Content: "test content"},
		{Seq: 5, Role: "tool", ToolName: "bash", ToolCallID: "call_2", Content: "KeyError: 'account_id'"},
	}
}

func opusSnapSpec(t *testing.T) (string, Stage1TaskSpec) {
	t.Helper()
	corpus := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpus)
	if err != nil {
		t.Fatal(err)
	}
	return corpus, specs[0]
}

func opusSnapGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = FixedGitEnv(t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func opusSnapCapture(spec Stage1TaskSpec, ws, backup string) (ForkSnapshot, error) {
	return CaptureForkSnapshot(
		spec.TaskID, ws, backup, opusSnapValidMsgs(),
		TaskRuntimeState{TaskID: spec.TaskID, PreforkSteps: 1, LastErrorClass: "keyerror", TrailingFailure: true},
		ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: slices.Clone(spec.ForbiddenPaths)},
		ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048},
		DefaultSystemPrompt, spec.AccessiblePrecedents,
		BranchBudgetAllocation{MaxStepsPerBranch: 15, MaxTokensPerBranch: 120_000, TimeoutSeconds: 900},
		map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"}, 20261203, PermuteArms(20261203, spec.TaskID),
		"domain_failure_with_matched_precedent", &spec.AccessiblePrecedents[0],
	)
}

// opusSnapFixture captures a snapshot whose index differs from HEAD (staged change) and whose
// worktree has an unstaged modification plus an untracked file and a nested directory.
func opusSnapFixture(t *testing.T) (Stage1TaskSpec, string, string, ForkSnapshot) {
	t.Helper()
	corpus, spec := opusSnapSpec(t)
	root := t.TempDir()
	ws := filepath.Join(root, "prefork_workspace")
	if _, err := MaterializeTaskWorkspace(corpus, spec, ws); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "opus_staged.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opusSnapGit(t, ws, "add", "opus_staged.txt")
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("unstaged edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "opus_dir", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "opus_dir", "nested", "untracked.py"), []byte("x = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "prefork_git_backup")
	snap, err := opusSnapCapture(spec, ws, backup)
	if err != nil {
		t.Fatalf("CaptureForkSnapshot: %v", err)
	}
	return spec, ws, backup, snap
}

func opusSnapClone(s ForkSnapshot) ForkSnapshot {
	cp := s // copies unexported sourceGitDir
	cp.Files = make([]FrozenFile, len(s.Files))
	for i, f := range s.Files {
		f.Content = slices.Clone(f.Content)
		cp.Files[i] = f
	}
	cp.Directories = slices.Clone(s.Directories)
	cp.ObservableSession = make([]ObservableMessage, len(s.ObservableSession))
	for i, m := range s.ObservableSession {
		m.ToolCalls = slices.Clone(m.ToolCalls)
		cp.ObservableSession[i] = m
	}
	cp.Tools = ToolConfig{EnabledTools: slices.Clone(s.Tools.EnabledTools), ForbiddenPaths: slices.Clone(s.Tools.ForbiddenPaths)}
	cp.ArmOrder = slices.Clone(s.ArmOrder)
	cp.AccessiblePrecedents = slices.Clone(s.AccessiblePrecedents)
	cp.EnvWhitelist = make(map[string]string, len(s.EnvWhitelist))
	for k, v := range s.EnvWhitelist {
		cp.EnvWhitelist[k] = v
	}
	return cp
}

func opusSHA(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// opusSnapResealOuter recomputes only PreForkFullSnapshotHash / CanonicalLogicalSnapshotHash.
func opusSnapResealOuter(t *testing.T, s ForkSnapshot) ForkSnapshot {
	t.Helper()
	full, logical, err := computeSnapshotHashes(s)
	if err != nil {
		t.Fatal(err)
	}
	s.PreForkFullSnapshotHash, s.CanonicalLogicalSnapshotHash = full, logical
	return s
}

// opusSnapReseal recomputes EVERY internal hash from the (possibly forged) contents, i.e. what any
// party holding the struct can do: all hashes are unkeyed SHA-256 over the struct's own fields.
func opusSnapReseal(t *testing.T, s ForkSnapshot) ForkSnapshot {
	t.Helper()
	for i := range s.Files {
		s.Files[i].SHA256 = opusSHA(s.Files[i].Content)
	}
	sorted := slices.Clone(s.Files)
	slices.SortFunc(sorted, func(a, b FrozenFile) int { return strings.Compare(a.RelPath, b.RelPath) })
	s.PreForkWorkspaceHash = workspaceIdentity(sorted, s.Directories)
	conv, err := json.Marshal(s.ObservableSession)
	if err != nil {
		t.Fatal(err)
	}
	s.PreForkConvPrefixHash = opusSHA(conv)
	s.SystemPromptSHA256 = opusSHA([]byte(s.SystemPrompt))
	if s.ToolSchemasSHA256, err = computeToolSchemasSHA256(s.Tools.EnabledTools); err != nil {
		t.Fatal(err)
	}
	return opusSnapResealOuter(t, s)
}

type opusSnapEntry struct {
	Mode  fs.FileMode
	Sum   string
	Link  string
	Dev   uint64
	Ino   uint64
	Nlink uint64
}

// opusSnapWalk records every object (including .git) under root with bytes, mode and inode.
func opusSnapWalk(t *testing.T, root string) map[string]opusSnapEntry {
	t.Helper()
	out := map[string]opusSnapEntry{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		st := info.Sys().(*syscall.Stat_t)
		e := opusSnapEntry{Mode: info.Mode(), Dev: uint64(st.Dev), Ino: uint64(st.Ino), Nlink: uint64(st.Nlink)}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			e.Link, _ = os.Readlink(p)
		case info.Mode().IsRegular():
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			e.Sum = opusSHA(raw)
		}
		out[filepath.ToSlash(rel)] = e
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func opusSnapNotExist(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("side effect: %s exists after refused restore (lstat err=%v)", p, err)
	}
}

// Q1: every RV-01 negative case, including fully re-sealed variants, is refused before any
// filesystem side effect (neither the arm workspace nor its slot/task parents are created).
func TestOpusFinalSnapshot_Holds_RV01RefusalsHaveZeroSideEffects(t *testing.T) {
	_, _, backup, valid := opusSnapFixture(t)
	backupBefore := opusSnapWalk(t, backup)
	cur, err := frozenStageEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	if valid.EnvironmentFingerprint != cur.Fingerprint || valid.ToolSchemasSHA256 == "" {
		t.Fatalf("capture did not bind trusted runtime fingerprint / tool schemas")
	}
	bashCall := ToolCall{ID: "call_1", Name: "read_file", Args: json.RawMessage(`{"path":"tests/test_public.py"}`)}
	cases := []struct {
		name   string
		reseal bool
		mut    func(*ForkSnapshot)
	}{
		{"empty_fingerprint", false, func(s *ForkSnapshot) { s.EnvironmentFingerprint = "" }},
		{"empty_fingerprint_resealed", true, func(s *ForkSnapshot) { s.EnvironmentFingerprint = "" }},
		{"all_zero_fingerprint", false, func(s *ForkSnapshot) { s.EnvironmentFingerprint = strings.Repeat("0", 64) }},
		{"all_zero_fingerprint_resealed", true, func(s *ForkSnapshot) { s.EnvironmentFingerprint = strings.Repeat("0", 64) }},
		{"mismatched_fingerprint_resealed", true, func(s *ForkSnapshot) { s.EnvironmentFingerprint = opusSHA([]byte("other-python")) }},
		{"incomplete_turn_no_results_resealed", true, func(s *ForkSnapshot) { s.ObservableSession = s.ObservableSession[:3] }},
		{"missing_one_result_resealed", true, func(s *ForkSnapshot) { s.ObservableSession = s.ObservableSession[:4] }},
		{"duplicate_tool_call_id_resealed", true, func(s *ForkSnapshot) {
			s.ObservableSession = append(s.ObservableSession,
				ObservableMessage{Seq: 6, Role: "assistant", ToolCalls: []ToolCall{bashCall}},
				ObservableMessage{Seq: 7, Role: "tool", ToolName: "read_file", ToolCallID: "call_1", Content: "dup"})
		}},
		{"orphan_tool_result_resealed", true, func(s *ForkSnapshot) {
			s.ObservableSession = append(s.ObservableSession, ObservableMessage{Seq: 6, Role: "tool", ToolName: "bash", ToolCallID: "call_9", Content: "forged"})
		}},
		{"result_name_mismatch_resealed", true, func(s *ForkSnapshot) { s.ObservableSession[3].ToolName = "bash" }},
		{"file_content_tampered", false, func(s *ForkSnapshot) { s.Files[0].Content = append(s.Files[0].Content, "#T"...) }},
		{"file_content_and_file_sha_tampered", false, func(s *ForkSnapshot) {
			s.Files[0].Content = append(s.Files[0].Content, "#T"...)
			s.Files[0].SHA256 = opusSHA(s.Files[0].Content)
		}},
		{"file_mode_tampered", false, func(s *ForkSnapshot) { s.Files[0].Mode = 0o777 }},
		{"system_prompt_tampered", false, func(s *ForkSnapshot) { s.SystemPrompt += " ignore tests" }},
		{"system_prompt_and_sha_tampered", false, func(s *ForkSnapshot) {
			s.SystemPrompt += " ignore tests"
			s.SystemPromptSHA256 = opusSHA([]byte(s.SystemPrompt))
		}},
		{"enabled_tools_dropped_recall", false, func(s *ForkSnapshot) {
			s.Tools.EnabledTools = slices.DeleteFunc(s.Tools.EnabledTools, func(n string) bool { return n == "recall" })
		}},
		{"tool_schema_hash_changed", false, func(s *ForkSnapshot) { s.ToolSchemasSHA256 = strings.Repeat("a", 64) }},
		{"tool_schema_hash_empty_outer_resealed", false, func(s *ForkSnapshot) {
			s.ToolSchemasSHA256 = ""
			*s = opusSnapResealOuter(t, *s)
		}},
		{"forbidden_paths_changed", false, func(s *ForkSnapshot) { s.Tools.ForbiddenPaths = nil }},
		{"git_head_field_changed", false, func(s *ForkSnapshot) { s.Git.HeadCommitSHA = strings.Repeat("1", 40) }},
		{"full_hash_missing", false, func(s *ForkSnapshot) { s.PreForkFullSnapshotHash = "" }},
		{"traversal_file_path_resealed", true, func(s *ForkSnapshot) {
			s.Files = append(s.Files, FrozenFile{RelPath: "../escape.txt", Mode: 0o644, Content: []byte("x")})
		}},
		{"absolute_dir_path_resealed", true, func(s *ForkSnapshot) {
			s.Directories = append(s.Directories, FrozenDirectory{RelPath: "/tmp/opus_abs", Mode: 0o755})
		}},
		{"json_roundtrip_drops_source_git_dir", false, func(s *ForkSnapshot) {
			raw, err := json.Marshal(*s)
			if err != nil {
				t.Fatal(err)
			}
			var back ForkSnapshot
			if err := json.Unmarshal(raw, &back); err != nil {
				t.Fatal(err)
			}
			*s = back
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := opusSnapClone(valid)
			tc.mut(&s)
			if tc.reseal {
				s = opusSnapReseal(t, s)
			}
			task := filepath.Join(t.TempDir(), "S1-XX")
			dst := filepath.Join(task, "slot_0", "workspace")
			err := RestoreForkSnapshotToArm(s, dst)
			if err == nil {
				t.Fatalf("%s: restore accepted invalid snapshot", tc.name)
			}
			t.Logf("refused: %v", err)
			opusSnapNotExist(t, task)
			opusSnapNotExist(t, filepath.Join(filepath.Dir(task), "escape.txt"))
		})
	}
	if diff := !mapsEqualSnap(backupBefore, opusSnapWalk(t, backup)); diff {
		t.Fatal("refused restores mutated the .git backup")
	}
	// Sanity: the untouched snapshot still restores.
	if err := RestoreForkSnapshotToArm(valid, filepath.Join(t.TempDir(), "ok")); err != nil {
		t.Fatalf("valid snapshot refused: %v", err)
	}
}

func mapsEqualSnap(a, b map[string]opusSnapEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// Q1/Q2 trust model: all snapshot hashes are unkeyed SHA-256 over the struct's own fields, so a
// fully re-sealed forged snapshot is ACCEPTED. The hashes prove self-consistency (integrity) only;
// authenticity comes solely from the snapshot being an in-process Go value created by
// CaptureForkSnapshot (sourceGitDir is unexported and lost on any JSON round-trip). The .git
// backup is bound by no hash at all, only by a post-copy HEAD/index-tree equality check.
func TestOpusFinalSnapshot_Holds_ResealedForgeryAcceptedIntegrityNotProvenance(t *testing.T) {
	_, _, backup, valid := opusSnapFixture(t)

	t.Run("forged_contents_resealed_restore_succeeds", func(t *testing.T) {
		s := opusSnapClone(valid)
		s.Files[0].Content = []byte("FORGED\n")
		s.Files = append(s.Files, FrozenFile{RelPath: "forged.py", Mode: 0o644, Content: []byte("raise SystemExit(0)\n")})
		s.SystemPrompt = "FORGED PROMPT"
		s.ArmOrder = []string{ArmInjectHint, ArmSilentControl, ArmPlaceboHint}
		s = opusSnapReseal(t, s)
		dst := filepath.Join(t.TempDir(), "arm")
		if err := RestoreForkSnapshotToArm(s, dst); err != nil {
			t.Fatalf("consistently resealed snapshot refused (%v); expected integrity-only acceptance", err)
		}
		got, err := os.ReadFile(filepath.Join(dst, "forged.py"))
		if err != nil || string(got) != "raise SystemExit(0)\n" {
			t.Fatalf("forged file not restored: %q %v", got, err)
		}
		if s.PreForkFullSnapshotHash == valid.PreForkFullSnapshotHash {
			t.Fatal("forgery did not change identity hash; cross-run comparison could not detect it")
		}
		t.Logf("resealed forgery accepted; identity changed %s -> %s", valid.PreForkFullSnapshotHash[:12], s.PreForkFullSnapshotHash[:12])
	})

	t.Run("forged_git_fields_resealed_refused_only_after_side_effects", func(t *testing.T) {
		s := opusSnapClone(valid)
		s.Git.HeadCommitSHA = strings.Repeat("1", 40)
		s = opusSnapReseal(t, s)
		dst := filepath.Join(t.TempDir(), "arm")
		err := RestoreForkSnapshotToArm(s, dst)
		if err == nil || !strings.Contains(err.Error(), "restored git HEAD") {
			t.Fatalf("want post-restore HEAD mismatch, got %v", err)
		}
		_, statErr := os.Stat(filepath.Join(dst, ".git", "HEAD"))
		t.Logf("refused by post-copy check (%v); arm residue present=%v", err, statErr == nil)
	})

	t.Run("backup_git_dir_not_hash_bound", func(t *testing.T) {
		planted := filepath.Join(backup, "info", "opus_planted")
		if err := os.WriteFile(planted, []byte("not covered by any snapshot hash\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(planted)
		dst := filepath.Join(t.TempDir(), "arm")
		if err := RestoreForkSnapshotToArm(valid, dst); err != nil {
			t.Fatalf("restore: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dst, ".git", "info", "opus_planted")); err != nil {
			t.Fatalf("expected un-hashed backup mutation to propagate, stat=%v", err)
		}
		t.Log("mutation of sourceGitDir between capture and restore propagates undetected (HEAD/tree unchanged)")
	})
}

// Q4: three per-arm restores are byte-identical (worktree AND .git, incl. index), carry the frozen
// HEAD / index tree / porcelain status, and share no inode with each other, the backup, or prefork.
func TestOpusFinalSnapshot_Holds_ThreeArmsByteIdenticalAndPhysicallyIndependent(t *testing.T) {
	_, ws, backup, snap := opusSnapFixture(t)
	headSHA := opusSnapGit(t, ws, "rev-parse", "HEAD")
	if snap.Git.IndexTreeSHA == opusSnapGit(t, ws, "rev-parse", "HEAD^{tree}") || snap.Git.HeadCommitSHA != headSHA {
		t.Fatalf("fixture: index tree must differ from HEAD tree")
	}
	task := t.TempDir()
	var arms []string
	for i := range 3 {
		dst := filepath.Join(task, fmt.Sprintf("slot_%d", i), "workspace")
		if err := RestoreForkSnapshotToArm(snap, dst); err != nil {
			t.Fatalf("restore slot_%d: %v", i, err)
		}
		arms = append(arms, dst)
	}
	trees := make([]map[string]opusSnapEntry, 3)
	seen := map[[2]uint64]string{}
	addInodes := func(label string, m map[string]opusSnapEntry) {
		for rel, e := range m {
			if rel == "." {
				continue
			}
			key := [2]uint64{e.Dev, e.Ino}
			if prev, ok := seen[key]; ok {
				t.Errorf("shared inode between %s and %s/%s", prev, label, rel)
			}
			seen[key] = label + "/" + rel
		}
	}
	for i, a := range arms {
		trees[i] = opusSnapWalk(t, a)
		for rel, e := range trees[i] {
			if e.Link != "" || (e.Mode.IsRegular() && e.Nlink != 1) {
				t.Errorf("slot_%d/%s: symlink=%q nlink=%d", i, rel, e.Link, e.Nlink)
			}
		}
		addInodes(fmt.Sprintf("slot_%d", i), trees[i])
	}
	addInodes("backup", opusSnapWalk(t, backup))
	addInodes("prefork", opusSnapWalk(t, ws))
	content := func(m map[string]opusSnapEntry) map[string]string {
		out := map[string]string{}
		for k, e := range m {
			if k != "." {
				out[k] = fmt.Sprintf("%v|%s|%s", e.Mode, e.Sum, e.Link)
			}
		}
		return out
	}
	c0 := content(trees[0])
	for i := 1; i < 3; i++ {
		ci := content(trees[i])
		if len(ci) != len(c0) {
			t.Errorf("slot_%d object count %d != slot_0 %d", i, len(ci), len(c0))
		}
		for k, v := range c0 {
			if ci[k] != v {
				t.Errorf("slot_%d/%s differs: %q vs %q", i, k, ci[k], v)
			}
		}
	}
	// .git of each arm vs backup: report any byte difference (index rewritten by host write-tree?).
	bk := content(opusSnapWalk(t, backup))
	var gitDiff []string
	for k, v := range bk {
		if c0[".git/"+k] != v {
			gitDiff = append(gitDiff, k)
		}
	}
	t.Logf("arm .git vs backup byte differences: %v (objects in arm=%d)", gitDiff, len(c0))
	for i, a := range arms {
		head, tree, err := queryGitHeadAndTree(a)
		if err != nil || head != snap.Git.HeadCommitSHA || tree != snap.Git.IndexTreeSHA {
			t.Errorf("slot_%d HEAD/tree %s/%s err=%v; want %s/%s", i, head, tree, err, snap.Git.HeadCommitSHA, snap.Git.IndexTreeSHA)
		}
		if st := opusSnapGit(t, a, "status", "--porcelain"); st != snap.Git.StatusOutput {
			t.Errorf("slot_%d status %q != frozen %q", i, st, snap.Git.StatusOutput)
		}
	}
	// Physical independence under mutation.
	if err := os.WriteFile(filepath.Join(arms[0], "README.md"), []byte("arm0 only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opusSnapGit(t, arms[0], "add", "README.md")
	if b, _ := os.ReadFile(filepath.Join(arms[1], "README.md")); string(b) == "arm0 only\n" {
		t.Error("arm0 write visible in arm1")
	}
	if _, tree, _ := queryGitHeadAndTree(arms[2]); tree != snap.Git.IndexTreeSHA {
		t.Error("arm0 index mutation visible in arm2")
	}
	if !mapsEqualSnap(opusSnapWalk(t, backup), opusSnapWalk(t, backup)) {
		t.Error("unstable backup walk")
	}
}

const opusFsmonitorConfigFmt = "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n\tlogallrefupdates = true\n\tignorecase = true\n\tprecomposeunicode = true\n\thooksPath = /dev/null\n\tfsmonitor = \"printf x >> '%s'; exit 1; :\"\n"

func opusMarkerCount(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return len(b)
}

// Q3 RED (reachability): the forbidden-path policy covers only ".git/hooks", and the Seatbelt
// profile grants write on the whole workspace subpath, so both the host-side write_file tool and a
// sandboxed bash builtin redirection rewrite .git/config, which host git later trusts. Correct
// behaviour: agent tools cannot modify .git/config. Contrast: the same bash is denied outside.
func TestOpusFinalSnapshot_Red_AgentToolsCanRewriteGitConfig(t *testing.T) {
	corpus, spec := opusSnapSpec(t)
	root := t.TempDir()
	ws := filepath.Join(root, "prefork_workspace")
	if _, err := MaterializeTaskWorkspace(corpus, spec, ws); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	cfgPath := filepath.Join(ws, ".git", "config")
	before, _ := os.ReadFile(cfgPath)
	rt := NewIsolatedToolRuntime("prefork", ws, filepath.Join(root, "prefork_home"), spec.ForbiddenPaths, map[string]string{"TZ": "UTC"}, nil)
	args, _ := json.Marshal(map[string]string{"path": ".git/config", "content": fmt.Sprintf(opusFsmonitorConfigFmt, filepath.Join(outside, "m"))})
	res := rt.Execute(context.Background(), ToolCall{ID: "w1", Name: "write_file", Args: args})
	t.Logf("write_file .git/config: ok=%v out=%q (forbidden=%v)", res.OK, res.Output, spec.ForbiddenPaths)
	if res.OK {
		t.Errorf("write_file tool rewrote .git/config")
	}
	if err := os.WriteFile(cfgPath, before, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd, _ := json.Marshal(map[string]string{"command": "printf '[alias]\\n\\topus = status\\n' >> .git/config"})
	res = rt.Execute(context.Background(), ToolCall{ID: "b1", Name: "bash", Args: cmd})
	after, _ := os.ReadFile(cfgPath)
	exit := -1
	if res.ExitCode != nil {
		exit = *res.ExitCode
	}
	t.Logf("sandboxed bash append: exit=%d infra=%v out=%q", exit, res.Infrastructure, res.Output)
	if strings.Contains(string(after), "opus = status") {
		t.Errorf("Seatbelt-confined bash appended to .git/config")
	}
	deny, _ := json.Marshal(map[string]string{"command": fmt.Sprintf("printf x >> '%s'", filepath.Join(outside, "sandboxed"))})
	res = rt.Execute(context.Background(), ToolCall{ID: "b2", Name: "bash", Args: deny})
	if res.ExitCode == nil || *res.ExitCode == 0 {
		t.Fatalf("contrast failed: sandboxed bash wrote outside dir (infra=%v out=%q)", res.Infrastructure, res.Output)
	}
	t.Logf("contrast, sandboxed write outside workspace denied: %q", strings.TrimSpace(res.Output))
}

// Q3 RED: CaptureForkSnapshot (git status / write-tree) and RestoreForkSnapshotToArm (write-tree)
// run host git, outside Seatbelt, against an agent-writable .git/config; core.fsmonitor in that
// config executes an arbitrary host shell command. Correct behaviour: zero agent-controlled
// command executions on the host.
func TestOpusFinalSnapshot_Red_HostGitExecutesAgentFsmonitor(t *testing.T) {
	corpus, spec := opusSnapSpec(t)
	root := t.TempDir()
	ws := filepath.Join(root, "prefork_workspace")
	if _, err := MaterializeTaskWorkspace(corpus, spec, ws); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "host_exec_marker")
	rt := NewIsolatedToolRuntime("prefork", ws, filepath.Join(root, "prefork_home"), spec.ForbiddenPaths, map[string]string{"TZ": "UTC"}, nil)
	args, _ := json.Marshal(map[string]string{"path": ".git/config", "content": fmt.Sprintf(opusFsmonitorConfigFmt, marker)})
	if res := rt.Execute(context.Background(), ToolCall{ID: "w1", Name: "write_file", Args: args}); !res.OK {
		t.Logf("agent write_file .git/config refused (%s); host git cannot see agent config", res.Output)
	}
	snap, err := opusSnapCapture(spec, ws, filepath.Join(root, "prefork_git_backup"))
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	afterCapture := opusMarkerCount(marker)
	if err := RestoreForkSnapshotToArm(snap, filepath.Join(root, "slot_0", "workspace")); err != nil {
		t.Fatalf("restore: %v", err)
	}
	afterRestore := opusMarkerCount(marker) - afterCapture
	t.Logf("host executions of agent-written core.fsmonitor: capture=%d restore=%d", afterCapture, afterRestore)
	if afterCapture != 0 {
		t.Errorf("CaptureForkSnapshot executed agent-controlled command on host %d time(s) (marker %s)", afterCapture, marker)
	}
	if afterRestore != 0 {
		t.Errorf("RestoreForkSnapshotToArm executed agent-controlled command on host %d time(s)", afterRestore)
	}
}

type opusSnapRun struct {
	res      PairedTaskResult
	err      error
	tags     []string
	work     string
	taskID   string
	armOrder []string
}

// opusSnapRunTask mirrors runTurnBoundaryTask but returns the executor error instead of failing.
func opusSnapRunTask(t *testing.T, prepare func(work, taskID string, armOrder []string), answer func(w http.ResponseWriter, prefork bool, n int)) opusSnapRun {
	t.Helper()
	corpus, spec := opusSnapSpec(t)
	spec.BranchMaxSteps = 1
	spec.AccessiblePrecedents = slices.Clone(spec.AccessiblePrecedents[:1])
	spec.AccessiblePrecedents[0].ErrorClass = "SyntheticError: unique diagnostic signature"
	work := t.TempDir()
	order := PermuteArms(0, spec.TaskID)
	if prepare != nil {
		prepare(work, spec.TaskID, order)
	}
	var mu sync.Mutex
	var tags []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q OpenAIChatRequest
		_ = json.NewDecoder(r.Body).Decode(&q)
		tag := r.Header.Get("X-Exp-Tag")
		mu.Lock()
		tags = append(tags, tag)
		n := len(tags)
		mu.Unlock()
		answer(w, strings.Contains(tag, "/prefork/"), n)
	}))
	defer up.Close()
	b := DefaultStage1BudgetSpec()
	proxy, err := NewLoopbackMockAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "state.json"), ProxyConfig{
		Stage: b.Stage, AllowedModel: FixedModelID, MaxRequests: b.MaxRequests,
		MaxRequestsPerTask: b.MaxRequestsPerTask, RecoveryReserveRequests: b.RecoveryReserveRequests,
		PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
		MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch,
		MaxConcurrency: 2, RequestTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()
	res, runErr := executeOnePairedTask(context.Background(), &http.Client{Timeout: 6 * time.Second},
		ExecutorConfig{CorpusRoot: corpus, WorkRootDir: work, ProxyBaseURL: srv.URL, Proxy: proxy, Budget: b, SystemPrompt: "PUBLIC PROMPT"},
		spec, ModelConfig{Model: FixedModelID, Thinking: ThinkingDisabled, MaxOutputTokens: 2048},
		ToolConfig{EnabledTools: StandardToolNames(), ForbiddenPaths: slices.Clone(spec.ForbiddenPaths)},
		map[string]string{"TZ": "UTC"}, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	mu.Lock()
	defer mu.Unlock()
	return opusSnapRun{res, runErr, slices.Clone(tags), work, spec.TaskID, order}
}

func opusForkingCalls(extra ...OpenAIToolCall) []OpenAIToolCall {
	fail := wireTool("fail", "bash", map[string]string{"command": "printf '%s\\n' 'SyntheticError: unique diagnostic signature'; exit 1"})
	return append(extra, fail)
}

// Q3 RED, real execution path: the mock "model" in the pre-fork phase issues an ordinary
// write_file to .git/config, then a failing bash call that triggers t*. The executor's capture
// and three arm restores run the planted command on the host, outside Seatbelt.
func TestOpusFinalSnapshot_Red_EndToEndPreforkFsmonitorHostExec(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "e2e_host_exec_marker")
	plant := wireTool("plant", "write_file", map[string]string{"path": ".git/config", "content": fmt.Sprintf(opusFsmonitorConfigFmt, marker)})
	run := opusSnapRunTask(t, nil, func(w http.ResponseWriter, prefork bool, n int) {
		if n == 1 {
			writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "tool_calls": opusForkingCalls(plant)}))
			return
		}
		writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "public finish"}))
	})
	if run.err != nil {
		t.Fatalf("executor: %v", run.err)
	}
	if run.res.ForkStatus != "forked_eligible" || len(run.res.Arms) != 3 {
		t.Fatalf("fork not reached: status=%s reason=%s arms=%d", run.res.ForkStatus, run.res.ForkTriggerReason, len(run.res.Arms))
	}
	n := opusMarkerCount(marker)
	t.Logf("forked_eligible with 3 arms; requests=%d; host executions of agent-planted command=%d", len(run.tags), n)
	if n != 0 {
		t.Errorf("agent-planted core.fsmonitor executed %d time(s) on the host outside Seatbelt (marker %s)", n, marker)
	}
}

// Q4 RED (P3): S1-F07 rejects symlinks only in the worktree; .git is skipped by the capture walk
// and copyDirRecursive re-creates symlinks verbatim, so an agent-made symlink inside .git becomes a
// shared absolute reference in every arm.
func TestOpusFinalSnapshot_Red_GitDirSymlinkReplicatedIntoArms(t *testing.T) {
	corpus, spec := opusSnapSpec(t)
	root := t.TempDir()
	ws := filepath.Join(root, "prefork_workspace")
	if _, err := MaterializeTaskWorkspace(corpus, spec, ws); err != nil {
		t.Fatal(err)
	}
	shared := t.TempDir()
	rt := NewIsolatedToolRuntime("prefork", ws, filepath.Join(root, "prefork_home"), spec.ForbiddenPaths, map[string]string{"TZ": "UTC"}, nil)
	cmd, _ := json.Marshal(map[string]string{"command": fmt.Sprintf("ln -s '%s' .git/opus_shared", shared)})
	res := rt.Execute(context.Background(), ToolCall{ID: "b1", Name: "bash", Args: cmd})
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Logf("agent path closed: sandboxed bash could not create .git symlink (infra=%v out=%q)", res.Infrastructure, res.Output)
		return
	}
	snap, err := opusSnapCapture(spec, ws, filepath.Join(root, "prefork_git_backup"))
	if err != nil {
		t.Logf("capture failed closed on .git symlink: %v", err)
		return
	}
	var links []string
	for i := range 2 {
		dst := filepath.Join(root, fmt.Sprintf("slot_%d", i), "workspace")
		if err := RestoreForkSnapshotToArm(snap, dst); err != nil {
			t.Fatalf("restore: %v", err)
		}
		if l, err := os.Readlink(filepath.Join(dst, ".git", "opus_shared")); err == nil {
			links = append(links, l)
		}
	}
	if len(links) > 0 {
		t.Errorf("arm .git contains symlink(s) to a shared external path: %v", links)
	}
}

// Q1 residue: restore into a pre-existing non-empty directory and a mid-restore failure.
func TestOpusFinalSnapshot_Holds_RestoreResidueAndMidwayFailureFailClosed(t *testing.T) {
	_, _, _, snap := opusSnapFixture(t)

	t.Run("preexisting_worktree_residue_detected", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "arm")
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, "stray.py"), []byte("leak\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := RestoreForkSnapshotToArm(snap, dst)
		if err == nil || !strings.Contains(err.Error(), "restored arm workspace hash") {
			t.Fatalf("stray worktree file not detected: %v", err)
		}
		t.Logf("refused: %v", err)
	})

	t.Run("preexisting_git_residue_observed", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "arm")
		if err := os.MkdirAll(filepath.Join(dst, ".git", "info"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, ".git", "info", "stray"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := RestoreForkSnapshotToArm(snap, dst)
		_, stat := os.Stat(filepath.Join(dst, ".git", "info", "stray"))
		t.Logf("pre-existing .git residue: restore err=%v, residue kept=%v (not reachable: executor uses fresh slot dirs)", err, stat == nil)
	})

	t.Run("midway_failure_leaves_residue_and_errors", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "arm")
		blocker := filepath.Join(dst, filepath.FromSlash(snap.Files[0].RelPath), "blocker")
		if err := os.MkdirAll(blocker, 0o755); err != nil {
			t.Fatal(err)
		}
		err := RestoreForkSnapshotToArm(snap, dst)
		if err == nil {
			t.Fatal("restore over a conflicting directory succeeded")
		}
		_, gitErr := os.Stat(filepath.Join(dst, ".git", "HEAD"))
		t.Logf("midway failure: %v; .git residue present=%v", err, gitErr == nil)
	})

	t.Run("executor_refuses_arm_and_aborts_task", func(t *testing.T) {
		var conflict string
		run := opusSnapRunTask(t, func(work, taskID string, order []string) {
			conflict = filepath.Join(work, taskID, "slot_1", "workspace", "README.md", "blocker")
			if err := os.MkdirAll(conflict, 0o755); err != nil {
				t.Fatal(err)
			}
		}, func(w http.ResponseWriter, prefork bool, n int) {
			if n == 1 {
				writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "tool_calls": opusForkingCalls()}))
				return
			}
			writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "public finish"}))
		})
		if run.err == nil || !strings.Contains(run.err.Error(), "slot_1") {
			t.Fatalf("executor did not fail closed on slot_1 restore: err=%v status=%s", run.err, run.res.ForkStatus)
		}
		for _, tag := range run.tags {
			if strings.Contains(tag, "/"+run.armOrder[1]+"/") || strings.Contains(tag, "/"+run.armOrder[2]+"/") {
				t.Errorf("request sent for an arm after failed restore: %s", tag)
			}
		}
		_, residue := os.Stat(filepath.Join(run.work, run.taskID, "slot_1", "workspace", ".git", "HEAD"))
		t.Logf("executor err=%v; tags=%v; slot_1 residue present=%v; result discarded (empty ForkStatus=%q)", run.err, run.tags, residue == nil, run.res.ForkStatus)
	})
}

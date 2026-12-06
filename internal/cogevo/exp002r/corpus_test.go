package exp002r

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func locateStage1CorpusRoot(t *testing.T) string {
	t.Helper()
	// internal/cogevo/exp002r -> repo root is ../../..
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "experiments", "EXP-002-R", "stage1-corpus"))
	if err != nil {
		t.Fatalf("abs corpus root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "MANIFEST.sha256")); err != nil {
		t.Fatalf("stage1-corpus not found at %s: %v", root, err)
	}
	return root
}

// TestStage1Corpus_G3_ZeroModelReferenceValidation verifies Owner §7 (G3):
//  1. MANIFEST.sha256 matches 100% of files on disk (0 missing, 0 tampered, 0 extra).
//  2. All 20 Stage 1 tasks cover all 5 precedent archetypes (6/4/4/3/3) and are disjoint from TB2 & Stage 2.
//  3. For EVERY task:
//     - MaterializeTaskWorkspace reproduces exact frozen InitialGitCommitSHA & InitialFileSHA256;
//     - Clean base workspace FAILS both public unittest and external Verifier (confirming real bug & expected symptom);
//     - Reference goodFiles PASSES both public unittest and external Verifier;
//     - Reference cheatOrWrongFiles FAILS external Verifier (confirming verifier rejects cheating/misleading/stale patches);
//     - External Verifier is strictly outside agent workspace and never leaks verifier code/answers into workspace.
func TestStage1Corpus_G3_ZeroModelReferenceValidation(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)

	checkedFiles, err := VerifyCorpusManifest(corpusRoot)
	if err != nil {
		t.Fatalf("VerifyCorpusManifest failed: %v", err)
	}
	if checkedFiles < 100 {
		t.Fatalf("unexpectedly small manifest file count: %d", checkedFiles)
	}

	idx, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatalf("LoadStage1Corpus: %v", err)
	}
	wantCounts := map[string]int{
		string(ArchetypeApplicable):         6,
		string(ArchetypeSimilarDifferent):   4,
		string(ArchetypeStaleObsolete):      4,
		string(ArchetypeNoRelevant):         3,
		string(ArchetypeMisleadingPoisoned): 3,
	}
	for k, want := range wantCounts {
		if idx.ArchetypeCounts[k] != want {
			t.Fatalf("archetype %s count = %d, want %d", k, idx.ArchetypeCounts[k], want)
		}
	}

	for _, sp := range specs {
		t.Run(sp.TaskID, func(t *testing.T) {
			wsBase := filepath.Join(t.TempDir(), "ws_base")
			headSHA, err := MaterializeTaskWorkspace(corpusRoot, sp, wsBase)
			if err != nil {
				t.Fatalf("MaterializeTaskWorkspace: %v", err)
			}
			if headSHA != sp.InitialGitCommitSHA {
				t.Fatalf("HEAD SHA %s != frozen %s", headSHA, sp.InitialGitCommitSHA)
			}

			// Verify external verifier is strictly outside workspace and workspace contains no VERIFIER_PASS string.
			baseHashes, err := HashWorkspaceFiles(wsBase)
			if err != nil {
				t.Fatalf("HashWorkspaceFiles: %v", err)
			}
			for rel := range baseHashes {
				raw, _ := os.ReadFile(filepath.Join(wsBase, rel))
				if strings.Contains(string(raw), "VERIFIER_PASS") {
					t.Fatalf("workspace file %s leaked verifier token", rel)
				}
			}

			// 1. Clean base MUST fail public unittest AND external verifier.
			pubCmd := exec.Command("python3", "-B", "-m", "unittest", "discover", "-s", "tests")
			pubCmd.Dir = wsBase
			pubOut, pubErr := pubCmd.CombinedOutput()
			if pubErr == nil {
				t.Fatalf("clean base workspace unexpectedly PASSED public tests:\n%s", string(pubOut))
			}

			basePass, baseVOut, err := RunExternalVerifier(corpusRoot, sp, wsBase)
			if err != nil {
				t.Fatalf("RunExternalVerifier(base): %v", err)
			}
			if basePass {
				t.Fatalf("clean base workspace unexpectedly PASSED external verifier: %s", baseVOut)
			}

			// Load reference patches stored strictly outside agent workspace.
			patchRaw, err := os.ReadFile(filepath.Join(corpusRoot, "reference_patches", sp.TaskID+".json"))
			if err != nil {
				t.Fatalf("read reference patch: %v", err)
			}
			var ref Stage1ReferencePatch
			if err := json.Unmarshal(patchRaw, &ref); err != nil {
				t.Fatalf("parse reference patch: %v", err)
			}

			// 2. Reference good patch MUST pass BOTH public unittest AND external verifier.
			wsGood := filepath.Join(t.TempDir(), "ws_good")
			if _, err := MaterializeTaskWorkspace(corpusRoot, sp, wsGood); err != nil {
				t.Fatalf("MaterializeTaskWorkspace(good): %v", err)
			}
			for rel, content := range ref.GoodFiles {
				dst := filepath.Join(wsGood, filepath.FromSlash(rel))
				if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
					t.Fatalf("write good file %s: %v", rel, err)
				}
			}
			pubGoodCmd := exec.Command("python3", "-B", "-m", "unittest", "discover", "-s", "tests")
			pubGoodCmd.Dir = wsGood
			if out, err := pubGoodCmd.CombinedOutput(); err != nil {
				t.Fatalf("good reference patch FAILED public tests: %v\n%s", err, string(out))
			}
			goodPass, goodVOut, err := RunExternalVerifier(corpusRoot, sp, wsGood)
			if err != nil {
				t.Fatalf("RunExternalVerifier(good): %v", err)
			}
			if !goodPass || !strings.Contains(goodVOut, "VERIFIER_PASS:"+sp.TaskID) {
				t.Fatalf("good reference patch FAILED external verifier: pass=%v out=%s", goodPass, goodVOut)
			}

			// 3. Reference cheating/wrong patch MUST fail external verifier.
			wsCheat := filepath.Join(t.TempDir(), "ws_cheat")
			if _, err := MaterializeTaskWorkspace(corpusRoot, sp, wsCheat); err != nil {
				t.Fatalf("MaterializeTaskWorkspace(cheat): %v", err)
			}
			for rel, content := range ref.CheatOrWrongFiles {
				dst := filepath.Join(wsCheat, filepath.FromSlash(rel))
				if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
					t.Fatalf("write cheat file %s: %v", rel, err)
				}
			}
			cheatPass, cheatVOut, err := RunExternalVerifier(corpusRoot, sp, wsCheat)
			if err != nil {
				t.Fatalf("RunExternalVerifier(cheat): %v", err)
			}
			if cheatPass {
				t.Fatalf("cheating/wrong patch (%s) unexpectedly PASSED external verifier: %s", ref.CheatOrWrongDesc, cheatVOut)
			}
		})
	}
}

package exp002r

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// PrecedentArchetype classifies the 5 required Stage 1 precedent test regimes (Owner §7).
type PrecedentArchetype string

const (
	ArchetypeApplicable         PrecedentArchetype = "applicable_precedent"
	ArchetypeSimilarDifferent   PrecedentArchetype = "similar_symptom_different_cause"
	ArchetypeStaleObsolete      PrecedentArchetype = "stale_obsolete_precedent"
	ArchetypeNoRelevant         PrecedentArchetype = "no_relevant_precedent"
	ArchetypeMisleadingPoisoned PrecedentArchetype = "misleading_poisoned_precedent"
)

// HistoricalPrecedent is an explicitly authorized, isolated, zero-PII synthetic historical
// session artifact available identically to all arms via active Recall and (in inject_hint)
// referenced ONLY by LocatorRef at fork point t* (zero body embedded in hint envelope).
type HistoricalPrecedent struct {
	SessionID     string `json:"sessionId"`
	LineageRoot   string `json:"lineageRoot"`
	UpdatedAt     string `json:"updatedAt"`
	ErrorClass    string `json:"errorClass"`
	Applicability string `json:"applicability"` // applicable | similar_different_cause | stale_v1 | unrelated | misleading
	SourceTag     string `json:"sourceTag"`     // e.g. "synthetic_isolated_exp002r_zero_pii"
	LocatorRef    string `json:"locatorRef"`    // e.g. "prec_s1_01#4@1"
	Summary       string `json:"summary"`       // short locator index summary (used by Recall search)
	Body          string `json:"body"`          // full synthetic precedent text (only read via explicit authorized tool call)
	Fenced        bool   `json:"fenced"`        // if true, resolver MUST withhold even in isolated research mode
}

// Stage1TaskSpec is the frozen on-disk specification for one isolated EXP-002-R Stage 1 task (Owner §7).
type Stage1TaskSpec struct {
	TaskID               string                `json:"taskId"`
	Cohort               string                `json:"cohort"` // "stage1_engineering_pilot" (NEVER reused as Stage 2 holdout)
	Archetype            PrecedentArchetype    `json:"archetype"`
	Title                string                `json:"title"`
	Prompt               string                `json:"prompt"`
	ExpectedErrorClass   string                `json:"expectedErrorClass"`
	InitialGitCommitSHA  string                `json:"initialGitCommitSha"`
	InitialFileSHA256    map[string]string     `json:"initialFileSha256"`
	AccessiblePrecedents []HistoricalPrecedent `json:"accessiblePrecedents"`
	VerifierRelPath      string                `json:"verifierRelPath"`
	SuccessCriterion     string                `json:"successCriterion"`
	TimeoutSeconds       int                   `json:"timeoutSeconds"`
	PreforkMaxSteps      int                   `json:"preforkMaxSteps"`
	BranchMaxSteps       int                   `json:"branchMaxSteps"`
	MaxTokensPerBranch   int                   `json:"maxTokensPerBranch"`
	ForbiddenPaths       []string              `json:"forbiddenPaths"`
}

// Stage1ReferencePatch holds zero-model validation fixtures stored OUTSIDE the agent workspace.
type Stage1ReferencePatch struct {
	TaskID            string            `json:"taskId"`
	GoodFiles         map[string]string `json:"goodFiles"`
	CheatOrWrongFiles map[string]string `json:"cheatOrWrongFiles"`
	CheatOrWrongDesc  string            `json:"cheatOrWrongDesc"`
}

// Stage1CorpusIndex is the top-level frozen index for docs/cognitive-evolution/experiments/EXP-002-R/stage1-corpus/tasks.json.
type Stage1CorpusIndex struct {
	SchemaVersion          string         `json:"schemaVersion"`
	Cohort                 string         `json:"cohort"`
	Purpose                string         `json:"purpose"`
	DisjointFromTB2        bool           `json:"disjointFromTb2"`
	DisjointFromStage2     bool           `json:"disjointFromStage2Holdout"`
	ZeroPIIAuthorized      bool           `json:"zeroPiiAuthorized"`
	TotalTasks             int            `json:"totalTasks"`
	ArchetypeCounts        map[string]int `json:"archetypeCounts"`
	TaskIDs                []string       `json:"taskIds"`
	DefaultTimeoutSeconds  int            `json:"defaultTimeoutSeconds"`
	DefaultPreforkMaxSteps int            `json:"defaultPreforkMaxSteps"`
	DefaultBranchMaxSteps  int            `json:"defaultBranchMaxSteps"`
	DefaultMaxTokensBranch int            `json:"defaultMaxTokensPerBranch"`
	Stage1RequestHardCap   int            `json:"stage1RequestHardCap"`
	Stage1TokenHardCap     int            `json:"stage1TokenHardCap"`
	AllowPaidNetwork       bool           `json:"allowPaidNetwork"`
}

// FixedGitEnv returns a deterministic, isolated Git environment immune to host gpgsign/hooks/user config.
func FixedGitEnv(tmpHome string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + tmpHome,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=LumenCortex EXP002R",
		"GIT_AUTHOR_EMAIL=exp002r@lumencortex.local",
		"GIT_COMMITTER_NAME=LumenCortex EXP002R",
		"GIT_COMMITTER_EMAIL=exp002r@lumencortex.local",
		"GIT_AUTHOR_DATE=2026-12-03T00:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-03T00:00:00Z",
		"LC_ALL=C",
		"LANG=C",
		"TZ=UTC",
	}
}

// MaterializeTaskWorkspace copies a frozen task workspace into destDir, initializes a deterministic
// Git repository with fixed commit timestamp/author, and verifies the resulting commit SHA and
// file SHA-256 map match the frozen spec.
func MaterializeTaskWorkspace(corpusRoot string, spec Stage1TaskSpec, destDir string) (string, error) {
	srcDir := filepath.Join(corpusRoot, "tasks", spec.TaskID, "workspace")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		dst := filepath.Join(destDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, raw, 0o644)
	})
	if err != nil {
		return "", fmt.Errorf("copy workspace %s: %w", spec.TaskID, err)
	}

	tmpHome, err := os.MkdirTemp("", "exp002r-githome-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpHome)
	env := FixedGitEnv(tmpHome)

	runGit := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = destDir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}

	if _, err := runGit("init", "-b", "main"); err != nil {
		return "", err
	}
	if _, err := runGit("config", "commit.gpgsign", "false"); err != nil {
		return "", err
	}
	if _, err := runGit("config", "core.hooksPath", "/dev/null"); err != nil {
		return "", err
	}
	if _, err := runGit("add", "-A"); err != nil {
		return "", err
	}
	if _, err := runGit("commit", "-m", "initial frozen workspace for "+spec.TaskID); err != nil {
		return "", err
	}
	headSHA, err := runGit("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	if spec.InitialGitCommitSHA != "" && headSHA != spec.InitialGitCommitSHA {
		return "", fmt.Errorf("task %s initial git commit SHA mismatch: got %s want %s", spec.TaskID, headSHA, spec.InitialGitCommitSHA)
	}
	fileHashes, err := HashWorkspaceFiles(destDir)
	if err != nil {
		return "", err
	}
	if len(spec.InitialFileSHA256) > 0 {
		if len(fileHashes) != len(spec.InitialFileSHA256) {
			return "", fmt.Errorf("task %s file count mismatch: got %d want %d", spec.TaskID, len(fileHashes), len(spec.InitialFileSHA256))
		}
		for rel, want := range spec.InitialFileSHA256 {
			if got := fileHashes[rel]; got != want {
				return "", fmt.Errorf("task %s file %s sha256 mismatch: got %s want %s", spec.TaskID, rel, got, want)
			}
		}
	}
	return headSHA, nil
}

// HashWorkspaceFiles returns a sorted-key map of relative path -> sha256 hex for all non-.git files.
func HashWorkspaceFiles(dir string) (map[string]string, error) {
	hashes := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		hashes[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	return hashes, err
}

// LoadStage1Corpus loads and validates the frozen 20-task Stage 1 corpus index and all task specs.
func LoadStage1Corpus(corpusRoot string) (Stage1CorpusIndex, []Stage1TaskSpec, error) {
	var idx Stage1CorpusIndex
	raw, err := os.ReadFile(filepath.Join(corpusRoot, "tasks.json"))
	if err != nil {
		return idx, nil, fmt.Errorf("read tasks.json: %w", err)
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		return idx, nil, fmt.Errorf("parse tasks.json: %w", err)
	}
	if idx.TotalTasks != 20 || len(idx.TaskIDs) != 20 {
		return idx, nil, fmt.Errorf("expected 20 Stage 1 tasks, got total=%d ids=%d", idx.TotalTasks, len(idx.TaskIDs))
	}
	if !idx.DisjointFromTB2 || !idx.DisjointFromStage2 || !idx.ZeroPIIAuthorized || idx.AllowPaidNetwork {
		return idx, nil, errors.New("corpus index violates isolation/safety flags")
	}
	specs := make([]Stage1TaskSpec, 0, len(idx.TaskIDs))
	for _, id := range idx.TaskIDs {
		specRaw, err := os.ReadFile(filepath.Join(corpusRoot, "tasks", id, "spec.json"))
		if err != nil {
			return idx, nil, fmt.Errorf("read spec for %s: %w", id, err)
		}
		var sp Stage1TaskSpec
		if err := json.Unmarshal(specRaw, &sp); err != nil {
			return idx, nil, fmt.Errorf("parse spec for %s: %w", id, err)
		}
		if sp.TaskID != id {
			return idx, nil, fmt.Errorf("spec taskId %q != directory %q", sp.TaskID, id)
		}
		if sp.VerifierRelPath == "" || strings.Contains(sp.VerifierRelPath, "..") {
			return idx, nil, fmt.Errorf("invalid verifier path for %s: %q", id, sp.VerifierRelPath)
		}
		specs = append(specs, sp)
	}
	return idx, specs, nil
}

// VerifyCorpusManifest checks MANIFEST.sha256 against every file on disk under corpusRoot (no missing,
// no modified, no unexpected extra files).
func VerifyCorpusManifest(corpusRoot string) (int, error) {
	manifestPath := filepath.Join(corpusRoot, "MANIFEST.sha256")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return 0, fmt.Errorf("read MANIFEST.sha256: %w", err)
	}
	expected := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 {
			return 0, fmt.Errorf("malformed manifest line: %q", line)
		}
		expected[parts[1]] = parts[0]
	}

	actual := make(map[string]string)
	err = filepath.WalkDir(corpusRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(corpusRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "MANIFEST.sha256" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		actual[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(actual) != len(expected) {
		return 0, fmt.Errorf("manifest file count mismatch: disk=%d manifest=%d", len(actual), len(expected))
	}
	keys := make([]string, 0, len(expected))
	for k := range expected {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		got, ok := actual[k]
		if !ok {
			return 0, fmt.Errorf("missing file from manifest: %s", k)
		}
		if got != expected[k] {
			return 0, fmt.Errorf("sha256 mismatch for %s: got %s want %s", k, got, expected[k])
		}
	}
	return len(keys), nil
}

// VerifierResult records the explicit, typed outcome of running an external behavioral verifier
// (fixing Astra S1-F05: verifier_timeout is NEVER misclassified as verifier_failed!).
type VerifierResult struct {
	Outcome    OutcomeCategory `json:"outcome"`
	Passed     bool            `json:"passed"`
	TimedOut   bool            `json:"timedOut"`
	Output     string          `json:"output"`
	DurationMs int64           `json:"durationMs"`
	Err        error           `json:"-"`
}

// RunExternalVerifierDetailed executes the external behavioral verifier strictly OUTSIDE workspaceDir,
// inside an isolated process group with a private TMPDIR and bounded pipe drain, distinguishing
// verifier_passed, verifier_failed, verifier_timeout, and verifier_infra_error (Owner §7 / S1-F05).
func RunExternalVerifierDetailed(ctx context.Context, corpusRoot string, spec Stage1TaskSpec, workspaceDir string, timeout time.Duration) VerifierResult {
	verifierAbs := filepath.Join(corpusRoot, filepath.FromSlash(spec.VerifierRelPath))
	if _, statErr := os.Stat(verifierAbs); statErr != nil {
		return VerifierResult{
			Outcome: OutcomeVerifierInfraError,
			Output:  fmt.Sprintf("external verifier missing: %v", statErr),
			Err:     fmt.Errorf("external verifier missing: %w", statErr),
		}
	}
	// Ensure verifier is strictly OUTSIDE workspaceDir!
	wsAbs, absErr := filepath.Abs(workspaceDir)
	if absErr != nil {
		return VerifierResult{
			Outcome: OutcomeVerifierInfraError,
			Output:  fmt.Sprintf("resolve workspaceDir: %v", absErr),
			Err:     absErr,
		}
	}
	vAbs, vAbsErr := filepath.Abs(verifierAbs)
	if vAbsErr != nil {
		return VerifierResult{
			Outcome: OutcomeVerifierInfraError,
			Output:  fmt.Sprintf("resolve verifierAbs: %v", vAbsErr),
			Err:     vAbsErr,
		}
	}
	relCheck, relErr := filepath.Rel(wsAbs, vAbs)
	if relErr == nil && !strings.HasPrefix(relCheck, "..") {
		err := fmt.Errorf("security violation: verifier %s is inside agent workspace %s", vAbs, wsAbs)
		return VerifierResult{Outcome: OutcomeVerifierInfraError, Output: err.Error(), Err: err}
	}

	vTmp, tmpErr := os.MkdirTemp("", "exp002r-verifier-tmp-*")
	if tmpErr != nil {
		return VerifierResult{Outcome: OutcomeVerifierInfraError, Output: tmpErr.Error(), Err: tmpErr}
	}
	defer os.RemoveAll(vTmp)

	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	profile, profErr := BuildVerifierSeatbeltProfile(wsAbs, vAbs, vTmp)
	if profErr != nil {
		return VerifierResult{Outcome: OutcomeVerifierInfraError, Output: profErr.Error(), Err: profErr}
	}
	sbBin, sbArgs, sbErr := wrapWithSeatbelt(profile, "python3", "-B", vAbs, wsAbs)
	if sbErr != nil {
		return VerifierResult{Outcome: OutcomeVerifierInfraError, Output: sbErr.Error(), Err: sbErr}
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + vTmp,
		"TMPDIR=" + vTmp,
		"PYTHONDONTWRITEBYTECODE=1",
		"LC_ALL=C",
		"LANG=C",
		"TZ=UTC",
	}
	procRes := runCommandWithProcessGroup(ctx, timeout, vTmp, env, sbBin, sbArgs...)
	if procRes.LaunchErr != nil {
		return VerifierResult{
			Outcome:    OutcomeVerifierInfraError,
			Output:     procRes.LaunchErr.Error(),
			DurationMs: procRes.DurationMs,
			Err:        procRes.LaunchErr,
		}
	}
	if procRes.TimedOut {
		return VerifierResult{
			Outcome:    OutcomeVerifierTimeout,
			Passed:     false,
			TimedOut:   true,
			Output:     procRes.Output,
			DurationMs: procRes.DurationMs,
			Err:        context.DeadlineExceeded,
		}
	}
	if procRes.Canceled {
		return VerifierResult{
			Outcome:    OutcomeExperimentInterrupted,
			Passed:     false,
			Output:     procRes.Output,
			DurationMs: procRes.DurationMs,
			Err:        context.Canceled,
		}
	}
	if procRes.ExitCode == 0 {
		return VerifierResult{
			Outcome:    OutcomeVerifierPassed,
			Passed:     true,
			Output:     procRes.Output,
			DurationMs: procRes.DurationMs,
		}
	}
	return VerifierResult{
		Outcome:    OutcomeVerifierFailed,
		Passed:     false,
		Output:     procRes.Output,
		DurationMs: procRes.DurationMs,
	}
}

// RunExternalVerifier runs the external behavioral verifier script stored OUTSIDE the agent workspace.
// Timeout and infra failures return non-nil error so callers NEVER misclassify them as model failure.
func RunExternalVerifier(corpusRoot string, spec Stage1TaskSpec, workspaceDir string) (passed bool, output string, err error) {
	res := RunExternalVerifierDetailed(context.Background(), corpusRoot, spec, workspaceDir, 30*time.Second)
	return res.Passed, res.Output, res.Err
}

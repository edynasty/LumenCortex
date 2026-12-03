package exp002r

import (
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
)

// ObservableMessage represents one strictly observable conversation turn frozen at fork point t*.
// HARD INVARIANT (Owner §5): NEVER contains hidden model reasoning / chain-of-thought / private scratchpads.
type ObservableMessage struct {
	Seq        int    `json:"seq"`
	Role       string `json:"role"`             // system | user | assistant | tool
	Origin     string `json:"origin,omitempty"` // "" | "cognitive_hint"
	Content    string `json:"content"`
	ToolName   string `json:"toolName,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
}

// FrozenFile captures exact file bytes, POSIX permission bits, and SHA-256 for snapshot binding (ADM-18).
type FrozenFile struct {
	RelPath string      `json:"relPath"`
	Mode    os.FileMode `json:"mode"`
	SHA256  string      `json:"sha256"`
	Content []byte      `json:"content"`
}

// FrozenGitState binds HEAD commit, index tree, working tree status, and git repo snapshot.
type FrozenGitState struct {
	HeadCommitSHA string `json:"headCommitSha"`
	IndexTreeSHA  string `json:"indexTreeSha"`
	StatusOutput  string `json:"statusOutput"`
	Branch        string `json:"branch"`
}

// TaskRuntimeState captures observable task progress up to fork point t*.
type TaskRuntimeState struct {
	TaskID          string   `json:"taskId"`
	PreforkSteps    int      `json:"preforkSteps"`
	LastErrorClass  string   `json:"lastErrorClass"`
	TrailingFailure bool     `json:"trailingFailure"`
	MutatedFiles    []string `json:"mutatedFiles,omitempty"`
}

// ModelConfig captures identical model & reasoning settings shared across all arms (Owner §6).
type ModelConfig struct {
	Model           string  `json:"model"`
	Temperature     float64 `json:"temperature"`
	ThinkingEffort  string  `json:"thinkingEffort"`
	MaxOutputTokens int     `json:"maxOutputTokens"`
}

// ToolConfig captures identical tool availability & sandbox rules shared across all arms (Owner §6).
type ToolConfig struct {
	EnabledTools   []string `json:"enabledTools"`
	ForbiddenPaths []string `json:"forbiddenPaths"`
}

// BranchBudgetAllocation captures identical per-arm request & token budgets granted at fork point t*.
type BranchBudgetAllocation struct {
	MaxStepsPerBranch  int   `json:"maxStepsPerBranch"`
	MaxTokensPerBranch int64 `json:"maxTokensPerBranch"`
	TimeoutSeconds     int   `json:"timeoutSeconds"`
}

// ExternalStatePolicy explicitly declares forbidden / non-replicable external state boundaries (Owner §5).
type ExternalStatePolicy struct {
	ExternalNetworkForbidden     bool     `json:"externalNetworkForbidden"`
	HostClockNormalizedUTC       bool     `json:"hostClockNormalizedUtc"`
	SharedMutableCachesForbidden bool     `json:"sharedMutableCachesForbidden"`
	HiddenReasoningExcluded      bool     `json:"hiddenReasoningExcluded"`
	NonReplicableLimitations     []string `json:"nonReplicableLimitations"`
}

// ForkSnapshot is the complete frozen observable state captured at fork point t* and cloned into
// physically isolated arm workspaces (Owner §5 / ADM-06 / ADM-18).
type ForkSnapshot struct {
	TaskID                   string                 `json:"taskId"`
	ForkTriggerReason        string                 `json:"forkTriggerReason"`
	MatchedPrecedentLocator  string                 `json:"matchedPrecedentLocator,omitempty"`
	MatchedPrecedentSession  string                 `json:"matchedPrecedentSession,omitempty"`
	MatchedPrecedentErrorCls string                 `json:"matchedPrecedentErrorClass,omitempty"`
	Files                    []FrozenFile           `json:"files"`
	Git                      FrozenGitState         `json:"git"`
	ObservableSession        []ObservableMessage    `json:"observableSession"`
	TaskState                TaskRuntimeState       `json:"taskState"`
	Tools                    ToolConfig             `json:"tools"`
	Model                    ModelConfig            `json:"model"`
	SystemPrompt             string                 `json:"systemPrompt"`
	SystemPromptSHA256       string                 `json:"systemPromptSha256"`
	AccessiblePrecedents     []HistoricalPrecedent  `json:"accessiblePrecedents"`
	BranchBudget             BranchBudgetAllocation `json:"branchBudget"`
	EnvWhitelist             map[string]string      `json:"envWhitelist"`
	RandomSeed               int64                  `json:"randomSeed"`
	ArmOrder                 []string               `json:"armOrder"`
	ExternalState            ExternalStatePolicy    `json:"externalState"`
	PreForkWorkspaceHash     string                 `json:"preForkWorkspaceHash"`
	PreForkConvPrefixHash    string                 `json:"preForkConvPrefixHash"`
	PreForkFullSnapshotHash  string                 `json:"preForkFullSnapshotHash"`

	// sourceGitDir keeps an immutable copy of the .git directory at fork time so restored arms
	// inherit exact git history & index without sharing mutable objects.
	sourceGitDir string
}

// CaptureForkSnapshot freezes the full observable state of a workspace + session at fork point t*.
func CaptureForkSnapshot(
	taskID string,
	workspaceDir string,
	gitSnapshotBackupDir string,
	messages []ObservableMessage,
	taskState TaskRuntimeState,
	tools ToolConfig,
	model ModelConfig,
	systemPrompt string,
	precedents []HistoricalPrecedent,
	branchBudget BranchBudgetAllocation,
	envWhitelist map[string]string,
	seed int64,
	armOrder []string,
	triggerReason string,
	matchedPrec *HistoricalPrecedent,
) (ForkSnapshot, error) {
	// Validate zero hidden reasoning contamination in observable session messages.
	for _, m := range messages {
		lower := strings.ToLower(m.Role)
		if lower == "reasoning" || lower == "thought" || strings.Contains(lower, "hidden") {
			return ForkSnapshot{}, fmt.Errorf("forbidden hidden reasoning role %q in ForkSnapshot", m.Role)
		}
	}

	// Capture every non-.git file with exact POSIX permissions and bytes.
	var files []FrozenFile
	err := filepath.WalkDir(workspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(workspaceDir, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		files = append(files, FrozenFile{
			RelPath: filepath.ToSlash(rel),
			Mode:    info.Mode().Perm(),
			SHA256:  hex.EncodeToString(sum[:]),
			Content: raw,
		})
		return nil
	})
	if err != nil {
		return ForkSnapshot{}, fmt.Errorf("walk workspace: %w", err)
	}
	slices.SortFunc(files, func(a, b FrozenFile) int { return strings.Compare(a.RelPath, b.RelPath) })

	// Capture exact Git state (HEAD, index tree, porcelain status, branch).
	tmpHome, err := os.MkdirTemp("", "exp002r-snap-home-*")
	if err != nil {
		return ForkSnapshot{}, err
	}
	defer os.RemoveAll(tmpHome)
	env := FixedGitEnv(tmpHome)
	runGit := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = workspaceDir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}
	headSHA, err := runGit("rev-parse", "HEAD")
	if err != nil {
		return ForkSnapshot{}, err
	}
	treeSHA, err := runGit("write-tree")
	if err != nil {
		return ForkSnapshot{}, err
	}
	branch, err := runGit("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ForkSnapshot{}, err
	}
	statusOut, err := runGit("status", "--porcelain")
	if err != nil {
		return ForkSnapshot{}, err
	}

	// Copy .git directory into immutable backup dir so each restored arm gets a clean independent clone.
	if err := copyDirRecursive(filepath.Join(workspaceDir, ".git"), gitSnapshotBackupDir); err != nil {
		return ForkSnapshot{}, fmt.Errorf("backup .git dir: %w", err)
	}

	// Compute deterministic cryptographic hashes binding files+modes, git, and conversation prefix.
	wsHasher := sha256.New()
	for _, f := range files {
		fmt.Fprintf(wsHasher, "%s|%04o|%s\n", f.RelPath, f.Mode, f.SHA256)
	}
	wsHash := hex.EncodeToString(wsHasher.Sum(nil))

	convJSON, err := json.Marshal(messages)
	if err != nil {
		return ForkSnapshot{}, err
	}
	convSum := sha256.Sum256(convJSON)
	convHash := hex.EncodeToString(convSum[:])

	sysSum := sha256.Sum256([]byte(systemPrompt))
	sysHash := hex.EncodeToString(sysSum[:])

	envCopy := make(map[string]string, len(envWhitelist))
	for k, v := range envWhitelist {
		envCopy[k] = v
	}
	precCopy := slices.Clone(precedents)
	msgCopy := slices.Clone(messages)
	armCopy := slices.Clone(armOrder)
	toolsCopy := ToolConfig{
		EnabledTools:   slices.Clone(tools.EnabledTools),
		ForbiddenPaths: slices.Clone(tools.ForbiddenPaths),
	}
	tsCopy := taskState
	tsCopy.MutatedFiles = slices.Clone(taskState.MutatedFiles)

	snap := ForkSnapshot{
		TaskID:            taskID,
		ForkTriggerReason: triggerReason,
		Files:             files,
		Git: FrozenGitState{
			HeadCommitSHA: headSHA,
			IndexTreeSHA:  treeSHA,
			StatusOutput:  statusOut,
			Branch:        branch,
		},
		ObservableSession:    msgCopy,
		TaskState:            tsCopy,
		Tools:                toolsCopy,
		Model:                model,
		SystemPrompt:         systemPrompt,
		SystemPromptSHA256:   sysHash,
		AccessiblePrecedents: precCopy,
		BranchBudget:         branchBudget,
		EnvWhitelist:         envCopy,
		RandomSeed:           seed,
		ArmOrder:             armCopy,
		ExternalState: ExternalStatePolicy{
			ExternalNetworkForbidden:     true,
			HostClockNormalizedUTC:       true,
			SharedMutableCachesForbidden: true,
			HiddenReasoningExcluded:      true,
			NonReplicableLimitations: []string{
				"Provider server-side KV cache warming and upstream scheduling jitter cannot be frozen locally; mitigated via per-fork randomized arm ordering.",
				"OS wall-clock scheduling latency varies across runs; functional correctness relies solely on deterministic external Verifiers.",
			},
		},
		PreForkWorkspaceHash:  wsHash,
		PreForkConvPrefixHash: convHash,
		sourceGitDir:          gitSnapshotBackupDir,
	}
	if matchedPrec != nil {
		snap.MatchedPrecedentLocator = matchedPrec.LocatorRef
		snap.MatchedPrecedentSession = matchedPrec.SessionID
		snap.MatchedPrecedentErrorCls = matchedPrec.ErrorClass
	}

	fullHasher := sha256.New()
	fmt.Fprintf(fullHasher, "ws=%s\ngit=%s|%s|%s\nconv=%s\nsys=%s\nmodel=%s|%s\nseed=%d\n",
		wsHash, headSHA, treeSHA, statusOut, convHash, sysHash, model.Model, model.ThinkingEffort, seed)
	snap.PreForkFullSnapshotHash = hex.EncodeToString(fullHasher.Sum(nil))

	return snap, nil
}

// RestoreForkSnapshotToArm materializes an isolated physical copy of snap into armWorkspaceDir,
// preserving exact file contents, POSIX permission bits, and Git history/index, and verifies
// restored workspace hash == snap.PreForkWorkspaceHash.
func RestoreForkSnapshotToArm(snap ForkSnapshot, armWorkspaceDir string) error {
	if snap.sourceGitDir == "" {
		return errors.New("snapshot missing sourceGitDir backup")
	}
	if err := os.MkdirAll(armWorkspaceDir, 0o755); err != nil {
		return err
	}
	if err := copyDirRecursive(snap.sourceGitDir, filepath.Join(armWorkspaceDir, ".git")); err != nil {
		return fmt.Errorf("restore .git: %w", err)
	}
	for _, f := range snap.Files {
		dst := filepath.Join(armWorkspaceDir, filepath.FromSlash(f.RelPath))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, f.Content, f.Mode); err != nil {
			return err
		}
		if err := os.Chmod(dst, f.Mode); err != nil {
			return err
		}
	}

	// Verify restored workspace hash matches frozen PreForkWorkspaceHash identically!
	wsHasher := sha256.New()
	var restored []FrozenFile
	err := filepath.WalkDir(armWorkspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(armWorkspaceDir, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		restored = append(restored, FrozenFile{
			RelPath: filepath.ToSlash(rel),
			Mode:    info.Mode().Perm(),
			SHA256:  hex.EncodeToString(sum[:]),
		})
		return nil
	})
	if err != nil {
		return err
	}
	slices.SortFunc(restored, func(a, b FrozenFile) int { return strings.Compare(a.RelPath, b.RelPath) })
	for _, f := range restored {
		fmt.Fprintf(wsHasher, "%s|%04o|%s\n", f.RelPath, f.Mode, f.SHA256)
	}
	gotHash := hex.EncodeToString(wsHasher.Sum(nil))
	if gotHash != snap.PreForkWorkspaceHash {
		return fmt.Errorf("restored arm workspace hash %s != frozen %s", gotHash, snap.PreForkWorkspaceHash)
	}
	return nil
}

func copyDirRecursive(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, raw, info.Mode().Perm())
	})
}

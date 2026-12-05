package exp002r

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/edynasty/LumenCortex/config"
)

// ErrUnsupportedSnapshotObject is returned fail-closed when a workspace contains symlinks,
// hardlinks (nlink > 1), FIFOs, sockets, or device nodes that cannot be faithfully cloned across arms.
var ErrUnsupportedSnapshotObject = errors.New("unsupported filesystem object in fork snapshot")

// ObservableMessage represents one strictly observable conversation turn frozen at fork point t*.
// HARD INVARIANT (Owner §4/§5): records public assistant.tool_calls (ID, name, args) and tool results,
// and NEVER contains hidden model reasoning / chain-of-thought / private scratchpads.
type ObservableMessage struct {
	Seq        int        `json:"seq"`
	Role       string     `json:"role"`             // system | user | assistant | tool
	Origin     string     `json:"origin,omitempty"` // "" | "cognitive_hint"
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"toolCalls,omitempty"`
	ToolName   string     `json:"toolName,omitempty"`
	ToolCallID string     `json:"toolCallId,omitempty"`
}

// FrozenFile captures exact file bytes, POSIX permission bits, and SHA-256 for snapshot binding (ADM-18).
type FrozenFile struct {
	RelPath string      `json:"relPath"`
	Mode    os.FileMode `json:"mode"`
	SHA256  string      `json:"sha256"`
	Content []byte      `json:"content"`
}

type FrozenDirectory struct {
	RelPath string      `json:"relPath"`
	Mode    os.FileMode `json:"mode"`
}

func workspaceIdentity(files []FrozenFile, dirs []FrozenDirectory) string {
	h := sha256.New()
	// Each path is byte-length-delimited; legal newlines and separators retain their identity.
	for _, d := range dirs {
		fmt.Fprintf(h, "d%d:%s:%04o;", len(d.RelPath), d.RelPath, d.Mode)
	}
	for _, f := range files {
		fmt.Fprintf(h, "f%d:%s:%04o:%s;", len(f.RelPath), f.RelPath, f.Mode, f.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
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

// ThinkingDisabled explicitly disables thinking ("thinking":{"type":"disabled"}).
// ThinkingEnabled explicitly enables thinking ("thinking":{"type":"enabled"})
// paired with a frozen ThinkingEffort (e.g. DeepSeek official default "high").
const (
	ThinkingDisabled = "disabled"
	ThinkingEnabled  = "enabled"
)

// ModelConfig captures identical model & reasoning settings shared across all arms (Owner §6).
// ThinkingEffort is omitted when thinking is disabled (keeping Gate A and Haiku JSON byte-identical)
// and frozen when thinking is enabled (e.g. "high" for DeepSeek Stage 1B).
// When TemperatureOmitted is true, no temperature field is sent on the wire and JSON output
// omits "temperature" in favor of "temperatureOmitted":true and
// "temperatureMode":"provider_default_omitted" so reports and snapshot hashes never claim 0.
type ModelConfig struct {
	Model              string  `json:"model"`
	Temperature        float64 `json:"temperature"`
	TemperatureOmitted bool    `json:"temperatureOmitted,omitempty"`
	Thinking           string  `json:"thinking"`
	ThinkingEffort     string  `json:"thinkingEffort,omitempty"`
	MaxOutputTokens    int     `json:"maxOutputTokens"`
}

func (m ModelConfig) MarshalJSON() ([]byte, error) {
	if m.TemperatureOmitted {
		return json.Marshal(struct {
			Model              string `json:"model"`
			TemperatureOmitted bool   `json:"temperatureOmitted"`
			TemperatureMode    string `json:"temperatureMode"`
			Thinking           string `json:"thinking"`
			ThinkingEffort     string `json:"thinkingEffort,omitempty"`
			MaxOutputTokens    int    `json:"maxOutputTokens"`
		}{
			Model:              m.Model,
			TemperatureOmitted: true,
			TemperatureMode:    "provider_default_omitted",
			Thinking:           m.Thinking,
			ThinkingEffort:     m.ThinkingEffort,
			MaxOutputTokens:    m.MaxOutputTokens,
		})
	}
	return json.Marshal(struct {
		Model           string  `json:"model"`
		Temperature     float64 `json:"temperature"`
		Thinking        string  `json:"thinking"`
		ThinkingEffort  string  `json:"thinkingEffort,omitempty"`
		MaxOutputTokens int     `json:"maxOutputTokens"`
	}{
		Model:           m.Model,
		Temperature:     m.Temperature,
		Thinking:        m.Thinking,
		ThinkingEffort:  m.ThinkingEffort,
		MaxOutputTokens: m.MaxOutputTokens,
	})
}

func (m *ModelConfig) UnmarshalJSON(data []byte) error {
	var raw struct {
		Model              string   `json:"model"`
		Temperature        *float64 `json:"temperature"`
		TemperatureOmitted bool     `json:"temperatureOmitted"`
		TemperatureMode    string   `json:"temperatureMode"`
		Thinking           string   `json:"thinking"`
		ThinkingEffort     string   `json:"thinkingEffort"`
		MaxOutputTokens    int      `json:"maxOutputTokens"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	omitted := raw.TemperatureOmitted || (raw.Temperature == nil && raw.TemperatureMode == "provider_default_omitted")
	if omitted && raw.Temperature != nil {
		return errors.New("contradictory modelConfig: temperature and temperatureOmitted both set")
	}
	if raw.Thinking == ThinkingDisabled && raw.ThinkingEffort != "" {
		return errors.New("contradictory modelConfig: thinkingEffort set with thinking disabled")
	}
	*m = ModelConfig{
		Model:              raw.Model,
		TemperatureOmitted: omitted,
		Thinking:           raw.Thinking,
		ThinkingEffort:     raw.ThinkingEffort,
		MaxOutputTokens:    raw.MaxOutputTokens,
	}
	if raw.Temperature != nil {
		m.Temperature = *raw.Temperature
	}
	return nil
}

// Stage1ModelConfig is the single frozen model configuration shared by all three
// arms of the Stage 1 engineering pilot. The provider preflight never uses it; it
// has its own explicit ProviderPreflightConfig.
func Stage1ModelConfig() ModelConfig {
	return ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}
}

// Stage1HaikuModelConfig is the frozen model configuration shared identically by
// pre-fork and all three arms for native Haiku Messages runs. Temperature is
// explicitly omitted (model default) to match Sub2API validateClaude55Request
// and the verified Haiku preflight wire contract.
func Stage1HaikuModelConfig() ModelConfig {
	return ModelConfig{Model: haikuPreflightModel, TemperatureOmitted: true, Thinking: ThinkingDisabled, MaxOutputTokens: haikuFixtureMaxOutput}
}

// Stage1DeepSeekModelConfig is the frozen thinking-enabled model configuration
// shared identically across all three arms for live DeepSeek Stage 1B runs
// (Owner Thinking-Enabled Cognitive Experiment decision: combo/deepseek-v4.1-flash,
// thinking=enabled, reasoning_effort=high, temperature omitted to match provider/OMP default).
func Stage1DeepSeekModelConfig() ModelConfig {
	return ModelConfig{
		Model:              deepseekPreflightModel,
		TemperatureOmitted: true,
		Thinking:           ThinkingEnabled,
		ThinkingEffort:     string(config.EffortHigh),
		MaxOutputTokens:    deepseekStage1MaxOutput,
	}
}

// stage1DeepSeekDisabledModelConfig preserves the legacy disabled-thinking
// model configuration exclusively for the offline disabled-thinking TLS fixture.
func stage1DeepSeekDisabledModelConfig() ModelConfig {
	return ModelConfig{
		Model:              deepseekPreflightModel,
		TemperatureOmitted: true,
		Thinking:           ThinkingDisabled,
		MaxOutputTokens:    deepseekDisabledFixtureMaxOutput,
	}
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

// ForkPointKind explicitly distinguishes Stage 1B harness-controlled baseline
// failure forks (t0) from original Stage 1 organic model-triggered prefork
// failures (t*).
const (
	ForkPointKindOrganicTStar      = "t_star_organic_prefork"
	ForkPointKindHarnessBaselineT0 = "t0_harness_baseline"
)

// BaselineReproductionRecord captures deterministic harness-controlled
// baseline failure reproduction evidence at t0.
type BaselineReproductionRecord struct {
	Command          string          `json:"command"`
	ExitCode         int             `json:"exitCode"`
	Disposition      ToolDisposition `json:"disposition"`
	OutputTruncated  bool            `json:"outputTruncated,omitempty"`
	OutputSHA256     string          `json:"outputSha256"`
	DiagnosticClass  string          `json:"diagnosticClass"`
	PreforkIsolated  bool            `json:"preforkPrecedentIsolated"`
}

// ForkSnapshot is the complete frozen observable state captured at fork point t* or t0 and cloned into
// physically isolated arm workspaces (Owner §5 / ADM-06 / ADM-18).
type ForkSnapshot struct {
	TaskID                       string                      `json:"taskId"`
	ForkPointKind                string                      `json:"forkPointKind,omitempty"`
	BaselineReproduction         *BaselineReproductionRecord `json:"baselineReproduction,omitempty"`
	ForkTriggerReason            string                      `json:"forkTriggerReason"`
	MatchedPrecedentLocator      string                 `json:"matchedPrecedentLocator,omitempty"`
	MatchedPrecedentSession      string                 `json:"matchedPrecedentSession,omitempty"`
	MatchedPrecedentErrorCls     string                 `json:"matchedPrecedentErrorClass,omitempty"`
	Files                        []FrozenFile           `json:"files"`
	Directories                  []FrozenDirectory      `json:"directories"`
	Git                          FrozenGitState         `json:"git"`
	ObservableSession            []ObservableMessage    `json:"observableSession"`
	TaskState                    TaskRuntimeState       `json:"taskState"`
	Tools                        ToolConfig             `json:"tools"`
	Model                        ModelConfig            `json:"model"`
	SystemPrompt                 string                 `json:"systemPrompt"`
	SystemPromptSHA256           string                 `json:"systemPromptSha256"`
	ToolSchemasSHA256            string                 `json:"toolSchemasSha256"`
	AccessiblePrecedents         []HistoricalPrecedent  `json:"accessiblePrecedents"`
	BranchBudget                 BranchBudgetAllocation `json:"branchBudget"`
	EnvWhitelist                 map[string]string      `json:"envWhitelist"`
	RandomSeed                   int64                  `json:"randomSeed"`
	ArmOrder                     []string               `json:"armOrder"`
	ExternalState                ExternalStatePolicy    `json:"externalState"`
	PreForkWorkspaceHash         string                 `json:"preForkWorkspaceHash"`
	PreForkConvPrefixHash        string                 `json:"preForkConvPrefixHash"`
	PreForkFullSnapshotHash      string                 `json:"preForkFullSnapshotHash"`
	CanonicalLogicalSnapshotHash string                 `json:"canonicalLogicalSnapshotHash"`
	EnvironmentFingerprint       string                 `json:"environmentFingerprint"`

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
	if err := validateCompleteObservableHistoryForModel(messages, tools.EnabledTools, model); err != nil {
		return ForkSnapshot{}, err
	}
	environment, err := frozenStageEnvironment()
	if err != nil {
		return ForkSnapshot{}, err
	}

	// Capture every non-.git file with exact POSIX permissions and bytes.
	// S1-F07: reject symlinks, hardlinks (nlink > 1), FIFOs, sockets, and devices fail-closed!
	var files []FrozenFile
	var dirs []FrozenDirectory
	err = filepath.WalkDir(workspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path == filepath.Join(workspaceDir, ".git") {
				return filepath.SkipDir
			}
			if path == workspaceDir {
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
			dirs = append(dirs, FrozenDirectory{filepath.ToSlash(rel), info.Mode().Perm()})
			return nil
		}
		rel, err := filepath.Rel(workspaceDir, path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %s", ErrUnsupportedSnapshotObject, filepath.ToSlash(rel))
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file %s (mode %s)", ErrUnsupportedSnapshotObject, filepath.ToSlash(rel), info.Mode())
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
			return fmt.Errorf("%w: hardlink %s (nlink=%d > 1)", ErrUnsupportedSnapshotObject, filepath.ToSlash(rel), st.Nlink)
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

	// Capture exact Git state (HEAD, index tree, porcelain status, branch) through a trusted
	// control view: host git never reads the agent-writable .git as configuration (SNAPSHOT-01).
	view, err := openGitControlView(workspaceDir)
	if err != nil {
		return ForkSnapshot{}, fmt.Errorf("open git control view: %w", err)
	}
	defer view.Close()
	headSHA, err := view.git("rev-parse", "HEAD")
	if err != nil {
		return ForkSnapshot{}, err
	}
	treeSHA, err := view.git("write-tree")
	if err != nil {
		return ForkSnapshot{}, err
	}
	branch, err := view.git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ForkSnapshot{}, err
	}
	statusOut, err := view.git("status", "--porcelain", "--ignore-submodules=all")
	if err != nil {
		return ForkSnapshot{}, err
	}

	// Copy .git directory into immutable backup dir so each restored arm gets a clean independent
	// clone; symlinks, hardlinks, special files and foreign control files fail closed (SNAPSHOT-02).
	if err := copyGitTree(filepath.Join(workspaceDir, ".git"), gitSnapshotBackupDir, gitVerbatimTarget); err != nil {
		return ForkSnapshot{}, fmt.Errorf("backup .git dir: %w", err)
	}

	// Compute deterministic cryptographic hashes binding files+modes, git, and conversation prefix.
	wsHash := workspaceIdentity(files, dirs)

	convJSON, err := json.Marshal(messages)
	if err != nil {
		return ForkSnapshot{}, err
	}
	convSum := sha256.Sum256(convJSON)
	convHash := hex.EncodeToString(convSum[:])

	sysSum := sha256.Sum256([]byte(systemPrompt))
	sysHash := hex.EncodeToString(sysSum[:])

	toolSchemaHash, err := computeToolSchemasSHA256(tools.EnabledTools)
	if err != nil {
		return ForkSnapshot{}, err
	}

	envCopy := make(map[string]string, len(envWhitelist))
	for k, v := range envWhitelist {
		envCopy[k] = v
	}
	precCopy := slices.Clone(precedents)
	// Deep-copy observable messages including ToolCalls slices.
	msgCopy := make([]ObservableMessage, len(messages))
	for i, m := range messages {
		msgCopy[i] = m
		if len(m.ToolCalls) > 0 {
			msgCopy[i].ToolCalls = slices.Clone(m.ToolCalls)
			for j := range msgCopy[i].ToolCalls {
				msgCopy[i].ToolCalls[j].Args = slices.Clone(m.ToolCalls[j].Args)
			}
		}
	}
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
		Directories:       dirs,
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
		ToolSchemasSHA256:    toolSchemaHash,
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
		PreForkWorkspaceHash:   wsHash,
		PreForkConvPrefixHash:  convHash,
		EnvironmentFingerprint: environment.Fingerprint,
		sourceGitDir:           gitSnapshotBackupDir,
	}
	if matchedPrec != nil {
		snap.MatchedPrecedentLocator = matchedPrec.LocatorRef
		snap.MatchedPrecedentSession = matchedPrec.SessionID
		snap.MatchedPrecedentErrorCls = matchedPrec.ErrorClass
	}

	fullHash, logicalHash, err := computeSnapshotHashes(snap)
	if err != nil {
		return ForkSnapshot{}, err
	}
	snap.PreForkFullSnapshotHash = fullHash
	snap.CanonicalLogicalSnapshotHash = logicalHash

	return snap, nil
}

func computeToolSchemasSHA256(enabledTools []string) (string, error) {
	raw, err := json.Marshal(StandardOpenAITools(enabledTools))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// computeSnapshotHashes computes both raw PreForkFullSnapshotHash and domain-separated
// CanonicalLogicalSnapshotHash over all execution-affecting inputs (including model-visible
// tool descriptions via ToolSchemasSHA256 and trusted EnvironmentFingerprint).
func computeSnapshotHashes(snap ForkSnapshot) (fullHash, logicalHash string, err error) {
	fullPayload, err := json.Marshal(struct {
		TaskID, Workspace, Conversation, SystemPrompt, ToolSchemas, Environment string
		Trigger, Locator, Session, Diagnostic                                   string
		Git                                                                     FrozenGitState
		Task                                                                    TaskRuntimeState
		Tools                                                                   ToolConfig
		Model                                                                   ModelConfig
		Precedents                                                              []HistoricalPrecedent
		Budget                                                                  BranchBudgetAllocation
		Env                                                                     map[string]string
		Seed                                                                    int64
		Arms                                                                    []string
		External                                                                ExternalStatePolicy
		ForkPointKind                                                           string                      `json:"ForkPointKind,omitempty"`
		Baseline                                                                *BaselineReproductionRecord `json:"Baseline,omitempty"`
	}{
		snap.TaskID, snap.PreForkWorkspaceHash, snap.PreForkConvPrefixHash, snap.SystemPromptSHA256,
		snap.ToolSchemasSHA256, snap.EnvironmentFingerprint,
		snap.ForkTriggerReason, snap.MatchedPrecedentLocator, snap.MatchedPrecedentSession, snap.MatchedPrecedentErrorCls,
		snap.Git, snap.TaskState, snap.Tools, snap.Model, snap.AccessiblePrecedents,
		snap.BranchBudget, snap.EnvWhitelist, snap.RandomSeed, snap.ArmOrder, snap.ExternalState,
		snap.ForkPointKind, snap.BaselineReproduction,
	})
	if err != nil {
		return "", "", err
	}
	fullSum := sha256.Sum256(fullPayload)
	logicalSum := sha256.Sum256(append([]byte("exp002r.logical.v3\x00"), fullSum[:]...))
	return hex.EncodeToString(fullSum[:]), hex.EncodeToString(logicalSum[:]), nil
}

// validateSnapshotForRestore enforces the RV-01 pre-restore contract BEFORE any directory creation,
// file write, or filesystem side effect:
//   - Trusted current runtime environment fingerprint match (never caller/snapshot supplied);
//   - Complete, valid observable tool-call turn history;
//   - Exact cryptographic binding between snapshot contents (files, dirs, conversation, system prompt,
//     model-visible tool schemas) and all frozen hashes.
func validateSnapshotForRestore(snap ForkSnapshot) error {
	if snap.sourceGitDir == "" {
		return errors.New("snapshot missing sourceGitDir backup")
	}
	currentEnv, err := frozenStageEnvironment()
	if err != nil {
		return fmt.Errorf("verify trusted runtime environment: %w", err)
	}
	if strings.TrimSpace(snap.EnvironmentFingerprint) == "" {
		return errors.New("snapshot missing environmentFingerprint; refusing restore")
	}
	if snap.EnvironmentFingerprint != currentEnv.Fingerprint {
		return fmt.Errorf("snapshot environmentFingerprint %s != current runtime %s; refusing restore",
			snap.EnvironmentFingerprint, currentEnv.Fingerprint)
	}
	if err := validateCompleteObservableHistoryForModel(snap.ObservableSession, snap.Tools.EnabledTools, snap.Model); err != nil {
		return fmt.Errorf("invalid observable history in snapshot: %w", err)
	}
	for _, d := range snap.Directories {
		if d.RelPath == "" || !filepath.IsLocal(filepath.FromSlash(d.RelPath)) {
			return fmt.Errorf("invalid snapshot directory path %q", d.RelPath)
		}
	}
	sortedFiles := slices.Clone(snap.Files)
	slices.SortFunc(sortedFiles, func(a, b FrozenFile) int { return strings.Compare(a.RelPath, b.RelPath) })
	for _, f := range sortedFiles {
		if f.RelPath == "" || !filepath.IsLocal(filepath.FromSlash(f.RelPath)) {
			return fmt.Errorf("invalid snapshot file path %q", f.RelPath)
		}
		sum := sha256.Sum256(f.Content)
		if got := hex.EncodeToString(sum[:]); got != f.SHA256 {
			return fmt.Errorf("snapshot file %s content hash mismatch: got %s want %s", f.RelPath, got, f.SHA256)
		}
	}
	if gotWS := workspaceIdentity(sortedFiles, snap.Directories); gotWS != snap.PreForkWorkspaceHash {
		return fmt.Errorf("snapshot workspace hash mismatch: got %s want %s", gotWS, snap.PreForkWorkspaceHash)
	}
	convJSON, err := json.Marshal(snap.ObservableSession)
	if err != nil {
		return fmt.Errorf("marshal snapshot conversation: %w", err)
	}
	convSum := sha256.Sum256(convJSON)
	if gotConv := hex.EncodeToString(convSum[:]); gotConv != snap.PreForkConvPrefixHash {
		return fmt.Errorf("snapshot conversation hash mismatch: got %s want %s", gotConv, snap.PreForkConvPrefixHash)
	}
	sysSum := sha256.Sum256([]byte(snap.SystemPrompt))
	if gotSys := hex.EncodeToString(sysSum[:]); gotSys != snap.SystemPromptSHA256 {
		return fmt.Errorf("snapshot systemPrompt hash mismatch: got %s want %s", gotSys, snap.SystemPromptSHA256)
	}
	toolSchemaHash, err := computeToolSchemasSHA256(snap.Tools.EnabledTools)
	if err != nil {
		return err
	}
	if snap.ToolSchemasSHA256 == "" || snap.ToolSchemasSHA256 != toolSchemaHash {
		return fmt.Errorf("snapshot toolSchemas hash mismatch: got %s want %s", snap.ToolSchemasSHA256, toolSchemaHash)
	}
	wantFull, wantLogical, err := computeSnapshotHashes(snap)
	if err != nil {
		return err
	}
	if snap.PreForkFullSnapshotHash == "" || snap.PreForkFullSnapshotHash != wantFull {
		return fmt.Errorf("snapshot full hash mismatch: got %s want %s", snap.PreForkFullSnapshotHash, wantFull)
	}
	if snap.CanonicalLogicalSnapshotHash == "" || snap.CanonicalLogicalSnapshotHash != wantLogical {
		return fmt.Errorf("snapshot canonical logical hash mismatch: got %s want %s", snap.CanonicalLogicalSnapshotHash, wantLogical)
	}
	return nil
}

// RestoreForkSnapshotToArm validates the full RV-01 restore contract BEFORE creating any directory
// or writing any file, then materializes an isolated physical copy of snap into armWorkspaceDir
// and verifies restored workspace hash & Git HEAD/index tree.
func RestoreForkSnapshotToArm(snap ForkSnapshot, armWorkspaceDir string) error {
	if err := validateSnapshotForRestore(snap); err != nil {
		return err
	}
	if err := os.MkdirAll(armWorkspaceDir, 0o755); err != nil {
		return err
	}
	if err := copyGitTree(snap.sourceGitDir, filepath.Join(armWorkspaceDir, ".git"), gitVerbatimTarget); err != nil {
		return fmt.Errorf("restore .git: %w", err)
	}
	for _, d := range snap.Directories {
		if err := os.MkdirAll(filepath.Join(armWorkspaceDir, filepath.FromSlash(d.RelPath)), 0o755); err != nil {
			return err
		}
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
	// Apply restrictive directory modes after writing all children.
	for i := len(snap.Directories) - 1; i >= 0; i-- {
		d := snap.Directories[i]
		if err := os.Chmod(filepath.Join(armWorkspaceDir, filepath.FromSlash(d.RelPath)), d.Mode); err != nil {
			return err
		}
	}

	// Verify restored workspace hash matches frozen PreForkWorkspaceHash identically!
	var restoredDirs []FrozenDirectory
	var restored []FrozenFile
	err := filepath.WalkDir(armWorkspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path == filepath.Join(armWorkspaceDir, ".git") {
				return filepath.SkipDir
			}
			if path == armWorkspaceDir {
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
			restoredDirs = append(restoredDirs, FrozenDirectory{filepath.ToSlash(rel), info.Mode().Perm()})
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
	gotHash := workspaceIdentity(restored, restoredDirs)
	if gotHash != snap.PreForkWorkspaceHash {
		return fmt.Errorf("restored arm workspace hash %s != frozen %s", gotHash, snap.PreForkWorkspaceHash)
	}
	// Verify restored Git HEAD and index tree SHA match frozen snapshot!
	gotHead, gotTree, err := queryGitHeadAndTree(armWorkspaceDir)
	if err != nil {
		return fmt.Errorf("verify restored git state: %w", err)
	}
	if gotHead != snap.Git.HeadCommitSHA {
		return fmt.Errorf("restored git HEAD %s != frozen %s", gotHead, snap.Git.HeadCommitSHA)
	}
	if gotTree != snap.Git.IndexTreeSHA {
		return fmt.Errorf("restored git index tree %s != frozen %s", gotTree, snap.Git.IndexTreeSHA)
	}
	return nil
}

// queryGitHeadAndTree reads HEAD and the index tree of an agent-writable workspace through a
// trusted control view (never the workspace's own Git configuration).
func queryGitHeadAndTree(dir string) (headSHA, treeSHA string, err error) {
	view, err := openGitControlView(dir)
	if err != nil {
		return "", "", err
	}
	defer view.Close()
	headSHA, err = view.git("rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	treeSHA, err = view.git("write-tree")
	if err != nil {
		return "", "", err
	}
	return headSHA, treeSHA, nil
}

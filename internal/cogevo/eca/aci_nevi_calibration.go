package eca

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// NEVICalibrationSchemaVersion identifies the current schema version carrying mandatory explicit
// empirical vs offline-simulation provenance (rejecting legacy v1/v2 artifacts on empirical paths;
// Sol R5 P2-4).
const NEVICalibrationSchemaVersion = "aci-nevi-calibration-v3"

// CalibrationProvenance explicitly distinguishes real empirical dev_calibration artifacts from
// offline simulation artifacts (never relying on an omitted boolean defaulting to empirical).
type CalibrationProvenance string

const (
	CalibrationProvenanceEmpirical         CalibrationProvenance = "empirical_dev_calibration"
	CalibrationProvenanceOfflineSimulation CalibrationProvenance = "offline_simulation_only"
)

// FrozenPhase3SimCalibrationSHA256 pins the exact deterministic SHA-256 digest of the canonical
// offline Phase 3 NEVI calibration simulation artifact (`aci-nevi-calibration-v3`,
// `provenance="offline_simulation_only"`, `simulationOnly=true`) so code, tests, and evidence
// reports can never drift out of sync (Sol R3 P2-5, Carbon R3-02, Sol R5 P2-4).
const FrozenPhase3SimCalibrationSHA256 = "f28df4289de650721680031bd0fd346ff04668382b32ab17d970019443392b2b"

// NEVIModeControlledExploration is an explicit, research-only experimental exploration mode
// (ACI-P3-03). It NEVER represents calibrated NEVI and is hard-blocked from production wiring.
// Existing NEVIModeUncalibratedReal remains the default conservative silent mode unchanged.
const NEVIModeControlledExploration ACINEVIPolicyMode = "CONTROLLED_EXPLORATION_UNCALIBRATED"

// CalibrationSplitID strictly isolates development calibration data from independent holdout
// validation data and historical benchmark corpora (Stage 1, TB2).
type CalibrationSplitID string

const (
	CalibrationSplitDev     CalibrationSplitID = "dev_calibration"
	CalibrationSplitHoldout CalibrationSplitID = "validation_holdout"
	CalibrationSplitStage1  CalibrationSplitID = "stage1_pilot"
	CalibrationSplitTB2     CalibrationSplitID = "tb2_benchmark"
)

// ExplorationArm identifies the mutually exclusive experimental treatment assignments in
// controlled calibration exploration. Mid-session opportunity randomization operates strictly over
// {ArmACIExplore, ArmTriggerMatchedPlacebo, ArmAutonomousPull} (ArmNoMemoryControl MUST be
// assigned at episode start before autonomous recall tools are exposed).
type ExplorationArm string

const (
	ArmNoMemoryControl       ExplorationArm = "no_memory_control"
	ArmAutonomousPull        ExplorationArm = "autonomous_pull"
	ArmACIExplore            ExplorationArm = "aci_explore"
	ArmTriggerMatchedPlacebo ExplorationArm = "trigger_matched_placebo"
)

var (
	ErrExplorationForbiddenInProduction = errors.New("nevi calibration: controlled exploration is strictly forbidden in production mode")
	ErrExplorationSplitNotAllowed       = errors.New("nevi calibration: controlled exploration is permitted ONLY on dev_calibration split")
	ErrExplorationPropensityInvalid     = errors.New("nevi calibration: exploration propensity must be finite and strictly within [0.20, 0.80]")
	ErrCalibrationSplitContamination    = errors.New("nevi calibration: non-dev_calibration split or unregistered task rejected fail-closed")
	ErrCalibrationRecordInvalid         = errors.New("nevi calibration: invalid assignment, propensity, duplicate episode, or metric record")
)

// PreregisteredMaxHarmRateUpper is the Protocol v2 hard safety ceiling on the conservative
// paired harm upper bound U_harm (`28-aci-future-4arm-evaluation-design.md` §7.1). Callers CANNOT
// relax MaxAllowedHarmRateUpper above 0.10 to unblock harmful strata (Sol R2 P1-4).
const PreregisteredMaxHarmRateUpper = 0.10

// ControlledExplorationConfig defines the pre-registered episode-level randomization and safety
// bounds for dev-split NEVI cold-start exploration (ACI-P3-03).
type ControlledExplorationConfig struct {
	ResearchOnly       bool               `json:"researchOnly"`
	ProductionMode     bool               `json:"productionMode"` // MUST be false
	SplitID            CalibrationSplitID `json:"splitId"`        // MUST be dev_calibration
	RandomizationSeed  string             `json:"randomizationSeed"`
	ExplorePropensity  float64            `json:"explorePropensity"`  // P(ArmACIExplore | eligible episode), in [0.20, 0.80]
	PlaceboPropensity  float64            `json:"placeboPropensity"`  // P(ArmTriggerMatchedPlacebo | eligible episode)
	PullPropensity     float64            `json:"pullPropensity"`     // P(ArmAutonomousPull | eligible episode)
	NoMemoryPropensity float64            `json:"noMemoryPropensity"` // MUST be 0 for mid-session opportunity exploration (assigned at episode start only)
}

// DefaultControlledExplorationConfig returns a pre-registered episode-level exploration design
// over {ArmACIExplore=0.40, ArmTriggerMatchedPlacebo=0.25, ArmAutonomousPull=0.35} restricted
// strictly to research-only dev_calibration. NoMemoryPropensity is 0 because No-Memory cannot be
// switched on mid-session after autonomous recall tools have already been exposed.
func DefaultControlledExplorationConfig(seed string) ControlledExplorationConfig {
	return ControlledExplorationConfig{
		ResearchOnly:       true,
		ProductionMode:     false,
		SplitID:            CalibrationSplitDev,
		RandomizationSeed:  seed,
		ExplorePropensity:  0.40,
		PlaceboPropensity:  0.25,
		PullPropensity:     0.35,
		NoMemoryPropensity: 0.0,
	}
}

// Validate enforces production firewall, dev-split isolation, episode-start boundary for no-memory,
// and positivity/overlap bounds.
func (c ControlledExplorationConfig) Validate() error {
	if c.ProductionMode || !c.ResearchOnly {
		return ErrExplorationForbiddenInProduction
	}
	if c.SplitID != CalibrationSplitDev {
		return fmt.Errorf("%w: got=%q", ErrExplorationSplitNotAllowed, c.SplitID)
	}
	if strings.TrimSpace(c.RandomizationSeed) == "" {
		return errors.New("nevi calibration: randomizationSeed is required for pre-registered assignment")
	}
	for _, p := range []float64{c.ExplorePropensity, c.PlaceboPropensity, c.PullPropensity, c.NoMemoryPropensity} {
		if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
			return ErrExplorationPropensityInvalid
		}
	}
	if c.NoMemoryPropensity != 0 {
		return fmt.Errorf("%w: mid-session opportunity exploration cannot assign ArmNoMemoryControl (noMemoryPropensity=%.4f must be 0)", ErrExplorationPropensityInvalid, c.NoMemoryPropensity)
	}
	if c.ExplorePropensity < 0.20 || c.ExplorePropensity > 0.80 {
		return fmt.Errorf("%w: explorePropensity=%.4f", ErrExplorationPropensityInvalid, c.ExplorePropensity)
	}
	if c.PullPropensity < 0.20 {
		return fmt.Errorf("%w: baseline ArmAutonomousPull propensity %.4f < 0.20", ErrExplorationPropensityInvalid, c.PullPropensity)
	}
	sum := c.ExplorePropensity + c.PlaceboPropensity + c.PullPropensity
	if math.Abs(sum-1.0) > 1e-6 {
		return fmt.Errorf("%w: arm propensities must sum to 1.0, got %.6f", ErrExplorationPropensityInvalid, sum)
	}
	return nil
}

// ControlledExplorationDecision records an auditable, episode-locked eligibility check and arm
// assignment for one candidate intervention opportunity.
type ControlledExplorationDecision struct {
	Eligible                 bool               `json:"eligible"`
	IneligibleReason         string             `json:"ineligibleReason,omitempty"`
	NEVIMode                 ACINEVIPolicyMode  `json:"neviMode"`
	NEVICalibrated           bool               `json:"neviCalibrated"`          // ALWAYS false in exploration mode
	ExplorationOnly          bool               `json:"explorationOnly"`         // ALWAYS true
	ProductionWiringEnabled  bool               `json:"productionWiringEnabled"` // ALWAYS false
	SplitID                  CalibrationSplitID `json:"splitId"`
	TaskID                   string             `json:"taskId"`
	SessionID                string             `json:"sessionId"`
	StepIndex                int                `json:"stepIndex"`
	StratumKey               string             `json:"stratumKey"`
	PreTreatmentStateDigest  string             `json:"preTreatmentStateDigest"`
	AssignedArm              ExplorationArm     `json:"assignedArm,omitempty"`
	AssignmentPropensity     float64            `json:"assignmentPropensity,omitempty"`
	CandidateID              string             `json:"candidateId,omitempty"`
	CandidateVersion         string             `json:"candidateVersion,omitempty"`
	CandidateContentSHA256   string             `json:"candidateContentSha256,omitempty"`
	ProposedAuthorityLevel   ACIAuthorityLevel  `json:"proposedAuthorityLevel"`
	EmitInterventionPayload  bool               `json:"emitInterventionPayload"`
	EmitPlaceboPayload       bool               `json:"emitPlaceboPayload"`
	AutonomousRecallAllowed  bool               `json:"autonomousRecallAllowed"`
	ExecuteRepairAllowed     bool               `json:"executeRepairAllowed"` // ALWAYS false
}

const devSessionLaunchMetadataKey = "aci_phase3_launch"
const controlledExplorationPayloadMarker = "[ACI-CONTROLLED-EXPLORE "

type devSessionLaunchAttestation struct {
	ManifestSHA256     string         `json:"manifestSha256"`
	SplitID            string         `json:"splitId"`
	TaskID             string         `json:"taskId"`
	WorkspaceDir       string         `json:"workspaceDir"`
	InitialFilesSHA256 string         `json:"initialFilesSha256"`
	PairID             string         `json:"pairId,omitempty"`
	AssignedArm        ExplorationArm `json:"assignedArm"`
	Propensity         float64        `json:"propensity"`
	IsBaselineControl  bool           `json:"isBaselineControl,omitempty"`
	ExpectedRuns       int            `json:"expectedRuns"`
	LaunchNonce        string         `json:"launchNonce"`
	Attestation        string         `json:"attestation"`
}

// PreRegisteredArmAssignment is the immutable arm assignment computed by the trusted launcher
// strictly BEFORE Core session creation and agent execution (Sol R9 P1-2, Sol R10 P1-3).
type PreRegisteredArmAssignment struct {
	TaskID            string         `json:"taskId"`
	StratumKey        string         `json:"stratumKey"`
	PairID            string         `json:"pairId,omitempty"`
	LaunchNonce       string         `json:"launchNonce"`
	AssignedArm       ExplorationArm `json:"assignedArm"`
	Propensity        float64        `json:"propensity"`
	IsBaselineControl bool           `json:"isBaselineControl,omitempty"`
}

// EmpiricalArmReceipt cryptographically binds an empirical episode to its launcher-verified live
// pre-request eligibility check (all hard gates + Gate 8 passed, sole blocker
// ReasonNEVIUnknownOrInsufficient), candidate content digest, pre-execution arm dispatch, exact
// arm-specific payload delivery (or required absence on ArmAutonomousPull) on the committed
// post-eligible-step model request, and post-step continuation so empirical FitNEVICalibration can
// NEVER fit an arm label without verified intervention delivery evidence (Sol R9 P1-2, Sol R10 P1-1).
type EmpiricalArmReceipt struct {
	EligibleStepIndex          int            `json:"eligibleStepIndex"`
	PreTreatmentStateDigest    string         `json:"preTreatmentStateDigest"`
	CandidateID                string         `json:"candidateId"`
	CandidateVersion           string         `json:"candidateVersion"`
	CandidateContentSHA256     string         `json:"candidateContentSha256"`
	AssignedArm                ExplorationArm `json:"assignedArm"`
	Propensity                 float64        `json:"propensity"`
	ArmDispatched              bool           `json:"armDispatched"`
	LiveEvaluatedBeforeRequest bool           `json:"liveEvaluatedBeforeRequest"`
	DeliveredRequestIndex      int            `json:"deliveredRequestIndex"`
	PayloadDelivered           bool           `json:"payloadDelivered"`
	PayloadSHA256              string         `json:"payloadSha256,omitempty"`
	PostStepExecuted           bool           `json:"postStepExecuted"`
}

// DevEpisodeLaunchOptions configures ExplorationEpisodeLedger.LaunchAndRegisterDevEpisode.
// The trusted launcher ITSELF validates any supplied WorkspaceDir/StateDir, materializes a private
// launcher-owned 0700 isolated workspace AND private live state directory (never disclosed to
// callers until after agent execution and Seatbelt external verification finish; Sol R9 P1-1,
// Sol R10 P1-4), assigns the exploration or paired-baseline arm strictly BEFORE engine.NewSession /
// engine.RunAgent (Sol R9 P1-2), wraps the model provider to evaluate eligibility LIVE before the
// post-eligible-step request and inject the exact arm-specific payload (or enforce its absence;
// Sol R10 P1-1), enforces preregistered 1:1 baseline-treatment pairing (Sol R10 P1-3), seals
// private launch attestation metadata in Core SQLite, verifies workspace file mutations are
// attributed to committed session mutating/shell tool calls, verifies single-run + spend parity,
// and seals both evidence cutoff and EmpiricalArmReceipt (Sol R4–R10).
type DevEpisodeLaunchOptions struct {
	TaskID string
	// WorkspaceDir is an optional caller-supplied task workspace; when non-empty its files are
	// hashed against task.InitialFileSHA256 (blocking holdout/tampered relabeling), while actual
	// execution and verification ALWAYS occur inside a fresh launcher-owned 0700 isolated directory.
	WorkspaceDir string
	// IsolationRoot optionally sets the parent directory where the launcher creates its private
	// 0700 isolated workspace + live state directory (defaults to os.TempDir() when empty).
	IsolationRoot string
	// StateDir is an optional caller-supplied path validated to contain no pre-existing Core DB;
	// live SQLite execution ALWAYS uses a private launcher-owned 0700 state directory inside the
	// isolated run root so the workspace binding is not written into a caller-supplied path before
	// final snapshot capture (Sol R10 P1-4).
	StateDir   string
	StratumKey string
	// PairID optionally (and mandatorily for BaselineControl launches) binds this episode to a
	// unique preregistered (TaskID, StratumKey) pair created via PreregisterPairedEpisode BEFORE
	// either baseline or exploration outcome is known (Sol R10 P1-3).
	PairID               string
	Goal                 string
	LaunchedAt           time.Time
	ProviderFactory      func(config.ResolvedModel) (protocol.Provider, error)
	ArmProviderFactory   func(config.ResolvedModel, PreRegisteredArmAssignment) (protocol.Provider, error)
	ApproveProjectChecks bool
	// BaselineControl, when true, launches a paired ArmNoMemoryControl baseline episode registered
	// in the ledger's trusted paired-baseline table (requires a preregistered PairID and non-nil
	// AgentOptions executing >= 1 model request; Sol R9 P1-3, Sol R10 P1-3).
	BaselineControl bool
	// ExplorationPipelineConfig + optional EligibleStepIndex, when non-nil on a non-baseline
	// launch, wrap the provider with the launcher's live step-boundary evaluator so eligibility is
	// evaluated before the post-treatment model request, the arm-specific payload (or required
	// absence) is enforced by the launcher, and an EmpiricalArmReceipt is sealed (Sol R9 P1-2,
	// Sol R10 P1-1).
	ExplorationPipelineConfig *GroundedACIPipelineConfig
	EligibleStepIndex         int
	// AgentOptions, when non-nil, is executed directly by the trusted launcher via
	// engine.RunAgent(ctx, sessionID, *AgentOptions) on the isolated local dev workspace.
	AgentOptions *runtime.AgentOptions
}

// TrustedTaskLaunchRecord is a cryptographically sealed task-launch attestation minted strictly at
// the trusted empirical launch boundary (LaunchAndRegisterDevEpisode), binding one freshly created
// Core SessionID + SQLite DB + persisted Session.Metadata nonce/MAC to its verified dev_calibration
// task identity, isolated canonical workspace path, optional preregistered PairID, pre-assigned
// arm, external verifier outcome, evidence cutoff, and optional EmpiricalArmReceipt (Sol R3–R10).
type TrustedTaskLaunchRecord struct {
	ManifestSHA256       string               `json:"manifestSha256"`
	SplitID              CalibrationSplitID   `json:"splitId"`
	TaskID               string               `json:"taskId"`
	SessionID            string               `json:"sessionId"`
	WorkspaceDir         string               `json:"workspaceDir"`
	DBPath               string               `json:"dbPath"`
	SessionCreatedAtUTC  string               `json:"sessionCreatedAtUtc"`
	SessionGoal          string               `json:"sessionGoal"`
	InitialFilesSHA256   string               `json:"initialFilesSha256"`
	FinalFilesSHA256     string               `json:"finalFilesSha256,omitempty"`
	VerifierPassed       bool                 `json:"verifierPassed,omitempty"`
	VerifierInfraFailed  bool                 `json:"verifierInfraFailed,omitempty"`
	PairID               string               `json:"pairId,omitempty"`
	AssignedArm          ExplorationArm       `json:"assignedArm,omitempty"`
	Propensity           float64              `json:"propensity,omitempty"`
	IsBaselineControl    bool                 `json:"isBaselineControl,omitempty"`
	ExpectedRuns         int                  `json:"expectedRuns,omitempty"`
	ArmReceipt           *EmpiricalArmReceipt `json:"armReceipt,omitempty"`
	EvidenceDigestSHA256 string               `json:"evidenceDigestSha256"`
	CommittedMaxSeq      int64                `json:"committedMaxSeq"`
	LaunchNonce          string               `json:"launchNonce"`
	Attestation          string               `json:"attestation"`
	Empirical            bool                 `json:"empirical"`
	LaunchedAtUTC        string               `json:"launchedAtUtc"`
	launchSeal           [32]byte
}

// ExplorationEpisodeRegistration is one immutable, pre-registered episode binding shared by
// exploration execution and calibration fitting (Sol R2–R10).
type ExplorationEpisodeRegistration struct {
	ManifestSHA256       string               `json:"manifestSha256"`
	SplitID              CalibrationSplitID   `json:"splitId"`
	TaskID               string               `json:"taskId"`
	SessionID            string               `json:"sessionId"`
	WorkspaceDir         string               `json:"workspaceDir,omitempty"`
	DBPath               string               `json:"dbPath,omitempty"`
	SessionCreatedAtUTC  string               `json:"sessionCreatedAtUtc,omitempty"`
	SessionGoal          string               `json:"sessionGoal,omitempty"`
	InitialFilesSHA256   string               `json:"initialFilesSha256"`
	FinalFilesSHA256     string               `json:"finalFilesSha256,omitempty"`
	VerifierPassed       bool                 `json:"verifierPassed,omitempty"`
	VerifierInfraFailed  bool                 `json:"verifierInfraFailed,omitempty"`
	PairID               string               `json:"pairId,omitempty"`
	IsBaselineControl    bool                 `json:"isBaselineControl,omitempty"`
	ExpectedRuns         int                  `json:"expectedRuns,omitempty"`
	ArmReceipt           *EmpiricalArmReceipt `json:"armReceipt,omitempty"`
	EvidenceDigestSHA256 string               `json:"evidenceDigestSha256,omitempty"`
	CommittedMaxSeq      int64                `json:"committedMaxSeq,omitempty"`
	LaunchNonce          string               `json:"launchNonce,omitempty"`
	Attestation          string               `json:"attestation,omitempty"`
	Empirical            bool                 `json:"empirical"`
	StratumKey           string               `json:"stratumKey"`
	AssignedArm          ExplorationArm       `json:"assignedArm"`
	Propensity           float64              `json:"propensity"`
}

type preregisteredEpisodePair struct {
	PairID            string
	TaskID            string
	StratumKey        string
	BaselineSessionID string
	ExploreSessionID  string
	BaselineReserved  bool
	ExploreReserved   bool
}

// ExplorationEpisodeLedger binds exploration and calibration fitting to ONE independently pinned
// dev_calibration corpus manifest, ONE private task-launch authority key, preregistered 1:1
// baseline-treatment pairs, and ONE immutable registration per SessionID. Empirical ledgers
// (NewExplorationEpisodeLedger) accept ONLY sessions created through LaunchAndRegisterDevEpisode
// whose Core SQLite sessions.metadata persists the ledger's per-launch nonce/MAC, completely
// separated from offline simulation ledgers (NewOfflineSimulationEpisodeLedger) (Sol R2–R11).
type ExplorationEpisodeLedger struct {
	mu             sync.Mutex
	config         ControlledExplorationConfig
	manifestSHA256 string
	simulationOnly bool
	launchKey      [32]byte
	devTasks       map[string]Phase3TaskSpec
	devTaskInitSHA map[string]string
	bySession      map[string]ExplorationEpisodeRegistration
	byBaseline     map[string]ExplorationEpisodeRegistration
	byPair         map[string]*preregisteredEpisodePair
}

func newEpisodeLedger(cfg ControlledExplorationConfig, manifest *Phase3CorpusManifest, expectedManifestSHA256 string, simulationOnly bool) (*ExplorationEpisodeLedger, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if manifest == nil {
		return nil, fmt.Errorf("%w: nil corpus manifest", ErrCalibrationSplitContamination)
	}
	if err := VerifyPinnedCorpusManifest(*manifest, expectedManifestSHA256); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCalibrationSplitContamination, err)
	}
	var launchKey [32]byte
	if _, err := rand.Read(launchKey[:]); err != nil {
		return nil, fmt.Errorf("nevi calibration: generate launch authority key: %w", err)
	}
	devTasks := make(map[string]Phase3TaskSpec, len(manifest.Tasks))
	devTaskInitSHA := make(map[string]string, len(manifest.Tasks))
	for _, t := range manifest.Tasks {
		if t.Split == CalibrationSplitDev {
			devTasks[t.TaskID] = t
			devTaskInitSHA[t.TaskID] = aggregateDigestMapSHA256(t.InitialFileSHA256)
		}
	}
	return &ExplorationEpisodeLedger{
		config:         cfg,
		manifestSHA256: manifest.CorpusManifestSHA256,
		simulationOnly: simulationOnly,
		launchKey:      launchKey,
		devTasks:       devTasks,
		devTaskInitSHA: devTaskInitSHA,
		bySession:      make(map[string]ExplorationEpisodeRegistration),
		byBaseline:     make(map[string]ExplorationEpisodeRegistration),
		byPair:         make(map[string]*preregisteredEpisodePair),
	}, nil
}

// PreregisterPairedEpisode allocates a unique 1:1 (BaselineControl <-> Exploration) pair identifier
// for a pinned dev_calibration task and stratum strictly BEFORE either episode runs so callers can
// NEVER substitute a failing baseline post-hoc or reuse one baseline across multiple treatments
// (Sol R10 P1-3).
func (l *ExplorationEpisodeLedger) PreregisterPairedEpisode(taskID, stratumKey string) (string, error) {
	if l == nil {
		return "", fmt.Errorf("%w: nil episode ledger", ErrCalibrationSplitContamination)
	}
	if l.simulationOnly {
		return "", fmt.Errorf("%w: preregistered empirical pairs are forbidden on a simulation-only ledger", ErrCalibrationSplitContamination)
	}
	tid := strings.TrimSpace(taskID)
	sk := strings.TrimSpace(stratumKey)
	if tid == "" || sk == "" {
		return "", fmt.Errorf("%w: taskId and stratumKey are required to preregister a pair", ErrCalibrationRecordInvalid)
	}
	if _, ok := l.devTasks[tid]; !ok || l.devTaskInitSHA[tid] == "" {
		return "", fmt.Errorf("%w: task %q is not a registered dev_calibration task in pinned manifest %s", ErrCalibrationSplitContamination, tid, l.manifestSHA256)
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("nevi calibration: generate pairId: %w", err)
	}
	pairID := "pair-" + hex.EncodeToString(raw[:])
	l.mu.Lock()
	l.byPair[pairID] = &preregisteredEpisodePair{
		PairID:     pairID,
		TaskID:     tid,
		StratumKey: sk,
	}
	l.mu.Unlock()
	return pairID, nil
}

// NewExplorationEpisodeLedger initializes a strictly empirical dev-only episode ledger pinned to
// expectedManifestSHA256. Sessions can enter ONLY via LaunchAndRegisterDevEpisode.
func NewExplorationEpisodeLedger(cfg ControlledExplorationConfig, manifest *Phase3CorpusManifest, expectedManifestSHA256 string) (*ExplorationEpisodeLedger, error) {
	return newEpisodeLedger(cfg, manifest, expectedManifestSHA256, false)
}

// NewOfflineSimulationEpisodeLedger initializes an offline-simulation-only episode ledger pinned
// to expectedManifestSHA256. It is strictly rejected by EvaluateControlledExplorationOpportunity
// and tags fitted artifacts with SimulationOnly=true (Sol R4 P1-3).
func NewOfflineSimulationEpisodeLedger(cfg ControlledExplorationConfig, manifest *Phase3CorpusManifest, expectedManifestSHA256 string) (*ExplorationEpisodeLedger, error) {
	return newEpisodeLedger(cfg, manifest, expectedManifestSHA256, true)
}

// IsSimulationOnly reports whether this ledger is restricted to offline simulation fixtures.
func (l *ExplorationEpisodeLedger) IsSimulationOnly() bool {
	return l != nil && l.simulationOnly
}

func aggregateDigestMapSHA256(digests map[string]string) string {
	names := make([]string, 0, len(digests))
	for fn := range digests {
		names = append(names, fn)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, fn := range names {
		b.WriteString(fn)
		b.WriteByte(':')
		b.WriteString(digests[fn])
		b.WriteByte('\n')
	}
	return sha256Hex(b.String())
}

func aggregateFileContentsSHA256(files map[string]string) string {
	digests := make(map[string]string, len(files))
	for fn, body := range files {
		digests[fn] = sha256Hex(body)
	}
	return aggregateDigestMapSHA256(digests)
}

func (l *ExplorationEpisodeLedger) computeWorkspaceAttestation(taskID, canonicalWorkspaceDir, initFilesSHA256, pairID string, arm ExplorationArm, propensity float64, isBaseline bool, expectedRuns int, launchNonce string) string {
	h := sha256.New()
	h.Write(l.launchKey[:])
	fmt.Fprintf(h, "|att-v4|%s|%s|%s|%s|%s|%s|%s|%.12f|%t|%d|%s",
		l.manifestSHA256,
		CalibrationSplitDev,
		taskID,
		canonicalWorkspaceDir,
		initFilesSHA256,
		pairID,
		arm,
		propensity,
		isBaseline,
		expectedRuns,
		launchNonce,
	)
	return hex.EncodeToString(h.Sum(nil))
}

func (l *ExplorationEpisodeLedger) computeLaunchSeal(rec TrustedTaskLaunchRecord) [32]byte {
	h := sha256.New()
	h.Write(l.launchKey[:])
	var receiptSig string
	if rec.ArmReceipt != nil {
		receiptSig = fmt.Sprintf("1:%d:%s:%s:%s:%s:%s:%.12f:%t:%t:%d:%t:%s:%t",
			rec.ArmReceipt.EligibleStepIndex,
			rec.ArmReceipt.PreTreatmentStateDigest,
			rec.ArmReceipt.CandidateID,
			rec.ArmReceipt.CandidateVersion,
			rec.ArmReceipt.CandidateContentSHA256,
			rec.ArmReceipt.AssignedArm,
			rec.ArmReceipt.Propensity,
			rec.ArmReceipt.ArmDispatched,
			rec.ArmReceipt.LiveEvaluatedBeforeRequest,
			rec.ArmReceipt.DeliveredRequestIndex,
			rec.ArmReceipt.PayloadDelivered,
			rec.ArmReceipt.PayloadSHA256,
			rec.ArmReceipt.PostStepExecuted,
		)
	}
	fmt.Fprintf(h, "|seal-v8|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%t|%t|%s|%s|%.12f|%t|%d|%s|%s|%d|%s|%s|%t|%s",
		rec.ManifestSHA256,
		rec.SplitID,
		rec.TaskID,
		rec.SessionID,
		rec.WorkspaceDir,
		rec.DBPath,
		rec.SessionCreatedAtUTC,
		rec.SessionGoal,
		rec.InitialFilesSHA256,
		rec.FinalFilesSHA256,
		rec.VerifierPassed,
		rec.VerifierInfraFailed,
		rec.PairID,
		rec.AssignedArm,
		rec.Propensity,
		rec.IsBaselineControl,
		rec.ExpectedRuns,
		receiptSig,
		rec.EvidenceDigestSHA256,
		rec.CommittedMaxSeq,
		rec.LaunchNonce,
		rec.Attestation,
		rec.Empirical,
		rec.LaunchedAtUTC,
	)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func cloneEmpiricalArmReceipt(r *EmpiricalArmReceipt) *EmpiricalArmReceipt {
	if r == nil {
		return nil
	}
	cp := *r
	return &cp
}

func cloneRegistration(r ExplorationEpisodeRegistration) ExplorationEpisodeRegistration {
	r.ArmReceipt = cloneEmpiricalArmReceipt(r.ArmReceipt)
	return r
}

func equalEmpiricalArmReceipt(a, b *EmpiricalArmReceipt) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func verifyEmpiricalArmReceiptValid(r *EmpiricalArmReceipt) error {
	if r == nil || !r.ArmDispatched || !r.LiveEvaluatedBeforeRequest || !r.PostStepExecuted || r.DeliveredRequestIndex < 2 || r.EligibleStepIndex < 1 {
		return fmt.Errorf("%w: missing sealed live-evaluated arm-execution receipt (Sol R9 P1-2, Sol R10 P1-1)", ErrCalibrationSplitContamination)
	}
	switch r.AssignedArm {
	case ArmACIExplore, ArmTriggerMatchedPlacebo:
		if !r.PayloadDelivered || strings.TrimSpace(r.PayloadSHA256) == "" {
			return fmt.Errorf("%w: arm %q receipt must prove arm-specific payload delivery (delivered=%t sha=%q)", ErrCalibrationSplitContamination, r.AssignedArm, r.PayloadDelivered, r.PayloadSHA256)
		}
	case ArmAutonomousPull:
		if r.PayloadDelivered || strings.TrimSpace(r.PayloadSHA256) != "" {
			return fmt.Errorf("%w: control arm %q receipt must prove absence of injected payload (delivered=%t sha=%q)", ErrCalibrationSplitContamination, r.AssignedArm, r.PayloadDelivered, r.PayloadSHA256)
		}
	default:
		return fmt.Errorf("%w: unsupported empirical arm %q in receipt", ErrCalibrationSplitContamination, r.AssignedArm)
	}
	return nil
}

func validateCanonicalLocatorForPrompt(locator string) (string, error) {
	loc := strings.TrimSpace(locator)
	if loc == "" {
		return "", fmt.Errorf("%w: empty canonical locator for live controlled exploration prompt", ErrCalibrationSplitContamination)
	}
	if strings.Contains(loc, controlledExplorationPayloadMarker) {
		return "", fmt.Errorf("%w: canonical locator contains forbidden control marker", ErrCalibrationSplitContamination)
	}
	for _, r := range loc {
		if r <= 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: canonical locator contains control/whitespace character %q", ErrCalibrationSplitContamination, r)
		}
	}
	return loc, nil
}

// buildControlledExplorationPayload builds the strictly Locator-Only prompt message delivered
// through Core's official AgentOptions.Input pre-admission path at the Phase 2 step boundary.
// CandidateID and CandidateVersion are NEVER emitted into the model prompt (only into the sealed
// EmpiricalArmReceipt) so arbitrary prose or newlines in metadata can never bypass the Locator-Only
// invariant (Sol R11 P1-1, Sol R11 P1-3).
func buildControlledExplorationPayload(arm ExplorationArm, cand *GroundedPrecedent, stepIndex int, preDigest string) (payload string, sha string, err error) {
	shortPre := preDigest
	if len(shortPre) > 16 {
		shortPre = shortPre[:16]
	}
	switch arm {
	case ArmACIExplore:
		if cand == nil || !cand.Locator.Valid() {
			return "", "", fmt.Errorf("%w: ArmACIExplore requires a valid candidate locator", ErrCalibrationSplitContamination)
		}
		locator, err := validateCanonicalLocatorForPrompt(cand.Locator.Canonical())
		if err != nil {
			return "", "", err
		}
		payload = fmt.Sprintf("%sarm=%s step=%d locator=%s pre=%s] Locator-Only read-only inspection pointer; verify against current repository files before editing.",
			controlledExplorationPayloadMarker, arm, stepIndex, locator, shortPre)
		return payload, sha256Hex(payload), nil
	case ArmTriggerMatchedPlacebo:
		payload = fmt.Sprintf("%sarm=%s step=%d pre=%s] Procedural neutral check-in: review current test output and repository invariants carefully before taking the next step.",
			controlledExplorationPayloadMarker, arm, stepIndex, shortPre)
		return payload, sha256Hex(payload), nil
	case ArmAutonomousPull:
		return "", "", nil
	default:
		return "", "", fmt.Errorf("%w: unsupported controlled exploration arm %q", ErrCalibrationSplitContamination, arm)
	}
}

type launcherArmDeliveryState struct {
	mu                     sync.Mutex
	requestCounter         atomic.Int64
	phase2Active           bool
	phase2Observed         bool
	expectedPayload        string
	expectedPayloadSHA     string
	delivered              bool
	postResponseOK         bool
	spoofErr               error
	eligibleStepIndex      int
	preTreatmentDigest     string
	candidateID            string
	candidateVersion       string
	candidateContentSHA256 string
	deliveredRequestIndex  int
	payloadDelivered       bool
	payloadSHA256          string
}

// launcherArmDeliveryProvider is a STRICT READ-ONLY observer around the episode's protocol.Provider.
// It NEVER mutates req.Messages or req.Echo: intervention payloads are injected strictly BEFORE
// Core request admission via Phase-2 runtime.AgentOptions.Input so Core itself persists the user
// message to SQLite, budgets built.Tokens, logs request_envelopes, and enforces admission before
// Provider.Complete runs (Sol R11 P1-3).
type launcherArmDeliveryProvider struct {
	inner protocol.Provider
	state *launcherArmDeliveryState
}

func (p *launcherArmDeliveryProvider) Model() string {
	return p.inner.Model()
}

func (p *launcherArmDeliveryProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	reqIdx := int(p.state.requestCounter.Add(1))
	p.state.mu.Lock()
	phase2Active := p.state.phase2Active
	firstPhase2Req := phase2Active && !p.state.phase2Observed
	expectedPayload := p.state.expectedPayload
	expectedPayloadSHA := p.state.expectedPayloadSHA
	if firstPhase2Req {
		p.state.phase2Observed = true
	}
	p.state.mu.Unlock()

	if !phase2Active {
		for _, m := range req.Messages {
			if strings.Contains(m.Content, controlledExplorationPayloadMarker) {
				err := fmt.Errorf("%w: unexpected pre-treatment %s marker in Phase-1 model request %d", ErrCalibrationSplitContamination, controlledExplorationPayloadMarker, reqIdx)
				p.state.mu.Lock()
				if p.state.spoofErr == nil {
					p.state.spoofErr = err
				}
				p.state.mu.Unlock()
				return protocol.ProviderResponse{}, err
			}
		}
	} else {
		exactMatches := 0
		for _, m := range req.Messages {
			if !strings.Contains(m.Content, controlledExplorationPayloadMarker) {
				continue
			}
			if expectedPayload != "" && m.Role == "user" && m.Content == expectedPayload {
				exactMatches++
				continue
			}
			err := fmt.Errorf("%w: unexpected or mismatched %s marker in Phase-2 model request %d", ErrCalibrationSplitContamination, controlledExplorationPayloadMarker, reqIdx)
			p.state.mu.Lock()
			if p.state.spoofErr == nil {
				p.state.spoofErr = err
			}
			p.state.mu.Unlock()
			return protocol.ProviderResponse{}, err
		}
		if expectedPayload != "" && exactMatches != 1 {
			err := fmt.Errorf("%w: Phase-2 model request %d expected strictly 1 Core-admitted arm payload message, observed %d", ErrCalibrationSplitContamination, reqIdx, exactMatches)
			p.state.mu.Lock()
			if p.state.spoofErr == nil {
				p.state.spoofErr = err
			}
			p.state.mu.Unlock()
			return protocol.ProviderResponse{}, err
		}
		if expectedPayload == "" && exactMatches != 0 {
			err := fmt.Errorf("%w: ArmAutonomousPull Phase-2 model request %d unexpectedly carried an arm payload", ErrCalibrationSplitContamination, reqIdx)
			p.state.mu.Lock()
			if p.state.spoofErr == nil {
				p.state.spoofErr = err
			}
			p.state.mu.Unlock()
			return protocol.ProviderResponse{}, err
		}
	}

	resp, err := p.inner.Complete(ctx, req)
	if err != nil {
		return resp, err
	}
	if firstPhase2Req {
		p.state.mu.Lock()
		if !p.state.delivered {
			p.state.delivered = true
			p.state.postResponseOK = true
			p.state.deliveredRequestIndex = reqIdx
			p.state.payloadDelivered = expectedPayload != ""
			p.state.payloadSHA256 = expectedPayloadSHA
		}
		p.state.mu.Unlock()
	}
	return resp, nil
}

func materializeIsolatedDevRunDirs(isolationRoot string, files map[string]string) (runRoot, isoWS, liveStateDir string, err error) {
	parent := strings.TrimSpace(isolationRoot)
	if parent != "" {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return "", "", "", fmt.Errorf("nevi calibration: create isolation root: %w", err)
		}
	}
	runRoot, err = os.MkdirTemp(parent, "aci-p3-emp-run-*")
	if err != nil {
		return "", "", "", fmt.Errorf("nevi calibration: create isolated run root: %w", err)
	}
	if err := os.Chmod(runRoot, 0o700); err != nil {
		_ = os.RemoveAll(runRoot)
		return "", "", "", fmt.Errorf("nevi calibration: chmod isolated run root: %w", err)
	}
	runRoot = canonicalFilePath(runRoot)
	isoWS = filepath.Join(runRoot, "ws")
	liveStateDir = filepath.Join(runRoot, "state")
	if err := os.MkdirAll(isoWS, 0o700); err != nil {
		_ = os.RemoveAll(runRoot)
		return "", "", "", fmt.Errorf("nevi calibration: create isolated workspace: %w", err)
	}
	if err := os.MkdirAll(liveStateDir, 0o700); err != nil {
		_ = os.RemoveAll(runRoot)
		return "", "", "", fmt.Errorf("nevi calibration: create isolated state dir: %w", err)
	}
	for fn, body := range files {
		if err := writeConfinedWorkspaceFile(isoWS, fn, body); err != nil {
			_ = os.RemoveAll(runRoot)
			return "", "", "", fmt.Errorf("nevi calibration: materialize isolated file %q: %w", fn, err)
		}
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "aci-p3@offline.local"},
		{"config", "user.name", "ACI Phase 3"},
		{"add", "."},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = isoWS
		if out, err := cmd.CombinedOutput(); err != nil {
			_ = os.RemoveAll(runRoot)
			return "", "", "", fmt.Errorf("nevi calibration: git %s in isolated workspace: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return runRoot, canonicalFilePath(isoWS), canonicalFilePath(liveStateDir), nil
}

func normalizeWorkspaceRelativeTarget(workspaceRoot, raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", false
	}
	if filepath.IsAbs(p) {
		root := canonicalFilePath(workspaceRoot)
		if root == "" {
			return "", false
		}
		rel, err := filepath.Rel(root, canonicalFilePath(p))
		if err != nil {
			return "", false
		}
		p = rel
	}
	clean := filepath.ToSlash(filepath.Clean(p))
	clean = strings.TrimPrefix(clean, "./")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || clean == ".." {
		return "", false
	}
	return clean, true
}

// extractApplyPatchTargets extracts EVERY exact file target declared in Core's apply_patch JSON
// arguments (`{"patches": [{"path": "...", ...}]}`) plus any optional unified-diff fallback headers,
// replacing any blanket apply_patch bypass so editing README.md can NEVER excuse an unattributed
// external edit to fees.py (Sol R11 P1-4).
func extractApplyPatchTargets(workspaceRoot string, raw json.RawMessage) []string {
	obj, ok := decodeStrictJSONObjectNoDupKeys(raw)
	if !ok {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	add := func(rawPath string) {
		if norm, ok := normalizeWorkspaceRelativeTarget(workspaceRoot, rawPath); ok && !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	if p, ok := obj["path"].(string); ok {
		add(p)
	}
	if rawPatches, ok := obj["patches"].([]any); ok {
		for _, item := range rawPatches {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range []string{"path", "new_path", "target_path"} {
				if p, ok := m[k].(string); ok {
					add(p)
				}
			}
		}
	}
	for _, diffKey := range []string{"patch", "diff"} {
		text, ok := obj[diffKey].(string)
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimRight(line, "\r")
			for _, pref := range []string{"*** Update File: ", "*** Add File: ", "*** Delete File: ", "*** Move to: "} {
				if strings.HasPrefix(line, pref) {
					add(strings.TrimPrefix(line, pref))
				}
			}
			if strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- ") {
				tok := strings.TrimSpace(line[4:])
				if tok == "/dev/null" {
					continue
				}
				if tab := strings.IndexByte(tok, '\t'); tab >= 0 {
					tok = tok[:tab]
				}
				tok = strings.TrimPrefix(tok, "a/")
				tok = strings.TrimPrefix(tok, "b/")
				add(tok)
			}
		}
	}
	return out
}

// verifyWorkspaceMutationsAttributedToSession rejects unattributed external workspace edits:
// if finalFiles differ from initialFiles, the session must have executed either a shell command
// or committed edit tool calls whose exact declared targets cover EVERY modified file (including
// per-file target parsing for apply_patch — no blanket bypass; Sol R10 P1-4, Sol R11 P1-4).
func verifyWorkspaceMutationsAttributedToSession(workspaceRoot string, initialFiles, finalFiles map[string]string, authRec *PublicSessionRecord) error {
	changed := make(map[string]bool)
	for fn, body := range finalFiles {
		if orig, ok := initialFiles[fn]; !ok || orig != body {
			changed[filepath.ToSlash(filepath.Clean(fn))] = true
		}
	}
	for fn := range initialFiles {
		if _, ok := finalFiles[fn]; !ok {
			changed[filepath.ToSlash(filepath.Clean(fn))] = true
		}
	}
	if len(changed) == 0 {
		return nil
	}
	if authRec == nil || authRec.Session == nil {
		return fmt.Errorf("%w: workspace files mutated without an authoritative session record", ErrCalibrationSplitContamination)
	}
	shellTools := map[string]bool{"bash": true, "run_command": true, "shell": true}
	editTools := map[string]bool{"write_file": true, "replace_in_file": true, "apply_patch": true, "edit_lines": true, "edit_go": true}
	editedTargets := make(map[string]bool)
	hasMutatingCall := false
	for _, c := range monitor.Calls(authRec.Session) {
		if c.NotStarted {
			continue
		}
		if shellTools[c.Tool] {
			return nil
		}
		if c.Mutating || editTools[c.Tool] {
			hasMutatingCall = true
			if c.Tool == "apply_patch" {
				for _, target := range extractApplyPatchTargets(workspaceRoot, c.RawArgs) {
					editedTargets[target] = true
				}
				continue
			}
			if p, ok := extractStrictJSONPath(c.RawArgs); ok {
				if norm, ok := normalizeWorkspaceRelativeTarget(workspaceRoot, p); ok {
					editedTargets[norm] = true
				}
			}
		}
	}
	if !hasMutatingCall {
		return fmt.Errorf("%w: isolated workspace files mutated despite 0 mutating/shell tool calls in committed session (read-only calls cannot explain file changes)", ErrCalibrationSplitContamination)
	}
	for fn := range changed {
		if !editedTargets[fn] {
			return fmt.Errorf("%w: isolated workspace file %q mutated outside committed session edit targets", ErrCalibrationSplitContamination, fn)
		}
	}
	return nil
}

func canonicalFilePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		trimmed = abs
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil {
		trimmed = resolved
	}
	return trimmed
}

func readWorkspaceFilesOnDisk(workspaceDir string) (canonicalDir string, files map[string]string, err error) {
	dir := strings.TrimSpace(workspaceDir)
	if dir == "" {
		return "", nil, fmt.Errorf("%w: empty workspaceDir", ErrCalibrationSplitContamination)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, fmt.Errorf("%w: resolve workspaceDir %q: %v", ErrCalibrationSplitContamination, dir, err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(absDir); evalErr == nil {
		absDir = resolved
	}
	files = make(map[string]string)
	walkErr := filepath.WalkDir(absDir, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if path == absDir {
			return nil
		}
		rel, err := filepath.Rel(absDir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		base := d.Name()
		if strings.HasPrefix(base, ".") || base == "__pycache__" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink not allowed in task workspace: %s", relSlash)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[relSlash] = string(raw)
		return nil
	})
	if walkErr != nil {
		return "", nil, fmt.Errorf("%w: inspect workspaceDir %q: %v", ErrCalibrationSplitContamination, dir, walkErr)
	}
	if len(files) == 0 {
		return "", nil, fmt.Errorf("%w: empty workspaceDir %q", ErrCalibrationSplitContamination, dir)
	}
	return absDir, files, nil
}

func hashWorkspaceInitialFilesOnDisk(workspaceDir string) (canonicalDir string, initSHA string, err error) {
	canonicalDir, files, err := readWorkspaceFilesOnDisk(workspaceDir)
	if err != nil {
		return "", "", err
	}
	return canonicalDir, aggregateFileContentsSHA256(files), nil
}

func (l *ExplorationEpisodeLedger) verifySessionMetadataJSON(rawMeta json.RawMessage, taskID, workspaceDir, initFilesSHA256, pairID string, arm ExplorationArm, propensity float64, isBaseline bool, expectedRuns int, launchNonce, attestation string) error {
	if len(rawMeta) == 0 {
		return fmt.Errorf("%w: session metadata missing required %s launch attestation", ErrCalibrationSplitContamination, devSessionLaunchMetadataKey)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(rawMeta, &top); err != nil {
		return fmt.Errorf("%w: parse session metadata json: %v", ErrCalibrationSplitContamination, err)
	}
	rawAtt, ok := top[devSessionLaunchMetadataKey]
	if !ok || len(rawAtt) == 0 {
		return fmt.Errorf("%w: session metadata missing %s attestation (holdout/unattested session pairing blocked)", ErrCalibrationSplitContamination, devSessionLaunchMetadataKey)
	}
	var att devSessionLaunchAttestation
	if err := json.Unmarshal(rawAtt, &att); err != nil {
		return fmt.Errorf("%w: parse %s attestation: %v", ErrCalibrationSplitContamination, devSessionLaunchMetadataKey, err)
	}
	if att.ManifestSHA256 != l.manifestSHA256 ||
		att.SplitID != string(CalibrationSplitDev) ||
		att.TaskID != taskID ||
		att.WorkspaceDir != workspaceDir ||
		att.InitialFilesSHA256 != initFilesSHA256 ||
		att.PairID != pairID ||
		att.AssignedArm != arm ||
		math.Abs(att.Propensity-propensity) > 1e-9 ||
		att.IsBaselineControl != isBaseline ||
		att.ExpectedRuns != expectedRuns ||
		att.LaunchNonce != launchNonce {
		return fmt.Errorf("%w: session metadata launch attestation fields mismatch registered dev workspace launch", ErrCalibrationSplitContamination)
	}
	wantAtt := l.computeWorkspaceAttestation(taskID, workspaceDir, initFilesSHA256, pairID, arm, propensity, isBaseline, expectedRuns, launchNonce)
	if subtle.ConstantTimeCompare([]byte(att.Attestation), []byte(wantAtt)) != 1 ||
		subtle.ConstantTimeCompare([]byte(att.Attestation), []byte(attestation)) != 1 {
		return fmt.Errorf("%w: session metadata launch attestation MAC invalid", ErrCalibrationSplitContamination)
	}
	// Reject any attached Core worktree runtime override in sessions.metadata_json["runtime"]
	// (prevents running the session inside an alternate Git worktree checkout while the DB's
	// workspace_binding still names the measured dev directory; Sol R6 P1-1).
	if rawRT, hasRT := top[session.MetadataKeyRuntime]; hasRT && len(rawRT) > 0 && string(rawRT) != "null" {
		var rt runtime.SessionRuntime
		if err := json.Unmarshal(rawRT, &rt); err != nil {
			return fmt.Errorf("%w: unreadable session %s binding: %v", ErrCalibrationSplitContamination, session.MetadataKeyRuntime, err)
		}
		if rt.Kind != "" && rt.Kind != runtime.RuntimeLocal {
			return fmt.Errorf("%w: session runtime kind=%q (path=%q) is not local measured dev workspace %q",
				ErrCalibrationSplitContamination, rt.Kind, rt.Path, workspaceDir)
		}
		if strings.TrimSpace(rt.Path) != "" && canonicalFilePath(rt.Path) != canonicalFilePath(workspaceDir) {
			return fmt.Errorf("%w: session runtime path=%q does not match measured dev workspace %q",
				ErrCalibrationSplitContamination, rt.Path, workspaceDir)
		}
	}
	return nil
}

func (l *ExplorationEpisodeLedger) verifySessionRowAttestationInSQLite(ctx context.Context, dbPath, sessionID, taskID, workspaceDir, initFilesSHA256, pairID string, arm ExplorationArm, propensity float64, isBaseline bool, expectedRuns int, launchNonce, attestation string) (createdAtUTC string, goal string, err error) {
	if strings.TrimSpace(dbPath) == "" {
		return "", "", fmt.Errorf("%w: empty session dbPath for empirical launch verification", ErrCalibrationSplitContamination)
	}
	if expectedRuns < 0 || expectedRuns > 2 {
		return "", "", fmt.Errorf("%w: invalid expectedRuns=%d for empirical launch verification", ErrCalibrationSplitContamination, expectedRuns)
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return "", "", fmt.Errorf("%w: open session db %q: %v", ErrCalibrationSplitContamination, dbPath, err)
	}
	defer db.Close()
	if ctx == nil {
		ctx = context.Background()
	}
	// 1. Verify Core's OWN authoritative workspace binding (`metadata.key = 'workspace_binding'`)
	// matches the measured dev workspaceDir (blocks opening Core on a holdout workspace and
	// smuggling signed session metadata; Sol R5 P1-1).
	var rawBinding string
	if err := db.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key = ?`, session.BindingKey).Scan(&rawBinding); err != nil {
		return "", "", fmt.Errorf("%w: sqlite db %q missing Core %s row: %v", ErrCalibrationSplitContamination, dbPath, session.BindingKey, err)
	}
	var binding struct {
		CanonicalPath string `json:"canonicalPath"`
	}
	if err := json.Unmarshal([]byte(rawBinding), &binding); err != nil || strings.TrimSpace(binding.CanonicalPath) == "" {
		return "", "", fmt.Errorf("%w: sqlite db %q has unreadable Core %s row", ErrCalibrationSplitContamination, dbPath, session.BindingKey)
	}
	if canonicalFilePath(binding.CanonicalPath) != canonicalFilePath(workspaceDir) {
		return "", "", fmt.Errorf("%w: Core workspace_binding=%q does not match verified dev workspace=%q", ErrCalibrationSplitContamination, binding.CanonicalPath, workspaceDir)
	}

	// 2. Verify the session row exists and its persisted `metadata_json` carries the exact
	// per-launch nonce and keyed attestation MAC.
	var rawCreated, rawGoal string
	var meta sql.NullString
	err = db.QueryRowContext(ctx, `SELECT created_at, goal, metadata_json FROM sessions WHERE id = ?`, sessionID).Scan(&rawCreated, &rawGoal, &meta)
	if err != nil {
		return "", "", fmt.Errorf("%w: session %q not found in sqlite db %q: %v", ErrCalibrationSplitContamination, sessionID, dbPath, err)
	}
	if !meta.Valid {
		return "", "", fmt.Errorf("%w: session %q has NULL metadata_json in sqlite db %q (cannot prove workspace launch origin)", ErrCalibrationSplitContamination, sessionID, dbPath)
	}
	if err := l.verifySessionMetadataJSON(json.RawMessage(meta.String), taskID, workspaceDir, initFilesSHA256, pairID, arm, propensity, isBaseline, expectedRuns, launchNonce, attestation); err != nil {
		return "", "", err
	}
	// 3. Defense-in-depth: reject any session that ever had a Core worktree attached/removed in
	// its journal (e.g. reopen -> AttachWorktree -> RunAgent -> RemoveSessionWorktree; Sol R7 P1-1).
	if sqliteTableExists(db, "journal") {
		var wtEvents int
		if qErr := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM journal WHERE event IN ('worktree.created', 'worktree.removed') AND json_extract(payload_json, '$.sessionId') = ?`, sessionID).Scan(&wtEvents); qErr == nil && wtEvents > 0 {
			return "", "", fmt.Errorf("%w: session %q has %d worktree lifecycle journal events (non-local execution forbidden)", ErrCalibrationSplitContamination, sessionID, wtEvents)
		}
	}
	// 4. Exact run-count invariant (Sol R8 P1-1, Sol R11 P1-3): a registered dev episode may have
	// AT MOST expectedRuns Core BeginRun ('agent.start' checkpoints) and AT MOST expectedRuns
	// distinct run_ids in request_envelopes (0 for no-run, 1 for single-run/baseline, 2 for 2-phase
	// pre-admission controlled exploration). Any unauthorized extra RunAgent commit breaks this
	// invariant deterministically.
	if sqliteTableExists(db, "session_checkpoints") {
		var startRuns int
		if qErr := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_checkpoints WHERE session_id = ? AND reason = 'agent.start'`, sessionID).Scan(&startRuns); qErr != nil {
			return "", "", fmt.Errorf("%w: inspect session_checkpoints for %q: %v", ErrCalibrationSplitContamination, sessionID, qErr)
		}
		if startRuns > expectedRuns {
			return "", "", fmt.Errorf("%w: session %q has %d agent.start checkpoints (expected at most %d; extra-run contamination forbidden)", ErrCalibrationSplitContamination, sessionID, startRuns, expectedRuns)
		}
	}
	if sqliteTableExists(db, "request_envelopes") {
		var distinctRuns int
		if qErr := db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT run_id) FROM request_envelopes WHERE session_id = ? AND run_id IS NOT NULL AND run_id <> ''`, sessionID).Scan(&distinctRuns); qErr != nil {
			return "", "", fmt.Errorf("%w: inspect request_envelopes for %q: %v", ErrCalibrationSplitContamination, sessionID, qErr)
		}
		if distinctRuns > expectedRuns {
			return "", "", fmt.Errorf("%w: session %q spans %d distinct run_ids in request_envelopes (expected at most %d; extra-run contamination forbidden)", ErrCalibrationSplitContamination, sessionID, distinctRuns, expectedRuns)
		}
	}
	createdAt := strings.TrimSpace(rawCreated)
	if parsed, parseErr := time.Parse(time.RFC3339Nano, createdAt); parseErr == nil {
		createdAt = parsed.UTC().Format(time.RFC3339Nano)
	}
	return createdAt, rawGoal, nil
}

// verifyLauncherRunParityInSQLite enforces strict parity between the launcher's owned
// engine.RunAgent phase(s) and the committed SQLite session rows before sealing the evidence
// cutoff (Sol R8 P1-1, Sol R11 P1-3). Any concurrent second Core instance committing an extra turn
// in the same StateDir before engine.Close/read fails closed.
func verifyLauncherRunParityInSQLite(
	ctx context.Context,
	dbPath, sessionID string,
	expectedRuns int,
	totalModelRequests int,
	totalToolCalls int,
	finalOutput string,
	authRec *PublicSessionRecord,
) error {
	if authRec == nil || authRec.Session == nil {
		return fmt.Errorf("%w: nil authoritative session record", ErrCalibrationSplitContamination)
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return fmt.Errorf("%w: open session db %q for run parity: %v", ErrCalibrationSplitContamination, dbPath, err)
	}
	defer db.Close()
	if ctx == nil {
		ctx = context.Background()
	}
	var sessionCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&sessionCount); err != nil {
		return fmt.Errorf("%w: count sessions in %q: %v", ErrCalibrationSplitContamination, dbPath, err)
	}
	if sessionCount != 1 {
		return fmt.Errorf("%w: fresh launcher stateDir db %q contains %d sessions (expected strictly 1)", ErrCalibrationSplitContamination, dbPath, sessionCount)
	}
	if !sqliteTableExists(db, "session_checkpoints") {
		return fmt.Errorf("%w: session db %q missing required session_checkpoints table", ErrCalibrationSplitContamination, dbPath)
	}
	startRunIDs := make(map[string]bool)
	var startRuns int
	cpRows, err := db.QueryContext(ctx, `SELECT json_extract(json, '$.runId') FROM session_checkpoints WHERE session_id = ? AND reason = 'agent.start'`, sessionID)
	if err != nil {
		return fmt.Errorf("%w: query agent.start checkpoints for %q: %v", ErrCalibrationSplitContamination, sessionID, err)
	}
	for cpRows.Next() {
		startRuns++
		var rid sql.NullString
		if scanErr := cpRows.Scan(&rid); scanErr == nil && rid.Valid && strings.TrimSpace(rid.String) != "" {
			startRunIDs[strings.TrimSpace(rid.String)] = true
		}
	}
	_ = cpRows.Close()
	if !sqliteTableExists(db, "request_envelopes") {
		return fmt.Errorf("%w: session db %q missing required request_envelopes table", ErrCalibrationSplitContamination, dbPath)
	}
	var totalEnvelopes int
	envRunIDs := make(map[string]bool)
	envRows, err := db.QueryContext(ctx, `SELECT run_id FROM request_envelopes WHERE session_id = ?`, sessionID)
	if err != nil {
		return fmt.Errorf("%w: query request_envelopes for %q: %v", ErrCalibrationSplitContamination, sessionID, err)
	}
	for envRows.Next() {
		totalEnvelopes++
		var rid sql.NullString
		if scanErr := envRows.Scan(&rid); scanErr == nil && rid.Valid && strings.TrimSpace(rid.String) != "" {
			envRunIDs[strings.TrimSpace(rid.String)] = true
		}
	}
	_ = envRows.Close()
	distinctRuns := len(envRunIDs)
	if expectedRuns == 0 {
		if startRuns != 0 || distinctRuns != 0 || totalEnvelopes != 0 || len(authRec.Session.Msgs) != 0 || len(authRec.Session.Calls) != 0 {
			return fmt.Errorf("%w: no-run launch for %q observed unexpected committed activity (starts=%d envelopes=%d msgs=%d calls=%d)",
				ErrCalibrationSplitContamination, sessionID, startRuns, totalEnvelopes, len(authRec.Session.Msgs), len(authRec.Session.Calls))
		}
		return nil
	}
	if startRuns != expectedRuns {
		return fmt.Errorf("%w: launcher expected strictly %d agent.start checkpoint(s) for %q, found %d (concurrent/extra run blocked)",
			ErrCalibrationSplitContamination, expectedRuns, sessionID, startRuns)
	}
	if distinctRuns > expectedRuns {
		return fmt.Errorf("%w: launcher expected at most %d distinct run_id(s) in request_envelopes for %q, found %d",
			ErrCalibrationSplitContamination, expectedRuns, sessionID, distinctRuns)
	}
	if len(startRunIDs) > 0 {
		for rid := range envRunIDs {
			if !startRunIDs[rid] {
				return fmt.Errorf("%w: request_envelopes run_id=%q does not match any launcher agent.start run_id for %q",
					ErrCalibrationSplitContamination, rid, sessionID)
			}
		}
	}
	if totalEnvelopes > totalModelRequests {
		return fmt.Errorf("%w: committed request_envelopes=%d exceeds launcher RunAgent Spend.ModelRequests=%d for %q (extra turn detected)",
			ErrCalibrationSplitContamination, totalEnvelopes, totalModelRequests, sessionID)
	}
	startedCalls := 0
	for _, c := range monitor.Calls(authRec.Session) {
		if !c.NotStarted {
			startedCalls++
		}
	}
	if startedCalls != totalToolCalls {
		return fmt.Errorf("%w: committed started tool calls=%d mismatches launcher RunAgent Spend.ToolCalls=%d for %q",
			ErrCalibrationSplitContamination, startedCalls, totalToolCalls, sessionID)
	}
	if strings.TrimSpace(finalOutput) != "" {
		var lastAsst string
		var foundAsst bool
		for _, m := range authRec.Session.Msgs {
			if m.Role == "assistant" {
				lastAsst = m.Content
				foundAsst = true
			}
		}
		if !foundAsst || lastAsst != finalOutput {
			return fmt.Errorf("%w: committed final assistant message mismatches launcher RunAgent Final output for %q",
				ErrCalibrationSplitContamination, sessionID)
		}
	}
	return nil
}

// LaunchAndRegisterDevEpisode is the SOLE empirical task-launch and episode-registration boundary
// (Sol R4 P1-3, Sol R5 P1-1, Sol R6 P1-1, Sol R7 P1-1). It:
//  1. Verifies TaskID belongs to the pinned dev_calibration split;
//  2. Walks and hashes WorkspaceDir on disk byte-for-byte against task.InitialFileSHA256;
//  3. Mints a private per-launch 128-bit nonce and keyed MAC (never exposed to callers);
//  4. Opens Core runtime.Engine ITSELF on that measured WorkspaceDir + StateDir and calls
//     engine.NewSession with the private attestation metadata;
//  5. Enforces SessionRuntime == RuntimeLocal(canonicalWS), optionally approves project checks and
//     runs opts.AgentOptions via engine.RunAgent, closes the engine, verifies Core's
//     `metadata(key='workspace_binding')` + `sessions.metadata_json` (rejecting worktree overrides),
//     and seals the exact committed evidence digest + max seq cutoff from SQLite;
//  6. Immutably registers the episode in the ledger and returns the sealed TrustedTaskLaunchRecord.
func (l *ExplorationEpisodeLedger) LaunchAndRegisterDevEpisode(
	ctx context.Context,
	opts DevEpisodeLaunchOptions,
) (TrustedTaskLaunchRecord, ExplorationEpisodeRegistration, error) {
	if l == nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: nil episode ledger", ErrCalibrationSplitContamination)
	}
	if l.simulationOnly {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: cannot launch empirical dev episode on a simulation-only ledger", ErrCalibrationSplitContamination)
	}
	tid := strings.TrimSpace(opts.TaskID)
	sk := strings.TrimSpace(opts.StratumKey)
	stateDir := strings.TrimSpace(opts.StateDir)
	pairID := strings.TrimSpace(opts.PairID)
	if tid == "" || sk == "" {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: taskId and stratumKey are required", ErrCalibrationRecordInvalid)
	}
	if opts.BaselineControl && opts.AgentOptions == nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: BaselineControl launch requires AgentOptions so an actual paired baseline run executes (Sol R9 P1-3)", ErrCalibrationRecordInvalid)
	}
	if opts.BaselineControl && pairID == "" {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: BaselineControl launch requires a preregistered PairID (Sol R10 P1-3)", ErrCalibrationSplitContamination)
	}
	if _, ok := l.devTasks[tid]; !ok || l.devTaskInitSHA[tid] == "" {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: task %q is not a registered dev_calibration task in pinned manifest %s", ErrCalibrationSplitContamination, tid, l.manifestSHA256)
	}
	wantArmReceipt := opts.ExplorationPipelineConfig != nil || opts.EligibleStepIndex > 0
	expectedRuns := 0
	if wantArmReceipt {
		if opts.BaselineControl {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: baseline control launch cannot seal an exploration arm receipt", ErrCalibrationRecordInvalid)
		}
		if opts.ExplorationPipelineConfig == nil {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: ExplorationPipelineConfig is required to seal an EmpiricalArmReceipt", ErrCalibrationRecordInvalid)
		}
		if opts.AgentOptions == nil {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: AgentOptions is required for 2-phase pre-admission controlled exploration (Sol R11 P1-3)", ErrCalibrationRecordInvalid)
		}
		if opts.EligibleStepIndex <= 0 {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: EligibleStepIndex > 0 is required for 2-phase pre-admission controlled exploration (Sol R11 P1-3)", ErrCalibrationRecordInvalid)
		}
		if opts.AgentOptions.MaxSteps > 0 && opts.AgentOptions.MaxSteps <= opts.EligibleStepIndex {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: AgentOptions.MaxSteps=%d must exceed EligibleStepIndex=%d so Phase 2 can execute post-treatment steps", ErrCalibrationRecordInvalid, opts.AgentOptions.MaxSteps, opts.EligibleStepIndex)
		}
		if strings.Contains(opts.AgentOptions.Input, controlledExplorationPayloadMarker) {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: caller AgentOptions.Input must not contain reserved %s marker", ErrCalibrationSplitContamination, controlledExplorationPayloadMarker)
		}
		expectedRuns = 2
	} else if opts.AgentOptions != nil {
		expectedRuns = 1
	}

	var pair *preregisteredEpisodePair
	pairCommitted := false
	if pairID != "" {
		l.mu.Lock()
		p, ok := l.byPair[pairID]
		if !ok || p == nil {
			l.mu.Unlock()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: pairId=%q was not preregistered on this empirical ledger (Sol R10 P1-3)", ErrCalibrationSplitContamination, pairID)
		}
		if p.TaskID != tid || p.StratumKey != sk {
			l.mu.Unlock()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: pairId=%q is bound to (%s,%s), cannot launch (%s,%s)", ErrCalibrationSplitContamination, pairID, p.TaskID, p.StratumKey, tid, sk)
		}
		if opts.BaselineControl {
			if p.BaselineSessionID != "" || p.BaselineReserved {
				existingSID := p.BaselineSessionID
				l.mu.Unlock()
				return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: pairId=%q already has a registered or in-flight baseline session %q (Sol R11 P1-2)", ErrCalibrationSplitContamination, pairID, existingSID)
			}
			p.BaselineReserved = true
		} else {
			if p.ExploreSessionID != "" || p.ExploreReserved {
				existingSID := p.ExploreSessionID
				l.mu.Unlock()
				return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: pairId=%q already has a registered or in-flight exploration session %q (Sol R11 P1-2)", ErrCalibrationSplitContamination, pairID, existingSID)
			}
			p.ExploreReserved = true
		}
		pair = p
		l.mu.Unlock()
		defer func() {
			if !pairCommitted && pair != nil {
				l.mu.Lock()
				if opts.BaselineControl {
					pair.BaselineReserved = false
				} else {
					pair.ExploreReserved = false
				}
				l.mu.Unlock()
			}
		}()
	}
	// Reject any caller-supplied StateDir that already contains a pre-existing Core SQLite database
	// (Sol R8 P1-1). Actual live execution ALWAYS runs in a fresh private 0700 state dir inside the
	// launcher-owned isolated run root so workspace_binding is never written into a caller-supplied
	// directory before final snapshot capture (Sol R10 P1-4).
	if stateDir != "" {
		for _, dbFile := range []string{"lumencortex.db", "lumencortex.db-wal", "lumencortex.db-shm"} {
			if _, statErr := os.Stat(filepath.Join(stateDir, dbFile)); statErr == nil {
				return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: stateDir %q already contains %s (fresh isolated stateDir required per dev episode)",
					ErrCalibrationSplitContamination, stateDir, dbFile)
			}
		}
	}
	wantInitSHA := l.devTaskInitSHA[tid]
	if strings.TrimSpace(opts.WorkspaceDir) != "" {
		_, callerInitSHA, err := hashWorkspaceInitialFilesOnDisk(opts.WorkspaceDir)
		if err != nil {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
		}
		if callerInitSHA != wantInitSHA {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: workspace initial files digest=%s does not match pinned dev task %q digest=%s (holdout/tampered workspace relabeling blocked)",
				ErrCalibrationSplitContamination, callerInitSHA, tid, wantInitSHA)
		}
	}
	// Materialize BOTH a private launcher-owned 0700 isolated workspace AND a private 0700 live
	// state directory strictly inside the launcher boundary (never disclosed to callers until after
	// RunAgent and Seatbelt external verification finish; Sol R9 P1-1, Sol R10 P1-4).
	runRoot, canonicalWS, liveStateDir, err := materializeIsolatedDevRunDirs(opts.IsolationRoot, l.devTasks[tid].InitialFiles)
	if err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
	}
	keepIsolatedRun := false
	defer func() {
		if !keepIsolatedRun {
			_ = os.RemoveAll(runRoot)
		}
	}()
	_, gotInitSHA, err := hashWorkspaceInitialFilesOnDisk(canonicalWS)
	if err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
	}
	if gotInitSHA != wantInitSHA {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: isolated workspace initial files digest=%s mismatches pinned dev task %q digest=%s",
			ErrCalibrationSplitContamination, gotInitSHA, tid, wantInitSHA)
	}
	var nonceRaw [16]byte
	if _, err := rand.Read(nonceRaw[:]); err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("nevi calibration: generate launch nonce: %w", err)
	}
	launchNonce := hex.EncodeToString(nonceRaw[:])
	// Assign exploration or paired-baseline arm strictly BEFORE Core session creation and agent
	// execution, persisting the assignment and optional preregistered PairID inside Core's
	// immutable sessions.metadata_json MAC (Sol R9 P1-2, Sol R9 P1-3, Sol R10 P1-3).
	var (
		arm  ExplorationArm
		prop float64
	)
	if opts.BaselineControl {
		arm = ArmNoMemoryControl
		prop = 1.0
	} else {
		arm, prop = assignPreRegisteredExplorationArm(l.config, tid, launchNonce)
	}
	preAssign := PreRegisteredArmAssignment{
		TaskID:            tid,
		StratumKey:        sk,
		PairID:            pairID,
		LaunchNonce:       launchNonce,
		AssignedArm:       arm,
		Propensity:        prop,
		IsBaselineControl: opts.BaselineControl,
	}
	attMAC := l.computeWorkspaceAttestation(tid, canonicalWS, gotInitSHA, pairID, arm, prop, opts.BaselineControl, expectedRuns, launchNonce)
	privateMeta := map[string]any{
		devSessionLaunchMetadataKey: devSessionLaunchAttestation{
			ManifestSHA256:     l.manifestSHA256,
			SplitID:            string(CalibrationSplitDev),
			TaskID:             tid,
			WorkspaceDir:       canonicalWS,
			InitialFilesSHA256: gotInitSHA,
			PairID:             pairID,
			AssignedArm:        arm,
			Propensity:         prop,
			IsBaselineControl:  opts.BaselineControl,
			ExpectedRuns:       expectedRuns,
			LaunchNonce:        launchNonce,
			Attestation:        attMAC,
		},
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var armDispatched atomic.Bool
	var deliveryState *launcherArmDeliveryState
	if wantArmReceipt {
		deliveryState = &launcherArmDeliveryState{}
	}
	baseProviderFactory := opts.ProviderFactory
	if opts.ArmProviderFactory != nil {
		baseProviderFactory = func(rm config.ResolvedModel) (protocol.Provider, error) {
			armDispatched.Store(true)
			return opts.ArmProviderFactory(rm, preAssign)
		}
	}
	providerFactory := baseProviderFactory
	if wantArmReceipt && baseProviderFactory != nil {
		var cacheMu sync.Mutex
		cachedProviders := make(map[config.ModelRef]protocol.Provider)
		providerFactory = func(rm config.ResolvedModel) (protocol.Provider, error) {
			cacheMu.Lock()
			if existing, ok := cachedProviders[rm.Ref]; ok {
				cacheMu.Unlock()
				return existing, nil
			}
			cacheMu.Unlock()
			inner, err := baseProviderFactory(rm)
			if err != nil {
				return nil, err
			}
			wrapped := &launcherArmDeliveryProvider{
				inner: inner,
				state: deliveryState,
			}
			cacheMu.Lock()
			cachedProviders[rm.Ref] = wrapped
			cacheMu.Unlock()
			return wrapped, nil
		}
	}
	engine, err := runtime.Open(runtime.Options{
		Workspace:       canonicalWS,
		RepoDir:         liveStateDir,
		ProviderFactory: providerFactory,
	})
	if err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("nevi calibration: runtime.Open(%s): %w", canonicalWS, err)
	}
	goal := strings.TrimSpace(opts.Goal)
	if goal == "" {
		goal = fmt.Sprintf("ACI Phase 3 dev_calibration episode (%s)", tid)
	}
	handle, err := engine.NewSession(ctx, runtime.SessionOptions{
		Goal:     goal,
		Metadata: privateMeta,
	})
	if err != nil {
		_ = engine.Close()
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("nevi calibration: engine.NewSession: %w", err)
	}
	liveDBPath := canonicalFilePath(filepath.Join(engine.StateInfo().Path, "lumencortex.db"))
	// Verify Core's effective execution workspace for this session is RuntimeLocal on canonicalWS
	// before admitting any check approval or agent run (never expose *runtime.Engine to callers;
	// Sol R6 P1-1).
	sessRT, rtErr := engine.SessionRuntime(ctx, handle.ID)
	if rtErr != nil {
		_ = engine.Close()
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: inspect session runtime: %v", ErrCalibrationSplitContamination, rtErr)
	}
	if sessRT.Kind != runtime.RuntimeLocal || canonicalFilePath(sessRT.Path) != canonicalWS {
		_ = engine.Close()
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session effective runtime=(%s,%s) mismatches measured dev workspace=%s",
			ErrCalibrationSplitContamination, sessRT.Kind, sessRT.Path, canonicalWS)
	}
	if opts.ApproveProjectChecks {
		st, stErr := engine.CheckApprovalState(ctx)
		if stErr != nil {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("nevi calibration: CheckApprovalState: %w", stErr)
		}
		if len(st.Checks) > 0 {
			approved, appErr := engine.ApproveChecks(ctx, runtime.ApproveChecksRequest{
				SetDigest:  st.SetDigest,
				ApprovedBy: runtime.ApprovedByUser,
				Actor:      "aci-phase3-trusted-launcher",
			})
			if appErr != nil || !approved.Approved {
				_ = engine.Close()
				return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("nevi calibration: ApproveChecks failed: err=%v approved=%v", appErr, approved.Approved)
			}
		}
	}
	var (
		totalModelRequests int
		totalToolCalls     int
		finalOutput        string
		phase2Payload      string
	)
	if opts.AgentOptions != nil && !wantArmReceipt {
		agentRes, runErr := engine.RunAgent(ctx, handle.ID, *opts.AgentOptions)
		if runErr != nil {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, runErr
		}
		// Re-verify effective runtime did not switch to a worktree during the run.
		postRT, postErr := engine.SessionRuntime(ctx, handle.ID)
		if postErr != nil || postRT.Kind != runtime.RuntimeLocal || canonicalFilePath(postRT.Path) != canonicalWS {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: post-run session runtime=(%s,%s,err=%v) diverged from measured dev workspace=%s",
				ErrCalibrationSplitContamination, postRT.Kind, postRT.Path, postErr, canonicalWS)
		}
		totalModelRequests = agentRes.Spend.ModelRequests
		totalToolCalls = agentRes.Spend.ToolCalls
		finalOutput = agentRes.Final
	} else if wantArmReceipt {
		// 2-phase pre-admission controlled exploration (Sol R11 P1-3):
		// Phase 1 commits strictly EligibleStepIndex steps; at the step boundary the launcher
		// evaluates authoritative eligibility from SQLite, constructs the strictly Locator-Only
		// payload (or empty for ArmAutonomousPull), and passes it via Phase-2 AgentOptions.Input
		// so Core ITSELF persists, budgets built.Tokens, logs request_envelopes, and admits the
		// model request BEFORE Provider.Complete runs (observer never mutates req.Messages).
		phase1Opts := *opts.AgentOptions
		phase1Opts.MaxSteps = opts.EligibleStepIndex
		phase1Res, run1Err := engine.RunAgent(ctx, handle.ID, phase1Opts)
		post1RT, post1Err := engine.SessionRuntime(ctx, handle.ID)
		if post1Err != nil || post1RT.Kind != runtime.RuntimeLocal || canonicalFilePath(post1RT.Path) != canonicalWS {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: post-Phase-1 session runtime=(%s,%s,err=%v) diverged from measured dev workspace=%s",
				ErrCalibrationSplitContamination, post1RT.Kind, post1RT.Path, post1Err, canonicalWS)
		}
		if run1Err == nil {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q completed at or before eligible step %d without post-treatment continuation (Sol R10 P1-1, Sol R11 P1-3)", ErrCalibrationSplitContamination, handle.ID, opts.EligibleStepIndex)
		}
		if string(phase1Res.Status) != "interrupted" || !strings.Contains(run1Err.Error(), "reached max steps") {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, run1Err
		}
		preRec, preErr := loadAuthoritativePublicSessionRecord(liveDBPath, handle.ID)
		if preErr != nil {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, preErr
		}
		preElig, preTotalSteps, preReason := evaluateEligibleStepOnAuthoritativeRecord(ctx, *opts.ExplorationPipelineConfig, preRec, opts.EligibleStepIndex)
		if preReason != "" || preTotalSteps != opts.EligibleStepIndex {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: Phase-1 boundary step %d (committed=%d) failed authoritative eligibility check (%s)", ErrCalibrationSplitContamination, opts.EligibleStepIndex, preTotalSteps, preReason)
		}
		payload, payloadSHA, payErr := buildControlledExplorationPayload(arm, preElig.candidate, opts.EligibleStepIndex, preElig.preDigest)
		if payErr != nil {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, payErr
		}
		phase2Payload = payload
		deliveryState.mu.Lock()
		deliveryState.phase2Active = true
		deliveryState.expectedPayload = payload
		deliveryState.expectedPayloadSHA = payloadSHA
		deliveryState.eligibleStepIndex = opts.EligibleStepIndex
		deliveryState.preTreatmentDigest = preElig.preDigest
		if preElig.candidate != nil {
			deliveryState.candidateID = preElig.candidate.CandidateID
			deliveryState.candidateVersion = preElig.candidate.CandidateVersion
		}
		deliveryState.candidateContentSHA256 = preElig.candidateSHA
		deliveryState.mu.Unlock()

		phase2Opts := *opts.AgentOptions
		phase2Opts.Input = payload
		if opts.AgentOptions.MaxSteps > 0 {
			phase2Opts.MaxSteps = opts.AgentOptions.MaxSteps - opts.EligibleStepIndex
		}
		if opts.AgentOptions.Budget != nil {
			rem := *opts.AgentOptions.Budget
			if rem.MaxModelRequests > 0 {
				rem.MaxModelRequests -= phase1Res.Spend.ModelRequests
				if rem.MaxModelRequests <= 0 {
					_ = engine.Close()
					return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: MaxModelRequests budget exhausted in Phase 1 before Phase-2 post-treatment delivery", ErrCalibrationSplitContamination)
				}
			}
			if rem.MaxToolCalls > 0 {
				rem.MaxToolCalls -= phase1Res.Spend.ToolCalls
				if rem.MaxToolCalls <= 0 {
					_ = engine.Close()
					return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: MaxToolCalls budget exhausted in Phase 1 before Phase-2 post-treatment delivery", ErrCalibrationSplitContamination)
				}
			}
			if rem.TokenBudget > 0 {
				rem.TokenBudget -= phase1Res.Spend.KnownTokens + phase1Res.Spend.EstimatedTokens
				if rem.TokenBudget <= 0 {
					_ = engine.Close()
					return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: TokenBudget exhausted in Phase 1 before Phase-2 post-treatment delivery", ErrCalibrationSplitContamination)
				}
			}
			if rem.CostLimitUSD > 0 {
				rem.CostLimitUSD -= phase1Res.Spend.KnownCostUSD + phase1Res.Spend.EstimatedCostUSD
				if rem.CostLimitUSD <= 0 {
					_ = engine.Close()
					return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: CostLimitUSD exhausted in Phase 1 before Phase-2 post-treatment delivery", ErrCalibrationSplitContamination)
				}
			}
			phase2Opts.Budget = &rem
		}
		phase2Res, run2Err := engine.RunAgent(ctx, handle.ID, phase2Opts)
		if run2Err != nil {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, run2Err
		}
		post2RT, post2Err := engine.SessionRuntime(ctx, handle.ID)
		if post2Err != nil || post2RT.Kind != runtime.RuntimeLocal || canonicalFilePath(post2RT.Path) != canonicalWS {
			_ = engine.Close()
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: post-Phase-2 session runtime=(%s,%s,err=%v) diverged from measured dev workspace=%s",
				ErrCalibrationSplitContamination, post2RT.Kind, post2RT.Path, post2Err, canonicalWS)
		}
		totalModelRequests = phase1Res.Spend.ModelRequests + phase2Res.Spend.ModelRequests
		totalToolCalls = phase1Res.Spend.ToolCalls + phase2Res.Spend.ToolCalls
		finalOutput = phase2Res.Final
	}
	// Measure final workspace files inside the private isolated workspace and evaluate the pinned
	// two-process Seatbelt external verifier BEFORE releasing workspace ownership (Sol R8 P1-2,
	// Sol R9 P1-1, Sol R10 P1-4).
	_, finalFiles, finalReadErr := readWorkspaceFilesOnDisk(canonicalWS)
	if finalReadErr != nil {
		_ = engine.Close()
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, finalReadErr
	}
	finalFilesSHA := aggregateFileContentsSHA256(finalFiles)
	verdictStatus, _, verErr := runSandboxedExternalVerifierForFiles(ctx, l.devTasks[tid], finalFiles)
	if verErr != nil && verdictStatus == externalVerifierVerdictInfraError && strings.Contains(verErr.Error(), "verifier sandbox unavailable") {
		_ = engine.Close()
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, verErr
	}
	verifierPassed := verdictStatus == externalVerifierVerdictPass
	verifierInfraFailed := verdictStatus == externalVerifierVerdictInfraError

	dbPath := liveDBPath
	if closeErr := engine.Close(); closeErr != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("nevi calibration: engine.Close: %w", closeErr)
	}
	sid := strings.TrimSpace(handle.ID)
	if sid == "" || dbPath == "" {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: launcher produced empty sessionId or dbPath", ErrCalibrationRecordInvalid)
	}
	l.mu.Lock()
	_, sessExists := l.bySession[sid]
	_, baseExists := l.byBaseline[sid]
	l.mu.Unlock()
	if sessExists {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q already registered; cannot rebind or reuse sessionId across launches", ErrCalibrationSplitContamination, sid)
	}
	if baseExists {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: baseline session %q already registered; cannot rebind or reuse sessionId across launches", ErrCalibrationSplitContamination, sid)
	}
	sessCreatedAtUTC, sessGoal, err := l.verifySessionRowAttestationInSQLite(ctx, dbPath, sid, tid, canonicalWS, gotInitSHA, pairID, arm, prop, opts.BaselineControl, expectedRuns, launchNonce, attMAC)
	if err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
	}
	// Reload and cryptographically seal the exact committed session evidence produced by this
	// launcher-owned run after verifying strict SQLite run-count + spend parity so any concurrent
	// second Core engine turn OR subsequent reopen/worktree cycle breaks sealing deterministically
	// (Sol R7 P1-1, Sol R8 P1-1, Sol R11 P1-3).
	authRec, err := loadAuthoritativePublicSessionRecord(dbPath, sid)
	if err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
	}
	if err := verifyLauncherRunParityInSQLite(ctx, dbPath, sid, expectedRuns, totalModelRequests, totalToolCalls, finalOutput, authRec); err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
	}
	if opts.BaselineControl && totalModelRequests < 1 {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: BaselineControl launch must execute at least 1 model request", ErrCalibrationSplitContamination)
	}
	if err := verifyWorkspaceMutationsAttributedToSession(canonicalWS, l.devTasks[tid].InitialFiles, finalFiles, authRec); err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
	}
	var armReceipt *EmpiricalArmReceipt
	if wantArmReceipt {
		if !armDispatched.Load() {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: empirical exploration launch requires ArmProviderFactory dispatch with pre-execution arm assignment", ErrCalibrationSplitContamination)
		}
		deliveryState.mu.Lock()
		spoofErr := deliveryState.spoofErr
		delivered := deliveryState.delivered
		postRespOK := deliveryState.postResponseOK
		liveEligStep := deliveryState.eligibleStepIndex
		livePreDigest := deliveryState.preTreatmentDigest
		liveCandID := deliveryState.candidateID
		liveCandVer := deliveryState.candidateVersion
		liveCandSHA := deliveryState.candidateContentSHA256
		deliveredReqIdx := deliveryState.deliveredRequestIndex
		payloadDelivered := deliveryState.payloadDelivered
		payloadSHA := deliveryState.payloadSHA256
		deliveryState.mu.Unlock()
		if spoofErr != nil {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, spoofErr
		}
		if !delivered || !postRespOK || liveEligStep < 1 {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q never reached a live pre-request eligible step with post-treatment delivery (Sol R10 P1-1)", ErrCalibrationSplitContamination, sid)
		}
		if opts.EligibleStepIndex > 0 && liveEligStep != opts.EligibleStepIndex {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: live delivered eligible step=%d mismatches requested step=%d", ErrCalibrationSplitContamination, liveEligStep, opts.EligibleStepIndex)
		}
		// Verify Core ITSELF persisted the Phase-2 Input message to SQLite strictly after step
		// liveEligStep (for ArmACIExplore / ArmTriggerMatchedPlacebo) or persisted zero markers
		// (for ArmAutonomousPull) so intervention tokens are proven Core-budgeted & admitted
		// before Provider.Complete (Sol R11 P1-3).
		finalSteps, fsErr := ConvertPublicSessionToACISteps(authRec, PublicEvidenceOptions{})
		if fsErr != nil || len(finalSteps) <= liveEligStep {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q stopped at eligible step %d without committed post-treatment step", ErrCalibrationSplitContamination, sid, liveEligStep)
		}
		eligCutoffSeq := int64(0)
		if finalSteps[liveEligStep-1].EvidenceAudit != nil {
			eligCutoffSeq = finalSteps[liveEligStep-1].EvidenceAudit.MaxCommittedSeq
		}
		persistedMatches := 0
		for idx, m := range authRec.Session.Msgs {
			if !strings.Contains(m.Content, controlledExplorationPayloadMarker) {
				continue
			}
			msgSeq := int64(idx)
			if idx < len(authRec.Session.Seqs) {
				msgSeq = authRec.Session.Seqs[idx]
			}
			if phase2Payload != "" && m.Role == "user" && m.Content == phase2Payload && msgSeq > eligCutoffSeq {
				persistedMatches++
				continue
			}
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: unexpected or misplaced %s marker persisted in SQLite transcript at seq=%d (cutoff=%d)", ErrCalibrationSplitContamination, controlledExplorationPayloadMarker, msgSeq, eligCutoffSeq)
		}
		if phase2Payload != "" && persistedMatches != 1 {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: expected strictly 1 Core-persisted Phase-2 user payload message after seq=%d, found %d", ErrCalibrationSplitContamination, eligCutoffSeq, persistedMatches)
		}
		if phase2Payload == "" && persistedMatches != 0 {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: ArmAutonomousPull persisted %d unexpected payload markers in SQLite", ErrCalibrationSplitContamination, persistedMatches)
		}
		elig, totalSteps, eligReason := evaluateEligibleStepOnAuthoritativeRecord(ctx, *opts.ExplorationPipelineConfig, authRec, liveEligStep)
		if eligReason != "" {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: step %d failed post-run authoritative eligibility parity (%s)", ErrCalibrationSplitContamination, liveEligStep, eligReason)
		}
		if elig.preDigest != livePreDigest || elig.candidateSHA != liveCandSHA {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: live pre-request eligibility digest/candidate drifted from final authoritative step %d", ErrCalibrationSplitContamination, liveEligStep)
		}
		if totalSteps <= liveEligStep {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q stopped at eligible step %d without post-treatment execution step", ErrCalibrationSplitContamination, sid, liveEligStep)
		}
		armReceipt = &EmpiricalArmReceipt{
			EligibleStepIndex:          liveEligStep,
			PreTreatmentStateDigest:    livePreDigest,
			CandidateID:                liveCandID,
			CandidateVersion:           liveCandVer,
			CandidateContentSHA256:     liveCandSHA,
			AssignedArm:                arm,
			Propensity:                 prop,
			ArmDispatched:              true,
			LiveEvaluatedBeforeRequest: true,
			DeliveredRequestIndex:      deliveredReqIdx,
			PayloadDelivered:           payloadDelivered,
			PayloadSHA256:              payloadSHA,
			PostStepExecuted:           true,
		}
		if err := verifyEmpiricalArmReceiptValid(armReceipt); err != nil {
			return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
		}
	}
	evDigest, committedMaxSeq, err := computeAuthoritativeSessionEvidenceDigest(authRec)
	if err != nil {
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, err
	}
	ts := opts.LaunchedAt.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	launch := TrustedTaskLaunchRecord{
		ManifestSHA256:       l.manifestSHA256,
		SplitID:              CalibrationSplitDev,
		TaskID:               tid,
		SessionID:            sid,
		WorkspaceDir:         canonicalWS,
		DBPath:               dbPath,
		SessionCreatedAtUTC:  sessCreatedAtUTC,
		SessionGoal:          sessGoal,
		InitialFilesSHA256:   gotInitSHA,
		FinalFilesSHA256:     finalFilesSHA,
		VerifierPassed:       verifierPassed,
		VerifierInfraFailed:  verifierInfraFailed,
		PairID:               pairID,
		AssignedArm:          arm,
		Propensity:           prop,
		IsBaselineControl:    opts.BaselineControl,
		ExpectedRuns:         expectedRuns,
		ArmReceipt:           cloneEmpiricalArmReceipt(armReceipt),
		EvidenceDigestSHA256: evDigest,
		CommittedMaxSeq:      committedMaxSeq,
		LaunchNonce:          launchNonce,
		Attestation:          attMAC,
		Empirical:            true,
		LaunchedAtUTC:        ts.Format(time.RFC3339Nano),
	}
	launch.launchSeal = l.computeLaunchSeal(launch)
	reg := ExplorationEpisodeRegistration{
		ManifestSHA256:       l.manifestSHA256,
		SplitID:              CalibrationSplitDev,
		TaskID:               tid,
		SessionID:            sid,
		WorkspaceDir:         canonicalWS,
		DBPath:               dbPath,
		SessionCreatedAtUTC:  sessCreatedAtUTC,
		SessionGoal:          sessGoal,
		InitialFilesSHA256:   gotInitSHA,
		FinalFilesSHA256:     finalFilesSHA,
		VerifierPassed:       verifierPassed,
		VerifierInfraFailed:  verifierInfraFailed,
		PairID:               pairID,
		IsBaselineControl:    opts.BaselineControl,
		ExpectedRuns:         expectedRuns,
		ArmReceipt:           cloneEmpiricalArmReceipt(armReceipt),
		EvidenceDigestSHA256: evDigest,
		CommittedMaxSeq:      committedMaxSeq,
		LaunchNonce:          launchNonce,
		Attestation:          attMAC,
		Empirical:            true,
		StratumKey:           sk,
		AssignedArm:          arm,
		Propensity:           prop,
	}
	l.mu.Lock()
	if _, exists := l.bySession[sid]; exists {
		l.mu.Unlock()
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q already registered", ErrCalibrationSplitContamination, sid)
	}
	if _, exists := l.byBaseline[sid]; exists {
		l.mu.Unlock()
		return TrustedTaskLaunchRecord{}, ExplorationEpisodeRegistration{}, fmt.Errorf("%w: baseline session %q already registered", ErrCalibrationSplitContamination, sid)
	}
	if opts.BaselineControl {
		l.byBaseline[sid] = cloneRegistration(reg)
		if pair != nil {
			pair.BaselineSessionID = sid
			pair.BaselineReserved = false
			pairCommitted = true
		}
	} else {
		l.bySession[sid] = cloneRegistration(reg)
		if pair != nil {
			pair.ExploreSessionID = sid
			pair.ExploreReserved = false
			pairCommitted = true
		}
	}
	l.mu.Unlock()
	keepIsolatedRun = true
	return launch, cloneRegistration(reg), nil
}

// RegisterSimulatedEpisode registers one synthetic dev_calibration episode strictly on an
// offline-simulation-only ledger created via NewOfflineSimulationEpisodeLedger (Sol R4 P1-3).
// Calling this on an empirical ledger fails closed with ErrCalibrationSplitContamination.
func (l *ExplorationEpisodeLedger) RegisterSimulatedEpisode(taskID, sessionID, stratumKey string) (ExplorationEpisodeRegistration, error) {
	if l == nil {
		return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: nil episode ledger", ErrCalibrationSplitContamination)
	}
	if !l.simulationOnly {
		return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: simulated episode registration is forbidden on an empirical ledger", ErrCalibrationSplitContamination)
	}
	tid := strings.TrimSpace(taskID)
	sid := strings.TrimSpace(sessionID)
	sk := strings.TrimSpace(stratumKey)
	if tid == "" || sid == "" || sk == "" {
		return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: taskId, sessionId, and stratumKey are required", ErrCalibrationRecordInvalid)
	}
	wantInitSHA, ok := l.devTaskInitSHA[tid]
	if !ok || wantInitSHA == "" {
		return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: task %q is not a registered dev_calibration task in pinned manifest %s", ErrCalibrationSplitContamination, tid, l.manifestSHA256)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if existing, ok := l.bySession[sid]; ok {
		if existing.TaskID != tid || existing.StratumKey != sk || existing.InitialFilesSHA256 != wantInitSHA {
			return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: simulated session %q already registered to (%s, %s); cannot rebind",
				ErrCalibrationSplitContamination, sid, existing.TaskID, existing.StratumKey)
		}
		return existing, nil
	}
	arm, prop := assignPreRegisteredExplorationArm(l.config, tid, sid)
	reg := ExplorationEpisodeRegistration{
		ManifestSHA256:     l.manifestSHA256,
		SplitID:            CalibrationSplitDev,
		TaskID:             tid,
		SessionID:          sid,
		InitialFilesSHA256: wantInitSHA,
		Empirical:          false,
		StratumKey:         sk,
		AssignedArm:        arm,
		Propensity:         prop,
	}
	l.bySession[sid] = reg
	return reg, nil
}

func (l *ExplorationEpisodeLedger) verifyTrustedLaunch(ctx context.Context, launch TrustedTaskLaunchRecord) (*PublicSessionRecord, error) {
	if l == nil {
		return nil, fmt.Errorf("%w: nil episode ledger", ErrCalibrationSplitContamination)
	}
	if l.simulationOnly || !launch.Empirical {
		return nil, fmt.Errorf("%w: empirical launch record required on empirical ledger", ErrCalibrationSplitContamination)
	}
	if launch.ManifestSHA256 != l.manifestSHA256 || launch.SplitID != CalibrationSplitDev {
		return nil, fmt.Errorf("%w: launch record manifest/split mismatch", ErrCalibrationSplitContamination)
	}
	wantInitSHA, ok := l.devTaskInitSHA[launch.TaskID]
	if !ok || wantInitSHA == "" || launch.InitialFilesSHA256 != wantInitSHA {
		return nil, fmt.Errorf("%w: launch record task %q or initialFiles digest invalid for pinned dev_calibration manifest", ErrCalibrationSplitContamination, launch.TaskID)
	}
	if strings.TrimSpace(launch.SessionID) == "" || strings.TrimSpace(launch.LaunchedAtUTC) == "" ||
		strings.TrimSpace(launch.WorkspaceDir) == "" || strings.TrimSpace(launch.DBPath) == "" ||
		strings.TrimSpace(launch.FinalFilesSHA256) == "" ||
		strings.TrimSpace(launch.EvidenceDigestSHA256) == "" ||
		strings.TrimSpace(launch.LaunchNonce) == "" || strings.TrimSpace(launch.Attestation) == "" {
		return nil, fmt.Errorf("%w: launch record missing required session/workspace/evidence/attestation fields", ErrCalibrationRecordInvalid)
	}
	expectedSeal := l.computeLaunchSeal(launch)
	if subtle.ConstantTimeCompare(launch.launchSeal[:], expectedSeal[:]) != 1 {
		return nil, fmt.Errorf("%w: launch record cryptographic seal invalid or forged", ErrCalibrationSplitContamination)
	}
	if _, _, err := l.verifySessionRowAttestationInSQLite(ctx, launch.DBPath, launch.SessionID, launch.TaskID, launch.WorkspaceDir, launch.InitialFilesSHA256, launch.PairID, launch.AssignedArm, launch.Propensity, launch.IsBaselineControl, launch.ExpectedRuns, launch.LaunchNonce, launch.Attestation); err != nil {
		return nil, err
	}
	return verifyAuthoritativeSessionEvidenceCutoff(launch.DBPath, launch.SessionID, launch.EvidenceDigestSHA256, launch.CommittedMaxSeq)
}

// RegisterEpisode verifies a sealed TrustedTaskLaunchRecord produced by LaunchAndRegisterDevEpisode
// (and its backing SQLite session attestation + committed evidence cutoff) and rejects any attempt
// to forge a record or rebind an already-registered empirical session to a different stratum/task
// (Sol R2–R10).
func (l *ExplorationEpisodeLedger) RegisterEpisode(launch TrustedTaskLaunchRecord, stratumKey string) (ExplorationEpisodeRegistration, error) {
	if _, err := l.verifyTrustedLaunch(context.Background(), launch); err != nil {
		return ExplorationEpisodeRegistration{}, err
	}
	if launch.IsBaselineControl {
		return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: baseline control session %q cannot be registered as an exploration episode", ErrCalibrationSplitContamination, launch.SessionID)
	}
	tid := launch.TaskID
	sid := launch.SessionID
	sk := strings.TrimSpace(stratumKey)
	if sk == "" {
		return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: stratumKey is required", ErrCalibrationRecordInvalid)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if existing, ok := l.bySession[sid]; ok {
		if existing.TaskID != tid || existing.StratumKey != sk || existing.PairID != launch.PairID ||
			existing.InitialFilesSHA256 != launch.InitialFilesSHA256 ||
			existing.FinalFilesSHA256 != launch.FinalFilesSHA256 || existing.VerifierPassed != launch.VerifierPassed ||
			existing.VerifierInfraFailed != launch.VerifierInfraFailed ||
			existing.AssignedArm != launch.AssignedArm || math.Abs(existing.Propensity-launch.Propensity) > 1e-9 ||
			existing.ExpectedRuns != launch.ExpectedRuns ||
			!equalEmpiricalArmReceipt(existing.ArmReceipt, launch.ArmReceipt) ||
			existing.LaunchNonce != launch.LaunchNonce || existing.EvidenceDigestSHA256 != launch.EvidenceDigestSHA256 ||
			existing.CommittedMaxSeq != launch.CommittedMaxSeq {
			return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q already immutably registered to (%s, %s); cannot rebind to (%s, %s)",
				ErrCalibrationSplitContamination, sid, existing.TaskID, existing.StratumKey, tid, sk)
		}
		return cloneRegistration(existing), nil
	}
	reg := ExplorationEpisodeRegistration{
		ManifestSHA256:       l.manifestSHA256,
		SplitID:              CalibrationSplitDev,
		TaskID:               tid,
		SessionID:            sid,
		WorkspaceDir:         launch.WorkspaceDir,
		DBPath:               launch.DBPath,
		SessionCreatedAtUTC:  launch.SessionCreatedAtUTC,
		SessionGoal:          launch.SessionGoal,
		InitialFilesSHA256:   launch.InitialFilesSHA256,
		FinalFilesSHA256:     launch.FinalFilesSHA256,
		VerifierPassed:       launch.VerifierPassed,
		VerifierInfraFailed:  launch.VerifierInfraFailed,
		PairID:               launch.PairID,
		ExpectedRuns:         launch.ExpectedRuns,
		ArmReceipt:           cloneEmpiricalArmReceipt(launch.ArmReceipt),
		EvidenceDigestSHA256: launch.EvidenceDigestSHA256,
		CommittedMaxSeq:      launch.CommittedMaxSeq,
		LaunchNonce:          launch.LaunchNonce,
		Attestation:          launch.Attestation,
		Empirical:            true,
		StratumKey:           sk,
		AssignedArm:          launch.AssignedArm,
		Propensity:           launch.Propensity,
	}
	l.bySession[sid] = cloneRegistration(reg)
	return cloneRegistration(reg), nil
}

// BuildEmpiricalOutcomeRecord constructs an authoritative NEVIExplorationOutcomeRecord for a
// registered empirical dev_calibration episode directly from its sealed live-delivered
// EmpiricalArmReceipt, reloaded authRec cutoff, launch-sealed Seatbelt external verifier outcome,
// and optional preregistered 1:1 paired-baseline launch receipt (NEVER accepting caller-supplied
// StepIndex, PreTreatmentStateDigest, VerifierPassed, or BaselinePassed; Sol R8–R10).
// When pairedBaseline is nil (or had VerifierInfraFailed), BaselinePassed remains nil so harm stays
// unidentifiable and blocks NEVI conversion fail-closed.
func (l *ExplorationEpisodeLedger) BuildEmpiricalOutcomeRecord(
	ctx context.Context,
	launch TrustedTaskLaunchRecord,
	pairedBaseline *TrustedTaskLaunchRecord,
	totalTokens int64,
	effectiveTimeMS int64,
	actualCostUSD float64,
	costKnown bool,
) (NEVIExplorationOutcomeRecord, error) {
	authRec, err := l.verifyTrustedLaunch(ctx, launch)
	if err != nil {
		return NEVIExplorationOutcomeRecord{}, err
	}
	if launch.IsBaselineControl {
		return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: baseline control session %q cannot be fitted as an exploration outcome", ErrCalibrationSplitContamination, launch.SessionID)
	}
	reg, ok := l.Lookup(launch.SessionID)
	if !ok || !reg.Empirical {
		return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: session %q is not empirically registered", ErrCalibrationSplitContamination, launch.SessionID)
	}
	if !equalEmpiricalArmReceipt(reg.ArmReceipt, launch.ArmReceipt) {
		return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: session %q ledger arm receipt mismatches sealed launch receipt (Sol R10 P1-2)", ErrCalibrationSplitContamination, launch.SessionID)
	}
	if err := verifyEmpiricalArmReceiptValid(reg.ArmReceipt); err != nil {
		return NEVIExplorationOutcomeRecord{}, fmt.Errorf("session %q: %w", launch.SessionID, err)
	}
	steps, err := ConvertPublicSessionToACISteps(authRec, PublicEvidenceOptions{})
	if err != nil {
		return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: convert authoritative session %q to ACI steps: %v", ErrCalibrationRecordInvalid, launch.SessionID, err)
	}
	stepIndex := reg.ArmReceipt.EligibleStepIndex
	if stepIndex < 1 || stepIndex > len(steps) {
		return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: sealed stepIndex=%d out of range [1..%d] for session %q", ErrCalibrationRecordInvalid, stepIndex, len(steps), launch.SessionID)
	}
	preDigest := strings.TrimSpace(steps[stepIndex-1].EvidenceDigest)
	if preDigest == "" || preDigest != reg.ArmReceipt.PreTreatmentStateDigest {
		return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: sealed preTreatmentStateDigest mismatches authoritative step %d in session %q", ErrCalibrationSplitContamination, stepIndex, launch.SessionID)
	}
	var baselinePassed *bool
	var pairedBaselineSID string
	var boundPairID string
	if pairedBaseline != nil {
		if _, err := l.verifyTrustedLaunch(ctx, *pairedBaseline); err != nil {
			return NEVIExplorationOutcomeRecord{}, fmt.Errorf("paired baseline: %w", err)
		}
		if !pairedBaseline.IsBaselineControl {
			return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: paired baseline session %q is not a BaselineControl launch", ErrCalibrationSplitContamination, pairedBaseline.SessionID)
		}
		baseReg, ok := l.lookupBaseline(pairedBaseline.SessionID)
		if !ok || !baseReg.Empirical || !baseReg.IsBaselineControl {
			return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: paired baseline session %q is not registered in ledger baseline receipts", ErrCalibrationSplitContamination, pairedBaseline.SessionID)
		}
		if reg.PairID == "" || baseReg.PairID == "" || reg.PairID != baseReg.PairID {
			return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: episode %q (pair=%q) and baseline %q (pair=%q) do not share a preregistered 1:1 PairID (Sol R10 P1-3)",
				ErrCalibrationSplitContamination, reg.SessionID, reg.PairID, baseReg.SessionID, baseReg.PairID)
		}
		pair, pok := l.lookupPair(reg.PairID)
		if !pok || pair.TaskID != reg.TaskID || pair.StratumKey != reg.StratumKey ||
			pair.ExploreSessionID != reg.SessionID || pair.BaselineSessionID != baseReg.SessionID {
			return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: preregistered pair %q does not bind explore=%q to baseline=%q",
				ErrCalibrationSplitContamination, reg.PairID, reg.SessionID, baseReg.SessionID)
		}
		if baseReg.TaskID != reg.TaskID || baseReg.SessionID == reg.SessionID {
			return NEVIExplorationOutcomeRecord{}, fmt.Errorf("%w: paired baseline session %q (task=%s) cannot pair with episode %q (task=%s)",
				ErrCalibrationSplitContamination, baseReg.SessionID, baseReg.TaskID, reg.SessionID, reg.TaskID)
		}
		if !baseReg.VerifierInfraFailed {
			bp := baseReg.VerifierPassed
			baselinePassed = &bp
			pairedBaselineSID = baseReg.SessionID
			boundPairID = reg.PairID
		}
	}
	return NEVIExplorationOutcomeRecord{
		SplitID:                 reg.SplitID,
		TaskID:                  reg.TaskID,
		SessionID:               reg.SessionID,
		StepIndex:               stepIndex,
		StratumKey:              reg.StratumKey,
		PreTreatmentStateDigest: preDigest,
		AssignedArm:             reg.AssignedArm,
		Propensity:              reg.Propensity,
		PairID:                  boundPairID,
		PairedBaselineSessionID: pairedBaselineSID,
		BaselinePassed:          baselinePassed,
		VerifierPassed:          reg.VerifierPassed,
		InfraFailed:             reg.VerifierInfraFailed,
		TotalTokens:             totalTokens,
		EffectiveTimeMS:         effectiveTimeMS,
		ActualCostUSD:           actualCostUSD,
		CostKnown:               costKnown,
	}, nil
}

// Lookup returns a defensive deep copy of the immutable registration for sessionID if present
// (preventing callers from mutating internal ledger receipts via shared pointers; Sol R10 P1-2).
func (l *ExplorationEpisodeLedger) Lookup(sessionID string) (ExplorationEpisodeRegistration, bool) {
	if l == nil {
		return ExplorationEpisodeRegistration{}, false
	}
	l.mu.Lock()
	reg, ok := l.bySession[strings.TrimSpace(sessionID)]
	l.mu.Unlock()
	if !ok {
		return ExplorationEpisodeRegistration{}, false
	}
	return cloneRegistration(reg), true
}

func (l *ExplorationEpisodeLedger) lookupBaseline(sessionID string) (ExplorationEpisodeRegistration, bool) {
	if l == nil {
		return ExplorationEpisodeRegistration{}, false
	}
	l.mu.Lock()
	reg, ok := l.byBaseline[strings.TrimSpace(sessionID)]
	l.mu.Unlock()
	if !ok {
		return ExplorationEpisodeRegistration{}, false
	}
	return cloneRegistration(reg), true
}

func (l *ExplorationEpisodeLedger) lookupPair(pairID string) (preregisteredEpisodePair, bool) {
	if l == nil {
		return preregisteredEpisodePair{}, false
	}
	l.mu.Lock()
	p, ok := l.byPair[strings.TrimSpace(pairID)]
	var cp preregisteredEpisodePair
	if ok && p != nil {
		cp = *p
	} else {
		ok = false
	}
	l.mu.Unlock()
	return cp, ok
}

// ManifestSHA256 returns the pinned manifest digest bound to this ledger.
func (l *ExplorationEpisodeLedger) ManifestSHA256() string {
	if l == nil {
		return ""
	}
	return l.manifestSHA256
}

// EvaluateControlledExplorationOpportunity binds exploration eligibility strictly to:
//  1. An immutable ExplorationEpisodeLedger pinned to a verified dev_calibration manifest (so NO
//     unbound caller taskID/stratumKey can relabel a holdout session or switch arms mid-session);
//  2. Live execution of the full GroundedACIPipeline under NEVIModeUncalibratedReal on targetRec
//     plus the exact controller Gate 8 metadata cap (`pipelineCfg.ACIConfig.MaxHintMetadataTags`);
//  3. The ledger's immutable episode-level arm assignment (Sol R1 P1-3 / Sol R2 P1-3, P2-7).
func EvaluateControlledExplorationOpportunity(
	ctx context.Context,
	ledger *ExplorationEpisodeLedger,
	pipelineCfg GroundedACIPipelineConfig,
	targetRec *PublicSessionRecord,
	stepIndex int,
) (ControlledExplorationDecision, error) {
	if ledger == nil {
		return ControlledExplorationDecision{}, fmt.Errorf("%w: nil exploration episode ledger", ErrCalibrationSplitContamination)
	}
	if ledger.simulationOnly {
		return ControlledExplorationDecision{}, fmt.Errorf("%w: simulation-only ledger cannot drive empirical controlled exploration", ErrCalibrationSplitContamination)
	}
	cfg := ledger.config
	if err := cfg.Validate(); err != nil {
		return ControlledExplorationDecision{}, err
	}
	sessionID := ""
	if targetRec != nil && targetRec.Session != nil {
		sessionID = strings.TrimSpace(targetRec.Session.ID)
	}
	reg, found := ledger.Lookup(sessionID)
	if !found || !reg.Empirical {
		return ControlledExplorationDecision{}, fmt.Errorf("%w: session %q is not empirically registered in pinned dev_calibration episode ledger", ErrCalibrationSplitContamination, sessionID)
	}
	// Verify Core workspace_binding + live SQLite launch attestation, then RELOAD the
	// authoritative PublicSessionRecord directly from reg.DBPath so caller-substituted
	// transcripts, tool outcomes, or task states can NEVER be evaluated (Sol R4 P1-3, Sol R5 P1-2).
	if canonicalFilePath(targetRec.Session.Source) != reg.DBPath {
		return ControlledExplorationDecision{}, fmt.Errorf("%w: target session source=%q does not match registered db=%q", ErrCalibrationSplitContamination, targetRec.Session.Source, reg.DBPath)
	}
	if reg.SessionCreatedAtUTC != "" && targetRec.Session.Created.UTC().Format(time.RFC3339Nano) != reg.SessionCreatedAtUTC {
		return ControlledExplorationDecision{}, fmt.Errorf("%w: target session created_at mismatch against registered launch", ErrCalibrationSplitContamination)
	}
	if targetRec.Session.Thread.Goal != reg.SessionGoal {
		return ControlledExplorationDecision{}, fmt.Errorf("%w: target session goal mismatch against registered launch", ErrCalibrationSplitContamination)
	}
	if _, _, err := ledger.verifySessionRowAttestationInSQLite(ctx, reg.DBPath, reg.SessionID, reg.TaskID, reg.WorkspaceDir, reg.InitialFilesSHA256, reg.PairID, reg.AssignedArm, reg.Propensity, reg.IsBaselineControl, reg.ExpectedRuns, reg.LaunchNonce, reg.Attestation); err != nil {
		return ControlledExplorationDecision{}, err
	}
	authRec, err := verifyAuthoritativeSessionEvidenceCutoff(reg.DBPath, reg.SessionID, reg.EvidenceDigestSHA256, reg.CommittedMaxSeq)
	if err != nil {
		return ControlledExplorationDecision{}, err
	}
	if err := verifyCallerRecordMatchesAuthoritative(targetRec, authRec); err != nil {
		return ControlledExplorationDecision{}, err
	}

	out := ControlledExplorationDecision{
		NEVIMode:                NEVIModeControlledExploration,
		NEVICalibrated:          false,
		ExplorationOnly:         true,
		ProductionWiringEnabled: false,
		SplitID:                 reg.SplitID,
		TaskID:                  reg.TaskID,
		SessionID:               reg.SessionID,
		StepIndex:               stepIndex,
		StratumKey:              reg.StratumKey,
		ProposedAuthorityLevel:  AuthorityNone,
		AutonomousRecallAllowed: true,
		ExecuteRepairAllowed:    false,
	}
	if stepIndex <= 0 {
		out.IneligibleReason = "missing_step_index"
		return out, nil
	}

	elig, _, ineligibleReason := evaluateEligibleStepOnAuthoritativeRecord(ctx, pipelineCfg, authRec, stepIndex)
	out.PreTreatmentStateDigest = elig.preDigest
	if ineligibleReason != "" {
		out.IneligibleReason = ineligibleReason
		return out, nil
	}
	candidate := elig.candidate

	// 3. Apply the ledger's immutable episode-locked arm assignment.
	out.Eligible = true
	out.AssignedArm = reg.AssignedArm
	out.AssignmentPropensity = reg.Propensity
	out.CandidateID = candidate.CandidateID
	out.CandidateVersion = candidate.CandidateVersion
	out.CandidateContentSHA256 = elig.candidateSHA

	switch reg.AssignedArm {
	case ArmAutonomousPull:
		out.AutonomousRecallAllowed = true
		out.ProposedAuthorityLevel = AuthorityNone
	case ArmACIExplore:
		out.AutonomousRecallAllowed = true
		out.EmitInterventionPayload = true
		out.ProposedAuthorityLevel = AuthorityPointHistoricalEvidence
		if candidate.AllowStrategyRecommendation && candidate.Schema != nil &&
			candidate.Schema.State == SchemaValidated &&
			candidate.VerificationPassCount >= 2 &&
			candidate.CrossScopeRevalidated &&
			!candidate.Schema.Repair.RequiresHostGate {
			out.ProposedAuthorityLevel = AuthorityRecommendRepairStrategy
		}
	case ArmTriggerMatchedPlacebo:
		out.AutonomousRecallAllowed = true
		out.EmitPlaceboPayload = true
		out.ProposedAuthorityLevel = AuthorityPointHistoricalEvidence
		if candidate.AllowStrategyRecommendation && candidate.Schema != nil &&
			candidate.Schema.State == SchemaValidated &&
			candidate.VerificationPassCount >= 2 &&
			candidate.CrossScopeRevalidated &&
			!candidate.Schema.Repair.RequiresHostGate {
			out.ProposedAuthorityLevel = AuthorityRecommendRepairStrategy
		}
	}
	return out, nil
}

type evaluatedEligibleStep struct {
	preDigest    string
	candidate    *GroundedPrecedent
	candidateSHA string
}

func evaluateEligibleStepOnAuthoritativeRecord(
	ctx context.Context,
	pipelineCfg GroundedACIPipelineConfig,
	authRec *PublicSessionRecord,
	stepIndex int,
) (evaluatedEligibleStep, int, string) {
	forcedCfg := pipelineCfg
	forcedCfg.NEVIMode = NEVIModeUncalibratedReal
	if ctx == nil {
		ctx = context.Background()
	}
	pipeRes, err := RunGroundedSessionPipeline(ctx, forcedCfg, authRec)
	if err != nil {
		return evaluatedEligibleStep{}, 0, fmt.Sprintf("grounded_pipeline_failed:%v", err)
	}
	var step *GroundedStepResult
	for i := range pipeRes.Steps {
		if pipeRes.Steps[i].StepIndex == stepIndex {
			step = &pipeRes.Steps[i]
			break
		}
	}
	if step == nil {
		return evaluatedEligibleStep{}, len(pipeRes.Steps), "step_not_found_in_grounded_pipeline"
	}
	preDigest := strings.TrimSpace(step.StepInput.EvidenceDigest)
	if preDigest == "" {
		return evaluatedEligibleStep{}, len(pipeRes.Steps), "missing_pretreatment_state_digest"
	}
	res := evaluatedEligibleStep{preDigest: preDigest}
	if !step.L2SnapshotConsistent {
		return res, len(pipeRes.Steps), "l2_snapshot_inconsistent_fail_closed"
	}
	if step.Decision.Decision != ACIInsufficientEvidence || step.Decision.ReasonCode != ReasonNEVIUnknownOrInsufficient {
		return res, len(pipeRes.Steps), fmt.Sprintf("blocked_by_hard_gate:%s(%s)", step.Decision.Decision, step.Decision.ReasonCode)
	}
	var candidate *GroundedPrecedent
	for i := range forcedCfg.Precedents {
		p := &forcedCfg.Precedents[i]
		if p.CandidateID == step.Decision.CandidateID && p.CandidateVersion == step.Decision.CandidateVersion {
			candidate = p
			break
		}
	}
	if candidate == nil || candidate.CandidateID == "" || candidate.Poisoned || candidate.VersionStatus == VersionConfirmedStale {
		return res, len(pipeRes.Steps), "evaluated_candidate_missing_poisoned_or_stale"
	}
	if !candidate.Locator.Valid() {
		return res, len(pipeRes.Steps), "invalid_candidate_locator_envelope"
	}
	// Reuse the controller's exact Gate 8 MaxHintMetadataTags cap (no independent override; Sol R2 P2-7).
	cleanTags, err := ValidateACIMetadataTags(candidate.MetadataTags, forcedCfg.ACIConfig.MaxHintMetadataTags)
	if err != nil {
		return res, len(pipeRes.Steps), "gate8_metadata_policy_rejected"
	}
	if label, ok := buildACIStructuralLabel(candidate.ErrorClass, cleanTags); !ok || !ValidStructuralLabel(label) {
		return res, len(pipeRes.Steps), "gate8_structural_label_rejected"
	}
	res.candidate = candidate
	res.candidateSHA = groundedCandidateContentDigest(*candidate)
	return res, len(pipeRes.Steps), ""
}

// loadAuthoritativePublicSessionRecord reloads a single session's authoritative public execution
// record directly from SQLite and fails closed if missing or fenced.
func loadAuthoritativePublicSessionRecord(dbPath, sessionID string) (*PublicSessionRecord, error) {
	loadedRecs, err := LoadPublicSessionRecordsFromSQLite(dbPath, false)
	if err != nil {
		return nil, fmt.Errorf("%w: reload authoritative session db %q: %v", ErrCalibrationSplitContamination, dbPath, err)
	}
	for _, r := range loadedRecs {
		if r != nil && r.Session != nil && r.Session.ID == sessionID {
			if r.SessionFenced {
				return nil, fmt.Errorf("%w: registered session %q is fenced/withdrawn", ErrPublicSessionFenced, sessionID)
			}
			return r, nil
		}
	}
	return nil, fmt.Errorf("%w: registered session %q missing from authoritative db %q", ErrCalibrationSplitContamination, sessionID, dbPath)
}

// computeAuthoritativeSessionEvidenceDigest computes a canonical SHA-256 digest and committed max
// sequence over the session's complete public evidence (messages, tool calls, committed task states,
// step bindings, privacy/provenance flags, and derived ACI steps) so post-launch worktree runs or
// appended turns cannot bypass launch attestation (Sol R7 P1-1).
func computeAuthoritativeSessionEvidenceDigest(rec *PublicSessionRecord) (digest string, maxSeq int64, err error) {
	if rec == nil || rec.Session == nil {
		return "", 0, fmt.Errorf("%w: nil session record", ErrCalibrationSplitContamination)
	}
	steps, err := ConvertPublicSessionToACISteps(rec, PublicEvidenceOptions{})
	if err != nil {
		return "", 0, fmt.Errorf("%w: convert authoritative steps: %v", ErrCalibrationSplitContamination, err)
	}
	maxSeq = int64(len(rec.Session.Msgs))
	for _, ts := range rec.TaskStates {
		if ts.CommittedAtSeq > maxSeq {
			maxSeq = ts.CommittedAtSeq
		}
	}
	for seqKey := range rec.AssistantSeqTaskStateBounds {
		if seqKey > maxSeq {
			maxSeq = seqKey
		}
	}
	for _, st := range steps {
		if st.EvidenceAudit != nil && st.EvidenceAudit.MaxCommittedSeq > maxSeq {
			maxSeq = st.EvidenceAudit.MaxCommittedSeq
		}
	}
	payload := struct {
		SessionID                   string                               `json:"sessionId"`
		SessionFenced               bool                                 `json:"sessionFenced"`
		HasTaskStates               bool                                 `json:"hasTaskStates"`
		HasJournal                  bool                                 `json:"hasJournal"`
		HasAgentSteps               bool                                 `json:"hasAgentSteps"`
		ProvenanceSources           []string                             `json:"provenanceSources,omitempty"`
		Msgs                        any                                  `json:"msgs,omitempty"`
		Calls                       any                                  `json:"calls,omitempty"`
		TaskStates                  []PublicTaskStateSnapshot            `json:"taskStates,omitempty"`
		AssistantSeqTaskStateBounds map[int64]PublicStepTaskStateBinding `json:"assistantSeqTaskStateBounds,omitempty"`
		ACISteps                    []ACIStepInput                       `json:"aciSteps,omitempty"`
	}{
		SessionID:                   rec.Session.ID,
		SessionFenced:               rec.SessionFenced,
		HasTaskStates:               rec.HasTaskStates,
		HasJournal:                  rec.HasJournal,
		HasAgentSteps:               rec.HasAgentSteps,
		ProvenanceSources:           rec.Session.ProvenanceSources,
		TaskStates:                  rec.TaskStates,
		AssistantSeqTaskStateBounds: rec.AssistantSeqTaskStateBounds,
		ACISteps:                    steps,
	}
	if len(rec.Session.Msgs) > 0 {
		payload.Msgs = rec.Session.Msgs
	}
	if len(rec.Session.Calls) > 0 {
		payload.Calls = rec.Session.Calls
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", 0, fmt.Errorf("%w: marshal authoritative evidence digest: %v", ErrCalibrationSplitContamination, err)
	}
	return sha256Hex(string(raw)), maxSeq, nil
}

// verifyAuthoritativeSessionEvidenceCutoff reloads the authoritative SQLite record for sessionID
// and verifies it matches the exact launcher-sealed evidence digest and max committed sequence
// cutoff, rejecting any post-launch reopen/worktree-attach/run/remove contamination (Sol R7 P1-1).
func verifyAuthoritativeSessionEvidenceCutoff(dbPath, sessionID, wantDigest string, wantMaxSeq int64) (*PublicSessionRecord, error) {
	if strings.TrimSpace(wantDigest) == "" {
		return nil, fmt.Errorf("%w: missing sealed evidence digest cutoff for session %q", ErrCalibrationSplitContamination, sessionID)
	}
	authRec, err := loadAuthoritativePublicSessionRecord(dbPath, sessionID)
	if err != nil {
		return nil, err
	}
	gotDigest, gotMaxSeq, err := computeAuthoritativeSessionEvidenceDigest(authRec)
	if err != nil {
		return nil, err
	}
	if gotDigest != wantDigest || gotMaxSeq != wantMaxSeq {
		return nil, fmt.Errorf("%w: session %q committed evidence (maxSeq=%d, digest=%s) diverged from launcher-sealed cutoff (maxSeq=%d, digest=%s)",
			ErrCalibrationSplitContamination, sessionID, gotMaxSeq, gotDigest, wantMaxSeq, wantDigest)
	}
	return authRec, nil
}

// verifyCallerRecordMatchesAuthoritative verifies that the caller-supplied PublicSessionRecord
// matches the freshly reloaded authoritative SQLite record across transcript messages, tool calls,
// committed task states, step bindings, and privacy/provenance flags so a caller can NEVER attach
// a registered dev session header to holdout or fabricated evidence (Sol R5 P1-2).
func verifyCallerRecordMatchesAuthoritative(caller, auth *PublicSessionRecord) error {
	if caller == nil || caller.Session == nil || auth == nil || auth.Session == nil {
		return fmt.Errorf("%w: nil session record in authoritative comparison", ErrCalibrationSplitContamination)
	}
	if caller.Session.ID != auth.Session.ID {
		return fmt.Errorf("%w: caller sessionId=%q mismatches authoritative sessionId=%q", ErrCalibrationSplitContamination, caller.Session.ID, auth.Session.ID)
	}
	if caller.SessionFenced != auth.SessionFenced ||
		caller.HasTaskStates != auth.HasTaskStates ||
		caller.HasJournal != auth.HasJournal ||
		caller.HasAgentSteps != auth.HasAgentSteps {
		return fmt.Errorf("%w: caller session flags mismatch authoritative sqlite record for session %q", ErrCalibrationSplitContamination, auth.Session.ID)
	}
	if len(caller.Session.Msgs) != len(auth.Session.Msgs) ||
		len(caller.Session.Calls) != len(auth.Session.Calls) ||
		len(caller.TaskStates) != len(auth.TaskStates) ||
		len(caller.AssistantSeqTaskStateBounds) != len(auth.AssistantSeqTaskStateBounds) ||
		len(caller.Session.ProvenanceSources) != len(auth.Session.ProvenanceSources) {
		return fmt.Errorf("%w: caller session transcript/calls/taskStates length mismatch against authoritative sqlite record for session %q", ErrCalibrationSplitContamination, auth.Session.ID)
	}
	compareJSON := func(label string, a, b any) error {
		ba, err := json.Marshal(a)
		if err != nil {
			return fmt.Errorf("%w: marshal caller %s: %v", ErrCalibrationSplitContamination, label, err)
		}
		bb, err := json.Marshal(b)
		if err != nil {
			return fmt.Errorf("%w: marshal authoritative %s: %v", ErrCalibrationSplitContamination, label, err)
		}
		if string(ba) != string(bb) {
			return fmt.Errorf("%w: caller %s tampered or diverged from authoritative sqlite record for session %q", ErrCalibrationSplitContamination, label, auth.Session.ID)
		}
		return nil
	}
	if len(caller.Session.Msgs) > 0 {
		if err := compareJSON("messages", caller.Session.Msgs, auth.Session.Msgs); err != nil {
			return err
		}
	}
	if len(caller.Session.Calls) > 0 {
		if err := compareJSON("calls", caller.Session.Calls, auth.Session.Calls); err != nil {
			return err
		}
	}
	if len(caller.TaskStates) > 0 {
		if err := compareJSON("taskStates", caller.TaskStates, auth.TaskStates); err != nil {
			return err
		}
	}
	if len(caller.AssistantSeqTaskStateBounds) > 0 {
		if err := compareJSON("assistantSeqTaskStateBounds", caller.AssistantSeqTaskStateBounds, auth.AssistantSeqTaskStateBounds); err != nil {
			return err
		}
	}
	if len(caller.Session.ProvenanceSources) > 0 {
		if err := compareJSON("provenanceSources", caller.Session.ProvenanceSources, auth.Session.ProvenanceSources); err != nil {
			return err
		}
	}
	callerSteps, err := ConvertPublicSessionToACISteps(caller, PublicEvidenceOptions{})
	if err != nil {
		return fmt.Errorf("%w: convert caller steps: %v", ErrCalibrationSplitContamination, err)
	}
	authSteps, err := ConvertPublicSessionToACISteps(auth, PublicEvidenceOptions{})
	if err != nil {
		return fmt.Errorf("%w: convert authoritative steps: %v", ErrCalibrationSplitContamination, err)
	}
	return compareJSON("aciSteps", callerSteps, authSteps)
}

func assignPreRegisteredExplorationArm(cfg ControlledExplorationConfig, taskID, sessionID string) (ExplorationArm, float64) {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s", cfg.RandomizationSeed, cfg.SplitID, taskID, sessionID)
	sum := h.Sum(nil)
	u := float64(binary.BigEndian.Uint64(sum[:8])) / float64(^uint64(0))

	c1 := cfg.ExplorePropensity
	c2 := c1 + cfg.PlaceboPropensity
	switch {
	case u < c1:
		return ArmACIExplore, cfg.ExplorePropensity
	case u < c2:
		return ArmTriggerMatchedPlacebo, cfg.PlaceboPropensity
	default:
		return ArmAutonomousPull, cfg.PullPropensity
	}
}

func lookupManifestTaskSplit(m Phase3CorpusManifest, taskID string) (CalibrationSplitID, bool) {
	for _, t := range m.Tasks {
		if t.TaskID == taskID {
			return t.Split, true
		}
	}
	return "", false
}

func groundedCandidateContentDigest(p GroundedPrecedent) string {
	payload := struct {
		CandidateID                 string                  `json:"candidateId"`
		CandidateVersion            string                  `json:"candidateVersion"`
		Locator                     HintLocator             `json:"locator"`
		ErrorClass                  string                  `json:"errorClass"`
		Schema                      *DiagnosticRepairSchema `json:"schema,omitempty"`
		VersionStatus               ACIVersionStatus        `json:"versionStatus"`
		VerificationPassCount       int                     `json:"verificationPassCount"`
		CrossScopeRevalidated       bool                    `json:"crossScopeRevalidated"`
		MetadataTags                []string                `json:"metadataTags,omitempty"`
		AllowStrategyRecommendation bool                    `json:"allowStrategyRecommendation"`
	}{
		CandidateID:                 p.CandidateID,
		CandidateVersion:            p.CandidateVersion,
		Locator:                     p.Locator,
		ErrorClass:                  p.ErrorClass,
		Schema:                      p.Schema,
		VersionStatus:               p.VersionStatus,
		VerificationPassCount:       p.VerificationPassCount,
		CrossScopeRevalidated:       p.CrossScopeRevalidated,
		MetadataTags:                p.MetadataTags,
		AllowStrategyRecommendation: p.AllowStrategyRecommendation,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// NEVIExplorationOutcomeRecord is one episode-level dev-calibration observation combining
// pre-treatment state, episode-locked assignment propensity, adoption telemetry, paired baseline
// outcome (for explicit harm-event identification), independent external Verifier outcome, and
// primary efficiency/cost metrics (ACI-P3-03).
type NEVIExplorationOutcomeRecord struct {
	SplitID                 CalibrationSplitID `json:"splitId"`
	TaskID                  string             `json:"taskId"`
	SessionID               string             `json:"sessionId"`
	StepIndex               int                `json:"stepIndex"`
	StratumKey              string             `json:"stratumKey"`
	PreTreatmentStateDigest string             `json:"preTreatmentStateDigest"`
	AssignedArm             ExplorationArm     `json:"assignedArm"`
	Propensity              float64            `json:"propensity"`
	Adopted                 bool               `json:"adopted"`
	PairID                  string             `json:"pairId,omitempty"`
	PairedBaselineSessionID string             `json:"pairedBaselineSessionId,omitempty"`
	BaselinePassed          *bool              `json:"baselinePassed,omitempty"` // paired un-intervened baseline pass outcome for harm event H = 1[base=true & treat=false]
	VerifierPassed          bool               `json:"verifierPassed"`
	TotalTokens             int64              `json:"totalTokens"`
	EffectiveTimeMS         int64              `json:"effectiveTimeMs"`
	ActualCostUSD           float64            `json:"actualCostUsd"`
	CostKnown               bool               `json:"costKnown"`
	InfraFailed             bool               `json:"infraFailed,omitempty"`
}

// NEVICalibrationFitConfig defines conservative statistical confidence & minimum-sample rules for
// transforming dev_calibration exploration logs into frozen NEVI parameter intervals.
type NEVICalibrationFitConfig struct {
	Alpha                      float64                     `json:"alpha"`                      // two-sided significance level, default 0.05
	MinSamplesPerArmPerStratum int                         `json:"minSamplesPerArmPerStratum"` // cold-start guard (independent episodes), default 20
	TaskSuccessValueTokens     float64                     `json:"taskSuccessValueTokens"`     // unified token equivalent V_task (>0)
	MaxAllowedHarmRateUpper    float64                     `json:"maxAllowedHarmRateUpper"`    // safety cap on U_harm (unified 0.10 across code & docs 28/33)
	BaselineControlArm         ExplorationArm              `json:"baselineControlArm"`         // ArmAutonomousPull (default)
	ExplorationConfig          ControlledExplorationConfig `json:"explorationConfig"`          // preregistered assignment config used to verify every record's arm & propensity
	CorpusManifestSHA256       string                      `json:"corpusManifestSha256,omitempty"`
}

// DefaultNEVICalibrationFitConfig returns conservative cold-start calibration parameters aligned
// verbatim with Protocol v2 (`28-aci-future-4arm-evaluation-design.md`, cap = 0.10).
func DefaultNEVICalibrationFitConfig(seed string) NEVICalibrationFitConfig {
	return NEVICalibrationFitConfig{
		Alpha:                      0.05,
		MinSamplesPerArmPerStratum: 20,
		TaskSuccessValueTokens:     20000.0,
		MaxAllowedHarmRateUpper:    0.10,
		BaselineControlArm:         ArmAutonomousPull,
		ExplorationConfig:          DefaultControlledExplorationConfig(seed),
	}
}

// Validate checks every statistical and safety bound in NEVICalibrationFitConfig fail-closed.
func (cfg NEVICalibrationFitConfig) Validate() error {
	if math.IsNaN(cfg.Alpha) || math.IsInf(cfg.Alpha, 0) || cfg.Alpha <= 0 || cfg.Alpha >= 0.5 {
		return errors.New("nevi calibration: alpha must be finite and in (0, 0.5)")
	}
	if cfg.MinSamplesPerArmPerStratum <= 0 {
		return errors.New("nevi calibration: minSamplesPerArmPerStratum must be > 0")
	}
	if math.IsNaN(cfg.TaskSuccessValueTokens) || math.IsInf(cfg.TaskSuccessValueTokens, 0) || cfg.TaskSuccessValueTokens <= 0 {
		return errors.New("nevi calibration: taskSuccessValueTokens must be finite and > 0")
	}
	if math.IsNaN(cfg.MaxAllowedHarmRateUpper) || math.IsInf(cfg.MaxAllowedHarmRateUpper, 0) || cfg.MaxAllowedHarmRateUpper <= 0 || cfg.MaxAllowedHarmRateUpper > PreregisteredMaxHarmRateUpper {
		return fmt.Errorf("nevi calibration: maxAllowedHarmRateUpper must be finite and in (0, %.2f] (preregistered protocol ceiling)", PreregisteredMaxHarmRateUpper)
	}
	if cfg.BaselineControlArm != ArmAutonomousPull {
		return fmt.Errorf("nevi calibration: baselineControlArm must be %q, got %q", ArmAutonomousPull, cfg.BaselineControlArm)
	}
	return cfg.ExplorationConfig.Validate()
}

// StratumCalibrationEstimate captures the episode-level Hajek IPW point estimates and conservative
// finite-sample intervals for one risk/problem stratum fitted exclusively on dev_calibration logs.
type StratumCalibrationEstimate struct {
	StratumKey              string      `json:"stratumKey"`
	Calibrated              bool        `json:"calibrated"`
	UncalibratedReason      string      `json:"uncalibratedReason,omitempty"`
	TreatCount              int         `json:"treatCount"`
	ControlCount            int         `json:"controlCount"`
	PlaceboCount            int         `json:"placeboCount"`
	TreatKishESS            float64     `json:"treatKishEss"`
	ControlKishESS          float64     `json:"controlKishEss"`
	AdoptionRate            float64     `json:"adoptionRate"`
	ControlPassRate         float64     `json:"controlPassRate"`
	TreatPassRate           float64     `json:"treatPassRate"`
	PassLiftPoint           float64     `json:"passLiftPoint"`
	PassLiftInterval        ACIInterval `json:"passLiftInterval"`   // [L_deltaP, U_deltaP]
	HarmIdentifiable        bool        `json:"harmIdentifiable"`   // true ONLY when paired baseline outcomes identify H = 1[base=true & treat=false]
	HarmRatePoint           float64     `json:"harmRatePoint"`      // Hajek IPW P(base=true & treat=false | treat)
	HarmRateUpperBound      float64     `json:"harmRateUpperBound"` // separate conservative upper bound on harm event H (1.0 if unidentifiable)
	TokenDeltaPoint         float64     `json:"tokenDeltaPoint"`    // E[Tok(treat)] - E[Tok(ctrl)]
	TokenDeltaInterval      ACIInterval `json:"tokenDeltaInterval"` // [L_tok, U_tok]
	EffectiveTimeDeltaMS    float64     `json:"effectiveTimeDeltaMs"`
	ActualCostKnownRatio    float64     `json:"actualCostKnownRatio"`
	ActualCostDeltaUSD      float64     `json:"actualCostDeltaUsd"`
	ConservativeNEVILowTok  float64     `json:"conservativeNeviLowTok"` // L_deltaP * V_task - max(0, U_tok)
	ConservativeNEVIHighTok float64     `json:"conservativeNeviHighTok"`
	SafetyBlocked           bool        `json:"safetyBlocked"`
}

// FrozenNEVICalibrationArtifact is the immutable, SHA-256 hashed output of dev-split calibration
// ready for independent Holdout 4-arm evaluation (NEVER fitted on holdout records).
type FrozenNEVICalibrationArtifact struct {
	SchemaVersion     string                       `json:"schemaVersion"`
	Provenance        CalibrationProvenance        `json:"provenance"`
	FittedSplitID     CalibrationSplitID           `json:"fittedSplitId"`
	SimulationOnly    bool                         `json:"simulationOnly"`
	FittedAtUTC       string                       `json:"fittedAtUtc"`
	TotalRecordsUsed  int                          `json:"totalRecordsUsed"`
	InfraExcluded     int                          `json:"infraExcluded"`
	Config            NEVICalibrationFitConfig     `json:"config"`
	Strata            []StratumCalibrationEstimate `json:"strata"`
	CalibrationSHA256 string                       `json:"calibrationSha256"`
}

// FitNEVICalibration fits conservative episode-level IPW/Hajek benefit, explicit paired harm, and
// cost intervals strictly from dev_calibration logs.
//
// Enforces:
//  1. Fail-closed validation of cfg & preregistered ExplorationConfig;
//  2. Corpus manifest split verification when manifest is provided (rejects relabeled holdout tasks);
//  3. Re-verification of every record's deterministic (AssignedArm, Propensity) against ExplorationConfig;
//  4. Episode-level deduplication on (TaskID, SessionID) independent of arm and stepIndex;
//  5. Weighted two-sample Hoeffding difference bound (no *0.5 shrinkage) + Kish ESS;
//  6. Explicit paired harm-event upper bound H = 1[BaselinePassed && !VerifierPassed] (blocks even
//     when net lift is positive if harmUpper > MaxAllowedHarmRateUpper, or fails closed if unidentifiable).
func FitNEVICalibration(
	records []NEVIExplorationOutcomeRecord,
	cfg NEVICalibrationFitConfig,
	ledger *ExplorationEpisodeLedger,
	fittedAt time.Time,
) (*FrozenNEVICalibrationArtifact, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if ledger == nil {
		return nil, fmt.Errorf("%w: pinned ExplorationEpisodeLedger is required (nil-manifest fitting forbidden)", ErrCalibrationSplitContamination)
	}
	if ledger.config != cfg.ExplorationConfig {
		return nil, fmt.Errorf("%w: fit ExplorationConfig does not match pinned ledger config", ErrCalibrationRecordInvalid)
	}
	cfg.CorpusManifestSHA256 = ledger.manifestSHA256

	byStratum := make(map[string][]NEVIExplorationOutcomeRecord)
	infraTreatByStratum := make(map[string][]NEVIExplorationOutcomeRecord)
	seenSession := make(map[string]bool, len(records))
	seenBaseline := make(map[string]bool, len(records))
	seenPair := make(map[string]bool, len(records))
	infraExcluded := 0
	for i, r := range records {
		if r.SplitID != CalibrationSplitDev {
			return nil, fmt.Errorf("%w: record[%d] has split=%q", ErrCalibrationSplitContamination, i, r.SplitID)
		}
		tid := strings.TrimSpace(r.TaskID)
		sid := strings.TrimSpace(r.SessionID)
		sk := strings.TrimSpace(r.StratumKey)
		if tid == "" || sid == "" || sk == "" {
			return nil, fmt.Errorf("%w: record[%d] missing taskId, sessionId, or stratumKey", ErrCalibrationRecordInvalid, i)
		}

		// Verify every record against its single immutable episode registration in the pinned dev ledger!
		reg, ok := ledger.Lookup(sid)
		if !ok {
			return nil, fmt.Errorf("%w: record[%d] sessionId=%q is not registered in pinned dev_calibration episode ledger", ErrCalibrationSplitContamination, i, sid)
		}
		if reg.SplitID != CalibrationSplitDev || reg.TaskID != tid || reg.StratumKey != sk {
			return nil, fmt.Errorf("%w: record[%d] (%s,%s,%s) mismatches registered dev episode (%s,%s,%s)",
				ErrCalibrationSplitContamination, i, r.SplitID, tid, sk, reg.SplitID, reg.TaskID, reg.StratumKey)
		}
		if !ledger.simulationOnly {
			if !reg.Empirical || reg.IsBaselineControl {
				return nil, fmt.Errorf("%w: record[%d] sessionId=%q lacks empirical exploration launch attestation", ErrCalibrationSplitContamination, i, sid)
			}
			if err := verifyEmpiricalArmReceiptValid(reg.ArmReceipt); err != nil {
				return nil, fmt.Errorf("record[%d] sessionId=%q: %w", i, sid, err)
			}
			if _, _, err := ledger.verifySessionRowAttestationInSQLite(context.Background(), reg.DBPath, reg.SessionID, reg.TaskID, reg.WorkspaceDir, reg.InitialFilesSHA256, reg.PairID, reg.AssignedArm, reg.Propensity, reg.IsBaselineControl, reg.ExpectedRuns, reg.LaunchNonce, reg.Attestation); err != nil {
				return nil, fmt.Errorf("record[%d]: %w", i, err)
			}
			authRec, err := verifyAuthoritativeSessionEvidenceCutoff(reg.DBPath, reg.SessionID, reg.EvidenceDigestSHA256, reg.CommittedMaxSeq)
			if err != nil {
				return nil, fmt.Errorf("record[%d]: %w", i, err)
			}
			// Bind StepIndex, PreTreatmentStateDigest, AssignedArm, VerifierPassed, InfraFailed,
			// and preregistered 1:1 paired BaselinePassed strictly to the reloaded authoritative
			// session evidence, sealed live-delivered EmpiricalArmReceipt, launch-sealed Seatbelt
			// external verifier verdict, and preregistered baseline receipt (Sol R8–R10).
			authSteps, stepErr := ConvertPublicSessionToACISteps(authRec, PublicEvidenceOptions{})
			if stepErr != nil {
				return nil, fmt.Errorf("%w: record[%d] convert authoritative session %q: %v", ErrCalibrationRecordInvalid, i, sid, stepErr)
			}
			if r.StepIndex < 1 || r.StepIndex > len(authSteps) {
				return nil, fmt.Errorf("%w: record[%d] stepIndex=%d out of authoritative range [1..%d] for session %q",
					ErrCalibrationRecordInvalid, i, r.StepIndex, len(authSteps), sid)
			}
			if r.StepIndex != reg.ArmReceipt.EligibleStepIndex {
				return nil, fmt.Errorf("%w: record[%d] stepIndex=%d mismatches sealed eligible stepIndex=%d for session %q",
					ErrCalibrationSplitContamination, i, r.StepIndex, reg.ArmReceipt.EligibleStepIndex, sid)
			}
			wantPreDigest := strings.TrimSpace(authSteps[r.StepIndex-1].EvidenceDigest)
			if wantPreDigest == "" || wantPreDigest != reg.ArmReceipt.PreTreatmentStateDigest || strings.TrimSpace(r.PreTreatmentStateDigest) != wantPreDigest {
				return nil, fmt.Errorf("%w: record[%d] preTreatmentStateDigest=%q mismatches sealed authoritative step %d digest=%q for session %q",
					ErrCalibrationSplitContamination, i, r.PreTreatmentStateDigest, r.StepIndex, wantPreDigest, sid)
			}
			if r.AssignedArm != reg.ArmReceipt.AssignedArm || math.Abs(r.Propensity-reg.ArmReceipt.Propensity) > 1e-9 {
				return nil, fmt.Errorf("%w: record[%d] arm/propensity mismatches sealed arm-execution receipt for session %q",
					ErrCalibrationSplitContamination, i, sid)
			}
			if r.VerifierPassed != reg.VerifierPassed || r.InfraFailed != reg.VerifierInfraFailed {
				return nil, fmt.Errorf("%w: record[%d] verifier outcome (passed=%t, infraFailed=%t) mismatches launch-sealed external verifier verdict (passed=%t, infraFailed=%t) for session %q",
					ErrCalibrationSplitContamination, i, r.VerifierPassed, r.InfraFailed, reg.VerifierPassed, reg.VerifierInfraFailed, sid)
			}
			if r.BaselinePassed != nil {
				baseSID := strings.TrimSpace(r.PairedBaselineSessionID)
				recPairID := strings.TrimSpace(r.PairID)
				if baseSID == "" || recPairID == "" {
					return nil, fmt.Errorf("%w: record[%d] supplies BaselinePassed without a preregistered PairID and PairedBaselineSessionID receipt (Sol R9 P1-3, Sol R10 P1-3)",
						ErrCalibrationSplitContamination, i)
				}
				if seenBaseline[baseSID] || seenPair[recPairID] {
					return nil, fmt.Errorf("%w: record[%d] reuses paired baseline %q or pair %q across multiple treatments (Sol R10 P1-3)",
						ErrCalibrationSplitContamination, i, baseSID, recPairID)
				}
				baseReg, ok := ledger.lookupBaseline(baseSID)
				if !ok || !baseReg.Empirical || !baseReg.IsBaselineControl {
					return nil, fmt.Errorf("%w: record[%d] pairedBaselineSessionId=%q is not a registered empirical BaselineControl receipt",
						ErrCalibrationSplitContamination, i, baseSID)
				}
				if reg.PairID == "" || reg.PairID != recPairID || baseReg.PairID != recPairID {
					return nil, fmt.Errorf("%w: record[%d] pairId=%q mismatches preregistered explore=%q / baseline=%q pair bindings (Sol R10 P1-3)",
						ErrCalibrationSplitContamination, i, recPairID, reg.PairID, baseReg.PairID)
				}
				pair, pok := ledger.lookupPair(recPairID)
				if !pok || pair.TaskID != reg.TaskID || pair.StratumKey != reg.StratumKey ||
					pair.ExploreSessionID != reg.SessionID || pair.BaselineSessionID != baseReg.SessionID {
					return nil, fmt.Errorf("%w: record[%d] preregistered pair %q does not bind explore=%q to baseline=%q",
						ErrCalibrationSplitContamination, i, recPairID, reg.SessionID, baseReg.SessionID)
				}
				if baseReg.TaskID != reg.TaskID || baseReg.SessionID == reg.SessionID || baseReg.VerifierInfraFailed {
					return nil, fmt.Errorf("%w: record[%d] pairedBaselineSessionId=%q is incompatible or infra-failed for episode %q (task=%s)",
						ErrCalibrationSplitContamination, i, baseSID, sid, reg.TaskID)
				}
				if _, _, err := ledger.verifySessionRowAttestationInSQLite(context.Background(), baseReg.DBPath, baseReg.SessionID, baseReg.TaskID, baseReg.WorkspaceDir, baseReg.InitialFilesSHA256, baseReg.PairID, baseReg.AssignedArm, baseReg.Propensity, baseReg.IsBaselineControl, baseReg.ExpectedRuns, baseReg.LaunchNonce, baseReg.Attestation); err != nil {
					return nil, fmt.Errorf("record[%d] paired baseline: %w", i, err)
				}
				if _, err := verifyAuthoritativeSessionEvidenceCutoff(baseReg.DBPath, baseReg.SessionID, baseReg.EvidenceDigestSHA256, baseReg.CommittedMaxSeq); err != nil {
					return nil, fmt.Errorf("record[%d] paired baseline: %w", i, err)
				}
				if *r.BaselinePassed != baseReg.VerifierPassed {
					return nil, fmt.Errorf("%w: record[%d] BaselinePassed=%t mismatches sealed paired baseline %q verdict=%t",
						ErrCalibrationSplitContamination, i, *r.BaselinePassed, baseSID, baseReg.VerifierPassed)
				}
				seenBaseline[baseSID] = true
				seenPair[recPairID] = true
			} else if strings.TrimSpace(r.PairedBaselineSessionID) != "" || strings.TrimSpace(r.PairID) != "" {
				return nil, fmt.Errorf("%w: record[%d] sets PairID/PairedBaselineSessionID without BaselinePassed", ErrCalibrationRecordInvalid, i)
			}
		}

		// Dedupe strictly per registered SessionID (independent of arm and stepIndex).
		if seenSession[sid] {
			return nil, fmt.Errorf("%w: record[%d] duplicate episode sessionId=%q (step-level pseudoreplication or multi-arm reuse blocked)", ErrCalibrationRecordInvalid, i, sid)
		}
		seenSession[sid] = true

		if r.AssignedArm != reg.AssignedArm {
			return nil, fmt.Errorf("%w: record[%d] assignedArm=%q does not match registered arm=%q", ErrCalibrationRecordInvalid, i, r.AssignedArm, reg.AssignedArm)
		}
		if math.IsNaN(r.Propensity) || math.IsInf(r.Propensity, 0) || math.Abs(r.Propensity-reg.Propensity) > 1e-9 {
			return nil, fmt.Errorf("%w: record[%d] propensity=%.6f does not match registered propensity=%.6f", ErrCalibrationRecordInvalid, i, r.Propensity, reg.Propensity)
		}
		if r.TotalTokens < 0 || r.EffectiveTimeMS < 0 || (r.CostKnown && (math.IsNaN(r.ActualCostUSD) || math.IsInf(r.ActualCostUSD, 0) || r.ActualCostUSD < 0)) {
			return nil, fmt.Errorf("%w: record[%d] negative or non-finite cost metric", ErrCalibrationRecordInvalid, i)
		}
		if r.InfraFailed {
			infraExcluded++
			// Retain unresolved treatment episodes in conservative harm accounting (Sol R2 P1-4).
			if r.AssignedArm == ArmACIExplore {
				infraTreatByStratum[sk] = append(infraTreatByStratum[sk], r)
			}
			continue
		}
		byStratum[sk] = append(byStratum[sk], r)
	}

	keySet := make(map[string]bool, len(byStratum)+len(infraTreatByStratum))
	for k := range byStratum {
		keySet[k] = true
	}
	for k := range infraTreatByStratum {
		keySet[k] = true
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	zTwoSided := normalQuantileTwoSided(cfg.Alpha)
	zOneSided := normalQuantileOneSided(cfg.Alpha)
	strata := make([]StratumCalibrationEstimate, 0, len(keys))
	for _, k := range keys {
		est := fitSingleStratum(k, byStratum[k], infraTreatByStratum[k], cfg, zTwoSided, zOneSided)
		strata = append(strata, est)
	}

	ts := fittedAt.UTC()
	if ts.IsZero() {
		ts = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	}
	prov := CalibrationProvenanceEmpirical
	if ledger.simulationOnly {
		prov = CalibrationProvenanceOfflineSimulation
	}
	art := &FrozenNEVICalibrationArtifact{
		SchemaVersion:    NEVICalibrationSchemaVersion,
		Provenance:       prov,
		FittedSplitID:    CalibrationSplitDev,
		SimulationOnly:   ledger.simulationOnly,
		FittedAtUTC:      ts.Format(time.RFC3339),
		TotalRecordsUsed: len(records) - infraExcluded,
		InfraExcluded:    infraExcluded,
		Config:           cfg,
		Strata:           strata,
	}
	raw, err := json.Marshal(art)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	art.CalibrationSHA256 = hex.EncodeToString(sum[:])
	return art, nil
}

// VerifyCalibrationArtifactHash cryptographically verifies that a FrozenNEVICalibrationArtifact
// uses current schema v3 with explicit empirical vs offline-simulation provenance, has not been
// modified after dev-split fitting, and satisfies all safety/config invariants (Sol R5 P2-4).
func VerifyCalibrationArtifactHash(art *FrozenNEVICalibrationArtifact) error {
	if art == nil || strings.TrimSpace(art.CalibrationSHA256) == "" {
		return errors.New("nevi calibration: missing artifact or sha256")
	}
	if art.SchemaVersion != NEVICalibrationSchemaVersion {
		return fmt.Errorf("%w: unsupported or legacy calibration schemaVersion=%q (required %q)", ErrCalibrationSplitContamination, art.SchemaVersion, NEVICalibrationSchemaVersion)
	}
	switch art.Provenance {
	case CalibrationProvenanceEmpirical:
		if art.SimulationOnly {
			return fmt.Errorf("%w: provenance=%q conflicts with simulationOnly=true", ErrCalibrationSplitContamination, art.Provenance)
		}
	case CalibrationProvenanceOfflineSimulation:
		if !art.SimulationOnly {
			return fmt.Errorf("%w: provenance=%q conflicts with simulationOnly=false", ErrCalibrationSplitContamination, art.Provenance)
		}
	default:
		return fmt.Errorf("%w: missing or invalid explicit calibration provenance=%q", ErrCalibrationSplitContamination, art.Provenance)
	}
	if art.FittedSplitID != CalibrationSplitDev {
		return fmt.Errorf("%w: artifact fittedSplitId=%q", ErrCalibrationSplitContamination, art.FittedSplitID)
	}
	if err := art.Config.Validate(); err != nil {
		return fmt.Errorf("nevi calibration: invalid artifact config: %w", err)
	}
	copyArt := *art
	copyArt.CalibrationSHA256 = ""
	raw, err := json.Marshal(&copyArt)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	if got != art.CalibrationSHA256 {
		return fmt.Errorf("nevi calibration: digest mismatch got=%s want=%s", got, art.CalibrationSHA256)
	}
	return nil
}

// ConvertArtifactStratumToNEVIInput converts one calibrated stratum from a cryptographically
// verified, digest-pinned EMPIRICAL v3 FrozenNEVICalibrationArtifact into an ACINEVIInput interval
// using the artifact's own pinned TaskSuccessValueTokens (Sol R1 P2-8, Carbon R1 P1-2, Sol R2 P2-7,
// Sol R4 P1-3, Sol R5 P2-4). Legacy v1/v2 and SimulationOnly artifacts are rejected fail-closed.
func ConvertArtifactStratumToNEVIInput(
	art *FrozenNEVICalibrationArtifact,
	expectedDigest string,
	stratumKey string,
) (ACINEVIInput, error) {
	unknown := ACINEVIInput{
		UtilityUnit:        "equiv_token_budget_units",
		BaseCompletionProb: ACIInterval{Known: false},
		IncrementalValue:   ACIInterval{Known: false},
	}
	if art == nil || art.SchemaVersion != NEVICalibrationSchemaVersion || art.Provenance != CalibrationProvenanceEmpirical || art.SimulationOnly {
		return unknown, fmt.Errorf("%w: empirical calibration artifact (schema=%s, provenance=%s, simulationOnly=false) required",
			ErrCalibrationSplitContamination, NEVICalibrationSchemaVersion, CalibrationProvenanceEmpirical)
	}
	return convertArtifactStratumToNEVIInputInternal(art, expectedDigest, stratumKey)
}

// ConvertSimulatedArtifactStratumToNEVIInput explicitly converts one stratum from an offline v3
// SimulationOnly calibration artifact for offline estimator validation (Sol R4 P1-3, Sol R5 P2-4).
func ConvertSimulatedArtifactStratumToNEVIInput(
	art *FrozenNEVICalibrationArtifact,
	expectedDigest string,
	stratumKey string,
) (ACINEVIInput, error) {
	unknown := ACINEVIInput{
		UtilityUnit:        "equiv_token_budget_units",
		BaseCompletionProb: ACIInterval{Known: false},
		IncrementalValue:   ACIInterval{Known: false},
	}
	if art == nil || art.SchemaVersion != NEVICalibrationSchemaVersion || art.Provenance != CalibrationProvenanceOfflineSimulation || !art.SimulationOnly {
		return unknown, fmt.Errorf("%w: offline simulation calibration artifact (schema=%s, provenance=%s, simulationOnly=true) required",
			ErrCalibrationSplitContamination, NEVICalibrationSchemaVersion, CalibrationProvenanceOfflineSimulation)
	}
	return convertArtifactStratumToNEVIInputInternal(art, expectedDigest, stratumKey)
}

func convertArtifactStratumToNEVIInputInternal(
	art *FrozenNEVICalibrationArtifact,
	expectedDigest string,
	stratumKey string,
) (ACINEVIInput, error) {
	unknown := ACINEVIInput{
		UtilityUnit:        "equiv_token_budget_units",
		BaseCompletionProb: ACIInterval{Known: false},
		IncrementalValue:   ACIInterval{Known: false},
	}
	if err := VerifyCalibrationArtifactHash(art); err != nil {
		return unknown, err
	}
	if strings.TrimSpace(expectedDigest) == "" || art.CalibrationSHA256 != strings.TrimSpace(expectedDigest) {
		return unknown, fmt.Errorf("nevi calibration: pinned digest mismatch got=%q want=%q", art.CalibrationSHA256, expectedDigest)
	}
	vTaskTokens := art.Config.TaskSuccessValueTokens
	if math.IsNaN(vTaskTokens) || math.IsInf(vTaskTokens, 0) || vTaskTokens <= 0 {
		return unknown, errors.New("nevi calibration: pinned taskSuccessValueTokens must be finite and > 0")
	}

	var est *StratumCalibrationEstimate
	for i := range art.Strata {
		if art.Strata[i].StratumKey == stratumKey {
			est = &art.Strata[i]
			break
		}
	}
	if est == nil {
		return unknown, nil
	}
	// Fail closed to UNKNOWN for uncalibrated, unidentifiable-harm, safety-blocked, unknown-interval,
	// or non-finite strata.
	if !est.Calibrated || !est.HarmIdentifiable || est.SafetyBlocked || est.HarmRateUpperBound > art.Config.MaxAllowedHarmRateUpper {
		return unknown, nil
	}
	if !est.PassLiftInterval.Known || !est.TokenDeltaInterval.Known {
		return unknown, nil
	}
	for _, f := range []float64{
		est.ControlPassRate,
		est.PassLiftInterval.Low, est.PassLiftInterval.High,
		est.TokenDeltaInterval.Low, est.TokenDeltaInterval.High,
		est.HarmRateUpperBound,
	} {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return unknown, errors.New("nevi calibration: non-finite stratum interval")
		}
	}
	if est.PassLiftInterval.Low > est.PassLiftInterval.High || est.TokenDeltaInterval.Low > est.TokenDeltaInterval.High {
		return unknown, errors.New("nevi calibration: inverted stratum interval")
	}

	baseProb := clamp01(est.ControlPassRate)
	zeroKnown := ACIInterval{Low: 0, High: 0, Known: true}
	costLow := math.Max(0, est.TokenDeltaInterval.Low)
	costHigh := math.Max(costLow, est.TokenDeltaInterval.High)
	// IncrementalValue.Low already reflects full conservative PassLiftInterval.Low * V_task;
	// HarmRateUpperBound is enforced separately via the hard SafetyBlocked circuit breaker above,
	// avoiding double subtraction inside EvaluateACINEVI (Carbon R1 P1-2).
	return ACINEVIInput{
		UtilityUnit:        "equiv_token_budget_units",
		BaseCompletionProb: ACIInterval{Low: baseProb, High: baseProb, Known: true},
		IncrementalValue: ACIInterval{
			Low:   est.PassLiftInterval.Low * vTaskTokens,
			High:  est.PassLiftInterval.High * vTaskTokens,
			Known: true,
		},
		RetrievalCost:          zeroKnown,
		DereferenceCost:        zeroKnown,
		AddedContextCost:       ACIInterval{Low: costLow, High: costHigh, Known: true},
		DisambiguationCost:     zeroKnown,
		FalseMatchRisk:         zeroKnown,
		RepeatInterventionRisk: zeroKnown,
		UncertaintyPenalty:     0,
	}, nil
}

func fitSingleStratum(stratumKey string, recs []NEVIExplorationOutcomeRecord, infraTreat []NEVIExplorationOutcomeRecord, cfg NEVICalibrationFitConfig, zTwoSided, zOneSided float64) StratumCalibrationEstimate {
	var treat, ctrl, placebo []NEVIExplorationOutcomeRecord
	for _, r := range recs {
		switch r.AssignedArm {
		case ArmACIExplore:
			treat = append(treat, r)
		case cfg.BaselineControlArm:
			ctrl = append(ctrl, r)
		case ArmTriggerMatchedPlacebo:
			placebo = append(placebo, r)
		}
	}

	est := StratumCalibrationEstimate{
		StratumKey:         stratumKey,
		TreatCount:         len(treat),
		ControlCount:       len(ctrl),
		PlaceboCount:       len(placebo),
		HarmRateUpperBound: 1.0,
		SafetyBlocked:      true,
	}
	if len(treat) < cfg.MinSamplesPerArmPerStratum || len(ctrl) < cfg.MinSamplesPerArmPerStratum {
		est.Calibrated = false
		est.UncalibratedReason = fmt.Sprintf("cold_start_insufficient_n(treat=%d,ctrl=%d,min=%d)", len(treat), len(ctrl), cfg.MinSamplesPerArmPerStratum)
		return est
	}

	// Hajek IPW weighted means, sandwich SEs, and effective squared-weight sums (1 / Kish ESS).
	pTreat, sePTreat, adoptRate, sumW2Treat := hajekBinaryIPW(treat)
	pCtrl, sePCtrl, _, sumW2Ctrl := hajekBinaryIPW(ctrl)
	tokTreat, seTokTreat := hajekContinuousIPW(treat, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.TotalTokens) })
	tokCtrl, seTokCtrl := hajekContinuousIPW(ctrl, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.TotalTokens) })
	timeTreat, _ := hajekContinuousIPW(treat, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.EffectiveTimeMS) })
	timeCtrl, _ := hajekContinuousIPW(ctrl, func(r NEVIExplorationOutcomeRecord) float64 { return float64(r.EffectiveTimeMS) })

	// Exact weighted two-sample Hoeffding difference bound:
	// sqrt( 0.5 * ln(2/alpha) * (sum(w_T^2) + sum(w_C^2)) ) without invalid *0.5 shrinkage (Carbon R1 P1-2).
	hoeffdingDiff := math.Sqrt(0.5 * math.Log(2.0/cfg.Alpha) * (sumW2Treat + sumW2Ctrl))
	seLift := math.Hypot(sePTreat, sePCtrl)
	halfLift := math.Max(zTwoSided*seLift, hoeffdingDiff)

	lift := pTreat - pCtrl
	liftLow := math.Max(-1.0, lift-halfLift)
	liftHigh := math.Min(1.0, lift+halfLift)

	// Explicit paired harm event H_i = 1[BaselinePassed_i == true && VerifierPassed_i == false]
	// bounded separately from net pass lift (Sol R1 P1-4). Unresolved InfraFailed treatment
	// episodes are retained conservatively as worst-case harm (VerifierPassed=false) so dropping
	// failing treatment runs can NEVER hide harm or unblock a stratum (Sol R2 P1-4).
	allHarmTreat := make([]NEVIExplorationOutcomeRecord, 0, len(treat)+len(infraTreat))
	allHarmTreat = append(allHarmTreat, treat...)
	for _, r := range infraTreat {
		cp := r
		cp.VerifierPassed = false // worst-case unresolved treatment outcome
		allHarmTreat = append(allHarmTreat, cp)
	}
	harmIdentifiable := true
	for _, r := range allHarmTreat {
		if r.BaselinePassed == nil {
			harmIdentifiable = false
			break
		}
	}
	harmPoint := 1.0
	harmUpper := 1.0
	if harmIdentifiable {
		pHarm, seHarm, sumW2Harm := hajekHarmIPW(allHarmTreat)
		hoeffdingHarm := math.Sqrt(0.5 * math.Log(1.0/cfg.Alpha) * sumW2Harm)
		harmPoint = pHarm
		harmUpper = clamp01(pHarm + math.Max(zOneSided*seHarm, hoeffdingHarm))
	}

	tokDelta := tokTreat - tokCtrl
	seTokDelta := math.Hypot(seTokTreat, seTokCtrl)
	tokLow := tokDelta - zTwoSided*seTokDelta
	tokHigh := tokDelta + zTwoSided*seTokDelta

	// Actual cost coverage & delta (only over records with CostKnown == true).
	var costTreatRecs, costCtrlRecs []NEVIExplorationOutcomeRecord
	knownTotal := 0
	for _, r := range treat {
		if r.CostKnown {
			knownTotal++
			costTreatRecs = append(costTreatRecs, r)
		}
	}
	for _, r := range ctrl {
		if r.CostKnown {
			knownTotal++
			costCtrlRecs = append(costCtrlRecs, r)
		}
	}
	costCoverage := float64(knownTotal) / float64(len(treat)+len(ctrl))
	costDelta := 0.0
	if len(costTreatRecs) > 0 && len(costCtrlRecs) > 0 {
		ct, _ := hajekContinuousIPW(costTreatRecs, func(r NEVIExplorationOutcomeRecord) float64 { return r.ActualCostUSD })
		cc, _ := hajekContinuousIPW(costCtrlRecs, func(r NEVIExplorationOutcomeRecord) float64 { return r.ActualCostUSD })
		costDelta = ct - cc
	}

	// Conservative NEVI lower/upper bounds in unified token units:
	// NEVI_low = L_deltaP * V_task - max(0, U_tok_overhead)
	// NEVI_high = U_deltaP * V_task - max(0, L_tok_overhead)
	neviLow := liftLow*cfg.TaskSuccessValueTokens - math.Max(0, tokHigh)
	neviHigh := liftHigh*cfg.TaskSuccessValueTokens - math.Max(0, tokLow)

	est.Calibrated = true
	if sumW2Treat > 0 {
		est.TreatKishESS = 1.0 / sumW2Treat
	}
	if sumW2Ctrl > 0 {
		est.ControlKishESS = 1.0 / sumW2Ctrl
	}
	est.AdoptionRate = adoptRate
	est.ControlPassRate = pCtrl
	est.TreatPassRate = pTreat
	est.PassLiftPoint = lift
	est.PassLiftInterval = ACIInterval{Low: liftLow, High: liftHigh, Known: true}
	est.HarmIdentifiable = harmIdentifiable
	est.HarmRatePoint = harmPoint
	est.HarmRateUpperBound = harmUpper
	est.TokenDeltaPoint = tokDelta
	est.TokenDeltaInterval = ACIInterval{Low: tokLow, High: tokHigh, Known: true}
	est.EffectiveTimeDeltaMS = timeTreat - timeCtrl
	est.ActualCostKnownRatio = costCoverage
	est.ActualCostDeltaUSD = costDelta
	est.ConservativeNEVILowTok = neviLow
	est.ConservativeNEVIHighTok = neviHigh
	// Hard harm circuit breaker: blocks whenever harm is unidentifiable OR exceeds cap,
	// regardless of whether net lift is positive (Sol R1 P1-4).
	est.SafetyBlocked = !harmIdentifiable || harmUpper > cfg.MaxAllowedHarmRateUpper
	return est
}

func hajekBinaryIPW(recs []NEVIExplorationOutcomeRecord) (mean float64, se float64, adoptRate float64, sumNormW2 float64) {
	if len(recs) == 0 {
		return 0, 0, 0, 0
	}
	var sumW, sumWY, sumWA, sumW2 float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		sumW += w
		sumW2 += w * w
		if r.VerifierPassed {
			sumWY += w
		}
		if r.Adopted {
			sumWA += w
		}
	}
	mean = sumWY / sumW
	adoptRate = sumWA / sumW
	sumNormW2 = sumW2 / (sumW * sumW)
	var sumW2Var float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		y := 0.0
		if r.VerifierPassed {
			y = 1.0
		}
		d := y - mean
		sumW2Var += w * w * d * d
	}
	variance := sumW2Var / (sumW * sumW)
	if variance < 0 {
		variance = 0
	}
	return mean, math.Sqrt(variance), adoptRate, sumNormW2
}

func hajekHarmIPW(recs []NEVIExplorationOutcomeRecord) (mean float64, se float64, sumNormW2 float64) {
	if len(recs) == 0 {
		return 1, 0, 0
	}
	var sumW, sumWH, sumW2 float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		sumW += w
		sumW2 += w * w
		if r.BaselinePassed != nil && *r.BaselinePassed && !r.VerifierPassed {
			sumWH += w
		}
	}
	mean = sumWH / sumW
	sumNormW2 = sumW2 / (sumW * sumW)
	var sumW2Var float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		h := 0.0
		if r.BaselinePassed != nil && *r.BaselinePassed && !r.VerifierPassed {
			h = 1.0
		}
		d := h - mean
		sumW2Var += w * w * d * d
	}
	variance := sumW2Var / (sumW * sumW)
	if variance < 0 {
		variance = 0
	}
	return mean, math.Sqrt(variance), sumNormW2
}

func hajekContinuousIPW(recs []NEVIExplorationOutcomeRecord, val func(NEVIExplorationOutcomeRecord) float64) (mean float64, se float64) {
	if len(recs) == 0 {
		return 0, 0
	}
	var sumW, sumWX float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		sumW += w
		sumWX += w * val(r)
	}
	mean = sumWX / sumW
	var sumW2Var float64
	for _, r := range recs {
		w := 1.0 / r.Propensity
		d := val(r) - mean
		sumW2Var += w * w * d * d
	}
	variance := sumW2Var / (sumW * sumW)
	if variance < 0 {
		variance = 0
	}
	return mean, math.Sqrt(variance)
}

func normalQuantileTwoSided(alpha float64) float64 {
	switch {
	case alpha <= 0.01:
		return 2.576
	case alpha <= 0.05:
		return 1.960
	case alpha <= 0.10:
		return 1.645
	default:
		return 1.960
	}
}

func normalQuantileOneSided(alpha float64) float64 {
	switch {
	case alpha <= 0.01:
		return 2.326
	case alpha <= 0.05:
		return 1.645
	case alpha <= 0.10:
		return 1.282
	default:
		return 1.645
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// DeterministicCalibrationSimScenario specifies one synthetic offline stratum with explicit
// baseline pass probability, conditional help probability P(treat=1 | base=0), and conditional
// harm probability P(treat=0 | base=1) used purely to validate estimator coverage, cold-start
// silence, and harm-stratum suppression (0 paid calls).
type DeterministicCalibrationSimScenario struct {
	StratumKey        string
	Samples           int
	ControlPassProb   float64
	HelpGivenFailProb float64 // P(treat passes | baseline failed)
	HarmGivenPassProb float64 // P(treat fails | baseline passed) -> explicit paired harm rate = ControlPassProb * HarmGivenPassProb
	PlaceboPassProb   float64
	ControlMeanTokens float64
	TreatTokenDelta   float64
	AdoptionProb      float64
}

// SimulateNEVICalibrationOffline generates deterministic episode-locked dev_calibration logs
// registered against the pinned Phase 3 dev_calibration corpus ledger and fits a
// FrozenNEVICalibrationArtifact (strictly offline, 0 network).
func SimulateNEVICalibrationOffline(seed string, scenarios []DeterministicCalibrationSimScenario, fitCfg NEVICalibrationFitConfig) (*FrozenNEVICalibrationArtifact, []NEVIExplorationOutcomeRecord, *ExplorationEpisodeLedger, error) {
	if err := fitCfg.Validate(); err != nil {
		return nil, nil, nil, err
	}
	manifest := BuildPhase3CorpusSpec()
	ledger, err := NewOfflineSimulationEpisodeLedger(fitCfg.ExplorationConfig, &manifest, manifest.CorpusManifestSHA256)
	if err != nil {
		return nil, nil, nil, err
	}
	var devTasks []Phase3TaskSpec
	for _, t := range manifest.Tasks {
		if t.Split == CalibrationSplitDev {
			devTasks = append(devTasks, t)
		}
	}
	var logs []NEVIExplorationOutcomeRecord
	for _, sc := range scenarios {
		for i := 0; i < sc.Samples; i++ {
			devTask := devTasks[i%len(devTasks)]
			taskID := devTask.TaskID
			sessionID := fmt.Sprintf("sess_sim_%s_%04d", sc.StratumKey, i)
			digest := fmt.Sprintf("ev_%s_%04d", sc.StratumKey, i)
			reg, err := ledger.RegisterSimulatedEpisode(taskID, sessionID, sc.StratumKey)
			if err != nil {
				return nil, nil, nil, err
			}
			arm, prop := reg.AssignedArm, reg.Propensity

			uBase := detUniform01(seed, sc.StratumKey, i, "base")
			uTreatDelta := detUniform01(seed, sc.StratumKey, i, "treat_delta")
			uPlacebo := detUniform01(seed, sc.StratumKey, i, "placebo")
			uAdopt := detUniform01(seed, sc.StratumKey, i, "adopt")
			uNoise := (detUniform01(seed, sc.StratumKey, i, "tok") - 0.5) * 400.0

			basePassed := uBase < sc.ControlPassProb
			passed := basePassed
			tok := sc.ControlMeanTokens + uNoise
			adopted := false
			switch arm {
			case ArmACIExplore:
				if basePassed {
					passed = !(uTreatDelta < sc.HarmGivenPassProb)
				} else {
					passed = uTreatDelta < sc.HelpGivenFailProb
				}
				tok = sc.ControlMeanTokens + sc.TreatTokenDelta + uNoise
				adopted = uAdopt < sc.AdoptionProb
			case ArmTriggerMatchedPlacebo:
				passed = uPlacebo < sc.PlaceboPassProb
				tok = sc.ControlMeanTokens + 150.0 + uNoise
			}
			if tok < 100 {
				tok = 100
			}
			bp := basePassed
			logs = append(logs, NEVIExplorationOutcomeRecord{
				SplitID:                 CalibrationSplitDev,
				TaskID:                  taskID,
				SessionID:               sessionID,
				StepIndex:               3,
				StratumKey:              sc.StratumKey,
				PreTreatmentStateDigest: digest,
				AssignedArm:             arm,
				Propensity:              prop,
				Adopted:                 adopted,
				BaselinePassed:          &bp,
				VerifierPassed:          passed,
				TotalTokens:             int64(math.Round(tok)),
				EffectiveTimeMS:         int64(math.Round(tok * 0.45)),
				ActualCostUSD:           tok * 0.0000003,
				CostKnown:               true,
			})
		}
	}
	art, err := FitNEVICalibration(logs, fitCfg, ledger, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		return nil, nil, nil, err
	}
	return art, logs, ledger, nil
}

func detUniform01(seed, stratum string, idx int, salt string) float64 {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%d|%s", seed, stratum, idx, salt)
	sum := h.Sum(nil)
	return float64(binary.BigEndian.Uint64(sum[:8])) / float64(^uint64(0))
}

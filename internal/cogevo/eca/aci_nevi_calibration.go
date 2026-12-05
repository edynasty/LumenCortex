package eca

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FrozenPhase3SimCalibrationSHA256 pins the exact deterministic SHA-256 digest of the canonical
// offline Phase 3 NEVI calibration simulation artifact so code, tests, and evidence reports can
// never drift out of sync (Sol R3 P2-5, Carbon R3-02).
const FrozenPhase3SimCalibrationSHA256 = "1ef150c53cb254617170be513b56b0a15843e30c50497a816e9a8cd88669312b"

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

// TrustedTaskLaunchRecord is a cryptographically sealed task-launch attestation binding one
// SessionID to its verified dev_calibration task identity, pinned corpus manifest digest, and
// ground-truth initial workspace file digest (Sol R3 P1-3). Because launchSeal is unexported and
// keyed to the ledger's private random launchKey, callers outside eca cannot forge a launch record
// or relabel a holdout workspace/session under a dev_calibration task ID.
type TrustedTaskLaunchRecord struct {
	ManifestSHA256     string             `json:"manifestSha256"`
	SplitID            CalibrationSplitID `json:"splitId"`
	TaskID             string             `json:"taskId"`
	SessionID          string             `json:"sessionId"`
	InitialFilesSHA256 string             `json:"initialFilesSha256"`
	LaunchedAtUTC      string             `json:"launchedAtUtc"`
	launchSeal         [32]byte
}

// ExplorationEpisodeRegistration is one immutable, pre-registered episode binding shared by
// exploration execution and offline calibration fitting (Sol R2 P1-3, Sol R3 P1-3).
type ExplorationEpisodeRegistration struct {
	ManifestSHA256     string             `json:"manifestSha256"`
	SplitID            CalibrationSplitID `json:"splitId"`
	TaskID             string             `json:"taskId"`
	SessionID          string             `json:"sessionId"`
	InitialFilesSHA256 string             `json:"initialFilesSha256"`
	StratumKey         string             `json:"stratumKey"`
	AssignedArm        ExplorationArm     `json:"assignedArm"`
	Propensity         float64            `json:"propensity"`
}

// ExplorationEpisodeLedger binds exploration and calibration fitting to ONE independently pinned
// dev_calibration corpus manifest, ONE private task-launch authority key, and ONE immutable
// registration per SessionID, preventing holdout workspace/session relabeling, nil-manifest TB2
// smuggling, or stratum-driven mid-session arm switching (Sol R2 P1-3, Sol R3 P1-3).
type ExplorationEpisodeLedger struct {
	config         ControlledExplorationConfig
	manifestSHA256 string
	launchKey      [32]byte
	devTaskInitSHA map[string]string
	bySession      map[string]ExplorationEpisodeRegistration
}

// NewExplorationEpisodeLedger initializes a dev-only episode ledger pinned to an independently
// supplied expectedManifestSHA256 with a private per-ledger launch attestation key.
func NewExplorationEpisodeLedger(cfg ControlledExplorationConfig, manifest *Phase3CorpusManifest, expectedManifestSHA256 string) (*ExplorationEpisodeLedger, error) {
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
	devTaskInitSHA := make(map[string]string, len(manifest.Tasks))
	for _, t := range manifest.Tasks {
		if t.Split == CalibrationSplitDev {
			devTaskInitSHA[t.TaskID] = aggregateDigestMapSHA256(t.InitialFileSHA256)
		}
	}
	return &ExplorationEpisodeLedger{
		config:         cfg,
		manifestSHA256: manifest.CorpusManifestSHA256,
		launchKey:      launchKey,
		devTaskInitSHA: devTaskInitSHA,
		bySession:      make(map[string]ExplorationEpisodeRegistration),
	}, nil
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

func (l *ExplorationEpisodeLedger) computeLaunchSeal(rec TrustedTaskLaunchRecord) [32]byte {
	h := sha256.New()
	h.Write(l.launchKey[:])
	fmt.Fprintf(h, "|%s|%s|%s|%s|%s|%s",
		rec.ManifestSHA256,
		rec.SplitID,
		rec.TaskID,
		rec.SessionID,
		rec.InitialFilesSHA256,
		rec.LaunchedAtUTC,
	)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// IssueTrustedDevTaskLaunch verifies that taskID belongs to the pinned dev_calibration split AND
// that workspaceInitialFiles matches the pinned task's exact InitialFilesSHA256 byte-for-byte
// before minting a sealed TrustedTaskLaunchRecord for sessionID (Sol R3 P1-3).
func (l *ExplorationEpisodeLedger) IssueTrustedDevTaskLaunch(
	taskID, sessionID string,
	workspaceInitialFiles map[string]string,
	launchedAt time.Time,
) (TrustedTaskLaunchRecord, error) {
	if l == nil {
		return TrustedTaskLaunchRecord{}, fmt.Errorf("%w: nil episode ledger", ErrCalibrationSplitContamination)
	}
	tid := strings.TrimSpace(taskID)
	sid := strings.TrimSpace(sessionID)
	if tid == "" || sid == "" {
		return TrustedTaskLaunchRecord{}, fmt.Errorf("%w: taskId and sessionId are required", ErrCalibrationRecordInvalid)
	}
	wantInitSHA, ok := l.devTaskInitSHA[tid]
	if !ok || wantInitSHA == "" {
		return TrustedTaskLaunchRecord{}, fmt.Errorf("%w: task %q is not a registered dev_calibration task in pinned manifest %s", ErrCalibrationSplitContamination, tid, l.manifestSHA256)
	}
	if len(workspaceInitialFiles) == 0 {
		return TrustedTaskLaunchRecord{}, fmt.Errorf("%w: empty workspace initial files for task %q", ErrCalibrationSplitContamination, tid)
	}
	gotInitSHA := aggregateFileContentsSHA256(workspaceInitialFiles)
	if gotInitSHA != wantInitSHA {
		return TrustedTaskLaunchRecord{}, fmt.Errorf("%w: workspace initial files digest=%s does not match pinned dev task %q digest=%s (holdout/tampered workspace relabeling blocked)",
			ErrCalibrationSplitContamination, gotInitSHA, tid, wantInitSHA)
	}
	ts := launchedAt.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	rec := TrustedTaskLaunchRecord{
		ManifestSHA256:     l.manifestSHA256,
		SplitID:            CalibrationSplitDev,
		TaskID:             tid,
		SessionID:          sid,
		InitialFilesSHA256: gotInitSHA,
		LaunchedAtUTC:      ts.Format(time.RFC3339Nano),
	}
	rec.launchSeal = l.computeLaunchSeal(rec)
	return rec, nil
}

// IssueTrustedDevTaskLaunchFromDir hashes all non-hidden regular files in workspaceDir on disk
// and delegates to IssueTrustedDevTaskLaunch so a holdout directory can never be relabeled as a
// dev_calibration task (Sol R3 P1-3).
func (l *ExplorationEpisodeLedger) IssueTrustedDevTaskLaunchFromDir(
	taskID, sessionID, workspaceDir string,
	launchedAt time.Time,
) (TrustedTaskLaunchRecord, error) {
	dir := strings.TrimSpace(workspaceDir)
	if dir == "" {
		return TrustedTaskLaunchRecord{}, fmt.Errorf("%w: empty workspaceDir", ErrCalibrationSplitContamination)
	}
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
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
	if err != nil {
		return TrustedTaskLaunchRecord{}, fmt.Errorf("%w: inspect workspaceDir %q: %v", ErrCalibrationSplitContamination, dir, err)
	}
	return l.IssueTrustedDevTaskLaunch(taskID, sessionID, files, launchedAt)
}

func (l *ExplorationEpisodeLedger) verifyTrustedLaunch(launch TrustedTaskLaunchRecord) error {
	if l == nil {
		return fmt.Errorf("%w: nil episode ledger", ErrCalibrationSplitContamination)
	}
	if launch.ManifestSHA256 != l.manifestSHA256 || launch.SplitID != CalibrationSplitDev {
		return fmt.Errorf("%w: launch record manifest/split mismatch", ErrCalibrationSplitContamination)
	}
	wantInitSHA, ok := l.devTaskInitSHA[launch.TaskID]
	if !ok || wantInitSHA == "" || launch.InitialFilesSHA256 != wantInitSHA {
		return fmt.Errorf("%w: launch record task %q or initialFiles digest invalid for pinned dev_calibration manifest", ErrCalibrationSplitContamination, launch.TaskID)
	}
	if strings.TrimSpace(launch.SessionID) == "" || strings.TrimSpace(launch.LaunchedAtUTC) == "" {
		return fmt.Errorf("%w: launch record missing sessionId or launchedAtUtc", ErrCalibrationRecordInvalid)
	}
	expectedSeal := l.computeLaunchSeal(launch)
	if subtle.ConstantTimeCompare(launch.launchSeal[:], expectedSeal[:]) != 1 {
		return fmt.Errorf("%w: launch record cryptographic seal invalid or forged", ErrCalibrationSplitContamination)
	}
	return nil
}

// RegisterEpisode immutably binds one SessionID strictly from a cryptographically verified
// TrustedTaskLaunchRecord issued by this ledger, assigning its arm strictly from
// (seed, split, taskID, sessionID) independent of stratumKey so stratum changes can NEVER switch
// arms and holdout sessions can NEVER be relabeled as dev tasks (Sol R2 P1-3, Sol R3 P1-3).
func (l *ExplorationEpisodeLedger) RegisterEpisode(launch TrustedTaskLaunchRecord, stratumKey string) (ExplorationEpisodeRegistration, error) {
	if err := l.verifyTrustedLaunch(launch); err != nil {
		return ExplorationEpisodeRegistration{}, err
	}
	tid := launch.TaskID
	sid := launch.SessionID
	sk := strings.TrimSpace(stratumKey)
	if sk == "" {
		return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: stratumKey is required", ErrCalibrationRecordInvalid)
	}
	if existing, ok := l.bySession[sid]; ok {
		if existing.TaskID != tid || existing.StratumKey != sk || existing.InitialFilesSHA256 != launch.InitialFilesSHA256 {
			return ExplorationEpisodeRegistration{}, fmt.Errorf("%w: session %q already immutably registered to (%s, %s); cannot rebind to (%s, %s)",
				ErrCalibrationSplitContamination, sid, existing.TaskID, existing.StratumKey, tid, sk)
		}
		return existing, nil
	}
	arm, prop := assignPreRegisteredExplorationArm(l.config, tid, sid)
	reg := ExplorationEpisodeRegistration{
		ManifestSHA256:     l.manifestSHA256,
		SplitID:            CalibrationSplitDev,
		TaskID:             tid,
		SessionID:          sid,
		InitialFilesSHA256: launch.InitialFilesSHA256,
		StratumKey:         sk,
		AssignedArm:        arm,
		Propensity:         prop,
	}
	l.bySession[sid] = reg
	return reg, nil
}

// Lookup returns the immutable registration for sessionID if present.
func (l *ExplorationEpisodeLedger) Lookup(sessionID string) (ExplorationEpisodeRegistration, bool) {
	if l == nil {
		return ExplorationEpisodeRegistration{}, false
	}
	reg, ok := l.bySession[strings.TrimSpace(sessionID)]
	return reg, ok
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
	cfg := ledger.config
	if err := cfg.Validate(); err != nil {
		return ControlledExplorationDecision{}, err
	}
	sessionID := ""
	if targetRec != nil && targetRec.Session != nil {
		sessionID = strings.TrimSpace(targetRec.Session.ID)
	}
	reg, found := ledger.Lookup(sessionID)
	if !found {
		return ControlledExplorationDecision{}, fmt.Errorf("%w: session %q is not registered in pinned dev_calibration episode ledger", ErrCalibrationSplitContamination, sessionID)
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

	// 2. Execute the real GroundedACIPipeline under NEVIModeUncalibratedReal (fail-closed) so
	// privacy/fencing, L2 snapshot consistency, L4 AvoidWhen/StructuredProbeArgs, applicability,
	// and Gate 8 metadata/dedup are genuinely verified on the exact candidate content.
	forcedCfg := pipelineCfg
	forcedCfg.NEVIMode = NEVIModeUncalibratedReal
	if ctx == nil {
		ctx = context.Background()
	}
	pipeRes, err := RunGroundedSessionPipeline(ctx, forcedCfg, targetRec)
	if err != nil {
		out.IneligibleReason = fmt.Sprintf("grounded_pipeline_failed:%v", err)
		return out, nil
	}
	var step *GroundedStepResult
	for i := range pipeRes.Steps {
		if pipeRes.Steps[i].StepIndex == stepIndex {
			step = &pipeRes.Steps[i]
			break
		}
	}
	if step == nil {
		out.IneligibleReason = "step_not_found_in_grounded_pipeline"
		return out, nil
	}
	out.PreTreatmentStateDigest = step.StepInput.EvidenceDigest
	if out.PreTreatmentStateDigest == "" {
		out.IneligibleReason = "missing_pretreatment_state_digest"
		return out, nil
	}
	if !step.L2SnapshotConsistent {
		out.IneligibleReason = "l2_snapshot_inconsistent_fail_closed"
		return out, nil
	}
	if step.Decision.Decision != ACIInsufficientEvidence || step.Decision.ReasonCode != ReasonNEVIUnknownOrInsufficient {
		out.IneligibleReason = fmt.Sprintf("blocked_by_hard_gate:%s(%s)", step.Decision.Decision, step.Decision.ReasonCode)
		return out, nil
	}

	// Bind directly to the exact evaluated candidate inside forcedCfg.Precedents.
	var candidate *GroundedPrecedent
	for i := range forcedCfg.Precedents {
		p := &forcedCfg.Precedents[i]
		if p.CandidateID == step.Decision.CandidateID && p.CandidateVersion == step.Decision.CandidateVersion {
			candidate = p
			break
		}
	}
	if candidate == nil || candidate.CandidateID == "" || candidate.Poisoned || candidate.VersionStatus == VersionConfirmedStale {
		out.IneligibleReason = "evaluated_candidate_missing_poisoned_or_stale"
		return out, nil
	}
	if !candidate.Locator.Valid() {
		out.IneligibleReason = "invalid_candidate_locator_envelope"
		return out, nil
	}
	// Reuse the controller's exact Gate 8 MaxHintMetadataTags cap (no independent override; Sol R2 P2-7).
	cleanTags, err := ValidateACIMetadataTags(candidate.MetadataTags, forcedCfg.ACIConfig.MaxHintMetadataTags)
	if err != nil {
		out.IneligibleReason = "gate8_metadata_policy_rejected"
		return out, nil
	}
	if label, ok := buildACIStructuralLabel(candidate.ErrorClass, cleanTags); !ok || !ValidStructuralLabel(label) {
		out.IneligibleReason = "gate8_structural_label_rejected"
		return out, nil
	}

	// 3. Apply the ledger's immutable episode-locked arm assignment.
	out.Eligible = true
	out.AssignedArm = reg.AssignedArm
	out.AssignmentPropensity = reg.Propensity
	out.CandidateID = candidate.CandidateID
	out.CandidateVersion = candidate.CandidateVersion
	out.CandidateContentSHA256 = groundedCandidateContentDigest(*candidate)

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
	FittedSplitID     CalibrationSplitID           `json:"fittedSplitId"`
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
	art := &FrozenNEVICalibrationArtifact{
		SchemaVersion:    "aci-nevi-calibration-v2",
		FittedSplitID:    CalibrationSplitDev,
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
// has not been modified after dev-split fitting and satisfies all safety/config invariants.
func VerifyCalibrationArtifactHash(art *FrozenNEVICalibrationArtifact) error {
	if art == nil || strings.TrimSpace(art.CalibrationSHA256) == "" {
		return errors.New("nevi calibration: missing artifact or sha256")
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
// verified, digest-pinned FrozenNEVICalibrationArtifact into an ACINEVIInput interval using the
// artifact's own pinned TaskSuccessValueTokens (Sol R1 P2-8, Carbon R1 P1-2, Sol R2 P2-7).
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
	ledger, err := NewExplorationEpisodeLedger(fitCfg.ExplorationConfig, &manifest, manifest.CorpusManifestSHA256)
	if err != nil {
		return nil, nil, nil, err
	}
	var devTasks []Phase3TaskSpec
	for _, t := range manifest.Tasks {
		if t.Split == CalibrationSplitDev {
			devTasks = append(devTasks, t)
		}
	}
	launchBaseTime := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	var logs []NEVIExplorationOutcomeRecord
	for _, sc := range scenarios {
		for i := 0; i < sc.Samples; i++ {
			devTask := devTasks[i%len(devTasks)]
			taskID := devTask.TaskID
			sessionID := fmt.Sprintf("sess_sim_%s_%04d", sc.StratumKey, i)
			digest := fmt.Sprintf("ev_%s_%04d", sc.StratumKey, i)
			launch, err := ledger.IssueTrustedDevTaskLaunch(taskID, sessionID, devTask.InitialFiles, launchBaseTime)
			if err != nil {
				return nil, nil, nil, err
			}
			reg, err := ledger.RegisterEpisode(launch, sc.StratumKey)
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

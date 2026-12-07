package eca

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
	"github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

const (
	// StageASchemaVersion identifies the durable Phase 0 preregistration and budget-accounting
	// schema for ACI Stage A Option A.
	StageASchemaVersion = "aci-stage-a-prereg-v3"

	// StageAOptionA identifies the 1x paired pilot option (2 handshake + 8 A.1 + <=8 A.2 = 18
	// logical runs).
	StageAOptionA = "option_a_1x_paired"

	// StageAModelDeepSeekV41Flash pins the sole authorized Stage A target model per Owner
	// 2026-12-06 route rebinding (gateway alias on https://ai.edynasty.asia/v1; underlying
	// -1017 checkpoint is NOT independently attested). Legacy -1017, combo/*, economy, and
	// sg variants are all rejected fail-closed.
	StageAModelDeepSeekV41Flash = "deepseek-v4.1-flash"

	// Real finite Option A execution bounds (never cumulative USD/request/token kill switches).
	StageAConcurrency             = 1
	StageATaskTimeoutSeconds      = 300
	StageAMaxSteps                = 16
	StageAMaxHandshakeRuns        = 2
	StageADevTaskCount            = 8
	StageAMaxLogicalRunsOptionA   = 18 // 2 handshake + 8 A.1 baseline + <=8 A.2 exploration
	StageAMaxInfraRecoveryPerTask = 2
	StageAMaxHandshakeTokenDelta  = 2

	// Strict Stage A.1 -> A.2 early-stopping bounds (0-1/8 STOP; 2-6/8 ALLOW A.2; 7-8/8 STOP).
	StageAEarlyStopMinPasses = 2
	StageAEarlyStopMaxPasses = 6

	// Non-binding planning estimates for Option A (explicitly NOT hard abort caps).
	StageAEstimatedRequestsRange   = "110-200"
	StageAEstimatedTokensRange     = "0.8M-1.6M"
	StageAEstimatedCatalogUSDRange = "$0.25-$1.20"
)

// StageAPhase identifies the execution phase of a Stage A attempt.
type StageAPhase string

const (
	StageAPhaseHandshake  StageAPhase = "handshake"
	StageAPhaseBaselineA1 StageAPhase = "baseline"
	StageAPhaseExploreA2  StageAPhase = "exploration"
)

// StageABaselineGateStatus captures the deterministic Stage A.1 early-stopping verdict.
type StageABaselineGateStatus string

const (
	StageABaselineGatePending        StageABaselineGateStatus = "pending"
	StageABaselineGateStoppedFloor   StageABaselineGateStatus = "stopped_floor"
	StageABaselineGateAllowA2        StageABaselineGateStatus = "allow_a2"
	StageABaselineGateStoppedCeiling StageABaselineGateStatus = "stopped_ceiling"
)

// StageAAttemptStatus tracks durable attempt lifecycle states. Failed and interrupted rows are
// preserved permanently and never overwritten or silently dropped.
type StageAAttemptStatus string

const (
	StageAAttemptInFlight    StageAAttemptStatus = "in_flight"
	StageAAttemptCompleted   StageAAttemptStatus = "completed"
	StageAAttemptInfraFailed StageAAttemptStatus = "infra_failed"
	StageAAttemptInterrupted StageAAttemptStatus = "interrupted"
)

// StageARequestStatus tracks per-request metering lifecycle states.
type StageARequestStatus string

const (
	StageARequestAttempted   StageARequestStatus = "attempted"
	StageARequestForwarded   StageARequestStatus = "forwarded"
	StageARequestSucceeded   StageARequestStatus = "succeeded"
	StageARequestFailed      StageARequestStatus = "failed"
	StageARequestUnconfirmed StageARequestStatus = "unconfirmed"
)

// StageAFailureClass classifies attempt/request failure causes so recovery retries are permitted
// ONLY for verified infrastructure failures and strictly blocked on normal Verifier failures.
type StageAFailureClass string

const (
	StageAFailureHTTP5xx            StageAFailureClass = "http_5xx"
	StageAFailureSSETruncation      StageAFailureClass = "sse_truncation"
	StageAFailureEOF                StageAFailureClass = "eof"
	StageAFailureMalformedDSML      StageAFailureClass = "malformed_dsml"
	StageAFailureConnectionReset    StageAFailureClass = "connection_reset"
	StageAFailureRateLimit429       StageAFailureClass = "rate_limit_429_exhausted"
	StageAFailureEnvSetup           StageAFailureClass = "env_setup_failure"
	StageAFailureProcessInterrupted StageAFailureClass = "process_interrupted"
	StageAFailureVerifierInfra      StageAFailureClass = "verifier_infra_failed"

	// Non-recoverable outcomes (auto-recovery strictly forbidden).
	StageAFailureVerifierFailed   StageAFailureClass = "verifier_failed"
	StageAFailureNormalCompletion StageAFailureClass = "normal_completion"
)

// IsRecoverableInfraFailure returns true ONLY for verified upstream/environment infrastructure
// failures eligible for bounded (<= 2 per task) auditable recovery retries.
func (c StageAFailureClass) IsRecoverableInfraFailure() bool {
	switch c {
	case StageAFailureHTTP5xx,
		StageAFailureSSETruncation,
		StageAFailureEOF,
		StageAFailureMalformedDSML,
		StageAFailureConnectionReset,
		StageAFailureRateLimit429,
		StageAFailureEnvSetup,
		StageAFailureVerifierInfra,
		StageAFailureProcessInterrupted:
		return true
	default:
		return false
	}
}

var (
	ErrStageANoValidAuthorization        = errors.New("aci stage a: valid one-time Owner authorization record is required before any paid request")
	ErrStageAPreregistrationInvalid      = errors.New("aci stage a: invalid Phase 0 preregistration specification")
	ErrStageAPreregistrationTampered     = errors.New("aci stage a: preregistration state or digest integrity verification failed")
	ErrStageATemplatesAlreadyFrozen      = errors.New("aci stage a: prompt/placebo templates are already frozen; revisions forbidden")
	ErrStageATemplatesNotFrozen          = errors.New("aci stage a: prompt/placebo templates must be frozen after tokenizer handshake before first baseline")
	ErrStageAHandshakeDeltaExceeded      = errors.New("aci stage a: tokenizer handshake |tok(placebo)-tok(hint)| exceeds +-2 token limit")
	ErrStageAHoldoutForbidden            = errors.New("aci stage a: validation_holdout tasks (P3-HOLD-01..08) are permanently forbidden in Stage A")
	ErrStageAConcurrencyViolation        = errors.New("aci stage a: concurrency limit (1) violated; another attempt is already in-flight")
	ErrStageADuplicateBaseline           = errors.New("aci stage a: duplicate baseline launch forbidden for preregistered PairID")
	ErrStageADuplicateExploration        = errors.New("aci stage a: duplicate exploration launch forbidden for preregistered PairID")
	ErrStageADuplicateRequest            = errors.New("aci stage a: duplicate requestId submission rejected")
	ErrStageAAttemptAlreadySettled       = errors.New("aci stage a: attempt is already settled and immutable")
	ErrStageABaselineIncomplete          = errors.New("aci stage a: all 8 Stage A.1 baseline tasks must settle before evaluating gate or starting Stage A.2")
	ErrStageABaselineGateBlocked         = errors.New("aci stage a: Stage A.1 early-stopping gate blocked Stage A.2 execution")
	ErrStageASelectiveA2Forbidden        = errors.New("aci stage a: selective per-task Stage A.2 execution or cherry-picking is forbidden")
	ErrStageAArmMutationForbidden        = errors.New("aci stage a: frozen Phase 0 exploration arm cannot be modified after preregistration")
	ErrStageARecoveryForbiddenOnVerifier = errors.New("aci stage a: recovery retry is strictly forbidden for normal completion with Verifier failure")
	ErrStageARecoveryExhausted           = errors.New("aci stage a: per-task infrastructure recovery retry budget (<= 2) exhausted")
	ErrStageAUnconfirmedAccountingLocked = errors.New("aci stage a: unconfirmed request usage lock active; reconcile before launching new requests")
	ErrStageAPersistenceHalted           = errors.New("aci stage a: store halted fail-closed after SQLite persistence failure")
	ErrStageAInterruptedAttemptPending   = errors.New("aci stage a: interrupted in-flight attempt from prior process must be reconciled before continuing")
	ErrStageAUnauthorizedHardCap         = errors.New("aci stage a: unauthorized cumulative monetary/request/token hard cap violates Owner 2026-11-03 budget policy")
	ErrStageALogicalRunLimitExceeded     = errors.New("aci stage a: Stage A Option A logical run limit (18) exceeded")
	ErrStageAHandshakeLimitExceeded      = errors.New("aci stage a: tokenizer handshake limit (2) exceeded")
)

// StageAStoppingRule pins the unambiguous Stage A.1 -> A.2 early-stopping boundary.
type StageAStoppingRule struct {
	MinBaselinePasses         int     `json:"minBaselinePasses"`         // 2
	MaxBaselinePasses         int     `json:"maxBaselinePasses"`         // 6
	TotalDevTasks             int     `json:"totalDevTasks"`             // 8
	StopOnFloorRange          string  `json:"stopOnFloorRange"`          // "0-1/8"
	AllowA2Range              string  `json:"allowA2Range"`              // "2-6/8"
	StopOnCeilingRange        string  `json:"stopOnCeilingRange"`        // "7-8/8" (7/8 explicitly STOPs)
	HarmRateUpperBoundCeiling float64 `json:"harmRateUpperBoundCeiling"` // 0.10 (PreregisteredMaxHarmRateUpper)
}

// DefaultStageAStoppingRule returns the frozen Stage A Option A early-stopping rule.
func DefaultStageAStoppingRule() StageAStoppingRule {
	return StageAStoppingRule{
		MinBaselinePasses:         StageAEarlyStopMinPasses,
		MaxBaselinePasses:         StageAEarlyStopMaxPasses,
		TotalDevTasks:             StageADevTaskCount,
		StopOnFloorRange:          "0-1/8",
		AllowA2Range:              "2-6/8",
		StopOnCeilingRange:        "7-8/8",
		HarmRateUpperBoundCeiling: PreregisteredMaxHarmRateUpper,
	}
}

// StageATemplateBinding records one immutable revision of the prompt/placebo/tokenizer hashes.
// Append-only revisions are allowed ONLY after tokenizer handshake and strictly BEFORE template
// freeze and the first Stage A.1 baseline request.
type StageATemplateBinding struct {
	Revision              int    `json:"revision"`
	PromptTemplateID      string `json:"promptTemplateId"`
	PromptTemplateSHA256  string `json:"promptTemplateSha256"`
	PlaceboTemplateID     string `json:"placeboTemplateId"`
	PlaceboTemplateSHA256 string `json:"placeboTemplateSha256"`
	TokenizerSHA256       string `json:"tokenizerSha256"`
	HandshakeDeltaTokens  *int   `json:"handshakeDeltaTokens,omitempty"`
	RevisionReason        string `json:"revisionReason,omitempty"`
	RecordedAtUTC         string `json:"recordedAtUtc"`
}

// StageAPreregisteredTask is one frozen dev_calibration task identity bound at Phase 0 before any
// baseline model request is sent.
type StageAPreregisteredTask struct {
	OrderIndex             int                `json:"orderIndex"` // 1..8
	TaskID                 string             `json:"taskId"`     // P3-DEV-01..08
	Split                  CalibrationSplitID `json:"split"`      // dev_calibration
	StratumKey             string             `json:"stratumKey"`
	PairID                 string             `json:"pairId"`
	BaselineArm            ExplorationArm     `json:"baselineArm"`            // ArmNoMemoryControl
	AssignedExplorationArm ExplorationArm     `json:"assignedExplorationArm"` // frozen at Phase 0
	ExplorationPropensity  float64            `json:"explorationPropensity"`
	VerifierID             string             `json:"verifierId"`
	ExternalVerifierSHA256 string             `json:"externalVerifierSha256"`
	InitialFilesSHA256     string             `json:"initialFilesSha256"`
	TimeoutSeconds         int                `json:"timeoutSeconds"` // 300
	MaxSteps               int                `json:"maxSteps"`       // 16
}

// StageAPreregistrationSpec is the complete Phase 0 preregistration artifact frozen in SQLite
// before any Stage A model request.
type StageAPreregistrationSpec struct {
	SchemaVersion                    string                    `json:"schemaVersion"`
	JobID                            string                    `json:"jobId"`
	Option                           string                    `json:"option"`
	CoreCandidateSHA                 string                    `json:"coreCandidateSha"`
	CorpusManifestSHA256             string                    `json:"corpusManifestSha256"`
	PrecedentLibrarySHA256           string                    `json:"precedentLibrarySha256"`
	RandomizationSeed                string                    `json:"randomizationSeed"`
	ExplorePropensity                float64                   `json:"explorePropensity"`
	PlaceboPropensity                float64                   `json:"placeboPropensity"`
	PullPropensity                   float64                   `json:"pullPropensity"`
	NoMemoryPropensity               float64                   `json:"noMemoryPropensity"`
	ModelID                          string                    `json:"modelId"`
	RouteID                          string                    `json:"routeId"`
	ThinkingMode                     string                    `json:"thinkingMode"`
	Concurrency                      int                       `json:"concurrency"`
	TaskTimeoutSeconds               int                       `json:"taskTimeoutSeconds"`
	MaxSteps                         int                       `json:"maxSteps"`
	MaxHandshakeRuns                 int                       `json:"maxHandshakeRuns"`
	MaxLogicalRuns                   int                       `json:"maxLogicalRuns"`
	MaxInfraRecoveryPerTask          int                       `json:"maxInfraRecoveryPerTask"`
	NoCumulativeMonetaryOrRequestCap bool                      `json:"noCumulativeMonetaryOrRequestCap"`
	EstimatedRequestsRange           string                    `json:"estimatedRequestsRange"`
	EstimatedTokensRange             string                    `json:"estimatedTokensRange"`
	EstimatedCatalogUSDRange         string                    `json:"estimatedCatalogUsdRange"`
	ProductionACIEnabled             bool                      `json:"productionAciEnabled"`
	StageBAuthorized                 bool                      `json:"stageBAuthorized"`
	HoldoutBlocked                   bool                      `json:"holdoutBlocked"`
	StoppingRule                     StageAStoppingRule        `json:"stoppingRule"`
	PrimaryEstimands                 []string                  `json:"primaryEstimands"`
	SecondaryEstimands               []string                  `json:"secondaryEstimands"`
	InitialTemplates                 StageATemplateBinding     `json:"initialTemplates"`
	ActiveTemplates                  StageATemplateBinding     `json:"activeTemplates"`
	TemplateRevisions                []StageATemplateBinding   `json:"templateRevisions"`
	TemplatesFrozen                  bool                      `json:"templatesFrozen"`
	TemplatesFrozenAtUTC             string                    `json:"templatesFrozenAtUtc,omitempty"`
	Tasks                            []StageAPreregisteredTask `json:"tasks"`
	CreatedAtUTC                     string                    `json:"createdAtUtc"`
	BasePreregistrationSHA256        string                    `json:"basePreregistrationSha256"`
	PreregistrationSHA256            string                    `json:"preregistrationSha256"`
}

// StageAPreregistrationRequest supplies inputs for Phase 0 preregistration. Setting any cumulative
// monetary/request/token cap or production/Stage B flag fails closed.
type StageAPreregistrationRequest struct {
	JobID                   string
	CoreCandidateSHA        string
	PrecedentLibrarySHA256  string
	ModelID                 string
	RouteID                 string
	ThinkingMode            string
	InitialTemplates        StageATemplateBinding
	PrimaryEstimands        []string
	SecondaryEstimands      []string
	ProductionACIEnabled    bool
	StageBAuthorized        bool
	MaxCumulativeRequests   int     // MUST remain 0 (unauthorized hard cap rejected fail-closed)
	MaxCumulativeTokens     int64   // MUST remain 0 (unauthorized hard cap rejected fail-closed)
	MaxCumulativeCatalogUSD float64 // MUST remain 0 (unauthorized hard cap rejected fail-closed)
	Now                     time.Time
}

// StageAOwnerAuthorization represents an explicit, auditable one-time Owner launch authorization
// record. Stage A fails closed without a valid matching record and never self-authorizes paid calls.
type StageAOwnerAuthorization struct {
	AuthorizationID         string   `json:"authorizationId"`
	AuthorizedBy            string   `json:"authorizedBy"`
	AuthorizedAtUTC         string   `json:"authorizedAtUtc"`
	ExpiresAtUTC            string   `json:"expiresAtUtc,omitempty"`
	Revoked                 bool     `json:"revoked,omitempty"`
	Option                  string   `json:"option"`
	CoreCandidateSHA        string   `json:"coreCandidateSha"`
	CorpusManifestSHA256    string   `json:"corpusManifestSha256"`
	PreregistrationSHA256   string   `json:"preregistrationSha256"`
	ModelID                 string   `json:"modelId"`
	RouteID                 string   `json:"routeId"`
	ReuseExistingSub2APIKey bool     `json:"reuseExistingSub2ApiKey"`
	AllowedTasks            []string `json:"allowedTasks"`
	StageBAuthorized        bool     `json:"stageBAuthorized"`
	ProductionACIEnabled    bool     `json:"productionAciEnabled"`
	NoCumulativeSpendCap    bool     `json:"noCumulativeSpendCap"`
	SourceEvidenceRef       string   `json:"sourceEvidenceRef"`
}

// VerifyStageAOwnerAuthorization enforces fail-closed verification of a one-time Owner authorization
// record against the frozen Phase 0 preregistration specification.
func VerifyStageAOwnerAuthorization(auth *StageAOwnerAuthorization, spec StageAPreregistrationSpec, now time.Time) error {
	if auth == nil {
		return fmt.Errorf("%w: authorization record is nil", ErrStageANoValidAuthorization)
	}
	if auth.Revoked {
		return fmt.Errorf("%w: authorization %q is revoked", ErrStageANoValidAuthorization, auth.AuthorizationID)
	}
	if strings.TrimSpace(auth.AuthorizationID) == "" ||
		strings.TrimSpace(auth.AuthorizedBy) == "" ||
		strings.TrimSpace(auth.AuthorizedAtUTC) == "" ||
		strings.TrimSpace(auth.SourceEvidenceRef) == "" {
		return fmt.Errorf("%w: authorizationId, authorizedBy, authorizedAtUtc, and sourceEvidenceRef are required", ErrStageANoValidAuthorization)
	}
	if _, err := time.Parse(time.RFC3339, auth.AuthorizedAtUTC); err != nil {
		return fmt.Errorf("%w: invalid authorizedAtUtc %q: %v", ErrStageANoValidAuthorization, auth.AuthorizedAtUTC, err)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if exp := strings.TrimSpace(auth.ExpiresAtUTC); exp != "" {
		expTime, err := time.Parse(time.RFC3339, exp)
		if err != nil {
			return fmt.Errorf("%w: invalid expiresAtUtc %q: %v", ErrStageANoValidAuthorization, exp, err)
		}
		if now.UTC().After(expTime.UTC()) {
			return fmt.Errorf("%w: authorization %q expired at %s", ErrStageANoValidAuthorization, auth.AuthorizationID, exp)
		}
	}
	if auth.Option != StageAOptionA || auth.Option != spec.Option {
		return fmt.Errorf("%w: option=%q mismatches preregistered %q", ErrStageANoValidAuthorization, auth.Option, spec.Option)
	}
	if auth.CoreCandidateSHA != spec.CoreCandidateSHA {
		return fmt.Errorf("%w: coreCandidateSha=%q mismatches preregistered %q", ErrStageANoValidAuthorization, auth.CoreCandidateSHA, spec.CoreCandidateSHA)
	}
	if auth.CorpusManifestSHA256 != FrozenPhase3CorpusManifestSHA256 || auth.CorpusManifestSHA256 != spec.CorpusManifestSHA256 {
		return fmt.Errorf("%w: corpusManifestSha256=%q mismatches pinned %q", ErrStageANoValidAuthorization, auth.CorpusManifestSHA256, FrozenPhase3CorpusManifestSHA256)
	}
	if auth.ModelID != StageAModelDeepSeekV41Flash || auth.ModelID != spec.ModelID {
		return fmt.Errorf("%w: modelId=%q mismatches preregistered %q", ErrStageANoValidAuthorization, auth.ModelID, spec.ModelID)
	}
	if auth.RouteID != spec.RouteID {
		return fmt.Errorf("%w: routeId=%q mismatches preregistered %q", ErrStageANoValidAuthorization, auth.RouteID, spec.RouteID)
	}
	if !auth.ReuseExistingSub2APIKey {
		return fmt.Errorf("%w: authorization must reuse existing Sub2API key per Owner 2026-11-02 policy", ErrStageANoValidAuthorization)
	}
	if !auth.NoCumulativeSpendCap {
		return fmt.Errorf("%w: authorization must preserve uncapped new-stage policy per Owner 2026-11-03", ErrStageAUnauthorizedHardCap)
	}
	if auth.ProductionACIEnabled {
		return fmt.Errorf("%w: productionAciEnabled must be false", ErrStageANoValidAuthorization)
	}
	if auth.StageBAuthorized {
		return fmt.Errorf("%w: stageBAuthorized must be false for Stage A", ErrStageANoValidAuthorization)
	}
	// Verify preregistration digest binding (after templates freeze, must match final PreregistrationSHA256;
	// during pre-freeze handshake, may match either BasePreregistrationSHA256 or current PreregistrationSHA256).
	if spec.TemplatesFrozen {
		if auth.PreregistrationSHA256 != spec.PreregistrationSHA256 {
			return fmt.Errorf("%w: preregistrationSha256=%q mismatches frozen %q", ErrStageANoValidAuthorization, auth.PreregistrationSHA256, spec.PreregistrationSHA256)
		}
	} else {
		if auth.PreregistrationSHA256 != spec.PreregistrationSHA256 && auth.PreregistrationSHA256 != spec.BasePreregistrationSHA256 {
			return fmt.Errorf("%w: preregistrationSha256=%q mismatches pre-freeze spec (%q / %q)", ErrStageANoValidAuthorization, auth.PreregistrationSHA256, spec.BasePreregistrationSHA256, spec.PreregistrationSHA256)
		}
	}
	// Verify AllowedTasks is strictly the exact 8 dev_calibration tasks P3-DEV-01..08 with zero holdout.
	wantTasks := make([]string, 0, len(spec.Tasks))
	for _, t := range spec.Tasks {
		wantTasks = append(wantTasks, t.TaskID)
	}
	gotTasks := slices.Clone(auth.AllowedTasks)
	for _, tid := range gotTasks {
		if strings.HasPrefix(strings.TrimSpace(tid), "P3-HOLD-") {
			return fmt.Errorf("%w: authorization attempted to allow holdout task %q", ErrStageAHoldoutForbidden, tid)
		}
	}
	sort.Strings(wantTasks)
	sort.Strings(gotTasks)
	if !slices.Equal(wantTasks, gotTasks) {
		return fmt.Errorf("%w: allowedTasks=%v must match exact 8 dev_calibration tasks %v", ErrStageANoValidAuthorization, gotTasks, wantTasks)
	}
	return nil
}

// StageARunPlan is the authoritative execution lease returned by BeginHandshakeRun,
// BeginBaselineRun, BeginExplorationRun, or BeginRecoveryAttempt.
type StageARunPlan struct {
	AttemptID               string                   `json:"attemptId"`
	Phase                   StageAPhase              `json:"phase"`
	LogicalRunSlot          string                   `json:"logicalRunSlot"`
	TaskID                  string                   `json:"taskId"`
	PairID                  string                   `json:"pairId,omitempty"`
	StratumKey              string                   `json:"stratumKey,omitempty"`
	AssignedArm             ExplorationArm           `json:"assignedArm,omitempty"`
	Propensity              float64                  `json:"propensity,omitempty"`
	AttemptNumber           int                      `json:"attemptNumber"`
	IsRecovery              bool                     `json:"isRecovery"`
	OriginalAttemptID       string                   `json:"originalAttemptId,omitempty"`
	TimeoutSeconds          int                      `json:"timeoutSeconds"`
	MaxSteps                int                      `json:"maxSteps"`
	ReusedBaselineAttemptID string                   `json:"reusedBaselineAttemptId,omitempty"`
	ReusedBaselineLaunch    *TrustedTaskLaunchRecord `json:"reusedBaselineLaunch,omitempty"`
	ReusedBaselineInfraFail bool                     `json:"reusedBaselineInfraFail,omitempty"`
}

// StageABaselineGateDecision is the immutable Stage A.1 -> A.2 early-stopping verdict.
type StageABaselineGateDecision struct {
	Status           StageABaselineGateStatus `json:"status"`
	TotalTasks       int                      `json:"totalTasks"`
	PassedCount      int                      `json:"passedCount"`
	FailedCount      int                      `json:"failedCount"`
	InfraFailedCount int                      `json:"infraFailedCount"`
	AllowStageA2     bool                     `json:"allowStageA2"`
	Reason           string                   `json:"reason"`
	EvaluatedAtUTC   string                   `json:"evaluatedAtUtc"`
}

// StageARecoveryRequest requests an auditable, bounded (<= 2 per task) recovery attempt strictly
// for a verified infrastructure failure.
type StageARecoveryRequest struct {
	OriginalAttemptID string
	FailureClass      StageAFailureClass
	OriginalRequestID string
	RecoveryReason    string
	Now               time.Time
}

// StageAAttemptRecord is one immutable/append-only attempt record stored in SQLite.
type StageAAttemptRecord struct {
	AttemptID                string                   `json:"attemptId"`
	Phase                    StageAPhase              `json:"phase"`
	TaskID                   string                   `json:"taskId"`
	PairID                   string                   `json:"pairId,omitempty"`
	AssignedArm              ExplorationArm           `json:"assignedArm,omitempty"`
	Propensity               float64                  `json:"propensity,omitempty"`
	LogicalRunSlot           string                   `json:"logicalRunSlot"`
	AttemptNumber            int                      `json:"attemptNumber"`
	IsRecovery               bool                     `json:"isRecovery"`
	OriginalAttemptID        string                   `json:"originalAttemptId,omitempty"`
	FailureClass             StageAFailureClass       `json:"failureClass,omitempty"`
	OriginalRequestID        string                   `json:"originalRequestId,omitempty"`
	RecoveryReason           string                   `json:"recoveryReason,omitempty"`
	Status                   StageAAttemptStatus      `json:"status"`
	StatisticalEligibility   StatisticalEligibility   `json:"statisticalEligibility,omitempty"`
	IncludedInITT            bool                     `json:"includedInItt"`
	HasUnconfirmedAccounting bool                     `json:"hasUnconfirmedAccounting"`
	SessionID                string                   `json:"sessionId,omitempty"`
	VerifierPassed           *bool                    `json:"verifierPassed,omitempty"`
	VerifierInfraFailed      *bool                    `json:"verifierInfraFailed,omitempty"`
	LaunchRecord             *TrustedTaskLaunchRecord `json:"launchRecord,omitempty"`
	ArmReceipt               *EmpiricalArmReceipt     `json:"armReceipt,omitempty"`
	HandshakePromptHintTok   *int                     `json:"handshakePromptHintTok,omitempty"`
	HandshakePromptPlacebo   *int                     `json:"handshakePromptPlaceboTok,omitempty"`
	HandshakeDeltaTokens     *int                     `json:"handshakeDeltaTokens,omitempty"`
	WallDurationMS           int64                    `json:"wallDurationMs"`
	ExcludedUpstreamWaitMS   int64                    `json:"excludedUpstreamWaitMs"`
	EffectiveTimeMS          *int64                   `json:"effectiveTimeMs,omitempty"` // nil => UNKNOWN
	StartedAtUTC             string                   `json:"startedAtUtc"`
	FinishedAtUTC            string                   `json:"finishedAtUtc,omitempty"`
}

// StageARequestStart registers one outgoing model request before forwarding.
type StageARequestStart struct {
	RequestID              string
	AttemptID              string
	IsRetry                bool
	ModelID                string
	RouteID                string
	CacheInclusiveInPrompt bool // true for OpenAI/DeepSeek (prompt includes cacheRead); false for Anthropic (exclusive)
	StartedAt              time.Time
	metered                bool // set only by the store-owned provider
}

// StageARequestSettlement finalizes one model request's status, token usage, and timing.
type StageARequestSettlement struct {
	RequestID              string
	Status                 StageARequestStatus // succeeded | failed | unconfirmed
	UpstreamProviderID     string
	UpstreamResponseModel  string
	FinishReason           string
	FailureClass           StageAFailureClass
	PromptTokens           *int64   // nil => UNKNOWN
	CompletionTokens       *int64   // nil => UNKNOWN
	CacheReadTokens        *int64   // nil => UNKNOWN
	CacheWriteTokens       *int64   // nil => UNKNOWN
	CacheInclusiveInPrompt bool     // must match protocol accounting convention (no double-counting)
	ReasoningTokens        *int64   // nil => UNKNOWN (NEVER coerced to 0)
	ExtraTokens              int64                    // always included in TotalTokens
	PositiveTotalDiscrepancy bool                     // true ONLY when raw wire total_tokens strictly exceeded prompt + completion
	WireUsageEvidence        *StageAWireUsageEvidence // minimal raw-wire counters + correlation metadata (never bodies/reasoning text)
	SourceEvidenceRef        string                   // append-only provenance reference for unconfirmed-usage reconciliation
	UsageConfirmed           bool                       // false => stays locked fail-closed until reconciled
	ExecutionValidity        ExecutionValidity          // decoupled execution dimension
	ToolExecutionValidity    ToolExecutionValidity      // decoupled tool-call dimension
	IdentityValidity         ExperimentIdentityValidity // decoupled experiment-identity dimension
	UsageQuality             UsageQuality               // decoupled usage-quality dimension
	BillingQuality           BillingQuality             // decoupled billing-quality dimension
	StatisticalEligibility   StatisticalEligibility     // decoupled statistical-eligibility dimension
	HardGateBlocked          bool                       // true on hard-gate violation (malformed tool call, model drift, etc.)
	HardGateReason           string                     // machine-readable hard-gate reason
	CatalogEstimateUSD       *float64                   // catalog list-price reference ONLY; NEVER written as ActualCostUSD
	WallDurationMS         int64
	ExcludedUpstreamWaitMS int64
	EffectiveTimeKnown     bool // false => EffectiveTimeMS remains nil (UNKNOWN)
	FinishedAt             time.Time
}

// StageARequestRecord is one persisted model-request accounting row.
type StageARequestRecord struct {
	RequestID              string              `json:"requestId"`
	AttemptID              string              `json:"attemptId"`
	LogicalRunSlot         string              `json:"logicalRunSlot"`
	Phase                  StageAPhase         `json:"phase"`
	TaskID                 string              `json:"taskId"`
	PairID                 string              `json:"pairId,omitempty"`
	IsRetry                bool                `json:"isRetry"`
	Status                 StageARequestStatus `json:"status"`
	ModelID                string              `json:"modelId"`
	RouteID                string              `json:"routeId"`
	UpstreamProviderID     string              `json:"upstreamProviderId,omitempty"`
	UpstreamResponseModel  string              `json:"upstreamResponseModel,omitempty"`
	FinishReason           string              `json:"finishReason,omitempty"`
	FailureClass           StageAFailureClass  `json:"failureClass,omitempty"`
	PromptTokens           *int64              `json:"promptTokens,omitempty"`
	CompletionTokens       *int64              `json:"completionTokens,omitempty"`
	CacheReadTokens        *int64              `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens       *int64              `json:"cacheWriteTokens,omitempty"`
	CacheInclusiveInPrompt bool                `json:"cacheInclusiveInPrompt"`
	ReasoningTokens        *int64              `json:"reasoningTokens,omitempty"` // nil => UNKNOWN
	ExtraTokens              int64                    `json:"extraTokens"`
	TotalTokens              *int64                   `json:"totalTokens,omitempty"` // nil => UNKNOWN
	PositiveTotalDiscrepancy bool                     `json:"positiveTotalDiscrepancy,omitempty"`
	WireUsageEvidence        *StageAWireUsageEvidence `json:"wireUsageEvidence,omitempty"`
	UsageConfirmed           bool                       `json:"usageConfirmed"`
	UnconfirmedLocked        bool                       `json:"unconfirmedLocked"`
	ExecutionValidity        ExecutionValidity          `json:"executionValidity,omitempty"`
	ToolExecutionValidity    ToolExecutionValidity      `json:"toolExecutionValidity,omitempty"`
	IdentityValidity         ExperimentIdentityValidity `json:"identityValidity,omitempty"`
	UsageQuality             UsageQuality               `json:"usageQuality,omitempty"`
	BillingQuality           BillingQuality             `json:"billingQuality,omitempty"`
	StatisticalEligibility   StatisticalEligibility     `json:"statisticalEligibility,omitempty"`
	HardGateBlocked          bool                       `json:"hardGateBlocked,omitempty"`
	HardGateReason           string                     `json:"hardGateReason,omitempty"`
	Sub2APIBillingRecordID   string                     `json:"sub2apiBillingRecordId,omitempty"`
	Sub2APIActualCostUSD   *float64            `json:"sub2apiActualCostUsd,omitempty"` // Sub2API billing ONLY; nil => UNKNOWN
	CatalogEstimateUSD     *float64            `json:"catalogEstimateUsd,omitempty"`   // list-price reference ONLY
	WallDurationMS         int64               `json:"wallDurationMs"`
	ExcludedUpstreamWaitMS int64               `json:"excludedUpstreamWaitMs"`
	EffectiveTimeMS        *int64              `json:"effectiveTimeMs,omitempty"` // nil => UNKNOWN
	StartedAtUTC           string              `json:"startedAtUtc"`
	FinishedAtUTC          string              `json:"finishedAtUtc,omitempty"`
}

// StageAAccountingSummary aggregates request, token, effective-time, and billing metrics without
// ever double-counting cache or coercing UNKNOWN values to 0.
type StageAAccountingSummary struct {
	LogicalRunsUsed                int      `json:"logicalRunsUsed"`
	LogicalRunsLimit               int      `json:"logicalRunsLimit"`
	TotalAttempts                  int      `json:"totalAttempts"`
	RecoveryAttempts               int      `json:"recoveryAttempts"`
	RequestsAttempted              int      `json:"requestsAttempted"`
	RequestsForwarded              int      `json:"requestsForwarded"`
	RequestsSucceeded              int      `json:"requestsSucceeded"`
	RequestsFailed                 int      `json:"requestsFailed"`
	RequestsUnconfirmed            int      `json:"requestsUnconfirmed"`
	RequestsRetry                  int      `json:"requestsRetry"`
	PromptTokens                   *int64   `json:"promptTokens,omitempty"`
	CompletionTokens               *int64   `json:"completionTokens,omitempty"`
	CacheReadTokens                *int64   `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens               *int64   `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens                *int64   `json:"reasoningTokens,omitempty"` // nil whenever any request has UNKNOWN reasoning tokens
	ReasoningTokensStatus          string   `json:"reasoningTokensStatus"`     // "known" | "unknown" | "partial_unknown"
	ReasoningTokensUnknownRequests int      `json:"reasoningTokensUnknownRequests"`
	ExtraTokens                      int64    `json:"extraTokens"`
	PositiveTotalDiscrepancyRequests int      `json:"positiveTotalDiscrepancyRequests,omitempty"`
	TotalTokens                      *int64   `json:"totalTokens,omitempty"` // nil if any request has unconfirmed/unknown total tokens
	TotalTokensStatus              string   `json:"totalTokensStatus"`     // "known" | "unknown" | "partial_unknown"
	ActualCostUSD                  *float64 `json:"actualCostUsd,omitempty"`
	ActualCostUSDStatus            string   `json:"actualCostUsdStatus"` // "known_sub2api" | "unknown" | "partial_unknown"
	CatalogEstimateUSD             *float64 `json:"catalogEstimateUsd,omitempty"`
	EffectiveTimeMS                *int64   `json:"effectiveTimeMs,omitempty"`
	EffectiveTimeStatus            string   `json:"effectiveTimeStatus"` // "known" | "unknown" | "partial_unknown"
	HasUnconfirmedAccountingLock   bool     `json:"hasUnconfirmedAccountingLock"`
}

// StageAPairOutcome links the reused Stage A.1 baseline receipt directly to the Stage A.2
// treatment receipt, paired outcome, token/time/cost accounting, and verification result.
type StageAPairOutcome struct {
	PairID                 string                        `json:"pairId"`
	TaskID                 string                        `json:"taskId"`
	StratumKey             string                        `json:"stratumKey"`
	AssignedArm            ExplorationArm                `json:"assignedArm"`
	Propensity             float64                       `json:"propensity"`
	BaselineAttemptID      string                        `json:"baselineAttemptId"`
	TreatmentAttemptID     string                        `json:"treatmentAttemptId"`
	BaselineReusedFromA1   bool                          `json:"baselineReusedFromA1"`
	BaselineSessionID      string                        `json:"baselineSessionId,omitempty"`
	TreatmentSessionID     string                        `json:"treatmentSessionId,omitempty"`
	BaselineLaunchReceipt  *TrustedTaskLaunchRecord      `json:"baselineLaunchReceipt,omitempty"`
	TreatmentLaunchReceipt *TrustedTaskLaunchRecord      `json:"treatmentLaunchReceipt,omitempty"`
	TreatmentArmReceipt    *EmpiricalArmReceipt          `json:"treatmentArmReceipt,omitempty"`
	BaselinePassed         *bool                         `json:"baselinePassed,omitempty"`
	TreatmentPassed        *bool                         `json:"treatmentPassed,omitempty"`
	PairedHarm             *bool                         `json:"pairedHarm,omitempty"` // true iff baseline=1 && treatment=0
	EmpiricalOutcomeRecord *NEVIExplorationOutcomeRecord `json:"empiricalOutcomeRecord,omitempty"`
	StatisticalEligibility StatisticalEligibility        `json:"statisticalEligibility,omitempty"`
	BaselineAccounting     StageAAccountingSummary       `json:"baselineAccounting"`
	TreatmentAccounting    StageAAccountingSummary       `json:"treatmentAccounting"`
	LinkedAtUTC            string                        `json:"linkedAtUtc"`
}

// StageAStore is the durable SQLite-backed Phase 0 preregistration, paired execution state
// machine, and budget/recovery accounting store for ACI Stage A Option A.
type StageAStore struct {
	mu         sync.Mutex
	dbPath     string
	db         *sql.DB
	manifest   Phase3CorpusManifest
	spec       StageAPreregistrationSpec
	ledger     *ExplorationEpisodeLedger
	halted     bool
	haltReason string
}

const stageASchemaSQL = `
CREATE TABLE IF NOT EXISTS stage_a_meta (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	schema_version TEXT NOT NULL,
	job_id TEXT NOT NULL,
	launch_key_hex TEXT NOT NULL,
	spec_json TEXT NOT NULL,
	base_prereg_sha256 TEXT NOT NULL,
	prereg_sha256 TEXT NOT NULL,
	templates_frozen INTEGER NOT NULL DEFAULT 0,
	templates_frozen_at_utc TEXT NOT NULL DEFAULT '',
	gate_status TEXT NOT NULL DEFAULT 'pending',
	gate_pass_count INTEGER NOT NULL DEFAULT 0,
	gate_fail_count INTEGER NOT NULL DEFAULT 0,
	gate_infra_fail_count INTEGER NOT NULL DEFAULT 0,
	gate_reason TEXT NOT NULL DEFAULT '',
	gate_evaluated_at_utc TEXT NOT NULL DEFAULT '',
	halted INTEGER NOT NULL DEFAULT 0,
	halt_reason TEXT NOT NULL DEFAULT '',
	unconfirmed_accounting_locked INTEGER NOT NULL DEFAULT 0,
	unconfirmed_lock_reason TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS stage_a_template_revisions (
	revision INTEGER PRIMARY KEY,
	binding_json TEXT NOT NULL,
	recorded_at_utc TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS stage_a_tasks (
	task_id TEXT PRIMARY KEY,
	order_index INTEGER NOT NULL UNIQUE,
	pair_id TEXT NOT NULL UNIQUE,
	stratum_key TEXT NOT NULL,
	assigned_arm TEXT NOT NULL,
	propensity REAL NOT NULL,
	verifier_id TEXT NOT NULL,
	verifier_sha256 TEXT NOT NULL,
	initial_files_sha256 TEXT NOT NULL,
	timeout_seconds INTEGER NOT NULL,
	max_steps INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS stage_a_attempts (
	attempt_id TEXT PRIMARY KEY,
	phase TEXT NOT NULL,
	task_id TEXT NOT NULL,
	pair_id TEXT NOT NULL DEFAULT '',
	assigned_arm TEXT NOT NULL DEFAULT '',
	propensity REAL NOT NULL DEFAULT 0,
	logical_run_slot TEXT NOT NULL,
	attempt_number INTEGER NOT NULL,
	is_recovery INTEGER NOT NULL DEFAULT 0,
	original_attempt_id TEXT NOT NULL DEFAULT '',
	failure_class TEXT NOT NULL DEFAULT '',
	original_request_id TEXT NOT NULL DEFAULT '',
	recovery_reason TEXT NOT NULL DEFAULT '',
	authorization_id TEXT NOT NULL,
	attempt_prereg_sha256 TEXT NOT NULL,
	dispatch_claimed INTEGER NOT NULL DEFAULT 0,
	handshake_template_binding TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	statistical_eligibility TEXT NOT NULL DEFAULT '',
	in_flight_lock INTEGER NOT NULL DEFAULT 1,
	included_in_itt INTEGER NOT NULL DEFAULT 1,
	has_unconfirmed_accounting INTEGER NOT NULL DEFAULT 0,
	session_id TEXT NOT NULL DEFAULT '',
	verifier_passed INTEGER,
	verifier_infra_failed INTEGER,
	launch_record_json TEXT NOT NULL DEFAULT '',
	launch_seal_hex TEXT NOT NULL DEFAULT '',
	arm_receipt_json TEXT NOT NULL DEFAULT '',
	handshake_hint_tokens INTEGER,
	handshake_placebo_tokens INTEGER,
	handshake_delta_tokens INTEGER,
	wall_duration_ms INTEGER NOT NULL DEFAULT 0,
	excluded_upstream_wait_ms INTEGER NOT NULL DEFAULT 0,
	effective_time_ms INTEGER,
	started_at_utc TEXT NOT NULL,
	finished_at_utc TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_stage_a_attempts_single_in_flight
	ON stage_a_attempts(in_flight_lock) WHERE status = 'in_flight';

CREATE UNIQUE INDEX IF NOT EXISTS idx_stage_a_attempts_unique_completed
	ON stage_a_attempts(phase, task_id) WHERE status = 'completed';

CREATE TABLE IF NOT EXISTS stage_a_requests (
	request_id TEXT PRIMARY KEY,
	attempt_id TEXT NOT NULL REFERENCES stage_a_attempts(attempt_id),
	logical_run_slot TEXT NOT NULL,
	phase TEXT NOT NULL,
	task_id TEXT NOT NULL,
	pair_id TEXT NOT NULL DEFAULT '',
	is_retry INTEGER NOT NULL DEFAULT 0,
	forwarded INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	model_id TEXT NOT NULL,
	route_id TEXT NOT NULL,
	metered INTEGER NOT NULL DEFAULT 0,
	upstream_provider_id TEXT NOT NULL DEFAULT '',
	upstream_response_model TEXT NOT NULL DEFAULT '',
	finish_reason TEXT NOT NULL DEFAULT '',
	failure_class TEXT NOT NULL DEFAULT '',
	prompt_tokens INTEGER,
	completion_tokens INTEGER,
	cache_read_tokens INTEGER,
	cache_write_tokens INTEGER,
	cache_inclusive_in_prompt INTEGER NOT NULL DEFAULT 1,
	reasoning_tokens INTEGER,
	extra_tokens INTEGER NOT NULL DEFAULT 0,
	total_tokens INTEGER,
	positive_total_discrepancy INTEGER NOT NULL DEFAULT 0,
	wire_usage_evidence_json TEXT NOT NULL DEFAULT '',
	usage_confirmed INTEGER NOT NULL DEFAULT 0,
	unconfirmed_locked INTEGER NOT NULL DEFAULT 0,
	execution_validity TEXT NOT NULL DEFAULT '',
	tool_execution_validity TEXT NOT NULL DEFAULT '',
	identity_validity TEXT NOT NULL DEFAULT '',
	usage_quality TEXT NOT NULL DEFAULT '',
	billing_quality TEXT NOT NULL DEFAULT '',
	statistical_eligibility TEXT NOT NULL DEFAULT '',
	hard_gate_blocked INTEGER NOT NULL DEFAULT 0,
	hard_gate_reason TEXT NOT NULL DEFAULT '',
	sub2api_billing_record_id TEXT NOT NULL DEFAULT '',
	sub2api_actual_cost_usd REAL,
	catalog_estimate_usd REAL,
	wall_duration_ms INTEGER NOT NULL DEFAULT 0,
	excluded_upstream_wait_ms INTEGER NOT NULL DEFAULT 0,
	effective_time_ms INTEGER,
	started_at_utc TEXT NOT NULL,
	finished_at_utc TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS stage_a_usage_reconciliations (
	reconciliation_id TEXT PRIMARY KEY,
	request_id TEXT NOT NULL REFERENCES stage_a_requests(request_id),
	prior_status TEXT NOT NULL,
	prior_usage_confirmed INTEGER NOT NULL,
	prior_unconfirmed_locked INTEGER NOT NULL,
	prompt_tokens INTEGER NOT NULL,
	completion_tokens INTEGER NOT NULL,
	cache_read_tokens INTEGER,
	cache_write_tokens INTEGER,
	reasoning_tokens INTEGER,
	extra_tokens INTEGER NOT NULL DEFAULT 0,
	total_tokens INTEGER NOT NULL,
	positive_total_discrepancy INTEGER NOT NULL DEFAULT 0,
	wire_usage_evidence_json TEXT NOT NULL DEFAULT '',
	source_evidence_ref TEXT NOT NULL DEFAULT '',
	reconciled_at_utc TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_stage_a_usage_reconciliations_request
	ON stage_a_usage_reconciliations(request_id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_stage_a_sub2api_billing_record
	ON stage_a_requests(sub2api_billing_record_id) WHERE sub2api_billing_record_id <> '';

CREATE TABLE IF NOT EXISTS stage_a_pair_outcomes (
	pair_id TEXT PRIMARY KEY REFERENCES stage_a_tasks(pair_id),
	task_id TEXT NOT NULL UNIQUE,
	baseline_attempt_id TEXT NOT NULL REFERENCES stage_a_attempts(attempt_id),
	treatment_attempt_id TEXT NOT NULL REFERENCES stage_a_attempts(attempt_id),
	baseline_session_id TEXT NOT NULL DEFAULT '',
	treatment_session_id TEXT NOT NULL DEFAULT '',
	assigned_arm TEXT NOT NULL,
	propensity REAL NOT NULL,
	baseline_passed INTEGER,
	treatment_passed INTEGER,
	paired_harm INTEGER,
	outcome_json TEXT NOT NULL,
	linked_at_utc TEXT NOT NULL
);
`

func openStageASQLite(dbPath string) (*sql.DB, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, fmt.Errorf("%w: dbPath is required", ErrStageAPreregistrationInvalid)
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("aci stage a: mkdir state dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_busy_timeout=5000&_journal_mode=WAL&_synchronous=FULL&_foreign_keys=ON&_txlock=immediate", dbPath)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("aci stage a: open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON; PRAGMA journal_mode = WAL; PRAGMA synchronous = FULL; PRAGMA busy_timeout = 5000;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("aci stage a: configure sqlite pragmas: %w", err)
	}
	return db, nil
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validateTemplateBinding(b StageATemplateBinding, wantRevision int) error {
	if b.Revision != wantRevision {
		return fmt.Errorf("%w: template revision=%d, want %d", ErrStageAPreregistrationInvalid, b.Revision, wantRevision)
	}
	if strings.TrimSpace(b.PromptTemplateID) == "" || !isValidSHA256Hex(b.PromptTemplateSHA256) {
		return fmt.Errorf("%w: promptTemplateId and 64-hex promptTemplateSha256 are required", ErrStageAPreregistrationInvalid)
	}
	if strings.TrimSpace(b.PlaceboTemplateID) == "" || !isValidSHA256Hex(b.PlaceboTemplateSHA256) {
		return fmt.Errorf("%w: placeboTemplateId and 64-hex placeboTemplateSha256 are required", ErrStageAPreregistrationInvalid)
	}
	if !isValidSHA256Hex(b.TokenizerSHA256) {
		return fmt.Errorf("%w: 64-hex tokenizerSha256 is required", ErrStageAPreregistrationInvalid)
	}
	return nil
}

func computeStageABasePreregistrationSHA256(spec StageAPreregistrationSpec) string {
	payload := struct {
		SchemaVersion                    string                    `json:"schemaVersion"`
		JobID                            string                    `json:"jobId"`
		Option                           string                    `json:"option"`
		CoreCandidateSHA                 string                    `json:"coreCandidateSha"`
		CorpusManifestSHA256             string                    `json:"corpusManifestSha256"`
		PrecedentLibrarySHA256           string                    `json:"precedentLibrarySha256"`
		RandomizationSeed                string                    `json:"randomizationSeed"`
		ExplorePropensity                float64                   `json:"explorePropensity"`
		PlaceboPropensity                float64                   `json:"placeboPropensity"`
		PullPropensity                   float64                   `json:"pullPropensity"`
		NoMemoryPropensity               float64                   `json:"noMemoryPropensity"`
		ModelID                          string                    `json:"modelId"`
		RouteID                          string                    `json:"routeId"`
		ThinkingMode                     string                    `json:"thinkingMode"`
		Concurrency                      int                       `json:"concurrency"`
		TaskTimeoutSeconds               int                       `json:"taskTimeoutSeconds"`
		MaxSteps                         int                       `json:"maxSteps"`
		MaxHandshakeRuns                 int                       `json:"maxHandshakeRuns"`
		MaxLogicalRuns                   int                       `json:"maxLogicalRuns"`
		MaxInfraRecoveryPerTask          int                       `json:"maxInfraRecoveryPerTask"`
		NoCumulativeMonetaryOrRequestCap bool                      `json:"noCumulativeMonetaryOrRequestCap"`
		ProductionACIEnabled             bool                      `json:"productionAciEnabled"`
		StageBAuthorized                 bool                      `json:"stageBAuthorized"`
		HoldoutBlocked                   bool                      `json:"holdoutBlocked"`
		StoppingRule                     StageAStoppingRule        `json:"stoppingRule"`
		PrimaryEstimands                 []string                  `json:"primaryEstimands"`
		SecondaryEstimands               []string                  `json:"secondaryEstimands"`
		Tasks                            []StageAPreregisteredTask `json:"tasks"`
	}{
		SchemaVersion:                    spec.SchemaVersion,
		JobID:                            spec.JobID,
		Option:                           spec.Option,
		CoreCandidateSHA:                 spec.CoreCandidateSHA,
		CorpusManifestSHA256:             spec.CorpusManifestSHA256,
		PrecedentLibrarySHA256:           spec.PrecedentLibrarySHA256,
		RandomizationSeed:                spec.RandomizationSeed,
		ExplorePropensity:                spec.ExplorePropensity,
		PlaceboPropensity:                spec.PlaceboPropensity,
		PullPropensity:                   spec.PullPropensity,
		NoMemoryPropensity:               spec.NoMemoryPropensity,
		ModelID:                          spec.ModelID,
		RouteID:                          spec.RouteID,
		ThinkingMode:                     spec.ThinkingMode,
		Concurrency:                      spec.Concurrency,
		TaskTimeoutSeconds:               spec.TaskTimeoutSeconds,
		MaxSteps:                         spec.MaxSteps,
		MaxHandshakeRuns:                 spec.MaxHandshakeRuns,
		MaxLogicalRuns:                   spec.MaxLogicalRuns,
		MaxInfraRecoveryPerTask:          spec.MaxInfraRecoveryPerTask,
		NoCumulativeMonetaryOrRequestCap: spec.NoCumulativeMonetaryOrRequestCap,
		ProductionACIEnabled:             spec.ProductionACIEnabled,
		StageBAuthorized:                 spec.StageBAuthorized,
		HoldoutBlocked:                   spec.HoldoutBlocked,
		StoppingRule:                     spec.StoppingRule,
		PrimaryEstimands:                 spec.PrimaryEstimands,
		SecondaryEstimands:               spec.SecondaryEstimands,
		Tasks:                            spec.Tasks,
	}
	raw, _ := json.Marshal(payload)
	return sha256Hex(string(raw))
}

func computeStageAFullPreregistrationSHA256(spec StageAPreregistrationSpec) string {
	payload := struct {
		BasePreregistrationSHA256 string                  `json:"basePreregistrationSha256"`
		InitialTemplates          StageATemplateBinding   `json:"initialTemplates"`
		ActiveTemplates           StageATemplateBinding   `json:"activeTemplates"`
		TemplateRevisions         []StageATemplateBinding `json:"templateRevisions"`
		TemplatesFrozen           bool                    `json:"templatesFrozen"`
	}{
		BasePreregistrationSHA256: spec.BasePreregistrationSHA256,
		InitialTemplates:          spec.InitialTemplates,
		ActiveTemplates:           spec.ActiveTemplates,
		TemplateRevisions:         spec.TemplateRevisions,
		TemplatesFrozen:           spec.TemplatesFrozen,
	}
	raw, _ := json.Marshal(payload)
	return sha256Hex(string(raw))
}

// PreregisterStageAOptionA executes Phase 0 paired preregistration strictly BEFORE any Stage A
// model request. It freezes all 8 dev_calibration tasks (P3-DEV-01..08), unique PairIDs, frozen
// randomization seed, frozen exploration arm assignments (0.40/0.25/0.35), stopping rule (2-6/8
// allow A.2; 0-1/8 & 7-8/8 stop), template hashes, and PreregistrationSHA256 in durable SQLite.
func PreregisterStageAOptionA(
	ctx context.Context,
	dbPath string,
	manifest *Phase3CorpusManifest,
	expectedManifestSHA256 string,
	req StageAPreregistrationRequest,
) (*StageAStore, StageAPreregistrationSpec, error) {
	if manifest == nil {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: nil corpus manifest", ErrStageAPreregistrationInvalid)
	}
	if err := VerifyPinnedCorpusManifest(*manifest, expectedManifestSHA256); err != nil {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: %v", ErrStageAPreregistrationInvalid, err)
	}
	if expectedManifestSHA256 != FrozenPhase3CorpusManifestSHA256 {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: expectedManifestSHA256=%q mismatches FrozenPhase3CorpusManifestSHA256", ErrStageAPreregistrationInvalid, expectedManifestSHA256)
	}
	if req.ProductionACIEnabled {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: ProductionACIEnabled must be false", ErrExplorationForbiddenInProduction)
	}
	if req.StageBAuthorized {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: StageBAuthorized must be false in Stage A", ErrStageAHoldoutForbidden)
	}
	if req.MaxCumulativeRequests > 0 || req.MaxCumulativeTokens > 0 || req.MaxCumulativeCatalogUSD > 0 {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: cumulative caps (reqs=%d tokens=%d catalogUsd=%.4f) are forbidden",
			ErrStageAUnauthorizedHardCap, req.MaxCumulativeRequests, req.MaxCumulativeTokens, req.MaxCumulativeCatalogUSD)
	}
	jobID := strings.TrimSpace(req.JobID)
	candidateSHA := strings.TrimSpace(req.CoreCandidateSHA)
	precSHA := strings.TrimSpace(req.PrecedentLibrarySHA256)
	modelID := strings.TrimSpace(req.ModelID)
	routeID := strings.TrimSpace(req.RouteID)
	thinking := strings.TrimSpace(req.ThinkingMode)
	if jobID == "" || candidateSHA == "" || routeID == "" || thinking == "" {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: jobId, coreCandidateSha, routeId, and thinkingMode are required", ErrStageAPreregistrationInvalid)
	}
	if !isValidSHA256Hex(precSHA) {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: 64-hex precedentLibrarySha256 is required", ErrStageAPreregistrationInvalid)
	}
	if modelID != StageAModelDeepSeekV41Flash {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: modelId=%q must be %q", ErrStageAPreregistrationInvalid, modelID, StageAModelDeepSeekV41Flash)
	}
	now := req.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowStr := now.Format(time.RFC3339Nano)
	initTpl := req.InitialTemplates
	if initTpl.Revision == 0 {
		initTpl.Revision = 1
	}
	if strings.TrimSpace(initTpl.RecordedAtUTC) == "" {
		initTpl.RecordedAtUTC = nowStr
	}
	if err := validateTemplateBinding(initTpl, 1); err != nil {
		return nil, StageAPreregistrationSpec{}, err
	}

	// Collect strictly the 8 dev_calibration tasks P3-DEV-01..08; never admit holdout tasks.
	devSpecs := make([]Phase3TaskSpec, 0, StageADevTaskCount)
	for _, t := range manifest.Tasks {
		if t.Split == CalibrationSplitDev {
			devSpecs = append(devSpecs, t)
		}
	}
	sort.Slice(devSpecs, func(i, j int) bool { return devSpecs[i].TaskID < devSpecs[j].TaskID })
	if len(devSpecs) != StageADevTaskCount {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: expected %d dev_calibration tasks, got %d", ErrStageAPreregistrationInvalid, StageADevTaskCount, len(devSpecs))
	}
	for i, t := range devSpecs {
		wantID := fmt.Sprintf("P3-DEV-%02d", i+1)
		if t.TaskID != wantID {
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: expected dev task %q at position %d, got %q", ErrStageAPreregistrationInvalid, wantID, i+1, t.TaskID)
		}
	}

	seed := sha256Hex("aci-stage-a-v1|" + FrozenPhase3CorpusManifestSHA256 + "|" + jobID)
	cfg := DefaultControlledExplorationConfig(seed)
	if err := cfg.Validate(); err != nil {
		return nil, StageAPreregistrationSpec{}, err
	}

	preregTasks := make([]StageAPreregisteredTask, 0, StageADevTaskCount)
	for i, t := range devSpecs {
		pairID := "pair-" + sha256Hex("aci-stage-a-pair-v1|" + seed + "|" + t.TaskID)[:32]
		arm, prop := assignPreRegisteredExplorationArm(cfg, t.TaskID, pairID)
		stratum := strings.TrimSpace(t.RiskRegime)
		if stratum == "" {
			stratum = string(t.Category)
		}
		preregTasks = append(preregTasks, StageAPreregisteredTask{
			OrderIndex:             i + 1,
			TaskID:                 t.TaskID,
			Split:                  CalibrationSplitDev,
			StratumKey:             stratum,
			PairID:                 pairID,
			BaselineArm:            ArmNoMemoryControl,
			AssignedExplorationArm: arm,
			ExplorationPropensity:  prop,
			VerifierID:             fmt.Sprintf("%s:%s", t.TaskID, t.ExternalVerifierSHA256[:16]),
			ExternalVerifierSHA256: t.ExternalVerifierSHA256,
			InitialFilesSHA256:     aggregateDigestMapSHA256(t.InitialFileSHA256),
			TimeoutSeconds:         StageATaskTimeoutSeconds,
			MaxSteps:               StageAMaxSteps,
		})
	}

	primaryEstimands := slices.Clone(req.PrimaryEstimands)
	if len(primaryEstimands) == 0 {
		primaryEstimands = []string{
			"paired_pass_rate_delta",
			"paired_harm_rate_upper_bound",
			"total_tokens_delta",
			"effective_time_ms_delta",
			"actual_cost_usd_delta",
		}
	}
	secondaryEstimands := slices.Clone(req.SecondaryEstimands)
	if len(secondaryEstimands) == 0 {
		secondaryEstimands = []string{
			"placebo_vs_aci_delta",
			"autonomous_pull_vs_aci_delta",
			"cache_read_write_split",
			"infra_recovery_rate",
			"manski_lee_bounds",
		}
	}

	spec := StageAPreregistrationSpec{
		SchemaVersion:                    StageASchemaVersion,
		JobID:                            jobID,
		Option:                           StageAOptionA,
		CoreCandidateSHA:                 candidateSHA,
		CorpusManifestSHA256:             FrozenPhase3CorpusManifestSHA256,
		PrecedentLibrarySHA256:           precSHA,
		RandomizationSeed:                seed,
		ExplorePropensity:                cfg.ExplorePropensity,
		PlaceboPropensity:                cfg.PlaceboPropensity,
		PullPropensity:                   cfg.PullPropensity,
		NoMemoryPropensity:               cfg.NoMemoryPropensity,
		ModelID:                          modelID,
		RouteID:                          routeID,
		ThinkingMode:                     thinking,
		Concurrency:                      StageAConcurrency,
		TaskTimeoutSeconds:               StageATaskTimeoutSeconds,
		MaxSteps:                         StageAMaxSteps,
		MaxHandshakeRuns:                 StageAMaxHandshakeRuns,
		MaxLogicalRuns:                   StageAMaxLogicalRunsOptionA,
		MaxInfraRecoveryPerTask:          StageAMaxInfraRecoveryPerTask,
		NoCumulativeMonetaryOrRequestCap: true,
		EstimatedRequestsRange:           StageAEstimatedRequestsRange,
		EstimatedTokensRange:             StageAEstimatedTokensRange,
		EstimatedCatalogUSDRange:         StageAEstimatedCatalogUSDRange,
		ProductionACIEnabled:             false,
		StageBAuthorized:                 false,
		HoldoutBlocked:                   true,
		StoppingRule:                     DefaultStageAStoppingRule(),
		PrimaryEstimands:                 primaryEstimands,
		SecondaryEstimands:               secondaryEstimands,
		InitialTemplates:                 initTpl,
		ActiveTemplates:                  initTpl,
		TemplateRevisions:                []StageATemplateBinding{initTpl},
		TemplatesFrozen:                  false,
		Tasks:                            preregTasks,
		CreatedAtUTC:                     nowStr,
	}
	spec.BasePreregistrationSHA256 = computeStageABasePreregistrationSHA256(spec)
	spec.PreregistrationSHA256 = computeStageAFullPreregistrationSHA256(spec)

	var launchKey [32]byte
	if _, err := rand.Read(launchKey[:]); err != nil {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: generate launch key: %w", err)
	}

	ledger, err := newEpisodeLedgerWithKey(cfg, manifest, FrozenPhase3CorpusManifestSHA256, false, launchKey)
	if err != nil {
		return nil, StageAPreregistrationSpec{}, err
	}
	for _, pt := range spec.Tasks {
		if err := ledger.PreregisterFrozenPair(pt.PairID, pt.TaskID, pt.StratumKey, pt.AssignedExplorationArm, pt.ExplorationPropensity); err != nil {
			return nil, StageAPreregistrationSpec{}, err
		}
	}

	// Refuse to overwrite an existing non-empty Stage A store; use OpenStageAStore for restarts.
	if st, statErr := os.Stat(dbPath); statErr == nil && st.Size() > 0 {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: stage A store %q already exists; reopen with OpenStageAStore instead of overwriting Phase 0 preregistration", ErrStageAPreregistrationInvalid, dbPath)
	}

	db, err := openStageASQLite(dbPath)
	if err != nil {
		return nil, StageAPreregistrationSpec{}, err
	}
	if err := os.Chmod(dbPath, 0o600); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: chmod 0600 db: %w", err)
	}
	if _, err := db.ExecContext(ctx, stageASchemaSQL); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: init schema: %w", err)
	}

	tx, err := beginImmediateTx(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, err
	}
	defer func() { _ = tx.Rollback() }()

	specJSON, err := json.Marshal(spec)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, err
	}
	initTplJSON, err := json.Marshal(initTpl)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_meta (
			id, schema_version, job_id, launch_key_hex, spec_json,
			base_prereg_sha256, prereg_sha256, templates_frozen, templates_frozen_at_utc,
			gate_status, gate_pass_count, gate_fail_count, gate_infra_fail_count,
			gate_reason, gate_evaluated_at_utc, halted, halt_reason,
			unconfirmed_accounting_locked, unconfirmed_lock_reason
		) VALUES (1, ?, ?, ?, ?, ?, ?, 0, '', 'pending', 0, 0, 0, '', '', 0, '', 0, '')
	`, spec.SchemaVersion, spec.JobID, hex.EncodeToString(launchKey[:]), string(specJSON), spec.BasePreregistrationSHA256, spec.PreregistrationSHA256); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: insert meta: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_template_revisions (revision, binding_json, recorded_at_utc)
		VALUES (?, ?, ?)
	`, initTpl.Revision, string(initTplJSON), initTpl.RecordedAtUTC); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: insert initial template revision: %w", err)
	}
	for _, pt := range spec.Tasks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO stage_a_tasks (
				task_id, order_index, pair_id, stratum_key, assigned_arm, propensity,
				verifier_id, verifier_sha256, initial_files_sha256, timeout_seconds, max_steps
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, pt.TaskID, pt.OrderIndex, pt.PairID, pt.StratumKey, string(pt.AssignedExplorationArm),
			pt.ExplorationPropensity, pt.VerifierID, pt.ExternalVerifierSHA256,
			pt.InitialFilesSHA256, pt.TimeoutSeconds, pt.MaxSteps); err != nil {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: insert task %s: %w", pt.TaskID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: commit Phase 0 preregistration: %w", err)
	}

	store := &StageAStore{
		dbPath:   dbPath,
		db:       db,
		manifest: *manifest,
		spec:     spec,
		ledger:   ledger,
	}
	return store, cloneStageASpec(spec), nil
}

// OpenStageAStore reopens an existing durable Stage A SQLite store after a process restart,
// cryptographically verifies Phase 0 preregistration integrity against the pinned manifest,
// restores all 8 frozen pairs and all completed Stage A.1/A.2 launch receipts into a fresh
// ExplorationEpisodeLedger, and preserves any interrupted in-flight attempts without dropping data.
func OpenStageAStore(
	ctx context.Context,
	dbPath string,
	manifest *Phase3CorpusManifest,
	expectedManifestSHA256 string,
) (*StageAStore, StageAPreregistrationSpec, error) {
	if manifest == nil {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: nil corpus manifest", ErrStageAPreregistrationInvalid)
	}
	if err := VerifyPinnedCorpusManifest(*manifest, expectedManifestSHA256); err != nil {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: %v", ErrStageAPreregistrationInvalid, err)
	}
	if expectedManifestSHA256 != FrozenPhase3CorpusManifestSHA256 {
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: expectedManifestSHA256 mismatches pinned digest", ErrStageAPreregistrationInvalid)
	}
	db, err := openStageASQLite(dbPath)
	if err != nil {
		return nil, StageAPreregistrationSpec{}, err
	}
	if err := ensureStageACompatSchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: ensure compat schema: %v", ErrStageAPersistenceHalted, err)
	}

	var (
		schemaVer     string
		jobID         string
		launchKeyHex  string
		specJSON      string
		storedBaseSHA string
		storedFullSHA string
		tplFrozenInt  int
		tplFrozenAt   string
		haltedInt     int
		haltReason    string
	)
	err = db.QueryRowContext(ctx, `
		SELECT schema_version, job_id, launch_key_hex, spec_json,
		       base_prereg_sha256, prereg_sha256, templates_frozen, templates_frozen_at_utc,
		       halted, halt_reason
		FROM stage_a_meta WHERE id = 1
	`).Scan(&schemaVer, &jobID, &launchKeyHex, &specJSON, &storedBaseSHA, &storedFullSHA, &tplFrozenInt, &tplFrozenAt, &haltedInt, &haltReason)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: load stage_a_meta: %v", ErrStageAPreregistrationTampered, err)
	}
	if schemaVer != StageASchemaVersion {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: unsupported schema_version %q", ErrStageAPreregistrationTampered, schemaVer)
	}
	keyBytes, err := hex.DecodeString(launchKeyHex)
	if err != nil || len(keyBytes) != 32 {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: invalid persisted launch key", ErrStageAPreregistrationTampered)
	}
	var launchKey [32]byte
	copy(launchKey[:], keyBytes)

	var spec StageAPreregistrationSpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: decode spec_json: %v", ErrStageAPreregistrationTampered, err)
	}
	if spec.JobID != jobID || spec.CorpusManifestSHA256 != FrozenPhase3CorpusManifestSHA256 || spec.ModelID != StageAModelDeepSeekV41Flash {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: meta/spec jobId, manifest, or modelId mismatch", ErrStageAPreregistrationTampered)
	}
	if spec.TemplatesFrozen != (tplFrozenInt == 1) || spec.TemplatesFrozenAtUTC != tplFrozenAt {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: templates_frozen mismatch between meta and spec", ErrStageAPreregistrationTampered)
	}

	// Reload append-only template revisions and verify exact match against spec.
	revRows, err := db.QueryContext(ctx, `SELECT revision, binding_json FROM stage_a_template_revisions ORDER BY revision ASC`)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: query template revisions: %v", ErrStageAPreregistrationTampered, err)
	}
	var dbRevs []StageATemplateBinding
	for revRows.Next() {
		var rev int
		var bJSON string
		if err := revRows.Scan(&rev, &bJSON); err != nil {
			_ = revRows.Close()
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, err
		}
		var b StageATemplateBinding
		if err := json.Unmarshal([]byte(bJSON), &b); err != nil || b.Revision != rev {
			_ = revRows.Close()
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: corrupted template revision %d", ErrStageAPreregistrationTampered, rev)
		}
		dbRevs = append(dbRevs, b)
	}
	_ = revRows.Close()
	if len(dbRevs) == 0 || len(dbRevs) != len(spec.TemplateRevisions) {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: template revision count mismatch (db=%d spec=%d)", ErrStageAPreregistrationTampered, len(dbRevs), len(spec.TemplateRevisions))
	}
	for i := range dbRevs {
		rawDB, _ := json.Marshal(dbRevs[i])
		rawSpec, _ := json.Marshal(spec.TemplateRevisions[i])
		if string(rawDB) != string(rawSpec) {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: template revision %d drifted between table and spec", ErrStageAPreregistrationTampered, i+1)
		}
	}

	// Reload stage_a_tasks table and cross-verify against spec + manifest.
	taskRows, err := db.QueryContext(ctx, `
		SELECT task_id, order_index, pair_id, stratum_key, assigned_arm, propensity,
		       verifier_id, verifier_sha256, initial_files_sha256, timeout_seconds, max_steps
		FROM stage_a_tasks ORDER BY order_index ASC
	`)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: query stage_a_tasks: %v", ErrStageAPreregistrationTampered, err)
	}
	var dbTasks []StageAPreregisteredTask
	for taskRows.Next() {
		var pt StageAPreregisteredTask
		var armStr string
		if err := taskRows.Scan(&pt.TaskID, &pt.OrderIndex, &pt.PairID, &pt.StratumKey, &armStr, &pt.ExplorationPropensity,
			&pt.VerifierID, &pt.ExternalVerifierSHA256, &pt.InitialFilesSHA256, &pt.TimeoutSeconds, &pt.MaxSteps); err != nil {
			_ = taskRows.Close()
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, err
		}
		pt.Split = CalibrationSplitDev
		pt.BaselineArm = ArmNoMemoryControl
		pt.AssignedExplorationArm = ExplorationArm(armStr)
		dbTasks = append(dbTasks, pt)
	}
	_ = taskRows.Close()
	if len(dbTasks) != StageADevTaskCount || len(spec.Tasks) != StageADevTaskCount {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: expected 8 preregistered tasks, got db=%d spec=%d", ErrStageAPreregistrationTampered, len(dbTasks), len(spec.Tasks))
	}
	for i := range dbTasks {
		rawDB, _ := json.Marshal(dbTasks[i])
		rawSpec, _ := json.Marshal(spec.Tasks[i])
		if string(rawDB) != string(rawSpec) {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: task row %s mutated between stage_a_tasks and spec", ErrStageAPreregistrationTampered, dbTasks[i].TaskID)
		}
	}

	// Recompute deterministic randomization seed, PairIDs, arms, and both preregistration SHA-256 digests.
	wantSeed := sha256Hex("aci-stage-a-v1|" + FrozenPhase3CorpusManifestSHA256 + "|" + spec.JobID)
	if spec.RandomizationSeed != wantSeed {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: randomization seed tampered", ErrStageAPreregistrationTampered)
	}
	cfg := DefaultControlledExplorationConfig(wantSeed)
	for i, pt := range spec.Tasks {
		wantID := fmt.Sprintf("P3-DEV-%02d", i+1)
		wantPair := "pair-" + sha256Hex("aci-stage-a-pair-v1|" + wantSeed + "|" + wantID)[:32]
		wantArm, wantProp := assignPreRegisteredExplorationArm(cfg, wantID, wantPair)
		if pt.TaskID != wantID || pt.PairID != wantPair || pt.AssignedExplorationArm != wantArm || math.Abs(pt.ExplorationPropensity-wantProp) > 1e-9 {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: task %s PairID/arm/propensity tampered", ErrStageAPreregistrationTampered, pt.TaskID)
		}
	}
	gotBaseSHA := computeStageABasePreregistrationSHA256(spec)
	gotFullSHA := computeStageAFullPreregistrationSHA256(spec)
	if gotBaseSHA != storedBaseSHA || gotBaseSHA != spec.BasePreregistrationSHA256 {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: basePreregistrationSha256 mismatch (got=%s stored=%s)", ErrStageAPreregistrationTampered, gotBaseSHA, storedBaseSHA)
	}
	if gotFullSHA != storedFullSHA || gotFullSHA != spec.PreregistrationSHA256 {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: preregistrationSha256 mismatch (got=%s stored=%s)", ErrStageAPreregistrationTampered, gotFullSHA, storedFullSHA)
	}

	// Re-hydrate ExplorationEpisodeLedger with persisted launchKey, all 8 frozen pairs, and
	// cryptographically verified completed A.1 baselines and A.2 explorations.
	ledger, err := newEpisodeLedgerWithKey(cfg, manifest, FrozenPhase3CorpusManifestSHA256, false, launchKey)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, err
	}
	taskByID := make(map[string]StageAPreregisteredTask, len(spec.Tasks))
	for _, pt := range spec.Tasks {
		taskByID[pt.TaskID] = pt
		if err := ledger.PreregisterFrozenPair(pt.PairID, pt.TaskID, pt.StratumKey, pt.AssignedExplorationArm, pt.ExplorationPropensity); err != nil {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, err
		}
	}

	attRows, err := db.QueryContext(ctx, `
		SELECT attempt_id, phase, status, task_id, pair_id, assigned_arm, session_id, verifier_passed, verifier_infra_failed, launch_record_json, launch_seal_hex
		FROM stage_a_attempts
		WHERE phase IN ('baseline', 'exploration') AND (status = 'completed' OR launch_record_json <> '')
		ORDER BY CASE phase WHEN 'baseline' THEN 1 ELSE 2 END, started_at_utc ASC
	`)
	if err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("aci stage a: load completed attempts: %w", err)
	}
	type restoreItem struct {
		attemptID           string
		phase               StageAPhase
		status              StageAAttemptStatus
		taskID              string
		pairID              string
		assignedArm         ExplorationArm
		sessionID           string
		verifierPassed      sql.NullInt64
		verifierInfraFailed sql.NullInt64
		launchStr           string
		sealHex             string
	}
	var toRestore []restoreItem
	for attRows.Next() {
		var it restoreItem
		var phaseStr, armStr string
		if err := attRows.Scan(&it.attemptID, &phaseStr, &it.status, &it.taskID, &it.pairID, &armStr, &it.sessionID, &it.verifierPassed, &it.verifierInfraFailed, &it.launchStr, &it.sealHex); err != nil {
			_ = attRows.Close()
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, err
		}
		it.phase = StageAPhase(phaseStr)
		it.assignedArm = ExplorationArm(armStr)
		toRestore = append(toRestore, it)
	}
	if err := attRows.Err(); err != nil {
		_ = attRows.Close()
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, err
	}
	_ = attRows.Close()

	for _, it := range toRestore {
		pt, ok := taskByID[it.taskID]
		if !ok {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: completed attempt references unknown task %q", ErrStageAPreregistrationTampered, it.taskID)
		}
		launch, err := decodeSealedLaunchRecord(it.launchStr, it.sealHex)
		if err != nil {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: decode launch for %s/%s: %v", ErrStageAPreregistrationTampered, it.phase, it.taskID, err)
		}
		// Cross-verify SQLite summary columns against the cryptographically sealed launch record.
		expectedStatus, _ := stageAVerifierSettlement(launch)
		if it.status != expectedStatus || it.taskID != launch.TaskID || it.attemptID != launch.StageAAttemptID || it.pairID != launch.PairID || it.assignedArm != launch.AssignedArm || it.sessionID != launch.SessionID ||
			!it.verifierPassed.Valid || (it.verifierPassed.Int64 == 1) != launch.VerifierPassed ||
			!it.verifierInfraFailed.Valid || (it.verifierInfraFailed.Int64 == 1) != launch.VerifierInfraFailed {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: attempt columns tampered relative to sealed launch for %s/%s", ErrStageAPreregistrationTampered, it.phase, it.taskID)
		}
		if launch.VerifierInfraFailed {
			if _, err := ledger.verifyTrustedLaunch(ctx, launch); err != nil {
				_ = db.Close()
				return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: restore verifier infrastructure evidence: %v", ErrStageAPreregistrationTampered, err)
			}
			continue // Failed evidence must not occupy the recovered pair slot.
		}
		if it.phase == StageAPhaseBaselineA1 {
			if err := ledger.restorePairedBaseline(ctx, launch, pt.StratumKey); err != nil {
				_ = db.Close()
				return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: restore baseline %s: %v", ErrStageAPreregistrationTampered, it.taskID, err)
			}
		} else {
			if err := ledger.restorePairedExploration(ctx, launch, pt.StratumKey); err != nil {
				_ = db.Close()
				return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: restore exploration %s: %v", ErrStageAPreregistrationTampered, it.taskID, err)
			}
		}
	}

	store := &StageAStore{
		dbPath:     dbPath,
		db:         db,
		manifest:   *manifest,
		spec:       spec,
		ledger:     ledger,
		halted:     haltedInt == 1,
		haltReason: haltReason,
	}
	if spec.TemplatesFrozen {
		delta, err := stageAHandshakeDelta(ctx, db, spec)
		if err != nil || spec.ActiveTemplates.HandshakeDeltaTokens == nil || delta != *spec.ActiveTemplates.HandshakeDeltaTokens || delta > StageAMaxHandshakeTokenDelta {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: frozen templates lack matching handshake evidence", ErrStageAPreregistrationTampered)
		}
	}
	// If stage_a_meta records a non-pending baseline gate, cross-verify it against actual settled A.1 attempts.
	var storedGateStatus string
	var storedGatePass int
	if err := db.QueryRowContext(ctx, `SELECT gate_status, gate_pass_count FROM stage_a_meta WHERE id = 1`).Scan(&storedGateStatus, &storedGatePass); err != nil {
		_ = db.Close()
		return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: read gate status: %v", ErrStageAPreregistrationTampered, err)
	}
	if StageABaselineGateStatus(storedGateStatus) != StageABaselineGatePending {
		liveDec, gErr := store.computeBaselineGateLocked(ctx, db, time.Now().UTC())
		if gErr != nil || liveDec.Status != StageABaselineGateStatus(storedGateStatus) || liveDec.PassedCount != storedGatePass {
			_ = db.Close()
			return nil, StageAPreregistrationSpec{}, fmt.Errorf("%w: persisted gate_status=%q (pass=%d) mismatches settled A.1 attempts (err=%v live=%+v)",
				ErrStageAPreregistrationTampered, storedGateStatus, storedGatePass, gErr, liveDec)
		}
	}
	return store, cloneStageASpec(spec), nil
}

// Close closes the underlying SQLite database connection.
func (s *StageAStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}

// Spec returns a defensive deep copy of the current Phase 0 preregistration specification.
func (s *StageAStore) Spec() StageAPreregistrationSpec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneStageASpec(s.spec)
}

func cloneStageASpec(in StageAPreregistrationSpec) StageAPreregistrationSpec {
	out := in
	out.PrimaryEstimands = slices.Clone(in.PrimaryEstimands)
	out.SecondaryEstimands = slices.Clone(in.SecondaryEstimands)
	out.Tasks = slices.Clone(in.Tasks)
	out.TemplateRevisions = make([]StageATemplateBinding, len(in.TemplateRevisions))
	for i, r := range in.TemplateRevisions {
		out.TemplateRevisions[i] = cloneTemplateBinding(r)
	}
	out.InitialTemplates = cloneTemplateBinding(in.InitialTemplates)
	out.ActiveTemplates = cloneTemplateBinding(in.ActiveTemplates)
	return out
}

func cloneTemplateBinding(in StageATemplateBinding) StageATemplateBinding {
	out := in
	if in.HandshakeDeltaTokens != nil {
		v := *in.HandshakeDeltaTokens
		out.HandshakeDeltaTokens = &v
	}
	return out
}

func (s *StageAStore) latchPersistenceHaltLocked(op string, err error) error {
	if err == nil {
		return nil
	}
	if !s.halted {
		s.halted = true
		s.haltReason = fmt.Sprintf("%s: %v", op, err)
	}
	return fmt.Errorf("%w: %s: %v", ErrStageAPersistenceHalted, op, err)
}

func (s *StageAStore) checkOperationalLocked(ctx context.Context, tx *sql.Tx) error {
	if s.halted {
		return fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	var haltedInt, unconfInt int
	var haltReason, unconfReason string
	if err := tx.QueryRowContext(ctx, `SELECT halted, halt_reason, unconfirmed_accounting_locked, unconfirmed_lock_reason FROM stage_a_meta WHERE id = 1`).
		Scan(&haltedInt, &haltReason, &unconfInt, &unconfReason); err != nil {
		return s.latchPersistenceHaltLocked("read operational flags", err)
	}
	if haltedInt == 1 {
		s.halted = true
		s.haltReason = haltReason
		return fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, haltReason)
	}
	if unconfInt == 1 {
		return fmt.Errorf("%w: %s", ErrStageAUnconfirmedAccountingLocked, unconfReason)
	}
	var lockedReqs int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_requests WHERE unconfirmed_locked = 1`).Scan(&lockedReqs); err != nil {
		return s.latchPersistenceHaltLocked("count unconfirmed requests", err)
	}
	if lockedReqs > 0 {
		return fmt.Errorf("%w: %d request(s) have unconfirmed usage locked", ErrStageAUnconfirmedAccountingLocked, lockedReqs)
	}
	return nil
}

func beginImmediateTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	if db == nil {
		return nil, fmt.Errorf("%w: database is closed", ErrStageAPersistenceHalted)
	}
	return db.BeginTx(ctx, nil)
}

// AppendHandshakeTemplateRevision appends a new prompt/placebo template revision strictly AFTER
// Phase 0 preregistration and strictly BEFORE FreezeTemplatesBeforeBaseline and the first Stage A.1
// baseline run. PairID, TaskID mapping, randomization seed, and frozen exploration arms are NEVER
// altered and BasePreregistrationSHA256 stays bit-for-bit identical.
func (s *StageAStore) AppendHandshakeTemplateRevision(ctx context.Context, rev StageATemplateBinding) (StageAPreregistrationSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return StageAPreregistrationSpec{}, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if s.spec.TemplatesFrozen {
		return StageAPreregistrationSpec{}, ErrStageATemplatesAlreadyFrozen
	}
	wantRev := len(s.spec.TemplateRevisions) + 1
	rev.Revision = wantRev
	if strings.TrimSpace(rev.RecordedAtUTC) == "" {
		rev.RecordedAtUTC = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(rev.RevisionReason) == "" {
		return StageAPreregistrationSpec{}, fmt.Errorf("%w: revisionReason is required for append-only handshake template revision", ErrStageAPreregistrationInvalid)
	}
	if err := validateTemplateBinding(rev, wantRev); err != nil {
		return StageAPreregistrationSpec{}, err
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("begin template revision tx", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageAPreregistrationSpec{}, err
	}
	if err := s.checkNoInFlightOrInterruptedLocked(ctx, tx); err != nil {
		return StageAPreregistrationSpec{}, err
	}
	if _, err := stageAHandshakeDelta(ctx, tx, s.spec); err != nil {
		return StageAPreregistrationSpec{}, err
	}
	rev.HandshakeDeltaTokens = nil

	var frozenInt int
	if err := tx.QueryRowContext(ctx, `SELECT templates_frozen FROM stage_a_meta WHERE id = 1`).Scan(&frozenInt); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("read templates_frozen", err)
	}
	if frozenInt == 1 {
		return StageAPreregistrationSpec{}, ErrStageATemplatesAlreadyFrozen
	}
	var baselineCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE phase IN ('baseline', 'exploration')`).Scan(&baselineCount); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("count baseline attempts", err)
	}
	if baselineCount > 0 {
		return StageAPreregistrationSpec{}, fmt.Errorf("%w: cannot revise templates after baseline execution started", ErrStageATemplatesAlreadyFrozen)
	}

	updated := cloneStageASpec(s.spec)
	updated.ActiveTemplates = cloneTemplateBinding(rev)
	updated.TemplateRevisions = append(updated.TemplateRevisions, cloneTemplateBinding(rev))
	// BasePreregistrationSHA256 MUST stay strictly unchanged.
	if computeStageABasePreregistrationSHA256(updated) != updated.BasePreregistrationSHA256 {
		return StageAPreregistrationSpec{}, fmt.Errorf("%w: base preregistration invariant violated during template revision", ErrStageAPreregistrationTampered)
	}
	updated.PreregistrationSHA256 = computeStageAFullPreregistrationSHA256(updated)

	revJSON, err := json.Marshal(rev)
	if err != nil {
		return StageAPreregistrationSpec{}, err
	}
	specJSON, err := json.Marshal(updated)
	if err != nil {
		return StageAPreregistrationSpec{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_template_revisions (revision, binding_json, recorded_at_utc)
		VALUES (?, ?, ?)
	`, rev.Revision, string(revJSON), rev.RecordedAtUTC); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("insert template revision", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_meta SET spec_json = ?, prereg_sha256 = ? WHERE id = 1
	`, string(specJSON), updated.PreregistrationSHA256); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("update meta template revision", err)
	}
	if err := tx.Commit(); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("commit template revision", err)
	}
	s.spec = updated
	return cloneStageASpec(updated), nil
}

// FreezeTemplatesBeforeBaseline verifies that a completed tokenizer handshake achieved
// |tok(placebo) - tok(hint)| <= 2 and permanently freezes the prompt & placebo template SHA-256
// prior to the first Stage A.1 baseline request.
func (s *StageAStore) FreezeTemplatesBeforeBaseline(ctx context.Context, now time.Time) (StageAPreregistrationSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return StageAPreregistrationSpec{}, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if s.spec.TemplatesFrozen {
		return cloneStageASpec(s.spec), nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("begin freeze templates tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageAPreregistrationSpec{}, err
	}
	var baselineCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE phase IN ('baseline', 'exploration')`).Scan(&baselineCount); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("count baselines before freeze", err)
	}
	if baselineCount > 0 {
		return StageAPreregistrationSpec{}, fmt.Errorf("%w: baselines already started before freeze", ErrStageATemplatesAlreadyFrozen)
	}

	if err := s.checkNoInFlightOrInterruptedLocked(ctx, tx); err != nil {
		return StageAPreregistrationSpec{}, err
	}
	delta, err := stageAHandshakeDelta(ctx, tx, s.spec)
	if err != nil {
		return StageAPreregistrationSpec{}, err
	}
	if delta < 0 || delta > StageAMaxHandshakeTokenDelta {
		return StageAPreregistrationSpec{}, fmt.Errorf("%w: latest handshake delta=%d exceeds +-%d tokens; revise placebo template and re-run handshake", ErrStageAHandshakeDeltaExceeded, delta, StageAMaxHandshakeTokenDelta)
	}

	frozenAt := now.UTC().Format(time.RFC3339Nano)
	updated := cloneStageASpec(s.spec)
	updated.TemplatesFrozen = true
	updated.TemplatesFrozenAtUTC = frozenAt
	updated.ActiveTemplates.HandshakeDeltaTokens = &delta
	updated.PreregistrationSHA256 = computeStageAFullPreregistrationSHA256(updated)
	specJSON, err := json.Marshal(updated)
	if err != nil {
		return StageAPreregistrationSpec{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_meta
		SET spec_json = ?, prereg_sha256 = ?, templates_frozen = 1, templates_frozen_at_utc = ?
		WHERE id = 1
	`, string(specJSON), updated.PreregistrationSHA256, frozenAt); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("freeze templates in meta", err)
	}
	if err := tx.Commit(); err != nil {
		return StageAPreregistrationSpec{}, s.latchPersistenceHaltLocked("commit freeze templates", err)
	}
	s.spec = updated
	return cloneStageASpec(updated), nil
}

func (s *StageAStore) countLogicalRunsLocked(ctx context.Context, tx *sql.Tx) (int, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(DISTINCT logical_run_slot) FROM stage_a_attempts`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *StageAStore) checkNoInFlightOrInterruptedLocked(ctx context.Context, tx *sql.Tx) error {
	var inFlightID string
	err := tx.QueryRowContext(ctx, `SELECT attempt_id FROM stage_a_attempts WHERE status = 'in_flight' LIMIT 1`).Scan(&inFlightID)
	if err == nil {
		return fmt.Errorf("%w: attempt %q is currently in-flight", ErrStageAConcurrencyViolation, inFlightID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return s.latchPersistenceHaltLocked("check in_flight", err)
	}
	return nil
}

// InFlightAttempts returns any attempt currently marked in_flight (e.g. after a process crash) so
// callers can explicitly reconcile them via MarkInterruptedAttempt instead of silently dropping data.
func (s *StageAStore) InFlightAttempts(ctx context.Context) ([]StageAAttemptRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT attempt_id FROM stage_a_attempts WHERE status = 'in_flight' ORDER BY started_at_utc ASC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	out := make([]StageAAttemptRecord, 0, len(ids))
	for _, id := range ids {
		rec, err := s.loadAttemptLocked(ctx, s.db, id)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// MarkInterruptedAttempt reconciles an orphaned in_flight attempt discovered after a process crash
// or interruption. It preserves the attempt permanently as status='interrupted' (IncludedInITT=true)
// and locks unconfirmed accounting whenever any forwarded/unconfirmed request was attached to it.
func (s *StageAStore) MarkInterruptedAttempt(ctx context.Context, attemptID, reason string, now time.Time) (StageAAttemptRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return StageAAttemptRecord{}, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if strings.TrimSpace(attemptID) == "" || strings.TrimSpace(reason) == "" {
		return StageAAttemptRecord{}, fmt.Errorf("%w: attemptId and reason are required", ErrStageAPreregistrationInvalid)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("begin mark interrupted tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM stage_a_attempts WHERE attempt_id = ?`, attemptID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return StageAAttemptRecord{}, fmt.Errorf("%w: attempt %q not found", ErrStageAPreregistrationInvalid, attemptID)
	}
	if err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("query attempt status", err)
	}
	if StageAAttemptStatus(status) != StageAAttemptInFlight {
		return StageAAttemptRecord{}, fmt.Errorf("%w: attempt %q has status=%q, not in_flight", ErrStageAAttemptAlreadySettled, attemptID, status)
	}

	// Any still-open forwarded/attempted request on the crashed attempt becomes unconfirmed & locked.
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_requests
		SET status = 'unconfirmed', unconfirmed_locked = 1, failure_class = ?, finished_at_utc = ?
		WHERE attempt_id = ? AND status IN ('attempted', 'forwarded')
	`, string(StageAFailureProcessInterrupted), now.UTC().Format(time.RFC3339Nano), attemptID); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("lock interrupted requests", err)
	}
	var unconfCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_requests WHERE attempt_id = ? AND unconfirmed_locked = 1`, attemptID).Scan(&unconfCount); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("count interrupted unconfirmed", err)
	}
	hasUnconf := 0
	if unconfCount > 0 {
		hasUnconf = 1
		if _, err := tx.ExecContext(ctx, `
			UPDATE stage_a_meta SET unconfirmed_accounting_locked = 1, unconfirmed_lock_reason = ? WHERE id = 1
		`, fmt.Sprintf("interrupted attempt %s has %d unconfirmed request(s)", attemptID, unconfCount)); err != nil {
			return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("latch unconfirmed lock", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_attempts
		SET status = 'interrupted', failure_class = ?, recovery_reason = ?,
		    has_unconfirmed_accounting = ?, finished_at_utc = ?
		WHERE attempt_id = ?
	`, string(StageAFailureProcessInterrupted), strings.TrimSpace(reason), hasUnconf, now.UTC().Format(time.RFC3339Nano), attemptID); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("update interrupted attempt", err)
	}
	if err := tx.Commit(); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("commit interrupted attempt", err)
	}
	return s.loadAttemptLocked(ctx, s.db, attemptID)
}

func mintAttemptID(prefix string) string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return prefix + "-" + hex.EncodeToString(raw[:])
}

// BeginHandshakeRun reserves one of the <= 2 tokenizer handshake logical slots strictly AFTER
// Phase 0 preregistration and strictly BEFORE template freeze and the first Stage A.1 baseline.
func (s *StageAStore) BeginHandshakeRun(ctx context.Context, auth *StageAOwnerAuthorization, handshakeIndex int, now time.Time) (StageARunPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := VerifyStageAOwnerAuthorization(auth, s.spec, now); err != nil {
		return StageARunPlan{}, err
	}
	if handshakeIndex < 1 || handshakeIndex > StageAMaxHandshakeRuns {
		return StageARunPlan{}, fmt.Errorf("%w: handshakeIndex=%d must be in [1..%d]", ErrStageAHandshakeLimitExceeded, handshakeIndex, StageAMaxHandshakeRuns)
	}
	if s.spec.TemplatesFrozen {
		return StageARunPlan{}, ErrStageATemplatesAlreadyFrozen
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("begin handshake tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}
	if err := s.checkNoInFlightOrInterruptedLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}
	var baselineCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE phase IN ('baseline', 'exploration')`).Scan(&baselineCount); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("count baselines before handshake", err)
	}
	if baselineCount > 0 {
		return StageARunPlan{}, fmt.Errorf("%w: cannot run tokenizer handshake after baseline execution started", ErrStageATemplatesAlreadyFrozen)
	}

	taskID := fmt.Sprintf("HANDSHAKE-%d", handshakeIndex)
	slot := fmt.Sprintf("handshake:%d", handshakeIndex)
	var existing int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE phase = 'handshake' AND task_id = ?`, taskID).Scan(&existing); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("count existing handshake slot", err)
	}
	if existing > 0 {
		return StageARunPlan{}, fmt.Errorf("%w: handshake slot %s already used", ErrStageAHandshakeLimitExceeded, taskID)
	}
	logicalUsed, err := s.countLogicalRunsLocked(ctx, tx)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("count logical runs", err)
	}
	if logicalUsed+1 > StageAMaxLogicalRunsOptionA {
		return StageARunPlan{}, fmt.Errorf("%w: used=%d limit=%d", ErrStageALogicalRunLimitExceeded, logicalUsed, StageAMaxLogicalRunsOptionA)
	}

	attemptID := mintAttemptID("hs")
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_attempts (
			attempt_id, phase, task_id, pair_id, assigned_arm, propensity,
			logical_run_slot, attempt_number, is_recovery, status,
			included_in_itt, started_at_utc, authorization_id, attempt_prereg_sha256, handshake_template_binding
		) VALUES (?, 'handshake', ?, '', '', 0, ?, 1, 0, 'in_flight', 1, ?, ?, ?, ?)
	`, attemptID, taskID, slot, now.UTC().Format(time.RFC3339Nano), auth.AuthorizationID, s.spec.PreregistrationSHA256, stageATemplateIdentity(s.spec.ActiveTemplates)); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return StageARunPlan{}, ErrStageAConcurrencyViolation
		}
		return StageARunPlan{}, s.latchPersistenceHaltLocked("insert handshake attempt", err)
	}
	if err := tx.Commit(); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("commit handshake start", err)
	}
	return StageARunPlan{
		AttemptID:      attemptID,
		Phase:          StageAPhaseHandshake,
		LogicalRunSlot: slot,
		TaskID:         taskID,
		AttemptNumber:  1,
		TimeoutSeconds: StageATaskTimeoutSeconds,
		MaxSteps:       1,
	}, nil
}

// CommitHandshakeRun settles a tokenizer handshake attempt and records the exact API-measured
// |tok(placebo) - tok(hint)| difference.
func (s *StageAStore) CommitHandshakeRun(
	ctx context.Context,
	attemptID string,
	promptTokensHint int,
	promptTokensPlacebo int,
	wallDurationMS int64,
	excludedUpstreamWaitMS int64,
	effectiveTimeKnown bool,
	now time.Time,
) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return 0, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if promptTokensHint <= 0 || promptTokensPlacebo <= 0 {
		return 0, fmt.Errorf("%w: positive API-measured prompt token counts are required for handshake", ErrStageAPreregistrationInvalid)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	delta := promptTokensPlacebo - promptTokensHint
	if delta < 0 {
		delta = -delta
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return 0, s.latchPersistenceHaltLocked("begin commit handshake tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	var phase, status string
	if err := tx.QueryRowContext(ctx, `SELECT phase, status FROM stage_a_attempts WHERE attempt_id = ?`, attemptID).Scan(&phase, &status); err != nil {
		return 0, fmt.Errorf("%w: lookup handshake attempt %q: %v", ErrStageAPreregistrationInvalid, attemptID, err)
	}
	if StageAPhase(phase) != StageAPhaseHandshake {
		return 0, fmt.Errorf("%w: attempt %q is phase=%q, not handshake", ErrStageAPreregistrationInvalid, attemptID, phase)
	}
	if StageAAttemptStatus(status) != StageAAttemptInFlight {
		return 0, fmt.Errorf("%w: handshake attempt %q already settled (%s)", ErrStageAAttemptAlreadySettled, attemptID, status)
	}
	var binding string
	if err := tx.QueryRowContext(ctx, `SELECT handshake_template_binding FROM stage_a_attempts WHERE attempt_id=?`, attemptID).Scan(&binding); err != nil {
		return 0, s.latchPersistenceHaltLocked("load handshake binding", err)
	}
	if binding != stageATemplateIdentity(s.spec.ActiveTemplates) {
		return 0, ErrStageAPreregistrationTampered
	}
	if err := verifyStageAHandshakeReceipts(ctx, tx, attemptID, s.spec, promptTokensHint, promptTokensPlacebo); err != nil {
		return 0, err
	}
	effNull := computeEffectiveTimeNullInt(wallDurationMS, excludedUpstreamWaitMS, effectiveTimeKnown)
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_attempts
		SET status = 'completed', handshake_hint_tokens = ?, handshake_placebo_tokens = ?, handshake_delta_tokens = ?,
		    wall_duration_ms = ?, excluded_upstream_wait_ms = ?, effective_time_ms = ?, finished_at_utc = ?
		WHERE attempt_id = ?
	`, promptTokensHint, promptTokensPlacebo, delta, wallDurationMS, excludedUpstreamWaitMS, effNull, now.UTC().Format(time.RFC3339Nano), attemptID); err != nil {
		return 0, s.latchPersistenceHaltLocked("commit handshake row", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, s.latchPersistenceHaltLocked("commit handshake tx", err)
	}
	return delta, nil
}

func (s *StageAStore) findPreregisteredTaskLocked(taskID string) (StageAPreregisteredTask, error) {
	tid := strings.TrimSpace(taskID)
	if strings.HasPrefix(tid, "P3-HOLD-") {
		return StageAPreregisteredTask{}, fmt.Errorf("%w: task %q is in validation_holdout", ErrStageAHoldoutForbidden, tid)
	}
	for _, pt := range s.spec.Tasks {
		if pt.TaskID == tid {
			return pt, nil
		}
	}
	return StageAPreregisteredTask{}, fmt.Errorf("%w: task %q is not a preregistered Stage A dev_calibration task", ErrStageAHoldoutForbidden, tid)
}

// BeginBaselineRun reserves a Stage A.1 No Memory Control baseline run under the task's Phase 0
// preregistered PairID. It enforces:
//   - Valid one-time Owner authorization;
//   - Prompt/placebo templates already frozen after tokenizer handshake;
//   - All 8 PairIDs & frozen arms exist in SQLite before first baseline;
//   - Zero validation_holdout access;
//   - Concurrency == 1 (SQLite-enforced);
//   - Duplicate baseline prevention for the same PairID;
//   - Logical run limit <= 18 and unconfirmed accounting lock check.
func (s *StageAStore) BeginBaselineRun(ctx context.Context, auth *StageAOwnerAuthorization, taskID string, now time.Time) (StageARunPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pt, err := s.findPreregisteredTaskLocked(taskID)
	if err != nil {
		return StageARunPlan{}, err
	}
	if err := VerifyStageAOwnerAuthorization(auth, s.spec, now); err != nil {
		return StageARunPlan{}, err
	}
	if !s.spec.TemplatesFrozen {
		return StageARunPlan{}, ErrStageATemplatesNotFrozen
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("begin baseline tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}
	if err := s.checkNoInFlightOrInterruptedLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}

	// Verify all 8 PairIDs exist in stage_a_tasks before allowing any baseline.
	var taskCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_tasks`).Scan(&taskCount); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("count preregistered tasks", err)
	}
	if taskCount != StageADevTaskCount {
		return StageARunPlan{}, fmt.Errorf("%w: expected 8 preregistered tasks, found %d", ErrStageAPreregistrationTampered, taskCount)
	}

	// Reject any duplicate baseline launch (completed, in_flight, interrupted, or infra_failed —
	// infra_failed must go through BeginRecoveryAttempt with explicit failure evidence).
	var existingStatus string
	err = tx.QueryRowContext(ctx, `
		SELECT status FROM stage_a_attempts
		WHERE phase = 'baseline' AND task_id = ?
		ORDER BY attempt_number DESC LIMIT 1
	`, pt.TaskID).Scan(&existingStatus)
	if err == nil {
		if StageAAttemptStatus(existingStatus) == StageAAttemptInterrupted {
			return StageARunPlan{}, fmt.Errorf("%w: task %s has interrupted baseline attempt; use BeginRecoveryAttempt with evidence", ErrStageAInterruptedAttemptPending, pt.TaskID)
		}
		return StageARunPlan{}, fmt.Errorf("%w: task %s (pairId=%s) already has baseline attempt with status=%s", ErrStageADuplicateBaseline, pt.TaskID, pt.PairID, existingStatus)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("check duplicate baseline", err)
	}

	logicalUsed, err := s.countLogicalRunsLocked(ctx, tx)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("count logical runs", err)
	}
	if logicalUsed+1 > StageAMaxLogicalRunsOptionA {
		return StageARunPlan{}, fmt.Errorf("%w: used=%d limit=%d", ErrStageALogicalRunLimitExceeded, logicalUsed, StageAMaxLogicalRunsOptionA)
	}

	attemptID := mintAttemptID("a1")
	slot := "baseline:" + pt.TaskID
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_attempts (
			attempt_id, phase, task_id, pair_id, assigned_arm, propensity,
			logical_run_slot, attempt_number, is_recovery, status,
			included_in_itt, started_at_utc, authorization_id, attempt_prereg_sha256
		) VALUES (?, 'baseline', ?, ?, ?, 1.0, ?, 1, 0, 'in_flight', 1, ?, ?, ?)
	`, attemptID, pt.TaskID, pt.PairID, string(ArmNoMemoryControl), slot, now.UTC().Format(time.RFC3339Nano), auth.AuthorizationID, s.spec.PreregistrationSHA256); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return StageARunPlan{}, ErrStageAConcurrencyViolation
		}
		return StageARunPlan{}, s.latchPersistenceHaltLocked("insert baseline attempt", err)
	}
	if err := tx.Commit(); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("commit baseline start", err)
	}

	return StageARunPlan{
		AttemptID:      attemptID,
		Phase:          StageAPhaseBaselineA1,
		LogicalRunSlot: slot,
		TaskID:         pt.TaskID,
		PairID:         pt.PairID,
		StratumKey:     pt.StratumKey,
		AssignedArm:    ArmNoMemoryControl,
		Propensity:     1.0,
		AttemptNumber:  1,
		TimeoutSeconds: pt.TimeoutSeconds,
		MaxSteps:       pt.MaxSteps,
	}, nil
}

// CommitBaselineRun persists a sealed A.1 receipt. A normal verifier failure is
// final; a verifier infrastructure failure leaves the pair eligible for bounded recovery.
func (s *StageAStore) CommitBaselineRun(
	ctx context.Context,
	attemptID string,
	launch TrustedTaskLaunchRecord,
	wallDurationMS int64,
	excludedUpstreamWaitMS int64,
	effectiveTimeKnown bool,
	now time.Time,
) (StageAAttemptRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return StageAAttemptRecord{}, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	// Cryptographically verify launch seal, Core SQLite attestation, and committed evidence cutoff.
	if _, err := s.ledger.verifyTrustedLaunch(ctx, launch); err != nil {
		return StageAAttemptRecord{}, fmt.Errorf("commit baseline verify launch: %w", err)
	}
	if !launch.IsBaselineControl || launch.AssignedArm != ArmNoMemoryControl {
		return StageAAttemptRecord{}, fmt.Errorf("%w: baseline commit requires ArmNoMemoryControl launch", ErrCalibrationSplitContamination)
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("begin commit baseline tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	var phase, taskID, pairID, status string
	if err := tx.QueryRowContext(ctx, `SELECT phase, task_id, pair_id, status FROM stage_a_attempts WHERE attempt_id = ?`, attemptID).
		Scan(&phase, &taskID, &pairID, &status); err != nil {
		return StageAAttemptRecord{}, fmt.Errorf("%w: lookup baseline attempt %q: %v", ErrStageAPreregistrationInvalid, attemptID, err)
	}
	if StageAPhase(phase) != StageAPhaseBaselineA1 {
		return StageAAttemptRecord{}, fmt.Errorf("%w: attempt %q is phase=%q, not baseline", ErrStageAPreregistrationInvalid, attemptID, phase)
	}
	if StageAAttemptStatus(status) != StageAAttemptInFlight {
		return StageAAttemptRecord{}, fmt.Errorf("%w: baseline attempt %q already settled (%s)", ErrStageAAttemptAlreadySettled, attemptID, status)
	}
	if launch.TaskID != taskID || launch.PairID != pairID {
		return StageAAttemptRecord{}, fmt.Errorf("%w: launch (%s,%s) mismatches reserved baseline attempt (%s,%s)", ErrCalibrationSplitContamination, launch.TaskID, launch.PairID, taskID, pairID)
	}

	if launch.StageAAttemptID != attemptID {
		return StageAAttemptRecord{}, ErrStageAPreregistrationTampered
	}
	launchJSON, sealHex, err := encodeSealedLaunchRecord(launch)
	if err != nil {
		return StageAAttemptRecord{}, err
	}
	var receiptJSON string
	if launch.ArmReceipt != nil {
		b, err := json.Marshal(launch.ArmReceipt)
		if err != nil {
			return StageAAttemptRecord{}, err
		}
		receiptJSON = string(b)
	}
	effNull := computeEffectiveTimeNullInt(wallDurationMS, excludedUpstreamWaitMS, effectiveTimeKnown)
	vpInt := boolToInt(launch.VerifierPassed)
	viInt := boolToInt(launch.VerifierInfraFailed)
	settledStatus, failClass := stageAVerifierSettlement(launch)
	attemptElig, err := s.computeAttemptStatisticalEligibilityLocked(ctx, tx, attemptID, !launch.VerifierInfraFailed, launch.VerifierInfraFailed)
	if err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("compute baseline statistical eligibility", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_attempts
		SET status = ?, statistical_eligibility = ?, failure_class = ?, session_id = ?, verifier_passed = ?, verifier_infra_failed = ?,
		    launch_record_json = ?, launch_seal_hex = ?, arm_receipt_json = ?,
		    wall_duration_ms = ?, excluded_upstream_wait_ms = ?, effective_time_ms = ?, finished_at_utc = ?
		WHERE attempt_id = ?
	`, settledStatus, string(attemptElig), failClass, launch.SessionID, vpInt, viInt, launchJSON, sealHex, receiptJSON,
		wallDurationMS, excludedUpstreamWaitMS, effNull, now.UTC().Format(time.RFC3339Nano), attemptID); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("update committed baseline", err)
	}
	if err := tx.Commit(); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("commit baseline tx", err)
	}
	return s.loadAttemptLocked(ctx, s.db, attemptID)
}

// FailAttemptInfra settles an in_flight attempt as a verified infrastructure failure, preserving
// the failed record permanently (IncludedInITT=true) so bounded recovery retries (<= 2 per task)
// can proceed without overwriting or dropping original failure evidence.
func (s *StageAStore) FailAttemptInfra(
	ctx context.Context,
	attemptID string,
	failureClass StageAFailureClass,
	originalRequestID string,
	reason string,
	wallDurationMS int64,
	excludedUpstreamWaitMS int64,
	effectiveTimeKnown bool,
	now time.Time,
) (StageAAttemptRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return StageAAttemptRecord{}, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if !failureClass.IsRecoverableInfraFailure() {
		return StageAAttemptRecord{}, fmt.Errorf("%w: failureClass=%q is not a recoverable infrastructure failure", ErrStageARecoveryForbiddenOnVerifier, failureClass)
	}
	if strings.TrimSpace(reason) == "" {
		return StageAAttemptRecord{}, fmt.Errorf("%w: failure reason is required", ErrStageAPreregistrationInvalid)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("begin fail infra tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM stage_a_attempts WHERE attempt_id = ?`, attemptID).Scan(&status); err != nil {
		return StageAAttemptRecord{}, fmt.Errorf("%w: lookup attempt %q: %v", ErrStageAPreregistrationInvalid, attemptID, err)
	}
	if StageAAttemptStatus(status) != StageAAttemptInFlight {
		return StageAAttemptRecord{}, fmt.Errorf("%w: attempt %q already settled (%s)", ErrStageAAttemptAlreadySettled, attemptID, status)
	}
	if failureClass == StageAFailureVerifierInfra || failureClass == StageAFailureProcessInterrupted {
		return StageAAttemptRecord{}, fmt.Errorf("%w: use committed verifier or interruption evidence", ErrStageAPreregistrationInvalid)
	}
	if err := verifyStageAFailedRequest(ctx, tx, attemptID, strings.TrimSpace(originalRequestID), failureClass); err != nil {
		return StageAAttemptRecord{}, err
	}

	var unconfCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_requests WHERE attempt_id = ? AND unconfirmed_locked = 1`, attemptID).Scan(&unconfCount); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("count attempt unconfirmed reqs", err)
	}
	hasUnconf := 0
	if unconfCount > 0 {
		hasUnconf = 1
	}
	effNull := computeEffectiveTimeNullInt(wallDurationMS, excludedUpstreamWaitMS, effectiveTimeKnown)
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_attempts
		SET status = 'infra_failed', statistical_eligibility = ?, failure_class = ?, original_request_id = ?, recovery_reason = ?,
		    has_unconfirmed_accounting = ?, wall_duration_ms = ?, excluded_upstream_wait_ms = ?,
		    effective_time_ms = ?, finished_at_utc = ?
		WHERE attempt_id = ?
	`, string(StatExcludedExecutionInvalid), string(failureClass), strings.TrimSpace(originalRequestID), strings.TrimSpace(reason),
		hasUnconf, wallDurationMS, excludedUpstreamWaitMS, effNull, now.UTC().Format(time.RFC3339Nano), attemptID); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("mark infra failed", err)
	}
	if err := tx.Commit(); err != nil {
		return StageAAttemptRecord{}, s.latchPersistenceHaltLocked("commit infra failed", err)
	}
	return s.loadAttemptLocked(ctx, s.db, attemptID)
}

// BeginRecoveryAttempt allocates a new auditable recovery attempt strictly for a verified
// infrastructure failure (<= 2 recoveries per task total). It:
//   - Permanently preserves the original failed attempt row (never overwrites);
//   - Reuses the exact same LogicalRunSlot and PairID (never inflates logical run count > 18);
//   - Strictly rejects normal completion with Verifier failure;
//   - Records OriginalAttemptID, FailureClass, OriginalRequestID, RecoveryReason, IncludedInITT=true.
func (s *StageAStore) BeginRecoveryAttempt(ctx context.Context, auth *StageAOwnerAuthorization, req StageARecoveryRequest) (StageARunPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := VerifyStageAOwnerAuthorization(auth, s.spec, req.Now); err != nil {
		return StageARunPlan{}, err
	}
	if !req.FailureClass.IsRecoverableInfraFailure() {
		return StageARunPlan{}, fmt.Errorf("%w: failureClass=%q", ErrStageARecoveryForbiddenOnVerifier, req.FailureClass)
	}
	if strings.TrimSpace(req.OriginalAttemptID) == "" || strings.TrimSpace(req.RecoveryReason) == "" {
		return StageARunPlan{}, fmt.Errorf("%w: originalAttemptId and recoveryReason are required", ErrStageAPreregistrationInvalid)
	}
	now := req.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("begin recovery tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}
	if err := s.checkNoInFlightOrInterruptedLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}

	var (
		origPhase                     string
		origTaskID                    string
		origPairID                    string
		origArm                       string
		origProp                      float64
		origSlot                      string
		origStatus                    string
		origFailCl                    string
		origRequest, handshakeBinding string
	)
	err = tx.QueryRowContext(ctx, `
		SELECT phase, task_id, pair_id, assigned_arm, propensity, logical_run_slot, status, failure_class, original_request_id, handshake_template_binding
		FROM stage_a_attempts WHERE attempt_id = ?
	`, req.OriginalAttemptID).Scan(&origPhase, &origTaskID, &origPairID, &origArm, &origProp, &origSlot, &origStatus, &origFailCl, &origRequest, &handshakeBinding)
	if errors.Is(err, sql.ErrNoRows) {
		return StageARunPlan{}, fmt.Errorf("%w: original attempt %q not found", ErrStageAPreregistrationInvalid, req.OriginalAttemptID)
	}
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("load original attempt", err)
	}
	if StageAAttemptStatus(origStatus) == StageAAttemptCompleted {
		return StageARunPlan{}, fmt.Errorf("%w: attempt %q completed normally (verifier_failed is never auto-recovered)", ErrStageARecoveryForbiddenOnVerifier, req.OriginalAttemptID)
	}
	if StageAAttemptStatus(origStatus) != StageAAttemptInfraFailed && StageAAttemptStatus(origStatus) != StageAAttemptInterrupted {
		return StageARunPlan{}, fmt.Errorf("%w: attempt %q has status=%q and cannot be recovered", ErrStageAPreregistrationInvalid, req.OriginalAttemptID, origStatus)
	}
	if StageAFailureClass(origFailCl) == StageAFailureVerifierFailed || StageAFailureClass(origFailCl) == StageAFailureNormalCompletion {
		return StageARunPlan{}, fmt.Errorf("%w: original attempt failureClass=%q", ErrStageARecoveryForbiddenOnVerifier, origFailCl)
	}
	if req.FailureClass != StageAFailureClass(origFailCl) || (origRequest != "" && strings.TrimSpace(req.OriginalRequestID) != origRequest) {
		return StageARunPlan{}, fmt.Errorf("%w: recovery class/request must match the recorded failure", ErrStageAPreregistrationInvalid)
	}
	switch StageAFailureClass(origFailCl) {
	case StageAFailureProcessInterrupted:
		if StageAAttemptStatus(origStatus) != StageAAttemptInterrupted {
			return StageARunPlan{}, ErrStageAPreregistrationInvalid
		}
		if id := strings.TrimSpace(req.OriginalRequestID); id != "" {
			if err := verifyStageAFailedRequest(ctx, tx, req.OriginalAttemptID, id, StageAFailureProcessInterrupted); err != nil {
				return StageARunPlan{}, err
			}
		}
	case StageAFailureVerifierInfra:
		var raw, seal string
		if err := tx.QueryRowContext(ctx, `SELECT launch_record_json, launch_seal_hex FROM stage_a_attempts WHERE attempt_id=?`, req.OriginalAttemptID).Scan(&raw, &seal); err != nil {
			return StageARunPlan{}, err
		}
		launch, err := decodeSealedLaunchRecord(raw, seal)
		if err != nil || !launch.VerifierInfraFailed || launch.StageAAttemptID != req.OriginalAttemptID || launch.TaskID != origTaskID || launch.PairID != origPairID || strings.TrimSpace(req.OriginalRequestID) != "" {
			return StageARunPlan{}, ErrStageAPreregistrationTampered
		}
		if _, err := s.ledger.verifyTrustedLaunch(ctx, launch); err != nil {
			return StageARunPlan{}, err
		}
	default:
		if !StageAFailureClass(origFailCl).IsRecoverableInfraFailure() || origRequest == "" {
			return StageARunPlan{}, ErrStageAPreregistrationInvalid
		}
		if err := verifyStageAFailedRequest(ctx, tx, req.OriginalAttemptID, origRequest, StageAFailureClass(origFailCl)); err != nil {
			return StageARunPlan{}, err
		}
	}
	if StageAPhase(origPhase) == StageAPhaseHandshake && s.spec.TemplatesFrozen {
		return StageARunPlan{}, ErrStageATemplatesAlreadyFrozen
	}
	if StageAPhase(origPhase) == StageAPhaseHandshake && handshakeBinding != stageATemplateIdentity(s.spec.ActiveTemplates) {
		return StageARunPlan{}, ErrStageAPreregistrationTampered
	}

	// Ensure originalAttemptID is the latest attempt for (phase, task_id) so superseded attempts cannot be re-recovered.
	var latestAttemptID string
	if err := tx.QueryRowContext(ctx, `
		SELECT attempt_id FROM stage_a_attempts
		WHERE phase = ? AND task_id = ?
		ORDER BY attempt_number DESC LIMIT 1
	`, origPhase, origTaskID).Scan(&latestAttemptID); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("lookup latest attempt", err)
	}
	if latestAttemptID != req.OriginalAttemptID {
		return StageARunPlan{}, fmt.Errorf("%w: originalAttemptId %q is superseded by %q", ErrStageAAttemptAlreadySettled, req.OriginalAttemptID, latestAttemptID)
	}

	// Ensure no completed attempt already exists for this (phase, task_id).
	var alreadyDone int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE phase = ? AND task_id = ? AND status = 'completed'`, origPhase, origTaskID).Scan(&alreadyDone); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("check already completed", err)
	}
	if alreadyDone > 0 {
		return StageARunPlan{}, fmt.Errorf("%w: (%s, %s) already completed", ErrStageAAttemptAlreadySettled, origPhase, origTaskID)
	}

	// Enforce <= 2 recovery attempts per task across the Stage A run.
	var taskRecoveries int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE task_id = ? AND is_recovery = 1`, origTaskID).Scan(&taskRecoveries); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("count task recoveries", err)
	}
	if taskRecoveries >= StageAMaxInfraRecoveryPerTask {
		return StageARunPlan{}, fmt.Errorf("%w: task %s already used %d/%d recovery retries", ErrStageARecoveryExhausted, origTaskID, taskRecoveries, StageAMaxInfraRecoveryPerTask)
	}

	var maxAttemptNum int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(attempt_number), 0) FROM stage_a_attempts WHERE phase = ? AND task_id = ?`, origPhase, origTaskID).Scan(&maxAttemptNum); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("max attempt number", err)
	}

	newAttemptID := mintAttemptID("rec")
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_attempts (
			attempt_id, phase, task_id, pair_id, assigned_arm, propensity,
			logical_run_slot, attempt_number, is_recovery, original_attempt_id,
			failure_class, original_request_id, recovery_reason,
			status, included_in_itt, started_at_utc, authorization_id, attempt_prereg_sha256, handshake_template_binding
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, 'in_flight', 1, ?, ?, ?, ?)
	`, newAttemptID, origPhase, origTaskID, origPairID, origArm, origProp,
		origSlot, maxAttemptNum+1, req.OriginalAttemptID,
		string(req.FailureClass), strings.TrimSpace(req.OriginalRequestID), strings.TrimSpace(req.RecoveryReason),
		now.Format(time.RFC3339Nano), auth.AuthorizationID, s.spec.PreregistrationSHA256, handshakeBinding); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return StageARunPlan{}, ErrStageAConcurrencyViolation
		}
		return StageARunPlan{}, s.latchPersistenceHaltLocked("insert recovery attempt", err)
	}

	// If recovering an exploration attempt, attach the reused A.1 baseline receipt for convenience.
	plan := StageARunPlan{
		AttemptID:         newAttemptID,
		Phase:             StageAPhase(origPhase),
		LogicalRunSlot:    origSlot,
		TaskID:            origTaskID,
		PairID:            origPairID,
		AssignedArm:       ExplorationArm(origArm),
		Propensity:        origProp,
		AttemptNumber:     maxAttemptNum + 1,
		IsRecovery:        true,
		OriginalAttemptID: req.OriginalAttemptID,
		TimeoutSeconds:    StageATaskTimeoutSeconds,
		MaxSteps:          StageAMaxSteps,
	}
	if pt, ptErr := s.findPreregisteredTaskLocked(origTaskID); ptErr == nil {
		plan.StratumKey = pt.StratumKey
	}
	if plan.Phase == StageAPhaseHandshake {
		plan.MaxSteps = 1
	}
	if StageAPhase(origPhase) == StageAPhaseExploreA2 {
		baseID, baseLaunch, baseInfraFail, bErr := s.loadSettledBaselineLocked(ctx, tx, origTaskID)
		if bErr != nil {
			return StageARunPlan{}, bErr
		}
		plan.ReusedBaselineAttemptID = baseID
		plan.ReusedBaselineLaunch = baseLaunch
		plan.ReusedBaselineInfraFail = baseInfraFail
	}

	if err := tx.Commit(); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("commit recovery start", err)
	}
	return plan, nil
}

func (s *StageAStore) computeBaselineGateLocked(ctx context.Context, q queryRower, now time.Time) (StageABaselineGateDecision, error) {
	passedCount := 0
	failedCount := 0
	infraFailedCount := 0

	for _, pt := range s.spec.Tasks {
		var (
			status string
			vpNull sql.NullInt64
			viNull sql.NullInt64
		)
		err := q.QueryRowContext(ctx, `
			SELECT status, verifier_passed, verifier_infra_failed
			FROM stage_a_attempts
			WHERE phase = 'baseline' AND task_id = ?
			ORDER BY attempt_number DESC LIMIT 1
		`, pt.TaskID).Scan(&status, &vpNull, &viNull)
		if errors.Is(err, sql.ErrNoRows) {
			return StageABaselineGateDecision{}, fmt.Errorf("%w: task %s has not executed Stage A.1 baseline", ErrStageABaselineIncomplete, pt.TaskID)
		}
		if err != nil {
			return StageABaselineGateDecision{}, err
		}
		switch StageAAttemptStatus(status) {
		case StageAAttemptCompleted:
			if viNull.Valid && viNull.Int64 == 1 {
				return StageABaselineGateDecision{}, ErrStageAPreregistrationTampered
			}
			if vpNull.Valid && vpNull.Int64 == 1 {
				passedCount++
			} else {
				failedCount++
			}
		case StageAAttemptInfraFailed, StageAAttemptInterrupted:
			var taskRec int
			if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE task_id = ? AND is_recovery = 1`, pt.TaskID).Scan(&taskRec); err != nil {
				return StageABaselineGateDecision{}, err
			}
			if taskRec < StageAMaxInfraRecoveryPerTask {
				return StageABaselineGateDecision{}, fmt.Errorf("%w: task %s baseline infra_failed with %d/%d recoveries used; recover or exhaust retries before evaluating gate", ErrStageABaselineIncomplete, pt.TaskID, taskRec, StageAMaxInfraRecoveryPerTask)
			}
			infraFailedCount++
		default:
			return StageABaselineGateDecision{}, fmt.Errorf("%w: task %s baseline status=%q is not settled", ErrStageABaselineIncomplete, pt.TaskID, status)
		}
	}

	dec := StageABaselineGateDecision{
		TotalTasks:       StageADevTaskCount,
		PassedCount:      passedCount,
		FailedCount:      failedCount,
		InfraFailedCount: infraFailedCount,
		EvaluatedAtUTC:   now.UTC().Format(time.RFC3339Nano),
	}
	switch {
	case passedCount < StageAEarlyStopMinPasses: // 0..1 / 8
		dec.Status = StageABaselineGateStoppedFloor
		dec.AllowStageA2 = false
		dec.Reason = fmt.Sprintf("Stage A.1 floor stop: %d/8 baselines passed (0-1/8 requires STOP; Stage A.2 blocked)", passedCount)
	case passedCount > StageAEarlyStopMaxPasses: // 7..8 / 8 (7/8 explicitly STOPs)
		dec.Status = StageABaselineGateStoppedCeiling
		dec.AllowStageA2 = false
		dec.Reason = fmt.Sprintf("Stage A.1 ceiling stop: %d/8 baselines passed (7-8/8 requires STOP; Stage A.2 blocked)", passedCount)
	default: // 2..6 / 8
		dec.Status = StageABaselineGateAllowA2
		dec.AllowStageA2 = true
		dec.Reason = fmt.Sprintf("Stage A.1 gate passed: %d/8 baselines passed (within 2-6/8; Stage A.2 allowed)", passedCount)
	}
	return dec, nil
}

// EvaluateBaselineGate checks all 8 Stage A.1 baseline tasks and records the strict early-stopping
// decision:
//   - 0..1 / 8 passed => stopped_floor   (STOP; Stage A.2 blocked)
//   - 2..6 / 8 passed => allow_a2        (ALLOW Stage A.2)
//   - 7..8 / 8 passed => stopped_ceiling (STOP; 7/8 explicitly STOPs; Stage A.2 blocked)
func (s *StageAStore) EvaluateBaselineGate(ctx context.Context, now time.Time) (StageABaselineGateDecision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return StageABaselineGateDecision{}, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageABaselineGateDecision{}, s.latchPersistenceHaltLocked("begin evaluate gate tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageABaselineGateDecision{}, err
	}
	if err := s.checkNoInFlightOrInterruptedLocked(ctx, tx); err != nil {
		return StageABaselineGateDecision{}, err
	}

	dec, err := s.computeBaselineGateLocked(ctx, tx, now)
	if err != nil {
		if errors.Is(err, ErrStageABaselineIncomplete) {
			return StageABaselineGateDecision{}, err
		}
		return StageABaselineGateDecision{}, s.latchPersistenceHaltLocked("compute baseline gate", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_meta
		SET gate_status = ?, gate_pass_count = ?, gate_fail_count = ?, gate_infra_fail_count = ?,
		    gate_reason = ?, gate_evaluated_at_utc = ?
		WHERE id = 1
	`, string(dec.Status), dec.PassedCount, dec.FailedCount, dec.InfraFailedCount, dec.Reason, dec.EvaluatedAtUTC); err != nil {
		return StageABaselineGateDecision{}, s.latchPersistenceHaltLocked("persist baseline gate", err)
	}
	if err := tx.Commit(); err != nil {
		return StageABaselineGateDecision{}, s.latchPersistenceHaltLocked("commit baseline gate", err)
	}
	return dec, nil
}

// ValidateStageAA2Plan rejects any selective per-task Stage A.2 subset (anti-cherry-picking).
// Stage A.2 MUST execute all 8 preregistered dev_calibration tasks in preregistered order.
func (s *StageAStore) ValidateStageAA2Plan(selectedTaskIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(selectedTaskIDs) != len(s.spec.Tasks) {
		return fmt.Errorf("%w: Stage A.2 must cover all %d preregistered dev_calibration tasks (got %d)", ErrStageASelectiveA2Forbidden, len(s.spec.Tasks), len(selectedTaskIDs))
	}
	for i, pt := range s.spec.Tasks {
		got := strings.TrimSpace(selectedTaskIDs[i])
		if strings.HasPrefix(got, "P3-HOLD-") {
			return fmt.Errorf("%w: holdout task %q forbidden", ErrStageAHoldoutForbidden, got)
		}
		if got != pt.TaskID {
			return fmt.Errorf("%w: Stage A.2 must execute preregistered tasks in order (position %d want %q, got %q)", ErrStageASelectiveA2Forbidden, i+1, pt.TaskID, got)
		}
	}
	return nil
}

func (s *StageAStore) loadSettledBaselineLocked(ctx context.Context, tx *sql.Tx, taskID string) (string, *TrustedTaskLaunchRecord, bool, error) {
	var (
		attemptID string
		status    string
		launchStr string
		sealHex   string
		viNull    sql.NullInt64
	)
	err := tx.QueryRowContext(ctx, `
		SELECT attempt_id, status, launch_record_json, launch_seal_hex, verifier_infra_failed
		FROM stage_a_attempts
		WHERE phase = 'baseline' AND task_id = ?
		ORDER BY attempt_number DESC LIMIT 1
	`, taskID).Scan(&attemptID, &status, &launchStr, &sealHex, &viNull)
	if err != nil {
		return "", nil, false, fmt.Errorf("%w: settled Stage A.1 baseline missing for %s: %v", ErrStageABaselineIncomplete, taskID, err)
	}
	if StageAAttemptStatus(status) == StageAAttemptCompleted {
		launch, err := decodeSealedLaunchRecord(launchStr, sealHex)
		if err != nil {
			return "", nil, false, fmt.Errorf("%w: decode baseline launch for %s: %v", ErrStageAPreregistrationTampered, taskID, err)
		}
		infraFail := viNull.Valid && viNull.Int64 == 1
		return attemptID, &launch, infraFail, nil
	}
	if StageAAttemptStatus(status) == StageAAttemptInfraFailed || StageAAttemptStatus(status) == StageAAttemptInterrupted {
		return attemptID, nil, true, nil
	}
	return "", nil, false, fmt.Errorf("%w: baseline for %s has non-settled status=%q", ErrStageABaselineIncomplete, taskID, status)
}

// BeginExplorationRun reserves a Stage A.2 exploration run for taskID strictly AFTER:
//   - Stage A.1 baseline gate evaluated to allow_a2 (2..6 / 8);
//   - Earlier preregistered tasks in OrderIndex 1..8 have settled Stage A.2 (prevents selective
//     cherry-picking of only failing or passing tasks);
//   - Requested arm (when non-empty) matches the Phase 0 frozen exploration arm (prevents post-hoc
//     arm mutation after seeing A.1 results);
//   - Directly loads and returns the reused Stage A.1 baseline receipt (0 duplicate baselines).
func (s *StageAStore) BeginExplorationRun(
	ctx context.Context,
	auth *StageAOwnerAuthorization,
	taskID string,
	requestedArm ExplorationArm,
	now time.Time,
) (StageARunPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pt, err := s.findPreregisteredTaskLocked(taskID)
	if err != nil {
		return StageARunPlan{}, err
	}
	if err := VerifyStageAOwnerAuthorization(auth, s.spec, now); err != nil {
		return StageARunPlan{}, err
	}
	if requestedArm != "" && requestedArm != pt.AssignedExplorationArm {
		return StageARunPlan{}, fmt.Errorf("%w: task %s frozen arm is %q, cannot switch to %q after A.1", ErrStageAArmMutationForbidden, pt.TaskID, pt.AssignedExplorationArm, requestedArm)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("begin exploration tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}
	if err := s.checkNoInFlightOrInterruptedLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}

	var gateStatus string
	var gatePass int
	if err := tx.QueryRowContext(ctx, `SELECT gate_status, gate_pass_count FROM stage_a_meta WHERE id = 1`).Scan(&gateStatus, &gatePass); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("read gate status", err)
	}
	if StageABaselineGateStatus(gateStatus) == StageABaselineGatePending {
		return StageARunPlan{}, fmt.Errorf("%w: EvaluateBaselineGate must succeed before Stage A.2", ErrStageABaselineIncomplete)
	}
	if StageABaselineGateStatus(gateStatus) != StageABaselineGateAllowA2 || gatePass < StageAEarlyStopMinPasses || gatePass > StageAEarlyStopMaxPasses {
		return StageARunPlan{}, fmt.Errorf("%w: gate_status=%q passed=%d/8 (requires 2-6/8)", ErrStageABaselineGateBlocked, gateStatus, gatePass)
	}
	liveGate, gErr := s.computeBaselineGateLocked(ctx, tx, now)
	if gErr != nil {
		return StageARunPlan{}, gErr
	}
	if liveGate.Status != StageABaselineGateAllowA2 || liveGate.PassedCount != gatePass {
		return StageARunPlan{}, fmt.Errorf("%w: live baseline attempts (%s, %d/8) diverge from gate_status=%q (%d/8)",
			ErrStageAPreregistrationTampered, liveGate.Status, liveGate.PassedCount, gateStatus, gatePass)
	}

	// Enforce strict preregistered sequential order across P3-DEV-01..08 to prevent selective
	// cherry-picking of tasks in Stage A.2.
	for _, prev := range s.spec.Tasks {
		if prev.OrderIndex >= pt.OrderIndex {
			break
		}
		var prevStatus string
		err := tx.QueryRowContext(ctx, `
			SELECT status FROM stage_a_attempts
			WHERE phase = 'exploration' AND task_id = ?
			ORDER BY attempt_number DESC LIMIT 1
		`, prev.TaskID).Scan(&prevStatus)
		if errors.Is(err, sql.ErrNoRows) {
			return StageARunPlan{}, fmt.Errorf("%w: cannot skip earlier preregistered task %s to run %s", ErrStageASelectiveA2Forbidden, prev.TaskID, pt.TaskID)
		}
		if err != nil {
			return StageARunPlan{}, s.latchPersistenceHaltLocked("check prior A.2 task", err)
		}
		if StageAAttemptStatus(prevStatus) == StageAAttemptCompleted {
			continue
		}
		if StageAAttemptStatus(prevStatus) == StageAAttemptInfraFailed {
			var taskRec int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_attempts WHERE task_id = ? AND is_recovery = 1`, prev.TaskID).Scan(&taskRec); err != nil {
				return StageARunPlan{}, s.latchPersistenceHaltLocked("count prev A.2 recoveries", err)
			}
			if taskRec >= StageAMaxInfraRecoveryPerTask {
				continue
			}
		}
		return StageARunPlan{}, fmt.Errorf("%w: prior preregistered task %s is not settled (status=%s)", ErrStageASelectiveA2Forbidden, prev.TaskID, prevStatus)
	}

	// Reject duplicate exploration launch for same PairID.
	var existingStatus string
	err = tx.QueryRowContext(ctx, `
		SELECT status FROM stage_a_attempts
		WHERE phase = 'exploration' AND task_id = ?
		ORDER BY attempt_number DESC LIMIT 1
	`, pt.TaskID).Scan(&existingStatus)
	if err == nil {
		if StageAAttemptStatus(existingStatus) == StageAAttemptInterrupted {
			return StageARunPlan{}, fmt.Errorf("%w: task %s has interrupted exploration attempt; use BeginRecoveryAttempt", ErrStageAInterruptedAttemptPending, pt.TaskID)
		}
		return StageARunPlan{}, fmt.Errorf("%w: task %s (pairId=%s) already has exploration attempt with status=%s", ErrStageADuplicateExploration, pt.TaskID, pt.PairID, existingStatus)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("check duplicate exploration", err)
	}

	// Load and verify the Stage A.1 baseline receipt to reuse directly without re-running baseline.
	baseAttemptID, baseLaunch, baseInfraFail, err := s.loadSettledBaselineLocked(ctx, tx, pt.TaskID)
	if err != nil {
		return StageARunPlan{}, err
	}

	logicalUsed, err := s.countLogicalRunsLocked(ctx, tx)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("count logical runs", err)
	}
	if logicalUsed+1 > StageAMaxLogicalRunsOptionA {
		return StageARunPlan{}, fmt.Errorf("%w: used=%d limit=%d", ErrStageALogicalRunLimitExceeded, logicalUsed, StageAMaxLogicalRunsOptionA)
	}

	// Read frozen arm & propensity directly from SQLite stage_a_tasks and double-check against spec.
	var dbPairID, dbArm string
	var dbProp float64
	if err := tx.QueryRowContext(ctx, `SELECT pair_id, assigned_arm, propensity FROM stage_a_tasks WHERE task_id = ?`, pt.TaskID).
		Scan(&dbPairID, &dbArm, &dbProp); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("read frozen arm from sqlite", err)
	}
	if dbPairID != pt.PairID || ExplorationArm(dbArm) != pt.AssignedExplorationArm || math.Abs(dbProp-pt.ExplorationPropensity) > 1e-9 {
		return StageARunPlan{}, fmt.Errorf("%w: stage_a_tasks tampered for %s", ErrStageAPreregistrationTampered, pt.TaskID)
	}

	attemptID := mintAttemptID("a2")
	slot := "exploration:" + pt.TaskID
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_attempts (
			attempt_id, phase, task_id, pair_id, assigned_arm, propensity,
			logical_run_slot, attempt_number, is_recovery, status,
			included_in_itt, started_at_utc, authorization_id, attempt_prereg_sha256
		) VALUES (?, 'exploration', ?, ?, ?, ?, ?, 1, 0, 'in_flight', 1, ?, ?, ?)
	`, attemptID, pt.TaskID, pt.PairID, string(pt.AssignedExplorationArm), pt.ExplorationPropensity,
		slot, now.UTC().Format(time.RFC3339Nano), auth.AuthorizationID, s.spec.PreregistrationSHA256); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return StageARunPlan{}, ErrStageAConcurrencyViolation
		}
		return StageARunPlan{}, s.latchPersistenceHaltLocked("insert exploration attempt", err)
	}
	if err := tx.Commit(); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("commit exploration start", err)
	}

	return StageARunPlan{
		AttemptID:               attemptID,
		Phase:                   StageAPhaseExploreA2,
		LogicalRunSlot:          slot,
		TaskID:                  pt.TaskID,
		PairID:                  pt.PairID,
		StratumKey:              pt.StratumKey,
		AssignedArm:             pt.AssignedExplorationArm,
		Propensity:              pt.ExplorationPropensity,
		AttemptNumber:           1,
		TimeoutSeconds:          pt.TimeoutSeconds,
		MaxSteps:                pt.MaxSteps,
		ReusedBaselineAttemptID: baseAttemptID,
		ReusedBaselineLaunch:    baseLaunch,
		ReusedBaselineInfraFail: baseInfraFail,
	}, nil
}

// CommitExplorationRun verifies and persists a completed Stage A.2 exploration launch, directly
// reuses the task's Stage A.1 baseline receipt (never running a duplicate baseline), builds the
// linked StageAPairOutcome (including NEVIExplorationOutcomeRecord when ArmReceipt is sealed), and
// persists the immutable linkage:
//
//	Baseline Receipt -> Treatment Receipt -> Pair Outcome -> Cost/Token/Time -> Verification Result.
func (s *StageAStore) CommitExplorationRun(
	ctx context.Context,
	attemptID string,
	launch TrustedTaskLaunchRecord,
	wallDurationMS int64,
	excludedUpstreamWaitMS int64,
	effectiveTimeKnown bool,
	now time.Time,
) (StageAPairOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return StageAPairOutcome{}, fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	if _, err := s.ledger.verifyTrustedLaunch(ctx, launch); err != nil {
		return StageAPairOutcome{}, fmt.Errorf("commit exploration verify launch: %w", err)
	}
	if launch.StageAAttemptID != attemptID {
		return StageAPairOutcome{}, ErrStageAPreregistrationTampered
	}
	if launch.IsBaselineControl {
		return StageAPairOutcome{}, fmt.Errorf("%w: cannot commit BaselineControl launch as Stage A.2 exploration", ErrCalibrationSplitContamination)
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageAPairOutcome{}, s.latchPersistenceHaltLocked("begin commit exploration tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	var phase, taskID, pairID, armStr, status string
	var prop float64
	if err := tx.QueryRowContext(ctx, `SELECT phase, task_id, pair_id, assigned_arm, propensity, status FROM stage_a_attempts WHERE attempt_id = ?`, attemptID).
		Scan(&phase, &taskID, &pairID, &armStr, &prop, &status); err != nil {
		return StageAPairOutcome{}, fmt.Errorf("%w: lookup exploration attempt %q: %v", ErrStageAPreregistrationInvalid, attemptID, err)
	}
	if StageAPhase(phase) != StageAPhaseExploreA2 {
		return StageAPairOutcome{}, fmt.Errorf("%w: attempt %q is phase=%q, not exploration", ErrStageAPreregistrationInvalid, attemptID, phase)
	}
	if StageAAttemptStatus(status) != StageAAttemptInFlight {
		return StageAPairOutcome{}, fmt.Errorf("%w: exploration attempt %q already settled (%s)", ErrStageAAttemptAlreadySettled, attemptID, status)
	}
	if launch.TaskID != taskID || launch.PairID != pairID {
		return StageAPairOutcome{}, fmt.Errorf("%w: exploration launch (%s,%s) mismatches reserved (%s,%s)", ErrCalibrationSplitContamination, launch.TaskID, launch.PairID, taskID, pairID)
	}
	if launch.AssignedArm != ExplorationArm(armStr) || math.Abs(launch.Propensity-prop) > 1e-9 {
		return StageAPairOutcome{}, fmt.Errorf("%w: exploration launch arm/prop (%s,%.6f) mismatches frozen Phase 0 (%s,%.6f)", ErrStageAArmMutationForbidden, launch.AssignedArm, launch.Propensity, armStr, prop)
	}
	if launch.ArmReceipt != nil {
		if err := verifyEmpiricalArmReceiptValid(launch.ArmReceipt); err != nil {
			return StageAPairOutcome{}, err
		}
		if launch.ArmReceipt.AssignedArm != launch.AssignedArm || launch.ArmReceipt.Propensity != launch.Propensity {
			return StageAPairOutcome{}, ErrStageAArmMutationForbidden
		}
	}

	pt, err := s.findPreregisteredTaskLocked(taskID)
	if err != nil {
		return StageAPairOutcome{}, err
	}
	baseAttemptID, baseLaunch, baseInfraFail, err := s.loadSettledBaselineLocked(ctx, tx, taskID)
	if err != nil {
		return StageAPairOutcome{}, err
	}

	launchJSON, sealHex, err := encodeSealedLaunchRecord(launch)
	if err != nil {
		return StageAPairOutcome{}, err
	}
	var receiptJSON string
	if launch.ArmReceipt != nil {
		b, err := json.Marshal(launch.ArmReceipt)
		if err != nil {
			return StageAPairOutcome{}, err
		}
		receiptJSON = string(b)
	}
	effNull := computeEffectiveTimeNullInt(wallDurationMS, excludedUpstreamWaitMS, effectiveTimeKnown)
	vpInt := boolToInt(launch.VerifierPassed)
	viInt := boolToInt(launch.VerifierInfraFailed)
	settledStatus, failClass := stageAVerifierSettlement(launch)
	outcomeRecorded := !launch.VerifierInfraFailed && launch.ArmReceipt != nil
	attemptElig, err := s.computeAttemptStatisticalEligibilityLocked(ctx, tx, attemptID, outcomeRecorded, launch.VerifierInfraFailed)
	if err != nil {
		return StageAPairOutcome{}, s.latchPersistenceHaltLocked("compute exploration statistical eligibility", err)
	}
	nowStr := now.UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_attempts
		SET status = ?, statistical_eligibility = ?, failure_class = ?, session_id = ?, verifier_passed = ?, verifier_infra_failed = ?,
		    launch_record_json = ?, launch_seal_hex = ?, arm_receipt_json = ?,
		    wall_duration_ms = ?, excluded_upstream_wait_ms = ?, effective_time_ms = ?, finished_at_utc = ?
		WHERE attempt_id = ?
	`, settledStatus, string(attemptElig), failClass, launch.SessionID, vpInt, viInt, launchJSON, sealHex, receiptJSON,
		wallDurationMS, excludedUpstreamWaitMS, effNull, nowStr, attemptID); err != nil {
		return StageAPairOutcome{}, s.latchPersistenceHaltLocked("update committed exploration", err)
	}
	// Keep all attempts in ITT with explicit statistical eligibility (EXCLUDED_OUTCOME_MISSING
	// when ArmReceipt is absent, EXCLUDED_EXECUTION_INVALID on verifier infra failure), and credit
	// no paired verdict without delivered treatment.
	if launch.VerifierInfraFailed || launch.ArmReceipt == nil {
		if err := tx.Commit(); err != nil {
			return StageAPairOutcome{}, s.latchPersistenceHaltLocked("commit A.2 without paired verdict", err)
		}
		return StageAPairOutcome{}, nil
	}

	baseAcc, err := s.computeAccountingSummaryLocked(ctx, tx, "baseline:"+taskID)
	if err != nil {
		return StageAPairOutcome{}, s.latchPersistenceHaltLocked("summarize baseline accounting", err)
	}
	treatAcc, err := s.computeAccountingSummaryLocked(ctx, tx, "exploration:"+taskID)
	if err != nil {
		return StageAPairOutcome{}, s.latchPersistenceHaltLocked("summarize treatment accounting", err)
	}

	var basePassedPtr, treatPassedPtr, harmPtr *bool
	var baseSID string
	if baseLaunch != nil {
		baseSID = baseLaunch.SessionID
		if !baseInfraFail && !baseLaunch.VerifierInfraFailed {
			bp := baseLaunch.VerifierPassed
			basePassedPtr = &bp
		}
	}
	if !launch.VerifierInfraFailed {
		tp := launch.VerifierPassed
		treatPassedPtr = &tp
	}
	if basePassedPtr != nil && treatPassedPtr != nil {
		h := *basePassedPtr && !*treatPassedPtr
		harmPtr = &h
	}

	var empRecPtr *NEVIExplorationOutcomeRecord
	if launch.ArmReceipt != nil {
		var totTok int64
		if treatAcc.TotalTokens != nil {
			totTok = *treatAcc.TotalTokens
		}
		var effMS int64
		if treatAcc.EffectiveTimeMS != nil {
			effMS = *treatAcc.EffectiveTimeMS
		} else if effNull.Valid {
			effMS = effNull.Int64
		}
		var costUSD float64
		costKnown := false
		if treatAcc.ActualCostUSD != nil && treatAcc.ActualCostUSDStatus == "known_sub2api" {
			costUSD = *treatAcc.ActualCostUSD
			costKnown = true
		}
		empRec, empErr := s.ledger.BuildEmpiricalOutcomeRecord(ctx, launch, baseLaunch, totTok, effMS, costUSD, costKnown)
		if empErr != nil {
			return StageAPairOutcome{}, fmt.Errorf("build linked empirical outcome record: %w", empErr)
		}
		empRecPtr = &empRec
	}

	baseEligStr := ""
	if baseAttemptID != "" {
		if err := tx.QueryRowContext(ctx, `SELECT statistical_eligibility FROM stage_a_attempts WHERE attempt_id = ?`, baseAttemptID).Scan(&baseEligStr); err != nil {
			return StageAPairOutcome{}, s.latchPersistenceHaltLocked("read baseline statistical eligibility", err)
		}
	}
	baseElig := StatisticalEligibility(strings.TrimSpace(baseEligStr))
	if baseElig == "" && baseAttemptID != "" {
		var err error
		baseElig, err = s.computeAttemptStatisticalEligibilityLocked(ctx, tx, baseAttemptID, basePassedPtr != nil, baseInfraFail)
		if err != nil {
			return StageAPairOutcome{}, s.latchPersistenceHaltLocked("compute baseline statistical eligibility", err)
		}
	}
	pairElig := combinePairedStatisticalEligibility(baseElig, attemptElig, basePassedPtr, treatPassedPtr)

	launchCopy := launch
	outcome := StageAPairOutcome{
		PairID:                 pt.PairID,
		TaskID:                 pt.TaskID,
		StratumKey:             pt.StratumKey,
		AssignedArm:            pt.AssignedExplorationArm,
		Propensity:             pt.ExplorationPropensity,
		BaselineAttemptID:      baseAttemptID,
		TreatmentAttemptID:     attemptID,
		BaselineReusedFromA1:   true,
		BaselineSessionID:      baseSID,
		TreatmentSessionID:     launch.SessionID,
		BaselineLaunchReceipt:  baseLaunch,
		TreatmentLaunchReceipt: &launchCopy,
		TreatmentArmReceipt:    cloneEmpiricalArmReceipt(launch.ArmReceipt),
		BaselinePassed:         basePassedPtr,
		TreatmentPassed:        treatPassedPtr,
		PairedHarm:             harmPtr,
		EmpiricalOutcomeRecord: empRecPtr,
		StatisticalEligibility: pairElig,
		BaselineAccounting:     baseAcc,
		TreatmentAccounting:    treatAcc,
		LinkedAtUTC:            nowStr,
	}
	outcomeJSON, err := json.Marshal(outcome)
	if err != nil {
		return StageAPairOutcome{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_pair_outcomes (
			pair_id, task_id, baseline_attempt_id, treatment_attempt_id,
			baseline_session_id, treatment_session_id, assigned_arm, propensity,
			baseline_passed, treatment_passed, paired_harm, outcome_json, linked_at_utc
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, outcome.PairID, outcome.TaskID, outcome.BaselineAttemptID, outcome.TreatmentAttemptID,
		outcome.BaselineSessionID, outcome.TreatmentSessionID, string(outcome.AssignedArm), outcome.Propensity,
		boolPtrToNullInt(basePassedPtr), boolPtrToNullInt(treatPassedPtr), boolPtrToNullInt(harmPtr),
		string(outcomeJSON), nowStr); err != nil {
		return StageAPairOutcome{}, s.latchPersistenceHaltLocked("insert pair outcome", err)
	}
	if err := tx.Commit(); err != nil {
		return StageAPairOutcome{}, s.latchPersistenceHaltLocked("commit exploration tx", err)
	}
	return outcome, nil
}

// RecordRequestStart records an outgoing model request before forwarding (status='attempted').
// Note: no cumulative request/token/cost cap is applied here (Owner 2026-11-03).
func (s *StageAStore) RecordRequestStart(ctx context.Context, req StageARequestStart) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if strings.TrimSpace(req.RequestID) == "" || strings.TrimSpace(req.AttemptID) == "" {
		return fmt.Errorf("%w: requestId and attemptId are required", ErrStageAPreregistrationInvalid)
	}
	modelID := strings.TrimSpace(req.ModelID)
	routeID := strings.TrimSpace(req.RouteID)
	if modelID == "" {
		modelID = s.spec.ModelID
	}
	if routeID == "" {
		routeID = s.spec.RouteID
	}
	started := req.StartedAt.UTC()
	if started.IsZero() {
		started = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return s.latchPersistenceHaltLocked("begin record request tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return err
	}

	var slot, phase, taskID, pairID, status string
	if err := tx.QueryRowContext(ctx, `SELECT logical_run_slot, phase, task_id, pair_id, status FROM stage_a_attempts WHERE attempt_id = ?`, req.AttemptID).
		Scan(&slot, &phase, &taskID, &pairID, &status); err != nil {
		return fmt.Errorf("%w: lookup attempt %q: %v", ErrStageAPreregistrationInvalid, req.AttemptID, err)
	}
	if StageAAttemptStatus(status) != StageAAttemptInFlight {
		return fmt.Errorf("%w: cannot attach request to non-in-flight attempt %q (status=%s)", ErrStageAAttemptAlreadySettled, req.AttemptID, status)
	}
	if req.metered {
		var claimed int
		if err := tx.QueryRowContext(ctx, `SELECT dispatch_claimed FROM stage_a_attempts WHERE attempt_id=?`, req.AttemptID).Scan(&claimed); err != nil {
			return s.latchPersistenceHaltLocked("read request dispatch claim", err)
		}
		if claimed != 1 {
			return ErrStageANoValidAuthorization
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_requests (
			request_id, attempt_id, logical_run_slot, phase, task_id, pair_id,
			is_retry, forwarded, status, model_id, route_id, cache_inclusive_in_prompt,
			usage_confirmed, unconfirmed_locked, started_at_utc, metered
		) VALUES (?, ?, ?, ?, ?, ?, ?, 0, 'attempted', ?, ?, ?, 0, 0, ?, ?)
	`, req.RequestID, req.AttemptID, slot, phase, taskID, pairID,
		boolToInt(req.IsRetry), modelID, routeID, boolToInt(req.CacheInclusiveInPrompt),
		started.Format(time.RFC3339Nano), boolToInt(req.metered)); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY KEY") {
			return fmt.Errorf("%w: requestId %q already exists", ErrStageADuplicateRequest, req.RequestID)
		}
		return s.latchPersistenceHaltLocked("insert request start", err)
	}
	if err := tx.Commit(); err != nil {
		return s.latchPersistenceHaltLocked("commit request start", err)
	}
	return nil
}

// MarkRequestForwarded transitions a request from 'attempted' to 'forwarded' and marks
// unconfirmed_locked=1 until authoritative usage is settled or reconciled.
func (s *StageAStore) MarkRequestForwarded(ctx context.Context, requestID string) error {
	return s.markRequestForwarded(ctx, requestID, false)
}

func (s *StageAStore) markRequestForwarded(ctx context.Context, requestID string, metered bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return s.latchPersistenceHaltLocked("begin mark forwarded tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return err
	}
	var status, attemptStatus string
	var rowMetered int
	if err := tx.QueryRowContext(ctx, `SELECT r.status, a.status, r.metered FROM stage_a_requests r JOIN stage_a_attempts a ON a.attempt_id=r.attempt_id WHERE r.request_id = ?`, requestID).Scan(&status, &attemptStatus, &rowMetered); err != nil {
		return fmt.Errorf("%w: request %q not found", ErrStageAPreregistrationInvalid, requestID)
	}
	if rowMetered != boolToInt(metered) {
		return ErrStageANoValidAuthorization
	}
	if StageAAttemptStatus(attemptStatus) != StageAAttemptInFlight {
		return ErrStageAAttemptAlreadySettled
	}
	if StageARequestStatus(status) != StageARequestAttempted {
		return fmt.Errorf("%w: request %q has status=%q, expected attempted", ErrStageAAttemptAlreadySettled, requestID, status)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE stage_a_requests SET forwarded = 1, status = 'forwarded', unconfirmed_locked = 1 WHERE request_id = ?`, requestID); err != nil {
		return s.latchPersistenceHaltLocked("mark request forwarded", err)
	}
	if err := tx.Commit(); err != nil {
		return s.latchPersistenceHaltLocked("commit mark forwarded", err)
	}
	return nil
}

func computeRequestTotalTokens(
	prompt, completion, cacheRead, cacheWrite, reasoning *int64,
	cacheInclusiveInPrompt bool,
	extraTokens int64,
	usageConfirmed bool,
) (*int64, error) {
	if extraTokens < 0 {
		return nil, fmt.Errorf("%w: extraTokens=%d cannot be negative", ErrStageAPreregistrationInvalid, extraTokens)
	}
	for name, ptr := range map[string]*int64{
		"promptTokens":     prompt,
		"completionTokens": completion,
		"cacheReadTokens":  cacheRead,
		"cacheWriteTokens": cacheWrite,
		"reasoningTokens":  reasoning,
	} {
		if ptr != nil && *ptr < 0 {
			return nil, fmt.Errorf("%w: %s=%d cannot be negative", ErrStageAPreregistrationInvalid, name, *ptr)
		}
	}
	if !usageConfirmed {
		return nil, nil
	}
	if prompt == nil || completion == nil {
		return nil, fmt.Errorf("%w: confirmed usage requires prompt and completion counters", ErrStageAUnconfirmedAccountingLocked)
	}
	if reasoning != nil && *reasoning > *completion {
		return nil, fmt.Errorf("%w: reasoningTokens=%d exceeds completionTokens=%d", ErrStageAPreregistrationInvalid, *reasoning, *completion)
	}
	if cacheInclusiveInPrompt {
		// OpenAI/DeepSeek inclusive protocol: prompt_tokens ALREADY includes cached tokens.
		// Never add cacheRead or cacheWrite again (prevents cache double-counting).
		remaining := *prompt
		for _, cached := range []*int64{cacheRead, cacheWrite} {
			if cached != nil {
				if *cached > remaining {
					return nil, fmt.Errorf("%w: inclusive cache counters exceed prompt tokens", ErrStageAPreregistrationInvalid)
				}
				remaining -= *cached
			}
		}
		return sumStageATokens(*prompt, *completion, extraTokens)
	}
	if cacheRead == nil || cacheWrite == nil {
		return nil, fmt.Errorf("%w: confirmed exclusive usage requires both cache counters", ErrStageAUnconfirmedAccountingLocked)
	}
	return sumStageATokens(*prompt, *cacheRead, *cacheWrite, *completion, extraTokens)
}

func sumStageATokens(counts ...int64) (*int64, error) {
	var total int64
	for _, n := range counts {
		if n < 0 || n > math.MaxInt64-total {
			return nil, fmt.Errorf("%w: invalid or overflowing token counts", ErrStageAPreregistrationInvalid)
		}
		total += n
	}
	return &total, nil
}

// SettleRequest settles a model request's status, token usage, catalog reference estimate, and
// effective timing. Rules enforced:
//   - Cache read/write are NEVER double-counted;
//   - Missing ReasoningTokens stays NULL/nil (UNKNOWN, NEVER coerced to 0);
//   - ExtraTokens is ALWAYS included in TotalTokens;
//   - CatalogEstimateUSD NEVER writes to Sub2APIActualCostUSD;
//   - When UsageConfirmed == false, unconfirmed_locked stays 1 and latches store-wide unconfirmed lock
//     so callers cannot silently release or drop unconfirmed usage.
func (s *StageAStore) SettleRequest(ctx context.Context, st StageARequestSettlement) error {
	return s.settleRequest(ctx, st, false)
}

func (s *StageAStore) settleRequest(ctx context.Context, st StageARequestSettlement, metered bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if strings.TrimSpace(st.RequestID) == "" {
		return fmt.Errorf("%w: requestId is required", ErrStageAPreregistrationInvalid)
	}
	switch st.Status {
	case StageARequestSucceeded, StageARequestFailed, StageARequestUnconfirmed:
	default:
		return fmt.Errorf("%w: invalid settlement status %q", ErrStageAPreregistrationInvalid, st.Status)
	}
	if st.Status == StageARequestUnconfirmed && st.UsageConfirmed {
		return fmt.Errorf("%w: unconfirmed request cannot claim usageConfirmed=true", ErrStageAPreregistrationInvalid)
	}
	totalTok, err := computeRequestTotalTokens(
		st.PromptTokens, st.CompletionTokens, st.CacheReadTokens, st.CacheWriteTokens, st.ReasoningTokens,
		st.CacheInclusiveInPrompt, st.ExtraTokens, st.UsageConfirmed,
	)
	if err != nil {
		return err
	}
	finished := st.FinishedAt.UTC()
	if finished.IsZero() {
		finished = time.Now().UTC()
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return s.latchPersistenceHaltLocked("begin settle request tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	var curStatus, attemptID, rowModelID, rowRouteID string
	var curForwarded, cacheInclusive, rowMetered int
	if err := tx.QueryRowContext(ctx, `SELECT status, attempt_id, forwarded, cache_inclusive_in_prompt, metered, model_id, route_id FROM stage_a_requests WHERE request_id = ?`, st.RequestID).
		Scan(&curStatus, &attemptID, &curForwarded, &cacheInclusive, &rowMetered, &rowModelID, &rowRouteID); err != nil {
		return fmt.Errorf("%w: request %q not found", ErrStageAPreregistrationInvalid, st.RequestID)
	}
	if rowMetered != boolToInt(metered) {
		return ErrStageANoValidAuthorization
	}
	if StageARequestStatus(curStatus) != StageARequestAttempted && StageARequestStatus(curStatus) != StageARequestForwarded {
		return fmt.Errorf("%w: request %q already settled (%s)", ErrStageAAttemptAlreadySettled, st.RequestID, curStatus)
	}

	if boolToInt(st.CacheInclusiveInPrompt) != cacheInclusive {
		return fmt.Errorf("%w: usage accounting convention cannot change after admission", ErrStageAPreregistrationInvalid)
	}
	if st.Status == StageARequestSucceeded && curForwarded != 1 {
		return fmt.Errorf("%w: success requires a recorded forwarding", ErrStageAPreregistrationInvalid)
	}
	var wireEvidenceJSON string
	var validatedObsModel string
	if err := ValidateStageASourceEvidenceRef(st.SourceEvidenceRef); err != nil {
		return err
	}
	if reqObs := strings.TrimSpace(st.UpstreamResponseModel); reqObs != "" {
		if st.WireUsageEvidence == nil {
			return fmt.Errorf("%w: settlement upstreamResponseModel=%q requires wire usage evidence", ErrStageAPreregistrationInvalid, reqObs)
		}
		if reqObs != rowModelID {
			return fmt.Errorf("%w: settlement upstreamResponseModel=%q drifts from %q", ErrStageAPreregistrationInvalid, reqObs, rowModelID)
		}
		if evObs := strings.TrimSpace(st.WireUsageEvidence.ObservedResponseModel); evObs != "" && reqObs != evObs {
			return fmt.Errorf("%w: settlement upstreamResponseModel=%q conflicts with wire evidence %q", ErrStageAPreregistrationInvalid, reqObs, evObs)
		}
	}
	if st.PositiveTotalDiscrepancy || st.WireUsageEvidence != nil {
		if !st.UsageConfirmed {
			return fmt.Errorf("%w: wire usage discrepancy evidence requires usageConfirmed=true", ErrStageAPreregistrationInvalid)
		}
		if err := ValidateStageAWireUsageEvidence(
			st.WireUsageEvidence, st.RequestID, rowRouteID, rowModelID, st.Status,
			*st.PromptTokens, *st.CompletionTokens, st.CacheReadTokens, st.CacheWriteTokens, st.ReasoningTokens,
			st.ExtraTokens, st.PositiveTotalDiscrepancy,
		); err != nil {
			return err
		}
		evCopy := cloneWireUsageEvidence(st.WireUsageEvidence)
		if evCopy.PositiveTotalDiscrepancy {
			evCopy.DiscrepancyCode = StageADiscrepancyCodePositiveTotalUnconfirmed
		}
		validatedObsModel = strings.TrimSpace(evCopy.ObservedResponseModel)
		rawEv, err := json.Marshal(evCopy)
		if err != nil {
			return fmt.Errorf("%w: marshal wire usage evidence: %v", ErrStageAPreregistrationInvalid, err)
		}
		wireEvidenceJSON = string(rawEv)
	}
	newForwarded := curForwarded

	// If request was forwarded (or explicitly marked unconfirmed) and usage is NOT confirmed, keep
	// unconfirmed_locked = 1 and latch stage_a_meta.unconfirmed_accounting_locked = 1 fail-closed!
	unconfLocked := 0
	if !st.UsageConfirmed && (newForwarded == 1 || st.Status == StageARequestUnconfirmed) {
		unconfLocked = 1
	}

	// Persist all 6 decoupled validity/quality dimensions + hard-gate flags (defaulting
	// cleanly for legacy/direct callers that omit the dimension fields on StageARequestSettlement).
	execVal := st.ExecutionValidity
	if execVal == "" {
		if st.Status == StageARequestFailed {
			execVal = ExecutionInfraError
		} else {
			execVal = ExecutionValid
		}
	}
	toolVal := st.ToolExecutionValidity
	if toolVal == "" {
		toolVal = ToolExecutionNotApplicable
	}
	idVal := st.IdentityValidity
	if idVal == "" {
		idVal = IdentityValid
	}
	usageQual := st.UsageQuality
	if usageQual == "" {
		switch {
		case st.UsageConfirmed && st.PositiveTotalDiscrepancy:
			usageQual = UsagePositiveDiscrepancyConfirmed
		case st.UsageConfirmed:
			usageQual = UsageExactConfirmed
		case st.Status == StageARequestFailed:
			usageQual = UsageAbsentUnconfirmed
		default:
			usageQual = UsageAnomalousUnconfirmed
		}
	}
	billQual := st.BillingQuality
	if billQual == "" {
		billQual = BillingUnknown
	}
	statElig := st.StatisticalEligibility
	if statElig == "" {
		switch {
		case st.HardGateBlocked || execVal != ExecutionValid:
			statElig = StatExcludedExecutionInvalid
		case idVal != IdentityValid:
			statElig = StatExcludedIdentityInvalid
		case !st.UsageConfirmed:
			statElig = StatExcludedUsageUnconfirmed
		default:
			statElig = StatExcludedOutcomeMissing
		}
	}

	effNull := computeEffectiveTimeNullInt(st.WallDurationMS, st.ExcludedUpstreamWaitMS, st.EffectiveTimeKnown)
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_requests
		SET forwarded = ?, status = ?, upstream_provider_id = ?, upstream_response_model = ?,
		    finish_reason = ?, failure_class = ?,
		    prompt_tokens = ?, completion_tokens = ?, cache_read_tokens = ?, cache_write_tokens = ?,
		    cache_inclusive_in_prompt = ?, reasoning_tokens = ?, extra_tokens = ?, total_tokens = ?,
		    positive_total_discrepancy = ?, wire_usage_evidence_json = ?,
		    usage_confirmed = ?, unconfirmed_locked = ?,
		    execution_validity = ?, tool_execution_validity = ?, identity_validity = ?,
		    usage_quality = ?, billing_quality = ?, statistical_eligibility = ?,
		    hard_gate_blocked = ?, hard_gate_reason = ?,
		    catalog_estimate_usd = ?,
		    wall_duration_ms = ?, excluded_upstream_wait_ms = ?, effective_time_ms = ?, finished_at_utc = ?
		WHERE request_id = ?
	`, newForwarded, string(st.Status), strings.TrimSpace(st.UpstreamProviderID), validatedObsModel,
		strings.TrimSpace(st.FinishReason), string(st.FailureClass),
		int64PtrToNullInt(st.PromptTokens), int64PtrToNullInt(st.CompletionTokens),
		int64PtrToNullInt(st.CacheReadTokens), int64PtrToNullInt(st.CacheWriteTokens),
		boolToInt(st.CacheInclusiveInPrompt), int64PtrToNullInt(st.ReasoningTokens), st.ExtraTokens,
		int64PtrToNullInt(totalTok), boolToInt(st.PositiveTotalDiscrepancy), wireEvidenceJSON,
		boolToInt(st.UsageConfirmed), unconfLocked,
		string(execVal), string(toolVal), string(idVal),
		string(usageQual), string(billQual), string(statElig),
		boolToInt(st.HardGateBlocked), strings.TrimSpace(st.HardGateReason),
		float64PtrToNullFloat(st.CatalogEstimateUSD),
		st.WallDurationMS, st.ExcludedUpstreamWaitMS, effNull, finished.Format(time.RFC3339Nano),
		st.RequestID); err != nil {
		return s.latchPersistenceHaltLocked("update settled request", err)
	}

	if unconfLocked == 1 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE stage_a_attempts SET has_unconfirmed_accounting = 1 WHERE attempt_id = ?
		`, attemptID); err != nil {
			return s.latchPersistenceHaltLocked("flag attempt unconfirmed", err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE stage_a_meta SET unconfirmed_accounting_locked = 1, unconfirmed_lock_reason = ? WHERE id = 1
		`, fmt.Sprintf("request %s usage unconfirmed", st.RequestID)); err != nil {
			return s.latchPersistenceHaltLocked("latch unconfirmed accounting lock", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return s.latchPersistenceHaltLocked("commit settle request", err)
	}
	return nil
}

// ReconcileUnconfirmedRequestUsage reconciles a previously locked unconfirmed request once
// authoritative usage is obtained, appending an immutable audit trail entry to
// stage_a_usage_reconciliations and clearing the store-wide unconfirmed lock ONLY when zero locked
// requests remain. Repeated calls with identical counters are idempotent across restarts;
// conflicting calls or invalid wire evidence fail closed.
func (s *StageAStore) ReconcileUnconfirmedRequestUsage(ctx context.Context, st StageARequestSettlement) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if !st.UsageConfirmed {
		return fmt.Errorf("%w: reconciliation requires usageConfirmed=true", ErrStageAUnconfirmedAccountingLocked)
	}
	totalTok, err := computeRequestTotalTokens(
		st.PromptTokens, st.CompletionTokens, st.CacheReadTokens, st.CacheWriteTokens, st.ReasoningTokens,
		st.CacheInclusiveInPrompt, st.ExtraTokens, true,
	)
	if err != nil {
		return err
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return s.latchPersistenceHaltLocked("begin reconcile usage tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	var locked, usageConfirmed, cacheInclusive, metered, hardBlocked int
	var status, attemptID, rowModelID, rowRouteID, existingObsModel string
	var execStr, toolStr, idStr string
	if err := tx.QueryRowContext(ctx, `
		SELECT unconfirmed_locked, usage_confirmed, cache_inclusive_in_prompt, metered, status,
		       attempt_id, model_id, route_id, upstream_response_model,
		       execution_validity, tool_execution_validity, identity_validity,
		       hard_gate_blocked
		FROM stage_a_requests WHERE request_id = ?
	`, st.RequestID).Scan(
		&locked, &usageConfirmed, &cacheInclusive, &metered, &status,
		&attemptID, &rowModelID, &rowRouteID, &existingObsModel,
		&execStr, &toolStr, &idStr, &hardBlocked,
	); err != nil {
		return fmt.Errorf("%w: request %q not found", ErrStageAPreregistrationInvalid, st.RequestID)
	}
	if metered == 1 && status == string(StageARequestForwarded) {
		return ErrStageAUnconfirmedAccountingLocked
	}
	if boolToInt(st.CacheInclusiveInPrompt) != cacheInclusive {
		return fmt.Errorf("%w: usage accounting convention cannot change during reconciliation", ErrStageAPreregistrationInvalid)
	}
	if err := ValidateStageASourceEvidenceRef(st.SourceEvidenceRef); err != nil {
		return err
	}
	// Every metered request unlock (regardless of ExtraTokens) AND any caller claiming
	// PositiveTotalDiscrepancy or supplying WireUsageEvidence MUST pass strict request-bound
	// wire-usage evidence validation.
	var wireEvidenceJSON string
	needsWireValidation := metered == 1 || st.PositiveTotalDiscrepancy || st.WireUsageEvidence != nil
	if needsWireValidation {
		if metered == 1 && st.ExtraTokens > 0 && !st.PositiveTotalDiscrepancy {
			return fmt.Errorf("%w: metered reconciliation with extraTokens=%d requires positiveTotalDiscrepancy=true and wire evidence", ErrStageAPreregistrationInvalid, st.ExtraTokens)
		}
		if err := ValidateStageAWireUsageEvidence(
			st.WireUsageEvidence, st.RequestID, rowRouteID, rowModelID, StageARequestStatus(status),
			*st.PromptTokens, *st.CompletionTokens, st.CacheReadTokens, st.CacheWriteTokens, st.ReasoningTokens,
			st.ExtraTokens, st.PositiveTotalDiscrepancy,
		); err != nil {
			return err
		}
		if reqObs := strings.TrimSpace(st.UpstreamResponseModel); reqObs != "" {
			if reqObs != rowModelID {
				return fmt.Errorf("%w: settlement upstreamResponseModel=%q drifts from %q", ErrStageAPreregistrationInvalid, reqObs, rowModelID)
			}
			if evObs := strings.TrimSpace(st.WireUsageEvidence.ObservedResponseModel); evObs != "" && reqObs != evObs {
				return fmt.Errorf("%w: settlement upstreamResponseModel=%q conflicts with wire evidence %q", ErrStageAPreregistrationInvalid, reqObs, evObs)
			}
		}
		evCopy := cloneWireUsageEvidence(st.WireUsageEvidence)
		if evCopy.PositiveTotalDiscrepancy {
			evCopy.DiscrepancyCode = StageADiscrepancyCodePositiveTotalUnconfirmed
		}
		if evCopy.SourceEvidenceRef == "" && st.SourceEvidenceRef != "" {
			evCopy.SourceEvidenceRef = st.SourceEvidenceRef
		}
		rawEv, err := json.Marshal(evCopy)
		if err != nil {
			return fmt.Errorf("%w: marshal reconciliation wire evidence: %v", ErrStageAPreregistrationInvalid, err)
		}
		wireEvidenceJSON = string(rawEv)
	}

	if reqObs := strings.TrimSpace(st.UpstreamResponseModel); reqObs != "" {
		if reqObs != rowModelID {
			return fmt.Errorf("%w: reconciliation upstreamResponseModel=%q drifts from %q", ErrStageAPreregistrationInvalid, reqObs, rowModelID)
		}
		if strings.TrimSpace(existingObsModel) != "" && reqObs != strings.TrimSpace(existingObsModel) {
			return fmt.Errorf("%w: reconciliation upstreamResponseModel=%q conflicts with persisted %q", ErrStageAPreregistrationInvalid, reqObs, existingObsModel)
		}
		if st.WireUsageEvidence != nil {
			if evObs := strings.TrimSpace(st.WireUsageEvidence.ObservedResponseModel); evObs != "" && reqObs != evObs {
				return fmt.Errorf("%w: reconciliation upstreamResponseModel=%q conflicts with wire evidence %q", ErrStageAPreregistrationInvalid, reqObs, evObs)
			}
		}
	}
	if st.WireUsageEvidence != nil {
		if evObs := strings.TrimSpace(st.WireUsageEvidence.ObservedResponseModel); evObs != "" && strings.TrimSpace(existingObsModel) != "" && evObs != strings.TrimSpace(existingObsModel) {
			return fmt.Errorf("%w: wire evidence observedResponseModel=%q conflicts with persisted %q", ErrStageAPreregistrationInvalid, evObs, existingObsModel)
		}
	}

	if locked != 1 {
		// Idempotent check: allow ONLY if this request was previously reconciled via
		// stage_a_usage_reconciliations with identical counters and discrepancy metadata.
		var (
			recPrompt, recComp, recExtra, recTotal int64
			recCacheRead, recCacheWrite, recReason sql.NullInt64
			recPosDisc                             int
			recEvJSON                              string
		)
		err := tx.QueryRowContext(ctx, `
			SELECT prompt_tokens, completion_tokens, cache_read_tokens, cache_write_tokens,
			       reasoning_tokens, extra_tokens, total_tokens, positive_total_discrepancy,
			       wire_usage_evidence_json
			FROM stage_a_usage_reconciliations
			WHERE request_id = ?
			ORDER BY rowid DESC LIMIT 1
		`, st.RequestID).Scan(&recPrompt, &recComp, &recCacheRead, &recCacheWrite, &recReason, &recExtra, &recTotal, &recPosDisc, &recEvJSON)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: request %q is not unconfirmed-locked", ErrStageAPreregistrationInvalid, st.RequestID)
		}
		if err != nil {
			return s.latchPersistenceHaltLocked("lookup prior usage reconciliation", err)
		}
		if recPrompt == *st.PromptTokens &&
			recComp == *st.CompletionTokens &&
			equalInt64Ptr(nullIntToPtr(recCacheRead), st.CacheReadTokens) &&
			equalInt64Ptr(nullIntToPtr(recCacheWrite), st.CacheWriteTokens) &&
			equalInt64Ptr(nullIntToPtr(recReason), st.ReasoningTokens) &&
			recExtra == st.ExtraTokens &&
			recTotal == *totalTok &&
			(recPosDisc == 1) == st.PositiveTotalDiscrepancy &&
			(wireEvidenceJSON == "" || recEvJSON == wireEvidenceJSON) {
			return nil
		}
		return fmt.Errorf("%w: conflicting usage reconciliation for request %q", ErrStageAPreregistrationInvalid, st.RequestID)
	}

	reconciledAt := st.FinishedAt.UTC()
	if reconciledAt.IsZero() {
		reconciledAt = time.Now().UTC()
	}
	sourceRef := strings.TrimSpace(st.SourceEvidenceRef)
	if sourceRef == "" && st.WireUsageEvidence != nil {
		sourceRef = strings.TrimSpace(st.WireUsageEvidence.SourceEvidenceRef)
	}
	reconciliationID := mintAttemptID("rec")
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO stage_a_usage_reconciliations (
			reconciliation_id, request_id, prior_status, prior_usage_confirmed, prior_unconfirmed_locked,
			prompt_tokens, completion_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens,
			extra_tokens, total_tokens, positive_total_discrepancy, wire_usage_evidence_json,
			source_evidence_ref, reconciled_at_utc
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, reconciliationID, st.RequestID, status, usageConfirmed, locked,
		*st.PromptTokens, *st.CompletionTokens,
		int64PtrToNullInt(st.CacheReadTokens), int64PtrToNullInt(st.CacheWriteTokens),
		int64PtrToNullInt(st.ReasoningTokens), st.ExtraTokens, *totalTok,
		boolToInt(st.PositiveTotalDiscrepancy), wireEvidenceJSON, sourceRef,
		reconciledAt.Format(time.RFC3339Nano)); err != nil {
		return s.latchPersistenceHaltLocked("insert usage reconciliation audit", err)
	}

	var attemptPhase, attemptStatus, attemptArmReceipt string
	var attemptVerifierInfra sql.NullInt64
	if err := tx.QueryRowContext(ctx, `
		SELECT phase, status, verifier_infra_failed, arm_receipt_json
		FROM stage_a_attempts WHERE attempt_id = ?
	`, attemptID).Scan(&attemptPhase, &attemptStatus, &attemptVerifierInfra, &attemptArmReceipt); err != nil {
		return s.latchPersistenceHaltLocked("lookup parent attempt during reconciliation", err)
	}
	attemptInfraFailed := attemptVerifierInfra.Valid && attemptVerifierInfra.Int64 == 1
	attemptOutcomeRecorded := StageAAttemptStatus(attemptStatus) == StageAAttemptCompleted &&
		!attemptInfraFailed &&
		(StageAPhase(attemptPhase) != StageAPhaseExploreA2 || strings.TrimSpace(attemptArmReceipt) != "")

	obsModel := strings.TrimSpace(existingObsModel)
	if obsModel == "" && st.WireUsageEvidence != nil {
		obsModel = strings.TrimSpace(st.WireUsageEvidence.ObservedResponseModel)
	}
	recUsageQual := UsageExactConfirmed
	if st.PositiveTotalDiscrepancy {
		recUsageQual = UsagePositiveDiscrepancyConfirmed
	}
	recStatElig := computeReconciledRequestStatisticalEligibility(
		execStr, toolStr, idStr, hardBlocked == 1,
		st.PositiveTotalDiscrepancy,
		st.CacheReadTokens == nil && st.CacheWriteTokens == nil,
		st.ReasoningTokens == nil,
		attemptOutcomeRecorded,
	)
	if _, err := tx.ExecContext(ctx, `
		UPDATE stage_a_requests
		SET prompt_tokens = ?, completion_tokens = ?, cache_read_tokens = ?, cache_write_tokens = ?,
		    cache_inclusive_in_prompt = ?, reasoning_tokens = ?, extra_tokens = ?, total_tokens = ?,
		    positive_total_discrepancy = ?, wire_usage_evidence_json = ?,
		    upstream_response_model = ?, usage_confirmed = 1, unconfirmed_locked = 0,
		    usage_quality = ?, statistical_eligibility = ?
		WHERE request_id = ?
	`, int64PtrToNullInt(st.PromptTokens), int64PtrToNullInt(st.CompletionTokens),
		int64PtrToNullInt(st.CacheReadTokens), int64PtrToNullInt(st.CacheWriteTokens),
		boolToInt(st.CacheInclusiveInPrompt), int64PtrToNullInt(st.ReasoningTokens), st.ExtraTokens,
		int64PtrToNullInt(totalTok), boolToInt(st.PositiveTotalDiscrepancy), wireEvidenceJSON,
		obsModel, string(recUsageQual), string(recStatElig), st.RequestID); err != nil {
		return s.latchPersistenceHaltLocked("reconcile request usage", err)
	}

	var attemptRemaining int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_requests WHERE attempt_id = ? AND unconfirmed_locked = 1`, attemptID).Scan(&attemptRemaining); err != nil {
		return s.latchPersistenceHaltLocked("count attempt remaining unconfirmed", err)
	}
	if attemptRemaining == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE stage_a_attempts SET has_unconfirmed_accounting = 0 WHERE attempt_id = ?`, attemptID); err != nil {
			return s.latchPersistenceHaltLocked("clear attempt unconfirmed flag", err)
		}
	}
	if StageAAttemptStatus(attemptStatus) != StageAAttemptInFlight {
		recomputedAttemptElig, err := s.computeAttemptStatisticalEligibilityLocked(ctx, tx, attemptID, attemptOutcomeRecorded, attemptInfraFailed)
		if err != nil {
			return s.latchPersistenceHaltLocked("recompute attempt statistical eligibility after reconciliation", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE stage_a_attempts SET statistical_eligibility = ? WHERE attempt_id = ?`, string(recomputedAttemptElig), attemptID); err != nil {
			return s.latchPersistenceHaltLocked("update attempt statistical eligibility after reconciliation", err)
		}
		if err := s.recomputePairOutcomesForAttemptLocked(ctx, tx, attemptID); err != nil {
			return s.latchPersistenceHaltLocked("recompute pair eligibility after reconciliation", err)
		}
	}

	var remaining int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage_a_requests WHERE unconfirmed_locked = 1`).Scan(&remaining); err != nil {
		return s.latchPersistenceHaltLocked("count remaining unconfirmed", err)
	}
	if remaining == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE stage_a_meta SET unconfirmed_accounting_locked = 0, unconfirmed_lock_reason = '' WHERE id = 1`); err != nil {
			return s.latchPersistenceHaltLocked("clear unconfirmed lock", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return s.latchPersistenceHaltLocked("commit reconcile usage", err)
	}
	return nil
}

// ListUsageReconciliations returns all append-only usage reconciliation audit entries chronologically.
func (s *StageAStore) ListUsageReconciliations(ctx context.Context) ([]StageAUsageReconciliationRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `
		SELECT reconciliation_id, request_id, prior_status, prior_usage_confirmed, prior_unconfirmed_locked,
		       prompt_tokens, completion_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens,
		       extra_tokens, total_tokens, positive_total_discrepancy, wire_usage_evidence_json,
		       source_evidence_ref, reconciled_at_utc
		FROM stage_a_usage_reconciliations
		ORDER BY rowid ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StageAUsageReconciliationRecord
	for rows.Next() {
		var (
			r                                        StageAUsageReconciliationRecord
			priorStatus                              string
			priorConf, priorLocked, posDisc          int
			crTok, cwTok, rTok                       sql.NullInt64
			evJSON                                   string
		)
		if err := rows.Scan(
			&r.ReconciliationID, &r.RequestID, &priorStatus, &priorConf, &priorLocked,
			&r.PromptTokens, &r.CompletionTokens, &crTok, &cwTok, &rTok,
			&r.ExtraTokens, &r.TotalTokens, &posDisc, &evJSON,
			&r.SourceEvidenceRef, &r.ReconciledAtUTC,
		); err != nil {
			return nil, err
		}
		r.PriorStatus = StageARequestStatus(priorStatus)
		r.PriorUsageConfirmed = priorConf == 1
		r.PriorUnconfirmedLocked = priorLocked == 1
		r.CacheReadTokens = nullIntToPtr(crTok)
		r.CacheWriteTokens = nullIntToPtr(cwTok)
		r.ReasoningTokens = nullIntToPtr(rTok)
		r.PositiveTotalDiscrepancy = posDisc == 1
		if strings.TrimSpace(evJSON) != "" {
			var ev StageAWireUsageEvidence
			if err := json.Unmarshal([]byte(evJSON), &ev); err != nil {
				return nil, fmt.Errorf("decode reconciliation wire evidence: %w", err)
			}
			r.WireUsageEvidence = &ev
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func ensureStageACompatSchema(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(stage_a_requests)`)
	if err != nil {
		return err
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		cols[name] = true
	}
	_ = rows.Close()
	if !cols["positive_total_discrepancy"] {
		if _, err := db.ExecContext(ctx, `ALTER TABLE stage_a_requests ADD COLUMN positive_total_discrepancy INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !cols["wire_usage_evidence_json"] {
		if _, err := db.ExecContext(ctx, `ALTER TABLE stage_a_requests ADD COLUMN wire_usage_evidence_json TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	for _, colDDL := range []struct {
		name string
		ddl  string
	}{
		{"execution_validity", `ALTER TABLE stage_a_requests ADD COLUMN execution_validity TEXT NOT NULL DEFAULT ''`},
		{"tool_execution_validity", `ALTER TABLE stage_a_requests ADD COLUMN tool_execution_validity TEXT NOT NULL DEFAULT ''`},
		{"identity_validity", `ALTER TABLE stage_a_requests ADD COLUMN identity_validity TEXT NOT NULL DEFAULT ''`},
		{"usage_quality", `ALTER TABLE stage_a_requests ADD COLUMN usage_quality TEXT NOT NULL DEFAULT ''`},
		{"billing_quality", `ALTER TABLE stage_a_requests ADD COLUMN billing_quality TEXT NOT NULL DEFAULT ''`},
		{"statistical_eligibility", `ALTER TABLE stage_a_requests ADD COLUMN statistical_eligibility TEXT NOT NULL DEFAULT ''`},
		{"hard_gate_blocked", `ALTER TABLE stage_a_requests ADD COLUMN hard_gate_blocked INTEGER NOT NULL DEFAULT 0`},
		{"hard_gate_reason", `ALTER TABLE stage_a_requests ADD COLUMN hard_gate_reason TEXT NOT NULL DEFAULT ''`},
	} {
		if !cols[colDDL.name] {
			if _, err := db.ExecContext(ctx, colDDL.ddl); err != nil {
				return err
			}
		}
	}
	attRows, err := db.QueryContext(ctx, `PRAGMA table_info(stage_a_attempts)`)
	if err != nil {
		return err
	}
	attCols := map[string]bool{}
	for attRows.Next() {
		var cid int
		var name, ctype string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := attRows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			_ = attRows.Close()
			return err
		}
		attCols[name] = true
	}
	_ = attRows.Close()
	if !attCols["statistical_eligibility"] {
		if _, err := db.ExecContext(ctx, `ALTER TABLE stage_a_attempts ADD COLUMN statistical_eligibility TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	var recTableCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'stage_a_usage_reconciliations'`).Scan(&recTableCount); err != nil {
		return err
	}
	if recTableCount == 0 {
		if _, err := db.ExecContext(ctx, `
			CREATE TABLE IF NOT EXISTS stage_a_usage_reconciliations (
				reconciliation_id TEXT PRIMARY KEY,
				request_id TEXT NOT NULL REFERENCES stage_a_requests(request_id),
				prior_status TEXT NOT NULL,
				prior_usage_confirmed INTEGER NOT NULL,
				prior_unconfirmed_locked INTEGER NOT NULL,
				prompt_tokens INTEGER NOT NULL,
				completion_tokens INTEGER NOT NULL,
				cache_read_tokens INTEGER,
				cache_write_tokens INTEGER,
				reasoning_tokens INTEGER,
				extra_tokens INTEGER NOT NULL DEFAULT 0,
				total_tokens INTEGER NOT NULL,
				positive_total_discrepancy INTEGER NOT NULL DEFAULT 0,
				wire_usage_evidence_json TEXT NOT NULL DEFAULT '',
				source_evidence_ref TEXT NOT NULL DEFAULT '',
				reconciled_at_utc TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_stage_a_usage_reconciliations_request
				ON stage_a_usage_reconciliations(request_id);
		`); err != nil {
			return err
		}
	}
	return nil
}

// ReconcileSub2APIBilling attaches an authoritative Sub2API billing record and actual USD spend to
// one request. ActualCostUSD can ONLY be populated via this Sub2API reconciliation path (never from
// catalog list prices).
func (s *StageAStore) ReconcileSub2APIBilling(ctx context.Context, requestID, sub2APIBillingRecordID string, actualCostUSD float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halted {
		return fmt.Errorf("%w: %s", ErrStageAPersistenceHalted, s.haltReason)
	}
	if strings.TrimSpace(requestID) == "" || strings.TrimSpace(sub2APIBillingRecordID) == "" {
		return fmt.Errorf("%w: requestId and sub2apiBillingRecordId are required", ErrStageAPreregistrationInvalid)
	}
	if math.IsNaN(actualCostUSD) || math.IsInf(actualCostUSD, 0) || actualCostUSD < 0 {
		return fmt.Errorf("%w: invalid actualCostUSD=%.6f", ErrStageAPreregistrationInvalid, actualCostUSD)
	}

	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return s.latchPersistenceHaltLocked("begin reconcile billing tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	billingID := strings.TrimSpace(sub2APIBillingRecordID)
	var forwarded int
	var priorID string
	var priorCost sql.NullFloat64
	err = tx.QueryRowContext(ctx, `SELECT forwarded, sub2api_billing_record_id, sub2api_actual_cost_usd FROM stage_a_requests WHERE request_id = ?`, requestID).Scan(&forwarded, &priorID, &priorCost)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && forwarded != 1) {
		return fmt.Errorf("%w: billing requires a recorded forwarded request", ErrStageAPreregistrationInvalid)
	}
	if err != nil {
		return s.latchPersistenceHaltLocked("read billing attribution", err)
	}
	if priorID != "" || priorCost.Valid {
		if priorID == billingID && priorCost.Valid && priorCost.Float64 == actualCostUSD {
			return nil
		}
		return fmt.Errorf("%w: conflicting billing attribution for request", ErrStageAPreregistrationInvalid)
	}
	var owner string
	err = tx.QueryRowContext(ctx, `SELECT request_id FROM stage_a_requests WHERE sub2api_billing_record_id = ?`, billingID).Scan(&owner)
	if err == nil {
		return fmt.Errorf("%w: billing record already attributed to another request", ErrStageAPreregistrationInvalid)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return s.latchPersistenceHaltLocked("check billing uniqueness", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE stage_a_requests SET sub2api_billing_record_id = ?, sub2api_actual_cost_usd = ?, billing_quality = ? WHERE request_id = ?`, billingID, actualCostUSD, string(BillingReconciledActual), requestID); err != nil {
		return s.latchPersistenceHaltLocked("update sub2api billing", err)
	}
	if err := tx.Commit(); err != nil {
		return s.latchPersistenceHaltLocked("commit sub2api billing", err)
	}
	return nil
}

// AccountingSummary computes the complete Stage A accounting summary across all attempts and
// requests (preserving UNKNOWN distinctly from 0 and separating Sub2API actual cost from catalog
// list-price estimates).
func (s *StageAStore) AccountingSummary(ctx context.Context) (StageAAccountingSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.computeAccountingSummaryLocked(ctx, s.db, "")
}

type queryRower interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *StageAStore) computeAccountingSummaryLocked(ctx context.Context, q queryRower, logicalSlotFilter string) (StageAAccountingSummary, error) {
	sum := StageAAccountingSummary{
		LogicalRunsLimit: StageAMaxLogicalRunsOptionA,
	}
	var args []any
	whereAttempt := ""
	whereReq := ""
	if logicalSlotFilter != "" {
		whereAttempt = " WHERE logical_run_slot = ?"
		whereReq = " WHERE logical_run_slot = ?"
		args = append(args, logicalSlotFilter)
	}
	if err := q.QueryRowContext(ctx, `SELECT COUNT(DISTINCT logical_run_slot), COUNT(*), COALESCE(SUM(is_recovery), 0) FROM stage_a_attempts`+whereAttempt, args...).
		Scan(&sum.LogicalRunsUsed, &sum.TotalAttempts, &sum.RecoveryAttempts); err != nil {
		return StageAAccountingSummary{}, err
	}

	rows, err := q.QueryContext(ctx, `
		SELECT status, is_retry, forwarded, prompt_tokens, completion_tokens, cache_read_tokens, cache_write_tokens,
		       reasoning_tokens, extra_tokens, total_tokens, positive_total_discrepancy, usage_confirmed, unconfirmed_locked,
		       sub2api_actual_cost_usd, catalog_estimate_usd, effective_time_ms
		FROM stage_a_requests`+whereReq, args...)
	if err != nil {
		return StageAAccountingSummary{}, err
	}
	defer func() { _ = rows.Close() }()

	var (
		promptKnownAll     = true
		compKnownAll       = true
		cacheReadKnownAny  = false
		cacheReadKnownAll  = true
		cacheWriteKnownAny = false
		cacheWriteKnownAll = true
		reasonKnownCount   = 0
		reasonUnknownCount = 0
		totKnownCount      = 0
		totUnknownCount    = 0
		costKnownCount     = 0
		costUnknownCount   = 0
		catKnownAny        = false
		effKnownCount      = 0
		effUnknownCount    = 0

		promptSum     int64
		compSum       int64
		cacheReadSum  int64
		cacheWriteSum int64
		reasonSum     int64
		totSum        int64
		costSum       float64
		catSum        float64
		effSum        int64
	)
	for rows.Next() {
		var (
			status       string
			isRetry, fwd int
			pTok, cTok   sql.NullInt64
			crTok, cwTok sql.NullInt64
			rTok           sql.NullInt64
			extraTok       int64
			tTok           sql.NullInt64
			posDisc        int
			uConf, uLock   int
			actualUSD      sql.NullFloat64
			catUSD         sql.NullFloat64
			effMS          sql.NullInt64
		)
		if err := rows.Scan(&status, &isRetry, &fwd, &pTok, &cTok, &crTok, &cwTok,
			&rTok, &extraTok, &tTok, &posDisc, &uConf, &uLock, &actualUSD, &catUSD, &effMS); err != nil {
			return StageAAccountingSummary{}, err
		}
		sum.RequestsAttempted++
		if posDisc == 1 {
			sum.PositiveTotalDiscrepancyRequests++
		}
		if isRetry == 1 {
			sum.RequestsRetry++
		}
		if fwd == 1 {
			sum.RequestsForwarded++
		}
		if uLock == 1 {
			sum.HasUnconfirmedAccountingLock = true
		}
		switch StageARequestStatus(status) {
		case StageARequestSucceeded:
			sum.RequestsSucceeded++
		case StageARequestFailed:
			sum.RequestsFailed++
		case StageARequestUnconfirmed:
			sum.RequestsUnconfirmed++
		}

		if pTok.Valid {
			if !addCheckedInt64(&promptSum, pTok.Int64) {
				return StageAAccountingSummary{}, fmt.Errorf("%w: accounting promptTokens summary overflow", ErrStageAPreregistrationInvalid)
			}
		} else {
			promptKnownAll = false
		}
		if cTok.Valid {
			if !addCheckedInt64(&compSum, cTok.Int64) {
				return StageAAccountingSummary{}, fmt.Errorf("%w: accounting completionTokens summary overflow", ErrStageAPreregistrationInvalid)
			}
		} else {
			compKnownAll = false
		}
		if crTok.Valid {
			cacheReadKnownAny = true
			if !addCheckedInt64(&cacheReadSum, crTok.Int64) {
				return StageAAccountingSummary{}, fmt.Errorf("%w: accounting cacheReadTokens summary overflow", ErrStageAPreregistrationInvalid)
			}
		} else {
			cacheReadKnownAll = false
		}
		if cwTok.Valid {
			cacheWriteKnownAny = true
			if !addCheckedInt64(&cacheWriteSum, cwTok.Int64) {
				return StageAAccountingSummary{}, fmt.Errorf("%w: accounting cacheWriteTokens summary overflow", ErrStageAPreregistrationInvalid)
			}
		} else {
			cacheWriteKnownAll = false
		}
		if rTok.Valid {
			reasonKnownCount++
			if !addCheckedInt64(&reasonSum, rTok.Int64) {
				return StageAAccountingSummary{}, fmt.Errorf("%w: accounting reasoningTokens summary overflow", ErrStageAPreregistrationInvalid)
			}
		} else {
			reasonUnknownCount++
		}
		if !addCheckedInt64(&sum.ExtraTokens, extraTok) {
			return StageAAccountingSummary{}, fmt.Errorf("%w: accounting extraTokens summary overflow", ErrStageAPreregistrationInvalid)
		}
		if tTok.Valid && uConf == 1 {
			totKnownCount++
			if !addCheckedInt64(&totSum, tTok.Int64) {
				return StageAAccountingSummary{}, fmt.Errorf("%w: accounting totalTokens summary overflow", ErrStageAPreregistrationInvalid)
			}
		} else {
			totUnknownCount++
		}
		if actualUSD.Valid {
			costKnownCount++
			costSum += actualUSD.Float64
		} else {
			costUnknownCount++
		}
		if catUSD.Valid {
			catKnownAny = true
			catSum += catUSD.Float64
		}
		if effMS.Valid {
			effKnownCount++
			if !addCheckedInt64(&effSum, effMS.Int64) {
				return StageAAccountingSummary{}, fmt.Errorf("%w: accounting effectiveTimeMs summary overflow", ErrStageAPreregistrationInvalid)
			}
		} else {
			effUnknownCount++
		}
	}

	if sum.RequestsAttempted > 0 {
		if promptKnownAll {
			v := promptSum
			sum.PromptTokens = &v
		}
		if compKnownAll {
			v := compSum
			sum.CompletionTokens = &v
		}
		if cacheReadKnownAny && cacheReadKnownAll {
			v := cacheReadSum
			sum.CacheReadTokens = &v
		}
		if cacheWriteKnownAny && cacheWriteKnownAll {
			v := cacheWriteSum
			sum.CacheWriteTokens = &v
		}
	}

	sum.ReasoningTokensUnknownRequests = reasonUnknownCount
	switch {
	case sum.RequestsAttempted == 0:
		sum.ReasoningTokensStatus = "unknown"
		sum.TotalTokensStatus = "unknown"
		sum.ActualCostUSDStatus = "unknown"
		sum.EffectiveTimeStatus = "unknown"
	default:
		if reasonUnknownCount == 0 {
			v := reasonSum
			sum.ReasoningTokens = &v
			sum.ReasoningTokensStatus = "known"
		} else if reasonKnownCount > 0 {
			sum.ReasoningTokensStatus = "partial_unknown"
		} else {
			sum.ReasoningTokensStatus = "unknown"
		}

		if totUnknownCount == 0 {
			v := totSum
			sum.TotalTokens = &v
			sum.TotalTokensStatus = "known"
		} else if totKnownCount > 0 {
			sum.TotalTokensStatus = "partial_unknown"
		} else {
			sum.TotalTokensStatus = "unknown"
		}

		if costUnknownCount == 0 {
			v := costSum
			sum.ActualCostUSD = &v
			sum.ActualCostUSDStatus = "known_sub2api"
		} else if costKnownCount > 0 {
			sum.ActualCostUSDStatus = "partial_unknown"
		} else {
			sum.ActualCostUSDStatus = "unknown"
		}

		if effUnknownCount == 0 {
			v := effSum
			sum.EffectiveTimeMS = &v
			sum.EffectiveTimeStatus = "known"
		} else if effKnownCount > 0 {
			sum.EffectiveTimeStatus = "partial_unknown"
		} else {
			sum.EffectiveTimeStatus = "unknown"
		}
	}
	if catKnownAny {
		v := catSum
		sum.CatalogEstimateUSD = &v
	}
	return sum, nil
}

// ListAttempts returns all durable attempts (primary + recovery, including failed/interrupted rows)
// ordered chronologically.
func (s *StageAStore) ListAttempts(ctx context.Context) ([]StageAAttemptRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT attempt_id FROM stage_a_attempts ORDER BY started_at_utc ASC, attempt_number ASC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	out := make([]StageAAttemptRecord, 0, len(ids))
	for _, id := range ids {
		rec, err := s.loadAttemptLocked(ctx, s.db, id)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// ListPairOutcomes returns all linked Stage A.1 -> A.2 pair outcomes ordered by PairID/TaskID.
func (s *StageAStore) ListPairOutcomes(ctx context.Context) ([]StageAPairOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT outcome_json FROM stage_a_pair_outcomes ORDER BY task_id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StageAPairOutcome
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item StageAPairOutcome
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// ListRequests returns all persisted per-request metering records chronologically.
func (s *StageAStore) ListRequests(ctx context.Context) ([]StageARequestRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `
		SELECT request_id, attempt_id, logical_run_slot, phase, task_id, pair_id, is_retry,
		       status, model_id, route_id, upstream_provider_id, upstream_response_model,
		       finish_reason, failure_class, prompt_tokens, completion_tokens,
		       cache_read_tokens, cache_write_tokens, cache_inclusive_in_prompt,
		       reasoning_tokens, extra_tokens, total_tokens, positive_total_discrepancy, wire_usage_evidence_json,
		       usage_confirmed, unconfirmed_locked,
		       execution_validity, tool_execution_validity, identity_validity,
		       usage_quality, billing_quality, statistical_eligibility,
		       hard_gate_blocked, hard_gate_reason,
		       sub2api_billing_record_id, sub2api_actual_cost_usd, catalog_estimate_usd,
		       wall_duration_ms, excluded_upstream_wait_ms, effective_time_ms,
		       started_at_utc, finished_at_utc
		FROM stage_a_requests ORDER BY started_at_utc ASC, request_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []StageARequestRecord
	for rows.Next() {
		var (
			r                                    StageARequestRecord
			phaseStr, statusStr, failStr         string
			execValStr, toolValStr, idValStr     string
			usageQualStr, billQualStr, eligStr   string
			isRetry, cacheInc, posDisc           int
			uConf, uLock, hardBlocked            int
			pTok, cTok, crTok, cwTok, rTok, tTok sql.NullInt64
			evJSON                               string
			actUSD, catUSD                       sql.NullFloat64
			effMS                                sql.NullInt64
		)
		if err := rows.Scan(
			&r.RequestID, &r.AttemptID, &r.LogicalRunSlot, &phaseStr, &r.TaskID, &r.PairID, &isRetry,
			&statusStr, &r.ModelID, &r.RouteID, &r.UpstreamProviderID, &r.UpstreamResponseModel,
			&r.FinishReason, &failStr, &pTok, &cTok,
			&crTok, &cwTok, &cacheInc,
			&rTok, &r.ExtraTokens, &tTok, &posDisc, &evJSON, &uConf, &uLock,
			&execValStr, &toolValStr, &idValStr,
			&usageQualStr, &billQualStr, &eligStr,
			&hardBlocked, &r.HardGateReason,
			&r.Sub2APIBillingRecordID, &actUSD, &catUSD,
			&r.WallDurationMS, &r.ExcludedUpstreamWaitMS, &effMS,
			&r.StartedAtUTC, &r.FinishedAtUTC,
		); err != nil {
			return nil, err
		}
		r.Phase = StageAPhase(phaseStr)
		r.Status = StageARequestStatus(statusStr)
		r.FailureClass = StageAFailureClass(failStr)
		r.ExecutionValidity = ExecutionValidity(execValStr)
		r.ToolExecutionValidity = ToolExecutionValidity(toolValStr)
		r.IdentityValidity = ExperimentIdentityValidity(idValStr)
		r.UsageQuality = UsageQuality(usageQualStr)
		r.BillingQuality = BillingQuality(billQualStr)
		r.StatisticalEligibility = StatisticalEligibility(eligStr)
		r.HardGateBlocked = hardBlocked == 1
		r.IsRetry = isRetry == 1
		r.CacheInclusiveInPrompt = cacheInc == 1
		r.PositiveTotalDiscrepancy = posDisc == 1
		if strings.TrimSpace(evJSON) != "" {
			var ev StageAWireUsageEvidence
			if err := json.Unmarshal([]byte(evJSON), &ev); err != nil {
				return nil, fmt.Errorf("decode request wire usage evidence: %w", err)
			}
			r.WireUsageEvidence = &ev
		}
		r.UsageConfirmed = uConf == 1
		r.UnconfirmedLocked = uLock == 1
		r.PromptTokens = nullIntToPtr(pTok)
		r.CompletionTokens = nullIntToPtr(cTok)
		r.CacheReadTokens = nullIntToPtr(crTok)
		r.CacheWriteTokens = nullIntToPtr(cwTok)
		r.ReasoningTokens = nullIntToPtr(rTok)
		r.TotalTokens = nullIntToPtr(tTok)
		r.Sub2APIActualCostUSD = nullFloatToPtr(actUSD)
		r.CatalogEstimateUSD = nullFloatToPtr(catUSD)
		r.EffectiveTimeMS = nullIntToPtr(effMS)
		out = append(out, r)
	}
	return out, nil
}

func (s *StageAStore) computeAttemptStatisticalEligibilityLocked(
	ctx context.Context,
	q queryRower,
	attemptID string,
	outcomeRecorded bool,
	verifierInfraFailed bool,
) (StatisticalEligibility, error) {
	if verifierInfraFailed {
		return StatExcludedExecutionInvalid, nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT status, usage_confirmed, unconfirmed_locked, positive_total_discrepancy,
		       cache_read_tokens, cache_write_tokens, reasoning_tokens,
		       execution_validity, tool_execution_validity, identity_validity, hard_gate_blocked
		FROM stage_a_requests WHERE attempt_id = ?
	`, attemptID)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()

	var (
		hasExecInvalid      bool
		hasIdentityInvalid  bool
		hasUsageUnconfirmed bool
		hasDisclosure       bool
	)
	for rows.Next() {
		var (
			statusStr, execStr, toolStr, idStr string
			uConf, uLock, posDisc, hardBlocked int
			crTok, cwTok, rTok                 sql.NullInt64
		)
		if err := rows.Scan(&statusStr, &uConf, &uLock, &posDisc, &crTok, &cwTok, &rTok, &execStr, &toolStr, &idStr, &hardBlocked); err != nil {
			return "", err
		}
		if hardBlocked == 1 ||
			(execStr != "" && ExecutionValidity(execStr) != ExecutionValid) ||
			ToolExecutionValidity(toolStr) == ToolExecutionMalformedCall ||
			ToolExecutionValidity(toolStr) == ToolExecutionPermissionDenied {
			hasExecInvalid = true
		}
		if idStr != "" && ExperimentIdentityValidity(idStr) != IdentityValid {
			hasIdentityInvalid = true
		}
		if uConf != 1 || uLock == 1 {
			hasUsageUnconfirmed = true
		}
		if posDisc == 1 || (!crTok.Valid && !cwTok.Valid) || !rTok.Valid {
			hasDisclosure = true
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch {
	case hasExecInvalid:
		return StatExcludedExecutionInvalid, nil
	case hasIdentityInvalid:
		return StatExcludedIdentityInvalid, nil
	case hasUsageUnconfirmed:
		return StatExcludedUsageUnconfirmed, nil
	case !outcomeRecorded:
		return StatExcludedOutcomeMissing, nil
	case hasDisclosure:
		return StatEligibleWithDisclosure, nil
	default:
		return StatEligible, nil
	}
}

func computeReconciledRequestStatisticalEligibility(
	execStr, toolStr, idStr string,
	hardBlocked bool,
	positiveDiscrepancy, cacheUnknown, reasoningUnknown bool,
	outcomeRecorded bool,
) StatisticalEligibility {
	if hardBlocked ||
		(execStr != "" && ExecutionValidity(execStr) != ExecutionValid) ||
		ToolExecutionValidity(toolStr) == ToolExecutionMalformedCall ||
		ToolExecutionValidity(toolStr) == ToolExecutionPermissionDenied {
		return StatExcludedExecutionInvalid
	}
	if idStr != "" && ExperimentIdentityValidity(idStr) != IdentityValid {
		return StatExcludedIdentityInvalid
	}
	if !outcomeRecorded {
		return StatExcludedOutcomeMissing
	}
	if positiveDiscrepancy || cacheUnknown || reasoningUnknown {
		return StatEligibleWithDisclosure
	}
	return StatEligible
}

func statisticalEligibilitySeverity(e StatisticalEligibility) int {
	switch e {
	case StatExcludedExecutionInvalid:
		return 6
	case StatExcludedIdentityInvalid:
		return 5
	case StatExcludedUsageUnconfirmed:
		return 4
	case StatExcludedOutcomeMissing:
		return 3
	case StatEligibleWithDisclosure:
		return 2
	case StatEligible:
		return 1
	default:
		return 3 // fail-closed: unknown/empty treated as outcome-missing exclusion
	}
}

// combinePairedStatisticalEligibility computes paired Stage A statistical eligibility from BOTH
// baseline and treatment arms so a pair with a nil/infra-failed baseline verdict or excluded arm
// can NEVER be marked ELIGIBLE.
func combinePairedStatisticalEligibility(
	baseElig, treatElig StatisticalEligibility,
	basePassed, treatPassed *bool,
) StatisticalEligibility {
	if baseElig == "" {
		baseElig = StatExcludedOutcomeMissing
	}
	if treatElig == "" {
		treatElig = StatExcludedOutcomeMissing
	}
	worst := treatElig
	if statisticalEligibilitySeverity(baseElig) > statisticalEligibilitySeverity(worst) {
		worst = baseElig
	}
	if basePassed == nil || treatPassed == nil {
		if statisticalEligibilitySeverity(worst) < statisticalEligibilitySeverity(StatExcludedOutcomeMissing) {
			return StatExcludedOutcomeMissing
		}
	}
	return worst
}

func (s *StageAStore) recomputePairOutcomesForAttemptLocked(ctx context.Context, tx *sql.Tx, attemptID string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT pair_id, baseline_attempt_id, treatment_attempt_id, outcome_json
		FROM stage_a_pair_outcomes
		WHERE baseline_attempt_id = ? OR treatment_attempt_id = ?
	`, attemptID, attemptID)
	if err != nil {
		return err
	}
	type pairRow struct {
		pairID, baseAttemptID, treatAttemptID, outcomeJSON string
	}
	var pairs []pairRow
	for rows.Next() {
		var r pairRow
		if err := rows.Scan(&r.pairID, &r.baseAttemptID, &r.treatAttemptID, &r.outcomeJSON); err != nil {
			_ = rows.Close()
			return err
		}
		pairs = append(pairs, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, pr := range pairs {
		var outcome StageAPairOutcome
		if err := json.Unmarshal([]byte(pr.outcomeJSON), &outcome); err != nil {
			return err
		}
		var baseEligStr, treatEligStr string
		if pr.baseAttemptID != "" {
			if err := tx.QueryRowContext(ctx, `SELECT statistical_eligibility FROM stage_a_attempts WHERE attempt_id = ?`, pr.baseAttemptID).Scan(&baseEligStr); err != nil {
				return err
			}
		}
		if pr.treatAttemptID != "" {
			if err := tx.QueryRowContext(ctx, `SELECT statistical_eligibility FROM stage_a_attempts WHERE attempt_id = ?`, pr.treatAttemptID).Scan(&treatEligStr); err != nil {
				return err
			}
		}
		baseAcc, err := s.computeAccountingSummaryLocked(ctx, tx, "baseline:"+outcome.TaskID)
		if err != nil {
			return err
		}
		treatAcc, err := s.computeAccountingSummaryLocked(ctx, tx, "exploration:"+outcome.TaskID)
		if err != nil {
			return err
		}
		outcome.BaselineAccounting = baseAcc
		outcome.TreatmentAccounting = treatAcc
		if outcome.EmpiricalOutcomeRecord != nil {
			if treatAcc.TotalTokens != nil {
				outcome.EmpiricalOutcomeRecord.TotalTokens = *treatAcc.TotalTokens
			}
			if treatAcc.ActualCostUSD != nil && treatAcc.ActualCostUSDStatus == "known_sub2api" {
				outcome.EmpiricalOutcomeRecord.ActualCostUSD = *treatAcc.ActualCostUSD
				outcome.EmpiricalOutcomeRecord.CostKnown = true
			}
		}
		outcome.StatisticalEligibility = combinePairedStatisticalEligibility(
			StatisticalEligibility(strings.TrimSpace(baseEligStr)),
			StatisticalEligibility(strings.TrimSpace(treatEligStr)),
			outcome.BaselinePassed,
			outcome.TreatmentPassed,
		)
		updatedJSON, err := json.Marshal(outcome)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE stage_a_pair_outcomes SET outcome_json = ? WHERE pair_id = ?`, string(updatedJSON), pr.pairID); err != nil {
			return err
		}
	}
	return nil
}

func (s *StageAStore) loadAttemptLocked(ctx context.Context, q queryRower, attemptID string) (StageAAttemptRecord, error) {
	var (
		r                                         StageAAttemptRecord
		phaseStr, armStr, failStr, stStr, eligStr string
		isRec, inITT, hasUnconf                   int
		vpNull, viNull                            sql.NullInt64
		launchJSON, sealHex, receiptJSON          string
		hsHint, hsPlacebo, hsDelta, effMS         sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT attempt_id, phase, task_id, pair_id, assigned_arm, propensity,
		       logical_run_slot, attempt_number, is_recovery, original_attempt_id,
		       failure_class, original_request_id, recovery_reason,
		       status, statistical_eligibility, included_in_itt, has_unconfirmed_accounting, session_id,
		       verifier_passed, verifier_infra_failed, launch_record_json, launch_seal_hex, arm_receipt_json,
		       handshake_hint_tokens, handshake_placebo_tokens, handshake_delta_tokens,
		       wall_duration_ms, excluded_upstream_wait_ms, effective_time_ms,
		       started_at_utc, finished_at_utc
		FROM stage_a_attempts WHERE attempt_id = ?
	`, attemptID).Scan(
		&r.AttemptID, &phaseStr, &r.TaskID, &r.PairID, &armStr, &r.Propensity,
		&r.LogicalRunSlot, &r.AttemptNumber, &isRec, &r.OriginalAttemptID,
		&failStr, &r.OriginalRequestID, &r.RecoveryReason,
		&stStr, &eligStr, &inITT, &hasUnconf, &r.SessionID,
		&vpNull, &viNull, &launchJSON, &sealHex, &receiptJSON,
		&hsHint, &hsPlacebo, &hsDelta,
		&r.WallDurationMS, &r.ExcludedUpstreamWaitMS, &effMS,
		&r.StartedAtUTC, &r.FinishedAtUTC,
	)
	if err != nil {
		return StageAAttemptRecord{}, err
	}
	r.Phase = StageAPhase(phaseStr)
	r.AssignedArm = ExplorationArm(armStr)
	r.FailureClass = StageAFailureClass(failStr)
	r.Status = StageAAttemptStatus(stStr)
	r.StatisticalEligibility = StatisticalEligibility(eligStr)
	r.IsRecovery = isRec == 1
	r.IncludedInITT = inITT == 1
	r.HasUnconfirmedAccounting = hasUnconf == 1
	if vpNull.Valid {
		v := vpNull.Int64 == 1
		r.VerifierPassed = &v
	}
	if viNull.Valid {
		v := viNull.Int64 == 1
		r.VerifierInfraFailed = &v
	}
	if launchJSON != "" && sealHex != "" {
		if launch, decErr := decodeSealedLaunchRecord(launchJSON, sealHex); decErr == nil {
			r.LaunchRecord = &launch
		}
	}
	if receiptJSON != "" {
		var rec EmpiricalArmReceipt
		if err := json.Unmarshal([]byte(receiptJSON), &rec); err == nil {
			r.ArmReceipt = &rec
		}
	}
	if hsHint.Valid {
		v := int(hsHint.Int64)
		r.HandshakePromptHintTok = &v
	}
	if hsPlacebo.Valid {
		v := int(hsPlacebo.Int64)
		r.HandshakePromptPlacebo = &v
	}
	if hsDelta.Valid {
		v := int(hsDelta.Int64)
		r.HandshakeDeltaTokens = &v
	}
	r.EffectiveTimeMS = nullIntToPtr(effMS)
	return r, nil
}

func encodeSealedLaunchRecord(launch TrustedTaskLaunchRecord) (string, string, error) {
	raw, err := json.Marshal(launch)
	if err != nil {
		return "", "", err
	}
	return string(raw), hex.EncodeToString(launch.launchSeal[:]), nil
}

func decodeSealedLaunchRecord(launchJSON, sealHex string) (TrustedTaskLaunchRecord, error) {
	var launch TrustedTaskLaunchRecord
	if err := json.Unmarshal([]byte(launchJSON), &launch); err != nil {
		return TrustedTaskLaunchRecord{}, err
	}
	sealBytes, err := hex.DecodeString(sealHex)
	if err != nil || len(sealBytes) != 32 {
		return TrustedTaskLaunchRecord{}, errors.New("invalid launch seal hex")
	}
	copy(launch.launchSeal[:], sealBytes)
	return launch, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func boolPtrToNullInt(b *bool) sql.NullInt64 {
	if b == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(boolToInt(*b)), Valid: true}
}

func int64PtrToNullInt(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

func float64PtrToNullFloat(v *float64) sql.NullFloat64 {
	if v == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *v, Valid: true}
}

func nullIntToPtr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

func nullFloatToPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	x := v.Float64
	return &x
}

func computeEffectiveTimeNullInt(wallMS, excludedMS int64, known bool) sql.NullInt64 {
	if !known || wallMS < 0 || excludedMS < 0 || excludedMS > wallMS {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: wallMS - excludedMS, Valid: true}
}

// ComputeStageASHA256Digest is a helper for callers to compute 64-hex SHA-256 digests of frozen
// prompt templates, placebo templates, tokenizer configs, or precedent libraries.
func ComputeStageASHA256Digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func stageATemplateIdentity(t StageATemplateBinding) string {
	return fmt.Sprintf("%d:%s:%s:%s", t.Revision, t.PromptTemplateSHA256, t.PlaceboTemplateSHA256, t.TokenizerSHA256)
}

func verifyStageAHandshakeReceipts(ctx context.Context, q queryRower, attempt string, spec StageAPreregistrationSpec, hint, placebo int) error {
	rows, err := q.QueryContext(ctx, `SELECT prompt_tokens FROM stage_a_requests
		WHERE attempt_id=? AND metered=1 AND forwarded=1 AND status='succeeded' AND usage_confirmed=1 AND unconfirmed_locked=0
		AND total_tokens IS NOT NULL AND model_id=? AND route_id=? ORDER BY rowid`, attempt, spec.ModelID, spec.RouteID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return err
		}
		got = append(got, n)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !slices.Equal(got, []int{hint, placebo}) {
		return fmt.Errorf("%w: handshake requires two matching settled hint/placebo request receipts", ErrStageATemplatesNotFrozen)
	}
	return nil
}

func stageAHandshakeDelta(ctx context.Context, q queryRower, spec StageAPreregistrationSpec) (int, error) {
	var id string
	var hint, placebo, delta int
	err := q.QueryRowContext(ctx, `SELECT attempt_id,handshake_hint_tokens,handshake_placebo_tokens,handshake_delta_tokens FROM stage_a_attempts
		WHERE phase='handshake' AND status='completed' AND handshake_template_binding=? ORDER BY rowid DESC LIMIT 1`, stageATemplateIdentity(spec.ActiveTemplates)).Scan(&id, &hint, &placebo, &delta)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrStageATemplatesNotFrozen
	}
	if err != nil {
		return 0, err
	}
	if hint <= 0 || placebo <= 0 || max(hint, placebo)-min(hint, placebo) != delta {
		return 0, ErrStageAPreregistrationTampered
	}
	return delta, verifyStageAHandshakeReceipts(ctx, q, id, spec, hint, placebo)
}

func verifyStageAFailedRequest(ctx context.Context, q queryRower, attemptID, requestID string, class StageAFailureClass) error {
	var status, observedClass string
	var forwarded, metered int
	err := q.QueryRowContext(ctx, `SELECT status,failure_class,forwarded,metered FROM stage_a_requests WHERE attempt_id=? AND request_id=?`, attemptID, requestID).Scan(&status, &observedClass, &forwarded, &metered)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil || observedClass != string(class) || (status != "failed" && status != "unconfirmed") ||
		(class != StageAFailureProcessInterrupted && metered != 1) ||
		(forwarded != 1 && class != StageAFailureEnvSetup && class != StageAFailureProcessInterrupted) {
		return fmt.Errorf("%w: recovery requires a matching durable failed request from the original attempt", ErrStageAPreregistrationInvalid)
	}
	return nil
}

func stageAVerifierSettlement(launch TrustedTaskLaunchRecord) (StageAAttemptStatus, StageAFailureClass) {
	if launch.VerifierInfraFailed {
		return StageAAttemptInfraFailed, StageAFailureVerifierInfra
	}
	if !launch.VerifierPassed {
		return StageAAttemptCompleted, StageAFailureVerifierFailed
	}
	return StageAAttemptCompleted, ""
}

// StageARouteID is the route digest Core pins in its request envelopes. It does not
// attest to remote checkpoint weights or routing inside the approved gateway.
func StageARouteID(m config.ResolvedModel) string {
	raw, _ := json.Marshal([5]string{string(m.Ref), m.ModelID, m.Package, m.BaseURL, m.Endpoint})
	return config.Digest(raw)
}

// LaunchAuthorizedStageAEpisode consumes a durable A.1 or A.2 reservation. The store
// supplies the model client, metering, and execution limits; callers cannot replace them.
func (s *StageAStore) LaunchAuthorizedStageAEpisode(ctx context.Context, auth *StageAOwnerAuthorization, attemptID string, opts DevEpisodeLaunchOptions) (TrustedTaskLaunchRecord, error) {
	if opts.ProviderFactory != nil || opts.ArmProviderFactory != nil || opts.ProductionACIEnabled || opts.AgentOptions == nil {
		return TrustedTaskLaunchRecord{}, ErrStageAPreregistrationInvalid
	}
	run := *opts.AgentOptions
	if run.StepObserver != nil || run.ExperimentalACI != nil || run.Review != nil || run.Delegation != "" || run.EvalEnabled || run.Effort != "" || run.Agent != "" {
		return TrustedTaskLaunchRecord{}, ErrStageAPreregistrationInvalid
	}
	cfg, model, err := resolveStageAModel(run.ModelRef)
	if err != nil {
		return TrustedTaskLaunchRecord{}, err
	}
	if stageAHasHardCap(run.Budget) || stageAHasHardCap(cfg.Effective().Execution.Budget) {
		return TrustedTaskLaunchRecord{}, ErrStageAUnauthorizedHardCap
	}
	att, err := s.claimStageADispatch(ctx, auth, attemptID, model, false)
	if err != nil {
		return TrustedTaskLaunchRecord{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, StageATaskTimeoutSeconds*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if run.Deadline != nil && run.Deadline.Before(deadline) {
		deadline = *run.Deadline
	}
	run.Deadline, run.MaxSteps = &deadline, StageAMaxSteps
	run.Cognition = runtime.CognitionDisabled
	run.Retry = &config.Retry{Disabled: true}
	opts.TaskID, opts.PairID, opts.StratumKey = att.TaskID, att.PairID, att.StratumKey
	opts.BaselineControl = att.Phase == StageAPhaseBaselineA1
	if opts.BaselineControl {
		opts.ExperimentalACIEnabled = false
		opts.ExplorationPipelineConfig = nil
		opts.EligibleStepIndex = 0
		opts.FrozenPrecedentIDs = nil
	}
	opts.AgentOptions, opts.stageAAttemptID = &run, attemptID
	meter := &stageAProvider{
		store:       s,
		attemptID:   attemptID,
		pairID:      att.PairID,
		expectedArm: string(att.AssignedArm),
		model:       model,
		retry:       att.IsRecovery,
		auth:        auth,
	}
	opts.ArmProviderFactory = meter.bindWithArm
	launch, _, err := s.ledger.LaunchAndRegisterDevEpisode(ctx, opts)
	if err != nil {
		return TrustedTaskLaunchRecord{}, meter.settleInfra(ctx, err)
	}
	return launch, nil
}

func resolveStageAModel(ref config.ModelRef) (*config.Config, config.ResolvedModel, error) {
	cfg, err := config.Load("")
	if err != nil {
		return nil, config.ResolvedModel{}, err
	}
	m, err := cfg.Resolve(ref)
	return cfg, m, err
}

func stageAHasHardCap(b *config.Budget) bool {
	return b != nil && (b.MaxModelRequests != 0 || b.TokenBudget != 0 || b.CostLimitUSD != 0)
}

func (s *StageAStore) claimStageADispatch(ctx context.Context, auth *StageAOwnerAuthorization, id string, model config.ResolvedModel, handshake bool) (StageARunPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if err := VerifyStageAOwnerAuthorization(auth, s.spec, now); err != nil {
		return StageARunPlan{}, err
	}
	if model.ModelID != StageAModelDeepSeekV41Flash || model.ModelID != s.spec.ModelID || StageARouteID(model) != s.spec.RouteID || model.Package != config.PackageOpenAICompatible {
		return StageARunPlan{}, ErrStageANoValidAuthorization
	}
	tx, err := beginImmediateTx(ctx, s.db)
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("begin dispatch claim", err)
	}
	defer tx.Rollback()
	if err := s.checkOperationalLocked(ctx, tx); err != nil {
		return StageARunPlan{}, err
	}
	var phase, task, pair, arm, status, authID, prereg, template string
	var claimed, retry int
	err = tx.QueryRowContext(ctx, `SELECT phase,task_id,pair_id,assigned_arm,status,authorization_id,attempt_prereg_sha256,dispatch_claimed,is_recovery,handshake_template_binding FROM stage_a_attempts WHERE attempt_id=?`, id).Scan(&phase, &task, &pair, &arm, &status, &authID, &prereg, &claimed, &retry, &template)
	if errors.Is(err, sql.ErrNoRows) {
		return StageARunPlan{}, ErrStageAPreregistrationInvalid
	}
	if err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("read dispatch reservation", err)
	}
	if authID != auth.AuthorizationID || prereg != s.spec.PreregistrationSHA256 {
		return StageARunPlan{}, ErrStageANoValidAuthorization
	}
	if claimed != 0 || status != string(StageAAttemptInFlight) {
		return StageARunPlan{}, ErrStageAAttemptAlreadySettled
	}
	plan := StageARunPlan{AttemptID: id, Phase: StageAPhase(phase), TaskID: task, PairID: pair, AssignedArm: ExplorationArm(arm), IsRecovery: retry == 1}
	if handshake {
		if plan.Phase != StageAPhaseHandshake || s.spec.TemplatesFrozen || template != stageATemplateIdentity(s.spec.ActiveTemplates) {
			return StageARunPlan{}, ErrStageAPreregistrationTampered
		}
	} else {
		if !s.spec.TemplatesFrozen {
			return StageARunPlan{}, ErrStageATemplatesNotFrozen
		}
		pt, err := s.findPreregisteredTaskLocked(task)
		if err != nil {
			return StageARunPlan{}, err
		}
		if pt.PairID != pair {
			return StageARunPlan{}, ErrStageAPreregistrationTampered
		}
		plan.StratumKey = pt.StratumKey
		switch plan.Phase {
		case StageAPhaseBaselineA1:
			if arm != string(ArmNoMemoryControl) {
				return StageARunPlan{}, ErrStageAArmMutationForbidden
			}
		case StageAPhaseExploreA2:
			if arm != string(pt.AssignedExplorationArm) {
				return StageARunPlan{}, ErrStageAArmMutationForbidden
			}
			var gate string
			var passes int
			if err := tx.QueryRowContext(ctx, `SELECT gate_status,gate_pass_count FROM stage_a_meta WHERE id=1`).Scan(&gate, &passes); err != nil {
				return StageARunPlan{}, s.latchPersistenceHaltLocked("read A.2 gate at dispatch", err)
			}
			dec, err := s.computeBaselineGateLocked(ctx, tx, now)
			if err != nil {
				return StageARunPlan{}, err
			}
			if !dec.AllowStageA2 || gate != string(dec.Status) || passes != dec.PassedCount {
				return StageARunPlan{}, ErrStageABaselineGateBlocked
			}
			if _, _, _, err := s.loadSettledBaselineLocked(ctx, tx, task); err != nil {
				return StageARunPlan{}, err
			}
		default:
			return StageARunPlan{}, ErrStageAPreregistrationInvalid
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE stage_a_attempts SET dispatch_claimed=1 WHERE attempt_id=?`, id); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("claim Stage A dispatch", err)
	}
	if err := tx.Commit(); err != nil {
		return StageARunPlan{}, s.latchPersistenceHaltLocked("commit Stage A dispatch claim", err)
	}
	return plan, nil
}

// ExecuteStageAHandshake sends the exact preregistered hint and placebo texts through
// the approved route and commits the two observed prompt counters, in that order.
func (s *StageAStore) ExecuteStageAHandshake(ctx context.Context, auth *StageAOwnerAuthorization, attemptID string, ref config.ModelRef, hint, placebo string) (int, error) {
	tpl := s.Spec().ActiveTemplates
	if hint == "" || placebo == "" || ComputeStageASHA256Digest([]byte(hint)) != tpl.PromptTemplateSHA256 || ComputeStageASHA256Digest([]byte(placebo)) != tpl.PlaceboTemplateSHA256 {
		return 0, ErrStageAPreregistrationTampered
	}
	_, model, err := resolveStageAModel(ref)
	if err != nil {
		return 0, err
	}
	att, err := s.claimStageADispatch(ctx, auth, attemptID, model, true)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, StageATaskTimeoutSeconds*time.Second)
	defer cancel()
	started := time.Now()
	meter := &stageAProvider{
		store:          s,
		attemptID:      attemptID,
		pairID:         att.PairID,
		observedPairID: att.PairID,
		expectedArm:    string(att.AssignedArm),
		observedArm:    string(att.AssignedArm),
		model:          model,
		retry:          att.IsRecovery,
		auth:           auth,
	}
	if _, err := meter.bind(model); err != nil {
		return 0, err
	}
	var counts [2]int
	for i, text := range []string{hint, placebo} {
		resp, err := meter.Complete(ctx, protocol.ProviderRequest{Messages: []protocol.Message{{Role: "user", Content: text}}, MaxTokens: 1})
		if err != nil {
			return 0, meter.settleInfra(ctx, err)
		}
		counts[i] = int(resp.Usage.PromptTokens)
	}
	return s.CommitHandshakeRun(ctx, attemptID, counts[0], counts[1], time.Since(started).Milliseconds(), 0, false, time.Now())
}

// stageAProvider records each Core provider call before forwarding and settles using
// the counters Core exposes. Unknown usage locks further dispatch, including retries.
type stageAProvider struct {
	store          *StageAStore
	upstream       protocol.Provider
	attemptID      string
	pairID         string
	observedPairID string
	expectedArm    string
	observedArm    string
	model          config.ResolvedModel
	auth           *StageAOwnerAuthorization
	retry          bool
	failedID       string
	failure        StageAFailureClass
}

type stageARequestIDKey struct{}

type stageATransport struct {
	store           *StageAStore
	routeID         string
	expectedModelID string
}

func (t stageATransport) RoundTrip(req *http.Request) (*http.Response, error) {
	id, _ := req.Context().Value(stageARequestIDKey{}).(string)
	corr, _ := req.Context().Value(stageACorrelationKey{}).(*stageARoundTripCorrelation)
	if id == "" || corr == nil {
		return nil, ErrStageANoValidAuthorization
	}
	if err := corr.beginRoundTrip(id, t.routeID, t.expectedModelID); err != nil {
		return nil, err
	}
	if err := t.store.markRequestForwarded(req.Context(), id, true); err != nil {
		return nil, err
	}
	req = req.Clone(req.Context())
	req.Header.Set("X-Request-ID", id)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && resp != nil {
		corr.recordHTTPStatus(resp.StatusCode)
	}
	return resp, err
}

func (p *stageAProvider) bindWithArm(m config.ResolvedModel, preAssign PreRegisteredArmAssignment) (protocol.Provider, error) {
	p.observedArm = string(preAssign.AssignedArm)
	p.observedPairID = preAssign.PairID
	return p.bind(m)
}

func (p *stageAProvider) bind(m config.ResolvedModel) (protocol.Provider, error) {
	if StageARouteID(m) != StageARouteID(p.model) || m.APIKeyRef != p.model.APIKeyRef || m.ReasoningFormat != p.model.ReasoningFormat || m.ReasoningEcho != p.model.ReasoningEcho {
		return nil, ErrStageANoValidAuthorization
	}
	endpoint := strings.TrimSpace(m.Endpoint)
	if endpoint == "" {
		endpoint = strings.TrimRight(strings.TrimSpace(m.BaseURL), "/") + "/chat/completions"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return nil, ErrStageANoValidAuthorization
	}
	p.upstream, err = provider.FromModel(m, provider.Options{HTTPClient: &http.Client{
		Transport: stageATransport{
			store:           p.store,
			routeID:         StageARouteID(p.model),
			expectedModelID: p.model.ModelID,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (p *stageAProvider) Model() string { return p.model.ModelID }
func (p *stageAProvider) EffortEncoding(level string) string {
	if enc, ok := p.upstream.(protocol.EffortEncoder); ok {
		return enc.EffortEncoding(level)
	}
	return ""
}
func (p *stageAProvider) MinimumOutputForEffort(level string) (int, bool) {
	if planner, ok := p.upstream.(protocol.EffortOutputPlanner); ok {
		return planner.MinimumOutputForEffort(level)
	}
	return 0, false
}
func (p *stageAProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ProviderResponse{}, err
	}
	started := time.Now()
	if err := VerifyStageAOwnerAuthorization(p.auth, p.store.Spec(), started); err != nil {
		return protocol.ProviderResponse{}, err
	}
	id := mintAttemptID(p.attemptID + "-request")
	if err := p.store.RecordRequestStart(ctx, StageARequestStart{RequestID: id, AttemptID: p.attemptID, ModelID: p.model.ModelID, RouteID: StageARouteID(p.model), IsRetry: p.retry, CacheInclusiveInPrompt: true, StartedAt: started, metered: true}); err != nil {
		return protocol.ProviderResponse{}, err
	}
	routeID := StageARouteID(p.model)
	// Enforce independent reservation-vs-launcher arm & pair attestation BEFORE forwarding
	// upstream so an arm or pair mismatch (including missing launcher attestation) can NEVER
	// send a billable model request (SOL-P1-2).
	armMismatch := p.expectedArm != "" && p.observedArm != p.expectedArm
	pairMismatch := p.pairID != "" && p.observedPairID != p.pairID
	if armMismatch || pairMismatch {
		eval := EvaluateCanonicalProviderResponse(CanonicalProviderRequestContext{
			RequestID:              id,
			RouteID:                routeID,
			ExpectedModelID:        p.model.ModelID,
			PairID:                 p.pairID,
			ExpectedArm:            p.expectedArm,
			ObservedArm:            p.observedArm,
			CacheInclusiveInPrompt: true,
			OutcomeRecorded:        false,
		}, protocol.ProviderResponse{}, nil)
		if armMismatch && strings.TrimSpace(p.observedArm) == "" {
			eval.IdentityValidity = IdentityArmMismatch
			eval.HardGateBlocked = true
			eval.HardGateReason = "arm_mismatch"
			eval.StatisticalEligibility = StatExcludedIdentityInvalid
			eval.Detail = fmt.Sprintf("missing launcher arm attestation before dispatch: expected=%s", p.expectedArm)
		} else if pairMismatch && !armMismatch {
			eval.IdentityValidity = IdentityRequestCorrelationMismatch
			eval.HardGateBlocked = true
			eval.HardGateReason = "pair_mismatch"
			eval.StatisticalEligibility = StatExcludedIdentityInvalid
			eval.Detail = fmt.Sprintf("pair mismatch before dispatch: expected=%s observed=%s", p.pairID, p.observedPairID)
		}
		st := eval.ToStageASettlement(time.Since(started).Milliseconds())
		st.Status = StageARequestFailed
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := p.store.settleRequest(settleCtx, st, true); err != nil {
			return protocol.ProviderResponse{}, err
		}
		return protocol.ProviderResponse{}, fmt.Errorf("%w: %s (%s)", ErrStageAArmMutationForbidden, eval.HardGateReason, eval.Detail)
	}
	corr := newStageARoundTripCorrelation(id, routeID, p.model.ModelID)
	callCtx := context.WithValue(ctx, stageARequestIDKey{}, id)
	callCtx = context.WithValue(callCtx, stageACorrelationKey{}, corr)
	resp, callErr := p.upstream.Complete(callCtx, req)
	roundTrips, httpStatus := corr.snapshot()
	eval := EvaluateCanonicalProviderResponse(CanonicalProviderRequestContext{
		RequestID:              id,
		RouteID:                routeID,
		ExpectedModelID:        p.model.ModelID,
		PairID:                 p.pairID,
		ExpectedArm:            p.expectedArm,
		ObservedArm:            p.observedArm,
		HTTPStatus:             httpStatus,
		RoundTrips:             roundTrips,
		CacheInclusiveInPrompt: true,
		OutcomeRecorded:        false,
	}, resp, callErr)
	st := eval.ToStageASettlement(time.Since(started).Milliseconds())
	if callErr != nil {
		st.Status, st.FailureClass = StageARequestFailed, stageAProviderFailure(callErr)
	}
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := p.store.settleRequest(settleCtx, st, true); err != nil {
		return protocol.ProviderResponse{}, err
	}
	if callErr != nil {
		p.failedID, p.failure = id, st.FailureClass
		return protocol.ProviderResponse{}, callErr
	}
	if eval.HardGateBlocked {
		return protocol.ProviderResponse{}, fmt.Errorf("%w: hard-gate blocked (%s): %s", ErrStageAUnconfirmedAccountingLocked, eval.HardGateReason, eval.Detail)
	}
	if !st.UsageConfirmed {
		return protocol.ProviderResponse{}, ErrStageAUnconfirmedAccountingLocked
	}
	return resp, nil
}

func (p *stageAProvider) settleInfra(ctx context.Context, runErr error) error {
	if p.failedID == "" || !p.failure.IsRecoverableInfraFailure() {
		return runErr
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := p.store.FailAttemptInfra(ctx, p.attemptID, p.failure, p.failedID, "observed Core provider failure", 0, 0, false, time.Now())
	return errors.Join(runErr, err)
}

func stageAProviderFailure(err error) StageAFailureClass {
	var pe *protocol.ProviderError
	if errors.As(err, &pe) {
		switch {
		case pe.Status == 429:
			return StageAFailureRateLimit429
		case pe.Status >= 500 && pe.Status <= 599:
			return StageAFailureHTTP5xx
		case pe.Reason == protocol.ReasonStreamIncomplete:
			return StageAFailureSSETruncation
		case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			return StageAFailureEOF
		case errors.Is(err, syscall.ECONNRESET):
			return StageAFailureConnectionReset
		case pe.Reason == protocol.ReasonMalformedResponse && pe.Error() == "provider returned malformed tool-call delimiters as assistant text without structured tool_calls":
			return StageAFailureMalformedDSML
		}
	}
	return ""
}

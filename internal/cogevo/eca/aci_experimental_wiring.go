package eca

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// experimentalLiveExplorationState coordinates CORE-ACI-01 + CORE-ACI-02 single-run mid-session
// controlled exploration strictly inside LaunchAndRegisterDevEpisode when ExperimentalACIEnabled is
// explicitly set (dev_calibration only; ProductionACIEnabled stays permanently false).
type experimentalLiveExplorationState struct {
	mu sync.Mutex

	sessionID         string
	dbPath            string
	arm               ExplorationArm
	propensity        float64
	eligibleStepIndex int
	pipelineCfg       GroundedACIPipelineConfig

	evaluated          bool
	eligible           bool
	ineligibleReason   string
	committedStepIndex int64
	fenceEpoch         int64
	preDigest          string
	candidateID        string
	candidateVersion   string
	candidateSHA       string

	expectPayload bool
	hintID        string
	payloadSHA    string

	postStepCaptured      bool
	postStepVerified      bool
	deliveredRequestIndex int
	deliveredHintSeq      int64
	payloadDelivered      bool
}

func computeExperimentalExplorationHintID(sessionID string, arm ExplorationArm, stepIndex int, candidateSHA string, fenceEpoch int64) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "aci-exp-hint|%s|%s|%d|%s|%d", sessionID, arm, stepIndex, candidateSHA, fenceEpoch)
	return "aci_exp_" + hex.EncodeToString(h.Sum(nil))[:32]
}

func sessionExistsInSQLite(ctx context.Context, dbPath, sessionID string) bool {
	if strings.TrimSpace(dbPath) == "" || strings.TrimSpace(sessionID) == "" {
		return false
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return false
	}
	defer db.Close()
	if ctx == nil {
		ctx = context.Background()
	}
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id = ?)`, sessionID).Scan(&exists); err != nil {
		return false
	}
	return exists != 0
}

func (s *experimentalLiveExplorationState) proposeHint(ctx context.Context, ev runtime.StepBoundaryEvent) (*runtime.ExperimentalCognitiveHintProposal, error) {
	s.mu.Lock()
	if s.evaluated {
		s.mu.Unlock()
		return nil, nil
	}
	s.mu.Unlock()

	if ev.SessionID != s.sessionID {
		return nil, fmt.Errorf("%w: step observer session=%q mismatches launcher session=%q", ErrCalibrationSplitContamination, ev.SessionID, s.sessionID)
	}
	authRec, err := loadAuthoritativePublicSessionRecord(s.dbPath, s.sessionID)
	if err != nil {
		return nil, fmt.Errorf("%w: load committed evidence at step %d: %v", ErrCalibrationSplitContamination, ev.CommittedStepIndex, err)
	}
	steps, err := ConvertPublicSessionToACISteps(authRec, PublicEvidenceOptions{})
	if err != nil {
		return nil, fmt.Errorf("%w: convert committed evidence at step %d: %v", ErrCalibrationRecordInvalid, ev.CommittedStepIndex, err)
	}
	if len(steps) < s.eligibleStepIndex {
		return nil, nil
	}

	s.mu.Lock()
	if s.evaluated {
		s.mu.Unlock()
		return nil, nil
	}
	s.evaluated = true
	s.mu.Unlock()

	elig, _, ineligibleReason := evaluateEligibleStepOnAuthoritativeRecord(ctx, s.pipelineCfg, authRec, s.eligibleStepIndex)
	if ineligibleReason != "" {
		s.mu.Lock()
		s.ineligibleReason = ineligibleReason
		s.mu.Unlock()
		return nil, nil
	}
	if elig.candidate == nil {
		s.mu.Lock()
		s.ineligibleReason = "evaluated_candidate_nil"
		s.mu.Unlock()
		return nil, nil
	}

	payload, payloadSHA, err := BuildControlledExplorationPayload(s.arm, elig.candidate, s.eligibleStepIndex, elig.preDigest)
	if err != nil {
		return nil, err
	}

	switch s.arm {
	case ArmAutonomousPull:
		if payload != "" || payloadSHA != "" {
			return nil, fmt.Errorf("%w: control arm %q unexpectedly generated a non-empty payload", ErrCalibrationSplitContamination, s.arm)
		}
		s.mu.Lock()
		s.eligible = true
		s.committedStepIndex = ev.CommittedStepIndex
		s.fenceEpoch = ev.FenceEpoch
		s.preDigest = elig.preDigest
		s.candidateID = elig.candidate.CandidateID
		s.candidateVersion = elig.candidate.CandidateVersion
		s.candidateSHA = elig.candidateSHA
		s.expectPayload = false
		s.mu.Unlock()
		return nil, nil

	case ArmACIExplore:
		hintID := computeExperimentalExplorationHintID(s.sessionID, s.arm, s.eligibleStepIndex, elig.candidateSHA, ev.FenceEpoch)
		var (
			sameDBSources []string
			extSources    []runtime.CognitiveHintExternalSource
		)
		srcSID := strings.TrimSpace(elig.candidate.Locator.SessionID)
		if srcSID != "" && srcSID != s.sessionID && sessionExistsInSQLite(ctx, s.dbPath, srcSID) {
			sameDBSources = []string{srcSID}
		} else {
			extSources = []runtime.CognitiveHintExternalSource{{
				SourceRef:       "precedent:" + elig.candidate.Locator.Canonical(),
				DerivedFrom:     "sha256:" + elig.candidateSHA,
				SourceSessionID: srcSID,
			}}
		}
		s.mu.Lock()
		s.eligible = true
		s.committedStepIndex = ev.CommittedStepIndex
		s.fenceEpoch = ev.FenceEpoch
		s.preDigest = elig.preDigest
		s.candidateID = elig.candidate.CandidateID
		s.candidateVersion = elig.candidate.CandidateVersion
		s.candidateSHA = elig.candidateSHA
		s.expectPayload = true
		s.hintID = hintID
		s.payloadSHA = payloadSHA
		s.mu.Unlock()
		return &runtime.ExperimentalCognitiveHintProposal{
			HintID:             hintID,
			Content:            payload,
			ExpectedFenceEpoch: ev.FenceEpoch,
			SourceSessionIDs:   sameDBSources,
			ExternalSources:    extSources,
			ExecuteRepair:      false,
		}, nil

	case ArmTriggerMatchedPlacebo:
		// Strict placebo isolation: zero task/locator/candidate references allowed.
		if elig.candidate.Locator.SessionID != "" && strings.Contains(payload, elig.candidate.Locator.SessionID) {
			return nil, fmt.Errorf("%w: placebo payload leaked precedent session ID", ErrCalibrationSplitContamination)
		}
		if elig.candidate.CandidateID != "" && strings.Contains(payload, elig.candidate.CandidateID) {
			return nil, fmt.Errorf("%w: placebo payload leaked candidate ID", ErrCalibrationSplitContamination)
		}
		hintID := computeExperimentalExplorationHintID(s.sessionID, s.arm, s.eligibleStepIndex, elig.candidateSHA, ev.FenceEpoch)
		s.mu.Lock()
		s.eligible = true
		s.committedStepIndex = ev.CommittedStepIndex
		s.fenceEpoch = ev.FenceEpoch
		s.preDigest = elig.preDigest
		s.candidateID = elig.candidate.CandidateID
		s.candidateVersion = elig.candidate.CandidateVersion
		s.candidateSHA = elig.candidateSHA
		s.expectPayload = true
		s.hintID = hintID
		s.payloadSHA = payloadSHA
		s.mu.Unlock()
		return &runtime.ExperimentalCognitiveHintProposal{
			HintID:             hintID,
			Content:            payload,
			ExpectedFenceEpoch: ev.FenceEpoch,
			ExecuteRepair:      false,
		}, nil

	default:
		return nil, fmt.Errorf("%w: unsupported experimental exploration arm %q", ErrCalibrationSplitContamination, s.arm)
	}
}

func (s *experimentalLiveExplorationState) onRequestDelivered(dev runtime.ExperimentalRequestDeliveryEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.eligible || s.postStepCaptured || dev.Step <= s.committedStepIndex {
		return
	}
	s.postStepCaptured = true
	if dev.RequestIndex < 2 {
		s.postStepVerified = false
		return
	}
	if s.expectPayload {
		if dev.DeliveredHintSeq >= 0 &&
			dev.DeliveredHintID == s.hintID &&
			dev.DeliveredHintSHA256 == s.payloadSHA &&
			dev.HintCountInRequest == 1 {
			s.postStepVerified = true
			s.deliveredRequestIndex = dev.RequestIndex
			s.deliveredHintSeq = dev.DeliveredHintSeq
			s.payloadDelivered = true
		}
		return
	}
	// ArmAutonomousPull: must prove strict absence of any injected cognitive hint in the request.
	if dev.DeliveredHintSeq == -1 && dev.HintCountInRequest == 0 {
		s.postStepVerified = true
		s.deliveredRequestIndex = dev.RequestIndex
		s.deliveredHintSeq = -1
		s.payloadDelivered = false
	}
}

func (s *experimentalLiveExplorationState) finalizeReceipt(
	ctx context.Context,
	dbPath string,
	authRec *PublicSessionRecord,
) (*EmpiricalArmReceipt, error) {
	s.mu.Lock()
	eligible := s.eligible
	postVerified := s.postStepVerified
	arm := s.arm
	propensity := s.propensity
	stepIdx := s.eligibleStepIndex
	preDigest := s.preDigest
	candID := s.candidateID
	candVer := s.candidateVersion
	candSHA := s.candidateSHA
	expectPayload := s.expectPayload
	hintID := s.hintID
	payloadSHA := s.payloadSHA
	reqIdx := s.deliveredRequestIndex
	hintSeq := s.deliveredHintSeq
	payloadDelivered := s.payloadDelivered
	s.mu.Unlock()

	if !eligible {
		if err := verifyCommittedCognitiveHintInSQLite(ctx, dbPath, s.sessionID, arm, false, -1, "", ""); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if !postVerified {
		// Undelivered hint or episode ending before post-step provider request MUST NEVER forge a receipt.
		return nil, nil
	}
	if err := verifyCommittedCognitiveHintInSQLite(ctx, dbPath, s.sessionID, arm, expectPayload, hintSeq, hintID, payloadSHA); err != nil {
		return nil, err
	}
	steps, err := ConvertPublicSessionToACISteps(authRec, PublicEvidenceOptions{})
	if err != nil {
		return nil, fmt.Errorf("%w: verify post-run steps for receipt: %v", ErrCalibrationRecordInvalid, err)
	}
	if stepIdx < 1 || stepIdx > len(steps) {
		return nil, fmt.Errorf("%w: sealed stepIndex=%d out of post-run range [1..%d]", ErrCalibrationSplitContamination, stepIdx, len(steps))
	}
	if strings.TrimSpace(steps[stepIdx-1].EvidenceDigest) != preDigest {
		return nil, fmt.Errorf("%w: post-run step %d digest diverged from live pre-treatment state digest", ErrCalibrationSplitContamination, stepIdx)
	}
	receipt := &EmpiricalArmReceipt{
		EligibleStepIndex:          stepIdx,
		PreTreatmentStateDigest:    preDigest,
		CandidateID:                candID,
		CandidateVersion:           candVer,
		CandidateContentSHA256:     candSHA,
		AssignedArm:                arm,
		Propensity:                 propensity,
		ArmDispatched:              true,
		LiveEvaluatedBeforeRequest: true,
		DeliveredRequestIndex:      reqIdx,
		PayloadDelivered:           payloadDelivered,
		PostStepExecuted:           true,
	}
	if payloadDelivered {
		receipt.PayloadSHA256 = payloadSHA
	}
	if err := verifyEmpiricalArmReceiptValid(receipt); err != nil {
		return nil, err
	}
	return receipt, nil
}

func verifyCommittedCognitiveHintInSQLite(
	ctx context.Context,
	dbPath, sessionID string,
	arm ExplorationArm,
	expectDelivered bool,
	expectedSeq int64,
	expectedHintID string,
	expectedPayloadSHA string,
) error {
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return fmt.Errorf("%w: open db %q for cognitive hint verification: %v", ErrCalibrationSplitContamination, dbPath, err)
	}
	defer db.Close()
	if ctx == nil {
		ctx = context.Background()
	}

	rows, err := db.QueryContext(ctx, `
		SELECT seq, json FROM session_messages
		WHERE session_id = ? AND role = 'user' AND json_extract(json, '$.origin') = ?
		ORDER BY seq ASC`,
		sessionID, protocol.OriginCognitiveHint,
	)
	if err != nil {
		return fmt.Errorf("%w: query cognitive hint rows for %q: %v", ErrCalibrationSplitContamination, sessionID, err)
	}
	type hintRow struct {
		seq     int64
		content string
	}
	var found []hintRow
	for rows.Next() {
		var seq int64
		var raw string
		if scanErr := rows.Scan(&seq, &raw); scanErr != nil {
			rows.Close()
			return fmt.Errorf("%w: scan cognitive hint row: %v", ErrCalibrationSplitContamination, scanErr)
		}
		var msg protocol.Message
		if uErr := json.Unmarshal([]byte(raw), &msg); uErr != nil {
			rows.Close()
			return fmt.Errorf("%w: unmarshal cognitive hint row: %v", ErrCalibrationSplitContamination, uErr)
		}
		found = append(found, hintRow{seq: seq, content: msg.Content})
	}
	_ = rows.Close()

	if !expectDelivered {
		if len(found) != 0 {
			return fmt.Errorf("%w: arm %q must commit 0 cognitive_hint rows, found %d in %q", ErrCalibrationSplitContamination, arm, len(found), sessionID)
		}
		return nil
	}
	if len(found) != 1 {
		return fmt.Errorf("%w: arm %q expected strictly 1 committed cognitive_hint row in %q, found %d", ErrCalibrationSplitContamination, arm, sessionID, len(found))
	}
	if found[0].seq != expectedSeq {
		return fmt.Errorf("%w: arm %q cognitive_hint seq=%d mismatches delivered seq=%d", ErrCalibrationSplitContamination, arm, found[0].seq, expectedSeq)
	}
	if sha256Hex(found[0].content) != expectedPayloadSHA {
		return fmt.Errorf("%w: arm %q committed cognitive_hint content digest mismatches delivered payload digest", ErrCalibrationSplitContamination, arm)
	}
	targetRef := fmt.Sprintf("message:%s:%d", sessionID, expectedSeq)
	var idempCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM derived_origins
		WHERE session_id = ? AND kind = 'message' AND target_ref = ? AND source_kind = 'artifact' AND source_ref = ? AND lineage_complete = 1`,
		sessionID, targetRef, "hint:"+expectedHintID,
	).Scan(&idempCount); err != nil || idempCount != 1 {
		return fmt.Errorf("%w: missing atomic hint idempotency provenance edge for %s (count=%d err=%v)", ErrCalibrationSplitContamination, targetRef, idempCount, err)
	}
	var srcEdgeCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM derived_origins
		WHERE session_id = ? AND kind = 'message' AND target_ref = ?
		  AND ((source_kind = 'session') OR (source_kind = 'artifact' AND source_ref LIKE 'precedent:%'))
		  AND lineage_complete = 1`,
		sessionID, targetRef,
	).Scan(&srcEdgeCount); err != nil {
		return fmt.Errorf("%w: query hint source provenance edges for %s: %v", ErrCalibrationSplitContamination, targetRef, err)
	}
	switch arm {
	case ArmACIExplore:
		if srcEdgeCount < 1 {
			return fmt.Errorf("%w: ArmACIExplore hint %s missing committed precedent provenance edge in derived_origins", ErrCalibrationSplitContamination, targetRef)
		}
	case ArmTriggerMatchedPlacebo:
		if srcEdgeCount != 0 {
			return fmt.Errorf("%w: ArmTriggerMatchedPlacebo hint %s must carry 0 precedent/session provenance edges, found %d", ErrCalibrationSplitContamination, targetRef, srcEdgeCount)
		}
		if strings.Contains(found[0].content, "locator=") {
			return fmt.Errorf("%w: ArmTriggerMatchedPlacebo hint %s must never carry a locator token", ErrCalibrationSplitContamination, targetRef)
		}
	}
	return nil
}

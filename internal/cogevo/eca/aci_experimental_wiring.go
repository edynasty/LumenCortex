package eca

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/internal/session"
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
	committedStepIndex int64
	fenceEpoch         int64
	preDigest          string
	candidateID        string
	candidateVersion   string
	candidateSHA       string

	expectPayload bool
	hintID        string
	payloadSHA    string
	sources       []string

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
	if ineligibleReason != "" || elig.candidate == nil {
		return nil, nil
	}
	// An external world is valid for offline replay but cannot authorize intervention under
	// local fences. Apply the same resolvability criterion to all trigger-matched arms.
	world, ok := s.pipelineCfg.SnapshotWorld.(*SQLiteSnapshotWorld)
	loc := elig.candidate.Locator
	if !ok || world == nil || world.DBPath != s.dbPath || world.Immutable ||
		len(elig.sources) == 0 || !slices.Contains(elig.sources, loc.SessionID) ||
		loc.FirstSeq != 0 || loc.LastSeq != 0 || loc.Ordinal != 0 || loc.CallID != "" || !ev.ReadThreadAvailable {
		return nil, nil
	}
	store, err := session.OpenContext(ctx, filepath.Dir(s.dbPath))
	if err != nil {
		return nil, err
	}
	defer store.Close()
	for _, id := range elig.sources {
		if _, err := store.ReadFrozenPrecedent(ctx, s.sessionID, id); err != nil {
			return nil, nil
		}
	}
	if uint64(ev.FenceEpoch) != elig.fenceEpoch {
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
		s.sources = slices.Clone(elig.sources)
		s.expectPayload = false
		s.mu.Unlock()
		return nil, nil

	case ArmACIExplore:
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
		s.sources = slices.Clone(elig.sources)
		s.mu.Unlock()
		return &runtime.ExperimentalCognitiveHintProposal{
			HintID:             hintID,
			Content:            payload,
			ExpectedFenceEpoch: ev.FenceEpoch,
			SourceSessionIDs:   slices.Clone(elig.sources),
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
		s.sources = slices.Clone(elig.sources)
		s.mu.Unlock()
		return &runtime.ExperimentalCognitiveHintProposal{
			HintID:             hintID,
			Content:            payload,
			ExpectedFenceEpoch: ev.FenceEpoch,
			// The neutral text carries no locator, but its existence depends on eligibility.
			SourceSessionIDs: slices.Clone(elig.sources),
			ExecuteRepair:    false,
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
	sources := s.sources
	payloadDelivered := s.payloadDelivered
	s.mu.Unlock()

	if !eligible {
		if err := verifyCommittedCognitiveHintInSQLite(ctx, dbPath, s.sessionID, arm, false, -1, "", "", nil); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if !postVerified {
		// Undelivered hint or episode ending before post-step provider request MUST NEVER forge a receipt.
		return nil, nil
	}
	if err := verifyCommittedCognitiveHintInSQLite(ctx, dbPath, s.sessionID, arm, expectPayload, hintSeq, hintID, payloadSHA, sources); err != nil {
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
	expectedSources []string,
) error {
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return fmt.Errorf("%w: open db %q for cognitive hint verification: %v", ErrCalibrationSplitContamination, dbPath, err)
	}
	defer db.Close()
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT seq, json FROM session_messages
		WHERE session_id = ? AND json_extract(json, '$.origin') = ?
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
		if msg.Role != "user" {
			rows.Close()
			return fmt.Errorf("%w: committed cognitive hint has invalid role", ErrCalibrationSplitContamination)
		}
		found = append(found, hintRow{seq: seq, content: msg.Content})
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if !expectDelivered {
		if len(found) != 0 {
			return fmt.Errorf("%w: arm %q must commit 0 cognitive_hint rows, found %d in %q", ErrCalibrationSplitContamination, arm, len(found), sessionID)
		}
		// Autonomous pull has no hint row, but its eligibility still used these sources.
		for _, id := range expectedSources {
			var visible bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id = ?)
				AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind = 'session' AND scope_ref IN (?, ?))`, id, id, sessionID).Scan(&visible); err != nil {
				return err
			}
			if !visible {
				return fmt.Errorf("%w: eligibility source missing or withdrawn", ErrCalibrationSplitContamination)
			}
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
	if arm == ArmTriggerMatchedPlacebo && strings.Contains(found[0].content, "locator=") {
		return fmt.Errorf("%w: placebo hint carries a locator", ErrCalibrationSplitContamination)
	}
	if len(expectedSources) == 0 {
		return fmt.Errorf("%w: cognitive hint has no exact selected source closure", ErrCalibrationSplitContamination)
	}
	edges, err := tx.QueryContext(ctx, `SELECT source_kind, source_ref, lineage_complete,
		(EXISTS(SELECT 1 FROM source_fences WHERE scope_kind = 'session'
			AND (scope_ref = d.session_id OR (d.source_kind = 'session' AND scope_ref = d.source_ref)))
			OR (d.source_kind = 'session' AND NOT EXISTS(SELECT 1 FROM sessions WHERE id = d.source_ref)))
		FROM derived_origins d WHERE session_id = ? AND kind = 'message' AND target_ref = ?`, sessionID, targetRef)
	if err != nil {
		return err
	}
	defer edges.Close()
	want := make(map[string]bool, 1+len(expectedSources))
	want["artifact:hint:"+expectedHintID] = true
	for _, id := range expectedSources {
		want["session:"+id] = true
	}
	for edges.Next() {
		var kind, ref string
		var complete, fenced bool
		if err := edges.Scan(&kind, &ref, &complete, &fenced); err != nil {
			return err
		}
		key := kind + ":" + ref
		if !want[key] || !complete || fenced {
			return fmt.Errorf("%w: extra, incomplete, or withdrawn cognitive hint provenance", ErrCalibrationSplitContamination)
		}
		delete(want, key)
	}
	if err := edges.Err(); err != nil {
		return err
	}
	if len(want) != 0 {
		return fmt.Errorf("%w: committed cognitive hint is missing selected provenance", ErrCalibrationSplitContamination)
	}
	return nil
}

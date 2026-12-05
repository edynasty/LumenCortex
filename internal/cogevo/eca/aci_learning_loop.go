package eca

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// Learning loop errors (ACI-P3-02) enforce fail-closed experience formation from real Core SQLite
// sessions without ever fabricating schemas or promoting unverified/non-generalizable fixes.
var (
	ErrLearningUnverified              = errors.New("learning loop: session lacks committed authoritative VerificationRecord=passed")
	ErrLearningNoContrastiveEpisode    = errors.New("learning loop: session lacks causally closed Failure->Repair->Resolution contrastive episode")
	ErrLearningNonGeneralizableNoProbe = errors.New("learning loop: verified repair lacks a disambiguating read-only probe and is non-generalizable")
	ErrLearningInvalidSchema           = errors.New("learning loop: synthesized DiagnosticRepairSchema failed structural validation")
	ErrReplicationNotIndependent       = errors.New("learning loop: replication session must be distinct from origin session and lineage")
)

// FieldObservabilitySummary reports exact step-level observation counts for one ACIStepEvidenceAudit field.
type FieldObservabilitySummary struct {
	Field         string  `json:"field"`
	TotalSteps    int     `json:"totalSteps"`
	Observed      int     `json:"observed"`
	ObservedTrue  int     `json:"observedTrue,omitempty"`
	ObservedFalse int     `json:"observedFalse,omitempty"`
	Unknown       int     `json:"unknown"`
	Unavailable   int     `json:"unavailable"`
	CoverageRatio float64 `json:"coverageRatio"`
}

// ObservabilityCoverageReport captures per-field audit coverage and authoritative Core SQLite
// artifact presence for a real or historical session (ACI-P3-01).
type ObservabilityCoverageReport struct {
	SessionID                    string                      `json:"sessionId"`
	SessionFenced                bool                        `json:"sessionFenced"`
	StepCount                    int                         `json:"stepCount"`
	TotalMessages                int                         `json:"totalMessages"`
	TotalToolCalls               int                         `json:"totalToolCalls"`
	StructuredRawArgsCalls       int                         `json:"structuredRawArgsCalls"`
	JournalToolEndCount          int                         `json:"journalToolEndCount"`
	HasAuthoritativeStepBindings bool                        `json:"hasAuthoritativeStepBindings"`
	BoundStepCount               int                         `json:"boundStepCount"`
	TaskStateSnapshotCount       int                         `json:"taskStateSnapshotCount"`
	VerificationRecordCount      int                         `json:"verificationRecordCount"`
	CausalBoundVerificationSteps int                         `json:"causalBoundVerificationSteps"`
	Fields                       []FieldObservabilitySummary `json:"fields"`
}

// MeasurePublicSessionObservability measures exact per-field observation coverage across all
// ACIStepEvidenceAudit fields plus authoritative Core SQLite table presence (ACI-P3-01).
func MeasurePublicSessionObservability(rec *PublicSessionRecord, steps []ACIStepInput) ObservabilityCoverageReport {
	rep := ObservabilityCoverageReport{
		StepCount: len(steps),
	}
	if rec != nil {
		rep.SessionFenced = rec.SessionFenced
		rep.HasAuthoritativeStepBindings = len(rec.AssistantSeqTaskStateBounds) > 0
		rep.BoundStepCount = len(rec.AssistantSeqTaskStateBounds)
		rep.TaskStateSnapshotCount = len(rec.TaskStates)
		for _, ts := range rec.TaskStates {
			if ts.State.Verification != nil {
				rep.VerificationRecordCount++
			}
		}
		if rec.Session != nil {
			rep.SessionID = rec.Session.ID
			rep.TotalMessages = len(rec.Session.Msgs)
			rep.JournalToolEndCount = len(rec.Session.Calls)
			calls := monitor.Calls(rec.Session)
			rep.TotalToolCalls = len(calls)
			for _, c := range calls {
				if len(c.RawArgs) > 0 && json.Valid(c.RawArgs) {
					rep.StructuredRawArgsCalls++
				}
			}
		}
	}

	var fieldOrder []string
	byField := make(map[string]*FieldObservabilitySummary)
	ensureField := func(name string) *FieldObservabilitySummary {
		s, ok := byField[name]
		if !ok {
			s = &FieldObservabilitySummary{Field: name, TotalSteps: len(steps)}
			byField[name] = s
			fieldOrder = append(fieldOrder, name)
		}
		return s
	}

	recordTriState := func(name string, st ACIObservationState) {
		s := ensureField(name)
		switch st {
		case ObsTrue:
			s.Observed++
			s.ObservedTrue++
		case ObsFalse:
			s.Observed++
			s.ObservedFalse++
		default:
			s.Unknown++
		}
	}

	for _, st := range steps {
		if st.EvidenceAudit != nil {
			for _, fa := range st.EvidenceAudit.Fields {
				s := ensureField(fa.Field)
				switch fa.Status {
				case "OBSERVED":
					s.Observed++
				case "MISSING_RECORD":
					s.Unavailable++
				default:
					s.Unknown++
				}
			}
			if (st.VerifyPassedState == ObsTrue || st.VerifyPassedState == ObsFalse) && st.EvidenceAudit.TaskStateVersion > 0 {
				rep.CausalBoundVerificationSteps++
			}
		}
		recordTriState("tristate.progress", st.ProgressState)
		recordTriState("tristate.failure", st.FailureState)
		recordTriState("tristate.verify_ran", st.VerifyRanState)
		recordTriState("tristate.verify_passed", st.VerifyPassedState)
		recordTriState("tristate.verify_improved", st.VerifyImprovedState)
	}

	summaries := make([]FieldObservabilitySummary, 0, len(fieldOrder))
	for _, name := range fieldOrder {
		s := byField[name]
		if len(steps) > 0 {
			s.CoverageRatio = float64(s.Observed) / float64(len(steps))
		}
		summaries = append(summaries, *s)
	}
	rep.Fields = summaries
	return rep
}

// GroundedLearningOptions configures real-session experience synthesis from Core SQLite records.
type GroundedLearningOptions struct {
	CandidateID                string
	CandidateVersion           string
	ClaimKey                   string
	LineageRoot                string
	VersionStatus              ACIVersionStatus
	MetadataTags               []string
	Preconditions              []knowledge.Assertion
	RequireDisambiguatingProbe bool // default true via DefaultGroundedLearningOptions()
	CrossProjectOrCrossVersion bool
}

// DefaultGroundedLearningOptions returns strict, conservative learning defaults requiring both
// committed VerificationRecord=passed and an observed read-only disambiguating probe.
func DefaultGroundedLearningOptions(candidateID, version, claimKey string) GroundedLearningOptions {
	return GroundedLearningOptions{
		CandidateID:                candidateID,
		CandidateVersion:           version,
		ClaimKey:                   claimKey,
		VersionStatus:              VersionCompatible,
		RequireDisambiguatingProbe: true,
	}
}

// LearnedPrecedentArtifact is the traceable, SQLite-backed output of the grounded learning loop:
// Core SQLite Session -> Public Evidence Adapter -> ContrastiveEpisode -> DiagnosticRepairSchema
// -> L2 EpistemicItem -> GroundedPrecedent (+ any competing counterexample L2 items).
type LearnedPrecedentArtifact struct {
	OriginSessionID         string              `json:"originSessionId"`
	OriginLineageRoot       string              `json:"originLineageRoot"`
	OriginTaskStateVersion  int64               `json:"originTaskStateVersion"`
	OriginVerifySeq         int64               `json:"originVerifySeq"`
	Precedent               GroundedPrecedent   `json:"precedent"`
	CompetingEpistemicItems []EpistemicItem     `json:"competingEpistemicItems,omitempty"`
	ObservedRefs            map[string]bool     `json:"observedRefs"`
	VersionBindings         map[string]string   `json:"versionBindings"`
	ReplicatedSessions      []string            `json:"replicatedSessions,omitempty"`
	CounterexampleSessions  []string            `json:"counterexampleSessions,omitempty"`
}

// LearnSchemaFromPublicSession executes the offline grounded experience formation stage strictly
// from committed Core SQLite evidence (no hand-crafted schemas, no shell-text verification fakes):
//
//	Failure -> Hypothesis -> Disambiguating Probe -> Repair -> Committed Verification
//	  -> ContrastiveEpisode -> DiagnosticRepairSchema (with StructuredProbeArgs)
//	  -> L2 EpistemicItem -> GroundedPrecedent (SchemaCandidate, VerificationPassCount=1).
func LearnSchemaFromPublicSession(rec *PublicSessionRecord, steps []ACIStepInput, opts GroundedLearningOptions) (*LearnedPrecedentArtifact, error) {
	if rec == nil || rec.Session == nil {
		return nil, errors.New("learning loop: nil session record")
	}
	if rec.SessionFenced {
		return nil, fmt.Errorf("%w: session=%s", ErrPublicSessionFenced, rec.Session.ID)
	}
	if len(steps) == 0 {
		return nil, ErrLearningNoContrastiveEpisode
	}

	// 1. Require authoritative committed terminal VerificationRecord == passed bound to task_states
	// (no subsequent failed verification or unrecovered domain failure after that pass).
	var (
		verifyStepIdx     = -1
		verifyTaskVersion int64
		verifyStepSeq     int64
	)
	for i, st := range steps {
		switch st.VerifyPassedState {
		case ObsTrue:
			if st.VerifyPassed && st.EvidenceAudit.TaskStateVersion > 0 {
				verifyStepIdx = i
				verifyTaskVersion = st.EvidenceAudit.TaskStateVersion
				verifyStepSeq = st.EvidenceAudit.MaxCommittedSeq
			}
		case ObsFalse:
			verifyStepIdx = -1
			verifyTaskVersion = 0
			verifyStepSeq = 0
		default:
			if st.FailureState == ObsTrue && st.FailureKind == ACIFailureDomain {
				verifyStepIdx = -1
				verifyTaskVersion = 0
				verifyStepSeq = 0
			}
		}
	}
	if verifyStepIdx < 0 {
		return nil, fmt.Errorf("%w: session=%s", ErrLearningUnverified, rec.Session.ID)
	}

	// 2. Extract causally closed ContrastiveEpisode directly from real monitor.Calls(rec.Session).
	calls := monitor.Calls(rec.Session)
	preconditions := opts.Preconditions
	if len(preconditions) == 0 {
		preconditions = deriveGroundedPreconditions(calls)
	}
	verifyAssertion := knowledge.Assertion{
		Kind:   knowledge.AssertConfigValue,
		Target: "verification/task_state.json",
		Key:    fmt.Sprintf("verification_v%d", verifyTaskVersion),
		Value:  "passed",
	}
	ep, ok := ExtractContrastiveEpisode(rec.Session.ID, calls, preconditions, verifyAssertion)
	if !ok || ep == nil {
		return nil, fmt.Errorf("%w: session=%s", ErrLearningNoContrastiveEpisode, rec.Session.ID)
	}
	if strings.TrimSpace(opts.LineageRoot) != "" {
		ep.LineageRoot = strings.TrimSpace(opts.LineageRoot)
	}

	// 3. Enforce generalizable diagnostic probe requirement (blocks locally passing non-generalizable fixes).
	if opts.RequireDisambiguatingProbe && ep.ProbeIdx < 0 {
		return nil, fmt.Errorf("%w: session=%s", ErrLearningNonGeneralizableNoProbe, rec.Session.ID)
	}

	// 4. Synthesize DiagnosticRepairSchema using real L4 SynthesizeSchema (structured RawArgs only).
	schema, err := SynthesizeSchema(ep)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLearningInvalidSchema, err)
	}
	if err := schema.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLearningInvalidSchema, err)
	}
	if opts.RequireDisambiguatingProbe && (schema.Probe.ProbeArgs == nil || schema.Probe.LegacyUnstructured) {
		return nil, fmt.Errorf("%w: session=%s missing structured probe args", ErrLearningNonGeneralizableNoProbe, rec.Session.ID)
	}

	// Record proven revision availability from committed timestamps in rec.
	availAt := provenRecordAvailability(rec)
	if !availAt.IsZero() {
		schema.LastObservedAt = availAt
	}

	// 5. Compute committed message sequence bounds for Locator-Only delivery.
	firstSeq, lastSeq := int64(0), verifyStepSeq
	if len(rec.Session.Seqs) > 0 {
		firstSeq = rec.Session.Seqs[0]
		if lastSeq <= 0 {
			lastSeq = rec.Session.Seqs[len(rec.Session.Seqs)-1]
		}
	}
	if lastSeq < firstSeq {
		lastSeq = firstSeq
	}

	candID := strings.TrimSpace(opts.CandidateID)
	if candID == "" {
		candID = "learned_" + schema.ID
	}
	candVer := strings.TrimSpace(opts.CandidateVersion)
	if candVer == "" {
		candVer = "v1"
	}
	claimKey := strings.TrimSpace(opts.ClaimKey)
	if claimKey == "" {
		claimKey = "claim:" + schema.Signature.Key()
	}
	verStatus := opts.VersionStatus
	if verStatus == "" {
		verStatus = VersionCompatible
	}
	lineageRoot := strings.TrimSpace(ep.LineageRoot)
	if lineageRoot == "" {
		lineageRoot = canonicalSessionLineage(rec.Session.ID)
	}

	obsRef := fmt.Sprintf("%s:%d", rec.Session.ID, verifyStepSeq)
	item := EpistemicItem{
		ID:                 candID,
		ClaimKey:           claimKey,
		Version:            candVer,
		ProvenanceSessions: []string{rec.Session.ID},
		Polarity:           +1,
		Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: obsRef}}},
	}

	errClass := monitor.DiagnosticClass(calls[ep.FailIdx])
	if errClass == "" {
		errClass = schema.Signature.ErrorFamily
	}
	var reqCues []string
	if len(schema.Probe.ExpectedCueFeatures) > 0 {
		reqCues = slices.Clone(schema.Probe.ExpectedCueFeatures)
	} else if strings.TrimSpace(schema.Probe.ExpectedCue) != "" {
		reqCues = []string{strings.TrimSpace(schema.Probe.ExpectedCue)}
	}

	prec := GroundedPrecedent{
		CandidateID:                candID,
		CandidateVersion:           candVer,
		Session:                    rec.Session,
		Locator:                    HintLocator{SessionID: rec.Session.ID, FirstSeq: firstSeq, LastSeq: lastSeq, Ordinal: 1},
		ErrorClass:                 errClass,
		Schema:                     &schema,
		EpistemicItem:              item,
		VersionStatus:              verStatus,
		VerificationPassCount:      1, // Single pass NEVER auto-promotes to cross-scope Level 3!
		CrossProjectOrCrossVersion: opts.CrossProjectOrCrossVersion,
		CrossScopeRevalidated:      false,
		RequiredDisambiguationCues: reqCues,
		MetadataTags:               slices.Clone(opts.MetadataTags),
		AllowStrategyRecommendation: false,
		AvailableAt:                availAt,
	}

	return &LearnedPrecedentArtifact{
		OriginSessionID:        rec.Session.ID,
		OriginLineageRoot:      lineageRoot,
		OriginTaskStateVersion: verifyTaskVersion,
		OriginVerifySeq:        verifyStepSeq,
		Precedent:              prec,
		ObservedRefs:           map[string]bool{obsRef: true},
		VersionBindings:        map[string]string{candID: candVer},
	}, nil
}

// ReplicationEvidenceRequest supplies explicit scope metadata when validating or revising a
// learned schema against a second, independent real Core SQLite session.
type ReplicationEvidenceRequest struct {
	LineageRoot             string
	ContextSummary          string
	DistinguishingContext   string
	RequireIndependent      bool
	AllowStrategyAfterValid bool
	NullArmBaseline         *float64
}

// ReplicationOutcome summarizes the auditable state transition produced by ReplicateLearnedPrecedent.
type ReplicationOutcome struct {
	SessionID              string               `json:"sessionId"`
	IndependentLineage     bool                 `json:"independentLineage"`
	ProbeMatched           bool                 `json:"probeMatched"`
	ProbeReason            string               `json:"probeReason"`
	RepairAttempted        bool                 `json:"repairAttempted"`
	VerifiedSuccess        bool                 `json:"verifiedSuccess"`
	LifecycleBefore        SchemaLifecycleState `json:"lifecycleBefore"`
	LifecycleAfter         SchemaLifecycleState `json:"lifecycleAfter"`
	VerificationPassCount  int                  `json:"verificationPassCount"`
	CrossScopeRevalidated  bool                 `json:"crossScopeRevalidated"`
	L2ConflictItemAdded    bool                 `json:"l2ConflictItemAdded"`
	CounterexampleRecorded bool                 `json:"counterexampleRecorded"`
}

// ReplicateLearnedPrecedent validates or revises a LearnedPrecedentArtifact using a second real
// Core SQLite session (independent replication, false-analogy counterexample, or L2 epistemic
// revision). All evidence is read from repRec + repSteps; provenance closures grow monotonically.
func ReplicateLearnedPrecedent(artifact *LearnedPrecedentArtifact, repRec *PublicSessionRecord, repSteps []ACIStepInput, req ReplicationEvidenceRequest) (ReplicationOutcome, error) {
	if artifact == nil || artifact.Precedent.Schema == nil {
		return ReplicationOutcome{}, errors.New("learning loop: nil artifact or schema")
	}
	if repRec == nil || repRec.Session == nil {
		return ReplicationOutcome{}, errors.New("learning loop: nil replication session record")
	}
	if repRec.SessionFenced {
		return ReplicationOutcome{}, fmt.Errorf("%w: replication session=%s", ErrPublicSessionFenced, repRec.Session.ID)
	}

	repLineage := strings.TrimSpace(req.LineageRoot)
	if repLineage == "" {
		repLineage = canonicalSessionLineage(repRec.Session.ID)
	}
	independent := repRec.Session.ID != artifact.OriginSessionID &&
		!hasProvenanceLineage(artifact.Precedent.Schema.ProvenanceSessions, artifact.Precedent.Schema.OriginLineageRoots, repRec.Session.ID, repLineage)
	if req.RequireIndependent && !independent {
		return ReplicationOutcome{}, fmt.Errorf("%w: origin=%s replication=%s", ErrReplicationNotIndependent, artifact.OriginSessionID, repRec.Session.ID)
	}

	// Extract committed probe outputs and repair/verification evidence directly from repRec + repSteps.
	calls := monitor.Calls(repRec.Session)
	var probeChunks []string
	repairAttempted := false
	for _, c := range calls {
		if c.Outcome == monitor.OK && readProbeTools[c.Tool] && strings.TrimSpace(c.Result) != "" {
			probeChunks = append(probeChunks, c.Result)
		}
		if !c.NotStarted && editTools[c.Tool] {
			repairAttempted = true
		}
	}
	probeOut := strings.Join(probeChunks, "\n")
	probeMatched, probeReason := EvaluateDisambiguatingProbe(*artifact.Precedent.Schema, probeOut, req.ContextSummary)

	var (
		verifiedSuccess bool
		verifySeq       int64
	)
	for _, st := range repSteps {
		if st.EditActionDelta > 0 {
			repairAttempted = true
		}
		switch st.VerifyPassedState {
		case ObsTrue:
			if st.VerifyPassed && st.EvidenceAudit.TaskStateVersion > 0 {
				verifiedSuccess = true
				verifySeq = st.EvidenceAudit.MaxCommittedSeq
			}
		case ObsFalse:
			verifiedSuccess = false
			if st.EvidenceAudit.MaxCommittedSeq > 0 {
				verifySeq = st.EvidenceAudit.MaxCommittedSeq
			}
		default:
			if st.FailureState == ObsTrue && st.FailureKind == ACIFailureDomain {
				verifiedSuccess = false
			}
			if st.EvidenceAudit.MaxCommittedSeq > verifySeq {
				verifySeq = st.EvidenceAudit.MaxCommittedSeq
			}
		}
	}

	obsAt := provenRecordAvailability(repRec)
	beforeLife := artifact.Precedent.Schema.State
	ceBefore := len(artifact.Precedent.Schema.Counterexamples)

	ApplyInterventionalFeedbackWithPolicy(artifact.Precedent.Schema, InterventionalFeedback{
		SessionID:             repRec.Session.ID,
		LineageRoot:           repLineage,
		ProbeMatched:          probeMatched,
		RepairAttempted:       repairAttempted,
		VerifiedSuccess:       verifiedSuccess,
		DistinguishingContext: req.DistinguishingContext,
		ObservedAt:            obsAt,
		NullArmBaselineMean:   req.NullArmBaseline,
	})

	afterLife := artifact.Precedent.Schema.State
	ceRecorded := len(artifact.Precedent.Schema.Counterexamples) > ceBefore
	obsRef := fmt.Sprintf("%s:%d", repRec.Session.ID, verifySeq)
	if artifact.ObservedRefs == nil {
		artifact.ObservedRefs = make(map[string]bool)
	}
	artifact.ObservedRefs[obsRef] = true
	if obsAt.After(artifact.Precedent.AvailableAt) {
		artifact.Precedent.AvailableAt = obsAt
	}

	// Monotonically sync AvoidWhenCues from the updated schema.
	for _, aw := range artifact.Precedent.Schema.AvoidWhen {
		if aw != "" && !slices.Contains(artifact.Precedent.AvoidWhenCues, aw) {
			artifact.Precedent.AvoidWhenCues = append(artifact.Precedent.AvoidWhenCues, aw)
		}
	}

	out := ReplicationOutcome{
		SessionID:              repRec.Session.ID,
		IndependentLineage:     independent,
		ProbeMatched:           probeMatched,
		ProbeReason:            probeReason,
		RepairAttempted:        repairAttempted,
		VerifiedSuccess:        verifiedSuccess,
		LifecycleBefore:        beforeLife,
		LifecycleAfter:         afterLife,
		CounterexampleRecorded: ceRecorded,
	}

	if probeMatched && repairAttempted && verifiedSuccess && independent {
		artifact.Precedent.VerificationPassCount++
		if !slices.Contains(artifact.ReplicatedSessions, repRec.Session.ID) {
			artifact.ReplicatedSessions = append(artifact.ReplicatedSessions, repRec.Session.ID)
		}
		if !slices.Contains(artifact.Precedent.EpistemicItem.ProvenanceSessions, repRec.Session.ID) {
			artifact.Precedent.EpistemicItem.ProvenanceSessions = append(artifact.Precedent.EpistemicItem.ProvenanceSessions, repRec.Session.ID)
		}
		artifact.Precedent.EpistemicItem.Justifications = append(
			artifact.Precedent.EpistemicItem.Justifications,
			[]belief.Locator{{Kind: belief.Obs, Ref: obsRef}},
		)
		if artifact.Precedent.VerificationPassCount >= 2 && afterLife == SchemaValidated {
			artifact.Precedent.CrossScopeRevalidated = true
			if req.AllowStrategyAfterValid {
				artifact.Precedent.AllowStrategyRecommendation = true
			}
		}
	} else if probeMatched && repairAttempted && !verifiedSuccess {
		// Counterexample triggers L2 epistemic revision via a competing Polarity=-1 EpistemicItem
		// on the same ClaimKey, backed by the counterexample session's committed observation.
		if !slices.Contains(artifact.CounterexampleSessions, repRec.Session.ID) {
			artifact.CounterexampleSessions = append(artifact.CounterexampleSessions, repRec.Session.ID)
		}
		conflictID := fmt.Sprintf("%s_counterexample_%d", artifact.Precedent.CandidateID, len(artifact.CompetingEpistemicItems)+1)
		artifact.CompetingEpistemicItems = append(artifact.CompetingEpistemicItems, EpistemicItem{
			ID:                 conflictID,
			ClaimKey:           artifact.Precedent.EpistemicItem.ClaimKey,
			Version:            artifact.Precedent.CandidateVersion,
			ProvenanceSessions: []string{repRec.Session.ID},
			Polarity:           -1,
			Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: obsRef}}},
		})
		if artifact.VersionBindings == nil {
			artifact.VersionBindings = make(map[string]string)
		}
		artifact.VersionBindings[conflictID] = artifact.Precedent.CandidateVersion
		out.L2ConflictItemAdded = true
	}

	out.VerificationPassCount = artifact.Precedent.VerificationPassCount
	out.CrossScopeRevalidated = artifact.Precedent.CrossScopeRevalidated
	return out, nil
}

func deriveGroundedPreconditions(calls []monitor.Call) []knowledge.Assertion {
	var out []knowledge.Assertion
	seen := make(map[string]struct{})
	for _, c := range calls {
		if c.NotStarted || len(c.RawArgs) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(c.RawArgs, &obj); err != nil {
			continue
		}
		rawPath, ok := obj["path"].(string)
		if !ok {
			continue
		}
		p := strings.TrimSpace(rawPath)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		a := knowledge.Assertion{
			Kind:   knowledge.AssertFileExists,
			Target: p,
			Value:  "present",
		}
		if a.Validate() != nil {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, a)
		if len(out) == 3 {
			break
		}
	}
	return out
}

func provenRecordAvailability(rec *PublicSessionRecord) time.Time {
	if rec == nil || rec.Session == nil {
		return time.Time{}
	}
	var latest time.Time
	update := func(t time.Time) {
		if !t.IsZero() && t.After(latest) {
			latest = t
		}
	}
	update(rec.Session.Created)
	update(rec.Session.Thread.UpdatedAt)
	for _, c := range rec.Session.Calls {
		update(c.At)
	}
	for _, ts := range rec.TaskStates {
		update(ts.CreatedAt)
		if ts.State.Verification != nil {
			update(ts.State.Verification.UpdatedAt)
		}
	}
	return latest
}

package eca

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	ErrReplicationNotIndependent       = errors.New("learning loop: replication session must be distinct from origin session, provenance closure, and lineage")
	ErrReplicationProvenanceInvalid    = errors.New("learning loop: replication or origin provenance closure failed snapshot authorization")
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

// SessionObservabilityReport quantifies real Core observability across all 12 ACIStepEvidenceAudit
// fields, tri-state observation flags, and underlying Core SQLite authoritative tables (ACI-P3-01).
type SessionObservabilityReport struct {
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

// MeasurePublicSessionObservability inspects a real PublicSessionRecord and its derived ACIStepInput
// sequence to produce an exact per-field observability coverage report (ACI-P3-01).
func MeasurePublicSessionObservability(rec *PublicSessionRecord, steps []ACIStepInput) SessionObservabilityReport {
	rep := SessionObservabilityReport{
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
				if isStrictJSONObject(c.RawArgs) {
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
	OriginSessionID         string            `json:"originSessionId"`
	OriginLineageRoot       string            `json:"originLineageRoot"`
	OriginProvenanceClosure []string          `json:"originProvenanceClosure"`
	OriginTaskStateVersion  int64             `json:"originTaskStateVersion"`
	OriginVerifySeq         int64             `json:"originVerifySeq"`
	OriginRepairPaths       []string          `json:"originRepairPaths,omitempty"`
	OriginFailureCommand    string            `json:"originFailureCommand,omitempty"`
	Precedent               GroundedPrecedent `json:"precedent"`
	CompetingEpistemicItems []EpistemicItem   `json:"competingEpistemicItems,omitempty"`
	ObservedRefs            map[string]bool   `json:"observedRefs"`
	VersionBindings         map[string]string `json:"versionBindings"`
	ReplicatedSessions      []string          `json:"replicatedSessions,omitempty"`
	CounterexampleSessions  []string          `json:"counterexampleSessions,omitempty"`
}

// RoutedSQLiteSnapshotWorld authorizes provenance closures whose sessions span multiple Core SQLite
// databases (e.g., independent workspaces) while verifying authoritative session row existence,
// scanning all configured DBs for complete cross-DB transitive derived_origins/source_fences
// closure, and enforcing single-snapshot composite FenceEpoch consistency in ValidateExposure
// (Sol R2 P1-2, Sol R3 P1-2, Carbon R3-01).
type RoutedSQLiteSnapshotWorld struct {
	DBBySession    map[string]string
	DefaultDBPath  string
	Immutable      bool
	Obs            map[string]bool
	Versions       map[string]string
	OnAfterAcquire func()
}

func (w *RoutedSQLiteSnapshotWorld) dbForSession(sid string) string {
	if w != nil && w.DBBySession != nil {
		if p := strings.TrimSpace(w.DBBySession[sid]); p != "" {
			return p
		}
	}
	if w != nil {
		return strings.TrimSpace(w.DefaultDBPath)
	}
	return ""
}

func (w *RoutedSQLiteSnapshotWorld) allDBPaths() []string {
	if w == nil {
		return nil
	}
	seen := make(map[string]struct{})
	if p := strings.TrimSpace(w.DefaultDBPath); p != "" {
		seen[p] = struct{}{}
	}
	for _, raw := range w.DBBySession {
		if p := strings.TrimSpace(raw); p != "" {
			seen[p] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func verifySessionRowsExistInDB(ctx context.Context, dbPath string, immutable bool, sessionIDs []string) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	db, err := openSQLiteSnapshotDB(dbPath, immutable)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, sid := range sessionIDs {
		var cnt int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sessions WHERE id = ?`, sid).Scan(&cnt); err != nil {
			return fmt.Errorf("verify session row %q in %s: %w", sid, dbPath, err)
		}
		if cnt == 0 {
			return fmt.Errorf("%w: session %q does not exist in routed db %s", ErrSnapshotInconsistent, sid, dbPath)
		}
	}
	return nil
}

type routedDBEpoch struct {
	db         string
	fenceEpoch uint64
	storeEpoch uint64
}

func computeCompositeRoutedEpoch(
	entries []routedDBEpoch,
	derived map[string][]string,
	fenced map[string]bool,
	dbBySession map[string]string,
	defaultDB string,
) uint64 {
	var b strings.Builder
	b.WriteString("routed-snapshot-epoch-v2\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "db:%s=%d:%d\n", e.db, e.fenceEpoch, e.storeEpoch)
	}
	fencedKeys := make([]string, 0, len(fenced))
	for k, v := range fenced {
		if v {
			fencedKeys = append(fencedKeys, k)
		}
	}
	slices.Sort(fencedKeys)
	for _, k := range fencedKeys {
		fmt.Fprintf(&b, "fence:%s\n", k)
	}
	derivedKeys := make([]string, 0, len(derived))
	for k := range derived {
		derivedKeys = append(derivedKeys, k)
	}
	slices.Sort(derivedKeys)
	for _, child := range derivedKeys {
		parents := slices.Clone(derived[child])
		slices.Sort(parents)
		for _, parent := range parents {
			fmt.Fprintf(&b, "edge:%s->%s\n", child, parent)
		}
	}
	routeKeys := make([]string, 0, len(dbBySession))
	for k := range dbBySession {
		routeKeys = append(routeKeys, k)
	}
	slices.Sort(routeKeys)
	for _, k := range routeKeys {
		fmt.Fprintf(&b, "route:%s=%s\n", k, strings.TrimSpace(dbBySession[k]))
	}
	fmt.Fprintf(&b, "default_db:%s\n", strings.TrimSpace(defaultDB))
	sum := sha256.Sum256([]byte(b.String()))
	return binary.BigEndian.Uint64(sum[:8])
}

func (w *RoutedSQLiteSnapshotWorld) scanAllDBs(ctx context.Context, keys SnapshotKeys) (*EvidenceSnapshot, uint64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	dbs := w.allDBPaths()
	if len(dbs) == 0 {
		return nil, 0, fmt.Errorf("%w: routed snapshot world has no configured sqlite db paths", ErrSnapshotInconsistent)
	}
	merged := &EvidenceSnapshot{
		Consistent:         true,
		FencedSessions:     make(map[string]bool),
		SessionDerivedFrom: make(map[string][]string),
		ObsExists:          make(map[string]bool),
		Versions:           make(map[string]string),
	}
	epochs := make([]routedDBEpoch, 0, len(dbs))
	for _, db := range dbs {
		sw := &SQLiteSnapshotWorld{
			DBPath:    db,
			Immutable: w.Immutable,
			Obs:       w.Obs,
			Versions:  w.Versions,
		}
		sub, err := sw.AcquireSnapshot(ctx, keys)
		if err != nil || sub == nil || !sub.Consistent {
			return nil, 0, fmt.Errorf("routed snapshot world (%s): %v", db, err)
		}
		epochs = append(epochs, routedDBEpoch{
			db:         db,
			fenceEpoch: sub.Revision.FenceEpoch,
			storeEpoch: sub.Revision.StoreEpoch,
		})
		for k, v := range sub.FencedSessions {
			if v {
				merged.FencedSessions[k] = true
			}
		}
		for k, v := range sub.SessionDerivedFrom {
			merged.SessionDerivedFrom[k] = mergeUniqueStrings(merged.SessionDerivedFrom[k], v)
		}
		for k, v := range sub.ObsExists {
			if v {
				merged.ObsExists[k] = true
			}
		}
		for k, v := range sub.Versions {
			merged.Versions[k] = v
		}
	}
	composite := computeCompositeRoutedEpoch(epochs, merged.SessionDerivedFrom, merged.FencedSessions, w.DBBySession, w.DefaultDBPath)
	merged.Revision = SnapshotRevision{
		StoreEpoch: composite,
		FenceEpoch: composite,
		CapturedAt: time.Now().UTC(),
	}
	return merged, composite, nil
}

func (w *RoutedSQLiteSnapshotWorld) verifyClosureRoutingAndExistence(ctx context.Context, sessions []string, fenced map[string]bool) error {
	byDB := make(map[string][]string)
	for _, sid := range sessions {
		db := w.dbForSession(sid)
		if db == "" {
			return fmt.Errorf("%w: no backing db registered for session %q", ErrSnapshotInconsistent, sid)
		}
		if fenced != nil && fenced[sid] {
			continue
		}
		byDB[db] = append(byDB[db], sid)
	}
	dbs := make([]string, 0, len(byDB))
	for db := range byDB {
		dbs = append(dbs, db)
	}
	slices.Sort(dbs)
	for _, db := range dbs {
		if err := verifySessionRowsExistInDB(ctx, db, w.Immutable, byDB[db]); err != nil {
			return err
		}
	}
	return nil
}

func (w *RoutedSQLiteSnapshotWorld) AcquireSnapshot(ctx context.Context, keys SnapshotKeys) (*EvidenceSnapshot, error) {
	if w == nil {
		return nil, errors.New("routed snapshot world: nil receiver")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	merged, _, err := w.scanAllDBs(ctx, keys)
	if err != nil {
		return nil, err
	}
	fullClosure := expandDerivedClosure(keys.Sessions, merged.SessionDerivedFrom)
	if err := w.verifyClosureRoutingAndExistence(ctx, fullClosure, merged.FencedSessions); err != nil {
		return nil, err
	}
	if w.OnAfterAcquire != nil {
		w.OnAfterAcquire()
	}
	return merged, nil
}

func (w *RoutedSQLiteSnapshotWorld) ValidateExposure(ctx context.Context, rev SnapshotRevision, effectiveSources []string) error {
	if w == nil {
		return errors.New("routed snapshot world: nil receiver")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	merged, curComposite, err := w.scanAllDBs(ctx, SnapshotKeys{Sessions: effectiveSources})
	if err != nil {
		return err
	}
	if curComposite != rev.FenceEpoch {
		return fmt.Errorf("%w: routed fence epoch moved %d -> %d", ErrSnapshotStale, rev.FenceEpoch, curComposite)
	}
	fullClosure := expandDerivedClosure(effectiveSources, merged.SessionDerivedFrom)
	for _, sid := range fullClosure {
		if merged.FencedSessions[sid] {
			return fmt.Errorf("%w: routed exposure source %s is fenced/withdrawn", ErrSnapshotStale, sid)
		}
	}
	if err := w.verifyClosureRoutingAndExistence(ctx, fullClosure, merged.FencedSessions); err != nil {
		return err
	}
	return nil
}

// LearnSchemaFromPublicSession executes the offline grounded experience formation stage strictly
// from committed Core SQLite evidence (no hand-crafted schemas, no detached caller steps, no
// post-verification unverified mutations):
//
//	Failure -> Hypothesis -> Disambiguating Probe -> Repair -> Committed Verification
//	  -> ContrastiveEpisode -> DiagnosticRepairSchema (with StructuredProbeArgs)
//	  -> L2 EpistemicItem -> GroundedPrecedent (SchemaCandidate, VerificationPassCount=1).
func LearnSchemaFromPublicSession(rec *PublicSessionRecord, opts GroundedLearningOptions) (*LearnedPrecedentArtifact, error) {
	if rec == nil || rec.Session == nil {
		return nil, errors.New("learning loop: nil session record")
	}
	if rec.SessionFenced {
		return nil, fmt.Errorf("%w: session=%s", ErrPublicSessionFenced, rec.Session.ID)
	}

	// Derive step sequence internally from rec so detached/mismatched steps can NEVER bless an
	// unverified session (Sol R1 P1-1).
	steps, err := ConvertPublicSessionToACISteps(rec, PublicEvidenceOptions{})
	if err != nil {
		return nil, fmt.Errorf("learning loop: derive public steps: %w", err)
	}
	if len(steps) == 0 {
		return nil, ErrLearningNoContrastiveEpisode
	}

	// 1. Require authoritative committed terminal VerificationRecord == passed bound to task_states.
	// Any subsequent failed verification, unrecovered domain failure, OR unverified mutation
	// (EditActionDelta > 0) strictly invalidates the earlier pass (Carbon R1 P1-1 / Sol R1 P1-1).
	var (
		verifyStepIdx     = -1
		verifyTaskVersion int64
		verifyStepSeq     int64
	)
	for i, st := range steps {
		switch st.VerifyPassedState {
		case ObsTrue:
			if st.VerifyPassed && st.EvidenceAudit != nil && st.EvidenceAudit.TaskStateVersion > 0 && st.EvidenceAudit.MaxCommittedSeq > 0 {
				verifyStepIdx = i
				verifyTaskVersion = st.EvidenceAudit.TaskStateVersion
				verifyStepSeq = st.EvidenceAudit.MaxCommittedSeq
			}
		case ObsFalse:
			verifyStepIdx = -1
			verifyTaskVersion = 0
			verifyStepSeq = 0
		default:
			if (st.FailureState == ObsTrue && st.FailureKind == ACIFailureDomain) || st.EditActionDelta > 0 {
				verifyStepIdx = -1
				verifyTaskVersion = 0
				verifyStepSeq = 0
			}
		}
	}
	if verifyStepIdx < 0 || verifyStepSeq <= 0 {
		return nil, fmt.Errorf("%w: session=%s", ErrLearningUnverified, rec.Session.ID)
	}

	// 2. Bound calls strictly to <= verifyStepSeq and reject any mutating call committed after
	// verifyStepSeq so an earlier genuine pass can never authorize a trailing unverified repair.
	allCalls := monitor.Calls(rec.Session)
	var calls []monitor.Call
	for _, c := range allCalls {
		if c.Seq > verifyStepSeq {
			if !c.NotStarted && (c.Mutating || editTools[c.Tool]) {
				return nil, fmt.Errorf("%w: session=%s has unverified post-pass mutation at seq=%d > verifySeq=%d", ErrLearningUnverified, rec.Session.ID, c.Seq, verifyStepSeq)
			}
			continue
		}
		calls = append(calls, c)
	}

	firstRepairCallSeq := int64(0)
	for _, c := range calls {
		if !c.NotStarted && (editTools[c.Tool] || (c.Mutating && c.Outcome == monitor.OK && !isReadOnlyRepairCommand(c))) {
			firstRepairCallSeq = c.Seq
			break
		}
	}
	var preconditions []knowledge.Assertion
	if len(opts.Preconditions) > 0 {
		if len(opts.Preconditions) > 3 {
			return nil, fmt.Errorf("%w: explicit preconditions exceed max 3", ErrLearningInvalidSchema)
		}
		preconditions = make([]knowledge.Assertion, len(opts.Preconditions))
		for i, a := range opts.Preconditions {
			if err := a.Validate(); err != nil {
				return nil, fmt.Errorf("%w: invalid explicit precondition[%d]: %v", ErrLearningInvalidSchema, i, err)
			}
			preconditions[i] = a
		}
	} else {
		preconditions = deriveGroundedPreconditions(calls, firstRepairCallSeq)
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
	// Ensure no unverified workspace mutation occurred after the episode's resolution call up to verifyStepSeq.
	resolveSeq := calls[ep.VerifyPassIdx].Seq
	for _, c := range calls {
		if c.Seq > resolveSeq && !c.NotStarted && (editTools[c.Tool] || (c.Mutating && !isReadOnlyRepairCommand(c))) {
			return nil, fmt.Errorf("%w: session=%s has unverified mutation at seq=%d after resolution seq=%d", ErrLearningUnverified, rec.Session.ID, c.Seq, resolveSeq)
		}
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

	availAt := provenRecordAvailability(rec)
	if !availAt.IsZero() {
		schema.LastObservedAt = availAt
	}

	// 5. Compute committed message sequence bounds & full origin provenance closure.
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

	originClosure := collectSessionSourceClosure(rec.Session.ID, rec.Session.ProvenanceSources)
	obsRef := fmt.Sprintf("%s:%d", rec.Session.ID, verifyStepSeq)
	item := EpistemicItem{
		ID:                 candID,
		ClaimKey:           claimKey,
		Version:            candVer,
		ProvenanceSessions: slices.Clone(originClosure),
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
		CandidateID:                 candID,
		CandidateVersion:            candVer,
		Session:                     rec.Session,
		Locator:                     HintLocator{SessionID: rec.Session.ID, FirstSeq: firstSeq, LastSeq: lastSeq, Ordinal: 1},
		ErrorClass:                  errClass,
		Schema:                      &schema,
		EpistemicItem:               item,
		VersionStatus:               verStatus,
		VerificationPassCount:       1, // Single pass NEVER auto-promotes to cross-scope Level 3!
		CrossProjectOrCrossVersion:  opts.CrossProjectOrCrossVersion,
		CrossScopeRevalidated:       false,
		RequiredDisambiguationCues:  reqCues,
		MetadataTags:                slices.Clone(opts.MetadataTags),
		AllowStrategyRecommendation: false,
		AvailableAt:                 availAt,
	}

	var originRepairPaths []string
	for idx := ep.FailIdx + 1; idx < ep.VerifyPassIdx && idx < len(calls); idx++ {
		c := calls[idx]
		if c.NotStarted || c.Outcome != monitor.OK || !editTools[c.Tool] {
			continue
		}
		if p, ok := extractStrictJSONPath(c.RawArgs); ok && p != "" && !slices.Contains(originRepairPaths, p) {
			originRepairPaths = append(originRepairPaths, p)
		}
	}
	originFailCmd, _ := extractStrictJSONCommand(calls[ep.FailIdx].RawArgs)

	return &LearnedPrecedentArtifact{
		OriginSessionID:         rec.Session.ID,
		OriginLineageRoot:       lineageRoot,
		OriginProvenanceClosure: originClosure,
		OriginTaskStateVersion:  verifyTaskVersion,
		OriginVerifySeq:         verifyStepSeq,
		OriginRepairPaths:       originRepairPaths,
		OriginFailureCommand:    originFailCmd,
		Precedent:               prec,
		ObservedRefs:            map[string]bool{obsRef: true},
		VersionBindings:         map[string]string{candID: candVer},
	}, nil
}

// ReplicationEvidenceRequest supplies explicit scope metadata and mandatory snapshot authority when
// validating or revising a learned schema against a second, independent real Core SQLite session.
type ReplicationEvidenceRequest struct {
	LineageRoot             string
	ContextSummary          string
	DistinguishingContext   string
	RequireIndependent      bool
	AllowStrategyAfterValid bool
	NullArmBaseline         *float64
	SnapshotWorld           SnapshotWorld // mandatory: authorizes full origin+replication source closure before mutation
}

// ReplicationOutcome summarizes the auditable state transition produced by ReplicateLearnedPrecedent.
type ReplicationOutcome struct {
	SessionID              string               `json:"sessionId"`
	IndependentLineage     bool                 `json:"independentLineage"`
	FailureMatched         bool                 `json:"failureMatched"`
	ProbeMatched           bool                 `json:"probeMatched"`
	ProbeReason            string               `json:"probeReason"`
	RepairAttempted        bool                 `json:"repairAttempted"`
	VerdictStatus          string               `json:"verdictStatus"` // "passed" | "failed" | "unknown" | "unrelated_no_matching_failure" | "inapplicable_probe_mismatch"
	VerifiedSuccess        bool                 `json:"verifiedSuccess"`
	LifecycleBefore        SchemaLifecycleState `json:"lifecycleBefore"`
	LifecycleAfter         SchemaLifecycleState `json:"lifecycleAfter"`
	VerificationPassCount  int                  `json:"verificationPassCount"`
	CrossScopeRevalidated  bool                 `json:"crossScopeRevalidated"`
	L2ConflictItemAdded    bool                 `json:"l2ConflictItemAdded"`
	CounterexampleRecorded bool                 `json:"counterexampleRecorded"`
}

// ReplicateLearnedPrecedent validates or revises a LearnedPrecedentArtifact using a second real
// Core SQLite session. It derives steps internally from repRec, enforces full provenance-closure
// independence and mandatory SnapshotWorld authorization, requires strict causal ordering
// (Matching Domain Failure -> Pre-Repair Matching Read-Only Probe -> Target-Bound Repair Mutation ->
// Obligation-Bound Post-Repair Committed Authoritative Verdict), keeps UNKNOWN distinct from
// FAILED, and preserves repeated counterexample attribution even after SchemaNeedsRevision.
func ReplicateLearnedPrecedent(ctx context.Context, artifact *LearnedPrecedentArtifact, repRec *PublicSessionRecord, req ReplicationEvidenceRequest) (ReplicationOutcome, error) {
	if artifact == nil || artifact.Precedent.Schema == nil {
		return ReplicationOutcome{}, errors.New("learning loop: nil artifact or schema")
	}
	if repRec == nil || repRec.Session == nil {
		return ReplicationOutcome{}, errors.New("learning loop: nil replication session record")
	}
	if repRec.SessionFenced {
		return ReplicationOutcome{}, fmt.Errorf("%w: replication session=%s", ErrPublicSessionFenced, repRec.Session.ID)
	}

	repSteps, err := ConvertPublicSessionToACISteps(repRec, PublicEvidenceOptions{})
	if err != nil {
		return ReplicationOutcome{}, fmt.Errorf("learning loop: derive replication steps: %w", err)
	}

	repLineage := strings.TrimSpace(req.LineageRoot)
	if repLineage == "" {
		repLineage = canonicalSessionLineage(repRec.Session.ID)
	}

	// Build full provenance source closures (including Session.ProvenanceSources) BEFORE any mutation.
	repClosure := collectSessionSourceClosure(repRec.Session.ID, repRec.Session.ProvenanceSources)
	existingClosure := collectExistingArtifactClosure(artifact)

	// Mandatory live SnapshotWorld authorization over the full provenance closure BEFORE any
	// mutation (Sol R2 P1-2: nil SnapshotWorld fails closed so purged origins can NEVER be revised).
	if req.SnapshotWorld == nil {
		return ReplicationOutcome{}, fmt.Errorf("%w: SnapshotWorld is required for provenance closure authorization", ErrReplicationProvenanceInvalid)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	allKeys := mergeUniqueStrings(existingClosure, repClosure)
	snap, snapErr := req.SnapshotWorld.AcquireSnapshot(ctx, SnapshotKeys{Sessions: allKeys})
	if snapErr != nil || snap == nil || !snap.Consistent {
		return ReplicationOutcome{}, fmt.Errorf("%w: snapshot acquire failed: %v", ErrReplicationProvenanceInvalid, snapErr)
	}
	repClosure = expandDerivedClosure(repClosure, snap.SessionDerivedFrom)
	existingClosure = expandDerivedClosure(existingClosure, snap.SessionDerivedFrom)
	fullAuthClosure := mergeUniqueStrings(existingClosure, repClosure)
	for _, sid := range fullAuthClosure {
		if snap.FencedSessions[sid] {
			return ReplicationOutcome{}, fmt.Errorf("%w: source session %s is fenced/withdrawn", ErrReplicationProvenanceInvalid, sid)
		}
	}
	if valErr := req.SnapshotWorld.ValidateExposure(ctx, snap.Revision, fullAuthClosure); valErr != nil {
		return ReplicationOutcome{}, fmt.Errorf("%w: exposure validation failed: %v", ErrReplicationProvenanceInvalid, valErr)
	}

	closureOverlap := slicesOverlap(existingClosure, repClosure)
	independent := !closureOverlap &&
		repRec.Session.ID != artifact.OriginSessionID &&
		!hasProvenanceLineage(artifact.Precedent.Schema.ProvenanceSessions, artifact.Precedent.Schema.OriginLineageRoots, repRec.Session.ID, repLineage)
	if req.RequireIndependent && !independent {
		return ReplicationOutcome{}, fmt.Errorf("%w: origin=%s replication=%s", ErrReplicationNotIndependent, artifact.OriginSessionID, repRec.Session.ID)
	}

	schema := artifact.Precedent.Schema
	beforeLife := schema.State
	calls := monitor.Calls(repRec.Session)

	// 1. Causal Step A: Locate an observed domain failure matching the schema signature / error class.
	failSeq, repFailCmd := findMatchingFailureSeqAndCmd(calls, repSteps, schema.Signature, artifact.Precedent.ErrorClass)
	if failSeq <= 0 {
		return ReplicationOutcome{
			SessionID:             repRec.Session.ID,
			IndependentLineage:    independent,
			FailureMatched:        false,
			ProbeMatched:          false,
			ProbeReason:           "no_matching_domain_failure",
			VerdictStatus:         "unrelated_no_matching_failure",
			LifecycleBefore:       beforeLife,
			LifecycleAfter:        beforeLife,
			VerificationPassCount: artifact.Precedent.VerificationPassCount,
			CrossScopeRevalidated: artifact.Precedent.CrossScopeRevalidated,
		}, nil
	}

	// Determine expected probe & repair target paths so unrelated file edits (e.g., notes.py)
	// NEVER qualify as attempting the learned repair (Sol R2 P1-1).
	expectedProbeTool := strings.TrimSpace(schema.Probe.Tool)
	expectedProbePath := ""
	if schema.Probe.ProbeArgs != nil {
		if pv, ok := schema.Probe.ProbeArgs.Args["path"]; ok && pv.Kind == ProbeArgString {
			expectedProbePath = strings.TrimSpace(pv.String)
		}
	}
	allowedRepairPaths := slices.Clone(artifact.OriginRepairPaths)
	if len(allowedRepairPaths) == 0 && expectedProbePath != "" {
		allowedRepairPaths = []string{expectedProbePath}
	}

	requiredRecheckCmd := repFailCmd
	if requiredRecheckCmd == "" {
		requiredRecheckCmd = artifact.OriginFailureCommand
	}

	// 2. Causal Step B: Require a SUCCESSFUL edit targeting the learned repair path strictly AFTER failSeq.
	var (
		firstRepairSeq  int64
		lastMutatingSeq int64
		repairAttempted bool
	)
	for _, c := range calls {
		if c.Seq <= failSeq || c.NotStarted {
			continue
		}
		if editTools[c.Tool] {
			if c.Outcome == monitor.OK {
				matchesTarget := len(allowedRepairPaths) == 0
				if !matchesTarget {
					if cp, ok := extractStrictJSONPath(c.RawArgs); ok && cp != "" && slices.Contains(allowedRepairPaths, cp) {
						matchesTarget = true
					}
				}
				if matchesTarget {
					if firstRepairSeq == 0 {
						firstRepairSeq = c.Seq
					}
					repairAttempted = true
				}
			}
			if repairAttempted && c.Seq > lastMutatingSeq {
				lastMutatingSeq = c.Seq
			}
		} else if c.Mutating && !isReadOnlyRepairCommand(c) && repairAttempted {
			if cmd, ok := extractStrictJSONCommand(c.RawArgs); ok && requiredRecheckCmd != "" && cmd == requiredRecheckCmd {
				continue
			}
			if c.Seq > lastMutatingSeq {
				lastMutatingSeq = c.Seq
			}
		}
	}

	// 3. Causal Step C: Collect ONLY successful read-only probe outputs matching the schema's probe
	// tool (and target path when structured) strictly AFTER failSeq and BEFORE firstRepairSeq.
	var probeChunks []string
	for _, c := range calls {
		if c.Seq <= failSeq || c.NotStarted || c.Outcome != monitor.OK {
			continue
		}
		if firstRepairSeq > 0 && c.Seq >= firstRepairSeq {
			break
		}
		if !readProbeTools[c.Tool] || strings.TrimSpace(c.Result) == "" {
			continue
		}
		if expectedProbeTool != "" && c.Tool != expectedProbeTool {
			continue
		}
		if expectedProbePath != "" {
			if callPath, ok := extractStrictJSONPath(c.RawArgs); ok && callPath != "" && callPath != expectedProbePath {
				continue
			}
		}
		probeChunks = append(probeChunks, c.Result)
	}
	probeOut := strings.Join(probeChunks, "\n")

	// Allow counterexample cue attribution even when schema was already demoted to SchemaNeedsRevision
	// (Carbon R1 P2-3), while keeping positive promotion strictly gated on Candidate/Validated below.
	evalSchema := *schema
	if beforeLife == SchemaNeedsRevision {
		evalSchema.State = SchemaCandidate
	}
	probeMatched, probeReason := EvaluateDisambiguatingProbe(evalSchema, probeOut, req.ContextSummary)

	if !probeMatched {
		return ReplicationOutcome{
			SessionID:             repRec.Session.ID,
			IndependentLineage:    independent,
			FailureMatched:        true,
			ProbeMatched:          false,
			ProbeReason:           probeReason,
			RepairAttempted:       repairAttempted,
			VerdictStatus:         "inapplicable_probe_mismatch",
			LifecycleBefore:       beforeLife,
			LifecycleAfter:        beforeLife,
			VerificationPassCount: artifact.Precedent.VerificationPassCount,
			CrossScopeRevalidated: artifact.Precedent.CrossScopeRevalidated,
		}, nil
	}
	if !repairAttempted {
		return ReplicationOutcome{
			SessionID:             repRec.Session.ID,
			IndependentLineage:    independent,
			FailureMatched:        true,
			ProbeMatched:          true,
			ProbeReason:           probeReason,
			RepairAttempted:       false,
			VerdictStatus:         "unknown",
			LifecycleBefore:       beforeLife,
			LifecycleAfter:        beforeLife,
			VerificationPassCount: artifact.Precedent.VerificationPassCount,
			CrossScopeRevalidated: artifact.Precedent.CrossScopeRevalidated,
		}, nil
	}

	// 4. Causal Step D: Determine authoritative post-repair verdict strictly AFTER lastMutatingSeq,
	// binding BOTH positive and negative verdicts to the failing obligation and keeping UNKNOWN
	// strictly distinct from FAILED (Sol R2 P1-1, Sol R3 P1-1).
	verdict, verifySeq := evaluatePostRepairVerdict(repRec, repSteps, calls, firstRepairSeq, lastMutatingSeq, schema.Signature, artifact.Precedent.ErrorClass, requiredRecheckCmd)
	if verdict == "unknown" {
		// Missing verification is UNKNOWN, NOT a failure: do NOT promote AND do NOT create an L2 conflict!
		return ReplicationOutcome{
			SessionID:             repRec.Session.ID,
			IndependentLineage:    independent,
			FailureMatched:        true,
			ProbeMatched:          true,
			ProbeReason:           probeReason,
			RepairAttempted:       true,
			VerdictStatus:         "unknown",
			VerifiedSuccess:       false,
			LifecycleBefore:       beforeLife,
			LifecycleAfter:        beforeLife,
			VerificationPassCount: artifact.Precedent.VerificationPassCount,
			CrossScopeRevalidated: artifact.Precedent.CrossScopeRevalidated,
		}, nil
	}

	verifiedSuccess := verdict == "passed"
	// Positive promotion is forbidden once a schema is already in SchemaNeedsRevision / SchemaRejected.
	if verifiedSuccess && beforeLife != SchemaCandidate && beforeLife != SchemaValidated {
		return ReplicationOutcome{
			SessionID:             repRec.Session.ID,
			IndependentLineage:    independent,
			FailureMatched:        true,
			ProbeMatched:          true,
			ProbeReason:           "ineligible_schema_state:" + string(beforeLife),
			RepairAttempted:       true,
			VerdictStatus:         "passed",
			VerifiedSuccess:       true,
			LifecycleBefore:       beforeLife,
			LifecycleAfter:        beforeLife,
			VerificationPassCount: artifact.Precedent.VerificationPassCount,
			CrossScopeRevalidated: artifact.Precedent.CrossScopeRevalidated,
		}, nil
	}

	obsAt := provenRecordAvailability(repRec)
	ceBefore := len(schema.Counterexamples)

	ApplyInterventionalFeedbackWithPolicy(schema, InterventionalFeedback{
		SessionID:             repRec.Session.ID,
		LineageRoot:           repLineage,
		ProbeMatched:          true,
		RepairAttempted:       true,
		VerifiedSuccess:       verifiedSuccess,
		DistinguishingContext: req.DistinguishingContext,
		ObservedAt:            obsAt,
		NullArmBaselineMean:   req.NullArmBaseline,
	})

	afterLife := schema.State
	ceRecorded := len(schema.Counterexamples) > ceBefore
	obsRef := fmt.Sprintf("%s:%d", repRec.Session.ID, verifySeq)
	if artifact.ObservedRefs == nil {
		artifact.ObservedRefs = make(map[string]bool)
	}
	artifact.ObservedRefs[obsRef] = true
	if obsAt.After(artifact.Precedent.AvailableAt) {
		artifact.Precedent.AvailableAt = obsAt
	}

	// Monotonically sync AvoidWhenCues from the updated schema.
	for _, aw := range schema.AvoidWhen {
		if aw != "" && !slices.Contains(artifact.Precedent.AvoidWhenCues, aw) {
			artifact.Precedent.AvoidWhenCues = append(artifact.Precedent.AvoidWhenCues, aw)
		}
	}

	out := ReplicationOutcome{
		SessionID:              repRec.Session.ID,
		IndependentLineage:     independent,
		FailureMatched:         true,
		ProbeMatched:           true,
		ProbeReason:            probeReason,
		RepairAttempted:        true,
		VerdictStatus:          verdict,
		VerifiedSuccess:        verifiedSuccess,
		LifecycleBefore:        beforeLife,
		LifecycleAfter:         afterLife,
		CounterexampleRecorded: ceRecorded,
	}

	if verifiedSuccess && independent {
		artifact.Precedent.VerificationPassCount++
		if !slices.Contains(artifact.ReplicatedSessions, repRec.Session.ID) {
			artifact.ReplicatedSessions = append(artifact.ReplicatedSessions, repRec.Session.ID)
		}
		// Publish the FULL source closure (including derived provenance sources) into EpistemicItem.
		for _, sid := range repClosure {
			if !slices.Contains(artifact.Precedent.EpistemicItem.ProvenanceSessions, sid) {
				artifact.Precedent.EpistemicItem.ProvenanceSessions = append(artifact.Precedent.EpistemicItem.ProvenanceSessions, sid)
			}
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
	} else if !verifiedSuccess {
		// Authoritative post-repair failure triggers L2 epistemic revision via a competing Polarity=-1
		// EpistemicItem carrying the FULL replication provenance closure.
		if !slices.Contains(artifact.CounterexampleSessions, repRec.Session.ID) {
			artifact.CounterexampleSessions = append(artifact.CounterexampleSessions, repRec.Session.ID)
		}
		conflictID := fmt.Sprintf("%s_counterexample_%d", artifact.Precedent.CandidateID, len(artifact.CompetingEpistemicItems)+1)
		artifact.CompetingEpistemicItems = append(artifact.CompetingEpistemicItems, EpistemicItem{
			ID:                 conflictID,
			ClaimKey:           artifact.Precedent.EpistemicItem.ClaimKey,
			Version:            artifact.Precedent.CandidateVersion,
			ProvenanceSessions: slices.Clone(repClosure),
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

func decodeStrictJSONObjectNoDupKeys(raw json.RawMessage) (map[string]any, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, false
	}
	obj, ok := parseJSONObjectNoDup(dec)
	if !ok {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return obj, true
}

func parseJSONObjectNoDup(dec *json.Decoder) (map[string]any, bool) {
	obj := make(map[string]any)
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, ok := kt.(string)
		if !ok {
			return nil, false
		}
		if _, dup := obj[key]; dup {
			return nil, false
		}
		val, ok := parseJSONValueNoDup(dec)
		if !ok {
			return nil, false
		}
		obj[key] = val
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	endDelim, ok := endTok.(json.Delim)
	if !ok || endDelim != '}' {
		return nil, false
	}
	return obj, true
}

func parseJSONValueNoDup(dec *json.Decoder) (any, bool) {
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if d, ok := tok.(json.Delim); ok {
		switch d {
		case '{':
			return parseJSONObjectNoDup(dec)
		case '[':
			var arr []any
			for dec.More() {
				v, ok := parseJSONValueNoDup(dec)
				if !ok {
					return nil, false
				}
				arr = append(arr, v)
			}
			endTok, err := dec.Token()
			if err != nil {
				return nil, false
			}
			if ed, ok := endTok.(json.Delim); !ok || ed != ']' {
				return nil, false
			}
			return arr, true
		default:
			return nil, false
		}
	}
	return tok, true
}

func isStrictJSONObject(raw json.RawMessage) bool {
	_, ok := decodeStrictJSONObjectNoDupKeys(raw)
	return ok
}

func extractStrictJSONPath(raw json.RawMessage) (string, bool) {
	obj, ok := decodeStrictJSONObjectNoDupKeys(raw)
	if !ok {
		return "", false
	}
	p, ok := obj["path"].(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(p), true
}

func extractStrictJSONCommand(raw json.RawMessage) (string, bool) {
	obj, ok := decodeStrictJSONObjectNoDupKeys(raw)
	if !ok {
		return "", false
	}
	cmd, ok := obj["command"].(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(cmd), true
}

func deriveGroundedPreconditions(calls []monitor.Call, firstRepairSeq int64) []knowledge.Assertion {
	var out []knowledge.Assertion
	seen := make(map[string]struct{})
	for _, c := range calls {
		// Derive workspace file-presence assertions ONLY from committed, successful, PRE-REPAIR
		// read-only observations (never from failed reads or write_file creation; Sol R2 P2-7).
		if c.NotStarted || c.Outcome != monitor.OK || !readProbeTools[c.Tool] {
			continue
		}
		if firstRepairSeq > 0 && c.Seq >= firstRepairSeq {
			continue
		}
		p, ok := extractStrictJSONPath(c.RawArgs)
		if !ok || p == "" {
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

func matchesLearnedFailureText(sig StructuralSignature, expectedErrClass string, candidates ...string) bool {
	wantFamily := strings.ToLower(strings.TrimSpace(sig.ErrorFamily))
	wantClass := strings.ToLower(strings.TrimSpace(expectedErrClass))
	wantExcHead := extractSpecificErrorHead(wantClass)
	if wantExcHead == "" {
		wantExcHead = extractSpecificErrorHead(wantFamily)
	}
	for _, raw := range candidates {
		low := strings.ToLower(strings.TrimSpace(raw))
		if low == "" {
			continue
		}
		if wantClass != "" && (low == wantClass || strings.Contains(low, wantClass)) {
			return true
		}
		if wantFamily != "" && (low == wantFamily || strings.Contains(low, wantFamily)) {
			return true
		}
		if wantExcHead != "" && strings.Contains(low, wantExcHead) {
			return true
		}
	}
	return false
}

func findMatchingFailureSeqAndCmd(calls []monitor.Call, steps []ACIStepInput, sig StructuralSignature, expectedErrClass string) (int64, string) {
	for _, c := range calls {
		if c.NotStarted || c.Outcome != monitor.Failed {
			continue
		}
		dc := monitor.DiagnosticClass(c)
		if matchesLearnedFailureText(sig, expectedErrClass, dc, c.Result) {
			cmd, _ := extractStrictJSONCommand(c.RawArgs)
			return c.Seq, cmd
		}
	}
	for _, st := range steps {
		if st.FailureState == ObsTrue && st.FailureKind == ACIFailureDomain && st.EvidenceAudit != nil && st.EvidenceAudit.MaxCommittedSeq > 0 {
			if matchesLearnedFailureText(sig, expectedErrClass, st.ErrorClass, st.ProblemKey, st.ErrorDetail) {
				return st.EvidenceAudit.MaxCommittedSeq, ""
			}
		}
	}
	return 0, ""
}

func extractSpecificErrorHead(classStr string) string {
	idx := strings.IndexByte(classStr, ':')
	if idx <= 0 {
		return ""
	}
	head := strings.TrimSpace(classStr[:idx])
	if len(head) < 6 {
		return ""
	}
	switch head {
	case "error", "failed", "failure", "domain_error", "runtime", "exception", "stderr":
		return ""
	}
	return head
}

func evaluatePostRepairVerdict(
	repRec *PublicSessionRecord,
	steps []ACIStepInput,
	calls []monitor.Call,
	firstRepairSeq, lastMutatingSeq int64,
	sig StructuralSignature,
	expectedErrClass string,
	requiredRecheckCmd string,
) (verdict string, verifySeq int64) {
	tsByVersion := make(map[int64]*PublicTaskStateSnapshot)
	if repRec != nil {
		for i := range repRec.TaskStates {
			ts := &repRec.TaskStates[i]
			tsByVersion[ts.Version] = ts
		}
	}
	var dbPath, sessionID string
	if repRec != nil && repRec.Session != nil {
		dbPath = strings.TrimSpace(repRec.Session.Source)
		sessionID = strings.TrimSpace(repRec.Session.ID)
	}
	lastMutAt := callAtBySeq(calls, lastMutatingSeq)
	var (
		hasPassed       bool
		passedSeq       int64
		passedStepAt    time.Time
		hasAuthoritFail bool
		failedSeq       int64
		failedAt        time.Time
		failedStepAt    time.Time
		failedCheckIDs  []string
	)
	for _, st := range steps {
		if st.EvidenceAudit == nil || st.EvidenceAudit.MaxCommittedSeq <= 0 {
			continue
		}
		seq := st.EvidenceAudit.MaxCommittedSeq
		if seq < firstRepairSeq {
			continue
		}
		switch st.VerifyPassedState {
		case ObsTrue:
			if st.VerifyPassed && st.EvidenceAudit.TaskStateVersion > 0 && seq >= lastMutatingSeq {
				hasPassed = true
				passedSeq = seq
				passedStepAt = time.Time{}
				if ts, ok := tsByVersion[st.EvidenceAudit.TaskStateVersion]; ok && ts != nil && !ts.CreatedAt.IsZero() {
					passedStepAt = ts.CreatedAt
				}
				hasAuthoritFail = false
				failedSeq = 0
				failedAt = time.Time{}
				failedStepAt = time.Time{}
				failedCheckIDs = nil
			}
		case ObsFalse:
			hasPassed = false
			passedSeq = 0
			passedStepAt = time.Time{}
			// Bind negative verification verdicts to the failing obligation (Sol R3–R14):
			//  - an unrelated semantic completion gate failure (e.g., other_broken.py) stays UNKNOWN;
			//  - a closed runtime gate failure (status='failed') of the exact learned command AFTER an
			//    earlier passing tool rerun supersedes that rerun and records the counterexample;
			//  - a gate timeout/infra error (status='error') or non-closed attempt stays distinct from
			//    'failed' and NEVER creates a false counterexample or L2 conflict;
			//  - supersession clears a prior failure ONLY when the later gate decision binds to the
			//    SAME obligation (or is an unapproved/unbound gate decision), NEVER when an unrelated
			//    check fails or times out in a separate closed episode (Sol R14 P1-2 & P1-3).
			if seq >= lastMutatingSeq {
				bound, evAt, matchedChecks, superseded := verificationFailureBoundToObligation(dbPath, sessionID, tsByVersion, st, calls, lastMutatingSeq, lastMutAt, seq, sig, expectedErrClass, requiredRecheckCmd, failedCheckIDs)
				if bound {
					hasAuthoritFail = true
					failedSeq = seq
					failedAt = evAt
					failedStepAt = evAt
					if st.EvidenceAudit.TaskStateVersion > 0 {
						if ts, ok := tsByVersion[st.EvidenceAudit.TaskStateVersion]; ok && ts != nil && !ts.CreatedAt.IsZero() {
							failedStepAt = ts.CreatedAt
						}
					}
					failedCheckIDs = matchedChecks
				} else if superseded {
					// A later non-closed (scope_changed/open/interrupted), non-domain error
					// (error/spec_unapproved), or passing gate/recheck attempt bound to THIS
					// obligation supersedes any earlier recorded failure in attempt order
					// (Sol R13 P1-2, Sol R14 P1-2 & P1-3).
					hasAuthoritFail = false
					failedSeq = 0
					failedAt = time.Time{}
					failedStepAt = time.Time{}
					failedCheckIDs = nil
				} else {
					if out, passSeq, passAt, ok := latestRecheckOutcome(calls, lastMutatingSeq, seq, requiredRecheckCmd); ok && out == monitor.OK && passSeq > failedSeq && (failedAt.IsZero() || (!passAt.IsZero() && passAt.After(failedAt))) {
						hasAuthoritFail = false
						failedSeq = 0
						failedAt = time.Time{}
						failedStepAt = time.Time{}
						failedCheckIDs = nil
					}
				}
			}
		default:
			if st.EditActionDelta > 0 && hasPassed {
				hasPassed = false
				passedSeq = 0
				passedStepAt = time.Time{}
			}
			// Without an authoritative VerificationRecord=failed, ONLY a post-repair domain failure
			// matching the learned failure signature counts as a counterexample failure (unrelated
			// errors stay UNKNOWN and never emit spurious L2 conflicts; Sol R2 P1-1). If the exact
			// learned command already passed on its latest post-edit run, a different command
			// raising the same exception class must NOT override that passing rerun (Sol R6 P1-2).
			if st.FailureState == ObsTrue && st.FailureKind == ACIFailureDomain && seq > lastMutatingSeq {
				if out, _, _, ok := latestRecheckOutcome(calls, lastMutatingSeq, seq, requiredRecheckCmd); ok && out == monitor.OK {
					break
				}
				if matchesLearnedFailureText(sig, expectedErrClass, st.ErrorClass, st.ProblemKey, st.ErrorDetail) {
					hasPassed = false
					passedSeq = 0
					passedStepAt = time.Time{}
					hasAuthoritFail = true
					failedCheckIDs = nil
					if callSeq := latestMatchingFailureCallSeq(calls, lastMutatingSeq, seq, sig, expectedErrClass); callSeq > 0 {
						failedSeq = callSeq
						failedAt = callAtBySeq(calls, callSeq)
						failedStepAt = failedAt
					} else {
						failedSeq = seq
						failedAt = time.Time{}
						failedStepAt = time.Time{}
					}
				}
			}
		}
	}
	if hasPassed && passedSeq > 0 {
		for _, c := range calls {
			if c.Seq > passedSeq && !c.NotStarted && (c.Mutating || editTools[c.Tool]) {
				return "unknown", 0
			}
		}
		passedAt := passedStepAt
		// If the original failing obligation had an explicit command, verify that the LATEST
		// post-lastMutatingSeq execution (comparing closed runtime gate eval_results vs tool
		// calls in causal timestamp order) explicitly PASSED (Sol R2 P1-1, Sol R5 P1-3,
		// Sol R8 P1-3, Sol R9 P1-4). Both 'failed' and 'error' (timeout) stay unknown.
		if strings.TrimSpace(requiredRecheckCmd) != "" {
			toolOut, _, toolAt, toolFound := latestRecheckOutcome(calls, lastMutatingSeq, passedSeq, requiredRecheckCmd)
			gateStatus, gateAt, _, gateFound := latestGateEvalOutcomeForCommand(dbPath, sessionID, lastMutAt, time.Time{}, requiredRecheckCmd)
			if gateFound && (!toolFound || (!gateAt.IsZero() && (toolAt.IsZero() || !gateAt.Before(toolAt)))) {
				if gateStatus != "passed" {
					return "unknown", 0
				}
				if !gateAt.IsZero() && (passedAt.IsZero() || gateAt.After(passedAt)) {
					passedAt = gateAt
				}
			} else if !toolFound || toolOut != monitor.OK {
				return "unknown", 0
			} else if !toolAt.IsZero() && (passedAt.IsZero() || toolAt.After(passedAt)) {
				passedAt = toolAt
			}
		}
		// Symmetrically guard positive verdicts against later unapproved/unbound committed
		// completion-gate decisions (e.g. host revoked check approval -> spec_unapproved, or
		// cancellation/deadline after a completion proposal entered the gate; Sol R15 P1-2,
		// Sol R16 P1) so a stale earlier pass can NEVER promote the schema.
		if laterUnboundOrUnapprovedGateDecision(dbPath, sessionID, repRec, passedSeq, passedStepAt, passedAt) {
			return "unknown", 0
		}
		return "passed", passedSeq
	}
	if hasAuthoritFail && failedSeq > 0 {
		// A strictly later passing rerun of the exact learned failure command (with no
		// intervening edit and no subsequent closed runtime gate 'failed' of that command),
		// a later non-closed/error/passing runtime gate decision bound to THIS obligation,
		// OR a later unapproved/unbound/gate-interrupted committed completion-gate decision
		// (e.g. host revoked check approval -> spec_unapproved or cancelled/deadline in-check;
		// Sol R14 P1-2, Sol R16 P1) supersedes the earlier failure in attempt order (Sol R5–R16).
		gateStatus, gateAt, _, gateFound := latestGateEvalOutcomeForCommand(dbPath, sessionID, lastMutAt, time.Time{}, requiredRecheckCmd)
		if out, passSeq, passAt, ok := latestRecheckOutcome(calls, lastMutatingSeq, 0, requiredRecheckCmd); ok && out == monitor.OK && passSeq > failedSeq {
			if failedAt.IsZero() || (!passAt.IsZero() && passAt.After(failedAt)) {
				if !(gateFound && gateStatus == "failed" && !gateAt.IsZero() && (passAt.IsZero() || !gateAt.Before(passAt))) {
					return "unknown", 0
				}
			}
		}
		if gateFound && (gateStatus == "passed" || gateStatus == "error" || gateStatus == "non_closed") && !gateAt.IsZero() && (failedAt.IsZero() || !gateAt.Before(failedAt)) {
			return "unknown", 0
		}
		if strings.TrimSpace(requiredRecheckCmd) == "" && len(failedCheckIDs) > 0 &&
			boundChecksSupersededInEvalResults(dbPath, sessionID, lastMutAt, failedAt, failedCheckIDs) {
			return "unknown", 0
		}
		if laterUnboundOrUnapprovedGateDecision(dbPath, sessionID, repRec, failedSeq, failedStepAt, failedAt) {
			return "unknown", 0
		}
		return "failed", failedSeq
	}
	return "unknown", 0
}

func callAtBySeq(calls []monitor.Call, seq int64) time.Time {
	if seq <= 0 {
		return time.Time{}
	}
	for _, c := range calls {
		if c.Seq == seq {
			return c.At
		}
	}
	return time.Time{}
}

func latestMatchingFailureCallSeq(calls []monitor.Call, lastMutatingSeq, maxSeq int64, sig StructuralSignature, expectedErrClass string) int64 {
	var best int64
	for _, c := range calls {
		if c.Seq <= lastMutatingSeq || c.NotStarted || c.Outcome != monitor.Failed {
			continue
		}
		if maxSeq > 0 && c.Seq > maxSeq {
			continue
		}
		dc := monitor.DiagnosticClass(c)
		if matchesLearnedFailureText(sig, expectedErrClass, dc, c.Result) && c.Seq > best {
			best = c.Seq
		}
	}
	return best
}

func latestRecheckOutcome(calls []monitor.Call, lastMutatingSeq, maxSeq int64, requiredRecheckCmd string) (outcome monitor.Outcome, seq int64, at time.Time, found bool) {
	reqCmd := strings.TrimSpace(requiredRecheckCmd)
	if reqCmd == "" {
		return 0, 0, time.Time{}, false
	}
	for _, c := range calls {
		if c.Seq <= lastMutatingSeq || c.NotStarted {
			continue
		}
		if maxSeq > 0 && c.Seq > maxSeq {
			continue
		}
		if cmd, ok := extractStrictJSONCommand(c.RawArgs); ok && cmd == reqCmd {
			if !found || c.Seq >= seq {
				outcome = c.Outcome
				seq = c.Seq
				at = c.At
				found = true
			}
		}
	}
	return outcome, seq, at, found
}

// latestGateEvalOutcomeForCommand inspects Core's persisted `eval_results` (strictly closed
// runtime evaluations: `episode_status = 'closed' AND provenance = 'runtime'`) and content-addressed
// `artifacts(kind='log')` read-only to find the latest completion-gate execution whose structured
// command header line (line 1 written by internal/evaluator/run.go: `"$ " + spec.Command`, strictly
// before any stdout/stderr diagnostic text) matches requiredRecheckCmd verbatim. It preserves the
// exact Core status (`"passed"`, `"failed"`, or `"error"`) so timeouts/infra errors (`"error"`)
// are NEVER conflated with domain repair failures (`"failed"`) (Sol R7 P1-2, Sol R8 P1-3,
// Sol R9 P1-4).
func latestGateEvalOutcomeForCommand(dbPath, sessionID string, afterAt, beforeAt time.Time, requiredRecheckCmd string) (status string, at time.Time, checkID string, found bool) {
	reqCmd := strings.TrimSpace(requiredRecheckCmd)
	if reqCmd == "" || strings.TrimSpace(dbPath) == "" || strings.TrimSpace(sessionID) == "" {
		return "", time.Time{}, "", false
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return "", time.Time{}, "", false
	}
	defer db.Close()
	if !sqliteTableExists(db, "eval_results") || !sqliteTableExists(db, "artifacts") {
		return "", time.Time{}, "", false
	}
	// Do NOT filter episode_status='closed' in SQL: a newer non-closed row for the matched
	// command/check_id (e.g. scope_changed, spec_unapproved, interrupted) MUST supersede any
	// earlier closed outcome for THAT obligation, while unrelated checks in separate non-closed
	// episodes MUST NOT erase an obligation-bound outcome (Sol R12 P1-4, Sol R15 P1-1). Genuinely
	// unbound gate decisions (zero eval_results rows, e.g. revoked check approval) are handled
	// separately by laterUnboundOrUnapprovedGateDecision.
	rows, err := db.Query(`SELECT check_id, status, episode_status, artifacts_json, at FROM eval_results WHERE session_id = ? AND (work_unit_id IS NULL OR work_unit_id = '') AND provenance = 'runtime' ORDER BY seq ASC`, sessionID)
	if err != nil {
		return "", time.Time{}, "", false
	}
	defer rows.Close()
	var epStatus string
	for rows.Next() {
		var rowCheckID, rowStatus, artifactsJSON, rawAt string
		var rawEpStatus sql.NullString
		if err := rows.Scan(&rowCheckID, &rowStatus, &rawEpStatus, &artifactsJSON, &rawAt); err != nil {
			continue
		}
		evalAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawAt))
		if parseErr != nil {
			continue
		}
		if !afterAt.IsZero() && evalAt.Before(afterAt) {
			continue
		}
		if !beforeAt.IsZero() && evalAt.After(beforeAt) {
			continue
		}
		cid := strings.TrimSpace(rowCheckID)
		curEpStatus := strings.TrimSpace(rawEpStatus.String)
		matched := false
		var hashes []string
		if json.Unmarshal([]byte(artifactsJSON), &hashes) == nil && len(hashes) > 0 {
			for _, h := range hashes {
				var data []byte
				if qErr := db.QueryRow(`SELECT data FROM artifacts WHERE session_id = ? AND hash = ? AND kind = 'log'`, sessionID, h).Scan(&data); qErr != nil || len(data) == 0 {
					continue
				}
				firstLine := string(data)
				if nl := strings.IndexByte(firstLine, '\n'); nl >= 0 {
					firstLine = firstLine[:nl]
				}
				firstLine = strings.TrimRight(firstLine, "\r")
				if strings.HasPrefix(firstLine, "$ ") && strings.TrimSpace(strings.TrimPrefix(firstLine, "$ ")) == reqCmd {
					matched = true
					break
				}
			}
		} else if found && checkID != "" && cid == checkID {
			// A later artifact-less row (e.g. scope_changed/interrupted) for the exact same
			// check_id that ran reqCmd updates that check's status in attempt order.
			matched = true
		}
		if matched {
			status = strings.TrimSpace(rowStatus)
			checkID = cid
			epStatus = curEpStatus
			at = evalAt
			found = true
		}
	}
	if found && epStatus != "closed" {
		return "non_closed", at, checkID, true
	}
	return status, at, checkID, found
}

// inspectCurrentGateAttemptEvalRows reads top-level runtime completion-gate rows from Core's
// `eval_results` (`(work_unit_id IS NULL OR work_unit_id = '') AND provenance = 'runtime'`) in
// [afterAt, beforeAt] WITHOUT pre-filtering `episode_status = 'closed'` in SQL, selects the latest
// row per check_id (across ALL episode statuses) AND binds strictly to the latest gate episode_id
// (when present). If the latest row for a check in `gateChecks` (Verification.Attempts[len-1].Checks)
// has a non-closed episode_status (e.g. `scope_changed`, `interrupted`, `open`) or belongs to an
// earlier episode, it stays UNKNOWN and NEVER falls back to an older closed failure row (Sol R10
// P1-5, Sol R11 P1-5, Sol R12 P1-4).
func inspectCurrentGateAttemptEvalRows(dbPath, sessionID string, afterAt, beforeAt time.Time, gateChecks []string) (failedLogsByCheck map[string][]string, stateByCheck map[string]string, latestFailedAt time.Time, hasNonDomainErr bool, totalRows int) {
	if strings.TrimSpace(dbPath) == "" || strings.TrimSpace(sessionID) == "" || len(gateChecks) == 0 {
		return nil, nil, time.Time{}, false, 0
	}
	allowed := make(map[string]bool, len(gateChecks))
	for _, cid := range gateChecks {
		if t := strings.TrimSpace(cid); t != "" {
			allowed[t] = true
		}
	}
	if len(allowed) == 0 {
		return nil, nil, time.Time{}, false, 0
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return nil, nil, time.Time{}, false, 0
	}
	defer db.Close()
	if !sqliteTableExists(db, "eval_results") {
		return nil, nil, time.Time{}, false, 0
	}
	hasArtifacts := sqliteTableExists(db, "artifacts")
	rows, err := db.Query(`SELECT check_id, status, episode_id, episode_status, artifacts_json, at FROM eval_results WHERE session_id = ? AND (work_unit_id IS NULL OR work_unit_id = '') AND provenance = 'runtime' ORDER BY seq ASC`, sessionID)
	if err != nil {
		return nil, nil, time.Time{}, false, 0
	}
	defer rows.Close()
	type latestRow struct {
		status        string
		episodeID     string
		episodeStatus string
		artifactsJSON string
		at            time.Time
	}
	latestByCheck := make(map[string]latestRow, len(allowed))
	latestEpisodeID := ""
	for rows.Next() {
		var checkID, rowStatus, artifactsJSON, rawAt string
		var rawEpID, rawEpStatus sql.NullString
		if err := rows.Scan(&checkID, &rowStatus, &rawEpID, &rawEpStatus, &artifactsJSON, &rawAt); err != nil {
			continue
		}
		evalAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawAt))
		if parseErr != nil {
			continue
		}
		if !afterAt.IsZero() && evalAt.Before(afterAt) {
			continue
		}
		if !beforeAt.IsZero() && evalAt.After(beforeAt) {
			continue
		}
		epID := strings.TrimSpace(rawEpID.String)
		if epID != "" {
			latestEpisodeID = epID
		}
		cid := strings.TrimSpace(checkID)
		if !allowed[cid] {
			continue
		}
		latestByCheck[cid] = latestRow{
			status:        strings.TrimSpace(rowStatus),
			episodeID:     epID,
			episodeStatus: strings.TrimSpace(rawEpStatus.String),
			artifactsJSON: artifactsJSON,
			at:            evalAt,
		}
	}
	totalRows = len(latestByCheck)
	failedLogsByCheck = make(map[string][]string)
	stateByCheck = make(map[string]string, len(latestByCheck))
	for cid, lr := range latestByCheck {
		if latestEpisodeID != "" && lr.episodeID != latestEpisodeID {
			hasNonDomainErr = true
			stateByCheck[cid] = "non_closed_or_error"
			continue
		}
		if lr.episodeStatus != "closed" {
			hasNonDomainErr = true
			stateByCheck[cid] = "non_closed_or_error"
			continue
		}
		switch lr.status {
		case "failed":
			stateByCheck[cid] = "closed_failed"
			if lr.at.After(latestFailedAt) {
				latestFailedAt = lr.at
			}
			if hasArtifacts {
				var hashes []string
				if json.Unmarshal([]byte(lr.artifactsJSON), &hashes) == nil {
					for _, h := range hashes {
						var data []byte
						if qErr := db.QueryRow(`SELECT data FROM artifacts WHERE session_id = ? AND hash = ? AND kind = 'log'`, sessionID, h).Scan(&data); qErr == nil && len(data) > 0 {
							failedLogsByCheck[cid] = append(failedLogsByCheck[cid], string(data))
						}
					}
				}
			}
		case "passed":
			stateByCheck[cid] = "closed_passed"
		case "error", "spec_unapproved":
			hasNonDomainErr = true
			stateByCheck[cid] = "non_closed_or_error"
		default:
			stateByCheck[cid] = "non_closed_or_error"
		}
	}
	return failedLogsByCheck, stateByCheck, latestFailedAt, hasNonDomainErr, totalRows
}

// boundChecksSupersededInEvalResults returns true ONLY when every check_id in failedCheckIDs has a
// latest top-level runtime eval_results row at or after failedAt whose state is no longer a closed
// domain failure (i.e. passed, error, spec_unapproved, or non-closed episode_status such as
// scope_changed/interrupted/open). A later closed episode containing ONLY unrelated checks (even if
// they timed out with status='error') has zero rows for failedCheckIDs and therefore NEVER erases a
// valid commandless counterexample (Sol R14 P1-3).
func boundChecksSupersededInEvalResults(dbPath, sessionID string, afterAt, failedAt time.Time, failedCheckIDs []string) bool {
	if strings.TrimSpace(dbPath) == "" || strings.TrimSpace(sessionID) == "" || len(failedCheckIDs) == 0 {
		return false
	}
	bound := make(map[string]bool, len(failedCheckIDs))
	for _, cid := range failedCheckIDs {
		if t := strings.TrimSpace(cid); t != "" {
			bound[t] = true
		}
	}
	if len(bound) == 0 {
		return false
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return false
	}
	defer db.Close()
	if !sqliteTableExists(db, "eval_results") {
		return false
	}
	rows, err := db.Query(`SELECT check_id, status, episode_status, at FROM eval_results WHERE session_id = ? AND (work_unit_id IS NULL OR work_unit_id = '') AND provenance = 'runtime' ORDER BY seq ASC`, sessionID)
	if err != nil {
		return false
	}
	defer rows.Close()
	type checkRow struct {
		status   string
		epStatus string
		at       time.Time
	}
	latest := make(map[string]checkRow, len(bound))
	for rows.Next() {
		var checkID, rowStatus, rawAt string
		var rawEpStatus sql.NullString
		if err := rows.Scan(&checkID, &rowStatus, &rawEpStatus, &rawAt); err != nil {
			continue
		}
		cid := strings.TrimSpace(checkID)
		if !bound[cid] {
			continue
		}
		evalAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawAt))
		if parseErr != nil {
			continue
		}
		if !afterAt.IsZero() && evalAt.Before(afterAt) {
			continue
		}
		latest[cid] = checkRow{
			status:   strings.TrimSpace(rowStatus),
			epStatus: strings.TrimSpace(rawEpStatus.String),
			at:       evalAt,
		}
	}
	if len(latest) == 0 {
		return false
	}
	anyUpdated := false
	for cid := range bound {
		lr, ok := latest[cid]
		if !ok {
			return false
		}
		if !failedAt.IsZero() && lr.at.Before(failedAt) {
			return false
		}
		if lr.epStatus == "closed" && lr.status == "failed" {
			return false
		}
		anyUpdated = true
	}
	return anyUpdated
}

type unsettledCompletionProposal struct {
	Seq       int64
	RunID     string
	Step      int64
	RequestID string
}

// VerificationGateState classifies a session's authoritative completion-gate state across all 7
// CORE-ACI-03 lifecycle states without guessing from error strings.
type VerificationGateState string

const (
	GateStateNotEntered      VerificationGateState = "not_entered"
	GateStateIncomplete      VerificationGateState = "entered_incomplete"
	GateStatePassed          VerificationGateState = "completed_passed"
	GateStateFailed          VerificationGateState = "completed_failed"
	GateStateHostCancelDeny VerificationGateState = "host_cancel_or_deny"
	GateStateTimeoutPaused  VerificationGateState = "timeout_pause_or_resume"
	GateStateStaleCrossRun  VerificationGateState = "stale_cross_run_or_obligation"
	GateStateLegacyUnknown  VerificationGateState = "unknown_legacy_no_gate_telemetry"
)

// VerificationGateObservation summarizes durable CORE-ACI-03 completion-gate telemetry for a session.
type VerificationGateObservation struct {
	SessionID               string                `json:"sessionId"`
	HasDurableGateTelemetry bool                  `json:"hasDurableGateTelemetry"`
	GateEnteredCount        int                   `json:"gateEnteredCount"`
	LatestGateAttemptID     string                `json:"latestGateAttemptId,omitempty"`
	LatestGateRunID         string                `json:"latestGateRunId,omitempty"`
	LatestGateStep          int64                 `json:"latestGateStep,omitempty"`
	LatestGateRequestID     string                `json:"latestGateRequestId,omitempty"`
	State                   VerificationGateState `json:"state"`
	StaleVerdictInvalidated bool                  `json:"staleVerdictInvalidated"`
}

type durableGateEntry struct {
	Cursor        int64
	JournalSeq    int64
	RunID         string
	Step          int64
	RequestID     string
	Attempt       int
	GateAttemptID string
	Phase         string
	At            time.Time
}

func loadDurableGateEntries(db *sql.DB, sessionID string) []durableGateEntry {
	if db == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	var entries []durableGateEntry
	idxByKey := make(map[string]int)
	entryKey := func(e durableGateEntry) string {
		return fmt.Sprintf("%s|%d|%s|%s", e.RunID, e.Step, e.RequestID, e.GateAttemptID)
	}
	if sqliteTableExists(db, "runtime_events") {
		rows, err := db.Query(`SELECT cursor, COALESCE(run_id, ''), event_json FROM runtime_events WHERE session_id = ? AND type = 'checks.gate_entered' ORDER BY cursor ASC`, sessionID)
		if err == nil {
			for rows.Next() {
				var (
					cursor   int64
					colRunID string
					evJSON   string
				)
				if rows.Scan(&cursor, &colRunID, &evJSON) != nil {
					continue
				}
				var env struct {
					At    time.Time       `json:"at"`
					RunID string          `json:"runId"`
					Data  json.RawMessage `json:"data"`
				}
				if json.Unmarshal([]byte(evJSON), &env) != nil {
					continue
				}
				var data struct {
					RunID         string `json:"runId"`
					Step          int64  `json:"step"`
					RequestID     string `json:"requestId"`
					Attempt       int    `json:"attempt"`
					GateAttemptID string `json:"gateAttemptId"`
					ID            string `json:"id"`
					Phase         string `json:"phase"`
				}
				_ = json.Unmarshal(env.Data, &data)
				rid := strings.TrimSpace(data.RunID)
				if rid == "" {
					rid = strings.TrimSpace(env.RunID)
				}
				if rid == "" {
					rid = strings.TrimSpace(colRunID)
				}
				gid := strings.TrimSpace(data.GateAttemptID)
				if gid == "" {
					gid = strings.TrimSpace(data.ID)
				}
				e := durableGateEntry{
					Cursor:        cursor,
					RunID:         rid,
					Step:          data.Step,
					RequestID:     strings.TrimSpace(data.RequestID),
					Attempt:       data.Attempt,
					GateAttemptID: gid,
					Phase:         strings.TrimSpace(data.Phase),
					At:            env.At,
				}
				k := entryKey(e)
				if _, exists := idxByKey[k]; !exists {
					idxByKey[k] = len(entries)
					entries = append(entries, e)
				}
			}
			rows.Close()
		}
	}
	if sqliteTableExists(db, "journal") {
		rows, err := db.Query(`SELECT seq, at, payload_json FROM journal WHERE event = 'checks.gate_entered' AND json_extract(payload_json, '$.sessionId') = ? ORDER BY seq ASC`, sessionID)
		if err == nil {
			for rows.Next() {
				var (
					seq         int64
					rawAt       string
					payloadJSON string
				)
				if rows.Scan(&seq, &rawAt, &payloadJSON) != nil {
					continue
				}
				var payload struct {
					RunID string `json:"runId"`
					Data  struct {
						RunID         string `json:"runId"`
						Step          int64  `json:"step"`
						RequestID     string `json:"requestId"`
						Attempt       int    `json:"attempt"`
						GateAttemptID string `json:"gateAttemptId"`
						ID            string `json:"id"`
						Phase         string `json:"phase"`
					} `json:"data"`
				}
				if json.Unmarshal([]byte(payloadJSON), &payload) != nil {
					continue
				}
				evAt, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawAt))
				rid := strings.TrimSpace(payload.Data.RunID)
				if rid == "" {
					rid = strings.TrimSpace(payload.RunID)
				}
				gid := strings.TrimSpace(payload.Data.GateAttemptID)
				if gid == "" {
					gid = strings.TrimSpace(payload.Data.ID)
				}
				e := durableGateEntry{
					JournalSeq:    seq,
					RunID:         rid,
					Step:          payload.Data.Step,
					RequestID:     strings.TrimSpace(payload.Data.RequestID),
					Attempt:       payload.Data.Attempt,
					GateAttemptID: gid,
					Phase:         strings.TrimSpace(payload.Data.Phase),
					At:            evAt,
				}
				k := entryKey(e)
				if idx, exists := idxByKey[k]; exists {
					entries[idx].JournalSeq = seq
					if entries[idx].At.IsZero() && !evAt.IsZero() {
						entries[idx].At = evAt
					}
				} else {
					idxByKey[k] = len(entries)
					entries = append(entries, e)
				}
			}
			rows.Close()
		}
	}
	slices.SortStableFunc(entries, func(a, b durableGateEntry) int {
		if a.JournalSeq > 0 && b.JournalSeq > 0 && a.JournalSeq != b.JournalSeq {
			if a.JournalSeq < b.JournalSeq {
				return -1
			}
			return 1
		}
		if a.Cursor > 0 && b.Cursor > 0 && a.Cursor != b.Cursor {
			if a.Cursor < b.Cursor {
				return -1
			}
			return 1
		}
		if !a.At.IsZero() && !b.At.IsZero() && !a.At.Equal(b.At) {
			if a.At.Before(b.At) {
				return -1
			}
			return 1
		}
		return 0
	})
	return entries
}

func gateEntryMatchesProposal(e durableGateEntry, prop unsettledCompletionProposal) bool {
	if prop.RequestID != "" && e.RequestID != "" && e.RequestID == prop.RequestID {
		return e.RunID == "" || prop.RunID == "" || e.RunID == prop.RunID
	}
	if prop.RunID != "" && e.RunID == prop.RunID {
		if prop.Step > 0 && e.Step > 0 {
			return e.Step == prop.Step
		}
		return prop.Step <= 0
	}
	return false
}

type gateEntryOutcome struct {
	Settled             bool
	StepRecorded        bool
	SpecUnapproved      bool
	SemanticUnverified  bool
	OutputLimit         bool
	BlockedFinal        bool
	SawVerificationGate bool
	VerificationPassed  bool
	VerificationExhaust bool
	SessionCompleted    bool
	HookDeniedFeedback  bool
	InterruptedKind     string
}

func runtimeEventsPrunedThrough(db *sql.DB, sessionID string) int64 {
	if db == nil || strings.TrimSpace(sessionID) == "" || !sqliteTableExists(db, "runtime_event_retention") {
		return 0
	}
	var pruned int64
	_ = db.QueryRow(`SELECT COALESCE((SELECT pruned_through FROM runtime_event_retention WHERE session_id = ?), 0)`, sessionID).Scan(&pruned)
	return pruned
}

func applyGateOutcomeEvent(out *gateEntryOutcome, evType string, rawData []byte) {
	switch strings.TrimSpace(evType) {
	case "checks.blocked_final":
		out.BlockedFinal = true
	case "verification.gate":
		var d struct {
			Passed    bool `json:"passed"`
			Exhausted bool `json:"exhausted"`
		}
		if json.Unmarshal(rawData, &d) == nil {
			out.SawVerificationGate = true
			out.VerificationPassed = d.Passed
			out.VerificationExhaust = d.Exhausted
		}
	case "session.complete":
		out.SessionCompleted = true
	case "hook.BeforeVerification", "hook.AfterVerification", "hook.Stop", "hook.Completion":
		var d struct {
			Decision string `json:"decision"`
		}
		if json.Unmarshal(rawData, &d) == nil && strings.TrimSpace(d.Decision) == "deny" {
			out.HookDeniedFeedback = true
		}
	case "session.failed":
		var d struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(rawData, &d) == nil {
			switch strings.TrimSpace(d.Kind) {
			case "spec_unapproved":
				out.SpecUnapproved = true
			case "semantic_unverified":
				out.SemanticUnverified = true
			}
		}
	case "session.interrupted":
		var d struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(rawData, &d) == nil {
			switch k := strings.TrimSpace(d.Kind); k {
			case "semantic_unverified":
				out.SemanticUnverified = true
			case "output_limit":
				out.OutputLimit = true
			case "cancelled", "deadline", "max_steps":
				out.InterruptedKind = k
			}
		}
	}
}

// inspectGateEntryOutcome determines whether a durable checks.gate_entered entry settled via
// agent_steps or durable post-entry gate/exit events (including checks.blocked_final +
// semantic_unverified on MaxRepairs exhaustion) vs being denied, interrupted (including post-event
// hook cancellation/deadline inside AfterVerification/Stop/Completion), or crashed mid-check.
// When ge.Cursor == 0 or runtime_event_retention pruned through ge.Cursor, it falls back to
// journal WHERE seq > ge.JournalSeq instead of scanning pre-gate runtime_events at cursor > 0.
func inspectGateEntryOutcome(db *sql.DB, sessionID string, ge durableGateEntry) gateEntryOutcome {
	var out gateEntryOutcome
	if db == nil || strings.TrimSpace(sessionID) == "" {
		return out
	}
	if sqliteTableExists(db, "agent_steps") {
		var exists int
		if ge.RequestID != "" {
			_ = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM agent_steps WHERE session_id = ? AND json_extract(json, '$.projection.requestId') = ?)`, sessionID, ge.RequestID).Scan(&exists)
		} else if ge.Step > 0 {
			_ = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM agent_steps WHERE session_id = ? AND step = ?)`, sessionID, ge.Step).Scan(&exists)
		}
		if exists != 0 {
			out.StepRecorded = true
		}
	}
	prunedThrough := runtimeEventsPrunedThrough(db, sessionID)
	scannedRuntimeEvents := false
	if ge.Cursor > 0 && ge.Cursor > prunedThrough && sqliteTableExists(db, "runtime_events") {
		var (
			rows *sql.Rows
			err  error
		)
		if ge.RunID != "" {
			rows, err = db.Query(`SELECT type, event_json FROM runtime_events WHERE session_id = ? AND run_id = ? AND cursor > ? ORDER BY cursor ASC`, sessionID, ge.RunID, ge.Cursor)
		} else {
			rows, err = db.Query(`SELECT type, event_json FROM runtime_events WHERE session_id = ? AND cursor > ? ORDER BY cursor ASC`, sessionID, ge.Cursor)
		}
		if err == nil {
			scannedRuntimeEvents = true
			for rows.Next() {
				var evType, evJSON string
				if rows.Scan(&evType, &evJSON) != nil {
					continue
				}
				if evType == "checks.gate_entered" || evType == "session.running" {
					break
				}
				var env struct {
					Data json.RawMessage `json:"data"`
				}
				_ = json.Unmarshal([]byte(evJSON), &env)
				applyGateOutcomeEvent(&out, evType, env.Data)
			}
			rows.Close()
		}
	}
	if !scannedRuntimeEvents && ge.JournalSeq > 0 && sqliteTableExists(db, "journal") {
		rows, err := db.Query(`SELECT event, payload_json FROM journal WHERE seq > ? AND json_extract(payload_json, '$.sessionId') = ? ORDER BY seq ASC`, ge.JournalSeq, sessionID)
		if err == nil {
			for rows.Next() {
				var evType, payloadJSON string
				if rows.Scan(&evType, &payloadJSON) != nil {
					continue
				}
				var env struct {
					RunID string          `json:"runId"`
					Data  json.RawMessage `json:"data"`
				}
				_ = json.Unmarshal([]byte(payloadJSON), &env)
				var dataRun struct {
					RunID string `json:"runId"`
				}
				_ = json.Unmarshal(env.Data, &dataRun)
				evRun := strings.TrimSpace(dataRun.RunID)
				if evRun == "" {
					evRun = strings.TrimSpace(env.RunID)
				}
				if evType == "session.running" || evType == "checks.gate_entered" {
					if ge.RunID == "" || evRun == "" || evRun == ge.RunID || evType == "session.running" {
						break
					}
				}
				if ge.RunID != "" && evRun != "" && evRun != ge.RunID {
					continue
				}
				applyGateOutcomeEvent(&out, evType, env.Data)
			}
			rows.Close()
		}
	}
	if out.StepRecorded {
		out.Settled = true
	} else if out.InterruptedKind != "cancelled" && out.InterruptedKind != "deadline" {
		if out.SessionCompleted || out.SemanticUnverified || out.OutputLimit ||
			(out.BlockedFinal && !out.SpecUnapproved) ||
			(out.SawVerificationGate && out.VerificationExhaust && !out.VerificationPassed) {
			out.Settled = true
		}
	}
	return out
}

func evalStatusRank(status string) int {
	switch strings.TrimSpace(status) {
	case "spec_unapproved":
		return 4
	case "error":
		return 3
	case "failed":
		return 2
	case "passed":
		return 1
	default:
		return 2
	}
}

func episodeStatusRank(epStatus string) int {
	switch strings.TrimSpace(epStatus) {
	case "spec_unapproved":
		return 3
	case "", "closed":
		return 1
	default:
		return 2
	}
}

// ClassifyVerificationGateState inspects durable Core SQLite telemetry (checks.gate_entered,
// eval_results, request_envelopes, agent_steps, runtime_events, journal, sessions) to classify a
// session across all 7 CORE-ACI-03 verification gate states without guessing from error strings.
func ClassifyVerificationGateState(dbPath, sessionID string) (VerificationGateObservation, error) {
	obs := VerificationGateObservation{SessionID: strings.TrimSpace(sessionID), State: GateStateNotEntered}
	if strings.TrimSpace(dbPath) == "" || obs.SessionID == "" {
		return obs, fmt.Errorf("verification gate: dbPath and sessionID are required")
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return obs, err
	}
	defer db.Close()

	entries := loadDurableGateEntries(db, obs.SessionID)
	obs.GateEnteredCount = len(entries)
	obs.HasDurableGateTelemetry = len(entries) > 0
	var firstLastRunAt time.Time
	if len(entries) > 0 {
		last := entries[len(entries)-1]
		obs.LatestGateAttemptID = last.GateAttemptID
		obs.LatestGateRunID = last.RunID
		obs.LatestGateStep = last.Step
		obs.LatestGateRequestID = last.RequestID
		for _, e := range entries {
			if e.RunID != "" && e.RunID == last.RunID && !e.At.IsZero() {
				if firstLastRunAt.IsZero() || e.At.Before(firstLastRunAt) {
					firstLastRunAt = e.At
				}
			}
		}
	}

	// Aggregate top-level runtime eval_results by the latest episode_id using worst-status precedence:
	// spec_unapproved > error > failed > passed (CORE-ACI-03 P1-1).
	type evalRowRec struct {
		seq      int64
		epID     string
		checkID  string
		status   string
		epStatus string
		at       time.Time
	}
	var (
		evalRows        []evalRowRec
		hasEval         bool
		latestEvalSt    string
		latestEvalEpSt  string
		latestEvalAt    time.Time
		hasPriorRunEval bool
		hasLatestRunEval bool
	)
	if sqliteTableExists(db, "eval_results") {
		rows, qErr := db.Query(`SELECT seq, COALESCE(episode_id, ''), COALESCE(check_id, ''), status, COALESCE(episode_status, ''), at FROM eval_results WHERE session_id = ? AND (work_unit_id IS NULL OR work_unit_id = '') AND provenance = 'runtime' ORDER BY seq ASC`, obs.SessionID)
		if qErr == nil {
			for rows.Next() {
				var (
					seq                        int64
					epID, checkID, st, ep, rawAt string
				)
				if rows.Scan(&seq, &epID, &checkID, &st, &ep, &rawAt) == nil {
					var parsed time.Time
					if p, pErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawAt)); pErr == nil {
						parsed = p
					}
					evalRows = append(evalRows, evalRowRec{
						seq:      seq,
						epID:     strings.TrimSpace(epID),
						checkID:  strings.TrimSpace(checkID),
						status:   strings.TrimSpace(st),
						epStatus: strings.TrimSpace(ep),
						at:       parsed,
					})
				}
			}
			rows.Close()
		}
	}
	if len(evalRows) > 0 {
		hasEval = true
		lastRow := evalRows[len(evalRows)-1]
		latestEpID := lastRow.epID
		latestByCheck := make(map[string]evalRowRec)
		for idx, r := range evalRows {
			if !firstLastRunAt.IsZero() && !r.at.IsZero() {
				if r.at.Before(firstLastRunAt) {
					hasPriorRunEval = true
				} else {
					hasLatestRunEval = true
				}
			}
			if latestEpID != "" {
				if r.epID != latestEpID {
					continue
				}
			} else if idx != len(evalRows)-1 {
				continue
			}
			key := r.checkID
			if key == "" {
				key = fmt.Sprintf("seq:%d", r.seq)
			}
			latestByCheck[key] = r
			if !r.at.IsZero() && (latestEvalAt.IsZero() || r.at.After(latestEvalAt)) {
				latestEvalAt = r.at
			}
		}
		bestRank := 0
		bestEpRank := 0
		for _, r := range latestByCheck {
			if rk := evalStatusRank(r.status); rk > bestRank {
				bestRank = rk
				latestEvalSt = r.status
			}
			if erk := episodeStatusRank(r.epStatus); erk > bestEpRank {
				bestEpRank = erk
				latestEvalEpSt = r.epStatus
			}
		}
	}

	// Inspect latest session status / error kind and run-scoped pause/deny events (CORE-ACI-03 P2-1).
	var (
		sessStatus  string
		sessErrKind string
		sessRunID   string
		preGateDeny bool
		sawPaused   bool
	)
	if sqliteTableExists(db, "sessions") {
		var status, curRun, errJSON sql.NullString
		if db.QueryRow(`SELECT status, current_run_id, error_json FROM sessions WHERE id = ?`, obs.SessionID).Scan(&status, &curRun, &errJSON) == nil {
			sessStatus = strings.TrimSpace(status.String)
			sessRunID = strings.TrimSpace(curRun.String)
			if strings.TrimSpace(errJSON.String) != "" {
				var cause struct {
					Kind string `json:"kind"`
				}
				if json.Unmarshal([]byte(errJSON.String), &cause) == nil {
					sessErrKind = strings.TrimSpace(cause.Kind)
				}
			}
		}
	}
	targetRunID := sessRunID
	if len(entries) > 0 && entries[len(entries)-1].RunID != "" {
		targetRunID = entries[len(entries)-1].RunID
	}
	targetErrKind := sessErrKind
	if targetRunID != "" && sessRunID != "" && sessRunID != targetRunID {
		targetErrKind = ""
	}

	if sqliteTableExists(db, "runtime_events") {
		var (
			rows *sql.Rows
			qErr error
		)
		if targetRunID != "" {
			rows, qErr = db.Query(`SELECT type, event_json FROM runtime_events WHERE session_id = ? AND run_id = ? AND type IN ('llm.request', 'llm.complete', 'debug.agent.state', 'agent.resumed', 'hook.BeforeDelivery', 'hook.BeforeModelCall', 'session.complete') ORDER BY cursor ASC`, obs.SessionID, targetRunID)
		} else {
			rows, qErr = db.Query(`SELECT type, event_json FROM runtime_events WHERE session_id = ? AND type IN ('llm.request', 'llm.complete', 'debug.agent.state', 'agent.resumed', 'hook.BeforeDelivery', 'hook.BeforeModelCall', 'session.complete') ORDER BY cursor ASC`, obs.SessionID)
		}
		if qErr == nil {
			for rows.Next() {
				var evType, evJSON string
				if rows.Scan(&evType, &evJSON) != nil {
					continue
				}
				var env struct {
					Data json.RawMessage `json:"data"`
				}
				if json.Unmarshal([]byte(evJSON), &env) != nil {
					continue
				}
				switch evType {
				case "llm.request", "llm.complete":
					preGateDeny = false
				case "debug.agent.state":
					var d struct {
						Status string `json:"status"`
					}
					if json.Unmarshal(env.Data, &d) == nil {
						switch strings.TrimSpace(d.Status) {
						case "paused":
							sawPaused = true
						case "running":
							sawPaused = false
						}
					}
				case "agent.resumed":
					sawPaused = false
				case "hook.BeforeDelivery", "hook.BeforeModelCall":
					var d struct {
						Decision string `json:"decision"`
					}
					if json.Unmarshal(env.Data, &d) == nil && strings.TrimSpace(d.Decision) == "deny" {
						preGateDeny = true
					}
				case "session.complete":
					preGateDeny = false
					sawPaused = false
				}
			}
			rows.Close()
		}
	}

	// Check whether the latest checks.gate_entered entry settled and whether ANY earlier run had a settled gate verdict.
	latestGateSettled := false
	hasPriorCrossRunSettled := false
	var latestOutcome gateEntryOutcome
	if len(entries) > 0 {
		last := entries[len(entries)-1]
		latestOutcome = inspectGateEntryOutcome(db, obs.SessionID, last)
		latestGateSettled = latestOutcome.Settled
		for _, prev := range entries[:len(entries)-1] {
			if prev.RunID != "" && last.RunID != "" && prev.RunID != last.RunID {
				if inspectGateEntryOutcome(db, obs.SessionID, prev).Settled {
					hasPriorCrossRunSettled = true
					break
				}
			}
		}
	}
	hasPriorCrossRunVerdict := hasPriorRunEval || hasPriorCrossRunSettled

	if len(entries) == 0 {
		// Legacy pre-CORE-ACI-03 DBs that recorded eval_results without checks.gate_entered
		// MUST stay conservatively UNKNOWN rather than guessing gate state.
		if hasEval {
			obs.State = GateStateLegacyUnknown
			return obs, nil
		}
		if sessStatus == "completed" {
			obs.State = GateStateNotEntered
			return obs, nil
		}
		switch {
		case preGateDeny || targetErrKind == "hook_denied":
			obs.State = GateStateHostCancelDeny
		case sawPaused || targetErrKind == "deadline":
			obs.State = GateStateTimeoutPaused
		default:
			obs.State = GateStateNotEntered
		}
		return obs, nil
	}

	// Approval revocation / host denial inside the gate always classifies as host cancel/deny
	// (and invalidates any prior settled verdict).
	if latestOutcome.SpecUnapproved || (!latestGateSettled && (targetErrKind == "spec_unapproved" || targetErrKind == "hook_denied")) {
		obs.StaleVerdictInvalidated = hasEval || hasPriorCrossRunSettled
		obs.State = GateStateHostCancelDeny
		return obs, nil
	}
	// Cross-run stale check: a newer run entered the gate (across 1 or multiple attempts) and did
	// not settle, invalidating an earlier run's settled check verdict (CORE-ACI-03 P2-1).
	if !latestGateSettled && hasPriorCrossRunVerdict {
		obs.State = GateStateStaleCrossRun
		obs.StaleVerdictInvalidated = true
		return obs, nil
	}
	if !latestGateSettled {
		obs.StaleVerdictInvalidated = hasEval
		switch {
		case latestOutcome.InterruptedKind == "deadline" || targetErrKind == "deadline" || sawPaused:
			obs.State = GateStateTimeoutPaused
		case latestOutcome.InterruptedKind == "cancelled" || targetErrKind == "cancelled" || sessStatus == "interrupted":
			obs.State = GateStateIncomplete
		default:
			obs.State = GateStateIncomplete
		}
		return obs, nil
	}
	if hasEval && latestEvalEpSt != "" && latestEvalEpSt != "closed" {
		if latestEvalEpSt == "spec_unapproved" {
			obs.State = GateStateHostCancelDeny
			obs.StaleVerdictInvalidated = true
			return obs, nil
		}
		obs.State = GateStateStaleCrossRun
		obs.StaleVerdictInvalidated = true
		return obs, nil
	}
	if hasPriorCrossRunVerdict && !hasLatestRunEval && sessStatus != "completed" {
		obs.State = GateStateStaleCrossRun
		obs.StaleVerdictInvalidated = true
		return obs, nil
	}
	// Semantic / Verifier / Reviewer / RequiredClaims gate exhaustion or failure MUST NEVER classify
	// as completed_passed even when execution checks passed in eval_results (CORE-ACI-03 P1-1).
	if latestOutcome.SemanticUnverified || targetErrKind == "semantic_unverified" ||
		(latestOutcome.SawVerificationGate && !latestOutcome.VerificationPassed && sessStatus != "completed") {
		switch latestEvalSt {
		case "spec_unapproved":
			obs.State = GateStateHostCancelDeny
		case "error":
			obs.State = GateStateTimeoutPaused
		default:
			obs.State = GateStateFailed
		}
		return obs, nil
	}
	// Post-gate hook rejection (BeforeVerification/AfterVerification/Stop/Completion) or FinishLength
	// output_limit or max_steps without terminal session completion MUST NEVER classify as completed_passed.
	if latestOutcome.HookDeniedFeedback && sessStatus != "completed" {
		if hasPriorCrossRunVerdict {
			obs.State = GateStateStaleCrossRun
			obs.StaleVerdictInvalidated = true
			return obs, nil
		}
		obs.State = GateStateIncomplete
		return obs, nil
	}
	if latestOutcome.OutputLimit || targetErrKind == "output_limit" {
		obs.State = GateStateIncomplete
		return obs, nil
	}
	if hasEval {
		switch latestEvalSt {
		case "passed":
			if sessStatus == "completed" || latestOutcome.SessionCompleted {
				obs.State = GateStatePassed
			} else {
				obs.State = GateStateIncomplete
			}
		case "failed":
			obs.State = GateStateFailed
		case "error":
			obs.State = GateStateTimeoutPaused
		case "spec_unapproved":
			obs.State = GateStateHostCancelDeny
		default:
			obs.State = GateStateIncomplete
		}
		return obs, nil
	}
	if latestOutcome.BlockedFinal {
		obs.State = GateStateFailed
		return obs, nil
	}
	if sessStatus == "completed" || latestOutcome.SessionCompleted {
		obs.State = GateStatePassed
		return obs, nil
	}
	obs.State = GateStateIncomplete
	return obs, nil
}

func isPreGateDebugBoundary(boundary string) bool {
	switch strings.TrimSpace(boundary) {
	case "BeforeModelCall", "AfterModelCall", "BeforeDelivery":
		return true
	default:
		return false
	}
}

func isPreGateLifecycleDenied(errMsg string) bool {
	msg := strings.TrimSpace(errMsg)
	return strings.HasPrefix(msg, "lifecycle BeforeDelivery denied:") ||
		strings.HasPrefix(msg, "lifecycle BeforeModelCall denied:")
}

// unsettledCompletionProposalsByRun finds committed non-empty text-only assistant completion
// proposals strictly after afterSeq (`len(ToolCalls)==0 && Content!=""`) that never completed
// `Loop.recordStep`, joined strictly to Core's authoritative `request_envelopes` table so each
// unsettled proposal is bound to its exact `(run_id, step)` (Carbon R17-P1-1, Sol R17 P1).
func unsettledCompletionProposalsByRun(db *sql.DB, sessionID string, repRec *PublicSessionRecord, afterSeq int64) map[string]unsettledCompletionProposal {
	if db == nil || repRec == nil || repRec.Session == nil || afterSeq <= 0 || !sqliteTableExists(db, "request_envelopes") {
		return nil
	}
	textOnlyAssistantSeq := make(map[int64]bool)
	msgs := repRec.Session.Msgs
	seqs := repRec.Session.Seqs
	for i, m := range msgs {
		var seq int64 = int64(i)
		if i < len(seqs) {
			seq = seqs[i]
		}
		if seq <= afterSeq {
			continue
		}
		if m.Role == "assistant" && len(m.ToolCalls) == 0 && strings.TrimSpace(m.Content) != "" {
			if _, completed := repRec.AssistantSeqTaskStateBounds[seq]; !completed {
				textOnlyAssistantSeq[seq] = true
			}
		}
	}
	if len(textOnlyAssistantSeq) == 0 {
		return nil
	}
	hasStepsTable := sqliteTableExists(db, "agent_steps")
	query := `SELECT r.answered_seq, COALESCE(r.run_id, ''), COALESCE(r.step, 0), COALESCE(r.request_id, ''), 0
		FROM request_envelopes r
		WHERE r.session_id = ? AND r.purpose = 'main' AND r.state = 'answered' AND r.answered_seq > ?
		ORDER BY r.answered_seq ASC`
	if hasStepsTable {
		query = `SELECT r.answered_seq, COALESCE(r.run_id, ''), COALESCE(r.step, 0), COALESCE(r.request_id, ''),
			EXISTS(
				SELECT 1 FROM agent_steps a
				WHERE a.session_id = r.session_id
				  AND json_extract(a.json, '$.projection.requestId') = r.request_id
			) AS has_step
			FROM request_envelopes r
			WHERE r.session_id = ? AND r.purpose = 'main' AND r.state = 'answered' AND r.answered_seq > ?
			ORDER BY r.answered_seq ASC`
	}
	rows, err := db.Query(query, sessionID, afterSeq)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make(map[string]unsettledCompletionProposal)
	for rows.Next() {
		var (
			seq       int64
			runID     string
			step      int64
			requestID string
			hasStep   int
		)
		if err := rows.Scan(&seq, &runID, &step, &requestID, &hasStep); err != nil {
			continue
		}
		runID = strings.TrimSpace(runID)
		if runID == "" || hasStep != 0 || !textOnlyAssistantSeq[seq] {
			continue
		}
		if prev, exists := out[runID]; !exists || seq > prev.Seq {
			out[runID] = unsettledCompletionProposal{Seq: seq, RunID: runID, Step: step, RequestID: strings.TrimSpace(requestID)}
		}
	}
	return out
}

// runHasProvenGateTelemetryCoverage verifies that runID itself ran under CORE-ACI-03 gate telemetry
// AND persisted an unbroken cursor-ordered runtime_events window from prop's llm.complete
// (carrying gateTelemetry=true) through the run's terminal event without retention pruning or
// hub.state.error persistence failures (CORE-ACI-03 P1-2).
func runHasProvenGateTelemetryCoverage(db *sql.DB, sessionID, runID string, prop unsettledCompletionProposal) bool {
	if db == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(runID) == "" || !sqliteTableExists(db, "runtime_events") {
		return false
	}
	prunedThrough := runtimeEventsPrunedThrough(db, sessionID)
	rows, err := db.Query(`SELECT cursor, type, event_json FROM runtime_events WHERE session_id = ? AND run_id = ? ORDER BY cursor ASC`, sessionID, runID)
	if err != nil {
		return false
	}
	defer rows.Close()
	var (
		llmCursor   int64
		sawHubError bool
		sawTerminal bool
	)
	for rows.Next() {
		var (
			cursor int64
			evType string
			evJSON string
		)
		if rows.Scan(&cursor, &evType, &evJSON) != nil {
			continue
		}
		var env struct {
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal([]byte(evJSON), &env) != nil {
			continue
		}
		switch evType {
		case "llm.complete":
			var d struct {
				Step          int64  `json:"step"`
				RequestID     string `json:"requestId"`
				GateTelemetry bool   `json:"gateTelemetry"`
			}
			if json.Unmarshal(env.Data, &d) == nil && d.GateTelemetry {
				reqMatch := prop.RequestID != "" && strings.TrimSpace(d.RequestID) == prop.RequestID
				stepMatch := prop.RequestID == "" && prop.Step > 0 && d.Step == prop.Step
				if reqMatch || stepMatch {
					llmCursor = cursor
					sawTerminal = false
				}
			}
		case "hub.state.error":
			if llmCursor > 0 {
				sawHubError = true
			}
		case "session.interrupted", "session.failed", "session.complete":
			if llmCursor > 0 && cursor > llmCursor {
				sawTerminal = true
			}
		}
	}
	return llmCursor > 0 && llmCursor > prunedThrough && !sawHubError && sawTerminal
}

func legacyInterruptedProposalForRun(db *sql.DB, sessionID, runID string, prop unsettledCompletionProposal, cutoff, evCutoff time.Time) bool {
	hasRuntimeEvents := sqliteTableExists(db, "runtime_events")
	hasSessions := sqliteTableExists(db, "sessions")
	inProposalStep := prop.Step <= 0
	preGatePaused := false
	preGateDenied := false
	sawInterrupted := false
	if hasRuntimeEvents {
		rows, err := db.Query(`SELECT type, event_json FROM runtime_events WHERE session_id = ? AND run_id = ? ORDER BY cursor ASC`, sessionID, runID)
		if err == nil {
			for rows.Next() {
				var evType, evJSON string
				if rows.Scan(&evType, &evJSON) != nil {
					continue
				}
				var env struct {
					At    time.Time       `json:"at"`
					Phase string          `json:"phase"`
					Data  json.RawMessage `json:"data"`
				}
				if json.Unmarshal([]byte(evJSON), &env) != nil {
					continue
				}
				switch evType {
				case "llm.complete":
					var data struct {
						Step int64 `json:"step"`
					}
					if json.Unmarshal(env.Data, &data) == nil && prop.Step > 0 && data.Step == prop.Step {
						inProposalStep = true
						preGatePaused = false
						preGateDenied = false
					}
				case "debug.agent.state":
					var data struct {
						Status string `json:"status"`
						Phase  string `json:"phase"`
						Step   int64  `json:"step"`
					}
					if json.Unmarshal(env.Data, &data) == nil {
						phase := strings.TrimSpace(data.Phase)
						if phase == "" {
							phase = strings.TrimSpace(env.Phase)
						}
						switch strings.TrimSpace(data.Status) {
						case "paused":
							if (prop.Step <= 0 || data.Step == prop.Step) && isPreGateDebugBoundary(phase) {
								inProposalStep = true
								preGatePaused = true
							}
						case "running":
							if inProposalStep {
								preGatePaused = false
							}
						}
					}
				case "agent.resumed":
					if inProposalStep {
						preGatePaused = false
					}
				case "hook.BeforeDelivery":
					var data struct {
						Decision string `json:"decision"`
					}
					if inProposalStep && json.Unmarshal(env.Data, &data) == nil && strings.TrimSpace(data.Decision) == "deny" {
						preGateDenied = true
					}
				case "session.interrupted":
					var data struct {
						Kind string `json:"kind"`
					}
					if json.Unmarshal(env.Data, &data) == nil {
						kind := strings.TrimSpace(data.Kind)
						if (kind == "cancelled" || kind == "deadline") && !preGatePaused && !preGateDenied {
							if evCutoff.IsZero() || env.At.IsZero() || !env.At.Before(evCutoff) {
								sawInterrupted = true
							}
						}
					}
				}
			}
			rows.Close()
		}
	}
	var (
		sessionCauseMatched bool
		sessionCauseDenied  bool
	)
	if hasSessions {
		var errJSON sql.NullString
		if qErr := db.QueryRow(`SELECT error_json FROM sessions WHERE id = ? AND current_run_id = ?`, sessionID, runID).Scan(&errJSON); qErr == nil && strings.TrimSpace(errJSON.String) != "" {
			var cause struct {
				Kind    string `json:"kind"`
				Message string `json:"message"`
				At      string `json:"at"`
			}
			if json.Unmarshal([]byte(errJSON.String), &cause) == nil {
				if isPreGateLifecycleDenied(cause.Message) {
					sessionCauseDenied = true
				} else {
					kind := strings.TrimSpace(cause.Kind)
					if kind == "cancelled" || kind == "deadline" {
						causeAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(cause.At))
						if parseErr != nil || cutoff.IsZero() || !causeAt.Before(cutoff) {
							sessionCauseMatched = true
						}
					}
				}
			}
		}
	}
	if preGatePaused || preGateDenied || sessionCauseDenied {
		return false
	}
	return sawInterrupted || sessionCauseMatched
}

// hasSameRunInterruptedCompletionGateProposal returns true when a run that committed an unsettled
// text-only completion proposal strictly after verdictSeq ITSELF exited with `cancelled`/`deadline`
// after entering the completion gate (or when per-run CORE-ACI-03 telemetry coverage is unproven and
// no durable pre-delivery pause/denial was recorded).
func hasSameRunInterruptedCompletionGateProposal(db *sql.DB, sessionID string, repRec *PublicSessionRecord, verdictSeq int64, cutoff, evCutoff time.Time) bool {
	proposalsByRun := unsettledCompletionProposalsByRun(db, sessionID, repRec, verdictSeq)
	if len(proposalsByRun) == 0 {
		return false
	}
	// CORE-ACI-03: use durable `checks.gate_entered` entries paired with per-run telemetry coverage
	// proof (`runHasProvenGateTelemetryCoverage`) so:
	//  - matched entries inspect exact post-entry settlement/interruption;
	//  - unmatched proposals ONLY treat `!matched` as State 1 (not entered gate) when THIS run's
	//    unbroken CORE-ACI-03 event stream is proven; if unproven (legacy, mixed, or pruned DB),
	//    fall back per-run to Phase 3's conservative fail-closed check (CORE-ACI-03 P1-2).
	gateEntries := loadDurableGateEntries(db, sessionID)
	hasSessions := sqliteTableExists(db, "sessions")
	for runID, prop := range proposalsByRun {
		var (
			matched    bool
			matchedEnt durableGateEntry
		)
		for _, ge := range gateEntries {
			if gateEntryMatchesProposal(ge, prop) {
				matched = true
				matchedEnt = ge
			}
		}
		if matched {
			outcome := inspectGateEntryOutcome(db, sessionID, matchedEnt)
			if outcome.SpecUnapproved || outcome.InterruptedKind == "cancelled" || outcome.InterruptedKind == "deadline" {
				return true
			}
			if hasSessions {
				var errJSON sql.NullString
				if qErr := db.QueryRow(`SELECT error_json FROM sessions WHERE id = ? AND current_run_id = ?`, sessionID, runID).Scan(&errJSON); qErr == nil && strings.TrimSpace(errJSON.String) != "" {
					var cause struct {
						Kind string `json:"kind"`
						At   string `json:"at"`
					}
					if json.Unmarshal([]byte(errJSON.String), &cause) == nil {
						k := strings.TrimSpace(cause.Kind)
						if k == "cancelled" || k == "deadline" || k == "spec_unapproved" {
							causeAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(cause.At))
							if parseErr != nil || cutoff.IsZero() || !causeAt.Before(cutoff) {
								return true
							}
						}
					}
				}
			}
			if !outcome.Settled {
				return true
			}
			continue
		}
		if len(gateEntries) > 0 && runHasProvenGateTelemetryCoverage(db, sessionID, runID, prop) {
			continue
		}
		if legacyInterruptedProposalForRun(db, sessionID, runID, prop, cutoff, evCutoff) {
			return true
		}
	}
	return false
}

// laterUnboundOrUnapprovedGateDecision detects committed completion-gate decisions occurring AFTER
// Step A's recorded pass or failure that NEVER produced a settled verdict (and therefore wrote zero
// eval_results rows and zero TaskState verification snapshots), including:
//   - host check-approval revocation causing Core's approval gate to return `spec_unapproved` and
//     exit immediately via `checks.blocked_final` + `session.failed(kind='spec_unapproved')` +
//     `sessions.error_json` (Sol R14 P1-2, Sol R15 P1-2); and
//   - same-run cancellation/deadline (`cancelled`/`deadline` in `runtime_events` or
//     `sessions.error_json` matching `sessions.current_run_id`) bound via `request_envelopes.run_id`
//     to an unsettled completion proposal strictly after verdictSeq (fail-closed unless Core durably
//     persisted an unresumed pre-delivery pause via `debug.agent.state` or a pre-delivery denial
//     via `hook.BeforeDelivery` / `sessions.error_json`; Owner-approved fail-closed boundary under
//     0-Core-edits Phase 3 scope; Sol R16 P1, Sol R17 P1, Carbon R17-P1-1), while NEVER cross-run
//     pairing non-cancellation exits (`semantic_unverified`, `output_limit`) with another run's
//     cancellation.
//
// When the latest committed completion-gate attempt did not produce a settled verdict, callers MUST
// return "unknown" rather than retaining a stale pass (which would falsely promote the schema) or a
// stale failure (which would emit a false counterexample).
func laterUnboundOrUnapprovedGateDecision(dbPath, sessionID string, repRec *PublicSessionRecord, verdictSeq int64, verdictStepAt, verdictAt time.Time) bool {
	if strings.TrimSpace(dbPath) == "" || strings.TrimSpace(sessionID) == "" {
		return false
	}
	cutoff := verdictStepAt
	if cutoff.IsZero() {
		cutoff = verdictAt
	}
	evCutoff := verdictAt
	if evCutoff.IsZero() {
		evCutoff = verdictStepAt
	}
	db, err := openSQLiteSnapshotDB(dbPath, false)
	if err != nil {
		return false
	}
	defer db.Close()
	// 1. Check same-run interrupted completion-gate proposals (`request_envelopes` + `runtime_events`).
	if hasSameRunInterruptedCompletionGateProposal(db, sessionID, repRec, verdictSeq, cutoff, evCutoff) {
		return true
	}
	// 2. Check persisted terminal session error cause (`sessions.error_json`, written by Loop.finish)
	//    for unapproved / gate-infrastructure failure kinds.
	if sqliteTableExists(db, "sessions") {
		var errJSON sql.NullString
		if qErr := db.QueryRow(`SELECT error_json FROM sessions WHERE id = ?`, sessionID).Scan(&errJSON); qErr == nil && strings.TrimSpace(errJSON.String) != "" {
			var cause struct {
				Kind string `json:"kind"`
				At   string `json:"at"`
			}
			if json.Unmarshal([]byte(errJSON.String), &cause) == nil {
				switch strings.TrimSpace(cause.Kind) {
				case "spec_unapproved", "config", "storage", "fenced":
					causeAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(cause.At))
					if parseErr != nil || cutoff.IsZero() || !causeAt.Before(cutoff) {
						return true
					}
				}
			}
		}
	}
	// 3. Check persisted Core journal events (`session.failed` with unapproved/gate-infra kind,
	//    or a strictly later `checks.blocked_final` that has ZERO top-level runtime `eval_results`
	//    rows in `(cutoff, blockedAt]` proving the gate decision never executed a check).
	if !sqliteTableExists(db, "journal") {
		return false
	}
	rows, err := db.Query(`SELECT at, event, payload_json FROM journal WHERE event IN ('checks.blocked_final', 'session.failed') AND json_extract(payload_json, '$.sessionId') = ? ORDER BY seq ASC`, sessionID)
	if err != nil {
		return false
	}
	defer rows.Close()
	hasEvalTable := sqliteTableExists(db, "eval_results")
	var evalTimes []time.Time
	if hasEvalTable {
		erows, qErr := db.Query(`SELECT at FROM eval_results WHERE session_id = ? AND (work_unit_id IS NULL OR work_unit_id = '') AND provenance = 'runtime' ORDER BY seq ASC`, sessionID)
		if qErr == nil {
			for erows.Next() {
				var rawAt string
				if erows.Scan(&rawAt) == nil {
					if t, pErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawAt)); pErr == nil {
						evalTimes = append(evalTimes, t)
					}
				}
			}
			erows.Close()
		}
	}
	for rows.Next() {
		var rawAt, event, payloadJSON string
		if err := rows.Scan(&rawAt, &event, &payloadJSON); err != nil {
			continue
		}
		evAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawAt))
		if parseErr != nil {
			continue
		}
		switch event {
		case "session.failed":
			if !evCutoff.IsZero() && evAt.Before(evCutoff) {
				continue
			}
			var payload struct {
				Data struct {
					Kind string `json:"kind"`
				} `json:"data"`
			}
			if json.Unmarshal([]byte(payloadJSON), &payload) == nil {
				switch strings.TrimSpace(payload.Data.Kind) {
				case "spec_unapproved", "config", "storage", "fenced":
					return true
				}
			}
		case "checks.blocked_final":
			if cutoff.IsZero() || !evAt.After(cutoff) {
				continue
			}
			// A completion-gate block strictly after Step A's TaskState flush MUST correspond to
			// at least one top-level runtime eval_results row in (cutoff, evAt]. If zero checks
			// executed in that window (e.g. SetApproved()==false -> spec_unapproved before Decide),
			// the latest gate decision cannot be bound and supersedes Step A with UNKNOWN.
			boundInWindow := false
			for _, et := range evalTimes {
				if et.After(cutoff) && !et.After(evAt) {
					boundInWindow = true
					break
				}
			}
			if !boundInWindow {
				return true
			}
		}
	}
	return false
}

func verificationFailureBoundToObligation(
	dbPath, sessionID string,
	tsByVersion map[int64]*PublicTaskStateSnapshot,
	st ACIStepInput,
	calls []monitor.Call,
	lastMutatingSeq int64,
	lastMutAt time.Time,
	seq int64,
	sig StructuralSignature,
	expectedErrClass string,
	requiredRecheckCmd string,
	priorFailedCheckIDs []string,
) (bound bool, evidenceAt time.Time, matchedCheckIDs []string, superseded bool) {
	var stepMaxAt time.Time
	var verifyStatus string
	var gateChecks []string
	if st.EvidenceAudit != nil && st.EvidenceAudit.TaskStateVersion > 0 {
		if ts, ok := tsByVersion[st.EvidenceAudit.TaskStateVersion]; ok && ts != nil {
			stepMaxAt = ts.CreatedAt
			if ts.State.Verification != nil {
				v := ts.State.Verification
				verifyStatus = strings.TrimSpace(string(v.Status))
				// Inspect ONLY the current/latest failed verification attempt's blocking check IDs
				// (Attempts is oldest-first; never bind a current gate failure via a stale pre-edit
				// historical attempt — Sol R4 P1-1, Sol R11 P1-5).
				if n := len(v.Attempts); n > 0 {
					lastAtt := v.Attempts[n-1]
					gateChecks = append(gateChecks, lastAtt.Checks...)
				}
			}
		}
	}
	reqCmd := strings.TrimSpace(requiredRecheckCmd)
	if reqCmd != "" {
		// Compare top-level runtime completion-gate evaluations (line-1 "$ <spec.Command>" in
		// eval_results -> artifacts(kind='log'), immune to stdout/stderr diagnostic text) against
		// post-mutation tool executions of reqCmd in causal timestamp order (Sol R5–R14):
		//  - A later closed runtime gate 'failed' of reqCmd supersedes an earlier tool rerun.
		//  - A later runtime gate 'passed', 'error' (e.g. timeout), or non-closed episode
		//    ('scope_changed', 'interrupted', 'open') for reqCmd supersedes any earlier recorded
		//    failure in attempt order and NEVER creates a repair counterexample or L2 conflict.
		//  - An unrelated gate check (whose line 1 is another command) produces gateFound=false,
		//    so an earlier passing tool rerun of reqCmd is NEVER overridden by same-exception or
		//    diagnostic-text echoes from another check.
		gateStatus, gateAt, gateCheckID, gateFound := latestGateEvalOutcomeForCommand(dbPath, sessionID, lastMutAt, stepMaxAt, reqCmd)
		toolOut, _, toolAt, toolFound := latestRecheckOutcome(calls, lastMutatingSeq, seq, reqCmd)
		if gateFound && (!toolFound || (!gateAt.IsZero() && (toolAt.IsZero() || !gateAt.Before(toolAt)))) {
			switch gateStatus {
			case "failed":
				var ids []string
				if gateCheckID != "" {
					ids = []string{gateCheckID}
				}
				return true, gateAt, ids, false
			case "passed", "error", "non_closed":
				return false, gateAt, nil, true
			default:
				return false, gateAt, nil, false
			}
		}
		if toolFound {
			switch toolOut {
			case monitor.Failed:
				return true, toolAt, nil, false
			case monitor.OK:
				return false, toolAt, nil, true
			default:
				return false, toolAt, nil, false
			}
		}
	}
	// Commandless / fallback attribution MUST bind strictly to the current completion gate's exact
	// top-level runtime eval_results rows (matching Verification.Attempts[len-1].Checks, bound to
	// the latest gate episode_id, excluding work-unit checks, and refusing any non-closed episode).
	// Aggregate VerificationRecord.Status + diagnostic text alone, or missing/unbound gate rows,
	// MUST stay UNKNOWN and NEVER establish a domain counterexample (Sol R9–R14).
	failedLogsByCheck, stateByCheck, latestFailedAt, hasNonDomainErr, totalRows := inspectCurrentGateAttemptEvalRows(dbPath, sessionID, lastMutAt, stepMaxAt, gateChecks)
	if totalRows == 0 {
		if verifyStatus == "spec_unapproved" {
			return false, stepMaxAt, nil, true
		}
		return false, stepMaxAt, nil, false
	}
	for cid, logs := range failedLogsByCheck {
		if matchesLearnedFailureText(sig, expectedErrClass, logs...) {
			matchedCheckIDs = append(matchedCheckIDs, cid)
		}
	}
	if len(matchedCheckIDs) > 0 {
		slices.Sort(matchedCheckIDs)
		return true, latestFailedAt, matchedCheckIDs, false
	}
	// Supersede an earlier commandless failure ONLY when this attempt actually decided a check in
	// priorFailedCheckIDs (and that check is no longer a closed domain failure) or the gate itself
	// became spec_unapproved; NEVER let an unrelated timed-out check erase a valid counterexample
	// (Sol R14 P1-3).
	if verifyStatus == "spec_unapproved" {
		return false, stepMaxAt, nil, true
	}
	if len(priorFailedCheckIDs) > 0 {
		priorAddressed := false
		allPriorNonFailed := true
		for _, pid := range priorFailedCheckIDs {
			stVal, present := stateByCheck[pid]
			if !present {
				allPriorNonFailed = false
				continue
			}
			priorAddressed = true
			if stVal == "closed_failed" {
				allPriorNonFailed = false
			}
		}
		if priorAddressed && allPriorNonFailed {
			return false, stepMaxAt, nil, true
		}
		return false, stepMaxAt, nil, false
	}
	return false, latestFailedAt, nil, hasNonDomainErr
}

func collectSessionSourceClosure(sessionID string, provSources []string) []string {
	var out []string
	if id := strings.TrimSpace(sessionID); id != "" {
		out = append(out, id)
	}
	for _, s := range provSources {
		if t := strings.TrimSpace(s); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func collectExistingArtifactClosure(artifact *LearnedPrecedentArtifact) []string {
	var out []string
	add := func(ids ...string) {
		for _, id := range ids {
			if t := strings.TrimSpace(id); t != "" && !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	add(artifact.OriginSessionID)
	add(artifact.OriginProvenanceClosure...)
	if artifact.Precedent.Schema != nil {
		add(artifact.Precedent.Schema.ProvenanceSessions...)
	}
	add(artifact.Precedent.EpistemicItem.ProvenanceSessions...)
	for _, ce := range artifact.CompetingEpistemicItems {
		add(ce.ProvenanceSessions...)
	}
	return out
}

func expandDerivedClosure(seeds []string, derived map[string][]string) []string {
	if len(derived) == 0 {
		return slices.Clone(seeds)
	}
	out := slices.Clone(seeds)
	queue := slices.Clone(seeds)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, parent := range derived[cur] {
			if p := strings.TrimSpace(parent); p != "" && !slices.Contains(out, p) {
				out = append(out, p)
				queue = append(queue, p)
			}
		}
	}
	return out
}

func mergeUniqueStrings(a, b []string) []string {
	out := slices.Clone(a)
	for _, s := range b {
		if t := strings.TrimSpace(s); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func slicesOverlap(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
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

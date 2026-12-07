package eca

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// ACIPilotTraceEntry records one auditable step-boundary evaluation of the experimental
// VibeMemBench Adaptive ACI pilot hook (strictly public signals, ProductionACIEnabled=false,
// NEVIModeUncalibratedReal, zero fabricated NEVI benefit estimates).
type ACIPilotTraceEntry struct {
	Timestamp              string                  `json:"timestamp"`
	SessionID              string                  `json:"sessionId"`
	RunID                  string                  `json:"runId"`
	CommittedStepIndex     int64                   `json:"committedStepIndex"`
	CommittedSeq           int64                   `json:"committedSeq"`
	FenceEpoch             int64                   `json:"fenceEpoch"`
	ReadThreadAvailable    bool                    `json:"readThreadAvailable"`
	HistorySessionCount    int                     `json:"historySessionCount"`
	PrecedentCount         int                     `json:"precedentCount"`
	ExecutionState         ACIExecutionState       `json:"executionState"`
	TriggerReasons         []string                `json:"triggerReasons,omitempty"`
	ProblemKey             string                  `json:"problemKey,omitempty"`
	RelevantEvidenceDigest string                  `json:"relevantEvidenceDigest,omitempty"`
	ObservedCuesCount      int                     `json:"observedCuesCount"`
	L1Query                string                  `json:"l1Query,omitempty"`
	L1RetrievedSessionIDs  []string                `json:"l1RetrievedSessionIds,omitempty"`
	L2SnapshotConsistent   bool                    `json:"l2SnapshotConsistent"`
	ACIDecision            ACIDecisionKind         `json:"aciDecision"`
	ACIReasonCode          ACIReasonCode           `json:"aciReasonCode"`
	CandidateID            string                  `json:"candidateId,omitempty"`
	LocatorSessionID       string                  `json:"locatorSessionId,omitempty"`
	NEVIMode               ACINEVIPolicyMode       `json:"neviMode"`
	NEVICalibrated         bool                    `json:"neviCalibrated"`
	PilotAction            string                  `json:"pilotAction"`
	PilotReason            string                  `json:"pilotReason,omitempty"`
	HintID                 string                  `json:"hintId,omitempty"`
	HintPayloadSHA256      string                  `json:"hintPayloadSha256,omitempty"`
	Delivered              *bool                   `json:"delivered,omitempty"`
	DeliveredRequestIndex  int                     `json:"deliveredRequestIndex,omitempty"`
	DeliveredHintSeq       int64                   `json:"deliveredHintSeq,omitempty"`
	Error                  string                  `json:"error,omitempty"`
}

// ExperimentalACIPilotRunner coordinates multi-step Adaptive ACI evaluation for the isolated
// VibeMemBench pilot arm (`adaptive_aci`) on top of Core's real L1 NavIndex, L2 EpistemicGraph +
// SQLiteSnapshotWorld, and ACIController (`NEVIModeUncalibratedReal`, `ProductionACIEnabled=false`).
type ExperimentalACIPilotRunner struct {
	mu               sync.Mutex
	dbPath           string
	tracePath        string
	maxHintsPerRun   int
	emittedCount     int
	emittedSessions  map[string]bool
	emittedDigests   map[string]bool
	deliveredHints   []PublicHintDeliveryBinding
	pendingHintByID  map[string]PublicHintDeliveryBinding
	traceEntries     []ACIPilotTraceEntry
}

// NewExperimentalACIPilotHook constructs Core's ExperimentalACIOptions hook for the isolated
// VibeMemBench Adaptive ACI pilot. ProductionACIEnabled is permanently false; ExecuteRepair is
// permanently false; NEVI remains strictly uncalibrated (NEVIModeUncalibratedReal).
func NewExperimentalACIPilotHook(dbPath, tracePath string, maxHintsPerRun int) (*runtime.ExperimentalACIOptions, *ExperimentalACIPilotRunner) {
	if maxHintsPerRun <= 0 {
		maxHintsPerRun = 2
	}
	runner := &ExperimentalACIPilotRunner{
		dbPath:          dbPath,
		tracePath:       strings.TrimSpace(tracePath),
		maxHintsPerRun:  maxHintsPerRun,
		emittedSessions: make(map[string]bool),
		emittedDigests:  make(map[string]bool),
		pendingHintByID: make(map[string]PublicHintDeliveryBinding),
	}
	hook := &runtime.ExperimentalACIOptions{
		ExperimentalACIEnabled: true,
		ProductionACIEnabled:   false, // Hard invariant: never enable production ACI.
		MaxHintBytes:           320,
		ProposeHint:            runner.proposeHint,
		OnRequestDelivered:     runner.onRequestDelivered,
	}
	return hook, runner
}

// TraceEntries returns a defensive snapshot of recorded step-boundary trace entries.
func (r *ExperimentalACIPilotRunner) TraceEntries() []ACIPilotTraceEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.traceEntries)
}

func (r *ExperimentalACIPilotRunner) appendTrace(entry ACIPilotTraceEntry) {
	r.mu.Lock()
	r.traceEntries = append(r.traceEntries, entry)
	path := r.tracePath
	r.mu.Unlock()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if raw, err := json.Marshal(entry); err == nil {
		_, _ = f.Write(append(raw, '\n'))
	}
}

func (r *ExperimentalACIPilotRunner) proposeHint(ctx context.Context, ev runtime.StepBoundaryEvent) (*runtime.ExperimentalCognitiveHintProposal, error) {
	entry := ACIPilotTraceEntry{
		Timestamp:           time.Now().UTC().Format(time.RFC3339Nano),
		SessionID:           ev.SessionID,
		RunID:               ev.RunID,
		CommittedStepIndex:  ev.CommittedStepIndex,
		CommittedSeq:        ev.CommittedSeq,
		FenceEpoch:          ev.FenceEpoch,
		ReadThreadAvailable: ev.ReadThreadAvailable,
		NEVIMode:            NEVIModeUncalibratedReal,
		NEVICalibrated:      false,
		PilotAction:         "silent",
	}

	records, err := LoadPublicSessionRecordsFromSQLite(r.dbPath, false)
	if err != nil {
		entry.PilotReason = "load_sqlite_failed"
		entry.Error = err.Error()
		r.appendTrace(entry)
		return nil, nil
	}

	var targetRec *PublicSessionRecord
	var historyRecs []*PublicSessionRecord
	for _, rec := range records {
		if rec == nil || rec.Session == nil {
			continue
		}
		if rec.Session.ID == ev.SessionID {
			targetRec = rec
			continue
		}
		if rec.SessionFenced {
			continue
		}
		historyRecs = append(historyRecs, rec)
	}
	if targetRec == nil || targetRec.SessionFenced {
		entry.PilotReason = "target_missing_or_fenced"
		r.appendTrace(entry)
		return nil, nil
	}

	// Strictly causal history filter: only sessions whose created timestamp is <= target session start.
	var causalHistory []*PublicSessionRecord
	for _, hr := range historyRecs {
		if !hr.Session.Created.IsZero() && !targetRec.Session.Created.IsZero() && hr.Session.Created.After(targetRec.Session.Created) {
			continue
		}
		causalHistory = append(causalHistory, hr)
	}
	sort.Slice(causalHistory, func(i, j int) bool {
		return causalHistory[i].Session.ID < causalHistory[j].Session.ID
	})
	entry.HistorySessionCount = len(causalHistory)
	if len(causalHistory) == 0 {
		entry.PilotReason = "no_causal_history"
		r.appendTrace(entry)
		return nil, nil
	}

	precedents, obsMap := buildGroundedPrecedentsFromHistory(causalHistory)
	entry.PrecedentCount = len(precedents)
	if len(precedents) == 0 {
		entry.PilotReason = "no_public_code_cues_in_history"
		r.appendTrace(entry)
		return nil, nil
	}

	r.mu.Lock()
	deliveredCopy := slices.Clone(r.deliveredHints)
	emittedCount := r.emittedCount
	r.mu.Unlock()

	pipeCfg := GroundedACIPipelineConfig{
		ACIConfig: DefaultACIConfig(),
		NavConfig: NavConfig{TopK: 8},
		NEVIMode:  NEVIModeUncalibratedReal, // Strictly uncalibrated; zero fabricated NEVI!
		SnapshotWorld: &SQLiteSnapshotWorld{
			DBPath:    r.dbPath,
			Immutable: false,
			Obs:       obsMap,
		},
		Precedents: precedents,
		EvidenceOptions: PublicEvidenceOptions{
			MaxSeq:         ev.CommittedSeq,
			DeliveredHints: deliveredCopy,
		},
	}

	pipeRes, err := RunGroundedSessionPipeline(ctx, pipeCfg, targetRec)
	if err != nil {
		entry.PilotReason = "pipeline_error"
		entry.Error = err.Error()
		r.appendTrace(entry)
		return nil, nil
	}
	if len(pipeRes.Steps) == 0 {
		entry.PilotReason = "no_committed_steps"
		r.appendTrace(entry)
		return nil, nil
	}

	last := pipeRes.Steps[len(pipeRes.Steps)-1]
	entry.ExecutionState = last.Decision.ExecutionState
	entry.TriggerReasons = slices.Clone(last.Decision.TriggerReasons)
	entry.ProblemKey = last.StepInput.ProblemKey
	entry.RelevantEvidenceDigest = last.StepInput.RelevantEvidenceDigest
	entry.ObservedCuesCount = len(last.StepInput.ObservedPublicCues)
	entry.L1Query = last.L1Query
	entry.L1RetrievedSessionIDs = slices.Clone(last.L1RetrievedSessionIDs)
	entry.L2SnapshotConsistent = last.L2SnapshotConsistent
	entry.ACIDecision = last.Decision.Decision
	entry.ACIReasonCode = last.Decision.ReasonCode
	entry.CandidateID = last.Decision.CandidateID

	// Fail closed unless ALL real Gates 0..6 passed and stopped strictly at Gate 7 uncalibrated NEVI.
	if !ev.ReadThreadAvailable {
		entry.PilotReason = "read_thread_unavailable"
		r.appendTrace(entry)
		return nil, nil
	}
	if !last.L2SnapshotConsistent {
		entry.PilotReason = "l2_snapshot_inconsistent"
		r.appendTrace(entry)
		return nil, nil
	}
	if uint64(ev.FenceEpoch) != last.L2SnapshotRevision.FenceEpoch {
		entry.PilotReason = "fence_epoch_mismatch"
		r.appendTrace(entry)
		return nil, nil
	}
	if last.Decision.Decision != ACIInsufficientEvidence || last.Decision.ReasonCode != ReasonNEVIUnknownOrInsufficient {
		entry.PilotReason = "aci_gate_silent:" + string(last.Decision.ReasonCode)
		r.appendTrace(entry)
		return nil, nil
	}

	var matched *GroundedPrecedent
	for i := range precedents {
		if precedents[i].CandidateID == last.Decision.CandidateID && precedents[i].CandidateVersion == last.Decision.CandidateVersion {
			matched = &precedents[i]
			break
		}
	}
	if matched == nil || !matched.Locator.Valid() {
		entry.PilotReason = "matched_candidate_invalid"
		r.appendTrace(entry)
		return nil, nil
	}
	locSID := matched.Locator.SessionID
	entry.LocatorSessionID = locSID

	dedupKey := locSID + "|" + last.StepInput.RelevantEvidenceDigest
	r.mu.Lock()
	alreadySession := r.emittedSessions[locSID]
	alreadyDigest := r.emittedDigests[dedupKey]
	if emittedCount >= r.maxHintsPerRun {
		r.mu.Unlock()
		entry.PilotReason = "pilot_hint_cap_reached"
		r.appendTrace(entry)
		return nil, nil
	}
	if alreadySession || alreadyDigest {
		r.mu.Unlock()
		entry.PilotReason = "pilot_candidate_already_emitted"
		r.appendTrace(entry)
		return nil, nil
	}

	cueLabel := ""
	if len(matched.RequiredDisambiguationCues) > 0 {
		cueLabel = matched.RequiredDisambiguationCues[0]
	}
	content := fmt.Sprintf(
		"[ACI_PRECEDENT_HINT] locator=%s | Triggered after unresolved stall/failure on %s. Earlier repo session %s modified related code (%s). Use read_thread(id=%q) to inspect its public history if helpful.",
		locSID,
		sanitizeSingleLineToken(last.StepInput.ProblemKey, 40),
		locSID,
		sanitizeSingleLineToken(cueLabel, 48),
		locSID,
	)
	if len(content) > 310 {
		content = fmt.Sprintf(
			"[ACI_PRECEDENT_HINT] locator=%s | Earlier repo session touched %s. Call read_thread(id=%q) to inspect its public history if helpful.",
			locSID,
			sanitizeSingleLineToken(cueLabel, 40),
			locSID,
		)
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s|%s", ev.SessionID, ev.CommittedStepIndex, locSID, content)))
	hintID := "aci_pilot_" + hex.EncodeToString(h[:12])
	payloadSum := sha256.Sum256([]byte(content))
	payloadSHA := hex.EncodeToString(payloadSum[:])

	r.emittedCount++
	r.emittedSessions[locSID] = true
	r.emittedDigests[dedupKey] = true
	r.pendingHintByID[hintID] = PublicHintDeliveryBinding{
		Locator:          locSID,
		Arm:              ArmACIExplore,
		CandidateID:      matched.CandidateID,
		CandidateVersion: matched.CandidateVersion,
	}
	r.mu.Unlock()

	entry.PilotAction = "propose_locator_hint"
	entry.PilotReason = "gates_0_to_6_passed_uncalibrated_nevi_pilot_emit"
	entry.HintID = hintID
	entry.HintPayloadSHA256 = payloadSHA
	r.appendTrace(entry)

	return &runtime.ExperimentalCognitiveHintProposal{
		HintID:             hintID,
		Content:            content,
		ExpectedFenceEpoch: ev.FenceEpoch,
		SourceSessionIDs:   []string{locSID},
		ExecuteRepair:      false, // Hard invariant: Level 4 repair execution permanently forbidden.
	}, nil
}

func (r *ExperimentalACIPilotRunner) onRequestDelivered(dev runtime.ExperimentalRequestDeliveryEvent) {
	if dev.DeliveredHintSeq < 0 || dev.DeliveredHintID == "" {
		return
	}
	r.mu.Lock()
	if binding, ok := r.pendingHintByID[dev.DeliveredHintID]; ok {
		binding.MessageSeq = dev.DeliveredHintSeq
		r.deliveredHints = append(r.deliveredHints, binding)
		delete(r.pendingHintByID, dev.DeliveredHintID)
	}
	r.mu.Unlock()

	delivered := true
	r.appendTrace(ACIPilotTraceEntry{
		Timestamp:             time.Now().UTC().Format(time.RFC3339Nano),
		SessionID:             dev.SessionID,
		RunID:                 dev.RunID,
		CommittedStepIndex:    dev.Step,
		NEVIMode:              NEVIModeUncalibratedReal,
		NEVICalibrated:        false,
		PilotAction:           "hint_delivered_to_provider_request",
		HintID:                dev.DeliveredHintID,
		HintPayloadSHA256:     dev.DeliveredHintSHA256,
		Delivered:             &delivered,
		DeliveredRequestIndex: dev.RequestIndex,
		DeliveredHintSeq:      dev.DeliveredHintSeq,
	})
}

func sanitizeSingleLineToken(s string, maxLen int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	if s == "" {
		return "unknown"
	}
	if len(s) > maxLen {
		s = s[:maxLen]
	}
	return s
}

var reDiffGitPath = regexp.MustCompile(`(?m)^diff --git a/([^\s]+) b/([^\s]+)`)

// extractHistoryPublicCodeCues derives candidate file/module disambiguation cues strictly from a
// historical session's own public diff and public tool calls (zero target peeking, zero hidden reasoning).
func extractHistoryPublicCodeCues(sess *corpus.Session) []string {
	if sess == nil {
		return nil
	}
	var primary, secondary []string
	add := func(dst *[]string, raw string) {
		norm := NormalizePublicCodeCuePath(raw)
		if norm == "" {
			return
		}
		base := filepath.Base(norm)
		if base == "__init__.py" || base == "setup.py" || base == "conftest.py" {
			return
		}
		if slices.Contains(*dst, norm) {
			return
		}
		*dst = append(*dst, norm)
	}

	// 1. Prefer files explicitly modified in the historical PR diff (public exit/final patch).
	for _, msg := range sess.Msgs {
		for _, m := range reDiffGitPath.FindAllStringSubmatch(msg.Content, 32) {
			if len(m) > 2 {
				p := m[2]
				if strings.Contains(strings.ToLower(p), "test") {
					add(&secondary, p)
				} else {
					add(&primary, p)
				}
			}
		}
	}
	// 2. Fallback: public code file paths referenced in the historical session's goal/public messages.
	if len(primary) == 0 {
		for _, fc := range extractPublicCodeFileCues(sess.Thread.Goal, "") {
			add(&primary, fc)
		}
	}
	if len(primary) == 0 && len(secondary) == 0 {
		for _, msg := range sess.Msgs {
			if msg.Role == "user" || msg.Role == "tool" {
				for _, fc := range extractPublicCodeFileCues("", msg.Content) {
					if strings.Contains(strings.ToLower(fc), "test") {
						add(&secondary, fc)
					} else {
						add(&primary, fc)
					}
					if len(primary) >= 4 {
						break
					}
				}
			}
			if len(primary) >= 4 {
				break
			}
		}
	}

	out := make([]string, 0, 6)
	for _, p := range primary {
		if len(out) < 4 {
			out = append(out, p)
		}
	}
	for _, s := range secondary {
		if len(out) < 6 && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func buildGroundedPrecedentsFromHistory(historyRecs []*PublicSessionRecord) ([]GroundedPrecedent, map[string]bool) {
	precedents := make([]GroundedPrecedent, 0, len(historyRecs)*2)
	obsMap := make(map[string]bool, len(historyRecs))
	for _, rec := range historyRecs {
		if rec == nil || rec.Session == nil || rec.SessionFenced {
			continue
		}
		hs := rec.Session
		cues := extractHistoryPublicCodeCues(hs)
		if len(cues) == 0 {
			continue
		}
		obsRef := hs.ID + ":0"
		obsMap[obsRef] = true
		availAt := hs.Created
		if availAt.IsZero() {
			availAt = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		for idx, cue := range cues {
			candID := fmt.Sprintf("hist_%s_%d", hs.ID, idx)
			itemID := fmt.Sprintf("ep_%s_%d", hs.ID, idx)
			precedents = append(precedents, GroundedPrecedent{
				CandidateID:      candID,
				CandidateVersion: "v1",
				Session:          hs,
				Locator: HintLocator{
					SessionID: hs.ID,
				},
				ErrorClass: "repo_precedent",
				EpistemicItem: EpistemicItem{
					ID:                 itemID,
					Version:            "v1",
					ClaimKey:           "hist_cue:" + hs.ID + ":" + cue,
					ProvenanceSessions: []string{hs.ID},
					Justifications: [][]belief.Locator{
						{{Kind: belief.Obs, Ref: obsRef}},
					},
				},
				VersionStatus:              VersionCompatible,
				VerificationPassCount:      1, // Single historical trace -> Locator-Only pointer (never Level 3/4).
				RequiredDisambiguationCues: []string{cue},
				MetadataTags:               []string{"scope=same_repo", "source=history"},
				AvailableAt:                availAt,
			})
		}
	}
	return precedents, obsMap
}

// VibeMemBenchHistoryFile specifies one strictly earlier historical trajectory to import into an
// isolated LumenCortex SQLite Session Store for the VibeMemBench pilot.
type VibeMemBenchHistoryFile struct {
	InstanceID string `json:"instance_id"`
	Number     int    `json:"number"`
	Path       string `json:"path"`
}

// VibeMemBenchImportReport summarizes a strictly causal, public-only history import.
type VibeMemBenchImportReport struct {
	TargetInstanceID         string   `json:"targetInstanceId"`
	TargetNumber             int      `json:"targetNumber"`
	Repo                     string   `json:"repo"`
	DBPath                   string   `json:"dbPath"`
	ImportedSessionIDs       []string `json:"importedSessionIds"`
	ImportedMessageCount     int      `json:"importedMessageCount"`
	StrippedReasoningFields  int      `json:"strippedReasoningFields"`
	ExcludedNonCausalCount   int      `json:"excludedNonCausalCount"`
}

type rawTrajFile struct {
	Messages []rawTrajMessage `json:"messages"`
}

type rawTrajMessage struct {
	Role                   string         `json:"role"`
	Content                any            `json:"content"`
	ToolCalls              []rawToolCall  `json:"tool_calls,omitempty"`
	ToolCallID             string         `json:"tool_call_id,omitempty"`
	ReasoningContent       any            `json:"reasoning_content,omitempty"`
	ProviderSpecificFields map[string]any `json:"provider_specific_fields,omitempty"`
	Extra                  map[string]any `json:"extra,omitempty"`
}

type rawToolCall struct {
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

var rePRDescription = regexp.MustCompile(`(?s)<pr_description>\s*(.*?)\s*</pr_description>`)

// ImportVibeMemBenchHistory imports strictly causally earlier VibeMemBench historical trajectories
// (number(H) < targetNumber, instance_id != targetInstanceID) into an isolated LumenCortex SQLite
// session.Store, strictly stripping hidden reasoning (`reasoning_content`, `provider_specific_fields`,
// `extra`) and truncating verbose tool outputs while preserving public PR descriptions, public tool
// invocations/results, and the earlier historical PR's public final diff.
func ImportVibeMemBenchHistory(
	ctx context.Context,
	workspaceDir string,
	stateDir string,
	repo string,
	targetInstanceID string,
	targetNumber int,
	files []VibeMemBenchHistoryFile,
) (*VibeMemBenchImportReport, error) {
	if (strings.TrimSpace(stateDir) == "" && strings.TrimSpace(workspaceDir) == "") || strings.TrimSpace(targetInstanceID) == "" || targetNumber <= 0 {
		return nil, errors.New("vibemembench import: stateDir or workspaceDir, targetInstanceID, and positive targetNumber are required")
	}
	if strings.TrimSpace(workspaceDir) != "" {
		eng, err := runtime.OpenContext(ctx, runtime.Options{
			Workspace: workspaceDir,
			RepoDir:   stateDir,
		})
		if err != nil {
			return nil, fmt.Errorf("vibemembench import: init workspace binding: %w", err)
		}
		if strings.TrimSpace(stateDir) == "" {
			stateDir = filepath.Dir(eng.Health().Database)
		}
		if err := eng.Close(); err != nil {
			return nil, fmt.Errorf("vibemembench import: close init engine: %w", err)
		}
	}
	store, err := session.OpenContext(ctx, stateDir)
	if err != nil {
		return nil, fmt.Errorf("vibemembench import: open store: %w", err)
	}
	defer store.Close()

	report := &VibeMemBenchImportReport{
		TargetInstanceID: targetInstanceID,
		TargetNumber:     targetNumber,
		Repo:             repo,
		DBPath:           filepath.Join(stateDir, "lumencortex.db"),
	}

	sortedFiles := slices.Clone(files)
	sort.Slice(sortedFiles, func(i, j int) bool {
		if sortedFiles[i].Number != sortedFiles[j].Number {
			return sortedFiles[i].Number < sortedFiles[j].Number
		}
		return sortedFiles[i].InstanceID < sortedFiles[j].InstanceID
	})

	baseTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	items := make([]session.ImportedSession, 0, len(sortedFiles))
	for idx, hf := range sortedFiles {
		// Hard causal isolation boundary: NEVER import target task or any future/equal PR number.
		if hf.InstanceID == targetInstanceID || hf.Number >= targetNumber || hf.Number <= 0 {
			report.ExcludedNonCausalCount++
			continue
		}
		rawBytes, err := os.ReadFile(hf.Path)
		if err != nil {
			return nil, fmt.Errorf("vibemembench import: read %s: %w", hf.Path, err)
		}
		var traj rawTrajFile
		if err := json.Unmarshal(rawBytes, &traj); err != nil {
			return nil, fmt.Errorf("vibemembench import: parse %s: %w", hf.Path, err)
		}

		goal := fmt.Sprintf("Historical PR %s (%s)", hf.InstanceID, repo)
		var msgs []protocol.Message
		var finalDiff string
		for _, rm := range traj.Messages {
			if rm.ReasoningContent != nil {
				report.StrippedReasoningFields++
			}
			if len(rm.ProviderSpecificFields) > 0 {
				report.StrippedReasoningFields++
			}
			if len(rm.Extra) > 0 {
				report.StrippedReasoningFields++
			}
			contentStr := flattenPublicContent(rm.Content)
			switch rm.Role {
			case "system":
				continue
			case "user":
				if m := rePRDescription.FindStringSubmatch(contentStr); len(m) > 1 {
					prDesc := strings.TrimSpace(m[1])
					firstLine := ""
					for _, ln := range strings.Split(prDesc, "\n") {
						trimmed := strings.TrimSpace(ln)
						if trimmed == "" || strings.EqualFold(trimmed, "Consider the following PR description:") {
							continue
						}
						firstLine = trimmed
						break
					}
					if firstLine != "" {
						firstLine = truncateUTF8(firstLine, 200)
						goal = fmt.Sprintf("[%s] %s", hf.InstanceID, firstLine)
					}
					contentStr = "Historical PR (" + hf.InstanceID + "):\n" + truncateUTF8(prDesc, 4000)
				} else {
					contentStr = truncateUTF8(contentStr, 4000)
				}
				if strings.TrimSpace(contentStr) != "" {
					msgs = append(msgs, protocol.Message{
						Role:    "user",
						Content: contentStr,
					})
				}
			case "assistant":
				var tcs []protocol.ToolCall
				for _, tc := range rm.ToolCalls {
					if strings.TrimSpace(tc.Function.Name) == "" {
						continue
					}
					id := strings.TrimSpace(tc.ID)
					if id == "" {
						id = fmt.Sprintf("call_%d", len(tcs)+1)
					}
					tcs = append(tcs, protocol.ToolCall{
						ID:        id,
						Name:      tc.Function.Name,
						Arguments: json.RawMessage(normalizeToolArgsJSON(tc.Function.Arguments)),
					})
				}
				pubText := truncateUTF8(strings.TrimSpace(contentStr), 2000)
				if pubText == "" && len(tcs) == 0 {
					continue
				}
				msgs = append(msgs, protocol.Message{
					Role:      "assistant",
					Content:   pubText,
					ToolCalls: tcs,
				})
			case "tool":
				toolOut := truncateUTF8(strings.TrimSpace(contentStr), 2000)
				if toolOut == "" {
					continue
				}
				msgs = append(msgs, protocol.Message{
					Role:       "tool",
					ToolCallID: strings.TrimSpace(rm.ToolCallID),
					Content:    toolOut,
				})
			case "exit":
				// Historical PR's own final public patch (strictly earlier PR number < targetNumber).
				if strings.TrimSpace(contentStr) != "" {
					finalDiff = truncateUTF8(strings.TrimSpace(contentStr), 12000)
				}
			}
		}

		if finalDiff != "" {
			var touchedFiles []string
			for _, m := range reDiffGitPath.FindAllStringSubmatch(finalDiff, 24) {
				if len(m) > 2 {
					p := strings.TrimSpace(m[2])
					if p != "" && !slices.Contains(touchedFiles, p) {
						touchedFiles = append(touchedFiles, p)
						if len(touchedFiles) >= 6 {
							break
						}
					}
				}
			}
			if len(touchedFiles) > 0 {
				goal = truncateUTF8(goal+" | files: "+strings.Join(touchedFiles, ", "), 420)
			}
			msgs = append(msgs, protocol.Message{
				Role:    "assistant",
				Content: "Historical PR " + hf.InstanceID + " resolved patch:\n```diff\n" + finalDiff + "\n```",
			})
		}
		if len(msgs) == 0 {
			continue
		}
		// Keep imported transcript bounded so SQLite + recall/read_thread remain fast and clean.
		if len(msgs) > 60 {
			head := msgs[:12]
			tail := msgs[len(msgs)-48:]
			msgs = append(head, tail...)
		}

		// Sanitize session ID to satisfy Core's strict locator/session ID rules.
		sid := sanitizePilotSessionID(hf.InstanceID)
		createdAt := baseTime.Add(time.Duration(idx+1) * time.Hour)
		items = append(items, session.ImportedSession{
			Session: session.Session{
				ID:        sid,
				Goal:      goal,
				Status:    "completed",
				CreatedAt: createdAt,
				UpdatedAt: createdAt.Add(10 * time.Minute),
			},
			Messages: msgs,
		})
		report.ImportedSessionIDs = append(report.ImportedSessionIDs, sid)
		report.ImportedMessageCount += len(msgs)
	}

	if len(items) == 0 {
		return nil, errors.New("vibemembench import: zero valid causal historical sessions to import")
	}
	if err := store.ImportSessions(ctx, items); err != nil {
		return nil, fmt.Errorf("vibemembench import: store.ImportSessions: %w", err)
	}
	return report, nil
}

func flattenPublicContent(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		var parts []string
		for _, elem := range x {
			if m, ok := elem.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "thinking" || t == "reasoning" {
					continue
				}
				if txt, ok := m["text"].(string); ok && strings.TrimSpace(txt) != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func normalizeToolArgsJSON(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		b, _ := json.Marshal(map[string]string{"raw": truncateUTF8(trimmed, 512)})
		return string(b)
	}
	return trimmed
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes || maxBytes <= 0 {
		return s
	}
	return cutUTF8Head(s, maxBytes)
}

func sanitizePilotSessionID(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "vmb_hist"
	}
	if !knowledge.SafeExperienceText(out, 96) {
		return "vmb_hist"
	}
	return out
}

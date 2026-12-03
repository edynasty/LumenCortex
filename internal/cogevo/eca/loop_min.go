package eca

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

// PrecedentEpisodeNote is DF-3 / DF-7 Tier-3 output: a concise, locator-grounded explanation
// anchored to an attention.Resolve triple (Failure -> Change -> Same-Tool Success).
type PrecedentEpisodeNote struct {
	NoteID           string
	TaskID           string
	TaskFingerprint  string // distinct dataset/workspace task fingerprint for Tier-4 independence (P5-L4-07)
	SessionID        string
	LineageRoot      string
	ErrorClass       string
	Etiology         ErrorEtiology // domain vs non-domain stratification (P5-L4-07)
	FailLocator      string
	ChangeLocator    string
	SuccessLocator   string
	TriggeredHintID  string // HintID attribution when a hint preceded resolution (P5-LOOP-05)
	AuthoredByModel  bool   // true ONLY when Explanation was supplied by model/author (P5-LOOP-05)
	Explanation      string
	ProvenanceSource []string
}

// CrossTaskStrategy is DF-7 Tier-4 output: promoted ONLY when supported by verified domain-execution
// episodes from >= 2 independent tasks (distinct TaskID/TaskFingerprint, distinct SessionID/Lineage,
// and non-generic domain error class; fixes P5-L4-07).
type CrossTaskStrategy struct {
	StrategyID       string
	ErrorClass       string
	SupportingNotes  []PrecedentEpisodeNote
	DistinctTaskIDs  []string
	Promoted         bool
	ProvenanceSource []string
}

// MinimalLoopStepTrace records the observable DF-3 closed-loop data path including REAL
// outcome->future-decision feedback edges (fixes P5-LOOP-01..06, P5-L4-12):
//
//	Edge 1: L1 NavIndex.Navigate (with lineage-root + temporal causal guard) -> PrecedentCandidate
//	Edge 2: L3 Decide (consuming L2 verdicts & persistent per-session tracker) -> Locator-Only DF-6 Hint
//	Edge 3: attention.Resolve Closure -> PrecedentEpisodeNote (carrying HintID) -> re-indexable into L1
//	Edge 4: Genuine Verification Failure -> L2 Opposing-Polarity Item -> Real Snapshot Re-Eval -> feeds back into L3!
type MinimalLoopStepTrace struct {
	Edge1NavHits        int
	Edge1Candidate      *PrecedentCandidate
	Edge2Decision       InterventionDecision
	Edge3EpisodeNote    *PrecedentEpisodeNote
	Edge4Counterexample *EpistemicItem
	Edge4L2VerdictAfter map[string]EpistemicVerdict
}

// MinimalLoopCoordinator owns persistent cross-step and cross-session research state for DF-3
// (fixes P5-LOOP-01, P5-LOOP-03, P5-ARCH-03):
//   - Persistent L3SessionTracker per active session (preserving PushesUsed/PushedClasses/PushedLineages)
//   - Live L2 verdict feedback map suppressing conflicted/stale/withheld ClaimKeys in future Decide calls
//   - Indexed PrecedentEpisodeNote store retrievable by subsequent sessions via L1 NavIndex
type MinimalLoopCoordinator struct {
	Trackers         map[string]*L3SessionTracker
	SuppressedClaims map[string]bool
	StoredNotes      []PrecedentEpisodeNote
}

func NewMinimalLoopCoordinator() *MinimalLoopCoordinator {
	return &MinimalLoopCoordinator{
		Trackers:         map[string]*L3SessionTracker{},
		SuppressedClaims: map[string]bool{},
	}
}

// SessionTracker returns (or initializes) the persistent L3SessionTracker for a session,
// inheriting any L2-suppressed claim keys recorded from prior counterexamples.
func (c *MinimalLoopCoordinator) SessionTracker(sessionID, lineageRoot string) *L3SessionTracker {
	st, ok := c.Trackers[sessionID]
	if !ok {
		st = NewL3SessionTracker(sessionID, lineageRoot)
		c.Trackers[sessionID] = st
	}
	for ck, blocked := range c.SuppressedClaims {
		if blocked {
			st.SuppressedClaimKeys[ck] = true
		}
	}
	return st
}

// RecordL2Feedback propagates L2 Conflicted/Stale/Withheld verdicts to all active & future sessions (P5-LOOP-01).
func (c *MinimalLoopCoordinator) RecordL2Feedback(claimKeyByItemID map[string]string, verdicts map[string]EpistemicVerdict) {
	for id, v := range verdicts {
		ck := claimKeyByItemID[id]
		if ck == "" {
			continue
		}
		if !v.Usable || v.Logical == LogicConflicted || v.Logical == LogicStale || v.Logical == LogicWithdrawn || v.Privacy == PrivacyWithheld {
			c.SuppressedClaims[ck] = true
			for _, st := range c.Trackers {
				st.SuppressedClaimKeys[ck] = true
			}
		}
	}
}

// EpisodeNoteToCorpusSession converts a closed PrecedentEpisodeNote into an indexable session
// entry so subsequent sessions can retrieve and act on learned notes via L1 NavIndex (P5-LOOP-01).
// P6-ID10-01: preserves ALL real ProvenanceSources on the returned corpus.Session (failing closed if
// provenance is empty) so synthetic "note_*" IDs can NEVER bypass SQLite source_fences or live auth.
func EpisodeNoteToCorpusSession(note *PrecedentEpisodeNote, completedAt time.Time) (*corpus.Session, []monitor.Call) {
	if note == nil {
		return nil, nil
	}
	var prov []string
	addProv := func(s string) {
		if s != "" && !slices.Contains(prov, s) {
			prov = append(prov, s)
		}
	}
	for _, s := range note.ProvenanceSource {
		addProv(s)
	}
	addProv(note.SessionID)
	addProv(note.LineageRoot)
	if len(prov) == 0 {
		return nil, nil
	}
	slices.Sort(prov)

	sid := "note_" + note.NoteID
	argsJSON, _ := json.Marshal(map[string]string{"cmd": note.Explanation, "fail_locator": note.FailLocator})
	sess := &corpus.Session{
		ID:                sid,
		Task:              note.TaskID,
		ProvenanceSources: prov,
		Thread: threadctx.Thread{
			ID:        sid,
			Goal:      note.ErrorClass,
			Final:     note.Explanation,
			Status:    "completed",
			UpdatedAt: completedAt,
		},
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "n1", Name: "bash", Arguments: argsJSON}}},
			{Role: "tool", Name: "bash", ToolCallID: "n1", Content: note.ErrorClass + "\n" + note.Explanation},
		},
		Seqs: []int64{1, 2},
	}
	calls := []monitor.Call{
		{ID: "n1", Seq: 1, Batch: 1, Tool: "bash", Args: note.ErrorClass, Result: note.ErrorClass, Outcome: monitor.Failed},
		{ID: "n2", Seq: 2, Batch: 2, Tool: "edit_file", Args: note.ChangeLocator + " " + note.Explanation, Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "n3", Seq: 3, Batch: 3, Tool: "bash", Args: note.ErrorClass, Result: "passed", Outcome: monitor.OK},
	}
	return sess, calls
}

// BuildPrecedentFromNav implements DF-3 Edge 1 (L1 -> L3) with lineage-root exclusion (P5-LOOP-04).
// For offline temporal replay, call BuildPrecedentFromNavAtTime to enforce endedBefore <= activeStart (P5-LOOP-06).
func BuildPrecedentFromNav(
	ctx context.Context,
	nav *NavIndex,
	historyBySession map[string][]monitor.Call,
	lineageBySession map[string]string,
	currentLineage string,
	failCall monitor.Call,
	liveAuth func(string) bool,
) (int, *PrecedentCandidate, error) {
	return BuildPrecedentFromNavAtTime(ctx, nav, historyBySession, lineageBySession, currentLineage, failCall, liveAuth, nil, time.Time{}, "")
}

// BuildPrecedentFromNavAtTime implements DF-3 Edge 1 with:
//   - LineageRoot exclusion (P5-LOOP-04)
//   - Temporal causal guard: when activeStart is non-zero, rejects any prior session whose recorded
//     end time is missing or AFTER activeStart (fixes P5-LOOP-06 22/45 future-session leak on F1)
//   - Optional claimKey binding so L3 Decide can suppress conflicted claims via L2 feedback (P5-LOOP-01)
func BuildPrecedentFromNavAtTime(
	ctx context.Context,
	nav *NavIndex,
	historyBySession map[string][]monitor.Call,
	lineageBySession map[string]string,
	currentLineage string,
	failCall monitor.Call,
	liveAuth func(string) bool,
	sessionEndTime map[string]time.Time,
	activeStart time.Time,
	claimKey string,
) (int, *PrecedentCandidate, error) {
	cue := attention.Cue(failCall)
	if cue == "" {
		return 0, nil, nil
	}
	targetClass := monitor.DiagnosticClass(failCall)
	nr, err := nav.Navigate(ctx, cue, liveAuth)
	if err != nil {
		return 0, nil, err
	}
	for _, ev := range nr.Raw {
		if ev.SessionID == "" {
			continue
		}
		lin := lineageBySession[ev.SessionID]
		if lin == "" {
			lin = ev.SessionID
		}
		if lin == currentLineage {
			continue
		}
		// P5-LOOP-06 & P6-AUD-LOOP-01: temporal causal guard prevents retrieving future or
		// still-running unfinished sessions! Only fall back to bs.Thread.UpdatedAt when
		// bs.Thread.Status is an explicit terminal state (never "running"/"created"/"").
		if !activeStart.IsZero() {
			var ended time.Time
			if sessionEndTime != nil {
				ended = sessionEndTime[ev.SessionID]
			}
			if ended.IsZero() {
				if g := nav.gen.Load(); g != nil {
					if bs := g.backingSessions[ev.SessionID]; bs != nil && isTerminalSessionStatus(bs.Thread.Status) {
						ended = bs.Thread.UpdatedAt
					}
				}
			}
			if ended.IsZero() || ended.After(activeStart) {
				continue
			}
		}
		hist := historyBySession[ev.SessionID]
		for idx, hc := range hist {
			if hc.Outcome != monitor.Failed {
				continue
			}
			if monitor.DiagnosticClass(hc) != targetClass {
				continue
			}
			res := attention.Resolve(hist, idx)
			if !res.Resolved {
				continue
			}
			linked := CausalPrecedentLinked(hist, idx, res)
			// P6-ID10-02(e): resolve exact 1-based Ordinal when a multi-call assistant row holds
			// duplicate CallIDs so L1 -> L3 -> HintLocator disambiguates cleanly.
			ord := 0
			if g := nav.gen.Load(); g != nil {
				if bs := g.backingSessions[ev.SessionID]; bs != nil {
					for mi, seq := range bs.Seqs {
						if seq == hc.Seq && mi < len(bs.Msgs) && bs.Msgs[mi].Role == "assistant" && len(bs.Msgs[mi].ToolCalls) > 1 {
							tcs := bs.Msgs[mi].ToolCalls
							// Match both CallID and normalized args when duplicate CallIDs exist on the row.
							matchedOrd := 0
							for ci, tc := range tcs {
								if tc.ID != hc.ID {
									continue
								}
								if matchedOrd == 0 {
									matchedOrd = ci + 1
								}
								if hc.Args != "" && strings.Contains(string(tc.Arguments), hc.Args) {
									matchedOrd = ci + 1
									break
								}
							}
							// Also count same-seq, same-ID predecessors in hist if args were summarized.
							if matchedOrd > 0 {
								sameBefore := 0
								for k := 0; k < idx; k++ {
									if hist[k].Seq == hc.Seq && hist[k].ID == hc.ID {
										sameBefore++
									}
								}
								if sameBefore > 0 {
									seen := 0
									for ci, tc := range tcs {
										if tc.ID == hc.ID {
											if seen == sameBefore {
												matchedOrd = ci + 1
												break
											}
											seen++
										}
									}
								}
							}
							ord = matchedOrd
							break
						}
					}
				}
			}
			// CompactText is diagnostic-only metadata; L3 Decide emits a Locator-only HintEnvelope
			// carrying (SourceSessionID, Seq, Ordinal, CallID) without persisting historical source prose (Owner §8).
			text := fmt.Sprintf("locator=%s class=%s", ev.ExactLocator, targetClass)
			return len(nr.Raw), &PrecedentCandidate{
				SourceSessionID: ev.SessionID,
				LineageRoot:     lin,
				Seq:             hc.Seq,
				Ordinal:         ord,
				CallID:          hc.ID,
				ClaimKey:        claimKey,
				CausalLinked:    linked,
				MatchedIDFNats:  ev.ExcessInfoNats,
				CompactText:     text,
			}, nil
		}
	}
	return len(nr.Raw), nil, nil
}

// CloseEpisodeNote implements DF-3 Edge 3: closes a session's failure resolution using
// attention.Resolve (strict causal triple) into a locator-grounded PrecedentEpisodeNote.
// Phase 6 (P5-LOOP-05 / P5-L4-07): records Etiology, distinguishes model-authored vs fallback
// template explanation via AuthoredByModel, and supports HintID attribution via CloseEpisodeNoteWithMeta.
func CloseEpisodeNote(taskID, sessionID string, calls []monitor.Call, modelExplanation string) (*PrecedentEpisodeNote, bool) {
	return CloseEpisodeNoteWithMeta(taskID, canonicalTaskFingerprint(taskID), sessionID, sessionID, "", calls, modelExplanation)
}

// CloseEpisodeNoteWithMeta closes an episode note with explicit TaskFingerprint, LineageRoot,
// and TriggeredHintID attribution (P5-LOOP-05, P5-L4-07, P6-AUD-L4-04).
func CloseEpisodeNoteWithMeta(taskID, taskFingerprint, sessionID, lineageRoot, triggeredHintID string, calls []monitor.Call, modelExplanation string) (*PrecedentEpisodeNote, bool) {
	if lineageRoot == "" {
		lineageRoot = sessionID
	}
	if taskFingerprint == "" {
		taskFingerprint = canonicalTaskFingerprint(taskID)
	}
	for i, c := range calls {
		if c.Outcome != monitor.Failed {
			continue
		}
		res := attention.Resolve(calls, i)
		if !res.Resolved || res.Change < 0 || res.Success < 0 {
			continue
		}
		if !CausalPrecedentLinked(calls, i, res) {
			continue
		}
		errClass := monitor.DiagnosticClass(c)
		eti := ClassifyEtiology(c)
		exp := strings.TrimSpace(modelExplanation)
		authored := exp != ""
		if !authored {
			exp = fmt.Sprintf("Resolved %s after %s -> %s", errClass, calls[res.Change].Tool, calls[res.Success].Tool)
		}
		return &PrecedentEpisodeNote{
			NoteID:           fmt.Sprintf("pnote_%s_%d", sessionID, c.Seq),
			TaskID:           taskID,
			TaskFingerprint:  taskFingerprint,
			SessionID:        sessionID,
			LineageRoot:      lineageRoot,
			ErrorClass:       errClass,
			Etiology:         eti,
			FailLocator:      fmt.Sprintf("%s#%d", sessionID, c.Seq),
			ChangeLocator:    fmt.Sprintf("%s#%d", sessionID, calls[res.Change].Seq),
			SuccessLocator:   fmt.Sprintf("%s#%d", sessionID, calls[res.Success].Seq),
			TriggeredHintID:  triggeredHintID,
			AuthoredByModel:  authored,
			Explanation:      exp,
			ProvenanceSource: []string{sessionID},
		}, true
	}
	return nil, false
}

var reTaskTrialSuffix = regexp.MustCompile(`(?i)(?:[@#].*|(?::|/|-|_)(?:trial|retry|attempt|run|fork)[a-z0-9_-]*)$`)

// isTerminalSessionStatus returns true ONLY for finished session lifecycle states (P6-AUD-LOOP-01).
func isTerminalSessionStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "failed", "closed", "interrupted", "canceled", "cancelled", "done":
		return true
	default:
		return false
	}
}

// canonicalTaskFingerprint normalizes empty-fingerprint task IDs by stripping trial/retry/fork
// suffixes (e.g. "fix-scipy@trial2" -> "fix-scipy") so same-task retries cannot masquerade as
// distinct tasks in PromoteCrossTaskStrategy (fixes P6-AUD-L4-04).
func canonicalTaskFingerprint(taskID string) string {
	s := strings.TrimSpace(taskID)
	for {
		next := reTaskTrialSuffix.ReplaceAllString(s, "")
		if next == s || next == "" {
			break
		}
		s = next
	}
	return s
}

// isGenericNonSpecificErrorClass rejects uninformative shell/exit-code error classes from Tier-4
// cross-task strategy promotion (P5-L4-07).
func isGenericNonSpecificErrorClass(errClass string) bool {
	low := strings.ToLower(strings.TrimSpace(errClass))
	if low == "" || low == "exit status #" || low == "command failed" || low == "error" {
		return true
	}
	if strings.Contains(low, "note text must be") || strings.Contains(low, "command not found") {
		return true
	}
	return false
}

// PromoteCrossTaskStrategy implements DF-7 Tier-4 promotion (fixes P5-L4-07):
// promotes ONLY when supported by >= 2 INDEPENDENT domain-execution notes with:
//   - Non-generic, domain-execution ErrorClass (excluding contract/env noise like note_write or command not found)
//   - Distinct non-empty TaskID AND distinct non-empty TaskFingerprint (prevents task alias spoofing)
//   - Distinct SessionID AND distinct LineageRoot (prevents 1 session / 1 episode under 2 task IDs)
func PromoteCrossTaskStrategy(errorClass string, notes []PrecedentEpisodeNote) CrossTaskStrategy {
	strat := CrossTaskStrategy{
		StrategyID: "strat_" + sanitizeText(errorClass, 32),
		ErrorClass: errorClass,
	}
	if isGenericNonSpecificErrorClass(errorClass) {
		return strat
	}
	var matching []PrecedentEpisodeNote
	taskSeen := map[string]bool{}
	fpSeen := map[string]bool{}
	sessSeen := map[string]bool{}
	linSeen := map[string]bool{}
	srcSeen := map[string]bool{}
	var tasks []string
	var srcs []string
	independentCount := 0

	for _, n := range notes {
		if n.ErrorClass != errorClass {
			continue
		}
		if n.Etiology != "" && n.Etiology != EtiologyDomainExecution {
			continue
		}
		matching = append(matching, n)
		for _, s := range n.ProvenanceSource {
			if s != "" && !srcSeen[s] {
				srcSeen[s] = true
				srcs = append(srcs, s)
			}
		}
		fp := strings.TrimSpace(n.TaskFingerprint)
		if fp == "" {
			fp = canonicalTaskFingerprint(n.TaskID)
		}
		lin := strings.TrimSpace(n.LineageRoot)
		if lin == "" {
			lin = canonicalSessionLineage(n.SessionID)
		} else {
			lin = canonicalSessionLineage(lin)
		}
		if n.TaskID == "" || fp == "" || n.SessionID == "" {
			continue
		}
		if !taskSeen[n.TaskID] && !fpSeen[fp] && !sessSeen[n.SessionID] && !linSeen[lin] {
			taskSeen[n.TaskID] = true
			fpSeen[fp] = true
			sessSeen[n.SessionID] = true
			linSeen[lin] = true
			tasks = append(tasks, n.TaskID)
			independentCount++
		}
	}
	slices.Sort(tasks)
	slices.Sort(srcs)
	strat.SupportingNotes = matching
	strat.DistinctTaskIDs = tasks
	strat.Promoted = independentCount >= 2
	strat.ProvenanceSource = srcs
	return strat
}

// EmitL2CounterexampleItem translates an observed verification failure into an opposing-polarity
// L2 EpistemicItem grounded on the counterexample's observation locator.
func EmitL2CounterexampleItem(claimKey, counterSessionID string, obsSeq int64, counterItemID string) EpistemicItem {
	return EpistemicItem{
		ID:                 counterItemID,
		Version:            "v1",
		ClaimKey:           claimKey,
		Polarity:           -1,
		ProvenanceSessions: []string{counterSessionID},
		Justifications: [][]belief.Locator{
			{{Kind: belief.Obs, Ref: fmt.Sprintf("%s:%d", counterSessionID, obsSeq)}},
		},
	}
}

// EmitL2CounterexampleFromCall guards Edge 4 (P5-LOOP-02 / P5-L4-12): emits an opposing-polarity
// L2 counterexample ONLY when obsCall is an actual FAILED observation (`Outcome == monitor.Failed`)
// with a valid positive Seq. Passing calls (e.g. "4 passed") are strictly rejected!
func EmitL2CounterexampleFromCall(claimKey, counterSessionID string, obsCall monitor.Call, counterItemID string) (EpistemicItem, bool) {
	if claimKey == "" || counterSessionID == "" || obsCall.Seq <= 0 || obsCall.Outcome != monitor.Failed {
		return EpistemicItem{}, false
	}
	return EmitL2CounterexampleItem(claimKey, counterSessionID, obsCall.Seq, counterItemID), true
}

// RunClosedLoopStep exercises all 4 DF-3 edges AND real outcome->decision feedback using a
// persistent MinimalLoopCoordinator, lineage-root exclusion, temporal causal guard, genuine
// failure-only Edge 4, and a caller-supplied real EvidenceSnapshot (fixes P5-LOOP-01..06, P5-L4-12).
func RunClosedLoopStep(
	ctx context.Context,
	coord *MinimalLoopCoordinator,
	nav *NavIndex,
	historyBySession map[string][]monitor.Call,
	lineageBySession map[string]string,
	sessionEndTime map[string]time.Time,
	activeSession *corpus.Session,
	activeStart time.Time,
	activeCalls []monitor.Call,
	arm ControlArm,
	failIdx int,
	liveAuth func(string) bool,
	priorClaim EpistemicItem,
	counterexampleCall *monitor.Call,
	realSnap *EvidenceSnapshot,
	modelExplanation string,
) (MinimalLoopStepTrace, error) {
	var tr MinimalLoopStepTrace
	if activeSession == nil || failIdx < 0 || failIdx >= len(activeCalls) {
		return tr, nil
	}
	curLineage := lineageBySession[activeSession.ID]
	if curLineage == "" {
		curLineage = activeSession.ID
	}
	var st *L3SessionTracker
	if coord != nil {
		st = coord.SessionTracker(activeSession.ID, curLineage)
	} else {
		st = NewL3SessionTracker(activeSession.ID, curLineage)
	}

	// Only observe calls not yet observed by this persistent tracker (P5-LOOP-03)!
	var eti ErrorEtiology
	var errClass string
	var isRepeat bool
	startObs := st.StepCount
	if startObs > failIdx {
		startObs = failIdx
	}
	for i := startObs; i <= failIdx; i++ {
		eti, errClass, isRepeat = st.ObserveCall(activeCalls[i])
	}

	// Edge 1: L1 Navigate -> L3 Candidate (lineage-root excluded + temporal causal guard).
	hits, cand, err := BuildPrecedentFromNavAtTime(
		ctx, nav, historyBySession, lineageBySession, curLineage,
		activeCalls[failIdx], liveAuth, sessionEndTime, activeStart, priorClaim.ClaimKey,
	)
	if err != nil {
		return tr, err
	}
	tr.Edge1NavHits = hits
	tr.Edge1Candidate = cand

	// Edge 2: L3 Decide (consuming L2 suppressed claims & persistent tracker) -> Locator-Only DF-6 Hint.
	tr.Edge2Decision = st.Decide(arm, eti, errClass, isRepeat, activeCalls[failIdx], cand, nav.Epoch())

	// Edge 3: attention.Resolve closes the active trajectory into a PrecedentEpisodeNote with HintID attribution.
	hintID := ""
	if tr.Edge2Decision.Triggered && tr.Edge2Decision.Envelope != nil {
		hintID = tr.Edge2Decision.Envelope.HintID
	}
	if note, ok := CloseEpisodeNoteWithMeta(activeSession.Task, canonicalTaskFingerprint(activeSession.Task), activeSession.ID, curLineage, hintID, activeCalls, modelExplanation); ok {
		tr.Edge3EpisodeNote = note
		if coord != nil {
			coord.StoredNotes = append(coord.StoredNotes, *note)
		}
	}

	// Edge 4: Emit opposing-polarity L2 item ONLY from a genuine FAILED verification observation,
	// evaluate against the real EvidenceSnapshot, and feed L2 verdicts back into MinimalLoopCoordinator!
	if counterexampleCall != nil && priorClaim.ClaimKey != "" {
		if ceItem, ok := EmitL2CounterexampleFromCall(priorClaim.ClaimKey, activeSession.ID, *counterexampleCall, "ce_"+activeSession.ID); ok {
			tr.Edge4Counterexample = &ceItem
			g, err := NewEpistemicGraph([]EpistemicItem{priorClaim, ceItem}, true)
			if err != nil {
				return tr, err
			}
			snap := realSnap
			if snap == nil {
				snap = &EvidenceSnapshot{Consistent: false} // fail closed if caller provided no real snapshot!
			}
			verdicts, _ := EvalSnapshot(g, snap)
			tr.Edge4L2VerdictAfter = verdicts
			if coord != nil {
				coord.RecordL2Feedback(map[string]string{
					priorClaim.ID: priorClaim.ClaimKey,
					ceItem.ID:     ceItem.ClaimKey,
				}, verdicts)
			}
		}
	}
	return tr, nil
}

// DeprecatedStatelessClosedLoopStep is a legacy stateless DF-3 smoke helper retained ONLY for
// backward-compatible historical tests and cmd/eca-exp11 (renamed from RunMinimalClosedLoopStep
// per P6-AUD-LOOP-01). It lacks a persistent MinimalLoopCoordinator and temporal causal guard;
// new callers MUST use RunClosedLoopStep with a persistent coordinator and explicit activeStart.
func DeprecatedStatelessClosedLoopStep(
	ctx context.Context,
	nav *NavIndex,
	historyBySession map[string][]monitor.Call,
	lineageBySession map[string]string,
	activeSession *corpus.Session,
	activeCalls []monitor.Call,
	arm ControlArm,
	failIdx int,
	liveAuth func(string) bool,
	priorClaim EpistemicItem,
	counterexampleObsSeq int64,
) (MinimalLoopStepTrace, error) {
	var ceCall *monitor.Call
	if counterexampleObsSeq > 0 {
		for i := range activeCalls {
			if activeCalls[i].Seq == counterexampleObsSeq && activeCalls[i].Outcome == monitor.Failed {
				c := activeCalls[i]
				ceCall = &c
				break
			}
		}
	}
	var snap *EvidenceSnapshot
	if ceCall != nil && priorClaim.ClaimKey != "" {
		obsMap := map[string]bool{fmt.Sprintf("%s:%d", activeSession.ID, ceCall.Seq): true}
		fileMap := map[string]belief.FileState{}
		for _, cl := range priorClaim.Justifications {
			for _, l := range cl {
				switch l.Kind {
				case belief.Obs:
					obsMap[l.Ref] = true
				case belief.File:
					fileMap[l.Ref] = belief.FileState{Exists: true, Hashable: true, Blob: l.Pin}
				}
			}
		}
		snap = &EvidenceSnapshot{
			Consistent: true,
			Revision:   SnapshotRevision{StoreEpoch: 1, FenceEpoch: nav.Epoch(), CapturedAt: time.Now().UTC()},
			ObsExists:  obsMap,
			Files:      fileMap,
			Versions:   map[string]string{priorClaim.ID: priorClaim.Version, "ce_" + activeSession.ID: "v1"},
		}
	}
	return RunClosedLoopStep(
		ctx, nil, nav, historyBySession, lineageBySession, nil,
		activeSession, time.Time{}, activeCalls, arm, failIdx, liveAuth,
		priorClaim, ceCall, snap, "",
	)
}

package eca

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

// PrecedentEpisodeNote is DF-3 / DF-7 Tier-3 output: a concise, locator-grounded explanation
// anchored to an attention.Resolve triple (Failure -> Change -> Same-Tool Success) that the model
// can author or review using existing Notes / Experience storage without a second learning store.
type PrecedentEpisodeNote struct {
	NoteID           string
	TaskID           string
	SessionID        string
	ErrorClass       string
	FailLocator      string
	ChangeLocator    string
	SuccessLocator   string
	Explanation      string // authored/reviewed explanation, NOT synthetic canned template
	ProvenanceSource []string
}

// CrossTaskStrategy is DF-7 Tier-4 output: promoted ONLY when supported by episodes from >= 2
// distinct tasks, with scope bounded explicitly to its supporting episode set.
type CrossTaskStrategy struct {
	StrategyID       string
	ErrorClass       string
	SupportingNotes  []PrecedentEpisodeNote
	DistinctTaskIDs  []string
	Promoted         bool // true IFF len(DistinctTaskIDs) >= 2
	ProvenanceSource []string
}

// MinimalLoopStepTrace records the observable 4-edge DF-3 data path (OPUS-ECA-27):
//
//	Edge 1: L1 NavIndex.Navigate -> PrecedentCandidate
//	Edge 2: L3 Decide -> DF-6 Append-Only Typed Hint Envelope (OriginCognitiveHint)
//	Edge 3: attention.Resolve Episode Closure -> PrecedentEpisodeNote & >=2-Task Strategy
//	Edge 4: Counterexample Verification Failure -> L2 Opposing-Polarity EpistemicItem
type MinimalLoopStepTrace struct {
	Edge1NavHits        int
	Edge1Candidate      *PrecedentCandidate
	Edge2Decision       InterventionDecision
	Edge3EpisodeNote    *PrecedentEpisodeNote
	Edge4Counterexample *EpistemicItem
	Edge4L2VerdictAfter map[string]EpistemicVerdict
}

// BuildPrecedentFromNav implements DF-3 Edge 1 (L1 -> L3): derives an L3 PrecedentCandidate directly
// from L1 NavIndex.Navigate output + resolved call history, eliminating harness-constructed fakes.
func BuildPrecedentFromNav(
	ctx context.Context,
	nav *NavIndex,
	historyBySession map[string][]monitor.Call,
	lineageBySession map[string]string,
	currentLineage string,
	failCall monitor.Call,
	liveAuth func(string) bool,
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
			text := fmt.Sprintf("Prior session %s (%s) resolved %s via %s",
				ev.SessionID, ev.ExactLocator, targetClass, hist[res.Success].Tool)
			if ev.PartnerText != "" {
				text += " | call: " + cutUTF8Head(ev.PartnerText, 120)
			}
			return len(nr.Raw), &PrecedentCandidate{
				SourceSessionID: ev.SessionID,
				LineageRoot:     lin,
				Seq:             hc.Seq,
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
func CloseEpisodeNote(taskID, sessionID string, calls []monitor.Call, modelExplanation string) (*PrecedentEpisodeNote, bool) {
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
		exp := strings.TrimSpace(modelExplanation)
		if exp == "" {
			exp = fmt.Sprintf("Resolved %s after %s -> %s", errClass, calls[res.Change].Tool, calls[res.Success].Tool)
		}
		return &PrecedentEpisodeNote{
			NoteID:           fmt.Sprintf("pnote_%s_%d", sessionID, c.Seq),
			TaskID:           taskID,
			SessionID:        sessionID,
			ErrorClass:       errClass,
			FailLocator:      fmt.Sprintf("%s#%d", sessionID, c.Seq),
			ChangeLocator:    fmt.Sprintf("%s#%d", sessionID, calls[res.Change].Seq),
			SuccessLocator:   fmt.Sprintf("%s#%d", sessionID, calls[res.Success].Seq),
			Explanation:      exp,
			ProvenanceSource: []string{sessionID},
		}, true
	}
	return nil, false
}

// PromoteCrossTaskStrategy implements DF-7 Tier-4 promotion: promotes a strategy ONLY when supported
// by verified PrecedentEpisodeNotes from >= 2 distinct tasks, preserving all supporting locators
// and conjunctive provenance sources.
func PromoteCrossTaskStrategy(errorClass string, notes []PrecedentEpisodeNote) CrossTaskStrategy {
	var matching []PrecedentEpisodeNote
	taskSeen := map[string]bool{}
	var tasks []string
	srcSeen := map[string]bool{}
	var srcs []string
	for _, n := range notes {
		if n.ErrorClass != errorClass {
			continue
		}
		matching = append(matching, n)
		if n.TaskID != "" && !taskSeen[n.TaskID] {
			taskSeen[n.TaskID] = true
			tasks = append(tasks, n.TaskID)
		}
		for _, s := range n.ProvenanceSource {
			if s != "" && !srcSeen[s] {
				srcSeen[s] = true
				srcs = append(srcs, s)
			}
		}
	}
	slices.Sort(tasks)
	slices.Sort(srcs)
	return CrossTaskStrategy{
		StrategyID:       "strat_" + sanitizeText(errorClass, 32),
		ErrorClass:       errorClass,
		SupportingNotes:  matching,
		DistinctTaskIDs:  tasks,
		Promoted:         len(tasks) >= 2,
		ProvenanceSource: srcs,
	}
}

// EmitL2CounterexampleItem implements DF-2 / DF-3 Edge 4: translates an observed L4 verification
// counterexample into an opposing-polarity L2 EpistemicItem grounded on the counterexample's
// observation locator, so subsequent L2 EvalSnapshot marks the conflicted claim non-Usable!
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

// RunMinimalClosedLoopStep exercises all 4 DF-3 edges end-to-end offline (OPUS-ECA-27):
// L1 Navigate -> L3 Decide -> DF-6 Typed Hint -> attention.Resolve Episode Note -> L2 Counterexample Revision.
func RunMinimalClosedLoopStep(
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
	var tr MinimalLoopStepTrace
	st := NewL3SessionTracker(activeSession.ID, activeSession.ID)
	var eti ErrorEtiology
	var errClass string
	var isRepeat bool
	for i := 0; i <= failIdx && i < len(activeCalls); i++ {
		eti, errClass, isRepeat = st.ObserveCall(activeCalls[i])
	}
	// Edge 1: L1 Navigate -> L3 Candidate.
	hits, cand, err := BuildPrecedentFromNav(ctx, nav, historyBySession, lineageBySession, activeSession.ID, activeCalls[failIdx], liveAuth)
	if err != nil {
		return tr, err
	}
	tr.Edge1NavHits = hits
	tr.Edge1Candidate = cand

	// Edge 2: L3 Decide -> DF-6 Append-Only Typed Hint Envelope.
	tr.Edge2Decision = st.Decide(arm, eti, errClass, isRepeat, activeCalls[failIdx], cand, nav.Epoch())

	// Edge 3: attention.Resolve closes the active trajectory into a PrecedentEpisodeNote.
	if note, ok := CloseEpisodeNote(activeSession.Task, activeSession.ID, activeCalls, ""); ok {
		tr.Edge3EpisodeNote = note
	}

	// Edge 4: If a counterexample observation occurred, emit an opposing-polarity L2 item and
	// re-evaluate under an immutable EvidenceSnapshot so L2 flags the conflict.
	if counterexampleObsSeq > 0 && priorClaim.ClaimKey != "" {
		ceItem := EmitL2CounterexampleItem(priorClaim.ClaimKey, activeSession.ID, counterexampleObsSeq, "ce_"+activeSession.ID)
		tr.Edge4Counterexample = &ceItem
		g, err := NewEpistemicGraph([]EpistemicItem{priorClaim, ceItem}, true)
		if err != nil {
			return tr, err
		}
		obsMap := map[string]bool{fmt.Sprintf("%s:%d", activeSession.ID, counterexampleObsSeq): true}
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
		snap := &EvidenceSnapshot{
			Consistent: true,
			Revision:   SnapshotRevision{StoreEpoch: 1, FenceEpoch: nav.Epoch(), CapturedAt: time.Now().UTC()},
			ObsExists:  obsMap,
			Files:      fileMap,
			Versions:   map[string]string{priorClaim.ID: priorClaim.Version, ceItem.ID: ceItem.Version},
		}
		verdicts, _ := EvalSnapshot(g, snap)
		tr.Edge4L2VerdictAfter = verdicts
	}
	return tr, nil
}

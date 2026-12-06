package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	defaultExperimentalHintMaxBytes = 320
	hardMaxExperimentalHintBytes    = 1024
)

type committedHintRecord struct {
	HintID             string
	Seq                int64
	Content            string
	ContentSHA256      string
	CommittedAfterStep int64
}

var forbiddenReasoningMarkers = []string{
	"<thinking>",
	"</thinking>",
	"reasoning_content",
	"chain_of_thought",
	"hidden_reasoning",
	"private_scratchpad",
}

func (l *Loop) currentFenceEpoch(ctx context.Context) (int64, error) {
	if fs, ok := l.Store.(FenceEpochStore); ok {
		return fs.FenceEpoch(ctx)
	}
	return 0, nil
}

func validateExperimentalHintProposal(prop *ExperimentalCognitiveHintProposal, maxBytes int) (protocol.Message, string, error) {
	if prop == nil {
		return protocol.Message{}, "", errors.New("experimental aci: nil hint proposal")
	}
	if prop.ExecuteRepair {
		return protocol.Message{}, "", ErrExperimentalACILevel4Forbidden
	}
	if strings.TrimSpace(prop.HintID) == "" {
		return protocol.Message{}, "", errors.New("experimental aci: hintId is required")
	}
	if prop.ExpectedFenceEpoch < 0 {
		return protocol.Message{}, "", errors.New("experimental aci: expectedFenceEpoch must be non-negative")
	}
	if maxBytes <= 0 {
		maxBytes = defaultExperimentalHintMaxBytes
	}
	if maxBytes > hardMaxExperimentalHintBytes {
		maxBytes = hardMaxExperimentalHintBytes
	}
	content := strings.TrimSpace(prop.Content)
	if content == "" {
		return protocol.Message{}, "", errors.New("experimental aci: hint content is empty")
	}
	if len(content) > maxBytes {
		return protocol.Message{}, "", fmt.Errorf("experimental aci: hint content (%d bytes) exceeds bound %d", len(content), maxBytes)
	}
	if !utf8.ValidString(content) {
		return protocol.Message{}, "", errors.New("experimental aci: hint content must be valid UTF-8")
	}
	if strings.IndexFunc(content, unicode.IsControl) >= 0 {
		return protocol.Message{}, "", errors.New("experimental aci: hint content must be single-line printable text without control characters")
	}
	if diag.MaskSecrets(content) != content {
		return protocol.Message{}, "", errors.New("experimental aci: hint content contains credential/secret pattern")
	}
	lower := strings.ToLower(content)
	for _, marker := range forbiddenReasoningMarkers {
		if strings.Contains(lower, marker) {
			return protocol.Message{}, "", fmt.Errorf("experimental aci: hint content contains forbidden reasoning marker %q", marker)
		}
	}
	sum := sha256.Sum256([]byte(content))
	return protocol.Message{
		Role:    "user",
		Origin:  protocol.OriginCognitiveHint,
		Content: content,
	}, hex.EncodeToString(sum[:]), nil
}

// notifyStepCommitted fires CORE-ACI-01's read-only StepObserver and, when explicitly authorized,
// CORE-ACI-02's ExperimentalHintHook strictly after a step and its required Task State have been
// durably committed and strictly before the next provider request.
func (l *Loop) notifyStepCommitted(
	ctx context.Context,
	sessionID string,
	opts Options,
	step int64,
	requestID string,
	committedSeq int64,
	taskStateVersion int64,
	hasToolCalls bool,
	completionBlocked bool,
	r *run,
	observedSteps map[int64]bool,
) *ExitCause {
	hasExperimental := l.ExperimentalHintHook != nil && (l.ExperimentalHintHook.ExperimentalACIEnabled || l.ExperimentalHintHook.ProductionACIEnabled)
	if l.StepObserver == nil && !hasExperimental {
		return nil
	}
	if l.ExperimentalHintHook != nil && l.ExperimentalHintHook.ProductionACIEnabled {
		return &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: ErrExperimentalACIProductionForbidden}
	}
	if ctx.Err() != nil {
		return nil
	}
	if observedSteps[step] {
		return nil
	}
	observedSteps[step] = true

	fenceEpoch, err := l.currentFenceEpoch(ctx)
	if err != nil {
		if ctx.Err() != nil {
			cause := exitFor(protocol.ClassCancelled, ctx.Err())
			return &cause
		}
		return &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
	}

	ev := StepBoundaryEvent{
		SessionID:          sessionID,
		RunID:              opts.RunID,
		RequestID:          requestID,
		CommittedSeq:       committedSeq,
		CommittedStepIndex: step,
		TaskStateVersion:   taskStateVersion,
		FenceEpoch:         fenceEpoch,
		HasToolCalls:       hasToolCalls,
		CompletionBlocked:  completionBlocked,
	}
	if hasExperimental {
		allow := opts.ToolAllowlist
		if r.wf != nil {
			allow = r.wf.EffectiveAllowlist(allow)
		}
		for _, spec := range StepSpecs(l.Tools, StepToolsInput{Allowlist: allow, Denylist: opts.ToolDenylist}) {
			if spec.Name == "read_thread" && spec.Permission == "read" {
				ev.ReadThreadAvailable = true
				break
			}
		}
	}

	if l.StepObserver != nil {
		if err := l.StepObserver(ctx, ev); err != nil {
			if ctx.Err() != nil {
				cause := exitFor(protocol.ClassCancelled, ctx.Err())
				return &cause
			}
			return &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: fmt.Errorf("step boundary observer failed: %w", err)}
		}
	}

	if l.ExperimentalHintHook == nil || !l.ExperimentalHintHook.ExperimentalACIEnabled || l.ExperimentalHintHook.ProposeHint == nil {
		return nil
	}
	if ctx.Err() != nil {
		return nil
	}
	hintStore, ok := l.Store.(CognitiveHintStore)
	if !ok {
		return &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: errors.New("experimental aci: store does not implement atomic CognitiveHintStore")}
	}
	prop, err := l.ExperimentalHintHook.ProposeHint(ctx, ev)
	if err != nil {
		l.emit("aci.hint.suppressed", sessionID, map[string]any{
			"runId": opts.RunID, "step": step, "requestId": requestID, "phase": "propose_error",
		})
		if ctx.Err() != nil {
			cause := exitFor(protocol.ClassCancelled, ctx.Err())
			return &cause
		}
		return &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: fmt.Errorf("experimental aci hint proposal failed: %w", err)}
	}
	if prop == nil {
		return nil
	}
	msg, contentSHA, err := validateExperimentalHintProposal(prop, l.ExperimentalHintHook.MaxHintBytes)
	if err != nil {
		l.emit("aci.hint.suppressed", sessionID, map[string]any{
			"runId": opts.RunID, "step": step, "requestId": requestID, "hintId": prop.HintID, "phase": "validation_rejected",
		})
		return &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: err}
	}
	hintSeq, alreadyDelivered, err := hintStore.AppendCognitiveHint(ctx, session.CognitiveHintWrite{
		Owner:              opts.RecoveryOwner,
		HintID:             prop.HintID,
		ExpectedFenceEpoch: prop.ExpectedFenceEpoch,
		Message:            msg,
		SourceSessionIDs:   prop.SourceSessionIDs,
		ExternalSources:    prop.ExternalSources,
	})
	if err != nil {
		phase := "commit_failed"
		kind := KindStorage
		if errors.Is(err, session.ErrFenced) {
			phase = "fenced"
			kind = KindFenced
		}
		l.emit("aci.hint.suppressed", sessionID, map[string]any{
			"runId": opts.RunID, "step": step, "requestId": requestID, "hintId": prop.HintID, "phase": phase,
		})
		return &ExitCause{Status: StatusFailed, Kind: kind, Err: err}
	}
	if alreadyDelivered {
		l.emit("aci.hint.suppressed", sessionID, map[string]any{
			"runId": opts.RunID, "step": step, "requestId": requestID, "seq": hintSeq, "hintId": prop.HintID, "phase": "idempotent_duplicate",
		})
		return nil
	}
	r.appendRow(hintSeq, msg)
	if r.committedHints == nil {
		r.committedHints = make(map[int64]committedHintRecord)
	}
	r.committedHints[hintSeq] = committedHintRecord{
		HintID:             prop.HintID,
		Seq:                hintSeq,
		Content:            msg.Content,
		ContentSHA256:      contentSHA,
		CommittedAfterStep: step,
	}
	l.emit("aci.hint.delivered", sessionID, map[string]any{
		"runId":     opts.RunID,
		"step":      step,
		"requestId": requestID,
		"seq":       hintSeq,
		"hintId":    prop.HintID,
		"sha256":    contentSHA,
		"phase":     "committed",
	})
	return nil
}

// recordRequestDelivery verifies against the exact transmitted window (answered.Window.Messages)
// whether any OriginCognitiveHint row entered the answered provider request, and notifies the
// experimental runner only after AppendAnswered commits the assistant response (CORE-ACI-02).
func (l *Loop) recordRequestDelivery(sessionID, runID string, step int64, answered attempt, answeredSeq int64, r *run) {
	r.mainRequests++
	if l.ExperimentalHintHook == nil || !l.ExperimentalHintHook.ExperimentalACIEnabled || l.ExperimentalHintHook.OnRequestDelivered == nil {
		return
	}
	hintCount := 0
	var matched *committedHintRecord
	for _, msg := range answered.Window.Messages {
		if msg.Role != "user" || msg.Origin != protocol.OriginCognitiveHint {
			continue
		}
		hintCount++
		for _, rec := range r.committedHints {
			if answered.Window.FirstSeq >= 0 && rec.Seq >= answered.Window.FirstSeq && msg.Content == rec.Content {
				if matched == nil || rec.Seq > matched.Seq {
					cp := rec
					matched = &cp
				}
			}
		}
	}
	ev := ExperimentalRequestDeliveryEvent{
		SessionID:          sessionID,
		RunID:              runID,
		Step:               step,
		RequestID:          answered.RequestID,
		RequestIndex:       r.mainRequests,
		AnsweredSeq:        answeredSeq,
		WindowFirstSeq:     answered.Window.FirstSeq,
		DeliveredHintSeq:   -1,
		HintCountInRequest: hintCount,
	}
	if matched != nil {
		ev.DeliveredHintSeq = matched.Seq
		ev.DeliveredHintID = matched.HintID
		ev.DeliveredHintSHA256 = matched.ContentSHA256
	}
	l.ExperimentalHintHook.OnRequestDelivered(ev)
}

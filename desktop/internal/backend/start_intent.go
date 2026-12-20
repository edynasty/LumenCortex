package backend

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Ordinary Start and Continue go through execution.startIntent (DT-04 CR-09, MIGRATED_HOST). Every
// call is one user intent with one command id; RequiredCapabilities names execution.intent.refusal.v1,
// which only adds typed refusal details (it grants nothing). A refusal is the answer: nothing falls back
// to the supervisor. Debug starts use debug.agent.start in daemon mode and retain the Embedded path.

// StartOutcome is a Start the Host admitted. Phase and Outcome are the receipt's ("admitted", or
// "settled" with its outcome and settlement); Phase "embedded" is the Debug pre-dispatch. Session is the
// authorized read of the row after the Start; when that read fails Session is nil and ReadError says
// why. The run was started either way, and the Start is never sent again to obtain the row.
type StartOutcome struct {
	SessionID  string   `json:"sessionId"`
	RunID      string   `json:"runId,omitempty"`
	Phase      string   `json:"phase"`
	Outcome    string   `json:"outcome,omitempty"`
	Settlement string   `json:"settlement,omitempty"`
	Session    *Session `json:"session,omitempty"`
	ReadError  string   `json:"readError,omitempty"`
}

const startPhaseEmbedded = "embedded"

// StartRefusedPrefix starts the text of a Start Core refused with a known reason. The page maps the
// reason after it to its own copy (lib/start-refusal.ts); a Go test keeps the two in step.
const StartRefusedPrefix = "start refused: "

// StartOutcomeUnknownText is the text of a Start whose answer was lost and whose receipt could not be
// read: the run may or may not have started. The page re-reads Core's state instead of reporting a
// failure or a success.
const StartOutcomeUnknownText = "start outcome unknown: the run may have started; Core's state is read again"

// StartRefusal is a Start Core refused, with the reason it opted in to report. Code and Retry are the
// original error's; Reason is one of the reasons Host API 1.2 defines.
type StartRefusal struct {
	Code   hostapi.Code               `json:"code"`
	Retry  hostapi.Retry              `json:"retry"`
	Reason hostapi.StartRefusalReason `json:"reason"`
}

func (e *StartRefusal) Error() string { return StartRefusedPrefix + string(e.Reason) }

// StartOutcomeUnknown is a Start whose effect is not known: the answer was lost and the receipt of the
// original command could not be read. Cause is the receipt read's error.
type StartOutcomeUnknown struct{ Cause error }

func (e *StartOutcomeUnknown) Error() string { return StartOutcomeUnknownText }
func (e *StartOutcomeUnknown) Unwrap() error { return e.Cause }

// ErrStartOptionUnsupported refuses, before any call, a Start option the Host start cannot carry.
var ErrStartOptionUnsupported = errors.New("start option is not supported")

// knownStartRefusals are the reasons Host API 1.2 defines. Any other reason is reported as the original
// error, never guessed at.
var knownStartRefusals = map[hostapi.StartRefusalReason]bool{
	hostapi.StartUnknownModel: true, hostapi.StartModelWithoutTools: true, hostapi.StartUnknownAgent: true,
	hostapi.StartAgentIneligible: true, hostapi.StartInvalidEffort: true, hostapi.StartIntentUnsupported: true,
	hostapi.StartPolicyChanged: true, hostapi.StartInvalidConfig: true, hostapi.StartCredentialMissing: true,
	hostapi.StartRetiredConfig: true,
}

func (r *Runtime) StartAgent(ctx context.Context, sessionID string, cfg AgentConfig) (StartOutcome, error) {
	return r.startAgent(ctx, sessionID, "", cfg)
}

func (r *Runtime) ContinueAgent(ctx context.Context, sessionID, content string, cfg AgentConfig) (StartOutcome, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return StartOutcome{}, errors.New("follow-up content is required")
	}
	return r.startAgent(ctx, sessionID, content, cfg)
}

// startAgent starts a run; input, when set, is appended by Core as the next user message under the run
// lock, after Core has reconciled the transcript.
func (r *Runtime) startAgent(ctx context.Context, sessionID, input string, cfg AgentConfig) (StartOutcome, error) {
	if !validPolicy(cfg.Policy) {
		return StartOutcome{}, ErrInvalidPolicy
	}
	if cfg.Debug != nil {
		// r.daemonRequested is fixed at New. The Embedded path takes r.mu itself: holding the read lock across
		// it would nest RLock, which deadlocks once an OpenWorkspace writer queues in between.
		if !r.daemonRequested {
			return r.startDebugEmbedded(ctx, sessionID, input, cfg)
		}
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.startDebugDaemonLocked(ctx, sessionID, input, cfg)
	}
	req, err := startIntentRequest(sessionID, input, cfg)
	if err != nil {
		return StartOutcome{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return StartOutcome{}, err
	}
	return h.start(ctx, req)
}

// startIntentRequest maps the page's AgentConfig onto the intent field by field. An option the intent
// cannot carry is refused here, before any call; nothing is dropped.
func startIntentRequest(sessionID, input string, cfg AgentConfig) (hostapi.StartIntentRequest, error) {
	if cfg.Temperature != nil {
		return hostapi.StartIntentRequest{}, fmt.Errorf("%w: temperature", ErrStartOptionUnsupported)
	}
	var limits hostapi.ExecutionLimits
	for _, limit := range []struct {
		name  string
		value int
		dst   **int
	}{
		{"maxSteps", cfg.MaxSteps, &limits.MaxSteps},
		{"maxTokens", cfg.MaxTokens, &limits.MaxTokens},
		{"maxToolCallsPerStep", cfg.MaxToolCallsPerStep, &limits.MaxToolCallsPerStep},
	} {
		switch {
		case limit.value < 0:
			return hostapi.StartIntentRequest{}, fmt.Errorf("%w: negative %s", ErrStartOptionUnsupported, limit.name)
		case limit.value > 0:
			v := limit.value
			*limit.dst = &v
		}
	}
	req := hostapi.StartIntentRequest{
		CommandID:  newCommandID(),
		Input:      input,
		AgentID:    strings.TrimSpace(cfg.Agent),
		ModelRef:   strings.TrimSpace(cfg.ModelRef),
		Effort:     strings.TrimSpace(cfg.Effort),
		Mode:       hostapi.ModeInteractive,
		Policy:     hostapi.Policy(normalizedPolicy(cfg.Policy)),
		Delegation: strings.TrimSpace(cfg.Delegation),
		// Core applies the workspace tool policy at Start, so only the run's own denylist is sent.
		DeniedToolIDs:        mergeToolDenylists(cfg.ToolDenylist),
		RequiredCapabilities: []string{hostapi.CapStartRefusals},
	}
	if limits != (hostapi.ExecutionLimits{}) {
		req.Limits = &limits
	}
	req.Scope.SessionID = sessionID
	return req, nil
}

func newCommandID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "desktop-start-" + hex.EncodeToString(b[:])
}

// start sends the intent once. A lost or unknown answer is reconciled from the receipt of the same
// namespace and command id; the intent is never sent again under any id.
//
// The receipt decides whether the Start was admitted. A Host that refused with typed details
// (execution.intent.refusal.v1) but whose error asks to reconcile first (an INTERNAL credential,
// configuration or retired-configuration refusal) answers the receipt with the same rejection without
// its details (HBS08-NEON-F01). When the receipt confirms the rejection and its error is the one the
// Start answered (same code, retry and message), the Start's details are that rejection's details and
// are kept. An admitted, settled or unreadable receipt is never replaced by the Start's error.
func (h *hostAdapter) start(ctx context.Context, req hostapi.StartIntentRequest) (StartOutcome, error) {
	if err := h.supported(hostapi.CapExecutionIntent); err != nil {
		return StartOutcome{}, err
	}
	if err := h.supported(hostapi.CapStartRefusals); err != nil {
		return StartOutcome{}, err
	}
	sessionID := req.Scope.SessionID
	req.Scope = h.client.Session(sessionID)
	req.CommandNamespace = h.client.Handshake().CommandNamespace
	receipt, startErr := h.startIntent(ctx, req)
	if startErr != nil {
		if !needsReconcile(startErr) {
			return StartOutcome{}, startError(startErr)
		}
		var err error
		receipt, err = h.client.CommandReceipt(ctx, hostapi.ReceiptRequest{
			Scope: req.Scope, CommandNamespace: req.CommandNamespace, CommandID: req.CommandID,
		})
		if err != nil {
			return StartOutcome{}, &StartOutcomeUnknown{Cause: err}
		}
	}
	if receipt.Phase == hostapi.PhaseRejected {
		if receipt.Error == nil {
			return StartOutcome{}, &StartOutcomeUnknown{Cause: errors.New("a rejected receipt carries no error")}
		}
		return StartOutcome{}, startError(rejection(receipt.Error, startErr))
	}
	if receipt.Phase != hostapi.PhaseAdmitted && receipt.Phase != hostapi.PhaseSettled {
		return StartOutcome{}, &StartOutcomeUnknown{Cause: fmt.Errorf("receipt phase %q", receipt.Phase)}
	}
	if receipt.Outcome == hostapi.OutcomeUnknown {
		return StartOutcome{}, &StartOutcomeUnknown{Cause: hostapi.NewError(hostapi.CodeOutcomeUnknown, "")}
	}
	out := StartOutcome{
		SessionID: sessionID, RunID: receipt.RunID, Phase: string(receipt.Phase),
		Outcome: string(receipt.Outcome), Settlement: receipt.SettlementKind,
	}
	row, err := h.sessionRow(ctx, sessionID)
	if err != nil {
		out.ReadError = err.Error()
		return out, nil
	}
	out.Session = &row
	return out, nil
}

// rejection is the error of a rejected receipt, with the details the Start's own answer carried when
// that answer is the same rejection (code, retry and message equal) and the receipt's error has none.
func rejection(receipt *hostapi.Error, answered error) *hostapi.Error {
	if len(receipt.Details) > 0 || answered == nil {
		return receipt
	}
	original, ok := hostapi.AsError(answered)
	if !ok || len(original.Details) == 0 || original.Code != receipt.Code || original.Retry != receipt.Retry || original.Message != receipt.Message {
		return receipt
	}
	return original
}

// needsReconcile reports an answer that does not say whether the Start was admitted: a Host error whose
// retry contract is after_reconcile, or a failure outside the Host's error shape.
func needsReconcile(err error) bool {
	e, ok := hostapi.AsError(err)
	return !ok || e.Retry == hostapi.RetryAfterReconcile || e.Code == hostapi.CodeOutcomeUnknown || e.Code == hostapi.CodeReconciliationRequired
}

// startError is the page's form of a refused Start. Code and retry decide first: RUN_HELD and
// WORKSPACE_UNTRUSTED are the refusals the page already offers a recovery for. Then a reason Core
// reported under execution.intent.refusal.v1, when it is one this build knows. Anything else is the
// original error; its message is never parsed for a reason.
func startError(err error) error {
	e, ok := hostapi.AsError(err)
	if !ok {
		return err
	}
	switch e.Code {
	case hostapi.CodeRunHeld:
		return fmt.Errorf("%w (%w)", ErrRunHeld, err)
	case hostapi.CodeWorkspaceUntrusted:
		return fmt.Errorf("%w (%w)", ErrUntrustedWorkspace, err)
	}
	if len(e.Details) == 0 {
		return err
	}
	var details hostapi.StartRefusalDetails
	if json.Unmarshal(e.Details, &details) != nil || !knownStartRefusals[details.Reason] {
		return err
	}
	return &StartRefusal{Code: e.Code, Retry: e.Retry, Reason: details.Reason}
}

// startDebugEmbedded is the Debug pre-dispatch (P4_DEFERRED_DEBUG_START): a Start with a Debug intent
// runs on the trusted Embedded supervisor as before, decided before any Host call.
func (r *Runtime) startDebugEmbedded(ctx context.Context, sessionID, input string, cfg AgentConfig) (StartOutcome, error) {
	if !validEffort(cfg.Effort) {
		return StartOutcome{}, fmt.Errorf("%w: %q", lcx.ErrInvalidEffort, strings.TrimSpace(cfg.Effort))
	}
	r.mu.RLock()
	supervisor := r.supervisor
	if supervisor == nil {
		err := r.noEngineLocked()
		r.mu.RUnlock()
		return StartOutcome{}, err
	}
	_, err := supervisor.Start(ctx, sessionID, agentOptionsFor(cfg, mergeToolDenylists(cfg.ToolDenylist), input))
	r.mu.RUnlock()
	if err != nil {
		return StartOutcome{}, err
	}
	out := StartOutcome{SessionID: sessionID, Phase: startPhaseEmbedded}
	row, err := r.GetSession(ctx, sessionID)
	if err != nil {
		out.ReadError = err.Error()
		return out, nil
	}
	out.Session = &row
	return out, nil
}

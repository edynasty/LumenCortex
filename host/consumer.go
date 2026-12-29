package host

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func handleGetSessionRow(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.GetSessionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if !h.cc.AllowEmbeddedLegacy {
		if err := h.engine.HostSessionAccess(ctx, req.Scope.SessionID); err != nil {
			return nil, err
		}
	}
	_, info, err := h.engine.Session(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	row := sessionRow(info)
	bounded, _, err := omitOversizedSessionFields(row.Session, func(sv hostapi.SessionView) ([]byte, error) {
		candidate := row
		candidate.Session = sv
		return json.Marshal(candidate)
	}, hostapi.MaxPageBytes-sessionPageOverheadBytes)
	if err != nil {
		return nil, err
	}
	row.Session = bounded
	return row, nil
}

func handleListSessionRows(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ListSessionsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	beforeUpdatedAt, beforeID, err := h.parseKeysetPageToken(sessionRowsPageTag, req.PageToken)
	if err != nil {
		return nil, err
	}
	limit := hostapi.ClampLimit(req.Limit, 50)
	items, err := h.engine.ListSessionsKeyset(ctx, beforeUpdatedAt, beforeID, limit+1)
	if err != nil {
		return nil, err
	}
	page := hostapi.SessionRowPage{Sessions: make([]hostapi.SessionRow, 0, min(len(items), limit))}
	// Leave room for the page wrapper, separators and bounded opaque keyset token.
	maxBudget := hostapi.MaxPageBytes - sessionPageOverheadBytes
	remaining := maxBudget
	for i, item := range items {
		if i == limit {
			prev := items[i-1]
			page.NextPageToken, err = h.keysetPageToken(sessionRowsPageTag, prev.UpdatedAtRaw, prev.Info.ID)
			if err != nil {
				return nil, err
			}
			break
		}
		row := sessionRow(item.Info)
		encoded, err := json.Marshal(row)
		if err != nil {
			return nil, err
		}
		if len(encoded)+1 <= remaining {
			remaining -= len(encoded) + 1
			page.Sessions = append(page.Sessions, row)
			continue
		}
		if i == 0 {
			boundedSession, boundedEncoded, berr := omitOversizedSessionFields(row.Session, func(sv hostapi.SessionView) ([]byte, error) {
				candidate := row
				candidate.Session = sv
				return json.Marshal(candidate)
			}, maxBudget)
			if berr != nil {
				return nil, berr
			}
			row.Session = boundedSession
			remaining -= len(boundedEncoded) + 1
			page.Sessions = append(page.Sessions, row)
			continue
		}
		prev := items[i-1]
		page.NextPageToken, err = h.keysetPageToken(sessionRowsPageTag, prev.UpdatedAtRaw, prev.Info.ID)
		if err != nil {
			return nil, err
		}
		break
	}
	return page, nil
}

func handlePatchPresentation(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.UpdateSessionUIRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapSessionsWrite, req.Scope, true)
	if err != nil {
		return nil, err
	}
	if !h.cc.AllowEmbeddedLegacy {
		if err := h.executionAccess(ctx, req.Scope.SessionID); err != nil {
			return nil, err
		}
	}
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		return h.engine.PatchHostPresentation(ctx, req.Scope.SessionID, req.Title, req.Pinned, req.Archived)
	}); err != nil {
		return nil, err
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodPatchPresentation); err != nil {
		return nil, err
	}
	return hostapi.SessionPresentationPatched{SessionID: req.Scope.SessionID}, nil
}

func sessionRow(info runtime.SessionInfo) hostapi.SessionRow {
	v := hostapi.SessionRow{Session: sessionView(info)}
	external := externalHarness(info.Harness)
	if !external {
		v.Provider, v.Model, v.Usage = consumerID(info.Provider), consumerID(info.Model), sessionUsageView(info.Usage)
		v.Session.ModelRef, v.Session.AgentID = consumerID(v.Session.ModelRef), consumerID(v.Session.AgentID)
	}
	v.Cause = sessionCauseView(info.Error, external)
	v.Session.ErrorKind = ""
	if v.Cause != nil {
		v.Session.ErrorKind = v.Cause.Kind
	}
	var metadata struct {
		UI       json.RawMessage `json:"ui"`
		Runtime  json.RawMessage `json:"runtime"`
		Subagent json.RawMessage `json:"subagent"`
	}
	if len(info.Metadata) > 0 && json.Unmarshal(info.Metadata, &metadata) != nil {
		return v
	}
	v.Runtime = sessionRuntimeView(metadata.Runtime)
	if external {
		return v // Native usage and delegation are not the external agent's contract.
	}
	if v.Session.Kind == "child" {
		v.Delegation = runtime.DelegationNone
		var child struct {
			ParentID string `json:"parentSessionId"`
			Mode     string `json:"mode"`
		}
		if json.Unmarshal(metadata.Subagent, &child) == nil {
			v.ParentID = consumerID(child.ParentID)
			switch child.Mode {
			case "read-only", "execution", "imported":
				v.ChildMode = child.Mode
			}
		}
	} else if v.Session.Kind == "thread" {
		var ui runtime.SessionUIState
		if len(metadata.UI) == 0 || json.Unmarshal(metadata.UI, &ui) == nil {
			switch ui.Delegation {
			case "", runtime.DelegationNone:
				v.Delegation = runtime.DelegationNone
			case runtime.DelegationPropose, runtime.DelegationIsolated:
				v.Delegation = ui.Delegation
			}
		}
	}
	return v
}

// Identifiers in the narrow projection are not free-form fields, URLs, credentials or checkout paths (V12-10).
func consumerID(s string) string {
	if len(s) > 256 || strings.HasPrefix(s, "/") || strings.Contains(s, ":/") || strings.Contains(s, "..") {
		return ""
	}
	if at := strings.IndexByte(s, '@'); at >= 0 {
		if strings.ContainsRune(s[:at], ':') {
			return "" // reject user:pass@host
		}
		if colon := strings.IndexByte(s[at+1:], ':'); colon >= 0 && strings.ContainsRune(s[at+1+colon:], '/') {
			return "" // reject scp-style user@host:org/repo
		}
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-/:@+", r)) {
			return ""
		}
	}
	return s
}

func sessionRuntimeView(raw json.RawMessage) *hostapi.SessionRuntimeView {
	if len(raw) == 0 {
		return &hostapi.SessionRuntimeView{Kind: runtime.RuntimeLocal}
	}
	var r *struct {
		Kind         string `json:"kind"`
		Branch       string `json:"branch"`
		Path         string `json:"path"`
		Provisioning bool   `json:"provisioning"`
	}
	if json.Unmarshal(raw, &r) != nil || r == nil || r.Provisioning {
		return nil
	}
	switch r.Kind {
	case runtime.RuntimeLocal:
		return &hostapi.SessionRuntimeView{Kind: r.Kind}
	case runtime.RuntimeWorktree:
		if strings.TrimSpace(r.Path) != "" {
			return &hostapi.SessionRuntimeView{Kind: r.Kind, Branch: consumerID(r.Branch)}
		}
	}
	return nil
}

func sessionCauseView(raw json.RawMessage, external bool) *hostapi.SessionCauseView {
	var cause hostapi.SessionCauseView
	if len(raw) == 0 {
		return nil
	}
	// Parse the timestamp independently: old or malformed times cannot erase a known category.
	var recorded struct {
		Kind string          `json:"kind"`
		At   json.RawMessage `json:"at"`
	}
	if json.Unmarshal(raw, &recorded) != nil {
		return nil
	}
	cause.Kind = recorded.Kind
	switch cause.Kind {
	case "missing", "untrusted", "auth_required", "setup_required", "protocol_error", "refusal", "resume_unsupported":
		if !external {
			return nil
		}
	case agent.KindCancelled, agent.KindMaxSteps, agent.KindEmptyResponse, agent.KindOutputLimit,
		agent.KindDeadline, agent.KindProviderAvailability, agent.KindProviderCapacity, agent.KindProviderAuth,
		agent.KindProviderBadRequest, agent.KindWindowOverflow, agent.KindTranscriptUnpaired,
		agent.KindWorkflowGate, agent.KindConfig, agent.KindStorage, agent.KindFenced, agent.KindPanic,
		agent.KindSpecUnapproved, agent.KindBudgetToolCalls, agent.KindBudgetModelRequests,
		agent.KindBudgetTokens, agent.KindBudgetCost, agent.KindSemanticUnverified,
		session.KindStaleRunRecovered, "hook_denied":
	default:
		return nil
	}
	var at time.Time
	if json.Unmarshal(recorded.At, &at) == nil && !at.IsZero() {
		utc := at.UTC()
		cause.At = &utc
	}
	return &cause
}

func sessionUsageView(raw json.RawMessage) *hostapi.SessionUsageView {
	var u struct {
		Requests         *int64 `json:"requests"`
		PromptTokens     *int64 `json:"promptTokens"`
		CompletionTokens *int64 `json:"completionTokens"`
		TotalTokens      *int64 `json:"totalTokens"`
		Coverage         *struct {
			CompleteInputs  *int64 `json:"completeInputs"`
			CompleteOutputs *int64 `json:"completeOutputs"`
			ReportedTotals  *int64 `json:"reportedTotals"`
		} `json:"inputUsage"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &u) != nil {
		return nil
	}
	v := hostapi.SessionUsageView{Requests: nonnegative(u.Requests)}
	if c := u.Coverage; c != nil {
		v.CompleteInputs, v.CompleteOutputs, v.ReportedTotals = nonnegative(c.CompleteInputs), nonnegative(c.CompleteOutputs), nonnegative(c.ReportedTotals)
	}
	v.PromptTokens = observedTokens(u.PromptTokens, v.CompleteInputs)
	v.CompletionTokens = observedTokens(u.CompletionTokens, v.CompleteOutputs)
	v.TotalTokens = observedTokens(u.TotalTokens, v.ReportedTotals)
	// Separate input/output coverage can come from disjoint requests. It proves a full zero only
	// when both cover every recorded request (or an explicit total was reported above).
	if v.TotalTokens == nil && positive(v.Requests) && v.CompleteInputs != nil && v.CompleteOutputs != nil &&
		*v.CompleteInputs == *v.Requests && *v.CompleteOutputs == *v.Requests {
		v.TotalTokens = nonnegative(u.TotalTokens)
	}
	if v == (hostapi.SessionUsageView{}) {
		return nil
	}
	return &v
}

func nonnegative(n *int64) *int64 {
	if n == nil || *n < 0 {
		return nil
	}
	return n
}

func positive(n *int64) bool { return n != nil && *n > 0 }

func observedTokens(n, coverage *int64) *int64 {
	if positive(n) || positive(coverage) {
		return nonnegative(n)
	}
	return nil
}

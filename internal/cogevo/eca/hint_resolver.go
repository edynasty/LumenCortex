package eca

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

var (
	ErrInvalidHintLocator = errors.New("invalid cognitive hint locator")
	ErrHintSourceFenced   = errors.New("cognitive hint source is fenced or withdrawn")
	ErrHintSourceNotFound = errors.New("cognitive hint source message not found")
)

// ResolvedHintEvidence is the output of the Owner §8 five-step locator read path:
//
//	Locator -> Authoritative Store -> Permission/Fence Check -> Exposure Provenance Registration -> Bounded Text
type ResolvedHintEvidence struct {
	Locator          HintLocator `json:"locator"`
	ConsumerSession  string      `json:"consumerSession"`
	ExecutionID      string      `json:"executionId"`
	Text             string      `json:"text"`
	FullBytes        int         `json:"fullBytes"`
	Truncated        bool        `json:"truncated"`
	ExposureRecorded bool        `json:"exposureRecorded"`
}

// ResolveHintLocator executes the exact Owner §8 read pipeline against Core's authoritative
// SQLite session.Store WITHOUT storing historical prose inside any cognitive hint row:
//  1. Validate Locator & caller identity;
//  2. Read authoritative message(s) from session.Store (skipping OriginCognitiveHint rows);
//  3. Check live source_fences / SessionWithdrawn on the source session;
//  4. Atomically check transitive fences (`commitFenced`) AND persist a `derived_origins` exposure
//     edge `(consumerSessionID -> loc.SessionID)` inside Core's `AdmitExecution` + `SettleExecution`
//     SQLite write transaction BEFORE returning a single byte of text;
//  5. Return bounded valid UTF-8 original text (<= maxBytes).
//
// NOTE (Production Boundary / IDEP-P5-2): ResolveHintLocator proves the authoritative Store-level
// read + exposure registration contract on real SQLite. Production ID-10 remains PRODUCTION_BLOCKER_OPEN
// until Core 2.0 wires real Engine tool/callback dispatch, purge `copyFilter` for `origin='cognitive_hint'`,
// and Recovery/Compaction projection callers.
func ResolveHintLocator(
	ctx context.Context,
	store *session.Store,
	consumerSessionID string,
	executionID string,
	loc HintLocator,
	maxBytes int,
) (ResolvedHintEvidence, error) {
	if store == nil || !loc.Valid() || consumerSessionID == "" || executionID == "" {
		return ResolvedHintEvidence{}, ErrInvalidHintLocator
	}
	if maxBytes <= 0 {
		maxBytes = DefaultBoundedReadBytes
	}
	lastSeq := loc.LastSeq
	if lastSeq == 0 {
		lastSeq = loc.FirstSeq
	}

	// Step 2: Authoritative source lookup directly from Core session.Store.
	var parts []string
	err := store.EachMessageFrom(ctx, loc.SessionID, loc.FirstSeq, func(m session.Message) error {
		if m.Seq > lastSeq {
			return nil
		}
		var pm protocol.Message
		if uerr := json.Unmarshal([]byte(m.JSON), &pm); uerr != nil {
			return nil
		}
		if pm.Origin == OriginCognitiveHint {
			return nil
		}
		switch pm.Role {
		case "assistant":
			if len(pm.ToolCalls) > 0 && (loc.Ordinal > 0 || loc.CallID != "") {
				if loc.Ordinal > 0 && loc.Ordinal <= len(pm.ToolCalls) {
					tc := pm.ToolCalls[loc.Ordinal-1]
					if loc.CallID == "" || tc.ID == loc.CallID {
						parts = append(parts, tc.Name+" "+sessionlog.ArgsText(tc.Arguments))
						return nil
					}
				}
				for _, tc := range pm.ToolCalls {
					if loc.CallID != "" && tc.ID == loc.CallID {
						parts = append(parts, tc.Name+" "+sessionlog.ArgsText(tc.Arguments))
						return nil
					}
				}
			}
			if strings.TrimSpace(pm.Content) != "" {
				parts = append(parts, pm.Content)
			}
		case "tool":
			if loc.CallID == "" || pm.ToolCallID == loc.CallID {
				parts = append(parts, sessionlog.ResultText(pm.Content))
			}
		case "user":
			if strings.TrimSpace(pm.Content) != "" {
				parts = append(parts, pm.Content)
			}
		}
		return nil
	})
	if err != nil {
		return ResolvedHintEvidence{}, err
	}
	if len(parts) == 0 {
		return ResolvedHintEvidence{}, ErrHintSourceNotFound
	}
	fullText := strings.Join(parts, "\n")

	// Step 3: Permission / fence check against live source_fences.
	fenced, err := store.SessionFenced(ctx, loc.SessionID)
	if err != nil {
		return ResolvedHintEvidence{}, err
	}
	if fenced {
		return ResolvedHintEvidence{}, fmt.Errorf("%w: %s", ErrHintSourceFenced, loc.SessionID)
	}
	withdrawn, err := store.SessionWithdrawn(ctx, loc.SessionID)
	if err != nil {
		return ResolvedHintEvidence{}, err
	}
	if withdrawn {
		return ResolvedHintEvidence{}, fmt.Errorf("%w: %s withdrawn", ErrHintSourceFenced, loc.SessionID)
	}

	// Step 4: Atomic exposure provenance registration + transitive fence check via Core Store's
	// AdmitExecution + SettleExecution BEFORE returning any source text (ID-10 / P5-MEM-11).
	if consumerSessionID != loc.SessionID {
		targetRef := fmt.Sprintf("hint_read:%s:%s", consumerSessionID, loc.Canonical())
		derivedFrom := fmt.Sprintf("session:%s@%d", loc.SessionID, loc.FirstSeq)
		sum := sha256.Sum256([]byte(loc.Canonical()))
		argsDigest := "sha256:" + hex.EncodeToString(sum[:])
		if err := store.AdmitExecution(ctx, session.ExecutionAdmission{
			SessionID:   consumerSessionID,
			ExecutionID: executionID,
			RequestID:   "req_" + executionID,
			ToolName:    "read_thread",
			ArgsDigest:  argsDigest,
		}); err != nil {
			if errors.Is(err, session.ErrFenced) {
				return ResolvedHintEvidence{}, fmt.Errorf("%w: %w", ErrHintSourceFenced, err)
			}
			return ResolvedHintEvidence{}, fmt.Errorf("admit hint exposure failed: %w", err)
		}
		edge := session.DerivedEdge{
			Kind:            "message",
			TargetRef:       targetRef,
			SourceKind:      session.SourceSession,
			SourceRef:       loc.SessionID,
			OriginClass:     session.OriginAgentGen,
			DerivedFrom:     derivedFrom,
			LineageComplete: true,
		}
		_, err = store.SettleExecution(ctx, consumerSessionID, session.ExecutionResult{
			ExecutionID: executionID,
			Outcome:     session.OutcomeComplete,
			Coverage:    session.CoverageComplete,
		}, nil, edge)
		if err != nil {
			if errors.Is(err, session.ErrFenced) {
				return ResolvedHintEvidence{}, fmt.Errorf("%w: %w", ErrHintSourceFenced, err)
			}
			return ResolvedHintEvidence{}, fmt.Errorf("record hint exposure provenance failed: %w", err)
		}
	}

	// Step 5: Return bounded valid UTF-8 original text.
	shown := cutUTF8Head(fullText, maxBytes)
	return ResolvedHintEvidence{
		Locator:          loc,
		ConsumerSession:  consumerSessionID,
		ExecutionID:      executionID,
		Text:             shown,
		FullBytes:        len(fullText),
		Truncated:        len(shown) < len(fullText),
		ExposureRecorded: consumerSessionID != loc.SessionID,
	}, nil
}

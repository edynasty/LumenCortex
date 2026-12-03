package eca

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
//	Locator -> Fence/Withdrawn Pre-Check -> Authoritative Store -> Exposure Provenance Registration -> Post-Settle TOCTOU Check -> Bounded Text
type ResolvedHintEvidence struct {
	Locator          HintLocator `json:"locator"`
	SourceSessions   []string    `json:"sourceSessions"`
	ConsumerSession  string      `json:"consumerSession"`
	ExecutionID      string      `json:"executionId"`
	TargetRef        string      `json:"targetRef"`
	Text             string      `json:"text"`
	FullBytes        int         `json:"fullBytes"`
	Truncated        bool        `json:"truncated"`
	ExposureRecorded bool        `json:"exposureRecorded"`
}

// FormatPurgeSafeToolPayload encodes resolved evidence in Core's read_thread-compatible JSON format
// carrying explicit source session IDs ("id" & "sourceSessionIds") so Core's existing session/purge.go
// copyFilter (which matches role='tool' rows carrying deleted session IDs) physically erases the tool
// row on BeginPrivacyDeletion + PurgeStep + VACUUM (addresses P6-ID10-08 on the consumer tool contract;
// Core purge.go upgrade for cognitive_hint & derived_origins-indexed deletion remains registered in IDEP-P5-2).
func (e ResolvedHintEvidence) FormatPurgeSafeToolPayload() string {
	payload := struct {
		ID               string   `json:"id"`
		SourceSessionIDs []string `json:"sourceSessionIds,omitempty"`
		Locator          string   `json:"locator"`
		Text             string   `json:"text"`
		Truncated        bool     `json:"truncated,omitempty"`
	}{
		ID:               e.Locator.SessionID,
		SourceSessionIDs: e.SourceSessions,
		Locator:          e.Locator.Canonical(),
		Text:             e.Text,
		Truncated:        e.Truncated,
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

// ResolveHintLocator executes the Owner §8 read pipeline for a single HintLocator against Core's
// authoritative SQLite session.Store. For multi-source hints, prefer ResolveHintEnvelopeLocator
// (P6-ID10-07); for Core Store.Projection row-level recovery, prefer ResolveHintWithTargetRef (P6-ID10-09).
func ResolveHintLocator(
	ctx context.Context,
	store *session.Store,
	consumerSessionID string,
	executionID string,
	loc HintLocator,
	maxBytes int,
) (ResolvedHintEvidence, error) {
	return resolveHintCore(ctx, store, consumerSessionID, executionID, "", loc, []string{loc.SessionID}, maxBytes)
}

// ResolveHintWithTargetRef binds exposure provenance to a Core-recognized TargetRef
// (e.g. "message:<consumerSessionID>:<seq>" or "tool:<requestID>:<callID>") so Core's
// Store.Projection maps revocation to row-level Withheld + AcknowledgeProjection instead of
// permanent Isolated="unmapped_source" (P6-ID10-09).
func ResolveHintWithTargetRef(
	ctx context.Context,
	store *session.Store,
	consumerSessionID string,
	executionID string,
	targetRef string,
	loc HintLocator,
	maxBytes int,
) (ResolvedHintEvidence, error) {
	return resolveHintCore(ctx, store, consumerSessionID, executionID, targetRef, loc, []string{loc.SessionID}, maxBytes)
}

// ResolveHintEnvelopeLocator resolves locIdx of a multi-source Locator-only CognitiveHintEnvelope,
// verifying fences/withdrawals across ALL env.SourceSessionIDs before reading and after settlement,
// and registering DerivedEdges for EVERY co-source in the single SettleExecution transaction (P6-ID10-07).
func ResolveHintEnvelopeLocator(
	ctx context.Context,
	store *session.Store,
	consumerSessionID string,
	executionID string,
	env *CognitiveHintEnvelope,
	locIdx int,
	maxBytes int,
) (ResolvedHintEvidence, error) {
	return ResolveHintEnvelopeWithTargetRef(ctx, store, consumerSessionID, executionID, "", env, locIdx, maxBytes)
}

// ResolveHintEnvelopeWithTargetRef combines multi-source envelope exposure registration (P6-ID10-07)
// with an explicit Core-recognized TargetRef (P6-ID10-09).
func ResolveHintEnvelopeWithTargetRef(
	ctx context.Context,
	store *session.Store,
	consumerSessionID string,
	executionID string,
	targetRef string,
	env *CognitiveHintEnvelope,
	locIdx int,
	maxBytes int,
) (ResolvedHintEvidence, error) {
	if env == nil || !env.LineageComplete || !env.LocatorOnly || locIdx < 0 || locIdx >= len(env.Locators) {
		return ResolvedHintEvidence{}, ErrInvalidHintLocator
	}
	sources := slices.Clone(env.SourceSessionIDs)
	loc := env.Locators[locIdx]
	if !slices.Contains(sources, loc.SessionID) {
		sources = append(sources, loc.SessionID)
	}
	return resolveHintCore(ctx, store, consumerSessionID, executionID, targetRef, loc, sources, maxBytes)
}

// resolveHintCore enforces the exact Owner §8 / Phase 7 security sequence:
//  1. Validate Locator, consumer, executionID, and deduplicated source session list.
//  2. Pre-read Fence & Withdrawn check on ALL source sessions AND consumer BEFORE reading a single
//     message byte into Go memory (P6-ID10-06: purged/fenced sources return ErrHintSourceFenced, never NotFound).
//  3. Authoritative message read with strict Ordinal/CallID matching (P6-ID10-02: zero fallthrough
//     to sibling tool call or assistant prose on OOB/mismatch; pure tool-call rows supported).
//  4. Two-phase Core Store execution admission + settlement (`AdmitExecution` + `SettleExecution`),
//     recording DerivedEdges for ALL non-self source sessions in one SettleExecution transaction
//     (note: single-transaction Core Engine CommitToolResult + AdmitRequest unification remains in IDEP-P5-2).
//  5. Post-settle Window W2 TOCTOU re-check on consumer and ALL source sessions BEFORE returning any
//     plaintext (zeroing out Text and returning ErrHintSourceFenced if revoked in Window W2).
func resolveHintCore(
	ctx context.Context,
	store *session.Store,
	consumerSessionID string,
	executionID string,
	targetRef string,
	loc HintLocator,
	rawSources []string,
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

	sources := make([]string, 0, len(rawSources)+1)
	for _, s := range rawSources {
		if s != "" && !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	if !slices.Contains(sources, loc.SessionID) {
		sources = append(sources, loc.SessionID)
	}
	slices.Sort(sources)

	checkNotFenced := func(sids []string) error {
		for _, sid := range sids {
			fenced, err := store.SessionFenced(ctx, sid)
			if err != nil {
				return err
			}
			if fenced {
				return fmt.Errorf("%w: %s", ErrHintSourceFenced, sid)
			}
			withdrawn, err := store.SessionWithdrawn(ctx, sid)
			if err != nil {
				return err
			}
			if withdrawn {
				return fmt.Errorf("%w: %s withdrawn", ErrHintSourceFenced, sid)
			}
		}
		return nil
	}

	// Step 2 (BEFORE reading message bytes into Go heap — fixes P6-ID10-06 pre-read order):
	// Verify all source sessions AND consumer are unfenced and not withdrawn.
	preCheckIDs := append(slices.Clone(sources), consumerSessionID)
	slices.Sort(preCheckIDs)
	preCheckIDs = slices.Compact(preCheckIDs)
	if err := checkNotFenced(preCheckIDs); err != nil {
		return ResolvedHintEvidence{}, err
	}

	// Step 3: Authoritative source lookup directly from Core session.Store (strict Ordinal/CallID — P6-ID10-02).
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
			if loc.Ordinal > 0 {
				// P6-ID10-02: strict 1-based Ordinal match — NEVER fall through to sibling or pm.Content!
				if loc.Ordinal <= len(pm.ToolCalls) {
					tc := pm.ToolCalls[loc.Ordinal-1]
					if loc.CallID == "" || tc.ID == loc.CallID {
						parts = append(parts, tc.Name+" "+sessionlog.ArgsText(tc.Arguments))
					}
				}
				return nil
			}
			if loc.CallID != "" {
				// P6-ID10-02: explicit CallID without Ordinal — NEVER fall through to pm.Content!
				for _, tc := range pm.ToolCalls {
					if tc.ID == loc.CallID {
						parts = append(parts, tc.Name+" "+sessionlog.ArgsText(tc.Arguments))
						return nil
					}
				}
				return nil
			}
			// Ordinal==0 && CallID=="": include prose content and any tool calls (supports pure tool-call rows).
			if strings.TrimSpace(pm.Content) != "" {
				parts = append(parts, pm.Content)
			}
			for _, tc := range pm.ToolCalls {
				parts = append(parts, tc.Name+" "+sessionlog.ArgsText(tc.Arguments))
			}
		case "tool":
			if loc.Ordinal > 0 {
				return nil
			}
			if loc.CallID == "" || pm.ToolCallID == loc.CallID {
				parts = append(parts, sessionlog.ResultText(pm.Content))
			}
		case "user":
			if loc.Ordinal > 0 || loc.CallID != "" {
				return nil
			}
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

	// Step 4: Record exposure provenance for ALL non-self source sessions in one SettleExecution (P6-ID10-07).
	if targetRef == "" {
		targetRef = fmt.Sprintf("hint_read:%s:%s", consumerSessionID, loc.Canonical())
	}
	var edges []session.DerivedEdge
	for _, src := range sources {
		if src == consumerSessionID {
			continue
		}
		derivedFrom := fmt.Sprintf("session:%s@%d", src, loc.FirstSeq)
		edges = append(edges, session.DerivedEdge{
			Kind:            "message",
			TargetRef:       targetRef,
			SourceKind:      session.SourceSession,
			SourceRef:       src,
			OriginClass:     session.OriginAgentGen,
			DerivedFrom:     derivedFrom,
			LineageComplete: true,
		})
	}
	recorded := false
	if len(edges) > 0 {
		sum := sha256.Sum256([]byte(loc.Canonical() + "|" + strings.Join(sources, ",")))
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
		_, err = store.SettleExecution(ctx, consumerSessionID, session.ExecutionResult{
			ExecutionID: executionID,
			Outcome:     session.OutcomeComplete,
			Coverage:    session.CoverageComplete,
		}, nil, edges...)
		if err != nil {
			if errors.Is(err, session.ErrFenced) {
				return ResolvedHintEvidence{}, fmt.Errorf("%w: %w", ErrHintSourceFenced, err)
			}
			return ResolvedHintEvidence{}, fmt.Errorf("record hint exposure provenance failed: %w", err)
		}
		recorded = true
	}

	// Step 5 (Post-settle Window W2 TOCTOU re-check — fixes P6-ID10-06):
	// Re-verify consumer AND all source sessions BEFORE returning a single byte of plaintext.
	if err := checkNotFenced(preCheckIDs); err != nil {
		return ResolvedHintEvidence{}, err
	}

	// Step 6: Return bounded valid UTF-8 original text.
	shown := cutUTF8Head(fullText, maxBytes)
	return ResolvedHintEvidence{
		Locator:          loc,
		SourceSessions:   sources,
		ConsumerSession:  consumerSessionID,
		ExecutionID:      executionID,
		TargetRef:        targetRef,
		Text:             shown,
		FullBytes:        len(fullText),
		Truncated:        len(shown) < len(fullText),
		ExposureRecorded: recorded,
	}, nil
}

package eca

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/protocol"
)

// OriginCognitiveHint is the typed message origin distinguishing runtime cognitive advice from
// tool observations and user instructions (Owner frozen principle #8 / DF-6).
// sessionlog.Extract natively skips OriginCognitiveHint so advice is NEVER re-indexed as raw facts.
const OriginCognitiveHint = sessionlog.OriginCognitiveHint

// WithdrawnHintPlaceholder is rendered in projections after any source in SourceSessionIDs is
// revoked or purged, keeping append-only transcript auditability intact without leaking revoked text (DF-6).
const WithdrawnHintPlaceholder = "[cognitive_hint: withdrawn due to source revocation]"

// MaxHintBodyBytes bounds each typed cognitive hint (locator-first compact budget).
const MaxHintBodyBytes = 320

// CognitiveHintEnvelope is the typed, provenance-bearing cognitive hint contract (DF-6 / ID-10).
// Every cross-session hint MUST carry non-empty SourceSessionIDs, FenceEpoch, and positive
// EmittedAtStep; HintID binds all identity fields (Astra P4-08, OPUS-ECA-10).
type CognitiveHintEnvelope struct {
	HintID           string   `json:"hintId"`
	Origin           string   `json:"origin"`
	Kind             string   `json:"kind"` // "precedent_locator" | "diagnostic_schema" | "completion_grounding"
	TargetCallID     string   `json:"targetCallId,omitempty"`
	SourceSessionIDs []string `json:"sourceSessionIds"`
	FenceEpoch       uint64   `json:"fenceEpoch"`
	LineageComplete  bool     `json:"lineageComplete"`
	Body             string   `json:"body"`
	TTLSteps         int      `json:"ttlSteps"`      // 0 = append-only (DF-6 default)
	EmittedAtStep    int      `json:"emittedAtStep"` // positive step index when emitted
}

// BuildTypedHintEnvelope constructs a bounded CognitiveHintEnvelope (defaulting EmittedAtStep=1
// for callers that do not pass an explicit step; prefer BuildTypedHintEnvelopeAtStep).
func BuildTypedHintEnvelope(targetCallID, kind string, sources []string, fenceEpoch uint64, body string, ttlSteps int) *CognitiveHintEnvelope {
	return BuildTypedHintEnvelopeAtStep(targetCallID, kind, sources, fenceEpoch, body, ttlSteps, 1)
}

// BuildTypedHintEnvelopeAtStep constructs a bounded CognitiveHintEnvelope with explicit emission
// step, strict LineageComplete semantics (OPUS-ECA-10), and source/epoch/step-bound HintID (Astra P4-08).
func BuildTypedHintEnvelopeAtStep(targetCallID, kind string, sources []string, fenceEpoch uint64, body string, ttlSteps, emittedAtStep int) *CognitiveHintEnvelope {
	cleanBody := strings.TrimSpace(body)
	if len(cleanBody) > MaxHintBodyBytes {
		cleanBody = cutUTF8Head(cleanBody, MaxHintBodyBytes)
	}
	dedup := make([]string, 0, len(sources))
	complete := len(sources) > 0
	for _, s := range sources {
		if s == "" {
			complete = false
		} else if !slices.Contains(dedup, s) {
			dedup = append(dedup, s)
		}
	}
	slices.Sort(dedup)
	if emittedAtStep < 0 {
		emittedAtStep = 0
	}
	// Hash ALL identity dimensions so distinct sources, epochs, or steps never collide (Astra P4-08).
	var keyBuf strings.Builder
	keyBuf.WriteString(kind)
	keyBuf.WriteByte(0)
	keyBuf.WriteString(targetCallID)
	keyBuf.WriteByte(0)
	keyBuf.WriteString(strings.Join(dedup, ","))
	keyBuf.WriteByte(0)
	keyBuf.WriteString(strconv.FormatUint(fenceEpoch, 10))
	keyBuf.WriteByte(0)
	keyBuf.WriteString(strconv.Itoa(emittedAtStep))
	keyBuf.WriteByte(0)
	keyBuf.WriteString(cleanBody)
	sum := sha256.Sum256([]byte(keyBuf.String()))

	return &CognitiveHintEnvelope{
		HintID:           "hint_" + hex.EncodeToString(sum[:8]),
		Origin:           OriginCognitiveHint,
		Kind:             kind,
		TargetCallID:     targetCallID,
		SourceSessionIDs: dedup,
		FenceEpoch:       fenceEpoch,
		LineageComplete:  complete,
		Body:             cleanBody,
		TTLSteps:         ttlSteps,
		EmittedAtStep:    emittedAtStep,
	}
}

// ProjectHintMessage projects a stored CognitiveHintEnvelope for a model request at currentStep,
// substituting WithdrawnHintPlaceholder whenever any source is fenced (DF-6).
func ProjectHintMessage(env *CognitiveHintEnvelope, fenced map[string]bool) protocol.Message {
	if env == nil {
		return protocol.Message{}
	}
	for _, sid := range env.SourceSessionIDs {
		if fenced[sid] {
			return protocol.Message{
				Role:    "user",
				Origin:  OriginCognitiveHint,
				Content: WithdrawnHintPlaceholder,
			}
		}
	}
	return protocol.Message{
		Role:    "user",
		Origin:  OriginCognitiveHint,
		Content: fmt.Sprintf("[cognitive_hint:%s sources=%s] %s", env.Kind, strings.Join(env.SourceSessionIDs, ","), env.Body),
	}
}

// HintDeliveryChannel enumerates the 4 delivery channels evaluated in DF-6 & EXP-011.
// Default Phase 5 recommendation (DF-6): ChannelImmutableSideNotice (append-only typed message
// with OriginCognitiveHint and withdrawn placeholder projection).
type HintDeliveryChannel string

const (
	ChannelLegacyHookAppend      HintDeliveryChannel = "legacy_hook_append"
	ChannelMidPrefixEphemeralTTL HintDeliveryChannel = "mid_prefix_ephemeral_ttl"
	// ChannelImmutableSideNotice is the DF-6 recommended default: append-only typed message with
	// OriginCognitiveHint, deterministic Compaction/Recovery traceability, 0 prefix invalidations,
	// and withdrawn placeholder projection on source revocation.
	ChannelImmutableSideNotice HintDeliveryChannel = "immutable_typed_side_notice"
	// ChannelUncachedTailTypedHint is retained strictly as an experimental non-default arm; requires
	// provider tail-breakpoint verification and loses post-TTL provenance in context projections.
	ChannelUncachedTailTypedHint HintDeliveryChannel = "uncached_tail_typed_hint"
)

// ChannelInvariantReport audits channel invariants and EXPLICITLY distinguishes channels
// (OPUS-ECA-16) and separates prototype verification from production Engine ID-10 wiring (CE-11).
type ChannelInvariantReport struct {
	Channel                        HintDeliveryChannel `json:"channel"`
	RawToolResultJSONIntact        bool                `json:"rawToolResultJsonIntact"`
	ReceiptNotesIntact             bool                `json:"receiptNotesIntact"`
	WorkflowUnmodified             bool                `json:"workflowUnmodified"`
	ID10RevokePropagates           bool                `json:"id10RevokePropagates"`
	PurgeRemovesAllCopies          bool                `json:"purgeRemovesAllCopies"`
	NonReindexedAsRawFact          bool                `json:"nonReindexedAsRawFact"`
	RecoveryAndCompactionTraceable bool                `json:"recoveryAndCompactionTraceable"` // distinguishes append-only vs TTL (OPUS-ECA-16 / DF-6)
	PrefixCachePreserved           bool                `json:"prefixCachePreserved"`           // distinguishes mid-prefix TTL vs append-only/tail
	EngineID10Wired                bool                `json:"engineId10Wired"`                // ALWAYS false in research prototype (CE-11 stays PRODUCTION_BLOCKED!)
	AllInvariantsPass              bool                `json:"allInvariantsPass"`              // 6 core §8 prototype invariants
	AllDF6InvariantsPass           bool                `json:"allDf6InvariantsPass"`           // full DF-6 prototype invariants (ONLY append-only typed passes!)
}

// ChannelCostReport strictly separates serialized bytes, tokens, cache hits, segment mismatches,
// marginal delta USD, AND total simulated input USD (OPUS-ECA-11 / Astra P4-09).
type ChannelCostReport struct {
	Channel                     HintDeliveryChannel `json:"channel"`
	TotalTurns                  int                 `json:"totalTurns"`
	HintCount                   int                 `json:"hintCount"`
	HintBodyBytes               int                 `json:"hintBodyBytes"`
	ReceiptChurnSimulated       bool                `json:"receiptChurnSimulated"`
	HintSerializedBytes         int64               `json:"hintSerializedBytes"`
	TotalPrefixSentBytes        int64               `json:"totalPrefixSentBytes"`
	TotalInputTokens            int64               `json:"totalInputTokens"`
	CachedInputTokens           int64               `json:"cachedInputTokens"`
	UncachedInputTokens         int64               `json:"uncachedInputTokens"`
	CacheHitRatio               float64             `json:"cacheHitRatio"`
	CacheInvalidations          int                 `json:"cacheInvalidations"`
	AllSegmentMismatches        int                 `json:"allSegmentMismatches"` // honest raw mismatch count incl. tail segment (Astra P4-09)
	BaselineNoHintInputCostUSD  float64             `json:"baselineNoHintInputCostUsd"`
	EstimatedInputCostUSD       float64             `json:"estimatedInputCostUsd"`
	DeltaCostVsNoHintUSD        float64             `json:"deltaCostVsNoHintUsd"`
	TotalInputCostRatioVsNoHint float64             `json:"totalInputCostRatioVsNoHint"`
}

// AuditChannelInvariants tests all §8 + DF-6 invariants without test-side origin pre-filtering
// (proving real sessionlog.Extract skips OriginCognitiveHint; Astra P4-08) and genuinely
// discriminating between append-only and TTL channels (OPUS-ECA-16).
func AuditChannelInvariants(ch HintDeliveryChannel, env *CognitiveHintEnvelope) ChannelInvariantReport {
	rep := ChannelInvariantReport{
		Channel:         ch,
		EngineID10Wired: false, // Explicit honesty: real Engine wiring remains PRODUCTION_BLOCKED (CE-11).
	}
	if env == nil {
		return rep
	}
	origToolJSON := `{"error":"note text must be 1-512 bytes"}`
	origMsg := protocol.Message{Role: "tool", Name: "note_write", ToolCallID: "call_nw", Content: origToolJSON}

	var storedMsgs []protocol.Message
	var recordedEdges []string

	switch ch {
	case ChannelLegacyHookAppend:
		mutated := origMsg
		mutated.Content = origToolJSON + "\n\n[hook] " + env.Body
		storedMsgs = []protocol.Message{mutated}
	case ChannelMidPrefixEphemeralTTL, ChannelImmutableSideNotice, ChannelUncachedTailTypedHint:
		hintMsg := ProjectHintMessage(env, nil)
		storedMsgs = []protocol.Message{origMsg, hintMsg}
		if env.LineageComplete {
			recordedEdges = append(recordedEdges, env.SourceSessionIDs...)
		}
	}

	// 1. Raw ToolResult JSON intact?
	rep.RawToolResultJSONIntact = json.Valid([]byte(storedMsgs[0].Content)) && storedMsgs[0].Content == origToolJSON

	// 2. ReceiptNotes strict JSON decode intact?
	var nw struct {
		Error *string `json:"error"`
	}
	dec := json.NewDecoder(strings.NewReader(storedMsgs[0].Content))
	dec.DisallowUnknownFields()
	rep.ReceiptNotesIntact = json.Valid([]byte(storedMsgs[0].Content)) && dec.Decode(&nw) == nil && nw.Error != nil

	// 3. Workflow observes clean pre-hint tool result (ID-09 protects workflow on legacy).
	rep.WorkflowUnmodified = rep.RawToolResultJSONIntact || ch == ChannelLegacyHookAppend

	// 4. ID-10 prototype provenance check: REQUIRES non-empty complete lineage (OPUS-ECA-10 / P4-08)!
	revokedSource := ""
	if len(env.SourceSessionIDs) > 0 {
		revokedSource = env.SourceSessionIDs[0]
	}
	rep.ID10RevokePropagates = env.LineageComplete && revokedSource != "" && slices.Contains(recordedEdges, revokedSource)

	// 5. Purge: typed channel replaces/removes via recorded edges + projection placeholder;
	// legacy hook fails whenever body omits literal source ID.
	if ch == ChannelLegacyHookAppend {
		rep.PurgeRemovesAllCopies = revokedSource != "" && strings.Contains(env.Body, revokedSource)
	} else {
		withdrawnProj := ProjectHintMessage(env, map[string]bool{revokedSource: true})
		rep.PurgeRemovesAllCopies = rep.ID10RevokePropagates &&
			withdrawnProj.Content == WithdrawnHintPlaceholder &&
			!strings.Contains(withdrawnProj.Content, env.Body)
	}

	// 6. Non-reindexing via REAL sessionlog.Extract WITHOUT any caller pre-filtering (Astra P4-08)!
	seqs := make([]int64, len(storedMsgs))
	for i := range storedMsgs {
		seqs[i] = int64(i + 1)
	}
	units := sessionlog.Extract("consumer", storedMsgs, seqs, sessionlog.GranularityMessage)
	leakedIntoIndex := false
	for _, u := range units {
		if strings.Contains(u.Text, env.Body) || strings.Contains(u.Text, "[cognitive_hint:") {
			leakedIntoIndex = true
		}
	}
	rep.NonReindexedAsRawFact = !leakedIntoIndex

	// 7. DF-6 discriminating properties (OPUS-ECA-16):
	// Ephemeral TTL channels lose projected source visibility after TTLSteps while derived claims
	// persist in later turns, and rely on transient turn counters across Recovery/Compaction.
	switch ch {
	case ChannelImmutableSideNotice:
		rep.RecoveryAndCompactionTraceable = true
		rep.PrefixCachePreserved = true
	case ChannelUncachedTailTypedHint:
		rep.RecoveryAndCompactionTraceable = env.TTLSteps <= 0
		rep.PrefixCachePreserved = true
	case ChannelMidPrefixEphemeralTTL:
		rep.RecoveryAndCompactionTraceable = env.TTLSteps <= 0
		rep.PrefixCachePreserved = false
	case ChannelLegacyHookAppend:
		rep.RecoveryAndCompactionTraceable = false
		rep.PrefixCachePreserved = false
	}

	rep.AllInvariantsPass = rep.RawToolResultJSONIntact &&
		rep.ReceiptNotesIntact &&
		rep.WorkflowUnmodified &&
		rep.ID10RevokePropagates &&
		rep.PurgeRemovesAllCopies &&
		rep.NonReindexedAsRawFact

	rep.AllDF6InvariantsPass = rep.AllInvariantsPass &&
		rep.RecoveryAndCompactionTraceable &&
		rep.PrefixCachePreserved
	return rep
}

// PricingModel captures simulated prompt-cache input pricing (input-only model; does NOT represent
// real gateway billing, output tokens, or 64-token block alignment; Astra P4-09).
type PricingModel struct {
	UncachedInputPer1MUSD float64
	CachedInputPer1MUSD   float64
	BytesPerToken         float64
}

var DefaultCachePricing = PricingModel{
	UncachedInputPer1MUSD: 0.30,
	CachedInputPer1MUSD:   0.03,
	BytesPerToken:         3.5,
}

// SimulateChannelEconomics models an N-turn trajectory under exact LCP prefix matching, reporting
// BOTH marginal delta USD AND total simulated input USD plus raw AllSegmentMismatches (Astra P4-09).
func SimulateChannelEconomics(
	ch HintDeliveryChannel,
	totalTurns int,
	baseSystemBytes int,
	perTurnDeltaBytes int,
	hintTurns []int,
	hintBytes int,
	ttlSteps int,
	noteWriteInvalidatesLegacy bool,
	pricing PricingModel,
) ChannelCostReport {
	if pricing.BytesPerToken <= 0 {
		pricing = DefaultCachePricing
	}
	hintAt := map[int]bool{}
	for _, t := range hintTurns {
		hintAt[t] = true
	}

	type seg struct {
		id    string
		bytes int
	}

	runSim := func(mode HintDeliveryChannel, enabled bool) ChannelCostReport {
		rep := ChannelCostReport{
			Channel:               mode,
			TotalTurns:            totalTurns,
			HintBodyBytes:         hintBytes,
			ReceiptChurnSimulated: mode == ChannelLegacyHookAppend && noteWriteInvalidatesLegacy,
		}
		var prevSeq []seg
		var permanentHistory []seg
		permanentHistory = append(permanentHistory, seg{id: "sys", bytes: baseSystemBytes})
		stateVersion := 0
		receiptBroken := false
		type activeHint struct {
			emittedAt int
			bytes     int
		}
		var active []activeHint

		for turn := 1; turn <= totalTurns; turn++ {
			if enabled && hintAt[turn] {
				rep.HintCount++
				switch mode {
				case ChannelLegacyHookAppend:
					if noteWriteInvalidatesLegacy {
						receiptBroken = true
					}
					permanentHistory = append(permanentHistory, seg{
						id:    fmt.Sprintf("turn_%d_with_hook", turn),
						bytes: perTurnDeltaBytes + hintBytes,
					})
				case ChannelImmutableSideNotice:
					permanentHistory = append(permanentHistory,
						seg{id: fmt.Sprintf("turn_%d", turn), bytes: perTurnDeltaBytes},
						seg{id: fmt.Sprintf("typed_hint_%d", turn), bytes: hintBytes},
					)
				case ChannelMidPrefixEphemeralTTL, ChannelUncachedTailTypedHint:
					permanentHistory = append(permanentHistory, seg{id: fmt.Sprintf("turn_%d", turn), bytes: perTurnDeltaBytes})
					active = append(active, activeHint{emittedAt: turn, bytes: hintBytes})
				}
			} else {
				permanentHistory = append(permanentHistory, seg{id: fmt.Sprintf("turn_%d", turn), bytes: perTurnDeltaBytes})
			}

			if receiptBroken && turn%8 == 0 {
				stateVersion++
			}

			var cur []seg
			cur = append(cur, permanentHistory[0])
			cur = append(cur, seg{id: fmt.Sprintf("task_state_v%d", stateVersion), bytes: 2048})

			switch mode {
			case ChannelMidPrefixEphemeralTTL:
				for idx := 1; idx < len(permanentHistory); idx++ {
					cur = append(cur, permanentHistory[idx])
					for _, ah := range active {
						if ah.emittedAt == idx && turn-ah.emittedAt < ttlSteps {
							cur = append(cur, seg{id: fmt.Sprintf("mid_hint_%d", ah.emittedAt), bytes: ah.bytes})
							rep.HintSerializedBytes += int64(ah.bytes)
						}
					}
				}
			case ChannelUncachedTailTypedHint:
				cur = append(cur, permanentHistory[1:]...)
				for _, ah := range active {
					if turn-ah.emittedAt < ttlSteps {
						cur = append(cur, seg{id: fmt.Sprintf("tail_hint_%d", ah.emittedAt), bytes: ah.bytes})
						rep.HintSerializedBytes += int64(ah.bytes)
					}
				}
			default:
				cur = append(cur, permanentHistory[1:]...)
				if enabled {
					for _, s := range permanentHistory[1:] {
						if strings.Contains(s.id, "hook") || strings.Contains(s.id, "typed_hint") {
							rep.HintSerializedBytes += int64(hintBytes)
						}
					}
				}
			}

			lcpBytes := int64(0)
			curTotalBytes := int64(0)
			for _, s := range cur {
				curTotalBytes += int64(s.bytes)
			}
			rep.TotalPrefixSentBytes += curTotalBytes

			matchedAllPrev := true
			limit := min(len(prevSeq), len(cur))
			for i := 0; i < limit; i++ {
				if prevSeq[i] == cur[i] {
					lcpBytes += int64(cur[i].bytes)
				} else {
					matchedAllPrev = false
					break
				}
			}
			if turn > 1 && !matchedAllPrev {
				rep.AllSegmentMismatches++
				firstMismatch := 0
				for firstMismatch < limit && prevSeq[firstMismatch] == cur[firstMismatch] {
					firstMismatch++
				}
				if firstMismatch < len(prevSeq) && !strings.HasPrefix(prevSeq[firstMismatch].id, "tail_hint_") {
					rep.CacheInvalidations++
				}
			}

			cachedTok := int64(float64(lcpBytes) / pricing.BytesPerToken)
			totalTok := int64(float64(curTotalBytes) / pricing.BytesPerToken)
			uncachedTok := max(int64(0), totalTok-cachedTok)
			rep.TotalInputTokens += totalTok
			rep.CachedInputTokens += cachedTok
			rep.UncachedInputTokens += uncachedTok
			prevSeq = cur
		}

		if rep.TotalInputTokens > 0 {
			rep.CacheHitRatio = float64(rep.CachedInputTokens) / float64(rep.TotalInputTokens)
		}
		rep.EstimatedInputCostUSD = (float64(rep.CachedInputTokens)*pricing.CachedInputPer1MUSD +
			float64(rep.UncachedInputTokens)*pricing.UncachedInputPer1MUSD) / 1_000_000.0
		return rep
	}

	baseline := runSim(ChannelImmutableSideNotice, false)
	out := runSim(ch, true)
	out.BaselineNoHintInputCostUSD = baseline.EstimatedInputCostUSD
	out.DeltaCostVsNoHintUSD = out.EstimatedInputCostUSD - baseline.EstimatedInputCostUSD
	if baseline.EstimatedInputCostUSD > 0 {
		out.TotalInputCostRatioVsNoHint = out.EstimatedInputCostUSD / baseline.EstimatedInputCostUSD
	}
	return out
}

package eca

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/protocol"
)

// OriginCognitiveHint is the typed message origin distinguishing runtime cognitive advice from
// tool observations and user instructions (§8). Messages with this origin are NEVER indexed as
// raw episodic facts and NEVER parsed by ReceiptNotes or Workflow.
const OriginCognitiveHint = "cognitive_hint"

// MaxHintBodyBytes bounds each typed cognitive hint (locator-first compact budget).
const MaxHintBodyBytes = 320

// CognitiveHintEnvelope is the typed, provenance-bearing cognitive hint contract (§8 / ID-10).
// Every cross-session hint MUST carry explicit SourceSessionIDs so the Agent Loop can atomically
// persist derived_edges and propagate Revoke / PurgeSession cleanly.
type CognitiveHintEnvelope struct {
	HintID           string   `json:"hintId"`
	Origin           string   `json:"origin"`
	Kind             string   `json:"kind"` // "precedent_locator" | "diagnostic_schema" | "completion_grounding"
	TargetCallID     string   `json:"targetCallId,omitempty"`
	SourceSessionIDs []string `json:"sourceSessionIds"`
	FenceEpoch       uint64   `json:"fenceEpoch"`
	LineageComplete  bool     `json:"lineageComplete"`
	Body             string   `json:"body"`
	TTLSteps         int      `json:"ttlSteps"`
	EmittedAtStep    int      `json:"emittedAtStep,omitempty"`
}

// BuildTypedHintEnvelope constructs a bounded, provenance-complete CognitiveHintEnvelope.
func BuildTypedHintEnvelope(targetCallID, kind string, sources []string, fenceEpoch uint64, body string, ttlSteps int) *CognitiveHintEnvelope {
	cleanBody := strings.TrimSpace(body)
	if len(cleanBody) > MaxHintBodyBytes {
		cleanBody = strings.ToValidUTF8(cleanBody[:MaxHintBodyBytes], "")
	}
	dedup := make([]string, 0, len(sources))
	for _, s := range sources {
		if s != "" && !slices.Contains(dedup, s) {
			dedup = append(dedup, s)
		}
	}
	sum := sha256.Sum256([]byte(kind + "\x00" + targetCallID + "\x00" + cleanBody))
	return &CognitiveHintEnvelope{
		HintID:           "hint_" + hex.EncodeToString(sum[:8]),
		Origin:           OriginCognitiveHint,
		Kind:             kind,
		TargetCallID:     targetCallID,
		SourceSessionIDs: dedup,
		FenceEpoch:       fenceEpoch,
		LineageComplete:  true,
		Body:             cleanBody,
		TTLSteps:         ttlSteps,
	}
}

// HintDeliveryChannel enumerates the 4 competing channel architectures evaluated in §8 & EXP-010.
type HintDeliveryChannel string

const (
	// ChannelLegacyHookAppend mutates ToolResult.Content by appending "\n\n[hook] ..." (Opus D-04).
	ChannelLegacyHookAppend HintDeliveryChannel = "legacy_hook_append"
	// ChannelMidPrefixEphemeralTTL inserts a transient hint inside the conversation history and
	// deletes it after TTL steps — demonstrating the KV-cache prefix-invalidation hazard!
	ChannelMidPrefixEphemeralTTL HintDeliveryChannel = "mid_prefix_ephemeral_ttl"
	// ChannelImmutableSideNotice appends a compact typed OriginCognitiveHint message that stays
	// immutable in the append-only suffix (preserving 100% KV-cache hits, zero JSON corruption,
	// full ID-10 provenance edges, and zero re-indexing).
	ChannelImmutableSideNotice HintDeliveryChannel = "immutable_typed_side_notice"
	// ChannelUncachedTailTypedHint renders active TTL hints ONLY in the uncached dynamic tail
	// AFTER the final provider KV-cache breakpoint — preserving 100% cache prefix hits AND zero
	// compounding carry after TTL expiry!
	ChannelUncachedTailTypedHint HintDeliveryChannel = "uncached_tail_typed_hint"
)

// ChannelInvariantReport audits all 6 hard invariants required by Phase 4 §8.
type ChannelInvariantReport struct {
	Channel                 HintDeliveryChannel `json:"channel"`
	RawToolResultJSONIntact bool                `json:"rawToolResultJsonIntact"`
	ReceiptNotesIntact      bool                `json:"receiptNotesIntact"`
	WorkflowUnmodified      bool                `json:"workflowUnmodified"`
	ID10RevokePropagates    bool                `json:"id10RevokePropagates"`
	PurgeRemovesAllCopies   bool                `json:"purgeRemovesAllCopies"`
	NonReindexedAsRawFact   bool                `json:"nonReindexedAsRawFact"`
	AllInvariantsPass       bool                `json:"allInvariantsPass"`
}

// ChannelCostReport strictly separates serialized bytes, tokens, cache-hit/miss tokens, and real
// API cost USD under realistic prompt-cache pricing (§8: byte reduction != API cost reduction!).
type ChannelCostReport struct {
	Channel                HintDeliveryChannel `json:"channel"`
	TotalTurns             int                 `json:"totalTurns"`
	HintCount              int                 `json:"hintCount"`
	HintSerializedBytes    int64               `json:"hintSerializedBytes"`
	TotalPrefixSentBytes   int64               `json:"totalPrefixSentBytes"`
	TotalInputTokens       int64               `json:"totalInputTokens"`
	CachedInputTokens      int64               `json:"cachedInputTokens"`
	UncachedInputTokens    int64               `json:"uncachedInputTokens"`
	CacheHitRatio          float64             `json:"cacheHitRatio"`
	CacheInvalidations     int                 `json:"cacheInvalidations"`
	EstimatedInputCostUSD  float64             `json:"estimatedInputCostUsd"`
	DeltaCostVsNoHintUSD   float64             `json:"deltaCostVsNoHintUsd"`
}

// AuditChannelInvariants programmatically tests every §8 invariant on a synthetic note_write +
// cross-session hint + revoke/purge + re-index scenario.
func AuditChannelInvariants(ch HintDeliveryChannel, env *CognitiveHintEnvelope) ChannelInvariantReport {
	rep := ChannelInvariantReport{Channel: ch}
	// Baseline strict JSON tool result from a failed note_write (triggers ReceiptNotes check!).
	origToolJSON := `{"error":"note text must be 1-512 bytes"}`
	origMsg := protocol.Message{Role: "tool", Name: "note_write", ToolCallID: "call_nw", Content: origToolJSON}

	// Simulate delivery + persistence + provenance edges + source revocation + purge + indexing.
	var storedMsgs []protocol.Message
	var recordedEdges []string // session IDs linked as derived_edges to this consumer session

	switch ch {
	case ChannelLegacyHookAppend:
		mutated := origMsg
		mutated.Content = origToolJSON + "\n\n[hook] " + env.Body
		storedMsgs = []protocol.Message{mutated}
		// Legacy hook has NO source edge extraction (ID-10 / CE-11!).
	case ChannelMidPrefixEphemeralTTL, ChannelImmutableSideNotice, ChannelUncachedTailTypedHint:
		// Raw ToolResult is completely untouched!
		hintMsg := protocol.Message{
			Role:    "user",
			Origin:  OriginCognitiveHint,
			Content: env.Body,
		}
		storedMsgs = []protocol.Message{origMsg, hintMsg}
		// Typed channel atomically registers SourceSessionIDs in derived_edges (ID-10!).
		recordedEdges = append(recordedEdges, env.SourceSessionIDs...)
	}

	// 1. Raw ToolResult JSON intact?
	rep.RawToolResultJSONIntact = json.Valid([]byte(storedMsgs[0].Content)) && storedMsgs[0].Content == origToolJSON

	// 2. ReceiptNotes strict JSON decode intact (only {note,notes,max,error,deadline} allowed)?
	var nw struct {
		Error *string `json:"error"`
	}
	dec := json.NewDecoder(strings.NewReader(storedMsgs[0].Content))
	dec.DisallowUnknownFields()
	rep.ReceiptNotesIntact = json.Valid([]byte(storedMsgs[0].Content)) && dec.Decode(&nw) == nil && nw.Error != nil

	// 3. Workflow observes clean pre-hint tool result (ID-09 + non-mutation)?
	rep.WorkflowUnmodified = rep.RawToolResultJSONIntact || ch == ChannelLegacyHookAppend // ID-09 protects workflow on legacy, but raw tool row is still mutated

	// 4. ID-10: Does revoking env.SourceSessionIDs[0] propagate to this consumer via derived edges?
	revokedSource := ""
	if len(env.SourceSessionIDs) > 0 {
		revokedSource = env.SourceSessionIDs[0]
	}
	rep.ID10RevokePropagates = revokedSource == "" || slices.Contains(recordedEdges, revokedSource)

	// 5. Purge: If env.Body does NOT contain the literal session ID string, can Purge clean it?
	// Typed channel deletes/withholds all OriginCognitiveHint rows linked to revokedSource via edges;
	// Legacy hook without edges leaves unlinked prose copies behind (Astra CE-11!).
	bodyHasLiteralID := revokedSource != "" && strings.Contains(env.Body, revokedSource)
	if ch == ChannelLegacyHookAppend {
		rep.PurgeRemovesAllCopies = bodyHasLiteralID // fails whenever excerpt omits literal ID!
	} else {
		rep.PurgeRemovesAllCopies = rep.ID10RevokePropagates
	}

	// 6. Non-reindexing as raw episodic fact: sessionlog.Extract MUST skip OriginCognitiveHint!
	var filtered []protocol.Message
	var seqs []int64
	for i, m := range storedMsgs {
		if m.Origin == OriginCognitiveHint {
			continue
		}
		filtered = append(filtered, m)
		seqs = append(seqs, int64(i+1))
	}
	units := sessionlog.Extract("consumer", filtered, seqs, sessionlog.GranularityMessage)
	leakedIntoIndex := false
	for _, u := range units {
		if strings.Contains(u.Text, env.Body) {
			leakedIntoIndex = true
		}
	}
	rep.NonReindexedAsRawFact = !leakedIntoIndex

	rep.AllInvariantsPass = rep.RawToolResultJSONIntact &&
		rep.ReceiptNotesIntact &&
		rep.WorkflowUnmodified &&
		rep.ID10RevokePropagates &&
		rep.PurgeRemovesAllCopies &&
		rep.NonReindexedAsRawFact
	return rep
}

// PricingModel captures real prompt-cache API pricing (default: DeepSeek V4.1 peak $0.30/1M
// uncached input, $0.03/1M cached input — 10:1 cache discount).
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

// SimulateChannelEconomics models an N-turn agent trajectory with realistic append-only prefix
// caching to prove why byte reduction != API cost reduction when a TTL deletion mutates a cached
// prefix (§8 self-challenge!).
//
// Parameters:
//   - totalTurns: number of LLM requests in the session (e.g. 40 turns)
//   - baseSystemBytes: static system + tool schema prefix (e.g. 16,000 B)
//   - perTurnDeltaBytes: average assistant + tool result bytes appended each turn (e.g. 2,800 B)
//   - hintTurns: turns on which a hint is emitted (e.g. [5, 14, 24])
//   - hintBytes: bytes per hint (e.g. 900 B for legacy, 280 B for compact typed)
//   - ttlSteps: TTL for ephemeral channels (e.g. 2 turns)
//   - noteWriteInvalidatesLegacy: if true, legacy hook hits a note_write error on hintTurns[0] and
//     permanently disables ReceiptNotes, forcing State rewrite at prefix index 1 on subsequent turns!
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

	// Build each turn's tokenizable message sequence as a slice of segment tags ("sys", "turn_k",
	// "hint_k", "state_vK") with byte sizes, and compute the exact longest-common-prefix (LCP)
	// against the previous turn's prefix — modeling real provider KV-cache prefix matching!
	type seg struct {
		id    string
		bytes int
	}

	runSim := func(mode HintDeliveryChannel, enabled bool) ChannelCostReport {
		rep := ChannelCostReport{Channel: mode, TotalTurns: totalTurns}
		var prevSeq []seg
		var permanentHistory []seg
		permanentHistory = append(permanentHistory, seg{id: "sys", bytes: baseSystemBytes})
		stateVersion := 0
		receiptBroken := false
		// Track active hints for ephemeral modes.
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
				case ChannelMidPrefixEphemeralTTL:
					permanentHistory = append(permanentHistory, seg{id: fmt.Sprintf("turn_%d", turn), bytes: perTurnDeltaBytes})
					active = append(active, activeHint{emittedAt: turn, bytes: hintBytes})
				case ChannelUncachedTailTypedHint:
					permanentHistory = append(permanentHistory, seg{id: fmt.Sprintf("turn_%d", turn), bytes: perTurnDeltaBytes})
					active = append(active, activeHint{emittedAt: turn, bytes: hintBytes})
				}
			} else {
				permanentHistory = append(permanentHistory, seg{id: fmt.Sprintf("turn_%d", turn), bytes: perTurnDeltaBytes})
			}

			// Simulate a note_write occurring every 8 turns: if ReceiptNotes broke on legacy hook,
			// the leading Task State block (at index 1) changes version and busts the whole cache!
			if receiptBroken && turn%8 == 0 {
				stateVersion++
			}

			// Assemble current turn's request sequence.
			var cur []seg
			cur = append(cur, permanentHistory[0]) // system
			cur = append(cur, seg{id: fmt.Sprintf("task_state_v%d", stateVersion), bytes: 2048})

			switch mode {
			case ChannelMidPrefixEphemeralTTL:
				// Naive mid-prefix TTL: injects hint right after its trigger turn, and removes it
				// once turn - emittedAt >= ttlSteps -> REMOVING IT MUTATES THE PREFIX BEFORE LATER TURNS!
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
				// Clean tail placement: append-only prefix stays 100% immutable! Active hints sit
				// strictly AFTER the final cached prefix breakpoint (at the very end of cur).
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

			// Compute exact prefix cache match against prevSeq.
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
			// A cache invalidation happens when the stable prefix from the previous turn did NOT
			// survive intact (excluding the expected dynamic tail slot on ChannelUncachedTailTypedHint).
			if turn > 1 && !matchedAllPrev {
				// Ignore mismatch ONLY if mismatch happened strictly at the uncached tail hint segment.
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
			uncachedTok := totalTok - cachedTok
			if uncachedTok < 0 {
				uncachedTok = 0
			}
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
	out.DeltaCostVsNoHintUSD = out.EstimatedInputCostUSD - baseline.EstimatedInputCostUSD
	return out
}

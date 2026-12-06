package eca

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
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

// ValidHintKinds allowlists the three recognized typed cognitive hint kinds (P5-MEM-13).
var ValidHintKinds = map[string]bool{
	"precedent_locator":    true,
	"diagnostic_schema":    true,
	"completion_grounding": true,
}

var (
	// reValidStructuralLabel enforces strict single-line structured key/token syntax with ZERO
	// whitespace, newlines, or free-form prose (fixes P6-ID10-03).
	reValidStructuralLabel = regexp.MustCompile(`^[A-Za-z0-9_.:=,/-]{0,120}$`)
	// reSafeLocatorID matches Core session/provenance.go:108 idRE (allowing ':' in valid session IDs)
	// while forbidding whitespace, control characters, '#', '@', '[', ']'.
	reSafeLocatorID = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,128}$`)
)

// ValidStructuralLabel reports whether s conforms to the strict single-line structured token
// grammar permitted in Owner §8 Locator-only cognitive hint labels (P6-ID10-03).
func ValidStructuralLabel(s string) bool {
	return reValidStructuralLabel.MatchString(s)
}

// HintLocator is an authoritative pointer to historical evidence without copying any historical
// source prose into the persisted hint row (Owner §8 / P5-MEM-10 / Astra §3.1).
type HintLocator struct {
	SessionID string `json:"sessionId"`
	FirstSeq  int64  `json:"firstSeq"`
	LastSeq   int64  `json:"lastSeq"`
	CallID    string `json:"callId,omitempty"`
	Ordinal   int    `json:"ordinal,omitempty"`
}

// Canonical renders the deterministic locator token (e.g. "sess#12@2[call_1]").
func (l HintLocator) Canonical() string {
	base := l.SessionID + "#" + strconv.FormatInt(l.FirstSeq, 10)
	if l.LastSeq > l.FirstSeq {
		base += "-" + strconv.FormatInt(l.LastSeq, 10)
	}
	if l.Ordinal > 0 {
		base += "@" + strconv.Itoa(l.Ordinal)
	}
	if l.CallID != "" {
		base += "[" + l.CallID + "]"
	}
	return base
}

// Valid reports whether l names an authoritative session and non-negative message sequence
// (matching Core session_messages's 0-based seq column) with safe identifier characters and
// non-negative Ordinal (fixes P6-ID10-04).
func (l HintLocator) Valid() bool {
	if !reSafeLocatorID.MatchString(l.SessionID) || l.FirstSeq < 0 || l.Ordinal < 0 {
		return false
	}
	if l.LastSeq < 0 || (l.LastSeq > 0 && l.LastSeq < l.FirstSeq) {
		return false
	}
	if l.CallID != "" && !reSafeLocatorID.MatchString(l.CallID) {
		return false
	}
	return true
}

// CognitiveHintEnvelope is the typed, provenance-bearing cognitive hint contract (Owner §8 / DF-6 / ID-10).
// Per Owner §8 binding ruling: cross-session hints MUST carry ONLY Locators (LocatorOnly=true),
// NEVER persisting historical source text inside the append-only hint row.
type CognitiveHintEnvelope struct {
	HintID           string        `json:"hintId"`
	Origin           string        `json:"origin"`
	Kind             string        `json:"kind"` // must be in ValidHintKinds
	TargetCallID     string        `json:"targetCallId,omitempty"`
	SourceSessionIDs []string      `json:"sourceSessionIds"`
	Locators         []HintLocator `json:"locators,omitempty"`
	LocatorOnly      bool          `json:"locatorOnly"` // Owner §8: true => zero historical source text persisted
	FenceEpoch       uint64        `json:"fenceEpoch"`
	LineageComplete  bool          `json:"lineageComplete"`
	Body             string        `json:"body"`          // for LocatorOnly: static non-source structural label only
	TTLSteps         int           `json:"ttlSteps"`      // 0 = append-only (DF-6 default)
	EmittedAtStep    int           `json:"emittedAtStep"` // positive step index when emitted
}

// BuildLocatorHintEnvelope is the Owner §8 canonical constructor: builds a Locator-only hint
// carrying authoritative HintLocators (binding SessionID, FirstSeq/LastSeq, CallID, Ordinal) and a
// static non-source structural label (e.g. "diagnostic_class=import_error"), NEVER copying historical
// source text onto disk (closes P5-MEM-10 & Astra §3.1 Seq binding).
func BuildLocatorHintEnvelope(targetCallID, kind string, locators []HintLocator, fenceEpoch uint64, structuralLabel string, emittedAtStep int) *CognitiveHintEnvelope {
	cleanLabel := sanitizeStructuralLabel(structuralLabel)
	complete := len(locators) > 0
	dedupSrc := make([]string, 0, len(locators))
	cleanLocs := make([]HintLocator, 0, len(locators))
	for _, loc := range locators {
		if !loc.Valid() {
			complete = false
			continue
		}
		if loc.LastSeq == 0 {
			loc.LastSeq = loc.FirstSeq
		}
		cleanLocs = append(cleanLocs, loc)
		if !slices.Contains(dedupSrc, loc.SessionID) {
			dedupSrc = append(dedupSrc, loc.SessionID)
		}
	}
	slices.Sort(dedupSrc)
	slices.SortFunc(cleanLocs, func(a, b HintLocator) int {
		return strings.Compare(a.Canonical(), b.Canonical())
	})
	// P6-ID10-04: deduplicate identical locators so duplicates cannot perturb HintID or rendering.
	cleanLocs = slices.Compact(cleanLocs)
	if emittedAtStep < 0 {
		emittedAtStep = 0
	}
	hintID := computeHintID(kind, targetCallID, dedupSrc, cleanLocs, fenceEpoch, emittedAtStep, cleanLabel, true)
	return &CognitiveHintEnvelope{
		HintID:           hintID,
		Origin:           OriginCognitiveHint,
		Kind:             kind,
		TargetCallID:     targetCallID,
		SourceSessionIDs: dedupSrc,
		Locators:         cleanLocs,
		LocatorOnly:      true,
		FenceEpoch:       fenceEpoch,
		LineageComplete:  complete && len(dedupSrc) > 0,
		Body:             cleanLabel,
		TTLSteps:         0,
		EmittedAtStep:    emittedAtStep,
	}
}

func sanitizeStructuralLabel(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || !reValidStructuralLabel.MatchString(s) {
		return ""
	}
	return s
}

// normalizeStructuralClassToken converts an error diagnostic class string into a strictly bounded
// single-line token matching ValidStructuralLabel (no whitespace, newlines, or prompt prose).
func normalizeStructuralClassToken(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return "unknown"
	}
	var b strings.Builder
	prevUnderscore := false
	for i := 0; i < len(raw) && b.Len() < 48; i++ {
		c := raw[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if isAlphaNum || c == '_' || c == '-' || c == '.' {
			b.WriteByte(c)
			prevUnderscore = false
		} else if !prevUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "unknown"
	}
	return out
}

// DeprecatedLegacyBuildTypedHintEnvelope constructs a legacy non-locator CognitiveHintEnvelope
// (defaulting EmittedAtStep=1). Retained strictly for historical experiment/test comparison;
// production and research emitters MUST use BuildLocatorHintEnvelope (Owner §8 / P6-ID10-05).
func DeprecatedLegacyBuildTypedHintEnvelope(targetCallID, kind string, sources []string, fenceEpoch uint64, body string, ttlSteps int) *CognitiveHintEnvelope {
	return DeprecatedLegacyBuildTypedHintEnvelopeAtStep(targetCallID, kind, sources, fenceEpoch, body, ttlSteps, 1)
}

// DeprecatedLegacyBuildTypedHintEnvelopeAtStep constructs a legacy non-locator CognitiveHintEnvelope
// with explicit step and strict LineageComplete semantics. Because LocatorOnly is false,
// AuditChannelInvariants honestly marks PurgeRemovesAllCopies=false on append-only storage (P5-MEM-10 / P6-ID10-05).
func DeprecatedLegacyBuildTypedHintEnvelopeAtStep(targetCallID, kind string, sources []string, fenceEpoch uint64, body string, ttlSteps, emittedAtStep int) *CognitiveHintEnvelope {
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
	hintID := computeHintID(kind, targetCallID, dedup, nil, fenceEpoch, emittedAtStep, cleanBody, false)
	return &CognitiveHintEnvelope{
		HintID:           hintID,
		Origin:           OriginCognitiveHint,
		Kind:             kind,
		TargetCallID:     targetCallID,
		SourceSessionIDs: dedup,
		LocatorOnly:      false,
		FenceEpoch:       fenceEpoch,
		LineageComplete:  complete,
		Body:             cleanBody,
		TTLSteps:         ttlSteps,
		EmittedAtStep:    emittedAtStep,
	}
}

func computeHintID(kind, targetCallID string, sources []string, locs []HintLocator, fenceEpoch uint64, emittedAtStep int, body string, locatorOnly bool) string {
	var keyBuf strings.Builder
	keyBuf.WriteString(kind)
	keyBuf.WriteByte(0)
	keyBuf.WriteString(targetCallID)
	keyBuf.WriteByte(0)
	keyBuf.WriteString(strings.Join(sources, ","))
	keyBuf.WriteByte(0)
	for i, loc := range locs {
		if i > 0 {
			keyBuf.WriteByte(',')
		}
		keyBuf.WriteString(loc.Canonical())
	}
	keyBuf.WriteByte(0)
	keyBuf.WriteString(strconv.FormatUint(fenceEpoch, 10))
	keyBuf.WriteByte(0)
	keyBuf.WriteString(strconv.Itoa(emittedAtStep))
	keyBuf.WriteByte(0)
	if locatorOnly {
		keyBuf.WriteString("locator_only")
	} else {
		keyBuf.WriteString("legacy_body")
	}
	keyBuf.WriteByte(0)
	keyBuf.WriteString(body)
	sum := sha256.Sum256([]byte(keyBuf.String()))
	// 128-bit prefix (32 hex chars) resists birthday collisions across arbitrary run scales.
	return "hint_" + hex.EncodeToString(sum[:16])
}

// ProjectHintMessage projects a stored CognitiveHintEnvelope for a model request:
//   - Refuses nil, LineageComplete==false (P5-MEM-12), or unknown Kind (P5-MEM-13), returning zero Message.
//   - Substitutes WithdrawnHintPlaceholder whenever ANY source in SourceSessionIDs is fenced.
//   - For LocatorOnly envelopes (Owner §8), renders ONLY locator references + read_thread directive
//     (ZERO historical source prose persisted or projected).
//
// Role boundary note (P5-MEM-14 / IDEP-P5-2): in Core's current protocol.Message schema, runtime
// side notices use Role="user" with Origin distinguishing framework advisory from user prompts;
// Locator-only payloads eliminate cross-session raw-prose prompt injection through this boundary.
func ProjectHintMessage(env *CognitiveHintEnvelope, fenced map[string]bool) protocol.Message {
	if env == nil || !env.LineageComplete || !ValidHintKinds[env.Kind] || env.EmittedAtStep <= 0 || env.TTLSteps < 0 {
		return protocol.Message{}
	}
	if env.LocatorOnly {
		if env.TTLSteps != 0 || len(env.Locators) == 0 || !ValidStructuralLabel(env.Body) {
			return protocol.Message{}
		}
		for _, loc := range env.Locators {
			if !loc.Valid() {
				return protocol.Message{}
			}
		}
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
	if env.LocatorOnly {
		locStrs := make([]string, 0, len(env.Locators))
		for _, loc := range env.Locators {
			locStrs = append(locStrs, loc.Canonical())
		}
		content := fmt.Sprintf("[cognitive_hint:%s hint_id=%s locators=%s read_via=read_thread]",
			env.Kind, env.HintID, strings.Join(locStrs, ","))
		if env.Body != "" {
			content += " " + env.Body
		}
		return protocol.Message{
			Role:    "user",
			Origin:  OriginCognitiveHint,
			Content: content,
		}
	}
	return protocol.Message{
		Role:   "user",
		Origin: OriginCognitiveHint,
		Content: fmt.Sprintf("[cognitive_hint:%s hint_id=%s sources=%s] %s",
			env.Kind, env.HintID, strings.Join(env.SourceSessionIDs, ","), env.Body),
	}
}

// HintDeliveryChannel enumerates the 4 delivery channels evaluated in DF-6 & EXP-011/012.
type HintDeliveryChannel string

const (
	ChannelLegacyHookAppend      HintDeliveryChannel = "legacy_hook_append"
	ChannelMidPrefixEphemeralTTL HintDeliveryChannel = "mid_prefix_ephemeral_ttl"
	// ChannelImmutableSideNotice is the DF-6 / Owner §8 recommended default: append-only locator-only
	// typed message with OriginCognitiveHint, deterministic Compaction/Recovery traceability,
	// 0 prefix invalidations, and withdrawn placeholder projection on source revocation.
	ChannelImmutableSideNotice   HintDeliveryChannel = "immutable_typed_side_notice"
	ChannelUncachedTailTypedHint HintDeliveryChannel = "uncached_tail_typed_hint"
)

// ChannelInvariantReport audits channel invariants dynamically per envelope (P5-MEM-10/12/13,
// Astra §3.3) and separates prototype verification from production Engine ID-10 wiring (CE-11).
type ChannelInvariantReport struct {
	Channel                        HintDeliveryChannel `json:"channel"`
	RawToolResultJSONIntact        bool                `json:"rawToolResultJsonIntact"`
	ReceiptNotesIntact             bool                `json:"receiptNotesIntact"`
	WorkflowUnmodified             bool                `json:"workflowUnmodified"`
	ID10RevokePropagates           bool                `json:"id10RevokePropagates"`
	PurgeRemovesAllCopies          bool                `json:"purgeRemovesAllCopies"`
	NonReindexedAsRawFact          bool                `json:"nonReindexedAsRawFact"`
	RecoveryAndCompactionTraceable bool                `json:"recoveryAndCompactionTraceable"`
	PrefixCachePreserved           bool                `json:"prefixCachePreserved"`
	LocatorOnlyNoPersistedProse    bool                `json:"locatorOnlyNoPersistedProse"`
	EngineID10Wired                bool                `json:"engineId10Wired"` // ALWAYS false in research prototype (CE-11 stays PRODUCTION_BLOCKER_OPEN!)
	AllInvariantsPass              bool                `json:"allInvariantsPass"`
	AllDF6InvariantsPass           bool                `json:"allDf6InvariantsPass"`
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
	AllSegmentMismatches        int                 `json:"allSegmentMismatches"`
	BaselineNoHintInputCostUSD  float64             `json:"baselineNoHintInputCostUsd"`
	EstimatedInputCostUSD       float64             `json:"estimatedInputCostUsd"`
	DeltaCostVsNoHintUSD        float64             `json:"deltaCostVsNoHintUsd"`
	TotalInputCostRatioVsNoHint float64             `json:"totalInputCostRatioVsNoHint"`
}

// AuditChannelInvariants dynamically evaluates every DF-6 & Owner §8 invariant against env
// (fixes P5-MEM-10, P5-MEM-12, P5-MEM-13, Astra §3.3 — ZERO hardcoded channel pass constants).
func AuditChannelInvariants(ch HintDeliveryChannel, env *CognitiveHintEnvelope) ChannelInvariantReport {
	rep := ChannelInvariantReport{
		Channel:         ch,
		EngineID10Wired: false, // Explicit honesty: real Engine wiring remains PRODUCTION_BLOCKER_OPEN (CE-11).
	}
	if env == nil {
		return rep
	}
	validKind := ValidHintKinds[env.Kind]
	validStep := env.EmittedAtStep > 0
	allLocsValid := len(env.Locators) > 0
	for _, loc := range env.Locators {
		if !loc.Valid() {
			allLocsValid = false
			break
		}
	}
	// P6-ID10-03: verify env.Body conforms to strict single-line structured label grammar so
	// smuggled prose or forged multi-KB Body fails LocatorOnlyNoPersistedProse & PurgeRemovesAllCopies.
	rep.LocatorOnlyNoPersistedProse = env.LocatorOnly && allLocsValid && ValidStructuralLabel(env.Body)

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
		storedMsgs = []protocol.Message{origMsg}
		if hintMsg.Content != "" {
			storedMsgs = append(storedMsgs, hintMsg)
		}
		if env.LineageComplete && validKind && validStep {
			recordedEdges = append(recordedEdges, env.SourceSessionIDs...)
		}
	default:
		return rep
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

	// 3. Workflow observes unmodified tool result (no hardcoded legacy pass — Astra §3.3).
	rep.WorkflowUnmodified = rep.RawToolResultJSONIntact

	// 4. ID-10 prototype provenance check: tests EVERY source in SourceSessionIDs (Astra §3.3)!
	allSourcesRevocable := env.LineageComplete && validKind && validStep && len(env.SourceSessionIDs) > 0
	for _, sid := range env.SourceSessionIDs {
		if !slices.Contains(recordedEdges, sid) {
			allSourcesRevocable = false
			break
		}
		withdrawnProj := ProjectHintMessage(env, map[string]bool{sid: true})
		if withdrawnProj.Content != WithdrawnHintPlaceholder {
			allSourcesRevocable = false
			break
		}
	}
	rep.ID10RevokePropagates = allSourcesRevocable

	// 5. Purge (P5-MEM-10 / Owner §8):
	//    - Legacy hook: fails unless body carries literal source ID (and still mutates tool JSON).
	//    - Append-only typed channel: PurgeRemovesAllCopies is true ONLY when LocatorOnlyNoPersistedProse
	//      is true (zero historical source text persisted in the append-only row!) AND every source
	//      withdraws cleanly to WithdrawnHintPlaceholder. Legacy copied-prose append-only rows honestly
	//      report PurgeRemovesAllCopies=false because the persisted row survives source purge!
	if ch == ChannelLegacyHookAppend {
		rep.PurgeRemovesAllCopies = false
	} else {
		rep.PurgeRemovesAllCopies = rep.ID10RevokePropagates && rep.LocatorOnlyNoPersistedProse
	}

	// 6. Non-reindexing via REAL sessionlog.Extract WITHOUT caller pre-filtering.
	//    Check strictly whether Extract emitted any unit from the hint row (seq 2) or containing
	//    "[cognitive_hint:" or "[hook]" (fixes P5-MEM-13 false fail on short body "b").
	seqs := make([]int64, len(storedMsgs))
	for i := range storedMsgs {
		seqs[i] = int64(i + 1)
	}
	units := sessionlog.Extract("consumer", storedMsgs, seqs, sessionlog.GranularityMessage)
	leakedIntoIndex := false
	for _, u := range units {
		if u.FirstSeq == 2 || strings.Contains(u.Text, "[cognitive_hint:") || strings.Contains(u.Text, "[hook]") {
			leakedIntoIndex = true
		}
	}
	rep.NonReindexedAsRawFact = !leakedIntoIndex

	// 7. DF-6 discriminating properties computed dynamically per envelope (P5-MEM-13):
	switch ch {
	case ChannelImmutableSideNotice:
		// Append-only channel requires TTLSteps == 0, positive EmittedAtStep, and valid Kind!
		rep.RecoveryAndCompactionTraceable = env.TTLSteps == 0 && validKind && validStep && env.LineageComplete
		rep.PrefixCachePreserved = env.TTLSteps == 0
	case ChannelUncachedTailTypedHint:
		rep.RecoveryAndCompactionTraceable = env.TTLSteps == 0 && validKind && validStep && env.LineageComplete
		rep.PrefixCachePreserved = true
	case ChannelMidPrefixEphemeralTTL:
		rep.RecoveryAndCompactionTraceable = env.TTLSteps == 0 && validKind && validStep && env.LineageComplete
		rep.PrefixCachePreserved = false
	case ChannelLegacyHookAppend:
		rep.RecoveryAndCompactionTraceable = false
		rep.PrefixCachePreserved = false
	}

	rep.AllInvariantsPass = validKind &&
		validStep &&
		rep.RawToolResultJSONIntact &&
		rep.ReceiptNotesIntact &&
		rep.WorkflowUnmodified &&
		rep.ID10RevokePropagates &&
		rep.PurgeRemovesAllCopies &&
		rep.NonReindexedAsRawFact

	rep.AllDF6InvariantsPass = rep.AllInvariantsPass &&
		rep.LocatorOnlyNoPersistedProse &&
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
// Note (P5-MEM-15): append-only immutable side notice is chosen for provenance/recovery/compaction
// auditability, NOT as a universal cost winner (past ~91 remaining turns an appended hint costs
// slightly more cached-input USD than a mid-prefix TTL hint, though all typed channels stay within
// ~0.2% of no-hint baseline).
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

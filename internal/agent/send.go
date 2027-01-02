package agent

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// ErrImageUnsupported means no eligible model accepts the images in the request window.
var ErrImageUnsupported = errors.New("no eligible model supports image input; select a model with image in modalities.input")

// Model is one catalog model the run may use: its effective limits and the client built for it
// before the run started. Efforts is the model's reasoning.efforts list.
type Model struct {
	Ref config.ModelRef
	// ProviderID and ModelID are the provider id and upstream model id, recorded in the step
	// record for display.
	ProviderID string
	ModelID    string
	Context    int
	// DefaultContext reports that Context is config.DefaultContext because the model configures no
	// limit.context; every request budgeted on it logs rule window.default_context (design §5).
	DefaultContext  bool
	Output          int
	OutputSet       bool
	ToolCalling     bool
	InputModalities []string
	Efforts         []config.Effort
	Client          protocol.Provider
	// Price is the model's configured cost, nil when it has none: its spend is unknown (ADR-0019 §6).
	Price *config.Cost
	// ProviderPkg is the normalized wire protocol.
	ProviderPkg string
	// RouteDigest binds the configured route without storing its address or credentials.
	RouteDigest string
	CacheTTL    string
	ServiceTier string
	// Presentation holds this candidate model's explicit ToolDescriptions and Feedback preferences.
	Presentation PresentationOptions
}

func (m Model) acceptsImages() bool { return slices.Contains(m.InputModalities, "image") }

func (m Model) disablePromptCache(opts Options) bool {
	return m.CacheTTL == "off" || (opts.Budget.CostLimitUSD > 0 &&
		(m.Price == nil || m.Price.CacheRead == nil || m.Price.CacheWrite == nil))
}

func hasImages(messages []protocol.Message) bool {
	for i := range messages {
		if len(messages[i].Images) != 0 {
			return true
		}
	}
	return false
}

// attempt is the request that answered a step and the window it was built from.
type attempt struct {
	Response   protocol.ProviderResponse
	Model      Model
	Mode       ProjectionMode
	sentTools  []protocol.ToolSpec // actual presentation, including any model-specific omissions
	Elapsed    time.Duration
	AnsweredAt time.Time // Before synchronous events, accounting and prefix bookkeeping.
	Window     window.Result
	// Unadorned state after the last inbox rebuild, never a repair or handoff supplement.
	currentState taskstate.RenderedBlock
	reanchor     bool // answered with the current block, not the inherited one
	// Display only. Keep this out of Response and all subsequent model input.
	displayThought string
	// RequestID is the admitted envelope of the request that was answered, and Lineage whether the
	// store kept that envelope lineage-complete (a cut ref list lowers it).
	RequestID string
	Lineage   bool
	// Projection is the projection of the answered request (nil without a request ID).
	Projection    *PromptProjection
	ContextBudget *ContextBudget
	shakeBefore   int64 // proposed by the answered request; commit only after AppendAnswered
	localShake    int64 // request-local, for holding the same prefix only
	unscaledInput int
	gateSlack     int
	aperture      int // calibrated soft input ceiling before this answer
	// Base is what Window followed; set when the run keeps window starts or Window left groups out.
	Base windowBase
	// Prefix is the digest of the answered request when its echo is bound to it; StaleEcho the rows whose
	// bound echo that request could not carry.
	Prefix    prefixDigest
	StaleEcho []int64
	view      runView
}

func extendedRetention(ttl string) bool {
	return ttl == "1h" || ttl == "24h"
}

// canonicalStepInput holds the immutable step-level canonical prefix and filtered tools before
// candidate-specific projection (ADR-0024 §4.2).
type canonicalStepInput struct {
	preferred       config.ModelRef
	SystemPrompt    string
	Layers          []SystemLayer
	Instructions    string
	State           protocol.Message
	StateRefs       []string
	retiredSteers   []protocol.Message
	IncludedTools   []StepTool
	prefix          *stepPrefix // shared only within one synchronous step, after tool filtering
	cacheToolPrefix int
	pending         *window.Entry // unnumbered update for the inherited head only
	turn            bool          // stage a model boundary after the selected state expression
	epochSeq        int64         // first row the state needs beside it + 1; zero when the state alone is current
	pinEpoch        bool          // last resort after current-state overflow; not an elastic repair floor
	currentOnly     bool          // a committed handoff or exhausted provenance budget rules out the old block
	receiptNotes    bool          // notes the run wrote reach the model as note_write results, not in State
	current         taskstate.RenderedBlock
	relaxed         bool // take every row that fits (floor relaxation or pricing an unheld retry)
	omitView        bool // retry the physical projection alone, including its own echo bindings
	omitLight       bool // retry without Light, preserving validity and its priority
	needsImage      bool // an unanswered image must survive every candidate projection
}

// candidateProjection is the deterministic output of the 7-step acyclic projectCandidate pipeline
// for one candidate attempt (ADR-0024 §4.2, §4.3).
type candidateProjection struct {
	attachments            []session.AttachmentProof
	Mode                   ProjectionMode
	Reason                 string
	StateRefs              []string // items the sent Task State expresses
	ReceiptNotes           bool
	reanchor               bool
	tail                   []session.RuntimeRow // projected physical rows committed with this admission
	SentLayers             []SystemLayer
	System                 []protocol.Message
	Tools                  []protocol.ToolSpec
	ToolTokens             int
	systemTokens           int
	stateTokens            int
	pinnedTokens           int
	FullFixed              int
	CompactFixed           int
	Fixed                  int
	GuardTokens            int
	BaseGateSlack          int
	EffectiveGateSlack     int
	UsableFull             int
	UsableCompact          int
	UsableInput            int
	aperture               int
	MinRequiredSeq         int64
	OriginalMinRequiredSeq int64
	FloorRelaxed           bool
	FloorRelaxedReason     string
	FloorRelaxedDecision   *Decision
	Budget                 window.Budget
	Window                 window.Result
	Echo                   []protocol.Echo
	maintenance            maintenance
	handoff                bool
	StaleEcho              []int64
	view                   runView
}

// contextBudget accounts for the final sent prefix.
func (p candidateProjection) contextBudget(defaultContext bool, floor, shakeBeforeSeq int64) *ContextBudget {
	if len(p.Window.Messages) < len(p.System)+1 {
		return nil
	}
	history := p.Window.Tokens - p.Fixed + p.view.tokens + p.pinnedTokens
	if history < 0 || p.systemTokens+p.stateTokens+p.ToolTokens+p.pinnedTokens != p.Fixed {
		return nil // never persist a fabricated residual
	}
	source := "configured"
	if defaultContext {
		source = "default"
	}
	return &ContextBudget{
		Version: 1, ContextLimit: p.Budget.Context, LimitSource: source,
		OutputReserve: p.Budget.Output, EffectiveMargin: p.Budget.Margin, UsableLimit: p.UsableInput,
		WindowStartSeq: floor, ShakeBeforeSeq: shakeBeforeSeq,
		System: p.systemTokens, State: p.stateTokens, Tools: p.ToolTokens, History: history,
	}
}

// receipt describes the projection sent as request id: the digests of the system messages and the
// visible State message the window carries, and the digest of the offered tools. Nil without an id.
func (p candidateProjection) receipt(id string) *PromptProjection {
	n := len(p.System) + 1
	if id == "" || len(p.Window.Messages) < n {
		return nil
	}
	digests := make([]string, n)
	for i, msg := range p.Window.Messages[:n] {
		digests[i] = digestOf([]byte(msg.Content))
	}
	return &PromptProjection{
		RequestID:     id,
		Mode:          p.Mode,
		ReceiptNotes:  p.ReceiptNotes,
		FloorRelaxed:  p.FloorRelaxed,
		PrefixDigests: digests,
		ToolsDigest:   toolSpecsDigest(p.Tools),
		Overflow:      p.overflowReceipt(),
	}
}

func projectLayers(layers []SystemLayer, mode ProjectionMode) []SystemLayer {
	if len(layers) == 0 {
		return nil
	}
	out := make([]SystemLayer, len(layers))
	for i, layer := range layers {
		out[i] = layer
		if mode == ModeCompact && strings.TrimSpace(layer.CompactText) != "" {
			out[i].Text = layer.CompactText
		}
	}
	return out
}

// buildSystemMessages is the request's fixed system prefix: the default prompt, then each labelled
// layer in order (the global instructions, the project instructions, the skills prompt), then the
// agent's instructions. Instructions never replace or precede the default prompt, and every layer is
// a message of its own so the model can attribute it to its source.
func buildSystemMessages(systemPrompt string, layers []SystemLayer, instructions string) []protocol.Message {
	system := []protocol.Message{{Role: "system", Content: systemPrompt}}
	for _, layer := range layers {
		if strings.TrimSpace(layer.Text) == "" {
			continue
		}
		system = append(system, protocol.Message{Role: "system", Content: layer.Text})
	}
	if strings.TrimSpace(instructions) != "" {
		system = append(system, protocol.Message{Role: "system", Content: instructions})
	}
	return system
}

// A step freezes the ordered tool grant, system layers and retired inputs.
// State, gate feedback, transcript and Echo can all change within the step.
// Never memoize a candidate's admission, selected mode or window here.
type stepPrefix struct {
	full, compact                 pricedSystem
	verbatim, folded, abbreviated pricedTools
	included                      []StepTool
	pinned                        int
}

type pricedSystem struct {
	layers   []SystemLayer
	messages []protocol.Message
	tokens   int
}

type pricedTools struct {
	specs  []protocol.ToolSpec
	tokens int
}

func (c canonicalStepInput) stepPrefix() *stepPrefix {
	if c.prefix != nil {
		return c.prefix
	}
	system := func(mode ProjectionMode) pricedSystem {
		layers := projectLayers(c.Layers, mode)
		messages := buildSystemMessages(c.SystemPrompt, layers, c.Instructions)
		return pricedSystem{layers, messages, window.MessageTokens(messages)}
	}
	full := system(ModeFull)
	p := &stepPrefix{full: full, compact: full, included: c.IncludedTools, pinned: window.MessageTokens(c.retiredSteers)}
	for _, layer := range c.Layers {
		if strings.TrimSpace(layer.CompactText) != "" && layer.CompactText != layer.Text {
			p.compact = system(ModeCompact)
			break
		}
	}
	return p
}

// presentStepTools has three distinct presentations. Only read-only external
// tools can differ between the two non-profile variants.
func (p *stepPrefix) tools(pref string, mode ProjectionMode) pricedTools {
	slot := &p.verbatim
	if pref == config.ProfileCompact {
		slot = &p.abbreviated
	} else if mode == ModeCompact {
		slot = &p.folded
		if slot.specs == nil && !slices.ContainsFunc(p.included, func(entry StepTool) bool {
			return isExternalStepTool(entry.Source, entry.Spec.Name) && entry.presentationSpec().Permission == "read"
		}) {
			*slot = p.tools(pref, ModeFull)
		}
	}
	if slot.specs == nil {
		slot.specs = presentStepTools(p.included, pref, mode)
		slot.tokens = window.Estimate(slot.specs)
	}
	return *slot
}

// Small windows whose ordinary compact presentation fails static admission
// fall back to the safety-preserving compact descriptions (ADR-0024 F-06).
func (p *stepPrefix) compactTools(pref string, state, available int) pricedTools {
	tools := p.tools(pref, ModeCompact)
	if pref != config.ProfileCompact && available < p.compact.tokens+state+p.pinned+tools.tokens {
		return p.tools(config.ProfileCompact, ModeCompact)
	}
	return tools
}

func formatCausalEvidenceSummary(ref CausalEvidenceRef) string {
	parts := []string{fmt.Sprintf("seq=%d", ref.AnsweredSeq)}
	if ref.ToolName != "" {
		parts = append(parts, "tool="+ref.ToolName)
	}
	if ref.ExecutionID != "" {
		parts = append(parts, "exec="+ref.ExecutionID)
	}
	parts = append(parts, "evidence="+string(ref.MutationEvidence))
	if ref.ToolCallID != "" {
		parts = append(parts, "call="+ref.ToolCallID)
	}
	if ref.ParentToolCallID != "" {
		parts = append(parts, "parent="+ref.ParentToolCallID)
	}
	return strings.Join(parts, " ")
}

// latestAtomicStepSeq returns the first seq of the newest group in transcript that records a model
// step (an assistant group) or a completion-gate refusal, skipping rows the runtime appends without a
// model action (Resume, turn-progress, job and similar notices); -1 when there is none.
func latestAtomicStepSeq(transcript []window.Entry) int64 {
	for i := len(transcript) - 1; i >= 0; i-- {
		m := transcript[i].Msg
		if m.Role == "assistant" || (m.Role == "user" && m.Origin == protocol.OriginCompletionBlocked) {
			return transcript[i].Seq
		}
	}
	return -1
}

// latestStepGuaranteed reports whether a relaxed window that keeps every message from floorSeq on
// necessarily contains the latest atomic step. When it does not (for example a single oversized tool
// result followed by a Resume row), the notices must not claim that step is preserved (ADR-0024 R3-04).
func latestStepGuaranteed(floorSeq, latestStepSeq int64) bool {
	return latestStepSeq < 0 || latestStepSeq >= floorSeq
}

func appendFloorRelaxationNotice(stateText string, repair repairContext, strictMinReqSeq, floorSeq, latestStepSeq int64) string {
	origAnchor := repair.OriginalMinRequiredSeq
	if origAnchor < 0 {
		origAnchor = strictMinReqSeq
	}
	preserved := fmt.Sprintf("Active completion-gate feedback (seq %d) and the latest atomic step are preserved in the message window. ", repair.BlockSeq)
	if !latestStepGuaranteed(floorSeq, latestStepSeq) {
		preserved = fmt.Sprintf(
			"Active completion-gate feedback (seq %d) is preserved in the message window; only messages from seq %d onward are guaranteed, so the latest atomic step (seq %d) may have been omitted. ",
			repair.BlockSeq, floorSeq, latestStepSeq)
	}
	notice := fmt.Sprintf(
		"[Context Window Notice — Floor Relaxation]\n"+
			"Required repair history starting at seq %d (original anchor seq %d) exceeds the largest available model window, so earlier messages prior to the transmitted window have been omitted. "+
			"%s"+
			"Before modifying code or proposing completion, re-inspect current workspace state (for example via read_file, search_text, or git status/git diff) rather than relying on omitted earlier steps.",
		strictMinReqSeq, origAnchor, preserved,
	)
	if strings.TrimSpace(stateText) == "" {
		return notice
	}
	return stateText + "\n\n" + notice
}

func appendPinnedGateAndRelaxationNotice(stateText string, repair repairContext, strictMinReqSeq int64, formattedGateFeedback string, floorSeq, latestStepSeq int64) string {
	origAnchor := repair.OriginalMinRequiredSeq
	if origAnchor < 0 {
		origAnchor = strictMinReqSeq
	}
	var b strings.Builder
	if strings.TrimSpace(stateText) != "" {
		b.WriteString(stateText)
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "[Pinned Completion-Gate State — seq %d (refusal #%d, stage: %s)]\n",
		repair.BlockSeq, max(1, repair.BlockCount), repair.Stage)
	if strings.TrimSpace(formattedGateFeedback) != "" {
		b.WriteString(formattedGateFeedback)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "Causal repair ledger: originalAnchorSeq=%d, strictFloorSeq=%d, postGateProven=%d, postGateUnknown=%d",
		origAnchor, strictMinReqSeq, repair.PostBlockProvenCount, repair.PostBlockUnknownCount)
	if repair.HasOriginalEvidence {
		fmt.Fprintf(&b, "; originalEvidence=[%s]", formatCausalEvidenceSummary(repair.OriginalEvidence))
	}
	if repair.CausalProgressLen > 0 {
		b.WriteString("; recentPostGateMutations=[")
		for i := 0; i < repair.CausalProgressLen; i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(formatCausalEvidenceSummary(repair.CausalProgress[i]))
		}
		b.WriteByte(']')
	}
	b.WriteString("\n\n")
	preserved := fmt.Sprintf("active gate feedback (seq %d) and causal repair progress are pinned above, and the latest atomic step is preserved. ", repair.BlockSeq)
	if !latestStepGuaranteed(floorSeq, latestStepSeq) {
		preserved = fmt.Sprintf(
			"active gate feedback (seq %d) and causal repair progress are pinned above. Only messages from seq %d onward are guaranteed to be in the window, so the latest atomic step (seq %d) may have been omitted; if it changed or may have changed the workspace, its recorded evidence is in the causal repair ledger above. ",
			repair.BlockSeq, floorSeq, latestStepSeq)
	}
	fmt.Fprintf(&b,
		"[Context Window Notice — Floor Relaxation]\n"+
			"Transcript messages from seq %d through gate refusal seq %d and older post-gate steps prior to the transmitted rolling suffix have been omitted to fit the largest available model window; "+
			"%s"+
			"Before modifying code or proposing completion, re-inspect current workspace state (for example via read_file, search_text, or git status/git diff) rather than assuming omitted steps.",
		origAnchor, repair.BlockSeq, preserved,
	)
	return b.String()
}

func sliceTranscriptAfterSeq(transcript []window.Entry, groups [][]window.Entry, afterSeq int64) ([]window.Entry, int) {
	cutGroups := 0
	cutEntries := 0
	for _, g := range groups {
		if g[len(g)-1].Last() <= afterSeq {
			cutGroups++
			cutEntries += len(g)
			continue
		}
		break
	}
	return transcript[cutEntries:], cutGroups
}

// projectCandidateForSend runs strict projectCandidate first; only when allowFloorRelaxation is true
// (after all larger candidates were exhausted) and strict MinRequiredSeq overflowed does it evaluate
// monotonic 3-stage controlled Floor Relaxation on the largest available candidate (ADR-0024 §7, F-03, R2-02):
//   - Stage R1: retain [BlockSeq .. LastSeq] verbatim in Messages (no GateFeedback duplication in State);
//   - Stage R2: pin Gate State + Causal Ledger in State and project Seq > BlockSeq from PostBlockCausalFloorSeq;
//   - Stage R3: pin Gate State + Causal Ledger in State and roll Seq > BlockSeq to fit the newest atomic group.
func projectCandidateForSend(
	r *run,
	cand Candidate,
	m Model,
	opts Options,
	canonical canonicalStepInput,
	transcript []window.Entry,
	repair repairContext,
	minRequiredSeq int64,
	turnProgressSeq int64,
	allowFloorRelaxation bool,
) (candidateProjection, Decision, error) {
	// A pinned refusal can satisfy turn progress, never an unread input.
	unseen := int64(-1)
	if r != nil {
		unseen = r.unseenInput()
	}
	progress := minPositiveSeq(turnProgressSeq, unseen)
	minRequiredSeq = minPositiveSeq(minRequiredSeq, progress)
	proj, prefixDec, err := projectCandidate(r, cand, m, opts, canonical, transcript, repair, minRequiredSeq)
	if err == nil || !allowFloorRelaxation || !repair.Active || minRequiredSeq < 0 || !errors.Is(err, window.ErrOverflow) {
		return proj, prefixDec, err
	}
	txGroups, gerr := window.Groups(transcript)
	if gerr != nil {
		return candidateProjection{}, Decision{}, gerr
	}
	if len(txGroups) == 0 {
		return candidateProjection{}, Decision{}, err
	}
	newestGroupFirstSeq := txGroups[len(txGroups)-1][0].Seq
	newestRequiredSeq := minPositiveSeq(progress, newestGroupFirstSeq)
	if newestRequiredSeq < 0 {
		return candidateProjection{}, Decision{}, err
	}
	canonical.relaxed = true

	finalizeRelaxed := func(relProj candidateProjection, relPrefixDec Decision, relaxedFloorSeq int64, gatePinned bool) (candidateProjection, Decision, error) {
		if relProj.Window.FirstSeq <= minRequiredSeq {
			return relProj, relPrefixDec, nil
		}
		floorDec := WindowFloorRelaxedDecision(
			cand.Ref,
			cand.Context,
			relProj.UsableInput,
			relProj.Fixed,
			minRequiredSeq,
			repair.OriginalMinRequiredSeq,
			repair.PostBlockCausalFloorSeq,
			relaxedFloorSeq,
			repair.BlockSeq,
			newestGroupFirstSeq,
			relProj.Window.FirstSeq,
			relProj.Window.Tokens,
			gatePinned,
		)
		relProj.OriginalMinRequiredSeq = minRequiredSeq
		relProj.FloorRelaxed = true
		relProj.FloorRelaxedReason = FloorRelaxReasonMaxCandidateOverflow
		relProj.FloorRelaxedDecision = &floorDec
		return relProj, relPrefixDec, nil
	}

	// Stage R1: keep [BlockSeq .. LastSeq] intact in Messages when BlockSeq is still present in transcript.
	if len(transcript) > 0 && transcript[0].Seq <= repair.BlockSeq {
		floorR1 := minPositiveSeq(repair.BlockSeq, newestRequiredSeq)
		r1Canonical := canonical
		r1Canonical.State = protocol.Message{
			Role:    canonical.State.Role,
			Origin:  canonical.State.Origin,
			Content: appendFloorRelaxationNotice(canonical.State.Content, repair, minRequiredSeq, floorR1, latestAtomicStepSeq(transcript)),
		}
		r1Canonical.current.Text = appendFloorRelaxationNotice(canonical.current.Text, repair, minRequiredSeq, floorR1, latestAtomicStepSeq(transcript))
		r1Repair := repair
		r1Repair.MinRequiredSeq = floorR1
		r1Repair.PinGateInState = false
		if r1Proj, r1PrefixDec, r1Err := projectCandidate(r, cand, m, opts, r1Canonical, transcript, r1Repair, floorR1); r1Err == nil {
			return finalizeRelaxed(r1Proj, r1PrefixDec, floorR1, false)
		}
	}

	// Stages R2 & R3: [BlockSeq .. LastSeq] overflowed (or BlockSeq was trimmed past maxContext).
	// Pin Gate State + Causal Repair Ledger in State and project strictly over Seq > BlockSeq so
	// OriginCompletionBlocked never appears in both State and Messages.
	afterBlock, preSlicedGroups := sliceTranscriptAfterSeq(transcript, txGroups, repair.BlockSeq)
	if len(afterBlock) == 0 {
		return candidateProjection{}, Decision{}, err
	}
	if turnProgressSeq == repair.BlockSeq {
		// State now carries the refusal. Keep its entire remaining suffix
		// without requiring the same refusal a second time in Messages.
		newestRequiredSeq = minPositiveSeq(afterBlock[0].Seq, unseen)
	}

	// Stage R2: drop older post-block MutationNone read/chat bodies while keeping all post-block
	// Proven/Unknown causal groups [PostBlockCausalFloorSeq .. LastSeq] when they fit.
	if repair.PostBlockCausalFloorSeq > repair.BlockSeq && afterBlock[0].Seq <= repair.PostBlockCausalFloorSeq {
		floorR2 := minPositiveSeq(repair.PostBlockCausalFloorSeq, newestRequiredSeq)
		r2Repair := repair
		r2Repair.MinRequiredSeq = floorR2
		r2Repair.PinGateInState = true
		if r2Proj, r2PrefixDec, r2Err := projectCandidate(r, cand, m, opts, canonical, afterBlock, r2Repair, floorR2); r2Err == nil {
			r2Proj.Window.Dropped += preSlicedGroups
			return finalizeRelaxed(r2Proj, r2PrefixDec, floorR2, true)
		}
	}

	// Stage R3: post-block causal groups themselves exceed the largest available window; greedily
	// roll Seq > BlockSeq to retain the maximum suffix containing newestRequiredSeq while keeping
	// Gate State + Causal Progress Ledger pinned in State.
	floorR3 := newestRequiredSeq
	r3Repair := repair
	r3Repair.MinRequiredSeq = floorR3
	r3Repair.PinGateInState = true
	r3Proj, r3PrefixDec, r3Err := projectCandidate(r, cand, m, opts, canonical, afterBlock, r3Repair, floorR3)
	if r3Err != nil {
		return candidateProjection{}, Decision{}, r3Err
	}
	r3Proj.Window.Dropped += preSlicedGroups
	return finalizeRelaxed(r3Proj, r3PrefixDec, floorR3, true)
}

// projectCandidate projects one step for one candidate model without changing the run or canonical
// (ADR-0024 §4.3). It fails with ErrOverflow only when neither expression of the Task State fits: the
// block the run started with beside the rows that amend it, which keeps the sent prefix, or else the
// current block alone. A held window start that is past those rows chooses the current block, unless only
// the other one fits: then the start yields to the rows.
func projectCandidate(
	r *run,
	cand Candidate,
	m Model,
	opts Options,
	canonical canonicalStepInput,
	transcript []window.Entry,
	repair repairContext,
	minRequiredSeq int64,
) (candidateProjection, Decision, error) {
	opts.Compaction = opts.Compaction.ForPromptCache(m.ProviderPkg, m.CacheTTL)
	if canonical.pending != nil {
		// A notice may have advanced the tail since the last preview.
		canonical.epochSeq = nextTranscriptSeq(transcript) + 1
	}
	// Both heads must keep the real group, even if re-anchoring drops the update.
	if canonical.pending != nil || canonical.turn {
		minRequiredSeq = minPositiveSeq(minRequiredSeq, newestGroupSeq(transcript))
	}
	if r != nil && len(transcript) > 0 {
		if shake := r.ts.ShakeBeforeSeq; shake > 0 {
			floor := r.maintenanceFloor(transcript, repair, minPositiveSeq(minRequiredSeq, canonical.epochSeq-1))
			transcript, _ = window.Shake(transcript, min(shake, floor))
		}
	}
	transcript = r.echoTokensFor(transcript, cand.Ref)
	// Even a steer must not displace the metadata of a live image result.
	// A smaller route may drop the pixels, not the exchange that carried them.
	for i := len(transcript) - 1; i >= 0 && transcript[i].Msg.Role != "assistant"; i-- {
		if transcript[i].Msg.Role == "tool" && len(transcript[i].Msg.Images) != 0 {
			minRequiredSeq = minPositiveSeq(minRequiredSeq, unreadSeq(transcript))
			break
		}
	}
	if !m.acceptsImages() {
		transcript = withoutToolImages(transcript)
	}
	// A handoff supplements the request, never the pending state update.
	if r != nil {
		if text := handoffText(r.ts, opts); text != "" {
			with := canonical
			with.State.Content += text
			if with.epochSeq != 0 || with.currentOnly {
				with.current.Text += text
			}
			p, d, err := projectEpoch(r, cand, m, opts, with, transcript, repair, minRequiredSeq)
			if err == nil && p.Window.FirstSeq <= unreadSeq(transcript) {
				p.handoff = true
				return p, d, nil
			}
		}
	}
	proj, dec, err := projectEpoch(r, cand, m, opts, canonical, transcript, repair, minRequiredSeq)
	if m.acceptsImages() && errors.Is(err, window.ErrOverflow) {
		// A 413 retry or a smaller allocation can still carry the complete
		// tool exchange without the optional pixels. Never drop user images.
		if slices.ContainsFunc(transcript, func(e window.Entry) bool { return e.Msg.Role == "tool" && len(e.Msg.Images) > 0 }) {
			return projectEpoch(r, cand, m, opts, canonical, withoutToolImages(transcript), repair, minRequiredSeq)
		}
	}
	return proj, dec, err
}

func projectEpoch(r *run, cand Candidate, m Model, opts Options, canonical canonicalStepInput, transcript []window.Entry, repair repairContext, minRequiredSeq int64) (candidateProjection, Decision, error) {
	current := func() (candidateProjection, Decision, error) {
		p, d, err := projectWithEcho(r, cand, m, opts, epochFallback(canonical), retireDeltas(transcript), repair, minRequiredSeq)
		p.reanchor = true
		return p, d, err
	}
	if canonical.currentOnly {
		return current()
	}
	proj, prefixDec, err := projectWithEcho(r, cand, m, opts, canonical, transcript, repair, minRequiredSeq)
	if canonical.epochSeq == 0 {
		// The text may already match even though the route and pinned version
		// changed. Record the new floor without solving the same window twice.
		proj.reanchor = err == nil && r != nil && r.epoch != nil && r.preferNewHead(m, opts, proj.UsableInput, canonical.pending)
		return proj, prefixDec, err
	}
	if err != nil && !errors.Is(err, window.ErrOverflow) {
		return proj, prefixDec, err
	}
	if err == nil && canonical.keepsEpoch(proj.Window) {
		if r == nil || r.epoch == nil || !r.preferNewHead(m, opts, proj.UsableInput, canonical.pending) {
			return proj, prefixDec, nil
		}
		// Cache economics cannot turn a valid, complete request into an overflow.
		if fresh, dec, failure := current(); !errors.Is(failure, window.ErrOverflow) {
			return fresh, dec, failure
		}
		return proj, prefixDec, nil
	}
	held := err == nil && proj.Window.Held != nil && proj.Window.Held.Start > 0
	proj, prefixDec, err = current()
	if held && errors.Is(err, window.ErrOverflow) {
		canonical.pinEpoch = true
		return projectWithEcho(r, cand, m, opts, canonical, transcript, repair, minRequiredSeq)
	}
	return proj, prefixDec, err
}

// projectWithEcho projects transcript with the prefix-bound echoes the request can carry: those whose own
// request had the same prefix, so a window that starts where that one did. The provider takes a request
// without them, so they count toward that window only and never decide which rows another one holds.
func projectWithEcho(
	r *run,
	cand Candidate,
	m Model,
	opts Options,
	canonical canonicalStepInput,
	transcript []window.Entry,
	repair repairContext,
	minRequiredSeq int64,
) (candidateProjection, Decision, error) {
	transcript, tail := canonical.previewRows(transcript)
	// Echo trials change only row costs. Price the two candidate prefixes once,
	// but decide between them again on every trial, including the bare one.
	prefix := canonical.stepPrefix()
	toolPref := effectiveVariant(m.Presentation.ToolDescriptions, opts.Presentation.ToolDescriptions)
	outBudget := OutputBudget(opts.MaxTokens, cand)
	guard := GuardTokens(cand.Context, m.ProviderPkg, len(canonical.IncludedTools))
	prices := candidatePrices{
		full:    candidatePrefix{system: prefix.full, state: canonical.State, tools: prefix.tools(toolPref, ModeFull)},
		compact: candidatePrefix{system: prefix.compact, state: canonical.State},
		pinned:  prefix.pinned, toolPref: toolPref, guard: guard, output: outBudget,
	}
	full, compact := &prices.full, &prices.compact
	if repair.PinGateInState {
		strictMin := repair.OriginalMinRequiredSeq
		if strictMin < 0 {
			strictMin = minRequiredSeq
		}
		latestStep := latestAtomicStepSeq(transcript)
		pin := func(p *candidatePrefix, mode ProjectionMode) {
			gate := presentFeedback(repair.GateFeedback, effectiveFeedbackVariant(m, opts.Presentation, mode))
			// A hook may put its entire correction in a fenced diagnostic.
			// The header and ledger alone cannot replace that correction.
			p.lostFeedback = strings.TrimSpace(gate) == "" && strings.TrimSpace(repair.GateFeedback) != ""
			p.state.Content = appendPinnedGateAndRelaxationNotice(canonical.State.Content, repair, strictMin, gate, minRequiredSeq, latestStep)
		}
		pin(full, ModeFull)
		pin(compact, ModeCompact)
	}
	full.stateTokens = window.Estimate(full.state)
	compact.stateTokens = full.stateTokens
	if repair.PinGateInState && compact.state.Content != full.state.Content {
		compact.stateTokens = window.Estimate(compact.state)
	}
	compact.tools = prefix.compactTools(toolPref, compact.stateTokens, cand.Context-guard-outBudget)
	groups, err := window.Groups(transcript)
	if err != nil {
		return candidateProjection{}, Decision{}, err
	}
	project := func(rows []window.Entry) (candidateProjection, Decision, error) {
		// clearEcho clones only to change EchoTokens. Rebind the validated
		// group boundaries to that trial's rows; never reuse its costs.
		if len(rows) > 0 && &groups[0][0] != &rows[0] {
			start := 0
			for i, g := range groups {
				groups[i] = rows[start : start+len(g)]
				start += len(g)
			}
		}
		p, decision, err := prices.projectRows(r, cand, m, opts, canonical, rows, groups, repair, minRequiredSeq)
		p.tail = tail
		return p, decision, err
	}
	for _, first := range r.boundEchoStarts(transcript) {
		kept, _ := clearEcho(transcript, func(seq int64) bool {
			start, bound := r.boundEcho(seq)
			return bound && start != first
		})
		// Each pass clears the echo of at least one row, so this ends.
		for {
			proj, prefixDec, err := project(kept)
			if err != nil && !errors.Is(err, window.ErrOverflow) {
				return proj, prefixDec, err
			}
			if err != nil || proj.Window.FirstSeq != first || !canonical.keepsEpoch(proj.Window) {
				break
			}
			rest, cleared := clearEcho(kept, func(seq int64) bool { return slices.Contains(proj.StaleEcho, seq) })
			if !cleared {
				return proj, prefixDec, nil
			}
			kept = rest
		}
	}
	bare, _ := clearEcho(transcript, func(seq int64) bool {
		_, bound := r.boundEcho(seq)
		return bound
	})
	return project(bare)
}

type candidatePrefix struct {
	system       pricedSystem
	state        protocol.Message
	stateTokens  int
	tools        pricedTools
	lostFeedback bool
}

type candidatePrices struct {
	full, compact         candidatePrefix
	pinned, guard, output int
	toolPref              string
}

// projectRows completes ADR-0024 §4.3 with the Echo actually charged to these rows.
func (prices *candidatePrices) projectRows(
	r *run,
	cand Candidate,
	m Model,
	opts Options,
	canonical canonicalStepInput,
	transcript []window.Entry,
	txGroups [][]window.Entry,
	repair repairContext,
	minRequiredSeq int64,
) (candidateProjection, Decision, error) {
	full, compact := &prices.full, &prices.compact
	guard, outBudget := prices.guard, prices.output
	fullFixed := full.system.tokens + full.stateTokens + full.tools.tokens + prices.pinned
	compactFixed := compact.system.tokens + compact.stateTokens + compact.tools.tokens + prices.pinned

	var cal window.Calibration
	var aperture int
	if r != nil {
		cal = r.calibration[cand.Ref]
		aperture = workingAperture(r.ts.WorkingTokens, cand.Context, m.ProviderPkg, len(canonical.IncludedTools), cal)
	}
	poolBeforeSlack := cal.Limit(cand.Context - outBudget - guard)

	// An old note receipt can require a different Task State expression,
	// never extra working capacity. Price only actual progress and unread rows.
	unread := unreadSeq(transcript)
	elasticFloor := minPositiveSeq(minRequiredSeq, unread)
	if canonical.pinEpoch {
		minRequiredSeq = minPositiveSeq(minRequiredSeq, canonical.epochSeq-1)
	}
	requiredRepairTokens := 0
	if repair.Active && repair.MinRequiredSeq >= 0 {
		requiredRepairTokens = suffixTokens(txGroups, repair.MinRequiredSeq)
		if len(txGroups) > 0 && txGroups[0][0].Seq > repair.MinRequiredSeq {
			requiredRepairTokens = max(requiredRepairTokens, cand.Context+1)
		}
	}
	priceFrom := minRequiredSeq
	if aperture > 0 {
		priceFrom = minPositiveSeq(priceFrom, unread)
	}
	requiredTranscript := 0
	if priceFrom >= 0 {
		if priceFrom == repair.MinRequiredSeq && repair.Active {
			requiredTranscript = requiredRepairTokens
		} else {
			requiredTranscript = suffixTokens(txGroups, priceFrom)
		}
		if len(txGroups) > 0 && txGroups[0][0].Seq > priceFrom {
			requiredTranscript = max(requiredTranscript, cand.Context+1)
		}
	} else if len(txGroups) > 0 {
		requiredTranscript = window.GroupTokens(txGroups[len(txGroups)-1])
	}

	// Step 3: BaseGateSlack for both modes.
	baseSlackFull := BaseGateSlack(m, opts.Presentation, ModeFull)
	baseSlackCompact := BaseGateSlack(m, opts.Presentation, ModeCompact)

	// Step 4: EffectiveGateSlack for both modes.
	effSlackFull := EffectiveGateSlack(poolBeforeSlack, fullFixed, baseSlackFull, requiredRepairTokens, repair)
	effSlackCompact := EffectiveGateSlack(poolBeforeSlack, compactFixed, baseSlackCompact, requiredRepairTokens, repair)

	// Step 5: Final Margin and UsableInput for both modes (incorporating per-candidate CapacityRetry cap).
	baseMargin := cand.Context - outBudget - poolBeforeSlack
	marginFull := baseMargin + effSlackFull
	marginCompact := baseMargin + effSlackCompact
	if r != nil {
		if limit, ok := r.transcriptCap[cand.Ref]; ok {
			marginFull = max(marginFull, cand.Context-outBudget-fullFixed-limit)
			marginCompact = max(marginCompact, cand.Context-outBudget-compactFixed-limit)
		}
	}
	usableFull := cand.Context - outBudget - marginFull
	usableCompact := cand.Context - outBudget - marginCompact
	if aperture > 0 {
		necessary := requiredTranscript
		if elasticFloor != priceFrom {
			necessary = suffixTokens(txGroups, elasticFloor)
		}
		usableFull = usableInput(usableFull, fullFixed, aperture, necessary)
		usableCompact = usableInput(usableCompact, compactFixed, aperture, necessary)
		marginFull = cand.Context - outBudget - usableFull
		marginCompact = cand.Context - outBudget - usableCompact
	}

	// Step 6: Stateless binary mode selection.
	mode, reason, prefixDec := WindowPrefixDecision(cand.Ref, prices.toolPref, usableFull, usableCompact, fullFixed, compactFixed, requiredTranscript)

	// Step 7: Build window and echo strictly from the selected mode's projection, enforcing minRequiredSeq.
	sent := full
	candFixed := fullFixed
	baseSlack := baseSlackFull
	effSlack := effSlackFull
	usableInput := usableFull
	selectedMargin := marginFull
	if mode == ModeCompact {
		sent = compact
		candFixed = compactFixed
		baseSlack = baseSlackCompact
		effSlack = effSlackCompact
		usableInput = usableCompact
		selectedMargin = marginCompact
	}
	if sent.lostFeedback {
		return candidateProjection{}, Decision{}, fmt.Errorf("%w: %s projection omitted the gate correction at seq %d", window.ErrOverflow, mode, repair.BlockSeq)
	}

	candBudget := window.Budget{Context: cand.Context, Output: outBudget, Margin: selectedMargin}
	candIn := window.Input{
		System:     sent.system.messages,
		State:      sent.state,
		Pinned:     canonical.retiredSteers,
		Transcript: transcript,
		ToolTokens: sent.tools.tokens,
	}
	if !canonical.relaxed {
		// Required rows older than the held start move it back. A cut also keeps the rows no model has
		// read and those the Task State needs beside it.
		start := r.heldStart(cand.Ref, sent.tools.specs, sent.system.messages)
		if start >= 0 {
			start = minPositiveSeq(start, minRequiredSeq)
		}
		candIn.Hold = &window.Hold{
			Start: start,
			Floor: minPositiveSeq(unread, minPositiveSeq(minRequiredSeq, canonical.epochSeq-1)),
		}
	}
	built, err := window.BuildGrouped(candIn, candBudget, txGroups, candFixed)
	if err != nil {
		return candidateProjection{}, Decision{}, err
	}
	built, action, err := r.projectMaintenance(candIn, candBudget, built, txGroups, repair, cand.Ref, opts, canonical.omitView)
	if err != nil {
		return candidateProjection{}, Decision{}, err
	}
	var echo []protocol.Echo
	var staleEcho []int64
	var view runView
	if r != nil {
		if canonical.omitView {
			view = runView{first: built.FirstSeq, answered: true, tip: r.notices.TerminalID}
		} else {
			view = r.view.forWindow(built)
			if view.historyTokens != 0 && action.overflow == nil {
				view = view.withoutHistory()
			}
			if canonical.omitLight {
				view = view.withoutLight()
			}
		}
		echo, staleEcho = r.requestEchoFrom(transcript, built, sent.tools.specs, cand.Ref, view)
	}
	if minRequiredSeq >= 0 && (built.FirstSeq < 0 || built.FirstSeq > minRequiredSeq) {
		return candidateProjection{}, Decision{}, fmt.Errorf(
			"%w: required context floor seq %d evicted (window firstSeq=%d)",
			window.ErrOverflow, minRequiredSeq, built.FirstSeq,
		)
	}
	if len(candIn.Pinned) > 0 {
		// This receipt must precede truncatable state items. The actual physical
		// suffix can shrink on a retry; its start is not the retired boundary.
		canonical.StateRefs = append([]string{fmt.Sprintf("v:steer:%d", r.ts.WindowStartSeq)}, canonical.StateRefs...)
	}
	return candidateProjection{
		Mode:               mode,
		Reason:             reason,
		ReceiptNotes:       canonical.receiptNotes,
		StateRefs:          canonical.StateRefs,
		SentLayers:         sent.system.layers,
		System:             sent.system.messages,
		Tools:              sent.tools.specs,
		ToolTokens:         sent.tools.tokens,
		systemTokens:       sent.system.tokens,
		stateTokens:        sent.stateTokens,
		pinnedTokens:       prices.pinned,
		FullFixed:          fullFixed,
		CompactFixed:       compactFixed,
		Fixed:              candFixed,
		GuardTokens:        guard,
		BaseGateSlack:      baseSlack,
		EffectiveGateSlack: effSlack,
		UsableFull:         usableFull,
		UsableCompact:      usableCompact,
		UsableInput:        usableInput,
		aperture:           aperture,
		MinRequiredSeq:     minRequiredSeq,
		Budget:             candBudget,
		Window:             built,
		Echo:               echo,
		maintenance:        action,
		StaleEcho:          staleEcho,
		view:               view,
	}, prefixDec, nil
}

// candidatesByStaticPrefix computes the step's ordered candidate list using each candidate's static
// minimal ModeCompact prefix and GuardTokens, leaving dynamic window checks to projectCandidate. The
// prefix is that of the smaller block projectCandidate may send.
func (l *Loop) candidatesByStaticPrefix(opts Options, canonical canonicalStepInput) ([]Candidate, Decision) {
	refs := append([]config.ModelRef{opts.Session}, opts.Failover...)
	models := map[config.ModelRef]Candidate{}
	compactFixed := map[config.ModelRef]int{}
	guards := map[config.ModelRef]int{}
	prefix := canonical.stepPrefix()
	state := window.Estimate(canonical.State)
	if canonical.epochSeq > 0 {
		state = min(state, window.Estimate(epochFallback(canonical).State))
	}
	for _, ref := range refs {
		m, ok := l.Models[ref]
		if !ok || canonical.needsImage && !m.acceptsImages() {
			continue
		}
		cand := Candidate{Ref: ref, Context: m.Context, Output: m.Output, ToolCalling: m.ToolCalling}
		models[ref] = cand
		guard := GuardTokens(m.Context, m.ProviderPkg, len(canonical.IncludedTools))
		outBudget := OutputBudget(opts.MaxTokens, cand)
		toolPref := effectiveVariant(m.Presentation.ToolDescriptions, opts.Presentation.ToolDescriptions)
		tools := prefix.compactTools(toolPref, state, cand.Context-guard-outBudget)
		compactFixed[ref] = prefix.compact.tokens + state + prefix.pinned + tools.tokens
		guards[ref] = guard
	}
	var cooldownMs map[config.ModelRef]int64
	for _, ref := range refs {
		if delay := l.Health.RetryDelay(ref); delay > 0 {
			if cooldownMs == nil {
				cooldownMs = make(map[config.ModelRef]int64)
			}
			cooldownMs[ref] = ceilMs(delay)
		}
	}
	return candidatesWithPreference(opts.Session, opts.Failover, models, compactFixed, guards, opts.MaxTokens, l.Health.Unavailable(refs), cooldownMs, canonical.preferred)
}

// ResponseIdentityConflict checks both sources of upstream identity evidence for
// main and reviewer calls. A conflict disproves PreSend, even on an error path.
func ResponseIdentityConflict(response *protocol.ProviderResponse, callErr error) *protocol.ProviderError {
	diag := response.Meta.IdentityConflictDiagnostic()
	if diag == "" && callErr == nil {
		return nil
	}
	var pe *protocol.ProviderError
	if errors.As(callErr, &pe) && diag == "" {
		switch pe.Diagnostic {
		case protocol.DiagnosticConflictingResponseModel, protocol.DiagnosticConflictingResponseID:
			diag = pe.Diagnostic
		}
	}
	if diag == "" {
		return nil
	}
	observed := response.ObservedOutputTokensEstimate
	if observed == 0 && (response.Message.Content != "" || len(response.Message.ToolCalls) != 0) {
		observed = window.Estimate(response.Message)
	}
	if pe != nil && callErr == pe && !pe.PreSend && pe.Diagnostic == diag && pe.ObservedOutputTokensEstimate >= observed {
		return pe
	}
	conflict := &protocol.ProviderError{
		Class:                        protocol.ClassAvailability,
		Reason:                       protocol.ReasonMalformedResponse,
		Diagnostic:                   diag,
		ObservedOutputTokensEstimate: observed,
	}
	if pe != nil {
		if pe.Class != "" {
			conflict.Class = pe.Class
		}
		conflict.Status, conflict.RetryAfter = pe.Status, pe.RetryAfter
		conflict.ObservedOutputTokensEstimate = max(observed, pe.ObservedOutputTokensEstimate)
	}
	if callErr == nil {
		conflict.Err = fmt.Errorf("provider response identity conflict (%s)", diag)
	} else {
		conflict.Err = fmt.Errorf("provider response identity conflict (%s): %w", diag, callErr)
	}
	return conflict
}

// exitFor maps the class of the error that ended a step to the run's exit.
func exitFor(class protocol.ErrorClass, err error) ExitCause {
	switch class {
	case protocol.ClassCancelled:
		return ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err}
	case protocol.ClassAuth:
		return ExitCause{Status: StatusFailed, Kind: KindProviderAuth, Err: err}
	case protocol.ClassBadRequest:
		return ExitCause{Status: StatusFailed, Kind: KindProviderBadRequest, Err: err}
	case protocol.ClassCapacity:
		// Reached once the retry with a halved transcript (§5) was rejected or overflowed too and no
		// candidate with a larger context is left; a context reset or a larger model clears it.
		return ExitCause{Status: StatusFailed, Kind: KindProviderCapacity, Err: err}
	default:
		return ExitCause{Status: StatusInterrupted, Kind: KindProviderAvailability, Err: err}
	}
}

// send runs one step's request against the candidates until one answers (ADR-0024 §4.3, §4.7, §4.8).
// Each candidate attempt runs the stateless 7-step projectCandidate pipeline from canonical; TurnBoundary
// is dry-run on an in-memory clone with trailing non-user EchoTokens zeroed before committing OriginTurn;
// BeforeModelCall steer injections rebuild the projection and Echo before constructing ProviderRequest.
func (l *Loop) send(
	ctx context.Context,
	sessionID string,
	goal string,
	step int64,
	opts Options,
	taskStateVersion int64,
	cands []Candidate,
	r *run,
	canonical canonicalStepInput,
	groups int,
	usage *protocol.Usage,
	decisions *[]Decision,
) (attempt, *ExitCause) {
	retried := map[config.ModelRef]bool{}
	retriedEmpty := false // shared across all candidates and recovery attempts of this step
	attempts := 0
	// After the failover chain has ended once, the step is recovering: every failure goes to
	// recoverFrom. exhausted holds the candidates capacity rejected for good; they are not sent again.
	var down outage
	// A resumed retry owes a charge, but has no in-memory outage candidates.
	// Sweep local projections until one can dispatch, then resume recovery.
	recovering := false
	exhausted := map[int]bool{}
	pendingRetry := r.resumeRecovery
	r.resumeRecovery = false
	if pendingRetry {
		if err := ctx.Err(); err != nil {
			cause := exitFor(protocol.ClassCancelled, err)
			return attempt{}, &cause
		}
		deadline, _ := ctx.Deadline()
		now := time.Now()
		if stop := opts.Recovery.stopFor(0, 0, now, now, deadline, r.recoveryUsed); stop != "" {
			cause := exitFor(protocol.ClassAvailability, &RecoveryError{Stop: stop, Last: session.ErrRecoveryLimit})
			return attempt{}, &cause
		}
	}
	strictFloorOverflowed := map[int]bool{}
	unavailableForRelax := make([]bool, len(cands))
	floorRelaxedMode := false
	floorRelaxationAttempted := false

	tryEnterFloorRelaxation := func(failedIdx int) (int, bool) {
		if floorRelaxationAttempted {
			return -1, false
		}
		rep, repErr := r.deriveRepairContext(ctx, l.Store, sessionID)
		if repErr != nil || !rep.Active || rep.MinRequiredSeq < 0 {
			return -1, false
		}
		hasCandidateForRelax := false
		for k := range cands {
			if !unavailableForRelax[k] && strictFloorOverflowed[k] {
				hasCandidateForRelax = true
				break
			}
		}
		if !hasCandidateForRelax {
			return -1, false
		}
		floorRelaxationAttempted = true
		bestIdx := SelectMaxAvailableCandidate(cands, unavailableForRelax)
		if bestIdx < 0 {
			return -1, false
		}
		exhausted[bestIdx] = false
		if bestIdx != failedIdx {
			_, fbDec := FloorFallbackDecision(cands, failedIdx, unavailableForRelax)
			*decisions = append(*decisions, fbDec)
		}
		floorRelaxedMode = true
		recovering = false
		return bestIdx, true
	}

	// recoverFrom logs the failure of cands[failed] (failure is the provider.failover event of a sent
	// request, nil when nothing was sent), then waits and returns the candidate to send to next, or the
	// exit when the step stops recovering.
	recoverFrom := func(failed int, class protocol.ErrorClass, err error, failure map[string]any) (int, *ExitCause) {
		deadline, _ := ctx.Deadline()
		now := time.Now()
		readyIn := down.readyIn(len(cands), exhausted, now)
		for i, cand := range cands {
			if readyIn[i] >= 0 {
				readyIn[i] = max(readyIn[i], l.Health.RetryDelay(cand.Ref))
			}
		}
		backoff := opts.Recovery.backoff(down.retries+1, rand.Float64())
		next, wait, decision := RecoveryDecision(cands, failed, class, readyIn, backoff)
		if next < 0 && class == protocol.ClassCapacity {
			for k := range down.ready {
				unavailableForRelax[k] = true
			}
			if nextIdx, ok := tryEnterFloorRelaxation(failed); ok {
				if failure != nil {
					failure["nextModelRef"] = cands[nextIdx].Ref
					l.emit("provider.failover", sessionID, failure)
				}
				return nextIdx, nil
			}
			if failure != nil {
				l.emit("provider.failover", sessionID, failure)
			}
			cause := exitFor(class, fmt.Errorf("model %s: %w", cands[failed].Ref, err))
			return -1, &cause
		}
		stop := opts.Recovery.stopFor(next, wait, down.start, now, deadline, r.recoveryUsed)
		reason, status := failureDetail(err)
		if failure != nil {
			if stop == "" {
				failure["nextModelRef"] = cands[next].Ref
			}
			l.emit("provider.failover", sessionID, failure)
		}
		retry := map[string]any{
			"step": step, "modelRef": cands[failed].Ref, "class": class, "failure": reason, "status": status,
			"error": err.Error(), "failedRequests": down.failures, "retries": down.retries,
			"retryAfterMs": retryAfter(err).Milliseconds(), "delayMs": wait.Milliseconds(),
			"outageMs":     now.Sub(down.start).Milliseconds(),
			"recoveryUsed": r.recoveryUsed, "recoveryRemaining": max(0, opts.Recovery.retryLimit()-r.recoveryUsed),
		}
		if stop != "" {
			unavailableForRelax[failed] = true
			for k := range down.ready {
				unavailableForRelax[k] = true
			}
			if stop != RecoveryStopMaxRetries && stop != RecoveryStopLongWait {
				if nextIdx, ok := tryEnterFloorRelaxation(failed); ok {
					retry["stop"] = stop
					retry["floorFallbackModelRef"] = cands[nextIdx].Ref
					l.emit("provider.retry_stopped", sessionID, retry)
					return nextIdx, nil
				}
			}
			retry["stop"] = stop
			l.emit("provider.retry_stopped", sessionID, retry)
			cause := exitFor(protocol.ClassAvailability, &RecoveryError{
				Failures: down.failures, Retries: down.retries, Outage: now.Sub(down.start), Stop: stop, Wait: wait, Last: down.last,
			})
			return -1, &cause
		}
		*decisions = append(*decisions, decision)
		retry["retry"] = down.retries + 1
		retry["nextModelRef"] = cands[next].Ref
		l.emit("provider.retry", sessionID, retry)
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			cause := exitFor(protocol.ClassCancelled, ctx.Err())
			return -1, &cause
		case <-timer.C:
		}
		pendingRetry = true
		return next, nil
	}
	handleOverflow := func(idx int, cand Candidate, overErr error) (int, *ExitCause) {
		l.emit("window.overflow", sessionID, map[string]any{"step": step, "modelRef": cand.Ref, "error": overErr.Error()})
		exhausted[idx] = true
		if !floorRelaxedMode {
			if rep, repErr := r.deriveRepairContext(ctx, l.Store, sessionID); repErr == nil && rep.Active && rep.MinRequiredSeq >= 0 {
				strictFloorOverflowed[idx] = true
			}
		}
		if !recovering {
			class := protocol.ClassCapacity
			// A route-specific discount says nothing about the usable inputs
			// of its peers. Preserve larger-only routing for a provider refusal.
			if cal := r.calibration[cand.Ref]; !retried[cand.Ref] && cal.Estimated > 0 && cal.Observed > cal.Estimated {
				class = calibratedOverflow
			}
			// With image history a text model must produce an image-free window.
			// Its failure to do so cannot rule out a smaller vision candidate
			// with more usable input room (for example, a lower output reserve).
			if !l.Models[cand.Ref].acceptsImages() && slices.ContainsFunc(r.transcript, func(e window.Entry) bool { return e.Msg.Role == "user" && len(e.Msg.Images) > 0 }) &&
				slices.ContainsFunc(cands[idx+1:], func(c Candidate) bool { return l.Models[c.Ref].acceptsImages() }) {
				class = imageMismatch
			}
			if next, decision := FailoverDecision(cands, idx, class); next >= 0 {
				*decisions = append(*decisions, decision)
				return next, nil
			}
		}
		if len(down.ready) == 0 {
			if nextIdx, ok := tryEnterFloorRelaxation(idx); ok {
				return nextIdx, nil
			}
			kind := KindWindowOverflow
			if _, capped := r.transcriptCap[cand.Ref]; capped {
				kind = KindProviderCapacity
			}
			return -1, &ExitCause{Status: StatusFailed, Kind: kind, Err: fmt.Errorf("model %s: %w", cand.Ref, overErr)}
		}
		// Another candidate failed with availability and may answer once it recovers.
		recovering = true
		return recoverFrom(idx, protocol.ClassCapacity, overErr, nil)
	}
	// Older images are optional history: a candidate whose normal window excludes
	// them is still usable. A local skip is not a provider failure or an attempt.
	skipImage := func(idx int) (int, *ExitCause) {
		exhausted[idx], unavailableForRelax[idx] = true, true
		if !recovering {
			if next, decision := FailoverDecision(cands, idx, imageMismatch); next >= 0 {
				*decisions = append(*decisions, decision)
				return next, nil
			}
		}
		if len(down.ready) != 0 {
			recovering = true
			return recoverFrom(idx, imageMismatch, ErrImageUnsupported, nil)
		}
		if next, ok := tryEnterFloorRelaxation(idx); ok {
			return next, nil
		}
		return -1, &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: ErrImageUnsupported}
	}
	// Admission consumes the proposed delta/turn, not the preceding exchange.
	// Keep its floor across attempts until an answer or a new external input.
	committedProgress := int64(-1)
	// Only a committed handoff rules out the old block on another candidate.
	// Reference pressure belongs to the particular envelope being priced.
	handoffCommitted := canonical.currentOnly
	foldReprojected := false
	const maxSameStepNoticeAdvances = 16 // Eight active jobs and eight concurrent children.
candidateLoop:
	for i := 0; ; {
		cand := cands[i]
		canonical.currentOnly = handoffCommitted
		m := l.Models[cand.Ref]
		route := m.WireRouteDigest()
		tier := session.OptionRefusal{Route: route, Reason: protocol.ReasonServiceTierUnsupported, Value: m.ServiceTier}
		cache := session.OptionRefusal{Route: route, Reason: protocol.ReasonCacheUnsupported}
		retention := session.OptionRefusal{Route: route, Reason: protocol.ReasonRetentionUnsupported, Value: m.CacheTTL}
		// Resolve the attempt on the candidate copy. Catalog prices cover only
		// standard service. A hard ceiling suppresses unpriced options; otherwise
		// account their tokens but never claim a standard tariff, even on failure.
		if m.ServiceTier == "none" || r.refusals[tier] {
			m.ServiceTier = ""
		}
		if m.ServiceTier != "" && m.ServiceTier != "default" {
			if opts.Budget.CostLimitUSD > 0 {
				m.ServiceTier = ""
			} else {
				m.Price = nil
			}
		}
		if err := r.loadCalibration(ctx, l.Store, sessionID, m); err != nil {
			return attempt{}, storeExit(err)
		}
		repair, repairErr := r.deriveRepairContext(ctx, l.Store, sessionID)
		if repairErr != nil {
			return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: repairErr}
		}
		foldAtPressure := func() error {
			return l.activateConfirmed(ctx, sessionID, goal, r, opts, cand, m, &canonical, repair, committedProgress, &groups)
		}
		if err := foldAtPressure(); err != nil {
			return attempt{}, storeExit(err)
		}
		var turnDec Decision
		var turnProgressSeq int64
		planTurn := func() {
			canonical.turn, turnDec = TurnBoundary(r.turnRows(), cand.Ref)
			turnProgressSeq = committedProgress
			if canonical.turn {
				turnProgressSeq = minPositiveSeq(turnProgressSeq, newestGroupSeq(r.transcript))
			}
		}
		planTurn()
		minReqSeq := minPositiveSeq(turnProgressSeq, repair.MinRequiredSeq)
		proj, prefixDec, err := projectCandidateForSend(r, cand, m, opts, canonical, r.transcript, repair, minReqSeq, turnProgressSeq, floorRelaxedMode)
		// A steer queued during AfterModelCall can supersede the rejected
		// exchange. An overflowing retry never reaches BeforeModelCall, so
		// give that input a chance before discarding the candidate.
		if errors.Is(err, window.ErrOverflow) && attempts > 0 && (committedProgress >= 0 || r.pendingTool != 0) {
			changed, steerErr := l.applySteers(ctx, sessionID, r)
			if steerErr != nil {
				return attempt{}, storeExit(steerErr)
			}
			if changed {
				committedProgress = -1
				g, gerr := r.groups(l.maxContext())
				if gerr != nil {
					return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindTranscriptUnpaired, Err: gerr}
				}
				groups = len(g)
				continue candidateLoop
			}
		}
		if errors.Is(err, window.ErrUnpaired) {
			return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindTranscriptUnpaired, Err: err}
		}
		if err != nil {
			// ErrOverflow (including minRequiredSeq floor or TurnBoundary dry-run overflow):
			// move to a larger candidate or outage recovery without writing OriginTurn to SQLite (§4.8).
			next, cause := handleOverflow(i, cand, err)
			if cause != nil {
				return attempt{}, cause
			}
			i = next
			continue
		}
		if !m.acceptsImages() && hasImages(proj.Window.Messages) {
			next, cause := skipImage(i)
			if cause != nil {
				return attempt{}, cause
			}
			i = next
			continue
		}
		// Nothing is sent without a durable envelope. A context that ended before this point sends
		// nothing and records nothing; a fenced session or a storage failure ends the run here.
		if err := ctx.Err(); err != nil {
			cause := exitFor(protocol.ClassCancelled, err)
			return attempt{}, &cause
		}
		// Preserve the initial sweep whenever this candidate's first attempt can still fit. Only an
		// impossible cooldown may yield to recovery of a candidate already attempted this step.
		if delay := l.Health.RetryDelay(cand.Ref); delay > 0 && down.failures > 0 {
			now := time.Now()
			deadline, _ := ctx.Deadline()
			blocked := (!deadline.IsZero() && !now.Add(delay).Before(deadline)) ||
				(opts.Recovery.MaxOutage > 0 && now.Add(delay).Sub(down.start) > opts.Recovery.MaxOutage) ||
				delay > maxRecoveryWait
			if blocked {
				ready := down.readyIn(len(cands), exhausted, now)
				for other, remaining := range ready {
					if remaining >= 0 {
						ready[other] = max(remaining, l.Health.RetryDelay(cands[other].Ref))
					}
				}
				// The upper jitter bound is conservative: if it fits, recoverFrom's sampled wait fits.
				next, wait := recoveryPick(ready, i, opts.Recovery.backoff(down.retries+1, 1))
				if opts.Recovery.stopFor(next, wait, down.start, now, deadline, r.recoveryUsed) == "" {
					recovering = true
					next, cause := recoverFrom(i, protocol.ClassAvailability, down.last, nil)
					if cause != nil {
						return attempt{}, cause
					}
					i = next
					continue
				}
			}
		}
		if cause := l.waitForCooldown(ctx, sessionID, step, cand.Ref, opts.Recovery, down.start); cause != nil {
			return attempt{}, cause
		}
		if err := l.debugBoundary(ctx, DebugBoundary{Event: "BeforeModelCall", Step: step}); err != nil {
			cause := debugFailureExit(err)
			return attempt{}, &cause
		}
		// F-STEER-1 & ADR-0024 §4.7: a run released from BeforeModelCall may have queued steers, inbox
		// edits or worker messages. Apply them before committing OriginTurn or building ProviderRequest.
		beforeInputs := len(r.transcript)
		rebuiltInputs, err := l.applyPendingInputs(ctx, sessionID, goal, opts, r, nil)
		if err != nil {
			cause := ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
			return attempt{}, &cause
		}
		if rebuiltInputs {
			if committedProgress >= 0 && slices.ContainsFunc(r.transcript[beforeInputs:], func(e window.Entry) bool { return protocol.EndsEcho(e.Msg) }) {
				committedProgress = -1
			}
			taskStateVersion = r.ts.Version
			canonical.bindEpoch(r, goal, taskstate.RenderBlock(goal, r.ts, r.wf))
			canonical.needsImage = r.pendingImage > 0
			repair, err = r.deriveRepairContext(ctx, l.Store, sessionID)
			if err != nil {
				return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
			}
			if g, gerr := r.groups(l.maxContext()); gerr == nil {
				groups = len(g)
			}
			if err := foldAtPressure(); err != nil {
				return attempt{}, storeExit(err)
			}
			// Re-evaluate the turn after applying real inputs, before any durable tail.
			planTurn()
			minReqSeq = minPositiveSeq(turnProgressSeq, repair.MinRequiredSeq)
			var rebuildErr error
			proj, prefixDec, rebuildErr = projectCandidateForSend(r, cand, m, opts, canonical, r.transcript, repair, minReqSeq, turnProgressSeq, floorRelaxedMode)
			if errors.Is(rebuildErr, window.ErrUnpaired) {
				return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindTranscriptUnpaired, Err: rebuildErr}
			}
			if rebuildErr != nil {
				next, cause := handleOverflow(i, cand, rebuildErr)
				if cause != nil {
					return attempt{}, cause
				}
				i = next
				continue
			}
		}
		// Retry admission only, never the input boundary or provider call.
		decisionBase := len(*decisions)
		compactHookFired := false
		lastAdvanceSeq := int64(0)
		var projection *PromptProjection
		var lineage bool
		var req protocol.ProviderRequest
		var receipt session.RequestEffort
		// Removing carried messages changes the prefix to which echoes are bound. Re-solve only
		// the physical projection, never the input boundary, hooks or the reader. On overflow a
		// fresh observation can still fit by itself after the last group.
		dropView := func(keepLatest bool) *ExitCause {
			previous := proj.view
			canonical.omitView = true
			if len(r.view.items) == 0 || r.view.first != proj.Window.FirstSeq {
				// Nothing had been spliced into the prefix when echoes were selected.
				proj.view = runView{first: proj.Window.FirstSeq, answered: true, tip: r.notices.TerminalID}
				return nil
			}
			var err error
			proj, prefixDec, err = projectCandidateForSend(r, cand, m, opts, canonical, r.transcript, repair, minReqSeq, turnProgressSeq, floorRelaxedMode)
			if err != nil {
				return storeExit(err)
			}
			if keepLatest {
				proj.tryLatest(previous, r, opts, m)
			}
			return nil
		}
		// A fresh tail splice has no assistant after it. Removing a *carried*
		// splice can invalidate bound echoes: solve again with only the
		// higher-priority owner, without replaying the tool/input boundary.
		observed := false
		shedLight := func() *ExitCause {
			kept := proj.view.withoutLight()
			canonical.omitLight, observed = true, true
			if r.view.lightTokens+r.view.historyTokens == 0 || r.view.first != proj.Window.FirstSeq {
				proj.view = kept
				return nil
			}
			var err error
			proj, prefixDec, err = projectCandidateForSend(r, cand, m, opts, canonical, r.transcript, repair, minReqSeq, turnProgressSeq, floorRelaxedMode)
			if err != nil {
				return storeExit(err)
			}
			if kept.first == proj.Window.FirstSeq {
				proj.view = kept // includes a possible new validity correction
			} else {
				observed = false // a different physical cut needs its own validity
			}
			return nil
		}
		omitAdvice := false // scoped to this candidate's admission retries
		for noticeAttempt := 0; ; {
			built := proj.Window
			// A steer, a notice race or dropping a validity view can change the
			// physical suffix after the preview. Recheck before any admission.
			if !m.acceptsImages() && hasImages(built.Messages) {
				next, cause := skipImage(i)
				if cause != nil {
					return attempt{}, cause
				}
				i = next
				continue candidateLoop
			}
			mandatory, err := proj.mandatoryLineage(&opts, &m, taskStateVersion, r.epoch, r.notices)
			if err != nil {
				return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: err}
			}
			// Reserve eight slots for notices and observations. Reprice the
			// physical prefix (including bound echoes) before any budget exit.
			if r.epoch != nil && !proj.reanchor && (r.epoch.deltaSeq >= 0 || proj.hasDelta()) && len(mandatory.refs) >= session.MaxEnvelopeRefs-8 {
				canonical.currentOnly, observed = true, false
				proj, prefixDec, err = projectCandidateForSend(r, cand, m, opts, canonical, r.transcript, repair, minReqSeq, turnProgressSeq, floorRelaxedMode)
				if err != nil {
					next, failure := handleOverflow(i, cand, err)
					if failure != nil {
						return attempt{}, failure
					}
					i = next
					continue candidateLoop
				}
				continue
			}
			dropped := built.Dropped + r.trimmed
			if (dropped > 0 || proj.maintenance.shakeBefore > 0 || proj.maintenance.localShake > 0) && !compactHookFired {
				// A requested handoff can have a shake (no cut) as its fallback.
				// Report the proposed cut before the hook, the actual one afterwards.
				proposed := dropped
				if proj.maintenance.source != nil {
					proposed = proj.maintenance.dropGroups
				}
				pre := l.runHook(ctx, sessionID, opts.RunID, verify.EventBeforeCompact, HookRequest{Step: step, Detail: map[string]any{"droppedGroups": proposed}})
				if pre.Denied() {
					return attempt{}, &ExitCause{Status: StatusInterrupted, Kind: "hook_denied", Err: errors.New(hookFeedback(pre))}
				}
				compactHookFired = true
				replaced := false
				if proj.maintenance.source != nil && opts.Summarize != nil {
					err := l.commitHandoff(ctx, sessionID, r, cand, m, opts, &canonical, repair, minReqSeq, turnProgressSeq, &proj, &prefixDec)
					opts.Summarize = nil // at most once across all retries and candidate changes this step
					if ctx.Err() != nil {
						cancelled := exitFor(protocol.ClassCancelled, ctx.Err())
						return attempt{}, &cancelled
					}
					if err != nil {
						return attempt{}, storeExit(err)
					}
					if taskStateVersion != r.ts.Version {
						taskStateVersion = r.ts.Version
						handoffCommitted = canonical.currentOnly
						groups -= proposed
						dropped, replaced = proposed, true
					}
				}
				l.runHook(ctx, sessionID, opts.RunID, verify.EventAfterCompact, HookRequest{Step: step, Detail: map[string]any{"droppedGroups": dropped}})
				if replaced {
					continue // the committed handoff has a new window, state version and notice set
				}
			}
			if !canonical.omitView {
				var viewErr error
				if !observed {
					viewErr = l.observeView(ctx, sessionID, r, &proj)
				}
				if viewErr != nil && !errors.Is(viewErr, session.ErrValidityChanged) {
					if ctx.Err() != nil {
						cancelled := exitFor(protocol.ClassCancelled, ctx.Err())
						return attempt{}, &cancelled
					}
					return attempt{}, storeExit(viewErr)
				}
				fits := viewErr == nil && proj.fitsView(r, opts, m)
				if fits && !canonical.omitLight && l.MoveLight != nil {
					before := proj.view.lightTokens
					err := l.observeLight(ctx, sessionID, r, opts, &proj)
					if ctx.Err() != nil {
						cancelled := exitFor(protocol.ClassCancelled, ctx.Err())
						return attempt{}, &cancelled
					}
					if err != nil {
						fits = before == 0 // never replay pre-drift cues
					} else if before != proj.view.lightTokens {
						fits = proj.fitsView(r, opts, m)
					}
				}
				if fits && !canonical.omitLight {
					proj.observeHistory(r, opts, m)
				}
				if !fits {
					if viewErr == nil && proj.view.lightTokens+proj.view.historyTokens != 0 {
						if failure := shedLight(); failure != nil {
							return attempt{}, failure
						}
					} else if failure := dropView(viewErr == nil); failure != nil {
						return attempt{}, failure
					}
					continue
				}
			}
			if !omitAdvice && !canonical.omitView && !proj.hasDelta() && opts.Interactive && r.repetition.shouldAdvise() {
				proj.adviseRepetition(r, opts, m)
			}
			built.Tokens += proj.view.tokens
			if canonical.turn {
				*decisions = append(*decisions, turnDec)
			}
			if m.DefaultContext {
				*decisions = append(*decisions, DefaultContextDecision(cand.Ref, cand.Context))
			}
			*decisions = append(*decisions, prefixDec)
			if dropped > 0 {
				*decisions = append(*decisions, WindowDroppedDecision(cand.Ref, proj.Budget, proj.Fixed, groups+r.trimmed+len(proj.tail), built.Costs, built.Held))
			}
			if proj.FloorRelaxed && proj.FloorRelaxedDecision != nil {
				*decisions = append(*decisions, *proj.FloorRelaxedDecision)
			}
			// Every attempt (failover and capacity retries included) is a new request the budget admits
			// before its envelope exists (ADR-0019 §6), and before its effort and output are planned.
			if cause := r.spend.admitRequest(opts.Budget, m, built.Tokens); cause != nil {
				return attempt{}, cause
			}
			plan := r.spend.effortInput(&opts, cand, &m, built.Tokens, taskStateVersion)
			sent, reserved, effortDecision, cause := planEffortOutput(plan)
			if cause != nil {
				return attempt{}, cause
			}
			*decisions = append(*decisions, effortDecision)
			messages, echo := proj.view.wire(built, proj.Echo)
			req = protocol.ProviderRequest{
				Messages: messages, Tools: slices.Clone(proj.Tools), ToolChoice: "auto", Temperature: opts.Temperature,
				MaxTokens: reserved, ReasoningEffort: string(sent), Echo: echo, ServiceTier: m.ServiceTier,
			}
			req.DisablePromptCache = m.disablePromptCache(opts)
			if !req.DisablePromptCache {
				req.CacheAffinity = r.affinity
				req.CacheAffinityOnly = r.refusals[cache]
				if !req.CacheAffinityOnly {
					req.CacheToolPrefix = canonical.cacheToolPrefix
					req.OmitCacheRetention = extendedRetention(m.CacheTTL) && r.refusals[retention]
				}
			}
			receipt = session.RequestEffort{Requested: plan.def, Effective: sent, Source: "default", Encoding: wireEffortKey(m.Client, sent)}
			switch {
			case opts.Effort != "":
				receipt.Requested, receipt.Source = opts.Effort, "override"
			case plan.ceiling != "":
				receipt.Requested, receipt.Resolved, receipt.Source = config.EffortAuto, plan.def, opts.EffortAutoSource
				if receipt.Source == "" {
					receipt.Source = "auto"
				}
			default:
				if _, ok := opts.CandidateEfforts[cand.Ref]; ok {
					receipt.Source = "candidate"
				}
			}
			if opts.DelegatedEffort.Max.IsLevel() {
				receipt.SubagentMax = opts.DelegatedEffort.Max
			}
			if child := opts.ChildEffort; child != nil {
				receipt.ChildSource, receipt.ChildRequested = child.Source, child.Requested
				if prior := opts.RestoredEffort; prior != nil && (sent != prior.Effective || receipt.Encoding != prior.Encoding) {
					return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindConfig, Err: fmt.Errorf("model %s no longer represents the admitted child effort", cand.Ref)}
				}
			}
			proofs, proofErr := r.imageProofs(sessionID, proj.Window)
			if proofErr != nil {
				return attempt{}, storeExit(proofErr)
			}
			proj.attachments = proofs
			projection, lineage, cause = l.admit(ctx, sessionID, step, attempts, &opts, &m, receipt, mandatory, &proj, &req)
			if cause == nil {
				if len(proj.tail) != 0 {
					committedProgress = minPositiveSeq(committedProgress, newestGroupSeq(r.transcript))
					minReqSeq = minPositiveSeq(minReqSeq, committedProgress)
				}
				for _, row := range proj.tail {
					r.appendRow(row.Seq, row.Message)
					if row.Message.Origin == protocol.OriginTurn {
						canonical.turn = false
						l.emit("session.message", sessionID, map[string]any{"step": step, "seq": row.Seq, "role": "user", "origin": protocol.OriginTurn})
					} else {
						canonical.admittedDelta(r, row.Seq)
					}
				}
				groups += len(proj.tail)
				break
			}

			if !foldReprojected && len(built.FoldRevisions) != 0 && errors.Is(cause.Err, session.ErrFoldFenced) {
				// The store recorded a failed, unsent envelope, not a consumer
				// revocation. Reprice the tombstone and any affected bound Echo
				// exactly once, without replaying hooks, steers or OriginTurn.
				foldReprojected, observed = true, false
				if err := l.refreshMarks(ctx, sessionID, opts, r); err != nil {
					return attempt{}, storeExit(err)
				}
				if r.epoch != nil && r.epoch.refresh {
					canonical.bindEpoch(r, goal, taskstate.RenderBlock(goal, r.ts, r.wf))
				}
				*decisions = (*decisions)[:decisionBase]
				proj, prefixDec, err = projectCandidateForSend(r, cand, m, opts, canonical, r.transcript, repair, minReqSeq, turnProgressSeq, floorRelaxedMode)
				if err != nil {
					return attempt{}, storeExit(err)
				}
				continue
			}
			if errors.Is(cause.Err, session.ErrValidityChanged) && len(proj.view.items) != 0 {
				*decisions = (*decisions)[:decisionBase]
				// A full reference list sheds advice first. Don't add it back
				// on this admission retry, or spend the next attempt's chance.
				if _, advised := proj.view.popRepetitionAdvice(); advised {
					omitAdvice = true
					continue
				}
				// Ref/edge pressure and a raced Light fence retry the exact
				// validity-only admission before discarding those corrections.
				if proj.view.lightTokens+proj.view.historyTokens != 0 {
					if failure := shedLight(); failure != nil {
						return attempt{}, failure
					}
				} else if failure := dropView(false); failure != nil {
					return attempt{}, failure
				}
				continue
			}
			var adv *session.TerminalNoticeAdvanceError
			store, ok := l.Store.(runtimeNoticeStore)
			if !errors.As(cause.Err, &adv) || noticeAttempt >= maxSameStepNoticeAdvances ||
				r.notices.Epoch <= 0 || adv.CurrTerminalID == "" || adv.CurrTerminalID == r.notices.TerminalID ||
				adv.CurrSeq <= lastAdvanceSeq || !ok {
				return attempt{}, cause
			}
			if ctx.Err() != nil {
				cancelled := exitFor(protocol.ClassCancelled, ctx.Err())
				return attempt{}, &cancelled
			}

			prevTerminalID, prevEpoch := r.notices.TerminalID, r.notices.Epoch
			rows, newBasis, nerr := store.AppendTaskNotices(ctx, sessionID)
			if nerr != nil {
				if errors.Is(nerr, session.ErrFenced) {
					return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindFenced, Err: nerr}
				}
				return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: nerr}
			}
			if newBasis.Epoch != prevEpoch || newBasis.TerminalID == "" || newBasis.TerminalID == prevTerminalID {
				return attempt{}, cause
			}
			noticeAttempt++
			observed = false
			lastAdvanceSeq = adv.CurrSeq
			r.notices = newBasis
			for _, row := range rows {
				r.appendRow(row.Seq, row.Message)
			}
			if len(rows) > 0 {
				repair, err = r.deriveRepairContext(ctx, l.Store, sessionID)
				if err != nil {
					return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
				}
				minReqSeq = minPositiveSeq(turnProgressSeq, repair.MinRequiredSeq)
				if g, gerr := r.groups(l.maxContext()); gerr == nil {
					groups = len(g)
				}
			}
			if err := foldAtPressure(); err != nil {
				return attempt{}, storeExit(err)
			}
			*decisions = (*decisions)[:decisionBase]
			var rebuildErr error
			proj, prefixDec, rebuildErr = projectCandidateForSend(r, cand, m, opts, canonical, r.transcript, repair, minReqSeq, turnProgressSeq, floorRelaxedMode)
			if errors.Is(rebuildErr, window.ErrUnpaired) {
				return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindTranscriptUnpaired, Err: rebuildErr}
			}
			if rebuildErr != nil {
				next, overCause := handleOverflow(i, cand, rebuildErr)
				if overCause != nil {
					return attempt{}, overCause
				}
				i = next
				continue candidateLoop
			}
		}
		built := proj.Window
		built.Tokens += proj.view.tokens
		requestID := projection.RequestID
		attemptIndex := attempts // matches the zero-based envelope, including discarded responses
		stream := attemptStream{step: int(step), requestID: requestID, onDelta: opts.OnDelta}
		if opts.PersistThoughts {
			stream.display = new(strings.Builder)
		}
		attempts++
		l.emit("llm.request", sessionID, map[string]any{
			"step": step, "modelRef": cand.Ref, "provider": m.ProviderID, "model": m.ModelID,
			"messages": len(req.Messages), "tools": toolNames(proj.Tools), "reasoningEffort": req.ReasoningEffort,
			"sessionId": sessionID, "runId": opts.RunID, "purpose": session.PurposeMain, "attempt": attemptIndex,
			"requestId": requestID, "effort": receipt,
			"candidateIndex": i, "windowFirstSeq": built.FirstSeq, "windowTokens": built.Tokens,
			"projectionMode": string(proj.Mode), "projectionReason": proj.Reason,
		})
		if err := ctx.Err(); err != nil {
			l.settleFailed(sessionID, requestID, reasonCancelled)
			stream.reset()
			cause := exitFor(protocol.ClassCancelled, err)
			return attempt{}, &cause
		}
		if pendingRetry {
			if opts.RecoveryState != nil {
				if err := l.Store.ChargeRecovery(ctx, opts.RecoveryOwner, requestID); err != nil {
					stream.reset()
					if serr := l.settleWithin(ctx, requestID, session.Settlement{To: session.RequestFailed, Reason: "recovery_not_dispatched"}); serr != nil {
						err = errors.Join(err, serr)
					}
					if ctx.Err() != nil {
						cause := exitFor(protocol.ClassCancelled, ctx.Err())
						return attempt{}, &cause
					}
					if errors.Is(err, session.ErrRecoveryLimit) {
						cause := exitFor(protocol.ClassAvailability, &RecoveryError{Stop: RecoveryStopMaxRetries, Last: err})
						return attempt{}, &cause
					}
					return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
				}
			}
			down.retries++
			r.recoveryUsed++
			pendingRetry = false
			recovering = true
		}
		usage.Requests++
		started := time.Now()
		response, err := l.complete(ctx, sessionID, stream, m, req)
		answeredAt := time.Now()
		elapsed := answeredAt.Sub(started)
		conflict := ResponseIdentityConflict(&response, err)
		if conflict != nil {
			err = conflict
		}
		var rejected *protocol.ProviderError
		if err == nil || conflict == nil && errors.As(err, &rejected) && !rejected.PreSend && rejected.RejectedToolUsage != nil {
			// Meter even a malformed tool exchange, before truncation or dispatch.
			if rejected != nil {
				response.Usage = *rejected.RejectedToolUsage
				response.ObservedOutputTokensEstimate = rejected.ObservedOutputTokensEstimate
			} else {
				err = validateAnswerCalls(response.Message.ToolCalls, req.Messages)
			}
			addUsage(usage, response.Usage)
			output := response.ObservedOutputTokensEstimate
			if output == 0 {
				output = window.Estimate(response.Message)
			}
			r.spend.record(m, response.Usage, built.Tokens, output)
			l.budgetWarning(sessionID, step, opts.Budget, r.spend)
			var discard string
			if err != nil {
				discard = reasonInvalidToolCalls
				l.settle(sessionID, requestID, discard)
			} else {
				l.Health.Success(cand.Ref)
				if !retriedEmpty && response.FinishReason != protocol.FinishLength &&
					len(response.Message.ToolCalls) == 0 && strings.TrimSpace(response.Message.Content) == "" {
					discard = KindEmptyResponse
				}
			}
			completed := map[string]any{
				"sessionId": sessionID, "runId": opts.RunID, "purpose": session.PurposeMain, "attempt": attemptIndex, "requestId": requestID,
				"step": step, "modelRef": cand.Ref, "provider": m.ProviderID, "model": m.ModelID,
				"elapsedMs": elapsed.Milliseconds(), "candidateIndex": i, "usage": response.Usage,
				"sessionRequests": usage.Requests, "spend": *r.spend,
			}
			r.viewUsable = proj.UsableInput
			if r.factUnits > 0 {
				completed["factUnits"] = r.factUnits
				if in := response.Usage.InputUsage; in != nil && in.Read.Known > 0 {
					completed["cacheReadTokens"] = in.Read.Tokens
				}
			}
			if discard != "" {
				stream.reset()
				completed["discarded"] = discard
			}
			l.emit("llm.complete", sessionID, completed)
			if err != nil {
				cause := exitFor(protocol.ClassAvailability, err)
				return attempt{}, &cause
			}
			if discard == KindEmptyResponse {
				// Sent, but no stored answer: preserve exposure and close the envelope
				// before another admission. Never append or echo the discarded reply.
				if err := l.settleWithin(ctx, requestID, session.Settlement{To: session.RequestUnknown, Reason: KindEmptyResponse}); err != nil {
					return attempt{}, storeExit(err)
				}
				if err := l.debugBoundary(ctx, DebugBoundary{Event: "AfterModelCall", Step: step, Failed: true}); err != nil {
					cause := debugFailureExit(err)
					return attempt{}, &cause
				}
				retriedEmpty = true
				// Reuse the sent observations, not a fresh poll. The normal candidate
				// path still checks pending inputs, fences and the now reduced budget.
				proj.view.popRepetitionAdvice()
				r.view = proj.view.withoutHistory()
				if len(r.view.items) != 0 {
					canonical.omitView = false // dropView may have kept just the latest observation
				}
				continue
			}
			if down.failures > 0 {
				l.emit("provider.recovered", sessionID, map[string]any{
					"step": step, "modelRef": cand.Ref, "failedRequests": down.failures, "retries": down.retries,
					"outageMs": time.Since(down.start).Milliseconds(),
				})
			}
			var prefix prefixDigest
			if response.Echo.PrefixBound() {
				chain := prefixChain(proj.Tools, req.Messages)
				prefix = chain[len(chain)-1]
			}
			var base windowBase
			if built.Dropped > 0 || len(r.windowStarts) > 0 {
				base = newWindowBase(cand.Ref, proj.Tools, proj.System)
			}
			return attempt{Base: base, Prefix: prefix, StaleEcho: proj.StaleEcho, Response: response, Model: m, Mode: proj.Mode, Elapsed: elapsed, AnsweredAt: answeredAt, Window: built, RequestID: requestID, Lineage: lineage, Projection: projection,
				currentState:   canonical.current,
				reanchor:       proj.reanchor && r.epoch != nil,
				displayThought: stream.displayText(),
				sentTools:      proj.Tools,
				unscaledInput:  cand.Context - proj.Budget.Output - proj.GuardTokens, gateSlack: proj.EffectiveGateSlack,
				shakeBefore:   proj.maintenance.shakeBefore,
				localShake:    proj.maintenance.localShake,
				aperture:      proj.aperture,
				ContextBudget: proj.contextBudget(m.DefaultContext, r.ts.WindowStartSeq, max(r.ts.ShakeBeforeSeq, proj.maintenance.shakeBefore)), view: proj.view}, nil
		}
		stream.reset()
		var providerErr *protocol.ProviderError
		hasProviderErr := errors.As(err, &providerErr)
		preSendRefused := hasProviderErr && providerErr.PreSend
		if preSendRefused {
			if usage.Requests > 0 {
				usage.Requests--
			}
		} else {
			// A request that failed after it was sent (or whose dispatch is ambiguous) may still be
			// billed: charge local input + any observed output and fence subsequent hard-budget admission.
			observedOutput := 0
			if hasProviderErr && providerErr.ObservedOutputTokensEstimate > 0 {
				observedOutput = providerErr.ObservedOutputTokensEstimate
			}
			r.spend.recordFailedSent(m, built.Tokens, observedOutput)
			if conflict != nil && m.Price != nil {
				r.spend.UnknownCostRequests++
			}
			l.budgetWarning(sessionID, step, opts.Budget, r.spend)
		}
		class := Classify(ctx, err)
		var refusal session.OptionRefusal
		if class == protocol.ClassBadRequest && hasProviderErr && !preSendRefused && providerErr.Status == 400 {
			cacheSent := !req.DisablePromptCache && !req.CacheAffinityOnly
			switch {
			case providerErr.Reason == tier.Reason && req.ServiceTier != "":
				refusal = tier
			case providerErr.Reason == cache.Reason && cacheSent:
				refusal = cache
			case providerErr.Reason == retention.Reason && cacheSent && extendedRetention(m.CacheTTL) && !req.OmitCacheRetention:
				refusal = retention
			}
		}
		// A proven pre-send failure never hit the network; any other error leaves delivery unknown.
		if preSendRefused {
			l.settleFailed(sessionID, requestID, settleReason(class))
		} else if opts.RecoveryState != nil && (class == protocol.ClassAvailability || refusal.Reason != "") {
			obs := session.RetryObservation{Owner: opts.RecoveryOwner, Model: cand.Ref,
				AvailableFailure: class == protocol.ClassAvailability, Refusal: refusal}
			if delay := retryAfter(err); obs.AvailableFailure && delay > 0 {
				obs.NotBefore = time.Now().UTC().Add(delay)
			}
			if serr := l.settleWithin(ctx, requestID, session.Settlement{To: session.RequestUnknown, Reason: settleReason(class), Retry: &obs}); serr != nil {
				return attempt{}, &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: serr}
			}
		} else {
			l.settle(sessionID, requestID, settleReason(class))
		}
		if pauseErr := l.debugBoundary(ctx, DebugBoundary{Event: "AfterModelCall", Step: step, Failed: true}); pauseErr != nil {
			cause := debugFailureExit(pauseErr)
			return attempt{}, &cause
		}
		if class == protocol.ClassCancelled {
			cause := exitFor(class, ctx.Err())
			return attempt{}, &cause
		}
		if refusal.Reason != "" && ctx.Err() == nil {
			event := "provider.cache_fallback"
			if refusal.Reason == protocol.ReasonServiceTierUnsupported {
				event = "provider.tier_fallback"
			}
			if r.refusals == nil {
				r.refusals = make(map[session.OptionRefusal]bool)
			}
			r.refusals[refusal] = true
			l.emit(event, sessionID, map[string]any{
				"sessionId": sessionID, "runId": opts.RunID, "purpose": session.PurposeMain, "attempt": attemptIndex, "requestId": requestID, "preSend": preSendRefused,
				"step": step, "modelRef": cand.Ref, "candidateIndex": i, "reason": providerErr.Reason,
			})
			continue
		}
		if class == protocol.ClassAvailability {
			l.Health.Fail(cand.Ref, retryAfter(err))
			down.fail(i, started, time.Now(), retryAfter(err), fmt.Errorf("model %s: %w", cand.Ref, err))
		}
		if class == protocol.ClassCapacity && !retried[cand.Ref] {
			// The window is deterministic, so the same request would be rejected again: retry once
			// on this model with half the transcript, and keep that limit for it until the run ends.
			retried[cand.Ref] = true
			largest := built.Largest
			// Build priced the largest suffix with the sent echo and Task State. Without the hold,
			// either can change. Reprice only on rejection, from the same pre-cap rows and floor.
			if built.Held != nil && built.Dropped > 0 && (canonical.epochSeq > 0 || r.hasBoundEcho(cand.Ref)) {
				free := canonical
				free.relaxed = true
				if most, _, err := projectCandidate(r, cand, m, opts, free, r.transcript, repair, minPositiveSeq(minReqSeq, r.unseenInput())); err == nil {
					largest = proj.Fixed + (most.Window.Tokens - most.Fixed)
				}
			}
			// A retry shrinks actual history, not the optional appendix. Do not put it back
			// on this step after the provider refused the larger request.
			canonical.omitView = true
			retry, decision := CapacityRetryDecision(cand.Ref, proj.Budget, proj.Fixed, proj.Window.Tokens, largest)
			r.capTranscript(cand.Ref, retry, proj.Fixed)
			*decisions = append(*decisions, decision)
			l.emit("window.capacity_retry", sessionID, map[string]any{
				"sessionId": sessionID, "runId": opts.RunID, "purpose": session.PurposeMain, "attempt": attemptIndex, "requestId": requestID, "preSend": preSendRefused,
				"step": step, "modelRef": cand.Ref, "error": err.Error(), "rejectedTokens": built.Tokens,
			})
			continue
		}
		if class == protocol.ClassCapacity {
			exhausted[i] = true
			unavailableForRelax[i] = true
		}
		if class == protocol.ClassAuth || class == protocol.ClassBadRequest {
			unavailableForRelax[i] = true
		}
		reason, status := failureDetail(err)
		failure := map[string]any{
			"sessionId": sessionID, "runId": opts.RunID, "purpose": session.PurposeMain, "attempt": attemptIndex, "requestId": requestID, "preSend": preSendRefused,
			"step": step, "modelRef": cand.Ref, "provider": m.ProviderID, "model": m.ModelID,
			"class": class, "failure": reason, "status": status, "error": err.Error(), "elapsedMs": elapsed.Milliseconds(),
		}
		if !recovering {
			if next, decision := FailoverDecision(cands, i, class); next >= 0 {
				failure["nextModelRef"] = cands[next].Ref
				l.emit("provider.failover", sessionID, failure)
				*decisions = append(*decisions, decision)
				i = next
				continue
			}
		}
		// The failover chain has ended. Only an outage is waited out: auth and bad requests stop the
		// run, and so does capacity when no candidate failed with availability.
		if (class != protocol.ClassAvailability && class != protocol.ClassCapacity) || len(down.ready) == 0 {
			unavailableForRelax[i] = true
			if nextIdx, ok := tryEnterFloorRelaxation(i); ok {
				failure["nextModelRef"] = cands[nextIdx].Ref
				l.emit("provider.failover", sessionID, failure)
				i = nextIdx
				continue
			}
			l.emit("provider.failover", sessionID, failure)
			cause := exitFor(class, fmt.Errorf("model %s: %w", cand.Ref, err))
			return attempt{}, &cause
		}
		recovering = true
		next, cause := recoverFrom(i, class, err, failure)
		if cause != nil {
			return attempt{}, cause
		}
		i = next
	}
}

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// MaxInMemoryHistoryGroups bounds the body-free HistoryGroupMeta slice kept in memory per active
// external user turn (ADR-0024 §4.6.6, F-02, R2-04). When exceeded, settled oldest groups are folded
// incrementally into baseSM in batches of historyFoldBatchGroups so deriveRepairContext runs in O(1)
// amortized memory and zero per-step SQLite scans (with StreamRepairContextFromStore retained as a
// stateless SQLite streaming fallback/verifier).
const (
	MaxInMemoryHistoryGroups = 2048
	historyFoldBatchGroups   = MaxInMemoryHistoryGroups / 2
)

// HistoryExecutionRef records body-free identity and causal evidence for one nested callback
// execution or one unbound execution whose ToolCallID is absent or unmatched (ADR-0024 R4-01).
type HistoryExecutionRef struct {
	ToolCallID       string
	ParentToolCallID string
	ToolName         string
	ExecutionID      string
	PostRef          string
	ExecEvidence     MutationEvidence
}

// HistoryToolCallRef records body-free attribution for one top-level tool call within an answered_seq
// group. ExecutionID, PostRef and ExecEvidence come strictly from a top-level execution whose persisted
// ToolCallID matches this call (never inferred from tool name or order); Nested holds callback
// executions whose persisted ParentToolCallID matches this call (ADR-0024 R4-01).
type HistoryToolCallRef struct {
	ToolCallID    string
	Name          string
	AnsweredSeq   int64
	ExecutionID   string
	PostRef       string
	ExecEvidence  MutationEvidence
	DuplicateExec bool
	Nested        []HistoryExecutionRef
	ResultSeen    bool
	ResultUnknown bool
}

// HistoryGroupMeta holds lightweight body-free metadata for one atomic transcript group in the active
// external user turn (ADR-0024 §4.2, §4.6.6, F-02, R4-01). No message Content is retained here.
type HistoryGroupMeta struct {
	Seq                 int64
	LastSeq             int64
	Role                string
	Origin              string
	HasToolCalls        bool
	ExpectedCalls       int
	PairedResults       int
	HasInterrupted      bool
	HasImportedTool     bool
	HasDebugToolCall    bool
	AnsweredSeq         int64
	ToolCallID          string
	PrimaryParentCallID string
	PrimaryToolName     string
	ExecutionID         string
	PrimaryPostRef      string
	GateFeedback        string
	ToolCalls           []HistoryToolCallRef
	UnboundExecutions   []HistoryExecutionRef
	MutationEvidence    MutationEvidence
}

// runTranscript is the source of a run's request windows (design §5) and its run memory (§4.6).
//
// transcript holds only the bounded tail of rows (within maxContext permanent message tokens) from
// TaskState.windowStartSeq on, oldest first, with their seqs. Leading groups that no window can
// include are dropped from memory; trimmed counts them, so dropped-group counts still cover everything
// from windowStartSeq.
//
// historyGroups retains body-free HistoryGroupMeta for the active external user turn (bounded by
// MaxInMemoryHistoryGroups, falling back to SQLite streaming when historyOverflowed is true) so live
// runs and cold Resumes compute bit-identical repair floors without retaining unbounded message bodies.
//
// transcriptCap is the transcript budget a capacity retry left for a model; it holds until the run
// ends (design §5).
//
// windowStarts holds, for each base whose last answered request left groups out, the first row of that
// request's window. Only a matching last answered window can seed it at Start. A committed handoff,
// a changed working limit or a new fold starts a new suffix. Never restore the live turn or its Echo.
//
// turn is the run memory of the current turn: for each assistant row this run produced after the
// last user row, the model that produced it and the echo the adapter returned with it. It is never
// written anywhere and goes when the run returns. A user row ends the turn and empties it, so it holds
// at most one turn of the transcript in memory; the window counts an entry's echo toward its row
// (Entry.EchoTokens) only while the entry is in it.
type runTranscript struct {
	marks             session.ContextState
	transcript        []window.Entry
	trimmed           int
	lastUpdate        int64 // one past the latest absolute update or unavailable note_write at Start
	transcriptCap     map[config.ModelRef]int
	calibration       map[config.ModelRef]window.Calibration
	windowStarts      map[windowBase]int64
	maxPhysical       int
	prior             answeredHistory
	locators          historyLocators // bounded metadata from bodies already released by groups
	turn              map[int64]turnEntry
	mutations         map[int64]MutationEvidence
	historyGroups     []HistoryGroupMeta
	historyOverflowed bool
	baseSM            repairStateMachine
	hasBaseSM         bool
	loadExecsBySeq    map[int64][]session.AnsweredExecutionSummary
	latestUserSeq     int64
	latestUserSet     bool
	// Keep these floors even if a trim or runtime notice hides the input.
	pendingUser   int64              // one past the latest unanswered external prompt
	pendingTool   int64              // one past the assistant that issued the unread tool group
	pendingImage  int64              // one past the first unanswered image row
	pendingSteer  int64              // one past the earliest unread steer in the physical window
	retiredSteers []protocol.Message // unread user inputs outside the window, pinned until an accepted answer
}

type turnEntry struct {
	model config.ModelRef
	echo  protocol.Echo
	// prefix is the digest of the request the row answered and first the oldest row of its window; a
	// prefix-bound echo is sent only behind it.
	prefix prefixDigest
	first  int64
}

type prefixDigest [sha256.Size]byte

// windowBase is what the transcript of a request follows, apart from the Task State: the model and the
// digest of the tools and system messages. Another base shares no cached prefix, so it has its own start.
type windowBase struct {
	model config.ModelRef
	head  prefixDigest
}

func newWindowBase(model config.ModelRef, tools []protocol.ToolSpec, system []protocol.Message) windowBase {
	chain := prefixChain(tools, system)
	return windowBase{model: model, head: chain[len(chain)-1]}
}

// heldStart returns the first row of the last answered window behind the same base, -1 when it left
// nothing out.
func (r *run) heldStart(model config.ModelRef, tools []protocol.ToolSpec, system []protocol.Message) int64 {
	if r == nil || len(r.windowStarts) == 0 {
		return -1
	}
	if first, ok := r.windowStarts[newWindowBase(model, tools, system)]; ok {
		return first
	}
	return -1
}

// holdWindow records the window of an answered request. A window without a hold (floor relaxation) says
// nothing about where the next one should start.
func (r *run) holdWindow(base windowBase, answered window.Result) {
	switch {
	case answered.Held == nil:
	case answered.Dropped == 0:
		delete(r.windowStarts, base)
	default:
		if r.windowStarts == nil {
			r.windowStarts = map[windowBase]int64{}
		}
		r.windowStarts[base] = answered.FirstSeq
	}
}

// prefixChain returns the digest of what a request sends before each of its messages and, last, of the
// whole request: the tools, then the messages. Echo is not part of it.
func prefixChain(tools []protocol.ToolSpec, messages []protocol.Message) []prefixDigest {
	raw, _ := json.Marshal(tools)
	sum := prefixDigest(sha256.Sum256(raw))
	chain := make([]prefixDigest, 1, len(messages)+1)
	chain[0] = sum
	for _, m := range messages {
		raw, _ := json.Marshal(m)
		h := sha256.New()
		h.Write(sum[:])
		h.Write(raw)
		h.Sum(sum[:0])
		chain = append(chain, sum)
	}
	return chain
}

// bindEcho records the request the row at seq answered and forgets the echoes that request could not
// carry: what came before them changed, so no later request can carry them either.
func (r *run) bindEcho(seq int64, prefix prefixDigest, first int64, stale []int64) {
	if e, ok := r.turn[seq]; ok {
		e.prefix, e.first = prefix, first
		r.turn[seq] = e
	}
	if len(stale) == 0 {
		return
	}
	for i := range r.transcript {
		row := &r.transcript[i]
		if e, ok := r.turn[row.Seq]; ok && slices.Contains(stale, row.Seq) {
			row.EchoTokens, e.echo = 0, protocol.Echo{} // the producer stays: the turn rule reads it
			r.turn[row.Seq] = e
		}
	}
}

// load streams the transcript from the run's windowStartSeq, trims full-body entries to maxContext on
// the fly so message bodies never grow unboundedly in RAM, and populates causal MutationEvidence on
// the active turn's HistoryGroupMeta (including settled prefixes folded into baseSM during load).
// The rows at withheld seqs (sorted) are read with their content withheld: they carry content of a
// revoked source (window.Withhold).
func (r *run) load(ctx context.Context, store Store, sessionID string, withheld []int64, maxContext int) error {
	return r.loadBatch(ctx, store, sessionID, withheld, maxContext, 128)
}

func (r *run) loadBatch(ctx context.Context, store Store, sessionID string, withheld []int64, maxContext, batch int) error {
	r.maxPhysical = maxContext
	if inbox, ok := store.(SteerStore); ok {
		remaining := maxContext
		seq, err := inbox.ReadSteerFloor(ctx, sessionID, r.ts.WindowStartSeq, func(seq int64, m protocol.Message) error {
			if _, revoked := slices.BinarySearch(withheld, seq); revoked {
				return session.ErrFenced
			}
			if maxContext > 0 {
				remaining -= window.Estimate(m)
				if remaining < 0 {
					return window.ErrOverflow
				}
			}
			r.retiredSteers = append(r.retiredSteers, m)
			return nil
		})
		if err != nil {
			return err
		}
		r.pendingSteer = seq + 1
	}
	if reader, ok := store.(contextMarkStore); ok {
		state, err := reader.ContextMarks(ctx, sessionID)
		if err != nil {
			return err
		}
		r.marks = state
	}
	folds := activeFolds(r.marks, r.ts.WindowStartSeq, withheld)
	summaries, err := store.ListAnsweredExecutions(ctx, sessionID, r.ts.WindowStartSeq)
	if err != nil {
		return err
	}
	bySeq := make(map[int64][]session.AnsweredExecutionSummary, len(summaries))
	for _, s := range summaries {
		bySeq[s.AnsweredSeq] = append(bySeq[s.AnsweredSeq], s)
	}
	r.loadExecsBySeq = bySeq
	defer func() { r.loadExecsBySeq = nil }()

	var tail loadedTail
	var pending map[string]bool
	next := r.ts.WindowStartSeq
	if err := store.Transcript(ctx, sessionID, r.ts.WindowStartSeq, func(seq int64, m protocol.Message) error {
		if seq != next {
			return window.ErrUnpaired
		}
		next++
		// Only track the location of an unavailable receipt, never its body.
		folded := len(folds) != 0 && seq >= folds[0].From
		_, revoked := slices.BinarySearch(withheld, seq)
		if r.epoch != nil && seq >= r.epoch.fromSeq && (session.IsContextDelta(m) ||
			(folded || revoked) && m.Role == "tool" && m.Name == toolNoteWrite) {
			r.lastUpdate = seq + 1
		}
		// Consume the raw causal stream even when the prompt retains only a
		// certificate. Never trim or buffer the interior of a physical interval.
		if folded {
			f := folds[0]
			if f.From < r.ts.WindowStartSeq || seq > f.Through || m.Origin != "" || len(m.Images) != 0 {
				return window.ErrUnpaired
			}
			// A certificate cannot conceal a gap or broken exchange. Retain
			// only the outstanding IDs of one raw group across callbacks.
			switch m.Role {
			case "assistant":
				if len(pending) != 0 || len(m.ToolCalls) == 0 {
					return window.ErrUnpaired
				}
				if pending == nil {
					pending = make(map[string]bool, len(m.ToolCalls))
				}
				for _, call := range m.ToolCalls {
					if call.ID == "" || pending[call.ID] {
						return window.ErrUnpaired
					}
					pending[call.ID] = true
				}
			case "tool":
				if !pending[m.ToolCallID] {
					return window.ErrUnpaired
				}
				delete(pending, m.ToolCallID)
			default:
				return window.ErrUnpaired
			}
			r.recordHistoryRow(seq, m)
			if seq < f.Through {
				return nil
			}
			if len(pending) != 0 {
				return window.ErrUnpaired
			}
			r.transcript = append(r.transcript, f.Entry())
			folds = folds[1:]
		} else {
			// Tool images are live only; never replay stored tool attachments.
			if m.Role == "tool" {
				m.Images = nil
			}
			if revoked {
				if r.pendingSteer != 0 && seq >= r.pendingSteer-1 && m.Origin == protocol.OriginSteer {
					// A tombstone is not proof of reading a host instruction.
					return session.ErrFenced
				}
				m = window.Withhold(m)
			}
			if session.IsContextDelta(m) && (r.epoch == nil || seq < r.epoch.fromSeq) {
				m.Content = session.RetiredContextDelta // other heads, including maintenance projections
			}
			r.appendRow(seq, m)
		}
		if maxContext > 0 && len(r.transcript)-tail.priced >= batch && !r.hasOpenTranscriptToolGroup() {
			return tail.extend(r, maxContext)
		}
		return nil
	}); err != nil {
		return err
	}
	if len(folds) != 0 {
		return window.ErrUnpaired
	}
	if maxContext > 0 && tail.priced < len(r.transcript) && !r.hasOpenTranscriptToolGroup() {
		if err := tail.extend(r, maxContext); err != nil {
			return err
		}
	}
	r.populateMutations(r.transcript, summaries)
	r.populateHistoryMutations(summaries)
	return nil
}

// priced is always a complete-group boundary. Physical continuity is checked
// by the streaming cursor, including rows inside folded intervals. Only new
// groups need pairing and pricing; the retained prefix is immutable during load.
type loadedTail struct {
	priced, tokens int
}

func (t *loadedTail) extend(r *run, maxContext int) error {
	fresh := r.transcript[t.priced:]
	if r.ts.ShakeBeforeSeq > 0 {
		if projected, changed := window.Shake(fresh, r.ts.ShakeBeforeSeq); changed {
			copy(fresh, projected)
		}
	}
	groups, err := window.Groups(fresh)
	if err != nil {
		return err
	}
	for _, group := range groups {
		t.tokens += groupPermanentTokens(group)
	}
	// As in groups, keep the first non-fitting group: it is the barrier
	// reported by Build and may become affordable after a projection change.
	rows := 0
	for t.tokens > maxContext {
		n := 1
		if m := &r.transcript[rows].Msg; m.Role == "assistant" {
			n += len(m.ToolCalls)
		}
		oldest := r.transcript[rows : rows+n]
		cost := groupPermanentTokens(oldest)
		if t.tokens-cost <= maxContext {
			break
		}
		t.tokens -= cost
		// A later fold can reclaim this group. If an intervening host edit
		// deleted the note, even equality with the old head needs a correction.
		if r.epoch != nil && oldest[0].Seq >= r.epoch.fromSeq {
			for _, row := range oldest[1:] {
				if row.Msg.Name == toolNoteWrite {
					r.lastUpdate = max(r.lastUpdate, row.Seq+1)
				}
			}
		}
		r.locators.collect(oldest)
		r.trimmed++
		rows += n
	}
	if rows != 0 {
		r.discardRows(rows)
	}
	t.priced = len(r.transcript)
	return nil
}

func (r *run) hasOpenTranscriptToolGroup() bool {
	for i := len(r.transcript) - 1; i >= 0; i-- {
		m := r.transcript[i].Msg
		if m.Role == "tool" {
			continue
		}
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			answered := len(r.transcript) - 1 - i
			return answered < len(m.ToolCalls)
		}
		return false
	}
	return false
}

// refreshGroupMutation recomputes causal MutationEvidence for answeredSeq from persisted execution
// summaries across both HistoryGroupMeta and any retained full-body transcript entry.
func (r *run) refreshGroupMutation(ctx context.Context, store Store, sessionID string, answeredSeq int64) error {
	summaries, err := store.ListAnsweredExecutions(ctx, sessionID, answeredSeq)
	if err != nil {
		return err
	}
	var matching []session.AnsweredExecutionSummary
	for _, s := range summaries {
		if s.AnsweredSeq == answeredSeq {
			matching = append(matching, s)
		}
	}
	for i := len(r.historyGroups) - 1; i >= 0; i-- {
		if r.historyGroups[i].HasToolCalls && r.historyGroups[i].AnsweredSeq == answeredSeq {
			applyExecutionSummariesToMeta(&r.historyGroups[i], matching)
			break
		}
	}
	for i := len(r.transcript) - 1; i >= 0; i-- {
		if r.transcript[i].Seq != answeredSeq {
			continue
		}
		assistant := r.transcript[i].Msg
		var toolRows []protocol.Message
		for j := i + 1; j < len(r.transcript) && r.transcript[j].Msg.Role == "tool"; j++ {
			toolRows = append(toolRows, r.transcript[j].Msg)
		}
		if r.mutations == nil {
			r.mutations = map[int64]MutationEvidence{}
		}
		r.mutations[answeredSeq] = aggregateGroupMutation(assistant, toolRows, matching)
		return nil
	}
	return nil
}

func (r *run) populateMutations(entries []window.Entry, summaries []session.AnsweredExecutionSummary) {
	if r.mutations == nil {
		r.mutations = map[int64]MutationEvidence{}
	}
	bySeq := make(map[int64][]session.AnsweredExecutionSummary)
	for _, s := range summaries {
		bySeq[s.AnsweredSeq] = append(bySeq[s.AnsweredSeq], s)
	}
	for i := 0; i < len(entries); {
		e := entries[i]
		if e.Msg.Role != "assistant" || len(e.Msg.ToolCalls) == 0 {
			i++
			continue
		}
		j := i + 1
		var toolRows []protocol.Message
		for ; j < len(entries) && entries[j].Msg.Role == "tool"; j++ {
			toolRows = append(toolRows, entries[j].Msg)
		}
		r.mutations[e.Seq] = aggregateGroupMutation(e.Msg, toolRows, bySeq[e.Seq])
		i = j
	}
}

func (r *run) populateHistoryMutations(summaries []session.AnsweredExecutionSummary) {
	if len(r.historyGroups) == 0 {
		return
	}
	bySeq := make(map[int64][]session.AnsweredExecutionSummary, len(summaries))
	for _, s := range summaries {
		bySeq[s.AnsweredSeq] = append(bySeq[s.AnsweredSeq], s)
	}
	for i := range r.historyGroups {
		if r.historyGroups[i].HasToolCalls {
			applyExecutionSummariesToMeta(&r.historyGroups[i], bySeq[r.historyGroups[i].AnsweredSeq])
		}
	}
}

// ExecutionName recovers the operation from the stored wire call without
// consulting current grants or activating the extension during replay.
func ExecutionName(call protocol.ToolCall) string {
	if call.Name != toolset.ToolUseExtension {
		return call.Name
	}
	args, _ := parseToolArguments(call.Arguments)
	name, _ := toolset.ResolveExtension(call.Name, args)
	return name
}

func buildAssistantHistoryMeta(seq int64, m protocol.Message) HistoryGroupMeta {
	meta := HistoryGroupMeta{
		Seq:              seq,
		LastSeq:          seq,
		Role:             "assistant",
		Origin:           m.Origin,
		AnsweredSeq:      -1,
		MutationEvidence: MutationNone,
	}
	if len(m.ToolCalls) == 0 {
		return meta
	}
	calls := make([]HistoryToolCallRef, len(m.ToolCalls))
	hasDebug := false
	for i, tc := range m.ToolCalls {
		name := ExecutionName(tc)
		calls[i] = HistoryToolCallRef{
			ToolCallID:  tc.ID,
			Name:        name,
			AnsweredSeq: seq,
		}
		if strings.HasPrefix(name, "debug_") {
			hasDebug = true
		}
	}
	meta.HasToolCalls = true
	meta.ExpectedCalls = len(m.ToolCalls)
	meta.HasDebugToolCall = hasDebug
	meta.AnsweredSeq = seq
	meta.ToolCalls = calls
	meta.MutationEvidence = MutationUnknown
	bindPrimaryToolCall(&meta)
	return meta
}

// toolCallEvidence is the three-valued evidence of top-level tool call i on its own (combining its
// exact top-level execution and any nested callback executions bound by ParentToolCallID) under
// Unknown > Proven > None (ADR-0024 R3-03, R4-01).
func (meta *HistoryGroupMeta) toolCallEvidence(i int) MutationEvidence {
	c := meta.ToolCalls[i]
	if meta.Origin == protocol.OriginImported || strings.HasPrefix(c.Name, "debug_") || !c.ResultSeen || c.ResultUnknown || c.DuplicateExec {
		return MutationUnknown
	}
	hasProven := false
	switch c.ExecEvidence {
	case MutationUnknown:
		return MutationUnknown
	case MutationProven:
		hasProven = true
	}
	for _, n := range c.Nested {
		switch n.ExecEvidence {
		case MutationUnknown:
			return MutationUnknown
		case MutationProven:
			hasProven = true
		}
	}
	if hasProven {
		return MutationProven
	}
	return MutationNone
}

// bindPrimaryToolCall points the group's causal attribution (ToolCallID, PrimaryParentCallID,
// PrimaryToolName, ExecutionID, PrimaryPostRef) at the exact execution or call whose evidence explains
// the group's MutationEvidence (ADR-0024 R3-03, R4-01):
//   - a matched top-level call with its own execution binds that call's identity;
//   - a matched top-level call whose evidence comes from a nested callback execution binds that nested
//     execution's own ToolCallID, ToolName, ExecutionID, PostRef, AND ParentToolCallID;
//   - when group Unknown comes solely from an execution with missing or unmatched ToolCallID, ToolCallID
//     stays explicitly empty rather than falling back to another call.
func bindPrimaryToolCall(meta *HistoryGroupMeta) {
	if len(meta.ToolCalls) == 0 && len(meta.UnboundExecutions) == 0 {
		return
	}
	targetEv := meta.MutationEvidence
	for i := range meta.ToolCalls {
		if meta.toolCallEvidence(i) != targetEv {
			continue
		}
		c := meta.ToolCalls[i]
		rowForcedUnknown := targetEv == MutationUnknown &&
			(meta.Origin == protocol.OriginImported || strings.HasPrefix(c.Name, "debug_") || !c.ResultSeen || c.ResultUnknown || c.DuplicateExec)
		if rowForcedUnknown || (c.ExecutionID != "" && c.ExecEvidence == targetEv) {
			meta.ToolCallID = c.ToolCallID
			meta.PrimaryParentCallID = ""
			meta.PrimaryToolName = c.Name
			meta.ExecutionID = c.ExecutionID
			meta.PrimaryPostRef = c.PostRef
			return
		}
		for _, n := range c.Nested {
			if n.ExecEvidence == targetEv {
				meta.ToolCallID = n.ToolCallID
				meta.PrimaryParentCallID = n.ParentToolCallID
				meta.PrimaryToolName = n.ToolName
				meta.ExecutionID = n.ExecutionID
				meta.PrimaryPostRef = n.PostRef
				return
			}
		}
		meta.ToolCallID = c.ToolCallID
		meta.PrimaryParentCallID = ""
		meta.PrimaryToolName = c.Name
		meta.ExecutionID = c.ExecutionID
		meta.PrimaryPostRef = c.PostRef
		return
	}
	if len(meta.UnboundExecutions) > 0 {
		u := meta.UnboundExecutions[0]
		meta.ToolCallID = ""
		meta.PrimaryParentCallID = ""
		meta.PrimaryToolName = u.ToolName
		meta.ExecutionID = u.ExecutionID
		meta.PrimaryPostRef = u.PostRef
		return
	}
	c := meta.ToolCalls[0]
	meta.ToolCallID = c.ToolCallID
	meta.PrimaryParentCallID = ""
	meta.PrimaryToolName = c.Name
	meta.ExecutionID = c.ExecutionID
	meta.PrimaryPostRef = c.PostRef
}

func applyToolRowToHistoryMeta(meta *HistoryGroupMeta, seq int64, m protocol.Message) bool {
	if meta == nil || meta.Role != "assistant" || !meta.HasToolCalls {
		return false
	}
	matched := -1
	for i := range meta.ToolCalls {
		if meta.ToolCalls[i].ToolCallID == m.ToolCallID {
			matched = i
			break
		}
	}
	if matched < 0 {
		return false
	}
	if seq > meta.LastSeq {
		meta.LastSeq = seq
	}
	meta.PairedResults++
	meta.ToolCalls[matched].ResultSeen = true
	if m.Origin == protocol.OriginToolInterrupted {
		meta.HasInterrupted = true
		meta.ToolCalls[matched].ResultUnknown = true
	}
	if m.Origin == protocol.OriginImported {
		meta.HasImportedTool = true
		meta.ToolCalls[matched].ResultUnknown = true
	}
	meta.MutationEvidence = aggregateHistoryGroupMutation(*meta, nil)
	bindPrimaryToolCall(meta)
	return true
}

func uniqueTopLevelCallIndexes(calls []HistoryToolCallRef) map[string]int {
	idxByID := make(map[string]int, len(calls))
	for i, c := range calls {
		if c.ToolCallID == "" {
			continue
		}
		if _, dup := idxByID[c.ToolCallID]; dup {
			idxByID[c.ToolCallID] = -1
			continue
		}
		idxByID[c.ToolCallID] = i
	}
	return idxByID
}

func applyExecutionSummariesToMeta(meta *HistoryGroupMeta, execs []session.AnsweredExecutionSummary) {
	if meta == nil || !meta.HasToolCalls {
		return
	}
	meta.UnboundExecutions = nil
	for i := range meta.ToolCalls {
		meta.ToolCalls[i].ExecutionID = ""
		meta.ToolCalls[i].PostRef = ""
		meta.ToolCalls[i].ExecEvidence = ""
		meta.ToolCalls[i].DuplicateExec = false
		meta.ToolCalls[i].Nested = nil
	}
	idxByID := uniqueTopLevelCallIndexes(meta.ToolCalls)
	seenNestedID := make(map[string]bool)
	for _, ex := range execs {
		ev := classifyExecutionSummary(ex)
		recordUnbound := func() {
			meta.UnboundExecutions = append(meta.UnboundExecutions, HistoryExecutionRef{
				ToolName:     ex.ToolName,
				ExecutionID:  ex.ExecutionID,
				PostRef:      ex.PostRef,
				ExecEvidence: MutationUnknown,
			})
		}
		if ex.ToolCallID == "" {
			recordUnbound()
			continue
		}
		if ex.ParentToolCallID == "" {
			idx, ok := idxByID[ex.ToolCallID]
			if !ok || idx < 0 || meta.ToolCalls[idx].Name != ex.ToolName {
				recordUnbound()
				continue
			}
			if meta.ToolCalls[idx].ExecutionID != "" {
				meta.ToolCalls[idx].DuplicateExec = true
				meta.ToolCalls[idx].ExecEvidence = MutationUnknown
				continue
			}
			meta.ToolCalls[idx].ExecutionID = ex.ExecutionID
			meta.ToolCalls[idx].PostRef = ex.PostRef
			meta.ToolCalls[idx].ExecEvidence = ev
			continue
		}
		if ex.ToolCallID == ex.ParentToolCallID || seenNestedID[ex.ToolCallID] {
			recordUnbound()
			continue
		}
		parentIdx, ok := idxByID[ex.ParentToolCallID]
		if !ok || parentIdx < 0 {
			recordUnbound()
			continue
		}
		seenNestedID[ex.ToolCallID] = true
		meta.ToolCalls[parentIdx].Nested = append(meta.ToolCalls[parentIdx].Nested, HistoryExecutionRef{
			ToolCallID:       ex.ToolCallID,
			ParentToolCallID: ex.ParentToolCallID,
			ToolName:         ex.ToolName,
			ExecutionID:      ex.ExecutionID,
			PostRef:          ex.PostRef,
			ExecEvidence:     ev,
		})
	}
	meta.MutationEvidence = aggregateHistoryGroupMutation(*meta, execs)
	bindPrimaryToolCall(meta)
}

func (r *run) foldSettledHistoryPrefix() {
	foldN := min(historyFoldBatchGroups, len(r.historyGroups))
	if foldN <= 0 {
		return
	}
	if !r.hasBaseSM {
		r.baseSM = newRepairStateMachine()
		r.hasBaseSM = true
	}
	for i := 0; i < foldN; i++ {
		if r.loadExecsBySeq != nil && r.historyGroups[i].HasToolCalls {
			applyExecutionSummariesToMeta(&r.historyGroups[i], r.loadExecsBySeq[r.historyGroups[i].AnsweredSeq])
		}
		r.baseSM.step(r.historyGroups[i])
	}
	n := copy(r.historyGroups, r.historyGroups[foldN:])
	clear(r.historyGroups[n:])
	r.historyGroups = r.historyGroups[:n]
	r.historyOverflowed = true
}

func (r *run) pushHistoryGroup(meta HistoryGroupMeta) {
	if len(r.historyGroups) >= MaxInMemoryHistoryGroups {
		r.foldSettledHistoryPrefix()
	}
	r.historyGroups = append(r.historyGroups, meta)
}

// Notices can displace even the last tool exchange from the bounded tail.
// Keep its physical floor through cuts, capacity retries and repair relaxation.
func (r *run) unseenInput() int64 {
	progress := minPositiveSeq(r.pendingUser-1, r.pendingTool-1)
	return minPositiveSeq(progress, minPositiveSeq(r.pendingImage-1, r.pendingSteer-1))
}

// A model switch ends Echo without replacing progress. A completion refusal
// is itself an atomic repair step, even though it does not end Echo.
func progressInput(m protocol.Message) bool {
	return m.Origin == protocol.OriginCompletionBlocked || m.Origin != protocol.OriginTurn && protocol.EndsEcho(m)
}

func (r *run) recordHistoryRow(seq int64, m protocol.Message) {
	switch m.Role {
	case "user":
		if progressInput(m) {
			r.pendingTool = 0
		}
		if len(m.Images) > 0 && r.pendingImage == 0 {
			r.pendingImage = seq + 1
		}
		// Resume starts a new Run and import marks the preceding rows as
		// history. Neither boundary releases an unread image or steer.
		if m.Origin == "" || m.Origin == protocol.OriginResume || m.Origin == protocol.OriginImported {
			r.pendingUser = seq + 1
		}
		if m.Origin == "" || m.Origin == protocol.OriginImported {
			r.latestUserSeq = seq
			r.latestUserSet = true
			clear(r.historyGroups)
			r.historyGroups = r.historyGroups[:0]
			r.historyOverflowed = false
			r.baseSM = newRepairStateMachine()
			r.hasBaseSM = false
		}
		gateFeedback := ""
		if m.Origin == protocol.OriginCompletionBlocked {
			gateFeedback = m.Content
		}
		r.pushHistoryGroup(HistoryGroupMeta{
			Seq:              seq,
			LastSeq:          seq,
			Role:             "user",
			Origin:           m.Origin,
			AnsweredSeq:      -1,
			GateFeedback:     gateFeedback,
			MutationEvidence: MutationNone,
		})
	case "assistant":
		r.pendingUser, r.pendingImage, r.pendingTool = 0, 0, 0
		if len(m.ToolCalls) != 0 {
			r.pendingTool = seq + 1
		}
		r.pushHistoryGroup(buildAssistantHistoryMeta(seq, m))
	case "tool":
		if len(r.historyGroups) == 0 {
			return
		}
		applyToolRowToHistoryMeta(&r.historyGroups[len(r.historyGroups)-1], seq, m)
	}
}

// appendRow records a row, read at load or written by the run, so the next window sees it. A row that
// opens a new turn (endsEcho) drops the previous turn's echo, which no longer counts toward its rows.
func (r *run) appendRow(seq int64, m protocol.Message) {
	// Steers, job/worker notifications and gate corrections change the next
	// request, including when they arrive during admission or a debug pause.
	// A model switch ends Echo, not the sequence of settled tool batches.
	if m.Role == "user" && m.Origin != protocol.OriginRepeatedSteps && m.Origin != protocol.OriginTurn {
		r.repetition.reset()
	}
	if protocol.EndsEcho(m) && len(r.turn) > 0 {
		for i := len(r.transcript) - 1; i >= 0 && !protocol.EndsEcho(r.transcript[i].Msg); i-- {
			r.transcript[i].EchoTokens = 0
		}
		clear(r.turn)
	}
	r.transcript = append(r.transcript, window.Entry{Seq: seq, Msg: m})
	r.recordHistoryRow(seq, m)
}

// appendAssistant records an assistant row this run received from model, with its echo.
func (r *run) appendAssistant(seq int64, m protocol.Message, model config.ModelRef, echo protocol.Echo) {
	r.retiredSteers = nil
	r.transcript = append(r.transcript, window.Entry{Seq: seq, Msg: m, EchoTokens: echo.Tokens()})
	if r.turn == nil {
		r.turn = map[int64]turnEntry{}
	}
	r.turn[seq] = turnEntry{model: model, echo: echo}
	r.recordHistoryRow(seq, m)
}

// turnRows is what the turn rule reads: the rows after the last one that ends a turn (endsEcho), each
// assistant row with the model that produced it in this run, or "" when this run did not. A user row
// among them is one the runtime wrote inside the turn.
func (r *run) turnRows() []TurnRow {
	start := len(r.transcript)
	for start > 0 && !protocol.EndsEcho(r.transcript[start-1].Msg) {
		start--
	}
	if start == len(r.transcript) {
		return nil
	}
	rows := make([]TurnRow, 0, len(r.transcript)-start)
	for _, e := range r.transcript[start:] {
		row := TurnRow{Role: e.Msg.Role, Internal: e.Msg.Role == "user"}
		if e.Msg.Role == "assistant" {
			row.Producer = r.turn[e.Seq].model
		}
		rows = append(rows, row)
	}
	return rows
}

// requestEcho is ProviderRequest.Echo for built, a window of transcript: aligned with its
// messages, it holds the echo of each current-turn assistant row target produced in this run. The
// window's transcript rows are the contiguous suffix from built.FirstSeq and end its messages (I4).
// nil when there is none.
func (r *run) requestEcho(built window.Result, target config.ModelRef) []protocol.Echo {
	echo, _ := r.requestEchoFrom(r.transcript, built, nil, target, r.view.forWindow(built))
	return echo
}

// stale names the rows whose echo is bound to a prefix this request no longer has. A bound echo without
// tokens was left out of the window (projectWithEcho).
func (r *run) requestEchoFrom(transcript []window.Entry, built window.Result, tools []protocol.ToolSpec, target config.ModelRef, view runView) (out []protocol.Echo, stale []int64) {
	if len(r.turn) == 0 || built.FirstSeq < 0 {
		return nil, nil
	}
	var chain []prefixDigest
	// Walk physical IDs, not lengths: a single slot can cover many raw
	// rows, including an assistant with an echo at the same starting ID.
	j := len(transcript) - 1
	for i := len(built.Seqs) - 1; i >= 0; i-- {
		seq := built.Seqs[i]
		if seq < 0 || protocol.EndsEcho(built.Messages[i]) {
			break
		}
		if built.Messages[i].Role != "assistant" {
			continue
		}
		for j >= 0 && transcript[j].Seq > seq {
			j--
		}
		if j < 0 || transcript[j].Seq != seq || transcript[j].Through != 0 {
			continue
		}
		e := transcript[j]
		t, ok := r.turn[e.Seq]
		if !ok || t.model != target || t.echo.IsZero() {
			continue
		}
		if t.echo.PrefixBound() {
			if chain == nil {
				messages, _ := view.wire(built, nil)
				chain = prefixChain(tools, messages)
			}
			// Echo stays aligned with physical rows until wire expands both arrays together.
			pos := i
			for _, item := range view.items {
				if item.after < e.Seq {
					pos++
				}
			}
			if e.EchoTokens == 0 || chain[pos] != t.prefix {
				stale = append(stale, e.Seq)
				continue
			}
		}
		if out == nil {
			out = make([]protocol.Echo, len(built.Messages))
		}
		out[i] = t.echo
	}
	slices.Reverse(stale)
	return out, stale
}

// boundEcho reports whether the row at seq holds a prefix-bound echo, and the first row of the window that
// request had.
func (r *run) boundEcho(seq int64) (first int64, ok bool) {
	if r == nil {
		return 0, false
	}
	t := r.turn[seq]
	return t.first, t.echo.PrefixBound()
}

func (r *run) hasBoundEcho(target config.ModelRef) bool {
	for _, row := range r.turn {
		if row.model == target && row.echo.PrefixBound() {
			return true
		}
	}
	return false
}

// boundEchoStarts lists the first rows of the windows the prefix-bound echoes counted in transcript belong
// to, that of the newest echo first.
func (r *run) boundEchoStarts(transcript []window.Entry) (starts []int64) {
	for i := len(transcript) - 1; i >= 0; i-- {
		if transcript[i].EchoTokens == 0 {
			continue
		}
		if first, ok := r.boundEcho(transcript[i].Seq); ok && !slices.Contains(starts, first) {
			starts = append(starts, first)
		}
	}
	return starts
}

// unreadSeq returns where the rows no answered request has carried start: at the newest assistant row,
// whose results and all that follows came after its request, else at the first row. -1 for no transcript.
func unreadSeq(transcript []window.Entry) int64 {
	for i := len(transcript) - 1; i >= 0; i-- {
		if i == 0 || transcript[i].Msg.Role == "assistant" {
			return transcript[i].Seq
		}
	}
	return -1
}

// suffixTokens charges the complete group containing floor, including its
// aligned Echo. A negative floor imposes no suffix requirement.
func suffixTokens(groups [][]window.Entry, floor int64) int {
	if floor < 0 {
		return 0
	}
	n := 0
	for i := len(groups) - 1; i >= 0; i-- {
		g := groups[i]
		if g[len(g)-1].Last() < floor {
			break
		}
		n += window.GroupTokens(g)
	}
	return n
}

// clearEcho returns transcript without the echo tokens of the rows drop names, itself when there are none.
func clearEcho(transcript []window.Entry, drop func(seq int64) bool) (out []window.Entry, cleared bool) {
	out = transcript
	for i, e := range transcript {
		if e.EchoTokens == 0 || !drop(e.Seq) {
			continue
		}
		if !cleared {
			out, cleared = slices.Clone(transcript), true
		}
		out[i].EchoTokens = 0
	}
	return out, cleared
}

// echoTokensFor returns transcript counting only the echo a request to target carries: a row another
// model produced before a user row keeps its entry in run memory but is never sent to target.
func (r *run) echoTokensFor(transcript []window.Entry, target config.ModelRef) []window.Entry {
	if r == nil {
		return transcript
	}
	var out []window.Entry
	for i, e := range transcript {
		t, known := r.turn[e.Seq]
		if e.EchoTokens == 0 || !known || t.model == target {
			continue
		}
		if out == nil {
			out = slices.Clone(transcript)
		}
		out[i].EchoTokens = 0
	}
	if out == nil {
		return transcript
	}
	return out
}

// Keep at most 64 MiB of live encoded tool pixels, newest receipts first.
// Tile prices bound context, not RAM: tiny canvases can have large metadata.
// Never release user attachments or modify the durable text summary.
func (r *run) attachToolImages(images []protocol.Image) {
	r.transcript[len(r.transcript)-1].Msg.Images = images
	remaining := 64 << 20
	for i := len(r.transcript) - 1; i >= 0; i-- {
		m := &r.transcript[i].Msg
		if m.Role != "tool" {
			continue
		}
		for _, image := range m.Images {
			remaining -= len(image.Data)
		}
		if remaining < 0 {
			m.Images = nil
		}
	}
}

// A text-only fallback can still use the durable tool summary. Do not
// mutate the run's copy: a later vision attempt may need the attachment.
func withoutToolImages(transcript []window.Entry) []window.Entry {
	var out []window.Entry
	for i, e := range transcript {
		if e.Msg.Role != "tool" || len(e.Msg.Images) == 0 {
			continue
		}
		if out == nil {
			out = slices.Clone(transcript)
		}
		out[i].Msg.Images = nil
	}
	if out != nil {
		return out
	}
	return transcript
}

// groupPermanentTokens is the least g costs in any request: without echoes, and with its Task State updates
// retired, as behind the current block.
func groupPermanentTokens(g []window.Entry) int {
	cost := 0
	for i := range g {
		g[i].CacheText()
		e := g[i]
		if e.Msg.Role == "tool" {
			e.Msg.Images = nil
		} else if session.IsContextDelta(e.Msg) {
			e.SetContent(session.RetiredContextDelta)
		}
		cost += e.MessageTokens()
	}
	return cost
}

// groups splits the transcript into window groups after dropping leading full-body groups whose
// permanent message token suffix exceeds maxContext: no request can hold them. Repair floor tracking lives in body-free
// HistoryGroupMeta (F-02), so message bodies are never retained past maxContext.
func (r *run) groups(maxContext int) ([][]window.Entry, error) {
	// A committed shake is part of the durable view on both live and cold runs.
	// Release the old bodies before pricing the bounded tail; keeping them and
	// counting just their metadata would defeat the memory bound. The original
	// receipts remain in the store for a subsequent handoff.
	if r.ts.ShakeBeforeSeq > 0 {
		r.transcript, _ = window.Shake(r.transcript, r.ts.ShakeBeforeSeq)
	}
	groups, err := window.Groups(r.transcript)
	if err != nil {
		return nil, err
	}
	if maxContext <= 0 {
		return groups, nil
	}
	keep, used := 0, 0
	for k := len(groups) - 1; k >= 0; k-- {
		used += groupPermanentTokens(groups[k])
		if used > maxContext {
			keep = k
			break
		}
	}
	if keep == 0 {
		return groups, nil
	}
	rows := 0
	for _, g := range groups[:keep] {
		r.locators.collect(g)
		rows += len(g)
	}
	r.discardRows(rows)
	r.trimmed += keep
	return groups[keep:], nil
}

func (r *run) discardRows(rows int) {
	clear(r.transcript[:rows])
	r.transcript = r.transcript[rows:]
	n := len(r.transcript)
	for seq := range r.turn {
		if n == 0 || seq < r.transcript[0].Seq {
			delete(r.turn, seq)
		}
	}
	for seq := range r.mutations {
		if n == 0 || seq < r.transcript[0].Seq {
			delete(r.mutations, seq)
		}
	}
}

func nextTranscriptSeq(rows []window.Entry) int64 {
	if len(rows) == 0 {
		return 0
	}
	return rows[len(rows)-1].Last() + 1
}

// Find the group a proposed tail must not displace. A physical fold is a
// group in its own right; tool rows belong to their issuing assistant.
func newestGroupSeq(rows []window.Entry) int64 {
	for i := len(rows) - 1; i >= 0; i-- {
		row := &rows[i]
		if row.Through != 0 || row.Msg.Role == "assistant" || progressInput(row.Msg) {
			return row.Seq
		}
	}
	return -1
}

// previewRows assigns sequences only on this projection. A task notice can
// advance the durable tip between admission attempts, and re-anchoring drops
// the proposed delta altogether. OriginTurn always follows any needed update.
func (c canonicalStepInput) previewRows(rows []window.Entry) ([]window.Entry, []session.RuntimeRow) {
	if c.pending == nil && !c.turn {
		return rows, nil
	}
	n := 1
	if c.pending != nil && c.turn {
		n++
	}
	out := make([]window.Entry, len(rows), len(rows)+n)
	copy(out, rows)
	if c.turn {
		for i := len(out) - 1; i >= 0 && !protocol.EndsEcho(out[i].Msg); i-- {
			out[i].EchoTokens = 0
		}
	}
	tail := make([]session.RuntimeRow, 0, n)
	add := func(entry window.Entry) {
		entry.Seq = nextTranscriptSeq(out)
		out = append(out, entry)
		tail = append(tail, session.RuntimeRow{Seq: entry.Seq, Message: entry.Msg})
	}
	if c.pending != nil {
		add(*c.pending)
	}
	if c.turn {
		add(window.Entry{Msg: protocol.Message{Role: "user", Origin: protocol.OriginTurn, Content: protocol.TurnContent}})
	}
	return out, tail
}

func minPositiveSeq(a, b int64) int64 {
	switch {
	case a < 0:
		return b
	case b < 0:
		return a
	case a < b:
		return a
	default:
		return b
	}
}

// These admitted tools do not mutate workspace files. Notebook and Sentinel
// writes are local to the store and ineligible for callback or Experience replay.
var immutableNonMutatingAdmittedTools = map[string]bool{
	toolset.ToolShowCard: true, toolset.ToolProposeRoutine: true,
	toolset.ToolWorkspaceList: true, toolset.ToolWorkspaceDispatch: true, toolset.ToolWorkspaceSteer: true, toolset.ToolWorkspaceCancel: true,
	toolStartTask: true, toolSpawnSubagent: true, "notebook_update": true, toolProbe: true,
	"read_file": true, "list_dir": true, "find_files": true, "search_text": true,
	"read_skill": true, toolSelectMCP: true, "notebook_list": true, "notebook_read": true,
	"read_thread": true, "recall": true,
	"lsp_definition": true, "lsp_diagnostics": true, "lsp_document_symbols": true,
	"lsp_hover": true, "lsp_references": true, "lsp_workspace_symbols": true,
}

// ClassifyExecutionSummary maps one persisted execution summary to its deterministic three-valued
// causal MutationEvidence without consulting live tool configuration (ADR-0024 §4.6.5).
func ClassifyExecutionSummary(rec session.AnsweredExecutionSummary) MutationEvidence {
	return classifyExecutionSummary(rec)
}

func classifyExecutionSummary(rec session.AnsweredExecutionSummary) MutationEvidence {
	switch rec.ToolName {
	case "write_file", "replace_in_file", "apply_patch", "edit_lines":
		snapRef, seal := splitFilesSnapshotPostRef(rec.PostRef)
		if rec.Outcome == session.OutcomeComplete &&
			!rec.PreUnavailable &&
			hasPositiveFilesSnapshotRef(rec.PreRef) &&
			hasPositiveFilesSnapshotRef(snapRef) &&
			rec.Coverage == session.CoverageComplete {
			if seal == string(MutationProven) && rec.PreRef != snapRef {
				return MutationProven
			}
			if seal == string(MutationNone) && rec.PreRef == snapRef && rec.FileEdgeCount == 0 {
				return MutationNone
			}
		}
		return MutationUnknown
	}
	if immutableNonMutatingAdmittedTools[rec.ToolName] {
		if rec.FileEdgeCount == 0 && rec.Outcome != session.OutcomeUnknown && rec.Outcome != session.OutcomeAdmitted {
			return MutationNone
		}
		return MutationUnknown
	}
	return MutationUnknown
}

// AggregateHistoryGroupMutation computes the three-valued causal MutationEvidence of one body-free
// HistoryGroupMeta and its persisted execution summaries under Unknown > Proven > None.
func AggregateHistoryGroupMutation(meta HistoryGroupMeta, execs []session.AnsweredExecutionSummary) MutationEvidence {
	return aggregateHistoryGroupMutation(meta, execs)
}

func executionAssociatedWithCalls(rec session.AnsweredExecutionSummary, topNames map[string]string, dupTop map[string]bool) bool {
	if rec.ToolCallID == "" {
		return false
	}
	if rec.ParentToolCallID == "" {
		if dupTop[rec.ToolCallID] {
			return false
		}
		name, ok := topNames[rec.ToolCallID]
		return ok && name == rec.ToolName
	}
	if rec.ToolCallID == rec.ParentToolCallID || dupTop[rec.ParentToolCallID] {
		return false
	}
	_, ok := topNames[rec.ParentToolCallID]
	return ok
}

func aggregateHistoryGroupMutation(meta HistoryGroupMeta, execs []session.AnsweredExecutionSummary) MutationEvidence {
	if !meta.HasToolCalls {
		return MutationNone
	}
	if meta.PairedResults < meta.ExpectedCalls {
		return MutationUnknown
	}
	if meta.Origin == protocol.OriginImported || meta.HasInterrupted || meta.HasImportedTool || meta.HasDebugToolCall || len(meta.UnboundExecutions) > 0 {
		return MutationUnknown
	}
	for _, c := range meta.ToolCalls {
		if c.DuplicateExec {
			return MutationUnknown
		}
	}
	topNames := make(map[string]string, len(meta.ToolCalls))
	dupTop := make(map[string]bool)
	for _, c := range meta.ToolCalls {
		if c.ToolCallID == "" {
			continue
		}
		if _, exists := topNames[c.ToolCallID]; exists {
			dupTop[c.ToolCallID] = true
			continue
		}
		topNames[c.ToolCallID] = c.Name
	}
	seenTopExec := make(map[string]bool, len(execs))
	seenNestedExec := make(map[string]bool, len(execs))
	hasProven := false
	for _, rec := range execs {
		if !executionAssociatedWithCalls(rec, topNames, dupTop) {
			return MutationUnknown
		}
		if rec.ParentToolCallID == "" {
			if seenTopExec[rec.ToolCallID] {
				return MutationUnknown
			}
			seenTopExec[rec.ToolCallID] = true
		} else {
			if seenNestedExec[rec.ToolCallID] {
				return MutationUnknown
			}
			seenNestedExec[rec.ToolCallID] = true
		}
		switch classifyExecutionSummary(rec) {
		case MutationUnknown:
			return MutationUnknown
		case MutationProven:
			hasProven = true
		}
	}
	if len(execs) == 0 {
		for _, c := range meta.ToolCalls {
			switch c.ExecEvidence {
			case MutationUnknown:
				return MutationUnknown
			case MutationProven:
				hasProven = true
			}
			for _, n := range c.Nested {
				switch n.ExecEvidence {
				case MutationUnknown:
					return MutationUnknown
				case MutationProven:
					hasProven = true
				}
			}
		}
	}
	if hasProven {
		return MutationProven
	}
	return MutationNone
}

// AggregateGroupMutation combines the tool rows and execution summaries of one answered_seq group
// under the strict lattice Unknown > Proven > None (ADR-0024 §4.6.5, R4-01).
func AggregateGroupMutation(assistantMsg protocol.Message, toolRows []protocol.Message, execs []session.AnsweredExecutionSummary) MutationEvidence {
	return aggregateGroupMutation(assistantMsg, toolRows, execs)
}

func aggregateGroupMutation(assistantMsg protocol.Message, toolRows []protocol.Message, execs []session.AnsweredExecutionSummary) MutationEvidence {
	if len(toolRows) < len(assistantMsg.ToolCalls) {
		return MutationUnknown
	}
	if assistantMsg.Origin == protocol.OriginImported {
		return MutationUnknown
	}
	topNames := make(map[string]string, len(assistantMsg.ToolCalls))
	dupTop := make(map[string]bool)
	for _, tc := range assistantMsg.ToolCalls {
		name := ExecutionName(tc)
		if strings.HasPrefix(name, "debug_") {
			return MutationUnknown
		}
		if tc.ID == "" {
			continue
		}
		if _, exists := topNames[tc.ID]; exists {
			dupTop[tc.ID] = true
			continue
		}
		topNames[tc.ID] = name
	}
	for _, tr := range toolRows {
		if tr.Origin == protocol.OriginToolInterrupted || tr.Origin == protocol.OriginImported {
			return MutationUnknown
		}
	}
	seenTopExec := make(map[string]bool, len(execs))
	seenNestedExec := make(map[string]bool, len(execs))
	hasProven := false
	for _, rec := range execs {
		if !executionAssociatedWithCalls(rec, topNames, dupTop) {
			return MutationUnknown
		}
		if rec.ParentToolCallID == "" {
			if seenTopExec[rec.ToolCallID] {
				return MutationUnknown
			}
			seenTopExec[rec.ToolCallID] = true
		} else {
			if seenNestedExec[rec.ToolCallID] {
				return MutationUnknown
			}
			seenNestedExec[rec.ToolCallID] = true
		}
		switch classifyExecutionSummary(rec) {
		case MutationUnknown:
			return MutationUnknown
		case MutationProven:
			hasProven = true
		}
	}
	if hasProven {
		return MutationProven
	}
	return MutationNone
}

func causalRefFromMeta(g HistoryGroupMeta) CausalEvidenceRef {
	seq := g.AnsweredSeq
	if seq < 0 {
		seq = g.Seq
	}
	return CausalEvidenceRef{
		AnsweredSeq:      seq,
		ToolCallID:       g.ToolCallID,
		ParentToolCallID: g.PrimaryParentCallID,
		ToolName:         g.PrimaryToolName,
		ExecutionID:      g.ExecutionID,
		PostRef:          g.PrimaryPostRef,
		MutationEvidence: g.MutationEvidence,
	}
}

// repairStateMachine executes the forward-monotonic completion-gate repair automaton over a stream
// or slice of body-free HistoryGroupMeta entries (ADR-0024 §4.6.6, §7, F-02, R2-02).
// Value-only fields make copying repairStateMachine O(1) and completely free of slice/pointer aliasing.
type repairStateMachine struct {
	idx                      int
	userIdx                  int
	userSeq                  int64
	blockCount               int
	activeBlockIdx           int
	activeBlockSeq           int64
	activeGateFeedback       string
	activeProposalIdx        int
	activeProposalSeq        int64
	preBlockFloorIdx         int
	preBlockFloorSeq         int64
	hasPreBlockFloorRef      bool
	preBlockFloorRef         CausalEvidenceRef
	postBlockProven          bool
	postBlockProvenCount     int
	postBlockUnknownCount    int
	lastMutationWasUnknown   bool
	firstMutSincePrevIdx     int
	firstMutSincePrevSeq     int64
	hasFirstMutSincePrevRef  bool
	firstMutSincePrevRef     CausalEvidenceRef
	lastToolBeforeFirstIdx   int
	lastToolBeforeFirstSeq   int64
	hasLastToolBeforeFirst   bool
	lastToolBeforeFirstRef   CausalEvidenceRef
	lastAssistantIdx         int
	lastAssistantSeq         int64
	hasAssistantAfterBlocked bool
	causalProgressLen        int
	causalProgress           [MaxCausalProgressRefs]CausalEvidenceRef
}

func newRepairStateMachine() repairStateMachine {
	return repairStateMachine{
		userIdx:                -1,
		userSeq:                -1,
		activeBlockIdx:         -1,
		activeBlockSeq:         -1,
		activeProposalIdx:      -1,
		activeProposalSeq:      -1,
		preBlockFloorIdx:       -1,
		preBlockFloorSeq:       -1,
		firstMutSincePrevIdx:   -1,
		firstMutSincePrevSeq:   -1,
		lastToolBeforeFirstIdx: -1,
		lastToolBeforeFirstSeq: -1,
		lastAssistantIdx:       -1,
		lastAssistantSeq:       -1,
	}
}

func (sm *repairStateMachine) resetForExternalUser(idx int, seq int64) {
	*sm = newRepairStateMachine()
	sm.idx = idx + 1
	sm.userIdx = idx
	sm.userSeq = seq
}

func (sm *repairStateMachine) appendCausalProgress(ref CausalEvidenceRef) {
	if sm.causalProgressLen < MaxCausalProgressRefs {
		sm.causalProgress[sm.causalProgressLen] = ref
		sm.causalProgressLen++
		return
	}
	copy(sm.causalProgress[:], sm.causalProgress[1:])
	sm.causalProgress[MaxCausalProgressRefs-1] = ref
}

func (sm *repairStateMachine) step(g HistoryGroupMeta) {
	i := sm.idx
	if g.Role == "user" && (g.Origin == "" || g.Origin == protocol.OriginImported) {
		sm.resetForExternalUser(i, g.Seq)
		return
	}
	sm.idx++

	if g.Role == "assistant" {
		if sm.activeBlockIdx >= 0 {
			sm.hasAssistantAfterBlocked = true
		}
		if g.HasToolCalls {
			ev := g.MutationEvidence
			ref := causalRefFromMeta(g)
			if sm.activeBlockIdx == -1 {
				sm.lastToolBeforeFirstIdx = i
				sm.lastToolBeforeFirstSeq = g.Seq
				sm.hasLastToolBeforeFirst = true
				sm.lastToolBeforeFirstRef = ref
				if (ev == MutationProven || ev == MutationUnknown) && sm.preBlockFloorIdx == -1 {
					sm.preBlockFloorIdx = i
					sm.preBlockFloorSeq = g.Seq
					sm.hasPreBlockFloorRef = true
					sm.preBlockFloorRef = ref
				}
			} else if ev == MutationProven || ev == MutationUnknown {
				if sm.firstMutSincePrevIdx == -1 {
					sm.firstMutSincePrevIdx = i
					sm.firstMutSincePrevSeq = g.Seq
					sm.hasFirstMutSincePrevRef = true
					sm.firstMutSincePrevRef = ref
				}
				if ev == MutationProven {
					sm.postBlockProven = true
					sm.postBlockProvenCount++
					sm.lastMutationWasUnknown = false
				} else {
					sm.postBlockUnknownCount++
					sm.lastMutationWasUnknown = true
				}
				sm.appendCausalProgress(ref)
			}
			sm.lastAssistantIdx = i
			sm.lastAssistantSeq = g.Seq
			return
		}
		sm.lastAssistantIdx = i
		sm.lastAssistantSeq = g.Seq
		return
	}

	if g.Role == "user" && g.Origin == protocol.OriginCompletionBlocked {
		pIdx := i
		pSeq := g.Seq
		if sm.lastAssistantIdx > sm.userIdx {
			pIdx = sm.lastAssistantIdx
			pSeq = sm.lastAssistantSeq
		}
		if sm.activeBlockIdx == -1 {
			if sm.preBlockFloorIdx == -1 {
				switch {
				case sm.lastToolBeforeFirstIdx >= 0:
					sm.preBlockFloorIdx = sm.lastToolBeforeFirstIdx
					sm.preBlockFloorSeq = sm.lastToolBeforeFirstSeq
					sm.hasPreBlockFloorRef = sm.hasLastToolBeforeFirst
					sm.preBlockFloorRef = sm.lastToolBeforeFirstRef
				case sm.userIdx >= 0:
					sm.preBlockFloorIdx = sm.userIdx
					sm.preBlockFloorSeq = sm.userSeq
					sm.hasPreBlockFloorRef = false
					sm.preBlockFloorRef = CausalEvidenceRef{}
				default:
					sm.preBlockFloorIdx = pIdx
					sm.preBlockFloorSeq = pSeq
					sm.hasPreBlockFloorRef = false
					sm.preBlockFloorRef = CausalEvidenceRef{}
				}
			}
		} else if sm.postBlockProven && sm.firstMutSincePrevIdx >= 0 {
			sm.preBlockFloorIdx = sm.firstMutSincePrevIdx
			sm.preBlockFloorSeq = sm.firstMutSincePrevSeq
			sm.hasPreBlockFloorRef = sm.hasFirstMutSincePrevRef
			sm.preBlockFloorRef = sm.firstMutSincePrevRef
		}
		sm.blockCount++
		sm.activeBlockIdx = i
		sm.activeBlockSeq = g.Seq
		sm.activeGateFeedback = g.GateFeedback
		sm.activeProposalIdx = pIdx
		sm.activeProposalSeq = pSeq
		sm.postBlockProven = false
		sm.postBlockProvenCount = 0
		sm.postBlockUnknownCount = 0
		sm.lastMutationWasUnknown = false
		sm.firstMutSincePrevIdx = -1
		sm.firstMutSincePrevSeq = -1
		sm.hasFirstMutSincePrevRef = false
		sm.firstMutSincePrevRef = CausalEvidenceRef{}
		sm.causalProgressLen = 0
		sm.causalProgress = [MaxCausalProgressRefs]CausalEvidenceRef{}
		sm.hasAssistantAfterBlocked = false
	}
}

func (sm *repairStateMachine) finish() repairContext {
	if sm.activeBlockIdx == -1 {
		return repairContext{
			BlockSeq:                -1,
			ProposalSeq:             -1,
			FloorIdx:                -1,
			MinRequiredSeq:          -1,
			OriginalMinRequiredSeq:  -1,
			PostBlockCausalFloorSeq: -1,
		}
	}
	origFloorSeq := sm.activeBlockSeq
	if sm.preBlockFloorSeq >= 0 && sm.preBlockFloorSeq < origFloorSeq {
		origFloorSeq = sm.preBlockFloorSeq
	}
	if sm.activeProposalSeq >= 0 && sm.activeProposalSeq < origFloorSeq {
		origFloorSeq = sm.activeProposalSeq
	}

	floorIdx := sm.activeBlockIdx
	floorSeq := sm.activeBlockSeq
	if !sm.postBlockProven {
		if sm.preBlockFloorIdx >= 0 && sm.preBlockFloorIdx < floorIdx {
			floorIdx = sm.preBlockFloorIdx
			floorSeq = sm.preBlockFloorSeq
		}
		if sm.activeProposalIdx >= 0 && sm.activeProposalIdx < floorIdx {
			floorIdx = sm.activeProposalIdx
			floorSeq = sm.activeProposalSeq
		}
	}

	stage := RepairStageInspecting
	if !sm.hasAssistantAfterBlocked {
		stage = RepairStageBlocked
	} else if sm.postBlockUnknownCount > 0 && (sm.postBlockProvenCount == 0 || sm.lastMutationWasUnknown) {
		stage = RepairStageUnknownMutated
	} else if sm.postBlockProvenCount > 0 {
		stage = RepairStageProvenProgress
	}

	return repairContext{
		Active:                  true,
		NewestIsBlock:           !sm.hasAssistantAfterBlocked,
		BlockSeq:                sm.activeBlockSeq,
		ProposalSeq:             sm.activeProposalSeq,
		BlockCount:              sm.blockCount,
		GateFeedback:            sm.activeGateFeedback,
		FloorIdx:                floorIdx,
		MinRequiredSeq:          floorSeq,
		OriginalMinRequiredSeq:  origFloorSeq,
		PostBlockCausalFloorSeq: sm.firstMutSincePrevSeq,
		Stage:                   stage,
		HasOriginalEvidence:     sm.hasPreBlockFloorRef,
		OriginalEvidence:        sm.preBlockFloorRef,
		PostBlockProvenCount:    sm.postBlockProvenCount,
		PostBlockUnknownCount:   sm.postBlockUnknownCount,
		CausalProgressLen:       sm.causalProgressLen,
		CausalProgress:          sm.causalProgress,
	}
}

// DeriveRepairContextFromHistory computes the deterministic completion-gate repair floor from a slice
// of body-free HistoryGroupMeta entries (ADR-0024 §4.6.6, F-02).
func DeriveRepairContextFromHistory(groups []HistoryGroupMeta) RepairContext {
	sm := newRepairStateMachine()
	for _, g := range groups {
		sm.step(g)
	}
	return sm.finish()
}

// HistoryGroupsFromEntries converts window entries and an optional mutations map into body-free
// HistoryGroupMeta records for pure unit tests and static callers.
func HistoryGroupsFromEntries(transcript []window.Entry, mutations map[int64]MutationEvidence) ([]HistoryGroupMeta, bool) {
	groups, err := window.Groups(transcript)
	if err != nil {
		return nil, false
	}
	out := make([]HistoryGroupMeta, 0, len(groups))
	for _, g := range groups {
		head := g[0].Msg
		switch head.Role {
		case "user":
			gateFeedback := ""
			if head.Origin == protocol.OriginCompletionBlocked {
				gateFeedback = head.Content
			}
			out = append(out, HistoryGroupMeta{
				Seq:              g[0].Seq,
				LastSeq:          g[len(g)-1].Last(),
				Role:             "user",
				Origin:           head.Origin,
				AnsweredSeq:      -1,
				GateFeedback:     gateFeedback,
				MutationEvidence: MutationNone,
			})
		case "assistant":
			meta := buildAssistantHistoryMeta(g[0].Seq, head)
			for _, te := range g[1:] {
				applyToolRowToHistoryMeta(&meta, te.Seq, te.Msg)
			}
			if mutations != nil {
				if ev, ok := mutations[g[0].Seq]; ok {
					meta.MutationEvidence = ev
					bindPrimaryToolCall(&meta)
				}
			}
			out = append(out, meta)
		}
	}
	return out, true
}

// DeriveRepairContext computes the forward-monotonic completion-gate repair floor from transcript and
// mutations using the shared HistoryGroupMeta state machine (ADR-0024 §4.6.6).
func DeriveRepairContext(transcript []window.Entry, mutations map[int64]MutationEvidence) RepairContext {
	return deriveRepairContext(transcript, mutations)
}

func deriveRepairContext(transcript []window.Entry, mutations map[int64]MutationEvidence) repairContext {
	meta, ok := HistoryGroupsFromEntries(transcript, mutations)
	if !ok || len(meta) == 0 {
		return repairContext{
			BlockSeq:                -1,
			ProposalSeq:             -1,
			FloorIdx:                -1,
			MinRequiredSeq:          -1,
			OriginalMinRequiredSeq:  -1,
			PostBlockCausalFloorSeq: -1,
		}
	}
	return DeriveRepairContextFromHistory(meta)
}

// deriveRepairContext resolves the run's current repairContext in O(1) bounded memory and zero
// per-step SQLite scans by continuing from baseSM (when older prefixes were folded) across the
// bounded in-memory HistoryGroupMeta tail (ADR-0024 §4.6.6, F-02, R2-04). If historyOverflowed was
// set externally without baseSM or in-memory groups, StreamRepairContextFromStore reconstructs
// deterministically from SQLite.
func (r *run) deriveRepairContext(ctx context.Context, store Store, sessionID string) (repairContext, error) {
	if r.hasBaseSM {
		sm := r.baseSM
		for _, g := range r.historyGroups {
			sm.step(g)
		}
		return sm.finish(), nil
	}
	if !r.historyOverflowed {
		if len(r.historyGroups) == 0 && len(r.transcript) > 0 {
			return deriveRepairContext(r.transcript, r.mutations), nil
		}
		return DeriveRepairContextFromHistory(r.historyGroups), nil
	}
	if store == nil {
		return deriveRepairContext(r.transcript, r.mutations), nil
	}
	fromSeq := r.ts.WindowStartSeq
	if r.latestUserSet && r.latestUserSeq > fromSeq {
		fromSeq = r.latestUserSeq
	}
	return StreamRepairContextFromStore(ctx, store, sessionID, fromSeq)
}

// StreamRepairContextFromStore reconstructs RepairContext directly from SQLite via Store.Transcript
// (EachMessageFrom) + ListAnsweredExecutions without retaining message bodies in memory.
func StreamRepairContextFromStore(ctx context.Context, store Store, sessionID string, fromSeq int64) (RepairContext, error) {
	summaries, err := store.ListAnsweredExecutions(ctx, sessionID, fromSeq)
	if err != nil {
		return repairContext{BlockSeq: -1, FloorIdx: -1, MinRequiredSeq: -1}, err
	}
	bySeq := make(map[int64][]session.AnsweredExecutionSummary, len(summaries))
	for _, s := range summaries {
		bySeq[s.AnsweredSeq] = append(bySeq[s.AnsweredSeq], s)
	}

	sm := newRepairStateMachine()
	var cur *HistoryGroupMeta
	flushCur := func() {
		if cur == nil {
			return
		}
		if cur.HasToolCalls {
			applyExecutionSummariesToMeta(cur, bySeq[cur.AnsweredSeq])
		}
		sm.step(*cur)
		cur = nil
	}

	if err := store.Transcript(ctx, sessionID, fromSeq, func(seq int64, m protocol.Message) error {
		switch m.Role {
		case "user":
			flushCur()
			gateFeedback := ""
			if m.Origin == protocol.OriginCompletionBlocked {
				gateFeedback = m.Content
			}
			meta := HistoryGroupMeta{
				Seq:              seq,
				LastSeq:          seq,
				Role:             "user",
				Origin:           m.Origin,
				AnsweredSeq:      -1,
				GateFeedback:     gateFeedback,
				MutationEvidence: MutationNone,
			}
			sm.step(meta)
		case "assistant":
			flushCur()
			meta := buildAssistantHistoryMeta(seq, m)
			cur = &meta
		case "tool":
			if cur != nil {
				applyToolRowToHistoryMeta(cur, seq, m)
			}
		}
		return nil
	}); err != nil {
		return repairContext{BlockSeq: -1, FloorIdx: -1, MinRequiredSeq: -1}, err
	}
	flushCur()
	return sm.finish(), nil
}

// capTranscript keeps the transcript of later requests to c within the budget a capacity retry chose.
func (r *run) capTranscript(ref config.ModelRef, retry window.Budget, fixed int) {
	if r.transcriptCap == nil {
		r.transcriptCap = map[config.ModelRef]int{}
	}
	r.transcriptCap[ref] = retry.Context - retry.Output - retry.Margin - fixed
}

// maxContext is the largest context of the run's models: no window holds more transcript tokens.
func (l *Loop) maxContext() int {
	largest := 0
	for _, m := range l.Models {
		largest = max(largest, m.Context)
	}
	return largest
}

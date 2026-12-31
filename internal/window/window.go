// Package window implements the request-window builder from the M3.2 design: the model request is
//
//	System ++ [Task State] ++ pinned inputs ++ <contiguous suffix of whole tool-call groups>
//
// chosen newest→oldest under a token budget. Groups are taken atomically (user alone; assistant plus
// its tool results), transcript selection starts at TaskState.windowStartSeq, and no group is skipped.
// A window with a Hold starts where the previous one did while that fits, and is otherwise cut to half
// the budget at once, so that the requests between two cuts share their prefix.
package window

import (
	"errors"
	"fmt"
	"sort"

	"github.com/edynasty/LumenCortex/protocol"
)

// Entry represents one transcript row or the complete interval of a frozen fold.
// Only a raw row can carry an adapter's run-memory echo cost, never the echo bytes.
type Entry struct {
	Seq          int64
	Through      int64 // inclusive end of a fold, zero on a raw row
	FoldRevision int64 // positive for a live fold, zero for a withdrawn fold or raw row
	Msg          protocol.Message
	textCost     int
	EchoTokens   int
	shaken       bool // in-memory only: never treat projected metadata as a new receipt
}

// CacheText prices an immutable transcript row once. Attachments and Echo are
// live projections, not part of the cached JSON. New anchors start unpriced.
func (e *Entry) CacheText() {
	if e.textCost == 0 {
		m := e.Msg
		m.Images = nil
		e.textCost = Estimate(m)
	}
}

// SetContent invalidates only the projected copy, never its source receipt.
func (e *Entry) SetContent(text string) {
	e.Msg.Content, e.textCost = text, 0
}

// MessageTokens does not mutate the input during speculative window builds.
func (e Entry) MessageTokens() int {
	if e.textCost == 0 {
		return Estimate(e.Msg)
	}
	if len(e.Msg.Images) != 0 {
		return e.textCost + attachmentTokens(e.Msg)
	}
	return e.textCost
}

// Last returns the last physical sequence represented by this entry.
func (e Entry) Last() int64 {
	if e.Through != 0 {
		return e.Through
	}
	return e.Seq
}

// Budget is expressed in tokens.
type Budget struct{ Context, Output, Margin int }

// Input is everything one model request is built from.
type Input struct {
	System     []protocol.Message // fixed prefix (system prompt)
	State      protocol.Message   // Task State block, role "user"; always included (I3)
	Pinned     []protocol.Message // required user inputs outside the physical suffix
	Transcript []Entry            // reconciled transcript from TaskState.windowStartSeq, ascending seq
	ToolTokens int                // estimate for tool specs
	Hold       *Hold              // nil takes the largest suffix that fits
}

// Hold makes the windows of successive requests start at the same row. Both fields are seqs, -1 for none.
// It never makes a request overflow that fits without it.
type Hold struct {
	Start int64 // the window starts at the group of this row again while everything from there on fits
	Floor int64 // a cut keeps the group of this row and all later ones, as far as they fit
}

// Held is a Hold in groups counted from the newest one, 0 for none. A row older than the transcript is one
// group past the oldest, so a start that is gone never fits.
type Held struct {
	Start int `json:"start"`
	Floor int `json:"floor"`
}

// Result is the built request.
type Result struct {
	Messages       []protocol.Message
	Seqs           []int64    // parallel to Messages: physical starts, -1 for the fixed prefix
	FoldRevisions  []int64    // live anchors only, in the order sent
	WithdrawnFolds [][2]int64 `json:"-"` // inclusive physical intervals replaced by content-free markers
	Shaken         []int64    // receipts actually replaced by metadata, not the proposed boundary
	FirstSeq       int64      // seq of the oldest included transcript entry; -1 if none
	// LastSeq is the seq of the newest included transcript entry; -1 if none. The included rows are
	// the contiguous suffix [FirstSeq, LastSeq] of the transcript: the interval is the whole selection.
	LastSeq int64
	Dropped int // whole groups left out (oldest first)
	Tokens  int // Σ System + State + ToolTokens + included groups
	// Available is the transcript budget and Costs the token cost of each group Select examined,
	// newest first: those that fit and, when one did not, that group. With Dropped and Held they are
	// the inputs of the window.dropped decision.
	Available int
	Costs     []int
	Held      *Held // Input.Hold, nil without one
	Largest   int   // Tokens of the window without a Hold
}

// PhysicalRange returns the inclusive interval covered by a message. The next
// start (or LastSeq at the tail) suffices because Groups checks continuity.
func (r Result) PhysicalRange(i int) (from, through int64) {
	if i < 0 || i >= len(r.Seqs) || r.Seqs[i] < 0 {
		return -1, -1
	}
	if i+1 < len(r.Seqs) {
		return r.Seqs[i], r.Seqs[i+1] - 1
	}
	return r.Seqs[i], r.LastSeq
}

// IndexAfter returns the message insertion slot after seq, never inside a
// represented interval. A position before the window follows the fixed prefix.
func (r Result) IndexAfter(seq int64) int {
	return sort.Search(len(r.Seqs), func(i int) bool { return r.Seqs[i] > seq && r.Seqs[i] >= 0 })
}

var (
	// ErrUnpaired: the transcript violates I2 (tool call / result pairing).
	ErrUnpaired = errors.New("window: unpaired tool call or tool result")
	// ErrOverflow: the fixed prefix alone exceeds the budget, or not even the
	// newest group fits.
	ErrOverflow = errors.New("window: context budget overflow")
)

// Groups splits a contiguous transcript into atomic groups. A group is one user
// message, or one assistant message plus the tool messages that immediately
// follow it and answer its calls. A tool message that answers no call of the
// immediately preceding assistant message, a duplicate answer, or an
// unanswered call is ErrUnpaired.
func Groups(t []Entry) ([][]Entry, error) {
	if len(t) == 0 {
		return nil, nil
	}
	n := 0
	for i := range t {
		e := &t[i]
		if e.Msg.Role != "tool" {
			n++
		}
		if e.Seq < 0 || i > 0 && e.Seq-1 != t[i-1].Last() {
			return nil, fmt.Errorf("window: invalid transcript coverage at seq %d", e.Seq)
		}
		if e.Through != 0 || e.FoldRevision != 0 || e.Msg.Origin == protocol.OriginContextView {
			if !e.validAnchor() {
				return nil, fmt.Errorf("window: invalid anchor at seq %d", e.Seq)
			}
		}
	}
	groups := make([][]Entry, 0, n)
	for i := 0; i < len(t); {
		e := t[i]
		switch e.Msg.Role {
		case "user":
			groups = append(groups, t[i:i+1])
			i++
		case "assistant":
			pending := make(map[string]bool, len(e.Msg.ToolCalls))
			for _, tc := range e.Msg.ToolCalls {
				if tc.ID == "" || pending[tc.ID] {
					return nil, fmt.Errorf("%w: seq %d: empty or repeated tool call id %q", ErrUnpaired, e.Seq, tc.ID)
				}
				pending[tc.ID] = true
			}
			j := i + 1
			for ; j < len(t) && t[j].Msg.Role == "tool"; j++ {
				id := t[j].Msg.ToolCallID
				open, known := pending[id]
				if !known {
					return nil, fmt.Errorf("%w: seq %d: tool result %q answers no call of assistant seq %d", ErrUnpaired, t[j].Seq, id, e.Seq)
				}
				if !open {
					return nil, fmt.Errorf("%w: seq %d: duplicate tool result %q", ErrUnpaired, t[j].Seq, id)
				}
				pending[id] = false
			}
			for _, tc := range e.Msg.ToolCalls {
				if pending[tc.ID] {
					return nil, fmt.Errorf("%w: seq %d: tool call %q has no result", ErrUnpaired, e.Seq, tc.ID)
				}
			}
			groups = append(groups, t[i:j])
			i = j
		case "tool":
			return nil, fmt.Errorf("%w: seq %d: tool result %q does not follow an assistant message", ErrUnpaired, e.Seq, e.Msg.ToolCallID)
		default:
			return nil, fmt.Errorf("window: seq %d: unexpected transcript role %q", e.Seq, e.Msg.Role)
		}
	}
	return groups, nil
}

// Fixed is the part of every request outside the transcript budget, including pinned inputs.
func Fixed(in Input) int {
	return in.ToolTokens + Estimate(in.State) + MessageTokens(in.System) + MessageTokens(in.Pinned)
}

// MessageTokens charges each prefix message separately, not as a JSON array.
func MessageTokens(messages []protocol.Message) int {
	total := 0
	for _, m := range messages {
		total += Estimate(m)
	}
	return total
}

// GroupTokens is the token cost of one group: its rows and their run-memory echo.
func GroupTokens(g []Entry) int {
	cost := 0
	for _, e := range g {
		cost += e.MessageTokens() + e.EchoTokens
	}
	return cost
}

// Select returns how many groups, taken newest first from costs (newest first), fit in available:
// selection stops at the first group that does not fit, so the result is a contiguous suffix.
func Select(costs []int, available int) int {
	used := 0
	for k, cost := range costs {
		if used+cost > available {
			return k
		}
		used += cost
	}
	return len(costs)
}

// Select returns how many groups of costs (newest first) the window holds: those of the start while they
// fit; without a start, everything if it fits; otherwise what half of available holds, but at least the
// newest group and those of the floor. It never returns more than fit.
func (h Held) Select(costs []int, available int) int {
	fit := Select(costs, available)
	if h.Start == 0 && fit == len(costs) {
		return fit
	}
	if h.Start > 0 && h.Start <= fit {
		return h.Start
	}
	return min(fit, max(1, h.Floor, Select(costs, available/2)))
}

// groupsFrom counts the groups from the one that holds seq on, as Held does.
func groupsFrom(groups [][]Entry, seq int64) int {
	if seq < 0 {
		return 0
	}
	n := 1
	for n <= len(groups) && groups[len(groups)-n][0].Seq > seq {
		n++
	}
	return n
}

// CapacityRetry is the budget for the one retry on the same model after the provider rejected, as too
// long, the request that Build made from in and b. Estimates are approximate and the window is
// deterministic, so without a retry the same window would be rejected on every Start. The retry keeps
// at most half of the transcript tokens the rejected request held, or would have held without a Hold if
// that is still less than it held; Build reports ErrOverflow when the newest group alone exceeds that.
func CapacityRetry(in Input, b Budget, rejected Result) Budget {
	b.Margin = RetryMargin(b, Fixed(in), rejected.Tokens, rejected.Largest)
	return b
}

// RetryMargin halves the unheld transcript, even when losing a prefix-bound echo made it cheaper.
// A legacy decision has no largestTokens. In that case, or if halving would not shrink the rejected
// request, halve what was sent instead. Both token counts include the same fixed prefix cost.
func RetryMargin(b Budget, fixed, rejectedTokens, largestTokens int) int {
	keep := (largestTokens - fixed) / 2
	if largestTokens == 0 || keep >= rejectedTokens-fixed {
		keep = (rejectedTokens - fixed) / 2
	}
	return b.Context - b.Output - fixed - keep
}

// Build assembles one request. available = Context − Output − Margin − Fixed(in); groups are taken
// newest→oldest while the running total ≤ available and selection stops at
// the first group that does not fit (contiguous suffix, no skipping). in.Hold
// may leave out more of the oldest ones.
func Build(in Input, b Budget) (Result, error) {
	groups, err := Groups(in.Transcript)
	if err != nil {
		return Result{}, err
	}
	return BuildGrouped(in, b, groups, Fixed(in))
}

// BuildGrouped reuses Groups(in.Transcript) and Fixed(in) from the same
// projection. Only Hold and the budget may change without redoing that work.
func BuildGrouped(in Input, b Budget, groups [][]Entry, fixed int) (Result, error) {
	available := b.Context - b.Output - b.Margin - fixed
	if available < 0 {
		return Result{}, fmt.Errorf("%w: fixed prefix %d tokens exceeds budget by %d", ErrOverflow, fixed, -available)
	}
	costs := make([]int, 0, len(groups))
	examined := 0
	for k := len(groups) - 1; k >= 0 && examined <= available; k-- {
		cost := GroupTokens(groups[k])
		costs = append(costs, cost)
		examined += cost
	}
	var held *Held
	largest := Select(costs, available)
	included := largest
	if in.Hold != nil {
		held = &Held{Start: groupsFrom(groups, in.Hold.Start), Floor: groupsFrom(groups, in.Hold.Floor)}
		included = held.Select(costs, available)
	}
	if len(groups) > 0 && included == 0 {
		return Result{}, fmt.Errorf("%w: newest group does not fit in %d available tokens", ErrOverflow, available)
	}
	first := len(groups) - included
	res := Result{FirstSeq: -1, LastSeq: -1, Dropped: first, Tokens: fixed, Available: available, Costs: costs, Held: held, Largest: fixed}
	for i, cost := range costs[:largest] {
		if res.Largest += cost; i < included {
			res.Tokens += cost
		}
	}
	size := len(in.System) + 1 + len(in.Pinned) + len(in.Transcript)
	for _, g := range groups[:first] {
		size -= len(g)
	}
	res.Messages = make([]protocol.Message, 0, size)
	res.Messages = append(res.Messages, in.System...)
	res.Messages = append(res.Messages, in.State)
	res.Messages = append(res.Messages, in.Pinned...)
	res.Seqs = make([]int64, len(res.Messages), size)
	for i := range res.Seqs {
		res.Seqs[i] = -1
	}
	for k := first; k < len(groups); k++ {
		if res.FirstSeq < 0 {
			res.FirstSeq = groups[k][0].Seq
		}
		for _, e := range groups[k] {
			res.Messages = append(res.Messages, e.Msg)
			res.Seqs = append(res.Seqs, e.Seq)
			res.LastSeq = e.Last()
			if e.shaken {
				res.Shaken = append(res.Shaken, e.Seq)
			}
			if e.FoldRevision > 0 {
				res.FoldRevisions = append(res.FoldRevisions, e.FoldRevision)
			} else if e.Through != 0 {
				res.WithdrawnFolds = append(res.WithdrawnFolds, [2]int64{e.Seq, e.Through})
			}
		}
	}
	return res, nil
}

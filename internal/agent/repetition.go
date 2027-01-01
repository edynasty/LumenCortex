package agent

import (
	"encoding/json"
	"hash/maphash"
	"strings"

	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Only complete tool batches count. Keep three passes over a short cycle, not
// transcript text, provider call IDs or a score carried into the next Start.
const (
	repeatPasses     = 3
	maxPeriod        = 4
	repetitionAdvice = "[runtime] The same tool sequence and results have repeated three times. Reuse the results, try a different approach, or explain the blocker. Retry only if there is a reason to expect a change. Required checks still apply."
)

type stepRepetition struct {
	recent  [repeatPasses * maxPeriod]uint64
	count   int
	advised bool
}

func (r *stepRepetition) reset() {
	r.count = 0
	r.advised = false
}

// A match is an observation, not a termination condition. Projections and
// unsent or unanswered attempts cannot consume the notice for this cycle.
func (r *stepRepetition) shouldAdvise() bool {
	return !r.advised && r.hasCycle()
}

func (r *stepRepetition) hasCycle() bool {
periods:
	for p := 1; p <= maxPeriod && r.count >= repeatPasses*p; p++ {
		for i := r.count - repeatPasses*p; i < r.count-p; i++ {
			if r.recent[i%len(r.recent)] != r.recent[(i+p)%len(r.recent)] {
				continue periods
			}
		}
		return true
	}
	return false
}

// Price the whole request after pending input, window selection and other views.
// A separate transcript group here could displace the unread tool exchange.
func (p *candidateProjection) adviseRepetition(r *run, opts Options, m Model) {
	msg := protocol.Message{Role: "user", Origin: protocol.OriginRepeatedSteps, Content: repetitionAdvice}
	cost := window.Estimate(msg)
	if p.view.tokens+cost > ViewCap(p.UsableInput) || p.Window.Tokens+p.view.tokens+cost > p.UsableInput {
		return
	}
	before := p.view
	p.view.append(viewKindAdvice, p.Window.LastSeq, msg, cost, nil, 0)
	if !p.fitsView(r, opts, m) {
		p.view = before
	}
}

func (v *runView) popRepetitionAdvice() (protocol.Message, bool) {
	i := len(v.items) - 1
	if i < 0 || v.items[i].kind != viewKindAdvice {
		return protocol.Message{}, false
	}
	msg := v.items[i].msg
	v.items = v.items[:i]
	v.tokens -= window.Estimate(msg)
	return msg, true
}

// Resetting the hash between steps keeps its run-local random seed. No partial
// batch can match: one mutation, live wait or unreadable result breaks the chain.
type toolBatchDigest struct {
	hash maphash.Hash
	skip bool
}

func (b *toolBatchDigest) add(call protocol.ToolCall, args map[string]any, result protocol.ToolResult) {
	if b.skip || result.MutatesWorkspace || pendingWait(call.Name, result) {
		b.skip = true
		return
	}
	// Successful parsing gives us the actual post-hook arguments, with map
	// keys sorted on encoding. Keep the original bytes for a refused call.
	raw := call.Arguments
	if args != nil {
		var err error
		raw, err = json.Marshal(args)
		if err != nil {
			b.skip = true
			return
		}
	}
	content, suffix := result.Content, ""
	if call.Name == protocol.ToolBash {
		// The native foreground receipt includes elapsed nanoseconds on every
		// invocation. Ignore only that number, never the command's output.
		if before, after, ok := strings.Cut(content, `"durationNanos":`); ok {
			content, suffix = before, strings.TrimLeft(after, "0123456789")
		}
	}
	// Initialize the seed before the first comparable write as well as on reset.
	argsHash := maphash.Bytes(b.hash.Seed(), raw)
	maphash.WriteComparable(&b.hash, call.Name)
	maphash.WriteComparable(&b.hash, argsHash)
	maphash.WriteComparable(&b.hash, [3]bool{result.OK, result.Denied, result.Interrupted})
	maphash.WriteComparable(&b.hash, content)
	maphash.WriteComparable(&b.hash, suffix)
}

func pendingWait(name string, result protocol.ToolResult) bool {
	if !result.OK || (name != jobWaitTool && name != toolWaitSubagent) {
		return false
	}
	var wait struct {
		TimedOut, MessagePending bool
		LeaseDecisionJobID       string
	}
	return json.Unmarshal([]byte(result.Content), &wait) != nil || wait.TimedOut || wait.MessagePending || wait.LeaseDecisionJobID != ""
}

func (r *stepRepetition) settle(b *toolBatchDigest) {
	if b.skip {
		r.reset()
	} else {
		r.recent[r.count%len(r.recent)] = b.hash.Sum64()
		r.count++
		if r.advised && !r.hasCycle() {
			r.advised = false
		}
	}
	b.hash.Reset()
	b.skip = false
}

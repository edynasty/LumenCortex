package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	maxProbeDepth  = 4
	minFoldSavings = 8192 // local estimator tokens, net of the complete anchor message
)

type contextMarkStore interface {
	ContextMarks(context.Context, string) (session.ContextState, error)
	AppendContextMarks(context.Context, session.RunOwner, session.ContextChange) error
}

// Normalize before AppendAnswered, execution admission, hooks and step recording.
// In particular malformed arguments must not become an unmasked durable goal.
func maskProbeCalls(calls []protocol.ToolCall) []protocol.ToolCall {
	var out []protocol.ToolCall
	for i, c := range calls {
		if c.Name != toolProbe {
			continue
		}
		if out == nil {
			out = slices.Clone(calls)
		}
		args, _ := parseToolArguments(c.Arguments)
		out[i].Arguments, _ = json.Marshal(cleanProbeArgs(args))
	}
	if out != nil {
		return out
	}
	return calls
}

func cleanProbeArgs(args map[string]any) map[string]any {
	invalid := map[string]any{}
	for key, value := range args {
		s, ok := value.(string)
		if !ok || len(s) > 256 {
			return invalid
		}
		switch key {
		case "goal", "finding":
			s = strings.Join(strings.FieldsFunc(diag.MaskSecrets(s), func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }), " ")
			if len(s) > 256 {
				return invalid
			}
			args[key] = s
		case "action":
			if s != "open" && s != "close" {
				return invalid
			}
		case "outcome":
			if s != "refuted" && s != "abandoned" && s != "confirmed" {
				return invalid
			}
		default:
			return invalid
		}
	}
	return args
}

func (l *Loop) prepareProbe(ctx context.Context, id string, opts Options, r *run, seq int64, cause string, args map[string]any, answered window.Result) (protocol.ToolResult, *session.ContextChange, error) {
	refuse := func(why string) (protocol.ToolResult, *session.ContextChange, error) {
		return protocol.ToolResult{Content: toolErrorContent(why)}, nil, nil
	}
	if _, ok := l.Store.(contextMarkStore); !ok {
		return refuse("probe unavailable in this session")
	}
	change := &session.ContextChange{Expected: r.marks.Revision, Cause: cause}
	switch args["action"] {
	case "open":
		goal, _ := args["goal"].(string)
		if goal == "" || len(args) != 2 {
			return refuse("open requires only a goal (1–256 bytes)")
		}
		if len(r.marks.Open) >= maxProbeDepth {
			return refuse("probe depth limit (4); close the current probe first")
		}
		change.Marks = []session.ContextMark{{Kind: "open", OpenSeq: seq, From: seq, Through: seq, Goal: goal}}
		return protocol.ToolResult{OK: true, Content: `{"status":"opened"}`}, change, nil
	case "close":
		outcome, _ := args["outcome"].(string)
		finding, _ := args["finding"].(string)
		if outcome == "" || args["goal"] != nil {
			return refuse("close requires outcome: refuted, abandoned or confirmed; optional finding (≤256 bytes)")
		}
		if len(r.marks.Open) == 0 {
			return refuse("no open probe")
		}
		open := r.marks.Open[len(r.marks.Open)-1]
		if err := l.closeProbe(ctx, id, opts, r, change, open, seq, answered.LastSeq, outcome, finding); err != nil {
			return protocol.ToolResult{}, nil, err
		}
		return protocol.ToolResult{OK: true, Content: fmt.Sprintf(`{"status":"closed","outcome":%q}`, outcome)}, change, nil
	default:
		return refuse("expected probe open with goal or close with outcome; text fields are limited to 256 bytes")
	}
}

// No WorkUnit or gate obligation is created. Only a successful terminal answer
// settles still-open probes; a rejection or interruption leaves them resumable.
func (l *Loop) planAbandonment(ctx context.Context, id string, opts Options, r *run, seq, readThrough int64) *session.ContextChange {
	if len(r.marks.Open) == 0 {
		return nil
	}
	// The answer has passed every gate. Optional certification gets one
	// detached budget for the entire stack, separate from the terminal write.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	change := &session.ContextChange{Expected: r.marks.Revision, Cause: fmt.Sprintf("finish:%d", seq)}
	for _, open := range slices.Backward(r.marks.Open) {
		if err := l.closeProbe(ctx, id, opts, r, change, open, seq, readThrough, "abandoned", ""); err != nil || ctx.Err() != nil {
			// Discard partial certificates and settle even unvisited probes.
			change.Marks = change.Marks[:0]
			for _, m := range slices.Backward(r.marks.Open) {
				change.Marks = append(change.Marks, probeClose(m.OpenSeq, seq, "abandoned", ""))
			}
			break
		}
	}
	return change
}

func probeClose(openSeq, seq int64, outcome, finding string) session.ContextMark {
	return session.ContextMark{Kind: "close", OpenSeq: openSeq, From: openSeq, Through: seq - 1, Outcome: outcome, Finding: finding}
}

func intersectsWithheld(withheld []int64, from, through int64) bool {
	i, _ := slices.BinarySearch(withheld, from)
	return i < len(withheld) && withheld[i] <= through
}

// The close always precedes certification. In particular, not even the first
// sibling of this call is part of the interval, regardless of dispatch order.
func (l *Loop) closeProbe(ctx context.Context, id string, opts Options, r *run, change *session.ContextChange, open session.ContextMark, seq, readThrough int64, outcome, finding string) error {
	closed := probeClose(open.OpenSeq, seq, outcome, finding)
	change.Marks = append(change.Marks, closed)
	from, through := max(closed.From, r.ts.WindowStartSeq), min(closed.Through, readThrough)
	repair, err := r.deriveRepairContext(ctx, l.Store, id)
	if err != nil {
		return err
	}
	if repair.Active && repair.MinRequiredSeq >= 0 {
		through = min(through, repair.MinRequiredSeq-1)
	}
	if r.pendingImage != 0 {
		through = min(through, r.pendingImage-2)
	}
	if through <= from || open.Goal == "" || intersectsWithheld(opts.Withheld, closed.From, closed.Through) {
		return nil
	}
	if l.Jobs != nil {
		jobs, err := l.Jobs.ActiveJobs(ctx, opts.RunID)
		if err != nil || len(jobs) != 0 {
			return ctx.Err() // cannot certify that effects have settled
		}
	}
	// Stream the canonical public rows, not shaken bodies or run-local Echo.
	// Retain only call metadata and costs while the read cursor is open. The
	// potentially expensive repository observation happens after it closes.
	var rows []window.Entry
	var costs []int
	done := errors.New("end of probe")
	err = l.Store.Transcript(ctx, id, from, func(s int64, m protocol.Message) error {
		if s != from+int64(len(rows)) || s > through {
			return done
		}
		costs = append(costs, window.Estimate(m))
		if m.Content != window.WithheldContent && m.Content != session.InterruptedToolResult {
			m.Content = ""
		}
		if len(m.ToolCalls) != 0 {
			calls := make([]protocol.ToolCall, len(m.ToolCalls))
			for i, tc := range m.ToolCalls {
				calls[i] = protocol.ToolCall{ID: tc.ID, Name: ExecutionName(tc)}
			}
			m.ToolCalls = calls
		}
		if len(m.Images) > 0 {
			m.Images = nil
			m.Content = window.WithheldContent // barrier, never a source of evidence
		}
		rows = append(rows, window.Entry{Seq: s, Msg: m})
		if s == through {
			return done
		}
		return nil
	})
	if err != nil && !errors.Is(err, done) {
		return err
	}
	if int64(len(rows)) != through-from+1 {
		return nil
	}
	groups, err := window.Groups(rows)
	if err != nil {
		return nil // an incomplete boundary cannot be certified
	}
	execs, err := l.Store.ListAnsweredExecutions(ctx, id, from)
	if err != nil {
		return err
	}
	closed.Goal = open.Goal
	// MCP pixels are run-local: the public SQLite row alone cannot detect them.
	for _, e := range r.transcript {
		if e.Seq >= from && e.Seq <= through && len(e.Msg.Images) != 0 {
			rows[e.Seq-from].Msg.Content = window.WithheldContent
		}
	}
	// ListAnsweredExecutions is ordered by answered_seq then admission.
	executions := func(a, b int64) []session.AnsweredExecutionSummary {
		start := sort.Search(len(execs), func(i int) bool { return execs[i].AnsweredSeq >= a })
		end := sort.Search(len(execs), func(i int) bool { return execs[i].AnsweredSeq > b })
		return execs[start:end]
	}
	// Existing child certificates (including pending confirmations) split an
	// outer probe, never overlap it or acquire a second price.
	blocked := func(g []window.Entry) bool {
		a, b := g[0].Seq, g[len(g)-1].Last()
		if len(g) < 2 || g[0].Msg.Role != "assistant" {
			return true
		}
		for _, row := range g {
			m := row.Msg
			if m.Origin != "" || len(m.Images) != 0 || m.Content == window.WithheldContent || m.Content == session.InterruptedToolResult {
				return true
			}
		}
		for _, set := range [][]session.ContextMark{r.marks.Folds, r.marks.Pending, change.Marks} {
			for _, mark := range set {
				if mark.Kind != "close" && a <= mark.Through && b >= mark.From {
					return true
				}
			}
		}
		for _, x := range executions(a, b) {
			if x.Outcome == session.OutcomeAdmitted {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(groups); {
		if blocked(groups[i]) {
			i++
			continue
		}
		start := i
		for i++; i < len(groups) && !blocked(groups[i]); i++ {
		}
		segment := groups[start:i]
		a, last := segment[0][0].Seq, segment[len(segment)-1]
		b := last[len(last)-1].Last()
		raw := 0
		for _, cost := range costs[a-from : b-from+1] {
			raw += cost
		}
		if raw <= minFoldSavings {
			continue
		}
		anchor, witness, ok := l.freezeProbe(ctx, closed, segment, executions(a, b))
		if !ok || raw-window.Estimate(contextView(anchor)) < minFoldSavings {
			continue
		}
		kind := "fold"
		if outcome == "confirmed" {
			kind = "candidate"
		}
		change.Marks = append(change.Marks, session.ContextMark{Kind: kind, OpenSeq: open.OpenSeq, From: a, Through: b, Outcome: outcome, Anchor: anchor, WitnessJSON: witness})
	}
	return ctx.Err()
}

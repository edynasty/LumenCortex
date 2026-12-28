package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
)

type probeResidue struct {
	Head                   string                   `json:"head"`
	Files                  []repository.FileResidue `json:"files,omitempty"`
	Partial                bool                     `json:"partial"`
	UnknownExternalEffects bool                     `json:"unknownExternalEffects"`
}

type probeCertificate struct {
	From           int64               `json:"from"`
	Through        int64               `json:"through"`
	Groups         int                 `json:"groups"`
	Outcome        string              `json:"outcome"`
	Goal           string              `json:"goal"`
	Finding        string              `json:"finding,omitempty"`
	ResidueAtClose probeResidue        `json:"residueAtClose"`
	Witnesses      []CausalEvidenceRef `json:"witnesses"`
	Overflow       int                 `json:"overflow"`
	Unknown        int                 `json:"unknown"`
}

// freezeProbe runs once at close, never during projection or candidate activation.
// The caller supplies complete raw groups and their ordered execution summaries.
// No result body, assistant prose, tool arguments or provider state is copied.
func (l *Loop) freezeProbe(ctx context.Context, close session.ContextMark, groups [][]window.Entry, executions []session.AnsweredExecutionSummary) (anchor string, witness json.RawMessage, ok bool) {
	if len(groups) == 0 || len(groups[0]) == 0 || l.Snapshots == nil || ctx.Err() != nil {
		return "", nil, false
	}
	c := probeCertificate{From: groups[0][0].Seq, Groups: len(groups), Outcome: close.Outcome}
	if c.From < close.From || !c.bindExecutions(groups, executions) || c.Through > close.Through {
		return "", nil, false
	}
	switch close.Outcome {
	case "refuted", "abandoned", "confirmed":
	default:
		return "", nil, false
	}
	c.Goal, c.Finding = probeLabel(close.Goal), probeLabel(close.Finding)
	if c.Goal == "" || !l.captureProbeResidue(ctx, &c.ResidueAtClose, executions) {
		return "", nil, false
	}
	anchor = c.render()
	if anchor == "" || len(anchor) > 1024 || !utf8.ValidString(anchor) {
		return "", nil, false
	}
	witness, err := json.Marshal(c)
	if err != nil || len(witness) > 4096 || ctx.Err() != nil {
		return "", nil, false
	}
	return anchor, witness, true
}

func probeLabel(s string) string {
	s = strings.Join(strings.Fields(diag.MaskSecrets(s)), " ")
	if !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	return capUTF8WithEllipsis(s, 256)
}

// Match by the same persisted call/parent identities as the repair state machine.
// tierNone waives admission, not effects: even a local call may run a check
// or join a background job. Nested executions need their own binding.
func (c *probeCertificate) bindExecutions(groups [][]window.Entry, executions []session.AnsweredExecutionSummary) bool {
	next := c.From
	for _, g := range groups {
		if len(g) == 0 || g[0].Seq != next || g[0].Msg.Role != "assistant" || len(g) != 1+len(g[0].Msg.ToolCalls) {
			return false
		}
		n := 0
		for n < len(executions) && executions[n].AnsweredSeq == next {
			n++
		}
		meta := buildAssistantHistoryMeta(next, g[0].Msg)
		if !meta.HasToolCalls && n != 0 {
			return false
		}
		applyExecutionSummariesToMeta(&meta, executions[:n])
		if len(meta.UnboundExecutions) != 0 {
			return false
		}
		for _, call := range meta.ToolCalls {
			if call.DuplicateExec {
				return false
			}
			if call.ExecutionID != "" {
				continue
			}
			if executionTierOf(call.Name, nil) != tierNone {
				return false
			}
			if !immutableNonMutatingAdmittedTools[call.Name] {
				c.Unknown++
				c.ResidueAtClose.Partial = true
			}
		}
		for _, ex := range executions[:n] {
			if ex.Outcome != session.OutcomeComplete && ex.Outcome != session.OutcomeFailed && ex.Outcome != session.OutcomeUnknown {
				return false
			}
			if !probeIdentity(ex.ExecutionID) || !probeIdentity(ex.ToolName) {
				return false
			}
			ev := classifyExecutionSummary(ex)
			if ev == MutationUnknown {
				c.Unknown++
				c.ResidueAtClose.Partial = true
			}
			if ex.Coverage != session.CoverageComplete {
				c.ResidueAtClose.Partial = true
			}
			switch executionTierOf(ex.ToolName, nil) {
			case tierWorkspace:
				c.ResidueAtClose.UnknownExternalEffects = true
			case tierFiles:
				if ev != MutationNone && ex.FileEdgeCount == 0 {
					return false
				}
			}
			c.addWitness(CausalEvidenceRef{AnsweredSeq: next, ToolName: ex.ToolName, ExecutionID: ex.ExecutionID, MutationEvidence: ev})
		}
		executions = executions[n:]
		next += int64(len(g))
	}
	c.Through = next - 1
	return len(executions) == 0
}

func probeIdentity(s string) bool {
	return s != "" && utf8.ValidString(s) && diag.MaskSecrets(s) == s && strings.IndexFunc(s, func(r rune) bool {
		return !unicode.IsPrint(r) || unicode.IsSpace(r) || r == '/'
	}) == -1
}

// Keep admission order, preferring causal refs over immutable operations. Even a
// long run of unknown shells must not crowd out the first proven edit (or vice versa).
func (c *probeCertificate) addWitness(ref CausalEvidenceRef) {
	if len(c.Witnesses) == MaxCausalProgressRefs {
		c.Overflow++
		if ref.MutationEvidence == MutationNone {
			return
		}
		i := slices.IndexFunc(c.Witnesses, func(r CausalEvidenceRef) bool { return r.MutationEvidence == MutationNone })
		if i < 0 {
			if slices.ContainsFunc(c.Witnesses, func(r CausalEvidenceRef) bool { return r.MutationEvidence == ref.MutationEvidence }) {
				return
			}
			i = len(c.Witnesses) - 1
		}
		c.Witnesses = slices.Delete(c.Witnesses, i, i+1)
	}
	c.Witnesses = append(c.Witnesses, ref)
}

// Use persisted observation edges, never model-supplied target paths: a hook can
// replace a target, callbacks can write other files and a shell need name none.
func (l *Loop) captureProbeResidue(ctx context.Context, r *probeResidue, executions []session.AnsweredExecutionSummary) bool {
	var ids []string
	count := 0
	for _, ex := range executions {
		if ex.FileEdgeCount < 0 || ex.FileEdgeCount > session.MaxEdgesPerCommit-count {
			return false
		}
		if ex.FileEdgeCount > 0 {
			ids = append(ids, ex.ExecutionID)
			count += ex.FileEdgeCount
		}
	}
	// Reuse a tighter or equal settlement deadline. Two timers at the same
	// instant can wake the snapshot before the outer probe sees cancellation.
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > snapshotTimeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, snapshotTimeout)
		defer cancel()
	}
	ws := l.Snapshots.SnapshotWorkspace(ctx)
	if !ws.OK || !ws.Complete || ctx.Err() != nil {
		return false
	}
	r.Head = ws.Head
	if r.Head == "" {
		r.Head = "unborn"
	}
	if count == 0 {
		return true
	}
	store, ok := l.Store.(interface {
		ProbeFilePaths(context.Context, []string) ([]string, error)
	})
	snapshots, canCompare := l.Snapshots.(interface {
		SnapshotFileResidue(context.Context, repository.WorkspaceSnapshot, []string) ([]repository.FileResidue, bool)
	})
	if !ok || !canCompare {
		return false
	}
	paths, err := store.ProbeFilePaths(ctx, ids)
	if err != nil || len(paths) != count {
		return false
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	for _, path := range paths {
		if !utf8.ValidString(path) || diag.MaskSecrets(path) != path || strings.IndexFunc(path, unicode.IsControl) >= 0 {
			return false
		}
	}
	r.Files, ok = snapshots.SnapshotFileResidue(ctx, ws, paths)
	return ok && len(r.Files) == len(paths) && ctx.Err() == nil
}

func (c *probeCertificate) render() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[probe %d..%d groups=%d outcome=%s]\n", c.From, c.Through, c.Groups, c.Outcome)
	r := c.ResidueAtClose
	fmt.Fprintf(&b, "ResidueAtClose HEAD=%s partial=%t", r.Head, r.Partial)
	if r.UnknownExternalEffects {
		b.WriteString(" external/shell effects unknown")
	}
	if len(r.Files) == 0 {
		b.WriteString(" no file edges")
	}
	for _, f := range r.Files {
		fmt.Fprintf(&b, " %q@%s->%s", f.Path, f.HeadBlob, f.Blob)
	}
	fmt.Fprintf(&b, "\nwitnesses seq/tool/execId/mutationEvidence overflow=%d unknown=%d:", c.Overflow, c.Unknown)
	for _, ref := range c.Witnesses {
		fmt.Fprintf(&b, " %d/%s/%s/%s", ref.AnsweredSeq, ref.ToolName, ref.ExecutionID, ref.MutationEvidence)
	}
	// Only prose can shrink. Never cut a path, ID, unknown marker or witness.
	const goal, finding = "\nmodel goal: ", "\nmodel finding: "
	room := 1024 - b.Len() - len(goal)
	if c.Finding != "" {
		room -= len(finding)
		c.Finding = capUTF8WithEllipsis(c.Finding, room-min(len(c.Goal), room/2))
		if c.Finding == "" {
			return ""
		}
	}
	c.Goal = capUTF8WithEllipsis(c.Goal, room-len(c.Finding))
	if c.Goal == "" {
		return ""
	}
	b.WriteString(goal)
	b.WriteString(c.Goal)
	if c.Finding != "" {
		b.WriteString(finding)
		b.WriteString(c.Finding)
	}
	return b.String()
}

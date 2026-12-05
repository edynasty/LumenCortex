package monitor

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/protocol"
)

// Outcome is what the runtime observed about a tool call.
type Outcome uint8

const (
	Unknown Outcome = iota
	OK
	Failed
	Denied
)

// Call is one tool call with its result, in session order.
type Call struct {
	// ID is the tool call id; a subagent forked with its parent's context repeats its parent's ids.
	ID string
	// Seq is the stored seq of the result row: the locator of the evidence.
	Seq int64
	// Batch is the index of the assistant message that issued the call: calls of one batch were issued
	// before any of their results was seen.
	Batch   int
	Tool    string
	Args    string // the arguments as sessionlog.ArgsText renders them
	// RawArgs preserves the authoritative, unflattened JSON tool arguments from Core Session Store
	// (protocol.ToolCall.Arguments) without losing field boundaries or scalar types (ACI-P2-01).
	// Nil only when a caller constructs a synthetic Call without structured JSON arguments.
	RawArgs json.RawMessage
	Result  string // the result content as the model saw it
	Outcome Outcome
	// Mutating: the call may have changed the workspace (any tool not known to be read-only).
	Mutating bool
	// At is when the call ended; zero when the source does not record it.
	At time.Time
	// NotStarted: the runtime answered the call without running it. LumenCortex stores such a row with
	// origin tool_not_started: a call cut by the output token limit or with unparseable arguments (its
	// lifecycle hooks do not run) or a denied call (its outcome is Denied). OMP writes "Tool call was not
	// executed because …" for a call left when the provider stream failed or the turn ended. It does
	// not change Outcome (EXP-003 counts such calls as it always did).
	NotStarted bool
}

// ompNotExecuted starts the result OMP writes for a call it never ran.
const ompNotExecuted = "Tool call was not executed because "

// readOnly are the tools of LumenCortex and OMP that cannot change the workspace. A tool not listed
// counts as mutating, so an unknown tool between two identical failures makes the second one not
// "unchanged" (the conservative direction for a false-alarm measurement).
var readOnly = map[string]bool{
	// LumenCortex (internal/toolset: tools without MutatesWorkspace); note and notebook tools change run
	// memory, not the workspace.
	"read_file": true, "list_dir": true, "find_files": true, "search_text": true, "read_skill": true,
	"recall": true, "read_thread": true, "read_knowledge": true, "recall_experiences": true,
	"adopt_experience": true, "propose_experience": true, "task_inspect": true,
	"worker_inbox": true, "worker_send_message": true,
	"job_status": true, "job_list": true, "job_output": true, "job_wait": true,
	"lsp_definition": true, "lsp_hover": true, "lsp_references": true, "lsp_diagnostics": true,
	"lsp_document_symbols": true, "lsp_workspace_symbols": true, "notebook_list": true,
	"notebook_read": true, "notebook_update": true, "note_write": true, "list_subagents": true,
	"wait_subagent": true, "eval_inspect": true, "eval_runtimes": true, "eval_sessions": true,
	"assess_cognition": true,
	// OMP.
	"read": true, "grep": true, "glob": true, "find": true, "lsp": true, "web_search": true, "todo": true,
	"wait": true, "ask": true, "fetch": true, "openviking_find": true, "openviking_read": true,
	"openviking_search": true,
}

// narration is the argument the OMP harness adds to every call for the model's one-line account of it
// ("i: Reading the config"). It describes the action and is not part of it: the same command re-run
// under a new sentence is the same action (EXP-003 R2).
const narration = "i"

// actionArgs renders a call's arguments without the narration, preserving exact >53-bit integer
// identifiers via json.Decoder.UseNumber() (Astra CE-15 numeric_identity fix).
func actionArgs(raw json.RawMessage) string {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err == nil {
		var trailing any
		if errors.Is(dec.Decode(&trailing), io.EOF) {
			if _, ok := v[narration]; ok {
				delete(v, narration)
				if b, err := json.Marshal(v); err == nil {
					return sessionlog.ArgsText(b)
				}
			}
		}
	}
	return sessionlog.ArgsText(raw)
}

// Calls lists a session's tool calls in order, each with its result and observed outcome. A call
// without a result row is left out (the run ended before it returned).
// Batch is the 1-based assistant message index (i+1) so row 0 is never conflated with an unset
// zero Batch in synthetic callers (Astra CE-08 batch_zero fix).
func Calls(s *corpus.Session) []Call {
	type open struct {
		tool, args string
		rawArgs    json.RawMessage
		batch      int
	}
	pending := map[string]open{}
	var out []Call
	for i, m := range s.Msgs {
		switch m.Role {
		case "assistant":
			for _, c := range m.ToolCalls {
				var rawCopy json.RawMessage
				if len(c.Arguments) > 0 {
					rawCopy = append(json.RawMessage(nil), c.Arguments...)
				}
				pending[c.ID] = open{c.Name, actionArgs(c.Arguments), rawCopy, i + 1}
			}
		case "tool":
			o, ok := pending[m.ToolCallID]
			if !ok {
				continue
			}
			delete(pending, m.ToolCallID)
			c := Call{ID: m.ToolCallID, Seq: s.Seqs[i], Batch: o.batch, Tool: o.tool, Args: o.args, RawArgs: o.rawArgs, Result: m.Content, Mutating: !readOnly[o.tool],
				NotStarted: m.Origin == protocol.OriginToolNotStarted || strings.HasPrefix(strings.TrimPrefix(m.Content, "[error]\n"), ompNotExecuted)}
			if oc, ok := s.Calls[m.ToolCallID]; ok && oc.Known {
				c.At = oc.At
				switch {
				case oc.Denied:
					c.Outcome = Denied
				case oc.OK:
					c.Outcome = OK
				default:
					c.Outcome = Failed
				}
			}
			out = append(out, c)
		}
	}
	return out
}

// Mode selects the signature variant (EXP-003 arms).
type Mode struct {
	// RawArgs keeps the arguments as they are (ablation "norm off").
	RawArgs bool
	// ExitOnly uses the outcome and exit code as the class (ablation).
	ExitOnly bool
	// Jaccard > 0 treats two failures as one signature when tool and class are equal and the argument
	// token sets have at least this Jaccard similarity (ablation "near-duplicate arguments").
	Jaccard float64
	// AnyArgs ignores the arguments: the signature is (tool, class) (arm "error persists").
	AnyArgs bool
	// ResetOnOK resets counters for matching tool/action signatures when an OK call succeeds (CE-07).
	ResetOnOK bool
	// IgnoreDenied skips policy-denied (not executed) calls from failure-repeat counting (CE-07).
	IgnoreDenied bool
}

// Sig is σ = (tool, norm(args), class(r)).
type Sig struct {
	Tool, Args, Class string
}

// Action is the call's identity without its outcome: (tool, norm(args)) under mode.
func (m Mode) Action(c Call) string {
	if m.RawArgs {
		return c.Tool + "\x00" + c.Args
	}
	return c.Tool + "\x00" + NormArgs(c.Args)
}

// Sig computes σ for a failed call under mode.
func (m Mode) Sig(c Call) Sig {
	s := Sig{Tool: c.Tool}
	if !m.AnyArgs {
		s.Args = m.Action(c)
	}
	if m.ExitOnly {
		s.Class = ExitClass(c)
	} else {
		s.Class = Class(c)
	}
	return s
}

// Alert is the monitor's response to one failed call: its signature has now failed N times in the
// session. Level 2 is the "failed the same way N times" notice; level 3 suggests a change of strategy
// (04 §4.2 ladder). Neither enforces anything.
type Alert struct {
	Index int
	Sig   Sig
	N     int
	Level int
}

// Monitor counts failure signatures within one session. It is deterministic and keeps one counter per
// distinct failed signature (plus, in Jaccard mode, the representative's token set).
type Monitor struct {
	mode   Mode
	counts map[Sig]int
	// clusters are the representatives of Jaccard mode, by tool and class.
	clusters map[[2]string][]cluster
	// last is the signature of the last failed call observed.
	last Sig
}

type cluster struct {
	sig    Sig
	tokens map[string]bool
}

// New returns a monitor for one session.
func New(mode Mode) *Monitor {
	return &Monitor{mode: mode, counts: map[Sig]int{}, clusters: map[[2]string][]cluster{}}
}

// Observe takes the next call of the session and returns the alert it raises, if any. Only failed or
// denied calls count; a call with an unknown outcome is ignored.
func (m *Monitor) Observe(i int, c Call) (Alert, bool) {
	if c.Outcome == OK {
		if m.mode.ResetOnOK {
			action := m.mode.Action(c)
			for sig := range m.counts {
				if sig.Tool == c.Tool && (m.mode.AnyArgs || sig.Args == action) {
					delete(m.counts, sig)
				}
			}
		}
		return Alert{}, false
	}
	if c.Outcome == Denied && m.mode.IgnoreDenied {
		return Alert{}, false
	}
	if c.Outcome != Failed && c.Outcome != Denied {
		return Alert{}, false
	}
	sig := m.mode.Sig(c)
	if m.mode.Jaccard > 0 && !m.mode.AnyArgs {
		sig = m.representative(sig, c)
	}
	m.last = sig
	m.counts[sig]++
	n := m.counts[sig]
	if n < 2 {
		return Alert{}, false
	}
	level := 2
	if n >= 3 {
		level = 3
	}
	return Alert{Index: i, Sig: sig, N: n, Level: level}, true
}

// N is the number of failures seen with signature sig.
func (m *Monitor) N(sig Sig) int { return m.counts[sig] }

func (m *Monitor) representative(sig Sig, c Call) Sig {
	key := [2]string{sig.Tool, sig.Class}
	toks := tokenSet(NormArgs(c.Args))
	for _, cl := range m.clusters[key] {
		if jaccard(toks, cl.tokens) >= m.mode.Jaccard {
			return cl.sig
		}
	}
	m.clusters[key] = append(m.clusters[key], cluster{sig: sig, tokens: toks})
	return sig
}

func tokenSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, t := range sessionlog.Distinct(s, sessionlog.TokensCode) {
		out[t] = true
	}
	return out
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	inter := 0
	for t := range a {
		if b[t] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

// IsError reports whether a line looks like an error under ErrorLine; exported for the experiment's
// descriptive tables.
func IsError(line string) bool { return ErrorLine.MatchString(strings.TrimSpace(line)) }

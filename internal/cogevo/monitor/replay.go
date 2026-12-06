package monitor

import (
	"sort"
	"time"
)

// Next is what the agent did after a ladder event (EXP-003 §5.2): the first later call of the same
// action, under the arm's equivalence.
type Next uint8

const (
	// NextNone: the action did not occur again in the session.
	NextNone Next = iota
	// NextSuccessUnchanged: it succeeded, and no possibly-mutating call lies strictly between.
	NextSuccessUnchanged
	// NextSuccessAfterChange: it succeeded after a possibly-mutating call.
	NextSuccessAfterChange
	// NextSameFailure: it failed with the same class.
	NextSameFailure
	// NextOtherFailure: it failed with another class.
	NextOtherFailure
	// NextUnknown: the next occurrence has no recorded outcome.
	NextUnknown
)

// NextNames are the names EXP-003 reports, indexed by Next.
var NextNames = [...]string{"none", "success-unchanged", "success-after-change", "same-failure", "other-failure", "unknown"}

func (n Next) String() string { return NextNames[n] }

// Event is one ladder step: the failure at Index made its signature reach N (2 or 3), with the earlier
// failure of the same signature and what followed.
type Event struct {
	Alert
	// Prev is the index of the previous failure with the same signature.
	Prev int
	Next Next
	// NextIndex is the index of the next occurrence of the action, -1 when there is none.
	NextIndex int
}

// Run is the replay of one session under one arm.
type Run struct {
	Calls  int
	Failed int
	// MaxN is the largest count any signature reached (0 without failures).
	MaxN int
	// Events are the level-2 and level-3 events: for every signature, the failure where its count first
	// reached 2 and the one where it first reached 3.
	Events []Event
	// Alerts are the indices of the failures whose signature had already failed: the repeat calls, one
	// notice each from a deployed monitor.
	Alerts []int
	// RepeatBytes are the alerted calls' argument and result bytes; AllBytes every call's.
	RepeatBytes, AllBytes int
	// LoopTime is the union of the spans from the first to the last failure of every signature that
	// reached 3, and CallSpan the span from the first to the last call; zero when calls have no time.
	LoopTime, CallSpan time.Duration
	// Pairs are (previous failure, current failure) of every merge the arm made, for labelling.
	Pairs [][2]int
}

// Replay runs a fresh monitor over one session's calls under mode.
func Replay(calls []Call, mode Mode) Run {
	m := New(mode)
	r := Run{Calls: len(calls)}
	first := map[Sig]int{}
	last := map[Sig]int{}
	var reached3 []Sig
	for i, c := range calls {
		r.AllBytes += len(c.Args) + len(c.Result)
		a, ok := m.Observe(i, c)
		if c.Outcome == OK {
			if mode.ResetOnOK {
				action := mode.Action(c)
				for sig := range last {
					if sig.Tool == c.Tool && (mode.AnyArgs || sig.Args == action) {
						delete(last, sig)
						delete(first, sig)
					}
				}
			}
			continue
		}
		if c.Outcome == Denied && mode.IgnoreDenied {
			continue
		}
		if c.Outcome != Failed && c.Outcome != Denied {
			continue
		}
		r.Failed++
		sig := m.last
		prev, seen := last[sig]
		last[sig] = i
		if !seen {
			first[sig] = i
			r.MaxN = max(r.MaxN, 1)
			continue
		}
		r.Pairs = append(r.Pairs, [2]int{prev, i})
		r.Alerts = append(r.Alerts, i)
		r.RepeatBytes += len(c.Args) + len(c.Result)
		r.MaxN = max(r.MaxN, a.N)
		if ok && (a.N == 2 || a.N == 3) {
			next, at := mode.next(calls, i, a.Sig)
			r.Events = append(r.Events, Event{Alert: a, Prev: prev, Next: next, NextIndex: at})
		}
		if a.N == 3 {
			reached3 = append(reached3, sig)
		}
	}
	r.LoopTime, r.CallSpan = loopTime(calls, reached3, func(s Sig) (int, int) { return first[s], last[s] })
	return r
}

// next classifies the first call after i that is the same action as calls[i] under mode.
func (m Mode) next(calls []Call, i int, sig Sig) (Next, int) {
	mutated := false
	for j := i + 1; j < len(calls); j++ {
		c := calls[j]
		if !m.sameAction(calls[i], c) {
			if c.Mutating {
				mutated = true
			}
			continue
		}
		switch c.Outcome {
		case OK:
			if mutated {
				return NextSuccessAfterChange, j
			}
			return NextSuccessUnchanged, j
		case Failed, Denied:
			if m.class(c) == sig.Class {
				return NextSameFailure, j
			}
			return NextOtherFailure, j
		}
		return NextUnknown, j
	}
	return NextNone, -1
}

// sameAction is the arm's equivalence of two calls, outcome aside (EXP-003 §3).
func (m Mode) sameAction(a, b Call) bool {
	switch {
	case a.Tool != b.Tool:
		return false
	case m.AnyArgs:
		return true
	case m.Jaccard > 0:
		return jaccard(tokenSet(NormArgs(a.Args)), tokenSet(NormArgs(b.Args))) >= m.Jaccard
	}
	return m.Action(a) == m.Action(b)
}

func (m Mode) class(c Call) string {
	if m.ExitOnly {
		return ExitClass(c)
	}
	return Class(c)
}

// ArgsJaccard is the Jaccard similarity of the code-token sets of two normalized argument strings.
func ArgsJaccard(a, b string) float64 {
	return jaccard(tokenSet(NormArgs(a)), tokenSet(NormArgs(b)))
}

// loopTime returns the union of the [first, last] failure time spans of the signatures in sigs, and the
// span of all calls. Calls without a time make both zero.
func loopTime(calls []Call, sigs []Sig, span func(Sig) (int, int)) (time.Duration, time.Duration) {
	if len(calls) == 0 || calls[0].At.IsZero() || calls[len(calls)-1].At.IsZero() {
		return 0, 0
	}
	type iv struct{ a, b time.Time }
	var ivs []iv
	for _, s := range sigs {
		f, l := span(s)
		if calls[f].At.IsZero() || calls[l].At.IsZero() {
			continue
		}
		ivs = append(ivs, iv{calls[f].At, calls[l].At})
	}
	sort.Slice(ivs, func(i, j int) bool { return ivs[i].a.Before(ivs[j].a) })
	var total time.Duration
	for i := 0; i < len(ivs); {
		a, b := ivs[i].a, ivs[i].b
		j := i + 1
		for ; j < len(ivs) && !ivs[j].a.After(b); j++ {
			if ivs[j].b.After(b) {
				b = ivs[j].b
			}
		}
		total += b.Sub(a)
		i = j
	}
	return total, calls[len(calls)-1].At.Sub(calls[0].At)
}

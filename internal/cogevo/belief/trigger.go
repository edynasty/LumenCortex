package belief

import (
	"path"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

// TriggerKind is why a later call would flag a note (EXP-005 §3.3).
type TriggerKind uint8

const (
	// Touch: a call that may mutate the workspace, with outcome ok, names a basis file.
	Touch TriggerKind = iota + 1
	// Reobserve: a call repeats a bound observation's action and its outcome or class differs.
	Reobserve
)

func (k TriggerKind) String() string {
	if k == Touch {
		return "touch"
	}
	return "reobserve"
}

// Trigger is the first later call that would flag a note version.
type Trigger struct {
	Index int
	Kind  TriggerKind
}

var (
	pathSpan = regexp.MustCompile(`[A-Za-z0-9_./~-]+`)
	fileExt  = regexp.MustCompile(`^[A-Za-z0-9_-]{2,}(\.[A-Za-z0-9_-]+)*\.[A-Za-z][A-Za-z0-9]{0,7}$`)
)

// BaseNames returns the lower-cased base names of the path-like tokens of s: a token holding a slash
// (its last element, at least three bytes) or a file name with an extension, such as fit_peaks.py.
func BaseNames(s string) map[string]bool {
	out := map[string]bool{}
	for _, span := range pathSpan.FindAllString(s, -1) {
		span = strings.TrimRight(span, ".-")
		if strings.Contains(span, "/") {
			base := path.Base(strings.TrimRight(span, "/"))
			if len(base) >= 3 && base != ".." {
				out[strings.ToLower(base)] = true
			}
			continue
		}
		if fileExt.MatchString(span) {
			out[strings.ToLower(span)] = true
		}
	}
	return out
}

// EditTools are the LumenCortex tools that change a file through a structured edit (EXP-005 §5 channel).
var EditTools = map[string]bool{"write_file": true, "apply_patch": true, "replace_in_file": true}

// FirstTrigger finds the first call in calls[from:to] that would flag a note with this basis (lower-cased
// base names) and these bound observations (indices into calls).
func FirstTrigger(calls []monitor.Call, from, to int, basis map[string]bool, bound []int) (Trigger, bool) {
	design := monitor.Mode{}
	type seen struct {
		outcome monitor.Outcome
		class   string
	}
	actions := map[string]seen{}
	for _, b := range bound {
		actions[design.Action(calls[b])] = seen{calls[b].Outcome, monitor.Class(calls[b])}
	}
	for j := from; j < to; j++ {
		c := calls[j]
		if c.Mutating && c.Outcome == monitor.OK && len(basis) > 0 {
			for name := range BaseNames(c.Args) {
				if basis[name] {
					return Trigger{j, Touch}, true
				}
			}
		}
		if s, ok := actions[design.Action(c)]; ok && c.Outcome != monitor.Unknown {
			if c.Outcome != s.outcome || monitor.Class(c) != s.class {
				return Trigger{j, Reobserve}, true
			}
		}
	}
	return Trigger{}, false
}

// Channel names how a call changes the workspace: an edit tool, the shell, or anything else.
func Channel(tool string) string {
	switch {
	case EditTools[tool]:
		return "edit-tool"
	case tool == "bash":
		return "bash"
	}
	return "other"
}

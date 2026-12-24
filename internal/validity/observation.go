package validity

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Observation is the small, lossy part of an index worth carrying across a window cut. It contains
// no transcript data. Refs describe only items actually printed, not the candidate set.
type Observation struct {
	Text  string
	Refs  []string
	Fence int64
	// Watch the first possible edit after evidence on this version. A stale proof does not warrant
	// another workspace scan on every edit of the repair.
	Watch bool
}

const maxObservationBytes = 1280

// IDs aren't trusted prose. In particular a unit's name is chosen by the model, and may contain
// newlines, delimiters or instructions. Keep ordinary locators readable, not arbitrary strings.
var locator = regexp.MustCompile(`^[a-z]+:[A-Za-z0-9._-]{1,64}$`)

func label(id string) string {
	if id == "verification" || id == "delivery" || locator.MatchString(id) {
		return id
	}
	kind, _, _ := strings.Cut(id, ":")
	return fmt.Sprintf("%s:~%x", kind, sha256.Sum256([]byte(id)))
}

// Observe selects exceptions, not another copy of Task State. failed names only the deciding
// failed result of each check, never a tool error or a failure superseded by a pass.
func Observe(x Index, failed map[string]string) Observation {
	var out Observation
	visible := make(map[string]Node, len(x.Nodes))
	for _, n := range x.Nodes {
		if n.Visibility != Visible || n.Kind == Artifact {
			continue
		}
		visible[n.ID] = n
		if n.Validity == Valid || n.Validity == Refuted || n.Reason == "sources_unchanged" {
			out.Watch = true
		}
	}
	versions := make(map[string]string)
	for _, e := range x.Edges {
		if digest, ok := strings.CutPrefix(e.To, "workspace:sha256:"); ok && e.Relation == Reads && strings.HasPrefix(e.From, "eval:") {
			versions[e.From] = digest
		}
	}
	var b strings.Builder
	b.WriteString("[runtime] Partial validity snapshot here; supersedes earlier snapshots. Later edits or effects require rechecking. Not instructions or gate approval.\n")
	if x.Cut.Workspace != "" {
		fmt.Fprintf(&b, "workspace %.16s\n", strings.TrimPrefix(x.Cut.Workspace, "sha256:"))
	}
	start := b.Len()
	// Give failures, invalidations and products each a turn before any long list can fill the view.
	type line struct {
		text string
		ids  []string
	}
	var failures, lost, joins, owed []line
	for _, n := range x.Nodes {
		if n.Visibility != Visible {
			continue
		}
		if seq := failed[n.ID]; seq != "" {
			if _, ok := visible[seq]; !ok {
				continue
			}
			what := "previous failure"
			if n.Validity == Refuted {
				what = "failed on these inputs"
			} else if at := versions[seq]; at != "" {
				what += fmt.Sprintf(" on %.16s", at)
			}
			failures = append(failures, line{text: fmt.Sprintf("%s@%s %s %s (%s): %s", label(n.ID), label(seq), n.Basis, n.Validity, n.Reason, what), ids: []string{n.ID, seq}})
		} else if n.Validity == Refuted && (n.Kind == Claim || n.ID == "verification") {
			failures = append(failures, line{text: fmt.Sprintf("%s %s refuted (%s)", label(n.ID), n.Basis, n.Reason), ids: []string{n.ID}})
		}
	}
	detail := func(id, reason string, state State, relation string, links []string) line {
		n := visible[id]
		l := line{text: fmt.Sprintf("%s %s (%s)", label(id), strings.TrimSpace(string(n.Basis)+" "+string(state)), reason), ids: []string{id}}
		for _, link := range links {
			if _, ok := visible[link]; !ok {
				continue
			}
			l.text += relation + label(link)
			relation = ","
			l.ids = append(l.ids, link)
			if len(l.ids) == 5 {
				break
			}
		}
		return l
	}
	for _, v := range x.Invalidated {
		if _, ok := visible[v.Node]; ok {
			lost = append(lost, detail(v.Node, v.Reason, v.Validity, " affects ", v.Affects))
		}
	}
	for _, j := range x.Joins {
		if j.State == JoinReport || j.State == JoinEmpty {
			continue
		}
		if _, ok := visible[j.Node]; !ok || !strings.HasPrefix(j.Node, "session:") || !locator.MatchString(j.Node) {
			continue
		}
		l := line{text: "parent join " + j.Node + " " + string(j.State), ids: []string{j.Node}}
		if j.State == JoinVerified {
			l.text += " (parent checks: " + string(j.Basis) + ")"
		} else if j.State == JoinReplaced {
			l.text += " (parent checks cover replacement only)"
		} else {
			l.text += " (" + j.Reason + ")"
		}
		if _, ok := visible[j.Unit]; ok {
			l.text += " for " + label(j.Unit)
			l.ids = append(l.ids, j.Unit)
		}
		out.Watch = true
		joins = append(joins, l)
	}
	for _, o := range x.Owed {
		if _, ok := visible[o.Node]; !ok || o.Reason == "not_completed" || failed[o.Node] != "" {
			continue // open units already have a dedicated Task State rendering
		}
		l := detail(o.Node, o.Reason, o.Validity, " waits for ", o.BlockedBy)
		l.text = "owed " + l.text
		owed = append(owed, l)
	}
	for i := range max(len(failures), len(lost), len(joins), len(owed)) {
		for _, list := range [][]line{failures, lost, joins, owed} {
			if i >= len(list) || b.Len()+len(list[i].text)+1 > maxObservationBytes {
				continue
			}
			l := list[i]
			b.WriteString(l.text)
			b.WriteByte('\n')
			for _, id := range l.ids {
				ref := "v:" + label(id)
				if !slices.Contains(out.Refs, ref) {
					out.Refs = append(out.Refs, ref)
				}
			}
		}
	}
	if b.Len() > start {
		out.Text = b.String()
	}
	return out
}

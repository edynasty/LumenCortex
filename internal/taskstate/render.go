package taskstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/workflow"
)

// MaxBlockBytes bounds the Task State block; the objective takes at most MaxBriefBytes of it and the
// notes at most notesRenderBytes.
const MaxBlockBytes = 10240

const maxFactsBytes = 1024

// BlockHeader starts every Task State block, so a reader of a request can tell it from a user row.
const BlockHeader = "[Task State — maintained by the LumenCortex runtime from durable session state; it is not a new user message.]"

// RenderedBlock pairs the bounded Task State prompt text with the exact logical item references whose
// rendered bytes began strictly before the MaxBlockBytes truncation cutoff (REV-F05).
type RenderedBlock struct {
	Text     string
	ItemRefs []string
}

type offsetItemRef struct {
	offset int
	ref    string
}

var itemRefSafeRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,48}$`)

func itemRefID(id string) string {
	if itemRefSafeRE.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "h" + hex.EncodeToString(sum[:8])
}

// NoteItemRef identifies a note in the request envelope, whether shown in the block or by a receipt.
func NoteItemRef(id string) string { return "ts:note:" + itemRefID(id) }

// Objective is the same bounded task description for the agent, verifier and reviewer.
func (s State) Objective(goal string) string {
	if s.Brief != "" {
		goal = s.Brief
	}
	return truncate(strings.TrimSpace(goal), MaxBriefBytes)
}

// Render builds the Task State block: one user message placed after the system prompt in every
// request. It is deterministic and at most MaxBlockBytes. It shows the objective (the brief, else the
// goal), the references the user included, the workflow, the open work units, the notes, the execution
// tasks. Completed units are counted, not listed. Historical failure counters do not enter the
// prompt. wf is the state's workflow runtime, nil when there is none.
func Render(goal string, s State, wf *workflow.Runtime) string {
	return RenderBlock(goal, s, wf).Text
}

// RenderBlock renders the bounded Task State block and returns the logical item refs actually exposed
// within the truncated output (startByteOffset < cutoff). Completed/cancelled work units, notes hidden
// past notesRenderBytes, tasks older than the newest maxRenderedTasks, and items starting at or after
// MaxBlockBytes truncation are excluded.
func RenderBlock(goal string, s State, wf *workflow.Runtime) RenderedBlock {
	var b strings.Builder
	var candidates []offsetItemRef
	record := func(offset int, ref string) {
		candidates = append(candidates, offsetItemRef{offset: offset, ref: ref})
	}

	b.WriteString(BlockHeader)
	b.WriteString("\n\nObjective:\n")
	if s.Brief != "" {
		record(b.Len(), "ts:brief")
	}
	b.WriteString(s.Objective(goal))
	b.WriteString("\n")
	if d := s.Delivery; d != nil {
		b.WriteString("\nRequired delivery (verified after execution; a final reply is not proof):\n")
		for _, f := range d.Files {
			fmt.Fprintf(&b, "- file %s (must change: %t, must be absent: %t)\n", f.Path, f.Changed, f.Absent)
		}
		if d.Branch != "" {
			fmt.Fprintf(&b, "- branch %s\n", d.Branch)
		}
		fmt.Fprintf(&b, "- commit required: %t\n", d.Commit)
	}

	var included []Reference
	for _, r := range s.References {
		if r.State == RefIncluded {
			included = append(included, r)
		}
	}
	if len(included) > 0 {
		b.WriteString("\nReferences the user included (read them with tools when relevant):\n")
		for _, r := range included {
			record(b.Len(), "ts:ref:"+itemRefID(r.ID))
			fmt.Fprintf(&b, "- %s %s", r.Kind, r.Target)
			if r.Kind == RefThread {
				b.WriteString(" (open it with read_thread)")
			}
			if r.Note != "" {
				fmt.Fprintf(&b, " — %s", r.Note)
			}
			if r.NeedsReview() {
				b.WriteString(" (taken over from an agent suggestion: needs review)")
			}
			b.WriteString("\n")
		}
	}

	if wf != nil {
		renderWorkflow(&b, wf, record)
	}

	if s.WorkUnits != nil {
		renderUnits(&b, s.Units(), record)
	}

	if len(s.Notes) > 0 {
		renderNotes(&b, s.Notes, record)
	}

	if len(s.Tasks) > 0 {
		renderTasks(&b, s.Tasks, record)
	}

	fullText := b.String()
	text, cutoff := truncateWithCutoff(fullText, MaxBlockBytes)
	refs := make([]string, 0, len(candidates))
	for _, item := range candidates {
		if item.offset < cutoff {
			refs = append(refs, item.ref)
		}
	}
	return RenderedBlock{Text: text, ItemRefs: refs}
}

func renderWorkflow(b *strings.Builder, wf *workflow.Runtime, record func(int, string)) {
	action := wf.Action()
	b.WriteString("\n")
	record(b.Len(), "ts:workflow")
	fmt.Fprintf(b, "Workflow contract %q is active and binding.\n", wf.Definition.Title)
	fmt.Fprintf(b, "Current action: %s", wf.CurrentAction)
	if action.Title != "" {
		fmt.Fprintf(b, " — %s", action.Title)
	}
	if action.Terminal {
		b.WriteString(" (terminal)")
	}
	b.WriteString("\n")
	if action.Description != "" {
		fmt.Fprintf(b, "%s\n", truncate(action.Description, 1024))
	}
	if action.AllowedTools != nil {
		tools := append([]string(nil), (*action.AllowedTools)...)
		sort.Strings(tools)
		fmt.Fprintf(b, "Allowed tools: %s\n", strings.Join(tools, ", "))
	}
	for _, gate := range wf.PendingGates() {
		fmt.Fprintf(b, "Pending gate: %s (%s)\n", gate.ID, gate.Type)
	}
	if wf.CanFinish() {
		b.WriteString("Completion: the workflow can finish.\n")
	} else {
		fmt.Fprintf(b, "Completion: %s.\n", wf.BlockReason())
	}
	if len(wf.Facts) > 0 {
		raw, _ := json.Marshal(wf.Facts) // map keys are sorted
		fmt.Fprintf(b, "Facts: %s\n", truncate(string(raw), maxFactsBytes))
	}
}

func renderUnits(b *strings.Builder, m *WorkUnitManager, record func(int, string)) {
	counts := map[WorkUnitStatus]int{}
	var open []WorkUnit
	for _, u := range m.List() {
		counts[u.Status]++
		if !terminalWorkStatus(u.Status) {
			open = append(open, u)
		}
	}
	fmt.Fprintf(b, "\nWork units: %d open, %d completed, %d cancelled.\n", len(open), counts[WorkCompleted], counts[WorkCancelled])
	active := m.Current()
	for _, u := range open {
		record(b.Len(), "ts:unit:"+itemRefID(u.ID))
		marker := "-"
		if active != nil && active.ID == u.ID {
			marker = "*"
		}
		fmt.Fprintf(b, "%s %s [%s/%s] %s", marker, u.ID, u.Status, u.Risk, truncate(u.Goal, 512))
		if len(u.RequiredEvidence) > 0 {
			fmt.Fprintf(b, " (required evidence: %s)", truncate(strings.Join(u.RequiredEvidence, ", "), 512))
		}
		if len(u.Checks) > 0 {
			status := map[string]string{}
			for _, r := range u.CheckResults {
				status[r.Check] = r.Status
			}
			parts := make([]string, 0, len(u.Checks))
			for _, check := range u.Checks {
				s := status[check]
				if s == "" {
					s = "pending"
				}
				parts = append(parts, check+": "+s)
			}
			fmt.Fprintf(b, " (checks: %s)", strings.Join(parts, ", "))
		}
		b.WriteString("\n")
	}
	if len(open) > 0 {
		b.WriteString("Use work_unit_update to record evidence and complete units; completing a unit runs its checks. The active unit is marked *.\n")
	}
}

// renderNotes lists the notes newest first within notesRenderBytes; the ones that do not fit are
// counted. Each line names the author, so the model can tell its own notes from the user's.
func renderNotes(b *strings.Builder, notes []Note, record func(int, string)) {
	b.WriteString("\nNotes (kept while older messages leave the window; [user] notes are the user's, [agent] notes were written with note_write")
	for _, n := range notes {
		if n.NeedsReview() {
			b.WriteString(", [user edit of agent text, needs review] notes are the user's wording of agent text: re-check their sources before relying on them")
			break
		}
	}
	b.WriteString("):\n")
	used, shown := 0, 0
	for i := len(notes) - 1; i >= 0; i-- {
		n := notes[i]
		by := n.By
		if n.NeedsReview() {
			by = "user edit of agent text, needs review"
		}
		line := fmt.Sprintf("- %s [%s]: %s", n.ID, by, n.Text)
		label, cites := "cites", n.Cites
		if len(cites) == 0 && len(n.Review) > 0 {
			label, cites = "review", n.Review
		}
		if len(cites) > 0 {
			paths := make([]string, len(cites))
			for j, c := range cites {
				paths[j] = c.Path
			}
			// Paths may be up to 1 KiB each; the cut keeps every line well under the notes budget, so
			// the newest note is always shown and only older ones are counted.
			line += " (" + label + " " + truncate(strings.Join(paths, ", "), maxRenderedCitesBytes) + ")"
		}
		line += "\n"
		if used+len(line) > notesRenderBytes {
			break
		}
		record(b.Len(), NoteItemRef(n.ID))
		b.WriteString(line)
		used += len(line)
		shown++
	}
	if hidden := len(notes) - shown; hidden > 0 {
		fmt.Fprintf(b, "- … %d older notes not shown; read_thread on this thread lists all of them.\n", hidden)
	}
}

// maxRenderedCitesBytes bounds the cites part of one rendered note line.
const maxRenderedCitesBytes = 256

// maxRenderedTasks bounds the execution tasks the block lists: the newest ones, in order.
const maxRenderedTasks = 10

func renderTasks(b *strings.Builder, tasks []Task, record func(int, string)) {
	fmt.Fprintf(b, "\nExecution tasks: %d.\n", len(tasks))
	start := max(0, len(tasks)-maxRenderedTasks)
	for _, t := range tasks[start:] {
		record(b.Len(), "ts:task:"+itemRefID(t.ID))
		state := "proposed, waiting for the user to start it"
		if t.State == TaskStarted {
			state = "started as " + t.SessionID + "; its result arrives as a task_result row"
		}
		fmt.Fprintf(b, "- %s (%s): %s\n", t.ID, state, truncate(t.Objective, 256))
	}
}

// truncate cuts s to at most max bytes at a rune boundary, marking the cut.
func truncate(s string, max int) string {
	out, _ := truncateWithCutoff(s, max)
	return out
}

func truncateWithCutoff(s string, max int) (string, int) {
	if len(s) <= max {
		return s, len(s)
	}
	const mark = "…[truncated]"
	cut := max - len(mark)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + mark, cut
}

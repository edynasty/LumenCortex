package main

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// Query is one evaluation query. Gold names every session that holds the evidence; an empty Gold is
// an abstention query.
type Query struct {
	ID   string   `json:"id"`
	Type string   `json:"type"`
	Text string   `json:"text"`
	Gold []string `json:"gold"`
	// Latest is the gold session holding the current value (UPDATE queries only).
	Latest string `json:"latest,omitempty"`
	// Atom is the normalized evidence text the query was made from; Evidence-in-result checks it.
	// Real-data atoms are not written to committed results.
	Atom string `json:"-"`
	// Covered is true when the atom also appears in a gold session's summary fields (what current
	// recall ranks); false means the evidence exists only in the raw transcript.
	Covered bool `json:"covered"`
}

// Query types.
const (
	TypeErr     = "ERR"     // an error line from a tool result
	TypeCmd     = "CMD"     // a shell command the agent ran
	TypeNote    = "NOTE"    // an agent note
	TypeGoal    = "GOAL"    // the task's objective (topic query)
	TypeAbstain = "ABSTAIN" // evidence from a held-out task: nothing in the corpus should match
	TypePara    = "PARA"    // paraphrase: little lexical overlap with the evidence (synthetic)
	TypeCode    = "CODE"    // identifier written differently in query and evidence (synthetic)
	TypeUpdate  = "UPDATE"  // a fact with an older and a newer value (synthetic)
	TypeCJK     = "CJK"     // Chinese query and evidence (synthetic)
	TypeXLing   = "XLING"   // Chinese query, English evidence (synthetic)
)

var errLine = regexp.MustCompile(`(?i)(error|exception|traceback|failed|failure|fatal|not found|no such file|denied|refused|timed? ?out|cannot|could not|unable to|invalid|missing|undefined|segmentation fault|killed)`)

// AtomCoverage is the descriptive H1 measurement over all candidate atoms of a corpus, before
// sampling: how many raw evidence atoms also appear in their own session's summary fields, verbatim
// (Covered) or as at least 80% of their distinct code tokens (TokenCovered).
type AtomCoverage struct {
	Type         string `json:"type"`
	Atoms        int    `json:"atoms"`
	Covered      int    `json:"covered"`
	TokenCovered int    `json:"tokenCovered"`
}

// tokenCoverage is the share of atom's distinct code tokens present in set.
func tokenCoverage(atom string, set map[string]bool) float64 {
	toks := sessionlog.Distinct(atom, sessionlog.TokensCode)
	if len(toks) == 0 {
		return 0
	}
	n := 0
	for _, t := range toks {
		if set[t] {
			n++
		}
	}
	return float64(n) / float64(len(toks))
}

type candidate struct {
	typ, line, atom, session string
	tool                     string // the tool of the unit the line came from
}

// heldOut splits sessions by task: a deterministic hash puts one task in seven into held (EXP-001
// protocol §4); held tasks are no-answer sources and are never indexed.
func heldOut(ss []*corpus.Session) (keep, held []*corpus.Session) {
	for _, s := range ss {
		h := fnv.New32a()
		h.Write([]byte(s.TaskKey))
		if h.Sum32()%7 == 0 {
			held = append(held, s)
		} else {
			keep = append(keep, s)
		}
	}
	return keep, held
}

// typeRNG derives an independent deterministic PCG stream per query type (CE-05 / LD-08), so
// adding or removing candidates of one type never perturbs another type's sampled queries.
func typeRNG(seed uint64, tag string) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte("type-rng:" + tag))
	s2 := h.Sum64() ^ 0x9e3779b97f4a7c15
	return rand.New(rand.NewPCG(seed^s2, s2))
}

// RealQueries builds the real-data query set from corpus c (EXP-001 protocol §4). Held-out tasks
// (a deterministic hash split) are removed from the returned evaluation corpus; their evidence
// becomes abstention queries. perType bounds each type.
func RealQueries(all *corpus.Corpus, seed uint64, perType int) (*corpus.Corpus, []Query, []AtomCoverage, error) {
	keep, held := heldOut(all.Sessions)
	eval, err := corpus.New(keep)
	if err != nil {
		return nil, nil, nil, err
	}
	rawNorm := map[string]string{}
	sumNorm := map[string]string{}
	sumToks := map[string]map[string]bool{}
	for _, s := range eval.Sessions {
		rawNorm[s.ID] = corpus.Norm(s.Raw)
		sumNorm[s.ID] = corpus.Norm(s.Summary)
		sumToks[s.ID] = map[string]bool{}
		for _, t := range sessionlog.Distinct(s.Summary, sessionlog.TokensCode) {
			sumToks[s.ID][t] = true
		}
	}
	goldOf := func(atom string, field map[string]string) []string {
		var g []string
		for _, s := range eval.Sessions {
			if strings.Contains(field[s.ID], atom) {
				g = append(g, s.ID)
			}
		}
		return g
	}

	evalCands := candidates(eval.Sessions)
	var coverage []AtomCoverage
	for _, typ := range []string{TypeErr, TypeCmd} {
		ac := AtomCoverage{Type: typ}
		for _, cd := range evalCands {
			if cd.typ != typ {
				continue
			}
			ac.Atoms++
			if strings.Contains(sumNorm[cd.session], cd.atom) {
				ac.Covered++
			}
			if tokenCoverage(cd.atom, sumToks[cd.session]) >= 0.8 {
				ac.TokenCovered++
			}
		}
		coverage = append(coverage, ac)
	}

	var qs []Query
	add := func(typ string, text string, gold []string, atom string, covered bool) {
		qs = append(qs, Query{ID: fmt.Sprintf("%s-%03d", typ, countType(qs, typ)+1), Type: typ, Text: text, Gold: gold, Atom: atom, Covered: covered})
	}
	for _, typ := range []string{TypeErr, TypeCmd} {
		trng := typeRNG(seed, typ)
		pool := filterType(evalCands, typ)
		trng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		seen := map[string]bool{}
		for _, cd := range pool {
			if countType(qs, typ) >= perType {
				break
			}
			if seen[cd.atom] {
				continue
			}
			seen[cd.atom] = true
			text := sampleWords(cd.line, 6, trng)
			if text == "" {
				continue
			}
			gold := goldOf(cd.atom, rawNorm)
			if len(gold) == 0 || len(gold) > 5 {
				continue
			}
			covered := false
			for _, g := range gold {
				covered = covered || tokenCoverage(cd.atom, sumToks[g]) >= 0.8
			}
			add(typ, text, gold, cd.atom, covered)
		}
	}
	// Notes: agent-written summary evidence.
	var notes []candidate
	for _, s := range eval.Sessions {
		for _, n := range s.Thread.Notes {
			line := firstLine(n.Text, 200)
			if letters(line) >= 12 {
				notes = append(notes, candidate{typ: TypeNote, line: line, atom: corpus.Norm(line), session: s.ID})
			}
		}
	}
	noteRNG := typeRNG(seed, TypeNote)
	noteRNG.Shuffle(len(notes), func(i, j int) { notes[i], notes[j] = notes[j], notes[i] })
	for _, cd := range notes {
		if countType(qs, TypeNote) >= perType {
			break
		}
		text := sampleWords(cd.line, 6, noteRNG)
		gold := goldOf(cd.atom, sumNorm)
		if text == "" || len(gold) == 0 || len(gold) > 5 {
			continue
		}
		add(TypeNote, text, gold, cd.atom, true)
	}
	// Goals: one topic query per task.
	byTask := map[string][]string{}
	var tasks []string
	for _, s := range eval.Sessions {
		if _, ok := byTask[s.TaskKey]; !ok {
			tasks = append(tasks, s.TaskKey)
		}
		byTask[s.TaskKey] = append(byTask[s.TaskKey], s.ID)
	}
	sort.Strings(tasks)
	goalRNG := typeRNG(seed, TypeGoal)
	for _, key := range tasks {
		if countType(qs, TypeGoal) >= perType {
			break
		}
		goal := eval.ByID[byTask[key][0]].Thread.Goal
		text := sampleWords(corpus.FirstChars(goal, 400), 5, goalRNG)
		if text == "" {
			continue
		}
		add(TypeGoal, text, byTask[key], "", true)
	}
	// Abstention: evidence from held-out tasks that no evaluation session contains.
	heldCands := candidates(held)
	absRNG := typeRNG(seed, TypeAbstain)
	absRNG.Shuffle(len(heldCands), func(i, j int) { heldCands[i], heldCands[j] = heldCands[j], heldCands[i] })
	seen := map[string]bool{}
	for _, cd := range heldCands {
		if countType(qs, TypeAbstain) >= perType {
			break
		}
		if seen[cd.atom] {
			continue
		}
		seen[cd.atom] = true
		text := sampleWords(cd.line, 6, absRNG)
		if text == "" || len(goldOf(cd.atom, rawNorm)) > 0 {
			continue
		}
		add(TypeAbstain, text, nil, cd.atom, false)
	}
	return eval, qs, coverage, nil
}

// candidates are the error lines of tool results and the first lines of shell commands.
func candidates(ss []*corpus.Session) []candidate {
	var out []candidate
	for _, s := range ss {
		for _, u := range sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage) {
			switch u.Kind {
			case sessionlog.KindResult:
				for _, line := range strings.Split(u.Text, "\n") {
					line = strings.TrimSpace(line)
					if len(line) < 24 || len(line) > 160 || letters(line) < 12 || !errLine.MatchString(line) {
						continue
					}
					out = append(out, candidate{typ: TypeErr, line: line, atom: corpus.Norm(line), session: s.ID, tool: u.Tool})
				}
			case sessionlog.KindCall:
				if u.Tool != "shell" && u.Tool != "bash" {
					continue
				}
				for _, line := range strings.Split(u.Text, "\n") {
					// A call unit is "<tool> <arguments>"; the command is the "command" argument.
					cmd, ok := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(line), u.Tool+" "), "command: ")
					if !ok {
						continue
					}
					cmd = strings.TrimSpace(cmd)
					if len(cmd) < 16 || len(cmd) > 160 || letters(cmd) < 8 {
						continue
					}
					out = append(out, candidate{typ: TypeCmd, line: cmd, atom: corpus.Norm(cmd), session: s.ID, tool: u.Tool})
				}
			}
		}
	}
	return out
}

func filterType(cs []candidate, typ string) []candidate {
	var out []candidate
	for _, c := range cs {
		if c.typ == typ {
			out = append(out, c)
		}
	}
	return out
}

func countType(qs []Query, typ string) int {
	n := 0
	for _, q := range qs {
		if q.Type == typ {
			n++
		}
	}
	return n
}

// sampleWords draws up to n content words of line in their original order and surface form: words
// of at least three characters with a letter, not stop words. It returns "" when fewer than three
// qualify. Using surface words rather than either tokenizer's output keeps the query neutral between
// the compared tokenizers.
func sampleWords(line string, n int, rng *rand.Rand) string {
	var words []string
	for _, w := range strings.Fields(line) {
		w = strings.Trim(w, "\"'`()[]{},;:.!?<>")
		if utf8.RuneCountInString(w) < 3 || !strings.ContainsFunc(w, unicode.IsLetter) || isStop(strings.ToLower(w)) {
			continue
		}
		words = append(words, w)
	}
	if len(words) < 3 {
		return ""
	}
	if len(words) <= n {
		return strings.Join(words, " ")
	}
	idx := rng.Perm(len(words))[:n]
	sort.Ints(idx)
	out := make([]string, n)
	for i, j := range idx {
		out[i] = words[j]
	}
	return strings.Join(out, " ")
}

func isStop(w string) bool {
	switch w {
	case "the", "and", "for", "with", "this", "that", "from", "into", "are", "was", "were", "has", "have", "had", "not", "but", "you", "your", "its", "can", "will", "what", "which", "when", "where", "how", "why", "all", "any", "use", "then", "than", "there", "been", "does", "did", "out", "about", "only", "one", "some", "should", "would", "could", "may", "must":
		return true
	}
	return false
}

func letters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

func firstLine(s string, max int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return corpus.FirstChars(strings.TrimSpace(s), max)
}

package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// What the labeller sees (EXP-005 §6, revisions R2-R3): arguments and result each by the anchor-window
// rule, at most 600 bytes each; the result without the echoed command.
const (
	viewBytes = 600
	recentArm = "recent-3"
)

// drawSize is the number of note versions drawn per split for each pair kind (EXP-005 §6).
func drawSize(split string) int {
	if split == "dev" {
		return 30
	}
	return 40
}

// noteRec is one note version with its candidates, the observations each arm binds and its first trigger.
type noteRec struct {
	UID, Trial, Session string
	calls               []monitor.Call
	v                   belief.NoteVersion
	cands               []int
	anchors             []string
	arms                map[string][]int // arm -> call indices, best first
	trig                *belief.Trigger
}

// inputs is measure 0.
type inputs struct {
	TrialsRead          int                 `json:"trialsRead"`
	TrialsInSplit       int                 `json:"trialsInSplit"`
	DuplicateDBs        int                 `json:"duplicateDatabases"`
	Sessions            int                 `json:"sessions"`
	InheritedCalls      int                 `json:"inheritedCalls"`
	NoteWrites          map[string]int      `json:"noteWrites"`
	WritesWithCites     int                 `json:"writesWithCites"`
	AcceptedWithCites   int                 `json:"acceptedWithCites"`
	NoteVersions        int                 `json:"noteVersions"`
	FinalNotes          int                 `json:"finalNotes"`
	FinalNotesWithCites int                 `json:"finalNotesWithCites"`
	Beliefs             corpus.BeliefInputs `json:"taskStateBeliefs"`
	Tables              map[string]int      `json:"tables"`
}

type bcState struct {
	o      options
	arms   []string
	chosen *belief.Binder
	in     inputs
	notes  []*noteRec
}

func partBC(o options) error {
	if o.split != "dev" && o.split != "test" {
		return fmt.Errorf("-split must be dev or test")
	}
	if o.out == "" || o.private == "" || o.dbList == "" {
		return fmt.Errorf("-out, -private and -dbs are required")
	}
	st := &bcState{o: o, in: inputs{NoteWrites: map[string]int{}, Tables: map[string]int{}}}
	if o.arm != "" {
		b, err := belief.ParseBinder(o.arm)
		if err != nil {
			return err
		}
		st.chosen = &b
	} else if o.split == "test" {
		return fmt.Errorf("the test split needs -arm, the binder chosen on dev")
	}
	for _, b := range belief.Binders {
		st.arms = append(st.arms, b.Name())
	}
	st.arms = append(st.arms, recentArm)
	for _, d := range []string{o.out, o.private} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	started := time.Now()
	err := corpus.EachDB(o.dbList, o.dbRoot, func(sum string, ss []*corpus.Session) error {
		st.in.TrialsRead++
		if len(ss) == 0 {
			st.in.DuplicateDBs++
			return nil
		}
		key := ss[0].Task
		if key == "" {
			key = "db:" + sum
		}
		if splitOf(key) == o.split {
			st.trial(key, ss)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := st.writeBindPairs(); err != nil {
		return err
	}
	if st.chosen != nil {
		if err := st.writeTrigPairs(); err != nil {
			return err
		}
	}
	if o.split == "dev" {
		if err := st.writeInspection(); err != nil {
			return err
		}
	}
	b, c := st.partB(), st.partC()
	if err := writeJSON(filepath.Join(o.out, "metrics.json"), map[string]any{"inputs": st.in, "partB": b, "partC": c}); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(o.out, "meta.json"), meta(started, map[string]any{"split": o.split, "arm": o.arm, "seed": o.seed})); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	writeTablesBC(f, o.split, st.in, b, c)
	return nil
}

// trial reads one trial's sessions in id order (a forked child after its parent).
func (st *bcState) trial(key string, ss []*corpus.Session) {
	st.in.TrialsInSplit++
	counted := false
	earlier := map[string]bool{}
	for _, s := range ss {
		st.in.Sessions++
		if !counted && s.DBRows != nil {
			for t, n := range s.DBRows {
				st.in.Tables[t] += n
			}
			counted = true
		}
		st.in.Beliefs.Claims += s.Beliefs.Claims
		st.in.Beliefs.Verification += s.Beliefs.Verification
		st.in.Beliefs.WorkUnits += s.Beliefs.WorkUnits
		for _, n := range s.Thread.Notes {
			st.in.FinalNotes++
			if len(n.Cites) > 0 {
				st.in.FinalNotesWithCites++
			}
		}
		calls := monitor.Calls(s)
		inherited := make([]bool, len(calls))
		for i, c := range calls {
			if c.ID != "" && earlier[c.ID] {
				inherited[i] = true
				st.in.InheritedCalls++
			}
		}
		for _, c := range calls {
			earlier[c.ID] = true
		}
		writes, versions := belief.Notes(calls, belief.RawArgs(s), inherited)
		for _, w := range writes {
			st.in.NoteWrites[belief.WriteOutcomeNames[w.Outcome]]++
			if w.CitesGiven {
				st.in.WritesWithCites++
			}
			if w.Outcome == belief.Accepted && w.CitesKept > 0 {
				st.in.AcceptedWithCites++
			}
		}
		st.in.NoteVersions += len(versions)
		if len(versions) == 0 {
			continue
		}
		toks := make([]belief.TokenSet, len(calls)) // filled on first use
		tokens := func(i int) belief.TokenSet {
			if toks[i] == nil {
				toks[i] = belief.Tokens(calls[i].Tool + "\n" + belief.ObservationText(calls[i]))
			}
			return toks[i]
		}
		for _, v := range versions {
			n := &noteRec{UID: fmt.Sprintf("%s#%d", s.ID, calls[v.Call].Seq), Trial: key, Session: s.ID, calls: calls, v: v,
				anchors: belief.Anchors(v.Text), arms: map[string][]int{}}
			for j := 0; j < v.Call; j++ {
				if belief.Candidate(calls[j]) {
					n.cands = append(n.cands, j)
				}
			}
			ct := make([]belief.TokenSet, len(n.cands))
			for k, j := range n.cands {
				ct[k] = tokens(j)
			}
			for _, b := range belief.Binders {
				n.arms[b.Name()] = n.at(b.Bind(n.anchors, n.cands, ct))
			}
			n.arms[recentArm] = n.at(belief.Recent(n.cands, 3))
			if st.chosen != nil {
				bound := n.arms[st.chosen.Name()]
				basis := belief.BaseNames(v.Text)
				for _, b := range bound {
					for name := range belief.BaseNames(calls[b].Args) {
						basis[name] = true
					}
				}
				if t, ok := belief.FirstTrigger(calls, v.Call+1, v.End, basis, bound); ok {
					n.trig = &t
				}
			}
			st.notes = append(st.notes, n)
		}
	}
}

// at maps positions in the candidate list to call indices.
func (n *noteRec) at(pos []int) []int {
	out := make([]int, len(pos))
	for i, p := range pos {
		out[i] = n.cands[p]
	}
	return out
}

// armB is one Part B arm's unlabelled measures.
type armB struct {
	Arm       string  `json:"arm"`
	BoundAny  share   `json:"boundAny"`
	MeanBound float64 `json:"meanBound"`
}

type resultB struct {
	NoteVersions     int     `json:"noteVersions"`
	WithCandidates   int     `json:"withCandidates"`
	CandidatesMedian float64 `json:"candidatesMedian"`
	AnchorsMedian    float64 `json:"anchorsMedian"`
	Cites            share   `json:"citesCoverage"`
	Arms             []armB  `json:"arms"`
}

func (st *bcState) partB() resultB {
	r := resultB{NoteVersions: len(st.notes)}
	var nc, na []int
	cites := 0
	for _, n := range st.notes {
		nc, na = append(nc, len(n.cands)), append(na, len(n.anchors))
		if len(n.cands) > 0 {
			r.WithCandidates++
		}
		if len(n.v.Cites) > 0 {
			cites++
		}
	}
	r.CandidatesMedian, r.AnchorsMedian = median(nc), median(na)
	r.Cites = wilsonShare(cites, len(st.notes))
	for _, a := range st.arms {
		bound, total := 0, 0
		for _, n := range st.notes {
			if len(n.arms[a]) > 0 {
				bound++
			}
			total += len(n.arms[a])
		}
		r.Arms = append(r.Arms, armB{Arm: a, BoundAny: wilsonShare(bound, len(st.notes)), MeanBound: ratio(float64(total), float64(len(st.notes)))})
	}
	return r
}

type resultC struct {
	Arm               string         `json:"arm"`
	NoteVersions      int            `json:"noteVersions"`
	WithTrigger       share          `json:"withTrigger"`
	ByKind            map[string]int `json:"byKind"`
	Channel           map[string]int `json:"channel"`
	EndedAfterTrigger share          `json:"endedAfterTrigger"`
	FinalWithTrigger  share          `json:"finalWithTrigger"`
}

func (st *bcState) partC() *resultC {
	if st.chosen == nil {
		return nil
	}
	r := &resultC{Arm: st.chosen.Name(), NoteVersions: len(st.notes), ByKind: map[string]int{}, Channel: map[string]int{}}
	with, ended, final, finalWith := 0, 0, 0, 0
	for _, n := range st.notes {
		if n.v.EndBy == belief.EndSessionEnd {
			final++
		}
		if n.trig == nil {
			continue
		}
		with++
		r.ByKind[n.trig.Kind.String()]++
		r.Channel[belief.Channel(n.calls[n.trig.Index].Tool)]++
		if n.v.EndBy == belief.EndSessionEnd {
			finalWith++
		} else {
			ended++
		}
	}
	r.WithTrigger = wilsonShare(with, len(st.notes))
	r.EndedAfterTrigger = wilsonShare(ended, with)
	r.FinalWithTrigger = wilsonShare(finalWith, final)
	return r
}

// pairView is what the labeller sees of one pair.
type pairView struct {
	ID     string `json:"id"`
	Note   string `json:"note"`
	Tool   string `json:"tool"`
	Args   string `json:"args"`
	Result string `json:"result"`
}

func view(id string, n *noteRec, call int) pairView {
	c := n.calls[call]
	return pairView{ID: id, Note: n.v.Text, Tool: c.Tool, Args: belief.Excerpt(c.Args, n.anchors, viewBytes),
		Result: belief.Excerpt(sessionlog.ResultText(withoutEcho(c.Result)), n.anchors, viewBytes)}
}

// withoutEcho drops the top-level "command" member a shell result echoes (R2): it repeats the
// arguments shown above it and would fill the excerpt's head before the output.
func withoutEcho(result string) string {
	var v map[string]json.RawMessage
	if json.Unmarshal([]byte(result), &v) != nil || v["command"] == nil {
		return result
	}
	delete(v, "command")
	b, err := json.Marshal(v)
	if err != nil {
		return result
	}
	return string(b)
}

// bindKey is the key of a binding draw: which arms bound which pair to which note. No transcript text.
type bindKey struct {
	Split string             `json:"split"`
	Arms  []string           `json:"arms"`
	Notes []bindKeyNote      `json:"notes"`
	Pairs map[string]pairKey `json:"pairs"`
}

type bindKeyNote struct {
	Note       string              `json:"note"`
	Trial      string              `json:"trial"`
	Session    string              `json:"session"`
	Candidates int                 `json:"candidates"`
	Arms       map[string][]string `json:"arms"`
}

type pairKey struct {
	Note string `json:"note"`
	Seq  int64  `json:"seq"`
}

// draw returns k of the notes accepted by keep, uniformly, in draw order.
func (st *bcState) draw(stream string, keep func(*noteRec) bool) []*noteRec {
	var pool []*noteRec
	for _, n := range st.notes {
		if keep(n) {
			pool = append(pool, n)
		}
	}
	rng := rand.New(rand.NewPCG(st.o.seed, hash64(stream)))
	rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	return pool[:min(drawSize(st.o.split), len(pool))]
}

// writeBindPairs draws the binding note versions and writes their pairs, each (note, observation) once
// under a random id whatever arms bound it: dev pairs every arm's observations, test the chosen arm's and
// recent-3's (EXP-005 §6).
func (st *bcState) writeBindPairs() error {
	arms := st.arms
	if st.o.split == "test" {
		arms = []string{st.chosen.Name(), recentArm}
	}
	drawn := st.draw("bind", func(n *noteRec) bool { return len(n.cands) > 0 })
	type ref struct {
		n    *noteRec
		call int
	}
	var refs []ref
	index := map[string]int{}
	for _, n := range drawn {
		for _, a := range arms {
			for _, c := range n.arms[a] {
				k := fmt.Sprintf("%s@%d", n.UID, c)
				if _, ok := index[k]; !ok {
					index[k] = len(refs)
					refs = append(refs, ref{n, c})
				}
			}
		}
	}
	rng := rand.New(rand.NewPCG(st.o.seed, hash64("bind-ids")))
	order := rng.Perm(len(refs))
	ids := make([]string, len(refs))
	key := bindKey{Split: st.o.split, Arms: arms, Pairs: map[string]pairKey{}}
	var views []pairView
	for pos, i := range order {
		ids[i] = fmt.Sprintf("%s-b-%03d", st.o.split, pos+1)
		key.Pairs[ids[i]] = pairKey{Note: refs[i].n.UID, Seq: refs[i].n.calls[refs[i].call].Seq}
		views = append(views, view(ids[i], refs[i].n, refs[i].call))
	}
	for _, n := range drawn {
		kn := bindKeyNote{Note: n.UID, Trial: n.Trial, Session: n.Session, Candidates: len(n.cands), Arms: map[string][]string{}}
		for _, a := range arms {
			kn.Arms[a] = []string{}
			for _, c := range n.arms[a] {
				kn.Arms[a] = append(kn.Arms[a], ids[index[fmt.Sprintf("%s@%d", n.UID, c)]])
			}
		}
		key.Notes = append(key.Notes, kn)
	}
	if err := writeJSONL(filepath.Join(st.o.private, "bind-pairs.jsonl"), views); err != nil {
		return err
	}
	return writeJSON(filepath.Join(st.o.out, "bind-key.json"), key)
}

// trigKeyEntry is the key of one trigger pair. No transcript text.
type trigKeyEntry struct {
	Note       string `json:"note"`
	Trial      string `json:"trial"`
	Session    string `json:"session"`
	TriggerSeq int64  `json:"triggerSeq"`
	Kind       string `json:"kind"`
	Channel    string `json:"channel"`
	EndBy      string `json:"endBy"`
}

func (st *bcState) writeTrigPairs() error {
	drawn := st.draw("trig", func(n *noteRec) bool { return n.trig != nil })
	rng := rand.New(rand.NewPCG(st.o.seed, hash64("trig-ids")))
	order := rng.Perm(len(drawn))
	key := map[string]trigKeyEntry{}
	var views []pairView
	for pos, i := range order {
		n := drawn[i]
		id := fmt.Sprintf("%s-t-%03d", st.o.split, pos+1)
		t := n.calls[n.trig.Index]
		key[id] = trigKeyEntry{Note: n.UID, Trial: n.Trial, Session: n.Session, TriggerSeq: t.Seq, Kind: n.trig.Kind.String(),
			Channel: belief.Channel(t.Tool), EndBy: n.v.EndBy}
		views = append(views, view(id, n, n.trig.Index))
	}
	if err := writeJSONL(filepath.Join(st.o.private, "trig-pairs.jsonl"), views); err != nil {
		return err
	}
	return writeJSON(filepath.Join(st.o.out, "trig-key.json"), map[string]any{"split": st.o.split, "arm": st.chosen.Name(), "pairs": key})
}

// writeInspection writes every dev note version with what each arm binds and its first trigger, for
// finding defects on dev (private: it holds transcript text). It is not written for test.
func (st *bcState) writeInspection() error {
	type obs struct {
		Arms []string `json:"arms"`
		pairView
	}
	type row struct {
		Note    string   `json:"note"`
		Text    string   `json:"text"`
		Cites   []string `json:"cites,omitempty"`
		EndBy   string   `json:"endBy"`
		Cands   int      `json:"candidates"`
		Anchors []string `json:"anchors"`
		Bound   []obs    `json:"bound"`
		Trigger *obs     `json:"trigger,omitempty"`
	}
	var rows []row
	for _, n := range st.notes {
		r := row{Note: n.UID, Text: n.v.Text, Cites: n.v.Cites, EndBy: n.v.EndBy, Cands: len(n.cands), Anchors: n.anchors}
		by := map[int][]string{}
		var calls []int
		for _, a := range st.arms {
			for _, c := range n.arms[a] {
				if by[c] == nil {
					calls = append(calls, c)
				}
				by[c] = append(by[c], a)
			}
		}
		sort.Ints(calls)
		for _, c := range calls {
			r.Bound = append(r.Bound, obs{Arms: by[c], pairView: view(fmt.Sprint(n.calls[c].Seq), n, c)})
		}
		if n.trig != nil {
			r.Trigger = &obs{Arms: []string{n.trig.Kind.String()}, pairView: view(fmt.Sprint(n.calls[n.trig.Index].Seq), n, n.trig.Index)}
		}
		rows = append(rows, r)
	}
	return writeJSONL(filepath.Join(st.o.private, "notes.jsonl"), rows)
}

func writeJSONL[T any](path string, rows []T) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

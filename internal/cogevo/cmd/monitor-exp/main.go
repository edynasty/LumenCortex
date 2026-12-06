// Command monitor-exp runs EXP-003 (docs/cognitive-evolution/experiments/EXP-003-repeated-failure-monitor.md):
// it replays the tool calls of stored LumenCortex TB2 trials and OMP sessions through the
// repeated-failure monitor under five signature arms, one split at a time, and draws the pairs a
// labeller judges. It calls no model. Committed output holds counts only; transcript text goes to the
// private directory.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

type options struct {
	dbList, dbRoot, ompRoot, ompProject, before, split, out, private string
	pairs                                                            int
	seed                                                             uint64
	scoreKey, scoreLabels                                            string
}

func main() {
	var o options
	flag.StringVar(&o.dbList, "dbs", "", "file listing LumenCortex TB2 trial databases, one path per line")
	flag.StringVar(&o.dbRoot, "dbroot", ".", "directory the -dbs paths are relative to")
	flag.StringVar(&o.ompRoot, "omp-root", "", "the OMP sessions root")
	flag.StringVar(&o.ompProject, "omp-project", "-IdeaProjects-me-LumenCortex", "OMP project directory name")
	flag.StringVar(&o.before, "omp-before", "2026-12-01", "leave out OMP sessions last written on or after this date")
	flag.StringVar(&o.split, "split", "", "dev | test")
	flag.StringVar(&o.out, "out", "", "results directory (counts only)")
	flag.StringVar(&o.private, "private", "", "directory for transcript-derived files (outside the repository)")
	flag.IntVar(&o.pairs, "pairs", 30, "pairs drawn per stratum")
	flag.Uint64Var(&o.seed, "seed", 3, "sampling seed")
	flag.StringVar(&o.scoreKey, "score-key", "", "score mode: the key file of a pair draw")
	flag.StringVar(&o.scoreLabels, "score-labels", "", "score mode: the labels, {\"id\": \"Y\"|\"N\"}")
	flag.Parse()
	var err error
	if o.scoreKey != "" {
		err = score(o)
	} else {
		err = run(o)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// arm is one signature variant of EXP-003 §3. Labelled arms contribute their merged pairs to §6.
type arm struct {
	name     string
	mode     monitor.Mode
	labelled bool
}

var arms = []arm{
	{"design", monitor.Mode{}, true},
	{"raw-args", monitor.Mode{RawArgs: true}, true},
	{"exit-only", monitor.Mode{ExitOnly: true}, true},
	{"jaccard-0.8", monitor.Mode{Jaccard: 0.8}, true},
	{"error-persists", monitor.Mode{AnyArgs: true}, false},
}

const (
	nearMiss       = "near-miss"
	nearMissWindow = 10
	nearMissJacc   = 0.5
	cutBytes       = 300
)

// splitOf assigns a trial to dev or test by its key (EXP-003 §4).
func splitOf(key string) string {
	h := fnv.New32a()
	h.Write([]byte("exp003:" + key))
	if h.Sum32()%2 == 0 {
		return "dev"
	}
	return "test"
}

// trial is one arm's replay of one trial.
type trial struct {
	maxN   int
	reward *float64
	// next counts what followed each level-2 ([0]) and level-3 ([1]) event.
	next                                          [2][len(monitor.NextNames)]int
	calls, failed, repeats, repeatBytes, allBytes int
	loop, span                                    time.Duration
}

type tally struct {
	trials                           []trial
	sessions, sessionsN2, sessionsN3 int
}

type corpusCount struct {
	TrialsRead     int `json:"trialsRead"`
	TrialsInSplit  int `json:"trialsInSplit"`
	DuplicateDBs   int `json:"duplicateDatabases,omitempty"`
	Sessions       int `json:"sessionsInSplit"`
	SessionsNoCall int `json:"sessionsWithoutToolCalls"`
	// InheritedCalls are calls that repeat a call an earlier session of the corpus recorded first (same
	// tool call id and recorded content, not run by the session itself; corpus.Lineage): a forked
	// subagent's (EXP-003 R3) or an OMP session resumed into a new file (T6, EXP-008 §9 T1). They are
	// left out. CopiedAcross counts those first recorded in another trial; IDCollisions counts calls
	// that share an earlier session's id without being copies, which are kept (EXP-008 §9 T3).
	InheritedCalls int `json:"inheritedCallsDropped"`
	CopiedAcross   int `json:"inheritedFromOtherTrials"`
	IDCollisions   int `json:"idCollisions"`
	SkippedFiles   int `json:"skippedFiles,omitempty"`
}

type state struct {
	o       options
	tallies map[string][]*tally // corpus -> per arm
	// overlap counts, per corpus, the design arm's level-2 events and those raw-args also alerts on.
	overlap map[string]*[2]int
	counts  map[string]*corpusCount
	draws   map[string]*reservoir
	events  *json.Encoder
	order   []string
	// lineage is each corpus's attribution of tool-call ids to the session that recorded them first;
	// trialOf maps a session to its trial (database hash or top-level OMP session).
	lineage map[string]*corpus.Lineage
	trialOf map[string]map[string]string
}

func run(o options) error {
	if o.split != "dev" && o.split != "test" {
		return fmt.Errorf("-split must be dev or test")
	}
	if o.out == "" || o.private == "" || o.dbList == "" || o.ompRoot == "" {
		return fmt.Errorf("-out, -private, -dbs and -omp-root are required")
	}
	before, err := time.Parse(time.DateOnly, o.before)
	if err != nil {
		return err
	}
	for _, d := range []string{o.out, o.private} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	ev, err := os.Create(filepath.Join(o.private, "events.jsonl"))
	if err != nil {
		return err
	}
	defer ev.Close()
	st := &state{o: o, tallies: map[string][]*tally{}, overlap: map[string]*[2]int{}, counts: map[string]*corpusCount{}, draws: map[string]*reservoir{}, events: json.NewEncoder(ev)}
	for _, a := range arms {
		if a.labelled {
			st.draws[a.name] = newReservoir(o.pairs, o.seed, a.name)
		}
	}
	st.draws[nearMiss] = newReservoir(o.pairs, o.seed, nearMiss)
	started := time.Now()
	if err := st.lineages(before); err != nil {
		return err
	}

	err = corpus.EachDB(o.dbList, o.dbRoot, func(sum string, ss []*corpus.Session) error {
		c := st.count("tb2")
		c.TrialsRead++
		if len(ss) == 0 {
			c.DuplicateDBs++
			return nil
		}
		st.trial("tb2", tb2Key(sum, ss), ss[0].Reward, ss)
		return nil
	})
	if err != nil {
		return err
	}
	skipped, err := corpus.EachOMP(o.ompRoot, o.ompProject, 0, before, true, func(tree []*corpus.Session) error {
		st.count("omp").TrialsRead++
		st.trial("omp", tree[0].ID, nil, tree)
		return nil
	})
	if err != nil {
		return err
	}
	st.count("omp").SkippedFiles = skipped

	ms := st.metrics()
	if err := writeJSON(filepath.Join(o.out, "metrics.json"), ms); err != nil {
		return err
	}
	if err := st.writePairs(); err != nil {
		return err
	}
	meta := map[string]any{
		"args": redactHome(os.Args[1:]), "at": time.Now().UTC().Format(time.RFC3339), "seconds": time.Since(started).Seconds(),
		"go": runtime.Version(), "goarch": runtime.GOARCH, "split": o.split, "counts": st.counts, "overlapRawArgs": st.overlap,
		"strata": st.drawCounts(),
	}
	if err := writeJSON(filepath.Join(o.out, "meta.json"), meta); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	writeTables(f, o.split, ms, st.overlap, st.counts, st.drawCounts())
	return nil
}

// tb2Key is a TB2 trial's split key: its task, or its database hash when the trial records none.
func tb2Key(sum string, ss []*corpus.Session) string {
	if ss[0].Task != "" {
		return ss[0].Task
	}
	return "db:" + sum
}

// lineages reads both corpora once before the replay and attributes every tool-call id to the
// session that recorded it first (T6): a trial is replayed alone, but a copy can sit in any trial.
func (st *state) lineages(before time.Time) error {
	st.lineage, st.trialOf = map[string]*corpus.Lineage{}, map[string]map[string]string{}
	refs := map[string][]corpus.CallRef{}
	add := func(c, trial string, ss []*corpus.Session) {
		if st.trialOf[c] == nil {
			st.trialOf[c] = map[string]string{}
		}
		for _, s := range ss {
			st.trialOf[c][s.ID] = trial
		}
		refs[c] = append(refs[c], corpus.Refs(ss)...)
	}
	err := corpus.EachDB(st.o.dbList, st.o.dbRoot, func(sum string, ss []*corpus.Session) error {
		if len(ss) > 0 {
			add("tb2", "db:"+sum, ss)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if _, err := corpus.EachOMP(st.o.ompRoot, st.o.ompProject, 0, before, true, func(tree []*corpus.Session) error {
		add("omp", tree[0].ID, tree)
		return nil
	}); err != nil {
		return err
	}
	for _, c := range []string{"tb2", "omp"} {
		st.lineage[c] = corpus.NewLineage(refs[c])
	}
	return nil
}

func (st *state) count(c string) *corpusCount {
	if st.counts[c] == nil {
		st.counts[c] = &corpusCount{}
		st.order = append(st.order, c)
	}
	return st.counts[c]
}

// trial replays every session of one trial under every arm.
func (st *state) trial(c, key string, reward *float64, ss []*corpus.Session) {
	if splitOf(key) != st.o.split {
		return
	}
	cnt := st.count(c)
	cnt.TrialsInSplit++
	if st.tallies[c] == nil {
		st.tallies[c] = make([]*tally, len(arms))
		for i := range arms {
			st.tallies[c][i] = &tally{}
		}
		st.overlap[c] = &[2]int{}
	}
	trials := make([]trial, len(arms))
	for i := range trials {
		trials[i].reward = reward
	}
	lin, trialOf := st.lineage[c], st.trialOf[c]
	cnt.IDCollisions = lin.Collisions()
	for _, s := range ss {
		cnt.Sessions++
		var calls []monitor.Call
		for _, call := range monitor.Calls(s) {
			if lin.Copied(s.ID, call.ID) {
				cnt.InheritedCalls++
				if trialOf[lin.Owner(s.ID, call.ID)] != trialOf[s.ID] {
					cnt.CopiedAcross++
				}
				continue
			}
			calls = append(calls, call)
		}
		if len(calls) == 0 {
			cnt.SessionsNoCall++
		}
		runs := make([]monitor.Run, len(arms))
		for ai, a := range arms {
			r := monitor.Replay(calls, a.mode)
			runs[ai] = r
			t, tl := &trials[ai], st.tallies[c][ai]
			t.maxN = max(t.maxN, r.MaxN)
			t.calls += r.Calls
			t.failed += r.Failed
			t.repeats += len(r.Alerts)
			t.repeatBytes += r.RepeatBytes
			t.allBytes += r.AllBytes
			if r.CallSpan > 0 {
				t.loop += r.LoopTime
				t.span += r.CallSpan
			}
			for _, e := range r.Events {
				t.next[e.N-2][e.Next]++
			}
			tl.sessions++
			if r.MaxN >= 2 {
				tl.sessionsN2++
			}
			if r.MaxN >= 3 {
				tl.sessionsN3++
			}
			if a.labelled {
				for _, p := range r.Pairs {
					st.draws[a.name].offer(func() pairRef { return newPair(c, key, s, calls, p) })
				}
			}
		}
		raw := map[int]bool{}
		for _, i := range runs[1].Alerts {
			raw[i] = true
		}
		for _, e := range runs[0].Events {
			if e.N == 2 {
				st.overlap[c][0]++
				if raw[e.Index] {
					st.overlap[c][1]++
				}
			}
		}
		for ai, r := range runs {
			for _, e := range r.Events {
				st.events.Encode(newEventRow(arms[ai].name, c, key, s, calls, e))
			}
		}
		st.nearMisses(c, key, s, calls)
	}
	for ai := range arms {
		st.tallies[c][ai].trials = append(st.tallies[c][ai].trials, trials[ai])
	}
}

// nearMisses offers the pairs the design arm does not merge although the later failure's most recent
// earlier failure of the same tool is close and has similar arguments (EXP-003 §6).
func (st *state) nearMisses(c, key string, s *corpus.Session, calls []monitor.Call) {
	design := monitor.Mode{}
	lastFail := map[string]int{}
	for j, cj := range calls {
		if cj.Outcome != monitor.Failed && cj.Outcome != monitor.Denied {
			continue
		}
		if i, ok := lastFail[cj.Tool]; ok && j-i <= nearMissWindow &&
			design.Sig(calls[i]) != design.Sig(cj) && monitor.ArgsJaccard(calls[i].Args, cj.Args) >= nearMissJacc {
			st.draws[nearMiss].offer(func() pairRef { return newPair(c, key, s, calls, [2]int{i, j}) })
		}
		lastFail[cj.Tool] = j
	}
}

// eventRow is one ladder event of one arm, for inspecting defects on dev (private).
type eventRow struct {
	Arm      string `json:"arm"`
	Corpus   string `json:"corpus"`
	Trial    string `json:"trial"`
	Session  string `json:"session"`
	Seq      int64  `json:"seq"`
	N        int    `json:"n"`
	Next     string `json:"next"`
	Tool     string `json:"tool"`
	PrevArgs string `json:"prevArgs"`
	Args     string `json:"args"`
	Class    string `json:"class"`
	// SameBatch: the failure was issued in the same assistant message as the previous one with this
	// signature, before that one's result was seen.
	SameBatch bool     `json:"sameBatch,omitempty"`
	Between   []string `json:"between,omitempty"`
	NextArgs  string   `json:"nextArgs,omitempty"`
	NextLine  string   `json:"nextLine,omitempty"`
}

func newEventRow(arm, c, key string, s *corpus.Session, calls []monitor.Call, e monitor.Event) eventRow {
	call := calls[e.Index]
	row := eventRow{Arm: arm, Corpus: c, Trial: key, Session: s.ID, Seq: call.Seq, N: e.N, Next: e.Next.String(), Tool: call.Tool,
		PrevArgs: cut(calls[e.Prev].Args, 200), Args: cut(call.Args, 200), Class: e.Sig.Class, SameBatch: calls[e.Prev].Batch == call.Batch}
	if e.NextIndex >= 0 {
		for _, b := range calls[e.Index+1 : e.NextIndex] {
			if len(row.Between) == 20 {
				row.Between = append(row.Between, "...")
				break
			}
			row.Between = append(row.Between, b.Tool)
		}
		row.NextArgs = cut(calls[e.NextIndex].Args, 200)
		row.NextLine = cut(monitor.FailureLine(calls[e.NextIndex]), 200)
	}
	return row
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

func redactHome(args []string) []string {
	home, _ := os.UserHomeDir()
	out := make([]string, len(args))
	for i, a := range args {
		if home != "" {
			a = strings.ReplaceAll(a, home, "~")
		}
		out[i] = a
	}
	return out
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

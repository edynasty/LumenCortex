// Command attention-exp runs EXP-008 (docs/cognitive-evolution/experiments/EXP-008-error-triggered-push.md):
// it replays stored LumenCortex TB2 trials and OMP sessions in start order, and at every failed tool
// call of the split under study decides what each arm of the error-triggered precedent push would
// show, against a history of the sessions that had ended by then. It calls no model. Committed output
// holds counts, rates, timings and locators; transcript text goes to the private directory.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

type options struct {
	dbList, dbRoot, ompRoot, ompProject, before, split, out, private, corpora string
	labels                                                                    int
	seed                                                                      uint64
	scoreKey, scoreLabels                                                     string
}

func main() {
	var o options
	flag.StringVar(&o.dbList, "dbs", "", "file listing LumenCortex TB2 trial databases, one path per line")
	flag.StringVar(&o.dbRoot, "dbroot", ".", "directory the -dbs paths are relative to")
	flag.StringVar(&o.ompRoot, "omp-root", "", "the OMP sessions root")
	flag.StringVar(&o.ompProject, "omp-project", "-IdeaProjects-me-LumenCortex", "OMP project directory name")
	flag.StringVar(&o.before, "omp-before", "2026-12-01", "leave out OMP sessions last written on or after this date")
	flag.StringVar(&o.corpora, "corpora", "tb2,omp", "corpora to run")
	flag.StringVar(&o.split, "split", "", "dev | test")
	flag.StringVar(&o.out, "out", "", "results directory (counts only)")
	flag.StringVar(&o.private, "private", "", "directory for transcript-derived files (outside the repository)")
	flag.IntVar(&o.labels, "labels", 40, "pushes drawn per stratum and corpus for labelling (0: none)")
	flag.Uint64Var(&o.seed, "seed", 8, "sampling seed")
	flag.StringVar(&o.scoreKey, "score-key", "", "score mode: the key file of a label draw")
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

// splitOf assigns a trial to dev or test by its key (EXP-008 §4, as revised in §9 P5).
func splitOf(key string) string { return corpus.Split("exp008:", key) }

type trialInfo struct {
	key      string
	reward   *float64
	sessions []*corpus.Session
}

// sessInfo is what the replay needs about one session, computed once.
type sessInfo struct {
	trial     *trialInfo
	inSplit   bool
	calls     []monitor.Call
	inherited map[int]bool
	// resultBytes is every result's length as stored; reqAfter maps a result seq to the number of
	// model requests (assistant messages) after its row.
	resultBytes int
	reqAfter    map[int64]int
}

type corpusCount struct {
	Trials         int `json:"trials"`
	TrialsInSplit  int `json:"trialsInSplit"`
	DuplicateDBs   int `json:"duplicateDatabases,omitempty"`
	Sessions       int `json:"sessions"`
	SessionsSplit  int `json:"sessionsInSplit"`
	InheritedCalls int `json:"inheritedCallsInSplit"`
	// CopiedAcross counts the inherited calls in split whose first session is in another trial (§9 T1);
	// Lineages and LineageSessions count the lineages of more than one session in the corpus;
	// IDCollisions counts calls that share an earlier session's id without being copies (§9 T3).
	CopiedAcross    int `json:"inheritedFromOtherTrials"`
	Lineages        int `json:"lineages"`
	LineageSessions int `json:"lineageSessions"`
	IDCollisions    int `json:"idCollisions"`
	SkippedFiles    int `json:"skippedFiles,omitempty"`
	HistoryUnits    int `json:"historyUnitsAtEnd"`
}

func load(o options, c string, before time.Time, cnt *corpusCount) ([]*trialInfo, error) {
	var trials []*trialInfo
	switch c {
	case "tb2":
		err := corpus.EachDB(o.dbList, o.dbRoot, func(sum string, ss []*corpus.Session) error {
			if len(ss) == 0 {
				cnt.DuplicateDBs++
				return nil
			}
			cnt.Trials++
			key := ss[0].Task
			if key == "" {
				key = "db:" + sum
			}
			trials = append(trials, &trialInfo{key: key, reward: ss[0].Reward, sessions: ss})
			return nil
		})
		return trials, err
	case "omp":
		skipped, err := corpus.EachOMP(o.ompRoot, o.ompProject, 0, before, true, func(tree []*corpus.Session) error {
			cnt.Trials++
			trials = append(trials, &trialInfo{key: tree[0].ID, sessions: tree})
			return nil
		})
		cnt.SkippedFiles = skipped
		return trials, err
	}
	return nil, fmt.Errorf("unknown corpus %q", c)
}

func run(o options) error {
	if o.split != "dev" && o.split != "test" {
		return fmt.Errorf("-split must be dev or test")
	}
	if o.out == "" || o.private == "" {
		return fmt.Errorf("-out and -private are required")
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
	started := time.Now()
	var all []corpusResult
	counts := map[string]*corpusCount{}
	draws := map[string]map[string]*reservoir{}
	for _, c := range strings.Split(o.corpora, ",") {
		cnt := &corpusCount{}
		counts[c] = cnt
		t := time.Now()
		trials, err := load(o, c, before, cnt)
		if err != nil {
			return err
		}
		log.Printf("%s: %d trials loaded in %s", c, len(trials), time.Since(t).Round(time.Second))
		draws[c] = map[string]*reservoir{}
		for _, s := range labelStrata {
			draws[c][s] = newReservoir(o.labels, o.seed, c+"/"+s)
		}
		res, err := runCorpus(o, c, trials, cnt, draws[c])
		if err != nil {
			return err
		}
		all = append(all, res...)
		log.Printf("%s: replayed in %s", c, time.Since(t).Round(time.Second))
	}
	if err := writeJSON(filepath.Join(o.out, "metrics.json"), all); err != nil {
		return err
	}
	labelMeta, err := writeLabels(o, draws)
	if err != nil {
		return err
	}
	meta := map[string]any{
		"args": redactHome(os.Args[1:]), "at": time.Now().UTC().Format(time.RFC3339), "seconds": time.Since(started).Seconds(),
		"go": runtime.Version(), "goarch": runtime.GOARCH, "split": o.split, "counts": counts, "labels": labelMeta,
	}
	if err := writeJSON(filepath.Join(o.out, "meta.json"), meta); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	writeTables(f, o.split, all, counts)
	return nil
}

// prepare computes every session's calls, inherited calls (a tool-call id an earlier session of the
// corpus recorded first: a forked child's, EXP-003 R3, or a resumed OMP session's copies, §9 T1),
// result bytes and later request counts, and the corpus's lineage.
func prepare(o options, trials []*trialInfo, cnt *corpusCount) ([]*corpus.Session, map[string]*sessInfo, *corpus.Lineage) {
	var all []*corpus.Session
	trialOf := map[string]*trialInfo{}
	for _, tr := range trials {
		for _, s := range tr.sessions {
			all = append(all, s)
			trialOf[s.ID] = tr
		}
	}
	lin := corpus.NewLineage(corpus.Refs(all))
	cnt.Lineages, cnt.LineageSessions = lin.Shared()
	cnt.IDCollisions = lin.Collisions()
	info := map[string]*sessInfo{}
	for _, tr := range trials {
		in := splitOf(tr.key) == o.split
		if in {
			cnt.TrialsInSplit++
		}
		for _, s := range tr.sessions {
			cnt.Sessions++
			si := &sessInfo{trial: tr, inSplit: in, calls: monitor.Calls(s), inherited: map[int]bool{}, reqAfter: map[int64]int{}}
			for i, c := range si.calls {
				si.resultBytes += len(c.Result)
				if lin.Copied(s.ID, c.ID) {
					si.inherited[i] = true
					if in && trialOf[lin.Owner(s.ID, c.ID)] != tr {
						cnt.CopiedAcross++
					}
				}
			}
			after := 0
			for i := len(s.Msgs) - 1; i >= 0; i-- {
				if s.Msgs[i].Role == "assistant" {
					after++
				} else if s.Msgs[i].Role == "tool" {
					si.reqAfter[s.Seqs[i]] = after
				}
			}
			if in {
				cnt.SessionsSplit++
				cnt.InheritedCalls += len(si.inherited)
			}
			info[s.ID] = si
		}
	}
	return all, info, lin
}

// search returns the history's top attention.Candidates units for q, leaving out the units of
// session's own lineage: a session never sees itself (attention.Replay), and a session that shares
// recorded calls with it holds part of its own past (§9 T1). It asks for more units until enough
// remain or the history has no more.
func search(h *attention.History, lin *corpus.Lineage, session, q string) []sessionlog.UnitHit {
	for k := attention.Candidates; ; k *= 2 {
		hits := h.Index.Search(q, k)
		var out []sessionlog.UnitHit
		for i, hit := range hits {
			if lin.Related(session, h.Index.Units[hit.Unit].SessionID) {
				if out == nil {
					out = append(make([]sessionlog.UnitHit, 0, len(hits)), hits[:i]...)
				}
				continue
			}
			if out != nil {
				out = append(out, hit)
			}
		}
		if out == nil {
			return hits
		}
		if len(out) >= attention.Candidates || len(hits) < k {
			return out[:min(len(out), attention.Candidates)]
		}
	}
}

// push is one arm's push at one trigger, as recorded (no text).
type push struct {
	Arm      string  `json:"arm"`
	Session  string  `json:"session"`
	Seq      int64   `json:"seq"`
	Rank     int     `json:"rank"`
	Identity bool    `json:"identity"`
	Resolved bool    `json:"resolved"`
	Prec     string  `json:"precedent"`
	SameTask bool    `json:"sameTask"`
	AgeDays  float64 `json:"ageDays"`
	Coverage float64 `json:"coverage"`
	Bytes    int     `json:"bytes"`
	Carried  int64   `json:"carriedBytes"`
	Self     string  `json:"self"`
	Kind     string  `json:"unitKind"`
	Tool     string  `json:"tool"` // the failed call's tool
	// PrecPushed: the precedent row itself carries an earlier push (arm nolog).
	PrecPushed bool `json:"precedentCarriesPush,omitempty"`
}

// trigger is one failed call with a cue in a split session.
type trigger struct {
	si     *sessInfo
	s      *corpus.Session
	i      int
	self   string
	search time.Duration
}

func selfOutcome(calls []monitor.Call, i int) string {
	r := attention.Resolve(calls, i)
	switch {
	case !r.Resolved:
		return "unresolved"
	case r.Success-i <= 3:
		return "fast"
	}
	return "slow"
}

func runCorpus(o options, c string, trials []*trialInfo, cnt *corpusCount, draws map[string]*reservoir) ([]corpusResult, error) {
	all, info, lin := prepare(o, trials, cnt)
	acc := newAccum(c, append(names(attention.SharedArms), "nolog"))
	priv, err := os.Create(filepath.Join(o.private, c+"-pushes.jsonl"))
	if err != nil {
		return nil, err
	}
	defer priv.Close()
	enc := json.NewEncoder(priv)

	record := func(arm string, tg trigger, h *attention.History, p attention.Push, prePushed bool) {
		u := h.Index.Units[p.Hit.Unit]
		prec := p.Precedent.Session
		rec := push{Arm: arm, Session: tg.s.ID, Seq: tg.si.calls[tg.i].Seq, Rank: p.Rank, Identity: p.Identity, Resolved: p.Res.Resolved,
			Prec: u.Locator(), SameTask: info[prec.ID].trial.key == tg.si.trial.key, AgeDays: tg.s.Created.Sub(prec.Created).Hours() / 24,
			Coverage: p.Hit.Coverage, Bytes: len(p.Text), Self: tg.self, Kind: string(u.Kind), Tool: tg.si.calls[tg.i].Tool, PrecPushed: prePushed}
		rec.Carried = int64(rec.Bytes) * int64(tg.si.reqAfter[rec.Seq])
		acc.push(arm, tg.si.trial, rec)
		call := tg.si.calls[tg.i]
		enc.Encode(map[string]any{"push": rec, "goal": cut(tg.s.Thread.Goal, 200), "tool": call.Tool, "args": cut(call.Args, 300),
			"failure": cut(attention.Cue(call), 300), "note": p.Text})
		if o.labels > 0 {
			if r := draws[arm]; r != nil {
				r.offer(func() item {
					return item{Corpus: c, Stratum: arm, Session: tg.s.ID, Seq: rec.Seq, Prec: rec.Prec, Identity: rec.Identity, Resolved: rec.Resolved,
						Self: rec.Self, SameTask: rec.SameTask, Goal: cut(tg.s.Thread.Goal, 200), Tool: call.Tool, Args: cut(call.Args, 300),
						Failure: cut(attention.Cue(call), 300), Note: p.Text}
				})
			}
		}
	}

	// Replay 1: the arms that share a history without pushes.
	h := attention.NewHistory()
	attention.Replay(all, func(s *corpus.Session) { h.AddCalls(s, info[s.ID].calls) }, func(s *corpus.Session) {
		si := info[s.ID]
		if !si.inSplit {
			return
		}
		acc.session(s.ID, si)
		states := make([]*attention.State, len(attention.SharedArms))
		for ai := range states {
			states[ai] = attention.NewState()
		}
		for i, call := range si.calls {
			if call.Outcome != monitor.Failed || si.inherited[i] {
				continue
			}
			acc.failed(si.trial)
			if call.NotStarted {
				// The runtime answered the call without running it; a push needs a call that ran (§9 P10).
				acc.notStarted++
				continue
			}
			line := attention.Cue(call)
			if line == "" {
				acc.noCue++
				continue
			}
			tg := trigger{si: si, s: s, i: i, self: selfOutcome(si.calls, i)}
			acc.trigger(tg.self)
			t := time.Now()
			lineHits := search(h, lin, s.ID, line)
			tg.search = time.Since(t)
			var pathHits []sessionlog.UnitHit
			for ai, a := range attention.SharedArms {
				hits := lineHits
				if a.Paths {
					if q := attention.Query(a, call, line); q != line {
						if pathHits == nil {
							pathHits = search(h, lin, s.ID, q)
						}
						hits = pathHits
					}
				}
				t := time.Now()
				p, ok := h.Choose(a, states[ai], si.calls, i, hits)
				if a.Name == attention.ArmDesign.Name {
					acc.latency = append(acc.latency, float64(tg.search+time.Since(t))/1e6)
				}
				if ok {
					record(a.Name, tg, h, p, false)
				}
			}
		}
	})
	cnt.HistoryUnits = len(h.Index.Units)
	h = nil
	runtime.GC()

	// Replay 2 (nolog): the design arm, with every session's pushes indexed with their rows. Pushes are
	// computed in every session, since all of them would be in a real history; only split sessions
	// are measured.
	h2 := attention.NewHistory()
	notes := map[string]map[int64]string{}
	attention.Replay(all, func(s *corpus.Session) { h2.Add(s, notes[s.ID]) }, func(s *corpus.Session) {
		si := info[s.ID]
		st := attention.NewState()
		for i, call := range si.calls {
			if call.Outcome != monitor.Failed || si.inherited[i] {
				continue
			}
			line := attention.Cue(call)
			if line == "" {
				continue
			}
			p, ok := h2.Choose(attention.ArmDesign, st, si.calls, i, search(h2, lin, s.ID, line))
			if !ok {
				continue
			}
			if notes[s.ID] == nil {
				notes[s.ID] = map[int64]string{}
			}
			notes[s.ID][call.Seq] = p.Text
			if si.inSplit {
				precSeq := p.Precedent.Calls[p.PrecCall].Seq
				record("nolog", trigger{si: si, s: s, i: i, self: selfOutcome(si.calls, i)}, h2, p, notes[p.Precedent.Session.ID][precSeq] != "")
			}
		}
	})
	return acc.results(o.seed), nil
}

func names(arms []attention.Arm) []string {
	out := make([]string, len(arms))
	for i, a := range arms {
		out[i] = a.Name
	}
	return out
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

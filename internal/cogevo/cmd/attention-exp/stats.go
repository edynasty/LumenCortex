package main

import (
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"sort"
)

const resamples = 2000

// share is a proportion with its 95% interval.
type share struct {
	Num   int        `json:"num"`
	Den   int        `json:"den"`
	Value float64    `json:"value"`
	CI    [2]float64 `json:"ci95"`
}

type trialAcc struct {
	calls, failed, resultBytes float64
	pushes, pushBytes, fast    map[string]float64
	reward                     *float64
}

// accum collects one corpus's replay (EXP-008 §5).
type accum struct {
	corpus     string
	arms       []string
	trials     map[*trialInfo]*trialAcc
	order      []*trialInfo
	sessions   int
	noCue      int
	notStarted int
	triggers   int
	selfAll    map[string]int
	latency    []float64
	pushes     map[string][]push
	// per arm and session: push bytes; per session: result bytes.
	sessPush  map[string]map[string]int
	sessBytes map[string]int
}

func newAccum(c string, arms []string) *accum {
	a := &accum{corpus: c, arms: arms, trials: map[*trialInfo]*trialAcc{}, selfAll: map[string]int{}, pushes: map[string][]push{},
		sessPush: map[string]map[string]int{}, sessBytes: map[string]int{}}
	for _, arm := range arms {
		a.sessPush[arm] = map[string]int{}
	}
	return a
}

func (a *accum) trial(tr *trialInfo) *trialAcc {
	t := a.trials[tr]
	if t == nil {
		t = &trialAcc{pushes: map[string]float64{}, pushBytes: map[string]float64{}, fast: map[string]float64{}, reward: tr.reward}
		a.trials[tr] = t
		a.order = append(a.order, tr)
	}
	return t
}

func (a *accum) session(id string, si *sessInfo) {
	a.sessions++
	t := a.trial(si.trial)
	t.calls += float64(len(si.calls) - len(si.inherited))
	t.resultBytes += float64(si.resultBytes)
	a.sessBytes[id] = si.resultBytes
}

func (a *accum) failed(tr *trialInfo) { a.trial(tr).failed++ }

func (a *accum) trigger(self string) {
	a.triggers++
	a.selfAll[self]++
}

func (a *accum) push(arm string, tr *trialInfo, p push) {
	t := a.trial(tr)
	t.pushes[arm]++
	t.pushBytes[arm] += float64(p.Bytes)
	if p.Self == "fast" {
		t.fast[arm]++
	}
	a.pushes[arm] = append(a.pushes[arm], p)
	a.sessPush[arm][p.Session] += p.Bytes
}

type corpusResult struct {
	Corpus   string `json:"corpus"`
	Arm      string `json:"arm"`
	Trials   int    `json:"trials"`
	Sessions int    `json:"sessions"`
	Calls    int    `json:"calls"`
	Failed   int    `json:"failed"`
	NoCue    int    `json:"noCue"`
	// NotStarted are failed calls the runtime answered without running them (§9 P10), not triggers.
	NotStarted int `json:"notStarted"`
	Triggers   int `json:"triggers"`
	// TriggerSelf is the agent's own outcome over all triggers (independent of the arm).
	TriggerSelf      map[string]int `json:"triggerSelf"`
	Pushes           int            `json:"pushes"`
	SessionsWithPush int            `json:"sessionsWithPush"`
	PerCall          share          `json:"pushesPerCall"`
	PerFailed        share          `json:"pushesPerFailed"`
	ByteShare        share          `json:"byteShare"`
	SessionRatio     [2]float64     `json:"sessionByteShareP50P95"`
	CarriedMean      float64        `json:"carriedBytesPerPush"`
	Identity         share          `json:"identity"`
	Resolved         share          `json:"resolved"`
	Kinds            map[string]int `json:"unitKinds"`
	Tools            map[string]int `json:"triggerTools"`
	Self             map[string]int `json:"self"`
	Redundant        share          `json:"redundant"`
	SameTask         share          `json:"sameTask"`
	AgeDays          [2]float64     `json:"ageDaysP50P90"`
	CovBelow         share          `json:"coverageBelow0.8"`
	Coverage         [2]float64     `json:"coverageP10P50"`
	Ranks            map[string]int `json:"ranks"`
	PrecPushed       *share         `json:"precedentCarriesPush,omitempty"`
	RewardWith       *float64       `json:"meanRewardWithPush,omitempty"`
	RewardWithout    *float64       `json:"meanRewardWithoutPush,omitempty"`
	RewardWithN      int            `json:"trialsWithPushAndReward,omitempty"`
	RewardWithoutN   int            `json:"trialsWithoutPushWithReward,omitempty"`
	LatencyMs        [3]float64     `json:"latencyMsP50P95Max"`
}

func (a *accum) results(seed uint64) []corpusResult {
	var out []corpusResult
	for ai, arm := range a.arms {
		r := corpusResult{Corpus: a.corpus, Arm: arm, Trials: len(a.order), Sessions: a.sessions, NoCue: a.noCue, NotStarted: a.notStarted, Triggers: a.triggers,
			TriggerSelf: a.selfAll, Kinds: map[string]int{}, Tools: map[string]int{}, Self: map[string]int{}, Ranks: map[string]int{}}
		var calls, failed, rbytes, pushes, pbytes, fast []float64
		for _, tr := range a.order {
			t := a.trials[tr]
			calls = append(calls, t.calls)
			failed = append(failed, t.failed)
			rbytes = append(rbytes, t.resultBytes)
			pushes = append(pushes, t.pushes[arm])
			pbytes = append(pbytes, t.pushBytes[arm])
			fast = append(fast, t.fast[arm])
			r.Calls += int(t.calls)
			r.Failed += int(t.failed)
		}
		s := seed + uint64(ai)*7
		r.PerCall = bootShare(pushes, calls, s)
		r.PerFailed = bootShare(pushes, failed, s+1)
		r.ByteShare = bootShare(pbytes, rbytes, s+2)
		r.Redundant = bootShare(fast, pushes, s+3)
		ps := a.pushes[arm]
		r.Pushes = len(ps)
		var ratios, ages, covs []float64
		var carried float64
		ident, resolved, same, low, prePushed := 0, 0, 0, 0, 0
		for _, p := range ps {
			ident += b2i(p.Identity)
			resolved += b2i(p.Resolved)
			same += b2i(p.SameTask)
			low += b2i(p.Coverage < 0.8)
			prePushed += b2i(p.PrecPushed)
			r.Kinds[p.Kind]++
			r.Tools[p.Tool]++
			r.Self[p.Self]++
			switch {
			case p.Rank == 0:
				r.Ranks["0"]++
			case p.Rank < 8:
				r.Ranks["1-7"]++
			default:
				r.Ranks["8-31"]++
			}
			ages = append(ages, p.AgeDays)
			covs = append(covs, p.Coverage)
			carried += float64(p.Carried)
		}
		for sess, b := range a.sessPush[arm] {
			r.SessionsWithPush++
			ratios = append(ratios, ratio(float64(b), float64(a.sessBytes[sess])))
		}
		r.SessionRatio = [2]float64{quantile(ratios, 0.5), quantile(ratios, 0.95)}
		r.CarriedMean = ratio(carried, float64(len(ps)))
		r.Identity = wilsonShare(ident, len(ps))
		r.Resolved = wilsonShare(resolved, len(ps))
		r.SameTask = wilsonShare(same, len(ps))
		r.CovBelow = wilsonShare(low, len(ps))
		r.AgeDays = [2]float64{quantile(ages, 0.5), quantile(ages, 0.9)}
		r.Coverage = [2]float64{quantile(covs, 0.1), quantile(covs, 0.5)}
		if arm == "nolog" {
			sh := wilsonShare(prePushed, len(ps))
			r.PrecPushed = &sh
		}
		if arm == "design" {
			r.LatencyMs = [3]float64{quantile(a.latency, 0.5), quantile(a.latency, 0.95), quantile(a.latency, 1)}
			var with, without float64
			for _, tr := range a.order {
				t := a.trials[tr]
				if t.reward == nil {
					continue
				}
				if t.pushes[arm] > 0 {
					with += *t.reward
					r.RewardWithN++
				} else {
					without += *t.reward
					r.RewardWithoutN++
				}
			}
			if r.RewardWithN > 0 {
				v := with / float64(r.RewardWithN)
				r.RewardWith = &v
			}
			if r.RewardWithoutN > 0 {
				v := without / float64(r.RewardWithoutN)
				r.RewardWithout = &v
			}
		}
		out = append(out, r)
	}
	return out
}

func quantile(xs []float64, q float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := int(math.Ceil(q*float64(len(s)))) - 1
	return s[max(0, min(len(s)-1, i))]
}

// bootShare is Σnum/Σden with a percentile interval from resampling trials.
func bootShare(num, den []float64, seed uint64) share {
	s := share{Num: int(sum(num)), Den: int(sum(den))}
	s.Value = ratio(sum(num), sum(den))
	if s.Den == 0 {
		return s
	}
	rng := rand.New(rand.NewPCG(seed, 8))
	vals := make([]float64, 0, resamples)
	for b := 0; b < resamples; b++ {
		var n, d float64
		for range num {
			i := rng.IntN(len(num))
			n += num[i]
			d += den[i]
		}
		if d > 0 {
			vals = append(vals, n/d)
		}
	}
	sort.Float64s(vals)
	if len(vals) > 0 {
		s.CI = [2]float64{vals[int(0.025*float64(len(vals)))], vals[min(len(vals)-1, int(0.975*float64(len(vals))))]}
	}
	return s
}

func wilsonShare(k, n int) share {
	v, ci := wilson(k, n)
	return share{Num: k, Den: n, Value: v, CI: ci}
}

// wilson is the proportion k/n with its 95% Wilson score interval.
func wilson(k, n int) (float64, [2]float64) {
	if n == 0 {
		return 0, [2]float64{}
	}
	const z = 1.959964
	p := float64(k) / float64(n)
	nf := float64(n)
	d := 1 + z*z/nf
	c := (p + z*z/(2*nf)) / d
	h := z * math.Sqrt(p*(1-p)/nf+z*z/(4*nf*nf)) / d
	return p, [2]float64{math.Max(0, c-h), math.Min(1, c+h)}
}

func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

func sum(xs []float64) float64 {
	t := 0.0
	for _, x := range xs {
		t += x
	}
	return t
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func pct(s share) string {
	if s.Den == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.3f [%.3f, %.3f] (%d/%d)", s.Value, s.CI[0], s.CI[1], s.Num, s.Den)
}

func per100(s share) string {
	if s.Den == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.2f [%.2f, %.2f]", 100*s.Value, 100*s.CI[0], 100*s.CI[1])
}

func opt(v *float64) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.3f", *v)
}

func writeTables(w io.Writer, split string, rs []corpusResult, counts map[string]*corpusCount) {
	fmt.Fprintf(w, "# EXP-008 - %s split\n\nGenerated by `attention-exp`. Rates with 95%% bootstrap intervals over trials; shares of pushes with Wilson intervals.\n", split)
	byCorpus := map[string][]corpusResult{}
	var order []string
	for _, r := range rs {
		if byCorpus[r.Corpus] == nil {
			order = append(order, r.Corpus)
		}
		byCorpus[r.Corpus] = append(byCorpus[r.Corpus], r)
	}
	for _, c := range order {
		cnt := counts[c]
		first := byCorpus[c][0]
		fmt.Fprintf(w, "\n## %s\n\nTrials %d (in split %d; duplicate databases left out %d), sessions %d (in split %d); history units at end %d; inherited calls left out %d (first recorded in another trial %d); lineages of more than one session %d (%d sessions); calls sharing an earlier session's id that are not copies of it, kept %d.\n",
			c, cnt.Trials, cnt.TrialsInSplit, cnt.DuplicateDBs, cnt.Sessions, cnt.SessionsSplit, cnt.HistoryUnits, cnt.InheritedCalls, cnt.CopiedAcross, cnt.Lineages, cnt.LineageSessions, cnt.IDCollisions)
		fmt.Fprintf(w, "Calls %d, failed %d, never run %d, failed without a cue %d, triggers %d. The agent's own outcome after a trigger: resolved within 3 calls %d, later %d, unresolved %d.\n\n",
			first.Calls, first.Failed, first.NotStarted, first.NoCue, first.Triggers, first.TriggerSelf["fast"], first.TriggerSelf["slow"], first.TriggerSelf["unresolved"])
		fmt.Fprintln(w, "| Arm | Pushes | /100 calls | /100 failed | Sessions with push | Byte share (H-ATT-1) | Session share p50 / p95 | Identity | Resolved | Redundant (self ≤ 3 calls) | Same task | Coverage < 0.8 | Rank 0 / 1-7 / 8-31 |")
		fmt.Fprintln(w, "|---|---:|---|---|---:|---|---|---|---|---|---|---|---|")
		for _, r := range byCorpus[c] {
			fmt.Fprintf(w, "| %s | %d | %s | %s | %d | %s | %.4f / %.4f | %s | %s | %s | %s | %s | %d / %d / %d |\n",
				r.Arm, r.Pushes, per100(r.PerCall), per100(r.PerFailed), r.SessionsWithPush, pct(r.ByteShare), r.SessionRatio[0], r.SessionRatio[1],
				pct(r.Identity), pct(r.Resolved), pct(r.Redundant), pct(r.SameTask), pct(r.CovBelow), r.Ranks["0"], r.Ranks["1-7"], r.Ranks["8-31"])
		}
		for _, r := range byCorpus[c] {
			switch r.Arm {
			case "design":
				verdict := "holds"
				if r.ByteShare.Value > 0.02 {
					verdict = "falsified"
				}
				fmt.Fprintf(w, "\n- **H-ATT-1 (design byte share ≤ 0.02): %s** (%s).\n", verdict, pct(r.ByteShare))
				fmt.Fprintf(w, "- design: precedent age p50 / p90 %.1f / %.1f days; coverage p10 / p50 %.3f / %.3f; carried bytes per push %.0f; trigger latency p50 / p95 / max %.2f / %.2f / %.2f ms.\n",
					r.AgeDays[0], r.AgeDays[1], r.Coverage[0], r.Coverage[1], r.CarriedMean, r.LatencyMs[0], r.LatencyMs[1], r.LatencyMs[2])
				if r.RewardWithN+r.RewardWithoutN > 0 {
					fmt.Fprintf(w, "- design, reward (not causal): trials with a push %s (N %d), without %s (N %d).\n", opt(r.RewardWith), r.RewardWithN, opt(r.RewardWithout), r.RewardWithoutN)
				}
				fmt.Fprintf(w, "- design pushes by the failed call's tool: %v.\n", r.Tools)
			case "top1":
				fmt.Fprintf(w, "- top1 unit kinds: %v.\n", r.Kinds)
			case "nolog":
				fmt.Fprintf(w, "- nolog: pushes whose precedent row carries an earlier push %s.\n", pct(*r.PrecPushed))
			}
		}
	}
}

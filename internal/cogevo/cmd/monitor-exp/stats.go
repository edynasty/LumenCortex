package main

import (
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"sort"

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

const resamples = 2000

// share is a proportion with its 95% interval.
type share struct {
	Num   int        `json:"num"`
	Den   int        `json:"den"`
	Value float64    `json:"value"`
	CI    [2]float64 `json:"ci95"`
}

// level is what followed one ladder level's events (EXP-003 §5.2).
type level struct {
	Events int            `json:"events"`
	Next   map[string]int `json:"next"`
	// Recur are the events whose next occurrence exists and has a known outcome: the FA denominator.
	Recur int   `json:"recur"`
	FA    share `json:"fa"`
	FAAny share `json:"faAny"`
}

type metrics struct {
	Corpus string `json:"corpus"`
	Arm    string `json:"arm"`
	// Base rates over trials and sessions (§5.1).
	Trials       int   `json:"trials"`
	TrialsN2     share `json:"trialsN2"`
	TrialsN3     share `json:"trialsN3"`
	FailedTrials int   `json:"failedTrials,omitempty"`
	FailedN3     share `json:"failedTrialsN3"`
	Sessions     int   `json:"sessions"`
	SessionsN2   int   `json:"sessionsN2"`
	SessionsN3   int   `json:"sessionsN3"`
	Level2       level `json:"level2"`
	Level3       level `json:"level3"`
	// Cost of loops (§5.3) and notices (§5.4).
	Calls          int      `json:"calls"`
	Failed         int      `json:"failed"`
	Repeats        int      `json:"repeats"`
	RepeatOfCalls  float64  `json:"repeatShareOfCalls"`
	RepeatOfFailed float64  `json:"repeatShareOfFailed"`
	RepeatBytes    float64  `json:"repeatShareOfBytes"`
	LoopTime       *float64 `json:"loopTimeShare,omitempty"`
	NoticesPer100  float64  `json:"noticesPer100Calls"`
	RewardLoop     *float64 `json:"meanRewardWithLoop,omitempty"`
	RewardNoLoop   *float64 `json:"meanRewardWithoutLoop,omitempty"`
	RewardLoopN    int      `json:"trialsWithLoopAndReward,omitempty"`
	RewardNoLoopN  int      `json:"trialsWithoutLoopWithReward,omitempty"`
}

func (st *state) metrics() []metrics {
	var out []metrics
	for _, c := range st.order {
		for ai, a := range arms {
			tl := st.tallies[c]
			if tl == nil {
				continue
			}
			t := tl[ai]
			m := metrics{Corpus: c, Arm: a.name, Trials: len(t.trials), Sessions: t.sessions, SessionsN2: t.sessionsN2, SessionsN3: t.sessionsN3}
			var n2, n3, failed, failedN3 int
			var loop, span float64
			var rl, rn float64
			for _, tr := range t.trials {
				n2 += b2i(tr.maxN >= 2)
				n3 += b2i(tr.maxN >= 3)
				if tr.reward != nil {
					if *tr.reward == 0 {
						failed++
						failedN3 += b2i(tr.maxN >= 3)
					}
					if tr.maxN >= 3 {
						m.RewardLoopN++
						rl += *tr.reward
					} else {
						m.RewardNoLoopN++
						rn += *tr.reward
					}
				}
				m.Calls += tr.calls
				m.Failed += tr.failed
				m.Repeats += tr.repeats
				m.RepeatBytes += float64(tr.repeatBytes)
				loop += tr.loop.Seconds()
				span += tr.span.Seconds()
			}
			all := 0.0
			for _, tr := range t.trials {
				all += float64(tr.allBytes)
			}
			m.RepeatBytes = ratio(m.RepeatBytes, all)
			m.TrialsN2 = wilsonShare(n2, len(t.trials))
			m.TrialsN3 = wilsonShare(n3, len(t.trials))
			m.FailedTrials = failed
			m.FailedN3 = wilsonShare(failedN3, failed)
			m.RepeatOfCalls = ratio(float64(m.Repeats), float64(m.Calls))
			m.RepeatOfFailed = ratio(float64(m.Repeats), float64(m.Failed))
			m.NoticesPer100 = 100 * m.RepeatOfCalls
			if span > 0 {
				v := loop / span
				m.LoopTime = &v
			}
			if m.RewardLoopN > 0 {
				v := rl / float64(m.RewardLoopN)
				m.RewardLoop = &v
			}
			if m.RewardNoLoopN > 0 {
				v := rn / float64(m.RewardNoLoopN)
				m.RewardNoLoop = &v
			}
			seed := hash64(c + "/" + a.name)
			m.Level2 = levelOf(t.trials, 0, seed)
			m.Level3 = levelOf(t.trials, 1, seed+1)
			out = append(out, m)
		}
	}
	return out
}

func levelOf(ts []trial, l int, seed uint64) level {
	lv := level{Next: map[string]int{}}
	su := make([]float64, len(ts))
	sa := make([]float64, len(ts))
	den := make([]float64, len(ts))
	for i, t := range ts {
		for n, k := range t.next[l] {
			lv.Events += k
			lv.Next[monitor.NextNames[n]] += k
		}
		x := t.next[l]
		su[i] = float64(x[monitor.NextSuccessUnchanged])
		sa[i] = su[i] + float64(x[monitor.NextSuccessAfterChange])
		den[i] = su[i] + float64(x[monitor.NextSuccessAfterChange]+x[monitor.NextSameFailure]+x[monitor.NextOtherFailure])
	}
	lv.Recur = int(sum(den))
	lv.FA = bootShare(su, den, seed)
	lv.FAAny = bootShare(sa, den, seed+100)
	return lv
}

// bootShare is Σnum/Σden with a percentile interval from resampling trials.
func bootShare(num, den []float64, seed uint64) share {
	s := share{Num: int(sum(num)), Den: int(sum(den))}
	s.Value = ratio(sum(num), sum(den))
	if s.Den == 0 {
		return s
	}
	rng := rand.New(rand.NewPCG(seed, 2))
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

func opt(v *float64) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.3f", *v)
}

func writeTables(w io.Writer, split string, ms []metrics, overlap map[string]*[2]int, counts map[string]*corpusCount, draws []drawCount) {
	fmt.Fprintf(w, "# EXP-003 results, %s split\n\nGenerated by `internal/cogevo/cmd/monitor-exp`. Counts only; no transcript text.\n", split)
	corpora := []string{}
	for _, m := range ms {
		if len(corpora) == 0 || corpora[len(corpora)-1] != m.Corpus {
			corpora = append(corpora, m.Corpus)
		}
	}
	for _, c := range corpora {
		cnt := counts[c]
		fmt.Fprintf(w, "\n## %s\n\nTrials read %d, in this split %d; sessions %d (%d without tool calls); inherited calls left out %d (first recorded in another trial %d); calls sharing an earlier session's id that are not copies of it, kept %d.\n",
			c, cnt.TrialsRead, cnt.TrialsInSplit, cnt.Sessions, cnt.SessionsNoCall, cnt.InheritedCalls, cnt.CopiedAcross, cnt.IDCollisions)
		fmt.Fprintf(w, "\n### Base rates (§5.1)\n\n| Arm | Trials n≥2 | Trials n≥3 | Failed trials n≥3 | Sessions n≥2 / n≥3 of N |\n|---|---|---|---|---|\n")
		for _, m := range ms {
			if m.Corpus == c {
				fmt.Fprintf(w, "| %s | %s | %s | %s | %d / %d of %d |\n", m.Arm, pct(m.TrialsN2), pct(m.TrialsN3), pct(m.FailedN3), m.SessionsN2, m.SessionsN3, m.Sessions)
			}
		}
		for li, name := range []string{"Level 2", "Level 3"} {
			fmt.Fprintf(w, "\n### %s: what followed (§5.2)\n\n| Arm | Events |", name)
			for _, n := range monitor.NextNames {
				fmt.Fprintf(w, " %s |", n)
			}
			fmt.Fprintf(w, " FA | FA_any |\n|---|---|")
			for range monitor.NextNames {
				fmt.Fprint(w, "---|")
			}
			fmt.Fprint(w, "---|---|\n")
			for _, m := range ms {
				if m.Corpus != c {
					continue
				}
				lv := m.Level2
				if li == 1 {
					lv = m.Level3
				}
				fmt.Fprintf(w, "| %s | %d |", m.Arm, lv.Events)
				for _, n := range monitor.NextNames {
					fmt.Fprintf(w, " %d |", lv.Next[n])
				}
				fmt.Fprintf(w, " %s | %s |\n", pct(lv.FA), pct(lv.FAAny))
			}
		}
		fmt.Fprintf(w, "\n### Cost of loops and notices (§5.3-5.5)\n\n| Arm | Calls | Failed | Repeats | of calls | of failed | of bytes | Loop time | Notices /100 calls | Reward with loop (N) | without (N) |\n|---|---|---|---|---|---|---|---|---|---|---|\n")
		for _, m := range ms {
			if m.Corpus == c {
				fmt.Fprintf(w, "| %s | %d | %d | %d | %.4f | %.3f | %.4f | %s | %.2f | %s (%d) | %s (%d) |\n", m.Arm, m.Calls, m.Failed, m.Repeats,
					m.RepeatOfCalls, m.RepeatOfFailed, m.RepeatBytes, opt(m.LoopTime), m.NoticesPer100, opt(m.RewardLoop), m.RewardLoopN, opt(m.RewardNoLoop), m.RewardNoLoopN)
			}
		}
		if ov := overlap[c]; ov != nil {
			v, ci := wilson(ov[1], ov[0])
			fmt.Fprintf(w, "\nH-NORM: raw-args also alerts on %d of %d design level-2 events = %.3f [%.3f, %.3f].\n", ov[1], ov[0], v, ci[0], ci[1])
		}
	}
	fmt.Fprintf(w, "\n## Labelling draw (§6)\n\n| Stratum | Pairs available | Drawn |\n|---|---|---|\n")
	for _, d := range draws {
		fmt.Fprintf(w, "| %s | %d | %d |\n", d.Stratum, d.Available, d.Drawn)
	}
}

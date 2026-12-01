package main

import (
	"fmt"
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

// wilsonShare is k/n with its 95% Wilson score interval (as EXP-003's monitor-exp).
func wilsonShare(k, n int) share {
	s := share{Num: k, Den: n}
	if n == 0 {
		return s
	}
	const z = 1.959963984540054
	p, nf := float64(k)/float64(n), float64(n)
	d := 1 + z*z/nf
	c := (p + z*z/(2*nf)) / d
	h := z * math.Sqrt(p*(1-p)/nf+z*z/(4*nf*nf)) / d
	s.Value, s.CI = p, [2]float64{math.Max(0, c-h), math.Min(1, c+h)}
	return s
}

// diff is a difference of two ratios of sums with a percentile interval from resampling units.
type diff struct {
	Value float64    `json:"value"`
	CI    [2]float64 `json:"ci95"`
}

// bootDiff is Σa/Σb − Σc/Σd over units, with a percentile interval from resampling the units.
func bootDiff(a, b, c, d []float64, seed uint64) diff {
	r := diff{Value: ratio(sum(a), sum(b)) - ratio(sum(c), sum(d))}
	if len(a) == 0 {
		return r
	}
	rng := rand.New(rand.NewPCG(seed, 5))
	vals := make([]float64, 0, resamples)
	for range resamples {
		var sa, sb, sc, sd float64
		for range a {
			i := rng.IntN(len(a))
			sa, sb, sc, sd = sa+a[i], sb+b[i], sc+c[i], sd+d[i]
		}
		if sb > 0 && sd > 0 {
			vals = append(vals, sa/sb-sc/sd)
		}
	}
	sort.Float64s(vals)
	if len(vals) > 0 {
		r.CI = [2]float64{vals[int(0.025*float64(len(vals)))], vals[min(len(vals)-1, int(0.975*float64(len(vals))))]}
	}
	return r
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

func pct(s share) string {
	if s.Den == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.3f [%.3f, %.3f] (%d/%d)", s.Value, s.CI[0], s.CI[1], s.Num, s.Den)
}

func median(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]int(nil), xs...)
	sort.Ints(s)
	if len(s)%2 == 1 {
		return float64(s[len(s)/2])
	}
	return float64(s[len(s)/2-1]+s[len(s)/2]) / 2
}

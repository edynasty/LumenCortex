package exp002r

import (
	"math"
)

// PairedContrastStats reports pre-registered paired ITT statistics (Owner §9).
type PairedContrastStats struct {
	ContrastName            string  `json:"contrastName"`
	TotalPairs              int     `json:"totalPairs"`
	InfraIncompletePairs    int     `json:"infraIncompletePairs"`
	N11BothPass             int     `json:"n11BothPass"`
	N10TreatmentWin         int     `json:"n10TreatmentWin"`
	N01ControlWin           int     `json:"n01ControlWin"`
	N00BothFail             int     `json:"n00BothFail"`
	DiscordantD             int     `json:"discordantD"`
	TreatmentPassRate       float64 `json:"treatmentPassRate"`
	ControlPassRate         float64 `json:"controlPassRate"`
	AbsoluteDelta           float64 `json:"absoluteDelta"`
	ExactTwoSidedSignP      float64 `json:"exactTwoSidedSignP"`
	ClopperPearson95Low     float64 `json:"clopperPearson95Low"`
	ClopperPearson95High    float64 `json:"clopperPearson95High"`
	WorstCaseITTDeltaLow    float64 `json:"worstCaseIttDeltaLow"`
	WorstCaseITTDeltaHigh   float64 `json:"worstCaseIttDeltaHigh"`
	HolmAdjustedThreshold   float64 `json:"holmAdjustedThreshold"`
	DroppedFailedSamples    int     `json:"droppedFailedSamples"` // MUST always be 0 (ITT)
	StatisticalClaimAllowed bool    `json:"statisticalClaimAllowed"`
}

// ComputePairedContrastStats computes exact two-sided binomial sign test, 95% Clopper-Pearson CI
// for discordant win rate p_win = n10/d, and Worst-Case ITT bounds for any infra_incomplete pairs.
func ComputePairedContrastStats(name string, treatPass, ctrlPass, infraIncomplete []bool, statisticalClaimAllowed bool) PairedContrastStats {
	n := len(treatPass)
	st := PairedContrastStats{
		ContrastName:            name,
		TotalPairs:              n,
		DroppedFailedSamples:    0,
		StatisticalClaimAllowed: statisticalClaimAllowed,
		ExactTwoSidedSignP:      1.0,
		ClopperPearson95Low:     0.0,
		ClopperPearson95High:    1.0,
	}
	if n == 0 {
		return st
	}
	for i := 0; i < n; i++ {
		if i < len(infraIncomplete) && infraIncomplete[i] {
			st.InfraIncompletePairs++
			continue
		}
		tp := treatPass[i]
		cp := ctrlPass[i]
		switch {
		case tp && cp:
			st.N11BothPass++
		case tp && !cp:
			st.N10TreatmentWin++
		case !tp && cp:
			st.N01ControlWin++
		default:
			st.N00BothFail++
		}
	}
	complete := n - st.InfraIncompletePairs
	st.DiscordantD = st.N10TreatmentWin + st.N01ControlWin
	if complete > 0 {
		st.TreatmentPassRate = float64(st.N11BothPass+st.N10TreatmentWin) / float64(complete)
		st.ControlPassRate = float64(st.N11BothPass+st.N01ControlWin) / float64(complete)
		st.AbsoluteDelta = float64(st.N10TreatmentWin-st.N01ControlWin) / float64(complete)
	}
	// Worst-Case ITT Bounds over all N pairs (treat all infra_incomplete as control wins vs treatment wins).
	st.WorstCaseITTDeltaLow = float64(st.N10TreatmentWin-st.N01ControlWin-st.InfraIncompletePairs) / float64(n)
	st.WorstCaseITTDeltaHigh = float64(st.N10TreatmentWin-st.N01ControlWin+st.InfraIncompletePairs) / float64(n)

	if st.DiscordantD > 0 {
		st.ExactTwoSidedSignP = ExactTwoSidedSignTestP(st.N10TreatmentWin, st.DiscordantD)
		lo, hi := ClopperPearson95(st.N10TreatmentWin, st.DiscordantD)
		st.ClopperPearson95Low = lo
		st.ClopperPearson95High = hi
	}
	return st
}

// ExactTwoSidedSignTestP computes the exact two-sided Binomial(d, 0.5) p-value.
func ExactTwoSidedSignTestP(k, d int) float64 {
	if d <= 0 {
		return 1.0
	}
	tailK := min(k, d-k)
	pTail := 0.0
	for i := 0; i <= tailK; i++ {
		pTail += binomPMF(i, d, 0.5)
	}
	p := 2.0 * pTail
	if p > 1.0 {
		return 1.0
	}
	return p
}

// ClopperPearson95 computes the exact two-sided 95% Clopper-Pearson confidence interval for k/n
// via monotonic binary search on the exact binomial CDF/SF (tolerance 1e-10).
func ClopperPearson95(k, n int) (low, high float64) {
	if n <= 0 {
		return 0, 1
	}
	const alphaHalf = 0.025
	if k == 0 {
		low = 0.0
	} else {
		lo, hi := 0.0, float64(k)/float64(n)
		for i := 0; i < 64; i++ {
			mid := 0.5 * (lo + hi)
			if binomSF(k, n, mid) > alphaHalf {
				hi = mid
			} else {
				lo = mid
			}
		}
		low = 0.5 * (lo + hi)
	}
	if k == n {
		high = 1.0
	} else {
		lo, hi := float64(k)/float64(n), 1.0
		for i := 0; i < 64; i++ {
			mid := 0.5 * (lo + hi)
			if binomCDF(k, n, mid) > alphaHalf {
				lo = mid
			} else {
				hi = mid
			}
		}
		high = 0.5 * (lo + hi)
	}
	return low, high
}

func binomPMF(k, n int, p float64) float64 {
	if k < 0 || k > n {
		return 0
	}
	if p <= 0 {
		if k == 0 {
			return 1
		}
		return 0
	}
	if p >= 1 {
		if k == n {
			return 1
		}
		return 0
	}
	lgN, _ := math.Lgamma(float64(n + 1))
	lgK, _ := math.Lgamma(float64(k + 1))
	lgNK, _ := math.Lgamma(float64(n - k + 1))
	logP := lgN - lgK - lgNK + float64(k)*math.Log(p) + float64(n-k)*math.Log(1.0-p)
	return math.Exp(logP)
}

func binomCDF(k, n int, p float64) float64 {
	sum := 0.0
	for i := 0; i <= k; i++ {
		sum += binomPMF(i, n, p)
	}
	return min(1.0, sum)
}

func binomSF(k, n int, p float64) float64 {
	sum := 0.0
	for i := k; i <= n; i++ {
		sum += binomPMF(i, n, p)
	}
	return min(1.0, sum)
}

// ApplyHolmBonferroni sets Holm-Bonferroni step-down alpha thresholds for two contrasts (alpha=0.05).
func ApplyHolmBonferroni(primary, secondary *PairedContrastStats) {
	if primary.ExactTwoSidedSignP <= secondary.ExactTwoSidedSignP {
		primary.HolmAdjustedThreshold = 0.025
		secondary.HolmAdjustedThreshold = 0.05
	} else {
		secondary.HolmAdjustedThreshold = 0.025
		primary.HolmAdjustedThreshold = 0.05
	}
}

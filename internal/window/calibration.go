package window

import (
	"math"
	"math/bits"
)

// Calibration maps local estimates to input tokens for a single model route.
// The observation is a whole prompt, including tools, hidden echo cost (never
// echo text) and any late observations. Do not compound successive ratios or
// turn an overestimate into permission to exceed the configured limit.
type Calibration struct {
	Estimated int64
	Observed  int64
}

func (c Calibration) factor() (uint64, uint64) {
	if c.Estimated <= 0 || c.Observed <= c.Estimated {
		return 1, 1
	}
	n, d := uint64(c.Observed), uint64(c.Estimated)
	if n > 2*d && n-2*d > d/2 {
		return 5, 2
	}
	return n, d
}

// Keep equality exact even when a provider returns counters near the int64
// limit. A rounded-up float quotient could incorrectly admit one more token.
func scaleCeil(value int, num, den uint64) int {
	if value <= 0 || num == den {
		return value
	}
	hi, lo := bits.Mul64(uint64(value), num)
	if hi >= den {
		return math.MaxInt
	}
	q, r := bits.Div64(hi, lo, den)
	if q >= math.MaxInt {
		return math.MaxInt
	}
	if r != 0 {
		q++
	}
	return int(q)
}

// Limit is in local tokens. Under measured pressure, equality with the
// physical input ceiling is already a cut, not a reason to wait one step.
func (c Calibration) Limit(usable int) int {
	n, d := c.factor()
	if n > d && usable > 0 {
		return scaleCeil(usable, d, n) - 1
	}
	return usable
}

// SoftTrigger may delay a voluntary cut after a substantial answered prompt.
// Retain at least 5% headroom unless the configured watermark is already
// higher. A single sample cannot raise the trigger by more than 10%.
func (c Calibration) SoftTrigger(watermark, usable int) int {
	if c.Observed < 16384 || c.Estimated <= c.Observed || watermark <= 0 {
		return watermark
	}
	ceiling := usable - scaleCeil(usable, 1, 20)
	return max(watermark, min(ceiling, scaleCeil(watermark, 11, 10), scaleCeil(watermark, uint64(c.Estimated), uint64(c.Observed))))
}

// Project estimates physical use for a local view; it is not billed usage.
func (c Calibration) Project(estimated int) int {
	n, d := c.factor()
	return scaleCeil(estimated, n, d)
}

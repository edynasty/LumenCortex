package window

import "math"

// Calibration maps local estimates to input tokens for a single model route.
// The observation is a whole prompt, including tools, hidden echo cost (never
// echo text) and any late observations. Do not compound successive ratios or
// turn an overestimate into permission to exceed the configured limit.
type Calibration struct {
	Estimated int64
	Observed  int64
}

func (c Calibration) factor() float64 {
	if c.Estimated <= 0 || c.Observed <= c.Estimated {
		return 1
	}
	return min(2.5, float64(c.Observed)/float64(c.Estimated))
}

// Limit is in local tokens. Under measured pressure, equality with the
// physical input ceiling is already a cut, not a reason to wait one step.
func (c Calibration) Limit(usable int) int {
	if f := c.factor(); f > 1 && usable > 0 {
		return int(math.Ceil(float64(usable)/f)) - 1
	}
	return usable
}

// Project estimates physical use for a local view; it is not billed usage.
func (c Calibration) Project(estimated int) int {
	return int(math.Ceil(float64(estimated) * c.factor()))
}

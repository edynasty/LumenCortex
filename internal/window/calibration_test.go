package window

import "testing"

func TestPromptCalibrationDiscountsOnlyMeasuredUnderestimates(t *testing.T) {
	for _, tc := range []struct {
		sample            Calibration
		limit, projection int
	}{
		{Calibration{}, 16000, 10000}, {Calibration{Estimated: 0, Observed: 90000}, 16000, 10000},
		{Calibration{Estimated: 200, Observed: 100}, 16000, 10000}, {Calibration{Estimated: 100, Observed: 160}, 9999, 16000},
		{Calibration{Estimated: 100, Observed: 100000000}, 6399, 25000},
	} {
		if got := tc.sample.Limit(16000); got != tc.limit || tc.sample.Project(10000) != tc.projection {
			t.Errorf("%+v: limit=%d projected=%d", tc.sample, got, tc.sample.Project(10000))
		}
	}
}

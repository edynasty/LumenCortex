package window

import "testing"

func TestOverestimateOnlyDelaysVoluntaryMaintenance(t *testing.T) {
	for _, tc := range []struct {
		cal        Calibration
		base, want int
	}{
		{Calibration{}, 85000, 85000},
		{Calibration{Estimated: 140000, Observed: 1024}, 85000, 85000},
		{Calibration{Estimated: 80000, Observed: 88000}, 85000, 85000},
		{Calibration{Estimated: 81000, Observed: 80000}, 85000, 86063},
		{Calibration{Estimated: 138997, Observed: 95832}, 85000, 93500},
		{Calibration{Estimated: 163640, Observed: 114498}, 88000, 95000},
		{Calibration{Estimated: 163640, Observed: 114498}, 99000, 99000},
		{Calibration{Estimated: 8e18, Observed: 30000}, 85000, 93500},
	} {
		if got := tc.cal.SoftTrigger(tc.base, 100000); got != tc.want || tc.cal.Limit(100000) > 100000 || tc.cal.Project(100000) < 100000 {
			t.Errorf("%+v: trigger %d, want %d; hard %d", tc.cal, got, tc.want, tc.cal.Limit(100000))
		}
	}
}

func TestPromptCalibrationDiscountsOnlyMeasuredUnderestimates(t *testing.T) {
	for _, c := range []Calibration{{Estimated: 5000, Observed: 7000}, {Estimated: 5e18, Observed: 7e18}} {
		if c.Limit(10752) != 7679 || c.Project(7680) != 10752 {
			t.Errorf("%+v let an exact ceiling through", c)
		}
	}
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

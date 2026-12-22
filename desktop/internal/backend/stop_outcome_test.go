package backend

import (
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The states a real Core reaches only with runs in another process, more than MaxStopTargets live runs
// or a generation that changes between preview and apply cannot be staged in one test process; these
// cases pin how each answer is reported. A request is never reported as a stop, a state this build does
// not know is never counted as stopped, and a truncated preview is never presented as complete.
func TestStopOutcomeSortsEveryTargetState(t *testing.T) {
	view := func(id, state string) hostapi.StopTargetView {
		return hostapi.StopTargetView{SessionID: id, RunID: "r-" + id, SessionEpoch: "1", State: state}
	}
	for _, tc := range []struct {
		name    string
		preview hostapi.StopSubtreeResult
		applied *hostapi.StopSubtreeResult
		want    StopOutcome
	}{
		{
			name:    "empty selection: nothing runs here",
			preview: hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{view("a", lcx.HostStopEnded), view("b", lcx.HostStopForeign)}},
			want:    StopOutcome{Requested: []string{}, Elsewhere: []string{"b"}, Changed: []string{}, Unknown: []string{}},
		},
		{
			name:    "truncated preview is reported even when every listed run was requested",
			preview: hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{view("a", lcx.HostStopLocal)}, Truncated: true},
			applied: &hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{view("a", lcx.HostStopRequested)}},
			want:    StopOutcome{Requested: []string{"a"}, Elsewhere: []string{}, Changed: []string{}, Unknown: []string{}, Truncated: true},
		},
		{
			name: "partial: one requested, one replaced since the preview, one ended",
			preview: hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{
				view("a", lcx.HostStopLocal), view("b", lcx.HostStopLocal), view("c", lcx.HostStopLocal)}},
			applied: &hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{
				view("a", lcx.HostStopRequested), view("b", lcx.HostStopStale), view("c", lcx.HostStopEnded)}},
			want: StopOutcome{Requested: []string{"a"}, Elsewhere: []string{}, Changed: []string{"b"}, Unknown: []string{}},
		},
		{
			name: "not admitted, not selected and foreign are not stopped",
			preview: hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{
				view("a", lcx.HostStopLocal), view("p", lcx.HostStopPreparing), view("f", lcx.HostStopForeign)}},
			applied: &hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{
				view("a", lcx.HostStopUnlisted), view("f", lcx.HostStopForeign), view("p", lcx.HostStopPreparing)}},
			want: StopOutcome{Requested: []string{}, Elsewhere: []string{"f"}, Changed: []string{"a", "p"}, Unknown: []string{}},
		},
		{
			name:    "an unknown state, or active_here left after an apply, is unknown",
			preview: hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{view("a", lcx.HostStopLocal), view("b", lcx.HostStopLocal)}},
			applied: &hostapi.StopSubtreeResult{Targets: []hostapi.StopTargetView{view("a", "stopping_soon"), view("b", lcx.HostStopLocal)}},
			want:    StopOutcome{Requested: []string{}, Elsewhere: []string{}, Changed: []string{}, Unknown: []string{"a", "b"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := stopOutcome(tc.preview, tc.applied)
			if !slices.Equal(got.Requested, tc.want.Requested) || !slices.Equal(got.Elsewhere, tc.want.Elsewhere) ||
				!slices.Equal(got.Changed, tc.want.Changed) || !slices.Equal(got.Unknown, tc.want.Unknown) || got.Truncated != tc.want.Truncated {
				t.Fatalf("outcome %+v, want %+v", got, tc.want)
			}
		})
	}
}

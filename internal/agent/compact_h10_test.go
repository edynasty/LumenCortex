package agent

import (
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestH10ManualGateSlackOnSmallWindows(t *testing.T) {
	// The recent user row fits 30% of the 6,489-token pool, but not 30%
	// after the quarter-free-space gate reserve. W=8000 is nonbinding.
	s := newState("manual-slack")
	s.messages[0].Content = strings.Repeat("xy ", 3500)
	s.messages = append(s.messages,
		protocol.Message{Role: "assistant", Content: "old answer"},
		protocol.Message{Role: "user", Content: strings.Repeat("ab ", 1600)},
		protocol.Message{Role: "assistant", Content: "latest answer"})
	s.thoughts = map[int64]string{3: strings.Repeat("display only ", 512)}
	budget := window.Budget{Context: 8001, Output: 1000, Margin: 512}
	var reference Compaction
	for _, working := range []int{8000, 0, 8001} {
		state := taskstate.State{WorkingTokens: working}
		plan := func(method string) Compaction {
			t.Helper()
			out, err := PlanMaintenance(t.Context(), s, s.state.ID, &state, "goal", budget, window.Calibration{}, MaintenancePrefix{}, 0, Options{}, method, "")
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		cut := plan("")
		if cut.Method != "trim" || cut.FirstSeq != 3 || cut.After >= 1500 || cut.Before <= 4900 {
			t.Fatalf("W=%d: gate reserve not respected: %+v", working, cut)
		}
		if working == 8000 {
			reference = cut
		} else if cut != reference {
			t.Fatalf("W=%d: %+v differs from nonbinding aperture %+v", working, cut, reference)
		}
		if estimate := plan("estimate"); estimate.Before != cut.After || estimate.FirstSeq != cut.FirstSeq {
			t.Fatalf("W=%d: estimate after cut %+v, want %+v", working, estimate, cut)
		}
	}
}

func TestH10UndersizedWorkingApertureIsAuto(t *testing.T) {
	for _, working := range []int{-1, 0, 1, 512, 1023, taskstate.MinWorkingTokens - 1} {
		if got := workingAperture(working, 64000, config.PackageAnthropicMessages, 1, window.Calibration{}); got != 0 {
			t.Errorf("W=%d: aperture=%d, want auto", working, got)
		}
	}
	if got := workingAperture(8000, 64000, config.PackageAnthropicMessages, 1, window.Calibration{}); got != 6976 {
		t.Fatalf("minimum valid aperture=%d, want 6976", got)
	}
}

//go:build !windows

package toolset

import (
	"testing"
	"time"
)

func TestForegroundYieldCanWaitBeyondSoftDefault(t *testing.T) {
	s, _, _ := promotionSet(t)
	s.foregroundWait = 30 * time.Millisecond
	// The configured soft handoff is deliberately earlier than completion.
	// A later explicit wait must return the exit status, not a second job.
	res, err := s.Execute(t.Context(), "bash", map[string]any{
		"command": "sleep 0.2; echo inline", "yield_sec": 180, "timeout_sec": 4,
	}, nil)
	if err != nil || !res.OK {
		t.Fatalf("foreground result: %+v, %v", res, err)
	}
	out := decode(t, res)
	if out["jobId"] != nil || out["exitCode"] != float64(0) || out["stdout"].(map[string]any)["head"] != "inline\n" {
		t.Fatalf("unexpected handoff: %v", out)
	}
}

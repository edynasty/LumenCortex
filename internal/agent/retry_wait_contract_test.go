package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestExcessiveProviderWaitStopsBeforeSleeping(t *testing.T) {
	now := time.Unix(1000, 0)
	policy := Recovery{BaseDelay: time.Second, MaxDelay: time.Second}
	if reason := policy.stopFor(0, 5*time.Minute, now, now, time.Time{}, 0); reason != "" {
		t.Fatalf("exactly five minutes is allowed, got %q", reason)
	}
	if reason := policy.stopFor(0, 5*time.Minute+time.Millisecond, now, now, time.Time{}, 0); reason != RecoveryStopLongWait {
		t.Fatalf("asked to sleep more than five minutes, got %q", reason)
	}
}

// A cooldown longer than the recovery wait limit is refused before any request: the step is interrupted with the
// typed long-wait stop, carrying the wait it refused, and nothing is admitted or sent.
func TestLongCooldownInterruptsWithoutAdmission(t *testing.T) {
	p := &flakyProvider{}
	h := NewHealth(nil)
	h.Fail(testRef, 10*time.Minute)
	store := envStore("long-cooldown")
	result, err := (&Loop{Models: testModels(p), Health: h, Store: store, Tools: fakeTools{}}).Run(context.Background(), "long-cooldown", Options{
		Session: testRef, RunID: "r", MaxSteps: 2, Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1},
	})
	var stopped *RecoveryError
	if !errors.As(err, &stopped) || stopped.Stop != RecoveryStopLongWait || stopped.Wait <= 5*time.Minute ||
		result.Status != StatusInterrupted || len(p.seen) != 0 || store.admissions != 0 || result.Usage.Requests != 0 {
		t.Fatalf("long cooldown: %+v err=%v requests=%d admissions=%d", result, err, len(p.seen), store.admissions)
	}
}

// A 429 whose Retry-After is longer than the recovery wait limit is not slept out or resent: the single request is
// the only one, and the step is interrupted with the same typed long-wait stop.
func TestLongRetryAfterInterruptsWithoutResending(t *testing.T) {
	p := &flakyProvider{script: []any{unavailable(protocol.ReasonRateLimited, 429, 10*time.Minute)}}
	store := envStore("long-retry-after")
	result, err := (&Loop{Models: testModels(p), Store: store, Tools: fakeTools{}}).Run(context.Background(), "long-retry-after", Options{
		Session: testRef, RunID: "r", MaxSteps: 2, Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 3},
	})
	var stopped *RecoveryError
	if !errors.As(err, &stopped) || stopped.Stop != RecoveryStopLongWait || result.Status != StatusInterrupted ||
		len(p.seen) != 1 || store.admissions != 1 || result.Usage.Requests != 1 {
		t.Fatalf("long Retry-After: %+v err=%v requests=%d admissions=%d", result, err, len(p.seen), store.admissions)
	}
}

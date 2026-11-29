package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestAvailabilityAllowanceSpansAnsweredSteps(t *testing.T) {
	fail := unavailable(protocol.ReasonServerError, 503, 0)
	// Consume three recoveries before the tool, then three on the next step.
	p := &flakyProvider{script: []any{fail, fail, fail, shellCall("once"), fail, fail, fail, fail, answerOf("unexpected seventh recovery")}}
	tools, store := &countingTools{}, envStore("contract")
	result, err := (&Loop{Models: testModels(p), Store: store, Tools: tools}).Run(context.Background(), "contract", Options{
		Session: testRef, RunID: "run", MaxSteps: 3, Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond},
	})
	var stopped *RecoveryError
	if !errors.As(err, &stopped) || stopped.Stop != RecoveryStopMaxRetries || result.Status != StatusInterrupted ||
		len(p.seen) != 8 || store.admissions != 8 || result.Usage.Requests != 8 || tools.calls.Load() != 1 {
		t.Fatalf("2 first sends + 6 recoveries: requests=%d admissions=%d usage=%d tools=%d result=%s err=%v",
			len(p.seen), store.admissions, result.Usage.Requests, tools.calls.Load(), result.Status, err)
	}
}

func TestCacheAdaptationDoesNotSpendAvailabilityAllowance(t *testing.T) {
	cacheErr := &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported}
	p := &flakyProvider{script: []any{cacheErr, unavailable(protocol.ReasonServerError, 503, 0), answerOf("ok")}}
	result, err, store := runCacheFallbackTest(t, context.Background(), p, Options{
		Recovery: Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1},
	}, &config.Cost{Input: 1, Output: 1})
	if err != nil || result.Status != StatusCompleted || len(p.seen) != 3 || store.admissions != 3 || result.Usage.Requests != 3 ||
		p.seen[0].DisablePromptCache || !p.seen[1].DisablePromptCache || !p.seen[2].DisablePromptCache {
		t.Fatalf("1 initial + 1 protocol adaptation + 1 availability recovery: requests=%d admissions=%d status=%s err=%v",
			len(p.seen), store.admissions, result.Status, err)
	}
}

package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

type expiringJob struct{}

func (expiringJob) ActiveJobs(context.Context, string) ([]ActiveJob, error) { return nil, nil }
func (expiringJob) LeaseWarnings(id string) []LeaseWarning {
	if id != "owned" {
		return nil
	}
	return []LeaseWarning{{JobID: "job_owned", DecisionBy: 123, Elapsed: 3600, RecentBytes: 500}}
}
func TestExpiringLeaseNotifiesOwnerOncePerDeadline(t *testing.T) {
	p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		notices := 0
		for _, m := range req.Messages {
			if strings.Contains(m.Content, "job_owned") {
				notices++
				if !strings.Contains(m.Content, "job_extend") || !strings.Contains(m.Content, "job_cancel") || !strings.Contains(m.Content, "recentOutputBytes") {
					t.Fatal(m.Content)
				}
			}
		}
		if notices != 1 {
			t.Errorf("%d notices at step %d", notices, n)
		}
		if n == 1 {
			return shellCall("one"), nil
		}
		return answerOf("done"), nil
	}}
	loop := Loop{Models: testModels(p), Jobs: expiringJob{}, Store: newState("owned"), Tools: fakeTools{}}
	result, err := loop.Run(t.Context(), "owned", Options{Session: testRef, MaxSteps: 3, Interactive: true, RunID: "r"})
	if err != nil || result.Final != "done" || p.n != 2 {
		t.Fatalf("notice turn: %+v, %v", result, err)
	}
}

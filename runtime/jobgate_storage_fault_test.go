package runtime

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestResumedRunWithCorruptJobCannotCertifyCompletion(t *testing.T) {
	e, _ := trustedProject(t, `{}`, false)
	ctx := context.Background()
	h := newTestSession(t, e, "recover a task")
	a, err := e.store.AdmitRun(ctx, h.ID, "predecessor", session.CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.BeginRun(ctx, h.ID, session.RunStart{RunID: "predecessor", Admission: &a}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Reconcile(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	const id = "job_v17_bad"
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		row, err := e.store.Get(ctx, h.ID)
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		if n != 1 || row.RunEpoch != 2 {
			t.Fatalf("unexpected request %d on epoch %d", n, row.RunEpoch)
		}
		j := session.Job{ID: id, Kind: "shell", Source: session.JobSourceAgent, SessionID: h.ID, RunID: row.CurrentRunID, Workspace: e.workspace, Command: "never execute", State: session.JobCompleted, RunnerID: "v17", RunnerPID: 1, CreatedAt: time.Now()}
		if err := e.store.InsertJob(ctx, j, 0, 0); err != nil {
			return protocol.ProviderResponse{}, err
		}
		db, err := sql.Open("sqlite3", e.store.Path())
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		defer db.Close()
		_, err = db.ExecContext(ctx, `PRAGMA ignore_check_constraints=ON; UPDATE jobs SET state='damaged' WHERE job_id='job_v17_bad'; PRAGMA ignore_check_constraints=OFF`)
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, err
	}}
	result, err := e.runAgentWith(ctx, h.ID, p, AgentOptions{Policy: "full", MaxSteps: 2})
	if err == nil || !strings.Contains(err.Error(), id) || result.Status != agent.StatusFailed || p.n != 1 {
		t.Errorf("corrupt job certified or unidentifiable: status=%s requests=%d err=%v", result.Status, p.n, err)
	}
	row, cause := sessionState(t, e, h.ID)
	if row.Status != agent.StatusFailed || cause == nil || cause.Kind != agent.KindStorage {
		t.Errorf("persisted status=%s cause=%+v", row.Status, cause)
	}
	retry := completingProvider("must not send")
	if _, err := e.runAgentWith(ctx, h.ID, retry, AgentOptions{Input: "retry", Policy: "full"}); err == nil || !strings.Contains(err.Error(), id) || retry.n != 0 {
		t.Errorf("corrupt session admitted retry: requests=%d err=%v", retry.n, err)
	}
	other := newTestSession(t, e, "healthy task")
	healthy := completingProvider("healthy")
	if result, err := e.runAgentWith(ctx, other.ID, healthy, AgentOptions{Input: "hello", Policy: "full"}); err != nil || result.Status != agent.StatusCompleted || healthy.n != 1 {
		t.Fatalf("fault escaped its scope: %+v requests=%d err=%v", result, healthy.n, err)
	}
}

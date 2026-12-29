package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestReviewRecordsBindAcceptedTurnAndNestedEffects(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "s", "created", "")
	begin := func(run, text string) RunOwner {
		t.Helper()
		row, _, err := s.BeginRun(ctx, "s", RunStart{RunID: run, Input: &protocol.Message{Role: "user", Content: text}})
		if err != nil {
			t.Fatal(err)
		}
		return RunOwner{SessionID: "s", RunID: run, Epoch: row.RunEpoch}
	}
	steer := func(owner RunOwner, command string) int64 {
		t.Helper()
		m, err := s.QueueSteerMessage(ctx, "s", owner.RunID, command, command)
		if err != nil {
			t.Fatal(err)
		}
		seq, err := s.PersistSteer(ctx, owner, m)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	answer := func(owner RunOwner, request string) {
		t.Helper()
		a := mainAdmission("s", request)
		a.RunID, a.LastSeq = owner.RunID, i64(newest(t, s, "s"))
		admit(t, s, a)
		if _, err := s.AppendAnsweredForRun(ctx, owner, request, assistant("private-assistant"), "private-display", nil); err != nil {
			t.Fatal(err)
		}
	}
	settle := func(owner RunOwner, id, request, path string) {
		t.Helper()
		x := execAdmission("s", id, request)
		x.RunID, x.ToolCallID, x.ParentToolCallID = owner.RunID, "reused", "parent"
		if err := s.AdmitExecution(ctx, x); err != nil {
			t.Fatal(err)
		}
		edge := fileEdge(path)
		edge.SourceRef, edge.TargetRef = request, path+"@"+strings.Repeat("a", 40)
		if _, err := s.SettleExecution(ctx, "s", ExecutionResult{ExecutionID: id, Outcome: OutcomeComplete, Coverage: CoverageComplete}, nil, edge); err != nil {
			t.Fatal(err)
		}
	}
	previous := begin("previous", "private-history")
	steer(previous, "private-old-steer")
	answer(previous, "old-request")
	settle(previous, "old-execution", "old-request", "private-old-file")
	steer(previous, "carried") // Persisted here, first observed on the next run.
	finish(t, s, "s", "interrupted")
	owner := begin("next", "current instruction")
	gapRow(t, s, "s", "user", protocol.Message{Origin: protocol.OriginWorkerMessage, Content: "private-worker"})
	currentSteer := steer(owner, "current-steer")
	answer(owner, "request")
	settle(owner, "nested", "request", "current@file")
	steer(owner, "private-unobserved")
	if _, err := s.PutTaskState(ctx, "s", TaskStateWrite{Reason: "start", JSON: json.RawMessage(`{"brief":"private-task","delivery":{"files":[{"path":"current@file","changed":true}]}}`)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadReviewRecords(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if got.Partial || len(got.Inputs) != 3 || got.Inputs[0].Text != "current instruction" || got.Inputs[0].Steer || !got.Inputs[1].Steer || got.Inputs[1].Text != "carried" || got.Inputs[2].Text != "current-steer" {
		t.Fatalf("wrong observation scope: %+v", got.Inputs)
	}
	if len(got.Executions) != 1 || got.Executions[0].ExecutionID != "nested" || len(got.Files) != 1 || got.Files[0].ExecutionID != "nested" || !got.Files[0].Complete || !strings.HasPrefix(got.Files[0].TargetRef, "current@file@") {
		t.Fatalf("wrong nested provenance: %+v %+v", got.Executions, got.Files)
	}
	if len(got.Delivery) != 1 || !got.Delivery[0].Changed || got.Delivery[0].Path != "current@file" || strings.Contains(fmt.Sprint(got), "private-") {
		t.Fatal("review selected private data or lost the host obligation")
	}
	for _, stale := range []RunOwner{previous, {SessionID: "s", RunID: owner.RunID, Epoch: previous.Epoch}} {
		if _, err := s.ReadReviewRecords(ctx, stale); !errors.Is(err, ErrRunSuperseded) {
			t.Fatalf("wrong owner accepted: %v", err)
		}
	}
	addFence(t, s, "source", fmt.Sprintf("message:s:%d", currentSteer))
	got, err = s.ReadReviewRecords(ctx, owner)
	if err != nil || !got.Partial || len(got.Inputs) != 2 || strings.Contains(fmt.Sprint(got), "current-steer") {
		t.Fatalf("withdrawn input exposed: %+v %v", got.Inputs, err)
	}
	addFence(t, s, "session", "s")
	if _, err := s.ReadReviewRecords(ctx, owner); !errors.Is(err, ErrFenced) {
		t.Fatalf("withdrawn session accepted: %v", err)
	}
}

func TestReviewRecordsOmittedImageIsPartial(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "s", "created", "")
	const pixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	msg := protocol.Message{Role: "user", Content: "Report the number shown in the image.", Images: []protocol.Image{{MIMEType: "image/png", Data: pixel}}}
	row, _, err := s.BeginRun(ctx, "s", RunStart{RunID: "run1", Input: &msg})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: "s", RunID: "run1", Epoch: row.RunEpoch}
	a := mainAdmission("s", "r")
	a.LastSeq = i64(0)
	admit(t, s, a)
	if _, err := s.AppendAnsweredForRun(ctx, owner, "r", assistant("private-answer"), "private-display", nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadReviewRecords(ctx, owner)
	if err != nil || !got.Partial || len(got.Inputs) != 1 || got.Inputs[0].Text != msg.Content || strings.Contains(fmt.Sprint(got), pixel) || strings.Contains(fmt.Sprint(got), "private-") {
		t.Fatalf("text-only review of image instruction: partial=%t inputs=%d err=%v", got.Partial, len(got.Inputs), err)
	}
}

func TestReviewRecordsTruncationNeverClaimsFullCoverage(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "s", "created", "")
	row, _, err := s.BeginRun(ctx, "s", RunStart{RunID: "run1", Input: &protocol.Message{Role: "user", Content: strings.Repeat("z", reviewMaxMessageBytes+1)}})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: "s", RunID: "run1", Epoch: row.RunEpoch}
	a := mainAdmission("s", "r")
	a.LastSeq = i64(0)
	admit(t, s, a)
	if _, err := s.AppendAnsweredForRun(ctx, owner, "r", assistant("accepted"), "", nil); err != nil {
		t.Fatal(err)
	}
	for n := 0; n <= reviewMaxRecords; n++ {
		x := execAdmission("s", fmt.Sprintf("effect-%d", n), "r")
		if err := s.AdmitExecution(ctx, x); err != nil {
			t.Fatal(err)
		}
		edge := fileEdge(fmt.Sprintf("file-%d", n))
		if _, err := s.SettleExecution(ctx, "s", ExecutionResult{ExecutionID: x.ExecutionID, Outcome: OutcomeComplete, Coverage: CoverageComplete}, nil, edge); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ReadReviewRecords(ctx, owner)
	if err != nil || !got.Partial || len(got.Inputs) != 0 || len(got.Executions) != reviewMaxRecords || len(got.Files) != reviewMaxRecords || got.Files[0].ExecutionID != "effect-64" {
		t.Fatalf("bounded projection: partial=%v inputs=%d executions=%d edges=%d err=%v", got.Partial, len(got.Inputs), len(got.Executions), len(got.Files), err)
	}
}

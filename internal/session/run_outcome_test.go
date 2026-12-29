package session

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/verify"
)

func artifactReceiptReport() verify.Report {
	return verify.Report{
		Passed: true, Scope: verify.ReviewScope{Coverage: verify.CoverageFull},
		Levels:      map[verify.Level]verify.Status{verify.LevelArtifact: verify.StatusPassed, verify.LevelFinal: verify.StatusPassed},
		EvidenceIDs: []string{"file:0123456789abcdef01234567"},
	}
}

func TestRunOutcomeEpochAndFence(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	one := contextRun(t, s, "subject")
	peer, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	record := func(owner RunOwner) (RunOutcome, error) {
		return s.RecordRunOutcome(ctx, owner, "completed", artifactReceiptReport(), "", true, 0)
	}
	if out, err := record(one); !errors.Is(err, ErrRunSuperseded) || out.DeliverySucceeded {
		t.Fatalf("running accepted: %+v %v", out, err)
	}
	finish(t, s, one.SessionID, "completed")
	if out, err := record(one); err != nil || !out.DeliverySucceeded {
		t.Fatalf("first receipt: %+v %v", out, err)
	}
	if _, err := peer.RecordRunOutcome(ctx, one, "completed", verify.Report{}, "", false, 0); err == nil {
		t.Fatal("duplicate terminal write replaced the baseline")
	}
	two, _, err := peer.BeginRun(ctx, one.SessionID, RunStart{RunID: "run2"})
	if err != nil {
		t.Fatal(err)
	}
	finish(t, peer, one.SessionID, "completed")
	if _, err := record(one); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("late owner: %v", err)
	}
	if _, err := s.PutDeliveryState(ctx, one, TaskStateWrite{}, "pending", false); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale retry: %v", err)
	}
	for _, epoch := range []int64{0, two.RunEpoch} {
		if got, err := s.RunOutcome(ctx, one.SessionID, epoch); !errors.Is(err, ErrNotFound) || got.DeliverySucceeded {
			t.Fatalf("missing settlement inherited predecessor: %+v %v", got, err)
		}
	}
	if got, err := peer.RunOutcome(ctx, one.SessionID, one.Epoch); err != nil || got.RunID != one.RunID || !got.DeliverySucceeded {
		t.Fatalf("history lost: %+v %v", got, err)
	}
	owner := RunOwner{SessionID: two.ID, RunID: two.CurrentRunID, Epoch: two.RunEpoch}
	wrong := owner
	wrong.RunID = one.RunID
	if _, err := record(wrong); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("wrong run ID: %v", err)
	}
	if _, err := peer.RevokeSession(ctx, one.SessionID, "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if _, err := record(owner); !errors.Is(err, ErrFenced) {
		t.Fatalf("published through fence: %v", err)
	}
	if got, err := s.RunOutcome(ctx, one.SessionID, one.Epoch); !errors.Is(err, ErrFenced) || got.DeliverySucceeded {
		t.Fatalf("read through fence: %+v %v", got, err)
	}
}

func TestRunOutcomeUnsettledWork(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	for _, kind := range []string{"queued_steer", "unobserved_steer", "queued_job", "running_job", "request", "execution", "pending_edit"} {
		t.Run(kind, func(t *testing.T) {
			owner := contextRun(t, s, kind)
			switch kind {
			case "queued_steer", "unobserved_steer":
				m, err := s.QueueSteerMessage(ctx, kind, owner.RunID, "command", "DO-NOT-COPY-INSTRUCTION")
				if err != nil {
					t.Fatal(err)
				}
				if kind == "unobserved_steer" {
					if _, err := s.PersistSteer(ctx, owner, m); err != nil {
						t.Fatal(err)
					}
				}
			case "queued_job", "running_job":
				job := jobRow(kind, JobQueued, t0)
				job.SessionID, job.RunID = kind, owner.RunID
				if kind == "running_job" {
					job.State = JobRunning
				}
				if err := s.InsertJob(ctx, job, 0, 0); err != nil {
					t.Fatal(err)
				}
			case "request":
				a := mainAdmission(kind, "pending-request")
				a.LastSeq = i64(0)
				admit(t, s, a)
			case "execution":
				_ = prepareMark(t, s, owner, "open", "pending probe")
			case "pending_edit":
				if _, err := s.QueueEdit(ctx, kind, []byte(`{"brief":"new work"}`)); err != nil {
					t.Fatal(err)
				}
			}
			finish(t, s, kind, "completed")
			out, err := s.RecordRunOutcome(ctx, owner, "completed", artifactReceiptReport(), "", true, 0)
			if err != nil || !out.TaskCompleted || !out.VerificationPassed || out.DeliverySucceeded || out.Facts.Clean {
				t.Fatalf("pending work: %+v %v", out, err)
			}
		})
	}
}

func TestRunOutcomeBoundedBodyFreeFacts(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "isolated")
	a := mainAdmission(owner.SessionID, "final")
	a.LastSeq = i64(0)
	admit(t, s, a)
	const thought = "PRIVATE-DISPLAY-THOUGHT"
	if _, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, assistant("visible final"), thought, nil); err != nil {
		t.Fatal(err)
	}
	finish(t, s, owner.SessionID, "completed")
	r := artifactReceiptReport()
	const key = "sk-0123456789abcdefghijk"
	r.Levels[verify.Level(thought)] = verify.StatusPassed
	r.EvidenceIDs = append(r.EvidenceIDs, "check:"+key+"@eval:1", thought, "echo:opaque", "/private/path")
	r.Gaps = []verify.Gap{{Kind: thought, Ref: "/private/path"}, {Kind: "missing_diff", Ref: key}}
	r.Links = []verify.Link{{ClaimID: thought, Evidence: []string{r.EvidenceIDs[0], key}}}
	for i := range 300 {
		id := "check:" + strings.Repeat("x", 112) + "@eval:1234"
		r.EvidenceIDs = append(r.EvidenceIDs, id)
		r.Links = append(r.Links, verify.Link{ClaimID: "final:1", Evidence: []string{id, id, id}})
		r.Gaps = append(r.Gaps, verify.Gap{Kind: "constraint_unmet", Ref: id})
		r.Scope.Uncovered = append(r.Scope.Uncovered, verify.ByteRange{From: i, To: i + 1})
	}
	if _, err := s.RecordRunOutcome(ctx, owner, "completed", r, "", true, 0); err != nil {
		t.Fatal(err)
	}
	got, err := s.RunOutcome(ctx, owner.SessionID, 0)
	if err != nil || got.VerificationPassed || got.DeliverySucceeded || !got.Facts.Truncated || len(got.Facts.Gaps) < 2 || got.Facts.Gaps[1].Kind != "missing_diff" || len(got.Facts.Links) == 0 || got.Facts.Links[0].Evidence[0] != r.EvidenceIDs[0] {
		t.Fatalf("receipt projection: %+v %v", got, err)
	}
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT facts_json FROM session_run_outcomes WHERE session_id=?`, owner.SessionID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{thought, "visible final", key, "echo:opaque", "/private/path"} {
		if strings.Contains(raw, private) {
			t.Fatalf("private body copied to receipt: %q", private)
		}
	}
}

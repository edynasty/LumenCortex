package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestRunPostureCredentialSurvivesPruningAndRejectsSubstitution(t *testing.T) {
	ctx := context.Background()
	s := gapStore(t)
	gapSession(t, s, "s", "created", "")
	a, err := s.AdmitRun(ctx, "s", "off", CognitionDisabled, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 201 {
		if _, err := s.AppendCheckpoint(ctx, "s", "host", map[string]string{"status": "observed"}); err != nil {
			t.Fatal(err)
		}
	}
	fake := a
	fake.Enabled = true
	if _, _, err := s.BeginRun(ctx, "s", RunStart{RunID: a.RunID, Admission: &fake}); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("substituted admission accepted: %v", err)
	}
	if _, _, err := s.BeginRun(ctx, "s", RunStart{RunID: a.RunID, Admission: &a}); err != nil {
		t.Fatal(err)
	}
	for range 201 {
		if _, err := s.AppendCheckpoint(ctx, "s", "host", nil); err != nil {
			t.Fatal(err)
		}
	}
	finish(t, s, "s", "completed")
	gapRow(t, s, "s", "user", protocol.Message{Content: "post-run host message"})
	if _, err := s.PutTaskState(ctx, "s", TaskStateWrite{Base: 0, Reason: "host", JSON: json.RawMessage(`{"windowStartSeq":0}`)}); err != nil {
		t.Fatal(err)
	}
	if st := state(t, s); st.Dirty != 0 {
		t.Fatalf("off source escaped retained checkpoint: %+v", st)
	}
	if _, err := s.ExperienceOrigin(ctx, "s"); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("explicit off Experience origin: %v", err)
	}
	if err := s.CheckUnstartedSession(ctx, "s"); !errors.Is(err, ErrSessionStarted) {
		t.Fatalf("executed session cleanup accepted: %v", err)
	}
	// An unsuccessful next preparation must not replace the source Run; the
	// admitted checkpoint alone is not a source or a successful execution.
	if _, err := s.AdmitRun(ctx, "s", "widen", CognitionEnabled, nil); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("explicit enable exceeded the executed session ceiling: %v", err)
	}
	next, err := s.AdmitRun(ctx, "s", "next", CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := sourceRun(t, s, "s"); got != a.RunID {
		t.Fatalf("unstarted admission replaced source: %s", got)
	}
	if _, _, err := s.BeginRun(ctx, "s", RunStart{RunID: next.RunID, Admission: &next, AgentID: ptr("Invalid Agent")}); err == nil {
		t.Fatal("invalid execution committed")
	}
	if got := sourceRun(t, s, "s"); got != a.RunID {
		t.Fatalf("rolled-back start replaced source: %s", got)
	}
	// A fresh Run identity does not erase an explicit opt-out, even after pruning.
	if _, _, err := s.BeginRun(ctx, "s", RunStart{RunID: next.RunID, Admission: &next, Input: &protocol.Message{Role: "user", Content: "new run"}}); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "s", "completed")
	if st := state(t, s); st.Dirty != 0 || next.Enabled || next.Requested != CognitionDisabled {
		t.Fatalf("resume lost opt-out: state=%+v admission=%+v", st, next)
	}
	if _, err := s.ExperienceOrigin(ctx, "s"); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("resume widened host origin authority: %v", err)
	}
}

func TestRunPostureChildMustMatchLiveParentCredential(t *testing.T) {
	ctx := context.Background()
	s := gapStore(t)
	gapSession(t, s, "p", "created", "")
	gapSession(t, s, "c", "created", "")
	p, err := s.AdmitRun(ctx, "p", "parent", CognitionDisabled, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.BeginRun(ctx, "p", RunStart{RunID: p.RunID, Admission: &p}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRun(ctx, "c", "unrelated", CognitionInherit, &p); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("unrelated parent accepted: %v", err)
	}
	if err := s.AddRelation(ctx, Relation{ParentSessionID: "p", ChildSessionID: "c", Kind: "subagent"}); err != nil {
		t.Fatal(err)
	}
	fake := p
	fake.Enabled = true
	if _, err := s.AdmitRun(ctx, "c", "forged", CognitionInherit, &fake); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("forged parent accepted: %v", err)
	}
	c, err := s.AdmitRun(ctx, "c", "child", CognitionInherit, &p)
	if err != nil || c.Enabled || c.Requested != CognitionDisabled {
		t.Fatalf("child=%+v err=%v", c, err)
	}
	finish(t, s, "p", "completed")
	if _, err := s.AdmitRun(ctx, "c", "late", CognitionInherit, &p); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("terminal parent accepted: %v", err)
	}
}

func TestRunPostureConflictAndCancelledAdmissionWriteNothing(t *testing.T) {
	s, _ := maintenanceStore(t)
	gapSession(t, s, "s", "created", "")
	if _, err := s.AdmitRun(context.Background(), "s", "off", CognitionDisabled, nil); !errors.Is(err, ErrCognitionPostureConflict) {
		t.Fatalf("conflict=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.AdmitRun(ctx, "s", "cancelled", CognitionInherit, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled=%v", err)
	}
	if n := count(t, s, `SELECT count(*) FROM session_checkpoints WHERE session_id='s'`); n != 0 {
		t.Fatalf("rejected admission wrote %d checkpoints", n)
	}
	if st := state(t, s); st.Dirty != 0 {
		t.Fatalf("rejected admission advanced dirty: %+v", st)
	}
	if err := s.CheckUnstartedSession(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
}

func TestResumePostureOnlyNarrowsAcrossStarts(t *testing.T) {
	ctx := context.Background()
	s, _ := maintenanceStore(t)
	gapSession(t, s, "thread", "created", "")
	for i, tc := range []struct {
		mode CognitionMode
		on   bool
	}{
		{CognitionInherit, true}, {CognitionInherit, true}, {CognitionDisabled, false}, {CognitionInherit, false},
	} {
		a, err := s.AdmitRun(ctx, "thread", fmt.Sprintf("run%d", i), tc.mode, nil)
		if err != nil || a.Enabled != tc.on {
			t.Fatalf("admission %d = %+v, %v", i, a, err)
		}
		if _, _, err := s.BeginRun(ctx, "thread", RunStart{RunID: a.RunID, Admission: &a}); err != nil {
			t.Fatal(err)
		}
		finish(t, s, "thread", "completed")
	}
	if _, _, err := s.BeginRun(ctx, "thread", RunStart{RunID: "legacy-caller"}); err != nil {
		t.Fatal(err)
	}
	if on, err := s.RunCognitionAllowed(ctx, "thread"); err != nil || on {
		t.Fatalf("legacy start reset ceiling: %v, %v", on, err)
	}
}

func TestPostureParentIdentityOutlivesRunButNotRevocation(t *testing.T) {
	ctx := context.Background()
	s := gapStore(t)
	for _, id := range []string{"p", "child", "next"} {
		gapSession(t, s, id, "created", "")
	}
	p, err := s.AdmitRun(ctx, "p", "parent-run", CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.BeginRun(ctx, "p", RunStart{RunID: p.RunID, Admission: &p}); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "p", "completed")
	if err := s.EnsureMaintenanceState(ctx, "project", testPolicy, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"child", "next"} {
		if err := s.AddRelation(ctx, Relation{ParentSessionID: "p", ChildSessionID: id, Kind: "execution"}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetCoreMetadataKey(ctx, id, MetadataKeySubagent, json.RawMessage(`{"parentSessionId":"p","mode":"execution"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AdmitRun(ctx, "child", "host", CognitionInherit, nil); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("unattested start: %v", err)
	}
	// A first launch through the host-approved proposal path does not require a live parent.
	child, err := s.AdmitLaunch(ctx, "child", "deferred", CognitionInherit, nil, "p")
	if err != nil || child.Enabled || child.ParentID != "p" || child.ParentRun != p.RunID {
		t.Fatalf("launch=%+v err=%v", child, err)
	}
	if _, err := s.RevokeSession(ctx, "p", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.BeginRun(ctx, "child", RunStart{RunID: child.RunID, Admission: &child}); !errors.Is(err, ErrFenced) {
		t.Fatalf("revoked during preparation: %v", err)
	}
	if _, err := s.AdmitLaunch(ctx, "next", "revoked", CognitionInherit, nil, "p"); !errors.Is(err, ErrFenced) {
		t.Fatalf("revoked parent allowed: %v", err)
	}
	if err := s.Delete(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRun(ctx, "next", "orphan", CognitionInherit, nil); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("missing parent treated as root: %v", err)
	}
}

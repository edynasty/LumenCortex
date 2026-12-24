package session

import (
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A join may be the only remaining reference to a child. Its exposure is the admitted request,
// not a synthetic transcript seq. Exercise both sides of the send and answer boundaries.
func TestValidityExposure(t *testing.T) {
	for _, phase := range []string{"before", "in flight", "pre-send", "unknown", "answered", "legacy"} {
		t.Run(phase, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			gapSession(t, s, "parent", "created", "")
			gapSession(t, s, "child", "created", "")
			if phase != "legacy" {
				sourceThread(t, s, "child")
			}
			seq := userRow(t, s, "parent", protocol.Message{Content: "resume"})
			a := mainAdmission("parent", "rq")
			a.FirstSeq, a.LastSeq, a.ValidityFence = &seq, &seq, i64(0)
			a.Refs, a.ProjectionVersion = []string{"v:session:child@1"}, 5
			revoke := func() {
				t.Helper()
				if _, err := s.RevokeSession(ctx, "child", "test"); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "before" {
				revoke()
				if _, err := s.AdmitRequest(ctx, a); !errors.Is(err, ErrValidityChanged) {
					t.Fatalf("stale view admitted: %v", err)
				}
				if _, err := s.Request(ctx, "rq"); !errors.Is(err, ErrRequestNotFound) {
					t.Fatalf("failed observation left a request: %v", err)
				}
				a.ValidityFence, a.Refs = nil, nil
				admit(t, s, a) // no reverse edge from the rejected admission
				return
			}
			env := admit(t, s, a)
			if env.LineageComplete != (phase != "legacy") {
				t.Fatalf("inherited lineage: %+v", env)
			}
			if phase == "pre-send" || phase == "unknown" {
				to := RequestFailed
				if phase == "unknown" {
					to = RequestUnknown
				}
				if err := s.SettleRequest(ctx, "rq", Settlement{To: to, Reason: "cancelled"}); err != nil {
					t.Fatal(err)
				}
				revoke()
				if p := projection(t, s, "parent"); p.Open != (to == RequestUnknown) || len(p.Withheld) != 0 || p.Isolated != "" {
					t.Fatalf("%s observation propagated incorrectly: %+v", to, p)
				}
				return
			}
			if phase == "in flight" {
				revoke()
				if _, err := s.AppendAnswered(ctx, "parent", "rq", assistant("leaked")); !errors.Is(err, ErrFenced) {
					t.Fatalf("stored a fenced answer: %v", err)
				}
				if p := projection(t, s, "parent"); !p.Open || p.Isolated != "" || len(p.Withheld) != 0 || newest(t, s, "parent") != seq {
					t.Fatalf("unanswered observation became a row: %+v", p)
				}
				return
			}
			if _, err := s.AppendAnswered(ctx, "parent", "rq", assistant("dependent")); err != nil {
				t.Fatal(err)
			}
			revoke()
			if p := projection(t, s, "parent"); p.Isolated != IsolatedExposed {
				t.Fatalf("answer exposed a child outside the transcript: %+v", p)
			}
		})
	}
}

func TestValidityBindingRead(t *testing.T) {
	ctx := t.Context()
	s := openMetadataStore(t, `{"runtime":{"kind":"worktree","owner":"child"},"host":{"secret":"text"}}`)
	if _, err := s.db.Exec(`UPDATE sessions SET final=printf('%.*c',4194304,'x') WHERE id='s'`); err != nil {
		t.Fatal(err)
	}
	if raw, large, err := s.RuntimeBindingBounded(ctx, "s", 1024); err != nil || large || string(raw) != `{"kind":"worktree","owner":"child"}` {
		t.Fatalf("binding: %s large=%v err=%v", raw, large, err)
	}
	if raw, large, err := s.RuntimeBindingBounded(ctx, "s", 16); err != nil || !large || len(raw) != 0 {
		t.Fatalf("oversize metadata: %s large=%v err=%v", raw, large, err)
	}
}

func TestValidityJoinIsNotDeliveryOfAnEvictedNotice(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "parent", "created", "")
	gapSession(t, s, "child", "created", "")
	if err := s.AddRelation(ctx, Relation{ParentSessionID: "parent", ChildSessionID: "child", Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	sourceThread(t, s, "child")
	done := "completed"
	if err := s.Update(ctx, "child", Patch{Status: &done}); err != nil {
		t.Fatal(err)
	}
	v, _, err := s.BeginRun(ctx, "parent", RunStart{RunID: "run", Input: &protocol.Message{Role: "user", Content: "start"}})
	if err != nil {
		t.Fatal(err)
	}
	rows, basis, err := s.AppendTaskNotices(ctx, RunOwner{SessionID: "parent", RunID: "run", Epoch: v.RunEpoch})
	if err != nil || len(rows) != 1 || basis.TerminalID == "" {
		t.Fatalf("rows=%v basis=%+v err=%v", rows, basis, err)
	}
	seq := userRow(t, s, "parent", protocol.Message{Content: "new window"})
	a := mainAdmission("parent", "rq")
	a.FirstSeq, a.LastSeq, a.ValidityFence = &seq, &seq, i64(0)
	a.RunID, a.Refs, a.ProjectionVersion, a.Notices = "run", []string{"v:session:child@1"}, 5, basis
	admit(t, s, a)
	if _, err := s.AppendAnswered(ctx, "parent", "rq", assistant("ok")); err != nil {
		t.Fatal(err)
	}
	if m := mustTaskNotifications(t, s, "parent"); len(m) != 1 || m[0].AckRequestID != "" {
		t.Fatalf("join acknowledged unseen notice: %+v", m)
	}
}
